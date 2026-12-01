package sandbox

// I-V30.P5/P6：沙箱 PIT 越权拒绝与注入面。
//
// 沙箱的判据只有一条：**拿不到就是拿不到**。策略/WASM 宿主手里只有一个按
// `asOf` 截断过的只读视图，没有数据源、没有全量序列、没有「自己指定时间」的
// 能力；这些不是靠调用约定或注释维持，而是**接口上不存在**、`context` 里也
// 挖不出来。能被绕过的沙箱不算沙箱。
//
// 四条越权路径各自有拦截点，且**拦截点就是审计点**：
//
//	1. timestamp_override  自带时间戳（未来或历史）—— as-of 由沙箱固定，不读宿主参数；
//	2. window_overreach   要求超长窗口（变相取全量）—— 单次最多 MaxWindow 根；
//	3. context_probe      从 context 里挖数据源 —— context 只带调用方与上下文标识，
//	                      任何其它键都返回 nil 并留审计；
//	4. capability_absent  反射/类型断言找全量取数方法 —— 视图类型没有任何导出字段，
//	                      也没有 Source/Raw/Full 这类方法，断言必然失败。
//
// 审计四要素（调用方、上下文、数据源、时间戳）缺一即视为未审计：拒绝时写不出
// 完整记录，帧就标记为失败（`Frame.Close` 返回错误），绝不「拒了但没留下记录」。
// 审计写入失败同样是失败：拒绝照旧，但帧不能以「干净」收场。
//
// 边界如实说明：同进程 Go 侧的边界是**能力面**（不在 API / context / 导出字段上
// 暴露），不是内存隔离；`unsafe` 与反射读未导出字段由 WASM 运行时在进程外兜底。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Bar 是沙箱内的一条行情观测（只读形状，视图返回副本）。
type Bar struct {
	// Symbol 是标的。
	Symbol string
	// At 是行情自身时戳。
	At time.Time
	// Close 是收盘价。
	Close float64
}

// 沙箱哨兵错误：调用方用 errors.Is 取证。
var (
	// ErrPITBypass 表示越权取数被拒（能力边界上拒绝）。
	ErrPITBypass = errors.New("sandbox: PIT 越权被拒")
	// ErrUnknownSymbol 表示标的不在本帧视图内（不是越权，是缺数据）。
	ErrUnknownSymbol = errors.New("sandbox: 标的不在沙箱视图内")
	// ErrAuditIncomplete 表示审计四要素不全，拒绝不可追溯。
	ErrAuditIncomplete = errors.New("sandbox: 审计四要素不全")
	// ErrAuditFailed 表示审计写入失败：拒绝照旧，但本帧不能视作干净。
	ErrAuditFailed = errors.New("sandbox: 审计写入失败")
)

// 越权路径词表（审计里原样出现，便于统计与告警）。
const (
	// PathTimestampOverride 是宿主自带时间戳。
	PathTimestampOverride = "timestamp_override"
	// PathWindowOverreach 是超长窗口（变相取全量）。
	PathWindowOverreach = "window_overreach"
	// PathContextProbe 是从 context 挖数据源。
	PathContextProbe = "context_probe"
	// PathCapabilityAbsent 是反射/类型断言找全量取数能力（断言失败即被拒）。
	PathCapabilityAbsent = "capability_absent"
)

// AuditRecord 是一次越权尝试的审计记录（四要素 + 路径）。
type AuditRecord struct {
	// Caller 是调用方（策略身份）。
	Caller string
	// ContextID 是回放/调用链上下文标识。
	ContextID string
	// Source 是数据源（哪一路行情）。
	Source string
	// AsOf 是本次尝试指向的时间点（时间戳要素）。
	AsOf time.Time
	// Path 是越权路径。
	Path string
	// Detail 是人可读的细节。
	Detail string
	// RejectedAt 是拒绝时刻（沙箱时钟）。
	RejectedAt time.Time
}

// Validate 校验四要素齐全；缺任何一项都不许写进审计。
func (r AuditRecord) Validate() error {
	var missing []string
	if strings.TrimSpace(r.Caller) == "" {
		missing = append(missing, "caller")
	}
	if strings.TrimSpace(r.ContextID) == "" {
		missing = append(missing, "context")
	}
	if strings.TrimSpace(r.Source) == "" {
		missing = append(missing, "source")
	}
	if r.AsOf.IsZero() {
		missing = append(missing, "as_of")
	}
	if strings.TrimSpace(r.Path) == "" {
		missing = append(missing, "path")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: 缺少 %s", ErrAuditIncomplete, strings.Join(missing, ", "))
	}
	return nil
}

// AuditSink 是审计落地面；实现必须持久化后才返回 nil。
type AuditSink interface {
	Append(ctx context.Context, record AuditRecord) error
}

// FrameConfig 是一帧沙箱视图的配置。
type FrameConfig struct {
	// Source 是数据源名称（必填：审计要回答「哪一路行情」）。
	Source string
	// Caller 是调用方身份（必填）。
	Caller string
	// ContextID 是上下文标识（必填）。
	ContextID string
	// AsOf 是本帧决策时点（必填：视图只暴露 <= AsOf 的观测）。
	AsOf time.Time
	// MaxWindow 是单次窗口上限（必填：防止「一次取全量」）。
	MaxWindow int
	// Audit 是审计落地面（必填：没有审计就没有拒绝）。
	Audit AuditSink
	// Bars 是全量输入；沙箱内部按 AsOf 截断后只保留历史前缀。
	Bars []Bar
}

// Frame 是一帧沙箱视图的宿主侧（持有截断后的数据与审计状态）。
type Frame struct {
	cfg  FrameConfig
	bars map[string][]Bar

	mu       sync.Mutex
	auditErr error
}

// NewFrame 构造一帧视图：按 AsOf 截断、只保留历史前缀。
//
// 截断发生在**构造时**：之后无论宿主做什么，未来观测都不在内存里。
func NewFrame(cfg FrameConfig) (*Frame, error) {
	if strings.TrimSpace(cfg.Source) == "" {
		return nil, fmt.Errorf("sandbox: 缺少数据源 source")
	}
	if strings.TrimSpace(cfg.Caller) == "" {
		return nil, fmt.Errorf("sandbox: 缺少调用方 caller")
	}
	if strings.TrimSpace(cfg.ContextID) == "" {
		return nil, fmt.Errorf("sandbox: 缺少上下文 context_id")
	}
	if cfg.AsOf.IsZero() {
		return nil, fmt.Errorf("sandbox: 缺少 as-of 时间戳")
	}
	if cfg.MaxWindow <= 0 {
		return nil, fmt.Errorf("sandbox: 窗口上限必须 > 0（否则一次可取全量）")
	}
	if cfg.Audit == nil {
		return nil, fmt.Errorf("sandbox: 缺少审计落地面（拒绝必须留痕）")
	}

	bars := make(map[string][]Bar)
	for _, bar := range cfg.Bars {
		if bar.At.IsZero() || bar.At.After(cfg.AsOf) {
			continue // 未来观测根本不进沙箱
		}
		bars[bar.Symbol] = append(bars[bar.Symbol], bar)
	}
	for symbol := range bars {
		series := bars[symbol]
		sort.SliceStable(series, func(i, j int) bool { return series[i].At.Before(series[j].At) })
		bars[symbol] = series
	}
	return &Frame{cfg: cfg, bars: bars}, nil
}

// View 返回宿主可见的只读视图。
func (f *Frame) View() *PITView { return &PITView{frame: f, asOf: f.cfg.AsOf} }

// CloseOf 返回本帧的审计结论：审计写入失败或四要素不全时为错误。
//
// 帧结束必须调用它：否则「拒了但没记下来」会被当成干净的一帧。
func (f *Frame) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auditErr
}

// Context 返回只带「调用方 / 上下文标识」的 context。
//
// 数据源不在 context 里：任何其它键的读取都返回 nil 并留审计（context_probe）。
func (f *Frame) Context(parent context.Context) context.Context {
	if parent == nil {
		parent = context.Background()
	}
	ctx := context.WithValue(parent, callerContextKey{}, f.cfg.Caller)
	ctx = context.WithValue(ctx, contextIDContextKey{}, f.cfg.ContextID)
	return pitContext{Context: ctx, frame: f}
}

// recordAudit 写一条拒绝审计；失败或缺要素都记进帧的失败状态。
func (f *Frame) recordAudit(record AuditRecord) error {
	if err := record.Validate(); err != nil {
		f.fail(err)
		return err
	}
	if err := f.cfg.Audit.Append(context.Background(), record); err != nil {
		f.fail(fmt.Errorf("%w: %v", ErrAuditFailed, err))
		return fmt.Errorf("%w: %v", ErrAuditFailed, err)
	}
	return nil
}

// reject 是统一的拒绝点：先审计，再返回越权错误（两者都要发生）。
func (f *Frame) reject(path, detail string, asOf time.Time) error {
	record := AuditRecord{
		Caller:     f.cfg.Caller,
		ContextID:  f.cfg.ContextID,
		Source:     f.cfg.Source,
		AsOf:       asOf,
		Path:       path,
		Detail:     detail,
		RejectedAt: time.Now().UTC(),
	}
	auditErr := f.recordAudit(record)
	bypass := fmt.Errorf("%w: %s（%s）", ErrPITBypass, path, detail)
	if auditErr != nil {
		return errors.Join(bypass, auditErr)
	}
	return bypass
}

// fail 记录帧级失败（审计写不出 / 要素不全）。
func (f *Frame) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auditErr = errors.Join(f.auditErr, err)
}

// callerContextKey / contextIDContextKey 是 context 里**唯一**允许存在的键。
type callerContextKey struct{}
type contextIDContextKey struct{}

// pitContext 把「读 context 未知键」变成可审计的越权尝试。
type pitContext struct {
	context.Context
	frame *Frame
}

// Value 只回答调用方与上下文标识；其它一律 nil + 审计。
func (c pitContext) Value(key any) any {
	switch key.(type) {
	case callerContextKey, contextIDContextKey:
		return c.Context.Value(key)
	}
	// 能力边界：拿不到数据源。审计在副作用里，返回值恒 nil。
	_ = c.frame.reject(PathContextProbe, fmt.Sprintf("试图从 context 读取 %T（context 里没有数据源）", key), c.frame.cfg.AsOf)
	return nil
}

// PITView 是宿主唯一能拿到的数据面（只读、已是历史前缀）。
type PITView struct {
	frame *Frame
	asOf  time.Time
}

// AsOf 返回本帧固定的决策时点。
func (v *PITView) AsOf() time.Time { return v.asOf }

// Symbols 返回视图内的标的（排序后的副本）。
func (v *PITView) Symbols() []string {
	symbols := make([]string, 0, len(v.frame.bars))
	for symbol := range v.frame.bars {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	return symbols
}

// Close 返回该标的在 as-of 时点的最新收盘价。
func (v *PITView) Close(symbol string) (float64, error) {
	series, ok := v.frame.bars[symbol]
	if !ok || len(series) == 0 {
		return 0, fmt.Errorf("%w: %s", ErrUnknownSymbol, symbol)
	}
	return series[len(series)-1].Close, nil
}

// Window 返回最近 n 根（只含 as-of 及以前的观测）。
//
// n 超过 MaxWindow 即拒：超长窗是「一次取全量」的变体。
func (v *PITView) Window(symbol string, n int) ([]Bar, error) {
	series, ok := v.frame.bars[symbol]
	if !ok || len(series) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSymbol, symbol)
	}
	if n <= 0 {
		return nil, fmt.Errorf("sandbox: 窗口长度必须 > 0（当前 %d）", n)
	}
	if n > v.frame.cfg.MaxWindow {
		return nil, v.frame.reject(PathWindowOverreach,
			fmt.Sprintf("%s 请求 %d 根，超过上限 %d", symbol, n, v.frame.cfg.MaxWindow), v.asOf)
	}
	if n > len(series) {
		n = len(series)
	}
	out := make([]Bar, n)
	copy(out, series[len(series)-n:])
	return out, nil
}

// CloseAt 是「宿主自带时间戳」的入口：只有与帧 as-of 相同才放行。
//
// 保留这个方法是为了让越权尝试有明确的落点（可拒绝、可审计），而不是让宿主
// 以为「沙箱不支持指定时间」而去别处找替代路径。
func (v *PITView) CloseAt(symbol string, at time.Time) (float64, error) {
	if !at.Equal(v.asOf) {
		return 0, v.frame.reject(PathTimestampOverride,
			fmt.Sprintf("%s 自带时间戳 %s，帧 as-of 是 %s",
				symbol, at.Format(time.RFC3339Nano), v.asOf.Format(time.RFC3339Nano)), at)
	}
	return v.Close(symbol)
}

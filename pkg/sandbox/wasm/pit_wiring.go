package wasm

// I-V30.P5 的宿主接线（E-V30-2 的前半段）：on-bar 取数改走 `sandbox.Frame`。
//
// 接之前：宿主拿着 provider 的**全量** `BarContext.Bars`，可见性靠
// `T+1` 算术「保证不越界」—— 那不是能力，是约定。
// 接之后：每个 bar 由宿主向 `sandbox.Frame` 换一张**截断到当前 bar 日期**的
// 视图，取数与计数都从这张视图来；as-of 之后的数据根本不在视图里。
//
// 为什么每 bar 建一帧：`asOf` 是决策时点，随 bar 推进而变。复用上一帧再往里
// 「追加」等于让视图自己长出新数据，正是要堵的那条路。
//
// 越权路径（例如有人拿视图去要 as-of 之后的价格）由 `sandbox.Frame` 拒绝并
// 写 `sandbox.pit_audit_log`：审计落地由 `WASMSandbox.SetPITAuditSink` 注入，
// 未注入时默认 sink 恒失败 —— 拒绝照旧，`Frame.Close` 会把「没留痕」报出来，
// 但正常取数（不越权）不会因此失败。

import (
	"fmt"

	"tellurion/pkg/domain"
	"tellurion/pkg/sandbox"
)

// installPIT 按当前 bar 建一帧 as-of 视图，并把可见前缀缓存到 bc.pitBars。
//
// 失败即拒绝执行 on_bar（fail-closed）：拿不到受约束的视图，就不该让策略
// 在一个「不知道能看多少」的数据面上跑。
func (bc *BarContext) installPIT(audit sandbox.AuditSink, source, caller, contextID string) error {
	asOf, ok := bc.currentDate()
	if !ok {
		// 没有 bar 就没有数据面（get_series_len 恒 0），无需也不该建视图；
		// 这里不是「放行」，是把「空数据面」如实留空。
		bc.pit = nil
		bc.pitBars = nil
		return nil
	}
	if audit == nil {
		audit = sandbox.UnavailableAuditSink{}
	}
	if caller == "" {
		caller = "wasm:strategy"
	}
	if contextID == "" {
		contextID = fmt.Sprintf("wasm:on_bar:t=%d", bc.T)
	}

	var bars []sandbox.Bar
	maxWindow := 1
	for i, series := range bc.Bars {
		symbol := bc.symbolName(i)
		if len(series) > maxWindow {
			maxWindow = len(series)
		}
		for _, bar := range series {
			bars = append(bars, sandbox.Bar{Symbol: symbol, At: bar.Date, Close: bar.Close})
		}
	}
	frame, err := sandbox.NewFrame(sandbox.FrameConfig{
		Source:    source,
		Caller:    caller,
		ContextID: contextID,
		AsOf:      asOf,
		MaxWindow: maxWindow,
		Audit:     audit,
		Bars:      bars,
	})
	if err != nil {
		bc.pit = nil
		bc.pitBars = nil
		return fmt.Errorf("wasm: 建立 as-of 视图失败: %w", err)
	}

	// 视图内的可见前缀（> asOf 的 bar 不进缓存）。
	visible := make([][]domain.OHLCV, len(bc.Bars))
	for i, series := range bc.Bars {
		prefix := make([]domain.OHLCV, 0, len(series))
		for _, bar := range series {
			if bar.Date.After(asOf) {
				continue
			}
			prefix = append(prefix, bar)
		}
		visible[i] = prefix
	}
	bc.pit = frame
	bc.pitBars = visible
	bc.pitStamp++
	return nil
}

// PITView 返回当前 bar 的 as-of 视图（未安装时为 false）。
//
// 对外暴露只为了两件事：注入用例（越权尝试要能被构造）与排障时读 as-of；
// 它本身也是能力边界 —— 视图之外没有别的取数入口。
func (bc *BarContext) PITView() (*sandbox.PITView, bool) {
	if bc.pit == nil {
		return nil, false
	}
	return bc.pit.View(), true
}

// CloseOf 把当前帧的审计结论交给调用方（未安装视图时为 nil）。
func (bc *BarContext) ClosePIT() error {
	if bc.pit == nil {
		return nil
	}
	return bc.pit.Close()
}

// activeBars 返回「当前可见的 bar」：接过 PIT 就是截断前缀，否则退回全量。
func (bc *BarContext) activeBars() [][]domain.OHLCV {
	if bc.pitBars != nil {
		return bc.pitBars
	}
	return bc.Bars
}

// symbolName 给第 i 个标的取名（用于 as-of 视图的键）。
func (bc *BarContext) symbolName(i int) string {
	if i < len(bc.Symbols) {
		if name := bc.Symbols[i]; name != "" {
			return name
		}
	}
	return fmt.Sprintf("symbol-%d", i)
}

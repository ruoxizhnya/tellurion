package v2

// I-V03.P4 同构测试台（E-V03-2）的**基建**：同一份策略定义，两个物理内核，
// 逐项比对意图序列。
//
// 为什么是两个进程而不是两个函数：设计 §I-V03.P2/P4 的判据是「同一策略在 Go
// 内核与**进程外内核**上意图序列一致」。同一进程里跑两份实现只能证明「两份代码
// 抄得像」，证明不了适配器 / 监督树 / 序列化边界这一层（那正是 W2 要钉的东西）。
// 因此这里的进程外内核是真的子进程：把本测试二进制用 `-test.run` 重新执行一次
// 当侧车（Go 官方的 helper-process 惯用法），请求与响应走 stdin/stdout 的
// newline-delimited JSON。
//
// 三处刻意的设计：
//   - **策略定义只有一份**（`momentumSpec`），两端各自实现：进程内走
//     `strategy.NewGoKernel`（MarketBar → OHLCV → Signal → KernelDecision），
//     进程外走子进程里的独立实现（自己算均值、自己判方向）。共享的是*定义*，
//     不是*实现*；比较的是意图序列 (symbol, weight, reason) 的逐项值。
//   - **比较是逐字节的**（canonical JSON），不是 `InDelta`：意图是离散决策，
//     0.5 与 0.4999999 是两个不同的意图，容差会把真正的数值分叉洗成「基本一致」。
//   - **变体（mutant）两端对称可注入**：`TestMutationParity` 用它证明比较器
//     真的有分辨力 —— 只改一侧必须红，两侧同改必须不红。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/strategy"
)

// sidecarEnv / sidecarSpecEnv 是侧车子进程的握手环境变量。
const (
	sidecarEnv     = "TELLURION_V2_KERNEL_SIDECAR"
	sidecarSpecEnv = "TELLURION_V2_KERNEL_SPEC"
)

// 变异标识。"" = 无变异（基线）。
const (
	mutantNone        = ""
	mutantWeightDrift = "weight_drift" // 数值变异：目标权重整体缩水 10%
	mutantInvert      = "invert"       // 方向变异：均线上下判断反向
	mutantWarmupEarly = "warmup_early" // 时序变异：预热少一根 bar 就出决策
)

// momentumSpec 是「同一个策略」的唯一定义：窗口 + 目标权重上限 + 变异注入点。
//
// 策略语义（两端都必须实现成这个语义）：
//   - 第 i 根 bar 上，若前缀不足 `Window+1` 根 ⇒ 不出决策（预热，weight=0，reason=""）；
//   - 否则取**当前 bar 之前** `Window` 根的收盘均值，当前收盘 > 均值 ⇒ 目标权重
//     `MaxWeight`（reason="buy"）；否则 weight=0（reason="buy"，持仓不变但不再加）。
//
// 「不等于就减到 0」而不是「卖出」：意图是目标权重，减仓由执行面按权重差换算。
type momentumSpec struct {
	Window    int     `json:"window"`
	MaxWeight float64 `json:"max_weight"`
	Mutant    string  `json:"mutant"`
}

// validate 拒绝无法解释的规格（窗口 <=0 / 权重越界 / 未知变异）。
func (s momentumSpec) validate() error {
	if s.Window < 1 {
		return fmt.Errorf("momentum spec: window 必须 >=1，得到 %d", s.Window)
	}
	if s.MaxWeight <= 0 || s.MaxWeight > 1 {
		return fmt.Errorf("momentum spec: max_weight 必须落在 (0,1]，得到 %v", s.MaxWeight)
	}
	switch s.Mutant {
	case mutantNone, mutantWeightDrift, mutantInvert, mutantWarmupEarly:
	default:
		return fmt.Errorf("momentum spec: 未知变异 %q", s.Mutant)
	}
	return nil
}

// momentumCloses 是跨内核共用的那组收盘价。
//
// 这组数不是随手挑的：末三根 **相同收盘价** 让「当前 == 均值」这个边界真的出现，
// 于是「> 还是 >=」「窗口差一根」「均值算不算当前 bar」三类变异都能被分辨到具体
// 的下标上（见 `TestMutationParity` 的逐案期望）。
func momentumCloses() []float64 {
	return []float64{10, 10.5, 11, 10.9, 11.2, 11.0, 11.0, 11.0}
}

// parityCloses 是 `momentumCloses` 的别名（e2e 命名习惯对齐）。
func parityCloses() []float64 { return momentumCloses() }

// momentumGoGen 是**进程内**那一路的策略实现（`strategy.SignalGenerator`）。
//
// 它只依赖 OHLCV（Go 内核适配器已经把 MarketBar 折好了），不碰 I/O 与时钟。
type momentumGoGen struct {
	spec momentumSpec
}

// GenerateSignals 在最后一根 bar 上给出信号（前缀由 `FuncKernel.Run` 保证）。
func (g *momentumGoGen) GenerateSignals(_ context.Context, bars map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
	symbols := make([]string, 0, len(bars))
	for s := range bars {
		symbols = append(symbols, s)
	}
	sort.Strings(symbols) // 单票也排序：多票时输出序只取决于输入集合
	if len(symbols) == 0 {
		return nil, nil
	}
	symbol := symbols[0]
	series := bars[symbol]

	weight, reason, ok, err := momentumDecideGo(g.spec, series)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil // 预热：不出信号 ⇒ 决策 (symbol, 0, "")
	}
	return []strategy.Signal{{
		Symbol:    symbol,
		Action:    reason,
		Strength:  weight,
		Direction: cdom.DirectionLong,
	}}, nil
}

// Weight 返回信号里已经算好的目标权重（不做二次换算）。
func (g *momentumGoGen) Weight(sig strategy.Signal, _ float64) float64 { return sig.Strength }

// momentumWindow 返回本次决策的（当前收盘, 均值, 是否够历史）三元组。
//
// 预热变异（mutantWarmupEarly）把门槛从 `Window+1` 根降到 `Window` 根：此时
// 「当前 bar 之前」只剩 `Window-1` 根，均值按实际可用根数算（至少 1 根）。
// 这条语义两端各写一遍，不共享实现。
func momentumWindow(spec momentumSpec, closes []float64) (current, mean float64, ok bool) {
	need := spec.Window + 1
	lookback := spec.Window
	if spec.Mutant == mutantWarmupEarly {
		need = spec.Window
		if len(closes)-1 < lookback {
			lookback = len(closes) - 1
		}
	}
	if len(closes) < need || lookback < 1 {
		return 0, 0, false
	}
	sum := 0.0
	for i := len(closes) - 1 - lookback; i < len(closes)-1; i++ {
		sum += closes[i]
	}
	return closes[len(closes)-1], sum / float64(lookback), true
}

// momentumDecideGo 是进程内实现：先累加、后除、再比较。
func momentumDecideGo(spec momentumSpec, series []domain.OHLCV) (weight float64, reason string, decided bool, err error) {
	if err := spec.validate(); err != nil {
		return 0, "", false, err
	}
	closes := make([]float64, 0, len(series))
	for _, b := range series {
		closes = append(closes, b.Close)
	}
	current, mean, ok := momentumWindow(spec, closes)
	if !ok {
		return 0, "", false, nil
	}

	up := current > mean
	if spec.Mutant == mutantInvert {
		up = current < mean
	}
	if !up {
		return 0, "buy", true, nil
	}
	w := spec.MaxWeight
	if spec.Mutant == mutantWeightDrift {
		w = spec.MaxWeight * 0.9
	}
	return w, "buy", true, nil
}

// ── 进程外内核（子进程） ──────────────────────────────────────────────

// wireBar 是跨进程传递的一根 bar（只传决策需要的字段，避免把整条契约再抄一遍）。
type wireBar struct {
	TS       int64   `json:"ts"`
	Symbol   string  `json:"symbol"`
	Close    float64 `json:"close"`
	Volume   float64 `json:"volume"`
	Tradable bool    `json:"tradable"`
}

// wireRequest / wireResponse 是侧车协议的请求与响应。
type wireRequest struct {
	Spec   momentumSpec `json:"spec"`
	Symbol string       `json:"symbol"`
	Bars   []wireBar    `json:"bars"`
}

type wireDecision struct {
	Symbol       string  `json:"symbol"`
	TargetWeight float64 `json:"target_weight"`
	Reason       string  `json:"reason"`
}

type wireResponse struct {
	Decision wireDecision `json:"decision"`
	Error    string       `json:"error,omitempty"`
}

// sidecarProcess 是一个活着的侧车内核进程。
type sidecarProcess struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Scanner
}

// startSidecar 起一个侧车子进程。
//
// 用 `os.Executable()` 重新执行测试二进制（而不是 `go run`）：同一次构建、同一份
// 依赖版本，且不需要网络与工具链；`-test.run` 只放行 helper 用例。
func startSidecar(t *testing.T, spec momentumSpec) *sidecarProcess {
	t.Helper()
	require.NoError(t, spec.validate())

	exe, err := os.Executable()
	require.NoError(t, err)

	rawSpec, err := json.Marshal(spec)
	require.NoError(t, err)

	cmd := exec.Command(exe, "-test.run=TestKernelSidecarHelper", "-test.v=false")
	cmd.Env = append(os.Environ(), sidecarEnv+"=1", sidecarSpecEnv+"="+string(rawSpec))

	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	// 子进程的 stderr 直接透传：侧车崩了要能看见它的 panic，而不是变成一句 EOF。
	cmd.Stderr = os.Stderr

	require.NoError(t, cmd.Start())

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	p := &sidecarProcess{cmd: cmd, in: stdin, out: sc}
	t.Cleanup(p.Close)
	return p
}

// Decide 走一次跨进程决策。
func (p *sidecarProcess) Decide(spec momentumSpec, in strategy.KernelInput) (strategy.KernelDecision, error) {
	req := wireRequest{Spec: spec, Symbol: in.Symbol, Bars: make([]wireBar, 0, len(in.Bars))}
	for _, b := range in.Bars {
		req.Bars = append(req.Bars, wireBar{
			TS:       b.TimestampUTCms(),
			Symbol:   b.Symbol(),
			Close:    b.Close(),
			Volume:   b.Volume(),
			Tradable: b.IsTradable(),
		})
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return strategy.KernelDecision{}, fmt.Errorf("sidecar: 编码请求失败: %w", err)
	}
	payload = append(payload, '\n')
	if _, err := p.in.Write(payload); err != nil {
		return strategy.KernelDecision{}, fmt.Errorf("sidecar: 写入请求失败（子进程可能已退出）: %w", err)
	}
	if !p.out.Scan() {
		if err := p.out.Err(); err != nil {
			return strategy.KernelDecision{}, fmt.Errorf("sidecar: 读取响应失败: %w", err)
		}
		return strategy.KernelDecision{}, fmt.Errorf("sidecar: 子进程在响应前关闭了 stdout")
	}

	var resp wireResponse
	if err := json.Unmarshal(p.out.Bytes(), &resp); err != nil {
		return strategy.KernelDecision{}, fmt.Errorf("sidecar: 响应不是合法 JSON（%q）: %w", p.out.Text(), err)
	}
	if resp.Error != "" {
		return strategy.KernelDecision{}, fmt.Errorf("sidecar: %s", resp.Error)
	}
	return strategy.KernelDecision{
		Symbol:       resp.Decision.Symbol,
		TargetWeight: resp.Decision.TargetWeight,
		Reason:       resp.Decision.Reason,
	}, nil
}

// Close 关掉 stdin 并回收子进程（幂等）。
func (p *sidecarProcess) Close() {
	if p == nil {
		return
	}
	if p.in != nil {
		_ = p.in.Close()
		p.in = nil
	}
	if p.cmd != nil {
		_ = p.cmd.Wait()
		p.cmd = nil
	}
}

// TestKernelSidecarHelper 是侧车进程本体：只在 `TELLURION_V2_KERNEL_SIDECAR=1`
// 时工作，正常跑包时直接跳过（否则它会在同一个进程里和父用例抢 stdin）。
func TestKernelSidecarHelper(t *testing.T) {
	if os.Getenv(sidecarEnv) != "1" {
		t.Skip("侧车 helper：只由 startSidecar 以子进程方式启动")
	}

	var spec momentumSpec
	if err := json.Unmarshal([]byte(os.Getenv(sidecarSpecEnv)), &spec); err != nil {
		fmt.Fprintf(os.Stderr, "sidecar: 解析 spec 失败: %v\n", err)
		os.Exit(2)
	}

	out := bufio.NewWriter(os.Stdout)
	defer func() { _ = out.Flush() }()

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	for in.Scan() {
		line := in.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var req wireRequest
		if err := json.Unmarshal(line, &req); err != nil {
			writeSidecarResponse(out, wireResponse{Error: "解析请求失败: " + err.Error()})
			continue
		}
		dec, err := momentumDecideSidecar(req.Spec, req.Symbol, req.Bars)
		if err != nil {
			writeSidecarResponse(out, wireResponse{Error: err.Error()})
			continue
		}
		writeSidecarResponse(out, wireResponse{Decision: dec})
	}
	// stdin 关了 ⇒ 父进程不再问，正常退出（`go test` 随后打印 PASS）。
}

// writeSidecarResponse 写一行响应并立即刷出（父进程按行读）。
func writeSidecarResponse(w *bufio.Writer, resp wireResponse) {
	b, err := json.Marshal(resp)
	if err != nil {
		b = []byte(`{"decision":{},"error":"响应编码失败"}`)
	}
	_, _ = w.Write(b)
	_ = w.WriteByte('\n')
	_ = w.Flush()
}

// momentumDecideSidecar 是进程外实现：先切片、再累加、后比较。
//
// 刻意不复用 `momentumDecideGo` / `momentumWindow`：复用就变成「一份实现调用
// 两次」，那证明不了两个内核一致；这里要的是「同一份语义，两处独立实现」。
func momentumDecideSidecar(spec momentumSpec, symbol string, bars []wireBar) (wireDecision, error) {
	if err := spec.validate(); err != nil {
		return wireDecision{}, err
	}

	required := spec.Window + 1
	lookback := spec.Window
	if spec.Mutant == mutantWarmupEarly {
		required = spec.Window
		if len(bars)-1 < lookback {
			lookback = len(bars) - 1
		}
	}
	if len(bars) < required || lookback < 1 {
		return wireDecision{Symbol: symbol}, nil // 预热：weight=0, reason=""
	}

	window := make([]float64, 0, lookback)
	for i := len(bars) - 1 - lookback; i < len(bars)-1; i++ {
		window = append(window, bars[i].Close)
	}
	sum := 0.0
	for _, c := range window {
		sum += c
	}
	mean := sum / float64(len(window))
	current := bars[len(bars)-1].Close

	up := current > mean
	if spec.Mutant == mutantInvert {
		up = current < mean
	}
	if !up {
		return wireDecision{Symbol: symbol, TargetWeight: 0, Reason: "buy"}, nil
	}
	w := spec.MaxWeight
	if spec.Mutant == mutantWeightDrift {
		w = spec.MaxWeight * 0.9
	}
	return wireDecision{Symbol: symbol, TargetWeight: w, Reason: "buy"}, nil
}

// ── 比较器 ────────────────────────────────────────────────────────────

// intentSequence 把一次 Run 的决策序列折成逐项可比的字符串切片。
func intentSequence(t *testing.T, res strategy.KernelResult) []string {
	t.Helper()
	out := make([]string, 0, len(res.Decisions))
	for i, d := range res.Decisions {
		out = append(out, fmt.Sprintf("#%d symbol=%q weight=%.17g reason=%q", i, d.Symbol, d.TargetWeight, d.Reason))
	}
	return out
}

// intentDiff 返回两条意图序列的逐项差异；空切片 = 一致。
//
// 权重按 `%.17g` 比：意图是离散决策，浮点漂移同样是分叉，不能按容差抹平。
func intentDiff(t *testing.T, want, got strategy.KernelResult) []string {
	t.Helper()
	w, g := intentSequence(t, want), intentSequence(t, got)
	var diff []string
	n := len(w)
	if len(g) > n {
		n = len(g)
	}
	for i := 0; i < n; i++ {
		switch {
		case i >= len(w):
			diff = append(diff, fmt.Sprintf("#%d 只有一侧有决策：%s", i, g[i]))
		case i >= len(g):
			diff = append(diff, fmt.Sprintf("#%d 只有一侧有决策：%s", i, w[i]))
		case w[i] != g[i]:
			diff = append(diff, fmt.Sprintf("#%d 意图不一致：\n  want: %s\n  got : %s", i, w[i], g[i]))
		}
	}
	return diff
}

// parityInput 用一组收盘价构造一次内核输入（bar 按 1 天等距，可成交、量给足）。
func parityInput(t *testing.T, symbol string, closes []float64) strategy.KernelInput {
	t.Helper()
	const day = int64(86_400_000)
	base := int64(1_700_000_000_000)
	bars := make([]market.MarketBar, 0, len(closes))
	for i, c := range closes {
		bars = append(bars, k2Bar(t, base+int64(i)*day, symbol, c, 1e6, market.TradingStatusTrading))
	}
	// Params 留给策略参数（本策略的窗口与权重上限固化在 spec 里，不从这里读）：
	// 空 map 而不是 nil，避免下游把「没参数」与「参数没送到」混为一谈。
	return strategy.KernelInput{
		Symbol: symbol,
		Bars:   bars,
		Params: map[string]float64{},
	}
}

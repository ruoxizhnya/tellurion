package strategy

// I-V03.P1 / E-V03-1 的 core 侧切片：**纯函数策略内核**的统一接口。
//
// 现状（取证）：`pkg/strategy` 只有 `Strategy`（`GenerateSignals` 依赖
// `context.Context` + 可变 `domain.OHLCV` 切片）与插件运行时；同一个策略在
// 回测内核（Go）与进程外内核（Python/nautilus 侧车）里各走一套调用形状，
// 「同一个策略在两个内核里行为一致」因此只能靠对拍碰运气。
//
// 本文件把「内核」收成一个**不含 I/O、不含时钟、不含 context** 的形状：
//
//	Kernel.Run(KernelInput) (KernelResult, error)
//	Kernel.Decide(KernelInput) (KernelDecision, error)
//
// 三条纪律（`TestKernelPurity` 逐条机械判定，不靠 Review）：
//  1. 方法签名里不得出现 `context.Context` / `io.*` / `*os.File` / `func` /
//     `chan` / 指针 —— 出现任何一种，内核就有能力在决策路径上碰外部世界；
//  2. 本文件不得 import `os` / `io` / `net` / `plugin` / `context` / `time`
//     这类 I/O 与时钟包（导入检查由 AST 扫描，注释里提到它们不算）；
//  3. 同输入两次执行必须逐项相同。
//
// ADR-044 D2 的边界：本包**不建** `pkg/strategy/kernel` 子包，事件内核的
// 纯逻辑将来落在独立包名（`pkg/event`）里；这里只冻结「策略内核」这一侧
// 的形状与监督入口。
//
// 事件内核（`pkg/event`）未来把 `Kernel` 当作最小接口实现；本 W0 波次不
// 引入内核依赖（`pkg/event` 在 W2 建）。

import (
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// KernelInput 是一次内核调用的**完整冻结输入**。
//
// `Bars` 已由调用方按 `visible_at <= as_of` 截断并排好序（PIT 执行点是
// data 读面，ADR-049 D1）—— 内核自己做时点过滤就等于第二套谓词。
// `Params` 是 manifest 校验过的生效参数（`ResolveStrategyParams` 的输出）。
type KernelInput struct {
	// Symbol 是本次决策的标的。
	Symbol string
	// Bars 是**截至当前决策点**的 bar 序列（升序，末条 = 当前 bar）。
	Bars []market.MarketBar
	// Params 是生效策略参数（数值化；声明校验已保证类型与范围）。
	Params map[string]float64
}

// KernelDecision 是内核产出的**意图**（目标权重），不是订单。
//
// 权重而不是数量：数量由执行面按风控与价格换算（V-02 要防的正是
// 「研究/模型隔着风控直接下单」）。权重必须落在 [0,1] 且有限。
type KernelDecision struct {
	Symbol       string
	TargetWeight float64
	Reason       string
}

// KernelResult 是一次 Run 的确定性输出。
type KernelResult struct {
	Decisions []KernelDecision
}

// Kernel 是策略内核的纯函数面（I-V03.P1）。
//
// 任何实现（Go 策略适配器 / 进程外内核适配器）都只能经 `Supervise` 执行，
// 因而共享同一棵监督树：同一份 panic 恢复、同一份 nil 判定、同一份错误包装。
type Kernel interface {
	// Name 返回内核名（"go" / "python" 等）。
	Name() string
	// Run 对 `in.Bars` 逐条推进，产出与 bar 一一对应的决策序列。
	Run(in KernelInput) (KernelResult, error)
	// Decide 只在 `in.Bars` 的末条 bar 上决策。
	Decide(in KernelInput) (KernelDecision, error)
}

// DecideFunc 是内核决策的纯函数形状（适配器与测试都用它落地）。
type DecideFunc func(KernelInput) (KernelDecision, error)

// FuncKernel 把纯函数适配成 Kernel，并提供**唯一**的 Run 实现：
// 对第 i 条 bar 只把 `Bars[:i+1]` 交给 Decide。
//
// 这条实现细节是有意的：它让「看不到未来」成为结构性质而不是纪律要求 ——
// 适配器即使想偷看后面的 bar，也拿不到。
type FuncKernel struct {
	name   string
	decide DecideFunc
}

// NewFuncKernel 构造纯函数内核。nil decide = 适配器缺失 ⇒ 错误。
func NewFuncKernel(name string, decide DecideFunc) (*FuncKernel, error) {
	if name == "" {
		return nil, fmt.Errorf("strategy: 内核缺少名称")
	}
	if decide == nil {
		return nil, fmt.Errorf("strategy: 内核 %q 缺少 decide 适配器（nil DecideFunc）", name)
	}
	return &FuncKernel{name: name, decide: decide}, nil
}

// Name 返回内核名。
func (k *FuncKernel) Name() string { return k.name }

// Decide 在当前 bar 上决策（`Bars` 为空 ⇒ 无决策，返回零权重与 nil 错误）。
func (k *FuncKernel) Decide(in KernelInput) (KernelDecision, error) {
	if k == nil || k.decide == nil {
		return KernelDecision{}, fmt.Errorf("strategy: 内核未装配 decide 适配器")
	}
	if len(in.Bars) == 0 {
		return KernelDecision{Symbol: in.Symbol}, nil
	}
	d, err := k.decide(in)
	if err != nil {
		return KernelDecision{}, err
	}
	if d.Symbol == "" {
		d.Symbol = in.Symbol
	}
	return d, nil
}

// Run 逐条推进；第 i 条只看见 `Bars[:i+1]`。
func (k *FuncKernel) Run(in KernelInput) (KernelResult, error) {
	out := KernelResult{Decisions: make([]KernelDecision, 0, len(in.Bars))}
	for i := range in.Bars {
		prefix := in
		prefix.Bars = in.Bars[:i+1]
		d, err := k.Decide(prefix)
		if err != nil {
			return KernelResult{}, fmt.Errorf("strategy: 内核 %s 在第 %d 条 bar 决策失败: %w", k.Name(), i, err)
		}
		out.Decisions = append(out.Decisions, d)
	}
	return out, nil
}

// ErrKernelMissing 表示执行点没有装配内核（必须拒绝启动/运行，而不是默认某个内核）。
var ErrKernelMissing = fmt.Errorf("strategy: 没有装配策略内核")

// Supervise 是内核的**唯一执行入口**（同一棵监督树）。
//
// 监督内容：nil 内核 ⇒ ErrKernelMissing；Run panic ⇒ 转成错误而不是让
// 进程挂掉；错误原样上抛（不吞、不改写判定）。
func Supervise(k Kernel, in KernelInput) (res KernelResult, err error) {
	if k == nil {
		return KernelResult{}, ErrKernelMissing
	}
	defer func() {
		if r := recover(); r != nil {
			res = KernelResult{}
			err = fmt.Errorf("strategy: 内核 %s panic: %v", k.Name(), r)
		}
	}()
	return k.Run(in)
}

package backtest

// V-40.P2（E-V40-1）：回测入口「参数锁定」闸门要用的**实际成本口径**读口。
//
// 为什么需要一个专门的读口，而不是让闸门自己读 config：锁定闸门判的是
// 「声明的锁定值 == 这次 run 实际用的值」，而这两个值必须与留痕同源。
// provenance 记的滑点走 effectiveExecutionCost（执行服务的真实费率），佣金走
// WithDefaults 之后的 config.CommissionRate。闸门若自己另算一套（例如直接读
// 配置原文或硬编码某个默认），就会重演 V-40 施工时发现的缺陷：**同一件事有
// 两个默认值**，闸门比对的与引擎跑的可以各说各话 —— 一份「比对了但比错了」
// 的锁定比没有锁定更糟，它会给出一份看着可复现、实际不可复现的结论。
//
// （V-40 已把默认值收成单一口径：`DefaultSlippageRate == fees.FixedSlippageRate`，
// 且执行服务显式接收 config 的生效值，见 constants.go / engine.go 的注释。）
//
// 零值 Engine（`&backtest.Engine{}`，测试里只用来走错误映射/路由腿）没有
// 装配执行桥：口径退回 config（此时全零）。这里不 panic —— 闸门如实比对 0，
// 「引擎没装配成本口径」这件事就由锁定值自己暴露出来。
func (e *Engine) EffectiveCostCaliber() (slippageRate, commissionRate float64) {
	if e == nil {
		return 0, 0
	}
	if e.executionBridge == nil {
		return e.config.SlippageRate, e.config.CommissionRate
	}
	rate, _ := e.effectiveExecutionCost()
	return rate, e.config.CommissionRate
}

// EffectiveSeed 是本引擎实际使用的随机种子（V-40.P3 执行期口径核对的 seed 读口）。
//
// 与 EffectiveCostCaliber 同源：读 config.Seed。引擎当前没有任何生产路径消费
// RNG（见 NewEngine 注释），所以 seed 只影响留痕与 run_spec_hash，不影响数值；
// 执行期核对据此把 seed 分歧如实归为 unverifiable，不冒充 verified。
func (e *Engine) EffectiveSeed() int64 {
	if e == nil {
		return 0
	}
	return e.config.Seed
}

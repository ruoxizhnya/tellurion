package backtest

// wasm_run_scope.go —— CORE-AI-GEN-WASM-CARRIER C4：按 run 注入 wasm 制品。
//
// 为什么不是引擎级：WithWASMArtifacts 是**装配期**映射（进程启动时定死），
// 而资产服务签发的制品是**请求级**的 —— 同一台 Engine 会被并发 run 共享，
// 把 A 请求的制品写进引擎字段，B 请求就会拿到 A 的策略字节。与 QT-12 的
// run 作用域状态、V3A 的 run 身份同一条教训：单次 run 的输入必须随 ctx。
//
// 为什么放在 pkg/backtest 而不是 contracts：制品含 wasm 字节，只服务引擎
// 与装配层（cmd/analysis），没有跨仓消费者；放进契约会把一次内部接线升级
// 成一次跨仓冻结。

import "context"

type wasmArtifactKey struct{}

// WithWASMArtifact 把本 run 的 wasm 制品绑到 ctx（请求作用域，唯一注入通道）。
//
// 装配层在过资产闸并取回字节后调用。引擎在 newRunContext 里取出，只在
// `Name` 与请求策略一致时采用；不一致由 RunBacktestWithIdentity 入口拒绝。
func WithWASMArtifact(ctx context.Context, a WASMArtifact) context.Context {
	return context.WithValue(ctx, wasmArtifactKey{}, a)
}

// WASMArtifactFrom 取出本 run 的 wasm 制品。
func WASMArtifactFrom(ctx context.Context) (WASMArtifact, bool) {
	a, ok := ctx.Value(wasmArtifactKey{}).(WASMArtifact)
	return a, ok
}

// Package v2 是 V2.0 的跨仓/跨内核 e2e 测试床（设计 §0.2 表 0-2：`e2e/v2`
// 在 W0 建成，W1+ 填充用例）。
//
// W0 的出口判据只有一条：`go test ./e2e/...` 能跑到本包（即使只跑空套件）。
// 因此这里**故意没有任何通过用例** —— 下面的占位用例全部显式 `t.Skip` 并
// 写清 W2 的填充条件。伪造一个「通过」的空用例比不建目录更糟：它会让
// `e2e/v2 -run TestK2RulesParity` 看起来已经是绿的。
package v2

import "testing"

// skipReason 是所有占位用例共用的理由（每条用例在调用处再补一句自己的依赖）。
const skipReason = "W2 填充：本用例依赖事件内核（pkg/event / V-12）与 pkg/state / pkg/feature " +
	"的最小切片；W0 只建目录与空套件，建成前的 E- 一律按设计标「未覆盖」"

// TestK1Bitwise 对应 E-V12-1：同一输入两次事件内核 run 逐位一致。
func TestK1Bitwise(t *testing.T) {
	t.Skip(skipReason + "（K1 骨架：两次 run 逐位比较）")
}

// TestK2RulesParity 对应 E-V12-2：制度对拍表逐条通过。
func TestK2RulesParity(t *testing.T) {
	t.Skip(skipReason + "（K2 制度对拍：T+1 / 涨跌停 / 停牌 / 费用）")
}

// TestStrategyParity 对应 E-V03-2：同一策略在 Go 内核与进程外内核上意图序列一致。
func TestStrategyParity(t *testing.T) {
	t.Skip(skipReason + "（I-V03.P4 同构测试台）")
}

// TestMutationParity 对应 E-V03-3：变异测试只红一边即判定分叉。
func TestMutationParity(t *testing.T) {
	t.Skip(skipReason + "（I-V03.P5 变异测试）")
}

// TestExecutionAutonomy 对应 E-V02-2：控制面停机后执行面自治降仓（不放新风险）。
func TestExecutionAutonomy(t *testing.T) {
	t.Skip(skipReason + "（I-V02.P3 执行面自治：需 pkg/trading 的 risk_cache 与离线策略快照）")
}

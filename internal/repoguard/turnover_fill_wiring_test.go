package repoguard

// V-35.P3：换手记账的**成交侧接线**不能只存在于能力里。
//
// 缺陷现场（2026-12-01）：`turnover.Source.RecordFill` 能力齐了、账本齐了，
// 但没有任何生产调用点 —— `Used` 恒 0，换手门接好之后只会稳定 pass。这条
// 护栏钉的就是「调用点必须真的在装配里」，而不是靠人记得去接。
//
// 两张观测面（各自独立判据，互不掩护）：
//  1. `Engine.SetTurnoverRecorder`：定义只能在 pkg/backtest；**生产调用点只能
//     是装配函数** `AttachTurnoverRecorder`（在 wiring 里），别处新增调用即红。
//  2. `AttachTurnoverRecorder`：**主引擎**（`modules_analysis.go`）与
//     **walk-forward 窗口引擎工厂**（`main.go`）都必须各调用一次 —— 窗口引擎
//     漏接会让每个窗口 run 的换手账一行没有，而这种漏接不会让任何行为用例变红
//     （窗口 run 照样跑完，只是账是空的）。
//
// 破坏验证（2026-12-01 在独立 worktree `../wt-turnover-mut` 实跑）：
//   - 删掉 `cmd/analysis/main.go` 的 `AttachTurnoverRecorder` 调用 → 本用例红
//     （报「白名单条目陈旧 —— 这个文件里已经找不到 AttachTurnoverRecorder」）；
//   - 删掉 `modules_analysis.go` 的同一调用 → 本用例同样红。
// 还原后两处复绿（mutation worktree 的 tracked 文件 `git status` 干净）。
// 判据按「次数」钉死（见 wiring_sites_test.go），多接一处同样会红 —— 这一点
// 未单独构造改坏，只按底座语义成立，如实记在这里。

import "testing"

// turnoverRecorderDefinitions / CallSites：`SetTurnoverRecorder` 的定义与唯一装配调用点。
var turnoverRecorderDefinitions = []wiringRule{
	{
		Path:        "pkg/backtest/turnover_recorder.go",
		Definitions: 1,
		Reason: "`Engine.SetTurnoverRecorder` 的唯一定义处（装配期一次性接线；" +
			"run 内的记账源在 runContext 里按 run 构造，不在这里）",
	},
}

var turnoverRecorderCallSites = []wiringRule{
	{
		Path:  "cmd/analysis/wiring/turnover_recorder.go",
		Calls: 1,
		Reason: "唯一装配调用点：AttachTurnoverRecorder 里 engine.SetTurnoverRecorder(...) —— " +
			"接线参数（部署键 risk.turnover.daily_fraction / 账本端口）只在装配层解析",
	},
}

// attachTurnoverDefinitions / CallSites：装配函数本身，以及两处必须存在的调用。
var attachTurnoverDefinitions = []wiringRule{
	{
		Path:        "cmd/analysis/wiring/turnover_recorder.go",
		Definitions: 1,
		Reason:      "`AttachTurnoverRecorder` 的唯一定义处（部署键解析 + 拒绝无端口装配）",
	},
}

var attachTurnoverCallSites = []wiringRule{
	{
		Path:  "cmd/analysis/wiring/modules_analysis.go",
		Calls: 1,
		Reason: "主引擎装配（同步回测 / 研究路径）：漏掉这里，主引擎的成交不会记账 —— " +
			"而 run 照样跑完，只是账是空的",
	},
	{
		Path:  "cmd/analysis/main.go",
		Calls: 1,
		Reason: "walk-forward 窗口引擎工厂（`newEngine`）：窗口 run 也是真实回测成交；" +
			"漏接的表现同样是「跑完了但换手账一行没有」，不会有别的用例变红",
	},
}

func TestTurnoverRecorderWiringSites(t *testing.T) {
	assertWiringSites(t, "SetTurnoverRecorder", turnoverRecorderDefinitions, turnoverRecorderCallSites,
		"接换手记账只能经 `AttachTurnoverRecorder`（cmd/analysis/wiring），不允许在业务代码里散落接线；"+
			"删掉装配调用请同步删表并写清为什么不再记成交")
}

func TestAttachTurnoverRecorderWiringSites(t *testing.T) {
	assertWiringSites(t, "AttachTurnoverRecorder", attachTurnoverDefinitions, attachTurnoverCallSites,
		"主引擎与 walk-forward 窗口引擎都必须装配换手记账（两处，各一次）；"+
			"窗口工厂漏接不会让行为用例变红，只会让窗口 run 的换手账静默为空")
}

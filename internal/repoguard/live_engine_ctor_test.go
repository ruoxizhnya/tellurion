package repoguard

// RISK-V35-COOLDOWN-UNWIRED 的守卫面（V-35 收口）。
//
// 事实：`NewLiveEngine` 构造出来的引擎**不接冷却判据** —— 止损按旧口径「任何一笔都
// 冷却」，且只在内存里（不落库、重启即丢），并通过 onError 报一次「未经判据」。
// 生产入口 `NewWiredLiveEngine` 把状态机、落库、重启恢复、权益口径绑成一件事。
//
// 所以生产代码（非 `_test.go`）直接调 `NewLiveEngine(` 就是在绕过冷却。这条守卫
// 把那句话变成可机械执行的判据：出现第二个调用点，必须回来回答「它接冷却了吗」。

import (
	"testing"
)

func TestLiveEngineOnlyBuiltThroughWiredConstructor(t *testing.T) {
	t.Parallel()

	root := repoRoot(t)
	sites, scanned := scanIdentSites(t, root, "NewLiveEngine")
	if scanned == 0 {
		t.Fatal("没扫到任何 Go 文件 —— 守卫本身失效（空扫不算通过）")
	}

	const definitionPath = "pkg/trading/engine.go"
	const wiredPath = "pkg/trading/live_cooldown.go"

	def, ok := sites[definitionPath]
	if !ok || len(def.DefinitionLines) != 1 {
		t.Fatalf("`NewLiveEngine` 的定义必须恰好一处且在 %s，实际：%+v", definitionPath, def)
	}

	for path, site := range sites {
		if len(site.CallLines) == 0 {
			continue
		}
		if path == wiredPath {
			// 唯一允许的调用点：生产构造入口自己。它补的正是冷却判据
			// （store 必填 → 落库、Restore → 重启不解冻、Equity 必填 → bps 有分母）。
			continue
		}
		t.Fatalf("%s:%v 直接调用了 `NewLiveEngine` —— 生产代码必须走 `NewWiredLiveEngine`。"+
			"直接构造的引擎不接冷却判据：止损会退回「任何一笔都冷却」，且状态只在内存里（重启即丢）、"+
			"启动后会报「未经判据」。确有必要请在本守卫里显式豁免并写清「冷却怎么接」。",
			path, site.CallLines)
	}
}

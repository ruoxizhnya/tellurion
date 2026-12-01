package repoguard

// 结构护栏：引擎装配必须带 `marketdata.Router`（QT-64）。
//
// 为什么需要它：`Engine.SetRouter` 在 QT-64 之前零生产调用点，D6 日内
// 预热在所有回测路径上静默不生效 —— 代码在、测试绿、策略却拿不到分钟
// 快照，且没有任何一层报错。接线本身很容易在后续重构里被「顺手删掉」
// （它不参与编译期契约，删了照样 build），所以用一条机械判据钉住：
//
//  1. 进程内唯一的 Router 由 `cmd/analysis/wiring.NewMarketDataRouter` 构造
//     （复用 store 池，不新开池）；
//  2. 主引擎（`cmd/analysis/wiring/modules_analysis.go`）与 walk-forward 窗口
//     工厂（`cmd/analysis/main.go`）都经 `AttachMarketDataRouter` 这
//     **同一个装配函数**接线；
//  3. `SetRouter` 的**定义表**与**允许的调用点表**分开，且按次数钉死 ——
//     定义之外多一处调用（第二真相）即红，条目失效也红。
//
// 为什么第 3 条不再是一张「允许出现 `SetRouter(` 的文件」白名单：那张表把
// `pkg/backtest/options.go`（只调用、不定义）与 `intraday.go`（只定义）混在
// 一起，判据只问「文件在不在表里」。于是往 `options.go` 里再加一处接线调用
// 看不见 —— 而那正是最可能的接线点（选项即装配）。2026-12-01 门禁专项把它
// 拆成两张表，并把 `options.go` 的允许量钉成「调用 1 处」。
//
// 破坏验证（QT-64 施工时实跑，2026-12-01 复跑）：删掉 modules_analysis.go 的
// AttachMarketDataRouter 调用 → 本测试红；在 cmd/analysis 里另写一处
// `eng.SetRouter(...)` → 本测试红；往 `pkg/backtest/options.go` 加第二处调用
// → 本测试红；逐字节还原后绿。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"tellurion/pkg/testutil/scan"
)

// routerDefinitions 是 `SetRouter` 的**定义表**。
var routerDefinitions = []wiringRule{
	{
		Path:        "pkg/backtest/intraday.go",
		Definitions: 1,
		Reason:      "Engine 侧的 SetRouter 定义（D6 日内预热的注入点）",
	},
}

// routerCallSites 是**允许的调用点**表：谁可以调用这个 setter。
//
// 只有两处：选项转发（`WithRouter`）与唯一装配函数（`AttachMarketDataRouter`）。
// 任何第三处直连 SetRouter 都是第二条装配真相 —— 必须回来改本护栏，而不是绕过。
var routerCallSites = []wiringRule{
	{
		Path:  "pkg/backtest/options.go",
		Calls: 1,
		Reason: "WithRouter 选项把 Router 转发给引擎 setter（选项即装配，" +
			"只允许这一处转发；再加一处就是第二真相）",
	},
	{
		Path:  "cmd/analysis/wiring/marketdata_wiring.go",
		Calls: 2,
		Reason: "唯一装配函数 AttachMarketDataRouter —— nil 与真 Router 两条分支" +
			"（主引擎与 walk-forward 窗口引擎共用同一个函数）",
	},
}

// TestEngineAssemblyCarriesMarketDataRouter 钉住三个装配点与唯一构造点。
func TestEngineAssemblyCarriesMarketDataRouter(t *testing.T) {
	t.Parallel()

	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(scan.RepoRoot(t), filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", rel, err)
		}
		return string(raw)
	}

	// ① 唯一构造点：复用 store 的连接池，不新开池。
	wiring := read("cmd/analysis/wiring/marketdata_wiring.go")
	assert.Contains(t, wiring, "func NewMarketDataRouter(",
		"进程内唯一的 Router 构造点必须留在 cmd/analysis/wiring/marketdata_wiring.go（QT-50 ① 后装配属应用层）")
	assert.Contains(t, wiring, "marketdata.NewRouter(store.DB())",
		"Router 必须复用 store 的连接池（一个进程一个池，不新开池）")

	// ② 主引擎装配带 Router：strategy-runtime 的 Init 经同一装配函数接线。
	modules := read("cmd/analysis/wiring/modules_analysis.go")
	assert.Contains(t, modules, "AttachMarketDataRouter(engine, d.Router, m.logger)",
		"主引擎装配丢了 Router 接线 —— D6 日内预热会静默不生效（QT-64）")

	// ③ walk-forward 窗口工厂带 Router：同一个实例、同一个装配函数。
	mainSrc := read("cmd/analysis/main.go")
	assert.Contains(t, mainSrc, "wiring.AttachMarketDataRouter(eng, ak.Wiring.Router, logger)",
		"walk-forward 窗口引擎丢了 Router 接线 —— 窗口内的 IntradayAware 策略会静默无数据（QT-64）")

	// ④ 构造点确实喂给了内核模块（Router 实例只有一份）。
	kernelWiring := read("cmd/analysis/kernel_wiring.go")
	assert.Contains(t, kernelWiring, "wiring.NewMarketDataRouter(store)",
		"cmd/analysis 必须经 NewMarketDataRouter 构造 Router（复用 store 池）")
	assert.Contains(t, kernelWiring, "Router:     mdRouter",
		"构造出的 Router 必须传给 wiring.StrategyRuntimeDeps.Router（主引擎拿它）")

	// ⑤ 定义与调用点：两张表 + 次数钉死 + stale 自检。
	assertWiringSites(t, "SetRouter", routerDefinitions, routerCallSites,
		"接线必须经 cmd/analysis/wiring.AttachMarketDataRouter，否则会有第二条装配真相（QT-64 ③-②）")
}

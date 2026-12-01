package main

// CORE-V2-P1A-REPLAY-BITWISE（v2 目标 §6 P1a②，ODR-075 D2）：
// 「同一份冻结输入跑两次，结果逐位一致」的整链证据。
//
// ─── 这条用例在证明什么 ────────────────────────────────────────────
// 已有的证据只到「同参 ⇒ 同 hash」（pkg/backtest/provenance_test.go）与
// 「Go 内置核 vs WASM 核逐位一致」。前者不断言**结果面**：hash 相等只说明
// 输入被规范化得一样，说明不了日循环里没有 map 迭代顺序、时间戳或随机源
// 漏进成交与净值。P1a 转正的判据恰恰是后者，所以这里用真实引擎跑两次，
// 对成交、净值序列与关键指标做规范化序列化后比 sha256。
//
// ─── 为什么是常态跑（不再用 V2_REPLAY_IT 开关）───
// 早先按台账 ⑤-① 写成 opt-in（未设开关即 SKIP）——但「SKIP 不算绿」意味着
// 没人设开关时这条不变式根本没人守，而实测成本只有 0.05 秒（两轮基线 + 三条
// 破坏验证各一次小回测）。因此与 P1c / P1a③ 一致改成常态跑，进 CI 的
// `go test ./...` 步骤；需要临时排除时用 `-run` 选择器，而不是焊一个静默放行的开关。
//
// ─── 摘要把什么算进「结果」───
// 成交 (symbol, direction, quantity, price, timestamp[RFC3339Nano]，按结果
// 顺序) + 净值 (date, total_value) + 关键指标。刻意**不含**：
//   - Trade.ID：tracker 用 uuid.New() 生成（pkg/backtest/tracker/tracker.go），
//     它是标识而不是结果内容；每 run 换一个正是设计要求，把它算进摘要会让
//     这条用例永远红，而不是抓到真正的不确定性。
//   - response.ID / StartedAt / CompletedAt：run 的自增/随机 id 与开始时刻，
//     台账 ③-② 明写摘要不得依赖它们。
// 浮点一律 17 位有效数字（float64 的完整往返精度），不用 %.2f —— 四舍五入
// 会把「第 13 位起的差异」抹平，而「逐位一致」不允许格式化掩盖差异。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/fees"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/persistence"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
	"tellurion/pkg/strategy/expression"
)

const (
	p1aReplaySymbolA = "600000.SH"
	p1aReplaySymbolB = "600001.SH"
	p1aReplaySymbolC = "600002.SH"

	p1aReplayStart = "2024-01-02"

	// 基线区间 60 个交易日；夹具给 61 天，好让「区间多一天」的破坏验证用的是
	// 一根**真实存在**的 K 线，而不是一个日历里没有数据支撑的日期串 ——
	// 否则那条验证证明的是「多写了一个字符串」，不是「多了一天观测」。
	p1aReplayDays        = 60
	p1aReplayFixtureDays = p1aReplayDays + 1

	p1aReplaySeedBase  = int64(42)
	p1aReplaySeedBreak = int64(1)

	p1aReplayInitialCapital = 1_000_000.0
	p1aReplayRiskFreeRate   = 0.03

	// 期望的 hash 长度（sha256 十六进制），顺带钉住「不是空串」。
	p1aReplayHashLen = 64

	// 默认路径用例的票池规模：必须 > MaxOpenPositions(20)，否则平手截断那条
	// 非确定性路径根本不会被走到，用例就是假绿。
	p1aReplayTiePoolSize = 30
)

// p1aReplaySpec 是「一份冻结输入」：票池、区间与 seed（初始资金等其余输入
// 由常量固定）。破坏验证只改其中一个字段，其余原样 —— 这样「变的是哪一项」
// 才是可归因的。
type p1aReplaySpec struct {
	pool       []string
	start, end string
	seed       int64
	// seedUnset 表示「默认路径」：构造引擎时**不写** Seed 字段。
	// 这条路径曾经在 Seed == 0 时退回 time.Now() 播种，是本次订正的正题。
	seedUnset bool
}

// p1aReplayObs 是一次 run 的可断言产物。
type p1aReplayObs struct {
	runID               string
	runSpecHash         string
	datasetSnapshotHash string
	engineVersion       string
	seed                int64
	digest              string // sha256(canonical)，测试自己算的结果摘要
	canonical           string // 摘要原文，用于在不等时定位第一处差异
	trades              int
	end                 string // 本次 run 的区间末，破坏验证用它自证「确实改了」
}

func TestP1A_ReplayBitwiseIdentical(t *testing.T) {
	t.Parallel()

	spec := p1aReplayBaseSpec()

	// 策略只注册一次、名字固定：注册表是全局的，每次 run 换一个名字会让
	// strategy_ref_input 进 run_spec_hash，两次基线 run 的 hash 就会因为
	// 脚手架而不同 —— 那样比的是测试自己的命名，不是引擎的确定性。
	strategyName := p1aReplayRegisterProbe(t)

	// 两次 run：各自新建 provider 与 engine，不共享任何 run 级状态
	// （台账 ③-①：内存复用会掩盖不确定性）。
	runA := p1aReplayRun(t, spec, strategyName)
	runB := p1aReplayRun(t, spec, strategyName)

	// 「两次空跑相等」不算逐位一致（台账 ④ 明写）。先钉住两次都真的成交了：
	// 0 成交的 run 在引擎里本来就会被判 invalid，但即使将来口径变了，
	// 这条断言也不允许「两份空结果字节相同」冒充证据。
	require.Greater(t, runA.trades, 0,
		"第一次 run 没有任何成交 —— 两份空结果的「相等」是空话，必须先让夹具真的成交")
	require.Greater(t, runB.trades, 0, "第二次 run 没有任何成交 —— 同上")
	require.Equal(t, runA.trades, runB.trades, "同输入两次 run 的成交笔数必须先相等")

	// 三 hash 六元组 + result_digest：这是「同一份冻结输入」的可机械判定形式。
	p1aReplayAssertIdentical(t, runA, runB, "同输入重放")

	// 证据行：台账 ⑤-① 要求输出两次的 result_digest 与三 hash 六元组。
	evidence := fmt.Sprintf(
		"p1a_replay_evidence run_a=%s run_b=%s trades_a=%d trades_b=%d seed=%d "+
			"run_spec_hash_a=%s run_spec_hash_b=%s "+
			"dataset_snapshot_hash_a=%s dataset_snapshot_hash_b=%s "+
			"engine_version_a=%s engine_version_b=%s "+
			"result_digest_a=%s result_digest_b=%s",
		runA.runID, runB.runID, runA.trades, runB.trades, runA.seed,
		runA.runSpecHash, runB.runSpecHash,
		runA.datasetSnapshotHash, runB.datasetSnapshotHash,
		runA.engineVersion, runB.engineVersion,
		runA.digest, runB.digest)
	t.Logf("%s", evidence)
	require.NotEmpty(t, evidence, "证据行不能为空")

	// ─── 破坏验证：三条各自必须「变得不等」 ────────────────────────────
	// 写在用例里而不是靠人工改代码演示：红/绿证明必须能随用例复跑，
	// 否则「破坏验证」只是一次性的说法，不是可复核的事实。

	t.Run("破坏验证a-seed改为1", func(t *testing.T) {
		changed := spec
		changed.seed = p1aReplaySeedBreak
		got := p1aReplayRun(t, changed, strategyName)

		require.NotEqual(t, runA.seed, got.seed, "夹具没换掉 seed，这条验证无效")
		// seed 是 RunSpecInput 的显式分量：它必须直接改变 run_spec_hash。
		// 引擎今天不用 RNG 撮合，所以 result_digest 可能不变 —— 台账 ⑤-②
		// 的判据是「hash 变 且/或 digest 不等」，两条各钉一次。
		assert.NotEqual(t, runA.runSpecHash, got.runSpecHash,
			"seed 改了但 run_spec_hash 没变 —— seed 没进 run 身份，两次不同 seed 的 run 会共享同一个身份")
		// 引擎当前没有随机撮合环节：seed 只进身份，不进数值。把这条口径钉成
		// 断言而不是注释 —— 将来真引入随机成分时它会立刻红，提醒同步订正台账
		// 与 SPEC「随机性只来自显式 seed」那一节，而不是让口径悄悄失效。
		assert.Equal(t, runA.digest, got.digest,
			"只改 seed 就改变了结果面 —— 引擎已引入随机成分，SPEC 的「seed 仅身份位」口径需要同步订正")
		p1aReplayExpectDivergence(t, runA, got, "seed 改为 1")
	})

	t.Run("破坏验证b-区间多一天", func(t *testing.T) {
		days := p1aReplayTradingDays()
		changed := spec
		// 区间末多一个**真实存在的**交易日（夹具给了 61 天，基线只跑到第 60 天）。
		changed.end = days[p1aReplayDays].Format("2006-01-02")
		got := p1aReplayRun(t, changed, strategyName)

		require.NotEqual(t, runA.end, got.end, "夹具没把区间末推后，这条验证无效")
		// 区间是 dataset 身份（DateRange.Window + Calendar）与 run 身份
		// （Start/End）的直接分量，两处都必须动。
		assert.NotEqual(t, runA.datasetSnapshotHash, got.datasetSnapshotHash,
			"区间多一天但 dataset_snapshot_hash 没变 —— 同一 hash 会指向两段不同区间")
		assert.NotEqual(t, runA.runSpecHash, got.runSpecHash,
			"区间多一天但 run_spec_hash 没变 —— 区间没进 run 身份")
		p1aReplayExpectDivergence(t, runA, got, "区间多一天")
	})

	t.Run("破坏验证c-票池少一只", func(t *testing.T) {
		changed := spec
		changed.pool = []string{p1aReplaySymbolA, p1aReplaySymbolB}
		got := p1aReplayRun(t, changed, strategyName)

		// 票池进的是 RunUniverse（排序去重的稳定超集），两份身份都直接依赖它。
		assert.NotEqual(t, runA.datasetSnapshotHash, got.datasetSnapshotHash,
			"票池少一只但 dataset_snapshot_hash 没变 —— 数据集身份覆盖不到票池")
		assert.NotEqual(t, runA.runSpecHash, got.runSpecHash,
			"票池少一只但 run_spec_hash 没变 —— 票池没进 run 身份")
		p1aReplayExpectDivergence(t, runA, got, "票池少一只")
	})
}

// TestP1A_ReplayBitwiseIdentical_DefaultSeed 是「默认路径（不带 seed）」的整链证据。
//
// ─── 为什么必须单独补这一条 ────────────────────────────────────────
// 上面那条基线用例显式配了 seed，而且探测策略只会发 3 只票的信号 —— 它证明的是
// 「显式 seed + 小票池」下的确定性，**不构成默认路径的可复现性证据**，更不能
// 免责表达式策略里那条真实的非确定性：
//
//	2026-11-30 真栈实测：同一请求（expression_template、lookback=8、312 只票池、
//	2024-06-03..06-28）连跑两次，成交 114 vs 108、Sharpe -9.73 vs -9.56，
//	差异从第 1 个交易日就出现 —— 两次都买满 20 只，但名单不同。
//	根因：pkg/strategy/expression/risk.go 在超过 MaxOpenPositions 时先按 map 遍历
//	序灌 entries，再按 weight 单键排序（sort.Slice 不稳定）；默认表达式
//	`cs_rank(close) > 0.8` 让所有通过的票拿到同一个 strength，等权后 weight 完全
//	相同 ⇒ top-20 的取舍每次不同。seed 与它无关：引擎里没有任何随机撮合环节，
//	没有任何生产路径消费 RNG()。
//
// 因此这条用例刻意走到那条路径上：30 只票对同一条恒真表达式**全部**通过、
// 等权 sizing，30 > MaxOpenPositions(20) ⇒ 平手截断必被触发。三连跑必须逐位
// 相同；退回 map 序 / 去掉平手裁决时它立刻变红。
func TestP1A_ReplayBitwiseIdentical_DefaultSeed(t *testing.T) {
	t.Parallel()

	strategyName := p1aReplayRegisterTopNTieProbe(t)

	days := p1aReplayTradingDays()
	pool := make([]string, 0, p1aReplayTiePoolSize)
	for i := 0; i < p1aReplayTiePoolSize; i++ {
		pool = append(pool, fmt.Sprintf("6001%02d.SH", i))
	}
	spec := p1aReplaySpec{
		pool:      pool,
		start:     days[0].Format("2006-01-02"),
		end:       days[p1aReplayDays-1].Format("2006-01-02"),
		seedUnset: true,
	}

	const runs = 3
	obs := make([]p1aReplayObs, 0, runs)
	for i := 0; i < runs; i++ {
		obs = append(obs, p1aReplayRun(t, spec, strategyName))
	}

	// 空跑不算证据：没有成交就没有「结果」可比。
	for i, o := range obs {
		require.Greater(t, o.trades, 0, "第 %d 次 run 没有任何成交 —— 空结果相等是空话", i)
	}
	// 默认路径必须落成「固定种子 0」，而不是墙钟播种的副产品。
	for i, o := range obs {
		require.EqualValues(t, 0, o.seed, "第 %d 次 run 的 provenance.seed 不是 0 —— 默认路径没有固定种子", i)
	}

	for i := 1; i < runs; i++ {
		p1aReplayAssertIdentical(t, obs[0], obs[i], fmt.Sprintf("默认路径第 %d 次重放", i+1))
		assert.Equal(t, obs[0].trades, obs[i].trades,
			"默认路径第 %d 次重放的成交笔数不同（%d vs %d）", i+1, obs[0].trades, obs[i].trades)
	}

	t.Logf("default_seed_replay_evidence runs=%d trades=%d seed=%d "+
		"run_spec_hash=%s dataset_snapshot_hash=%s result_digest=%s",
		runs, obs[0].trades, obs[0].seed,
		obs[0].runSpecHash, obs[0].datasetSnapshotHash, obs[0].digest)
}

// ─── run ──────────────────────────────────────────────────────────────
// p1aReplayRun 用**全新**的 provider + engine 跑一次真实回测。
//
// 三种「新」都是刻意的：
//   - 新 provider / engine：run 级缓存、RNG 状态、state store 不跨 run 残留，
//     避免内存复用掩盖不确定性（台账 ③-①）；
//   - 新造夹具数据：引擎若就地改写输入行情，第二次 run 的输入就与第一次不同，
//     result_digest 会把这种「测试夹具被污染」抓出来，而不是被复用悄悄中和；
//   - 新 provenance 捕获器：每个 run 独立留痕，三 hash 各算各的。
func p1aReplayRun(t *testing.T, spec p1aReplaySpec, strategyName string) p1aReplayObs {
	t.Helper()

	prov := marketdata.NewInMemoryProvider()
	prov.SetTradingDays(p1aReplayTradingDays())

	// 行情只经 provider 供给（不预填引擎的内存缓存），让「取数 → 日循环」
	// 这段生产路径完整走一遍 —— 缓存命中会把取数侧的顺序问题藏起来。
	for i, sym := range spec.pool {
		prov.LoadOHLCV(sym, p1aReplayBars(sym, float64(i)))
	}

	capture := &p1aReplayProvenanceCapture{}
	cfg := backtest.Config{
		InitialCapital: p1aReplayInitialCapital,
		CommissionRate: fees.DefaultCommissionRate,
		SlippageRate:   fees.DefaultSlippageRate,
		RiskFreeRate:   ptrF64(p1aReplayRiskFreeRate),
	}
	if !spec.seedUnset {
		cfg.Seed = spec.seed
	}
	eng, err := backtest.NewEngineWithOptions(
		cfg,
		prov,
		backtest.WithLogger(zerolog.Nop()),
		backtest.WithRunProvenanceWriter(capture),
		// 引擎要求每次写 provenance 的 run 带规则身份（E-V44-3）；
		// 这里只要稳定值，规则内容不是本用例的判据。
		backtest.WithRiskRulesProvider(p1aReplayRiskRulesProvider{}),
	)
	require.NoError(t, err, "构造引擎失败")

	// 进程内风控必须显式装配：没有 RiskManager 引擎按 fail-closed 拒绝运行，
	// 结果是 0 成交，而失败原因看起来像是「夹具没信号」。
	rm, err := risk.NewRiskManager(risk.BuiltinPolicy().Config, zerolog.Nop())
	require.NoError(t, err, "构造风控管理器失败")
	eng.SetRiskManager(rm)

	resp, err := eng.RunBacktest(context.Background(), backtest.BacktestRequest{
		Strategy:       strategyName,
		StockPool:      spec.pool,
		StartDate:      spec.start,
		EndDate:        spec.end,
		InitialCapital: p1aReplayInitialCapital,
		RiskFreeRate:   ptrF64(p1aReplayRiskFreeRate),
	})
	require.NoError(t, err, "回测失败（%s .. %s, seed=%d）", spec.start, spec.end, spec.seed)
	require.NotNil(t, resp)
	require.Equal(t, backtest.StatusCompleted, resp.Status,
		"回测没跑成 completed（status=%s invalid_reasons=%v err=%s）—— 确定性只能建立在一次真实观测上",
		resp.Status, resp.InvalidReasons, resp.Error)

	// 留痕是生产路径写的（recordRunProvenance），不是测试自己再算一遍：
	// 断言「引擎记下的身份」与「引擎跑出的结果」是同一份事实。
	rec := capture.single(t)

	canonical := p1aReplayCanonicalResult(resp)
	return p1aReplayObs{
		runID:               resp.ID,
		runSpecHash:         rec.RunSpecHash,
		datasetSnapshotHash: rec.DatasetSnapshotHash,
		engineVersion:       rec.EngineVersion,
		seed:                rec.Seed,
		digest:              p1aReplayDigest(canonical),
		canonical:           canonical,
		trades:              len(resp.Trades),
		end:                 spec.end,
	}
}

// ─── 断言 ─────────────────────────────────────────────────────────────

// p1aReplayAssertIdentical 断言两次 run 是「同输入 ⇒ 同结果」。
func p1aReplayAssertIdentical(t *testing.T, a, b p1aReplayObs, stage string) {
	t.Helper()

	// 两条独立执行才有「相等」可言：复用同一份结果（或同一个 runID）会让
	// 这条用例变成恒真，台账 ④ 的「不把两次都失败当成通过」是同一条纪律。
	require.NotEqual(t, a.runID, b.runID,
		"%s：两次 run 的 id 相同 —— 这不是两次独立执行，逐位相等就无从谈起", stage)

	assert.Equal(t, a.seed, b.seed, "%s：seed 不等", stage)

	require.Len(t, a.runSpecHash, p1aReplayHashLen, "%s：run_spec_hash 不是 sha256 十六进制", stage)
	require.Len(t, b.runSpecHash, p1aReplayHashLen, "%s：run_spec_hash 不是 sha256 十六进制", stage)
	require.Len(t, a.datasetSnapshotHash, p1aReplayHashLen, "%s：dataset_snapshot_hash 不是 sha256 十六进制", stage)
	require.Len(t, b.datasetSnapshotHash, p1aReplayHashLen, "%s：dataset_snapshot_hash 不是 sha256 十六进制", stage)
	require.NotEmpty(t, a.engineVersion, "%s：engine_version 为空 —— 无法把结果钉到某个执行核上", stage)

	// engine_version 这一维的**覆盖状态**必须显式打印，不许拿平凡相等当证明：
	// 测试二进制默认不带 vcs.revision，engineVersion() 退回 "devel"，两次 run 的
	// 标签必然相等 —— 那说明不了任何事。构建时用
	// `-ldflags "-X tellurion/pkg/backtest.versionOverride=$(git rev-parse HEAD)"`
	// 注入后，这一维才是真值（CI 与 Makefile 的 test 目标都已带该参数）。
	if a.engineVersion == "devel" || a.engineVersion == "unknown" {
		t.Logf("%s：engine_version 维度**未覆盖**（标签退化=%q，两次 run 相等是平凡成立）—— "+
			"要覆盖请带 -ldflags -X tellurion/pkg/backtest.versionOverride=<commit>；"+
			"派生规则本身由 pkg/backtest 的 TestEngineVersion_DerivationMatchesBuildInfo 与 "+
			"TestEngineVersion_DrivesRunSpecHash 守", stage, a.engineVersion)
	} else {
		t.Logf("%s：engine_version 维度已覆盖（钉到构建标签 %q）", stage, a.engineVersion)
	}

	assert.Equal(t, a.runSpecHash, b.runSpecHash,
		"%s：run_spec_hash 不等（runA=%s runB=%s）—— 同一份冻结输入没有得到同一份 run 身份",
		stage, a.runSpecHash, b.runSpecHash)
	assert.Equal(t, a.datasetSnapshotHash, b.datasetSnapshotHash,
		"%s：dataset_snapshot_hash 不等（runA=%s runB=%s）—— 每次 run 看到的数据集不一致",
		stage, a.datasetSnapshotHash, b.datasetSnapshotHash)
	assert.Equal(t, a.engineVersion, b.engineVersion,
		"%s：engine_version 不等（runA=%s runB=%s）", stage, a.engineVersion, b.engineVersion)

	if a.digest != b.digest {
		// 不等时点名第一处差异的**原始行**：确定性缺陷的价值全在「哪个字段漂了」，
		// 只报两个 sha256 会让人从零开始复现。
		t.Errorf("%s：result_digest 不等（runA=%s runB=%s）—— 第一处差异：%s",
			stage, a.digest, b.digest, p1aReplayFirstDiff(a.canonical, b.canonical))
	}
}

// p1aReplayExpectDivergence 断言「这一对 run 不是完全相等」，并把真的动了的
// 面记进证据行。
//
// 判据写成「三 hash 与 result_digest 不能同时相等」，而不是指定必须哪一项变：
// 不同分量的作用面本来就不同（seed 只进 run 身份，行情变动才进结果面），
// 把「必须变哪一项」写死会让验证比事实更窄。
func p1aReplayExpectDivergence(t *testing.T, base, changed p1aReplayObs, why string) {
	t.Helper()

	moved := make([]string, 0, 4)
	if base.runSpecHash != changed.runSpecHash {
		moved = append(moved, "run_spec_hash")
	}
	if base.datasetSnapshotHash != changed.datasetSnapshotHash {
		moved = append(moved, "dataset_snapshot_hash")
	}
	if base.engineVersion != changed.engineVersion {
		moved = append(moved, "engine_version")
	}
	if base.digest != changed.digest {
		moved = append(moved, "result_digest")
	}

	t.Logf("divergence_evidence case=%s moved=%v trades=%d→%d", why, moved, base.trades, changed.trades)
	require.NotEmpty(t, moved,
		"%s：三 hash 与 result_digest 全都没变 —— 这次改动没有打中任何身份或结果面，破坏验证是空转", why)
}

// p1aReplayFirstDiff 返回两段 canonical 文本的第一处差异（行号 + 两侧原文）。
func p1aReplayFirstDiff(a, b string) string {
	linesA := strings.Split(a, "\n")
	linesB := strings.Split(b, "\n")
	common := min(len(linesA), len(linesB))
	for i := 0; i < common; i++ {
		if linesA[i] != linesB[i] {
			return fmt.Sprintf("第 %d 行 runA=%q runB=%q", i+1, linesA[i], linesB[i])
		}
	}
	if len(linesA) != len(linesB) {
		return fmt.Sprintf("行数不同 runA=%d runB=%d（差异从第 %d 行开始）", len(linesA), len(linesB), common+1)
	}
	return "（规范化文本完全相同，但 sha256 不同 —— 摘要函数本身有问题）"
}

// ─── 规范化序列化 ──────────────────────────────────────────────────────

// p1aReplayCanonicalResult 把一次 run 的**确定性结果面**折成 canonical 文本。
//
// 口径（台账 ③-②）：键序固定、浮点格式固定、不含时间戳 / 随机 id / 指针地址。
// 成交按引擎产出的顺序逐条记录 —— 这里**不排序**：如果引擎的成交顺序会随
// map 迭代漂移，那就是真正的确定性缺陷，排序只会把它藏起来。
func p1aReplayCanonicalResult(resp *backtest.BacktestResponse) string {
	var b strings.Builder

	fmt.Fprintf(&b, "trades=%d\n", len(resp.Trades))
	for _, tr := range resp.Trades {
		fmt.Fprintf(&b, "trade|%s|%s|%s|%s|%s\n",
			tr.Symbol, tr.Direction,
			p1aReplayFloat(tr.Quantity), p1aReplayFloat(tr.Price),
			tr.Timestamp.Format(time.RFC3339Nano))
	}

	fmt.Fprintf(&b, "portfolio_values=%d\n", len(resp.PortfolioValues))
	for _, pv := range resp.PortfolioValues {
		fmt.Fprintf(&b, "pv|%s|%s\n", pv.Date.Format("2006-01-02"), p1aReplayFloat(pv.TotalValue))
	}

	fmt.Fprintf(&b, "metrics|total_return=%s|annual_return=%s|sharpe=%s|sortino=%s|"+
		"max_drawdown=%s|max_drawdown_date=%s|win_rate=%s|total_trades=%d|"+
		"win_trades=%d|lose_trades=%d|avg_holding_days=%s|calmar=%s\n",
		p1aReplayFloat(resp.TotalReturn),
		p1aReplayFloat(resp.AnnualReturn),
		p1aReplayFloat(resp.SharpeRatio),
		p1aReplayFloat(resp.SortinoRatio),
		p1aReplayFloat(resp.MaxDrawdown),
		resp.MaxDrawdownDate,
		p1aReplayFloat(resp.WinRate),
		resp.TotalTrades,
		resp.WinTrades,
		resp.LoseTrades,
		p1aReplayFloat(resp.AvgHoldingDays),
		p1aReplayFloat(resp.CalmarRatio))

	return b.String()
}

// p1aReplayFloat 用 17 位有效数字格式化浮点。
//
// 17 是 float64 的最短无损往返位数：同一份比特一定给出同一个字符串，
// 不同比特也一定给出不同字符串。%.2f / %.6f 这类固定小数位会把尾差抹平，
// 那与「逐位一致」的判据相反。
func p1aReplayFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', 17, 64)
}

// p1aReplayDigest 是摘要本身：sha256(canonical)。
func p1aReplayDigest(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// ─── provenance 捕获 ──────────────────────────────────────────────────

// p1aReplayRiskRulesProvider 给重放用例一个稳定的规则身份。
type p1aReplayRiskRulesProvider struct{}

func (p1aReplayRiskRulesProvider) ResolveRiskRulesHash(context.Context, string) (string, error) {
	return strings.Repeat("a", 64), nil
}

// p1aReplayProvenanceCapture 是 RunProvenanceWriter 的替身：只接收引擎写下的
// 那份输入身份，不改写、不补齐 —— 三 hash 必须是**生产路径算出来的**。
type p1aReplayProvenanceCapture struct {
	mu   sync.Mutex
	recs []persistence.RunProvenanceRecord
}

func (c *p1aReplayProvenanceCapture) SaveRunProvenance(_ context.Context, rec *persistence.RunProvenanceRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recs = append(c.recs, *rec)
	return nil
}

// single 要求一次 run 恰好写一次留痕并返回它。
//
// 「恰好一次」是语义要求而不是洁癖：写两次意味着同一次 run 有两个身份，
// 「同 hash ⇒ 同结果」的推理链当场断掉。
func (c *p1aReplayProvenanceCapture) single(t *testing.T) persistence.RunProvenanceRecord {
	t.Helper()

	c.mu.Lock()
	defer c.mu.Unlock()

	require.Len(t, c.recs, 1, "一次 run 必须恰好写一次 provenance")
	return c.recs[0]
}

// ─── 夹具 ─────────────────────────────────────────────────────────────

// p1aReplayTradingDays 是夹具的交易日轴。
//
// 用连续自然日而不是真实日历：本用例的因变量是「同一输入两次是否同结果」，
// 不是节假日口径；日历一确定，引擎的首尾覆盖校验就有一个可自证的答案。
func p1aReplayTradingDays() []time.Time {
	start, err := time.Parse("2006-01-02", p1aReplayStart)
	if err != nil {
		panic(err)
	}
	days := make([]time.Time, 0, p1aReplayFixtureDays)
	for i := 0; i < p1aReplayFixtureDays; i++ {
		days = append(days, start.AddDate(0, 0, i))
	}
	return days
}

func p1aReplayBaseSpec() p1aReplaySpec {
	days := p1aReplayTradingDays()
	return p1aReplaySpec{
		pool:  []string{p1aReplaySymbolA, p1aReplaySymbolB, p1aReplaySymbolC},
		start: days[0].Format("2006-01-02"),
		end:   days[p1aReplayDays-1].Format("2006-01-02"),
		seed:  p1aReplaySeedBase,
	}
}

// p1aReplayBars 造一只标的的整段行情。
//
// 价格刻意涨跌交替（正弦 + 缓慢漂移）：单调上涨的合成行情会让权益曲线没有
// 下跌日，Sortino 的分母退化成 0 后被判 garbage_metric，run 变成 invalid ——
// 那样比的是指标数值卫生，而不是确定性。
//
// phase 让三只标的走势互不相同：票池少一只时，成交集合与净值必须真的变，
// 否则「票池进了 hash」只有身份层证据、没有结果层证据。
func p1aReplayBars(symbol string, phase float64) []domain.OHLCV {
	days := p1aReplayTradingDays()
	out := make([]domain.OHLCV, 0, len(days))
	prevClose := 10.0 + phase
	for i, d := range days {
		open := prevClose
		closePx := 10.0 + phase + 0.4*math.Sin(float64(i)/6.0+phase) + 0.001*float64(i)
		out = append(out, domain.OHLCV{
			Symbol:   symbol,
			Date:     d,
			Open:     open,
			High:     math.Max(open, closePx) * 1.004,
			Low:      math.Min(open, closePx) * 0.996,
			Close:    closePx,
			Volume:   1_000_000,
			Turnover: ptrF64((open + closePx) / 2 * 1_000_000),
		})
		prevClose = closePx
	}
	return out
}

// ─── 探测策略 ─────────────────────────────────────────────────────────

// p1aReplayProbeStrategy 只做一件事：对尚未持仓的标的发买入信号。
//
// 它必须真的发信号：没有成交的 run 在引擎里被判 invalid，而「两份空结果相同」
// 不是确定性证据。选股逻辑本身不是本用例的因变量，所以刻意做到最简 ——
// 但它**逐笔确定**：票名单先排序再遍历，不让 map 迭代顺序从策略侧泄漏进来。
type p1aReplayProbeStrategy struct {
	name string
}

var p1aReplayStrategySeq atomic.Int64

// p1aReplayRegisterProbe 注册一份探测策略并返回它的名字。
//
// 名字带进程内自增序号：注册表是全局的，同名二次注册会报错，而 -count=2
// 之类的重复执行不该因为「名字已存在」这种脚手架原因变红。
func p1aReplayRegisterProbe(t *testing.T) string {
	t.Helper()

	name := fmt.Sprintf("p1a_replay_bitwise_probe_%d", p1aReplayStrategySeq.Add(1))
	err := strategy.GlobalRegisterFactory(func() strategy.Strategy {
		return &p1aReplayProbeStrategy{name: name}
	})
	require.NoError(t, err, "注册重放探测策略失败")
	return name
}

// p1aReplayRegisterTopNTieProbe 注册一条**真实的**表达式策略实例，专门把
// 「候选数超过 MaxOpenPositions 且权重相同」这条路径走到。
//
// 用生产实现而不是再造一个探针：被证伪的正是 pkg/strategy/expression 里
// sizing → risk 的那段取舍逻辑，绕开它写个排序正确的探针等于什么都没证。
func p1aReplayRegisterTopNTieProbe(t *testing.T) string {
	t.Helper()

	name := fmt.Sprintf("p1a_replay_topn_tie_probe_%d", p1aReplayTieStrategySeq.Add(1))
	err := strategy.GlobalRegisterFactory(func() strategy.Strategy {
		s, newErr := expression.NewExpressionStrategy(name, expression.ExpressionStrategyConfig{
			// 恒真：30 只全部通过，strength 全部 = 1.0 ⇒ 等权后 weight 完全相同。
			SignalCfg: expression.SignalConfig{Expression: "close > 0", Action: "buy"},
			SizingCfg: expression.SizingConfig{
				Method:      expression.SizingEqual,
				MaxPerStock: 0.10,
				MaxTotal:    1.0,
			},
			RiskCfg: expression.RiskConfig{
				MaxPositionPct:   0.10,
				MaxOpenPositions: 20, // < p1aReplayTiePoolSize ⇒ 必然截断
				MinCashBuffer:    0.05,
			},
		})
		if newErr != nil {
			panic(fmt.Sprintf("构造表达式策略失败: %v", newErr))
		}
		return s
	})
	require.NoError(t, err, "注册 top-N 平手探测策略失败")
	return name
}

var p1aReplayTieStrategySeq atomic.Int64

func (s *p1aReplayProbeStrategy) Name() string { return s.name }
func (s *p1aReplayProbeStrategy) Description() string {
	return "CORE-V2-P1A 重放探针：对未持仓标的发买入信号，用于逐位一致性证据"
}

func (s *p1aReplayProbeStrategy) Parameters() []strategy.Parameter { return nil }

func (s *p1aReplayProbeStrategy) Configure(map[string]interface{}) error { return nil }

func (s *p1aReplayProbeStrategy) Weight(strategy.Signal, float64) float64 { return 0.1 }

func (s *p1aReplayProbeStrategy) Cleanup() {}

func (s *p1aReplayProbeStrategy) GenerateSignals(
	_ context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio,
) ([]strategy.Signal, error) {
	symbols := make([]string, 0, len(bars))
	for sym, series := range bars {
		if len(series) == 0 {
			continue
		}
		symbols = append(symbols, sym)
	}
	// 排序是确定性的前提：map 迭代顺序是随机的，信号顺序会直接变成
	// 成交顺序（以及资金分配顺序）。
	sort.Strings(symbols)

	signals := make([]strategy.Signal, 0, len(symbols))
	for _, sym := range symbols {
		if p1aReplayHeld(portfolio, sym) {
			continue
		}
		signals = append(signals, strategy.Signal{Symbol: sym, Action: "buy", Strength: 0.5})
	}
	return signals, nil
}

func p1aReplayHeld(portfolio *domain.Portfolio, symbol string) bool {
	if portfolio == nil || portfolio.Positions == nil {
		return false
	}
	pos, ok := portfolio.Positions[symbol]
	return ok && pos.Quantity > 0
}

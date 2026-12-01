package backtest

// 随机性来源的成文约束（2026-11-30 修订，CORE-V2-P1A-REPLAY-BITWISE 订正）：
//
//   **随机性必须是显式输入，不能来自墙钟。**
//
// 旧实现里 `Seed == 0` 会退化成 `rand.NewSource(time.Now().UnixNano())`：同一份
// 冻结输入换个时刻重跑就换一条随机流，与「同输入同输出」的可复现承诺正面对撞。
// 现在缺省一律固定为 0 的确定性流；需要多样性就显式配 seed。
//
// 另一个必须钉住的事实：引擎当前**没有**随机撮合环节，没有任何生产路径消费
// RNG()，所以 seed 只进 run 身份（provenance.seed / run_spec_hash），不进数值。
// 这两条都由本文件守住 —— 改动任何一条都会让下面至少一条用例变红。

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/marketdata"
)

// newSeedTestEngine 用 viper 构造引擎；seed 为 nil 表示「完全不配」，即默认路径。
func newSeedTestEngine(t *testing.T, seed *int64) *Engine {
	t.Helper()

	v := viper.New()
	v.Set("backtest.initial_capital", 1000000.0)
	v.Set("backtest.commission_rate", 0.0003)
	v.Set("backtest.slippage_rate", 0.0001)
	v.Set("backtest.risk_free_rate", 0.03)
	if seed != nil {
		v.Set("backtest.seed", *seed)
	}

	eng, err := NewEngine(v, nil, zerolog.Nop())
	require.NoError(t, err, "构造引擎失败")
	return eng
}

// TestEngine_DefaultSeedIsDeterministicNotWallClock 是「去掉墙钟播种」的直接证据。
//
// 两个都不配 seed 的引擎，RNG 流必须逐位相同。改回 time.Now() 播种时，两次
// 构造间隔至少几微秒，Int63 序列几乎必然不同 ⇒ 红。
func TestEngine_DefaultSeedIsDeterministicNotWallClock(t *testing.T) {
	a := newSeedTestEngine(t, nil)
	// 两次构造之间必须拉开墙钟：Windows 计时器粒度可以粗到毫秒级，两次紧挨着
	// 构造可能落在同一个 tick 上，墙钟播种会「碰巧相等」——那样的红/绿都不算数。
	// 睡眠不是被测行为的一部分，只是把「来自墙钟」这个缺陷放大到必现。
	time.Sleep(5 * time.Millisecond)
	b := newSeedTestEngine(t, nil)

	for i := 0; i < 8; i++ {
		gotA := a.RNG().Int63()
		gotB := b.RNG().Int63()
		require.Equal(t, gotA, gotB,
			"第 %d 次抽取不一致：缺省 seed 的随机流随启动时刻变化 —— 随机性又回到了墙钟", i)
	}

	// 同一条构造路径再造两个引擎，首抽仍要能对上（RNG 是引擎持有的一份状态，
	// 不是每次现造）。
	c := newSeedTestEngine(t, nil)
	time.Sleep(5 * time.Millisecond)
	d := newSeedTestEngine(t, nil)
	require.Equal(t, c.RNG().Int63(), d.RNG().Int63())
}

// TestEngine_ExplicitSeedDrivesRNGSeed 证明 seed 是显式输入且真的接到 RNG 上。
//
// 换 seed 数值不变，但随机流必须变 —— 这是「seed 生效」在今天能成立的最窄形态
// （引擎没有随机撮合环节，见文件头）。
func TestEngine_ExplicitSeedDrivesRNGSeed(t *testing.T) {
	seed7 := int64(7)
	seed8 := int64(8)

	a := newSeedTestEngine(t, &seed7)
	b := newSeedTestEngine(t, &seed7)
	c := newSeedTestEngine(t, &seed8)

	for i := 0; i < 4; i++ {
		require.Equal(t, a.RNG().Int63(), b.RNG().Int63(), "同一 seed 必须同一条流")
	}

	diff := false
	for i := 0; i < 8; i++ {
		if a.RNG().Int63() != c.RNG().Int63() {
			diff = true
			break
		}
	}
	require.True(t, diff, "换 seed 后随机流完全相同 —— seed 没有接到 RNG 上")
}

// TestEngineWithOptions_DefaultSeedIsDeterministic 守住另一条构造入口。
//
// 两条入口（viper 的 NewEngine 与结构化 Config 的 NewEngineWithOptions）各自
// 播种过墙钟，只修一处会留下同一个缺陷的第二份副本。
func TestEngineWithOptions_DefaultSeedIsDeterministic(t *testing.T) {
	newEng := func() *Engine {
		eng, err := NewEngineWithOptions(Config{
			InitialCapital: 1000000.0,
			CommissionRate: DefaultCommissionRate,
			SlippageRate:   DefaultSlippageRate,
			RiskFreeRate:   ptrF64(DefaultRiskFreeRate),
		}, marketdata.NewInMemoryProvider(), WithLogger(zerolog.Nop()))
		require.NoError(t, err, "构造引擎失败")
		return eng
	}

	a := newEng()
	// 同上：拉开墙钟，让「墙钟播种」这个缺陷必现而不是碰运气。
	time.Sleep(5 * time.Millisecond)
	b := newEng()
	for i := 0; i < 8; i++ {
		require.Equal(t, a.RNG().Int63(), b.RNG().Int63(),
			"NewEngineWithOptions 缺省 seed 的随机流不一致 —— 这条入口仍在用墙钟播种")
	}
}

package risk

// I-V33.P1 / I-V33.P5 / I-V34.P2（E-V33-1 / E-V33-2 / E-V34-2）的行为腿。
//
// 三条各自钉的东西不同，不能合并成一条「跑通就算」：
//   - `TestClipperExists`（E-V33-1）：裁剪器**存在且是唯一算法入口**——一笔参数包
//     进执行前必须过它；「裁剪无解」返回错误而不是一个权重 0 的「成功」；
//   - `TestClipperProperties`（E-V33-2）：五条性质在**任意**输入上都成立（暴露不增 /
//     现金不变负 / 换手不超 / 边界不突破 / 幂等），一条被放宽就变红；
//   - `TestParticipationCap`（E-V34-2）：参与率上限的口径——ADT×cap 向下取整、
//     限内不裁、未知 ADT 拒绝（不是「无约束」）、上限非法拒绝。
//
// 静态腿（「除 Clip 外没有第二个裁剪入口」）属于门禁维护者维护的
// `internal/repoguard`（I-V33.P3 `TestClipperSingleEntry`），不在本文件里重复实现：
// 同一个不变量两处实现，改了一处另一处就会给出假绿。

import (
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clipperBounds 是裁剪测试用的合法边界：单票 10%、不融资、参与率 10%。
func clipperBounds() Bounds {
	return Bounds{
		MaxPositionWeight: 0.10,
		MaxLeverage:       1.0,
		ParticipationCap:  0.10,
		BoundsVersion:     "pb-v34-test",
	}
}

// requireGate 断言错误是带闸门归属的 ClipFailure，并点名是哪道闸门。
//
// 直接比较错误字符串会把判据绑死在文案上（改一句中文就换一道闸门），故走
// errors.As + Gate 字段。
func requireGate(t *testing.T, err error, want Gate) {
	t.Helper()
	var failure *ClipFailure
	require.Error(t, err)
	require.Truef(t, errors.As(err, &failure), "错误不是 *ClipFailure（无法归因到闸门）：%v", err)
	assert.Equal(t, want, failure.Gate)
}

// baseRequest 是一笔「会正常成交」的裁剪请求：权益 1000 万、价格 10 元、
// 目标权重 5%（低于 10% 上限）、ADT 1 亿股、参与率 10% ⇒ 容量 1000 万股。
func baseRequest() ClipRequest {
	return ClipRequest{
		Symbol:       "600000.SH",
		TargetWeight: 0.05,
		Leverage:     1.0,
		Price:        10,
		Equity:       1e7,
		ADT:          1e8,
	}
}

func TestClipperExists(t *testing.T) {
	t.Parallel()

	t.Run("唯一入口可用：合法参数包得到正权重与正股数", func(t *testing.T) {
		t.Parallel()

		got, err := Clip(baseRequest(), clipperBounds())
		require.NoError(t, err)
		assert.Equal(t, "600000.SH", got.Symbol)
		assert.Equal(t, 0.05, got.Weight)
		assert.Equal(t, 50000.0, got.Quantity, "0.05 × 1e7 / 10 = 5 万股")
		assert.False(t, got.Clipped)
		assert.Empty(t, got.Reasons)
	})

	t.Run("裁剪无解 ⇒ 拒绝下单，不返回权重 0 的「成功」", func(t *testing.T) {
		t.Parallel()

		req := baseRequest()
		// 容量 = ADT × cap = 5 × 10% = 0.5 股，向下取整 ⇒ 0 股：这笔单在当日流动性下
		// 物理上不可执行。返回 Weight=0 会被下游读成「策略决定不买」，交易悄悄消失。
		req.ADT = 5
		_, err := Clip(req, clipperBounds())
		requireGate(t, err, GateLiquidity)
	})

	t.Run("无状态纯函数：同输入逐位一致，交错调用不串味", func(t *testing.T) {
		t.Parallel()

		a := baseRequest()
		b := baseRequest()
		b.Symbol = "000001.SZ"
		b.TargetWeight = 0.09

		first, err := Clip(a, clipperBounds())
		require.NoError(t, err)
		_, err = Clip(b, clipperBounds())
		require.NoError(t, err)
		again, err := Clip(a, clipperBounds())
		require.NoError(t, err)

		assert.Equal(t, math.Float64bits(first.Quantity), math.Float64bits(again.Quantity))
		assert.Equal(t, math.Float64bits(first.Weight), math.Float64bits(again.Weight))
		assert.Equal(t, first, again)
	})

	t.Run("拒绝可归因：边界坏 ⇒ GateBounds，流动性未知 ⇒ GateLiquidity", func(t *testing.T) {
		t.Parallel()

		bad := clipperBounds()
		bad.BoundsVersion = "" // 改边界不换版本 = 审计上无法区分两次裁剪
		_, err := Clip(baseRequest(), bad)
		requireGate(t, err, GateBounds)

		unknown := baseRequest()
		unknown.ADT = 0
		_, err = Clip(unknown, clipperBounds())
		requireGate(t, err, GateLiquidity)
	})
}

func TestClipperProperties(t *testing.T) {
	t.Parallel()

	bounds := clipperBounds()

	cases := []struct {
		name string
		req  ClipRequest
	}{
		{
			name: "权重超限：裁到权重上限",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.5, Leverage: 1.0,
				Price: 10, Equity: 1e7, ADT: 1e9},
		},
		{
			name: "参与率绑定：裁到 ADT×cap",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.09, Leverage: 1.0,
				Price: 10, Equity: 1e7, ADT: 5e5},
		},
		{
			name: "两项同时绑定",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.8, Leverage: 1.0,
				Price: 10, Equity: 1e7, ADT: 5e5},
		},
		{
			name: "限内不裁",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.02, Leverage: 1.0,
				Price: 10, Equity: 1e7, ADT: 1e8},
		},
		{
			name: "恰好落在两条边界上（等于不算超）",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.10, Leverage: 1.0,
				Price: 10, Equity: 1e7, ADT: 1e6},
		},
		{
			name: "浮点不整除：权益 3000 万、价 7 元",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.10, Leverage: 1.0,
				Price: 7, Equity: 3e7, ADT: 1e9},
		},
		{
			name: "杠杆恰好等于上限（1 = 不融资）",
			req: ClipRequest{Symbol: "600000.SH", TargetWeight: 0.03, Leverage: 1.0,
				Price: 23.5, Equity: 5e6, ADT: 4e7},
		},
	}

	const eps = 1e-9

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := Clip(tc.req, bounds)
			require.NoError(t, err)

			requestedQty := tc.req.TargetWeight * tc.req.Equity / tc.req.Price
			capQty := math.Floor(tc.req.ADT * bounds.ParticipationCap)

			// ① 暴露不增：裁剪只会让持仓变小，不会让策略的敞口被放大。
			assert.LessOrEqual(t, got.Weight, tc.req.TargetWeight+eps,
				"裁剪后权重 %v 不得大于请求权重 %v", got.Weight, tc.req.TargetWeight)
			assert.LessOrEqual(t, got.Weight, bounds.MaxPositionWeight+eps,
				"裁剪后权重不得突破单票上限")

			// ② 现金不变负：成交金额不得超过权益（不会凭空造钱）。
			assert.LessOrEqual(t, got.Quantity*tc.req.Price, tc.req.Equity+eps)

			// ③ 换手不超：成交股数不得超过请求股数。
			assert.LessOrEqual(t, got.Quantity, requestedQty+eps,
				"裁剪后股数 %v 不得大于请求股数 %v", got.Quantity, requestedQty)

			// ④ 边界不突破：参与率上限按 ADT×cap 向下取整。
			assert.LessOrEqual(t, got.Quantity, capQty+eps,
				"裁剪后股数不得突破参与率容量 %v", capQty)

			// ⑤ 幂等：把裁剪结果当成新请求再裁一次，数值逐位不变。
			again, err := Clip(ClipRequest{
				Symbol:       tc.req.Symbol,
				TargetWeight: got.Weight,
				Leverage:     tc.req.Leverage,
				Price:        tc.req.Price,
				Equity:       tc.req.Equity,
				ADT:          tc.req.ADT,
			}, bounds)
			require.NoError(t, err)
			assert.Equal(t, math.Float64bits(got.Quantity), math.Float64bits(again.Quantity),
				"二次裁剪股数必须逐位一致：%v → %v", got.Quantity, again.Quantity)
			assert.Equal(t, math.Float64bits(got.Weight), math.Float64bits(again.Weight))
			if !got.Clipped {
				assert.False(t, again.Clipped, "本来没裁的请求，二次裁剪也不该触发")
			}
		})
	}
}

func TestParticipationCap(t *testing.T) {
	t.Parallel()

	t.Run("超限切分到 ADT×参与率（向下取整）", func(t *testing.T) {
		t.Parallel()

		req := baseRequest()
		req.TargetWeight = 0.10 // 请求 10 万股（恰好等于单票上限）
		req.ADT = 5e5           // 容量 = 5e5 × 10% = 5 万股 —— 参与率才是绑定的那一条
		got, err := Clip(req, clipperBounds())
		require.NoError(t, err)
		assert.True(t, got.Clipped)
		assert.Equal(t, 50000.0, got.Quantity)
		assert.Equal(t, 0.05, got.Weight, "5 万股 × 10 元 / 1000 万 = 5%")
		assert.Contains(t, got.Reasons, "participation→0.1")
	})

	t.Run("容量非整数股时向下取整，不四舍五入", func(t *testing.T) {
		t.Parallel()

		req := baseRequest()
		req.TargetWeight = 1.0
		req.ADT = 1005 // 容量 = 1005 × 10% = 100.5 股
		got, err := Clip(req, clipperBounds())
		require.NoError(t, err)
		assert.Equal(t, 100.0, got.Quantity, "100.5 股向下取整 = 100 股（不能报出半股）")
	})

	t.Run("限内不裁：请求恰好等于容量", func(t *testing.T) {
		t.Parallel()

		req := baseRequest()
		req.TargetWeight = 0.10 // 10 万股
		req.ADT = 1e6           // 容量 10 万股
		got, err := Clip(req, clipperBounds())
		require.NoError(t, err)
		assert.False(t, got.Clipped, "恰好等于上限不是超限")
		assert.Equal(t, 100000.0, got.Quantity)
	})

	t.Run("容量不足 1 股 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		req := baseRequest()
		req.ADT = 9 // 容量 = 0.9 股
		_, err := Clip(req, clipperBounds())
		requireGate(t, err, GateLiquidity)
	})

	t.Run("ADT 未知 ⇒ 拒绝，不当作无约束", func(t *testing.T) {
		t.Parallel()

		for _, adt := range []float64{0, -1, math.NaN(), math.Inf(1)} {
			req := baseRequest()
			req.ADT = adt
			_, err := Clip(req, clipperBounds())
			requireGate(t, err, GateLiquidity)
		}
	})

	t.Run("参与率上限非法 ⇒ 拒绝（不是裁成 0 股）", func(t *testing.T) {
		t.Parallel()

		for _, cap := range []float64{0, -0.1, 1.5, math.NaN()} {
			bounds := clipperBounds()
			bounds.ParticipationCap = cap
			_, err := Clip(baseRequest(), bounds)
			requireGate(t, err, GateBounds)
		}
	})
}

// TestClipAudit（E-V33-3）钉「版本审计」：每笔裁剪结果必须带上是哪一版、哪一组
// 数值裁出来的；版本缺失拒绝，数值被原地改而版本没换时 hash 必须变。
//
// 为什么不能只留版本号：`BoundsVersion` 是人手写的字符串，改数值忘了换版本是常态；
// hash 是数值的指纹，它变了而版本没变，审计才抓得住「同一版两次结果不同」。
func TestClipAudit(t *testing.T) {
	t.Parallel()

	t.Run("版本缺失 ⇒ 拒绝裁剪（不是打个警告继续）", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		bounds.BoundsVersion = ""
		_, err := Clip(baseRequest(), bounds)
		requireGate(t, err, GateBounds)
	})

	t.Run("成功结果携带边界身份：版本 + 64 位 hex 内容摘要", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		got, err := Clip(baseRequest(), bounds)
		require.NoError(t, err)
		assert.Equal(t, bounds.BoundsVersion, got.BoundsVersion)
		assert.Equal(t, bounds.VersionHash(), got.BoundsHash)
		assert.Len(t, got.BoundsHash, 64)
	})

	t.Run("原地改数值（版本不变）⇒ hash 必变", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		tampered := clipperBounds() // 版本字串一模一样
		tampered.ParticipationCap = 0.2
		assert.NotEqual(t, bounds.VersionHash(), tampered.VersionHash(),
			"同一版本、数值被改：只靠版本号会发现不了，必须由 hash 抓住")
	})

	t.Run("换版本字串 ⇒ hash 必变（同一组数值不同版本不是同一份口径）", func(t *testing.T) {
		t.Parallel()

		a := clipperBounds()
		b := clipperBounds()
		b.BoundsVersion = "pb-v34-test-2"
		assert.NotEqual(t, a.VersionHash(), b.VersionHash())
	})

	t.Run("确定性：同一份边界两次取 hash 逐位一致", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, clipperBounds().VersionHash(), clipperBounds().VersionHash())
	})

	t.Run("hash 与裁剪路径无关：裁与不裁用的是同一份边界身份", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()

		clipped := baseRequest()
		clipped.TargetWeight = 0.10
		clipped.ADT = 5e5 // 容量 5 万股 < 请求 10 万股 ⇒ 会被参与率裁
		gotClipped, err := Clip(clipped, bounds)
		require.NoError(t, err)
		require.True(t, gotClipped.Clipped)

		gotPlain, err := Clip(baseRequest(), bounds)
		require.NoError(t, err)
		require.False(t, gotPlain.Clipped)

		assert.Equal(t, gotPlain.BoundsHash, gotClipped.BoundsHash)
		assert.Equal(t, gotPlain.BoundsVersion, gotClipped.BoundsVersion)
	})
}

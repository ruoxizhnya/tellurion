package v2

// E-V03-3（I-V03.P5 变异测试）：同一份策略定义、任一侧被改坏，同构台必须报分叉；
// 两侧被改坏成同一个样子，同构台必须不报。
//
// 判据入口：`go test ./e2e/v2 -run TestMutationParity -v`（设计 §3）。
// 失败条件：只红一边却判「一致」（比较器没有分辨力），或两侧同改却判「分叉」
// （比较器在制造噪声）。
//
// 为什么这条用例守的是**比较器**而不是实现：E-V03-2 证明「当前实现一致」，
// 但它绿不代表比较器有分辨力 —— 一个恒返回「无差异」的实现也能让 E-V03-2 绿。
// 变异注入是对比较器的反证：错必须被看见。

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/strategy"
)

// parityPair 是「一对内核」：进程内 Go 内核 + 进程外子进程内核，各自可带一个变异。
type parityPair struct {
	goKernel   strategy.Kernel
	sideKernel strategy.Kernel
}

// newParityPair 按给定的两侧变异装配一对内核（变异只改各自实现的 spec）。
func newParityPair(t *testing.T, base momentumSpec, goMutant, sideMutant string) parityPair {
	t.Helper()

	goSpec := base
	goSpec.Mutant = goMutant
	goKernel, err := strategy.NewGoKernel(&momentumGoGen{spec: goSpec})
	require.NoError(t, err)

	sideSpec := base
	sideSpec.Mutant = sideMutant
	sidecar := startSidecar(t, sideSpec)
	sideKernel, err := strategy.NewSidecarKernel("sidecar", func(in strategy.KernelInput) (strategy.KernelDecision, error) {
		return sidecar.Decide(sideSpec, in)
	})
	require.NoError(t, err)

	return parityPair{goKernel: goKernel, sideKernel: sideKernel}
}

func TestMutationParity(t *testing.T) {
	base := momentumSpec{Window: 2, MaxWeight: 0.5}
	require.NoError(t, base.validate())
	in := parityInput(t, "600000.SH", parityCloses())

	cases := []struct {
		name       string
		goMutant   string
		sideMutant string
		wantDivide bool
		// why 写清「这个变异为什么应该在给定下标上产生差异」，避免后人把期望抄反。
		why string
	}{
		{
			name:       "基线：两侧同实现 ⇒ 不分叉",
			wantDivide: false,
			why:        "两侧都是 `当前 > 均值`，末三根相同收盘价下都是「持平不加仓」，序列应逐项相同",
		},
		{
			name:       "数值变异（进程内）⇒ 必分叉",
			goMutant:   mutantWeightDrift,
			wantDivide: true,
			why:        "#2~#4 上穿段的目标权重 0.5 → 0.45，权重是意图的一部分，必须看见",
		},
		{
			name:       "数值变异（进程外）⇒ 必分叉",
			sideMutant: mutantWeightDrift,
			wantDivide: true,
			why:        "同上，只是改在另一侧：分叉必须与「谁被改坏」无关",
		},
		{
			name:       "方向变异（进程内）⇒ 必分叉",
			goMutant:   mutantInvert,
			wantDivide: true,
			why:        "比较反向 ⇒ #2 起「上穿不加仓、持平反而加仓」，意图方向整体翻转",
		},
		{
			name:       "时序变异（进程外）⇒ 必分叉",
			sideMutant: mutantWarmupEarly,
			wantDivide: true,
			why:        "预热少一根 ⇒ #1 就开始出决策，序列在预热段就分叉（时序差异也是分叉）",
		},
		{
			name:       "两侧同变异（bug 相同）⇒ 不分叉",
			goMutant:   mutantWeightDrift,
			sideMutant: mutantWeightDrift,
			wantDivide: false,
			why:        "同构台判的是「两个内核是否一致」，不是「实现是否绝对正确」；两侧一起错时一致性仍然成立，比较器不得制造噪声",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			pair := newParityPair(t, base, tc.goMutant, tc.sideMutant)

			goRes, err := strategy.Supervise(pair.goKernel, in)
			require.NoError(t, err)
			sideRes, err := strategy.Supervise(pair.sideKernel, in)
			require.NoError(t, err)

			diff := intentDiff(t, goRes, sideRes)
			diverged := len(diff) > 0

			if tc.wantDivide {
				require.True(t, diverged,
					"E-V03-3 失败：变异未被发现（比较器无分辨力）。理由：%s", tc.why)
				t.Logf("检出分叉（%d 处），符合预期：\n%s", len(diff), strings.Join(diff, "\n"))
				return
			}
			require.False(t, diverged,
				"E-V03-3 失败：不该判分叉却判了分叉（比较器在制造噪声）。理由：%s\n差异：\n%s",
				tc.why, strings.Join(diff, "\n"))
		})
	}
}

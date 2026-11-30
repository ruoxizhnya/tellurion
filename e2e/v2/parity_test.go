package v2

// E-V03-2（I-V03.P4 同构测试台）：同一策略在 Go 内核与**进程外内核**上的意图
// 序列逐项一致。
//
// 判据入口：`go test ./e2e/v2 -run TestStrategyParity -v`（设计 §3）。
// 失败条件：意图序列出现差异 —— 打印到具体下标与两个值，而不是只说「不一致」。
//
// 两条防止「假绿」的断言：
//   - 比较前先断言序列里确实出现了非零权重：两侧都退化成「全是 0」的用例会
//     平凡相等，那种「一致」什么也没证明；
//   - 预热段、上穿段、持平段三种形态都进用例，避免只在一种输入上碰巧一致。

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/strategy"
)

func TestStrategyParity(t *testing.T) {
	spec := momentumSpec{Window: 2, MaxWeight: 0.5}
	require.NoError(t, spec.validate())

	// 进程内内核：MarketBar → OHLCV → Signal → KernelDecision（pkg/strategy 的 Go 适配器）。
	goKernel, err := strategy.NewGoKernel(&momentumGoGen{spec: spec})
	require.NoError(t, err)

	// 进程外内核：同一个 spec，跑在真子进程里，请求/响应走 stdin/stdout。
	sidecar := startSidecar(t, spec)
	sideKernel, err := strategy.NewSidecarKernel("sidecar", func(in strategy.KernelInput) (strategy.KernelDecision, error) {
		return sidecar.Decide(spec, in)
	})
	require.NoError(t, err)

	cases := []struct {
		name   string
		symbol string
		closes []float64
		// wantWeights 是期望的权重序列（同时用于证明「对拍的不是两串零」）。
		wantWeights []float64
	}{
		{
			name:        "空输入：两侧都不出决策",
			symbol:      "600000.SH",
			closes:      nil,
			wantWeights: nil,
		},
		{
			name:        "预热边界：不足 window+1 根不出决策",
			symbol:      "600000.SH",
			closes:      []float64{10, 10.5},
			wantWeights: []float64{0, 0},
		},
		{
			name:        "完整序列：预热 → 上穿 → 持平",
			symbol:      "600000.SH",
			closes:      parityCloses(),
			wantWeights: []float64{0, 0, 0.5, 0.5, 0.5, 0, 0, 0},
		},
		{
			name:        "另一只票同一序列（标的不得影响意图）",
			symbol:      "000001.SZ",
			closes:      parityCloses(),
			wantWeights: []float64{0, 0, 0.5, 0.5, 0.5, 0, 0, 0},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			in := parityInput(t, tc.symbol, tc.closes)

			goRes, err := strategy.Supervise(goKernel, in)
			require.NoError(t, err, "Go 内核执行失败")
			sideRes, err := strategy.Supervise(sideKernel, in)
			require.NoError(t, err, "进程外内核执行失败")

			require.Equal(t, len(tc.wantWeights), len(goRes.Decisions), "决策条数 == bar 条数")
			require.Equal(t, len(tc.wantWeights), len(sideRes.Decisions))

			for i, want := range tc.wantWeights {
				require.Equal(t, want, goRes.Decisions[i].TargetWeight,
					"第 %d 条决策的权重不是策略语义给出的值——先修实现，不要改这条断言", i)
			}

			if diff := intentDiff(t, goRes, sideRes); len(diff) > 0 {
				t.Fatalf("E-V03-2 失败：两个内核的意图序列不一致（%d 处）：\n%s",
					len(diff), strings.Join(diff, "\n"))
			}
		})
	}
}

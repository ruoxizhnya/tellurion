package strategy

// K3 切片 E：`LocalSignalProvider.WeightFor` 的契约测试。
//
// 事件内核的策略宿主把「方向 + Strength」类信号折成目标权重时必须走策略自己的
// `Weight()`（公式只能有一份）。本文件钉住两条边界：
//   - 会话未开即拒绝（Weight 依赖本 run 配置过的实例，不是注册表原型）；
//   - 会话内返回本 run 实例的 Weight 结果（不是原型/默认值）。

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// weightForTestStrategy 是最小可执行策略：Weight 返回预置值。
type weightForTestStrategy struct {
	*BaseStrategy
	weight float64
}

func (s *weightForTestStrategy) GenerateSignals(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]Signal, error) {
	return nil, nil
}

func (s *weightForTestStrategy) Weight(Signal, float64) float64 { return s.weight }

func registerWeightForStrategy(t *testing.T, name string, weight float64) {
	t.Helper()
	require.NoError(t, DefaultRegistry.RegisterFactory(func() Strategy {
		return &weightForTestStrategy{
			BaseStrategy: NewBaseStrategy(name, "weight_for test strategy"),
			weight:       weight,
		}
	}))
}

func TestWeightForRequiresSession(t *testing.T) {
	const name = "weight_for_test_no_session"
	registerWeightForStrategy(t, name, 0.2)

	p := NewLocalSignalProvider(nil)
	_, err := p.WeightFor(name, Signal{Symbol: "600000.SH", Action: "buy"}, 100000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "BeginRun")
}

func TestWeightForReturnsSessionInstanceWeight(t *testing.T) {
	const name = "weight_for_test_session"
	registerWeightForStrategy(t, name, 0.25)

	p := NewLocalSignalProvider(nil)
	ctx := context.Background()
	require.NoError(t, p.BeginRun(ctx, RunMeta{
		RunID:    "weight-for-test",
		Strategy: name,
		Start:    time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		End:      time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC),
	}))
	t.Cleanup(func() { _ = p.EndRun(ctx, "weight-for-test") })

	w, err := p.WeightFor(name, Signal{Symbol: "600000.SH", Action: "buy", Strength: 1}, 100000)
	require.NoError(t, err)
	assert.InDelta(t, 0.25, w, 1e-12, "必须返回本 run 实例的 Weight 结果")
}

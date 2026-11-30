package execution

// E-V22-4（I-V22.P3）：费用口径对账。
//
// 判据入口：`go test ./pkg/execution -run TestFees -v`（设计 §3 钉定），
// 失败条件「费用为负 / 口径错」。
//
// 复用不重建：费率与手续费公式已在 pkg/execution 唯一实现（K5 搬家），
// V-22.P3 只补「口径版本化」这一真缺口——费用核必须能自证「用哪版口径算的」，
// 且任何成交都不产生负费用。

import (
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/domain"
)

func TestFees(t *testing.T) {
	t.Parallel()

	m := NewCostModel(domain.ExecutionConfig{
		SlippageModel:  "fixed",
		CommissionRate: 0.0003,
		MinCommission:  5,
		SlippageRate:   0.001,
	})

	// 佣金：成交额×费率（高于最低佣金）。
	assert.InDelta(t, 300, m.Commission(1_000_000), 1e-9, "100 万成交额按 0.03% 应扣 300")
	// 佣金：低于最低佣金时取下限。
	assert.InDelta(t, 5, m.Commission(1000), 1e-9, "1000 成交额 0.3 元低于最低佣金，应取 5")

	// 任何非负成交额都不得算出负费用（「费用为负」判据）。
	for _, notional := range []float64{0, 1, 1000, 1_000_000} {
		assert.GreaterOrEqual(t, m.Commission(notional), 0.0, "费用不得为负（notional=%v）", notional)
	}

	// 口径版本：ID 稳定且带生效参数，供 run_spec / provenance 记录。
	cal := m.Caliber()
	assert.Equal(t, FeeCaliberID, cal.ID)
	assert.Equal(t, "ashare-commission-v1", cal.ID, "口径版本号是契约，改公式必须换号")
	assert.InDelta(t, 0.0003, cal.CommissionRate, 1e-12)
	assert.InDelta(t, 0.001, cal.SlippageRate, 1e-12)

	// 市价单完整核算：成交价为正、费用非负。
	fillPrice, fee, err := m.ExecuteMarket(domain.Order{
		Symbol: "600000.SH", Direction: cdom.DirectionLong, Quantity: 100,
	}, 10.0, 10.5, 9.5, 1_000_000)
	require.NoError(t, err, "合法市价单应能核算")
	assert.Greater(t, fillPrice, 0.0, "成交价必须为正")
	assert.GreaterOrEqual(t, fee, 0.0, "费用不得为负")

	// 零量单：拒绝定价（无量的单不该被定价）。
	_, _, err = m.ExecuteMarket(domain.Order{Quantity: 0}, 10, 10, 9, 1)
	assert.Error(t, err, "quantity<=0 必须返回错误")

	// 滑点费率零值回落 fees.FixedSlippageRate（口径按生效值记录）。
	m2 := NewCostModel(domain.ExecutionConfig{CommissionRate: 0.0003, MinCommission: 5})
	assert.InDelta(t, fees.FixedSlippageRate, m2.Caliber().SlippageRate, 1e-12,
		"未配置滑点费率时口径应记录生效的默认值")
}

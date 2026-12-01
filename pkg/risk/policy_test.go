package risk

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SVC-CORE-RISK-RETIRE（2026-11-09）：限额真相源 = risk 服务下发的快照。
// 这组用例钉住「快照 → RiskManagerConfig」的换算口径与全部失败分支。

const (
	sizingParamsJSON = `{"target_volatility":0.15,"max_position_weight":0.10,` +
		`"min_position_weight":0.01,"lookback_days":20,"annualization_factor":16.0}`
	stopLossParamsJSON = `{"atr_period":14,"base_multiplier":2.5,"bull_multiplier":2.0,` +
		`"bear_multiplier":3.5,"sideways_multiplier":2.5}`
	takeProfitParamsJSON = `{"atr_multiplier":3.0}`
	regimeParamsJSON     = `{"fast_ma_period":10,"slow_ma_period":20,"vol_lookback":60}`
)

type ruleOpt func(*contractsrisk.SnapshotRule)

func withParams(raw string) ruleOpt {
	return func(r *contractsrisk.SnapshotRule) { r.Params = json.RawMessage(raw) }
}

func withScope(s contractsrisk.Scope) ruleOpt {
	return func(r *contractsrisk.SnapshotRule) { r.Scope = s }
}

// withVersionHash 覆盖规则的 version_hash（参数包用例要写成 risk 的真实形状：64 位 sha256 hex）。
func withVersionHash(h string) ruleOpt {
	return func(r *contractsrisk.SnapshotRule) { r.VersionHash = h }
}

func rule(id string, t contractsrisk.RuleType, opts ...ruleOpt) contractsrisk.SnapshotRule {
	r := contractsrisk.SnapshotRule{
		RuleID:      id,
		Revision:    1,
		Scope:       contractsrisk.ScopeStrategy,
		Type:        t,
		VersionHash: "vh-" + id,
	}
	for _, o := range opts {
		o(&r)
	}
	return r
}

// fourRules 是四类规则各一条的完整集合（最小可用的进程级风控来源）。
func fourRules(scope contractsrisk.Scope) []contractsrisk.SnapshotRule {
	return []contractsrisk.SnapshotRule{
		rule("rs-sizing", contractsrisk.RuleTypePositionSizing, withScope(scope), withParams(sizingParamsJSON)),
		rule("rs-stop", contractsrisk.RuleTypeStopLoss, withScope(scope), withParams(stopLossParamsJSON)),
		rule("rs-take", contractsrisk.RuleTypeTakeProfit, withScope(scope), withParams(takeProfitParamsJSON)),
		rule("rs-regime", contractsrisk.RuleTypeRegime, withScope(scope), withParams(regimeParamsJSON)),
	}
}

// snapshotJSON 用契约自己的 Hash() 生成**自洽**的快照字节（内容寻址）。
func snapshotJSON(t *testing.T, rules []contractsrisk.SnapshotRule) []byte {
	t.Helper()
	snap := contractsrisk.Snapshot{
		Rules:     rules,
		CreatedAt: time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC),
	}
	hash, err := snap.Hash()
	require.NoError(t, err, "fixture must be hashable")
	snap.RiskRulesHash = hash
	raw, err := json.Marshal(snap)
	require.NoError(t, err)
	return raw
}

func TestPolicyFromSnapshot_StrategyScope(t *testing.T) {
	p, err := PolicyFromSnapshot(snapshotJSON(t, fourRules(contractsrisk.ScopeStrategy)))
	require.NoError(t, err)

	assert.Equal(t, "risk_snapshot", p.Source)
	assert.Equal(t, contractsrisk.ScopeStrategy, p.Scope)
	assert.Len(t, p.RiskRulesHash, 64, "hash 必须原样带出（run provenance 的锚点）")

	want := DefaultRiskManagerConfig()
	assert.Equal(t, want, p.Config, "fixture 用的就是出厂值，换算口径必须逐字段一致")

	// 逐项点一遍映射（防止只改 DefaultRiskManagerConfig 就让上面的相等断言变绿）。
	assert.InDelta(t, 0.15, p.Config.TargetVolatility, 1e-12)
	assert.InDelta(t, 0.10, p.Config.MaxPositionWeight, 1e-12)
	assert.InDelta(t, 0.01, p.Config.MinPositionWeight, 1e-12)
	assert.Equal(t, 14, p.Config.ATRPeriod)
	assert.InDelta(t, 2.5, p.Config.BaseMultiplier, 1e-12)
	assert.InDelta(t, 2.0, p.Config.BullMultiplier, 1e-12)
	assert.InDelta(t, 3.5, p.Config.BearMultiplier, 1e-12)
	assert.InDelta(t, 2.5, p.Config.SidewaysMultiplier, 1e-12)
	assert.InDelta(t, 3.0, p.Config.TakeProfitMult, 1e-12)
	assert.Equal(t, 20, p.Config.VolLookbackDays)
	assert.InDelta(t, 16.0, p.Config.AnnualizationFactor, 1e-12)
	assert.Equal(t, 10, p.Config.FastMAPeriod)
	assert.Equal(t, 20, p.Config.SlowMAPeriod)
	assert.Equal(t, 60, p.Config.RegimeVolLookback)

	assert.Contains(t, p.String(), "risk_snapshot:strategy:")
}

func TestPolicyFromSnapshot_PrefersGlobal(t *testing.T) {
	rules := fourRules(contractsrisk.ScopeGlobal)
	// 同类型的 strategy 副本必须被忽略（global 优先），值故意写成别的一组。
	rules = append(rules,
		rule("str-sizing", contractsrisk.RuleTypePositionSizing,
			withScope(contractsrisk.ScopeStrategy),
			withParams(`{"target_volatility":0.30,"max_position_weight":0.50,`+
				`"min_position_weight":0.02,"lookback_days":60,"annualization_factor":16.0}`)),
	)
	p, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.NoError(t, err)
	assert.Equal(t, contractsrisk.ScopeGlobal, p.Scope)
	assert.InDelta(t, 0.10, p.Config.MaxPositionWeight, 1e-12, "global 的 sizing 获胜")
}

func TestPolicyFromSnapshot_RejectsBrokenContentAddress(t *testing.T) {
	raw := snapshotJSON(t, fourRules(contractsrisk.ScopeStrategy))

	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	m["risk_rules_hash"] = strings.Repeat("0", 64)
	tampered, err := json.Marshal(m)
	require.NoError(t, err)

	_, err = PolicyFromSnapshot(tampered)
	require.Error(t, err, "声称的 hash 与内容不符必须拒收")
	assert.Contains(t, err.Error(), "risk policy:")
}

func TestPolicyFromSnapshot_RejectsUnknownRuleType(t *testing.T) {
	// Verify 会先拒未知类型（contracts/risk 的冻结词表）。
	bogus := `{"risk_rules_hash":"` + strings.Repeat("a", 64) + `","created_at":"2026-11-09T12:00:00Z",` +
		`"rules":[{"rule_id":"x","revision":1,"scope":"strategy","type":"leverage",` +
		`"params":{"max_leverage":3},"version_hash":"vh-x"}]}`

	_, err := PolicyFromSnapshot([]byte(bogus))
	require.Error(t, err)
}

func TestPolicyFromSnapshot_RejectsMissingRuleType(t *testing.T) {
	rules := fourRules(contractsrisk.ScopeStrategy)
	// 去掉 regime：缺规则 = 没有规则，不许回落默认限额。
	rules = rules[:3]
	_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "regime")
}

func TestPolicyFromSnapshot_RejectsDuplicateRuleType(t *testing.T) {
	rules := append(fourRules(contractsrisk.ScopeStrategy),
		rule("rs-sizing-2", contractsrisk.RuleTypePositionSizing,
			withScope(contractsrisk.ScopeStrategy), withParams(sizingParamsJSON)))
	_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than one")
}

func TestPolicyFromSnapshot_RejectsUnknownParamKey(t *testing.T) {
	rules := []contractsrisk.SnapshotRule{
		rule("rs-sizing", contractsrisk.RuleTypePositionSizing, withParams(
			`{"target_volatility":0.15,"max_position_weight":0.10,"min_position_weight":0.01,`+
				`"lookback_days":20,"annualization_factor":16.0,"max_pct":10}`)),
		rule("rs-stop", contractsrisk.RuleTypeStopLoss, withParams(stopLossParamsJSON)),
		rule("rs-take", contractsrisk.RuleTypeTakeProfit, withParams(takeProfitParamsJSON)),
		rule("rs-regime", contractsrisk.RuleTypeRegime, withParams(regimeParamsJSON)),
	}
	_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.Error(t, err, "词典外的键 = 消费方无从解释 ⇒ 拒收")
	assert.Contains(t, err.Error(), "max_pct")
}

func TestPolicyFromSnapshot_RejectsScopeWithoutGlobalOrStrategy(t *testing.T) {
	rules := fourRules(contractsrisk.ScopeAccount)
	_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no global/strategy")
}

func TestPolicyFromSnapshot_RejectsInvalidValues(t *testing.T) {
	rules := []contractsrisk.SnapshotRule{
		rule("rs-sizing", contractsrisk.RuleTypePositionSizing, withParams(sizingParamsJSON)),
		rule("rs-stop", contractsrisk.RuleTypeStopLoss, withParams(stopLossParamsJSON)),
		rule("rs-take", contractsrisk.RuleTypeTakeProfit, withParams(takeProfitParamsJSON)),
		// fast == slow：逆序/相等均线必然算出坏状态。
		rule("rs-regime", contractsrisk.RuleTypeRegime, withParams(
			`{"fast_ma_period":20,"slow_ma_period":20,"vol_lookback":60}`)),
	}
	_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "slow_ma_period")
}

func TestBuiltinPolicy_MatchesFactoryDefaults(t *testing.T) {
	p := BuiltinPolicy()
	assert.Equal(t, "builtin_default", p.Source)
	assert.Empty(t, p.RiskRulesHash)
	assert.Empty(t, p.Scope)
	assert.NoError(t, p.Validate())
	assert.Equal(t, DefaultRiskManagerConfig(), p.Config)
	assert.Equal(t, "builtin_default", p.String())
}

// TestPolicyFromSnapshot_MatchesBuiltinDefaults 是 SVC-RISK-G3 ⑤「同批 run 新旧
// 裁决一致」的对拍腿：用 risk 参数字典的出厂值构造快照，经新路
// （`PolicyFromSnapshot`）与旧路（`BuiltinPolicy` 的代码常量）得到的限额必须逐
// 字段相同。限额是同步裁决的唯一输入，逐字段相同比抽样 run 对拍更强——它证明
// 的是「任何同一批 run 都不会因切换真相源而漂移」，而不只是某一个样本。
func TestPolicyFromSnapshot_MatchesBuiltinDefaults(t *testing.T) {
	p, err := PolicyFromSnapshot(snapshotJSON(t, fourRules(contractsrisk.ScopeStrategy)))
	require.NoError(t, err)
	assert.Equal(t, "risk_snapshot", p.Source)
	assert.Equal(t, BuiltinPolicy().Config, p.Config,
		"快照出厂值必须与旧代码常量逐字段一致（新旧裁决对拍）")
}

func TestParseSnapshotHash(t *testing.T) {
	require.NoError(t, ParseSnapshotHash(strings.Repeat("a", 64)))
	require.NoError(t, ParseSnapshotHash("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"))

	require.Error(t, ParseSnapshotHash(""), "空串不是合法 hash")
	require.Error(t, ParseSnapshotHash(strings.Repeat("a", 63)), "长度不足")
	require.Error(t, ParseSnapshotHash(strings.Repeat("A", 64)), "大写不合法（与 risk DDL CHECK 同口径）")
	require.Error(t, ParseSnapshotHash(strings.Repeat("g", 64)), "非 hex")
}

// ── V-33.P2 / ADR-046 D5：parameter_bounds 读侧（contracts v0.13.0） ──
//
// 三态语义必须在 core 侧可判定：缺键 / null = 未登记（读得到键名），
// 写 0 = 拒绝（0 是「关掉熔断」，不是「没登记」），本仓不补默认常数。

const parameterBoundsJSON = `{"max_position_weight":0.10,"max_leverage":1,` +
	`"stop_loss_min":0.02,"stop_loss_max":0.10,"industry_exposure_cap":0.30,` +
	`"style_exposure_cap":0.30,"daily_turnover_cap":0.20,"bounds_version":"pb-2026-11"}`

// boundsRuleVersionHash 是 risk 侧规则 version_hash 的真实形状（64 位 sha256 hex）。
const boundsRuleVersionHash = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

func boundsRules(t *testing.T, params string) []contractsrisk.SnapshotRule {
	t.Helper()
	rules := fourRules(contractsrisk.ScopeGlobal)
	return append(rules, rule("rs-bounds", contractsrisk.RuleTypeParameterBounds,
		withParams(params), withScope(contractsrisk.ScopeGlobal), withVersionHash(boundsRuleVersionHash)))
}

func TestPolicyFromSnapshot_ParameterBoundsUnregisteredThresholds(t *testing.T) {
	p, err := PolicyFromSnapshot(snapshotJSON(t, boundsRules(t, parameterBoundsJSON)))
	require.NoError(t, err)
	require.NotNil(t, p.ParameterBounds, "下发了这一族就必须解析出来")
	assert.Equal(t, "pb-2026-11", p.ParameterBounds.BoundsVersion)
	assert.Equal(t, boundsRuleVersionHash, p.ParameterBoundsVersionHash,
		"provenance 面要拿它回答「哪一版口径」，必须从快照带出来")
	assert.Equal(t,
		[]string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
		p.MissingCircuitThresholds(),
		"缺键 / null 一律是「未登记」，按契约的冻结顺序报出键名")
	assert.Zero(t, p.ParameterBounds.MaxDrawdownLimit != nil, "未登记不等于 0：指针必须保持 nil")
}

func TestPolicyFromSnapshot_ParameterBoundsNullIsUnregistered(t *testing.T) {
	params := strings.TrimSuffix(parameterBoundsJSON, "}") +
		`,"max_drawdown_limit":0.20,"daily_loss_limit":null}`
	p, err := PolicyFromSnapshot(snapshotJSON(t, boundsRules(t, params)))
	require.NoError(t, err, "null 是「未登记」的合法写法，不是畸形")
	require.NotNil(t, p.ParameterBounds.MaxDrawdownLimit)
	assert.Equal(t, 0.20, *p.ParameterBounds.MaxDrawdownLimit)
	assert.Nil(t, p.ParameterBounds.DailyLossLimit)
	assert.Equal(t, []string{"daily_loss_limit", "consecutive_loss_limit"}, p.MissingCircuitThresholds())
}

func TestPolicyFromSnapshot_ParameterBoundsRejectsZeroThreshold(t *testing.T) {
	params := strings.TrimSuffix(parameterBoundsJSON, "}") + `,"max_drawdown_limit":0}`
	_, err := PolicyFromSnapshot(snapshotJSON(t, boundsRules(t, params)))
	require.Error(t, err, "写 0 = 关掉熔断，必须拒收（不得静默当成未登记）")
	assert.Contains(t, err.Error(), "max_drawdown_limit")
}

func TestPolicyFromSnapshot_ParameterBoundsRejectsUnknownKey(t *testing.T) {
	params := strings.TrimSuffix(parameterBoundsJSON, "}") + `,"max_drawdown_limits":0.2}`
	_, err := PolicyFromSnapshot(snapshotJSON(t, boundsRules(t, params)))
	require.Error(t, err, "拼错的键必须拒收：忽略它等于让那条边界静默失效")
	assert.Contains(t, err.Error(), "max_drawdown_limits")
}

func TestPolicyFromSnapshot_ParameterBoundsAbsentIsNil(t *testing.T) {
	p, err := PolicyFromSnapshot(snapshotJSON(t, fourRules(contractsrisk.ScopeGlobal)))
	require.NoError(t, err)
	assert.Nil(t, p.ParameterBounds, "没下发这一族 = 未启用，不得凭空造一份边界")
	assert.Nil(t, p.MissingCircuitThresholds())
}

// TestPolicyFromSnapshot_ParameterBoundsRequiresVersionHash 参数包带了数值却缺「哪一版」就必须拒：
// provenance 面只有 core 自报的 bounds_version/摘要时，答不了「这份口径是哪一版、内容有没有被改过」。
func TestPolicyFromSnapshot_ParameterBoundsRequiresVersionHash(t *testing.T) {
	// 「空版本号」这一态由契约先拒（`Snapshot.Hash()` 本身就要求 version_hash 非空），
	// 这里钉的是 core 侧的**形状**校验：长度不对 / 不是 hex 都不得当成身份。
	cases := map[string]string{
		"过短":    "abcdef",
		"非 hex": strings.Repeat("z", 64),
	}
	for name, vh := range cases {
		rules := append(fourRules(contractsrisk.ScopeGlobal),
			rule("rs-bounds", contractsrisk.RuleTypeParameterBounds,
				withParams(parameterBoundsJSON), withScope(contractsrisk.ScopeGlobal), withVersionHash(vh)))
		_, err := PolicyFromSnapshot(snapshotJSON(t, rules))
		require.Error(t, err, "%s：缺可校验的 version_hash 必须拒收（不许降级成无 provenance）", name)
		assert.Contains(t, err.Error(), "version_hash")
	}
}

// TestPolicyValidate_RejectsLooseVersionHash 版本号必须挂在真实规则上，且形状要合法。
func TestPolicyValidate_RejectsLooseVersionHash(t *testing.T) {
	p, err := PolicyFromSnapshot(snapshotJSON(t, boundsRules(t, parameterBoundsJSON)))
	require.NoError(t, err)

	loose := p
	loose.ParameterBounds = nil
	require.Error(t, loose.Validate(), "没有 parameter_bounds 却带着 version_hash = 版本号悬空")

	badShape := p
	badShape.ParameterBoundsVersionHash = "vh-rs-bounds"
	require.Error(t, badShape.Validate(), "不是 64 位 sha256 hex 的版本号不算身份")
}

package risk

// overnight.go —— v2 隔夜风险开关的「缺数据保守降级」执行面（V-32.P5 / ADR-046 D4）。
//
// 边界：
//   - 阈值真相与校准状态在 tellurion-risk（`internal/rule/overnight.go`：阈值集版本、
//     启用白名单、`conservative_default` 词表）；
//   - core 只消费快照里的 `overnight_budget` params，在盘前作业缺数据时把当日
//     仓位上限**朝保守方向**下调。缺数据不是放行：`halt` = 0（不给新增隔夜敞口），
//     `degrade` = 乘数（(0,1]），两者都不会返回 1。
//   - 降级本身必须留痕：触发者、缺失项、时点、降前/降后上限都进审计记录。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 缺数据降级姿态（与 tellurion-risk `internal/rule/overnight.go` 同词表）。
const (
	// OvernightConservativeDegrade 按 `ExposureCapMultiplier` 降仓。
	OvernightConservativeDegrade = "degrade"
	// OvernightConservativeHalt 不给新增隔夜敞口（最保守）。
	OvernightConservativeHalt = "halt"
)

// DefaultOvernightConservative 是 `conservative_default` 缺省时的姿态：
// 取最保守的 halt，避免「少写一个字段 = 少降一档险」。
const DefaultOvernightConservative = OvernightConservativeHalt

// OvernightPolicy 是快照里 `overnight_budget` 规则的 params 视图。
//
// `Policy.Overnight == nil` 表示该部署未启用隔夜预算族（可选族，ADR-046 D1）。
type OvernightPolicy struct {
	ThresholdSetVersion   string
	ExposureCapMultiplier float64
	LeverageCap           float64
	ConservativeDefault   string
}

// Validate 是装配期自洽检查（与 risk 仓冻结词典同口径）。
func (o OvernightPolicy) Validate() error {
	if strings.TrimSpace(o.ThresholdSetVersion) == "" {
		return fmt.Errorf("risk policy: overnight_budget threshold_set_version is required")
	}
	if !(o.ExposureCapMultiplier > 0 && o.ExposureCapMultiplier <= 1) {
		return fmt.Errorf("risk policy: overnight_budget exposure_cap_multiplier %v must be in (0,1]（只许降仓）",
			o.ExposureCapMultiplier)
	}
	if o.LeverageCap <= 0 {
		return fmt.Errorf("risk policy: overnight_budget leverage_cap %v must be positive", o.LeverageCap)
	}
	switch o.ConservativeDefault {
	case OvernightConservativeDegrade, OvernightConservativeHalt:
	default:
		return fmt.Errorf("risk policy: overnight_budget conservative_default %q is not one of [%s %s]",
			o.ConservativeDefault, OvernightConservativeDegrade, OvernightConservativeHalt)
	}
	return nil
}

// ConservativeCapMultiplier 是缺数据时作用于仓位上限的乘数。
//
// halt = 0（不新增敞口），degrade = 配置乘数；结构上不存在返回 1（放行）的分支。
func (o OvernightPolicy) ConservativeCapMultiplier() float64 {
	if o.ConservativeDefault == OvernightConservativeHalt {
		return 0
	}
	return o.ExposureCapMultiplier
}

// OvernightDegradeRecord 是一次缺数据降级的审计事实（谁触发、缺什么、何时、降了多少）。
type OvernightDegradeRecord struct {
	At                    time.Time
	TriggeredBy           string
	MissingInputs         []string
	Applied               bool
	Posture               string // "none"（数据齐备）/ degrade / halt
	CapMultiplier         float64
	ThresholdSetVersion   string
	PreMaxPositionWeight  float64
	PostMaxPositionWeight float64
}

// ApplyOvernightDegrade 把「盘前数据缺失」翻译成当日仓位上限的保守下调。
//
// 口径：
//   - 未配置 `overnight_budget` ⇒ 报错（缺数据不能当作「没有规则」放行）；
//   - `missing` 为空（数据恢复且齐备）⇒ 不降级，返回原配置与 `Applied=false` 的记录；
//   - `missing` 非空 ⇒ 按 `conservative_default` 降仓；触发者 / 缺失项 / 时点缺一即报错，
//     审计不了的一次降级不允许发生。
func (p Policy) ApplyOvernightDegrade(at time.Time, triggeredBy string, missing []string) (RiskManagerConfig, OvernightDegradeRecord, error) {
	record := OvernightDegradeRecord{
		At:                    at,
		TriggeredBy:           strings.TrimSpace(triggeredBy),
		MissingInputs:         append([]string(nil), missing...),
		Posture:               "none",
		CapMultiplier:         1,
		PreMaxPositionWeight:  p.Config.MaxPositionWeight,
		PostMaxPositionWeight: p.Config.MaxPositionWeight,
	}
	if p.Overnight == nil {
		return RiskManagerConfig{}, record, fmt.Errorf(
			"risk overnight: overnight_budget rule is not configured — 缺数据不得当作无规则放行")
	}
	if err := p.Overnight.Validate(); err != nil {
		return RiskManagerConfig{}, record, err
	}
	record.ThresholdSetVersion = p.Overnight.ThresholdSetVersion
	if at.IsZero() {
		return RiskManagerConfig{}, record, fmt.Errorf("risk overnight: degradation time is required（审计要能定位到哪一天）")
	}

	// 数据齐备：照常交易，不制造降级记录。
	if len(missing) == 0 {
		return p.Config, record, nil
	}
	if record.TriggeredBy == "" {
		return RiskManagerConfig{}, record, fmt.Errorf("risk overnight: triggered_by is required（缺数据降级必须可追溯到触发者）")
	}
	for _, m := range missing {
		if strings.TrimSpace(m) == "" {
			return RiskManagerConfig{}, record, fmt.Errorf("risk overnight: missing inputs must be non-empty（审计要写清缺的是什么）")
		}
	}

	multiplier := p.Overnight.ConservativeCapMultiplier()
	config := p.Config
	config.MaxPositionWeight = p.Config.MaxPositionWeight * multiplier

	record.Applied = true
	record.Posture = p.Overnight.ConservativeDefault
	record.CapMultiplier = multiplier
	record.PostMaxPositionWeight = config.MaxPositionWeight
	return config, record, nil
}

// parseOvernightPolicy 严格解析 `overnight_budget` 的 params。
//
// 键集合由 `DisallowUnknownFields` 冻结；必填项与取值域按 risk 仓参数字典补齐；
// `conservative_default` 缺省取最保守姿态（不是放行）。
func parseOvernightPolicy(params json.RawMessage) (*OvernightPolicy, error) {
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	var wire struct {
		ThresholdSetVersion   string   `json:"threshold_set_version"`
		ExposureCapMultiplier *float64 `json:"exposure_cap_multiplier"`
		LeverageCap           *float64 `json:"leverage_cap"`
		ConservativeDefault   *string  `json:"conservative_default"`
	}
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("risk policy: overnight_budget params: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("risk policy: overnight_budget params has trailing content")
	}
	if wire.ThresholdSetVersion == "" {
		return nil, fmt.Errorf("risk policy: overnight_budget threshold_set_version is required")
	}
	if wire.ExposureCapMultiplier == nil {
		return nil, fmt.Errorf("risk policy: overnight_budget exposure_cap_multiplier is required")
	}
	if wire.LeverageCap == nil {
		return nil, fmt.Errorf("risk policy: overnight_budget leverage_cap is required")
	}
	posture := DefaultOvernightConservative
	if wire.ConservativeDefault != nil {
		posture = *wire.ConservativeDefault
	}
	o := &OvernightPolicy{
		ThresholdSetVersion:   wire.ThresholdSetVersion,
		ExposureCapMultiplier: *wire.ExposureCapMultiplier,
		LeverageCap:           *wire.LeverageCap,
		ConservativeDefault:   posture,
	}
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return o, nil
}

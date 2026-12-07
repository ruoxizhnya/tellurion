// canonical.go 是 `policy_hash` 与组合快照 hash 的**唯一实现**（ADR-053 D4 裁定）。
//
// 字节规则本身不在这里：`canonical.Object/String/Number/Hash` 是跨仓唯一一份原语。
// 本文件只负责两件 owner 才能定的事：**字段序**（= 结构体声明序）与**域标签**。
// 消费仓不得重写这两件事，也不得在别处复制字段序（两份字段序 = 第二权威）。
package policy

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
)

// CanonicalBytes 写出 `PortfolioPolicy` 的 canonical 字节。
//
// 字段序 = 结构体声明序；派生字段 `content_hash` **不入自身 canonical**（写进去
// 立刻自指）；可空字段（`sector_cap` / `vol_target`）写 `null` 而不是省键。
func CanonicalBytes(p cport.PortfolioPolicy) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPolicyInvalid, err)
	}
	text, err := policyCanonical(p)
	if err != nil {
		return nil, err
	}
	return []byte(text), nil
}

// HashPolicy 按 `tellurion.portfolio.policy/v1` 派生 `policy_hash`。
func HashPolicy(p cport.PortfolioPolicy) (string, error) {
	body, err := CanonicalBytes(p)
	if err != nil {
		return "", err
	}
	return canonical.Hash(DomainPortfolioPolicy, body), nil
}

// SnapshotHash 派生组合身份（`from_portfolio_hash` / `target_portfolio_hash` 的唯一算法）。
//
//	canonical = {"cash_ratio":<float>,"holdings":[{"symbol":..,"weight":..},...]}
//
// `holdings` 按 symbol 升序、空组合写 `[]`；浮点走 `canonical.Number`（6 位小数、
// `-0` 归一、禁科学计数法）。用现金**占比**而不是现金绝对值：绝对值随 NAV 变，
// 跨 run 不可比。
func SnapshotHash(cashRatio float64, holdings []cdom.TargetHolding) (string, error) {
	sorted := append([]cdom.TargetHolding(nil), holdings...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Symbol < sorted[j].Symbol })

	cashText, err := canonical.Number(cashRatio)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: cash_ratio 不可 canonical 化：%w", err)
	}

	rows := make([]string, 0, len(sorted))
	for i, h := range sorted {
		if strings.TrimSpace(h.Symbol) == "" {
			return "", fmt.Errorf("%w: holdings[%d].symbol 为空", ErrPolicyInvalid, i)
		}
		if i > 0 && sorted[i-1].Symbol == h.Symbol {
			return "", fmt.Errorf("%w: holdings 重复出现 symbol=%q", ErrPolicyInvalid, h.Symbol)
		}
		if h.Weight < 0 || h.Weight > 1 {
			return "", fmt.Errorf("%w: holdings[%d] symbol=%q 的 weight=%v 不在 [0,1]",
				ErrPolicyInvalid, i, h.Symbol, h.Weight)
		}
		symbolText, err := canonical.String(h.Symbol)
		if err != nil {
			return "", fmt.Errorf("portfolio/policy: symbol 不可 canonical 化：%w", err)
		}
		weightText, err := canonical.Number(h.Weight)
		if err != nil {
			return "", fmt.Errorf("portfolio/policy: symbol=%q 的 weight 不可 canonical 化：%w", h.Symbol, err)
		}
		rows = append(rows, canonical.Object([]canonical.Field{
			{Key: "symbol", Value: symbolText},
			{Key: "weight", Value: weightText},
		}))
	}

	body := canonical.Object([]canonical.Field{
		{Key: "cash_ratio", Value: cashText},
		{Key: "holdings", Value: canonical.ObjectArray(rows)},
	})
	return canonical.Hash(DomainPortfolioSnapshot, []byte(body)), nil
}

// policyCanonical 按结构体声明序拼出无空白 JSON 对象（排除 `content_hash`）。
func policyCanonical(p cport.PortfolioPolicy) (string, error) {
	policyID, err := canonical.String(p.PolicyID)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: policy_id 不可 canonical 化：%w", err)
	}
	version, err := canonical.String(p.Version)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: version 不可 canonical 化：%w", err)
	}
	weightRule, err := canonical.String(string(p.WeightRule))
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: weight_rule 不可 canonical 化：%w", err)
	}
	scoreTransform, err := canonical.String(string(p.ScoreTransform))
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: score_transform 不可 canonical 化：%w", err)
	}
	minCash, err := canonical.Number(p.MinCashRatio)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: min_cash_ratio 不可 canonical 化：%w", err)
	}
	maxSingle, err := canonical.Number(p.MaxSingleWeight)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: max_single_weight 不可 canonical 化：%w", err)
	}
	maxTopN, err := canonical.Number(p.MaxTopNWeight)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: max_top_n_weight 不可 canonical 化：%w", err)
	}
	sectorCap, err := nullableNumber(p.SectorCap)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: sector_cap 不可 canonical 化：%w", err)
	}
	volTarget, err := nullableNumber(p.VolTarget)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: vol_target 不可 canonical 化：%w", err)
	}
	bufferBand, err := canonical.Number(p.BufferBand)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: buffer_band 不可 canonical 化：%w", err)
	}
	maxTurnover, err := canonical.Number(p.MaxTurnover)
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: max_turnover 不可 canonical 化：%w", err)
	}
	fallback, err := canonical.String(string(p.Fallback))
	if err != nil {
		return "", fmt.Errorf("portfolio/policy: fallback 不可 canonical 化：%w", err)
	}

	return canonical.Object([]canonical.Field{
		{Key: "policy_id", Value: policyID},
		{Key: "version", Value: version},
		{Key: "weight_rule", Value: weightRule},
		{Key: "score_transform", Value: scoreTransform},
		{Key: "max_positions", Value: strconv.Itoa(p.MaxPositions)},
		{Key: "min_cash_ratio", Value: minCash},
		{Key: "max_single_weight", Value: maxSingle},
		{Key: "top_n", Value: strconv.Itoa(p.TopN)},
		{Key: "max_top_n_weight", Value: maxTopN},
		{Key: "sector_cap", Value: sectorCap},
		{Key: "vol_target", Value: volTarget},
		{Key: "buffer_band", Value: bufferBand},
		{Key: "max_turnover", Value: maxTurnover},
		{Key: "cost_aware", Value: canonicalBool(p.CostAware)},
		{Key: "fallback", Value: fallback},
	}), nil
}

// nullableNumber 把可空浮点写成 `null`（nil）或定点数字（不省键）。
func nullableNumber(v *float64) (string, error) {
	if v == nil {
		return "null", nil
	}
	return canonical.Number(*v)
}

// canonicalBool 是 JSON 布尔的字面量（不经过任何编码器，避免形态漂移）。
func canonicalBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

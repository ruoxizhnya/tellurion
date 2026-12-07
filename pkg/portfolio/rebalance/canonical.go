// canonical.go 是 `rebalance` / `decision_id` / `order_intent_id` 三段身份的
// **唯一实现**（ADR-053 D4：「`rebalance_hash` / `portfolio_snapshot_hash` 算法归 core」）。
//
// 字节规则本身不在这里：`canonical.Object/String/Number/Hash` 是跨仓唯一一份
// 原语。本文件只负责 owner 才能定的两件事——**字段序**（= 结构体声明序）与
// **域标签**。消费仓不得重写这两件事；手写一份就是第二权威。
//
// 组合快照身份（`from_portfolio_hash` / `target_portfolio_hash`）**不在这里**：
// 它唯一的实现是 `policy.SnapshotHash`（T3 产物），本包只调用、不重写。
package rebalance

import (
	"fmt"
	"strconv"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
)

// hashOf 是 `content_hash = lower_hex(sha256(tag + "\n" + canonical_bytes))`
// 在调用侧的唯一写法（原语来自 contracts `canonical`）。
func hashOf(domainTag, canonicalBytes string) string {
	return canonical.Hash(domainTag, []byte(canonicalBytes))
}

// deriveDecisionID 派生 `decision_id`：32 位小写 hex = `canonical.Hash` 的前 32 字符。
//
// 字段序（逐字节冻结，改序即换身份）：
//
//	run_id, definition_hash, policy_hash, dataset_snapshot_hash, info_set_hash,
//	as_of, from_portfolio_hash, target_portfolio_hash
//
// 同输入 ⇒ 同 ID（重放稳定）；不同 run ⇒ 不同 ID（run 在字段序第一位）。
// **输入身份在身份里**：同一 (run, definition, policy, as_of, 两个组合身份) 配
// 不同数据快照 / 信息集是**两条不同决策**；不把两项放进来，幂等键会把后一条
// 静默吞成「重复」，账本里剩下的那条描述的是另一份数据（contracts v0.26.1
// 新增两字段的直接后果）。
// **不用** `pkg/decision.NewDecisionID` 的随机口径：M1 的身份链要求
// 「同一输入两次 ⇒ 同一串」，随机数会让账本的幂等键失效。
func deriveDecisionID(d cport.RebalanceDecision) (string, error) {
	runID, err := canonical.String(d.RunID)
	if err != nil {
		return "", fmt.Errorf("rebalance: run_id 不可 canonical 化：%w", err)
	}
	definitionHash, err := canonical.String(d.DefinitionHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: definition_hash 不可 canonical 化：%w", err)
	}
	policyHash, err := canonical.String(d.PolicyHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: policy_hash 不可 canonical 化：%w", err)
	}
	datasetSnapshotHash, err := canonical.String(d.DatasetSnapshotHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: dataset_snapshot_hash 不可 canonical 化：%w", err)
	}
	infoSetHash, err := canonical.String(d.InfoSetHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: info_set_hash 不可 canonical 化：%w", err)
	}
	asOf, err := canonical.String(d.AsOf)
	if err != nil {
		return "", fmt.Errorf("rebalance: as_of 不可 canonical 化：%w", err)
	}
	fromHash, err := canonical.String(d.FromPortfolioHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: from_portfolio_hash 不可 canonical 化：%w", err)
	}
	targetHash, err := canonical.String(d.TargetPortfolioHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: target_portfolio_hash 不可 canonical 化：%w", err)
	}

	body := canonical.Object([]canonical.Field{
		{Key: "run_id", Value: runID},
		{Key: "definition_hash", Value: definitionHash},
		{Key: "policy_hash", Value: policyHash},
		{Key: "dataset_snapshot_hash", Value: datasetSnapshotHash},
		{Key: "info_set_hash", Value: infoSetHash},
		{Key: "as_of", Value: asOf},
		{Key: "from_portfolio_hash", Value: fromHash},
		{Key: "target_portfolio_hash", Value: targetHash},
	})
	return hashOf(DomainDecisionID, body)[:hex32Len], nil
}

// deriveOrderIntentID 派生 `OrderIntent.OrderID`（幂等键）：32 位小写 hex。
//
// 字段序：`decision_id, symbol, side`。它是「这条决策下的这一腿」的身份，
// **不是**订单号、也不得拿 `decision_id` 顶替（两者语义不同，设计 §5.3）。
func deriveOrderIntentID(decisionID, symbol string, side cport.LegSide) (string, error) {
	dec, err := canonical.String(decisionID)
	if err != nil {
		return "", fmt.Errorf("rebalance: decision_id 不可 canonical 化：%w", err)
	}
	sym, err := canonical.String(symbol)
	if err != nil {
		return "", fmt.Errorf("rebalance: symbol 不可 canonical 化：%w", err)
	}
	sd, err := canonical.String(string(side))
	if err != nil {
		return "", fmt.Errorf("rebalance: side 不可 canonical 化：%w", err)
	}
	body := canonical.Object([]canonical.Field{
		{Key: "decision_id", Value: dec},
		{Key: "symbol", Value: sym},
		{Key: "side", Value: sd},
	})
	return hashOf(DomainOrderIntentID, body)[:hex32Len], nil
}

// canonicalBytes 写出 `RebalanceDecision` 的 canonical 字节。
//
// 字段序 = `contracts/portfolio.RebalanceDecision` 的**声明序**，排除
// `content_hash` 自身（设计 §3.2 规则 7）；`orders` / `reasons` / `rejected`
// 是数组，空数组写 `[]`（规则 6，不省键）；浮点一律走 `canonical.Number`
// （6 位小数、`-0` 归一、禁科学计数法）。
func canonicalBytes(d cport.RebalanceDecision) (string, error) {
	decisionID, err := canonical.String(d.DecisionID)
	if err != nil {
		return "", fmt.Errorf("rebalance: decision_id 不可 canonical 化：%w", err)
	}
	runID, err := canonical.String(d.RunID)
	if err != nil {
		return "", fmt.Errorf("rebalance: run_id 不可 canonical 化：%w", err)
	}
	definitionHash, err := canonical.String(d.DefinitionHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: definition_hash 不可 canonical 化：%w", err)
	}
	policyHash, err := canonical.String(d.PolicyHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: policy_hash 不可 canonical 化：%w", err)
	}
	datasetSnapshotHash, err := canonical.String(d.DatasetSnapshotHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: dataset_snapshot_hash 不可 canonical 化：%w", err)
	}
	infoSetHash, err := canonical.String(d.InfoSetHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: info_set_hash 不可 canonical 化：%w", err)
	}
	asOf, err := canonical.String(d.AsOf)
	if err != nil {
		return "", fmt.Errorf("rebalance: as_of 不可 canonical 化：%w", err)
	}
	fromHash, err := canonical.String(d.FromPortfolioHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: from_portfolio_hash 不可 canonical 化：%w", err)
	}
	targetHash, err := canonical.String(d.TargetPortfolioHash)
	if err != nil {
		return "", fmt.Errorf("rebalance: target_portfolio_hash 不可 canonical 化：%w", err)
	}
	orders, err := canonicalOrders(d.Orders)
	if err != nil {
		return "", err
	}
	reasons, err := canonicalReasons(d.Reasons)
	if err != nil {
		return "", err
	}
	rejected, err := canonicalRejections(d.Rejected)
	if err != nil {
		return "", err
	}
	estCost, err := canonical.Number(d.EstCost)
	if err != nil {
		return "", fmt.Errorf("rebalance: est_cost 不可 canonical 化：%w", err)
	}
	estTurnover, err := canonical.Number(d.EstTurnover)
	if err != nil {
		return "", fmt.Errorf("rebalance: est_turnover 不可 canonical 化：%w", err)
	}
	failureReason, err := canonical.String(string(d.FailureReason))
	if err != nil {
		return "", fmt.Errorf("rebalance: failure_reason 不可 canonical 化：%w", err)
	}

	return canonical.Object([]canonical.Field{
		{Key: "decision_id", Value: decisionID},
		{Key: "run_id", Value: runID},
		{Key: "definition_hash", Value: definitionHash},
		{Key: "policy_hash", Value: policyHash},
		{Key: "dataset_snapshot_hash", Value: datasetSnapshotHash},
		{Key: "info_set_hash", Value: infoSetHash},
		{Key: "as_of", Value: asOf},
		{Key: "from_portfolio_hash", Value: fromHash},
		{Key: "target_portfolio_hash", Value: targetHash},
		{Key: "orders", Value: canonical.ObjectArray(orders)},
		{Key: "reasons", Value: canonical.ObjectArray(reasons)},
		{Key: "rejected", Value: canonical.ObjectArray(rejected)},
		{Key: "est_cost", Value: estCost},
		{Key: "est_turnover", Value: estTurnover},
		{Key: "failure_reason", Value: failureReason},
	}), nil
}

// canonicalOrders 按声明序编码订单腿（调用方保证已按 symbol 升序）。
func canonicalOrders(legs []cport.OrderLeg) ([]string, error) {
	out := make([]string, 0, len(legs))
	for i, leg := range legs {
		symbol, err := canonical.String(leg.Symbol)
		if err != nil {
			return nil, fmt.Errorf("rebalance: orders[%d].symbol 不可 canonical 化：%w", i, err)
		}
		side, err := canonical.String(string(leg.Side))
		if err != nil {
			return nil, fmt.Errorf("rebalance: orders[%d].side 不可 canonical 化：%w", i, err)
		}
		deltaWeight, err := canonical.Number(leg.DeltaWeight)
		if err != nil {
			return nil, fmt.Errorf("rebalance: orders[%d].delta_weight 不可 canonical 化：%w", i, err)
		}
		toWeight, err := canonical.Number(leg.ToWeight)
		if err != nil {
			return nil, fmt.Errorf("rebalance: orders[%d].to_weight 不可 canonical 化：%w", i, err)
		}
		out = append(out, canonical.Object([]canonical.Field{
			{Key: "symbol", Value: symbol},
			{Key: "side", Value: side},
			{Key: "delta_weight", Value: deltaWeight},
			{Key: "to_weight", Value: toWeight},
		}))
	}
	return out, nil
}

// canonicalReasons 按声明序编码逐标的原因。
func canonicalReasons(reasons []cport.LegReason) ([]string, error) {
	out := make([]string, 0, len(reasons))
	for i, reason := range reasons {
		symbol, err := canonical.String(reason.Symbol)
		if err != nil {
			return nil, fmt.Errorf("rebalance: reasons[%d].symbol 不可 canonical 化：%w", i, err)
		}
		code, err := canonical.String(string(reason.Reason))
		if err != nil {
			return nil, fmt.Errorf("rebalance: reasons[%d].reason 不可 canonical 化：%w", i, err)
		}
		out = append(out, canonical.Object([]canonical.Field{
			{Key: "symbol", Value: symbol},
			{Key: "reason", Value: code},
		}))
	}
	return out, nil
}

// canonicalRejections 按声明序编码风控回写（`leg_index` 是整数，不走浮点编码）。
func canonicalRejections(rejected []cport.RiskRejection) ([]string, error) {
	out := make([]string, 0, len(rejected))
	for i, rejection := range rejected {
		gate, err := canonical.String(rejection.Gate)
		if err != nil {
			return nil, fmt.Errorf("rebalance: rejected[%d].gate 不可 canonical 化：%w", i, err)
		}
		reason, err := canonical.String(rejection.Reason)
		if err != nil {
			return nil, fmt.Errorf("rebalance: rejected[%d].reason 不可 canonical 化：%w", i, err)
		}
		out = append(out, canonical.Object([]canonical.Field{
			{Key: "leg_index", Value: strconv.Itoa(rejection.LegIndex)},
			{Key: "gate", Value: gate},
			{Key: "reason", Value: reason},
		}))
	}
	return out, nil
}

// cloneDecision 深拷贝决策（切片必须复制：`WithRejections` 不许改入参）。
func cloneDecision(d cport.RebalanceDecision) cport.RebalanceDecision {
	out := d
	out.Orders = append([]cport.OrderLeg{}, d.Orders...)
	out.Reasons = append([]cport.LegReason{}, d.Reasons...)
	out.Rejected = append([]cport.RiskRejection{}, d.Rejected...)
	return out
}

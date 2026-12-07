// record.go 把决策追加进**既有**决策账本（`pkg/decision` 的 `quant.decision_ledger`）。
//
// 不建表、不建第二本账（设计 §5.5 不变量 6）：`decision.Ledger` 端口已经存在
// （PG 实现见 `pkg/storage/decision_ledger.go`，零 DDL 变更）。本文件只做
// 「决策 → 账本记录」的映射，且**只追加**：同 `decision_id` 重复即
// `decision.ErrLedgerDuplicate`，绝不覆盖。
package rebalance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/decision"
)

// ledgerInputProjection 是账本两列输入身份的来源说明（写进 `effective_params`，
// 读账的人当场能看出它**不是**原始数据集身份）。
//
// 已知边界：`RebalanceDecision` 形状不携带 `Build` 的 `dataset_snapshot_hash` /
// `info_set_hash`，而账本端口（V-01）要求这两列必填。本函数不改契约、不伪造，
// 按**组合身份投影**填充并把投影本身记录在案。要落原始两项身份需要扩契约
// 形状或改 `Record` 签名——那件事没有在本任务里做。
const ledgerInputProjection = "from_portfolio_hash->dataset_snapshot_hash,target_portfolio_hash->info_set_hash"

// Record 把决策追加进既有决策账本。
//
// 幂等键是 `d.DecisionID`（内容派生）：重复写入返回
// `decision.ErrLedgerDuplicate`，账本里仍是同一条。
//
// `created_at` 取 `d.AsOf`（**不取墙钟**）：决策的账本时点必须与决策身份同源，
// 否则同一决策在不同时刻重放会写出不同的记录；`DecisionRecord.Validate`
// 只要求 `created_at >= as_of`，取等号合法。
func Record(ctx context.Context, l decision.Ledger, d cport.RebalanceDecision, hypothesis string) error {
	if l == nil {
		return errors.New("rebalance: 决策账本未注入（nil Ledger）")
	}
	if err := d.Validate(); err != nil {
		return fmt.Errorf("rebalance: 决策不合法，拒绝入账：%w", err)
	}
	if !isLowerHex(d.PolicyHash, 64) {
		// 账本的参数包版本 = policy_hash；没有它就写不出一条可复现的决策记录。
		return fmt.Errorf("%w: policy_hash=%q 不可作为参数包版本", ErrUnrecordable, d.PolicyHash)
	}
	if strings.TrimSpace(hypothesis) == "" {
		return fmt.Errorf("%w: 缺少 hypothesis（没有假设的决策不是决策）", ErrUnrecordable)
	}
	asOf, err := time.Parse(time.RFC3339, d.AsOf)
	if err != nil {
		return fmt.Errorf("rebalance: as_of=%q 不是 RFC3339 时间戳：%w", d.AsOf, err)
	}

	rec, err := decision.NewDecisionRecord(decision.DecisionRecord{
		ID:        d.DecisionID,
		CreatedAt: asOf,
		AsOf:      asOf,
		Actor:     actorRebalance,
		Input: decision.InputSummary{
			DatasetSnapshotHash: d.FromPortfolioHash,
			InfoSetHash:         d.TargetPortfolioHash,
		},
		Hypothesis: hypothesis,
		Rationale: fmt.Sprintf("run=%s definition_hash=%s content_hash=%s failure_reason=%q %s",
			d.RunID, d.DefinitionHash, d.ContentHash, string(d.FailureReason), ledgerInputProjection),
		ParamPackage: cdom.ParamPackageRef{ID: paramPackageID, VersionHash: d.PolicyHash},
		EffectiveParams: map[string]any{
			"run_id":                  d.RunID,
			"definition_hash":         d.DefinitionHash,
			"policy_hash":             d.PolicyHash,
			"from_portfolio_hash":     d.FromPortfolioHash,
			"target_portfolio_hash":   d.TargetPortfolioHash,
			"content_hash":            d.ContentHash,
			"failure_reason":          string(d.FailureReason),
			"est_cost":                d.EstCost,
			"est_turnover":            d.EstTurnover,
			"order_count":             len(d.Orders),
			"ledger_input_projection": ledgerInputProjection,
		},
		EvidenceRefs: []cdom.EvidenceRef{{
			Source:      "portfolio.snapshot",
			Key:         d.RunID,
			AsOf:        d.AsOf,
			ContentHash: d.TargetPortfolioHash,
		}},
		State: decision.DecisionStateProposed,
	})
	if err != nil {
		return fmt.Errorf("rebalance: 决策记录不可入账：%w", err)
	}
	if err := l.Append(ctx, rec); err != nil {
		// 保留 `decision.ErrLedgerDuplicate` 的可判定性（`errors.Is` 仍能命中）。
		return err
	}
	return nil
}

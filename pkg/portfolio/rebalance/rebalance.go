// Package rebalance 是 V3 M1 的三跳链第三段：`TargetPortfolio` →
// `RebalanceDecision` → `[]OrderIntent`（V3 M1 设计 §5.1 / §5.3 / §8.1 T4 行）。
//
// 边界（逐条都有原因，别越过）：
//   - **组合快照身份不在这里实现**：`from_portfolio_hash` /
//     `target_portfolio_hash` 一律调用 `policy.SnapshotHash`（T3 已实现，
//     域标签 `tellurion.portfolio.snapshot/v1`）。两份实现 = 第二权威。
//   - **只加字段、不造平行类型**：决策形状是 contracts `portfolio.RebalanceDecision`，
//     订单意图是 `risk.OrderIntent`。本包只产出这两个既有类型。
//   - **依赖方向单向**：本包 import `pkg/risk`（它只依赖 `pkg/domain`，无环）；
//     不 import `pkg/execution` / `pkg/execalgo` / `pkg/backtest`——它们已经
//     import `pkg/portfolio`，再指回来就是环。
//   - **确定性**：`decision_id` / `order_id` 全部由内容派生（canonical hash），
//     不用随机、不取墙钟。同一输入两次 ⇒ 同一串。
//   - **零 DDL**：决策落既有 `pkg/decision` 账本（`quant.decision_ledger`），
//     不建表；`risk.risk_events` 的 owner 是 risk 仓，core 只读不写。
//
// 三态边界（设计 §4.1）：**决策级失败只由 `failure_reason` 承载，且失败决策
// 不得带任何可执行腿**——只允许「整笔成立」或「整笔不成立」，不做部分执行。
package rebalance

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/domain"
	"tellurion/pkg/portfolio/policy"
	"tellurion/pkg/risk"
)

// 域标签，逐字节冻结（V3 M1 设计 §3.3；本包是这三个标签的 owner）。
const (
	// DomainRebalance 是 `RebalanceDecision` 的 `content_hash` 域标签。
	DomainRebalance = "tellurion.portfolio.rebalance/v1"
	// DomainDecisionID 是 `decision_id` 的域标签（内容派生，不是随机数）。
	DomainDecisionID = "tellurion.portfolio.decision_id/v1"
	// DomainOrderIntentID 是 `OrderIntent.OrderID` 的域标签（幂等键）。
	DomainOrderIntentID = "tellurion.portfolio.order_intent_id/v1"
)

const (
	// deltaEpsilon 是「是否需要一条腿」的容差（设计 §2.2 的 `|Δw|` 判定）。
	// 浮点残差不该把一轮调仓拖成一条 1e-17 的腿。
	deltaEpsilon = 1e-9
	// weightScale 是 10^6：权重/成本/换手冻结为 6 位小数（设计 §3.2 规则 2）。
	weightScale = 1e6
	// hex32Len 是 `decision_id` / `order_id` 的长度（32 位小写 hex）。
	hex32Len = 32
	// lotSize 是 A 股整手（订单意图的数量按整手向下取整）。
	lotSize = 100
	// actorRebalance 是账本里「谁做的决策」——本包是唯一的决策生产者。
	actorRebalance = "portfolio/rebalance"
	// paramPackageID 是账本参数包的名字；版本号用 `policy_hash`（policy 就是本次的参数）。
	paramPackageID = "portfolio/rebalance"
)

// 哨兵错误：全部可用 `errors.Is` 判定。
var (
	// ErrAsOfInvalid：`as_of` 不是 UTC 秒级时点（请求级拒绝，设计 §4.1）。
	ErrAsOfInvalid = errors.New("portfolio/rebalance: as_of 必须是 UTC 且秒级")
	// ErrInputInvalid：输入形状非法（非有限 Nav 等；身份缺失另见 ErrInputIdentityMissing）。
	ErrInputInvalid = errors.New("portfolio/rebalance: 输入形状非法")
	// ErrInputIdentityMissing：决策的**输入身份**（数据快照 / 信息集）缺失或非
	// 64 位小写 hex。这是装配错误，不是 `failure_reason`：连「哪份数据」都不知道
	// 时，不该产出一条决策（一条说不清输入的决策无法复盘，也无法落账）。
	ErrInputIdentityMissing = errors.New("portfolio/rebalance: 输入身份缺失")
	// ErrReasonsInconsistent：policy 给的逐标的原因此刻的三桶重算对不上
	// （桶2 缺 `excluded_*` 原因 / 桶3 `hold_in_band` 与 Δ 矛盾 / 结构上多、重、越界）。
	ErrReasonsInconsistent = errors.New("portfolio/rebalance: policy 的逐标的原因与重算不一致")
	// ErrRejectionInvalid：风控回写指向不存在的腿，或缺 gate / reason。
	ErrRejectionInvalid = errors.New("portfolio/rebalance: 风控回写非法")
	// ErrUnrecordable：决策缺可入账的身份（账本要求参数包版本 = policy_hash）。
	ErrUnrecordable = errors.New("portfolio/rebalance: 决策缺少可入账的身份")
)

// Input 是决策构建的全部输入（无 I/O、无随机、无墙钟）。
type Input struct {
	// RunID 是归属 run（非空）。
	RunID string
	// AsOf 是决策时点：**必须** UTC 且纳秒为 0（设计 §3.2 规则 5）。
	AsOf time.Time
	// DefinitionHash 是策略聚合身份（64 位小写 hex；缺失即失败）。
	DefinitionHash string
	// PolicyHash 是组合策略身份（64 位小写 hex；缺失即失败）。
	PolicyHash string
	// DatasetSnapshotHash 是数据集快照身份（64 位小写 hex；账本的输入身份）。
	// **逐字搬进决策**：它是「用的哪份数据」，与组合身份不是一回事。
	DatasetSnapshotHash string
	// InfoSetHash 是信息集身份（64 位小写 hex；账本的输入身份）。
	// **逐字搬进决策**：它是「决策能看到什么」，同样不得由组合 hash 顶替。
	InfoSetHash string
	// Current 是当前持仓权重。
	Current []cdom.TargetHolding
	// CurrentCashRatio 是当前现金占比。
	CurrentCashRatio float64
	// Target 是 `policy.Build` 的 `Holdings`（按 symbol 升序）。
	Target []cdom.TargetHolding
	// TargetCashRatio 是目标现金占比（= `policy.Build` 的 `CashRatio`）。
	TargetCashRatio float64
	// PolicyReasons 是 `policy.Build` 的 `Reasons`；本包**只校验**、不重算，
	// 也不把它当作原因的唯一产者（唯一产者是本包的重算，见 `checkReasons`）。
	PolicyReasons []cport.LegReason
	// Prices 是用于名义额 / 成本 / 无价判定的价格（symbol → 价格）。
	Prices map[string]float64
	// Nav 是总资产（订单意图按 `|Δw| * Nav / price` 折算整手数量）。
	Nav float64
	// Cost 是调用方折算后的费率（`policy.CostRates`，与 policy 同一份口径）。
	Cost policy.CostRates
	// MaxTurnover 是单次调仓换手上限（来自 `policy.MaxTurnover`）。
	MaxTurnover float64
}

// legRow 是 union(当前, 目标) 里的一条腿（内部形状，按 symbol 升序）。
type legRow struct {
	symbol  string
	current float64
	target  float64
	delta   float64
	reason  cport.LegReasonCode
}

// Build 产出决策 + 订单意图。
//
// 规则顺序（施工单规则 1–9，**不许重排**）：
//  1. `as_of` 规范化（UTC + 秒级）+ 输入身份（数据快照 / 信息集）校验；
//  2. 决策级 fail-closed 判定（产出带 `failure_reason` 的决策 + 空 orders，不返回 error）；
//  3. 两个组合身份（调 `policy.SnapshotHash`，不重写）；
//  4. `decision_id`（内容派生，32 hex）；
//  5. 腿与原因（重算 Δ 是唯一产者，policy 的原因按三桶交叉校验）；
//  6. 成本与换手（单边口径，6 位小数）；
//  7. `orders`（一标的一腿，按 symbol 升序）；
//  8. `rejected` 初始为空数组；
//  9. `content_hash`（字段序 = 结构体声明序，排除自身）。
func Build(in Input) (cport.RebalanceDecision, []risk.OrderIntent, error) {
	// 1. as_of 规范化
	asOf, err := normalizeAsOf(in.AsOf)
	if err != nil {
		return cport.RebalanceDecision{}, nil, err
	}
	// 1（续）. 输入身份：缺了它，产出的决策无法回答「用的哪份数据 / 看到什么」。
	if err := validateInputIdentities(in); err != nil {
		return cport.RebalanceDecision{}, nil, err
	}

	held := indexWeights(in.Current)
	target := indexWeights(in.Target)

	// 3. 组合身份：唯一实现是 `policy.SnapshotHash`。空组合传空切片，
	//    不传 nil（不把「判空」这件事丢给被调用方）。
	fromHash, err := policy.SnapshotHash(in.CurrentCashRatio, nonNilHoldings(in.Current))
	if err != nil {
		return cport.RebalanceDecision{}, nil, fmt.Errorf("rebalance: from_portfolio_hash: %w", err)
	}
	targetHash, err := policy.SnapshotHash(in.TargetCashRatio, nonNilHoldings(in.Target))
	if err != nil {
		return cport.RebalanceDecision{}, nil, fmt.Errorf("rebalance: target_portfolio_hash: %w", err)
	}

	d := cport.RebalanceDecision{
		RunID:               strings.TrimSpace(in.RunID),
		DefinitionHash:      strings.TrimSpace(in.DefinitionHash),
		PolicyHash:          strings.TrimSpace(in.PolicyHash),
		DatasetSnapshotHash: strings.TrimSpace(in.DatasetSnapshotHash),
		InfoSetHash:         strings.TrimSpace(in.InfoSetHash),
		AsOf:                asOf.Format(time.RFC3339),
		FromPortfolioHash:   fromHash,
		TargetPortfolioHash: targetHash,
		Orders:              []cport.OrderLeg{},
		Reasons:             []cport.LegReason{},
		Rejected:            []cport.RiskRejection{},
	}

	// 4. decision_id：先算出身份，失败决策同样有身份（否则账本无法回溯「哪笔被拒」）。
	d.DecisionID, err = deriveDecisionID(d)
	if err != nil {
		return cport.RebalanceDecision{}, nil, err
	}

	// 2. 决策级 fail-closed 判定（表序从上到下，先报的为准）。
	if !isLowerHex(d.DefinitionHash, 64) {
		return failClosed(d, cport.FailureReasonMissingDefinition)
	}
	if !isLowerHex(d.PolicyHash, 64) {
		return failClosed(d, cport.FailureReasonMissingPolicy)
	}
	if sumWeights(held) > 1+1e-9 || sumWeights(target) > 1+1e-9 {
		return failClosed(d, cport.FailureReasonWeightSumExceedsOne)
	}
	if len(in.Target) == 0 && in.TargetCashRatio == 0 {
		return failClosed(d, cport.FailureReasonUniverseEmpty)
	}
	if len(in.Target) == 0 && in.TargetCashRatio < 1-1e-9 {
		return failClosed(d, cport.FailureReasonEmptyTarget)
	}

	// 5. 腿与原因（重算 Δ 是唯一产者）
	legs := buildLegs(held, target)

	// 6. 成本与换手：`est_cost = Σ(|Δ| × 对应费率)`；
	//    `est_turnover = Σ|Δ| / 2`——**单边口径**：买腿与卖腿各算一次名义额，
	//    除以 2 得到「被换掉的那一份」，与 `policy.MaxTurnover` 同尺度。
	estCost, estTurnover := estimate(legs, in.Cost)

	for _, leg := range legs {
		if math.Abs(leg.delta) <= deltaEpsilon {
			continue
		}
		if !hasPositivePrice(in.Prices, leg.symbol) {
			return failClosed(d, cport.FailureReasonNoPrice)
		}
	}
	if estTurnover > in.MaxTurnover {
		// 整笔不执行：把「为什么」留在决策上（估计值本身是事实），orders 必须为空。
		d.EstCost, d.EstTurnover = estCost, estTurnover
		return failClosed(d, cport.FailureReasonTurnoverExceeded)
	}

	if err := checkReasons(legs, in.PolicyReasons); err != nil {
		return cport.RebalanceDecision{}, nil, err
	}
	if math.IsNaN(in.Nav) || math.IsInf(in.Nav, 0) || in.Nav <= 0 {
		return cport.RebalanceDecision{}, nil, fmt.Errorf("%w: nav 必须是有限正数，得到 %v", ErrInputInvalid, in.Nav)
	}

	// 5（续）/ 7. 原因与订单腿：原因用重算结果（与 harness 的 Δ 同源），
	//    policy 的只作校验；`orders` 一标的一腿，不许为了省成本合并/抵消。
	d.Reasons = append(d.Reasons, legReasons(legs)...)
	d.Orders = append(d.Orders, orderLegs(legs)...)

	// 8/9/6. 初始 rejected 为空数组；成本与换手已 6 位归一。
	d.EstCost, d.EstTurnover = estCost, estTurnover
	d.ContentHash, err = HashDecision(d)
	if err != nil {
		return cport.RebalanceDecision{}, nil, err
	}

	intents, err := orderIntents(d, asOf, in)
	if err != nil {
		return cport.RebalanceDecision{}, nil, err
	}
	return d, intents, nil
}

// HashDecision 派生 `content_hash`（`tellurion.portfolio.rebalance/v1`）。
//
// 字段序 = `contracts/portfolio.RebalanceDecision` 的**声明序**，排除 `content_hash`
// 自身（写进去立刻自指）；`orders` / `reasons` / `rejected` 空数组写 `[]`（不省键）。
func HashDecision(d cport.RebalanceDecision) (string, error) {
	body, err := canonicalBytes(d)
	if err != nil {
		return "", err
	}
	return hashOf(DomainRebalance, body), nil
}

// WithRejections 把风控裁决回写进决策（返回新值，**不改入参**）。
//
// `rejected` 按 `leg_index` 升序（同一腿被多道闸门拒绝时保持调用方给的先后）
// 入 canonical，因此回写后 `content_hash` 必须重算——否则账本里的 hash
// 描述的不是这条决策。
func WithRejections(d cport.RebalanceDecision, rejected []cport.RiskRejection) (cport.RebalanceDecision, error) {
	out := cloneDecision(d)
	sorted := append([]cport.RiskRejection{}, rejected...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].LegIndex < sorted[j].LegIndex })
	for i, r := range sorted {
		if r.LegIndex < 0 || r.LegIndex >= len(out.Orders) {
			return cport.RebalanceDecision{}, fmt.Errorf("%w: rejected[%d].leg_index=%d 不在 orders[0,%d) 内",
				ErrRejectionInvalid, i, r.LegIndex, len(out.Orders))
		}
		if strings.TrimSpace(r.Gate) == "" {
			return cport.RebalanceDecision{}, fmt.Errorf("%w: rejected[%d].gate 为空", ErrRejectionInvalid, i)
		}
		if strings.TrimSpace(r.Reason) == "" {
			return cport.RebalanceDecision{}, fmt.Errorf("%w: rejected[%d].reason 为空", ErrRejectionInvalid, i)
		}
	}
	out.Rejected = sorted
	hash, err := HashDecision(out)
	if err != nil {
		return cport.RebalanceDecision{}, err
	}
	out.ContentHash = hash
	if err := out.Validate(); err != nil {
		return cport.RebalanceDecision{}, fmt.Errorf("%w: %v", ErrRejectionInvalid, err)
	}
	return out, nil
}

// failClosed 产出「带 failure_reason、无任何可执行腿」的决策（不返回决策级 error）。
//
// `reasons` 写成**空数组**（不是 nil）：失败原因由 `failure_reason` 唯一承载，
// `reasons` 不复述——`reasons` 是「逐标的处置」，只在决策成立时有意义。
//
// 唯一的 error 出口是 content_hash 无法派生（输入无法 canonical 化，例如权重
// 超过 6 位小数）：那时宁可红，也不留一条「hash 为空、无法判定字节」的决策。
func failClosed(d cport.RebalanceDecision, reason cport.FailureReason) (cport.RebalanceDecision, []risk.OrderIntent, error) {
	d.FailureReason = reason
	d.Orders = []cport.OrderLeg{}
	// 原因由 `failure_reason` 唯一承载，`reasons` 不复述（设计 §2.3）。
	d.Reasons = []cport.LegReason{}
	d.Rejected = []cport.RiskRejection{}
	hash, err := HashDecision(d)
	if err != nil {
		return cport.RebalanceDecision{}, nil, fmt.Errorf("rebalance: 失败决策无法派生 content_hash：%w", err)
	}
	d.ContentHash = hash
	return d, nil, nil
}

// normalizeAsOf 要求 UTC 且秒级（设计 §3.2 规则 5）；零值也拒。
func normalizeAsOf(t time.Time) (time.Time, error) {
	if t.IsZero() {
		return time.Time{}, fmt.Errorf("%w: 零值", ErrAsOfInvalid)
	}
	if t.Location() != time.UTC || t.Nanosecond() != 0 {
		return time.Time{}, fmt.Errorf("%w: 得到 %s（location=%s, nanos=%d）",
			ErrAsOfInvalid, t.Format(time.RFC3339Nano), t.Location(), t.Nanosecond())
	}
	return t, nil
}

// validateInputIdentities 校验账本的两项输入身份（64 位小写 hex）。
//
// 这是**装配错误**（`ErrInputIdentityMissing`），不是 `failure_reason`：数据快照 /
// 信息集是决策的前置条件，缺了它连「哪份数据」都说不清，产出一条决策只会让
// 读账的人去反查一个不该存在的输入。
func validateInputIdentities(in Input) error {
	if !isLowerHex(strings.TrimSpace(in.DatasetSnapshotHash), 64) {
		return fmt.Errorf("%w: dataset_snapshot_hash=%q 不是 64 位小写 hex",
			ErrInputIdentityMissing, in.DatasetSnapshotHash)
	}
	if !isLowerHex(strings.TrimSpace(in.InfoSetHash), 64) {
		return fmt.Errorf("%w: info_set_hash=%q 不是 64 位小写 hex",
			ErrInputIdentityMissing, in.InfoSetHash)
	}
	return nil
}

// indexWeights 把持仓变成 symbol → 权重。
//
// 返回的 map 只用于**查值**（`cur[symbol]`），从不用于遍历决定顺序：
// 输出顺序一律由排过序的 symbol 列表决定。
func indexWeights(holdings []cdom.TargetHolding) map[string]float64 {
	out := make(map[string]float64, len(holdings))
	for _, h := range holdings {
		out[strings.TrimSpace(h.Symbol)] = h.Weight
	}
	return out
}

// nonNilHoldings 让 `policy.SnapshotHash` 收到空切片而不是 nil（空组合写 `[]`）。
func nonNilHoldings(holdings []cdom.TargetHolding) []cdom.TargetHolding {
	if holdings == nil {
		return []cdom.TargetHolding{}
	}
	return holdings
}

// sumWeights 是权重和（用于 `Σ > 1+1e-9` 判定）。
func sumWeights(weights map[string]float64) float64 {
	sum := 0.0
	for _, w := range weights {
		sum += w
	}
	return sum
}

// buildLegs 取 union(当前, 目标) 并按 symbol 升序逐条算 Δ 与原因。
func buildLegs(current, target map[string]float64) []legRow {
	symbols := unionSymbols(current, target)
	out := make([]legRow, 0, len(symbols))
	for _, symbol := range symbols {
		cur := current[symbol]
		tgt := target[symbol]
		delta := tgt - cur
		out = append(out, legRow{
			symbol:  symbol,
			current: cur,
			target:  tgt,
			delta:   delta,
			reason:  reasonFor(cur, tgt, delta),
		})
	}
	return out
}

// unionSymbols 返回两侧 symbol 的并集（升序、去重）。map 只用于收集，
// 顺序由 `sort.Strings` 唯一决定。
func unionSymbols(current, target map[string]float64) []string {
	seen := make(map[string]struct{}, len(current)+len(target))
	for symbol := range current {
		seen[symbol] = struct{}{}
	}
	for symbol := range target {
		seen[symbol] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for symbol := range seen {
		out = append(out, symbol)
	}
	sort.Strings(out)
	return out
}

// reasonFor 按 Δ 给原因（施工单规则 5 的判定表，顺序即优先级）。
func reasonFor(current, target, delta float64) cport.LegReasonCode {
	switch {
	case math.Abs(delta) <= deltaEpsilon:
		return cport.LegReasonHoldInBand
	case current == 0 && target > 0:
		return cport.LegReasonOpen
	case current > 0 && target == 0:
		return cport.LegReasonClose
	case delta > 0:
		return cport.LegReasonIncrease
	default:
		return cport.LegReasonReduce
	}
}

// legReasons 把腿映射成 `LegReason`（**所有** union symbol 都有原因，含 hold_in_band）。
func legReasons(legs []legRow) []cport.LegReason {
	out := make([]cport.LegReason, 0, len(legs))
	for _, leg := range legs {
		out = append(out, cport.LegReason{Symbol: leg.symbol, Reason: leg.reason})
	}
	return out
}

// orderLegs 把 `|Δ| > 1e-9` 的腿映射成订单腿（一标的一腿，按 symbol 升序）。
func orderLegs(legs []legRow) []cport.OrderLeg {
	out := make([]cport.OrderLeg, 0, len(legs))
	for _, leg := range legs {
		if math.Abs(leg.delta) <= deltaEpsilon {
			continue
		}
		out = append(out, cport.OrderLeg{
			Symbol:      leg.symbol,
			Side:        sideFor(leg.delta),
			DeltaWeight: round6(leg.delta),
			ToWeight:    round6(leg.target),
		})
	}
	return out
}

// sideFor：Δ > 0 买，Δ < 0 卖（符号与 side 一致，设计 §2.3）。
func sideFor(delta float64) cport.LegSide {
	if delta > 0 {
		return cport.LegSideBuy
	}
	return cport.LegSideSell
}

// estimate 计算 `est_cost` 与 `est_turnover`（都 6 位小数归一）。
//
// `est_cost` 是 **占 NAV 的比例**：每个调仓标的付 `|Δ| × 费率`，买腿用
// `BuyRate()`（佣金 + 滑点），卖腿用 `SellRate()`（+ 印花税）。费率唯一真相
// 在 `pkg/execution.CostModel` / contracts `fees`，这里只收折算好的比率。
//
// `est_turnover = Σ|Δ| / 2` 是**单边口径**：买卖两侧各计一次名义额，除以 2
// 才是「组合被换掉的那一份」，与 `policy.MaxTurnover`（单次调仓名义额 / 总资产）
// 同尺度。
func estimate(legs []legRow, cost policy.CostRates) (estCost, estTurnover float64) {
	costSum := 0.0
	turnover := 0.0
	for _, leg := range legs {
		if math.Abs(leg.delta) <= deltaEpsilon {
			continue
		}
		abs := math.Abs(leg.delta)
		if leg.delta > 0 {
			costSum += abs * cost.BuyRate()
		} else {
			costSum += abs * cost.SellRate()
		}
		turnover += abs
	}
	return round6(costSum), round6(turnover / 2)
}

// checkReasons 按**三桶**交叉校验 policy 的逐标的原因（设计 §2.3「reasons 三桶一致性」）。
//
// 唯一产者是 `buildLegs` 的重算结果；policy 的只在下面两桶里被校验。全量「逐
// symbol 必须与 policy 一致」会误拒一种合法差异：**持有却被 `max_positions`
// 淘汰**的标，policy 给 `excluded_rank`，重算给 `close`——两者都是对的。
//
//	桶1（持有且不在 target）⇒ 重算 `close`；**不校验** policy 值
//	     （`excluded_rank` / `excluded_no_price` / `excluded_not_in_universe` 都不算冲突）；
//	桶2（不持有且不在 target）⇒ policy 必须给 `excluded_rank` / `excluded_no_price` /
//	     `excluded_not_in_universe` 之一，否则不合法（它既没被买入也没被卖出，
//	     只能是「被排除」，policy 说不出原因说明两边看到的输入不是同一份）；
//	桶3（在 target）⇒ 按 Δ 得 `open` / `increase` / `reduce` / `hold_in_band`；
//	     policy 给 `hold_in_band` 时 `|Δ| ≤ 1e-9`（否则「说不动」与「要动」直接矛盾）。
//
// 结构错误（重复 symbol / 出现在 policy 但不属于 union）一律拒：那不是桶间差异，
// 是两边的标的集合对不上。
func checkReasons(legs []legRow, given []cport.LegReason) error {
	inUnion := make(map[string]struct{}, len(legs))
	for _, leg := range legs {
		inUnion[leg.symbol] = struct{}{}
	}
	byCode := make(map[string]cport.LegReasonCode, len(given))
	for i, reason := range given {
		if _, dup := byCode[reason.Symbol]; dup {
			return fmt.Errorf("%w: policy reasons 重复出现 symbol=%q（index=%d）",
				ErrReasonsInconsistent, reason.Symbol, i)
		}
		if _, ok := inUnion[reason.Symbol]; !ok {
			return fmt.Errorf("%w: symbol=%q 出现在 policy reasons 里但不在 union(当前,目标)",
				ErrReasonsInconsistent, reason.Symbol)
		}
		byCode[reason.Symbol] = reason.Reason
	}
	for _, leg := range legs {
		held := leg.current > deltaEpsilon
		inTarget := leg.target > deltaEpsilon
		code, hasPolicy := byCode[leg.symbol]
		switch {
		case held && !inTarget:
			// 桶1：重算即 `close`。policy 侧可能是 `excluded_rank` /
			// `excluded_not_in_universe`（被 max_positions 或股票池淘汰），
			// 这类跨桶差异不算冲突——**不校验**。
			continue
		case !held && !inTarget:
			// 桶2：不在任何一侧的持仓里，只能是「被排除」。
			if !hasPolicy {
				return fmt.Errorf("%w: symbol=%q 未被持有且不在 target，policy 没给排除原因",
					ErrReasonsInconsistent, leg.symbol)
			}
			switch code {
			case cport.LegReasonExcludedRank, cport.LegReasonExcludedNoPrice,
				cport.LegReasonExcludedNotInUniverse:
				// 合法：policy 说明它为何不进目标组合。
			default:
				return fmt.Errorf("%w: symbol=%q 未被持有且不在 target，policy 给 %q，期望 excluded_rank / excluded_no_price / excluded_not_in_universe",
					ErrReasonsInconsistent, leg.symbol, code)
			}
		default:
			// 桶3：在 target。重算按 Δ 给 open/increase/reduce/hold_in_band；
			// policy 只在 `hold_in_band` 时被校验（「不动」必须真的是不动）。
			if hasPolicy && code == cport.LegReasonHoldInBand && math.Abs(leg.delta) > deltaEpsilon {
				return fmt.Errorf("%w: symbol=%q policy 说 hold_in_band，但 |Δ|=%v 超过 %v",
					ErrReasonsInconsistent, leg.symbol, math.Abs(leg.delta), deltaEpsilon)
			}
		}
	}
	return nil
}

// hasPositivePrice 报告 symbol 是否有可用正价格（缺失 / 0 / 负 / NaN / Inf 都算无价）。
func hasPositivePrice(prices map[string]float64, symbol string) bool {
	price, ok := prices[symbol]
	if !ok {
		return false
	}
	if math.IsNaN(price) || math.IsInf(price, 0) {
		return false
	}
	return price > 0
}

// orderIntents 把订单腿转成 `risk.OrderIntent`（每腿一条）。
//
// `Qty = floor(|Δw| * Nav / price / 100) * 100`（A 股整手）：不足一手（= 0 股）
// 的腿**不产订单意图**——它记在报告里，不记 `rejected`（那是风控的地盘，
// 组合层没有资格替风控拒单）。
//
// `OrderID` 是内容派生的幂等键（可回链 `quant.orders`）；`DecisionID` 原样
// 携带——生成点唯一，装配层 / 执行层不得再生成一次（设计 §5.3）。
func orderIntents(d cport.RebalanceDecision, asOf time.Time, in Input) ([]risk.OrderIntent, error) {
	intents := make([]risk.OrderIntent, 0, len(d.Orders))
	for _, leg := range d.Orders {
		price := in.Prices[leg.Symbol]
		qty := math.Floor(math.Abs(leg.DeltaWeight)*in.Nav/price/lotSize) * lotSize
		if qty == 0 || math.IsNaN(qty) || math.IsInf(qty, 0) {
			continue
		}
		orderID, err := deriveOrderIntentID(d.DecisionID, leg.Symbol, leg.Side)
		if err != nil {
			return nil, err
		}
		intents = append(intents, risk.OrderIntent{
			OrderID:    orderID,
			RunID:      d.RunID,
			DecisionID: d.DecisionID,
			Symbol:     leg.Symbol,
			Side:       directionFor(leg.Side),
			OrderType:  domain.OrderTypeMarket,
			Qty:        qty,
			// 市价单没有限价（`risk.OrderIntent.Price` 的语义：限价单的限价）。
			Price: 0,
			Ts:    asOf,
		})
	}
	return intents, nil
}

// directionFor 把腿方向映射成订单方向：buy → long，sell → close。
func directionFor(side cport.LegSide) cdom.Direction {
	if side == cport.LegSideBuy {
		return cdom.DirectionLong
	}
	return cdom.DirectionClose
}

// round6 把值归一到 6 位小数（半值远离零，确定性；`-0` 吃成 `0`）。
func round6(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	rounded := math.Round(v*weightScale) / weightScale
	if rounded == 0 {
		return 0
	}
	return rounded
}

// isLowerHex 报告 s 是否恰好 n 位 [0-9a-f]。
func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

package risk

// blacklist.go —— v2 治理黑名单（V-31.P4 / ADR-046 D4）在 core 的**消费面**。
//
// 边界（ADR-046 D4）：
//   - 名单真相与审批面在 tellurion-risk（录入 / 申诉 / 审批 / 移除，见 risk 仓
//     `internal/rule/blacklist*.go` 与 `internal/pgstore/blacklist.go`）；
//   - core 只从快照拿到 `governance_blacklist` 的 `list_id` / `list_version_hash` /
//     `as_of` / `source_policy`，再按 `list_version_hash` **内容寻址**解析名单；
//   - 本文件不建第二套名单存储、不做审批，只做只读视图 + 内容校验 + 时点判定。
//
// 失败口径：名单缺失 / 读取失败 / 哈希不符 / 内容畸形 ⇒ fail-closed（拒绝该笔买单），
// 不得静默当作「无名单」。
//
// 「按公告时间生效」（V-31.P5 的同一把尺子，订单闸门也照用）：
//   - 公告时间之前，该条目对决策不可见（禁止「入库即生效」）；
//   - 生效窗口 `[effective_from, expires_at)` 之外不拦截；
//   - `removed`（复核/申诉后的显式移除）不拦截。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
)

// DomainBlacklistListHash 是名单内容 hash 的域标签，转自 contracts。
//
// 保留这个名字只是为了 core 内的既有引用不炸；**值的唯一真相在 contracts**
// （`risk.DomainBlacklistListHash`）。两份实现并发存在就是静默不一致的温床：
// 任一侧改了编码口径，生产者与消费者会各算出一个「自洽」的 hash，而错配
// 只在某次真实拒单时才暴露。这里只剩转发。
const DomainBlacklistListHash = contractsrisk.DomainBlacklistListHash

// 名单条目状态（转自 contracts 的同一份冻结词表）。
const (
	// BlacklistStatusActive 生效中：仍可能拦截。
	BlacklistStatusActive = contractsrisk.BlacklistStatusActive
	// BlacklistStatusRemoved 已移除：复核/申诉后的显式状态，不再拦截。
	BlacklistStatusRemoved = contractsrisk.BlacklistStatusRemoved
)

// BlacklistSourcePolicyFailClosed 是名单源失败时唯一允许的策略（ADR-046 D4）。
const BlacklistSourcePolicyFailClosed = "fail_closed"

// BlacklistEntry 是名单条目在 core 的只读视图（wire 与 risk 仓
// `rule.BlacklistEntry` / `risk.blacklist_entries` 逐字段一致）。
//
// 它不是「第二套名单模型」：字段集由 risk 仓冻结，core 只读；任何写路径仍在 risk。
type BlacklistEntry struct {
	Symbol        string    `json:"symbol"`
	Reason        string    `json:"reason"`
	Source        string    `json:"source"`
	AnnounceTime  time.Time `json:"announce_time"`
	EffectiveFrom time.Time `json:"effective_from"`
	ExpiresAt     time.Time `json:"expires_at"`
	Severity      string    `json:"severity,omitempty"`
	Reviewer      string    `json:"reviewer,omitempty"`
	Status        string    `json:"status"`
}

// BlacklistList 是一份按 `list_version_hash` 内容寻址的名单内容。
type BlacklistList struct {
	ListID  string           `json:"list_id"`
	Entries []BlacklistEntry `json:"entries"`
}

// BlockingAt 报告条目在 `at` 时点是否生效拦截。
//
// 四个条件缺一不可：状态 active、已公告（`announce_time <= at`）、进入生效窗口、
// 未过期。零值时间视为畸形（不入拦截，但 `Hash()` 会先把它拒掉，见下方）。
func (e BlacklistEntry) BlockingAt(at time.Time) bool {
	if e.Status != BlacklistStatusActive {
		return false
	}
	if e.AnnounceTime.IsZero() || e.EffectiveFrom.IsZero() || e.ExpiresAt.IsZero() {
		return false
	}
	// 公告时间之前不得使用：这是「按公告时间生效」的硬边界，也是 PIT 的同一谓词。
	if at.Before(e.AnnounceTime) {
		return false
	}
	return !at.Before(e.EffectiveFrom) && at.Before(e.ExpiresAt)
}

// BlockingEntry 返回 symbol 在 `at` 时点生效拦截的条目。
//
// 同一 symbol 在名单里应唯一（risk 侧 `blacklist_entries` 以 symbol 为主键）；
// `Hash()` 会拒掉重复 symbol，因此这里命中即返回。
func (l BlacklistList) BlockingEntry(symbol string, at time.Time) (BlacklistEntry, bool) {
	for _, e := range l.Entries {
		if e.Symbol != symbol {
			continue
		}
		if e.BlockingAt(at) {
			return e, true
		}
	}
	return BlacklistEntry{}, false
}

// Hash 由名单内容派生 `list_version_hash`（64 位小写 hex）。
//
// **薄转发** contracts 的同名实现：编码口径（条目按 symbol 升序、固定字段序 JSON、
// 长度前缀帧拼接、时间折算 UTC）与畸形拒绝（缺字段 / 未知状态 / 重复 symbol /
// 时间倒序）全部住在契约层。core 只做类型映射，不再自己算一遍 —— 两份实现并发
// 存在时，任一侧口径漂移都会让生产者与消费者各得到一个「自洽」的 hash，
// 而错配要等到某次真实拒单才暴露。
func (l BlacklistList) Hash() (string, error) {
	entries := make([]contractsrisk.BlacklistEntry, len(l.Entries))
	for i, e := range l.Entries {
		entries[i] = contractsrisk.BlacklistEntry{
			Symbol:        e.Symbol,
			Reason:        e.Reason,
			Source:        e.Source,
			AnnounceTime:  e.AnnounceTime,
			EffectiveFrom: e.EffectiveFrom,
			ExpiresAt:     e.ExpiresAt,
			Severity:      e.Severity,
			Reviewer:      e.Reviewer,
			Status:        e.Status,
		}
	}
	hash, err := contractsrisk.BlacklistList{ListID: l.ListID, Entries: entries}.Hash()
	if err != nil {
		return "", err
	}
	return hash, nil
}

// BlacklistReader 是按 `list_version_hash` 解析名单内容的依赖（装配期注入）。
//
// 返回的 `BlacklistList` 必须带 `ListID`；消费方会：
//  1. 比对 `ListID` 与快照 params 的 `list_id`（不符 ⇒ 拒绝）；
//  2. 重新派生 `Hash()` 与快照 params 的 `list_version_hash` 比对（不符 ⇒ 拒绝）。
//
// 读取失败一律由调用方翻译成拒绝，不做「查不到就当空名单」。
type BlacklistReader interface {
	ResolveBlacklist(ctx context.Context, listVersionHash string) (BlacklistList, error)
}

// BlacklistPolicy 是快照里 `governance_blacklist` 规则的 params 视图。
//
// `Policy.Blacklist == nil` 表示该部署未启用黑名单族（可选族，ADR-046 D1）；
// 一旦非 nil，任何解析/校验失败都必须拒绝，而不是回落成「未启用」。
type BlacklistPolicy struct {
	ListID          string
	ListVersionHash string
	AsOf            time.Time
	SourcePolicy    string
}

// Validate 是装配期自洽检查（与 risk 仓冻结词典同口径）。
func (b BlacklistPolicy) Validate() error {
	if strings.TrimSpace(b.ListID) == "" {
		return fmt.Errorf("risk policy: governance_blacklist list_id is required")
	}
	if err := validateSHA256Hex("governance_blacklist list_version_hash", b.ListVersionHash); err != nil {
		return err
	}
	if b.AsOf.IsZero() {
		return fmt.Errorf("risk policy: governance_blacklist as_of is required")
	}
	if b.SourcePolicy != BlacklistSourcePolicyFailClosed {
		return fmt.Errorf("risk policy: governance_blacklist source_policy %q is not %q（源失败不得静默当作无名单）",
			b.SourcePolicy, BlacklistSourcePolicyFailClosed)
	}
	return nil
}

// parseBlacklistPolicy 严格解析 `governance_blacklist` 的 params。
//
// 键集合由 `DisallowUnknownFields` 冻结（未知键 ⇒ 拒），必填项与取值域按
// risk 仓参数字典补齐；`as_of` 必须是 RFC3339。
func parseBlacklistPolicy(rule contractsrisk.SnapshotRule) (*BlacklistPolicy, error) {
	dec := json.NewDecoder(bytes.NewReader(rule.Params))
	dec.DisallowUnknownFields()
	var wire struct {
		ListID          string `json:"list_id"`
		ListVersionHash string `json:"list_version_hash"`
		AsOf            string `json:"as_of"`
		SourcePolicy    string `json:"source_policy"`
	}
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("risk policy: governance_blacklist params: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("risk policy: governance_blacklist params has trailing content")
	}
	asOf, err := time.Parse(time.RFC3339, wire.AsOf)
	if err != nil {
		return nil, fmt.Errorf("risk policy: governance_blacklist as_of %q is not RFC3339: %w", wire.AsOf, err)
	}
	p := &BlacklistPolicy{
		ListID:          wire.ListID,
		ListVersionHash: wire.ListVersionHash,
		AsOf:            asOf,
		SourcePolicy:    wire.SourcePolicy,
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

// validateSHA256Hex 校验 64 位小写 hex（与 risk 仓 `ParamFormatSHA256Hex` 同口径）。
func validateSHA256Hex(name, s string) error {
	if len(s) != 64 {
		return fmt.Errorf("risk policy: %s %q is not 64 lowercase hex", name, s)
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("risk policy: %s %q is not 64 lowercase hex", name, s)
		}
	}
	return nil
}

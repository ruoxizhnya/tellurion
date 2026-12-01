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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
)

// DomainBlacklistListHash 是名单内容 hash 的域标签。与风控快照 hash 一样，
// 它是内容寻址的域分隔前缀；改它 = 已登记的 `list_version_hash` 全部作废。
const DomainBlacklistListHash = "tellurion.risk_blacklist_list.v1"

// 名单条目状态（与 tellurion-risk `internal/rule/blacklist.go` 同词表）。
const (
	// BlacklistStatusActive 生效中：仍可能拦截。
	BlacklistStatusActive = "active"
	// BlacklistStatusRemoved 已移除：复核/申诉后的显式状态，不再拦截。
	BlacklistStatusRemoved = "removed"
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
// 编码口径（生产者与消费者必须一致）：
//   - 条目按 symbol 升序（升序消除书写顺序差异，内容相同必同 hash）；
//   - 每条按本结构体的固定字段序做 JSON 编码（时间统一折算 UTC）；
//   - 用长度前缀帧拼接，避免字段值里的分隔符造成歧义。
//
// 列表内容畸形（缺 symbol/reason/source、缺有效期、时间倒序、未知状态、重复 symbol）
// 一律返回错误：畸形名单不能被当成「没有名单」放过去。
func (l BlacklistList) Hash() (string, error) {
	entries := make([]BlacklistEntry, len(l.Entries))
	copy(entries, l.Entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Symbol < entries[j].Symbol })

	var b strings.Builder
	b.WriteString(DomainBlacklistListHash)
	b.WriteByte('\n')
	writeBlacklistField(&b, "entry_count", strconv.Itoa(len(entries)))
	for i, e := range entries {
		if e.Symbol == "" {
			return "", fmt.Errorf("blacklist list %q: entry #%d has no symbol", l.ListID, i)
		}
		if strings.TrimSpace(e.Reason) == "" {
			return "", fmt.Errorf("blacklist list %q: entry %s has no reason", l.ListID, e.Symbol)
		}
		if strings.TrimSpace(e.Source) == "" {
			return "", fmt.Errorf("blacklist list %q: entry %s has no source", l.ListID, e.Symbol)
		}
		if e.AnnounceTime.IsZero() {
			return "", fmt.Errorf("blacklist list %q: entry %s has no announce_time（无公告时间无法做 PIT 判定）", l.ListID, e.Symbol)
		}
		if e.EffectiveFrom.IsZero() || e.ExpiresAt.IsZero() {
			return "", fmt.Errorf("blacklist list %q: entry %s has no validity window", l.ListID, e.Symbol)
		}
		if !e.ExpiresAt.After(e.EffectiveFrom) {
			return "", fmt.Errorf("blacklist list %q: entry %s expires_at must be after effective_from", l.ListID, e.Symbol)
		}
		if e.Status != BlacklistStatusActive && e.Status != BlacklistStatusRemoved {
			return "", fmt.Errorf("blacklist list %q: entry %s status %q is not active/removed", l.ListID, e.Symbol, e.Status)
		}
		if i > 0 && entries[i-1].Symbol == e.Symbol {
			return "", fmt.Errorf("blacklist list %q: duplicate symbol %s", l.ListID, e.Symbol)
		}
		canonical := e
		canonical.AnnounceTime = e.AnnounceTime.UTC()
		canonical.EffectiveFrom = e.EffectiveFrom.UTC()
		canonical.ExpiresAt = e.ExpiresAt.UTC()
		raw, err := json.Marshal(canonical)
		if err != nil {
			return "", fmt.Errorf("blacklist list %q: entry %s cannot be canonicalised: %w", l.ListID, e.Symbol, err)
		}
		writeBlacklistField(&b, "entry", string(raw))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}

// writeBlacklistField 写一帧 `len(key):key=len(value):value\n`（与快照 hash 同构）。
func writeBlacklistField(b *strings.Builder, key, value string) {
	fmt.Fprintf(b, "%d:%s=%d:%s\n", len(key), key, len(value), value)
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

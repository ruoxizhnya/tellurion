package risk

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E-V31-2（I-V31.P4）：订单侧治理黑名单闸门。
//
// 判据（ADR-046 D4）：
//   - 命中名单的买单 ⇒ 拒绝（卖出/减仓放行，避免无法退出）；
//   - 名单按**公告时间**生效，公告前不得拦截（禁止「入库即生效」）；
//   - 名单读取失败 / 哈希不符 / 内容畸形 / 未注入读取器 ⇒ fail-closed；
//   - 快照没有 governance_blacklist 族 ⇒ 闸门不启用（可选族，ADR-046 D1）。

// fakeBlacklistReader 是 BlacklistReader 的测试替身。
type fakeBlacklistReader struct {
	list     BlacklistList
	err      error
	seenHash string
}

func (f *fakeBlacklistReader) ResolveBlacklist(_ context.Context, listVersionHash string) (BlacklistList, error) {
	f.seenHash = listVersionHash
	if f.err != nil {
		return BlacklistList{}, f.err
	}
	return f.list, nil
}

func mustBlacklist(t *testing.T, list BlacklistList) (BlacklistList, string) {
	t.Helper()
	hash, err := list.Hash()
	require.NoError(t, err, "测试名单必须可内容寻址")
	return list, hash
}

// governanceParamsJSON 生成与名单内容自洽的 governance_blacklist params。
func governanceParamsJSON(t *testing.T, list BlacklistList, hash string) string {
	t.Helper()
	return fmt.Sprintf(
		`{"as_of":"2026-03-01T00:00:00Z","list_id":%q,"list_version_hash":%q,"source_policy":"fail_closed"}`,
		list.ListID, hash)
}

// snapshotWithBlacklist 在四类旧规则之上追加一条 governance_blacklist（可选族）。
func snapshotWithBlacklist(t *testing.T, params string) []byte {
	t.Helper()
	rules := fourRules(contractsrisk.ScopeStrategy)
	rules = append(rules, rule("rs-blacklist", contractsrisk.RuleTypeGovernanceBlacklist, withParams(params)))
	return snapshotJSON(t, rules)
}

func blacklistGate(t *testing.T, params string, reader BlacklistReader) *StandardRiskEngine {
	t.Helper()
	policy, err := PolicyFromSnapshot(snapshotWithBlacklist(t, params))
	require.NoError(t, err)
	require.NotNil(t, policy.Blacklist, "快照里的 governance_blacklist 必须被解析进 Policy")

	engine, err := NewStandardRiskEngine(policy, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil,
		WithBlacklistReader(reader))
	require.NoError(t, err)
	return engine
}

func entry(symbol string, announce, effective, expires time.Time, status string) BlacklistEntry {
	return BlacklistEntry{
		Symbol:        symbol,
		Reason:        "regulator penalty",
		Source:        "csrc",
		AnnounceTime:  announce,
		EffectiveFrom: effective,
		ExpiresAt:     expires,
		Status:        status,
	}
}

func TestBlacklistGate(t *testing.T) {
	t.Parallel()

	day := func(d int) time.Time { return time.Date(2026, 3, d, 10, 0, 0, 0, time.UTC) }

	t.Run("命中名单的买单被拒，卖出/减仓放行", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
			entry("000001.SZ", day(1), day(1), day(31), BlacklistStatusActive),
		}}
		list, hash := mustBlacklist(t, list)
		reader := &fakeBlacklistReader{list: list}
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash), reader)

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "命中黑名单的买单必须拒绝")
		assert.Contains(t, verdict.Reason, "blacklist")
		assert.Contains(t, verdict.Reason, "000001.SZ")
		assert.Contains(t, verdict.Reason, "regulator penalty")

		rej := VerdictError(verdict)
		var typed *RejectionError
		require.ErrorAs(t, rej, &typed)
		assert.Equal(t, "blacklist", typed.Rule, "拒绝必须归因到黑名单规则")
		assert.True(t, errors.Is(rej, ErrOrderRejected))
		assert.Equal(t, hash, reader.seenHash, "必须按快照里的 list_version_hash 解析名单")

		sell := buyIntent("000001.SZ", 100, 10)
		sell.Side = cdom.DirectionClose
		verdict, err = engine.CheckOrder(context.Background(), sell)
		require.NoError(t, err)
		assert.True(t, verdict.Allowed, "卖出/减仓不得被名单挡住（否则无法退出）")
	})

	t.Run("公告时间之前不生效（禁止入库即生效）", func(t *testing.T) {
		t.Parallel()
		// 公告晚于生效起点：数据可能这样入库，但公告前对决策不可见。
		list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
			entry("000002.SZ", day(5), day(1), day(31), BlacklistStatusActive),
		}}
		list, hash := mustBlacklist(t, list)
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash), &fakeBlacklistReader{list: list})

		before := buyIntent("000002.SZ", 100, 10)
		before.Ts = day(2)
		verdict, err := engine.CheckOrder(context.Background(), before)
		require.NoError(t, err)
		assert.True(t, verdict.Allowed, "公告前不得拦截（否则就是入库即生效 / 前视）")

		after := buyIntent("000002.SZ", 100, 10)
		after.Ts = day(6)
		verdict, err = engine.CheckOrder(context.Background(), after)
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "公告后且落在生效窗口内必须拦截")
	})

	t.Run("未生效/已过期/已移除都放行", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
			entry("000003.SZ", day(1), day(10), day(20), BlacklistStatusActive),
			entry("000004.SZ", day(1), day(1), day(10), BlacklistStatusActive),
			entry("000005.SZ", day(1), day(1), day(31), BlacklistStatusRemoved),
		}}
		list, hash := mustBlacklist(t, list)
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash), &fakeBlacklistReader{list: list})

		cases := []struct {
			symbol string
			ts     time.Time
			why    string
		}{
			{"000003.SZ", day(2), "生效窗口尚未开始"},
			{"000004.SZ", day(15), "已过期"},
			{"000005.SZ", day(2), "已移除"},
		}
		for _, c := range cases {
			intent := buyIntent(c.symbol, 100, 10)
			intent.Ts = c.ts
			verdict, err := engine.CheckOrder(context.Background(), intent)
			require.NoError(t, err)
			assert.True(t, verdict.Allowed, "%s：%s 不应拦截", c.symbol, c.why)
		}
	})

	t.Run("名单读取失败 fail-closed", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10"}
		_, hash := mustBlacklist(t, list)
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash),
			&fakeBlacklistReader{err: errors.New("risk repository unavailable")})

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "名单查不到不得当作无名单")
		assert.Contains(t, verdict.Reason, "risk repository unavailable")
	})

	t.Run("内容哈希不符 fail-closed", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
			entry("000001.SZ", day(1), day(1), day(31), BlacklistStatusActive),
		}}
		list, hash := mustBlacklist(t, list)
		// 读取器返回被篡改的内容（换了 reason），内容地址必然对不上。
		tampered := BlacklistList{ListID: list.ListID, Entries: []BlacklistEntry{
			entry("000001.SZ", day(1), day(1), day(31), BlacklistStatusActive),
		}}
		tampered.Entries[0].Reason = "tampered"
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash), &fakeBlacklistReader{list: tampered})

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "哈希不符必须拒绝")
		assert.Contains(t, verdict.Reason, "hash mismatch")
	})

	t.Run("list_id 不符 fail-closed", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
			entry("000001.SZ", day(1), day(1), day(31), BlacklistStatusActive),
		}}
		list, hash := mustBlacklist(t, list)
		other := list
		other.ListID = "gov-other"
		engine := blacklistGate(t, governanceParamsJSON(t, list, hash), &fakeBlacklistReader{list: other})

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed)
		assert.Contains(t, verdict.Reason, "list id")
	})

	t.Run("名单内容畸形 fail-closed（缺公告时间 = 无法做 PIT）", func(t *testing.T) {
		t.Parallel()
		good := BlacklistList{ListID: "gov-2026w10"}
		_, hash := mustBlacklist(t, good)
		broken := BlacklistList{ListID: good.ListID, Entries: []BlacklistEntry{
			{Symbol: "000001.SZ", Reason: "x", Source: "csrc", EffectiveFrom: day(1), ExpiresAt: day(31), Status: BlacklistStatusActive},
		}}
		engine := blacklistGate(t, governanceParamsJSON(t, good, hash), &fakeBlacklistReader{list: broken})

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "缺公告时间的名单不得被当作空名单放行")
		assert.Contains(t, verdict.Reason, "announce_time")
	})

	t.Run("快照无 governance_blacklist 族时闸门关闭", func(t *testing.T) {
		t.Parallel()
		engine, err := NewStandardRiskEngine(gatePolicy(),
			&fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil,
			WithBlacklistReader(&fakeBlacklistReader{err: errors.New("should not be called")}))
		require.NoError(t, err)

		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.True(t, verdict.Allowed, "未启用黑名单族时不得凭空拦截")
	})

	t.Run("快照带名单但未注入读取器 ⇒ 构造期拒绝开跑", func(t *testing.T) {
		t.Parallel()
		list := BlacklistList{ListID: "gov-2026w10"}
		_, hash := mustBlacklist(t, list)
		policy, err := PolicyFromSnapshot(snapshotWithBlacklist(t, governanceParamsJSON(t, list, hash)))
		require.NoError(t, err)

		_, err = NewStandardRiskEngine(policy, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
		require.Error(t, err, "名单不可解析时唯一诚实的选择是拒绝开跑（ADR-046 D4）")
		assert.Contains(t, err.Error(), "BlacklistReader")
	})
}

// TestPolicyFromSnapshot_GovernanceBlacklist：params 严格解析与失败腿。
func TestPolicyFromSnapshot_GovernanceBlacklist(t *testing.T) {
	t.Parallel()

	const hash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	valid := `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"` + hash + `","source_policy":"fail_closed"}`

	t.Run("合法 params 被解析", func(t *testing.T) {
		p, err := PolicyFromSnapshot(snapshotWithBlacklist(t, valid))
		require.NoError(t, err)
		require.NotNil(t, p.Blacklist)
		assert.Equal(t, "gov", p.Blacklist.ListID)
		assert.Equal(t, hash, p.Blacklist.ListVersionHash)
		assert.Equal(t, BlacklistSourcePolicyFailClosed, p.Blacklist.SourcePolicy)
		assert.Equal(t, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), p.Blacklist.AsOf.UTC())
	})

	bad := map[string]string{
		"未知键":                         `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"` + hash + `","source_policy":"fail_closed","inline_symbols":["600000.SH"]}`,
		"缺 list_id":                   `{"as_of":"2026-03-01T00:00:00Z","list_version_hash":"` + hash + `","source_policy":"fail_closed"}`,
		"缺 list_version_hash":         `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","source_policy":"fail_closed"}`,
		"缺 as_of":                     `{"list_id":"gov","list_version_hash":"` + hash + `","source_policy":"fail_closed"}`,
		"缺 source_policy":             `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"` + hash + `"}`,
		"hash 非 64 位小写":               `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"abc123","source_policy":"fail_closed"}`,
		"hash 大写":                     `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF","source_policy":"fail_closed"}`,
		"as_of 非 RFC3339":             `{"as_of":"2026-03-01 00:00:00","list_id":"gov","list_version_hash":"` + hash + `","source_policy":"fail_closed"}`,
		"source_policy 非 fail_closed": `{"as_of":"2026-03-01T00:00:00Z","list_id":"gov","list_version_hash":"` + hash + `","source_policy":"warn"}`,
	}
	for name, params := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := PolicyFromSnapshot(snapshotWithBlacklist(t, params))
			require.Error(t, err, "畸形 governance_blacklist params 必须拒绝")
		})
	}
}

// TestBlacklistListHash_Canonical：内容寻址的规范化口径。
func TestBlacklistListHash_Canonical(t *testing.T) {
	t.Parallel()

	utc := time.Date(2026, 3, 1, 1, 2, 3, 0, time.UTC)
	loc := time.FixedZone("CST", 8*3600)
	a := BlacklistEntry{Symbol: "000001.SZ", Reason: "r", Source: "s",
		AnnounceTime: utc, EffectiveFrom: utc, ExpiresAt: utc.Add(24 * time.Hour), Status: BlacklistStatusActive}
	b := BlacklistEntry{Symbol: "000002.SZ", Reason: "r", Source: "s",
		AnnounceTime: utc, EffectiveFrom: utc, ExpiresAt: utc.Add(24 * time.Hour), Status: BlacklistStatusActive}
	// 同一时刻的另一种时区书写：内容相同必须同 hash。
	bInLoc := b
	bInLoc.AnnounceTime = utc.In(loc)

	h1, err := (BlacklistList{ListID: "gov", Entries: []BlacklistEntry{a, b}}).Hash()
	require.NoError(t, err)
	h2, err := (BlacklistList{ListID: "gov", Entries: []BlacklistEntry{bInLoc, a}}).Hash()
	require.NoError(t, err)
	assert.Equal(t, h1, h2, "书写顺序/时区表示不得改变内容地址")

	bChanged := b
	bChanged.Reason = "changed"
	h3, err := (BlacklistList{ListID: "gov", Entries: []BlacklistEntry{a, bChanged}}).Hash()
	require.NoError(t, err)
	assert.NotEqual(t, h1, h3, "内容变 ⇒ hash 必须变")

	dup := BlacklistList{ListID: "gov", Entries: []BlacklistEntry{a, a}}
	_, err = dup.Hash()
	require.Error(t, err, "重复 symbol 必须拒绝（否则命中判定不可判定）")
}

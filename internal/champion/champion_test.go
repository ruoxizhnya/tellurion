package champion

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// CORE-V2-P1D-A-CHAMPION-IDENTITY（ODR-076 D2）：P1d 的**机制**半边。
//
// 这里钉住三件事，全部不依赖外部证据（P1b 未过、strategy 两单未落）：
//   1. 同一身份重复计算 hash 恒等 —— 冻结的前提是「可复算」；
//   2. 任一字段改动 ⇒ hash 变 —— 冻结的前提是「改了会被发现」；
//   3. 缺字段 ⇒ 拒绝出 hash —— 不许把半份身份当成冻结值。
//
// **本用例不宣告 V1 已冻结**：冻结清单 `docs/v1-champion.md` 仍须
// `status: unfrozen`，见 TestV1ChampionDocStaysUnfrozen。

// candidateIdentity 是一份**形状合法**的身份样本，用于验证机制。
// 它不是任何真实 champion 的冻结值（版本 hash / run_spec_hash 都是占位）。
func candidateIdentity() Identity {
	return Identity{
		StrategyRef:         "builtin:momentum@v1",
		VersionHash:         "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		RunSpecHash:         "sha256:2222222222222222222222222222222222222222222222222222222222222222",
		DatasetSnapshotHash: "sha256:3333333333333333333333333333333333333333333333333333333333333333",
		DataVersion:         "1d:2025-12-31+n=9780",
		Seed:                20261130,
		Comparison: Comparison{
			CommissionRate: 0.0003,
			SlippageRate:   0.0005,
			StartDate:      "2021-01-04",
			EndDate:        "2025-12-31",
		},
	}
}

func TestV1ChampionIdentityStable(t *testing.T) {
	first, err := candidateIdentity().Hash()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(first, "sha256:"), "身份 hash 必须带算法前缀，实际 %q", first)

	again, err := candidateIdentity().Hash()
	require.NoError(t, err)
	require.Equal(t, first, again, "同一身份重复计算必须恒等（冻结的前提是可复算）")

	// 每一字段单独改动都必须改变 hash —— 漏掉任何一个字段就等于
	// 「改了不会被发现」，那正是冻结要做到的反面。
	mutations := []struct {
		field  string
		mutate func(*Identity)
	}{
		{"strategy_ref", func(i *Identity) { i.StrategyRef = "builtin:value@v1" }},
		{"version_hash", func(i *Identity) { i.VersionHash = "sha256:" + strings.Repeat("a", 64) }},
		{"run_spec_hash", func(i *Identity) { i.RunSpecHash = "sha256:" + strings.Repeat("b", 64) }},
		{"dataset_snapshot_hash", func(i *Identity) { i.DatasetSnapshotHash = "sha256:" + strings.Repeat("c", 64) }},
		{"data_version", func(i *Identity) { i.DataVersion = "1d:2025-12-30+n=9779" }},
		{"seed", func(i *Identity) { i.Seed++ }},
		{"commission_rate", func(i *Identity) { i.Comparison.CommissionRate = 0.0001 }},
		{"slippage_rate", func(i *Identity) { i.Comparison.SlippageRate = 0.001 }},
		{"start_date", func(i *Identity) { i.Comparison.StartDate = "2020-01-02" }},
		{"end_date", func(i *Identity) { i.Comparison.EndDate = "2025-12-30" }},
	}

	for _, m := range mutations {
		t.Run(m.field, func(t *testing.T) {
			mutated := candidateIdentity()
			m.mutate(&mutated)

			got, err := mutated.Hash()
			require.NoError(t, err)
			require.NotEqual(t, first, got, "改 %s 后身份 hash 必须变（漏字段 = 改了不会被发现）", m.field)
		})
	}
}

func TestV1ChampionIdentityRejectsIncomplete(t *testing.T) {
	// 七项缺一不可：任何一项为空都不许出 hash —— 半份身份被当成冻结值，
	// 比没有冻结更糟（读面看起来已经可信）。
	cases := []struct {
		field  string
		mutate func(*Identity)
	}{
		{"strategy_ref", func(i *Identity) { i.StrategyRef = "" }},
		{"version_hash", func(i *Identity) { i.VersionHash = "" }},
		{"run_spec_hash", func(i *Identity) { i.RunSpecHash = "" }},
		{"dataset_snapshot_hash", func(i *Identity) { i.DatasetSnapshotHash = "" }},
		{"data_version", func(i *Identity) { i.DataVersion = "" }},
		{"start_date", func(i *Identity) { i.Comparison.StartDate = "" }},
		{"end_date", func(i *Identity) { i.Comparison.EndDate = "" }},
	}

	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			incomplete := candidateIdentity()
			c.mutate(&incomplete)

			require.ErrorContains(t, incomplete.Validate(), c.field,
				"缺 %s 必须在 Validate 里点名", c.field)
			_, err := incomplete.Hash()
			require.Error(t, err, "缺 %s 时不得出 hash", c.field)
		})
	}

	// 区间倒置是「形状合法但语义非法」，同样拒绝。
	reversed := candidateIdentity()
	reversed.Comparison.StartDate = "2026-01-01"
	reversed.Comparison.EndDate = "2025-12-31"
	require.ErrorContains(t, reversed.Validate(), "start_date")
}

func TestV1ChampionDocStaysUnfrozen(t *testing.T) {
	// 冻结清单是本单的**骨架**，不是冻结证据。它必须自报 unfrozen，
	// 且不得出现任何已填的身份 hash —— 提前填值等于越过 P1b 与 strategy
	// 两单（ODR-076 D2）。
	path := filepath.Join("..", "..", "docs", "v1-champion.md")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "冻结清单骨架缺失：%s", path)
	body := string(raw)

	// 只认 YAML front matter 里的那一行：正文里解释「unfrozen 是什么意思」
	// 时也会出现这个词，用全文 Contains 会让状态被改掉后仍然绿。
	frontMatter, ok := splitFrontMatter(body)
	require.True(t, ok, "冻结清单缺少 YAML front matter：%s", path)
	require.Contains(t, "\n"+frontMatter+"\n", "\nstatus: unfrozen\n",
		"清单骨架的 front matter 必须自报 status: unfrozen（未冻结）")
	require.NotContains(t, body, "identity_hash: sha256:",
		"unfrozen 状态不得填身份 hash —— 填了就等于宣告 V1 已冻结")
}

// splitFrontMatter 取出 `---` 包围的第一个块（不含分隔行本身）。
func splitFrontMatter(body string) (string, bool) {
	const sep = "---"
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, sep+"\n") {
		return "", false
	}
	rest := trimmed[len(sep)+1:]
	end := strings.Index(rest, "\n"+sep)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

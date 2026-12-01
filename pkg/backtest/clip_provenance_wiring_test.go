package backtest

// V-42.P4 的**诚实性守卫**：`ClipProvenance` 今天没有生产写入点。
//
// 事实（2026-12-01 独立复核 Q2 判定）：`quant.run_provenance` 是 14 列冻结表，
// `persistence.RunProvenanceRecord` 里没有闸门顺序字段；`NewClipProvenance` /
// `RequireComparable` 全仓也只被测试调用。也就是说「门序进 provenance、旧版本
// 重算一律拒」在那张表上**还没有接线**，只落在类型与守卫上。
//
// 这条用例把「没有写入点」变成一个可判定的事实：
//   - 现在：零生产调用 ⇒ 绿，并打印`未接线`的准确表述（不得被读成「已进 provenance」）；
//   - 将来：一旦有人把 `NewClipProvenance`/`RequireComparable` 接进生产路径 ⇒ 红，
//     逼他同时做两件事：把 `gate_order_version`/`gate_order_hash` 落进持久化，
//     并把 `docs/TASKS.md` 的 `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE` 一起改掉。
//
// 这是与 `e2e/v2/TestManualOrderChain_RealStack` 同一种形状：不证明现在对，
// 只保证「悄悄接线、文档不动」不会发生。

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clipProvenanceWiringRegistry 记录「当前认定没有生产写入点」的符号。
var clipProvenanceWiringRegistry = []string{
	"NewClipProvenance(",
	"ClipProvenance.RequireComparable(",
	".RequireComparable()",
}

func TestClipProvenanceHasNoProductionWriter(t *testing.T) {
	root := filepath.Join("..", "..")
	require.DirExists(t, root)

	var hits []string
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			base := entry.Name()
			if base == ".git" || base == "node_modules" || base == "vendor" || strings.HasPrefix(base, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		text := string(content)
		for _, symbol := range clipProvenanceWiringRegistry {
			if strings.Contains(text, symbol) {
				hits = append(hits, filepath.ToSlash(path)+" → "+symbol)
				break
			}
		}
		return nil
	})
	require.NoError(t, walkErr)

	if len(hits) > 0 {
		t.Fatalf("ClipProvenance 已被接进生产代码：%s\n"+
			"接线必须同批完成两件事，否则「门序进 provenance」又是一句没有落点的声明：\n"+
			"  1) 把 gate_order_version/gate_order_hash 落进持久化（`quant.run_provenance` 目前 14 列冻结，需迁移）；\n"+
			"  2) 更新 docs/TASKS.md 的 CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE 与 ADR-046 补篇的接线结论。",
			strings.Join(hits, "\n"))
	}

	assert.Empty(t, hits)
	t.Log("已确认：pkg/backtest.ClipProvenance 目前没有生产写入点（门序身份只在 HTTP 响应与日志里）——" +
		"「已进 run provenance」这句话在持久化落地前不得使用；台账见 docs/TASKS.md " +
		"CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE")
}

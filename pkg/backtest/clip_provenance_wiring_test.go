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
// 扫描纪律（2026-12-01 修过一次事故，四条都是硬要求）：
//  1. root 用**绝对路径**：相对路径 `..` 的 `Name()` 是 `..`，会被「点前缀剪枝」直接剪掉；
//  2. 点前缀剪枝**只对 path != root 生效**，根 entry 不剪；
//  3. 只匹配**调用形态**（`= NewClipProvenance(` 等），并把定义文件排除 —— 否则
//     `func NewClipProvenance(` 的函数签名会被误报成接线（恒红假阳性）；
//  4. **自证**：扫描前统计生产 `.go` 文件数，低于下限直接 `t.Fatal("扫描未生效")`。
//     目录扫描类判据没有这一条，就会在「剪枝写错、扫到 0 个文件」时安静地永远绿灯。

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minScannedGoFiles 是扫描量下限。仓库实际 400+，这里取一个明显低于实际、但
// 又明显不是 0 的数：只挡「扫描没生效」，不挡正常的文件增减。
const minScannedGoFiles = 100

// clipProvenanceCallPatterns 只收**调用形态**，不收函数签名。
var clipProvenanceCallPatterns = []string{
	"= NewClipProvenance(",
	":= NewClipProvenance(",
	"return NewClipProvenance(",
	".RequireComparable()",
}

func TestClipProvenanceHasNoProductionWriter(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	require.DirExists(t, root)

	// 定义处：这里的 `func NewClipProvenance(` / `func (p ClipProvenance) RequireComparable()`
	// 是定义，不是接线。
	definitionFile := filepath.Clean(filepath.Join(root, "pkg", "backtest", "provenance.go"))

	var (
		goFiles int
		hits    []string
	)
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			// 根目录本身可能就是点开头的绝对路径，不能剪。
			if path != root && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		goFiles++

		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		text := string(content)
		for _, pattern := range clipProvenanceCallPatterns {
			if !strings.Contains(text, pattern) {
				continue
			}
			if filepath.Clean(path) == definitionFile {
				break // 定义处守卫：签名与自引用不算接线。
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			hits = append(hits, filepath.ToSlash(rel)+" → "+pattern)
			break
		}
		return nil
	})
	require.NoError(t, walkErr)

	// 自证：扫描确实生效（这是「剪枝把根剪掉、扫描恒为 0」那次事故的直接解药）。
	if goFiles < minScannedGoFiles {
		t.Fatalf("扫描未生效：只扫到 %d 个生产 .go 文件（下限 %d，root=%s）——"+
			"先修扫描，再谈结论", goFiles, minScannedGoFiles, root)
	}

	if len(hits) > 0 {
		t.Fatalf("ClipProvenance 已被接进生产代码：%s\n"+
			"接线必须同批完成两件事，否则「门序进 provenance」又是一句没有落点的声明：\n"+
			"  1) 把 gate_order_version/gate_order_hash 落进持久化（`quant.run_provenance` 目前 14 列冻结，需迁移）；\n"+
			"  2) 更新 docs/TASKS.md 的 CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE 与 ADR-046 补篇的接线结论。",
			strings.Join(hits, "\n"))
	}

	assert.Empty(t, hits)
	t.Logf("已扫描 %d 个生产 .go 文件：pkg/backtest.ClipProvenance 目前没有生产写入点"+
		"（门序身份只在 HTTP 响应与日志里）——「已进 run provenance」这句话在持久化落地前不得使用；"+
		"台账见 docs/TASKS.md CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE", goFiles)
}

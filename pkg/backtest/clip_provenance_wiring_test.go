package backtest

// V-42.P4 的**接线守卫**（2026-12-01 从「零生产写入点」翻成「必须已接线」）。
//
// 事实变更：`CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE` 落地后，门序身份已经落进
// core 自己的结果面 `run.backtest_results`（Migration 077），并且
// `pkg/storage.SaveBacktestResult` 在**同 run_id 覆盖写（重算）**前会调
// `RequireComparable`：旧版本或摘要不符 ⇒ 拒绝并报「门序版本不可比」。
//
// 所以这条守卫的语义反过来了：
//   - 现在：生产代码里**必须**出现 `RequireComparable` 的真实调用点，且
//     `pkg/storage/backtest_results.go`（重算入口）必须在其中 ⇒ 绿；
//   - 将来：谁把重算入口的校验摘掉，或者把 `RequireComparable` 退回「只有测试
//     调用」的状态 ⇒ 红。
//
// 扫描纪律与上一版一致（2026-12-01 修过一次事故，四条都是硬要求）：
//  1. root 用**绝对路径**：相对路径 `..` 的 `Name()` 是 `..`，会被「点前缀剪枝」直接剪掉
//     —— 统一走 pkg/testutil/scan.RepoRoot（Abs + go.mod 自检）；
//  2. 点前缀剪枝**只对 path != root 生效**，根 entry 不剪；
//  3. 只匹配**调用形态**（`.RequireComparable()`），并把**定义文件**排除 —— 否则
//     `func (p ClipProvenance) RequireComparable()` 的函数签名会被误报成接线；
//  4. **自证**：扫描同时统计生产 `.go` 文件数，经 scan.RequireScanned 与下限比较。
//     这一夜刚抓到过「剪枝写错、扫到 0 个文件」的假绿：改成反向要求（必须至少
//     有一个命中）之后，**零文件扫描同样会让这条守卫绿**，所以自证一个字都不能省。

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"tellurion/pkg/testutil/scan"
)

// minScannedGoFiles 是扫描量下限。仓库实际 400+，这里取一个明显低于实际、但
// 又明显不是 0 的数：只挡「扫描没生效」，不挡正常的文件增减。
const minScannedGoFiles = 100

// clipProvenanceCallPattern 只收**调用形态**，不收函数签名。
const clipProvenanceCallPattern = ".RequireComparable()"

// recomputeEntryFile 是重算入口所在文件（结果面写入期守卫）。
const recomputeEntryFile = "pkg/storage/backtest_results.go"

// clipProvenanceDefinitionFiles 是 `RequireComparable` 的**定义处**，不算接线。
//
// 两个定义处是有意的：规则只留一份实现（`persistence.GateOrderIdentity`），
// `ClipProvenance` 的方法委托给它 —— 两侧不能各自漂移。
var clipProvenanceDefinitionFiles = []string{
	"pkg/backtest/provenance.go",
	"pkg/persistence/types.go",
}

func TestClipProvenanceRequireComparableIsWiredToRecomputeEntry(t *testing.T) {
	root := scan.RepoRoot(t)

	definitions := make(map[string]bool, len(clipProvenanceDefinitionFiles))
	for _, rel := range clipProvenanceDefinitionFiles {
		definitions[filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))] = true
	}

	var (
		goFiles int
		hits    []string
	)
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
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
			return readErr
		}
		if !strings.Contains(string(content), clipProvenanceCallPattern) {
			return nil
		}
		if definitions[filepath.Clean(path)] {
			return nil // 定义处守卫：签名与自引用不算接线。
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		hits = append(hits, filepath.ToSlash(rel))
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历仓库失败: %v", walkErr)
	}

	// 自证：扫描确实生效（「剪枝把根剪掉、扫描恒为 0」那次事故的直接解药）。
	scan.RequireScanned(t, goFiles, minScannedGoFiles, "生产 .go 文件（ClipProvenance 接线扫描）")

	sort.Strings(hits)
	if len(hits) == 0 {
		t.Fatalf("`RequireComparable` 在生产代码里没有任何调用点：门序身份又退回「只在类型上」了。\n"+
			"重算入口必须调它（`%s` 的覆盖写守卫），否则旧版本重算不会被拒。", recomputeEntryFile)
	}
	var wiredToRecomputeEntry bool
	for _, hit := range hits {
		if hit == recomputeEntryFile {
			wiredToRecomputeEntry = true
		}
	}
	if !wiredToRecomputeEntry {
		t.Fatalf("`RequireComparable` 有调用点但没有一处是重算入口（%s）：%s\n"+
			"旧版本重算必须由结果面覆盖写挡住，不能只在别处顺手用一下。",
			recomputeEntryFile, strings.Join(hits, ", "))
	}

	t.Logf("已扫描 %d 个生产 .go 文件：`RequireComparable` 的调用点 = %s（含重算入口 %s）",
		goFiles, strings.Join(hits, ", "), recomputeEntryFile)
}

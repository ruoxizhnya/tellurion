package repoguard

// I-V09.P6 / E-V09-1 的结构护栏：**DSL 宿主不得 import 执行面 / 控制面**。
//
// 与 `execution_plane_imports_test.go` 互补：那条守卫禁止「执行面 → 研究面」，
// 这条禁止反方向「研究面 DSL → 执行面」。两条合起来，研究产物只能以值/信号
// 的形式穿过显式边界，不能在 import 层面伸手进撮合、风控或券商通道。
//
// 扫描范围：承载表达式 DSL 与因子海选的两个研究面根（`pkg/expression`、
// `pkg/mining`），含子包与测试文件。`pkg/strategy` 的语义边界由
// `pkg/strategy` 包内的 `TestDSLBoundary` 执法（它会读源码 import，本守卫
// 不重复扫，避免同一事实两处漂移）。
//
// 正向腿：文件数与 import 数下限 —— 扫描根走偏时宁可红，不要假绿。

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dslHostRoots 是 DSL 宿主的定义（相对仓根）。
//
// 加一个 DSL 宿主 = 往这里加一行，并回答「它凭什么能产出可求值表达式」。
var dslHostRoots = []string{
	"pkg/expression", // 表达式 DSL 内核（解析/闸门/求值）
	"pkg/mining",     // 因子海选、登记与治理（消费 DSL 的研究面）
}

// dslForbiddenImportRoots 是 DSL 宿主禁止 import 的包根。
//
// 执行面六根直接复用 `executionPlaneRoots`（单一事实源），另加控制面两根。
var dslForbiddenImportRoots = append(
	append([]string{}, executionPlaneRoots...),
	"pkg/ai",       // AI 客户端 / 模型输出解析（控制面）
	"pkg/decision", // 决策账本（控制面）
)

// minDSLHostFiles 是正向腿下限（2026-12-02 实测两根本体 > 25 个 Go 文件）。
const minDSLHostFiles = 20

// TestDSLExecutionBoundary 守住研究面 DSL 宿主的依赖方向。
func TestDSLExecutionBoundary(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")

	var (
		scannedFiles int
		scannedImps  int
		violations   []string
	)

	for _, hostRoot := range dslHostRoots {
		dir := filepath.Join(root, filepath.FromSlash(hostRoot))
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("DSL 宿主根 %q 不存在（%v）—— 改名前请先更新 dslHostRoots", hostRoot, err)
			continue
		}

		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			rel := fileRel(root, path)
			if rel == "" {
				return nil
			}
			imports := allImports(t, path)
			if imports == nil {
				return nil // 解析失败由 go build / go vet 负责报错
			}
			scannedFiles++
			scannedImps += len(imports)
			for _, imp := range imports {
				for _, forbidden := range dslForbiddenImportRoots {
					want := "tellurion/" + forbidden
					if imp == want || strings.HasPrefix(imp, want+"/") {
						violations = append(violations, rel+" -> "+imp)
					}
				}
			}
			return nil
		})
		require.NoError(t, err)
	}

	assert.Empty(t, violations,
		"I-V09.P6：DSL 宿主不得 import 执行面/控制面 —— 执行逻辑不许进 DSL，研究产物只能以值/信号穿过显式边界：\n%s",
		strings.Join(violations, "\n"))

	require.GreaterOrEqual(t, scannedFiles, minDSLHostFiles,
		"只扫到 %d 个 Go 文件（下限 %d）—— 扫描根走偏了还是 DSL 宿主被搬走了？本守卫会因走空而假绿",
		scannedFiles, minDSLHostFiles)
	require.Positive(t, scannedImps, "一条 import 都没读到 —— 解析面坏了")
}

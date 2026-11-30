package repoguard

// I-V02.P4 / E-V02-3 的结构护栏：**执行面不得 import 控制面 / 研究面**。
//
// 背景（V-02「控制面与执行面隔离」）：执行面（撮合、执行算法、纸/实盘运行域、
// 风控裁决、券商通道）一旦 import 到 AI 客户端、模型输出解析、研究面 DSL /
// 特征 / 因子治理，就会出现「研究或模型隔着风控影响下单」的路径 ——
// 而这条路径在代码评审里往往只表现为一行 import。
//
// 执法口径（照 `backtest_live_isolation_test.go` 的写法）：
//   - 扫描范围：执行面**六个根**的全树（含子包、含 `_test.go`）。测试也不
//     豁免：在执行面包的测试里 import 研究面，等于给下一个人留下「生产也能
//     这么写」的样例。
//   - 判据：import 路径落在某个**禁区根**内（精确命中 / 前缀命中子包），
//     边界匹配，不做裸 `Contains`（避免 `pkg/aiclient` 被误判成 `pkg/ai`）。
//   - 命中即红，报错点名文件、import 行与禁区理由。
//
// 文件清单不手写：目录来自 `executionPlaneRoots`（这是「执行面」的定义，
// 不是文件清单），文件由 `filepath.WalkDir` 现场遍历，import 由 `go/parser`
// 从源码读出。
//
// 正向腿：扫描必须真的看见东西（文件数与 import 数下限），否则「零命中」
// 只是因为扫描根走偏了 —— 假护栏比没护栏更糟。

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// executionPlaneRoots 是执行面的定义（相对仓根）。
//
// 加一个执行面包 = 往这里加一行，并回答「它凭什么属于执行面」；
// 这不是文件清单，守卫会自己往下遍历子包与测试文件。
var executionPlaneRoots = []string{
	"pkg/execution",          // 费用 / 滑点 / 成交口径
	"pkg/backtest/execution", // 回测出站执行端口与桥
	"pkg/trading",            // 纸/实盘运行域
	"pkg/risk",               // 进程内同步裁决
	"pkg/brokerhttp",         // 券商通道客户端
	"pkg/settlement",         // T+1 结算约束
}

// forbiddenPlaneImport 是一条禁区：包根 + 为什么它属于控制面/研究面。
type forbiddenPlaneImport struct {
	Root   string
	Reason string
}

// forbiddenPlaneImports 是禁区表。
//
// 冻结规则：**只增不改**。要放行一条，先改 V-02 的设计并在此处写明理由，
// 而不是就地删行。
var forbiddenPlaneImports = []forbiddenPlaneImport{
	{Root: "tellurion/pkg/ai", Reason: "AI 客户端 / 工具注册表 / 模型输出解析（控制面）"},
	{Root: "tellurion/pkg/decision", Reason: "决策账本与意图（控制面；执行面只消费 decision_id 值，不 import 其包）"},
	{Root: "tellurion/pkg/expression", Reason: "研究面表达式 DSL（策略研究产物）"},
	{Root: "tellurion/pkg/mining", Reason: "因子海选与治理（研究面）"},
	{Root: "tellurion/pkg/feature", Reason: "研究面特征计算（V-19）"},
	{Root: "tellurion/pkg/backtest", Reason: "回测引擎本体（研究/仿真面）；`pkg/backtest/execution` 是边界包，按子包精确放行"},
}

// minExecutionPlaneFiles 是正向腿的下限（2026-12-01 实测执行面六根 > 20 个
// Go 文件）。低于它说明扫描根走偏或目录被搬走，本守卫会因「什么都没扫到」
// 而假绿。
const minExecutionPlaneFiles = 20

// TestExecutionPlaneImports 守住执行面的依赖方向。
func TestExecutionPlaneImports(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")

	var (
		scannedFiles int
		scannedImps  int
		violations   []string
	)

	for _, planeRoot := range executionPlaneRoots {
		dir := filepath.Join(root, filepath.FromSlash(planeRoot))
		if _, err := os.Stat(dir); err != nil {
			// 目录被搬走 = 执行面定义漂了。报出来而不是静默跳过。
			t.Errorf("执行面根 %q 不存在（%v）—— 改名前请先更新 executionPlaneRoots", planeRoot, err)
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
				if reason, bad := matchesForbiddenPlaneImport(imp); bad {
					violations = append(violations, rel+" -> "+imp+"（"+reason+"）")
				}
			}
			return nil
		})
		require.NoError(t, err)
	}

	sort.Strings(violations)
	assert.Empty(t, violations,
		"I-V02.P4：执行面不得 import 控制面 / 研究面。执行面只做「消费值 + 本地裁决」，"+
			"任何需要研究/模型能力的调用都必须留在控制面，经显式意图跨过边界：\n%s",
		strings.Join(violations, "\n"))

	// 正向腿：真扫到了东西才谈得上「没命中」。
	require.GreaterOrEqual(t, scannedFiles, minExecutionPlaneFiles,
		"只扫到 %d 个 Go 文件（下限 %d）—— 扫描根走偏了还是执行面被搬走了？本守卫会因走空而假绿",
		scannedFiles, minExecutionPlaneFiles)
	require.Positive(t, scannedImps, "一条 import 都没读到 —— 解析面坏了")
}

// TestExecutionPlaneImportMatcher 锁住判据本身：精确包 / 子包命中，
// 近似名（`pkg/aiclient`、`pkg/backtesting`）不命中。
func TestExecutionPlaneImportMatcher(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"tellurion/pkg/ai":                                        true,
		"tellurion/pkg/ai/tools":                                  true,
		"tellurion/pkg/decision":                                  true,
		"tellurion/pkg/decision/intent":                           true,
		"tellurion/pkg/expression":                                true,
		"tellurion/pkg/mining":                                    true,
		"tellurion/pkg/feature":                                   true,
		"tellurion/pkg/backtest":                                  true,
		"tellurion/pkg/backtest/execution":                        false, // 边界包，执行面本身就住在这里
		"tellurion/pkg/backtesting":                               false, // 近似名不是禁区
		"tellurion/pkg/aiclient":                                  false,
		"tellurion/pkg/domain":                                    false,
		"tellurion/pkg/marketdata":                                false,
		"github.com/ruoxizhnya/tellurion-contracts/domain/market": false,
	}
	for path, want := range cases {
		_, got := matchesForbiddenPlaneImport(path)
		assert.Equal(t, want, got, "matchesForbiddenPlaneImport(%q)", path)
	}
}

// matchesForbiddenPlaneImport 判定 import 路径是否命中禁区，返回禁区理由。
//
// 边界匹配规则：精确等于禁区根，或以「禁区根 + /」开头。
// 特例：`pkg/backtest` 的**子包**全部放行（其中 `pkg/backtest/execution`
// 是执行面与回测之间的边界包）；精确的 `pkg/backtest` 仍然禁止 ——
// 执行面不得回指回测引擎本体。
func matchesForbiddenPlaneImport(path string) (string, bool) {
	for _, f := range forbiddenPlaneImports {
		if path == f.Root {
			return f.Reason, true
		}
		if f.Root == "tellurion/pkg/backtest" {
			continue // 子包由上面的精确判定负责，这里不扩到前缀
		}
		if strings.HasPrefix(path, f.Root+"/") {
			return f.Reason, true
		}
	}
	return "", false
}

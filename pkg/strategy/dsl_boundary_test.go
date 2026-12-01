// E-V09-1 / I-V09.P6：DSL 执行边界（`go test ./pkg/strategy -run TestDSLBoundary -v`）。
//
// 判据（设计 §1 I-V09.P6 行）：执行逻辑不许进 DSL。分两层执法：
//
//  1. **依赖方向**：DSL 宿主（`pkg/expression`、`pkg/strategy/expression`）
//     不得 import 执行面（撮合/执行算法/风控裁决/券商通道/结算）或控制面
//     （AI/决策账本）。免检口径不存在 —— 连测试文件也扫，因为测试里的
//     import 会被下一个人当成「生产也能这么写」的样例。
//  2. **语言面**：即使没有 import，DSL 也不能出现「下单语义」的词
//     （order / buy / sell / submit / cancel / position / fill / broker /
//     trade / target_weight）—— 它们既不是已登记算子也不是数据字段，
//     必须在闸门层被拒绝（fail-closed，而不是解析成未知标识符后放行）。
package strategy

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"tellurion/pkg/expression"
	"tellurion/pkg/testutil/scan"
)

// dslForbiddenImports 是 DSL 宿主禁止 import 的包根（边界匹配：精确或子包）。
var dslForbiddenImports = []struct {
	Root   string
	Reason string
}{
	{"tellurion/pkg/execution", "撮合/费用/滑点（执行面）"},
	{"tellurion/pkg/backtest/execution", "回测出站执行端口（执行面）"},
	{"tellurion/pkg/trading", "纸/实盘运行域（执行面）"},
	{"tellurion/pkg/risk", "进程内同步裁决（执行面）"},
	{"tellurion/pkg/brokerhttp", "券商通道（执行面）"},
	{"tellurion/pkg/settlement", "T+1 结算约束（执行面）"},
	{"tellurion/pkg/backtest", "回测引擎本体（仿真面）；DSL 只产出因子/信号，不驱动回测"},
	{"tellurion/pkg/ai", "AI 客户端/模型解析（控制面）"},
	{"tellurion/pkg/decision", "决策账本（控制面）"},
}

// TestDSLBoundary 执法 DSL 宿主的依赖方向与语言面。
func TestDSLBoundary(t *testing.T) {
	root := scan.RepoRoot(t)
	scanRoots := []string{
		"pkg/expression",          // 表达式 DSL 内核
		"pkg/strategy/expression", // 策略侧 DSL 宿主
	}

	scannedFiles := 0
	scannedImports := 0
	var violations []string
	for _, scanRoot := range scanRoots {
		dir := filepath.Join(root, filepath.FromSlash(scanRoot))
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("扫描根 %q 不存在：%v（目录搬家请同步本测试）", scanRoot, err)
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			imports, err := dslFileImports(path)
			if err != nil {
				return err
			}
			scannedFiles++
			for _, imp := range imports {
				scannedImports++
				for _, forbidden := range dslForbiddenImports {
					if imp == forbidden.Root || strings.HasPrefix(imp, forbidden.Root+"/") {
						rel, _ := filepath.Rel(root, path)
						violations = append(violations, rel+" -> "+imp+"（"+forbidden.Reason+"）")
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %q：%v", scanRoot, err)
		}
	}

	if len(violations) > 0 {
		t.Errorf("执行/控制面 import 进了 DSL 宿主（执行逻辑不许经 import 悄悄进 DSL）：\n%s",
			strings.Join(violations, "\n"))
	}
	// 正向腿：真扫到了源码才谈得上「零命中」。
	if scannedFiles < 10 {
		t.Fatalf("只扫到 %d 个 Go 文件（下限 10）—— 扫描根走偏，本守卫会因走空而假绿", scannedFiles)
	}
	if scannedImports == 0 {
		t.Fatal("一条 import 都没读到 —— 解析面坏了")
	}

	// 语言面：下单语义的词必须被闸门拒绝（不是未定义行为）。
	executionWords := []string{
		"order", "buy", "sell", "submit", "cancel",
		"position", "fill", "broker", "trade", "target_weight",
	}
	for _, word := range executionWords {
		for _, formula := range []string{word, word + "(close)"} {
			parsed, err := expression.NewParser().Parse(formula)
			if err != nil {
				continue // 词法/语法层已拒绝，同样满足「不可求值」
			}
			if err := parsed.Validate(); err == nil {
				t.Errorf("下单语义 %q 过了 DSL 闸门 —— 执行逻辑不许进 DSL", formula)
			}
		}
	}

	// 反向防误杀：研究语义（选股/打分）必须照常可用。
	for _, formula := range []string{
		"cs_rank(close)",
		"ts_mean(close, 20) > 0 AND volume > 0",
		"cs_neutralize(cs_rank(close), sector)",
	} {
		parsed, err := expression.NewParser().Parse(formula)
		if err != nil {
			t.Fatalf("研究语义 %q 解析失败：%v", formula, err)
		}
		if err := parsed.Validate(); err != nil {
			t.Errorf("研究语义 %q 未过闸门：%v", formula, err)
		}
	}
}

// dslFileImports 读出一个 Go 文件的 import 路径（含测试文件）。
func dslFileImports(path string) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	imports := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		imports = append(imports, imp)
	}
	return imports, nil
}

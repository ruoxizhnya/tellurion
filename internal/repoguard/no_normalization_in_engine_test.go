package repoguard

// V-20.P5（E-V20-2）护栏：`pkg/backtest` 里不得再出现「引擎内归一化」。
//
// 为什么这条只能在迁移**之后**上线：迁移前 `factor_derive.go` 里就有一份
// 内联的横截面 z-score，守卫先上必然第一天就红（设计 §1 I-V20.P5 的依赖
// `I-V20.P1 → I-V20.P5` 说的就是这件事）。现在三处 z-score 已迁到
// `pkg/feature/normalize.go`，守卫的作用从「指出存量」变成「挡回潮」。
//
// 判据只钉两类形状（都在算「离散度」，也就是归一化的分母）：
//
//	N1  math.Sqrt(<商>)                     —— 典型总体/样本标准差
//	N2  <任意> / <由 math.Sqrt 赋值的标识符>  —— 先算 std 再拿去当除数
//
// 刻意不钉的东西（否则守卫会误伤，然后被人加白名单按下去）：
//   - `math.Sqrt(252)`（指标年化，`metrics/performance.go`）—— 常量开方不记为「std 来源」；
//   - `mean * math.Sqrt(annualization) / stdDev`（`monitor_report.go`：
//     stdDev 来自统计量，sqrt 的入参是常数）；
//   - 名字里带 normalize 的非归一化函数（`normalizeSignalSequence` /
//     `normalizeIndexCode` / `normalizeConfig` 都是规范化输入，不是数值标准化）。
//
// 已知边界（写在这里而不是留给人踩）：`math` 若被 dot-import（`import . "math"`）
// 则按裸标识符 `Sqrt` 识别；若有人把常量的年化因子先赋给变量再开方
// （`n := 252.0; math.Sqrt(n)`），判据会把它当动态 std —— 这种写法在引擎里
// 一次都没出现过，真出现时按违规处理是「宁严勿松」的可接受代价。
//
// 自检腿：把迁移前的实现当输入喂给检测函数，必须报出违规 —— 否则「绿」
// 只说明检测器坏了，不说明引擎干净。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// engineNormalizationScope 是护栏扫描的根（设计 I-V20.P1/P5：引擎内归一化）。
const engineNormalizationScope = "../../pkg/backtest"

// TestNoNormalizationInEngine 是 E-V20-2 的静态守卫。
func TestNoNormalizationInEngine(t *testing.T) {
	t.Parallel()

	t.Run("引擎内不得内联归一化", func(t *testing.T) {
		t.Parallel()

		var offenders []string
		scanned := 0
		fset := token.NewFileSet()
		err := filepath.WalkDir(engineNormalizationScope, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == ".git" {
					return fs.SkipDir
				}
				return nil
			}
			// 只扫生产代码：测试里的「旧实现副本」是对拍基准（E-V20-2 的
			// raw_ledger_test.go），不是回潮。
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				t.Fatalf("解析 %s 失败（扫不动就等于没扫）: %v", path, perr)
			}
			scanned++
			offenders = append(offenders, normalizationViolations(filepath.ToSlash(path), file, fset)...)
			return nil
		})
		require.NoError(t, err, "遍历 %s 失败", engineNormalizationScope)
		// 一个文件都没扫到时不许算绿：那说明 scope 写错了或包被挪走，
		// 此时的「干净」是空跑，不是证据。
		require.Positive(t, scanned, "没有扫到任何生产代码（%s）—— 空跑不算通过", engineNormalizationScope)

		sort.Strings(offenders)
		assert.Empty(t, offenders,
			"`pkg/backtest` 里出现了引擎内归一化（已扫 %d 个生产文件）：\n%s\n"+
				"口径：标准化（z-score / 时序标准化）的唯一实现是 pkg/feature/normalize.go（V-20.P1）；"+
				"引擎侧只允许调用它，不允许自己算均值/标准差。", scanned, strings.Join(offenders, "\n"))
	})

	t.Run("检测器自检：迁移前的实现必须被判违规", func(t *testing.T) {
		t.Parallel()

		const legacy = `package probe
import "math"
func zScoreCrossSection(raw map[string]float64) (map[string]float64, bool) {
	n := 0
	sum := 0.0
	for _, v := range raw {
		if math.IsNaN(v) {
			continue
		}
		sum += v
		n++
	}
	if n < 2 {
		return nil, false
	}
	mean := sum / float64(n)
	sumSq := 0.0
	for _, v := range raw {
		d := v - mean
		sumSq += d * d
	}
	std := math.Sqrt(sumSq / float64(n))
	out := make(map[string]float64, n)
	for s, v := range raw {
		out[s] = (v - mean) / std
	}
	return out, true
}`
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "probe.go", legacy, 0)
		require.NoError(t, err)

		hits := normalizationViolations("probe.go", file, fset)
		require.GreaterOrEqual(t, len(hits), 2,
			"检测器没认出迁移前的实现（只报 %d 条）—— 那本护栏的绿是假绿", len(hits))
		assert.Contains(t, strings.Join(hits, "\n"), "zScoreCrossSection",
			"违规必须点名到函数，否则没法定位")
	})

	t.Run("检测器自检：import 改别名也要认出来", func(t *testing.T) {
		t.Parallel()

		const aliased = `package probe
import m "math"
func z(std map[string]float64) float64 {
	total := 0.0
	for _, v := range std {
		total += v
	}
	return m.Sqrt(total / float64(len(std)))
}`
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "probe.go", aliased, 0)
		require.NoError(t, err)

		assert.NotEmpty(t, normalizationViolations("probe.go", file, fset),
			"`import m \"math\"` 后算标准差必须照样报 —— 否则改个别名就能绕过护栏")
	})

	t.Run("检测器自检：指标年化与常量开方不算违规", func(t *testing.T) {
		t.Parallel()

		const metrics = `package probe
import "math"
func annualize(mean, std float64) float64 {
	sharpe := mean / std * math.Sqrt(252)
	return sharpe
}
func annualizeDivided(mean float64) float64 {
	factor := math.Sqrt(252)
	return mean / factor
}
`
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "probe.go", metrics, 0)
		require.NoError(t, err)
		assert.Empty(t, normalizationViolations("probe.go", file, fset),
			"指标年化（math.Sqrt(常数)）不是归一化，除它也不得误伤")
	})
}

// normalizationViolations 返回一个文件里的违规点（空切片 = 干净）。
//
// 规则见文件头 N1 / N2。函数粒度的定位（`func` + 行号）比「文件里有
// math.Sqrt」可操作：能直接告诉改的人是哪一段。
func normalizationViolations(rel string, file *ast.File, fset *token.FileSet) []string {
	var out []string
	mathName := mathPackageName(file)

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}

		// 先收集「由 math.Sqrt 赋值出来的标识符」：用于 N2。常量开方
		// （`factor := math.Sqrt(252)`）是年化因子，不是 std，不能进这张表。
		sqrtAssigned := map[string]bool{}
		noteAssignment := func(lhs []*ast.Ident, rhs []ast.Expr) {
			for _, e := range rhs {
				call, ok := e.(*ast.CallExpr)
				if !ok || !isSqrtCall(call, mathName) || len(call.Args) != 1 || isConstantExpr(call.Args[0]) {
					continue
				}
				for _, id := range lhs {
					sqrtAssigned[id.Name] = true
				}
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.AssignStmt:
				var lhs []*ast.Ident
				for _, l := range stmt.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						lhs = append(lhs, id)
					}
				}
				noteAssignment(lhs, stmt.Rhs)
			case *ast.ValueSpec:
				noteAssignment(stmt.Names, stmt.Values)
			}
			return true
		})

		where := func(pos token.Pos) string {
			return rel + ":" + strconv.Itoa(fset.Position(pos).Line) + " " + fn.Name.Name
		}

		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				if !isSqrtCall(node, mathName) || len(node.Args) != 1 {
					return true
				}
				if bin, ok := node.Args[0].(*ast.BinaryExpr); ok && bin.Op == token.QUO {
					out = append(out, where(node.Pos())+"：math.Sqrt(商) —— 在引擎里内联算标准差")
				}
			case *ast.BinaryExpr:
				if node.Op != token.QUO {
					return true
				}
				den, ok := node.Y.(*ast.Ident)
				if !ok || !sqrtAssigned[den.Name] {
					return true
				}
				out = append(out, where(node.Pos())+"：除以 math.Sqrt 的结果（"+den.Name+"）—— 在引擎里内联标准化")
			}
			return true
		})
	}
	return out
}

// mathPackageName 返回本文件里 math 包的本地名（`import m "math"` → "m"；
// dot-import → "."；无别名 → "math"；没导入 math → "" 表示不会有 sqrt 调用）。
func mathPackageName(file *ast.File) string {
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != "math" {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return "math"
	}
	return ""
}

// isSqrtCall 判断调用是不是 math.Sqrt(...)，按本文件的 import 本地名判
// （别名与 dot-import 都能认出来；`sqrt := math.Sqrt` 后再调用的间接写法不认，
// 见文件头「已知边界」）。
func isSqrtCall(call *ast.CallExpr, mathName string) bool {
	if mathName == "" {
		return false
	}
	if mathName == "." {
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "Sqrt"
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Sqrt" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == mathName
}

// isConstantExpr 判断表达式是否只由字面量与符号构成（`252` / `-1` / `(2.5)`）。
func isConstantExpr(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return isConstantExpr(v.X)
	case *ast.UnaryExpr:
		return isConstantExpr(v.X)
	}
	return false
}

package repoguard

// 接线护栏的共用底座：**定义表**与**调用点表**分开 + 每文件出现次数钉死 +
// 白名单 stale 自检。
//
// 为什么（2026-12-01 门禁专项）：`price_cage_wiring_test.go` 与
// `engine_router_wiring_test.go` 原本各有一张「允许出现 `SetXxx(` 的文件」
// 白名单，把**定义文件**和**允许的调用点**混在一起。后果不是恒绿也不是恒红，
// 而是**局部失明**：判据只问「这个文件在不在白名单里」，所以往被豁免的文件
// （`pkg/trading/engine.go`、`pkg/backtest/options.go`）里新加一处接线调用
// 看不见 —— 而那正是最可能被接线的地方。
//
// 现在的口径：
//   - 观测面是 go/ast（`*ast.FuncDecl` 记一次定义，`*ast.CallExpr` 记一次调用），
//     注释与字符串里的同名文字不算 —— 护栏不能因为自己的说明文字而红；
//   - 定义表里的条目必须至少定义一处；调用点表里的条目必须**不**定义、且至少
//     调用一次（否则就是陈旧豁免）；
//   - 观测到的每一处定义/调用都必须被某张表按**次数**覆盖：多一次（新接线）
//     红、少一次（接线被删 / 定义被删）也红 —— 后者就是 stale 自检；
//   - 两者都不成立的条目（文件搬走、标识符改名）同样红。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"tellurion/pkg/testutil/scan"
)

// wiringRule 是某个生产文件里该标识符的**允许出现次数**。
//
// 计数是刻意的：只列文件名的话，「被豁免文件里又多了一处调用」是看不见的；
// 钉住次数之后，多一处少一处都要回来改表 —— 改表就等于要回答「这是接线吗」。
type wiringRule struct {
	// Path 是仓库相对 slash 路径。
	Path string
	// Definitions 是该文件里 `func ... Ident(` 的定义处数。
	Definitions int
	// Calls 是该文件里非定义的 `Ident(` 调用处数。
	Calls int
	// Reason 写清这个文件凭什么在这里。
	Reason string
}

// identSites 是一个文件里标识符的出现位置（行号，便于报错点名）。
type identSites struct {
	DefinitionLines []int
	CallLines       []int
}

func (s *identSites) describe() string {
	return fmt.Sprintf("定义 %d 处%v / 调用 %d 处%v",
		len(s.DefinitionLines), s.DefinitionLines, len(s.CallLines), s.CallLines)
}

// scanIdentSites 遍历 root 下的**生产** Go 文件（跳过 `_test.go`），返回
// 「仓库相对路径 → 定义/调用行号」与该次扫描的文件数。
func scanIdentSites(t *testing.T, root, ident string) (map[string]*identSites, int) {
	t.Helper()

	fset := token.NewFileSet()
	sites := map[string]*identSites{}
	scanned := 0

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".workbuddy-ai", "node_modules", "web", "testdata", "vendor":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", path, parseErr)
		}
		scanned++

		rel := fileRel(root, path)
		record := func(line int, definition bool) {
			s := sites[rel]
			if s == nil {
				s = &identSites{}
				sites[rel] = s
			}
			if definition {
				s.DefinitionLines = append(s.DefinitionLines, line)
				return
			}
			s.CallLines = append(s.CallLines, line)
		}

		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.FuncDecl:
				if node.Name != nil && node.Name.Name == ident {
					record(fset.Position(node.Pos()).Line, true)
				}
			case *ast.CallExpr:
				switch fun := node.Fun.(type) {
				case *ast.SelectorExpr:
					if fun.Sel != nil && fun.Sel.Name == ident {
						record(fset.Position(node.Pos()).Line, false)
					}
				case *ast.Ident:
					if fun.Name == ident {
						record(fset.Position(node.Pos()).Line, false)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 %s 的出现位置失败: %v", ident, err)
	}
	return sites, scanned
}

// assertWiringSites 是接线护栏的判据本体。
//
// definitions 是「定义处」表，callSites 是「允许的调用点」表。两张表在语义上
// 不能混（定义文件里也可以有内部转发调用，但要说清是转发还是接线），所以
// 下面的形态检查是硬性的：定义表的条目必须真的定义，调用点表的条目必须真的
// 只调用。
func assertWiringSites(t *testing.T, ident string, definitions, callSites []wiringRule, repairHint string) {
	t.Helper()

	root := scan.RepoRoot(t)
	sites, scanned := scanIdentSites(t, root, ident)

	// 自证：AST 真的读到了东西。全仓生产 Go 文件 > 200 个，下限取保守值。
	scan.RequireScanned(t, scanned, 200, "全仓生产 Go 文件（"+ident+" 接线扫描）")

	byPath := make(map[string]wiringRule, len(definitions)+len(callSites))
	merge := func(table string, rules []wiringRule) {
		for _, r := range rules {
			if _, dup := byPath[r.Path]; dup {
				t.Fatalf("%s 与另一张表都列了 %s —— 每个文件只能出现在一张表里：定义处进定义表，"+
					"允许的调用点进调用点表", table, r.Path)
			}
			byPath[r.Path] = r
		}
	}
	merge("定义表", definitions)
	merge("调用点表", callSites)

	for _, r := range definitions {
		if r.Definitions < 1 {
			t.Fatalf("定义表里的 %s 定义了 %d 处 —— 定义表的条目必须至少定义一处；"+
				"只调用不定义的文件属于调用点表", r.Path, r.Definitions)
		}
	}
	for _, r := range callSites {
		if r.Definitions != 0 {
			t.Fatalf("调用点表里的 %s 定义了 %d 处 —— 调用点表只列「允许调用的人」，"+
				"定义处请挪进定义表", r.Path, r.Definitions)
		}
		if r.Calls < 1 {
			t.Fatalf("调用点表里的 %s 允许 0 处调用 —— 这条豁免没有内容，删掉它", r.Path)
		}
	}

	var problems []string

	observed := make([]string, 0, len(sites))
	for rel := range sites {
		observed = append(observed, rel)
	}
	sort.Strings(observed)

	for _, rel := range observed {
		s := sites[rel]
		rule, listed := byPath[rel]
		if !listed {
			problems = append(problems, fmt.Sprintf(
				"%s：%s —— 这个文件没在两张表里登记。%s", rel, s.describe(), repairHint))
			continue
		}
		if len(s.DefinitionLines) != rule.Definitions {
			problems = append(problems, fmt.Sprintf(
				"%s：实际定义了 %d 处%v，表里写 %d 处 —— 定义处增删必须同批改表",
				rel, len(s.DefinitionLines), s.DefinitionLines, rule.Definitions))
		}
		if len(s.CallLines) != rule.Calls {
			problems = append(problems, fmt.Sprintf(
				"%s：实际调用 %d 处%v，表里允许 %d 处 —— %s",
				rel, len(s.CallLines), s.CallLines, rule.Calls, repairHint))
		}
	}

	listed := make([]string, 0, len(byPath))
	for rel := range byPath {
		listed = append(listed, rel)
	}
	sort.Strings(listed)

	for _, rel := range listed {
		if _, ok := sites[rel]; ok {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s：白名单条目**陈旧** —— 这个文件里已经找不到 %s 了（文件搬走 / 标识符改名 / 代码删了）。"+
				"失效的豁免必须删掉，否则它会在下一次真实新增时继续打掩护", rel, ident))
	}

	assertEmptyWiring(t, ident, problems)
}

// assertEmptyWiring 把问题清单压成一条可读的失败信息。
func assertEmptyWiring(t *testing.T, ident string, problems []string) {
	t.Helper()
	if len(problems) == 0 {
		return
	}
	t.Fatalf("%s（%s）的接线分布与白名单不一致：\n%s", ident, "定义表 / 调用点表", strings.Join(problems, "\n"))
}

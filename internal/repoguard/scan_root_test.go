package repoguard

// 元护栏：**测试文件不得自己拼相对扫描根**。
//
// 为什么（2026-12-01 门禁专项）：`filepath.WalkDir(root, …)` 的 root 若是相对路径
// `../..`，第一个 entry 就是 `..` 本身（`d.Name() == ".."`）。任何「跳过隐藏目录」
// 的剪枝（`strings.HasPrefix(name, ".")`、`name == ".."`）会在第一步把整棵树剪掉，
// 于是守卫零命中、恒绿 —— clip_provenance 的护栏就这么空转了很久。
//
// 两条修法里，要求每个作者记得写 `path != root` 靠的是记性（这事已经失败过一次）；
// 另一条是让成因消失：扫描根一律取自 `pkg/testutil/scan`（`filepath.Abs` +
// `go.mod` 存在性自检，根走偏立刻红）。本护栏把后一条变成机械执法 —— 测试文件里
// 一旦重新出现「恰好两级」的相对根字面量，就红。
//
// 边界：
//   - 只认 `filepath.Join("..", "..")` 这个**恰好两级**的模板（AST 判据，注释与
//     字符串里的同名文字不算）。读具体文件时多带几级
//     （`filepath.Join("..", "..", "config", "x.yaml")`）不是扫描根，不在此列：
//     那种写法没有剪枝问题。
//   - 兄弟仓的三级相对路径（`"..", "..", "..", "tellurion-orchestration"`）不是
//     本仓的扫描根，也不在此列。
//   - 本文件的注释里就写着这个字面量，所以扫描时跳过自己（AST 判据本来也不看
//     注释，这条只是为了让人读代码时不必疑惑）。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"tellurion/pkg/testutil/scan"
)

// relativeRootFiles 是已知的例外（仓库相对 slash 路径 → 理由）。
// 现在是空的：所有扫描根都已经走 scan.RepoRoot。要加条目，必须先回答
// 「为什么这个文件不能拿到绝对根」—— 而答案通常是「它能」。
var relativeRootFiles = map[string]string{}

func TestTestFilesDoNotBuildRelativeScanRoots(t *testing.T) {
	t.Parallel()

	root := scan.RepoRoot(t)

	var (
		scanned   int
		offenders []string
	)
	fset := token.NewFileSet()

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".workbuddy-ai", "node_modules", "vendor", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel := fileRel(root, path)
		if rel == "" {
			return nil
		}
		if strings.HasSuffix(rel, "scan_root_test.go") {
			return nil // 本文件
		}
		if _, ok := relativeRootFiles[rel]; ok {
			return nil
		}
		scanned++

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr // 由 go build / go vet 负责，护栏不重复报语法错
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if isTwoLevelRelativeJoin(n) {
				offenders = append(offenders, rel+":"+strconv.Itoa(fset.Position(n.Pos()).Line))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("遍历测试文件失败: %v", err)
	}

	if len(offenders) > 0 {
		t.Fatalf("这些测试文件在拼**相对扫描根** `filepath.Join(\"..\", \"..\")`：\n%s\n"+
			"相对根交给 WalkDir 时第一个 entry 的 Name() 就是 `..` —— 任何「跳过隐藏目录」"+
			"的剪枝会在第一步把整棵树剪掉，守卫零命中却恒绿。改用 scan.RepoRoot(t) / "+
			"scan.Path(t, …)：绝对路径 + go.mod 自检，根走偏立刻红。",
			strings.Join(offenders, "\n"))
	}

	// 自证：真扫到了测试文件（全仓 > 100 个 _test.go），否则「零 offender」没有意义。
	scan.RequireScanned(t, scanned, 100, "测试文件（相对扫描根扫描）")
}

// isTwoLevelRelativeJoin 判定一个节点是否恰好是 `filepath.Join("..", "..")`。
func isTwoLevelRelativeJoin(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Join" {
		return false
	}
	if pkgIdent, ok := sel.X.(*ast.Ident); !ok || pkgIdent.Name != "filepath" {
		return false
	}
	for _, arg := range call.Args {
		lit, ok := arg.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || lit.Value != `".."` {
			return false
		}
	}
	return true
}

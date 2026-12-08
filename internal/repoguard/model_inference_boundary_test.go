package repoguard

// V3 M4 T4（CORE-V3-M4-BASELINE-FALLBACK）的两条结构护栏。
//
// 为什么是「结构」而不是行为：T4 的行为判据在 `pkg/model`（回退 / 确定性 / 不静默
// 保持上次输出）与 `pkg/backtest`（run 起点门）里，而这两条约束一旦被后来的重构
// 悄悄抹掉，行为用例**不会红** ——
//
//  1. **推理宿主不得引入插件加载**（设计 §1.2 红线：Windows 不支持
//     `-buildmode=plugin`，不可验证的加载路径不配当主链路）。仓里另有合法的
//     `plugin.Open`（`pkg/strategy/registry.go` 的人工热插拔，ADR-001 保留），所以
//     这条判据必须钉在 `pkg/model` 这一棵树上，而不是全仓禁词。
//  2. **推理端口必须接在 run 起点**。端口声明了却没人调用，等于「零件在、没通电」：
//     `WithModelDecider` 会把宿主装进引擎，但如果 `runBacktestInternal` 不再调用
//     `decideModelAtRunStart`，模型路径就永远判不到，回退语义也永远不会发生。
//
// 判据只吃 AST 与源文本：注释里出现 `plugin.Open`（本仓大量设计说明里都有）不算命中。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inferenceHostDir 是推理宿主的目录（相对仓库根）：本护栏的第一条只扫它。
const inferenceHostDir = "pkg/model"

// TestInferenceHostHasNoPluginLoading 钉住「推理只走纯 Go」。
func TestInferenceHostHasNoPluginLoading(t *testing.T) {
	t.Parallel()

	root := repoRoot(t)
	dir := filepath.Join(root, filepath.FromSlash(inferenceHostDir))

	var scanned []string
	var offenders []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		scanned = append(scanned, rel)

		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			offenders = append(offenders, rel+"（解析失败："+parseErr.Error()+"）")
			return nil
		}
		for _, imp := range file.Imports {
			if strings.Trim(imp.Path.Value, `"`) == "plugin" {
				offenders = append(offenders, rel+"（import \"plugin\"）")
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "plugin" {
				offenders = append(offenders, rel+"（plugin."+sel.Sel.Name+"）")
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)

	// 活性探针：目录改名或文件被搬走时不能「零命中」假绿。
	require.NotEmpty(t, scanned, "推理宿主目录 %s 下一个生产文件都没扫到 —— 目录被搬走了？", inferenceHostDir)
	assert.Empty(t, offenders,
		"推理宿主出现了插件加载（设计 §1.2 红线：Windows 不支持 -buildmode=plugin，"+
			"不可验证的加载路径不配当主链路）。推理只走纯 Go / 可静态校验路径：%v", offenders)
}

// TestModelDeciderIsWiredAtRunStart 钉住「端口真的通电」。
func TestModelDeciderIsWiredAtRunStart(t *testing.T) {
	t.Parallel()

	root := repoRoot(t)

	engineSrc, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("pkg/backtest/engine.go")))
	require.NoError(t, err)
	assert.Contains(t, string(engineSrc), "rc.decideModelAtRunStart(",
		"run 起点丢了模型路径判定 —— WithModelDecider 装了宿主却永远不会被调用（零件在、没通电）")

	portSrc, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("pkg/backtest/model_decider.go")))
	require.NoError(t, err)
	assert.Contains(t, string(portSrc), "type ModelDecider interface",
		"推理端口必须声明在 pkg/backtest/model_decider.go（引擎侧的窄口，只有 Decide 一个方法）")
	assert.Contains(t, string(portSrc), "apperrors.ErrCodeInternal",
		"模型路径不可交付必须让 run 失败（拒绝 / 版本锚缺失不得被吞成「跑完了」）")

	optionsSrc, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("pkg/backtest/options.go")))
	require.NoError(t, err)
	assert.Contains(t, string(optionsSrc), "func WithModelDecider(",
		"推理端口的装配入口 WithModelDecider 不见了 —— 装配层将无法接线")
}

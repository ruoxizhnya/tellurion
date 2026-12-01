package repoguard

// QT-51（BE-02）结构护栏：**`pkg/backtest` 不得 import `pkg/trading`**。
//
// 背景：回测引擎曾直接持有 `trading.LiveTrader`（`engine.go` / `options.go` /
// `execution/live_bridge.go` 三处），于是"改实盘撮合会悄悄改回测口径"。
// QT-51 把依赖反转成 `execution.ExecutionPort`，实盘适配搬到装配层
// （`cmd/analysis/wiring/live_trader_port.go`）。
//
// 执法口径：
//   - 扫描范围：`pkg/backtest` **全树**（含子包、含 `_test.go`）。
//     测试也不豁免：K5 的 paper↔backtest 对账已迁到 `e2e/backtest_live/`，
//     引擎包里不该再出现任何 `pkg/trading` 引用。
//   - 判据：import 路径 == `pkg/trading`、以 `/pkg/trading` 结尾，或含 `/pkg/trading/`
//     子包（`margin` / `reconciliation` / `broker` 同属该域）。
//   - 命中即红，报错点名文件与 import 行。
//
// 正向腿：适配层文件必须存在且同时 import 两侧，确保"切断"不是靠
// 把能力删掉，而是靠把跨域翻译收敛到一个装配点。

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/testutil/scan"
)

const (
	qt51BacktestDir = "pkg/backtest"
	qt51AdapterPath = "cmd/analysis/wiring/live_trader_port.go"
)

// TestBacktestPackage_CannotImportTrading 守住 QT-51 的依赖方向。
func TestBacktestPackage_CannotImportTrading(t *testing.T) {
	t.Parallel()

	root := scan.RepoRoot(t)
	backtestRoot := filepath.Join(root, filepath.FromSlash(qt51BacktestDir))

	violations := []string{} // "file -> import path"
	scanned := 0

	err := filepath.WalkDir(backtestRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel := fileRel(root, path)
		if rel == "" {
			return nil // 模块外
		}
		scanned++
		for _, imp := range tradingImports(t, path) {
			violations = append(violations, rel+" -> "+imp)
		}
		return nil
	})
	require.NoError(t, err)

	sort.Strings(violations)
	assert.Empty(t, violations,
		"QT-51（BE-02）：pkg/backtest 全树不许 import pkg/trading —— "+
			"引擎只认 execution.ExecutionPort；trading.LiveTrader 的适配只允许住在 "+
			"装配层（%s）。若确有新的合法通道，先改设计并更新本护栏，而不是就地绕过：\n%s",
		qt51AdapterPath, strings.Join(violations, "\n"))

	// 自证：pkg/backtest 全树 > 50 个 Go 文件（含测试）；下限取保守值。
	scan.RequireScanned(t, scanned, 50, "pkg/backtest 全树 Go 文件（QT-51 依赖方向扫描）")
}

// TestLiveTraderAdapterExistsAtCompositionLayer 是正向腿：
// 实盘适配层必须存在，且同时认识两侧（import pkg/trading + import 回测执行端）。
func TestLiveTraderAdapterExistsAtCompositionLayer(t *testing.T) {
	t.Parallel()

	root := scan.RepoRoot(t)
	adapter := filepath.Join(root, filepath.FromSlash(qt51AdapterPath))

	imports := allImports(t, adapter)
	require.NotEmpty(t, imports, "读数失败：%s 不存在或不可解析（QT-51 的适配层丢了？）", qt51AdapterPath)

	assert.Contains(t, imports, "tellurion/pkg/trading",
		"适配层必须 import pkg/trading（它是实盘侧入口）")
	assert.Contains(t, imports, "tellurion/pkg/backtest/execution",
		"适配层必须 import 回测执行端（ExecutionPort 住在 pkg/backtest/execution）")
	assert.Contains(t, imports, "tellurion/pkg/backtest",
		"适配层必须能拿到 Engine（AttachLiveTrader 注入点）")
}

// tradingImports 返回文件中 import 了 pkg/trading 的路径列表。
// 解析失败返回 nil（由 go build / go vet 负责报错，护栏不重复）。
func tradingImports(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		return nil
	}
	var hits []string
	for _, spec := range file.Imports {
		val := strings.Trim(spec.Path.Value, `"`)
		if isTradingImport(val) {
			hits = append(hits, val)
		}
	}
	return hits
}

// isTradingImport 判定 import 路径是否属于 pkg/trading 域（含子包）。
// 用边界匹配而不是裸 Contains，避免把 `pkg/tradingevil` 误判成实盘域。
func isTradingImport(path string) bool {
	return path == "pkg/trading" ||
		strings.HasSuffix(path, "/pkg/trading") ||
		strings.Contains(path, "/pkg/trading/")
}

// TestQT51IsTradingImportMatcher 锁住判据本身：精确包 / 子包命中，近似名不命中。
func TestQT51IsTradingImportMatcher(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"pkg/trading":                          true,
		"tellurion/pkg/trading":                true,
		"tellurion/pkg/trading/subpackage":     true,
		"tellurion/pkg/trading/reconciliation": true,
		"tellurion/pkg/backtest/execution":     false,
		"tellurion/pkg/tradingevil":            false,
		"tellurion/pkg/tradingx/subpackage":    false,
	}
	for path, want := range cases {
		assert.Equal(t, want, isTradingImport(path), "isTradingImport(%q)", path)
	}
}

// allImports 返回文件的全部 import 路径（解析失败返回 nil）。
func allImports(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		out = append(out, strings.Trim(spec.Path.Value, `"`))
	}
	return out
}

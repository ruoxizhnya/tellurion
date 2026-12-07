package repoguard

// ADR-048 D1/D2（`E-V36-4`，`I-V36.P1`）守卫：**净值/回撤单源**。
//
// 为什么是守卫而不是普通用例：V-36 的熔断一旦自行从行情/成交序列派生权益，行为用例
// 未必覆盖那条路径，而「第二份净值」是会静默漂移的结构性缺陷。守卫扫代码形状 ——
// `pkg/risk` 的非测试代码里每一处「持有或产出权益/回撤」的站点都被枚举出来，
// **只有显式登记过理由的站点**才放行。
//
// 判什么（AST 判，不看注释与字符串）：
//
//	D 持有类 —— 名为 Equity/Drawdown（含 `lastEquity` 之类同义名）的结构体字段、变量。
//	             站点必须写进 singleEquityWhitelist（文件 + 形态双限定）并给出理由。
//	A 产出类 —— 对上述名字的**赋值**，且右值不是「入参透传」：复合赋值（`+=` 等本地
//	             累计）、由算术/调用得来的右值、字面量都算产出 ⇒ 恒红，**不设白名单**
//	             （把它写进白名单等于允许第二份净值）。
//	I 反向依赖 —— import `pkg/backtest/tracker` / `pkg/backtest/metrics`（权益/回撤的
//	             产出方）。消费方依赖产出方就是第二份真相的入口；要复用纯函数，按
//	             ADR-048 D2 抽到中性子包 ⇒ 恒红，不设白名单。
//
// 读取、比较、透传（`view.Equity <= 0`、`req.Equity` 作分母、`Equity: req.Equity`）
// **不需要登记**：那正是「消费」的定义。白名单只留给「持有」，且必须文件 + 形态双限定 ——
// `checkorder.go` 里若新增一处自算权益，仍是 A 类，照样红。
//
// 已知边界（别把这护栏当万能）：
//   - 把计算藏在**注入实现**里的重算扫不到（例如 PortfolioReader 的实现自己在装配侧
//     算净值）；那一侧由行为用例兜：`pkg/risk` 的 `TestSingleEquitySourceBehavior`
//     要求 Portfolio 快照权益非正时**拒绝**评估，而不是补算一个；
//   - 匿名结构体与函数内定义的具名结构体的字段不扫（本仓今天没有；真出现时它上面的
//     派生赋值仍按 A 类红）；
//   - 注释里的 `Equity` 不算（parser 模式 0 不挂注释节点）—— 文档提到口径不是取数路径。
//
// 与请求单（`tellurion-risk:docs/requests/core-repoguard-single-equity-source.md`）
// 的两处口径订正（按实际代码，不按单据字面）：
//  1. 单据列的「policy*.go 的阈值」今天不存在：`MaxDrawdownLimit` 在 contracts 的
//     `ParameterBounds`，本仓 policy.go 只有指针透传，AST 里没有 Equity/Drawdown 字样。
//     唯一的阈值站点是 `breaker.go` 的 `BreakerConfig.MaxDrawdown`，理由写在白名单里。
//     **不**给 policy.go 建条目 —— 条目不再命中就是过期，本门禁会红（见下）。
//  2. 单据写「cooldown.go / firewall.go 无权益概念」：cooldown.go 确实无关；firewall.go
//     有 `FirewallRequest.Equity`（入参，原样转发给裁剪器），按持有类登记。
//
// 白名单是棘轮：条目不再命中（字段改名/删除）⇒ 红，逼着删条目 —— 白名单不许替
// 已经消失的形态打掩护（与 canonical_layer_test.go 同一取向）。
//
// 反证（守卫自身，在独立 worktree 里做，避免并发会话看到假红）：把 `checkorder.go`
// 的只读分母改成本地累计 ⇒ 红；逐字节还原后绿。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// singleEquityScope 是守卫扫描的根（相对仓根，slash 分隔）：只有风险层落在 ADR-048
// D2「不得写第二套净值/回撤公式」的边界内。
const singleEquityScope = "pkg/risk"

// 站点类别。
const (
	singleEquityKindDecl   = "decl"
	singleEquityKindAssign = "assign"
	singleEquityKindImport = "import"
)

var (
	// singleEquityNamePattern 命中「权益/回撤」相关的字段与变量名（含 lastEquity 之类前缀）。
	singleEquityNamePattern = regexp.MustCompile(`(?i)equity|drawdown`)
	// singleEquityAccumulatorPattern 命中同义的本地累计量名（不含 equity/drawdown 字样，
	// 但形状就是「按序列累加出来的净值/峰值」）。
	singleEquityAccumulatorPattern = regexp.MustCompile(`(?i)^(cumsum|cum_sum|peak|running_sum|running_total|nav_curve|equity_curve)$`)
	// singleEquityReverseImports 是权益/回撤**产出方**的包路径后缀。按后缀判，
	// 不绑 module 前缀（worktree / fork 的 module 名可能不同）。
	singleEquityReverseImports = []string{
		"/pkg/backtest/tracker",
		"/pkg/backtest/metrics",
	}
)

// singleEquityWhitelist 登记「持有权益/回撤」的合法站点，每条一个裁决：为什么是消费不是产出。
// key 的形态是 `<仓内相对路径>|<站点形态>`；形态由 AST 给出（`decl AccountView.Equity`）。
//
// 一律文件 + 形态双限定，不做整文件豁免：同一文件新增自算权益仍是 A 类，照样红。
var singleEquityWhitelist = map[string]string{
	"pkg/risk/checkorder.go|decl AccountView.Equity":         "AccountView 是权重裁决用的一次只读账户快照（PortfolioReader 注入，装配层填现金+持仓市值）；权益只作单票权重分母，`view.Equity <= 0` 时直接拒绝评估（checkorder.go:226），本包不补算",
	"pkg/risk/clipper.go|decl ClipRequest.Equity":            "ClipRequest 是裁剪器入参，equity 只用于「权重↔股数」换算；非正/非有限即拒（clipper.go:148），不派生",
	"pkg/risk/firewall.go|decl FirewallRequest.Equity":       "FirewallRequest 是防火墙入参快照，Equity 原样转发给 ClipRequest（firewall.go:111），本包不产生权益（订正单据「firewall.go 无权益概念」一句）",
	"pkg/risk/order_chain.go|decl OrderChainRequest.Equity":  "OrderChainRequest 是闸门链的入参快照（V-42.P4）：Equity 只作「权重↔股数」的分母，裁剪状态 clipState 不再另存一份（order_chain.go:331 只持有 req）；非正/非有限时换手与边界闸直接拒绝（order_chain.go:376/411），不累计、不派生、不持有曲线",
	"pkg/risk/turnover_budget.go|decl TurnoverBudget.equity": "当日权益是 `Reset(day, equity)` 显式传入的账户事实（非正即拒，算不出来不当成「无预算」）；只用于换手比例换算与名义额↔权重换算（turnover_budget.go:127），不累计、不派生",
	"pkg/risk/turnover_budget.go|decl LedgerDay.Equity":      "LedgerDay 是账本读回（`turnover.DayState` 的同口径搬运，`pkg/risk` 不 import 该包）：Equity 是当日**开账时已冻结**的账户事实，只用于回填/核对当日额度与身份比对（turnover_budget.go 的 Restore/Reconcile），本包不派生、不累计、不写第二套净值",
	// V-35.P3：换手门接账本读面（2026-12-01）。两侧都只是「搬运当日已冻结的权益」，判据不派生。
	"pkg/risk/turnover_budget.go|decl TurnoverDayRequest.Equity": "换手账读面的请求快照：值是 `OrderChainRequest.Equity` 原样透传（同日改用 `TurnoverBudget` 已冻结的那一份），只决定「按哪份权益去开/读当日账」，本包不换算、不累计、不派生",
	"pkg/risk/turnover_budget.go|decl TurnoverDayReading.Equity": "账本读回的**开账时已冻结**权益（`turnover.DayState` 同口径搬运）：只用于 `Restore`/`Reconcile` 的身份比对与 reason 里的额度说明，本包不重算、不改写",
	"pkg/risk/order_chain.go|literal TurnoverDayRequest.Equity":  "装配读面请求时把入参权益透传进 `TurnoverDayRequest`（judgeTurnoverLedger）：字面量只是字段赋值，没有任何「算权益」的动作，本包仍只读入参",
	"pkg/risk/breaker.go|decl BreakerConfig.MaxDrawdown":         "熔断**阈值上限**（0.1 = 10%），不是实测回撤；单据列的「policy*.go 阈值」今天落在 BreakerConfig 与 contracts ParameterBounds，policy.go 无此字段",
	"pkg/risk/breaker.go|decl BreakerInput.Equity":               "BreakerInput 是上游（tracker 状态机 / metrics 口径）算好的观测点入参；risk 只判阈值与接管、不重算（ADR-048 D6）",
	"pkg/risk/breaker.go|decl BreakerInput.Drawdown":             "回撤观测值由 `metrics.CalculateMaxDrawdown` 口径算出后推入；本包不写第二套回撤公式（ADR-048 D1/D2）",
	"pkg/risk/breaker.go|decl BreakerState.lastEquity":           "最近一个观测点的原值留痕（审计/回报用），Observe 从 BreakerInput 透传赋值（breaker.go:105），不参与判定也不派生",
	"pkg/risk/breaker.go|decl BreakerState.lastDrawdown":         "同上（breaker.go:106 透传），供 Drawdown() 回报最近观测值",
	// V-35.P1 / P6：冷静期判据只**消费**权益，从不产出。
	"pkg/risk/cooldown_controller.go|decl pkg.ErrCooldownEquityMissing":     "这是个错误值（哨兵），名字里有 equity 但内容是「判据不可执行」的拒绝理由；既不持有数值也不派生，cooldown_controller.go:103 用它在权益非正时拒评",
	"pkg/risk/cooldown_controller.go|decl StopLossObservation.Equity":       "触发日权益入参快照（backtest 的 tracker / trading 的持仓侧算出后推入）：判据只用它把 bps 阈值折成金额，非正/非有限即拒（cooldown_controller.go:103），本包不补算、不累计",
	"pkg/risk/cooldown_trigger.go|decl CooldownTriggerPolicy.EquityBasis":   "权益**口径名**（字符串标签，如 mark_to_market_total_value），不是权益数值；只进判据身份串（Identity → run_spec_hash），不参与任何数值计算",
	"pkg/risk/cooldown_trigger.go|decl pkg.CooldownEquityBasisMarkToMarket": "同上是口径名的常量字面量：registry 里登记「引擎真算得出来的那一种权益」，本身不持有数值",
}

// singleEquitySite 是一处「持有或产出权益/回撤」的代码站点。
type singleEquitySite struct {
	file string // 仓内 slash 相对路径
	kind string // decl / assign / import
	form string // 形态（白名单 key 的后半段）
	line int
}

func (s singleEquitySite) key() string { return s.file + "|" + s.form }

func (s singleEquitySite) String() string { return fmt.Sprintf("%s:%d %s", s.file, s.line, s.form) }

// TestSingleEquitySource 是 E-V36-4 的静态守卫。
func TestSingleEquitySource(t *testing.T) {
	t.Parallel()

	t.Run("pkg/risk 的非测试代码不得自行派生权益或回撤", func(t *testing.T) {
		t.Parallel()

		root := v2RepoRoot(t)
		scanned := 0
		var sites []singleEquitySite
		fset := token.NewFileSet()
		err := filepath.WalkDir(filepath.Join(root, singleEquityScope), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "vendor" {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			// 只扫生产代码：测试里的假 Portfolio / 对拍基准本来就要造权益数字。
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel := fileRel(root, path)
			if rel == "" {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				t.Fatalf("解析 %s 失败（扫不动就等于没扫）: %v", rel, perr)
			}
			scanned++
			sites = append(sites, singleEquitySites(rel, file, fset)...)
			return nil
		})
		require.NoError(t, err, "遍历 %s 失败", singleEquityScope)
		// 一个文件都没扫到时的「干净」是空跑，不是证据。
		require.Positive(t, scanned, "没有扫到任何生产代码（%s）—— 空跑不算通过", singleEquityScope)

		for key, why := range singleEquityWhitelist {
			if strings.TrimSpace(why) == "" {
				t.Errorf("白名单条目 %q 没写理由 —— 没有理由的豁免就是整文件豁免的变体", key)
			}
		}

		unlisted, stale := singleEquityWhitelistIssues(sites)
		assert.Empty(t, unlisted,
			"`pkg/risk` 里出现了未登记的权益/回撤站点（已扫 %d 个生产文件）：\n%s\n"+
				"口径（ADR-048 D1/D2）：权益/净值曲线只能由组合状态机产出、回撤只能由 core 指标函数产出；"+
				"risk 侧只许读入参、比较、透传，发现「算不出来」时必须拒绝评估而不是补算。\n"+
				"读取/比较/透传不需要登记；确属「持有入参快照」的字段才登记进 singleEquityWhitelist，"+
				"格式是 `<仓内相对路径>|<站点形态>` 并写清为什么是消费不是产出；"+
				"派生赋值与反向依赖（`pkg/backtest/tracker` / `pkg/backtest/metrics`）不设白名单 —— "+
				"要复用指标请按 ADR-048 D2 抽到中性子包。",
			scanned, strings.Join(unlisted, "\n"))
		assert.Empty(t, stale,
			"singleEquityWhitelist 里这些条目已经不命中任何站点了 —— 删掉对应条目，"+
				"白名单不许替已消失的形态打掩护：\n%s", strings.Join(stale, "\n"))
	})

	t.Run("检测器自检：把净值的只读分母换成累计变量必须被判违规", func(t *testing.T) {
		t.Parallel()

		const derived = `package probe

type Snapshot struct {
	Equity float64
}

func recompute(view Snapshot, pnl []float64) Snapshot {
	total := 0.0
	for _, p := range pnl {
		total += p
	}
	view.Equity = total
	return view
}`
		sites := singleEquityProbe(t, derived)
		assert.Contains(t, singleEquityForms(sites), "assign view.Equity",
			"检测器没认出「把权益改成本地累计」—— 那这守卫的绿是假绿")
	})

	t.Run("检测器自检：复合赋值（本地累计）与同义峰值变量必须被判违规", func(t *testing.T) {
		t.Parallel()

		const accumulating = `package probe

func accumulate(equity float64, trades []float64) float64 {
	for _, t := range trades {
		equity += t
	}
	return equity
}

func peakOf(closes []float64) float64 {
	peak := 0.0
	for _, c := range closes {
		if c > peak {
			peak = c
		}
	}
	return peak
}`
		sites := singleEquityProbe(t, accumulating)
		forms := singleEquityForms(sites)
		assert.Contains(t, forms, "assign equity（+= 等复合赋值）",
			"检测器没认出 `equity += …` 这种本地累计")
		assert.Contains(t, forms, "assign peak",
			"检测器没认出同义的峰值变量（不叫 equity 也是净值派生）")
	})

	t.Run("检测器自检：读取/比较/透传不算产出", func(t *testing.T) {
		t.Parallel()

		const consuming = `package probe

type Snapshot struct {
	Equity float64
}

type observed struct {
	Equity   float64
	Drawdown float64
}

func consume(view Snapshot, in observed, out *Snapshot) float64 {
	if view.Equity <= 0 {
		return 0
	}
	*out = Snapshot{Equity: in.Equity}
	if in.Drawdown >= 0.1 {
		return in.Drawdown
	}
	return view.Equity
}`
		sites := singleEquityProbe(t, consuming)
		var produced []string
		for _, site := range sites {
			if site.kind != singleEquityKindDecl {
				produced = append(produced, site.String())
			}
		}
		assert.Empty(t, produced,
			"只读分母、比较与 `Equity: in.Equity` 透传都不是产出，不得误伤：\n%s",
			strings.Join(produced, "\n"))
	})

	t.Run("检测器自检：反向依赖权益产出方必须被判违规", func(t *testing.T) {
		t.Parallel()

		const reverse = `package probe

import metrics "tellurion/pkg/backtest/metrics"

var _ = metrics.CalculateMaxDrawdown
`
		sites := singleEquityProbe(t, reverse)
		assert.Contains(t, singleEquityForms(sites), "import tellurion/pkg/backtest/metrics",
			"检测器没认出反向 import 权益产出方（ADR-048 D2 的第二份真相入口）")
	})

	t.Run("检测器自检：白名单过期必须报", func(t *testing.T) {
		t.Parallel()

		// 只喂一个未被白名单认领的站点：白名单里的条目全都不命中 ⇒ 全部过期。
		unlisted, stale := singleEquityWhitelistIssues([]singleEquitySite{
			{file: "pkg/risk/probe.go", kind: singleEquityKindDecl, form: "decl Probe.Equity", line: 3},
		})
		assert.NotEmpty(t, unlisted, "未登记的持有站点必须报")
		require.Len(t, stale, len(singleEquityWhitelist),
			"白名单条目一条都没命中时必须全部判过期，实际：%v", stale)
	})
}

// singleEquityProbe 把一段构造源码喂给检测器（纯字符串夹具，不落盘）。
func singleEquityProbe(t *testing.T, src string) []singleEquitySite {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "probe.go", src, 0)
	require.NoError(t, err, "夹具源码解析失败")
	return singleEquitySites("probe.go", file, fset)
}

// singleEquityForms 取站点形态（断言用）。
func singleEquityForms(sites []singleEquitySite) []string {
	out := make([]string, 0, len(sites))
	for _, site := range sites {
		out = append(out, site.form)
	}
	return out
}

// singleEquityWhitelistIssues 是白名单比对（与上报分开，便于纯夹具自检）：
// 返回未登记站点与过期条目，两者都必须为空才算绿。
func singleEquityWhitelistIssues(sites []singleEquitySite) (unlisted, stale []string) {
	hit := map[string]bool{}
	seen := map[string]bool{}
	for _, site := range sites {
		key := site.key()
		if _, ok := singleEquityWhitelist[key]; ok {
			hit[key] = true
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unlisted = append(unlisted, site.String())
	}
	for key := range singleEquityWhitelist {
		if !hit[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(unlisted)
	sort.Strings(stale)
	return unlisted, stale
}

// singleEquitySites 枚举一个文件里权益/回撤相关的站点。
func singleEquitySites(rel string, file *ast.File, fset *token.FileSet) []singleEquitySite {
	var sites []singleEquitySite
	add := func(kind, form string, pos token.Pos) {
		sites = append(sites, singleEquitySite{file: rel, kind: kind, form: form, line: fset.Position(pos).Line})
	}

	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if singleEquityIsReverseImport(path) {
			add(singleEquityKindImport, "import "+path, imp.Pos())
		}
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			sites = append(sites, singleEquityGenSites(rel, d, fset)...)
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			sites = append(sites, singleEquityFuncSites(rel, d, fset)...)
		}
	}
	return sites
}

// singleEquityGenSites 处理包级 type/var/const 声明：具名结构体的字段就是「持有」站点。
func singleEquityGenSites(rel string, decl *ast.GenDecl, fset *token.FileSet) []singleEquitySite {
	var sites []singleEquitySite
	add := func(form string, pos token.Pos) {
		sites = append(sites, singleEquitySite{file: rel, kind: singleEquityKindDecl, form: form, line: fset.Position(pos).Line})
	}
	for _, spec := range decl.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			structType, ok := s.Type.(*ast.StructType)
			if !ok || structType.Fields == nil {
				continue
			}
			for _, field := range structType.Fields.List {
				for _, name := range field.Names {
					if singleEquityNameMatch(name.Name) {
						add("decl "+s.Name.Name+"."+name.Name, name.Pos())
					}
				}
			}
		case *ast.ValueSpec:
			for _, name := range s.Names {
				if singleEquityNameMatch(name.Name) {
					add("decl pkg."+name.Name, name.Pos())
				}
			}
		}
	}
	return sites
}

// singleEquityFuncSites 处理函数体：赋值、结构体字面量键、局部变量声明。
func singleEquityFuncSites(rel string, fn *ast.FuncDecl, fset *token.FileSet) []singleEquitySite {
	params := map[string]bool{}
	if fn.Recv != nil {
		for _, field := range fn.Recv.List {
			for _, name := range field.Names {
				params[name.Name] = true
			}
		}
	}
	if fn.Type != nil && fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			for _, name := range field.Names {
				params[name.Name] = true
			}
		}
	}

	var sites []singleEquitySite
	add := func(kind, form string, pos token.Pos) {
		sites = append(sites, singleEquitySite{file: rel, kind: kind, form: form, line: fset.Position(pos).Line})
	}

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				full, name, ok := singleEquityTarget(lhs)
				if !ok || !singleEquityNameMatch(name) {
					continue
				}
				if node.Tok != token.ASSIGN && node.Tok != token.DEFINE {
					add(singleEquityKindAssign, "assign "+full+"（+= 等复合赋值）", node.Pos())
					continue
				}
				if singleEquityPassthrough(singleEquityRHSAt(node, i), params) {
					continue
				}
				add(singleEquityKindAssign, "assign "+full, node.Pos())
			}
		case *ast.CompositeLit:
			typeName := singleEquityTypeName(node.Type)
			for _, elt := range node.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok || !singleEquityNameMatch(key.Name) {
					continue
				}
				if singleEquityPassthrough(kv.Value, params) {
					continue
				}
				add(singleEquityKindAssign, "literal "+typeName+"."+key.Name, kv.Pos())
			}
		case *ast.ValueSpec:
			for _, name := range node.Names {
				if singleEquityNameMatch(name.Name) {
					add(singleEquityKindDecl, "decl local."+name.Name, name.Pos())
				}
			}
		}
		return true
	})
	return sites
}

// singleEquityNameMatch 判断标识符是不是权益/回撤相关（含同义累计量）。
func singleEquityNameMatch(name string) bool {
	return singleEquityNamePattern.MatchString(name) || singleEquityAccumulatorPattern.MatchString(name)
}

// singleEquityIsReverseImport 判断 import 路径是不是权益/回撤的产出方。
func singleEquityIsReverseImport(path string) bool {
	for _, suffix := range singleEquityReverseImports {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// singleEquityTarget 取赋值目标的「a.b」形态与末级名字。
func singleEquityTarget(expr ast.Expr) (full, name string, ok bool) {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name, e.Name, true
	case *ast.SelectorExpr:
		if x, isIdent := e.X.(*ast.Ident); isIdent {
			return x.Name + "." + e.Sel.Name, e.Sel.Name, true
		}
		return e.Sel.Name, e.Sel.Name, true
	case *ast.StarExpr:
		return singleEquityTarget(e.X)
	case *ast.IndexExpr:
		return singleEquityTarget(e.X)
	}
	return "", "", false
}

// singleEquityRHSAt 取与第 i 个左值对应的右值（多值赋值的对齐口径）。
func singleEquityRHSAt(stmt *ast.AssignStmt, i int) ast.Expr {
	if len(stmt.Rhs) == len(stmt.Lhs) {
		return stmt.Rhs[i]
	}
	if len(stmt.Rhs) == 1 {
		return stmt.Rhs[0]
	}
	return nil
}

// singleEquityPassthrough 判断右值是不是「把已有的权益/回撤原样搬过来」：
//   - 参数（或接收者）本身：`equity`；
//   - 某个值上的同名字段：`in.Equity`、`view.Drawdown`（从快照/入参取值，不是重算）。
//
// 算术、函数调用、字面量都不算透传 —— 那是产出。
func singleEquityPassthrough(expr ast.Expr, params map[string]bool) bool {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return singleEquityPassthrough(e.X, params)
	case *ast.Ident:
		return params[e.Name]
	case *ast.SelectorExpr:
		return singleEquityNameMatch(e.Sel.Name)
	}
	return false
}

// singleEquityTypeName 取结构体字面量的类型名（用于组出可读的站点形态）。
func singleEquityTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.StarExpr:
		return singleEquityTypeName(e.X)
	case *ast.ArrayType:
		return "[]" + singleEquityTypeName(e.Elt)
	}
	return "?"
}

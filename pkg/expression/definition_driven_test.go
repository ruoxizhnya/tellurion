// E-V04-2 / I-V04.P3：定义驱动的因子编译与求值（零 DDL）。
//
// 判据（设计 §3 E-V04-2）：新增/变更公式型因子只需要一条定义数据——
// 不改 DDL、不写 SQL、不加 Go 出口。本测试对 `domain.BuiltinFactorDefinitions`
// 里所有 leaf/formula 型种子做「投影 → 编译 → 求值」全链路，并钉住
// fail-closed 面（未登记字段 / 声明不一致 / 非法窗口 / 配额超限）。
package expression

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"testing"

	"tellurion/pkg/domain"
)

const definitionBars = 40

// definitionProvider 是测试用的确定性数据源（覆盖种子定义引用的全部字段）。
type definitionProvider struct {
	fields map[string][]float64
}

func (p *definitionProvider) GetField(symbol, field string, lookback int) ([]float64, error) {
	series, ok := p.fields[field]
	if !ok {
		return nil, fmt.Errorf("provider 无字段 %q", field)
	}
	return series, nil
}

func (p *definitionProvider) GetSymbols() []string { return []string{"AAA"} }

func (p *definitionProvider) Fields() []string {
	names := make([]string, 0, len(p.fields))
	for name := range p.fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func newDefinitionProvider() *definitionProvider {
	closeSeries := make([]float64, definitionBars)
	peSeries := make([]float64, definitionBars)
	roeSeries := make([]float64, definitionBars)
	turnoverSeries := make([]float64, definitionBars)
	for i := 0; i < definitionBars; i++ {
		x := float64(i)
		closeSeries[i] = 50 + 3*math.Sin(x*0.2) + x*0.05 // 恒正
		peSeries[i] = 15 + 2*math.Sin(x*0.3)             // 恒正
		roeSeries[i] = 0.12 + 0.01*math.Sin(x*0.4)       // 恒正
		turnoverSeries[i] = 0.02 + 0.005*(1+math.Sin(x*0.25))
	}
	return &definitionProvider{fields: map[string][]float64{
		"close":         closeSeries,
		"pe":            peSeries,
		"roe":           roeSeries,
		"turnover_rate": turnoverSeries,
	}}
}

// TestDefinitionDriven 对全部公式型/叶子型种子定义做零 DDL 编译与求值。
func TestDefinitionDriven(t *testing.T) {
	provider := newDefinitionProvider()
	compiled := 0

	for _, def := range domain.BuiltinFactorDefinitions {
		if def.Kernel != domain.KernelLeaf && def.Kernel != domain.KernelFormula {
			continue // code / pending 型不进公式引擎（另有 fail-closed 出口）
		}
		def := def
		compiled++
		t.Run(string(def.Name), func(t *testing.T) {
			definition := Definition{
				Name:        string(def.Name),
				Formula:     def.Formula,
				Validity:    def.Validity,
				InputFields: def.InputFields,
			}
			cd, err := CompileDefinition(definition, DefaultLimits())
			if err != nil {
				t.Fatalf("零 DDL 编译失败：%v", err)
			}
			if cd.Hash() == "" {
				t.Fatal("编译产物缺少 provenance 哈希")
			}

			result, err := NewEvaluator(provider).Evaluate(cd.Expression.AST, 0)
			if err != nil {
				t.Fatalf("求值失败：%v", err)
			}
			series := result["AAA"]
			if len(series) != definitionBars {
				t.Fatalf("求值长度 %d，want %d", len(series), definitionBars)
			}
			if last := series[len(series)-1]; !isFiniteFloat(last) {
				t.Fatalf("末值 %v 非有限 —— 种子定义在确定性正数样本上应产出有效分数", last)
			}

			if cd.Validity != nil {
				validity, err := NewEvaluator(provider).Evaluate(cd.Validity.AST, 0)
				if err != nil {
					t.Fatalf("validity 求值失败：%v", err)
				}
				if got := validity["AAA"][definitionBars-1]; got != 1 {
					t.Errorf("validity 末值=%v，want 1（样本全部在定义域内）", got)
				}
			}

			// 内容指纹可复现：同一份定义重新编译得到同一哈希。
			again, err := CompileDefinition(definition, DefaultLimits())
			if err != nil {
				t.Fatalf("重复编译失败：%v", err)
			}
			if again.Hash() != cd.Hash() {
				t.Errorf("同一份定义两次编译哈希不同：%s != %s", again.Hash(), cd.Hash())
			}
		})
	}
	if compiled < 4 {
		t.Fatalf("只编译了 %d 条 leaf/formula 种子定义（下限 4）—— 种子清单变了？", compiled)
	}

	// 零 DDL 的正面腿：一条**新增**定义（不在种子清单里）只需数据即可编译求值。
	t.Run("新增定义零 DDL", func(t *testing.T) {
		def := Definition{
			Name:        "custom_activity_ratio",
			Formula:     "turnover_rate / ts_mean(turnover_rate, 20) - 1",
			Validity:    "turnover_rate > 0 and ts_mean(turnover_rate, 20) > 0",
			InputFields: []string{"turnover_rate"},
		}
		cd, err := CompileDefinition(def, DefaultLimits())
		if err != nil {
			t.Fatalf("新增定义编译失败：%v", err)
		}
		result, err := NewEvaluator(provider).Evaluate(cd.Expression.AST, 0)
		if err != nil {
			t.Fatalf("新增定义求值失败：%v", err)
		}
		if last := result["AAA"][definitionBars-1]; !isFiniteFloat(last) {
			t.Fatalf("新增定义末值 %v 非有限", last)
		}
	})

	// 字段抽取：公式引用面（含横截面分组标签）必须完整。
	t.Run("输入字段抽取", func(t *testing.T) {
		expr := mustParseExpression(t, "ts_mean(close, 5) + cs_rank(pe)")
		got := expr.InputFields()
		want := []string{"close", "pe"}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("InputFields()=%v，want %v", got, want)
		}
		neutralized := mustParseExpression(t, "cs_neutralize(close, sector)")
		if got := neutralized.InputFields(); len(got) != 2 || got[0] != "close" || got[1] != "sector" {
			t.Errorf("含分组标签的 InputFields()=%v，want [close sector]", got)
		}
	})
}

// TestDefinitionDrivenFailsClosed 钉住编译期的拒绝面。
func TestDefinitionDrivenFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		def  Definition
	}{
		{
			name: "未登记字段",
			def:  Definition{Formula: "market_cap", InputFields: []string{"market_cap"}},
		},
		{
			name: "声明与公式不一致",
			def:  Definition{Formula: "close", InputFields: []string{"open"}},
		},
		{
			name: "有效性引用未声明字段",
			def:  Definition{Formula: "close", Validity: "open > 0", InputFields: []string{"close"}},
		},
		{
			name: "空公式",
			def:  Definition{Formula: "  ", InputFields: []string{"close"}},
		},
		{
			name: "空输入声明",
			def:  Definition{Formula: "close"},
		},
		{
			name: "未登记算子",
			def:  Definition{Formula: "foo(close)", InputFields: []string{"close"}},
		},
		{
			name: "非法窗口",
			def:  Definition{Formula: "ts_mean(close, 0)", InputFields: []string{"close"}},
		},
		{
			name: "保留字",
			def:  Definition{Formula: "for(close)", InputFields: []string{"close"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := CompileDefinition(tc.def, DefaultLimits()); err == nil {
				t.Fatalf("非法定义 %+v 编译通过了", tc.def)
			}
		})
	}

	t.Run("资源配额", func(t *testing.T) {
		def := Definition{
			Formula:     "close + close + close + close + close",
			InputFields: []string{"close"},
		}
		_, err := CompileDefinition(def, Limits{MaxNodes: 3})
		var limitErr *LimitError
		if !errors.As(err, &limitErr) {
			t.Fatalf("超配额未返回 *LimitError：%v", err)
		}
		if limitErr.Limit != "nodes" {
			t.Errorf("触发配额 %q，want nodes", limitErr.Limit)
		}
	})

	t.Run("边界与 nil", func(t *testing.T) {
		// 配额配置本身非法（负数）必须在解析前拒绝。
		if _, err := Compile("close", Limits{MaxNodes: -1}); err == nil {
			t.Error("负数配额未被 Compile 拒绝")
		}
		// 重复字段声明是装配错误。
		if _, err := CompileDefinition(Definition{
			Formula:     "close",
			InputFields: []string{"close", "close"},
		}, Limits{}); err == nil {
			t.Error("重复字段声明未被拒绝")
		}
		// 无 validity 的定义：Hash 走空 validity 分支，仍必须非空。
		noValidity, err := CompileDefinition(Definition{
			Formula:     "close",
			InputFields: []string{"close"},
		}, Limits{})
		if err != nil {
			t.Fatalf("无 validity 定义编译失败：%v", err)
		}
		if noValidity.Hash() == "" {
			t.Error("无 validity 的编译产物哈希为空")
		}
		var nilCompiled *CompiledDefinition
		if got := nilCompiled.Hash(); got != "" {
			t.Errorf("nil CompiledDefinition 哈希应为空，got %q", got)
		}
		var nilExpr *Expression
		if got := nilExpr.InputFields(); got != nil {
			t.Errorf("nil 表达式的 InputFields 应为 nil，got %v", got)
		}
	})
}

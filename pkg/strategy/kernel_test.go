package strategy

// I-V03.P1 / E-V03-1（core 侧判据）：`go test ./pkg/strategy -run TestKernelPurity -v`。
//
// 本文件证四件事：
//  1. **形状纯**：`Kernel` 的方法签名里没有任何 I/O / 时钟 / context / 回调 /
//     通道 / 指针类型（反射逐参数判，新增一个 `context.Context` 立刻红）；
//  2. **导入纯**：`kernel.go` 不 import os / io / net / plugin / context / time
//     （AST 扫真实 import 块，注释里提到不算）；
//  3. **确定性 + 无未来**：同输入两次执行逐项相同；第 i 次决策只拿到
//     `Bars[:i+1]`（看不到未来是结构性质，不是纪律）；
//  4. **同一棵监督树**：Go 内核与进程外内核适配器都经 `Supervise` 执行，
//     nil / panic / 报错三种失败口径一致。
//
// 另带 I-V29.P2/P3 的首个可验收切片（声明校验）与 I-V29.P4 的声明指纹：
// 缺特征 / 越界参数 / 缺数据集 ⇒ 启动失败；声明变 ⇒ 指纹变。
// 它们与内核纯度共用本文件，避免再多一个只跑一次的验收入口。

import (
	"context"
	"go/parser"
	"go/token"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	coredomain "tellurion/pkg/domain"
)

// ─── 1/2. 形状与导入 ───────────────────────────────────────────────

// pureTypeNames 是内核签名里**允许**出现的类型。
//
// 白名单而不是黑名单：黑名单永远差一个类型（改成 `context.Context` 的别名、
// 换成自定义 `Clock` 接口都能绕过去）。签名面就这么大，穷举才关得住。
var pureTypeNames = map[string]bool{
	"string":                  true,
	"error":                   true,
	"strategy.KernelInput":    true,
	"strategy.KernelResult":   true,
	"strategy.KernelDecision": true,
}

func TestKernelPurity(t *testing.T) {
	t.Run("方法签名只含纯类型", func(t *testing.T) {
		kt := reflect.TypeOf((*Kernel)(nil)).Elem()

		methods := make([]string, 0, kt.NumMethod())
		for i := 0; i < kt.NumMethod(); i++ {
			methods = append(methods, kt.Method(i).Name)
		}
		sort.Strings(methods)
		assert.Equal(t, []string{"Decide", "Name", "Run"}, methods,
			"Kernel 的方法集是冻结面：新增方法必须先在 TestKernelPurity 里表态")

		for i := 0; i < kt.NumMethod(); i++ {
			m := kt.Method(i)
			for in := 0; in < m.Type.NumIn(); in++ {
				assert.True(t, pureTypeName(m.Type.In(in)),
					"Kernel.%s 的第 %d 个参数类型 %q 不是纯类型 —— 内核不得持有 I/O / 时钟 / context / 回调",
					m.Name, in, m.Type.In(in))
			}
			for out := 0; out < m.Type.NumOut(); out++ {
				assert.True(t, pureTypeName(m.Type.Out(out)),
					"Kernel.%s 的第 %d 个返回值类型 %q 不是纯类型", m.Name, out, m.Type.Out(out))
			}
		}
	})

	t.Run("kernel.go 不 import I/O 与时钟包", func(t *testing.T) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "kernel.go", nil, parser.ImportsOnly)
		require.NoError(t, err, "解析 kernel.go 失败")

		forbidden := map[string]string{
			"context": "context.Context 把取消/超时带进决策路径",
			"time":    "time 让内核可以直接读墙钟（逻辑时钟由事件内核提供）",
			"os":      "os 是文件/环境/进程 I/O",
			"io":      "io 是流 I/O",
			"net":     "net 是网络 I/O",
			"plugin":  "plugin 会在进程内执行外来代码",
		}
		for _, spec := range f.Imports {
			path := strings.Trim(spec.Path.Value, `"`)
			base := path
			if idx := strings.LastIndex(path, "/"); idx >= 0 {
				base = path[idx+1:]
			}
			if why, bad := forbidden[base]; bad {
				t.Errorf("kernel.go 引入了 %q：%s", path, why)
			}
			assert.NotContains(t, path, "os/exec", "内核不得拉起子进程")
		}
	})

	t.Run("确定性：同输入两次执行逐项相同", func(t *testing.T) {
		k, err := NewFuncKernel("deterministic", func(in KernelInput) (KernelDecision, error) {
			return KernelDecision{Symbol: in.Symbol, TargetWeight: 0.25, Reason: "fixed"}, nil
		})
		require.NoError(t, err)

		in := KernelInput{Symbol: "600000.SH", Bars: testBars(t, 3)}
		a, err := Supervise(k, in)
		require.NoError(t, err)
		b, err := Supervise(k, in)
		require.NoError(t, err)
		assert.Equal(t, a, b)
		assert.Len(t, a.Decisions, 3)
	})

	t.Run("无未来：第 i 次决策只看见前 i+1 条 bar", func(t *testing.T) {
		var seen []int
		k, err := NewFuncKernel("no-lookahead", func(in KernelInput) (KernelDecision, error) {
			seen = append(seen, len(in.Bars))
			return KernelDecision{Symbol: in.Symbol}, nil
		})
		require.NoError(t, err)

		_, err = Supervise(k, KernelInput{Symbol: "600000.SH", Bars: testBars(t, 4)})
		require.NoError(t, err)
		assert.Equal(t, []int{1, 2, 3, 4}, seen, "第 i 次决策看到的 bar 数必须是 i+1")
	})

	t.Run("适配器缺失即拒绝装配", func(t *testing.T) {
		_, err := NewFuncKernel("x", nil)
		require.Error(t, err)
		_, err = NewSidecarKernel("python", nil)
		require.Error(t, err)
		_, err = NewGoKernel(nil)
		require.Error(t, err)
		_, err = NewFuncKernel("", func(KernelInput) (KernelDecision, error) { return KernelDecision{}, nil })
		require.Error(t, err)
	})

	t.Run("Go 与进程外内核走同一接口与同一监督树", func(t *testing.T) {
		bars := testBars(t, 2)

		goKernel, err := NewGoKernel(&probeGenerator{})
		require.NoError(t, err)
		sidecar, err := NewSidecarKernel("python", func(in KernelInput) (KernelDecision, error) {
			return KernelDecision{Symbol: in.Symbol, TargetWeight: 0.5, Reason: "buy"}, nil
		})
		require.NoError(t, err)

		in := KernelInput{Symbol: "600000.SH", Bars: bars}
		goRes, err := Supervise(goKernel, in)
		require.NoError(t, err)
		pyRes, err := Supervise(sidecar, in)
		require.NoError(t, err)

		require.Len(t, goRes.Decisions, len(bars))
		require.Len(t, pyRes.Decisions, len(bars))
		assert.Equal(t, 0.5, goRes.Decisions[0].TargetWeight,
			"Go 适配器把信号 Strength 折成目标权重")
		assert.Equal(t, pyRes.Decisions[0].TargetWeight, goRes.Decisions[0].TargetWeight,
			"两个内核实现同一个接口，同一输入应给出同一意图（对拍的最小前提）")
	})

	t.Run("监督树把 nil 与 panic 折成同一类错误", func(t *testing.T) {
		_, err := Supervise(nil, KernelInput{})
		require.ErrorIs(t, err, ErrKernelMissing)

		panicking, err := NewFuncKernel("panics", func(KernelInput) (KernelDecision, error) {
			panic("boom")
		})
		require.NoError(t, err)
		_, err = Supervise(panicking, KernelInput{Symbol: "600000.SH", Bars: testBars(t, 1)})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "panic")
	})

	// ─── 3. 声明校验（I-V29.P2/P3 首切片）─────────────────────────

	t.Run("缺特征启动失败并点名", func(t *testing.T) {
		manifest := testManifest()
		manifest.RequiredFeatures = append(manifest.RequiredFeatures, run.FeatureRequirement{
			Name: "missing_feature", DType: domain.DTypeFloat64, Unit: "ratio", Required: true,
		})
		err := ValidateKernelDeclaration(manifest, KernelEnvironment{
			Features: map[string]KernelFeature{
				"momentum_20d": {DType: domain.DTypeFloat64, Unit: "ratio"},
				"close":        {DType: domain.DTypeFloat64, Unit: "CNY/share"},
			},
			Datasets: map[string]bool{"ohlcv_daily_qfq": true},
		}, map[string]any{"lookback": 20, "top_n": 5})
		require.Error(t, err)
		assert.True(t, IsKernelDeclarationError(err))
		assert.Contains(t, err.Error(), "missing_feature")
	})

	t.Run("特征 dtype / unit 不一致启动失败", func(t *testing.T) {
		manifest := testManifest()
		err := ValidateKernelDeclaration(manifest, KernelEnvironment{
			Features: map[string]KernelFeature{
				"momentum_20d": {DType: domain.DTypeFloat64, Unit: "ratio"},
				"close":        {DType: domain.DTypeFloat64, Unit: "CNY"}, // unit 写错
			},
			Datasets: map[string]bool{"ohlcv_daily_qfq": true},
		}, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unit")
		assert.Contains(t, err.Error(), "close")
	})

	t.Run("参数越界 / 未声明 / 缺必填都启动失败", func(t *testing.T) {
		manifest := testManifest()
		env := KernelEnvironment{
			Features: map[string]KernelFeature{
				"momentum_20d": {DType: domain.DTypeFloat64, Unit: "ratio"},
				"close":        {DType: domain.DTypeFloat64, Unit: "CNY/share"},
			},
			Datasets: map[string]bool{"ohlcv_daily_qfq": true},
		}
		err := ValidateKernelDeclaration(manifest, env, map[string]any{
			"lookback": 500, // 越界（max 250）
			"bogus":    1,   // 未声明
			// missing top_n（required=true）
		})
		require.Error(t, err)
		msg := err.Error()
		assert.Contains(t, msg, "lookback")
		assert.Contains(t, msg, "上界")
		assert.Contains(t, msg, "bogus")
		assert.Contains(t, msg, "top_n")
	})

	t.Run("缺数据依赖启动失败", func(t *testing.T) {
		manifest := testManifest()
		env := KernelEnvironment{
			Features: map[string]KernelFeature{
				"momentum_20d": {DType: domain.DTypeFloat64, Unit: "ratio"},
				"close":        {DType: domain.DTypeFloat64, Unit: "CNY/share"},
			},
			Datasets: map[string]bool{}, // 没登记 ohlcv_daily_qfq
		}
		err := ValidateKernelDeclaration(manifest, env, map[string]any{
			"lookback": 20,
			"top_n":    5,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ohlcv_daily_qfq")
	})

	t.Run("声明齐全可启动", func(t *testing.T) {
		manifest := testManifest()
		env := KernelEnvironment{
			Features: map[string]KernelFeature{
				"momentum_20d": {DType: domain.DTypeFloat64, Unit: "ratio"},
				"close":        {DType: domain.DTypeFloat64, Unit: "CNY/share"},
			},
			Datasets: map[string]bool{"ohlcv_daily_qfq": true},
		}
		require.NoError(t, ValidateKernelDeclaration(manifest, env, map[string]any{
			"lookback": 20,
			"top_n":    5,
		}))
	})

	t.Run("声明自相矛盾时不产出指纹", func(t *testing.T) {
		_, err := ManifestHash(run.StrategyManifest{})
		require.Error(t, err)
	})

	t.Run("声明变则指纹变、同声明则指纹稳定", func(t *testing.T) {
		a, err := ManifestHash(testManifest())
		require.NoError(t, err)
		b, err := ManifestHash(testManifest())
		require.NoError(t, err)
		assert.Equal(t, a, b, "同一份声明必须得到同一指纹")
		assert.Len(t, a, 64)

		changed := testManifest()
		changed.Params[0].Max = floatPtr(120)
		c, err := ManifestHash(changed)
		require.NoError(t, err)
		assert.NotEqual(t, a, c, "参数边界变了，声明指纹必须变")

		changedFeature := testManifest()
		changedFeature.RequiredFeatures[1].Required = false
		d, err := ManifestHash(changedFeature)
		require.NoError(t, err)
		assert.NotEqual(t, a, d, "required 标记变了，声明指纹必须变")
	})

	t.Run("参数类型与数值宽度都按声明校验", func(t *testing.T) {
		manifest := run.StrategyManifest{
			StrategyID: "typed",
			Version:    "1.0.0",
			Frequency:  market.Freq1d,
			Universe:   []string{"600000.SH"},
			RequiredFeatures: []run.FeatureRequirement{
				{Name: "close", DType: domain.DTypeFloat64, Unit: "CNY/share", Required: true},
			},
			Params: []run.ParamSchema{
				{Name: "mode", Type: run.ParamTypeString},
				{Name: "hedge", Type: run.ParamTypeBool},
				{Name: "lookback", Type: run.ParamTypeNumber, Min: floatPtr(5), Max: floatPtr(250)},
			},
			DataDependencies: []run.DataDependency{{Dataset: "ohlcv_daily_qfq", Frequency: market.Freq1d}},
		}
		env := KernelEnvironment{
			Features: map[string]KernelFeature{
				"close": {DType: domain.DTypeFloat64, Unit: "CNY/share"},
			},
			Datasets: map[string]bool{"ohlcv_daily_qfq": true},
		}

		// 类型全对 + 数值宽度各异（int / int64 / float32）都应通过。
		require.NoError(t, ValidateKernelDeclaration(manifest, env, map[string]any{
			"mode":     "long",
			"hedge":    true,
			"lookback": int32(20),
		}))
		require.NoError(t, ValidateKernelDeclaration(manifest, env, map[string]any{
			"mode":     "long",
			"hedge":    true,
			"lookback": int64(20),
		}))
		require.NoError(t, ValidateKernelDeclaration(manifest, env, map[string]any{
			"mode":     "long",
			"hedge":    true,
			"lookback": float32(20),
		}))

		// 类型不对 / 数值给了字符串 / NaN：逐条报错。
		err := ValidateKernelDeclaration(manifest, env, map[string]any{
			"mode":     1,
			"hedge":    "yes",
			"lookback": "20",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mode")
		assert.Contains(t, err.Error(), "hedge")
		assert.Contains(t, err.Error(), "lookback")

		err = ValidateKernelDeclaration(manifest, env, map[string]any{
			"mode":     "long",
			"hedge":    true,
			"lookback": math.NaN(),
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "有限")
	})

	t.Run("适配器把信号折成权重并透传错误", func(t *testing.T) {
		bars := testBars(t, 1)

		sellKernel, err := NewGoKernel(&stubGenerator{
			signals: []Signal{{Symbol: "600000.SH", Action: "sell", Strength: 0.9}},
		})
		require.NoError(t, err)
		res, err := Supervise(sellKernel, KernelInput{Symbol: "600000.SH", Bars: bars})
		require.NoError(t, err)
		require.Len(t, res.Decisions, 1)
		assert.Equal(t, 0.0, res.Decisions[0].TargetWeight, "卖出信号的目标权重是 0（清仓），不是 Strength")

		errKernel, err := NewGoKernel(&stubGenerator{err: assert.AnError})
		require.NoError(t, err)
		_, err = Supervise(errKernel, KernelInput{Symbol: "600000.SH", Bars: bars})
		require.ErrorIs(t, err, assert.AnError, "策略错误必须原样上抛（监督树不吞错）")
	})

	t.Run("空 bar 序列不决策", func(t *testing.T) {
		k, err := NewFuncKernel("empty", func(KernelInput) (KernelDecision, error) {
			return KernelDecision{TargetWeight: 1}, nil
		})
		require.NoError(t, err)
		d, err := k.Decide(KernelInput{Symbol: "600000.SH"})
		require.NoError(t, err)
		assert.Equal(t, 0.0, d.TargetWeight, "没有 bar 就没有决策，不能凭空给权重")
		assert.Empty(t, mustRun(t, k, KernelInput{Symbol: "600000.SH"}).Decisions)

		var nilKernel *FuncKernel
		_, err = nilKernel.Decide(KernelInput{})
		require.Error(t, err, "未装配的内核必须拒绝决策，而不是零值放行")
	})
}

// mustRun 跑一次 Run 并断言无错（测试内小helper，避免每处重复三行）。
func mustRun(t *testing.T, k Kernel, in KernelInput) KernelResult {
	t.Helper()
	res, err := Supervise(k, in)
	require.NoError(t, err)
	return res
}

// pureTypeName 判定一个签名类型是否在纯类型白名单内。
func pureTypeName(t reflect.Type) bool {
	return pureTypeNames[t.String()]
}

// testBars 造 n 条合法 MarketBar（日频、CNY/share、股、收盘后可见）。
func testBars(t *testing.T, n int) []market.MarketBar {
	t.Helper()
	out := make([]market.MarketBar, 0, n)
	for i := 0; i < n; i++ {
		day := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i)
		bar, err := market.NewMarketBar(market.MarketBarFields{
			TimestampUTCms: day.UnixMilli(),
			Symbol:         "600000.SH",
			Open:           10, High: 11, Low: 9.5, Close: 10.5,
			Volume:        1_000_000,
			IsTradable:    true,
			AdjustFactor:  1,
			TradingStatus: market.TradingStatusTrading,
			Frequency:     market.Freq1d,
			VisibleAt:     time.Date(2024, 1, 2, 15, 0, 0, 0, time.FixedZone("CST", 8*3600)).AddDate(0, 0, i),
			PriceUnit:     market.PriceUnitCNYPerShare,
			VolumeUnit:    market.VolumeUnitShare,
		})
		require.NoError(t, err)
		out = append(out, bar)
	}
	return out
}

// stubGenerator 是可编排的 SignalGenerator 替身（信号与错误都由测试给定）。
type stubGenerator struct {
	signals []Signal
	err     error
}

func (s *stubGenerator) Name() string                           { return "stub" }
func (s *stubGenerator) Description() string                    { return "kernel stub" }
func (s *stubGenerator) Parameters() []Parameter                { return nil }
func (s *stubGenerator) Configure(map[string]interface{}) error { return nil }
func (s *stubGenerator) Weight(Signal, float64) float64         { return 0 }
func (s *stubGenerator) Cleanup()                               {}
func (s *stubGenerator) GenerateSignals(_ context.Context, _ map[string][]coredomain.OHLCV, _ *coredomain.Portfolio) ([]Signal, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.signals, nil
}

// probeGenerator 是 SignalGenerator 的最小替身：恒给一条 buy(0.5) 信号。
type probeGenerator struct{}

func (p *probeGenerator) Name() string                           { return "probe" }
func (p *probeGenerator) Description() string                    { return "kernel probe" }
func (p *probeGenerator) Parameters() []Parameter                { return nil }
func (p *probeGenerator) Configure(map[string]interface{}) error { return nil }
func (p *probeGenerator) Weight(Signal, float64) float64         { return 0.5 }
func (p *probeGenerator) Cleanup()                               {}
func (p *probeGenerator) GenerateSignals(_ context.Context, bars map[string][]coredomain.OHLCV, _ *coredomain.Portfolio) ([]Signal, error) {
	for sym := range bars {
		return []Signal{{Symbol: sym, Action: "buy", Strength: 0.5}}, nil
	}
	return nil, nil
}

// testManifest 是一份自洽的策略声明。
func testManifest() run.StrategyManifest {
	return run.StrategyManifest{
		StrategyID: "momentum-v2",
		Version:    "1.0.0",
		Frequency:  market.Freq1d,
		Universe:   []string{"600000.SH", "000001.SZ"},
		RequiredFeatures: []run.FeatureRequirement{
			{Name: "momentum_20d", DType: domain.DTypeFloat64, Unit: "ratio", Required: true},
			{Name: "close", DType: domain.DTypeFloat64, Unit: "CNY/share", Required: true},
		},
		Params: []run.ParamSchema{
			{Name: "lookback", Type: run.ParamTypeNumber, Min: floatPtr(5), Max: floatPtr(250), Required: true},
			{Name: "top_n", Type: run.ParamTypeNumber, Min: floatPtr(1), Max: floatPtr(50), Required: true},
		},
		DataDependencies: []run.DataDependency{
			{Dataset: "ohlcv_daily_qfq", Frequency: market.Freq1d},
		},
	}
}

func floatPtr(v float64) *float64 { return &v }

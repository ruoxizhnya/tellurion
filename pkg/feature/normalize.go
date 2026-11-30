package feature

// V-20.P2 / I-V20.P2：特征层归一化 —— **唯一实现**。
//
// ─── 为什么必须收敛到特征层 ──────────────────────────────────────────
//
// 设计 §1 V-20 的判据是「引擎只认真实量」：价格、成交量、原始因子值可以进
// 引擎，标准化（z-score / rank / 时序标准化 / 对数收益）必须在**进入引擎之前**
// 由特征层做完，并带上方法版本与拟合窗。引擎里再算一遍就是第二实现 ——
// 两条出数路径各按自己的口径算，回测结果既不可复现也不可对拍（ADR-044 D3）。
//
// 迁移前 core 里存在三份 z-score：`pkg/backtest/factor_derive.go` 的
// `zScoreCrossSection`、`pkg/expression/operators.go` 的 `csZScore`、
// `pkg/backtest` 的因子缓存读取链（`engine.go` / `run_context.go`）。前两份是
// 计算，已迁到本文件；第三份是只读缓存，迁移后只承载本文件的产物（见
// `reports/v2/E-V20-2/migration.md`）。
//
// ─── 数值口径（迁移前后逐位一致，不得「顺手优化」）──────────────────
//
//   - 标准差一律是**总体**标准差（除以 n，不是 n-1）；
//   - NaN 表示「缺失」，统计时跳过、输出保持 NaN；
//   - 标准差为 0（全等截面）时整列无值 —— 不产出 0，0 是「与均值持平」的伪信号；
//   - 截面样本数 < 2 时不产出（单点截面没有「相对强弱」可言）。

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// NormKind 是归一化方法的稳定标识。它进 provenance 与 run_spec_hash 周边，
// 因此**不得改名**；语义要变只能升 `NormVersionV1` 那一维。
type NormKind string

const (
	// NormCrossSectionZScore 是横截面 z-score（总体标准差，缺失跳过）。
	NormCrossSectionZScore NormKind = "cs_zscore"
	// NormCrossSectionRank 是横截面分位（0..1，并列取平均位次）。
	NormCrossSectionRank NormKind = "cs_rank"
	// NormTimeSeriesStandardize 是单序列时序标准化（总体标准差，拟合窗左闭右闭）。
	NormTimeSeriesStandardize NormKind = "ts_standardize"
	// NormLogReturns 是简单对数收益（ln(p_t / p_{t-1})）。
	NormLogReturns NormKind = "log_returns"
)

// NormVersionV1 是当前唯一的方法版本。
//
// 纪律：改数值语义 = 升版本（v2），不得原地改 v1 —— 历史 run 的
// provenance 里写着 `cs_zscore/v1`，原地改会让「同版本不同数」，
// 那时任何复现都失效。
const NormVersionV1 = "v1"

var (
	// ErrUnknownNormKind 表示归一化方法标识没有登记（自造方法名一律拒绝）。
	ErrUnknownNormKind = errors.New("feature: 未知的归一化方法")
	// ErrFutureLeak 表示拟合窗里出现了晚于 asOf 的观测。
	//
	// 这里是**拒绝**而不是跳过：含未来数据算出来的均值/标准差会让整段回测
	// 悄悄前视，跳过则会把前视伪装成「数据缺失」。
	ErrFutureLeak = errors.New("feature: 归一化拟合窗含未来数据")
	// ErrBadNormWindow 表示窗口或输入长度非法。
	ErrBadNormWindow = errors.New("feature: 归一化窗口/输入长度非法")
)

// Spec 是一次归一化的口径描述：方法 + 版本 + 拟合窗 + 拟合窗右端。
//
// AsOf 为零值表示「不设上界」（离线批量研究场景）；在线/回测场景应显式给出，
// 否则「拟合窗是否含未来」无从判定。
type Spec struct {
	Kind    NormKind
	Version string
	// Window 是拟合窗长度（观测数）；<=0 表示用全部可用历史。
	Window int
	// AsOf 是拟合窗右端（含）。晚于它的观测一律 ErrFutureLeak。
	AsOf time.Time
}

// WithDefaults 补上当前版本号（只补空串，不覆盖显式版本 —— 显式写错版本要报错）。
func (s Spec) WithDefaults() Spec {
	if s.Version == "" {
		s.Version = NormVersionV1
	}
	return s
}

// Validate 校验口径是否可复现：方法必须登记、版本必须非空、窗口不得为负。
func (s Spec) Validate() error {
	switch s.Kind {
	case NormCrossSectionZScore, NormCrossSectionRank, NormTimeSeriesStandardize, NormLogReturns:
	default:
		return fmt.Errorf("%w: %q", ErrUnknownNormKind, string(s.Kind))
	}
	if s.Version == "" {
		return fmt.Errorf("%w: 方法 %s 缺版本号（缺版本 = 不可复现）", ErrUnknownNormKind, s.Kind)
	}
	if s.Window < 0 {
		return fmt.Errorf("%w: 窗口 %d < 0", ErrBadNormWindow, s.Window)
	}
	return nil
}

// Fingerprint 是进 provenance 的稳定字符串，形如
// `cs_zscore/v1/w=60/asof=2026-09-01T00:00:00Z`（AsOf 为零值时省略该段）。
//
// 只依赖已校验的字段，顺序固定 —— 同一口径任何时候都得到同一串。
func (s Spec) Fingerprint() string {
	out := fmt.Sprintf("%s/%s/w=%d", s.Kind, s.Version, s.Window)
	if !s.AsOf.IsZero() {
		out += "/asof=" + s.AsOf.UTC().Format(time.RFC3339)
	}
	return out
}

// CrossSectionZScore 对一天的截面做 z-score（总体标准差，NaN 跳过）。
//
// 返回第二个值表示「这一截面是否产出」：
//   - 有效样本 < 2 ⇒ false（单点截面没有相对强弱）；
//   - 标准差 == 0（全等截面）⇒ false（0 会变成伪信号）；
//   - 否则 true，且只包含有值的标的（缺失标的**不出现**在结果里，
//     不会被写成 0）。
//
// 本函数是 `pkg/backtest/factor_derive.go` 原 `zScoreCrossSection` 的迁移
// 目标：浮点运算结构（先 mean 再 sumSq 再 sqrt，最后逐点相减）逐行不变。
//
// 唯一的口径订正（ADR-044 D3「浮点累加序固定」）：累加按**标的升序**进行。
// 迁移前的实现直接遍历 map，Go 的 map 遍历顺序随机 ⇒ 同一截面不同次 run
// 的求和顺序可能不同，末位会漂 1 ULP。数值语义不变（同样的 mean/std 定义），
// 变的是「可复现」。
func CrossSectionZScore(values map[string]float64) (map[string]float64, bool) {
	symbols := make([]string, 0, len(values))
	for s, v := range values {
		if math.IsNaN(v) {
			continue
		}
		symbols = append(symbols, s)
	}
	n := len(symbols)
	if n < 2 {
		return nil, false
	}
	sort.Strings(symbols)

	sum := 0.0
	for _, s := range symbols {
		sum += values[s]
	}
	mean := sum / float64(n)

	sumSq := 0.0
	for _, s := range symbols {
		d := values[s] - mean
		sumSq += d * d
	}
	std := math.Sqrt(sumSq / float64(n))
	if std == 0 {
		return nil, false
	}

	out := make(map[string]float64, n)
	for _, s := range symbols {
		out[s] = (values[s] - mean) / std
	}
	return out, true
}

// CrossSectionZScoreSlice 是切片版横截面 z-score，与表达式 DSL 的 `cs_zscore`
// 算子逐位同口径（原 `pkg/expression/operators.go` 的 `csZScore`）。
//
// 与 map 版的差别只在「缺失的表达方式」：切片必须保持长度与下标对齐，
// 缺失位写 NaN；map 版则直接不出现该键。两者对 std == 0 的判定一致。
func CrossSectionZScoreSlice(values []float64) []float64 {
	n := len(values)
	if n == 0 {
		return []float64{}
	}

	sum := 0.0
	count := 0
	for _, v := range values {
		if !math.IsNaN(v) {
			sum += v
			count++
		}
	}
	if count == 0 {
		return nanSlice(n)
	}
	mean := sum / float64(count)

	sumSq := 0.0
	for _, v := range values {
		if !math.IsNaN(v) {
			diff := v - mean
			sumSq += diff * diff
		}
	}
	std := math.Sqrt(sumSq / float64(count))

	result := make([]float64, n)
	for i, v := range values {
		if math.IsNaN(v) || std == 0 {
			result[i] = math.NaN()
		} else {
			result[i] = (v - mean) / std
		}
	}
	return result
}

// CrossSectionRank 返回截面分位（0..1），并列取**平均位次**。
//
// 与 z-score 的分工：z-score 保留「距离均值几个标准差」，rank 只保留次序，
// 对厚尾/异常值稳健。两者都要求有效样本 >= 2，否则返回 false。
//
// 并列取平均位次而不是按输入顺序编号：后者会让「同一截面换个 map 遍历顺序」
// 得到不同结果 —— 那就是非确定性（ADR-044 D3）。
func CrossSectionRank(values map[string]float64) (map[string]float64, bool) {
	symbols := make([]string, 0, len(values))
	for s, v := range values {
		if math.IsNaN(v) {
			continue
		}
		symbols = append(symbols, s)
	}
	n := len(symbols)
	if n < 2 {
		return nil, false
	}

	// 先按值、再按标的排序：并列块的边界与遍历顺序无关。
	sort.Slice(symbols, func(i, j int) bool {
		vi, vj := values[symbols[i]], values[symbols[j]]
		if vi != vj {
			return vi < vj
		}
		return symbols[i] < symbols[j]
	})

	out := make(map[string]float64, n)
	for i := 0; i < n; {
		j := i
		for j+1 < n && values[symbols[j+1]] == values[symbols[i]] {
			j++
		}
		// 并列块 [i, j] 的平均位次。
		rank := (float64(i) + float64(j)) / 2
		pct := rank / float64(n-1)
		for k := i; k <= j; k++ {
			out[symbols[k]] = pct
		}
		i = j + 1
	}
	return out, true
}

// TimeSeriesStandardize 对单序列做时序标准化（总体标准差）。
//
// dates 与 values 必须等长；dates 用于**拒绝未来数据**：只要窗口里有观测晚于
// spec.AsOf，返回 ErrFutureLeak（不是跳过，见 ErrFutureLeak 的说明）。
// dates 元素为零值时视为「无时间戳」，不参与前视判定。
//
// 输出与输入等长：缺失（NaN）位置保持 NaN；样本 < 2 或 std == 0 时整列 NaN。
func TimeSeriesStandardize(values []float64, dates []time.Time, spec Spec) ([]float64, error) {
	spec = spec.WithDefaults()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if len(values) != len(dates) {
		return nil, fmt.Errorf("%w: values=%d dates=%d", ErrBadNormWindow, len(values), len(dates))
	}

	out := nanSlice(len(values))
	if len(values) == 0 {
		return out, nil
	}

	start := 0
	if spec.Window > 0 && spec.Window < len(values) {
		start = len(values) - spec.Window
	}

	// 先判前视：窗口内任何观测晚于 asOf 即拒绝整次调用。
	if !spec.AsOf.IsZero() {
		for i := start; i < len(values); i++ {
			if !dates[i].IsZero() && dates[i].After(spec.AsOf) {
				return nil, fmt.Errorf("%w: %s 晚于 asOf %s",
					ErrFutureLeak, dates[i].UTC().Format(time.RFC3339), spec.AsOf.UTC().Format(time.RFC3339))
			}
		}
	}

	sum := 0.0
	count := 0
	for i := start; i < len(values); i++ {
		if math.IsNaN(values[i]) {
			continue
		}
		sum += values[i]
		count++
	}
	if count < 2 {
		return out, nil
	}
	mean := sum / float64(count)

	sumSq := 0.0
	for i := start; i < len(values); i++ {
		if math.IsNaN(values[i]) {
			continue
		}
		d := values[i] - mean
		sumSq += d * d
	}
	std := math.Sqrt(sumSq / float64(count))
	if std == 0 {
		return out, nil
	}

	for i := start; i < len(values); i++ {
		if math.IsNaN(values[i]) {
			continue
		}
		out[i] = (values[i] - mean) / std
	}
	return out, nil
}

// LogReturns 返回简单对数收益 ln(p_t / p_{t-1})。
//
// 首位没有前值 ⇒ NaN；任一价格非正（缺失/脏数据）⇒ 该位 NaN。
// 「非正价格算收益」是典型的静默造数，这里显式标缺失。
func LogReturns(prices []float64) []float64 {
	out := nanSlice(len(prices))
	for i := 1; i < len(prices); i++ {
		prev, cur := prices[i-1], prices[i]
		if math.IsNaN(prev) || math.IsNaN(cur) || prev <= 0 || cur <= 0 {
			continue
		}
		out[i] = math.Log(cur / prev)
	}
	return out
}

// nanSlice 造一个全 NaN 的切片（长度 v-2 的常见写法收敛到一处）。
func nanSlice(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

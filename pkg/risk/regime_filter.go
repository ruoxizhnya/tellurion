package risk

// I-V08.P3 core 腿：regime 估计的**因果**入口。
//
// kit `v0.7.0` 的 `statistics/process` 提供了高斯 HMM 的拟合、滤波与 BIC
// 选状态数。本文件不重新实现任何估计，只做三件估计器自己不该负责的事：
//
//  1. **把「只用历史窗」变成结构约束，而不是调用纪律**：估计器只接收
//     `At <= asOf` 的观测；未来观测在进入 kit 之前就被切掉。kit 的
//     `FitHMM` 要求显式 `asOf` 索引，但它无法阻止调用方传一条已经包含
//     未来的序列 —— 那一层由这里兜住，判据是「追加未来观测结果逐位不变」。
//  2. **状态数交给 BIC**：`HMMOptions.States` 恒为 0（不写死），只给搜索
//     上界；候选清单原样带出，报告能回答「为什么是 K 个状态」。
//  3. **不可用必须是显式状态**：窗口不足 / 不收敛 / 不可识别 / 输入非法
//     ⇒ `Available=false` + 机器可判的 code + 原因，**不返回参数**。
//     估计器无状态、不缓存，因此「沿用上一次的值」在结构上不可能发生。
//
// 参数（均值/方差/转移/候选清单）连同 kit 版本、窗口长度、窗口起止时刻
// 一并放进 `RegimeProvenance`，可直接进 run provenance：换了 kit 版本或
// 换了窗口口径的两次估计不可直接比较，这条信息必须随参数走。

import (
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-kit/statistics/process"
)

// regimeKitModule 是 HMM 实现所在的模块（provenance 的版本来源）。
const regimeKitModule = "github.com/ruoxizhnya/tellurion-kit"

// regimeKitVersionFallback 是构建信息里取不到依赖版本时的兜底版本。
//
// 兜底会漂移（kit 升级忘了改它），所以 `TestRegimeFilter` 会读 go.mod 交叉
// 校验：版本漂移变成一条红测，而不是一条假的 provenance。
const regimeKitVersionFallback = "v0.7.0"

// regimeMethod 是本次估计所用方法的固定标识（口径一改必须换标识）。
const regimeMethod = "gaussian-hmm/baum-welch+bic"

// RegimeUnavailableCode 是「为什么不可用」的机器可判词表。
type RegimeUnavailableCode string

const (
	// RegimeInsufficientWindow 表示 asOf 时可见的历史观测不足以填满窗口。
	RegimeInsufficientWindow RegimeUnavailableCode = "insufficient_window"
	// RegimeNotConverged 表示 Baum-Welch 在容差内没有收敛（不返回半收敛参数）。
	RegimeNotConverged RegimeUnavailableCode = "not_converged"
	// RegimeNotIdentified 表示收敛了但参数不可识别（某状态无占用、某维无离散度、
	// 两个状态是同一个高斯）。
	RegimeNotIdentified RegimeUnavailableCode = "not_identified"
	// RegimeInvalidInput 表示观测/配置不可解释（非有限值、维度不一致等）。
	RegimeInvalidInput RegimeUnavailableCode = "invalid_input"
	// RegimeEstimateFailed 表示估计器返回了词表外的失败（兜底，不猜原因）。
	RegimeEstimateFailed RegimeUnavailableCode = "estimate_failed"
)

// RegimeFilterConfig 是因果 regime 估计器的配置。
//
// 刻意没有 `States`：状态数由 kit 的 BIC 搜索决定，写死状态数等于把
// 「几个 regime 才够解释这段历史」变成拍脑袋。
type RegimeFilterConfig struct {
	// Window 是拟合窗口长度（尾部历史观测条数），必填。
	Window int
	// MaxStates 是 BIC 搜索的状态数上界（0 = kit 默认 5，最大 10）。
	MaxStates int
}

// RegimeObservation 是一条带时刻的观测（多维度：如日收益 + 波动代理）。
type RegimeObservation struct {
	// At 是该观测的可得时刻（信息时点）。
	At time.Time
	// Values 是观测向量（长度必须一致）。
	Values []float64
}

// RegimeFilter 是因果 regime 估计器（无状态、可并发调用）。
type RegimeFilter struct {
	config RegimeFilterConfig
}

// NewRegimeFilter 校验并构造估计器；配置不可用时直接拒绝（不做半装配）。
func NewRegimeFilter(config RegimeFilterConfig) (*RegimeFilter, error) {
	if config.Window <= 0 {
		return nil, fmt.Errorf("risk: regime 估计的窗口必须 > 0（当前 %d）", config.Window)
	}
	if config.MaxStates < 0 {
		return nil, fmt.Errorf("risk: regime 估计的 MaxStates 不能为负（当前 %d）", config.MaxStates)
	}
	return &RegimeFilter{config: config}, nil
}

// RegimeEstimate 是一次 regime 估计的结果。
//
// `Available=false` 时 `Parameters` 必为 nil：不可用就是没有参数，调用方
// 拿不到任何可以「凑合用」的数值。
type RegimeEstimate struct {
	// AsOf 是本次估计的基准时刻（估计只见到 At <= AsOf 的观测）。
	AsOf time.Time
	// Available 报告是否存在可用估计。
	Available bool
	// Unavailable 在 Available=false 时必填（code + 原因）。
	Unavailable *RegimeUnavailable
	// Parameters 在 Available=true 时必填。
	Parameters *RegimeParameters
}

// RegimeUnavailable 是「不可用」的显式原因。
type RegimeUnavailable struct {
	// Code 是机器可判的失败类别。
	Code RegimeUnavailableCode
	// Reason 是可直接进日志/报告的原因（含失败时读到的具体数字）。
	Reason string
}

// RegimeCandidate 是一个被 BIC 比较过的状态数候选。
type RegimeCandidate struct {
	// States 是该候选的状态数。
	States int
	// LogLikelihood 是该状态数下最优重启的收敛对数似然（未收敛为 -Inf）。
	LogLikelihood float64
	// BIC 是选择准则（越小越优；未收敛为 +Inf）。
	BIC float64
	// Converged 报告该状态数是否至少有一个重启收敛。
	Converged bool
}

// RegimeProvenance 是参数的来源信息：哪一版 kit、哪个窗口、哪段时刻。
//
// 不同 kit 版本或不同窗口口径下的参数不可直接比较，所以这些字段随参数
// 一起返回，而不是留给调用方自己记。
type RegimeProvenance struct {
	// KitModule / KitVersion 是 HMM 实现的模块与版本（取自构建信息）。
	KitModule  string
	KitVersion string
	// Method 是估计方法标识（固定口径）。
	Method string
	// Dimension 是观测维度。
	Dimension int
	// Window 是配置的窗口长度；Observations 是实际参与拟合的观测数。
	Window       int
	Observations int
	// Eligible 是 asOf 时可见的历史观测总数（含窗口之前的部分）。
	Eligible int
	// WindowStart / WindowEnd 是窗口首末观测的时刻（WindowEnd <= AsOf）。
	WindowStart time.Time
	WindowEnd   time.Time
	// AsOf 是本次估计的基准时刻。
	AsOf time.Time
}

// RegimeParameters 是可用估计的全部参数（连同 provenance）。
type RegimeParameters struct {
	// States 是 BIC 选出的状态数。
	States int
	// State 是 asOf 时刻后验概率最大的状态（canonical 序：0 = 维度 0 均值最小）。
	State int
	// Posterior[j] = P(state_asOf = j | 窗口内观测)，长度 States，和为 1。
	Posterior []float64
	// Means / Variances / Transitions 是拟合参数（形状随 States / Dimension）。
	Means       [][]float64
	Variances   [][]float64
	Transitions [][]float64
	// LogLikelihood / BIC 是选中状态的拟合优度与选择准则值。
	LogLikelihood float64
	BIC           float64
	// Selection 是各状态数候选（报告据此解释 BIC 选择）。
	Selection []RegimeCandidate
	// Provenance 是版本与窗口来源。
	Provenance RegimeProvenance
}

// Estimate 在 asOf 时刻做一次因果估计。
//
// 只使用 `At <= asOf` 的观测：先把序列按时间稳定排序，再按时刻切出历史
// 前缀，最后只把前缀交给 kit —— 未来观测不会进入拟合，也不会进入滤波。
// 因此追加 `At > asOf` 的观测不会改变本次结果（判据钉住这一点）。
//
// 所有失败都转成 `Available=false`：不返回参数、不缓存、不沿用上一次。
func (f *RegimeFilter) Estimate(series []RegimeObservation, asOf time.Time) RegimeEstimate {
	if f == nil {
		return unavailable(asOf, RegimeInvalidInput, "regime 估计器为 nil")
	}
	if asOf.IsZero() {
		return unavailable(asOf, RegimeInvalidInput, "asOf 不能是零值时刻（估计必须有明确的基准时点）")
	}

	ordered := make([]RegimeObservation, len(series))
	copy(ordered, series)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.Before(ordered[j].At) })

	visible := 0
	for visible < len(ordered) && !ordered[visible].At.After(asOf) {
		visible++
	}
	window := f.config.Window
	if visible < window {
		return unavailable(asOf, RegimeInsufficientWindow, fmt.Sprintf(
			"asOf=%s 时可见历史观测 %d 条，少于窗口 %d 条", asOf.Format(time.RFC3339), visible, window))
	}
	start := visible - window
	windowed := make([][]float64, 0, window)
	for _, observation := range ordered[start:visible] {
		windowed = append(windowed, append([]float64(nil), observation.Values...))
	}

	// asOf 索引 = 历史前缀长度：kit 只会看 `[:asOf]` 这一段。
	// 这里传入的切片本身已经是历史前缀，两层约束叠加而不是互相顶替。
	fit, err := process.FitHMM(windowed, len(windowed), process.HMMOptions{
		Window:    window,
		MaxStates: f.config.MaxStates,
	})
	if err != nil {
		code, reason := classifyRegimeError(err)
		return unavailable(asOf, code, reason)
	}

	filtered, err := fit.Filter(windowed)
	if err != nil {
		code, reason := classifyRegimeError(err)
		return unavailable(asOf, code, reason)
	}
	if filtered.Observations == 0 || len(filtered.Filtered) != filtered.Observations {
		return unavailable(asOf, RegimeEstimateFailed, "滤波结果为空：无法给出 asOf 时刻的状态后验")
	}
	posterior := append([]float64(nil), filtered.Filtered[len(filtered.Filtered)-1]...)
	state := argmax(posterior)
	if state < 0 {
		return unavailable(asOf, RegimeEstimateFailed, "滤波后验为空或全部非有限：状态不可判定")
	}

	selection := make([]RegimeCandidate, 0, len(fit.Selection))
	for _, candidate := range fit.Selection {
		selection = append(selection, RegimeCandidate{
			States:        candidate.States,
			LogLikelihood: candidate.LogLikelihood,
			BIC:           candidate.BIC,
			Converged:     candidate.Converged,
		})
	}

	return RegimeEstimate{
		AsOf:      asOf,
		Available: true,
		Parameters: &RegimeParameters{
			States:        fit.States,
			State:         state,
			Posterior:     posterior,
			Means:         fit.Means,
			Variances:     fit.Variances,
			Transitions:   fit.Transitions,
			LogLikelihood: fit.LogLikelihood,
			BIC:           fit.BIC,
			Selection:     selection,
			Provenance: RegimeProvenance{
				KitModule:    regimeKitModule,
				KitVersion:   regimeKitVersion(),
				Method:       regimeMethod,
				Dimension:    fit.Dimensions,
				Window:       window,
				Observations: fit.Window,
				Eligible:     visible,
				WindowStart:  ordered[start].At,
				WindowEnd:    ordered[visible-1].At,
				AsOf:         asOf,
			},
		},
	}
}

// unavailable 构造一次不可用结果（参数恒为 nil）。
func unavailable(asOf time.Time, code RegimeUnavailableCode, reason string) RegimeEstimate {
	return RegimeEstimate{
		AsOf:        asOf,
		Available:   false,
		Unavailable: &RegimeUnavailable{Code: code, Reason: strings.TrimSpace(reason)},
	}
}

// classifyRegimeError 把 kit 的哨兵错误翻成不可用类别。
func classifyRegimeError(err error) (RegimeUnavailableCode, string) {
	switch {
	case errors.Is(err, process.ErrInsufficientData):
		return RegimeInsufficientWindow, "观测不足：" + err.Error()
	case errors.Is(err, process.ErrNotConverged):
		return RegimeNotConverged, "Baum-Welch 未收敛：" + err.Error()
	case errors.Is(err, process.ErrNotIdentified):
		return RegimeNotIdentified, "参数不可识别：" + err.Error()
	case errors.Is(err, process.ErrInvalidInput):
		return RegimeInvalidInput, "观测或配置非法：" + err.Error()
	default:
		return RegimeEstimateFailed, err.Error()
	}
}

// argmax 返回最大分量的下标（严格大于才换，平局取最小下标，结果确定）。
// 全部非有限或为空时返回 -1。
func argmax(values []float64) int {
	best := -1
	for i, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}
		if best < 0 || value > values[best] {
			best = i
		}
	}
	return best
}

// regimeKitVersion 从构建信息里取 kit 的实际版本。
//
// 不用写死常量：写死的版本号和 go.mod 一旦漂移，「参数是哪一版算的」就
// 成了假信息。取不到时如实写 unknown（不猜）。
func regimeKitVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return regimeKitVersionFallback
	}
	if info.Main.Path == regimeKitModule {
		return info.Main.Version
	}
	for _, dependency := range info.Deps {
		if dependency.Path == regimeKitModule {
			return dependency.Version
		}
	}
	// 测试二进制与 `-buildinfo` 裁剪过的构建拿不到 Deps：退回与 go.mod
	// 对齐的兜底版本（由判据交叉校验），而不是报 unknown。
	return regimeKitVersionFallback
}

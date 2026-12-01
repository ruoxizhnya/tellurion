package risk

// V-33.P1 / V-33.P4 / V-34.P2 的最小可验收切片：**唯一裁剪器**（ADR-046 D3）。
//
// 为什么宿主是 core 的 `pkg/risk` 而不是 risk 仓：ADR-046 §5.3 —— core 不能 import
// `tellurion-risk/internal/rule`，且既有护栏禁止 core 在缺 RiskManager 时回连 risk
// 服务（`pkg/backtest/risk_remote_fallback_guard_test.go`）。裁剪器若落在 risk 侧，
// 「唯一入口」物理上不可达；执行必须留在 core 进程内。
//
// 三条纪律：
//   - 只依赖纯数值（不 import risk internal、不发起远程调用、不读时钟）；
//   - 裁剪是**参数包**进入执行前的唯一入口，与 `CheckOrder`（订单级裁决：数量/
//     停牌/单票权重）不是一回事，二者不得互相替代（ADR-046 §5.4）；
//   - 边界必须带版本号：改边界 = 新版本，不得原地改（`BoundsVersion` 缺省即拒绝，
//     否则「同一份参数被两次不同的边界裁过」在审计上无法区分）。
//
// fail-closed 的落点：任何「算不出来」的事实（ADT 未知、价格非正、权益非正、
// 版本缺失）都返回错误，绝不退化成「没有约束」。这正是 V-34 的不变量：未知流动性
// 不得被当成「无流动性约束」。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
)

// Bounds 是参数包的硬边界（`parameter_bounds` 规则在 core 执行侧的最小字段集）。
//
// 只放**执行必须**的四项：单票权重上限、杠杆上限、参与率上限、边界版本。
// 行业/风格暴露、止损区间等其余字段属于 V-33.P3/P6 的完整裁剪面，由那条线扩展
// 本结构，不在这里prejudge。
type Bounds struct {
	// MaxPositionWeight 是单票目标权重上限，取值 (0,1]。
	MaxPositionWeight float64
	// MaxLeverage 是杠杆上限，取值 >=1（1 = 不允许融资）。
	MaxLeverage float64
	// ParticipationCap 是单笔可占当日成交量的比例，取值 (0,1]。
	ParticipationCap float64
	// BoundsVersion 是边界版本标识（进快照 hash 与 provenance）；空 = 拒绝。
	BoundsVersion string
}

// Validate 校验边界本身可用；不可用的边界不能拿来裁剪（宁可拒绝启动）。
func (b Bounds) Validate() error {
	if b.BoundsVersion == "" {
		return fmt.Errorf("risk: 参数边界缺少 bounds_version —— 改边界必须换版本，没有版本号的边界无法审计（ADR-046 D3）")
	}
	if !positive(b.MaxPositionWeight) || b.MaxPositionWeight > 1 {
		return fmt.Errorf("risk: MaxPositionWeight 必须落在 (0,1]，得到 %v", b.MaxPositionWeight)
	}
	if !positive(b.MaxLeverage) || b.MaxLeverage < 1 {
		return fmt.Errorf("risk: MaxLeverage 必须 >=1（1 = 不允许融资），得到 %v", b.MaxLeverage)
	}
	if !positive(b.ParticipationCap) || b.ParticipationCap > 1 {
		return fmt.Errorf("risk: ParticipationCap 必须落在 (0,1]，得到 %v", b.ParticipationCap)
	}
	return nil
}

// VersionHash 返回边界**内容**的稳定摘要（sha256 hex）。
//
// 版本号是人写的标签，hash 是实际数值的指纹，两者缺一不可：
//   - 只有版本号：有人原地改数值却不换版本，审计上两次裁剪看起来「同一版」；
//   - 只有 hash：能发现数值变了，但说不出「这是哪一版」。
//
// 规范化串用 strconv 的最短往返格式（'g', -1），保证同一份数值在任何平台上
// 得到同一个 hash；改数值语义必须换版本号（`Validate` 只挡空版本，
// 「改了就换版本」是人必须遵守的纪律，hash 是发现违约的手段）。
func (b Bounds) VersionHash() string {
	canonical := "version=" + b.BoundsVersion +
		"|max_weight=" + strconv.FormatFloat(b.MaxPositionWeight, 'g', -1, 64) +
		"|max_leverage=" + strconv.FormatFloat(b.MaxLeverage, 'g', -1, 64) +
		"|participation=" + strconv.FormatFloat(b.ParticipationCap, 'g', -1, 64)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// ClipRequest 是一次「参数包进入执行前」的裁剪请求。
//
// `TargetWeight` 是策略给出的目标权重（研究/模型侧），`ADT` 是当日可交易量的口径
// （V-34.P1 的 20 日中位成交量，由调用方按单一口径算出后传入 —— 本函数不自己
// 算 ADT，否则就成了第二套流动性口径）。
type ClipRequest struct {
	Symbol       string
	TargetWeight float64
	Leverage     float64
	Price        float64
	Equity       float64
	ADT          float64
}

// ClipResult 是裁剪后的可执行参数；`Clipped` 为真时 `Reasons` 点名被裁的维度。
type ClipResult struct {
	Symbol   string
	Weight   float64
	Quantity float64
	Clipped  bool
	Reasons  []string
	// BoundsVersion / BoundsHash 是**产生本次结果**的边界身份（I-V33.P4）。
	//
	// 审计问题永远是「这笔成交量是被哪一版、哪一组数值裁出来的」：只留版本号时，
	// 原地改数值的边界无法被发现；只留 hash 时，说不清是哪一版。两者随结果一起
	// 走，provenance 才有东西可记（`pkg/backtest.ClipProvenance`）。
	BoundsVersion string
	BoundsHash    string
}

// ClipFailure 是裁剪失败的结构化原因：`Gate` 指出是哪道闸门拒的。
//
// 为什么需要它：防火墙要如实回报「哪道闸门拒了」。靠匹配错误字符串来分类会把
// 判据绑死在措辞上（改一句文案就换一道闸门），所以分类在这里一次定死。
type ClipFailure struct {
	Gate Gate
	Err  error
}

// Error 实现 error。
func (e *ClipFailure) Error() string { return e.Err.Error() }

// Unwrap 让 errors.Is/As 能穿透到原始错误。
func (e *ClipFailure) Unwrap() error { return e.Err }

// failClip 构造一条带闸门归属的裁剪失败。
func failClip(gate Gate, format string, args ...any) error {
	return &ClipFailure{Gate: gate, Err: fmt.Errorf(format, args...)}
}

// Clip 是裁剪器的**唯一实现**（ADR-046 D3）。
//
// 裁剪顺序固定：版本/边界可用性 → 权重上限 → 杠杆硬边界 → 流动性上限 → 可行性。
// 顺序有意义：先拒绝「不可用的边界」，再裁；否则一个零参与率会被裁成「成交 0 股」，
// 看起来像正常裁剪，实际是配置坏了。
func Clip(req ClipRequest, bounds Bounds) (ClipResult, error) {
	if err := bounds.Validate(); err != nil {
		return ClipResult{}, failClip(GateBounds, "%s", err)
	}
	if req.Symbol == "" {
		return ClipResult{}, failClip(GateBounds, "risk: 裁剪请求缺少标的")
	}
	if !finite(req.TargetWeight) || req.TargetWeight < 0 {
		return ClipResult{}, failClip(GateBounds, "risk: %s 的目标权重 %v 非法（必须有限且 >=0）", req.Symbol, req.TargetWeight)
	}
	if !positive(req.Price) || !finite(req.Price) {
		return ClipResult{}, failClip(GateBounds, "risk: %s 的价格 %v 非法 —— 没有价格就无法把权重折成股数", req.Symbol, req.Price)
	}
	if !positive(req.Equity) || !finite(req.Equity) {
		return ClipResult{}, failClip(GateBounds, "risk: 权益 %v 非正 —— 无法把权重折成股数（不能当作「权重为 0」放行）", req.Equity)
	}

	res := ClipResult{
		Symbol:        req.Symbol,
		Weight:        req.TargetWeight,
		BoundsVersion: bounds.BoundsVersion,
		BoundsHash:    bounds.VersionHash(),
	}

	// ① 单票权重上限：超出即裁到上限（这是「裁剪」，不是拒绝：目标过大是可裁的）。
	if res.Weight > bounds.MaxPositionWeight {
		res.Weight = bounds.MaxPositionWeight
		res.Clipped = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("position_weight→%v", bounds.MaxPositionWeight))
	}

	// ② 杠杆：超出即**拒绝**而不是裁到上限。杠杆是策略语义的一部分，静默降杠杆
	// 会让「杠杆策略」以非杠杆形态跑完并出数，结果无法与请求对应（ADR-046 D3 的
	// 「裁剪无解 ⇒ 返回不可行并拒绝下单」）。
	if req.Leverage > bounds.MaxLeverage {
		return ClipResult{}, failClip(GateBounds,
			"risk: %s 请求杠杆 %v 超过硬边界 %v —— 杠杆不可裁剪（裁剪会让杠杆策略以非杠杆形态出数），拒绝执行",
			req.Symbol, req.Leverage, bounds.MaxLeverage)
	}

	// ③ 流动性：ADT 未知 ⇒ 拒绝。未知流动性不是「无约束」，把它当 0 或当无穷
	// 都会系统性低估成本（V-34 的不变量，与 V-22 的 Sigma==0 同源）。
	if !positive(req.ADT) || !finite(req.ADT) {
		return ClipResult{}, failClip(GateLiquidity,
			"risk: %s 的 ADT 未知（%v）—— 未知流动性不得视为无约束，拒绝执行（V-34）", req.Symbol, req.ADT)
	}
	quantity := res.Weight * req.Equity / req.Price
	capQty := math.Floor(req.ADT * bounds.ParticipationCap)
	if quantity > capQty {
		quantity = capQty
		res.Clipped = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("participation→%v", bounds.ParticipationCap))
	}

	// ④ 可行性：裁到 0 股 = 这笔参数包在当前流动性下无法执行，必须显式失败，
	// 不能返回一个「权重 0」让下游以为策略自己决定不买。
	if quantity < 1 {
		return ClipResult{}, failClip(GateLiquidity,
			"risk: %s 裁剪后不足 1 股（ADT %v × 参与率 %v = %v）—— 不可行，拒绝下单",
			req.Symbol, req.ADT, bounds.ParticipationCap, capQty)
	}

	res.Quantity = quantity
	res.Weight = quantity * req.Price / req.Equity
	if res.Weight > bounds.MaxPositionWeight {
		// 只可能因浮点取整发生；显式夹紧并记为裁剪，避免「裁剪后仍越界」。
		res.Weight = bounds.MaxPositionWeight
		res.Clipped = true
		res.Reasons = append(res.Reasons, "position_weight_rounding")
	}
	return res, nil
}

// positive 报告 v 是有限正数。
func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

// finite 报告 v 不是 Inf/NaN（0 与负数算有限）。
func finite(v float64) bool { return !math.IsInf(v, 0) && !math.IsNaN(v) }

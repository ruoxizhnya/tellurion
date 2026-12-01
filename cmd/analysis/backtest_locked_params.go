package main

// V-40.P2 / E-V40-1 —— 回测入口的**参数锁定**闸门（`POST /api/backtest` 同步与异步两条腿）。
//
// 修的是什么：设计 `v2-0-implementation-design.md` §V-40 与高层设计 V-40.P2
// 「锁定不可改：调用方只能提供允许变化的输入；试图覆盖锁定参数即失败」。
// 在此之前，core 的回测入口对「这次 run 用什么成本口径跑」没有任何前置声明：
// 同一份 `strategy_params` 换个部署（滑点 0.001 → 0.0005）就能跑出一条
// 指标更好、看上去完全正常的结果，而结果面与留痕里没有任何东西能把两次
// 运行区分成「同一口径下的两个样本」还是「两个口径」—— 那正是「看着能复现」。
//
// 本闸门把两件事分开（**不许合并成一个错误**，两者的修法不同）：
//
//  1. `params_unlocked` —— 请求里没有锁定块。**拒跑**：没有锁定参数的运行
//     不得被当作可复现结果，所以它连产物都不该有（不是「跑完再标注」）。
//  2. `locked_params_drift` —— 声明了锁定，但锁定值 ≠ 这次 run 实际要用的
//     值。这就是「锁定但改过」：拒绝，并点名键、锁定值、实际值。
//  3. `locked_params_invalid` —— 锁定块本身不合规（未知键 / 缺项 / 值不是
//     已知口径）。fail-closed：不认识的键绝不静默忽略（与 engine_params
//     同一条纪律 —— 「rejected, not ignored」）。
//
// 锁定块（wire 形状，全部必填）：
//
//	"locked_params": {
//	  "fill_timing":     "next_open",   // 成交时点口径
//	  "slippage_rate":   0.001,         // 撮合实际用的滑点
//	  "commission_rate": 0.0003         // 实际佣金
//	}
//
// 三个键都是「测量口径」（design V-40.P1 点名的滑点、费率 + 执行时点），
// 而不是策略的可调旋钮：**compare 的基准先锁死，策略参数才有比较意义**。
// 「实际值」的来源只有一处 —— 引擎侧 `EffectiveCostCaliber()`（滑点走执行
// 服务、佣金走 WithDefaults 之后的 config）与 `EffectiveFillTiming()`，
// 于是「闸门比对的」与「引擎跑的」不可能各说各话。
//
// 已知边界（不在本条落地，归属见 docs/TASKS.md）：
//   - **锁的来源可信性**不在 core：谁能签发锁定值（Skill 契约 `SkillSpec`）
//     归 `tellurion-agent`（I-V40.P1）。core 只能保证「声明值 == 实际值」，
//     保证不了「声明值是某个 Skill 定的」。
//   - WFA 切分与影子基线属另外两个入口（`/api/walkforward`、analytics 基线对照），
//     不在回测入口的锁集合里。
//   - 锁定值本身不落库（provenance 的列清单冻结在 QT-63，加列要三仓同批），
//     本条只把它写进结构化日志；持久化归 I-V40.P6（agent `pkg/aistore`）。
//   - 异步腿的执行在 worker 进程，本条只在创建期（`POST /api/backtest`）比对
//     一次；执行期复验归 I-V40.P3。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
)

const (
	// lockedParamsField 是请求体里锁定块的 wire 字段名。
	lockedParamsField = "locked_params"

	// 三个 wire code：未锁定 / 锁定但不合规 / 锁定但改过。
	codeParamsUnlocked      = "params_unlocked"
	codeLockedParamsInvalid = "locked_params_invalid"
	codeLockedParamsDrift   = "locked_params_drift"

	// lockedRateTolerance 是费率比对的容差。
	//
	// 锁定值与实际值都来自十进制字面量，正常情况下逐位相等；容差只为吸收
	// 「调用方用 0.1+0.0005 这类算式算出来的值」在末位上的浮点差异。1e-12
	// 远小于任何有经济含义的费率变动（最小档位是 1e-5 量级），既不会把
	// 「改过」判成「没改」，也不会因末位误差误拒。
	lockedRateTolerance = 1e-12
)

// lockedParamsBlock 是 `locked_params` 的 wire 形状（三个键全部必填）。
//
// 用指针区分「没给」与「给了零值」：滑点/佣金 0 是**合法**值（零成本口径），
// 缺键不是。
type lockedParamsBlock struct {
	FillTiming     *string  `json:"fill_timing"`
	SlippageRate   *float64 `json:"slippage_rate"`
	CommissionRate *float64 `json:"commission_rate"`
}

// lockedParamsError 是闸门的拒绝结论（带 HTTP 状态与具名 code，入口原样映射）。
type lockedParamsError struct {
	Status  int
	Code    string
	Message string
}

func (e *lockedParamsError) Error() string { return e.Code + ": " + e.Message }

// backtestRunCaliber 是一次 run 实际生效的测量口径（锁定值必须与它逐项相等）。
type backtestRunCaliber struct {
	FillTiming     string
	SlippageRate   float64
	CommissionRate float64
}

// newBacktestRunCaliber 组装实际口径：成交时点取**生效值**（空声明回落默认），
// 成本两项取引擎侧唯一读口（见 pkg/backtest/cost_caliber.go）。
func newBacktestRunCaliber(fillTiming contracts.FillTiming, engine *backtest.Engine) backtestRunCaliber {
	slippage, commission := engine.EffectiveCostCaliber()
	return backtestRunCaliber{
		FillTiming:     fillTiming.String(),
		SlippageRate:   slippage,
		CommissionRate: commission,
	}
}

// enforceLockedParams 是闸门本体：返回 nil 表示「声明了锁定且与实际一致」。
//
// 调用点必须在**任何执行与落库之前**（同步腿在 runner.RunBacktest 之前、
// 异步腿在提交编排之前）—— 先跑后判会留下一条「看着正常」的产物，
// 正好是本条要消灭的失败模式。
func enforceLockedParams(raw json.RawMessage, actual backtestRunCaliber) *lockedParamsError {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return &lockedParamsError{
			Status: http.StatusBadRequest,
			Code:   codeParamsUnlocked,
			Message: "backtest refused: locked_params is required — a run without locked parameters " +
				"cannot be treated as a reproducible result (declare \"fill_timing\", \"slippage_rate\", \"commission_rate\")",
		}
	}

	block, err := decodeLockedParams(trimmed)
	if err != nil {
		return err
	}

	// 「锁定但改过」：逐项比对声明值与这次 run 实际要用的值。顺序固定
	// （成交时点 → 滑点 → 佣金），保证同一份请求每次报同一个键。
	if block.FillTiming != nil && *block.FillTiming != actual.FillTiming {
		return driftError("fill_timing", *block.FillTiming, actual.FillTiming)
	}
	if block.SlippageRate != nil && math.Abs(*block.SlippageRate-actual.SlippageRate) > lockedRateTolerance {
		return driftError("slippage_rate", formatRate(*block.SlippageRate), formatRate(actual.SlippageRate))
	}
	if block.CommissionRate != nil && math.Abs(*block.CommissionRate-actual.CommissionRate) > lockedRateTolerance {
		return driftError("commission_rate", formatRate(*block.CommissionRate), formatRate(actual.CommissionRate))
	}
	return nil
}

// decodeLockedParams 解析并校验锁定块的形状（未知键 / 缺项 / 非法口径都拒）。
func decodeLockedParams(raw []byte) (lockedParamsBlock, *lockedParamsError) {
	var block lockedParamsBlock
	dec := json.NewDecoder(bytes.NewReader(raw))
	// 未知键拒绝而非忽略：把 `slippage` 拼成 `slippage_rate` 的那位调用方，
	// 否则会得到一条「锁定已生效」的假回执（与 engine_params 同一条纪律）。
	dec.DisallowUnknownFields()
	if err := dec.Decode(&block); err != nil {
		return block, invalidParamsError(fmt.Sprintf(
			"%s is not a valid lock block: %v (allowed keys: fill_timing, slippage_rate, commission_rate)",
			lockedParamsField, err))
	}
	if dec.More() {
		return block, invalidParamsError(lockedParamsField + " must be a single JSON object")
	}

	var missing []string
	if block.FillTiming == nil {
		missing = append(missing, "fill_timing")
	}
	if block.SlippageRate == nil {
		missing = append(missing, "slippage_rate")
	}
	if block.CommissionRate == nil {
		missing = append(missing, "commission_rate")
	}
	if len(missing) > 0 {
		return block, invalidParamsError(fmt.Sprintf(
			"%s is incomplete: missing [%s] — a partial lock cannot make a run reproducible",
			lockedParamsField, strings.Join(missing, ", ")))
	}

	if !contracts.FillTiming(*block.FillTiming).Valid() {
		return block, invalidParamsError(fmt.Sprintf(
			"%s.fill_timing = %q is not a known caliber (want %q or %q)",
			lockedParamsField, *block.FillTiming, contracts.FillTimingNextOpen, contracts.FillTimingSameClose))
	}
	return block, nil
}

func invalidParamsError(msg string) *lockedParamsError {
	return &lockedParamsError{Status: http.StatusBadRequest, Code: codeLockedParamsInvalid, Message: msg}
}

func driftError(key, locked, actual string) *lockedParamsError {
	return &lockedParamsError{
		Status: http.StatusBadRequest,
		Code:   codeLockedParamsDrift,
		Message: fmt.Sprintf(
			"backtest refused: %s.%s = %s does not match this run's actual parameter %s — "+
				"a locked parameter cannot be overridden", lockedParamsField, key, locked, actual),
	}
}

// formatRate 是费率的可读呈现（十进制最短表示，不截断有效位）。
func formatRate(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

package risk

// I-V08.P4（E-V08-3 的 core 腿）：**状态 → 策略参数包**的路由。
//
// analytics 腿（regime_study：脚本算增益 + 字节级报告）是真的；core 这条腿此前
// 在 `pkg/risk` 里连代码都没有 —— 没有路由，就谈不上「路由失败怎么办」。本文件
// 只做**纯映射**，三个问题各有明确答案：
//
//  1. **状态从哪来**：由调用方传入 `*cdom.MarketRegime`（生产里来自
//     `DetectRegime`/在线滤波，即 I-V08.P3）。本文件**不做推断**，也不读墙钟/行情 ——
//     推断与路由混在一起时，「路由错了」和「状态算错了」就分不开。
//  2. **映射表从哪来**：由调用方在装配期构造（`NewRegimeRoutingTable`），来源应当是
//     参数治理面（与 `PolicyFromSnapshot` 同源）。这里不发明配置格式，只做严格校验：
//     每个状态至多一套包、版本必填、包声明的适用状态必须与键一致。
//  3. **状态不可判时**：**拒绝**，不返回任何包。
//     设计表 I-V08.P4 那格写的是「路由失败默认防守包」——本实现**不采用**：把「不知道
//     处于什么状态」悄悄换成「用了安全的那套」，等于把不可判伪装成已裁决；一旦那套
//     「防守包」在某类行情下并不防守，亏损会被记成「按设计执行过了」。谁要恢复默认包
//     语义，必须先改本注释、`ErrRegimeUnknown` 的措辞与 `TestRegimeRouting` 的断言，
//     不许只改代码。
//
// 三条 null 语义（与 AD-9 的 Sentiment 同源纪律）：**空 ≠ 中性**。`Trend`/`Volatility`
// 为空不是「默认 sideways/medium」，而是「没算出来」——必须拒。

import (
	"errors"
	"fmt"
	"sort"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

var (
	// ErrRegimeUnknown 表示状态不可判（缺值/词表外）：路由拒答，不回落默认包。
	ErrRegimeUnknown = errors.New("risk: 市场状态不可判 —— 不得回落到默认参数包（不知道 ≠ 用了安全的那套）")
	// ErrRegimeNotMapped 表示状态可判但路由表没有对应项：静默跳过会让「没配」看起来像「配了」。
	ErrRegimeNotMapped = errors.New("risk: 该市场状态没有对应的参数包 —— 映射缺项必须显式失败，不得静默")
	// ErrParameterPackMismatch 表示参数包声明的适用状态与查询状态不一致：版本/状态错配仍放行 = 拿错包出数。
	ErrParameterPackMismatch = errors.New("risk: 参数包与市场状态不匹配 —— 拒绝使用（版本与状态必须同源）")
)

// 状态词表（与 `cdom.MarketRegime` 的注释一致；词表外一律视为不可判）。
var (
	regimeTrends       = []string{"bull", "bear", "sideways"}
	regimeVolatilities = []string{"low", "medium", "high"}
)

// RegimeKey 是路由键：趋势 × 波动。情绪分（Sentiment）**不参与**路由 —— 它是可缺失的
// 连续量（AD-9），拿它做键会让「没算情绪」与「情绪中性」路由到不同的包。
type RegimeKey struct {
	Trend      string
	Volatility string
}

// String 是稳定渲染（审计/日志/错误信息用）。
func (k RegimeKey) String() string { return k.Trend + "|" + k.Volatility }

// Validate 校验键落在词表内；空值即不可判（不是默认值）。
func (k RegimeKey) Validate() error {
	if !contains(regimeTrends, k.Trend) {
		return fmt.Errorf("%w（trend=%q，只接受 bull / bear / sideways）", ErrRegimeUnknown, k.Trend)
	}
	if !contains(regimeVolatilities, k.Volatility) {
		return fmt.Errorf("%w（volatility=%q，只接受 low / medium / high）", ErrRegimeUnknown, k.Volatility)
	}
	return nil
}

// ParameterPack 是一套策略参数包。
//
// `Version` 必填：没有版本号的包无法审计「这笔单是哪套参数算出来的」；`Regime` 是
// 这套包**声明的**适用状态，必须与它在路由表里的键一致（否则就是拿错包）。
type ParameterPack struct {
	Version string
	Regime  RegimeKey
	Params  map[string]float64
}

// Validate 校验包自身可用。
func (p ParameterPack) Validate() error {
	if p.Version == "" {
		return fmt.Errorf("risk: 参数包缺少 version —— 没有版本号的包无法审计")
	}
	if err := p.Regime.Validate(); err != nil {
		return fmt.Errorf("risk: 参数包声明的适用状态非法：%w", err)
	}
	if len(p.Params) == 0 {
		return fmt.Errorf("risk: 参数包 %s 的 Params 为空 —— 空包不是「用默认值」", p.Version)
	}
	for name, value := range p.Params {
		if name == "" {
			return fmt.Errorf("risk: 参数包 %s 含空键", p.Version)
		}
		if !finite(value) {
			return fmt.Errorf("risk: 参数包 %s 的参数 %s 非法（%v）", p.Version, name, value)
		}
	}
	return nil
}

// clampCopy 返回参数的副本：路由结果是**只读快照**，调用方改它不得改到路由表。
func (p ParameterPack) clampCopy() ParameterPack {
	params := make(map[string]float64, len(p.Params))
	for k, v := range p.Params {
		params[k] = v
	}
	p.Params = params
	return p
}

// RegimeRoutingTable 是「状态 → 参数包」的唯一映射面。
//
// 装配期（`NewRegimeRoutingTable`）就把歧义挡掉：重复键、空版本、包声明的状态与键
// 不一致、词表外状态 —— 任一出现即构造失败。运行期只做查表，不做任何推断或回退。
type RegimeRoutingTable struct {
	packs map[RegimeKey]ParameterPack
}

// NewRegimeRoutingTable 校验并构造路由表。
func NewRegimeRoutingTable(packs []ParameterPack) (*RegimeRoutingTable, error) {
	if len(packs) == 0 {
		return nil, fmt.Errorf("risk: 参数包路由表为空 —— 空表不是「都能路由」")
	}
	table := &RegimeRoutingTable{packs: make(map[RegimeKey]ParameterPack, len(packs))}
	for _, pack := range packs {
		if err := pack.Validate(); err != nil {
			return nil, err
		}
		if _, dup := table.packs[pack.Regime]; dup {
			return nil, fmt.Errorf("risk: 状态 %s 配了多个参数包 —— 歧义不猜", pack.Regime)
		}
		table.packs[pack.Regime] = pack.clampCopy()
	}
	return table, nil
}

// Keys 返回已配置的状态键（升序，审计/启动日志用）。
func (t *RegimeRoutingTable) Keys() []RegimeKey {
	if t == nil {
		return nil
	}
	keys := make([]RegimeKey, 0, len(t.packs))
	for key := range t.packs {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	return keys
}

// Route 是**唯一入口**：给定市场状态，返回该状态的参数包。
//
// 失败口径（全部 fail-closed，三条都由 `TestRegimeRouting` 钉住）：
//   - `regime == nil` 或键不在词表内 ⇒ `ErrRegimeUnknown`（不回落默认包）；
//   - 表里没有该键 ⇒ `ErrRegimeNotMapped`（不静默）；
//   - 包声明的状态/版本与查询不一致 ⇒ `ErrParameterPackMismatch`。
func (t *RegimeRoutingTable) Route(regime *cdom.MarketRegime) (ParameterPack, error) {
	if t == nil {
		return ParameterPack{}, fmt.Errorf("risk: 参数包路由表未装配 —— 缺路由不等于无约束")
	}
	if regime == nil {
		return ParameterPack{}, fmt.Errorf("%w（regime 为 nil）", ErrRegimeUnknown)
	}
	key := RegimeKey{Trend: regime.Trend, Volatility: regime.Volatility}
	if err := key.Validate(); err != nil {
		return ParameterPack{}, err
	}
	pack, ok := t.packs[key]
	if !ok {
		return ParameterPack{}, fmt.Errorf("%w（状态 %s；已配置：%s）",
			ErrRegimeNotMapped, key, joinKeys(t.Keys()))
	}
	if pack.Regime != key {
		return ParameterPack{}, fmt.Errorf("%w（键 %s，包声明 %s）", ErrParameterPackMismatch, key, pack.Regime)
	}
	if pack.Version == "" {
		return ParameterPack{}, fmt.Errorf("%w（状态 %s 的包没有版本）", ErrParameterPackMismatch, key)
	}
	return pack.clampCopy(), nil
}

// joinKeys 渲染键列表（错误信息里点名「配了哪些」，便于定位缺项）。
func joinKeys(keys []RegimeKey) string {
	if len(keys) == 0 {
		return "（空）"
	}
	out := ""
	for i, key := range keys {
		if i > 0 {
			out += ", "
		}
		out += key.String()
	}
	return out
}

// contains 报告 values 是否包含 v。
func contains(values []string, v string) bool {
	for _, candidate := range values {
		if candidate == v {
			return true
		}
	}
	return false
}

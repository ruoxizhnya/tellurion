package risk

// I-V08.P4（E-V08-3 core 腿）· ADR-046 §12.1 的**来源面**。
//
// `regime_routing.go` 只回答「用哪套包」，本文件回答「这套包是哪来的、是判出来的还是
// 兜的」。两者必须同时出现在响应与 provenance 里 —— 这是本单的硬要求，不是附带说明。
//
// 为什么参数与来源要绑成一条记录：换权重是整个项目里最容易发生、也最不容易被看见的
// 改动 —— 抄一份 float64 映射、改两个数、回测净值变好；报告里只剩下「params」，于是
// 没人说得清这套参数是「状态判出来的包」还是「某人手调的」。ADR-046 §12.1 因此把
// `pack_version` / `pack_source` / `fallback_reason` 钉成必填项，并要求判据能把
// 「只换权重不写来源」打红：
//
//   - 只有 Params、没有来源 ⇒ `ErrPackProvenanceIncomplete`；
//   - 权重改过、来源还挂旧包 ⇒ `ErrPackProvenanceMismatch`（摘要对不上）。
//
// 三项的语义：
//   - `pack_version`：这套包的版本号（审计「这笔单是哪套参数算出来的」）；
//   - `pack_source`：`routing:regime`（按状态判定）或 `fallback:on_unknown`
//     （状态不可判，按装配期显式声明的兜底包）—— 两者必须是两个不同的值；
//   - `fallback_reason`：兜底**必填**（写清为什么不可判），判定**必须为空**
//     （否则兜底会冒充判定）。
//
// 不在这里判的事（如实登记，避免「看起来都判过了」）：回测窗口 / as-of / 状态陈旧
// 属于**状态检测**的事实（见 `RegimeProvenance` 与 `regime_filter.go`），路由只收到
// 一个键，无法也不该替检测侧判断「这个状态是不是窗口内的」。检测侧判不出来时传
// `nil` 或词表外的值，路由会走不可判路径（默认拒 / 显式兜底并标注）。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

var (
	// ErrPackProvenanceIncomplete：参数包来源不完整 —— 缺版本、缺来源、兜底缺原因、
	// 或「只有参数没有来源」。**只换权重不写来源必须红**，这是本单的核心判据。
	ErrPackProvenanceIncomplete = errors.New("risk: 参数包来源不完整 —— 只换权重不写来源不得放行（ADR-046 §12.1）")
	// ErrPackProvenanceMismatch：来源与参数对不上 —— 权重被改过，或来源挂的是旧包。
	// 版本号还在、权重已换，是比「没写来源」更隐蔽的一种。
	ErrPackProvenanceMismatch = errors.New("risk: 参数包来源与参数不一致 —— 权重被改过或来源漂移")
)

// PackProvenance 是一套参数包的来源凭据（响应与 provenance 共用这一份）。
//
// `ParamsDigest` 不是第四项业务字段，而是**参数与来源同一条记录**的机械凭据：
// 它由 `Params` 按稳定序算出，改任何一个权重都会让它与来源对不上。
type PackProvenance struct {
	PackVersion    string `json:"pack_version"`
	PackSource     string `json:"pack_source"`
	FallbackReason string `json:"fallback_reason"`
	ParamsDigest   string `json:"params_digest"`
}

// Validate 校验三项齐全且互不矛盾。
func (p PackProvenance) Validate() error {
	if strings.TrimSpace(p.PackVersion) == "" {
		return fmt.Errorf("%w：缺 pack_version（没有版本号的参数无法审计）", ErrPackProvenanceIncomplete)
	}
	switch p.PackSource {
	case PackSourceRegime:
		if p.FallbackReason != "" {
			return fmt.Errorf("%w：来源是 %s（按状态判定）却写了 fallback_reason=%q —— 判定与兜底不得混用",
				ErrPackProvenanceIncomplete, PackSourceRegime, p.FallbackReason)
		}
	case PackSourceFallback:
		if strings.TrimSpace(p.FallbackReason) == "" {
			return fmt.Errorf("%w：来源是 %s 却没写 fallback_reason —— 兜底必须说明为什么不可判",
				ErrPackProvenanceIncomplete, PackSourceFallback)
		}
	default:
		return fmt.Errorf("%w：pack_source=%q 不是 %s / %s",
			ErrPackProvenanceIncomplete, p.PackSource, PackSourceRegime, PackSourceFallback)
	}
	if p.ParamsDigest == "" {
		return fmt.Errorf("%w：缺 params_digest（参数与来源必须是同一条记录）", ErrPackProvenanceIncomplete)
	}
	return nil
}

// RoutedParameters 是路由的**响应形态**：参数与来源绑成一条记录，不能只取一半。
//
// 调用方要拿参数就必须连着 `Provenance` 一起拿 —— 这正是「只换权重不写来源」在
// 类型层的挡板：把 `Params` 单独抄走再用，`Validate` 会在缺来源那一行红。
type RoutedParameters struct {
	Provenance PackProvenance     `json:"provenance"`
	Params     map[string]float64 `json:"params"`
}

// Validate 校验「来源齐全 + 参数非空 + 参数与来源同源」。
func (r RoutedParameters) Validate() error {
	if err := r.Provenance.Validate(); err != nil {
		return err // ← 「只换权重不写来源」就在这里红
	}
	if len(r.Params) == 0 {
		return fmt.Errorf("%w：参数为空 —— 空参数不是「用默认值」", ErrPackProvenanceIncomplete)
	}
	if digest := packParamsDigest(r.Params); digest != r.Provenance.ParamsDigest {
		return fmt.Errorf("%w（来源记 %s，参数算出来是 %s）",
			ErrPackProvenanceMismatch, r.Provenance.ParamsDigest, digest)
	}
	return nil
}

// Provenance 把路由结论渲染成来源凭据（含参数摘要）。
//
// 产物是否可用由 `Validate` 判：这里只负责「把这次取包的事实原样摊开」，不替调用方
// 掩盖缺失（例如手工构造的零值 RouteDecision 会得到一个空的 pack_version）。
func (d RouteDecision) Provenance() PackProvenance {
	return PackProvenance{
		PackVersion:    d.Pack.Version,
		PackSource:     d.PackSource(),
		FallbackReason: d.FallbackReason,
		ParamsDigest:   packParamsDigest(d.Pack.Params),
	}
}

// Routed 返回「参数 + 来源」的响应记录；不完整即错误（不返回半条记录）。
func (d RouteDecision) Routed() (RoutedParameters, error) {
	routed := RoutedParameters{
		Provenance: d.Provenance(),
		Params:     d.Pack.clampCopy().Params,
	}
	if err := routed.Validate(); err != nil {
		return RoutedParameters{}, err
	}
	return routed, nil
}

// packParamsDigest 按稳定序（键升序、float64 最短往返表示）计算参数摘要。
//
// 用 `-1` 精度的 `'g'` 格式：同一 float64 在任何平台都渲染成同一串，换个机器复算
// 不会因为格式化差异把「没改」误判成「改过」。
func packParamsDigest(params map[string]float64) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for name := range params {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	hasher := sha256.New()
	for _, name := range keys {
		fmt.Fprintf(hasher, "%s=%s;", name, strconv.FormatFloat(params[name], 'g', -1, 64))
	}
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

package backtest

// K3 权威切换的部署级开关（ADR-044 D1/D6，任务 CORE-V3-K3-AUTHORITY-SWITCH）。
//
// 事实基线（2026-12-09）：`MetricAuthority` 这套「权威归属 + 产物地位」此前
// **只有类型和测试，没有生产消费者** —— 谁权威只写在注释里，run_provenance
// 照写不误。本文件把它接到生产的唯一写入口（recordRunProvenance）：
//
//   - `engine.authority_phase`（或 `ENGINE_AUTHORITY_PHASE`）选择阶段，默认
//     `k3_before`（日频引擎权威，与今天的生产行为逐字节一致）；
//   - 写 run 账本前按阶段判定本次 run 的引擎产物地位：非权威引擎（K3 前的
//     事件内核 / K3 后的日频引擎）一律拒绝，禁止悄悄接管权威字段；
//   - 未知阶段 / 未知内核 fail-closed —— 不认识的引擎不配写权威账本。
//
// 注意：本文件只负责「拒绝非法权威」，不负责「切换后出数」。K3 的切换前提
// 仍是事件内核覆盖全部策略执行路径（见 docs/TASKS.md 的挂起条件）；在覆盖
// 之前把阶段设成 k3_after，正常策略 run 会在这里被明确拒绝，而不是悄悄变成
// reference —— 这正是 D6「不并行两套权威」要求的失败形态。

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

// ParseAuthorityPhase 解析权威阶段。空串按 k3_before（保持既有生产行为），
// 未知取值返回错误而不是回落到默认 —— 猜一个阶段就是猜「谁权威」。
func ParseAuthorityPhase(raw string) (AuthorityPhase, error) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "", string(PhaseBeforeK3):
		return PhaseBeforeK3, nil
	case string(PhaseAfterK3):
		return PhaseAfterK3, nil
	default:
		return "", fmt.Errorf("backtest: 未知权威阶段 %q（只接受 %q / %q）", raw, PhaseBeforeK3, PhaseAfterK3)
	}
}

// AuthorityPhaseFromConfig 读取 `engine.authority_phase`，未配置时回落到
// 环境变量 ENGINE_AUTHORITY_PHASE；两者都没有 = k3_before。
func AuthorityPhaseFromConfig(v *viper.Viper) (AuthorityPhase, error) {
	raw := ""
	if v != nil {
		raw = v.GetString("engine.authority_phase")
	}
	if strings.TrimSpace(raw) == "" {
		raw = os.Getenv("ENGINE_AUTHORITY_PHASE")
	}
	return ParseAuthorityPhase(raw)
}

// EngineStampForKernel 把 run 的 kernel 名映射到权威引擎标识。
//
// 映射口径：
//   - ""（未指定，EffectiveKernel 回落 go）/ "go" / "legacy_daily_bar" → 日频引擎；
//   - "event_kernel" → 事件内核；
//   - "nautilus" → 归入日频族（侧车本身不写 run 账本；这里只为既有双跑/合成
//     用例保持可写，K3 后它会和日频引擎一起被拒绝，不会成为第二权威）；
//   - 其它 → 错误（fail-closed：不认识的引擎不得写权威账本）。
func EngineStampForKernel(kernel string) (EngineStamp, error) {
	switch strings.ToLower(strings.TrimSpace(kernel)) {
	case "", "go", "legacy_daily_bar", "nautilus":
		return EngineLegacyDailyBar, nil
	case "event_kernel":
		return EngineEventKernel, nil
	default:
		return "", fmt.Errorf("backtest: 未知内核 %q，无法判定权威归属（拒绝写 run 账本）", kernel)
	}
}

// SetAuthorityPhase 设置引擎的权威阶段；未知阶段返回错误。
func (e *Engine) SetAuthorityPhase(p AuthorityPhase) error {
	if !p.Valid() {
		return fmt.Errorf("backtest: 未知权威阶段 %q", p)
	}
	e.mu.Lock()
	e.authorityPhase = p
	e.mu.Unlock()
	return nil
}

// AuthorityPhase 返回当前权威阶段（未设置 = k3_before）。
func (e *Engine) AuthorityPhase() AuthorityPhase {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.authorityPhase == "" {
		return PhaseBeforeK3
	}
	return e.authorityPhase
}

// WithAuthorityPhase 注入权威阶段（测试 / 新装配路径用）。
func WithAuthorityPhase(p AuthorityPhase) EngineOption {
	return func(e *Engine) {
		if err := e.SetAuthorityPhase(p); err != nil {
			// 选项无法返回错误：非法值在装配期就是 bug，直接 panic 比悄悄回落
			// 到默认阶段安全（回落等于悄悄改「谁权威」）。
			panic(err)
		}
	}
}

// validateRunAuthority 是 run 账本写入口的闸：只有当前阶段的权威引擎产物
// 才允许写 run_provenance。非权威或未知引擎一律拒绝（fail-closed）。
func (e *Engine) validateRunAuthority(kernel string) error {
	stamp, err := EngineStampForKernel(kernel)
	if err != nil {
		return err
	}
	phase := e.AuthorityPhase()
	class, err := NewMetricAuthority(stamp, false).Class(phase)
	if err != nil {
		return fmt.Errorf("backtest: run 内核 %q（引擎 %q）在权威阶段 %q 下不可写 run 账本: %w",
			kernel, stamp, phase, err)
	}
	if class != ArtifactAuthoritative {
		return fmt.Errorf("backtest: run 内核 %q（引擎 %q）的产物在阶段 %q 是 %q，不得写权威 run 账本",
			kernel, stamp, phase, class)
	}
	return nil
}

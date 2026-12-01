package batch

// V-27 泄漏控制自证块（批量侧）。
//
// 与 cmd/analysis 的 POST /api/walkforward 同一套 JSON 形状（openapi 的
// LeakageControl），差别只在锁：
//
//   - 生产入口按交易日历签发测试窗锁，报告 oos_valid=true；
//   - 批量引擎拿不到交易日历、也没有签发路径（walk_forward_reports 持久化已退役），
//     所以批量 WFA **一律不锁**：结果带 oos_valid=false + oos_status=unlocked，
//     并附一条「不得作为样本外证据」的警告。宁可说清楚，不让读者把批量 WFA 的
//     overfit/stability 分数当成样本外结论。
//
// 隔离带则是硬要求：RunWF=true 且 gap=0 时整批拒绝（见 Run 的守卫），
// 不允许再出现「gap 恒为 0 却当成 OOS」的报告。

import "fmt"

const (
	// oosStatusUnlocked 表示没有测试窗锁：报告不得声称「OOS 有效」。
	oosStatusUnlocked = "unlocked"

	// batchBandSource 标注隔离带的来源：批量配置（wf_purge_days / wf_embargo_days）。
	batchBandSource = "batch_config"
)

// LeakageControl 是批量任务 WFA 的泄漏控制自证块。
type LeakageControl struct {
	PurgeEmbargo   PurgeEmbargoStatus   `json:"purge_embargo"`
	TestWindowLock TestWindowLockStatus `json:"test_window_lock"`
	OOSValid       bool                 `json:"oos_valid"`
	OOSStatus      string               `json:"oos_status"`
	Warnings       []string             `json:"warnings,omitempty"`
}

// PurgeEmbargoStatus 记录本次批量真正生效的隔离带及其来源。
type PurgeEmbargoStatus struct {
	PurgeDays   int    `json:"purge_days"`
	EmbargoDays int    `json:"embargo_days"`
	GapDays     int    `json:"gap_days"`
	Source      string `json:"source"`
}

// TestWindowLockStatus 记录测试窗锁状态。批量侧恒为未锁定。
type TestWindowLockStatus struct {
	Locked   bool   `json:"locked"`
	Digest   string `json:"digest,omitempty"`
	Folds    int    `json:"folds,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	IssuedAt string `json:"issued_at,omitempty"`
}

// validateWalkForwardConfig 守卫 RunWF 的前置条件：隔离带必须真配置了。
func validateWalkForwardConfig(cfg BatchConfig) error {
	if cfg.WFPurgeDays < 0 || cfg.WFEmbargoDays < 0 {
		return fmt.Errorf("batch: wf_purge_days / wf_embargo_days 不能为负（purge=%d embargo=%d）",
			cfg.WFPurgeDays, cfg.WFEmbargoDays)
	}
	if cfg.WFPurgeDays+cfg.WFEmbargoDays == 0 {
		return fmt.Errorf("batch: run_walk_forward 需要隔离带（wf_purge_days + wf_embargo_days ≥ 1）—— " +
			"gap=0 的 walk-forward 报告不能作为样本外证据")
	}
	return nil
}

// newUnlockedLeakageControl 构造批量 WFA 的自证块（已配置隔离带、未锁定）。
func newUnlockedLeakageControl(cfg BatchConfig) *LeakageControl {
	return &LeakageControl{
		PurgeEmbargo: PurgeEmbargoStatus{
			PurgeDays:   cfg.WFPurgeDays,
			EmbargoDays: cfg.WFEmbargoDays,
			GapDays:     cfg.WFPurgeDays + cfg.WFEmbargoDays,
			Source:      batchBandSource,
		},
		TestWindowLock: TestWindowLockStatus{Locked: false},
		OOSValid:       false,
		OOSStatus:      oosStatusUnlocked,
		Warnings: []string{
			"批量引擎不签发测试窗锁：本任务的 walk-forward 只作稳健性参考，不得作为样本外证据",
		},
	}
}

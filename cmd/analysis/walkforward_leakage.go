package main

// V-27 生产入口的泄漏控制：隔离带强制 + 测试窗锁的服务端签发。
//
// 背景（对抗复核 H1/H3）：walk-forward 引擎支持 purge/embargo 与测试窗锁，但
// 生产入口一个都没设 —— 真实报告的折间 gap 恒为 0，「OOS」结论没有隔离带；
// 而锁如果由调用方递交，`OOSLock.Digest` 是无密钥的自算指纹（见
// pkg/backtest/walkforward/oos_lock.go），任何人都能用同一套构造把 test_days
// 改大后重铸一把自洽的锁，Verify 照样放行。
//
// 所以本文件的口径是：
//  1. 隔离带必须由请求显式给出（合计 ≥1 个交易日）。缺参数直接拒，不悄悄按 0 跑。
//  2. 测试窗锁由本进程按同一份交易日历签发并记录，**不接受客户端递交的锁**。
//     同一身份（策略 ⊕ 股票池 ⊕ 区间）之后的改参会与已记录的参数/折边界不符
//     而拒绝 —— 锁的约束力来自服务端记录，不来自 Digest。
//  3. 每份报告都带 leakage_control 自证隔离带与锁的状态；oos_valid=false 的
//     报告（例如批量侧不签发锁的 WFA）不得当作样本外证据。
//
// 边界（如实声明，不装作比实际强）：
//   - 锁记录住在进程内存，重启即清空；重启后首次运行会重新签发。
//   - 身份键不含 strategy_params 与数据版本：前者不改窗边界，后者锁本来就
//     不绑（pkg/backtest/walkforward 的 TestADV_LockCalendarScope 钉住的口径）。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/backtest/walkforward"
)

// tradingDaysSource 是 walk-forward 的交易日历来源。
//
// 与 WalkForwardEngine.SetTradingDaysSource 注入的是同一个函数（装配层保证）：
// 锁的签发与引擎的切窗必须看同一份日历，否则「签发时算出的折」和「运行时算出的
// 折」会因为日历不同而误判成改参。
type tradingDaysSource func(ctx context.Context, start, end time.Time) ([]time.Time, error)

// oos_status 取值。
//
//   - locked：本进程已为该身份签发（或复判通过）测试窗锁，且隔离带 gap ≥1，
//     报告的样本外结论才算立得住（oos_valid=true）。
//   - unlocked：没有测试窗锁（批量侧就是这一类），报告不得声称「OOS 有效」。
//
// 拒绝不落在这个枚举里：改参/缺隔离带是 400，**不产出报告**，也就没有
// oos_status 可读（见 handlers_walkforward.go 的 400 分支）。
const (
	oosStatusLocked   = "locked"
	oosStatusUnlocked = "unlocked"
)

// 隔离带参数的来源标注。生产入口只接受请求显式给出，不代填默认值。
const purgeEmbargoSourceRequest = "request"

// leakageControlField 是自证块在 WFA 响应里的键名（openapi 同名）。
const leakageControlField = "leakage_control"

// LeakageControl 是 WFA 报告的泄漏控制自证块。
//
// 它独立于 domain.WalkForwardReport：报告类型在 contracts 仓（本仓不改），
// 而「这份报告的 OOS 结论能不能立」是入口层的口径，必须随响应一起自证。
type LeakageControl struct {
	PurgeEmbargo   PurgeEmbargoAttestation   `json:"purge_embargo"`
	TestWindowLock TestWindowLockAttestation `json:"test_window_lock"`
	OOSValid       bool                      `json:"oos_valid"`
	OOSStatus      string                    `json:"oos_status"`
	Warnings       []string                  `json:"warnings,omitempty"`
}

// PurgeEmbargoAttestation 记录本次运行真正生效的隔离带及其来源。
type PurgeEmbargoAttestation struct {
	PurgeDays   int    `json:"purge_days"`
	EmbargoDays int    `json:"embargo_days"`
	GapDays     int    `json:"gap_days"`
	Source      string `json:"source"`
}

// TestWindowLockAttestation 记录测试窗锁的状态（锁是什么、几折、谁签发、何时）。
type TestWindowLockAttestation struct {
	Locked   bool   `json:"locked"`
	Digest   string `json:"digest,omitempty"`
	Folds    int    `json:"folds,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	IssuedAt string `json:"issued_at,omitempty"`
}

// walkForwardLockIssuer 是签发锁的组件名，写进自证块便于人工复核来源。
const walkForwardLockIssuer = "core.walkforward"

// oosLockRegistry 是本进程签发的测试窗锁记录。
//
// 不落库：walk_forward_reports 持久化已退役（SVC-CORE-RUN-RETIRE），这里也
// 不为一把锁重新引入存储。代价是重启后记录清空，如实写进注释与 openapi。
type oosLockRegistry struct {
	mu    sync.Mutex
	locks map[string]*issuedWalkForwardLock
}

type issuedWalkForwardLock struct {
	lock     *walkforward.OOSLock
	issuedAt time.Time
	// minted 表示这条记录是本次调用签发的（而不是复用既有记录）——运行失败
	// 时据此回滚：没产出报告的那次不该拦住修正参数后的重试。
	minted bool
}

func newOOSLockRegistry() *oosLockRegistry {
	return &oosLockRegistry{locks: make(map[string]*issuedWalkForwardLock)}
}

// enforce 返回本次运行必须遵守的锁。
//
//   - 已有记录：用**本次**参数与日历复判（参数、隔离带、逐折边界任一不符即拒绝）；
//   - 没有记录：先签发再运行 —— 窗计划在看到任何结果之前定死。
func (r *oosLockRegistry) enforce(
	identity string,
	days []time.Time,
	params domain.WalkForwardParams,
	gap walkforward.PurgeEmbargoSpec,
) (*issuedWalkForwardLock, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.locks[identity]; ok {
		if err := existing.lock.Verify(days, params, gap); err != nil {
			return nil, fmt.Errorf("测试窗已锁定（%s）：%w", identity, err)
		}
		return existing, nil
	}

	lock, err := walkforward.LockTestWindows(days, params, gap)
	if err != nil {
		return nil, err
	}
	rec := &issuedWalkForwardLock{lock: lock, issuedAt: time.Now().UTC(), minted: true}
	r.locks[identity] = rec
	return rec, nil
}

// rollback 撤销本次签发（只在 minted 且记录仍指向同一条时生效）。
func (r *oosLockRegistry) rollback(identity string, rec *issuedWalkForwardLock) {
	if rec == nil || !rec.minted {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.locks[identity]; ok && current == rec {
		delete(r.locks, identity)
	}
}

// walkForwardIdentity 是锁记录的身份键：策略 ⊕ 股票池（排序）⊕ 日期区间。
//
// 不含 strategy_params：它不改窗边界（锁约束的是测试窗，不是策略参数）；
// 不含数据版本：锁只认折边界，pkg/backtest/walkforward 已把这个边界钉成判据。
func walkForwardIdentity(strategy string, pool []string, startDate, endDate string) string {
	sorted := append([]string(nil), pool...)
	sort.Strings(sorted)
	return strings.Join([]string{strategy, strings.Join(sorted, ","), startDate, endDate}, "|")
}

// newLeakageControl 构造「已锁定」的自证块。
func newLeakageControl(band walkforward.PurgeEmbargoSpec, rec *issuedWalkForwardLock) LeakageControl {
	control := LeakageControl{
		PurgeEmbargo: PurgeEmbargoAttestation{
			PurgeDays:   band.PurgeDays,
			EmbargoDays: band.EmbargoDays,
			GapDays:     band.Gap(),
			Source:      purgeEmbargoSourceRequest,
		},
		TestWindowLock: TestWindowLockAttestation{
			Locked:   true,
			Digest:   rec.lock.Digest,
			Folds:    len(rec.lock.Folds),
			Issuer:   walkForwardLockIssuer,
			IssuedAt: rec.issuedAt.Format(time.RFC3339),
		},
		OOSValid:  true,
		OOSStatus: oosStatusLocked,
	}
	if band.Gap() == 0 {
		// 构造上不可达（Validate 已拒两项皆 0）；留着是为了「绝不产出
		// gap=0 却自称有效的报告」这条不变量不依赖上游校验。
		control.OOSValid = false
		control.OOSStatus = oosStatusUnlocked
		control.Warnings = append(control.Warnings, "隔离带为 0：本报告不得作为样本外证据")
	}
	return control
}

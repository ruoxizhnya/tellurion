package walkforward

// V-27.P3 · 锁定运行：测试窗与切窗参数一旦锁档，任何改动都拒绝。
//
// 要解决的问题不是「记住上次跑了什么」，而是「测试期开始之后不许再动口径」：
// 滚动前向测试的结论只有在**测试窗在看之前就定死**时才算样本外。此前
// run_context 只锁得住一次 run 的运行态，没有任何东西拦得住「跑完之后把
// test_days 从 60 改成 20 再跑一遍，挑一份好看的报告」。
//
// 锁定对象是三样东西的合体：
//   - 切窗参数（train/test/step/min_train），
//   - 泄漏隔离带（V-27.P2 的 purge/embargo，它同样改变测试窗边界），
//   - 折清单（每折的训练/测试起止日）。
//
// 校验口径（Verify）：用**同一份交易日历**把窗口重算一遍，再与锁定内容逐折
// 逐字段比。任何一处不同都返回点名错误，调用方据此拒绝本次运行（设计 §2.2
// V-27.P3 的失败条件「测试后改参拒绝」）。Digest 用于发现锁定对象本身被改写
// ——改了折日期却没改 Digest，同样拒绝，不靠调用方自觉。
//
// 零隔离带的裁决（2026-12-01）：**锁层拒绝 gap 全零，运行路径不禁**。
//
// 问题的形态：`PurgeEmbargoSpec` 的零值在运行路径上是「未配置（历史相邻切分）」
// （见 purge_embargo.go），而 `LockTestWindows` 收的是值类型，签名上无法区分
// 「未配置」与「显式 0」。此前它对两项皆 0 直接跳过校验，于是绕过 HTTP 入口
// （那里强制显式 gap）的调用能锁出一份 gap=0 的计划，再凭这把锁跑出「已锁定」
// 的报告 —— 一份没有隔离带的报告却带着样本外凭证。
//
// 裁决依据：零在这两层不是同一个语义。运行路径的零 = 「没配隔离带，照样可以
// 跑研究批」；锁的零 = 「把没有隔离带的计划钉成样本外证据」，而设计 V-27.P2 的
// 失败条件正是「没有隔离带的 WFA 报告不能当样本外证据」。所以：
//   - 能跑 ≠ 能锁：`LockTestWindows` 无条件 Validate，gap 合计 <1 一律拒；
//   - 旧锁/被改写锁里出现 gap=0 ⇒ `Verify` 拒绝，即使 Digest 自洽也不算数
//     （Digest 是无密钥自算指纹，改完重算照样自洽，不能拿它当凭证）；
//   - 未配置隔离带的报告照旧可以产出，但它在入口层的 `leakage_control` 里被标成
//     `oos_valid=false / oos_status=unlocked` 并附告警，不会看起来跟「隔了」一样。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

// LockedFold 是锁定下来的一折（日期用 2006-01-02，便于跨语言比对与人工复核）。
type LockedFold struct {
	Fold       int    `json:"fold"`
	TrainStart string `json:"train_start"`
	TrainEnd   string `json:"train_end"`
	TestStart  string `json:"test_start"`
	TestEnd    string `json:"test_end"`
}

// OOSLock 是锁定后的测试窗计划。
//
// 值语义：调用方拿到的是快照，改不动引擎，也改不动已经发出去的锁定。
// Params 存的是**解析后**的生效值（WindowParams）：默认值已折进来，因此
// 「锁定用 nil（默认）」与「锁定用显式 250」指纹相同 —— 它们确实是同一份口径。
type OOSLock struct {
	Params WindowParams     `json:"walk_forward_params"`
	Gap    PurgeEmbargoSpec `json:"purge_embargo"`
	Folds  []LockedFold     `json:"folds"`
	// Digest 是上面三样内容的指纹，用于发现「锁被就地改写」。
	Digest string `json:"digest"`
}

// normalizeWindowParams 已删除：默认值折进 ResolveWindowParams，且显式 0 是
// 非法参数（400），不再有「<= 0 ⇒ 填默认」这一层（contracts v0.17.0 AD-5）。
//
// LockTestWindows 用给定交易日历与参数生成并锁定测试窗计划。
//
// 失败语义：切窗本身失败（例如 purge 吃掉训练窗）上抛；切不出任何折时拒绝
// 锁定——空计划锁下来毫无约束力，只会给人「我锁过了」的错觉。
func LockTestWindows(days []time.Time, params domain.WalkForwardParams, gap PurgeEmbargoSpec) (*OOSLock, error) {
	// 2026-12-01 裁决：**锁层不接受零隔离带**（见文首「零隔离带的裁决」）。
	//
	// 运行路径里零值有正当语义（= 未配置，历史相邻切分），但那只是**能跑**；
	// 锁声称的是**能当样本外证据**，两者不是一件事。本函数收的是值类型，签名上
	// 就分不清「未配置」与「显式 0」——到了这一层两者只剩一个含义：锁一份训练
	// 末尾紧贴测试开头的计划。放行它等于把 gap=0 写进锁档与 Digest，给一份没有
	// 隔离带的计划签发「已锁定 OOS」凭证（设计 V-27.P2：没有隔离带的 WFA 报告
	// 不能当样本外证据）。
	//
	// 此前只有两条 HTTP 入口强制显式 gap 且 Validate，库层跳过校验，绕过入口的
	// 调用照样能锁出 gap=0 的计划 —— 这条纪律不能落在调用方自觉上。
	if err := gap.Validate(); err != nil {
		return nil, fmt.Errorf("walk-forward: 锁定测试窗必须带隔离带（purge/embargo 合计 ≥1 个交易日）：%w", err)
	}
	wf := &WalkForwardEngine{}
	resolved, err := ResolveWindowParams(params)
	if err != nil {
		return nil, fmt.Errorf("walk-forward: %w", err)
	}

	windows, err := wf.buildWindowsWithGap(days, resolved, gap)
	if err != nil {
		return nil, err
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("walk-forward: 没有可锁定的折（train=%d test=%d gap=%d days=%d）—— 空计划不是锁定对象",
			resolved.TrainDays, resolved.TestDays, gap.Gap(), len(days))
	}

	lock := &OOSLock{
		Params: resolved,
		Gap:    gap,
		Folds:  make([]LockedFold, 0, len(windows)),
	}
	for i, w := range windows {
		lock.Folds = append(lock.Folds, LockedFold{
			Fold:       i + 1,
			TrainStart: w.trainStart.Format("2006-01-02"),
			TrainEnd:   w.trainEnd.Format("2006-01-02"),
			TestStart:  w.testStart.Format("2006-01-02"),
			TestEnd:    w.testEnd.Format("2006-01-02"),
		})
	}
	lock.Digest = lock.computeDigest()
	return lock, nil
}

// Verify 用同一份交易日历重算窗口并与锁定内容比对；返回 nil 表示口径未变。
func (l *OOSLock) Verify(days []time.Time, params domain.WalkForwardParams, gap PurgeEmbargoSpec) error {
	if l == nil {
		return fmt.Errorf("walk-forward: 测试窗锁定对象为空")
	}
	if len(l.Folds) == 0 {
		return fmt.Errorf("walk-forward: 测试窗锁定对象没有任何折 —— 无法校验（拒绝把它当成「已锁定」）")
	}
	// 锁里的隔离带先过 Validate：0 与负数都不是「样本外证据」，且两者都必须由
	// 这条检查自己点名，不能靠后面的改参比对顺带挡住 —— 否则负隔离带会报成
	// 「测试期改参」（理由错位），把「锁本身就是非法隔离带」这条信息吞掉。
	// 这把锁不可能是在「带隔离带」的前提下签发的，只可能是旧口径签出的、或被就
	// 地改写的；它不构成样本外凭证，即使 Digest 自洽（Digest 是无密钥自算指纹，
	// 改完重算照样自洽）。
	if err := l.Gap.Validate(); err != nil {
		return fmt.Errorf("walk-forward: 测试窗锁定里的隔离带非法（purge_days=%d embargo_days=%d）—— 没有隔离带的计划不是样本外证据，该锁不得作为 OOS 凭证（V-27.P2）；请按 purge/embargo 合计 ≥1 重新锁定：%w",
			l.Gap.PurgeDays, l.Gap.EmbargoDays, err)
	}
	if want := l.computeDigest(); l.Digest == "" || l.Digest != want {
		return fmt.Errorf("walk-forward: 测试窗锁定内容在锁档后被改写（Digest 不符：记录 %q，实际 %q）—— 本次运行拒绝",
			l.Digest, want)
	}

	var diffs []string
	got, err := ResolveWindowParams(params)
	if err != nil {
		// 参数字面非法（显式 0 / 负数）时谈不上「与锁定一致」：直接拒绝并点名。
		return fmt.Errorf("walk-forward: 本次参数非法，无法与锁定口径比对：%w", err)
	}
	if got.TrainDays != l.Params.TrainDays {
		diffs = append(diffs, fmt.Sprintf("train_days %d → %d", l.Params.TrainDays, got.TrainDays))
	}
	if got.TestDays != l.Params.TestDays {
		diffs = append(diffs, fmt.Sprintf("test_days %d → %d", l.Params.TestDays, got.TestDays))
	}
	if got.StepDays != l.Params.StepDays {
		diffs = append(diffs, fmt.Sprintf("step_days %d → %d", l.Params.StepDays, got.StepDays))
	}
	if got.MinTrainDays != l.Params.MinTrainDays {
		diffs = append(diffs, fmt.Sprintf("min_train_days %d → %d", l.Params.MinTrainDays, got.MinTrainDays))
	}
	if gap.PurgeDays != l.Gap.PurgeDays {
		diffs = append(diffs, fmt.Sprintf("purge_days %d → %d", l.Gap.PurgeDays, gap.PurgeDays))
	}
	if gap.EmbargoDays != l.Gap.EmbargoDays {
		diffs = append(diffs, fmt.Sprintf("embargo_days %d → %d", l.Gap.EmbargoDays, gap.EmbargoDays))
	}

	wf := &WalkForwardEngine{}
	windows, buildErr := wf.buildWindowsWithGap(days, got, gap)
	if buildErr != nil {
		diffs = append(diffs, "重算切窗失败："+buildErr.Error())
	} else {
		diffs = append(diffs, diffFolds(l.Folds, windows)...)
	}

	if len(diffs) > 0 {
		return fmt.Errorf("walk-forward: 测试窗锁定后在测试期被改参，本次运行拒绝 —— %s", strings.Join(diffs, "；"))
	}
	return nil
}

// diffFolds 逐折比对锁定折与重算折。
func diffFolds(locked []LockedFold, got []wfWindow) []string {
	var diffs []string
	if len(locked) != len(got) {
		diffs = append(diffs, fmt.Sprintf("折数 %d → %d", len(locked), len(got)))
	}
	n := len(locked)
	if len(got) < n {
		n = len(got)
	}
	for i := 0; i < n; i++ {
		want := locked[i]
		actual := LockedFold{
			Fold:       i + 1,
			TrainStart: got[i].trainStart.Format("2006-01-02"),
			TrainEnd:   got[i].trainEnd.Format("2006-01-02"),
			TestStart:  got[i].testStart.Format("2006-01-02"),
			TestEnd:    got[i].testEnd.Format("2006-01-02"),
		}
		if want == actual {
			continue
		}
		fields := make([]string, 0, 4)
		if want.TrainStart != actual.TrainStart {
			fields = append(fields, "train_start "+want.TrainStart+" → "+actual.TrainStart)
		}
		if want.TrainEnd != actual.TrainEnd {
			fields = append(fields, "train_end "+want.TrainEnd+" → "+actual.TrainEnd)
		}
		if want.TestStart != actual.TestStart {
			fields = append(fields, "test_start "+want.TestStart+" → "+actual.TestStart)
		}
		if want.TestEnd != actual.TestEnd {
			fields = append(fields, "test_end "+want.TestEnd+" → "+actual.TestEnd)
		}
		diffs = append(diffs, fmt.Sprintf("第 %d 折 %s", want.Fold, strings.Join(fields, "、")))
	}
	return diffs
}

// computeDigest 产出锁定内容的指纹。
//
// 只覆盖「会改变结论」的字段，且顺序固定：参数 → 隔离带 → 逐折日期。
func (l *OOSLock) computeDigest() string {
	var b strings.Builder
	fmt.Fprintf(&b, "params:%d/%d/%d/%d;",
		l.Params.TrainDays, l.Params.TestDays, l.Params.StepDays, l.Params.MinTrainDays)
	fmt.Fprintf(&b, "gap:%d/%d;", l.Gap.PurgeDays, l.Gap.EmbargoDays)
	for _, f := range l.Folds {
		fmt.Fprintf(&b, "%d:%s~%s|%s~%s;", f.Fold, f.TrainStart, f.TrainEnd, f.TestStart, f.TestEnd)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

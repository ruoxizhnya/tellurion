package walkforward

// V-27.P2 · purge / embargo：滚动前向测试的训练段与测试段之间的泄漏隔离带。
//
// 为什么必须有：滚动前向测试里训练窗末尾与测试窗开头**紧挨着**时，任何跨窗
// 的量都会把测试期信息带进训练期——N 日收益标签、跨日持仓、因子平滑窗口都
// 属于这一类。没有隔离带的 WFA 报告不能当样本外证据（设计 §2.2 V-27.P2 的
// 失败条件「泄漏 → 结果作废」）。
//
// 口径（按交易日粒度，与 López de Prado 的 purge/embargo 同义）：
//   - PurgeDays：从训练段**尾部**切除的交易日数（重叠标签的保护区）；
//   - EmbargoDays：训练段结束到测试段开始之间**额外**空出的交易日数。
//
// 「作废」在本包的含义是：一旦算出的某个折不满足隔离带（训练/测试重叠，或
// 间隔小于 purge+embargo），**整份报告拒绝产出**——不跳过那一折后照常给一份
// 看起来正常的报告，也不悄悄把间隔缩到 0。

import "fmt"

// PurgeEmbargoSpec 是训练/测试之间的泄漏隔离带配置。
//
// 零值 = 未配置（历史行为：训练末尾与测试开头相邻）。请求里不带这个字段时
// 生效的就是零值，因此历史 run 的窗口切分与报告逐位不变。
type PurgeEmbargoSpec struct {
	// PurgeDays 从训练段尾部切除的交易日数。
	PurgeDays int `json:"purge_days"`
	// EmbargoDays 训练结束到测试开始之间额外空出的交易日数。
	EmbargoDays int `json:"embargo_days"`
}

// Gap 返回训练与测试之间应当空出的交易日总数。
func (s PurgeEmbargoSpec) Gap() int { return s.PurgeDays + s.EmbargoDays }

// Configured 报告是否显式配置了隔离带。
func (s PurgeEmbargoSpec) Configured() bool { return s.Gap() > 0 }

// Validate 校验隔离带取值。
//
// 两条都要拒：负数没有语义；「配置了但两项都是 0」等于没配——那是把
// 「我要隔离」写成了「我不要隔离」，静默接受会让一份声称有隔离带的报告
// 实际上仍然是泄漏的。
func (s PurgeEmbargoSpec) Validate() error {
	if s.PurgeDays < 0 {
		return fmt.Errorf("purge_days 不能为负：%d", s.PurgeDays)
	}
	if s.EmbargoDays < 0 {
		return fmt.Errorf("embargo_days 不能为负：%d", s.EmbargoDays)
	}
	if s.Gap() == 0 {
		return fmt.Errorf("purge/embargo 已配置但 purge_days 与 embargo_days 都是 0 —— 等于没有隔离带；不配置时请不要传这个字段")
	}
	return nil
}

// resolvePurgeEmbargo 把请求里的可选配置解析成生效值。
//
// nil ⇒ 未配置（零值，历史行为）；传了就按 Validate 的严格口径判。
func resolvePurgeEmbargo(spec *PurgeEmbargoSpec) (PurgeEmbargoSpec, error) {
	if spec == nil {
		return PurgeEmbargoSpec{}, nil
	}
	if err := spec.Validate(); err != nil {
		return PurgeEmbargoSpec{}, fmt.Errorf("walk-forward: 隔离带配置非法：%w", err)
	}
	return *spec, nil
}

// foldSpan 是一个折在交易日序列上的下标区间（隔离带生效后的实际切片）。
type foldSpan struct {
	trainFrom, trainTo int
	testFrom, testTo   int
}

func (s foldSpan) trainLen() int { return s.trainTo - s.trainFrom + 1 }
func (s foldSpan) testLen() int  { return s.testTo - s.testFrom + 1 }

// gapDays 是训练末尾与测试开头之间实际空出的交易日数。
func (s foldSpan) gapDays() int { return s.testFrom - s.trainTo - 1 }

// checkFoldLeakage 判一个折是否满足隔离带；不满足即「结果作废」。
func checkFoldLeakage(s foldSpan, gap PurgeEmbargoSpec) error {
	if s.testFrom <= s.trainTo {
		return fmt.Errorf(
			"walk-forward 泄漏：训练段 [%d..%d] 与测试段 [%d..%d] 重叠（测试必须在训练之后开始）—— 本次运行结果作废",
			s.trainFrom, s.trainTo, s.testFrom, s.testTo)
	}
	if got, want := s.gapDays(), gap.Gap(); got < want {
		return fmt.Errorf(
			"walk-forward 泄漏：训练段 [%d..%d] 与测试段 [%d..%d] 之间只有 %d 个交易日，少于要求的 purge+embargo=%d —— 本次运行结果作废",
			s.trainFrom, s.trainTo, s.testFrom, s.testTo, got, want)
	}
	return nil
}

// checkFoldLeakageByDate 用日期复判已生成的窗口（训练结束必须严格早于测试开始）。
//
// 与 checkFoldLeakage 分开的理由：前者判下标（窗口是怎么算出来的），后者判
// 最终窗口形状（锁定/外部传入的窗口）。两条都过才算没有泄漏。
func checkFoldLeakageByDate(windows []wfWindow) error {
	for i, w := range windows {
		if w.trainEnd.IsZero() || w.testStart.IsZero() {
			return fmt.Errorf("walk-forward 泄漏：第 %d 折缺少训练结束或测试开始日期", i+1)
		}
		if !w.testStart.After(w.trainEnd) {
			return fmt.Errorf(
				"walk-forward 泄漏：第 %d 折训练结束 %s 不早于测试开始 %s —— 本次运行结果作废",
				i+1, w.trainEnd.Format("2006-01-02"), w.testStart.Format("2006-01-02"))
		}
	}
	return nil
}

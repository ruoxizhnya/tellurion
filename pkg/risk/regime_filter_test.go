package risk

// I-V08.P3 core 腿判据：因果 regime 估计。
//
// 每条用例钉一个失败面：
//  1. asOf 的历史窗拟合可用，参数带 kit 版本与窗口，状态数来自 BIC 而非写死；
//  2. **追加未来观测，同一 asOf 的结果逐位不变**（因果性由估计器兜住，
//     不依赖调用方传对序列）；
//  3. 窗口不足 ⇒ 显式 unavailable + 原因，参数为 nil；
//  4. 观测非法（非有限值 / 维度不一致）⇒ unavailable(invalid_input)；
//  5. 无状态：不可用之后不会沿用上一次的参数，同一输入两次结果逐位一致。

import (
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// kitVersionFromGoMod 读出 go.mod 里钉住的 kit 版本，用于交叉校验
// provenance 的兜底常量（版本漂移必须是红测，不能是假 provenance）。
func kitVersionFromGoMod(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatalf("读 go.mod 失败：%v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "github.com/ruoxizhnya/tellurion-kit" {
			return fields[1]
		}
	}
	t.Fatal("go.mod 中找不到 tellurion-kit 的版本")
	return ""
}

// regimeSeries 造一段确定性的两 regime 观测（无随机数，失败可复现）。
func regimeSeries(n int, start time.Time) []RegimeObservation {
	out := make([]RegimeObservation, n)
	for i := range out {
		drift := 0.0004
		if (i/40)%2 == 1 {
			drift = -0.0009
		}
		value := drift + 0.0025*math.Sin(float64(i)*0.7) + 0.0015*math.Cos(float64(i)*0.23)
		out[i] = RegimeObservation{
			At:     start.AddDate(0, 0, i),
			Values: []float64{value},
		}
	}
	return out
}

func newRegimeFilterForTest(t *testing.T) *RegimeFilter {
	t.Helper()
	filter, err := NewRegimeFilter(RegimeFilterConfig{Window: 120})
	if err != nil {
		t.Fatalf("NewRegimeFilter: %v", err)
	}
	return filter
}

func TestRegimeFilter(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	series := regimeSeries(240, start)
	filter := newRegimeFilterForTest(t)

	t.Run("历史窗拟合可用：状态数走 BIC，参数带 kit 版本与窗口", func(t *testing.T) {
		asOf := series[199].At // 可见 200 条，窗口取尾部 120 条
		estimate := filter.Estimate(series, asOf)
		if !estimate.Available {
			t.Fatalf("应可用，实际不可用：%+v", estimate.Unavailable)
		}
		if estimate.Parameters == nil {
			t.Fatal("可用估计必须带参数")
		}
		params := estimate.Parameters

		if params.States < 1 || params.States > 5 {
			t.Fatalf("BIC 选出的状态数应在 [1,5]，实际 %d", params.States)
		}
		if len(params.Posterior) != params.States {
			t.Fatalf("后验长度 %d 与状态数 %d 不一致", len(params.Posterior), params.States)
		}
		var mass float64
		for _, p := range params.Posterior {
			mass += p
		}
		if math.Abs(mass-1) > 1e-6 {
			t.Fatalf("后验概率和应为 1，实际 %v", mass)
		}
		if params.State < 0 || params.State >= params.States {
			t.Fatalf("状态下标越界：%d", params.State)
		}
		for i, p := range params.Posterior {
			if p > params.Posterior[params.State] {
				t.Fatalf("状态 %d 的后验 %v 大于被选中的 %v", i, p, params.Posterior[params.State])
			}
		}
		if len(params.Selection) != 5 {
			t.Fatalf("BIC 应比较 1..5 共 5 个候选，实际 %d（状态数被写死了？）", len(params.Selection))
		}

		provenance := params.Provenance
		if provenance.KitVersion == "" || provenance.KitVersion == "unknown" {
			t.Fatalf("provenance 必须带 kit 版本，实际 %q", provenance.KitVersion)
		}
		if pinned := kitVersionFromGoMod(t); provenance.KitVersion != pinned {
			t.Fatalf("provenance 的 kit 版本 %q 与 go.mod 的 %q 不一致（兜底常量漂移了）",
				provenance.KitVersion, pinned)
		}
		if provenance.KitModule != "github.com/ruoxizhnya/tellurion-kit" {
			t.Fatalf("kit 模块标识不符：%q", provenance.KitModule)
		}
		if provenance.Window != 120 || provenance.Observations != 120 {
			t.Fatalf("窗口口径不符：window=%d observations=%d", provenance.Window, provenance.Observations)
		}
		if provenance.Eligible != 200 {
			t.Fatalf("asOf 可见历史观测应为 200，实际 %d", provenance.Eligible)
		}
		if !provenance.WindowStart.Equal(series[80].At) || !provenance.WindowEnd.Equal(series[199].At) {
			t.Fatalf("窗口起止不符：%s..%s", provenance.WindowStart, provenance.WindowEnd)
		}
		if !provenance.AsOf.Equal(asOf) {
			t.Fatalf("provenance.AsOf=%s，期望 %s", provenance.AsOf, asOf)
		}
	})

	t.Run("追加未来观测：同一 asOf 的结果逐位不变", func(t *testing.T) {
		asOf := series[199].At
		before := filter.Estimate(series[:200], asOf)
		after := filter.Estimate(series, asOf) // 未来 40 条已追加
		if !before.Available || !after.Available {
			t.Fatalf("两次都应可用：before=%+v after=%+v", before.Unavailable, after.Unavailable)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("追加未来观测改变了 asOf=%s 的估计 —— 滤波不是因果的\nbefore=%+v\nafter=%+v",
				asOf, before.Parameters, after.Parameters)
		}
	})

	t.Run("窗口不足：显式 unavailable，参数为 nil", func(t *testing.T) {
		asOf := series[99].At // 可见 100 条 < 窗口 120
		estimate := filter.Estimate(series, asOf)
		if estimate.Available {
			t.Fatal("窗口不足时不得宣称可用")
		}
		if estimate.Parameters != nil {
			t.Fatal("不可用不得返回参数")
		}
		if estimate.Unavailable == nil || estimate.Unavailable.Code != RegimeInsufficientWindow {
			t.Fatalf("应报 insufficient_window，实际 %+v", estimate.Unavailable)
		}
		if estimate.Unavailable.Reason == "" {
			t.Fatal("不可用必须写原因")
		}
	})

	t.Run("观测非法：unavailable(invalid_input)", func(t *testing.T) {
		broken := regimeSeries(240, start)
		broken[150].Values = []float64{math.NaN()}
		estimate := filter.Estimate(broken, series[199].At)
		if estimate.Available {
			t.Fatal("含非有限值的观测不得产出可用估计")
		}
		if estimate.Parameters != nil {
			t.Fatal("不可用不得返回参数")
		}
		if estimate.Unavailable == nil || estimate.Unavailable.Code != RegimeInvalidInput {
			t.Fatalf("应报 invalid_input，实际 %+v", estimate.Unavailable)
		}

		widthMismatch := regimeSeries(240, start)
		widthMismatch[120].Values = []float64{0.001, 0.002}
		estimate = filter.Estimate(widthMismatch, series[199].At)
		if estimate.Available || estimate.Unavailable == nil || estimate.Unavailable.Code != RegimeInvalidInput {
			t.Fatalf("维度不一致应报 invalid_input，实际 %+v", estimate)
		}
	})

	t.Run("无状态：不可用不沿用上一次，同一输入逐位一致", func(t *testing.T) {
		available := filter.Estimate(series, series[199].At)
		if !available.Available {
			t.Fatalf("前置估计应可用：%+v", available.Unavailable)
		}
		unavailableEstimate := filter.Estimate(series, series[50].At)
		if unavailableEstimate.Available || unavailableEstimate.Parameters != nil {
			t.Fatal("窗口不足时不得返回参数，也不得沿用上一次")
		}
		again := filter.Estimate(series, series[199].At)
		if !reflect.DeepEqual(available, again) {
			t.Fatal("同一输入两次估计必须逐位一致（估计器不得缓存/漂移）")
		}
	})
}

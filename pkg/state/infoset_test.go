package state

// I-V23.P2（E-V23-3）判据：基于 contracts domain.TimedValue[T] 的 PIT 信息集。
//
// 两条要钉死的事实：
//  1. 可见性只认 knowledge_time <= as_of —— 知识时间晚于 as_of 的值一律不可见
//     （事件时间早也不行：财报说的是上一季度，不代表现在就能看到）；
//  2. 信息集**只暴露按 as_of 取值的方法**，不暴露底层切片/map —— 否则调用方
//     可以绕过闸门自行遍历，ADR-049 D2 的「core 只保留 InfoSet 类型约束与
//     fail-closed 断言，不保留第二套过滤器」就退化成了注释。

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// timed 造一条带双时点的值。
func timed(t *testing.T, eventAt, knowledgeAt time.Time, v float64) cdom.TimedValue[float64] {
	t.Helper()
	entry, err := cdom.NewTimedValue(eventAt, knowledgeAt, v)
	require.NoError(t, err)
	return entry
}

func TestInfoSet(t *testing.T) {
	t.Parallel()

	origin := mustTime(t, "2026-03-02T00:00:00Z")
	// 三期财报：事件时间逐季推进，披露时间（知识时间）逐季滞后。
	q1 := timed(t, origin, origin.Add(30*24*time.Hour), 1)
	q2 := timed(t, origin.Add(90*24*time.Hour), origin.Add(120*24*time.Hour), 2)
	q3 := timed(t, origin.Add(180*24*time.Hour), origin.Add(210*24*time.Hour), 3)

	set, err := NewInfoSet("fundamentals:pe_ttm:"+testSymbol, []cdom.TimedValue[float64]{q1, q2, q3})
	require.NoError(t, err)
	assert.Equal(t, "fundamentals:pe_ttm:"+testSymbol, set.Name())

	t.Run("按 as_of 取最新可见值", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name  string
			asOf  time.Time
			want  float64
			found bool
		}{
			{"任何值披露之前", origin, 0, false},
			{"恰好在第一份披露时刻（含）", q1.KnowledgeTime(), 1, true},
			{"第一份与第二份之间", q1.KnowledgeTime().Add(time.Hour), 1, true},
			{"恰好在第二份披露时刻", q2.KnowledgeTime(), 2, true},
			{"第三份之前一刻", q3.KnowledgeTime().Add(-time.Nanosecond), 2, true},
			{"第三份披露后", q3.KnowledgeTime().Add(24 * time.Hour), 3, true},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, ok := set.AsOf(tc.asOf)
				require.Equal(t, tc.found, ok, "as_of=%s 的可见性判断错误", tc.asOf.Format(time.RFC3339))
				if tc.found {
					assert.Equal(t, tc.want, got)
				} else {
					assert.Zero(t, got, "不可见时不得返回任何值")
				}
			})
		}
	})

	t.Run("知识时间晚于 as_of 的一律不可见", func(t *testing.T) {
		t.Parallel()
		// 事件时间已经发生（q2 的事件时间早于 q3 的披露），但知识时间未到 —— 仍不可见。
		asOf := q2.EventTime().Add(time.Hour)
		got, ok := set.AsOf(asOf)
		require.True(t, ok, "q1 已披露，应能取到值")
		assert.Equal(t, float64(1), got,
			"取到了 %v：知识时间未到的 q2 被提前泄露了（前视偏差）", got)
	})

	t.Run("同一知识时间的多条按事件时间取最新", func(t *testing.T) {
		t.Parallel()
		late := origin.Add(10 * time.Hour)
		a := timed(t, origin.Add(1*time.Hour), late, 10)
		b := timed(t, origin.Add(2*time.Hour), late, 20)
		dup, dupErr := NewInfoSet("dup", []cdom.TimedValue[float64]{a, b})
		require.NoError(t, dupErr)
		got, ok := dup.AsOf(late)
		require.True(t, ok)
		assert.Equal(t, float64(20), got, "同一知识时间应取事件时间更新的那条（确定性）")
	})

	t.Run("构造期的拒绝项", func(t *testing.T) {
		t.Parallel()
		_, err := NewInfoSet("", []cdom.TimedValue[float64]{q1})
		assert.Error(t, err, "空名信息集无法被审计/回查")

		_, err = NewInfoSet[float64]("empty", nil)
		assert.Error(t, err, "空信息集不是「什么都不知道」而是配置错误，必须拒绝")

		_, err = NewInfoSet("zero-entry", []cdom.TimedValue[float64]{{}})
		assert.Error(t, err, "未构造的 TimedValue 缺双时点，必须拒绝")
	})

	t.Run("构造后不被调用方改动的切片影响", func(t *testing.T) {
		t.Parallel()
		series := []cdom.TimedValue[float64]{q1, q2}
		isolated, isoErr := NewInfoSet("isolation", series)
		require.NoError(t, isoErr)

		series[0] = timed(t, origin, origin.Add(24*time.Hour), 999)
		got, ok := isolated.AsOf(q1.KnowledgeTime())
		require.True(t, ok)
		assert.Equal(t, float64(1), got, "信息集持有了调用方的切片 —— 外部改动穿透了 PIT 视图")
	})

	t.Run("只暴露按 as_of 取值的方法，不暴露底层序列", func(t *testing.T) {
		t.Parallel()
		typ := reflect.TypeOf(InfoSet[float64]{})
		ptr := reflect.TypeOf((*InfoSet[float64])(nil))

		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			assert.NotEmpty(t, f.PkgPath,
				"InfoSet 暴露了导出字段 %q —— 调用方可绕过 as_of 闸门直接遍历（ADR-049 D2）", f.Name)
		}

		var names []string
		for i := 0; i < ptr.NumMethod(); i++ {
			names = append(names, ptr.Method(i).Name)
		}
		sort.Strings(names)
		assert.Equal(t, []string{"AsOf", "Name"}, names,
			"InfoSet 的方法集变了：除 AsOf/Name 之外任何「取原始序列」的方法都会成为未来函数的旁路")
	})
}

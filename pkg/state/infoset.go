package state

// V-23.P2（E-V23-3）：PIT 信息集。
//
// `InfoSet[T]` 是「某条观测在某个 as_of 能被看到什么」的唯一入口：
// 值来自 contracts 的 `domain.TimedValue[T]`（双时点：event_time /
// knowledge_time），可见性判据只有一条 —— **knowledge_time <= as_of**。
//
// 为什么把序列藏在类型里而不是暴露 `[]TimedValue`：ADR-049 D2 要求 core
// 只保留 InfoSet 类型约束与 fail-closed 断言，不保留第二套过滤器。暴露底层
// 切片，调用方就能自己遍历、自己比较事件时间，「没有第二条取数路径」立刻
// 变成一句注释。因此本类型**不导出字段、也不提供取原始序列的方法**。
//
// 缺失语义同样是显式的：`AsOf` 返回 `(零值, false)`，调用方必须处理 false，
// 而不是把「没有可见值」当成 0 参与计算。

import (
	"fmt"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// InfoSet 是一组带双时点观测的 PIT 视图。
type InfoSet[T any] struct {
	name   string
	series []cdom.TimedValue[T]
}

// NewInfoSet 构造信息集。
//
// 拒绝项（都是配置/接线错误，不是「空数据」）：
//   - name 为空：审计与回查靠它定位；
//   - 序列为空：空信息集与「什么都没披露」在语义上不同，后者应由调用方
//     不构造信息集来表达；
//   - 任一条是零值 TimedValue（缺 event_time 或 knowledge_time）：
//     「零值即可见」会让所有漏填时点的数据静默通过闸门。
func NewInfoSet[T any](name string, series []cdom.TimedValue[T]) (*InfoSet[T], error) {
	if name == "" {
		return nil, fmt.Errorf("state: InfoSet 缺少名称（无法审计/回查）")
	}
	if len(series) == 0 {
		return nil, fmt.Errorf("state: InfoSet(%s) 的观测序列为空", name)
	}
	for i, entry := range series {
		if entry.IsZero() {
			return nil, fmt.Errorf("state: InfoSet(%s) 的第 %d 条观测缺双时点（未构造）", name, i)
		}
	}
	// 复制一份：调用方后续改动自己的切片不得穿透 PIT 视图。
	snapshot := make([]cdom.TimedValue[T], len(series))
	copy(snapshot, series)
	return &InfoSet[T]{name: name, series: snapshot}, nil
}

// Name 是信息集的名称（审计坐标）。
func (s *InfoSet[T]) Name() string {
	if s == nil {
		return ""
	}
	return s.name
}

// AsOf 返回 as_of 时点**最新可见**的观测；没有可见观测时返回 (零值, false)。
//
// 「最新」= knowledge_time 最大；同一 knowledge_time 取 event_time 更大的那条
// （同一次披露里更新的数据），保证结果确定、与插入顺序无关。
func (s *InfoSet[T]) AsOf(asOf time.Time) (T, bool) {
	var zero T
	if s == nil || asOf.IsZero() {
		return zero, false
	}

	var (
		best  cdom.TimedValue[T]
		found bool
	)
	for _, entry := range s.series {
		if !entry.VisibleBy(asOf) {
			continue // knowledge_time > as_of：未来的信息
		}
		if !found || entry.KnowledgeTime().After(best.KnowledgeTime()) ||
			(entry.KnowledgeTime().Equal(best.KnowledgeTime()) && entry.EventTime().After(best.EventTime())) {
			best = entry
			found = true
		}
	}
	if !found {
		return zero, false
	}
	return best.Value(), true
}

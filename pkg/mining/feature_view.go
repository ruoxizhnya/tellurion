package mining

// 把账本投影成特征目录的只读来源（I-V19.P3 / ADR-045 D2）。
//
// 「每个因子名现在是什么状态」这个问题只有账本能回答；本文件只做**挑选**：
// 一个名字可能有多版（draft/screened/…/retired 都挂着），对外只该暴露一条
// 有效状态——可解析版本优先（approved / production），没有可解析版本时取
// 最新一版的状态。翻译成目录词表（active/deprecated/registered/retired）是
// 读侧的事，在 pkg/feature/catalog.go。

import (
	"sort"

	"tellurion/pkg/feature"
)

// 编译期断言：账本就是特征目录的真相来源。
var _ feature.Source = (*RegistrationBook)(nil)

// FactorStates 返回每个因子名一条只读状态（按名字升序，确定性）。
func (b *RegistrationBook) FactorStates() []feature.FactorState {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.factorStatesLocked()
}

// factorStatesLocked 是 FactorStates 的实现（调用方须持有读锁）。
func (b *RegistrationBook) factorStatesLocked() []feature.FactorState {
	chosen := make(map[string]feature.FactorState, len(b.byNameHash))
	for _, reg := range b.ordered {
		name := string(reg.Definition.Name)
		cur, seen := chosen[name]
		switch {
		case !seen:
			chosen[name] = feature.FactorState{Name: name, VersionHash: reg.VersionHash, Status: reg.Status}
		case reg.Status.Resolvable():
			// 可解析版本压过任何不可解析的版本：能算的那一版才是「现在是什么」。
			chosen[name] = feature.FactorState{Name: name, VersionHash: reg.VersionHash, Status: reg.Status}
		case !cur.Status.Resolvable():
			// 两版都不可解析：取更新的（ordered 升序，后者即更新）。
			chosen[name] = feature.FactorState{Name: name, VersionHash: reg.VersionHash, Status: reg.Status}
		}
	}

	out := make([]feature.FactorState, 0, len(chosen))
	for _, st := range chosen {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

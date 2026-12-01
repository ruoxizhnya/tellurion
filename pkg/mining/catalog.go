package mining

// 因子目录与发现（I-V19.P5 core 腿 / ADR-045 D2）。
//
// 「有哪些因子可用」这个问题只有账本能答。目录查询是**只读投影**：不缓存、
// 不复制状态，每次从账本现算——否则目录与账本会出现两个真相，退订/回滚后
// 目录还挂在旧版本上。
//
// 发现口径（fail-closed）：
//   - 未登记的名字不在账本里，因此根本查不到（不可发现）；
//   - 已登记未批准（draft/screened/validated）默认不对外可见——「登记了」
//     不等于「能用」，工具面不该把一个不能算的名字推给调用方；
//   - approved / production 可发现；
//   - rolled_back 可发现但标记 deprecated（兼容期可读，必须告警）；
//   - retired 不可发现（不可再引用），但保留在全量目录里供治理审计。

import (
	"sort"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// CatalogEntry 是目录里的一条（消费方需要的最小信息）。
type CatalogEntry struct {
	Name        cdom.FactorType           `json:"name"`
	VersionHash string                    `json:"version_hash"`
	Status      domain.RegistrationStatus `json:"status"`
	Lifecycle   cdom.FeatureLifecycle     `json:"lifecycle"`
	// EffectiveFrom 是这一版的生效起始（策略按名引用时的时间边界）。
	EffectiveFrom string `json:"effective_from,omitempty"`
	// InputFields 是这一版依赖的规范层字段。
	InputFields []string `json:"input_fields,omitempty"`
	// Discoverable 回答「消费方现在能不能引用它」。
	Discoverable bool `json:"discoverable"`
	// RunIdentity 是这一版绑定的 run 身份（B5）。nil = 没绑定 run —— 读面
	// 据此如实报 `strategy_identity` 缺席，不补半截身份。
	RunIdentity *domain.FactorRunIdentity `json:"run_identity,omitempty"`
}

// Catalog 返回全量目录（含退役项），按名字升序。
//
// 治理/审计用它看「全部历史上有过的因子现在各是什么状态」；消费方应走
// Discoverable()，不要自己过滤——过滤规则只该有一处。
func (b *RegistrationBook) Catalog() []CatalogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()

	states := b.factorStatesLocked()
	out := make([]CatalogEntry, 0, len(states))
	for _, st := range states {
		lc := lifecycleOfRegistration(st.Status)
		entry := CatalogEntry{
			Name:         cdom.FactorType(st.Name),
			VersionHash:  st.VersionHash,
			Status:       st.Status,
			Lifecycle:    lc,
			Discoverable: lc == cdom.FeatureLifecycleActive || lc == cdom.FeatureLifecycleDeprecated,
		}
		if reg, ok := b.byNameHash[cdom.FactorType(st.Name)][st.VersionHash]; ok {
			entry.EffectiveFrom = reg.Definition.EffectiveFrom
			entry.InputFields = append([]string(nil), reg.Definition.InputFields...)
			// 身份按值拷贝（含 seed 指针）：目录是只读投影，不把账本内部
			// 指针递出去让调用方误改。
			if reg.RunIdentity != nil {
				identity := *reg.RunIdentity
				if reg.RunIdentity.Seed != nil {
					seed := *reg.RunIdentity.Seed
					identity.Seed = &seed
				}
				entry.RunIdentity = &identity
			}
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Discoverable 返回消费方可引用的因子（active + deprecated），按名字升序。
func (b *RegistrationBook) Discoverable() []CatalogEntry {
	all := b.Catalog()
	out := make([]CatalogEntry, 0, len(all))
	for _, e := range all {
		if e.Discoverable {
			out = append(out, e)
		}
	}
	return out
}

// Lookup 按名查一条目录项；未登记 → ok=false（不可发现）。
func (b *RegistrationBook) Lookup(name cdom.FactorType) (CatalogEntry, bool) {
	for _, e := range b.Catalog() {
		if e.Name == name {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

// lifecycleOfRegistration 是账本六态到目录词表的翻译（只此一份）。
//
// pkg/feature 的同名映射用于「目录视图」，两边指向同一张账本状态；此处供
// 目录/发现接口使用，避免 pkg/mining 反向依赖 pkg/feature 的目录类型。
func lifecycleOfRegistration(status domain.RegistrationStatus) cdom.FeatureLifecycle {
	switch status {
	case domain.RegistrationApproved, domain.RegistrationProduction:
		return cdom.FeatureLifecycleActive
	case domain.RegistrationRolledBack:
		return cdom.FeatureLifecycleDeprecated
	case domain.RegistrationRetired:
		return cdom.FeatureLifecycleRetired
	default:
		return cdom.FeatureLifecycleRegistered
	}
}

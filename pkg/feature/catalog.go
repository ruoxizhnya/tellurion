package feature

// V-19.P3（E-V19-1）：特征目录的生命周期只读解析。
//
// 目录的形状（dtype / unit / owner / 可见性规则 / 版本号）来自 contracts 的
// `FeatureCatalog`；**状态**（能不能读、是否弃用）只来自因子登记簿——本文件
// 不复制第二份真相，只把账本状态投影成目录视图（ADR-045 D2）。
//
// 三条读侧纪律：
//   - 已弃用（账本 rolled_back）：可读但必须告警（兼容期，钉住的历史引用仍要
//     能复现），新引用不应再指向它；
//   - 已退役（retired）：不可再引用；
//   - 已登记未批准（draft/screened/validated）：不可读——「登记」不等于「能用」。
//
// 未在账本出现的名字按「已登记未批准」处理（不可读），而不是默认放行：
// 默认放行会让「目录有、账本没有」半截状态悄悄参与计算。

import (
	"fmt"
	"sort"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// FactorState 是账本对一条因子的只读投影（每个因子名一条）。
//
// Status 是该名字当前**有效**版本的生命周期态（由账本侧挑选，见
// mining.RegistrationBook.FactorStates）；本包只负责翻译成目录词表，不重挑。
type FactorState struct {
	Name        string
	VersionHash string
	Status      domain.RegistrationStatus
}

// Source 是特征目录的真相来源（因子登记簿）的只读面。
type Source interface {
	FactorStates() []FactorState
}

// Catalog 是特征目录的只读视图：形状来自基础目录，生命周期来自账本。
type Catalog struct {
	base      *cdom.FeatureCatalog
	states    map[string]FactorState
	lifecycle map[string]cdom.FeatureLifecycle
}

// Open 用基础目录 + 账本视图构造目录。
//
// base 为 nil 时拒绝（没有形状就无法判断 dtype，目录会退化成一串名字）；
// src 为 nil 时同样拒绝（没有账本就只剩「形状」，状态无从判定）。
func Open(base *cdom.FeatureCatalog, src Source) (*Catalog, error) {
	if base == nil {
		return nil, fmt.Errorf("feature: Open 需要基础目录（nil 目录无法判断 dtype）")
	}
	if src == nil {
		return nil, fmt.Errorf("feature: Open 需要账本视图（nil 来源无法判定生命周期）")
	}
	c := &Catalog{
		base:      base,
		states:    make(map[string]FactorState),
		lifecycle: make(map[string]cdom.FeatureLifecycle),
	}
	for _, st := range src.FactorStates() {
		lc, err := lifecycleOf(st.Status)
		if err != nil {
			return nil, fmt.Errorf("feature: 因子 %q: %w", st.Name, err)
		}
		c.states[st.Name] = st
		c.lifecycle[st.Name] = lc
	}
	return c, nil
}

// lifecycleOf 把账本六态翻译成目录词表。
//
// 翻译表只在这里写一份：approved/production 才是「能用」；rolled_back 是
// 「弃用但可读」（兼容期）；retired 是「不可引用」；其余是「已登记未批准」。
func lifecycleOf(status domain.RegistrationStatus) (cdom.FeatureLifecycle, error) {
	switch status {
	case domain.RegistrationApproved, domain.RegistrationProduction:
		return cdom.FeatureLifecycleActive, nil
	case domain.RegistrationRolledBack:
		return cdom.FeatureLifecycleDeprecated, nil
	case domain.RegistrationRetired:
		return cdom.FeatureLifecycleRetired, nil
	case domain.RegistrationDraft, domain.RegistrationScreened, domain.RegistrationValidated:
		return cdom.FeatureLifecycleRegistered, nil
	default:
		return "", fmt.Errorf("账本状态 %q 不在六态词表内（未知状态 fail-closed，不猜）", status)
	}
}

// Lookup 返回某特征名的目录条目、告警与是否存在。
//
// 告警是读侧必须传播的那部分：已弃用要 `warning`（兼容期），已登记未批准要
// `warning`（不可读，但存在性对外可见）。退役不在此列——退役在 Read 时直接拒。
func (c *Catalog) Lookup(name string) (cdom.FeatureCatalogEntry, []string, bool) {
	entry, ok := c.base.Lookup(name)
	if !ok {
		return cdom.FeatureCatalogEntry{}, nil, false
	}
	lc, seen := c.lifecycle[name]
	if !seen {
		// 目录有、账本没有：按「已登记未批准」处理并告警（不默认放行）。
		lc = cdom.FeatureLifecycleRegistered
	}
	entry.Lifecycle = lc
	var warnings []string
	switch lc {
	case cdom.FeatureLifecycleDeprecated:
		warnings = append(warnings, fmt.Sprintf(
			"特征 %q 已弃用（账本状态 %s）：新引用不应再指向它，钉住的历史引用仍可读，请迁移",
			name, c.states[name].Status))
	case cdom.FeatureLifecycleRegistered:
		warnings = append(warnings, fmt.Sprintf(
			"特征 %q 已登记但未批准（账本状态 %s）：不参与计算", name, c.states[name].Status))
	}
	return entry, warnings, true
}

// Read 是读侧入口：返回条目与告警，或拒绝。
//
// 拒绝项：未登记（不可发现）、未批准（不参与计算）、已退役（不可再引用）。
// 已弃用放行但带告警——兼容期的读必须能跑，也必须被看见。
func (c *Catalog) Read(name string) (cdom.FeatureCatalogEntry, []string, error) {
	entry, warnings, ok := c.Lookup(name)
	if !ok {
		return cdom.FeatureCatalogEntry{}, nil, fmt.Errorf("%w: %q（未登记特征不可发现、不可读取）", ErrFeatureUnregistered, name)
	}
	switch entry.Lifecycle {
	case cdom.FeatureLifecycleRetired:
		return cdom.FeatureCatalogEntry{}, warnings, fmt.Errorf("特征 %q 已退役，不可再引用", name)
	case cdom.FeatureLifecycleRegistered:
		return cdom.FeatureCatalogEntry{}, warnings, fmt.Errorf("特征 %q 已登记但未批准，不参与计算", name)
	default:
		return entry, warnings, nil
	}
}

// Entries 返回目录视图（按 name 升序）。
func (c *Catalog) Entries() []cdom.FeatureCatalogEntry {
	out := c.base.Entries()
	for i := range out {
		if lc, ok := c.lifecycle[out[i].Name]; ok {
			out[i].Lifecycle = lc
		} else {
			out[i].Lifecycle = cdom.FeatureLifecycleRegistered
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

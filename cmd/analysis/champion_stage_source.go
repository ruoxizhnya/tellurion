package main

// I-V43.P1 的接线：把 `ChampionStageSource` 接到**已有的因子登记账本**
// （`pkg/mining.RegistrationBook`，每次请求从库重建，ADR-045 D1）。
//
// 为什么不新建一张阶段表：阶段是登记账本已经回答过的问题 ——
// `domain.RegistrationStatus` 的六态迁移（draft→screened→validated→approved
// →production→retired，外加 rolled_back 回滚标记）就是治理面上唯一的生命周期
// 事实。再建一份阶段存储只会长出「两个地方各说各的阶段」。
//
// 投影规则（只此一处，三级闸门是对六态的**粗粒度**视图）：
//
//	账本态                          闸门阶段
//	draft / screened / validated   draft      （还没进影子）
//	rolled_back                    draft      （回滚 = 回到未上线，不是新阶段）
//	approved                       shadow     （已批准、可解析、尚未上线 → 影子）
//	production                     production
//	retired                        —          没有可晋级阶段（已退役 ≠ draft）
//
// 三条失败语义互相不可替换：
//   - 账本里没有这个名字 ⇒ `ErrChampionStageNotRegistered` ⇒ 404；
//   - 有登记但状态投不出阶段（retired / 未知态）⇒ `ErrChampionStageUnmapped` ⇒ 503 + 专用 code；
//   - 账本不可读 ⇒ 普通错误 ⇒ 503 `stage_source_unavailable`。
//
// 「读不到」永远不折算成 draft：未登记、已退役、读库失败三件事都与「草稿」
// 不同，把它们折成 draft 会让治理面把「不知道」当成「最保守的已知」。
//
// B3 起同一个 `Snapshot` 还负责**合并四类证据**（见 `champion_evidence.go`）：
// `strategy_identity` 归因子登记面、`shadow_comparison` / `oos_conclusion` 归
// 证据包（orchestration）、`v1_elements` 归 E-V44 验收。合并结果是逐类三态；
// 读不到的类别不会被补成零值，闸门也就不会把「不知道」读成「没有」。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/evidence"

	"tellurion/internal/champion"
	"tellurion/pkg/domain"
	"tellurion/pkg/mining"
)

// ErrChampionStageNotRegistered 表示账本里没有该策略的登记（⇒ 404）。
var ErrChampionStageNotRegistered = errors.New("champion: 账本里没有该策略的登记")

// ErrChampionStageUnmapped 表示登记存在、但状态投不出闸门阶段（⇒ 503 + 专用 code）。
var ErrChampionStageUnmapped = errors.New("champion: 登记存在但没有可投影的阶段")

// factorStageSource 是 `ChampionStageSource` 的账本实现。
type factorStageSource struct {
	ledger *factorLedger
	// packs 是证据包读面（orchestration）。nil = 未接线：账本拥有的两类如实
	// 报「读不到」，绝不当成「没有」。
	packs championEvidencePackReader
}

// newFactorStageSource 构造账本投影；账本未接线时返回 nil（路由仍注册，请求 503）。
func newFactorStageSource(ledger *factorLedger, packs championEvidencePackReader) *factorStageSource {
	if ledger == nil {
		return nil
	}
	return &factorStageSource{ledger: ledger, packs: packs}
}

// Snapshot 读账本并投影出当前阶段，同时合并四类晋级证据。
//
// 证据的合并规则写在 `champion_evidence.go`：能诚实映射的填真值（B4 起影子对照 /
// OOS 结论会带 `complete` / `basis` / `metrics_*` / `passed` 与版本绑定），映射不了
// 的保持缺席（`absent`）或读不到（`unavailable`）并写清原因。这里**不猜**任何坐标，
// 也不替缺席的类别补零值。
func (s *factorStageSource) Snapshot(ctx context.Context, strategyID, runID string) (ChampionStageSnapshot, error) {
	book, err := s.ledger.snapshot(ctx)
	if err != nil {
		return ChampionStageSnapshot{}, fmt.Errorf("阶段账本不可读: %w", err)
	}
	name := strings.TrimSpace(strategyID)
	entry, ok := book.Lookup(cdom.FactorType(name))
	if !ok {
		return ChampionStageSnapshot{}, fmt.Errorf("%w: %s", ErrChampionStageNotRegistered, name)
	}
	stage, err := championStageFromRegistration(entry.Status)
	if err != nil {
		return ChampionStageSnapshot{}, fmt.Errorf("%w: %s（账本状态 %s）", err, name, entry.Status)
	}
	classes, evidenceRequest := s.mergeEvidence(ctx, entry, runID)
	return ChampionStageSnapshot{
		Stage:           stage,
		Evidence:        evidenceRequest,
		EvidenceClasses: classes,
	}, nil
}

// mergeEvidence 合并四类证据（顺序固定：identity / shadow / oos / v1），并把能诚实
// 映射的结论填进闸门的输入结构。
//
// 只填真值：`present` 且结论通过自检才填；`absent` / `unavailable` 一律不填。
// 半份结构比没有结构更危险 —— 闸门会把它当「有证据但没做完」。
func (s *factorStageSource) mergeEvidence(ctx context.Context, entry mining.CatalogEntry, runID string) ([]championEvidenceClass, champion.StageRequest) {
	items, cause := s.readEvidencePack(ctx, runID)
	classes := make([]championEvidenceClass, 0, 4)
	request := champion.StageRequest{}

	// identity 的来源是登记面（不是证据包）：登记了 run 身份且七项齐备才填，
	// 否则如实 absent —— 「有登记」不等于「有身份」。
	identityClass, identity := identityClassOf(entry)
	classes = append(classes, identityClass)
	if identity != nil {
		request.Identity = *identity
	}

	for _, class := range []evidence.Class{evidence.ClassShadowComparison, evidence.ClassOOSConclusion} {
		merged, item := ledgerClassOf(class, items, cause, runID)
		classes = append(classes, merged)
		if item == nil {
			continue
		}
		switch class {
		case evidence.ClassShadowComparison:
			request.Shadow = shadowComparisonOf(*item)
		case evidence.ClassOOSConclusion:
			request.OOS = oosConclusionOf(*item)
		}
	}

	classes = append(classes, v1ElementsClassOf())
	// V1 只有「确实有证据」的两腿会进闸门输入；absent 的项保持空串，
	// 闸门据此逐项点名（`v1_elements.<name>`），不被折叠成一句「V1 未完成」。
	request.V1 = v1ElementsGateInput(classes[len(classes)-1].Elements)
	return classes, request
}

// readEvidencePack 读证据包；缺坐标与未接线都在这里就地折成 `unavailable`。
//
// 「没有 run 坐标」是读不到而不是没有：账本按 run 存证据，没有坐标就没有
// 读的对象；把它报成 absent 等于替账本断言「这个策略没有影子对照」。
func (s *factorStageSource) readEvidencePack(ctx context.Context, runID string) ([]evidence.PackItem, error) {
	if s.packs == nil {
		return nil, fmt.Errorf("%w: 证据包读面未接线（ORCHESTRATION_URL 未配置），账本拥有的两类无法读取",
			ErrChampionEvidenceUnavailable)
	}
	trimmed := strings.TrimSpace(runID)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: 未提供候选 run 坐标（?run_id=）；"+
			"账本按 run 存证据，core 没有「策略→候选 run」的持久登记（run_provenance 列清单冻结于 QT-63）",
			ErrChampionEvidenceUnavailable)
	}
	pack, err := s.packs.Pack(ctx, trimmed)
	return pack.Items, err
}

// championStageFromRegistration 把账本六态投影成闸门三级。
func championStageFromRegistration(status domain.RegistrationStatus) (champion.Stage, error) {
	switch status {
	case domain.RegistrationDraft, domain.RegistrationScreened,
		domain.RegistrationValidated, domain.RegistrationRolledBack:
		return champion.StageDraft, nil
	case domain.RegistrationApproved:
		return champion.StageShadow, nil
	case domain.RegistrationProduction:
		return champion.StageProduction, nil
	case domain.RegistrationRetired:
		return "", fmt.Errorf("%w: retired 版本不再参与晋级（已退役不是 draft）", ErrChampionStageUnmapped)
	default:
		return "", fmt.Errorf("%w: 未知登记状态 %q", ErrChampionStageUnmapped, status)
	}
}

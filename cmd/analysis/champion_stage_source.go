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

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/internal/champion"
	"tellurion/pkg/domain"
)

// ErrChampionStageNotRegistered 表示账本里没有该策略的登记（⇒ 404）。
var ErrChampionStageNotRegistered = errors.New("champion: 账本里没有该策略的登记")

// ErrChampionStageUnmapped 表示登记存在、但状态投不出闸门阶段（⇒ 503 + 专用 code）。
var ErrChampionStageUnmapped = errors.New("champion: 登记存在但没有可投影的阶段")

// factorStageSource 是 `ChampionStageSource` 的账本实现。
type factorStageSource struct {
	ledger *factorLedger
}

// newFactorStageSource 构造账本投影；账本未接线时返回 nil（路由仍注册，请求 503）。
func newFactorStageSource(ledger *factorLedger) *factorStageSource {
	if ledger == nil {
		return nil
	}
	return &factorStageSource{ledger: ledger}
}

// Snapshot 读账本并投影出当前阶段。
//
// 证据包刻意留空：闸门要的影子对照 / OOS 结论坐标由治理链路另行提供，
// 这里不猜、也不把「账本里有 approved」当成「影子对照做完了」。
func (s *factorStageSource) Snapshot(ctx context.Context, strategyID string) (ChampionStageSnapshot, error) {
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
	return ChampionStageSnapshot{Stage: stage}, nil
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

package main

// I-V43.P1 / I-V44.P6 的只读 HTTP 读面：阶段闸门与 V1 冻结状态。
//
// 这个文件只做「投影」：不判定、不缓存、不写库。
//   - 阶段：`champion.StageGate.Evaluate` 判定晋级/回退，`Rejections` /
//     `Missing` 原样带出 —— 读的人看到的就是闸门的结论，不是网关重新解释的；
//   - 冻结：`champion.V1Freeze.State` 从持久日志重放，回答「是否冻结、谁冻的、
//     何时、为什么」以及冻结/解冻审计。
//
// 错误不折叠（这是本条的核心）：
//   - 哈希链断 → 503 + `freeze_chain_broken`；
//   - 日志不可读 → 503 + `freeze_store_unavailable`；
//   - 日志不自洽（无审计解冻 / 解冻先于冻结）→ 503 + `freeze_state_undecidable`；
//   - 阶段来源未接线 → 503 + `stage_source_unavailable`；
//   - 晋级证据读不到（证据包 503 / 超时 / 未给 run 坐标）→ 503 + `evidence_unavailable`，
//     并把读不到的类别逐条带出（`evidence` 数组）。
//
// 「未冻结」是 200 + `frozen:false` + explain，「读不到状态」是 503 + code ——
// 两者在响应形状上必须不同，否则调用方会把「不知道」当成「安全」。
// 证据的三态同理：`absent` 进闸门的 `missing`（200 的判定），`unavailable` 只能 503。
//
// 阶段本身归 strategy 登记面：core 不发明第二份阶段状态，因此这里只依赖一个
// 窄接口 `ChampionStageSource`；未接线时如实 503，不返回空阶段。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/ruoxizhnya/tellurion-kit/httpserver"

	"tellurion/internal/champion"
)

// 读面的机器可判错误码。
const (
	championCodeFreezeStoreUnavailable = "freeze_store_unavailable"
	championCodeFreezeChainBroken      = "freeze_chain_broken"
	championCodeFreezeStateUndecidable = "freeze_state_undecidable"
	championCodeStageSourceUnavailable = "stage_source_unavailable"
	championCodeStageNotFound          = "stage_not_found"
	championCodeStageUnmapped          = "stage_unavailable"
	championCodeEvidenceUnavailable    = "evidence_unavailable"
	championCodeInvalidStage           = "invalid_stage"
	championCodeInvalidRequest         = "invalid_request"
)

// ChampionStageSnapshot 是登记面对某策略的阶段投影：当前阶段 + 证据包。
//
// 证据由登记面组装（它才知道影子对照与 OOS 结论的坐标），网关只负责把
// 当前阶段填进 `From` 并交给闸门判定。
type ChampionStageSnapshot struct {
	// Stage 是登记面记录的当前阶段。
	Stage champion.Stage
	// Evidence 是该策略的晋级证据包（StrategyID / From 由读面覆盖）。
	//
	// 只有**能诚实映射**的类别才会出现在这里；缺席 / 读不到的类别保持在
	// `EvidenceClasses` 里带原因，不被补成零值结构（补零值会把「没有」
	// 读成「有但没填完」）。
	Evidence champion.StageRequest
	// EvidenceClasses 是四类证据的逐类结论（present / absent / unavailable）。
	//
	// 任一类 `unavailable` ⇒ 读面整体 503 并点名读不到什么；`absent` 才进
	// 闸门的 `missing` 清单。
	EvidenceClasses []championEvidenceClass
}

// ChampionStageSource 是阶段读面的窄接口（实现在 strategy 登记面侧）。
type ChampionStageSource interface {
	// Snapshot 读阶段与证据。`runID` 是候选 run 坐标（可为空：空即如实报
	// 「读不到」，不替账本断言「没有」）。
	Snapshot(ctx context.Context, strategyID, runID string) (ChampionStageSnapshot, error)
}

// ChampionHandler 提供 /api/champion/* 的只读端点。
type ChampionHandler struct {
	freeze *champion.V1Freeze
	stages ChampionStageSource
	gate   *champion.StageGate
	logger zerolog.Logger
}

// NewChampionHandler 构造读面。freeze / stages 可为 nil（未接线）：
// 路由照常注册、请求时 503，与仓内其他读面同款约束。
func NewChampionHandler(freeze *champion.V1Freeze, stages ChampionStageSource, logger zerolog.Logger) *ChampionHandler {
	return &ChampionHandler{
		freeze: freeze,
		stages: stages,
		gate:   champion.NewStageGate(),
		logger: logger.With().Str("component", "champion_handler").Logger(),
	}
}

// RegisterRoutes 挂载只读路由。
func (h *ChampionHandler) RegisterRoutes(router *gin.Engine) {
	router.GET("/api/champion/freeze", h.freezeState)
	router.GET("/api/champion/strategies/:strategy/stage", h.strategyStage)
	router.GET("/api/champion/strategies/:strategy/transitions/:to", h.strategyTransition)
}

// championFreezeView 是冻结读面的响应体（读面自解释，不需要再翻事件日志）。
type championFreezeView struct {
	Frozen            bool                      `json:"frozen"`
	StrategyID        string                    `json:"strategy_id,omitempty"`
	IdentityHash      string                    `json:"identity_hash,omitempty"`
	Since             *time.Time                `json:"since,omitempty"`
	Actor             string                    `json:"actor,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
	Reference         string                    `json:"reference,omitempty"`
	UnfrozenAt        *time.Time                `json:"unfrozen_at,omitempty"`
	UnfrozenActor     string                    `json:"unfrozen_actor,omitempty"`
	UnfreezeReference string                    `json:"unfreeze_reference,omitempty"`
	Explain           string                    `json:"explain"`
	Events            []championFreezeEventView `json:"events"`
}

// championFreezeEventView 是一条冻结/解冻审计事件。
type championFreezeEventView struct {
	Kind         string    `json:"kind"`
	StrategyID   string    `json:"strategy_id"`
	IdentityHash string    `json:"identity_hash"`
	Actor        string    `json:"actor"`
	Reason       string    `json:"reason,omitempty"`
	Reference    string    `json:"reference,omitempty"`
	At           time.Time `json:"at"`
}

// championRejectionView 是闸门拒绝理由的线形状（字段原样，不改写）。
type championRejectionView struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// freezeState 回答「V1 是否冻结、为什么、审计在哪里」。
func (h *ChampionHandler) freezeState(c *gin.Context) {
	if h.freeze == nil {
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeFreezeStoreUnavailable,
			"V1 冻结日志未接线：无法回答是否冻结（不返回未冻结）")
		return
	}
	state, err := h.freeze.StateDetailed(c.Request.Context())
	if err != nil {
		h.failFreeze(c, err)
		return
	}
	view := championFreezeView{
		Frozen:            state.Frozen,
		StrategyID:        state.StrategyID,
		IdentityHash:      state.IdentityHash,
		Actor:             state.Actor,
		Reason:            state.Reason,
		Reference:         state.Reference,
		UnfrozenActor:     state.UnfrozenActor,
		UnfreezeReference: state.UnfreezeRef,
		Explain:           state.Explain(),
		Events:            make([]championFreezeEventView, 0, len(state.Events)),
	}
	if !state.Since.IsZero() {
		since := state.Since
		view.Since = &since
	}
	if !state.UnfrozenAt.IsZero() {
		at := state.UnfrozenAt
		view.UnfrozenAt = &at
	}
	for _, event := range state.Events {
		view.Events = append(view.Events, championFreezeEventView{
			Kind:         string(event.Kind),
			StrategyID:   event.StrategyID,
			IdentityHash: event.IdentityHash,
			Actor:        event.Actor,
			Reason:       event.Reason,
			Reference:    event.Reference,
			At:           event.At,
		})
	}
	c.JSON(http.StatusOK, view)
}

// failFreeze 把冻结读面的失败翻成**可区分**的 503。
//
// 绝不在这里返回 200/空对象：链断与「未冻结」是相反结论，折叠就是把
// 「存储被动过」洗成「一切正常」。
func (h *ChampionHandler) failFreeze(c *gin.Context, err error) {
	switch {
	case errors.Is(err, champion.ErrFreezeChainBroken):
		h.logger.Error().Err(err).Msg("冻结日志哈希链断裂")
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeFreezeChainBroken,
			"冻结日志哈希链断裂：冻结状态不可判定: "+err.Error())
	case errors.Is(err, champion.ErrFreezeStoreMissing):
		h.logger.Error().Err(err).Msg("冻结日志不可读")
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeFreezeStoreUnavailable,
			"冻结日志不可读：冻结状态不可判定: "+err.Error())
	default:
		h.logger.Error().Err(err).Msg("冻结日志不自洽")
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeFreezeStateUndecidable,
			"冻结日志不自洽（无审计解冻/顺序错误）：冻结状态不可判定: "+err.Error())
	}
}

// strategyStage 回答「某策略当前阶段是什么」。
func (h *ChampionHandler) strategyStage(c *gin.Context) {
	strategyID, ok := championStrategyParam(c)
	if !ok {
		return
	}
	if h.stages == nil {
		h.failStageLookup(c, errors.New("阶段来源未接线（阶段归 strategy 登记面，core 不发明第二份状态）"))
		return
	}
	snapshot, err := h.stages.Snapshot(c.Request.Context(), strategyID, championRunParam(c))
	if err != nil {
		h.failStageLookup(c, err)
		return
	}
	if strings.TrimSpace(string(snapshot.Stage)) == "" {
		h.failStageLookup(c, fmt.Errorf("%w: 登记面没有给出该策略的阶段", ErrChampionStageUnmapped))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"strategy_id": strategyID,
		"stage":       snapshot.Stage,
		"source":      "registry",
	})
}

// strategyTransition 回答「从当前阶段到目标阶段允不允许、为什么」。
func (h *ChampionHandler) strategyTransition(c *gin.Context) {
	strategyID, ok := championStrategyParam(c)
	if !ok {
		return
	}
	if h.stages == nil {
		h.failStageLookup(c, errors.New("阶段来源未接线（阶段归 strategy 登记面，core 不发明第二份状态）"))
		return
	}
	snapshot, err := h.stages.Snapshot(c.Request.Context(), strategyID, championRunParam(c))
	if err != nil {
		h.failStageLookup(c, err)
		return
	}

	// 读不到证据 ⇒ 503，且逐类说明读不到什么。
	//
	// 为什么不允许在这里继续判定：`unavailable` 是「这次读不到」，不是「账本
	// 说没有」。折算成 absent 会让闸门以「缺证据」拒绝——把一次平台故障写成
	// 对方没做，治理面据此补做或拒晋级，两种处置都建立在假事实上。
	if unavailable := unavailableEvidenceClasses(snapshot.EvidenceClasses); len(unavailable) > 0 {
		h.logger.Warn().
			Str("strategy_id", strategyID).
			Strs("classes", unavailable).
			Msg("证据读不到：不给出晋级判定")
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"strategy_id": strategyID,
			"code":        championCodeEvidenceUnavailable,
			"error": "证据读不到：" + strings.Join(unavailable, "、") +
				"（读不到 ≠ 没有证据：不据此判定，更不放行）",
			"evidence": championEvidenceView(snapshot.EvidenceClasses),
		})
		return
	}

	request := snapshot.Evidence
	request.StrategyID = strategyID
	request.From = snapshot.Stage
	request.To = champion.Stage(strings.TrimSpace(c.Param("to")))
	decision := h.gate.Evaluate(request)
	if hasChampionRejection(decision, champion.RejectInvalidStage) {
		httpserver.FailCode(c, http.StatusBadRequest, championCodeInvalidStage,
			"目标阶段不在阶段表内（draft / shadow / production）")
		return
	}

	missing := decision.Missing
	if missing == nil {
		missing = []string{}
	}
	rejections := make([]championRejectionView, 0, len(decision.Rejections))
	for _, rejection := range decision.Rejections {
		rejections = append(rejections, championRejectionView{Code: rejection.Code, Detail: rejection.Detail})
	}
	c.JSON(http.StatusOK, gin.H{
		"strategy_id": strategyID,
		"from":        decision.From,
		"to":          decision.To,
		"direction":   decision.Direction,
		"allowed":     decision.Allowed,
		"missing":     missing,
		"rejections":  rejections,
		"evidence":    championEvidenceView(snapshot.EvidenceClasses),
	})
}

// championRunParam 取候选 run 坐标（可选）。空值不报 400：它有自己的语义
// （「未给出坐标 ⇒ 读不到」），由 Snapshot 写成 unavailable 并说明。
func championRunParam(c *gin.Context) string {
	return strings.TrimSpace(c.Query("run_id"))
}

// championEvidenceView 把逐类结论归一成稳定形状（空切片而不是 null）。
func championEvidenceView(classes []championEvidenceClass) []championEvidenceClass {
	if classes == nil {
		return []championEvidenceClass{}
	}
	return classes
}

// championStrategyParam 取并校验策略身份参数。
func championStrategyParam(c *gin.Context) (string, bool) {
	strategyID := strings.TrimSpace(c.Param("strategy"))
	if strategyID == "" {
		httpserver.FailCode(c, http.StatusBadRequest, championCodeInvalidRequest, "缺少策略身份 strategy")
		return "", false
	}
	return strategyID, true
}

// failStageLookup 把阶段读面的三类失败翻成**互不相似**的响应。
//
// 「未登记」（404）、「登记存在但投不出阶段」（503 + stage_unavailable）、
// 「账本不可读」（503 + stage_source_unavailable）是三种不同的事实，任何
// 一种都不得折算成 draft 或空阶段。
func (h *ChampionHandler) failStageLookup(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrChampionStageNotRegistered):
		httpserver.FailCode(c, http.StatusNotFound, championCodeStageNotFound,
			"策略未登记：账本里没有这条登记（未登记 ≠ draft）:"+err.Error())
	case errors.Is(err, ErrChampionStageUnmapped):
		h.logger.Warn().Err(err).Msg("登记存在但阶段不可投影")
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeStageUnmapped,
			"登记存在但没有可投影的阶段（未映射 ≠ draft）:"+err.Error())
	default:
		h.logger.Error().Err(err).Msg("读阶段账本失败")
		httpserver.FailCode(c, http.StatusServiceUnavailable, championCodeStageSourceUnavailable,
			"阶段来源不可读："+err.Error())
	}
}

// hasChampionRejection 报告决策里是否含指定拒绝码。
func hasChampionRejection(decision champion.StageDecision, code string) bool {
	for _, rejection := range decision.Rejections {
		if rejection.Code == code {
			return true
		}
	}
	return false
}

package main

// revalidation.go —— POST /api/paper/revalidation-sources（V3 M3c T13 core 腿）。
//
// 设计：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.3（Trigger 形状）、
// §6（三态 fail-closed）、§8.4、裁决 D-5（触发只产事件，不自动改状态）；
// 本仓工单 `docs/TASKS.md` → `CORE-V3-M3C-REVALIDATION-SOURCES`。
//
// ─── wire（跨仓冻结，不扩不改）─────────────────────────────────────
//
//	POST /api/paper/revalidation-sources
//	body {"definition_hash":"<64 hex>", "observed_at":"<RFC3339 UTC 秒级 Z>",   // observed_at 可缺省
//	      "baseline": {dataset_snapshot_hash, label_version, execution_semantics_hash,
//	                   cost_model_ref, engine_version, contracts_version,
//	                   last_activity_at, dormant_after_days}}              // 全部可缺省
//	200 = {definition_hash, observed_at, sources[8]}                        // 顺序固定
//
// **只读语义**：本端点不落任何表、不调 `SavePaperEquity` / 不推进日循环 / 不跑迁移；
// 它只做两件读操作 —— `quant.run_provenance` 最新一行的 `dataset_snapshot_hash`
// 与 `quant.paper_equity` 的最新活动水位 —— 其余观测来自**本构建的常量**
// （编译进去的因子定义目录、构建信息里的版本）。写面仍只有 `/api/paper/run-day`。
//
// ─── 八类的实际落地（哪几类是本仓真观测、哪几类如实 unavailable）────────
//
//	snapshot_changed           真观测：quant.run_provenance 最新一行的 dataset_snapshot_hash
//	label_changed              真观测：pkg/domain.BuiltinFactorDefinitions 的目录指纹
//	                           （名称 + 内容派生 VersionHash，按名升序；同输入同输出）
//	definition_changed         固定 unavailable：定义身份归 tellurion-strategy
//	execution_semantics_changed 固定 unavailable：core 不持久化 run 的 shadow_spec_hash
//	                           （口径锁经 sink 交 orchestration，本仓只算不留）
//	drift_detected             固定 unavailable：本仓无按定义的滚动指标序列
//	                           （pkg/strategy/monitor 的检测器需要样本序列，端点形状不携带）
//	cost_capacity_invalid      固定 unavailable：成本/容量口径随 ForwardPaper spec 下发
//	                           （spec.cost_model_ref），core 无全局成本容量 registry
//	dependency_upgraded        真观测：构建期 engine 版本标签 + 构建信息里的 contracts 版本
//	dormant_restart            真观测：baseline.last_activity_at 与 observed_at 的间隔
//	                           > dormant_after_days ⇒ fired；活动水位作可复核坐标
//
// 比较全部是机械的（字符串 / 版本不等、活动间隔超阈值）。阈值与 baseline 归
// orchestration 配置：本仓不定义「多少算漂移 / 多少算休眠」。

import (
	"context"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/revalidation"
	"tellurion/pkg/storage"
)

// maxRevalidationBody 是 body 上限（一个对象最多几百字节；给足余量后拒超大输入）。
const maxRevalidationBody = 1 << 20

// ProvenanceSource 是「最近一次 run 的数据集身份」的只读取数口
// （生产 = *storage.PostgresStore，读 quant.run_provenance）。
type ProvenanceSource interface {
	GetLatestRunProvenance(ctx context.Context) (*storage.RunProvenanceRecord, error)
}

// ActivitySource 是本仓 paper 活动水位的只读取数口
// （生产 = *storage.PostgresStore，读 quant.paper_equity）。
type ActivitySource interface {
	LatestPaperActivity(ctx context.Context) (string, time.Time, error)
}

// registerRevalidationRoute 在 /api/paper 下挂只读端点（鉴权姿态与 run-day 一致）。
func registerRevalidationRoute(api *gin.RouterGroup, deps *RunnerDeps) {
	api.POST("/revalidation-sources", func(c *gin.Context) {
		handleRevalidationSources(c, deps)
	})
}

// handleRevalidationSources 是只读端点的 HTTP 入口。
func handleRevalidationSources(c *gin.Context, deps *RunnerDeps) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRevalidationBody))
	if err != nil {
		respondError(c, http.StatusBadRequest, codeInvalidParams, "body 读取失败："+err.Error())
		return
	}
	req, err := revalidation.ParseRequest(body)
	if err != nil {
		respondError(c, http.StatusBadRequest, codeInvalidParams, err.Error())
		return
	}
	observedAt, err := req.ObservedAtOrDefault(time.Now())
	if err != nil {
		respondError(c, http.StatusBadRequest, codeInvalidParams, err.Error())
		return
	}
	c.JSON(http.StatusOK, revalidation.Build(req, observedAt, gatherObservations(c.Request.Context(), deps)))
}

// gatherObservations 采集本仓这一次能给出的七类观测（definition_changed 归 strategy，
// 由纯计算包固定 unavailable）。
func gatherObservations(ctx context.Context, deps *RunnerDeps) revalidation.Observations {
	return revalidation.Observations{
		DatasetSnapshot:    observeDatasetSnapshot(ctx, deps),
		LabelVersion:       observeLabelCatalog(),
		ExecutionSemantics: observeExecutionSemantics(),
		CostCapacity:       observeCostCapacity(),
		Drift:              observeDrift(deps),
		Dependencies:       observeDependencies(),
		LastActivity:       observeLastActivity(ctx, deps),
	}
}

// observeDatasetSnapshot 读本仓最近一次登记的 run provenance 的数据集身份。
func observeDatasetSnapshot(ctx context.Context, deps *RunnerDeps) revalidation.Observation {
	if deps == nil || deps.Provenance == nil {
		return revalidation.Unavailable("本服务未接线 run provenance 读口（quant.run_provenance），数据集快照身份不可观测")
	}
	rec, err := deps.Provenance.GetLatestRunProvenance(ctx)
	if err != nil {
		logRevalidationReadFailure(deps, err, "dataset_snapshot")
		return revalidation.Unavailable("读 quant.run_provenance 失败：" + err.Error())
	}
	if rec == nil || strings.TrimSpace(rec.DatasetSnapshotHash) == "" {
		return revalidation.Unavailable("quant.run_provenance 里没有可用的 dataset_snapshot_hash（尚无登记行或登记为空）")
	}
	return revalidation.NewObservation(rec.DatasetSnapshotHash,
		"marketdata://dataset_snapshot/"+rec.DatasetSnapshotHash)
}

// observeLabelCatalog 用编译进来的因子定义目录当「标签版本」（名称 + 内容派生指纹）。
func observeLabelCatalog() revalidation.Observation {
	definitions := domain.BuiltinFactorDefinitions
	if len(definitions) == 0 {
		return revalidation.Unavailable("本构建没有内置因子定义目录（标签版本无可观测值）")
	}
	entries := make([][2]string, 0, len(definitions))
	for _, definition := range definitions {
		entries = append(entries, [2]string{string(definition.Name), definition.VersionHash()})
	}
	hash, err := revalidation.LabelCatalogHash(entries)
	if err != nil {
		return revalidation.Unavailable("因子定义目录指纹无法派生：" + err.Error())
	}
	return revalidation.NewObservation(hash, "label://factor_definitions/"+hash)
}

// observeExecutionSemantics 如实登记「本仓不持有 run 的口径锁档」。
func observeExecutionSemantics() revalidation.Observation {
	return revalidation.Unavailable("core 不持久化 run 的 shadow_spec_hash" +
		"（pkg/backtest 的口径锁经 ShadowSpecSink 交 orchestration，本仓只算不留）；" +
		"本端点入参也不含 run 口径 ⇒ 无法复算 baseline.execution_semantics_hash")
}

// observeCostCapacity 如实登记「成本 / 容量口径随 spec 下发，本仓没有 registry」。
func observeCostCapacity() revalidation.Observation {
	return revalidation.Unavailable("成本/容量口径随 ForwardPaper spec 下发（spec.cost_model_ref），" +
		"core 没有全局成本容量 registry，也无 pkg/marketimpact 的参数登记面 ⇒ " +
		"无法复算 baseline.cost_model_ref")
}

// observeDrift 如实登记「没有按定义的滚动指标序列」。
func observeDrift(deps *RunnerDeps) revalidation.Observation {
	if deps != nil {
		logRevalidationUnavailable(deps, "drift_detected")
	}
	return revalidation.Unavailable("本仓无按定义的滚动指标序列（pkg/strategy/monitor 的漂移检测器需要样本序列，" +
		"本端点形状不携带序列）⇒ 原始漂移观测不可得；阈值亦归 orchestration")
}

// observeDependencies 读构建期的引擎版本标签与构建信息里的 contracts 版本。
func observeDependencies() revalidation.DependencyObservation {
	engineVersion, engineSource := backtest.EngineVersionStamp()
	contractsVersion := moduleVersion(contractsModulePath)
	if strings.TrimSpace(contractsVersion) == "" || contractsVersion == unknownModuleVersion {
		return revalidation.DependencyObservation{
			EngineVersion: engineVersion,
			Reason: "构建信息里没有 " + contractsModulePath + " 的版本（无法证明契约版本，" +
				"不拿 unknown 去比 baseline）",
		}
	}
	ref := "engine://version/" + engineVersion + "?source=" + engineSource +
		"&contracts=" + contractsVersion
	return revalidation.DependencyObservation{
		EngineVersion:    engineVersion,
		ContractsVersion: contractsVersion,
		Ref:              ref,
	}
}

// observeLastActivity 读本仓最近一次 paper 日循环推进的水位。
func observeLastActivity(ctx context.Context, deps *RunnerDeps) revalidation.ActivityObservation {
	if deps == nil || deps.Activity == nil {
		return revalidation.ActivityObservation{
			Reason: "本服务未接线 paper 活动读口（quant.paper_equity），休眠后重启不可判",
		}
	}
	paperID, at, err := deps.Activity.LatestPaperActivity(ctx)
	if err != nil {
		if err == storage.ErrPaperActivityNotFound {
			return revalidation.ActivityObservation{
				Reason: "quant.paper_equity 没有任何推进记录（本仓看不到 paper 活动）",
			}
		}
		logRevalidationReadFailure(deps, err, "paper_activity")
		return revalidation.ActivityObservation{Reason: "读 quant.paper_equity 活动水位失败：" + err.Error()}
	}
	return revalidation.ActivityObservation{
		PaperID: paperID,
		At:      at.UTC(),
		Ref:     "core://paper/" + paperID + "/activity@" + at.UTC().Format(time.RFC3339),
	}
}

// contractsModulePath 是跨仓契约模块的 module path（版本必须来自构建实况）。
const contractsModulePath = "github.com/ruoxizhnya/tellurion-contracts"

// unknownModuleVersion 是 debug.ReadBuildInfo 取不到版本时的显式标记。
const unknownModuleVersion = "unknown"

// moduleVersion 从构建信息取某个依赖模块的版本；取不到返回 "unknown"。
func moduleVersion(path string) string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return unknownModuleVersion
	}
	for _, dep := range info.Deps {
		if dep == nil || dep.Path != path {
			continue
		}
		if dep.Replace != nil && dep.Replace.Version != "" {
			return dep.Replace.Version
		}
		if dep.Version == "" {
			return unknownModuleVersion
		}
		return dep.Version
	}
	return unknownModuleVersion
}

// logRevalidationReadFailure 记录读失败（失败不升级成 5xx：三态里它是 unavailable）。
func logRevalidationReadFailure(deps *RunnerDeps, err error, source string) {
	if deps == nil {
		return
	}
	deps.Logger.Error().Err(err).Str("source", source).Msg("revalidation-sources: 观测源读失败（如实 unavailable）")
}

// logRevalidationUnavailable 记录一个如实登记为 unavailable 的源（运维可见的缺口）。
func logRevalidationUnavailable(deps *RunnerDeps, source string) {
	if deps == nil {
		return
	}
	deps.Logger.Debug().Str("source", source).Msg("revalidation-sources: 本仓无该源（如实 unavailable）")
}

// 编译期守卫：生产 store 必须同时满足两个只读取数口。
var (
	_ ProvenanceSource = (*storage.PostgresStore)(nil)
	_ ActivitySource   = (*storage.PostgresStore)(nil)
)

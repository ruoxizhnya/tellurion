package orchestrationworker

// 执行与结果落库：worker 只做三件事——经 EngineRunner 跑一条请求、把结果写进
// core 的结果面 `run.backtest_results`、给出一个可回传给编排侧的结果指针。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/shadow"

	"tellurion/pkg/backtest"
	"tellurion/pkg/persistence"
)

// RunnerResolver 按内核名解析执行器（生产实现 = contracts.EngineRegistry.Resolve）。
type RunnerResolver func(kernel string) (contracts.EngineRunner, error)

// ResultSink 把一次成功执行的结果落进 core 的持久面。
//
// 它必须与 `GET /api/backtest/{id}` / provenance 的读面同源：结果落不下去
// 就不能把 run 报成 completed（analytics 会按 run_id 去读每个子结果）。
type ResultSink interface {
	Save(ctx context.Context, resp *contracts.BacktestResponse) error
}

// Outcome 是执行结论（编排侧要的四个值）。
type Outcome struct {
	ResultStatus string // completed / invalid / failed
	ResultURI    string // 结果指针；failed 时为空
	Error        string // failed 时的原因
	// ShadowSpec 是本 run 的口径锁档（V-25.P2）：由引擎在 run 启动时用**实际
	// 生效值**锁出，随完成上报带给编排侧落 `kind=shadow_spec` 证据。
	// nil = 本次执行没有产出锁档（非回测内核 / 引擎未走 provenance 路径）。
	ShadowSpec *shadow.Spec
}

// ArtifactPublisher 是 run 终态后的产物发布钩子（QT-78）。
//
// 产物缺失只影响分析面（消费侧 fail-closed），不改变 run 的完成结论；实现方
// 自身负责 fail-closed 与日志。
type ArtifactPublisher interface {
	Publish(ctx context.Context, resp *contracts.BacktestResponse) error
}

// Executor 用 core 的引擎执行 RunSpec。
type Executor struct {
	RunnerFor RunnerResolver
	Sink      ResultSink
	Timeout   time.Duration
	Publisher ArtifactPublisher
	// Face 是结果面的直接写口，只用于**失败留痕**（Sink 只接
	// completed / invalid 的载荷）。见 recordFailure。
	Face ResultFaceStore
	// StrategyResolve 在真正执行前校验 strategy_ref（QT-32 K11）：非空引用必须
	// 过资产服务的 promoted + 审批留痕闸门，并返回取件所需的载体规格。返回的
	// identity 放进 ctx，供引擎的 provenance 记录资产服务签发的两个 hash。
	// nil + 非空引用 = 拒绝（fail-closed）；内置策略路径不解析、不联网。
	StrategyResolve func(ctx context.Context, rawRef string) (*backtest.StrategyAssetIdentity, AssetSpec, error)
	// ArtifactFetcher 在过闸后取回 wasm 制品（CORE-AI-GEN-WASM-CARRIER C4 的
	// run 作用域注入）。非 wasm 载体应返回 (nil, nil)。需要制品而未装配本字段
	// = 拒绝（fail-closed），不允许「过闸就算跑」。
	ArtifactFetcher func(ctx context.Context, id backtest.StrategyAssetIdentity, spec AssetSpec) (*backtest.WASMArtifact, error)
	Log             zerolog.Logger
}

// strategyAssetCarrierWASM 是唯一需要 worker 取回字节的载体（与资产服务
// 的 carrier 枚举一致；dsl/builtin 由运行时按名字解析，没有制品）。
const strategyAssetCarrierWASM = "wasm"

// AssetSpec 是取件所需的 resolve 视图。
//
// 单独定义而不是 import `cmd/analysis/wiring`：执行器住在 internal，不能反向
// 依赖 cmd 层；字段与 wiring.StrategyAssetResolution 的取件子集一一对应，
// 由装配方（cmd/worker）负责搬运。
type AssetSpec struct {
	Carrier    string
	ABIVersion string
	Scope      string
	Toolchain  string
	SizeBytes  int64
}

// —— V-40.P3 执行期口径核对（I-V40.P3）——
//
// 创建期（POST /api/backtest）已用 `enforceLockedParams` 比过一次；但异步车道的
// 执行在 worker 进程，声明值随 run_spec 下发，执行前必须再核一次——否则
// 「锁了，但 worker 用了别的口径」仍会产出一条看着正常的产物。
//
// 本核对只信引擎的实际读口（EffectiveCostCaliber / EffectiveSeed），不信请求原文：
//   - 成本（佣金/滑点）声明了就必须与实际相等，否则**拒跑**（与创建期同语义）；
//   - seed 声明了但引擎实际不同 ⇒ 如实记 unverifiable（引擎无随机路径，seed 只进
//     provenance / run_spec_hash），**不**冒充 verified。

type costCaliberReader interface {
	EffectiveCostCaliber() (slippageRate, commissionRate float64)
}

type seedReader interface {
	EffectiveSeed() int64
}

// rateTolerance 与创建期 lockedRateTolerance 同口径（吸收浮点末位差异）。
const rateTolerance = 1e-12

type caliberCtxKey struct{}

// WithLockedCaliber 把 run_spec 声明的锁定口径放进 ctx，供 Execute 执行前核对。
func WithLockedCaliber(ctx context.Context, c LockedCaliber) context.Context {
	return context.WithValue(ctx, caliberCtxKey{}, c)
}

func lockedCaliberFrom(ctx context.Context) (LockedCaliber, bool) {
	c, ok := ctx.Value(caliberCtxKey{}).(LockedCaliber)
	return c, ok
}

type verificationCtxKey struct{}

// withResultVerification 把本次执行得出的 locked_params_verification 交给结果面写口。
func withResultVerification(ctx context.Context, v string) context.Context {
	return context.WithValue(ctx, verificationCtxKey{}, v)
}

// resultVerificationFrom 取成功执行的三态结论，缺省 unverifiable（不冒充 verified）。
func resultVerificationFrom(ctx context.Context) string {
	if v, ok := ctx.Value(verificationCtxKey{}).(string); ok && v != "" {
		return v
	}
	return persistence.LockedParamsUnverifiable
}

// verifyLockedCaliber 在 RunBacktest 之前核对锁定口径。
//
// 返回 (verification, refusalMsg)：refusalMsg 非空 ⇒ 必须拒跑（不进入引擎、不落产物）。
func verifyLockedCaliber(runner contracts.EngineRunner, expected LockedCaliber) (string, string) {
	if !expected.AnyCost() && !expected.HasSeed {
		return persistence.LockedParamsUnverifiable, ""
	}
	verification := persistence.LockedParamsUnverifiable
	if expected.AnyCost() {
		reader, ok := runner.(costCaliberReader)
		if !ok {
			// 执行器不暴露实际口径：如实 unverifiable（不把「读不到」当「相等」）。
			return persistence.LockedParamsUnverifiable, ""
		}
		actualSlippage, actualCommission := reader.EffectiveCostCaliber()
		var drift []string
		if expected.HasSlippage && math.Abs(expected.SlippageRate-actualSlippage) > rateTolerance {
			drift = append(drift, fmt.Sprintf("slippage_rate locked=%g actual=%g", expected.SlippageRate, actualSlippage))
		}
		if expected.HasCommission && math.Abs(expected.CommissionRate-actualCommission) > rateTolerance {
			drift = append(drift, fmt.Sprintf("commission_rate locked=%g actual=%g", expected.CommissionRate, actualCommission))
		}
		if len(drift) > 0 {
			return "", "locked_params_drift: run spec froze " + strings.Join(drift, "; ") +
				" — the worker refuses to run a caliber that differs from the frozen protocol"
		}
		verification = persistence.LockedParamsVerified
	}
	if expected.HasSeed {
		if reader, ok := runner.(seedReader); ok && reader.EffectiveSeed() != expected.Seed {
			// 引擎无随机路径，seed 只进 provenance / hash ⇒ 不冒充 verified。
			verification = persistence.LockedParamsUnverifiable
		}
	}
	return verification, ""
}

// Execute 执行一条请求。引擎错误、结果落库失败、未知状态一律折成 failed——
// worker 不把失败伪装成 completed（那会让父汇总与 analytics 都拿到假结论）。
//
// 返回 error 只表示「worker 自身没能完成这次执行」（如 context 取消），
// 与业务失败（Outcome.ResultStatus == failed）分开。
func (e *Executor) Execute(ctx context.Context, req contracts.BacktestRequest) (Outcome, error) {
	if e.RunnerFor == nil {
		return Outcome{}, fmt.Errorf("orchestrationworker: no runner resolver configured")
	}
	if e.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, e.Timeout)
		defer cancel()
	}

	// QT-32 K11：非空 strategy_ref 必须先过资产服务的 promote 闸门。拒绝
	// 折成 failed（与内核未注册同一条路），不进入引擎、不落结果。
	if strings.TrimSpace(req.StrategyRef) != "" {
		if e.StrategyResolve == nil {
			msg := "strategy_ref requires the strategy asset gate, but this worker has none configured"
			e.recordFailure(ctx, req.RunID, msg)
			return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
		}
		identity, spec, gateErr := e.StrategyResolve(ctx, req.StrategyRef)
		if gateErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return Outcome{}, ctxErr
			}
			msg := "strategy asset gate: " + gateErr.Error()
			e.recordFailure(ctx, req.RunID, msg)
			return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
		}
		if identity != nil {
			e.Log.Info().
				Str("run_id", req.RunID).
				Str("strategy_id", identity.StrategyID).
				Str("version_hash", identity.VersionHash).
				Str("artifact_hash", identity.ArtifactHash).
				Msg("strategy_ref passed the asset promote gate")
			ctx = backtest.WithStrategyAssetIdentity(ctx, *identity)

			// C4/C6：wasm 载体在过闸后取回字节，按 run 作用域注入 ctx。
			// 与 HTTP 入口同口径 —— 异步车道不能只过闸不取件，否则带
			// strategy_ref 的 run 会拿不到制品却「看起来跑完了」。
			if spec.Carrier == strategyAssetCarrierWASM {
				if e.ArtifactFetcher == nil {
					msg := "strategy_ref resolves to a wasm artifact, but this worker has no artifact fetcher configured"
					e.recordFailure(ctx, req.RunID, msg)
					return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
				}
				artifact, fetchErr := e.ArtifactFetcher(ctx, *identity, spec)
				if fetchErr != nil {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return Outcome{}, ctxErr
					}
					msg := "strategy artifact fetch: " + fetchErr.Error()
					e.recordFailure(ctx, req.RunID, msg)
					return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
				}
				if artifact != nil {
					// Name 必须等于本次请求的策略名：引擎入口会再校验一次，
					// 名字不符的制品不会被悄悄拿去跑另一个策略。
					artifact.Name = req.Strategy
					ctx = backtest.WithWASMArtifact(ctx, *artifact)
					e.Log.Info().
						Str("run_id", req.RunID).
						Str("artifact_hash", identity.ArtifactHash).
						Str("abi_version", spec.ABIVersion).
						Str("scope", spec.Scope).
						Str("toolchain", spec.Toolchain).
						Int("artifact_bytes", len(artifact.Bytes)).
						Msg("wasm artifact fetched and bound to this run")
				}
			}
		}
	}

	runner, err := e.RunnerFor(req.EffectiveKernel())
	if err != nil {
		msg := fmt.Sprintf("kernel %q: %v", req.EffectiveKernel(), err)
		e.recordFailure(ctx, req.RunID, msg)
		return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
	}

	// V-25.P2：引擎在 run 启动时把口径锁档交回这里（同一份生效值，不是请求原文）。
	// 没有锁档的实现（非回测内核）保持 nil —— 编排侧只在影子对照收单时要求它，
	// 普通 run 不为「没有锁档」而失败。
	var lockedShadow *shadow.Spec
	ctx = backtest.WithShadowSpecSink(ctx, func(s shadow.Spec) {
		locked := s
		lockedShadow = &locked
	})

	// V-40.P3：执行前核对锁定口径（成本不等 ⇒ 拒跑；seed 分歧如实 unverifiable）。
	if expected, ok := lockedCaliberFrom(ctx); ok {
		verification, refusal := verifyLockedCaliber(runner, expected)
		if refusal != "" {
			e.recordFailure(ctx, req.RunID, refusal)
			return Outcome{ResultStatus: string(contracts.StatusFailed), Error: refusal}, nil
		}
		ctx = withResultVerification(ctx, verification)
	}

	resp, err := runner.RunBacktest(ctx, req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Outcome{}, ctxErr
		}
		e.recordFailure(ctx, req.RunID, err.Error())
		return Outcome{ResultStatus: string(contracts.StatusFailed), Error: err.Error()}, nil
	}
	if resp == nil {
		e.recordFailure(ctx, req.RunID, "engine returned no response")
		return Outcome{ResultStatus: string(contracts.StatusFailed), Error: "engine returned no response"}, nil
	}
	if resp.Status == contracts.StatusFailed {
		msg := resp.Error
		if msg == "" {
			msg = "engine returned status=failed without an error message"
		}
		e.recordFailure(ctx, resp.ID, msg)
		return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
	}
	if resp.Status != contracts.StatusCompleted && resp.Status != contracts.StatusInvalid {
		msg := fmt.Sprintf("engine returned unknown status %q", resp.Status)
		e.recordFailure(ctx, resp.ID, msg)
		return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
	}
	if e.Sink != nil {
		if err := e.Sink.Save(ctx, resp); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return Outcome{}, ctxErr
			}
			msg := fmt.Sprintf("persist result %s: %v", resp.ID, err)
			e.recordFailure(ctx, resp.ID, msg)
			return Outcome{ResultStatus: string(contracts.StatusFailed), Error: msg}, nil
		}
	}
	// 产物发布在结果落库之后：结果先可用，分析产物缺失只降级分析面。
	if e.Publisher != nil {
		if err := e.Publisher.Publish(ctx, resp); err != nil {
			e.Log.Warn().Str("run_id", resp.ID).Err(err).Msg("analysis artifact publish failed")
		}
	}
	return Outcome{
		ResultStatus: resp.Status,
		ResultURI:    ResultURI(resp.ID),
		ShadowSpec:   lockedShadow,
	}, nil
}

// recordFailure 把业务失败写进结果面的 failed 行（无载荷，error_message 由
// 结果面记录；核心结论轴只区分三值，不存失败原因全文）。
//
// 为什么失败也要留痕：core 的 provenance 三态判据是结果面的 result_status
// ——「无结果行」= 未收尾（409），「failed」= 跑过但没留痕（404）。不写这一行，
// 失败的 run 在 core 侧会永远看起来还在跑。
//
// 不写的两种情况：Face 未装配（装配错误，不制造第二条真相）、runID 为空
// （无法归因）。worker 自身的 abort（ctx 取消 / 租约丢失）**不调用**本函数：
// 那种 run 会由编排侧重排，写 failed 会把可重试的中断钉成终态。
func (e *Executor) recordFailure(ctx context.Context, runID, msg string) {
	if e.Face == nil || strings.TrimSpace(runID) == "" {
		return
	}
	if err := e.Face.SaveBacktestResult(ctx, runID, string(contracts.StatusFailed), nil,
		persistence.LockedParamsUnverifiable, persistence.CurrentGateOrderIdentity()); err != nil {
		e.Log.Warn().Str("run_id", runID).Err(err).
			Msg("failed result row not written; this run's provenance will read as not-ready")
	}
}

// ResultURI 是回传给编排侧的结果指针。形状是 core 自己的（编排侧只存不解释）；
// 读方按 run_id 走 core 的 `/api/backtest/{id}`，不解析这个串。
func ResultURI(backtestID string) string {
	return "backtest:" + backtestID
}

// ResultFaceStore 是 core 结果面（`run.backtest_results`）的最小写面。
//
// 分工（`SVC-ORCH-G3`）：任务面归 orchestration 的 `run.backtest_jobs`，
// 结果面归 core、单一写者是 worker。接口用原始类型表达，不把 storage 的
// 数据结构带进执行器契约。
type ResultFaceStore interface {
	// SaveBacktestResult 写结果面。lockedParamsVerification 是必填表态，见
	// job.ResultFaceWriter 的同名参数 —— worker 只可能是异步车道，所以这里
	// 恒传 persistence.LockedParamsUnverifiable。gateOrder 是这条结论实际
	// 用到的闸门顺序身份（V-42.P4）：执行在本进程，身份就是当前实现。
	SaveBacktestResult(ctx context.Context, runID, resultStatus string, result []byte, lockedParamsVerification string, gateOrder persistence.GateOrderIdentity) error
}

// ResultStoreSink 把 completed / invalid 的载荷写进 core 的结果面。
//
// 结果面（run.backtest_results）是唯一真相：core 的任务面遗留表
// backtest_jobs 已退役（Migration 065 DROP TABLE），worker 也不再有第二条
// 写路径。失败结论走 Executor.recordFailure（无载荷的 failed 行）。
type ResultStoreSink struct {
	Store ResultFaceStore
}

// Save 见 ResultSink。本 sink 只接受 completed / invalid（failed 无载荷，
// 由 Executor.recordFailure 直写）。
func (s *ResultStoreSink) Save(ctx context.Context, resp *contracts.BacktestResponse) error {
	if s.Store == nil {
		return fmt.Errorf("orchestrationworker: no result face store configured")
	}
	if resp == nil {
		return fmt.Errorf("orchestrationworker: nil response")
	}
	if strings.TrimSpace(resp.ID) == "" {
		return fmt.Errorf("orchestrationworker: response has an empty id")
	}
	if resp.Status != contracts.StatusCompleted && resp.Status != contracts.StatusInvalid {
		return fmt.Errorf("orchestrationworker: result face only accepts completed/invalid, got %q", resp.Status)
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal result: %w", err)
	}
	if err := s.Store.SaveBacktestResult(ctx, resp.ID, resp.Status, raw,
		resultVerificationFrom(ctx), persistence.CurrentGateOrderIdentity()); err != nil {
		return fmt.Errorf("write result face: %w", err)
	}
	return nil
}

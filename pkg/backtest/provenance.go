package backtest

// QT-63 · run 留痕的写入路径。
//
// 定义在 pkg/backtest/contracts/provenance.go（QT-03 冻结），表在
// quant.run_provenance（行形状 = persistence.RunProvenanceRecord）。本文件只负责一件事：
// **把一次真实 run 的输入身份算出来、落一次**。
//
// 三条纪律：
//   - hash 分量取**生效值**，不取请求里的原始字串（N6-5）：FillTiming 走
//     ResolveFillTiming、Kernel 走 EffectiveKernel、费率走 WithDefaults 之后的
//     config —— 否则「跑的是 A、记的是 B」。
//   - 只在日循环前落一次。「输入身份」与这次跑成没跑成无关；失败/无效 run
//     同样留痕（status 的权威是编排的 run.backtest_jobs 与结果面
//     run.backtest_results，见 QT-63 ④）。
//   - 没有 sink（无库 / 纯内存测试）时整段是 no-op —— 既有测试路径零变化；
//     有 sink 时写不进去 = run 失败，不留「跑完了但没有身份」的结果。

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"tellurion/pkg/domain"
	"tellurion/pkg/feature"
	"tellurion/pkg/persistence"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
)

// RunProvenanceWriter 是 quant.run_provenance 的写入端口。
//
// 生产实现随 `Storage` 端口注入（PG store 的结构化满足由装配层自证）；
// 测试 / 非 PG 后端经 WithRunProvenanceWriter 注入替身。
type RunProvenanceWriter interface {
	SaveRunProvenance(ctx context.Context, rec *persistence.RunProvenanceRecord) error
}

// RiskRulesProvider 是 risk 仓规则快照 hash 的取数口（QT-66 · 裁-10）。
//
// 生产实现是 `cmd/analysis/wiring` 注入的 HTTP 客户端（run 提交时调
// `POST /api/risk/resolve`）；测试注入确定性替身。core **不得**按规则文件
// 自己算 hash —— 规则版本算法与内容寻址的真相在 tellurion-risk。
type RiskRulesProvider interface {
	// ResolveRiskRulesHash 返回本次 run 生效的规则快照 hash。
	//
	// pinnedHash 非空 ⇒ 按锁定 hash 解析（不存在就失败，不回退 latest）；
	// 空串 ⇒ latest。今天 core 的 RunSpec 没有 pin 字段（QT-03 冻结面不含），
	// 引擎侧恒传空串；锁定分支的实现与测试在 HTTP provider 上。
	ResolveRiskRulesHash(ctx context.Context, pinnedHash string) (string, error)
}

// SetRiskRulesProvider 注入 risk 规则快照 hash 的取数口（QT-66 · 裁-10）。
//
// nil = 取数口未接线：此后每个要写 provenance 的 run 都会以
// ErrRiskRulesUnavailable 失败 —— 规则集身份不再允许空串（E-V44-3）。
// 装配层（cmd/analysis/wiring）在启动时调用一次。
func (e *Engine) SetRiskRulesProvider(p RiskRulesProvider) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.riskRulesProvider = p
}

// HasRiskRulesProvider 报告规则 hash 取数口是否已接线（装配自证 / 测试用）。
func (e *Engine) HasRiskRulesProvider() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.riskRulesProvider != nil
}

// risk_rules_hash 的唯一合法状态：resolved。空串不再是合法结果 —— 一份答不出
// 「这次用哪套规则」的 run 不能落库（E-V44-3）。
const riskRulesStatusResolved = "resolved"

// ErrRiskRulesUnavailable 表示「取不到本次 run 的规则快照 hash」。
//
// 未接 provider 与接了就报错/返回空串同属这一类：run = failed，错误码
// `risk_rules_unavailable`。不再有「本部署未接入 ⇒ 空串」的旁路 ——
// 空值会让「同 hash 不同结果」无声发生，也让规则集身份无法被审计。
var ErrRiskRulesUnavailable = errors.New("risk_rules_unavailable")

// riskRulesResolution 是一次 run 的规则 hash 取值结果。
type riskRulesResolution struct {
	Hash   string
	Status string
}

// resolveRiskRulesForRun 调 provider 取本次 run 的规则快照 hash。
//
// 失败口径：provider 未注入 / 报错 / 返回空串一律 ErrRiskRulesUnavailable，
// run 失败 —— 没有「空值也算成功」的分支。
func (e *Engine) resolveRiskRulesForRun(ctx context.Context) (riskRulesResolution, error) {
	e.mu.RLock()
	p := e.riskRulesProvider
	e.mu.RUnlock()

	if p == nil {
		return riskRulesResolution{}, fmt.Errorf("%w: risk rules provider is not attached — refusing to run without a content-addressed rules identity", ErrRiskRulesUnavailable)
	}

	// pin 今天恒为空：RunSpec 里还没有「锁定规则 hash」的字段（QT-03 冻结面）。
	// provider 的锁定分支已实现并有单测，接字段是未来的契约变更。
	hash, err := p.ResolveRiskRulesHash(ctx, "")
	if err != nil {
		return riskRulesResolution{}, fmt.Errorf("%w: %v", ErrRiskRulesUnavailable, err)
	}
	if strings.TrimSpace(hash) == "" {
		// 空串不是「没接入」的合法表达：静默放行会让两次 run 一个空、一个有值
		// 却都算成功，规则集身份因此不可审计。
		return riskRulesResolution{}, fmt.Errorf("%w: provider returned an empty hash", ErrRiskRulesUnavailable)
	}
	return riskRulesResolution{Hash: hash, Status: riskRulesStatusResolved}, nil
}

// 本引擎当前**固定**的执行口径。它们是常量而不是配置项：写在这里是为了让
// hash 里出现的是引擎真实的行为，而不是「目前恰好如此」的猜测。变成可配置的
// 那天，这里必须跟着改成读生效配置。
const (
	provenanceFrequency      = "1d"
	provenanceTPlus          = "t+1"
	provenancePriceLimitRule = "ashare_board_limits"

	// 复权口径：qfq 是本引擎消费的数据刻度（ohlcv_daily_qfq）。pinned 表示
	// REV-18 的区间起点基准快照生效；unpinned 表示没有锚点存储（无库 / 测试
	// fixture），此时数据刻度不受锚点约束 —— 两者必须 hash 不同。
	adjustmentBasisPinned   = "qfq+snapshot@range_start"
	adjustmentBasisUnpinned = "qfq+unpinned"
)

// provenanceSink 解析本次 run 的写入端口。
//
// 解析放在 run 时而不是构造时，选项的应用顺序就不影响结果：
// WithStore 与 WithRunProvenanceWriter / WithoutRunProvenance 谁先谁后都一样。
func (e *Engine) provenanceSink() RunProvenanceWriter {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.provenanceOff {
		return nil
	}
	if e.provWriter != nil {
		return e.provWriter
	}
	if e.store == nil {
		return nil
	}
	return e.store
}

// StrategyAssetIdentity 是回测入口过闸（QT-32 K11）后固化的资产坐标。
//
// 为什么走 context 而不是 BacktestRequest 字段：BacktestRequest 是四契约之一，
// 字段集冻结（D7）。身份只存在于「`strategy_ref` 非空且已过 promote 闸」的
// 路径上；内置 / 插件策略路径没有它，`version_hash` 由
// `resolveStrategyVersionHash` 从代码载体本身取（commit 或可执行文件摘要），
// `artifact_hash` 保持空（builtin 无独立字节码）。入口把身份放进 ctx，引擎写
// provenance 时原样记账 —— 这样 N7-5 要求的两个 hash 才落得下来。
type StrategyAssetIdentity struct {
	// RefInput 是调用方原始引用（`id` 或 `id@hash`），逐字记，不做规范化。
	RefInput     string
	StrategyID   string
	VersionHash  string
	ArtifactHash string

	// Manifest 是过闸时解析到的策略声明（V-29.P4）。
	//
	// nil = 该策略没有声明（V-29 之前的存量请求 / 内置策略）：此时
	// run_spec_hash **不写声明帧**，历史 hash 逐字节不变（ADR-047 D2）。
	// 非 nil 时由 recordRunProvenance 现算指纹再入编码 —— 这里存声明而不是
	// 存指纹，是为了让「指纹怎么算」只有 `strategy.ManifestHash` 一处实现。
	//
	// 用指针不是为了可空：`StrategyAssetIdentity` 是 ctx 里传的值，
	// 保持可比较（`==`）是既有测试与调用方的隐含契约，而声明里的切片不可比较。
	Manifest *run.StrategyManifest
}

type strategyAssetIdentityKey struct{}

// WithStrategyAssetIdentity 把过闸后的资产坐标放进 ctx。
func WithStrategyAssetIdentity(ctx context.Context, id StrategyAssetIdentity) context.Context {
	return context.WithValue(ctx, strategyAssetIdentityKey{}, id)
}

// StrategyAssetIdentityFrom 取出过闸后的资产坐标。
func StrategyAssetIdentityFrom(ctx context.Context) (StrategyAssetIdentity, bool) {
	id, ok := ctx.Value(strategyAssetIdentityKey{}).(StrategyAssetIdentity)
	return id, ok
}

// ─── V-35.P6：冷静期判据身份 ─────────────────────────────────────

// verifyCooldownIdentity 核对冷静期的**两侧**（配置值 / 实际生效值），
// 并通过时返回写进 run 身份的规范串。
//
// 为什么必须两侧：
//   - 只记配置侧 = 记「打算怎么判」，而真正决定冷却的是 run 实际装配出来的控制器；
//   - 只记生效侧 = 记「跑起来碰巧是什么」，配置写错了没人知道。
//
// 三种不一致都必须**红**，而不是降级：
//   - 只有配置侧：装配期声明了判据，本 run 却没造出控制器（典型原因：状态机窗口
//     与判据窗口不一致、判据非法）。今天这类情况会静默退回「任何一笔止损都无条件
//     冷却」——「看起来有判据、其实没有」正是这单要治的病。
//   - 只有生效侧：控制器从别处来（持久化 / 注入）而装配期没有声明，run 身份无法归因。
//   - 两侧都有但身份串不同：换了判据。
//
// 两侧都为空是**合法**的（没接判据的旧口径路径）：返回空串，RunSpecInput 不写帧，
// 历史 run_spec_hash 逐字节不变。
func verifyCooldownIdentity(configured, effective *risk.CooldownTriggerPolicy) (string, error) {
	if configured == nil && effective == nil {
		return "", nil
	}
	if configured == nil {
		return "", fmt.Errorf("run provenance: 冷静期判据只有生效侧（%s）没有配置侧 —— 判据不是装配期声明出来的，run 身份无法归因", effective.String())
	}
	if effective == nil {
		return "", fmt.Errorf("run provenance: 冷静期判据已配置（%s）但本 run 没有生效判据 —— 止损会退回「任何一笔都无条件冷却」，与声明的判据不一致", configured.String())
	}

	configuredID, err := configured.Identity()
	if err != nil {
		return "", fmt.Errorf("run provenance: 冷静期判据（配置值）不可用: %w", err)
	}
	effectiveID, err := effective.Identity()
	if err != nil {
		return "", fmt.Errorf("run provenance: 冷静期判据（实际生效值）不可用: %w", err)
	}
	if configuredID != effectiveID {
		return "", fmt.Errorf("run provenance: 冷静期判据两侧不一致 —— 配置值 %s / 实际生效值 %s", configuredID, effectiveID)
	}
	return effectiveID, nil
}

// resolveRunCooldownIdentity 取本引擎的两侧判据并核对。
//
// 生效侧取 **run 自己的**控制器（`rc.cooldownCtl.Policy()`），不是引擎上的种子：
// 种子是「装配期打算用的」，控制器才是日循环里真正判定的那个。种子与控制器之间
// 正好隔着 `NewCooldownController` 的校验，而那一步失败今天只写一条日志。
//
// rc == nil（直接调 recordRunProvenance 的夹具）⇒ 生效侧缺位：若装配期确实声明了
// 判据，那就是「无法证明生效侧」，按不一致处理（fail-closed）。
func (e *Engine) resolveRunCooldownIdentity(rc *runContext) (string, error) {
	var configured *risk.CooldownTriggerPolicy
	if p, ok := e.CooldownTriggerPolicy(); ok {
		configured = &p
	}
	var effective *risk.CooldownTriggerPolicy
	if rc != nil && rc.cooldownCtl != nil {
		p := rc.cooldownCtl.Policy()
		effective = &p
	}
	return verifyCooldownIdentity(configured, effective)
}

// recordRunProvenance 计算并写入一次 run 的输入身份。
//
// 调用点：日循环之前（tradingDays 与复权锚点都已就位）。失败 = run 失败：
// 一份查不到输入的结果，比没有结果更危险。
func (e *Engine) recordRunProvenance(
	ctx context.Context,
	state *BacktestState,
	tradingDays []time.Time,
	runUniverse []string,
	adj *adjustmentRun,
	rc *runContext,
	logger zerolog.Logger,
) error {
	// V-35.P6：冷静期判据身份**先算**。它决定「止损后该不该冷却」，而冷却发生在
	// 日循环之内 —— 必须是执行前的身份，不是结果里的注脚。这一步刻意放在 sink
	// 判定之前：判据配错的 run 不该因为「这个部署没接库」而安静地跑完。
	cooldownIdentity, err := e.resolveRunCooldownIdentity(rc)
	if err != nil {
		logger.Error().Err(err).Str("cooldown_identity_status", "rejected").
			Msg("risk cooldown identity rejected — refusing to run without an agreed trigger criteria")
		return err
	}

	sink := e.provenanceSink()
	if sink == nil {
		return nil
	}

	// QT-66：规则快照 hash 在 run 提交时取一次（裁-10）。取值失败 = run 失败：
	// 记一个空的、或者拿旧规则顶替的 hash，都会让「同 hash 不同结果」无声发生。
	// 未接 provider 也走这条失败路径 —— 空串不再有合法出口（E-V44-3）。
	riskRules, err := e.resolveRiskRulesForRun(ctx)
	if err != nil {
		logger.Error().Err(err).Str("risk_rules_status", "unavailable").
			Msg("risk rules resolve failed — refusing to run without a rules identity")
		return err
	}

	identity, hasIdentity := StrategyAssetIdentityFrom(ctx)
	var identityPtr *StrategyAssetIdentity
	if hasIdentity {
		identityPtr = &identity
	}

	// CORE-V2-P1A：数据版本号（data 侧 /datasets/resolve 回显的
	// `metadata.data_version`）。200 + 空版本不让 run 失败，只记 unregistered
	// 缺口；鉴权/网络失败则让 run 失败（CORE-V2-P1A-RESOLVE-AUTH）——
	// 见 dataset_version.go 的失败口径说明。
	//
	// as_of 取当前时刻：core 消费的是 data 现有全部历史，as_of 只用于
	// visible_at 过滤；data 侧的版本号本身**不由时钟派生**（同批数据两次
	// resolve 同值），所以「此刻可见」不会让身份随时间漂移。
	datasetIdentity, dataVersionStatus, err := e.resolveDatasetIdentityForRun(ctx, DatasetVersionRequest{
		Symbols:    runUniverse,
		Start:      state.Params.StartDate,
		End:        state.Params.EndDate,
		Frequency:  provenanceFrequency,
		Adjustment: datasetVersionAdjustment,
		AsOf:       time.Now().UTC(),
	})
	if err != nil {
		// CORE-V2-P1A-RESOLVE-AUTH：401/403 / 非 200 / 网络失败是「接线或鉴权
		// 坏了」，不是「data 没登记版本」。前者必须让 run 失败 —— 静默落成
		// unregistered 会让配错 token 的部署看起来一切正常。
		logger.Error().Err(err).
			Str("data_version_status", "unavailable").
			Msg("data version resolve failed — refusing to run without a resolvable dataset identity (auth/network failure, not a missing registration)")
		return err
	}

	// CORE-V2-P1A-DATASET-HASH-PARITY：日历指纹必须与 data 回显值一致，
	// 口径取 data 回显的裸口径。两者都失败/缺失时按各自注释降级，绝不改写
	// 另一侧的值来"凑"一个相等。
	if err := e.verifyDatasetCalendarParity(tradingDays, datasetIdentity.CalendarHash); err != nil {
		logger.Error().Err(err).Str("dataset_calendar_hash", datasetIdentity.CalendarHash).
			Msg("calendar parity check failed — refusing to run with an identity that cannot match the data side")
		return err
	}
	adjustmentBasis := e.datasetAdjustmentBasis(adj, datasetIdentity.AdjustmentBasis)

	rec, runSpecInput, err := e.buildRunProvenance(state, tradingDays, runUniverse, adj,
		riskRules.Hash, datasetIdentity.DataVersion, adjustmentBasis, cooldownIdentity, identityPtr)
	if err != nil {
		return err
	}

	// K3 权威闸（ADR-044 D1/D6）：只有当前阶段的权威引擎产物能写 run 账本。
	// k3_before 下日频引擎通过；k3_after 下日频引擎在这里被明确拒绝，
	// 而不是悄悄把产物降级成 reference（D6 禁止两套权威并行）。
	if err := e.validateRunAuthority(rec.Kernel); err != nil {
		logger.Error().Err(err).
			Str("kernel", rec.Kernel).
			Str("authority_phase", string(e.AuthorityPhase())).
			Msg("run engine is not authoritative in the configured phase — refusing to write the run ledger")
		return err
	}

	// V-25.P2：影子对照的口径锁在这里生产 —— 与 run_spec_hash 同一份生效值。
	// 只有显式注入 sink 的调用方（orchestration worker）才会走到这里；锁不出来的
	// run 不能带着「未定义口径」跑完再上报（那会让上游闸门拿不到同口径证明）。
	if err := e.emitShadowCaliber(ctx, runSpecInput); err != nil {
		logger.Error().Err(err).Str("shadow_caliber_status", "rejected").
			Msg("shadow caliber rejected — refusing to report a run without an agreed comparison caliber")
		return err
	}

	if err := sink.SaveRunProvenance(ctx, rec); err != nil {
		return err
	}

	logger.Info().
		Str("run_spec_hash", rec.RunSpecHash).
		Str("dataset_snapshot_hash", rec.DatasetSnapshotHash).
		Str("version_hash", rec.VersionHash).
		Str("risk_rules_hash", rec.RiskRulesHash).
		Str("risk_rules_status", riskRules.Status).
		Str("data_version", datasetIdentity.DataVersion).
		Str("data_version_status", dataVersionStatus).
		Str("adjustment_basis", adjustmentBasis).
		Str("risk_cooldown_identity", cooldownIdentity).
		Str("kernel", rec.Kernel).
		Msg("Run provenance recorded")
	return nil
}

// buildRunProvenance 把一次 run 的生效输入折成 RunProvenanceRecord。
//
// 单独拆出来是为了让「改一个分量 ⇒ hash 变」可以被直接测（不必每次起整轮回测）。
//
// 第三个返回值是本 run 的 RunSpecInput —— 影子对照口径锁（`shadow.Lock`）必须
// 与 run_spec_hash **用同一份生效值**，否则会出现「跑的是 A、锁的是 B」。所以
// 这里把组装好的 spec 交出去，而不是让调用方再拼一遍。
func (e *Engine) buildRunProvenance(
	state *BacktestState,
	tradingDays []time.Time,
	runUniverse []string,
	adj *adjustmentRun,
	riskRulesHash string,
	dataVersion string,
	adjustmentBasis string,
	cooldownIdentity string,
	identity *StrategyAssetIdentity,
) (*persistence.RunProvenanceRecord, contracts.RunSpecInput, error) {
	params := state.Params

	fillTiming, err := ResolveFillTiming(params.FillTiming)
	if err != nil {
		return nil, contracts.RunSpecInput{}, fmt.Errorf("run provenance: %w", err)
	}

	effParams, paramsJSON, err := effectiveStrategyParams(params.StrategyName, params.Params)
	if err != nil {
		return nil, contracts.RunSpecInput{}, err
	}
	paramsHash, err := contracts.ParamsHash(effParams)
	if err != nil {
		return nil, contracts.RunSpecInput{}, fmt.Errorf("run provenance: params_hash: %w", err)
	}

	// 口径由调用方决定（recordRunProvenance 取 data 回显值）：这里不再自己
	// 拼 `qfq+…`，否则 core 与 data 会各用一套口径，dataset 身份永远对不上
	// （CORE-V2-P1A-DATASET-HASH-PARITY）。锚点摘要仍进 RunSpecInput。
	digests := adj.anchorDigests()

	datasetHash := contracts.DatasetSnapshotInput{
		// QT-23：票池身份用 **RunUniverse**（排序去重后的稳定超集），不是
		// 请求里的原始列表。否则同一份区间换一个输入顺序就会得到两个
		// dataset 身份，而「同票池 ⇔ 同 hash」正是 §2.6 的推论。
		Universe: runUniverse,
		Window: contracts.DateRange{
			Start: params.StartDate,
			End:   params.EndDate,
		},
		Frequency: provenanceFrequency,
		// 数据版本（CORE-V2-P1A）：取 data 侧 /datasets/resolve 回显的
		// `metadata.data_version`（`1d:<水位>+n=<行数>#c=<指纹>`）。空串只剩
		// 两种合法含义 —— 本部署未接线（not_configured）或 data 侧没有登记
		// 版本（unregistered），两者都在 recordRunProvenance 的日志里可见；
		// 引擎自己不编版本号（真相在 tellurion-data，见 dataset_version.go）。
		DataVersion:     dataVersion,
		Calendar:        tradingDays,
		AdjustmentBasis: adjustmentBasis,
	}.Hash()

	// artifact_hash：内置策略的载体是编译进二进制的 Go 代码，没有 wasm / 插件
	// 字节码，也就没有独立 artifact（N7；contracts 明写 builtin 的 artifact_hash
	// 合法为空，ADR-0006 同口径）。这里保持空 —— 拿可执行文件去冒充「策略产物」
	// 会让内容寻址的这一列不再可信。
	//
	// version_hash：必须有可核的来源，不允许留空凑数（E-V44-3）。
	// 过闸的资产路径（identity != nil）以资产服务签发的坐标为准：两个 hash 都
	// 取自 resolve 的返回值。其余路径（内置策略 / 插件策略）走
	// `resolveStrategyVersionHash`：插件用插件文件自身的 git 指纹，编译进二进制
	// 的策略用「干净 commit 或可执行文件摘要」折成的代码身份（见
	// strategy_source_identity.go）。拿不到来源 ⇒ run 失败，不写空值。
	artifactHash := ""
	versionHash := ""
	refInput := contracts.StrategyRef{ID: params.StrategyName}.String()
	manifestHash := ""
	if identity != nil {
		artifactHash = identity.ArtifactHash
		versionHash = identity.VersionHash
		if identity.RefInput != "" {
			refInput = identity.RefInput
		}
		// V-29.P4：声明指纹只在**声明存在**时入编码。nil 声明 = 无声明 ⇒
		// manifestHash 保持空串，RunSpecInput.Hash 不写帧，历史 hash 不变。
		if identity.Manifest != nil {
			h, err := strategy.ManifestHash(*identity.Manifest)
			if err != nil {
				// 声明自相矛盾却要跑 = 拿一份无法复现的身份出结果，直接终止。
				return nil, contracts.RunSpecInput{}, fmt.Errorf("run provenance: strategy manifest: %w", err)
			}
			manifestHash = h
		}
	} else {
		resolved, err := resolveStrategyVersionHashForProvenance(params.StrategyName)
		if err != nil {
			return nil, contracts.RunSpecInput{}, fmt.Errorf("run provenance: strategy version_hash: %w", err)
		}
		versionHash = resolved
	}

	slippage, costModel := e.effectiveExecutionCost()

	spec := contracts.RunSpecInput{
		Start:          params.StartDate,
		End:            params.EndDate,
		InitialCapital: params.InitialCapital,
		RiskFreeRate:   params.RiskFreeRate,

		StrategyArtifactHash:    artifactHash,
		StrategyVersionHash:     versionHash,
		StrategyParamsEffective: effParams,
		// V-29.P4：空 = 无声明 ⇒ 不写帧（历史口径不变）；非空 = 声明指纹。
		StrategyManifestHash: manifestHash,

		// QT-23：RunSpec 的票池同样记 **RunUniverse**（索引来源）。原始请求
		// 列表的「从哪来」由 IndexCode 保留；记录语义票池才能保证
		// 「同一 RunUniverse ⇒ 同一 run_spec_hash」。
		StockPool: runUniverse,
		IndexCode: params.IndexCode,
		Universe:  runUniverse,

		Frequency:  provenanceFrequency,
		FillTiming: fillTiming,

		Kernel:        params.Kernel,
		EngineVersion: engineVersion(),

		Fees:           e.effectiveFeeRules(),
		Slippage:       slippage,
		CostModel:      costModel,
		LotSize:        risk.LotSize,
		TPlus:          provenanceTPlus,
		PriceLimitRule: provenancePriceLimitRule,

		// QT-66（裁-11）：run 起始时刻生效的规则快照 hash，来源只有
		// tellurion-risk。取不到时 recordRunProvenance 已以
		// ErrRiskRulesUnavailable 终止本次 run —— 空串到不了这里（E-V44-3）。
		RiskRulesHash:       riskRulesHash,
		DatasetSnapshotHash: datasetHash,

		AdjustmentAnchorDigests: digests,

		// V-35.P6：冷静期判据身份（空 = 本 run 没接判据，不写帧）。它必须在这里
		// 而不是结果面：判据决定日循环里「止损后该不该冷却」，写进 run_spec_hash
		// 才是「执行前就定了」，写进结果表只是「跑完才知道按什么跑」。
		RiskCooldownIdentity: cooldownIdentity,

		// seed 是**显式身份位**，缺省 0，不回退到墙钟（2026-11-30 订正，
		// 见 docs/SPEC.md「随机性只来自显式 seed」）。引擎当前没有随机撮合
		// 环节，没有任何生产路径消费 Engine.RNG()，所以这一维只进
		// run_spec_hash / 留痕，不参与数值结果；同一输入换 seed 结果应逐位相同。
		Seed: e.config.Seed,
	}

	runSpecHash, err := spec.Hash()
	if err != nil {
		return nil, contracts.RunSpecInput{}, fmt.Errorf("run provenance: run_spec_hash: %w", err)
	}

	return &persistence.RunProvenanceRecord{
		RunID:               state.ID,
		RunSpecHash:         runSpecHash,
		DatasetSnapshotHash: datasetHash,
		ArtifactHash:        spec.StrategyArtifactHash,
		VersionHash:         spec.StrategyVersionHash,
		StrategyRefInput:    refInput,
		ParamsJSON:          paramsJSON,
		ParamsHash:          paramsHash,
		Seed:                spec.Seed,
		Kernel:              spec.Kernel,
		EngineVersion:       spec.EngineVersion,
		FillTiming:          fillTiming.String(),
		RiskRulesHash:       spec.RiskRulesHash,
		// V3A-03 / R2-2：策略定义身份。空串会由 storage 层规范化成
		// `definition_binding=unbound`，这里不自行编造「已绑定」。
		DefinitionHash: params.DefinitionHash,
		// V3A-05 / R2-3：研究协议身份与宇宙 / 标签引用。空串同样由 storage 层
		// 规范化成 `protocol_binding=unbound`。
		ProtocolHash: params.ProtocolHash,
		UniverseRef:  params.UniverseRef,
		LabelRef:     params.LabelRef,
	}, spec, nil
}

// ── V-20.P4（E-V20-3）：归一化口径的 provenance ──────────────────────
//
// 为什么要进 provenance：z-score 是「相对强弱」，同一份原始值用不同的
// 方法版本 / 拟合窗口 / 拟合右端算出来的数不是同一个数。没有这条口径，
// 「同输入同输出」只能靠人记，复现时无从判断差异来自数据还是来自归一化
// （I-V20.P4 的失败条件就是「缺版本不可复现」）。

// NormalizationProvenance 描述一个 run 实际使用的归一化口径。
//
// 字段一律由 `NewNormalizationProvenance` 从 `feature.Spec` 构造（fail-closed：
// 未知方法、缺版本、负窗口当场报错），不接受手工拼装 —— 手工拼就会有人拼出
// 一个「方法名对、版本号错」的形状。
type NormalizationProvenance struct {
	// Method 是归一化方法标识（取值域 = feature.NormKind）。
	Method string `json:"method"`
	// Version 是方法版本（当前 v1）。改数值语义必须升版本，不得原地改。
	Version string `json:"version"`
	// Window 是拟合窗长度（观测数）；0 = 全部可用历史。
	Window int `json:"window"`
	// AsOf 是拟合窗右端（含）；零值 = 未设上界。
	AsOf time.Time `json:"as_of,omitempty"`
}

// NewNormalizationProvenance 从特征层口径构造 provenance（缺版本即错误）。
//
// 刻意**不**在这里补默认版本：provenance 要求调用方显式说明「用的是哪一版」，
// 自动补默认值会把「没写版本」洗成「就是当前版本」，而复现时恰恰分不清这两件事。
func NewNormalizationProvenance(spec feature.Spec) (NormalizationProvenance, error) {
	if err := spec.Validate(); err != nil {
		return NormalizationProvenance{}, err
	}
	return NormalizationProvenance{
		Method:  string(spec.Kind),
		Version: spec.Version,
		Window:  spec.Window,
		AsOf:    spec.AsOf,
	}, nil
}

// Empty 报告本 run 是否没有派生过因子（零值 = 消费外部预计算值）。
func (p NormalizationProvenance) Empty() bool {
	return p.Method == "" && p.Version == "" && p.Window == 0 && p.AsOf.IsZero()
}

// Fingerprint 返回与 `feature.Spec.Fingerprint` 同一口径的稳定串；零值返回空串。
func (p NormalizationProvenance) Fingerprint() string {
	if p.Empty() {
		return ""
	}
	return feature.Spec{
		Kind:    feature.NormKind(p.Method),
		Version: p.Version,
		Window:  p.Window,
		AsOf:    p.AsOf,
	}.Fingerprint()
}

// 本 run 的归一化口径挂在 runContext 上，**不挂 Engine**：Engine 字段面受
// `TestEngineFieldsMatchFrozenWhitelist` 冻结，且同一台 Engine 会被并发 run
// 共享 —— 把「本 run 用了哪版口径」放在 Engine 上，B run 会覆盖 A run 的。
// ResolveStrategyParams 计算一次 run 的**生效策略参数** = 定义默认 ⊕ run 覆写。
// 三条口径（QT-20 · A3 / p0-remediation-design §A3）：
//   - 浅合并：run 只覆写同名键，未覆写的键保留 manifest 声明的默认值。
//     **不写空 map**：默认值同样决定结果，删掉它会让「同 hash 不同结果」。
//   - 未知键拒绝并点名（与 contracts 的 EngineParams 同口径）：静默吞掉一个
//     拼错的参数名，调用方会以为参数生效了并拿这次结果下结论。拒绝在
//     RunBacktest 入口发生 ⇒ HTTP 映射 400。
//   - 类型 / 范围校验用策略清单 `Parameters()`（manifest.params[]）：清单只
//     声明了 Name / Type / Default / Min / Max；Min/Max 同时为 0 视为未设界。
//
// 策略不在注册表（自定义 SignalProvider / 拼错的名字）时没有 manifest 可校验：
// 覆写原样返回，由 provider 自行解释；run 是否可用由后续执行路径裁定。
// 返回的 map 是**新分配**的，调用方可安全写进本 run 的状态。
func ResolveStrategyParams(name string, overrides map[string]any) (map[string]any, error) {
	eff := make(map[string]any, len(overrides))

	info, err := strategy.GlobalDescribe(name)
	if err != nil {
		for k, v := range overrides {
			eff[k] = v
		}
		return eff, nil
	}

	declared := make(map[string]strategy.Parameter, len(info.Parameters))
	for _, p := range info.Parameters {
		declared[p.Name] = p
		eff[p.Name] = p.Default
	}
	if len(overrides) == 0 {
		return eff, nil
	}

	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	unknown := make([]string, 0)
	for _, k := range keys {
		if _, ok := declared[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf(
			"strategy_params contains unknown key(s) [%s] for strategy %q: unknown strategy params are rejected, not ignored (known: %s)",
			strings.Join(unknown, ", "), name, knownStrategyParamNames(declared))
	}

	for _, k := range keys {
		v := overrides[k]
		if err := validateStrategyParamValue(declared[k], v); err != nil {
			return nil, err
		}
		eff[k] = v
	}
	return eff, nil
}

// knownStrategyParamNames 把清单键排成一句可读的「已知参数」提示。
func knownStrategyParamNames(declared map[string]strategy.Parameter) string {
	if len(declared) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(declared))
	for n := range declared {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// validateStrategyParamValue 按清单声明的类型 / 范围校验一个覆写值。
//
// 类型名与 strategy.Parameter.Type 的既有约定一致（int / float / string /
// bool）；object / array / 空类型不在本函数判 —— 嵌套形状已由 contracts 的
// ValidateRunSpec 拒绝，这里不建第二份口径。
func validateStrategyParamValue(p strategy.Parameter, v any) error {
	if v == nil {
		return nil // nil = 该键无值；合并后保留默认语义由消费方决定
	}

	typ := strings.ToLower(strings.TrimSpace(p.Type))
	var num float64
	isNum := false
	switch typ {
	case "int":
		f, ok := numericParamValue(v)
		if !ok || f != math.Trunc(f) {
			return fmt.Errorf("strategy_params[%q] must be an integer for type %q, got %T(%v)", p.Name, p.Type, v, v)
		}
		num, isNum = f, true
	case "float", "number":
		f, ok := numericParamValue(v)
		if !ok {
			return fmt.Errorf("strategy_params[%q] must be a number for type %q, got %T(%v)", p.Name, p.Type, v, v)
		}
		num, isNum = f, true
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("strategy_params[%q] must be a string for type %q, got %T(%v)", p.Name, p.Type, v, v)
		}
	case "bool":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("strategy_params[%q] must be a bool for type %q, got %T(%v)", p.Name, p.Type, v, v)
		}
	}

	// Min/Max 同时为 0 = 清单没有声明边界（零值不可区分「下界是 0」与
	// 「没设下界」，所以这里按「至少声明了一侧才校验」处理）。
	if isNum && (p.Min != 0 || p.Max != 0) {
		if p.Min != 0 && num < p.Min {
			return fmt.Errorf("strategy_params[%q] = %v is below the declared minimum %v", p.Name, num, p.Min)
		}
		if p.Max != 0 && num > p.Max {
			return fmt.Errorf("strategy_params[%q] = %v exceeds the declared maximum %v", p.Name, num, p.Max)
		}
	}
	return nil
}

// numericParamValue 把任意 Go 数值宽度折成 float64（HTTP 给 float64，
// 进程内调用方可能直接给 int / int64）。
func numericParamValue(v any) (float64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	default:
		return 0, false
	}
}

// effectiveStrategyParams 返回策略的生效参数 = 定义默认 ⊕ run 覆写，并附带
// 写进 provenance 的 canonical JSON。
//
// 合并与校验的唯一实现在 ResolveStrategyParams；这里只多做一步序列化，
// 让「落库的那份 JSON」与「算 hash 的那份 map」必然同源。
//
// 策略不在注册表（注册表 miss / 自定义 SignalProvider）且无覆写时返回空 map：
// 引擎看不到它的参数，只能如实记「未登记」。
func effectiveStrategyParams(name string, overrides map[string]any) (map[string]any, []byte, error) {
	eff, err := ResolveStrategyParams(name, overrides)
	if err != nil {
		return nil, nil, fmt.Errorf("run provenance: %w", err)
	}

	raw, err := json.Marshal(eff)
	if err != nil {
		return nil, nil, fmt.Errorf("run provenance: marshal effective params: %w", err)
	}
	return eff, raw, nil
}

// effectiveExecutionCost 读**实际在被撮合路径使用**的滑点费率与模型。
//
// 主链路是 ExecutionService（executeViaExecutionService），它构造时的
// SlippageRate 才是成交价里真正用到的那个；零值在成本核里回落
// fees.FixedSlippageRate。读不到 Config（注入了不暴露配置的实现）时退回
// engine config —— 那是 tracker 直连路径的口径，并已按默认值填过。
func (e *Engine) effectiveExecutionCost() (rate float64, model string) {
	svc := e.executionBridge.Get()
	if svc == nil {
		return e.config.SlippageRate, "fixed"
	}
	model = svc.GetSlippageModel()
	if model == "" {
		model = "fixed"
	}
	if withConfig, ok := svc.(interface{ Config() domain.ExecutionConfig }); ok {
		rate = withConfig.Config().SlippageRate
		if rate == 0 {
			rate = fees.FixedSlippageRate
		}
		return rate, model
	}
	return e.config.SlippageRate, model
}

// effectiveFeeRules 是进入 run_spec_hash 的「成本与交易规则」标量集合。
//
// 用 RunSpecInput.Fees 这个 map 装：canonical 里 map 按 key 排序，加一项
// 不改其它项的编码。名单刻意包含涨跌停档位、新股天数、流动性上限与冲击
// 参数 —— 它们不是费率，但和费率一样直接决定成交价，漏一个就是一条
// 「同 hash 不同结果」。
func (e *Engine) effectiveFeeRules() map[string]float64 {
	trading := e.config.Trading
	rules := map[string]float64{
		"commission":            e.config.CommissionRate,
		"min_commission":        trading.MinCommission,
		"stamp_tax":             trading.StampTaxRate,
		"stamp_tax_before":      trading.StampTaxRateBefore,
		"transfer_fee":          trading.TransferFeeRate,
		"price_limit_normal":    trading.PriceLimit.Normal,
		"price_limit_st":        trading.PriceLimit.ST,
		"price_limit_st_before": trading.PriceLimit.STBefore,
		"price_limit_new":       trading.PriceLimit.New,
		"new_stock_days":        float64(trading.NewStockDays),
		"liquidity_factor":      e.liquidityFactor(),
	}
	if svc := e.executionBridge.Get(); svc != nil {
		if withConfig, ok := svc.(interface{ Config() domain.ExecutionConfig }); ok {
			cfg := withConfig.Config()
			rules["impact_sigma"] = cfg.ImpactSigma
			rules["impact_liquidity_factor"] = cfg.ImpactLiquidityFactor
		}
	}
	return rules
}

// versionOverride 是**构建期注入**的执行核版本标签，优先级高于构建信息：
//
//	go test ./... -ldflags "-X tellurion/pkg/backtest.versionOverride=$(git rev-parse HEAD)"
//
// 为什么需要它（CORE-V2-P1A-REPLAY-BITWISE 的 `engine_version` 维度）：
// 测试二进制的 `debug.ReadBuildInfo()` 在多数构建形态下**不带** vcs.revision，
// 于是 `engineVersion()` 退回 "devel" —— 两次 run 的 engine_version 相等就是
// 平凡成立，「同输入重放」在那个维度上什么也没证明。`-X` 注入让这个维度在
// CI / 发行构建里变成真实值（且它进 `RunSpecInput` ⇒ 进 `run_spec_hash`）。
//
// 只写一次：由链接器在 init 前赋值，运行期不再改写（测试对它的临时赋值仅限
// 同包非并行用例，见 provenance_version_test.go）。
var versionOverride string

// 标签来源。缺注入时启动日志 / 门禁靠它点名「缺的是哪一条」，
// 而不是只报一个 devel 让人猜（CORE-V2-P1A-ENGINE-VERSION-STAMP ③）。
const (
	EngineVersionSourceInjected = "versionOverride"
	EngineVersionSourceVCS      = "vcs.revision"
	EngineVersionSourceModule   = "module"
	EngineVersionSourceNone     = "none"
)

// 退化标签：不是「某个构建」的标签，无法反查执行核。
const (
	engineVersionDevel   = "devel"
	engineVersionUnknown = "unknown"
	// engineVersionDirtySuffix 是「工作树有未提交改动」的后缀。带它的标签仍指向
	// 一个真实 commit，但不是「被执行的字节」的同义词 —— 见
	// `cleanBuildCommit`（策略代码身份宁可退回可执行文件摘要，也不冒充该 commit）。
	engineVersionDirtySuffix = "-dirty"
)

// ErrDegenerateEngineVersion 表示 engine_version 退化到无法反查构建。
var ErrDegenerateEngineVersion = errors.New("engine_version 退化：标签不指向任何构建")

// ValidateEngineVersionStamp 是「标签非退化」的门禁判据。
//
// 判据只认退化集合（空串 / devel / unknown）：`<commit>-dirty` 仍指向一个真实
// commit（只是工作树不干净），「标签等于实际 commit」由门禁的等值断言负责，
// 两件事不重复判。CI 探针（tools/ci/versionstamp -gate）与启动日志共用本函数。
func ValidateEngineVersionStamp(version string) error {
	switch strings.TrimSpace(version) {
	case "", engineVersionDevel, engineVersionUnknown:
		return fmt.Errorf("%w（得到 %q）", ErrDegenerateEngineVersion, version)
	default:
		return nil
	}
}

// EngineVersionStamp 返回执行核版本标签与它的来源。
//
// 单独导出是为了让 `tools/ci/versionstamp` 能在 CI 里断言「标签 == 实际
// commit」，并让启动日志说清标签从哪来；派生规则只有 engineVersionWithSource
// 一处，避免工具与运行时各算一套。
func EngineVersionStamp() (version, source string) {
	return engineVersionWithSource()
}

// engineVersion 是「实际执行核」的版本标签（N6-5）。
//
// 优先级：构建期注入的 versionOverride → Go 构建信息里的 vcs.revision（带未
// 提交改动则加 -dirty）→ 模块版本 → "devel"。没有任何来源时两个不同提交可能
// 共享同一个标签 —— 这是如实记录的已知边界（见 CORE-V2-P1A-ENGINE-VERSION-STAMP），
// 所以重放用例不把它当成「已证明」的一维，而是显式打印覆盖状态。
func engineVersion() string {
	v, _ := engineVersionWithSource()
	return v
}

// engineVersionWithSource 是派生规则的唯一实现（值 + 来源）。
func engineVersionWithSource() (version, source string) {
	if versionOverride != "" {
		return versionOverride, EngineVersionSourceInjected
	}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return engineVersionUnknown, EngineVersionSourceNone
	}

	var rev string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev != "" {
		if dirty {
			return rev + engineVersionDirtySuffix, EngineVersionSourceVCS
		}
		return rev, EngineVersionSourceVCS
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v, EngineVersionSourceModule
	}
	return engineVersionDevel, EngineVersionSourceNone
}

// ── V-33.P4（E-V33-3）：裁剪边界身份进 provenance ──────────────────
//
// 为什么要进 provenance：回测结果里的每个成交量都是「被某一版参数边界裁过」的
// 产物。只记版本号时，有人原地改数值却不换版本，两次 run 的差异就无从归因；只记
// hash 时，又说不出是哪一版。两者一起记，「这笔量是被哪一版、哪一组数值裁的」
// 才可回答。版本缺失/边界非法一律**拒绝**（fail-closed）——「跑完了但不知道
// 用的哪套边界」不是可接受的 provenance。
//
// 与 `NormalizationProvenance` 同构（构造器 + Empty + Fingerprint + Validate），
// 且同样不接受手工拼装：字段由 `risk.Bounds` 推导，避免有人拼出「版本对、hash 错」。

// ClipProvenance 描述一次 run 实际使用的裁剪边界身份。
type ClipProvenance struct {
	// BoundsVersion 是参数包边界版本（`risk.Bounds.BoundsVersion`）。
	BoundsVersion string `json:"bounds_version"`
	// BoundsHash 是边界数值的内容摘要（sha256 hex，`risk.Bounds.VersionHash`）。
	BoundsHash string `json:"bounds_hash"`
	// RulesVersionHash 是快照里 `parameter_bounds` 规则的 `version_hash`（risk 侧内容寻址，V-33.P4）。
	// 它回答「这份风控口径是哪一版」；内容摘要（BoundsHash）回答「数值有没有被改过」。
	// 只有 core 自报的两个字段时，provenance 证明不了自己出自哪一版口径 —— 所以缺它即拒。
	RulesVersionHash string `json:"rules_version_hash"`
	// GateOrderVersion / GateOrderHash 是**闸门顺序**的身份（V-42.P4）。
	//
	// 顺序是契约：同一份边界、同一笔请求，顺序不同会得到不同的可执行量。只记边界
	// 不记顺序时，两份数字看起来「同一版口径」，实际上被两类不同的链裁过 ——
	// `RequireComparable` 会在重算前拒掉版本不一致的记录，而不是静默按新顺序出数。
	GateOrderVersion string `json:"gate_order_version"`
	GateOrderHash    string `json:"gate_order_hash"`
}

// NewClipProvenance 从边界 + 快照里的规则版本构造 provenance；任一身份缺失即错误。
//
// 闸门顺序身份由 `risk` 包派生（唯一来源），不接受手工拼装 —— 拼得出「版本对、
// hash 错」的 provenance 等于没有 provenance。
func NewClipProvenance(bounds risk.Bounds, rulesVersionHash string) (ClipProvenance, error) {
	if err := bounds.Validate(); err != nil {
		return ClipProvenance{}, err
	}
	if err := validateClipRulesVersionHash(rulesVersionHash); err != nil {
		return ClipProvenance{}, err
	}
	return ClipProvenance{
		BoundsVersion:    bounds.BoundsVersion,
		BoundsHash:       bounds.VersionHash(),
		RulesVersionHash: rulesVersionHash,
		GateOrderVersion: risk.GateOrderVersion,
		GateOrderHash:    risk.GateOrderHash(),
	}, nil
}

// Empty 报告本 run 是否没有做参数包裁剪（零值 = 未接线）。
func (p ClipProvenance) Empty() bool {
	return p.BoundsVersion == "" && p.BoundsHash == "" && p.RulesVersionHash == "" &&
		p.GateOrderVersion == "" && p.GateOrderHash == ""
}

// Validate 校验身份完整：字段都必须有，两个 hash 必须是 64 位 hex。
func (p ClipProvenance) Validate() error {
	if p.BoundsVersion == "" {
		return errors.New("backtest: 裁剪 provenance 缺少 bounds_version —— 没有版本号的边界无法审计（V-33.P4）")
	}
	if len(p.BoundsHash) != 64 {
		return fmt.Errorf("backtest: 裁剪 provenance 的 bounds_hash 必须是 64 位 sha256 hex，得到 %q", p.BoundsHash)
	}
	if _, err := hex.DecodeString(p.BoundsHash); err != nil {
		return fmt.Errorf("backtest: 裁剪 provenance 的 bounds_hash 不是合法 hex：%w", err)
	}
	if p.GateOrderVersion == "" {
		return errors.New("backtest: 裁剪 provenance 缺少 gate_order_version —— 顺序是契约的一部分（V-42.P4）")
	}
	if len(p.GateOrderHash) != 64 {
		return fmt.Errorf("backtest: 裁剪 provenance 的 gate_order_hash 必须是 64 位 sha256 hex，得到 %q", p.GateOrderHash)
	}
	if _, err := hex.DecodeString(p.GateOrderHash); err != nil {
		return fmt.Errorf("backtest: 裁剪 provenance 的 gate_order_hash 不是合法 hex：%w", err)
	}
	return validateClipRulesVersionHash(p.RulesVersionHash)
}

// GateOrder 取出本条 provenance 的闸门顺序身份（与结果面同一类型）。
func (p ClipProvenance) GateOrder() persistence.GateOrderIdentity {
	return persistence.GateOrderIdentity{Version: p.GateOrderVersion, Hash: p.GateOrderHash}
}

// RequireComparable 判定本条 provenance 能否作为「按当前实现重算」的基准。
//
// 顺序版本不一致 ⇒ `risk.ErrGateOrderIncomparable`：**拒绝重算**，不是「按新顺序
// 再跑一遍」。两份顺序不同的数字不可直接比较，静默重跑会把不可比洗成可比。
//
// 可比性规则只有一份实现（`persistence.GateOrderIdentity.RequireComparable`）：
// 结果面的写入期重算守卫走的是同一条，两个入口不会各自漂移。
func (p ClipProvenance) RequireComparable() error {
	if p.Empty() {
		return errors.New("backtest: 空 provenance 没有顺序身份，不能作为重算基准")
	}
	return p.GateOrder().RequireComparable()
}

// VerifyAgainst 用边界重新派生内容摘要并比对：provenance 与边界必须是同一份口径。
//
// 「内容对不上即拒」的落点：版本字串可以手抄，数值摘要抄不了——边界被改过（哪怕版本没换）
// 这里就会红，而不是把篡改过的数值当成原来那一版。
func (p ClipProvenance) VerifyAgainst(bounds risk.Bounds) error {
	if err := bounds.Validate(); err != nil {
		return err
	}
	if bounds.BoundsVersion != p.BoundsVersion {
		return fmt.Errorf("backtest: 裁剪 provenance 的 bounds_version=%q 与边界的 %q 不一致",
			p.BoundsVersion, bounds.BoundsVersion)
	}
	if got := bounds.VersionHash(); got != p.BoundsHash {
		return fmt.Errorf("backtest: 裁剪 provenance 的内容摘要对不上（provenance=%s 边界=%s）—— 边界被改过或不是同一份口径",
			p.BoundsHash, got)
	}
	return nil
}

// validateClipRulesVersionHash 校验快照规则版本号形状（64 位 sha256 hex）；空即拒。
func validateClipRulesVersionHash(hash string) error {
	if hash == "" {
		return errors.New("backtest: 裁剪 provenance 缺少 rules_version_hash —— 只剩 core 自报的版本与摘要，" +
			"provenance 无法回答「这份口径是哪一版」（V-33.P4）")
	}
	if len(hash) != 64 {
		return fmt.Errorf("backtest: 裁剪 provenance 的 rules_version_hash 必须是 64 位 sha256 hex，得到 %q", hash)
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return fmt.Errorf("backtest: 裁剪 provenance 的 rules_version_hash 不是合法 hex：%w", err)
	}
	return nil
}

// Fingerprint 返回进快照/比对用的稳定串；零值返回空串。
func (p ClipProvenance) Fingerprint() string {
	if p.Empty() {
		return ""
	}
	return "clip:" + p.BoundsVersion + "@" + p.BoundsHash + "#" + p.RulesVersionHash +
		"|gate:" + p.GateOrderVersion + "@" + p.GateOrderHash
}

// ── V-06.P4（E-V06-1）：随机过程估计器进 provenance ──────────────────
//
// 为什么估计器也要留身份：OU 的 θ / 半衰期是**被消费的数值结论**（V-06.P3 的均值
// 回归过滤据此改写趋势），而参数由 kit `statistics/process` 估计。只记参数不记
// 「哪版估计器、多大窗口、步长多少」时，kit 升级改了估计语义、或窗口口径变了，
// 两次 run 的参数差异就无从归因 —— 跨版本结果也不该被当作可直接比较。
//
// 与 `NormalizationProvenance` / `ClipProvenance` 同构（构造器 + Empty + Validate +
// Fingerprint），且**缺版本即错误**：没有估计器版本的参数快照不是身份，是噪音。

const (
	// ProcessEstimatorOU 是 OU 估计器的标识（kit `statistics/process` 的 FitOU）。
	ProcessEstimatorOU = "process:ou"
	// ProcessEstimatorVersionOU 是 core 侧声明消费的估计口径版本。
	//
	// 什么时候必须升：kit 改了 `FitOU`/`Diagnose` 的数值语义、或本仓改了估计窗 /
	// 步长 / 诊断门槛 —— 任何会让同一份数据得出不同参数的变化。升版本之后旧 run 的
	// 参数与新 run **不可直接比较**（这正是记它的目的）。
	ProcessEstimatorVersionOU = "ou-ar1-diagnose-v1"
)

// ProcessEstimateInput 是构造过程估计 provenance 的输入（不依赖风控包类型）。
//
// 用中性结构而不是直接收 `risk.MeanReversionEstimate`：provenance 是身份，
// 不该随读面结构体的字段增减而变，也不该让本包为了一个构造器去耦合估算实现。
type ProcessEstimateInput struct {
	// Estimator / EstimatorVersion 是估计器身份；版本为空一律拒绝。
	Estimator        string
	EstimatorVersion string
	// KitVersion 是估计器所在模块（tellurion-kit）的版本，缺失记 "unknown"。
	KitVersion string
	// Window 是每个标的的估计窗（交易日），Dt 是采样步长（日）。
	Window int
	Dt     float64
	// Status 是 ok / unavailable；unavailable 时参数必须为零值。
	Status string
	// SymbolsEvaluated / SymbolsUsable 是参与估计与给出可用估计的标的数。
	SymbolsEvaluated int
	SymbolsUsable    int
	// MeanReversion / HalfLifeDays 只在 Status=ok 时有值。
	MeanReversion float64
	HalfLifeDays  float64
	// Reasons 是不可用原因（Status=unavailable 时应有内容）。
	Reasons []string
}

// ProcessEstimateProvenance 描述一次 run 里被消费的随机过程估计身份。
type ProcessEstimateProvenance struct {
	Estimator        string   `json:"estimator"`
	EstimatorVersion string   `json:"estimator_version"`
	KitVersion       string   `json:"kit_version,omitempty"`
	Window           int      `json:"window"`
	Dt               float64  `json:"dt"`
	Status           string   `json:"status"`
	SymbolsEvaluated int      `json:"symbols_evaluated"`
	SymbolsUsable    int      `json:"symbols_usable"`
	MeanReversion    float64  `json:"mean_reversion"`
	HalfLifeDays     float64  `json:"half_life_days"`
	Reasons          []string `json:"reasons,omitempty"`
}

// NewProcessEstimateProvenance 构造 provenance；缺版本 / 参数非法一律错误（fail-closed）。
func NewProcessEstimateProvenance(in ProcessEstimateInput) (ProcessEstimateProvenance, error) {
	p := ProcessEstimateProvenance{
		Estimator:        strings.TrimSpace(in.Estimator),
		EstimatorVersion: strings.TrimSpace(in.EstimatorVersion),
		KitVersion:       strings.TrimSpace(in.KitVersion),
		Window:           in.Window,
		Dt:               in.Dt,
		Status:           strings.TrimSpace(in.Status),
		SymbolsEvaluated: in.SymbolsEvaluated,
		SymbolsUsable:    in.SymbolsUsable,
		MeanReversion:    in.MeanReversion,
		HalfLifeDays:     in.HalfLifeDays,
		Reasons:          append([]string(nil), in.Reasons...),
	}
	if p.KitVersion == "" {
		p.KitVersion = kitModuleVersion()
	}
	if err := p.Validate(); err != nil {
		return ProcessEstimateProvenance{}, err
	}
	return p, nil
}

// Empty 报告是否没有估计身份（零值 = 本 run 没接 OU 估计）。
func (p ProcessEstimateProvenance) Empty() bool {
	return p.Estimator == "" && p.EstimatorVersion == "" && p.Status == ""
}

// Validate 校验身份完整：估计器与版本必填、窗口/步长为正、可用时参数必须有效、
// 不可用时参数必须为零（防止把「没估出来」伪装成一组看起来正常的数）。
func (p ProcessEstimateProvenance) Validate() error {
	if p.Empty() {
		return nil // 未接线：由调用方决定是否算缺口，不在这里拒绝零值
	}
	if p.Estimator == "" {
		return errors.New("backtest: 过程估计 provenance 缺 estimator —— 没有估计器名无法归因（V-06.P4）")
	}
	if p.EstimatorVersion == "" {
		return fmt.Errorf("backtest: 过程估计 provenance 缺 estimator_version（%s）—— 缺版本拒绝晋级（V-06.P4）", p.Estimator)
	}
	if p.Window <= 0 {
		return fmt.Errorf("backtest: 过程估计 provenance 的 window 必须为正，得到 %d（没有窗口的估计无法复算）", p.Window)
	}
	if !(p.Dt > 0) || math.IsNaN(p.Dt) || math.IsInf(p.Dt, 0) {
		return fmt.Errorf("backtest: 过程估计 provenance 的 dt 必须为正有限值，得到 %v", p.Dt)
	}
	if p.SymbolsUsable < 0 || p.SymbolsEvaluated < p.SymbolsUsable {
		return fmt.Errorf("backtest: 过程估计 provenance 的标的技术不一致（evaluated=%d usable=%d）",
			p.SymbolsEvaluated, p.SymbolsUsable)
	}
	switch p.Status {
	case risk.RegimeEstimateOK:
		if !(p.MeanReversion > 0) || math.IsNaN(p.MeanReversion) || math.IsInf(p.MeanReversion, 0) {
			return fmt.Errorf("backtest: 估计状态为 ok 时 mean_reversion 必须为正有限值，得到 %v", p.MeanReversion)
		}
		if !(p.HalfLifeDays > 0) || math.IsNaN(p.HalfLifeDays) || math.IsInf(p.HalfLifeDays, 0) {
			return fmt.Errorf("backtest: 估计状态为 ok 时 half_life_days 必须为正有限值，得到 %v", p.HalfLifeDays)
		}
	case risk.RegimeEstimateUnavailable:
		if p.MeanReversion != 0 || p.HalfLifeDays != 0 {
			return fmt.Errorf("backtest: 估计状态为 unavailable 时不得携带参数（θ=%v, 半衰期=%v；V-06.P5 禁止塞默认值）",
				p.MeanReversion, p.HalfLifeDays)
		}
	default:
		return fmt.Errorf("backtest: 过程估计 provenance 的 status %q 不是 %s/%s",
			p.Status, risk.RegimeEstimateOK, risk.RegimeEstimateUnavailable)
	}
	return nil
}

// Fingerprint 返回进快照/比对用的稳定串；零值返回空串。
func (p ProcessEstimateProvenance) Fingerprint() string {
	if p.Empty() {
		return ""
	}
	return fmt.Sprintf("process:%s@%s|kit=%s|w=%d|dt=%g|status=%s|n=%d/%d|theta=%.6g|hl=%.6g",
		p.Estimator, p.EstimatorVersion, p.KitVersion, p.Window, p.Dt, p.Status,
		p.SymbolsUsable, p.SymbolsEvaluated, p.MeanReversion, p.HalfLifeDays)
}

// kitModuleVersion 从构建信息里取 tellurion-kit 的模块版本；取不到返回 "unknown"。
//
// 为什么不写常量：kit 的版本必须来自构建实况（`-ldflags`/模块信息），写死一个
// 常量就变成「以为升了、其实没升」。取不到时说 unknown，而不是猜一个像样的值。
func kitModuleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep == nil || dep.Path != "github.com/ruoxizhnya/tellurion-kit" {
			continue
		}
		if dep.Replace != nil && dep.Replace.Version != "" {
			return dep.Replace.Version
		}
		if dep.Version == "" {
			return "unknown"
		}
		return dep.Version
	}
	return "unknown"
}

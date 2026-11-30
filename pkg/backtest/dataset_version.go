package backtest

// CORE-V2-P1A-DATA-VERSION-WIRING：把 data 侧的数据版本号填进 dataset 身份。
//
// 修的是什么：`contracts.DatasetSnapshotInput.DataVersion` 一直是空串（
// pkg/backtest/provenance.go 原来的注释写着「今天没有坐标系可填」），于是 core
// 的 dataset_snapshot_hash 永远覆盖不到「原始数据有没有被回填 / 订正」，也永远
// 对不上 data 侧 /datasets/resolve 回显的 dataset_hash —— 同一个数据包在两个仓
// 里有两个身份。
//
// 分工与 risk 规则快照同一条纪律：**版本号的真相在 tellurion-data**，core 不许
// 按批次 / 行数自己算一份（那是第二真相）。本文件只定义取数端口与解析口径，
// HTTP 实现在 cmd/analysis/wiring。
//
// 与 risk 规则的关键不对称（刻意如此）：risk 规则取不到时 run 失败（裁-11，
// 因为「同类规则不同结果」是正确性问题）；数据版本**只缺登记**（200 且
// metadata.data_version 为空）时同样不让 run 失败 —— 回测结果本身不因为这个
// 版本号而不同，角色是「事后能不能证明用的是哪版数据」。
//
// 但「取不到」与「没登记」必须分开（CORE-V2-P1A-RESOLVE-AUTH）：401/403 /
// 其它非 200 / 网络失败是**接线或鉴权坏了**，让它静默落成 unregistered 会把
// 「token 配错」伪装成「data 没登记版本」。这类失败返回
// ErrDatasetVersionUnavailable，run 失败。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// ErrDatasetVersionUnavailable 表示取数口本身不可用（鉴权失败 / 非 200 / 网络）。
//
// 与「200 且版本为空」的 unregistered 严格区分：前者是故障，后者是合法缺口。
var ErrDatasetVersionUnavailable = errors.New("dataset_version_unavailable")

// ErrDatasetCalendarMismatch 表示 core 的交易日轴与 data 回显的 calendar_hash
// 对不上（CORE-V2-P1A-DATASET-HASH-PARITY）。
//
// 这必须响：两侧日历不同时，「dataset 身份相等」只能靠某一侧改写口径蒙出来，
// 而那正是本单明令禁止的做法。
var ErrDatasetCalendarMismatch = errors.New("dataset_calendar_mismatch")

// DatasetIdentity 是 data 侧对「这次请求的数据集」的回显。
//
// 三个分量都取自 /datasets/resolve 的 metadata，core **不重新定义**它们：
//   - DataVersion：数据版本号（`1d:<水位>+n=<行数>#c=<指纹>`）；
//   - AdjustmentBasis：裸复权口径（qfq/hfq/none，无 `+` 后缀）；
//   - CalendarHash：与 data 侧真正进 hash 的日历同源的指纹。
//
// 三者都为空是合法的（老 data 未回显 / 空表），由引擎侧降级并显式标记缺口。
type DatasetIdentity struct {
	DataVersion     string
	AdjustmentBasis string
	CalendarHash    string
}

// DatasetVersionRequest 是一次 resolve 的输入（与 data /datasets/resolve 的
// 查询参数同源）。
type DatasetVersionRequest struct {
	Symbols    []string
	Start, End time.Time
	Frequency  string
	Adjustment string
	AsOf       time.Time
}

// DatasetVersionResolver 取 data 侧对本次数据集身份的回显。
//
// 生产实现是 `cmd/analysis/wiring` 注入的 HTTP 客户端（调
// `GET /datasets/resolve`）；测试注入确定性替身。
type DatasetVersionResolver interface {
	// ResolveDatasetIdentity 返回 data 回显的版本、复权口径与日历指纹。
	//
	// 空字段不是错误：它表示 data 没有登记对应分量（老库 / 未回显），
	// 由引擎侧降级并在日志里显式标记缺口，不编一个值顶上。
	ResolveDatasetIdentity(ctx context.Context, req DatasetVersionRequest) (DatasetIdentity, error)
}

// SetDatasetVersionResolver 注入数据版本取数口。
//
// nil = 本部署未接线：provenance 的 data_version 记空串并标 not_configured。
// 装配层（cmd/analysis/wiring）在启动时调用一次。
func (e *Engine) SetDatasetVersionResolver(r DatasetVersionResolver) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.datasetVersionResolver = r
}

// HasDatasetVersionResolver 报告数据版本取数口是否已接线（装配自证 / 测试用）。
func (e *Engine) HasDatasetVersionResolver() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.datasetVersionResolver != nil
}

// data_version 的三种合法状态。
const (
	datasetVersionStatusResolved      = "resolved"
	datasetVersionStatusNotConfigured = "not_configured"
	datasetVersionStatusUnregistered  = "unregistered"
)

// datasetVersionAdjustment 是取数据版本时声明的复权口径。
//
// 这里只填 data 认识的裸口径（qfq/hfq/none），不填 core 自己的
// adjustmentBasis*（后者还带锚点摘要，是 dataset 身份的分量，不是 resolve 的
// 查询参数）。
const datasetVersionAdjustment = "qfq"

// resolveDatasetIdentityForRun 取本次 run 的 data 侧回显与它的状态。
//
// 失败口径（CORE-V2-P1A-RESOLVE-AUTH）：
//   - 取数口未注入 ⇒ not_configured（唯一「本部署没接线」的合法状态）；
//   - 取数口报错（401/403 / 其它非 200 / 网络）⇒ ErrDatasetVersionUnavailable，
//     run 失败 —— 让鉴权配错响亮暴露，而不是落一条「版本未登记」的留痕；
//   - 200 且版本为空 ⇒ unregistered（合法缺口，WARN 一次，run 继续）。
func (e *Engine) resolveDatasetIdentityForRun(ctx context.Context, req DatasetVersionRequest) (DatasetIdentity, string, error) {
	e.mu.RLock()
	r := e.datasetVersionResolver
	e.mu.RUnlock()

	if r == nil {
		return DatasetIdentity{}, datasetVersionStatusNotConfigured, nil
	}

	id, resolveErr := r.ResolveDatasetIdentity(ctx, req)
	if resolveErr != nil {
		return DatasetIdentity{}, "", fmt.Errorf("%w: %v", ErrDatasetVersionUnavailable, resolveErr)
	}
	if v := strings.TrimSpace(id.DataVersion); v != "" {
		id.DataVersion = v
		return id, datasetVersionStatusResolved, nil
	}
	id.DataVersion = ""

	e.logger.Warn().
		Str("data_version_status", datasetVersionStatusUnregistered).
		Str("frequency", req.Frequency).
		Msg("data service returned no data_version — dataset identity records an unregistered version (run continues)")
	return id, datasetVersionStatusUnregistered, nil
}

// datasetAdjustmentBasis 决定进 dataset 身份的复权口径。
//
// 优先级（CORE-V2-P1A-DATASET-HASH-PARITY）：data 回显的裸口径优先 —— 同一份
// 数据包在两侧必须用**同一个来源**的口径，否则 core 的 `qfq+unpinned` 与 data
// 的 `qfq` 永远算不出同一个 hash。锚点身份没有丢：它仍进 RunSpecInput 的
// `adjustment_anchor_digests`（run_spec_hash 的一部分）。
//
// data 未回显（老部署）⇒ 退回本仓口径并 WARN「parity 未证明」，不伪装相等。
func (e *Engine) datasetAdjustmentBasis(adj *adjustmentRun, echoed string) string {
	if v := strings.TrimSpace(echoed); v != "" {
		return v
	}

	basis := adjustmentBasisUnpinned
	if adj != nil && adj.enabled {
		basis = adjustmentBasisPinned + ";anchors=" + contracts.AdjustmentAnchorDigestsHash(adj.anchorDigests())
	}
	e.logger.Warn().
		Str("adjustment_basis", basis).
		Msg("data service did not echo metadata.adjustment_basis — dataset identity falls back to core's own basis (cross-repo parity unproven)")
	return basis
}

// verifyDatasetCalendarParity 核对 data 回显的日历指纹与本仓交易日轴。
//
// 契约里 calendar_hash 由 Calendar 派生，没有可直接填字符串的字段，所以
// core 的「取同一个来源」表现为**核对**：一致 ⇒ 两侧算出的 calendar_hash
// 必然逐字节相同；不一致 ⇒ 失败，不蒙一个相等。
// data 未回显 ⇒ 只 WARN（老部署），parity 显式标为未证明。
func (e *Engine) verifyDatasetCalendarParity(tradingDays []time.Time, echoed string) error {
	if strings.TrimSpace(echoed) == "" {
		e.logger.Warn().
			Msg("data service did not echo metadata.calendar_hash — cross-repo calendar parity unproven (core uses its own trading axis)")
		return nil
	}
	got := contracts.CalendarHash(tradingDays)
	if got != echoed {
		return fmt.Errorf("%w: core=%s data=%s", ErrDatasetCalendarMismatch, got, echoed)
	}
	return nil
}

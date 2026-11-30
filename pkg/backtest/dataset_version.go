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
)

// ErrDatasetVersionUnavailable 表示取数口本身不可用（鉴权失败 / 非 200 / 网络）。
//
// 与「200 且版本为空」的 unregistered 严格区分：前者是故障，后者是合法缺口。
var ErrDatasetVersionUnavailable = errors.New("dataset_version_unavailable")

// DatasetVersionRequest 是一次 resolve 的输入（与 data /datasets/resolve 的
// 查询参数同源）。
type DatasetVersionRequest struct {
	Symbols    []string
	Start, End time.Time
	Frequency  string
	Adjustment string
	AsOf       time.Time
}

// DatasetVersionResolver 取 data 侧的数据版本号。
//
// 生产实现是 `cmd/analysis/wiring` 注入的 HTTP 客户端（调
// `GET /datasets/resolve`）；测试注入确定性替身。
type DatasetVersionResolver interface {
	// ResolveDataVersion 返回本次 run 生效的数据版本号。
	//
	// 空串不是错误：它表示「这份数据集没有登记版本」（老库 / 空表），
	// 由引擎侧映射成 unregistered，不编一个版本顶上。
	ResolveDataVersion(ctx context.Context, req DatasetVersionRequest) (string, error)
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

// resolveDataVersionForRun 取本次 run 的数据版本号与它的状态。
//
// 失败口径（CORE-V2-P1A-RESOLVE-AUTH）：
//   - 取数口未注入 ⇒ not_configured（唯一「本部署没接线」的合法状态）；
//   - 取数口报错（401/403 / 其它非 200 / 网络）⇒ ErrDatasetVersionUnavailable，
//     run 失败 —— 让鉴权配错响亮暴露，而不是落一条「版本未登记」的留痕；
//   - 200 且版本为空 ⇒ unregistered（合法缺口，WARN 一次，run 继续）。
func (e *Engine) resolveDataVersionForRun(ctx context.Context, req DatasetVersionRequest) (version string, status string, err error) {
	e.mu.RLock()
	r := e.datasetVersionResolver
	e.mu.RUnlock()

	if r == nil {
		return "", datasetVersionStatusNotConfigured, nil
	}

	got, resolveErr := r.ResolveDataVersion(ctx, req)
	if resolveErr != nil {
		return "", "", fmt.Errorf("%w: %v", ErrDatasetVersionUnavailable, resolveErr)
	}
	if v := strings.TrimSpace(got); v != "" {
		return v, datasetVersionStatusResolved, nil
	}

	e.logger.Warn().
		Str("data_version_status", datasetVersionStatusUnregistered).
		Str("frequency", req.Frequency).
		Msg("data service returned no data_version — dataset identity records an unregistered version (run continues)")
	return "", datasetVersionStatusUnregistered, nil
}

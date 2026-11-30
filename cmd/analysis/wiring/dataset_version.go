package wiring

// dataset_version.go —— CORE-V2-P1A：数据版本号的取数接线。
//
// 修的是什么：core 的 `dataset_snapshot_hash` 里 `data_version` 恒为空串，
// 同一份数据包在 data 侧（`/datasets/resolve` 回显的 `dataset_hash`）与 core
// 侧（`quant.run_provenance.dataset_snapshot_hash`）有两个身份，而且「原始
// 数据被回填 / 订正过」这件事进不了 run 的身份。
//
// 本文件只做一件事：把 data 侧 resolve 的 `metadata.data_version` 取回来交给
// `backtest.DatasetVersionResolver` 端口。**不重算**版本（真相在
// tellurion-data 的 composeDataVersion），也不编版本号：响应里没有就返回空串，
// 引擎侧把它记成 unregistered 的留痕缺口。
//
// 地址与配置来源：`data_service.url`（与回测取数、网关反代同一个地址，经
// pkg/bootstrap.DataServiceURL 解析 —— 本文件不持有自己的默认值）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-kit/httpclient"

	"tellurion/pkg/backtest"
)

const (
	// datasetResolvePath 是 data 仓的数据集解析端点。
	datasetResolvePath = "/datasets/resolve"

	// 与行情取数同一档超时 / 重试：resolve 是 run 前一次的调用，不在逐 bar
	// 路径上（data §2 红线），多等几秒换一次成功的版本登记是划算的。
	datasetResolveTimeout = 30 * time.Second
	datasetResolveRetries = 3
)

// httpDatasetVersionResolver 是 `backtest.DatasetVersionResolver` 的 HTTP 实现。
type httpDatasetVersionResolver struct {
	client *httpclient.Client
	token  string
	logger zerolog.Logger
}

// NewDatasetVersionResolver 构造取数口。
//
// token 与回测取数、网关反代同源（`data_service.token`），不新增配置键；
// 空串 = 本部署没配，不发 Authorization 头（与 marketdata 的 HTTP provider
// 同一口径）。baseURL 为空时请求会失败并被引擎判为取数口不可用。
func NewDatasetVersionResolver(baseURL, token string, logger zerolog.Logger) backtest.DatasetVersionResolver {
	return &httpDatasetVersionResolver{
		client: httpclient.New(baseURL, datasetResolveTimeout, datasetResolveRetries),
		token:  strings.TrimSpace(token),
		logger: logger.With().Str("component", "data_version_resolver").Logger(),
	}
}

// requestHeaders 是 resolve 的鉴权头。空 token 不发送 —— 空串当凭证只会
// 换回一个 401，还会把「没配」与「配错」混成同一个现象。
func (r *httpDatasetVersionResolver) requestHeaders() map[string]string {
	if r.token == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + r.token}
}

// datasetResolveResponse 只解本次需要的几段：版本号、复权口径、日历指纹，
// 以及数据集 hash（后者只进日志，用来把两侧身份并排看一眼）。
//
// 字段名以 data 侧 resolve 响应实际形状为准（`metadata.adjustment_basis` /
// `metadata.calendar_hash`），core 不另起命名、也不重新定义语义
// （CORE-V2-P1A-DATASET-HASH-PARITY）。
type datasetResolveResponse struct {
	DatasetHash string `json:"dataset_hash"`
	Metadata    struct {
		DataVersion     string `json:"data_version"`
		AdjustmentBasis string `json:"adjustment_basis"`
		CalendarHash    string `json:"calendar_hash"`
	} `json:"metadata"`
}

// ResolveDatasetIdentity 实现 backtest.DatasetVersionResolver。
//
// 时间参数按 data 侧口径（RFC3339）编码：`from` / `to` / `as_of` 缺一个、
// 或格式不对，data 会直接 400 —— 所以这里不自作主张补零值。
func (r *httpDatasetVersionResolver) ResolveDatasetIdentity(ctx context.Context, req backtest.DatasetVersionRequest) (backtest.DatasetIdentity, error) {
	q := url.Values{}
	if len(req.Symbols) > 0 {
		q.Set("symbols", strings.Join(req.Symbols, ","))
	}
	q.Set("from", req.Start.UTC().Format(time.RFC3339))
	q.Set("to", req.End.UTC().Format(time.RFC3339))
	q.Set("freq", req.Frequency)
	if req.Adjustment != "" {
		q.Set("adjustment", req.Adjustment)
	}
	if !req.AsOf.IsZero() {
		q.Set("as_of", req.AsOf.UTC().Format(time.RFC3339))
	}
	path := datasetResolvePath + "?" + q.Encode()

	resp, err := r.client.Do(ctx, httpclient.Request{
		Method:  http.MethodGet,
		Path:    path,
		Headers: r.requestHeaders(),
	})
	if err != nil {
		// CORE-V2-P1A-RESOLVE-AUTH：任何取数失败（401/403 由 httpclient 折成
		// 错误、网络不可达等）都必须是「取数口不可用」，由引擎让 run 失败；
		// 不能返回 nil-error 空版本 —— 那会被记成「data 没登记版本」。
		return backtest.DatasetIdentity{}, fmt.Errorf("%w: GET %s: %v", backtest.ErrDatasetVersionUnavailable, path, err)
	}
	if resp.StatusCode != http.StatusOK {
		return backtest.DatasetIdentity{}, fmt.Errorf("%w: GET %s: status %d",
			backtest.ErrDatasetVersionUnavailable, path, resp.StatusCode)
	}

	var out datasetResolveResponse
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return backtest.DatasetIdentity{}, fmt.Errorf("%w: GET %s: decode response: %v", backtest.ErrDatasetVersionUnavailable, path, err)
	}

	// 原样取回显值（只 trim 空白）：三个分量分别是本次身份的一部分，core 不
	// 重新算 —— 同一份数据包在两侧必须只有一个来源（PARITY 单的核心判据）。
	id := backtest.DatasetIdentity{
		DataVersion:     strings.TrimSpace(out.Metadata.DataVersion),
		AdjustmentBasis: strings.TrimSpace(out.Metadata.AdjustmentBasis),
		CalendarHash:    strings.TrimSpace(out.Metadata.CalendarHash),
	}
	if id.DataVersion == "" {
		// 不编造：空串交给引擎映射成 unregistered。
		r.logger.Warn().
			Str("dataset_hash", out.DatasetHash).
			Str("frequency", req.Frequency).
			Msg("data service returned no metadata.data_version — provenance will record an unregistered version")
		return id, nil
	}

	r.logger.Debug().
		Str("dataset_hash", out.DatasetHash).
		Str("data_version", id.DataVersion).
		Str("adjustment_basis", id.AdjustmentBasis).
		Str("calendar_hash", id.CalendarHash).
		Msg("dataset identity resolved")
	return id, nil
}

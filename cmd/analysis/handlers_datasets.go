package main

// handlers_datasets.go —— 数据集快照的只读反代（CORE-V2-DATASET-SNAPSHOT-READ）。
//
// 为什么需要这一层：data 的 `GET /datasets/{hash}` 自 D-08 起回显快照回退的
// 两个键（`fallback` / `fallback_from`，`tellurion-data:internal/serving/dataset.go`），
// 但 core 既没有反代、openapi 也没登记，UI 拿不到可消费的读面。
//
// 本文件只做三件事：
//  1. 把请求转到 data 的 `/datasets/{hash}`：路径段转义、入站凭证透传
//     （与其它数据反代同一口径）、上游状态码原样透传；
//  2. 校验上游确实**覆盖**了回退状态：`fallback` 必须是显式布尔。上游 200
//     却缺这个键（或类型不对）⇒ 502 机器码，绝不静默折成 `false`；
//  3. 在响应上补 `fallback_state`，把此前只能靠零值猜测的两种情形分开：
//     `none`（显式没有回退）、`previous`（回退且来源已登记）、
//     `source_uncovered`（回退了但 `fallback_from` 缺失/为空 —— 来源未覆盖）。
//     `fallback` / `fallback_from` 的语义归 tellurion-data，core 原样保留，
//     不重定义、不补默认值。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/ruoxizhnya/tellurion-kit/httpserver"
)

const (
	// datasetSnapshotUpstreamPath 是 data 仓的只读端点前缀。core 侧入口是
	// `/api/datasets/{hash}`：SPA 只走 `/api` 前缀（SPEC「Data Proxies」）。
	datasetSnapshotUpstreamPath = "/datasets/"

	// datasetFallbackState* 是 core 读面的显式回退三态。
	//
	// 三者互斥，且都不由「字段缺省」推断：`none` 只在上游显式
	// `fallback: false` 时出现；`source_uncovered` 是「回退了但来源未覆盖」，
	// 与「没有回退」是两件事——消费方不得把它渲染成无回退。
	datasetFallbackStateNone            = "none"
	datasetFallbackStatePrevious        = "previous"
	datasetFallbackStateSourceUncovered = "source_uncovered"

	// datasetSnapshotContractInvalidCode 是上游 200 但回退状态不成形的机器码。
	datasetSnapshotContractInvalidCode = "dataset_snapshot_contract_invalid"
)

// proxyDatasetSnapshot 把 `/api/datasets/{hash}` 转到 data 的 `/datasets/{hash}`。
func proxyDatasetSnapshot(c *gin.Context, client *http.Client, dataServiceURL string, logger zerolog.Logger) {
	hash := strings.TrimSpace(c.Param("hash"))
	if hash == "" {
		httpserver.FailCode(c, http.StatusBadRequest, "invalid_dataset_hash", "dataset hash must not be empty")
		return
	}

	target := dataServiceURL + datasetSnapshotUpstreamPath + url.PathEscape(hash)
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, target, nil)
	if err != nil {
		httpserver.Fail(c, http.StatusBadGateway, "failed to create proxy request")
		return
	}
	// 与其它数据反代一致：入站凭证原样带给上游，不重新签发、不降级。
	if auth := c.GetHeader("Authorization"); auth != "" {
		req.Header.Set("Authorization", auth)
	}

	resp, err := client.Do(req)
	if err != nil {
		httpserver.Wrap(c, http.StatusBadGateway, err, "data service unavailable: ")
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		httpserver.Wrap(c, http.StatusBadGateway, err, "read data service response: ")
		return
	}

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		httpserver.Fail(c, http.StatusBadGateway, "invalid response from data service")
		return
	}

	if resp.StatusCode != http.StatusOK {
		// 404 `snapshot_not_found`（没这个快照，不回退）与 500
		// `snapshot_frozen`（同口径候选全不可用）必须原样透传：
		// 网关不能把「没这个快照」或「冻结」改写成别的状态。
		c.Data(resp.StatusCode, "application/json; charset=utf-8", body)
		return
	}

	state, err := datasetFallbackState(payload)
	if err != nil {
		logger.Error().Err(err).Str("dataset_hash", hash).
			Msg("data service dataset snapshot does not cover the fallback state")
		httpserver.FailCode(c, http.StatusBadGateway, datasetSnapshotContractInvalidCode,
			"data service response does not carry an explicit `fallback` state: "+err.Error())
		return
	}
	payload["fallback_state"] = json.RawMessage(strconv.Quote(state))
	c.JSON(http.StatusOK, payload)
}

// datasetFallbackState 从 data 原样回显的字段派生显式回退状态。
//
// 判定只看上游的**显式**取值，不做零值推断：
//   - `fallback` 缺失 / 为 null / 非布尔 ⇒ 错误（上游没覆盖状态，不许冒充 false）；
//   - `fallback=false` ⇒ `none`；此时若还带了非空 `fallback_from`，属自相矛盾，
//     同样判契约不成立；
//   - `fallback=true` + 非空 `fallback_from` ⇒ `previous`；
//   - `fallback=true` + 缺失/空 `fallback_from` ⇒ `source_uncovered`。
func datasetFallbackState(payload map[string]json.RawMessage) (string, error) {
	rawFallback, ok := payload["fallback"]
	if !ok {
		return "", errors.New("missing `fallback`")
	}
	var fallback *bool
	if err := json.Unmarshal(rawFallback, &fallback); err != nil {
		return "", fmt.Errorf("`fallback` is not a boolean: %w", err)
	}
	if fallback == nil {
		return "", errors.New("`fallback` is null, not an explicit boolean")
	}

	var from *string
	if rawFrom, hasFrom := payload["fallback_from"]; hasFrom {
		if err := json.Unmarshal(rawFrom, &from); err != nil {
			return "", fmt.Errorf("`fallback_from` is not a string: %w", err)
		}
	}
	source := ""
	if from != nil {
		source = strings.TrimSpace(*from)
	}

	if !*fallback {
		if source != "" {
			return "", errors.New("`fallback` is false but `fallback_from` is set")
		}
		return datasetFallbackStateNone, nil
	}
	if source == "" {
		// 回退了，但上游没有覆盖来源：显式标出来，不回落到 none，也不编 hash。
		return datasetFallbackStateSourceUncovered, nil
	}
	return datasetFallbackStatePrevious, nil
}

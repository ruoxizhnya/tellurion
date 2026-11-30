package main

// CORE-V2-P1A-RESOLVE-AUTH：data 开了 secret（`data_service.token`）之后，
// core 的 `/datasets/resolve` 必须带同一个 token；配错的话今天会静默落成
// 「数据版本未登记」，与「data 真的没登记版本」长得一模一样。
//
// 这里的启动期探针只回答一件事：**凭证被不被接受**。401/403 ⇒ 拒绝启动；
// 连不上 / 其它状态码 ⇒ 只告警（启动顺序与 data 自身状态归编排，探针不该
// 把一次网络抖动放大成服务拒起）。

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// datasetAuthProbePath 与回测取数侧同一个 resolve 端点。
const datasetAuthProbePath = "/datasets/resolve"

// probeDataServiceToken 对 /datasets/resolve 打一次带 Bearer 的探针。
//
// 返回非 nil 只表示「凭证被拒绝」；其余情况一律 nil（含连不上）。
func probeDataServiceToken(ctx context.Context, baseURL, token string, client *http.Client, logger zerolog.Logger) error {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if base == "" || token == "" {
		// 调用方只在配了 token 时调用；空值没有可探测的东西。
		return nil
	}
	if client == nil {
		client = http.DefaultClient
	}

	// data 的 resolve 缺 from/to/as_of 会直接 400，探针必须给出合法参数，
	// 否则「探针 400」会被误读成 data 侧故障。
	now := time.Now().UTC()
	q := url.Values{}
	q.Set("from", now.AddDate(0, 0, -30).Format(time.RFC3339))
	q.Set("to", now.Format(time.RFC3339))
	q.Set("freq", "1d")
	q.Set("as_of", now.Format(time.RFC3339))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		base+datasetAuthProbePath+"?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("data_service.token 探针构造请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		logger.Warn().Err(err).
			Msg("data_service.token 探针连接失败：跳过鉴权探测（启动继续；只拦凭证被拒）")
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("data_service.token 被 data 服务拒绝（GET %s 返回 %d）—— "+
			"data 开启 secret 后 core 必须带同一个 token，否则 /datasets/resolve 恒失败", datasetAuthProbePath, resp.StatusCode)
	}

	logger.Debug().Int("status", resp.StatusCode).
		Msg("data_service.token 探针通过（只判鉴权，其它状态码不拦启动）")
	return nil
}

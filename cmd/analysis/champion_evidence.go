package main

// I-V43.P1 / E-V43-1 · B3：core 侧的证据合并（四类）与证据包消费。
//
// 分工（ADR 0007，`tellurion-orchestration:docs/adr/0007-evidence-assembly-ownership.md`）：
// 证据账本归 orchestration，core 只消费成品 `GET /api/runs/{id}/evidence-pack`；
// 另外两类由 core 自己的来源回答（`strategy_identity` 归因子登记面、`v1_elements`
// 归 E-V44 验收）。本文件把四类合成一张逐类结论，交给 `champion.StageGate`。
//
// 三条纪律（与 B2 的三态逐字对齐）：
//
//  1. **`unavailable` 不得降级成「没有」**：端点 503 `evidence_unavailable`、
//     读超时、连接失败、404 未知 run —— 全部传导为 `unavailable`，由读面返回
//     503 并说明读不到什么。把平台故障说成「对方没做」会让治理面误补做、
//     误拒晋级，两种代价都比多一次重试贵。
//  2. **`absent` 不得补成零值结构**：账本说「确实没有」时，`StageRequest` 里
//     对应的 `Shadow` / `OOS` 保持 `nil`，让闸门点名 `shadow_comparison`
//     这一类；补一个 `&ShadowComparison{}` 会把它变成「有对照但没填完」，
//     闸门的缺失清单随之变成一串字段名 —— 那是另一种事实。
//  3. **`present` 必须带结论**：证据包（contracts v0.19.0）随坐标携带结论本体
//     （`complete` / `basis` / `metrics_total` / `metrics_failed` / `passed` 与版本
//     绑定）。缺字段的 `present` 在 core 这一层报 `unavailable` 并点名缺哪项 ——
//     不补默认值（补了等于替账本断言「做完了 / 通过了」），也不拿 ref 拼半结构
//     （闸门会据此说出账本没断言过的话）。
//
// 为什么 run 坐标由调用方给：证据在账本里按 run 存（`run.run_evidence`），而
// core 没有「策略 → 候选 run」的持久登记 —— `quant.run_provenance` 只有按
// run_id 的读入口（列清单冻结于 QT-63），orchestration 的作业列表也没有按策略
// 过滤的参数。缺坐标时如实报 `unavailable`（读不到），不拿「查不到 run」冒充
// 「没有证据」。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/evidence"

	"tellurion/internal/champion"
	"tellurion/pkg/mining"
)

// championEvidenceTimeout 是单次证据包读取的上限。
//
// 超时是**读不到**，不是「没有」：调用方据此重试或报 503，不会误补做证据。
const championEvidenceTimeout = 5 * time.Second

// championEvidencePackPath 是 orchestration 的三态证据包读面（B2）。
const championEvidencePackPath = "/api/runs/%s/evidence-pack"

var (
	// ErrChampionEvidenceUnavailable 表示这次读不到证据（超时/503/未接线/包不自洽）。
	// 调用方必须按「读不到」处理：报 503，不得折算成 absent。
	ErrChampionEvidenceUnavailable = errors.New("champion: 证据包读不到")
	// ErrChampionEvidenceRunUnknown 表示证据账本里没有这个 run。
	// 它同样不是 absent：core 连「该 run 的证据」都没定位到，不能替账本断言「没有」。
	ErrChampionEvidenceRunUnknown = errors.New("champion: 证据账本里没有这个 run")
)

// championEvidencePackReader 是证据包读面的窄接口（生产实现走 HTTP）。
type championEvidencePackReader interface {
	// Pack 读某 run 的证据包。返回的 Pack 在 503 时也可能带条目（逐类说明
	// 读不到什么），调用方可据此保留下游给的 reason。
	Pack(ctx context.Context, runID string) (evidence.Pack, error)
}

// orchestrationEvidencePackReader 是 `championEvidencePackReader` 的 HTTP 实现。
type orchestrationEvidencePackReader struct {
	baseURL string
	token   string
	client  *http.Client
}

// newOrchestrationEvidencePackReader 按基址构造读面客户端。
func newOrchestrationEvidencePackReader(baseURL, token string, client *http.Client) *orchestrationEvidencePackReader {
	if client == nil {
		client = http.DefaultClient
	}
	return &orchestrationEvidencePackReader{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		client:  client,
	}
}

// newChampionEvidencePackReader 按环境变量装配证据包客户端（与异步任务面同源
// 同义：`ORCHESTRATION_URL` 未配置 ⇒ 返回 nil，读面照常注册、请求时如实 503）。
func newChampionEvidencePackReader(logger zerolog.Logger) championEvidencePackReader {
	baseURL := strings.TrimSpace(os.Getenv("ORCHESTRATION_URL"))
	if baseURL == "" {
		logger.Warn().Msg("ORCHESTRATION_URL not set — champion evidence pack is unavailable (503); 证据账本按 run 存证据，core 不会猜")
		return nil
	}
	reader := newOrchestrationEvidencePackReader(baseURL, os.Getenv("ORCHESTRATION_SERVICE_TOKEN"), nil)
	logger.Info().
		Str("url", baseURL).
		Bool("authenticated", reader.token != "").
		Msg("champion evidence pack reader configured (GET /api/runs/{id}/evidence-pack)")
	return reader
}

// evidencePackBody 是端点响应体（200 / 503 同形，503 多 error + code）。
type evidencePackBody struct {
	RunID string              `json:"run_id"`
	Items []evidence.PackItem `json:"items"`
	Error string              `json:"error,omitempty"`
	Code  string              `json:"code,omitempty"`
}

// Pack 实现 `championEvidencePackReader`。
//
// 状态码到语义的映射是这一段的核心（任何一格错了，三态就会互相污染）：
//
//	200                → 逐类结论（absent 也是结论）
//	503 evidence_unavailable → ErrChampionEvidenceUnavailable，且保留 items 的 reason
//	404 job_not_found  → ErrChampionEvidenceRunUnknown（账本不认识这个 run，仍不是 absent）
//	其它状态 / 传输失败 → ErrChampionEvidenceUnavailable
func (r *orchestrationEvidencePackReader) Pack(ctx context.Context, runID string) (evidence.Pack, error) {
	if r == nil || r.baseURL == "" {
		return evidence.Pack{}, fmt.Errorf("%w: 证据包读面未接线", ErrChampionEvidenceUnavailable)
	}
	if strings.TrimSpace(runID) == "" {
		return evidence.Pack{}, fmt.Errorf("%w: 缺少 run 坐标", ErrChampionEvidenceUnavailable)
	}

	endpoint := r.baseURL + fmt.Sprintf(championEvidencePackPath, url.PathEscape(runID))
	reqCtx, cancel := context.WithTimeout(ctx, championEvidenceTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return evidence.Pack{}, fmt.Errorf("%w: 构造请求失败：%v", ErrChampionEvidenceUnavailable, err)
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		// 超时与连接失败都是「这次读不到」，不是「账本说没有」。
		return evidence.Pack{}, fmt.Errorf("%w: 读取 %s 失败（超时或连接失败）：%v",
			ErrChampionEvidenceUnavailable, endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return evidence.Pack{}, fmt.Errorf("%w: 读取响应体失败：%v", ErrChampionEvidenceUnavailable, readErr)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var payload evidencePackBody
		if err := json.Unmarshal(body, &payload); err != nil {
			return evidence.Pack{}, fmt.Errorf("%w: 响应不是合法 JSON：%v", ErrChampionEvidenceUnavailable, err)
		}
		pack := evidence.Pack{RunID: payload.RunID, Items: payload.Items}
		// 自检：空 items / 状态与字段互斥被破坏都说明读面坏了，不能当成「没有证据」。
		if err := pack.Validate(); err != nil {
			return pack, fmt.Errorf("%w: 证据包不自洽：%v", ErrChampionEvidenceUnavailable, err)
		}
		return pack, nil
	case http.StatusServiceUnavailable:
		var payload evidencePackBody
		_ = json.Unmarshal(body, &payload)
		pack := evidence.Pack{RunID: payload.RunID, Items: payload.Items}
		reason := strings.TrimSpace(payload.Error)
		if reason == "" {
			reason = "服务端报证据读不到（未给出说明）"
		}
		return pack, fmt.Errorf("%w: %s", ErrChampionEvidenceUnavailable, reason)
	case http.StatusNotFound:
		// run 未知也属于「读不到」：它同时满足两个哨兵，合并层据此报 unavailable，
		// 而不是替账本断言「这个 run 没有证据」。
		return evidence.Pack{}, fmt.Errorf("%w: 证据账本里没有这个 run %s（%w）",
			ErrChampionEvidenceUnavailable, runID, ErrChampionEvidenceRunUnknown)
	default:
		return evidence.Pack{}, fmt.Errorf("%w: 端点返回 %d", ErrChampionEvidenceUnavailable, resp.StatusCode)
	}
}

// championEvidenceClass 是四类证据之一在 **core 读取面**上的结论。
//
// 与 `evidence.Status` 同名同值，但语义收窄一格：core 报 `present` 的含义是
// 「这一类已经能喂给闸门」，不是「账本里有坐标」。今天四类里没有一类能满足
// 后者（见文件头第 3 条），所以生产读面不会出现 `present` —— 这不是没做，
// 是不把「有坐标」冒充「有结论」。
type championEvidenceClass struct {
	Class  evidence.Class  `json:"class"`
	Status evidence.Status `json:"status"`
	Ref    string          `json:"ref,omitempty"`
	Hash   string          `json:"hash,omitempty"`
	Reason string          `json:"reason,omitempty"`
}

// identityClassOf 回答 `strategy_identity`：来源是因子登记面（`CatalogEntry`）。
//
// 登记面只登记「定义版本哈希 + 状态」；champion 七项里的 `run_spec_hash` /
// `data_version` / `seed` / `comparison` 起止不在其中。七项不齐就不能报
// `present`（半份身份被读成冻结身份，比没有身份更糟），也不拿零值补齐 ——
// 因此如实报 `absent` 并把「登记面没有哪几项」写进 reason。
func identityClassOf(entry mining.CatalogEntry) championEvidenceClass {
	return championEvidenceClass{
		Class:  evidence.ClassStrategyIdentity,
		Status: evidence.StatusAbsent,
		Reason: fmt.Sprintf("因子登记面只登记了 %s 的定义版本哈希（%s）与状态，缺 run_spec_hash / data_version / seed / comparison 起止；champion 七项不齐，不合成身份",
			entry.Name, entry.VersionHash),
	}
}

// v1ElementsClassOf 回答 `v1_elements`：来源是 E-V44 的验收报告。
//
// 仓内现状（2026-12-01 实测）：`reports/v2/E-V44-1/` 只有
// `k3-authority-firewall.md`（事件引擎 + 风控两道），`E-V44-2` / `E-V44-3`
// 目录不存在，也没有机器可读的验收读面。五要素里还有三项没有报告，所以
// 这一类是 `absent`（确实没有），不是 `unavailable`（读不到）。
func v1ElementsClassOf() championEvidenceClass {
	return championEvidenceClass{
		Class:  evidence.ClassV1Elements,
		Status: evidence.StatusAbsent,
		Reason: "E-V44 验收只有 reports/v2/E-V44-1/k3-authority-firewall.md（事件引擎 + 风控防火墙两腿），E-V44-2 / E-V44-3 不存在，且没有机器可读的验收读面；文件湖 / 宽表 / OOS+身份 三项无报告",
	}
}

// ledgerClassOf 把证据包里的某一类折成 core 的结论，并在 present 时把结论本体带出来。
//
// 分支刻意分开写：absent / unavailable / present 三态各有自己的理由，绝不
// 互相借道。`present` 只有在**结论齐全且自洽**时才算数：包说 present 但结论缺字段，
// 报 `unavailable` 并点名 —— 既不补默认值（补了就是替账本断言「做完了/通过了」），
// 也不退回「只有坐标」（那会重新变成喂不动的半成品）。
func ledgerClassOf(class evidence.Class, items []evidence.PackItem, cause error, runID string) (championEvidenceClass, *evidence.PackItem) {
	if item, ok := packItemOf(items, class); ok {
		item := item
		switch item.Status {
		case evidence.StatusAbsent:
			reason := strings.TrimSpace(item.Reason)
			if reason == "" {
				reason = "证据账本回答：该 run 没有这一类证据"
			}
			return championEvidenceClass{Class: class, Status: evidence.StatusAbsent, Reason: reason}, nil
		case evidence.StatusUnavailable:
			reason := strings.TrimSpace(item.Reason)
			if reason == "" {
				reason = "证据账本读不到这一类证据"
			}
			return championEvidenceClass{Class: class, Status: evidence.StatusUnavailable, Reason: reason}, nil
		case evidence.StatusPresent:
			if err := item.ValidateConclusion(runID); err != nil {
				return championEvidenceClass{
					Class:  class,
					Status: evidence.StatusUnavailable,
					Reason: "证据包报 present 但结论不完整：" + err.Error(),
				}, nil
			}
			return championEvidenceClass{
				Class:  class,
				Status: evidence.StatusPresent,
				Ref:    item.Ref,
				Hash:   item.Hash,
			}, &item
		}
	}
	if cause != nil {
		return championEvidenceClass{
			Class:  class,
			Status: evidence.StatusUnavailable,
			Reason: "证据包读不到：" + cause.Error(),
		}, nil
	}
	// 读到包了却没有这一类：包形状与契约不一致，同样按「读不到」处理。
	return championEvidenceClass{
		Class:  class,
		Status: evidence.StatusUnavailable,
		Reason: "证据包没有给出这一类（与 contracts 的形状不一致）",
	}, nil
}

// shadowComparisonOf 把包里的影子对照结论映射成闸门的输入（字段一一对应，不改写）。
func shadowComparisonOf(item evidence.PackItem) *champion.ShadowComparison {
	conclusion := item.Shadow
	return &champion.ShadowComparison{
		ReportRef:            item.Ref,
		Completed:            conclusion.Complete,
		Basis:                conclusion.Basis,
		BaselineVersionHash:  conclusion.BaselineVersionHash,
		CandidateVersionHash: conclusion.CandidateVersionHash,
		MetricsTotal:         conclusion.MetricsTotal,
		MetricsFailed:        conclusion.MetricsFailed,
	}
}

// oosConclusionOf 把包里的样本外结论映射成闸门的输入。
func oosConclusionOf(item evidence.PackItem) *champion.OOSConclusion {
	conclusion := item.OOS
	return &champion.OOSConclusion{
		ReportRef:            item.Ref,
		Completed:            conclusion.Completed,
		Passed:               conclusion.Passed,
		Basis:                conclusion.Basis,
		CandidateVersionHash: conclusion.CandidateVersionHash,
	}
}

// packItemOf 按类取条目（同类只应有一条，契约拒重复）。
func packItemOf(items []evidence.PackItem, class evidence.Class) (evidence.PackItem, bool) {
	for _, item := range items {
		if item.Class == class {
			return item, true
		}
	}
	return evidence.PackItem{}, false
}

// unavailableEvidenceClasses 列出读不到的类别名（保持包内顺序，报文稳定）。
func unavailableEvidenceClasses(classes []championEvidenceClass) []string {
	out := make([]string, 0, len(classes))
	for _, class := range classes {
		if class.Status == evidence.StatusUnavailable {
			out = append(out, string(class.Class))
		}
	}
	return out
}

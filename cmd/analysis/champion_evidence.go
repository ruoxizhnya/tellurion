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
	// Elements 是**逐项**结论（目前只有 v1_elements 用：五要素必须各报各的，
	// 折叠成一句「V1 未完成」等于让调用方自己去猜缺哪一项）。
	Elements []championEvidenceElement `json:"elements,omitempty"`
}

// championEvidenceElement 是 V1 五要素**之一**的结论。
//
// 三态在这里仍是三态：`present` 必须带证据坐标（`refs`），`absent` 必须写清
// 缺什么（`missing`）。没有第二种「差不多有」。
type championEvidenceElement struct {
	// Element 是要素名（与闸门缺失清单里的 `v1_elements.<name>` 同名）。
	Element string `json:"element"`
	// Label 是人读的要素说明。
	Label string `json:"label"`
	// Status 是这一项今天的真实状态。
	Status evidence.Status `json:"status"`
	// Refs 是证据坐标（文件 + 节）；`present` 时不得为空。
	Refs []string `json:"refs,omitempty"`
	// TestCommand 是该要素的机器判据（可执行的写明命令，不可执行的写明归属仓）。
	TestCommand string `json:"test_command,omitempty"`
	// Missing 是缺席时缺什么（`absent` 时不得为空）。
	Missing string `json:"missing,omitempty"`
	// Note 是「有，但带保留」的说明（`present` 时可为空；有保留必须写）。
	Note string `json:"note,omitempty"`
}

// identityClassOf 回答 `strategy_identity`：来源是因子登记面（`CatalogEntry`）。
//
// 登记面从 B5 起可以登记 run 身份（`run_spec_hash` / `dataset_snapshot_hash` /
// `data_version` / `seed` / `comparison`）。这一段只做两件事：
//
//   - 登记了身份 ⇒ 把七项拼成 `champion.Identity`，**交给 `Identity.Validate()`
//     判齐不齐**（唯一裁判，不在读面另写一份必填清单）；
//   - 没登记 / 不齐 ⇒ 如实 `absent` 并点名缺什么，**不合成半份身份**。
//
// seed 为 nil 时直接缺席：`champion.Identity.Seed` 是 int64，把 nil 读成 0 就是
// 替 run 断言一个它没用过的随机源（「缺了」与「就是 0」必须可区分）。
func identityClassOf(entry mining.CatalogEntry) (championEvidenceClass, *champion.Identity) {
	absent := func(reason string) (championEvidenceClass, *champion.Identity) {
		return championEvidenceClass{
			Class:  evidence.ClassStrategyIdentity,
			Status: evidence.StatusAbsent,
			Reason: reason,
		}, nil
	}

	if entry.RunIdentity == nil {
		return absent(fmt.Sprintf("因子登记面里 %s 这一版（%s）没有登记 run 身份：缺 run_spec_hash / dataset_snapshot_hash / data_version / seed / comparison（段别 + 起止）；champion 七项不齐，不合成身份",
			entry.Name, entry.VersionHash))
	}
	if entry.RunIdentity.Seed == nil {
		return absent(fmt.Sprintf("因子登记面里 %s 这一版登记了 run 身份但 seed 为空：seed=0 与「没给」是两件事，不拿 0 代替", entry.Name))
	}

	identity := champion.Identity{
		StrategyRef:         string(entry.Name),
		VersionHash:         entry.VersionHash,
		RunSpecHash:         entry.RunIdentity.RunSpecHash,
		DatasetSnapshotHash: entry.RunIdentity.DatasetSnapshotHash,
		DataVersion:         entry.RunIdentity.DataVersion,
		Seed:                *entry.RunIdentity.Seed,
		Comparison: champion.Comparison{
			CommissionRate: entry.RunIdentity.Comparison.CommissionRate,
			SlippageRate:   entry.RunIdentity.Comparison.SlippageRate,
			StartDate:      entry.RunIdentity.Comparison.StartDate,
			EndDate:        entry.RunIdentity.Comparison.EndDate,
		},
	}
	if err := identity.Validate(); err != nil {
		return absent(fmt.Sprintf("因子登记面里 %s 这一版的 run 身份不齐全（%v）：不合成半份身份", entry.Name, err))
	}
	return championEvidenceClass{
		Class:  evidence.ClassStrategyIdentity,
		Status: evidence.StatusPresent,
		Ref:    fmt.Sprintf("factor-registry:%s@%s", entry.Name, entry.VersionHash),
		Hash:   identity.RunSpecHash,
		Reason: fmt.Sprintf("%s 段的比较窗口 %s..%s，seed=%d，数据版本 %s",
			entry.RunIdentity.Comparison.Segment, entry.RunIdentity.Comparison.StartDate,
			entry.RunIdentity.Comparison.EndDate, identity.Seed, identity.DataVersion),
	}, &identity
}

// V1 五要素的要素名（与闸门缺失清单 `v1_elements.<name>` 同名）。
const (
	v1ElementFileLake      = "file_lake"
	v1ElementWideTable     = "wide_table"
	v1ElementEventEngine   = "event_engine"
	v1ElementRiskFirewall  = "risk_firewall"
	v1ElementOOSAndID      = "oos_and_identity"
	v1EvidenceFirewallFile = "reports/v2/E-V44-1/k3-authority-firewall.md"
	// v1EvidenceRealStackFile 是五要素的**真栈实测**记录（2026-12-01，analysis 重建到 HEAD
	// 后逐项探测）；登记面的状态以它为准，进程内测试不能再当 `present` 的唯一依据。
	v1EvidenceRealStackFile = "reports/v2/E-V44-1/real-stack.md"
	// v1EvidenceOOSFile 是 OOS 一档的真栈 WFA 报告（E-V44-2）。
	v1EvidenceOOSFile = "reports/v2/E-V44-2/oos.md"
	// v1EvidenceIdentityFile 是身份一档的**单元 + 库层**证据（E-V44-3，2026-12-07 入库）。
	// 它自己 §6 写明 HTTP 真栈探针 environment_failed —— 有报告不等于真栈闭合。
	v1EvidenceIdentityFile = "reports/v2/E-V44-3/real-stack.md"
)

// v1Elements 是 V1 五要素**今天**的证据盘点（只读、不生成）。
//
// 每项各自报状态：有的给坐标（报告文件 + 节 + 机器判据），没有的写清缺什么。
// 这份清单不允许为了「让闸门变绿」去补一份看起来像验收的报告 —— 状态就是事实本身：
// E-V44-3 已入库，所以 oos_and_identity 的理由改指向它，但它的真栈腿是
// `environment_failed`，状态仍是 absent（有报告 ≠ 真栈闭合）。
//
// 判据 `TestV1ElementsReport` 会逐项核对：`present` 的坐标文件必须真的存在、
// `absent` 的必须写明缺什么；谁把某一项改成 present 却没有证据，测试当场红。
func v1Elements() []championEvidenceElement {
	return []championEvidenceElement{
		{
			Element:     v1ElementFileLake,
			Label:       "文件湖（Parquet 往返 + 身份，I-V44.P1）",
			Status:      evidence.StatusAbsent,
			TestCommand: "tellurion-data: go test ./internal/lake -v（不在本仓）",
			Missing:     "真栈不可达（" + v1EvidenceRealStackFile + " §2）：data-service 容器内无 parquet 文件、无 lake 目录（find / -name '*.parquet' 为空，/app 只有二进制），market schema 无 lake/parquet 表，core 数据集读面 502 dataset_snapshot_contract_invalid（data-service 响应缺 fallback）。I-V44.P1 的落点在 tellurion-data 的 internal/lake，不在本栈链路上",
		},
		{
			Element:     v1ElementWideTable,
			Label:       "宽表（hypertable 扩展 + EXPLAIN，I-V44.P2）",
			Status:      evidence.StatusAbsent,
			TestCommand: "tellurion-data: go test ./internal/timescale -v（不在本仓）",
			Missing:     "真栈不可达（" + v1EvidenceRealStackFile + " §3）：栈库 pg_extension 只有 plpgsql（无 timescaledb），data-service 显式 DATA_TIMESCALE_VERIFY=off；钉版本库 127.0.0.1:15433 有 timescaledb 2.17.2 与 verify.smoke_ticks，但不在本栈链路（analysis 连的是 15432 的 pg）。要可观测必须另起 data-service 指向 15433，超出「只动 analysis 一个容器」的约束",
		},
		{
			Element:     v1ElementEventEngine,
			Label:       "事件引擎（K1 两次 run 逐位一致，I-V44.P3）",
			Status:      evidence.StatusAbsent,
			TestCommand: "go test ./e2e/v2 -run TestK3Authority -v（进程内，非真栈）",
			Missing:     "真栈不可达（" + v1EvidenceRealStackFile + " §4）：event_kernel 已于 K3 注册（2026-12-09，K2 六组制度对拍已过，`kernel:\"event_kernel\"` 不再 400），但本归档未重建镜像、未在真栈跑 event run，且 K3 权威切换未完成 —— 事件内核产物目前只作 reference；进程内 TestK3Authority 只证度量权威标签与可重放性，不能当事件内核的真栈/权威证据。缺的不是接线，是「真栈 event run + 权威切换」两件证据",
		},
		{
			Element:     v1ElementRiskFirewall,
			Label:       "风控防火墙（四闸门可失败用例，I-V44.P4）",
			Status:      evidence.StatusPresent,
			Refs:        []string{v1EvidenceRealStackFile + " §5", v1EvidenceFirewallFile + " §3"},
			TestCommand: "go test ./e2e/v2 -run TestFirewallChain -v",
			Note:        "真栈正面证据只到「链路装配并拒绝」：POST /api/execution/orders → 422 risk_rejected、GET /api/risk/breaker → 200 clear/persisted、GET /api/risk/metrics → 200。保留两点：① 订单在取价环节即被拒（今日非交易日、库内最新行情 2026-11-13），边界/流动性/冷静期/熔断四道门在真栈上未被评估；② run provenance 的 risk_rules_hash 为空串（内置限额），规则集身份未随 run 记录",
		},
		{
			Element:     v1ElementOOSAndID,
			Label:       "OOS + 身份（报告 + 门禁 + 冻结，I-V44.P5/P6）",
			Status:      evidence.StatusAbsent,
			TestCommand: "POST /api/walkforward（真栈；报告 " + v1EvidenceOOSFile + "）；身份一档见 " + v1EvidenceIdentityFile + "（单元 + 库层，非 HTTP 真栈）",
			Missing: "E-V44-2 已产出（" + v1EvidenceOOSFile + "：真栈 WFA，oos_status=locked / oos_valid=true，票池与 digest 见报告）；" +
				"E-V44-3 也已在库（" + v1EvidenceIdentityFile + "：身份修复后 §3 六条用例 PASS、§4 真实 PG 六行 version_hash 非空且与契约编码器逐字复算相等）。" +
				"但身份一档仍不闭合两点：① 该报告 §6 明确 **HTTP 真栈探针 environment_failed** —— 「线上栈产出的 version_hash 非空」尚未取得；" +
				"② provenance 的 risk_rules_hash 仍为空串（内置限额），身份只覆盖策略代码一维。两条都取得前本要素不得报 present（" + v1EvidenceRealStackFile + " §6）",
		},
	}
}

// v1ElementsGateInput 把逐项结论里**确实有证据**的项映射成闸门输入。
//
// 只映射 present 且带坐标的项；absent 的项保持空串，让闸门逐项点名缺失。
// 这里不做任何「先填上再说」：闸门对 V1 的要求是「五项都有坐标」，空串就是
// 没有，坐标就是那一份报告的具体章节。
func v1ElementsGateInput(elements []championEvidenceElement) champion.V1Elements {
	var out champion.V1Elements
	for _, element := range elements {
		if element.Status != evidence.StatusPresent || len(element.Refs) == 0 {
			continue
		}
		ref := element.Refs[0]
		switch element.Element {
		case v1ElementFileLake:
			out.FileLake = ref
		case v1ElementWideTable:
			out.WideTable = ref
		case v1ElementEventEngine:
			out.EventEngine = ref
		case v1ElementRiskFirewall:
			out.RiskFirewall = ref
		case v1ElementOOSAndID:
			out.OOSAndIdentity = ref
		}
	}
	return out
}

// v1ElementsClassOf 回答 `v1_elements`：五要素逐项，一项一行。
//
// 聚合状态只在**五项全有证据**时才是 `present`；否则 `absent`，并在 reason 里
// 逐项列出各自状态（`present` 的项在 `elements` 里各自带坐标）。这与闸门的
// 「五要素逐项点名」同一口径：缺一项，V1 就不成立。
func v1ElementsClassOf() championEvidenceClass {
	elements := v1Elements()
	absent := make([]string, 0, len(elements))
	summary := make([]string, 0, len(elements))
	for _, element := range elements {
		if element.Status != evidence.StatusPresent {
			absent = append(absent, element.Element)
		}
		summary = append(summary, fmt.Sprintf("%s=%s", element.Element, element.Status))
	}
	if len(absent) == 0 {
		return championEvidenceClass{
			Class:    evidence.ClassV1Elements,
			Status:   evidence.StatusPresent,
			Reason:   "V1 五要素逐项齐备：" + strings.Join(summary, "；"),
			Elements: elements,
		}
	}
	return championEvidenceClass{
		Class:  evidence.ClassV1Elements,
		Status: evidence.StatusAbsent,
		Reason: fmt.Sprintf("V1 五要素缺 %d 项（%s），逐项状态：%s",
			len(absent), strings.Join(absent, "、"), strings.Join(summary, "；")),
		Elements: elements,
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
		// 口径指纹必须过桥：包里一直带着它（contracts 的
		// `ShadowComparisonPayload.ShadowSpecHash`），此前这里没映射，
		// 于是闸门即便想判「两侧同口径」也看不见这枚指纹。数据在、链断了。
		ShadowSpecHash: conclusion.ShadowSpecHash,
		MetricsTotal:   conclusion.MetricsTotal,
		MetricsFailed:  conclusion.MetricsFailed,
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

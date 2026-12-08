// Package persistence 持有存储层与回测引擎之间共享的**行形状**。
//
// 为什么单独成包（SVC-CORE-RUN-RETIRE ③，2026-11-10）：`pkg/backtest` 不再
// import `pkg/storage`（改为端口注入），而端口方法的签名必须与 PG 实现逐字段
// 一致。把两侧共用的记录类型放在这个叶子包里，`pkg/storage` 用类型别名导出
// （外部 API 与旧调用方不变），`pkg/backtest` 直接引用——于是
// `*storage.PostgresStore` 能**结构化满足** `backtest.Storage`，不需要转换层，
// 也不会为了一个签名把整张表类型复制两份。
//
// 除了行形状，本包还承载**两侧必须同源**的少量身份规则（`GateOrderIdentity`
// 的可比性判定）：规则复制两份就等于两份真相，而这份规则恰好卡在一个
// 反向导入会成环的位置上（`pkg/storage` ⇸ `pkg/backtest`）。
package persistence

import (
	"time"

	"tellurion/pkg/risk"
)

// RunProvenanceRecord 是 quant.run_provenance 的一行。
//
// 列清单由 QT-63 ③-⑦ 固定；新增列要先过那张单。RiskRulesHash 可空
// （QT-42 预留：风控规则版本化之后才有人填）。
type RunProvenanceRecord struct {
	RunID               string `json:"run_id"`
	RunSpecHash         string `json:"run_spec_hash"`
	DatasetSnapshotHash string `json:"dataset_snapshot_hash"`
	ArtifactHash        string `json:"artifact_hash"`
	VersionHash         string `json:"version_hash"`
	StrategyRefInput    string `json:"strategy_ref_input"`
	ParamsJSON          []byte `json:"params_json"`
	ParamsHash          string `json:"params_hash"`
	Seed                int64  `json:"seed"`
	Kernel              string `json:"kernel"`
	EngineVersion       string `json:"engine_version"`
	FillTiming          string `json:"fill_timing"`
	RiskRulesHash       string `json:"risk_rules_hash,omitempty"`
	// DefinitionHash 是本 run 绑定的 V3 策略定义身份（`StrategyDefinition.definition_hash`）。
	//
	// 空串**不是**「没有这回事」：它与 DefinitionBinding 一起构成两值事实
	// （V3A-03 / R2-1）。白皮书 §5.4 要求「任何订单都必须能回溯到策略版本」，
	// 所以这里同时记「值」和「这份值是怎么来的」——只记值会让 legacy 行看起来像
	// 已绑定，只记状态又查不到绑定到哪一版。
	DefinitionHash string `json:"definition_hash,omitempty"`
	// DefinitionBinding 是绑定状态，两值闭集：
	//   - `bound`：调用方给了 64 位小写 hex 的 definition_hash；
	//   - `unbound`：没有提供（legacy / 非协议 run）——**不得**当作已验证。
	// 口径照 `LockedParams{Verified,Unverifiable,Unrecorded}`：缺失也是一种事实，
	// 要显式落库，不能让空串冒充绑定。
	DefinitionBinding string `json:"definition_binding"`
	// ProtocolHash 是本 run 所属研究协议的哈希（V3A-05 / R2-3，`ResearchProtocolHash`）。
	//
	// 与 DefinitionHash 同一套两值事实口径：空串不是「没有这回事」，要与
	// ProtocolBinding 一起读；只记值会让 legacy 行看起来像「协议已绑定」。
	// 它**不参与** run_spec_hash（与 DefinitionHash 同一条纪律：run_spec 是引擎
	// 输入口径，研究协议是另一层身份，两者正交）。
	ProtocolHash string `json:"protocol_hash,omitempty"`
	// ProtocolBinding 是协议绑定状态，两值闭集（`bound` / `unbound`）。
	ProtocolBinding string `json:"protocol_binding"`
	// UniverseRef 是本 run 所用研究宇宙的引用（V3A-05 / R2-3，`UniverseSpec` 的身份）。
	//
	// 它是不透明引用（通常是 `orchestration://…`），不是股票池本身：股票池由
	// run_spec_hash 覆盖，这里记的是「研究协议里的哪一个 universe 定义」。空 = 未提供。
	UniverseRef string `json:"universe_ref,omitempty"`
	// LabelRef 是本 run 所用标签定义的引用（V3A-05 / R2-3，`LabelSpec` 的身份）。
	// 空 = 未提供。
	LabelRef  string    `json:"label_ref,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DefinitionBinding 的两值（V3A-03 / R2-1）。
const (
	// DefinitionBound：本行带合法的 definition_hash。
	DefinitionBound = "bound"
	// DefinitionUnbound：本行没有 definition_hash（legacy 或非协议 run）。
	// 读面必须原样给出它，不得回落成 bound。
	DefinitionUnbound = "unbound"
)

// 锁定参数的校验结论（V-40 · `CORE-V2-V40-LOCKED-PARAMS-RECORD`）。
//
// 为什么是三态而不是布尔：一次 run 的锁定值只在**两个不同的时刻**被比对过
// —— 要么在入口请求内（同一进程、比对完紧接着执行），要么只在创建期比过一次、
// 真正执行发生在另一个进程（异步回测车道：core 提交编排 → worker 领取执行）。
// 把后者记成 verified，就是这一轮反复在杀的那个失败模式：缺了却长得像有。
const (
	// LockedParamsVerified：锁定值与实际参数在同一请求内逐键比对过，且执行
	// 紧随其后（同步回测；技能宿主也走 core 的同一条同步入口）。
	LockedParamsVerified = "verified"
	// LockedParamsUnverifiable：锁定值只在**创建期**比对过，执行在另一个进程，
	// 那里没有锁定块可复验（异步回测车道）。内部状态名即
	// `locked_params_unverifiable`。
	LockedParamsUnverifiable = "unverifiable"
	// LockedParamsUnrecorded：本字段引入之前落库的存量行。它既不是「已验证」
	// 也不是「不可验证」，而是「没记」——读面必须原样给出它，不得回落成
	// verified（回落就是替存量行编造一个结论）。
	LockedParamsUnrecorded = "unrecorded"
)

// GateOrderIdentity 是一条 run 所用**闸门顺序**的身份（V-42.P4）。
//
// 为什么放在这个共用叶子包，而不是留在 `pkg/backtest`：结果面的写入门径
// （`pkg/storage`）与回测侧的 provenance 必须用**同一条**可比性规则，而
// `pkg/storage` 不能 import `pkg/backtest` —— 后者的测试是内部测试包
// （`package backtest`）且 import `pkg/storage`，反向导入即测试期成环。
// 所以身份与规则各留一份实现放在两侧都能用的包里；裁决见
// `docs/design/adr-046-amendment-gate-order.md` §3。
type GateOrderIdentity struct {
	Version string
	Hash    string
}

// Empty 报告身份是否两列皆缺（存量行 / 从未登记）。
func (g GateOrderIdentity) Empty() bool {
	return g.Version == "" && g.Hash == ""
}

// RequireComparable 判定「按当前实现重算」是否可比。
//
// 版本或摘要任何一处与当前实现不一致（含身份缺失）⇒ `risk.ErrGateOrderIncomparable`。
// 拒绝重算，不是「按新顺序再跑一遍」：两份顺序不同的数字不可直接比较，静默重跑
// 会把不可比洗成可比。
func (g GateOrderIdentity) RequireComparable() error {
	return risk.RequireGateOrder(g.Version, g.Hash)
}

// CurrentGateOrderIdentity 是**本进程当前实现**的闸门顺序身份。
//
// 写入一条新结论时，它给出的就是这份结论真实的身份（唯一来源 `pkg/risk`，
// 不手抄字串）。它不是「没想清楚时的默认值」：签名仍然强制每条写入路径
// 显式传参，这里只是把「当前实现」这件事收敛到一处。
func CurrentGateOrderIdentity() GateOrderIdentity {
	return GateOrderIdentity{Version: risk.GateOrderVersion, Hash: risk.GateOrderHash()}
}

// 结果面上门序身份的可读状态（读面口径）。
const (
	// GateOrderRegistered：结果行带着完整的门序版本 + 摘要。
	GateOrderRegistered = "registered"
	// GateOrderUnrecorded：本列引入之前落库的存量行。它既不是「当前版本」也
	// 不是「旧版本」，而是「没记」——读面必须原样给出它。
	GateOrderUnrecorded = "unrecorded"
)

// GateOrderStatusOf 把结果面两列折成读面状态。
//
// 两列皆空 = 未登记。**不得**回落成当前实现版本：那是替一条从没记过顺序的
// run 编造一个身份，正是这一轮在杀的那个失败模式。
func GateOrderStatusOf(version, hash string) string {
	if version == "" && hash == "" {
		return GateOrderUnrecorded
	}
	return GateOrderRegistered
}

// AdjustmentAnchor 是一个 symbol 在某段回测区间起点的复权基准。
//
// 身份是 (symbol, start_date)：同一区间重跑必须得到同一组锚点，否则价格刻度
// 会随运行漂移。写入口径是首写者胜（ON CONFLICT DO NOTHING）。
type AdjustmentAnchor struct {
	Symbol       string    `json:"symbol"`
	AnchorDate   time.Time `json:"anchor_date"`
	AnchorClose  float64   `json:"anchor_close"`
	SeriesDigest string    `json:"series_digest"`
}

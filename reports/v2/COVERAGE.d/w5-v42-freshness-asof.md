# V2.0 · I-V42.P4 输入新鲜度的 as-of 判据（core 腿）· core 仓登记

- 会话/任务：`CORE-V2-W5-V42-FRESHNESS-ASOF`（2026-12-01）
- 设计点 `I-V42.P4`（闸门链否决类第一道「输入新鲜度」的取数口与判据），验收 `E-V42-7`
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 `I-V42.P4`、§3 `E-V42-7`
- 本会话文件域：`pkg/risk/{reference_quote.go,freshness_session.go,reference_quote_test.go,freshness_session_test.go}`、`cmd/analysis/wiring/{risk_gate.go,risk_gate_quote_test.go}`、`reports/v2/E-V42-7/`、`docs/{TASKS.md,ARCHITECTURE.md}`、`docs/design/adr-046-amendment-gate-order.md`、`internal/repoguard/v2_evidence_test.go`（白名单同步）

## [T] 单测证据

- `E-V42-7` — 「输入新鲜度的 as-of 判据」。参考价端口补 as-of：`ReferenceQuote{Price,AsOf,Source}`
  + `ReferenceQuoteReader`；**`AsOf` 零值 = 该源无法证明新鲜**，`Validate` 四拒（价非法 /
  来源未登记 / 缺 as-of / as-of 在未来）**无例外分支**。判据是**两条上界同时满足**：
  ① 交易龄（只累计 `[asOf, decision]` 与「交易日 × 交易时段」的交集，午休/隔夜/周末/节假日
  不加龄）≤ `MaxTradingAge`；② 墙钟龄（`decision - asOf`，不看开不开市）≤ `MaxWallAge`
  —— 第二条专拦「节前收盘价在节后开市」（那一档交易龄恰为 0）。**两个阈值都不给默认值**
  （零值即装配失败）。三个「不可判」哨兵（`ErrCalendarUnavailable` / `ErrCalendarDayUnknown` /
  `ErrCalendarContradiction`）全部拒绝，绝不折成「新鲜」。**同源纪律**在装配侧用「两源价格
  不同」的替身钉住（`GetLatestPrice`=11 / `Quote.Close`=12 ⇒ 必须取 12）。
  判据：`go test ./pkg/risk -run 'TestTradingAge|TestSessionFreshness|TestReferenceQuote' -count=1`、
  `go test ./cmd/analysis/wiring -run TestReferenceQuote -count=1`、
  `go test ./pkg/risk ./cmd/analysis/wiring -count=1`。
  破坏验证：缺时戳当新鲜 / 陈旧判新鲜 / 非交易时段算错（改回墙钟）/ **摘掉墙钟上界**，
  四刀各自必红，还原后逐字节一致并回绿 —— 见 `reports/v2/E-V42-7/mutation.log`。

## 备注（不计入登记）

- **本条只证新鲜度判据，不证闸门顺序**：门序身份在 `E-V42-4` / `E-V42-6`。**不复用 `E-V42-4`**
  的理由是那条属 `pkg/router` 的 Blend OOS 增益，一条判据不能同时证明两件不相干的事。
- **今天生产必判「不可判」（如实登记）**：`trading.PositionInfo` 结构上无时戳、
  `marketdata.Provider.GetLatestPrice` 只返回 float、分析栈装的是没有 `GetLatestQuote` 的
  `DataAdapter`；`GetOHLCV` 的 `VisibleAt` 依赖取数路径声明 PIT 时刻，遗留路径为零值。
  不为此加假时戳。
- **未接线**：`pkg/risk/order_chain.go` 与 `cmd/analysis/handlers_execution*.go` 本单不碰
  （另一会话在真栈验证），接进闸门链另立 `CORE-V2-W5-V42-FRESHNESS-WIRING`。

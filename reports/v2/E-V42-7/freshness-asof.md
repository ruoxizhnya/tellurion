# E-V42-7 · 输入新鲜度的 as-of 判据（core 腿）

- 日期：2026-12-01
- 任务单：`CORE-V2-W5-V42-FRESHNESS-ASOF`（`docs/TASKS.md`）
- 设计归属：`I-V42.P4`（闸门链的否决类第一道「输入新鲜度」）的 core 落点。
- **本条只证「输入新鲜度判据」，不证「闸门顺序」**：门序身份与顺序不可比在 `E-V42-4` /
  `E-V42-6`，两者互不背书。**不复用 `E-V42-4`** 的理由：那条是 `pkg/router` 的 Blend OOS
  增益（`[T]`，2026-12-01 刚按实名订正过），把新鲜度挂在它名下会让一条判据同时证明两件
  不相干的事 —— 以后任一侧改坏都会指向错的结论。

## 1. 缺陷现场（施工前实测）

`risk.PortfolioReader.ReferencePrice(ctx, symbol) (float64, error)` 只给价格、**不给时戳**。
手工单没有预测（`PredictionAsOf` 恒零），行情腿的时戳又无处可取，于是「这个价是多少
分钟前的」在整条链上**无从判断**：新鲜度门缺的不是接线，是输入。

| 取数档 | 今天的实现 | 能否给 as-of |
|---|---|---|
| 持仓现价 | `trading.PositionInfo.CurrentPrice`（`pkg/trading/trader.go:187-197`） | **不能**：该结构没有任何时间字段 |
| 行情快照 | `marketdata.RealtimeProvider.GetLatestQuote → Quote.Timestamp` | 能（价与时刻同在一条 `Quote`） |
| K 线 | `domain.OHLCV.VisibleAt`（PIT 可见时刻，日线=当日 15:00 CST） | 能（前提是该取数路径声明了 `VisibleAt`；遗留路径零值） |
| 最新价 | `marketdata.Provider.GetLatestPrice → float64` | **不能**：只返回价格 |

## 2. 交付

### 2.1 端口扩展（`pkg/risk/reference_quote.go`）

- `ReferenceQuote{Price, AsOf, Source}` + `ReferencePriceSource`（`broker_position` /
  `realtime_quote` / `market_bar`）。
- **`AsOf` 零值 = 该源无法证明新鲜**，不是「当前」。`Validate` 四拒、无例外分支：
  价非法 / 来源未登记 / 缺 as-of / as-of 晚于决策时刻（前视泄漏不是「更新鲜」）。
- `ReferenceQuoteReader{ ReferenceQuote(ctx, symbol, decision) }`：`decision` 显式传入
  （不读 `time.Now`，ADR-044 D3）。
- **同源纪律**：as-of 只能来自产出被采纳价格的**同一次取数**。类型层写死三档的取数形态，
  判据层用「两源价格不同」的替身钉住（见 §3 的 `TestReferenceQuotePriceAndAsOfComeFromSameQuote`）：
  实现一旦改成 `GetLatestPrice` 定价 + `GetLatestQuote` 配时刻，价格就对不上（11 vs 12）。

### 2.2 判据（`pkg/risk/freshness_session.go`）

- **多旧算陈旧 —— 两条上界，同时满足才算新鲜**：
  - `MaxTradingAge`（交易龄）：拦「盘中拿了个上午的价」；
  - `MaxWallAge`（墙钟龄）：拦「跨休市拿了个节前的价」。
  两者**都不给默认值**（零值/负数 ⇒ `Validate` 失败）。推荐值只写文档：日线
  `MaxTradingAge=4h` + `MaxWallAge=72h`（72h 的下界不是拍的：周五 15:00→周一 09:30 已 66.5h，
  上界小于它就会把每个周一判陈旧；3 天容得下常规周末、容不下长假）；单日策略
  `MaxTradingAge=30m` + `MaxWallAge=8h`。
- **按交易日还是按墙钟**：**交易时钟**。`TradingAge` 只累计 `[asOf, decision]` 与
  「交易日 × 交易时段」的交集。
- **非交易时段**：不流动。午休、隔夜、周末、节假日一律不加龄 —— 周五 15:00 的收盘价到
  周六上午交易龄是 0，到周一 10:00 才是 1 小时。
- **交易日历**：窄接口 `TradingCalendar{GetTradingDays}`（`marketdata.Provider` 结构化满足）。
  刻意不用 `CheckCalendarExists`：那个口子只答「窗口内有任意一行吗」，周末窗口返回 false，
  拿它判覆盖会把周末误判成不可判。
- **三个「不可判」全部拒绝**（不是「新鲜」，也不是「过期」）：
  1. `ErrCalendarUnavailable` —— 日历取数失败；
  2. `ErrCalendarDayUnknown` —— 决策日是工作日却不在日历里（无法区分「休市」与「日历未同步」）；
  3. `ErrCalendarContradiction` —— as-of 落在工作日盘中、日历却说该日不交易（日历与行情源互相矛盾）。
  另有 `ErrFreshnessUndecidable`（缺 as-of / 缺决策时刻）。

### 2.3 装配（`cmd/analysis/wiring/risk_gate.go`，只增不改）

`LivePortfolioReader.ReferenceQuote` 三档，优先级与 `ReferencePrice` 一致（先持仓、后行情），
但每档只从**同一个对象**取价与时刻；拿不到时戳时返回零 `AsOf` 而不是编一个「现在」。
`latestQuoteProvider` 是窄接口（只有 `*marketdata.RealtimeProvider` 实现），不往
`marketdata.Provider` 加没人实现的方法。`ReferencePrice` 行为一字未动。

## 3. 判据（可机械执行）

```
go test ./pkg/risk -run 'TestTradingAge|TestSessionFreshness|TestReferenceQuote' -count=1
go test ./cmd/analysis/wiring -run 'TestReferenceQuote' -count=1
go test ./pkg/risk ./cmd/analysis/wiring -count=1
```

| 用例 | 钉住的事实 |
|---|---|
| `TestTradingAgeSkipsNonTradingTime` | 同日 30m / 跨午休 1h / 隔夜 1h30m / 周末 0 / 跨周末 4h / 长假 0 |
| `TestSessionFreshnessStaleIsRejected` | 4 交易小时 > 3 小时上限 ⇒ 拒，错误点名实际交易龄；同一份价在周六不误判陈旧 |
| `TestSessionFreshnessWallClockCatchesHolidayPrice` | 常规周末（66.5h）放行；节前收盘价在节后开市（交易龄 0、墙钟 90.5h）**必须判陈旧**；开市后的新价放行 |
| `TestSessionFreshnessRejectsMissingAsOf` | 缺 as-of / 缺决策时刻 ⇒ `ErrFreshnessUndecidable`；未来时戳 ⇒ 拒 |
| `TestTradingAgeUndecidableSources` | 日历读失败 / 决策日缺日历 / 盘中矛盾 三种不可判各一条 |
| `TestSessionFreshnessConfigValidation` | 阈值零值、缺日历/时区/时段、时段重叠都拒绝装配 |
| `TestReferenceQuoteValidate` | 价非法 / 来源未登记 / 缺 as-of / 未来时戳四拒 |
| `TestReferenceQuotePriceAndAsOfComeFromSameQuote` | 同源：价必须取自带时戳的那条 `Quote`（12，不是 `GetLatestPrice` 的 11） |
| `TestReferenceQuoteUntimedBarKeepsZeroAsOf` | bar 未声明 `VisibleAt` 时如实留零，不用 `Date` 或「现在」凑 |

## 4. 破坏验证

四刀见同目录 `mutation.log`（隔离 worktree，逐字节还原）：

1. **缺时戳当新鲜**（`TradingAge` 零 as-of 返回 0）⇒ `TestSessionFreshnessRejectsMissingAsOf` 红；
2. **陈旧判新鲜**（摘掉 `age > MaxTradingAge`）⇒ `TestSessionFreshnessStaleIsRejected` 红；
3. **非交易时段算错**（改回墙钟 `decision.Sub(asOf)`）⇒ 午休/隔夜/周末/跨周末/长假五条红；
4. **摘掉墙钟上界**（`false && wall > MaxWallAge`）⇒ `TestSessionFreshnessWallClockCatchesHolidayPrice` 红
   —— 只判交易龄时，「节前收盘价在节后开市」被当成最新鲜的输入（交易龄恰为 0）。

## 5. 如实缺口（今天生产必判「不可判」）

- **`trading.PositionInfo` 没有时戳**，这是结构性的：持仓档永远只能给零 `AsOf`。不为了让它
  可判去加一个假时戳（那等于伪造市场事实）。
- **`marketdata.Provider.GetLatestPrice` 不返回时刻**，分析栈装的是 `DataAdapter`，它没有
  `GetLatestQuote`（`RealtimeProvider` 未装进分析栈）。
- 剩下的可判路径只有 `GetOHLCV` 的 `VisibleAt`，而它依赖取数路径声明 PIT 可见时刻；
  遗留路径（`Frequency` 同样未声明）给的是零值 ⇒ 仍然不可判。
- 结论：**今天生产链的新鲜度判定一律落在「不可判」并如实点名缺哪一段**，不折成新鲜。
  要让它真的可判，需要行情面提供带时戳的快照（或 broker 持仓带 quote timestamp）——
  这是行情面的产出，不是 core 能自造的。
- **判据的边界（2026-12-01 订正后已收口）**：只判交易龄时，长假前的收盘价在开市那一刻
  交易龄是 0（休市不流动）⇒ 会被判成新鲜。这一档由 `MaxWallAge` 兜住：节前收盘价在节后
  开市**必须判陈旧**（判据 `TestSessionFreshnessWallClockCatchesHolidayPrice`，反证 M4）。
  墙钟上界同时不得误杀常规周末（66.5h ≤ 72h），这条也在同一用例里钉住。
- **未接线**：`pkg/risk/order_chain.go` 与 `cmd/analysis/handlers_execution*.go` 本单未碰
  （另一会话在真栈验证）。接进闸门链另立 `CORE-V2-W5-V42-FRESHNESS-WIRING`。

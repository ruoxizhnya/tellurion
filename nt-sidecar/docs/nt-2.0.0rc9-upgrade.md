# NT 2.0.0rc6 → rc9 升级记录与破坏性变更评估

- 日期：2026-12-01
- 对象：`nt-sidecar`（NautilusTrader 侧车）与它的三处 pin（`requirements.txt` / `Dockerfile` / `docker-compose.yml` 镜像 tag）
- 口径：先把 rc7 / rc8 / rc9 三个预发布版的破坏性变更**逐条**登记影响面，再改 pin，再跑测试与冒烟；测不过照实写，不靠放宽断言过关。

---

## 0. 结论

| 项 | 结论 |
|---|---|
| 升级可行性 | **可升**。rc7/rc8/rc9 均已在 PyPI 发布且未 yank，`cp313` 与 `cp314` 轮子齐备（rc9 另有 `cp315`）。 |
| 必须的前置 | **Python ≥ 3.13**。rc7 起删除 `cp312` 轮子（`Requires-Python` 由 `>=3.12,<3.15` 改为 `>=3.13,<3.15`，rc9 再放宽到 `<3.16`），3.12 解释器**装不上**这个 pin。 |
| 真正打破我们的变更 | **1 条**：rc8「扁平 `BacktestDataConfig` catalog 字段 → `catalog: DataCatalogConfig`」。rc9 上继续传 `catalog_path=` 直接 `TypeError`。 |
| 其余 207 条 | 不触及（适配器面 / Rust-only / 我们没用到的子系统），或有触及但**实测等价**（rc7 的 `batch_deltas` 默认值、rc8 的 `Money` 显示位数、rc9 的 `Price` 精度构造、rc9 的 native `on_start`）。 |
| 数值等价性 | rc6 与 rc9 在**同一 catalog、同一 RunSpec** 下的侧车输出**逐字节相同**（两条腿：`buy_and_hold` 与 `weight_replay`，见 §4）。 |
| 遗留尾巴 | 无阻塞项。未覆盖项在 §7 逐条列明（K15 双腿门未重跑、export 真取数未跑、compose 宿主网络形态未实跑），每条都写清为什么这轮不需要它。 |

---

## 1. 事实基线

| 维度 | rc6（原 pin） | rc9（新 pin） |
|---|---|---|
| PyPI 发布 | 2026-10-04 | 2026-11-10 |
| `Requires-Python` | `>=3.12,<3.15` | `>=3.13,<3.16` |
| 轮子 | cp312 / cp313 / cp314 | cp313 / cp314 / cp315 |
| 破坏性变更条数 | — | rc7：43 条 · rc8：76 条 · rc9：89 条（合计 208 条，全部登记于 §3） |

> **一处容易误判的事实校正**：在 3.12 解释器上跑 `pip index versions nautilus_trader --pre` 只会列出到 `2.0.0rc6`，看起来像「rc7/rc8/rc9 不存在」。原因不是缺版本，而是 pip 会按当前解释器过滤掉没有兼容轮子的版本 —— rc7+ 没有 `cp312` 轮子。真实清单以 PyPI JSON API / GitHub Releases 为准（本节两条命令）。
> 截至 2026-12-01，**上游仍无 `v2.0.0` 正式版**；本次是预发布版之间的升级，正式版发布后仍需按同一套流程再走一遍。

---

## 2. 取证方法（可复现）

```bash
# 1) 版本清单与 Python 门槛（不依赖当前解释器）
curl -s https://pypi.org/pypi/nautilus_trader/json
#    -> releases["2.0.0rc7"|"2.0.0rc8"|"2.0.0rc9"] 均有文件，yanked=false
#    -> releases["2.0.0rc9"][*].requires_python = "<3.16,>=3.13"，无 cp312 轮子

# 2) 逐条破坏性变更（原文）
curl -s -H "Accept: application/vnd.github+json" \
  "https://api.github.com/repos/nautechsystems/nautilus_trader/releases?per_page=15"
#    -> 取每个 tag 的 body 里 "### Breaking Changes" 段落

# 3) 在真实 3.13 环境里装 rc9 并探测 API 面
docker run --rm python:3.13-slim \
  sh -c "pip install -q nautilus_trader==2.0.0rc9 && python -c 'import nautilus_trader;print(nautilus_trader.__version__)'"
```

探测结论（rc9 实测，逐项与本仓 import 面对照）：

| 我们用的 API | rc9 实测 |
|---|---|
| `BacktestDataConfig(catalog_path=…)` | **不可用** —— `TypeError: unexpected keyword argument 'catalog_path'`；字段改为 `catalog: DataCatalogConfig`（另有新字段 `instrument_ids` / `batch_deltas` / `optimize_file_loading`） |
| `DataCatalogConfig(path=…)` | 可用（字段：`path` / `fs_protocol` / `catalog_backend` / `read_only` / …） |
| `BacktestVenueConfig(...)` | 字段集完整（含新增 `order_priority_reset_policy`），按 keyword 传参不受 rc8 参数序变更影响 |
| `Price(12.345, precision=2)` | 可用 → `12.35`（float 构造仍四舍五入，**不抛** rc9 那条「拒绝超出精度的位」） |
| `Quantity.from_int` / `Currency.from_str` / `Symbol` / `InstrumentId.from_str` / `Venue` / `BarType.from_str` | 全部可用 |
| `Equity(..., price_increment=Price.from_str("0.01"), ts_event=0, ts_init=0)` | 可用 |
| `MakerTakerFeeModel(maker_rate=Decimal, taker_rate=Decimal)` / `FeeModel.get_commission` | 可用，签名未变 |
| `BacktestNode.build / add_strategy / run / dispose / generate_fills_report / generate_account_report / get_engine_portfolio` | 全部存在，签名未变 |
| `BacktestResult.stats_returns / stats_pnls / stats_general / total_orders / total_positions / iterations / run_config_id` | 全部存在 |
| `ParquetDataCatalog(path).instruments(instrument_ids=…)` | 可用；`consolidate_catalog(..., ensure_contiguous_files=None)` 新增参数（我们**不调用**） |
| `LoggerConfig(stdout_level=LogLevel.ERROR)` / `BacktestRunConfig(dispose_on_completion=False)` | 可用 |

---

## 3. 破坏性变更逐条影响登记（rc7 / rc8 / rc9，共 208 条）

判定词表：**命中（已修）** = 这轮真的改了代码；**命中（已实测）** = 触碰我们的 API 面且已用等价性/测试证明无影响；**命中（无冲突）/（无需改）** = 触碰但现状即满足；**不适用** = 该子系统本仓零使用（括号里写零使用的证据）。

判定「不适用」的共用排除规则（可机械复核）：

- **适配器面**：`grep -rn "^from nautilus_trader.adapters" nt-sidecar/` → 0 命中。sidecar 只 import `backtest` / `common` / `config` / `execution` / `model` / `persistence` / `trading` 七个面，任何 OKX/Binance/Bybit/Polymarket/Databento/Deribit/IB/Kraken/Lighter/Hyperliquid/Coinbase/Architect AX/Derive/Betfair/Kalshi/FinFeedAPI/CoinAPI/dYdX 的变更都不在我们路径上。
- **存储面**：服务侧**零** Redis/Postgres 客户端（`psycopg` 只被离线工具 `tools/export_bars.py` 使用，且 ADR-031 D5 禁止服务连库）。
- **期权/Greeks/自定义数据/sandbox/spread**：本仓无相关代码路径。

### v2.0.0rc7（2026-10-15 发布，破坏性变更 43 条）

| # | 变更（原文） | 影响判定 |
|---|---|---|
| 1 | Removed `HttpClient::request_with_url_redacted`; use `request` with builder `redact_url(true)` | 不适用 · sidecar 不出网 |
| 2 | Removed `HttpClient::request_with_params_url_redacted`; use `request_with_params` with builder `redact_url(true)` | 不适用 · 同上 |
| 3 | Removed `TickSchemeError::TickNotFinite`; remove this arm from tick error matches | 不适用 · 不匹配 tick 错误枚举 |
| 4 | Removed Interactive Brokers connection wrappers; use `ibapi::Client` (#5041), thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 5 | Removed Interactive Brokers `ErrorCategory` and `InteractiveBrokersErrorKind` exports (#5041), thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 6 | Removed Polymarket 30-second TWAP support; use `window_seconds=60` (#5296) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 7 | Renamed `YieldCurveData` to `YieldCurve` | 不适用 · 不用收益率曲线 |
| 8 | Renamed Polymarket reference-price types to drop `Rtds`, without aliases (#5296) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 9 | Renamed Polymarket `base_url_rtds` to `base_url_reference_prices` (#5296) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 10 | Replaced Interactive Brokers symbology functions with `Symbology` methods (#5041), thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 11 | Changed `BacktestNode` to batch book deltas by default, so fills can differ; set `batch_deltas=False` to opt out | 命中（评估为无影响，已实测）· catalog 无 order book（`data/` 只有 `bars/` + `equity/`），rc6↔rc9 payload 逐字节相同 ⇒ 对 bar-only 回放无影响；不设 `batch_deltas=False`（无 deltas 可批） |
| 12 | Changed batched `BacktestNode` replay to reject deltas without a closing `F_LAST`; `batch_deltas=False` opts out | 命中（同上）· 同上 |
| 13 | Changed `VirtualTimer`/`LiveTimer`: `interval_ns` -> `interval: TimerInterval`; match `TimerInterval::Fixed` | 不适用 · 不用定时器 |
| 14 | Changed `DataEngineConfig`/`LiveDataEngineConfig`: add `time_bars_time_zone`; use `None` for UTC alignment | 不适用 · 不构造 `DataEngineConfig`（用 `BacktestEngineConfig` 默认） |
| 15 | Changed `TimeBarAggregator::new` to require `jiff::tz::TimeZone`; pass `TimeZone::UTC` for UTC bars | 不适用 · 日线是 EXTERNAL 聚合，不做 bar 聚合 |
| 16 | Changed `Order` to require `non_reopened_voided_qty` (#5133), thanks @abhijeetvichare76 | 不适用 · 不直接构造 `Order`（策略走 `submit_order`） |
| 17 | Changed `ReconciliationResult` literals; add empty `order_only_fill_keys` (#5114), thanks @zhaow-de | 不适用 · 不做对账 |
| 18 | Changed `PortfolioGreeks::from(GreeksData)` to apply the contract multiplier | 不适用 · 不用 Greeks |
| 19 | Changed `GreeksData::new`, `PortfolioGreeks::new`, and `YieldCurve::new` to take `ts_event` and `ts_init` last | 不适用 · 同上 |
| 20 | Changed calculated Greeks topics to `data.GreeksData.underlying={underlying}.instrument_id={instrument_id}` | 不适用 · 同上 |
| 21 | Changed `GreeksCalculator::subscribe_greeks` to match underlying symbols exactly; pass `"*"`, not `""`, for all | 不适用 · 同上 |
| 22 | Changed `register_custom_data_class` to raise `ValueError` for another class using a PyO3 Rust type's name | 不适用 · 不注册自定义数据类 |
| 23 | Changed `OptionSeriesId::new` to require a reference instrument; use `new_derived` to derive it | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 24 | Changed `OptionSeriesId::from_expiry` and `from_expiry_ns`; pass `None` as the final argument to derive a reference | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 25 | Changed `OptionSeriesId::from_crypto_option` and struct literals to require `underlying_instrument_id` | 不适用 · 期权面 |
| 26 | Changed `OptionSeriesId` equality, hashing, and ordering to include the reference instrument | 不适用 · 同上 |
| 27 | Changed `OptionSeriesId` strings with fractional expiries, including topics and handler IDs, to retain nanoseconds | 不适用 · 同上 |
| 28 | Changed `OptionSeriesId` to reject empty or whitespace-only underlying symbols when deriving a reference | 不适用 · 同上 |
| 29 | Changed `FixedTickScheme::new` to accept `Price`; use `Price::from("0.05")` instead of a float | 不适用 · `Equity.price_increment` 走 `Price.from_str`（字符串路径），不构造 tick scheme |
| 30 | Changed `FixedTickSchemeRounder::new` to accept `Price`; use `Price::from("0.05")` instead of a float | 不适用 · 同上 |
| 31 | Changed `TickSchemeError::TickNotPositive.tick` to `Price` and added variants; update exhaustive matches | 不适用 · 不匹配 tick 错误枚举 |
| 32 | Changed fixed tick navigation to return `None` for incompatible precision; choose one that represents the tick | 不适用 · 不做 tick 导航 |
| 33 | Changed Deribit position `leverage` to `Option<Decimal>` (#5240), thanks @abhijeetvichare76 | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 34 | Changed `DeriveDataClientConfig`: `book_snapshot_timeout_secs`/`book_stale_threshold_secs` or `..Default::default()` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 35 | Changed `DeriveWsMessage` to include `BookSubscription`; update exhaustive matches | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 36 | Changed Interactive Brokers contract and security filters to reject unknown values (#5041), thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 37 | Changed Interactive Brokers provider loaders; use `load_with_return_async` (#5041), thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 38 | Changed `KrakenDataClientConfig` literals; add `validate_l2_checksum: true` (#5219), thanks @zhaow-de | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 39 | Changed Kraken futures edit request literals; add `qty_mode: None` (#5314), thanks @zhaow-de | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 40 | Changed `OKXAmendAlgoOrderRequest` literals to require `new_trigger_px_type`; use `None` to omit it | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 41 | Changed Polymarket reference prices to PolyBolt; configure CLOB L2 credentials (#5296), thanks @yashwardhan-gautam | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 42 | Changed Polymarket crypto reference symbols to lowercase USD pairs such as `btcusd` (#5296) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 43 | Changed Polymarket reference prices to exact decimals with `source`; equity drops `full_accuracy_value` (#5296) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |


### v2.0.0rc8（2026-10-29 发布，破坏性变更 76 条）

| # | 变更（原文） | 影响判定 |
|---|---|---|
| 1 | Removed Cap'n Proto codecs and `capnp` features; use JSON or MessagePack for native messages | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 2 | Removed `Params` mutation; build an `IndexMap` and call `Params::new` | 不适用 · 不用 `Params` |
| 3 | Removed `instrument_expiration` and `has_unprocessed_instrument_expiration` (#5407), thanks @mahimn01 | 不适用 · 不注册到期合约 |
| 4 | Removed Hyperliquid `Secrets::from_file` and `from_json`; use `from_private_key` or `from_env` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 5 | Removed Polymarket `FeeRateResponse::to_rate` and Gamma `set_clob_client` and `clob_client` methods | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 6 | Replaced flat `BacktestDataConfig` catalog fields with `catalog: DataCatalogConfig` | **命中（已修）** · `engine.py:147`、`tests/test_k14_replay.py:118` 改传 `catalog=DataCatalogConfig(path=…)`；不改 rc9 直接 `TypeError` |
| 7 | Replaced `ExecutionReportTask.result` with synchronous `finish`; join the collection worker first | 不适用 · 未用 |
| 8 | Renamed `Params::new()` to `Params::empty()` and `Params::from_index_map` to `Params::new(map)` | 不适用 · 未用 |
| 9 | Changed simulated `MARK_PRICE` triggers to require mark updates; sandbox mark triggers remain unsupported | 不适用 · 不用 mark price 触发 |
| 10 | Changed buffered `HttpClient` bodies to decode gzip; remove manual decoding or use `get_stream` for raw bytes | 不适用 · sidecar 不出网 |
| 11 | Changed `DataIterator::{peek, next, next_stream_item}` to return `Result<ReplayPoll<_>>`; handle all states | 不适用 · Rust 内建回放（Python 走 `BacktestNode`） |
| 12 | Changed `DataIterator::peek` to require `&mut self` for source polling | 不适用 · 同上 |
| 13 | Changed `DataIterator::reset_all_cursors` to return `Result`; handle unsupported or failed resets | 不适用 · 同上 |
| 14 | Changed `DataIterator` and `BacktestDataIterator` to omit `Send` and `Sync`; construct and use on one thread | 不适用 · 同上 |
| 15 | Changed request and subscription fields to `instrument_ids` and `bar_types` lists, thanks @faysou | 命中（无需改）· 我们的 `bar_types` 已是 list（`engine.py:154`）；rc9 新增 `instrument_ids` 字段但 `instrument_id` 仍可用，实测通过 |
| 16 | Changed quote and trade response fields to `instrument_ids` lists, thanks @faysou | 不适用 · 只回放 bar，不请求 quote/trade |
| 17 | Changed quote, trade, bar, book-delta, book-depth, and funding responses to `BatchView<T>`, thanks @faysou | 不适用 · 同上（bar 响应形状由 `BacktestNode` 内部消化） |
| 18 | Changed correlated response handlers to `TypedHandler<DataResponseEnvelope>`, thanks @faysou | 不适用 · 不用相关响应处理器 |
| 19 | Changed backtest registration to reject conflicting definitions for an instrument ID (#5407), thanks @mahimn01 | 命中（无冲突）· 每 symbol 恰好一条 `Equity` 定义，`resolve_instruments` 按 id 逐一取；实测通过 |
| 20 | Changed `nautilus-pyo3` without default features to omit standard adapter bindings; enable `adapters` to include them | 不适用 · 用官方 wheel（默认特性） |
| 21 | Changed `BusPayloadType`: add `RequestCommand` and `DataResponse` arms to exhaustive matches | 不适用 · 不匹配总线负载类型 |
| 22 | Changed `StrikeRange` to non-exhaustive; add a wildcard arm to downstream matches | 不适用 · 期权面 |
| 23 | Changed `Money` display and decimal conversion to retain finer digits; round to currency precision explicitly | 命中（已实测）· `engine._parse_money` 解析 `str(Money)`；rc6↔rc9 的 `trades` 逐字节相同，手续费无漂移 |
| 24 | Changed `Money` deserialization to reject excess precision instead of rounding; round inputs before loading | 不适用 · 只读不反序列化 Money |
| 25 | Changed SBE depth encoding for padded or variable levels and nonzero order IDs; update readers for the new layout | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 26 | Changed `BusMessage` to add `source`; use `BusMessage::new` to construct messages without provenance | 不适用 · 不构造总线消息 |
| 27 | Changed `PositionStatusReport` literals: add `liquidation_price: None` or use `new` | 不适用 · 不构造该报告 |
| 28 | Changed emulated releases to undergo risk checks; use `REDUCING` for eligible exits, as `HALTED` denies stops | 不适用 · 策略不下 release |
| 29 | Changed order-list validation to deny unsent siblings; retry with new IDs (#5336), thanks @imbolc | 不适用 · 只下单腿市价单，不用 OTO/order list |
| 30 | Changed direct `OrderMatchingEngine` use: share `MatchingOrders` and drain commands for cross-instrument OTO orders | 不适用 · 不直接用撮合引擎 |
| 31 | Changed `OrderMatchingEngine` expiration to wait for queued fills; retry `process_instrument_expiration` afterward | 不适用 · 同上 |
| 32 | Changed `LatencyModel` operation methods; accept `(command, ts_now)` and return `Result` in custom models | 不适用 · 不自定义 latency model |
| 33 | Changed Python `BacktestVenueConfig` model and module argument order; pass them by keyword | 命中（无需改）· `engine.py:137-144` 全部按 keyword 传参，实测通过 |
| 34 | Changed Python `BacktestEngine.add_venue()` model argument order; pass models by keyword | 不适用 · 走 `BacktestNode.add_strategy`，不调 `BacktestEngine.add_venue` |
| 35 | Changed Python `SandboxExecutionClientConfig` argument order; pass models and matching options by keyword | 不适用 · 不用 sandbox |
| 36 | Changed `MarginModelAny` with the `python` feature enabled; add the `Python` variant to exhaustive matches | 不适用 · 不匹配保证金模型枚举 |
| 37 | Changed `SandboxExecutionClientConfig` literals; add `margin_model: None` or use the builder | 不适用 · 不用 sandbox 执行客户端 |
| 38 | Changed `OrderDeniedReason`: add `UnsupportedQuoteQuantity { detail }` to exhaustive matches | 不适用 · 不匹配拒单原因枚举（weight_replay 只把 `event.reason` 当字符串记录） |
| 39 | Changed `OrderDeniedReason`: add `UnsupportedPostOnly { detail }` to exhaustive matches | 不适用 · 同上 |
| 40 | Changed unsupported quote-quantity denials to `UNSUPPORTED_QUOTE_QUANTITY`; update reason string matching | 不适用 · 不按原因字符串分支（`weight_replay.py:263` 明写只读字段不解析字符串） |
| 41 | Changed unsupported post-only denials to `UNSUPPORTED_POST_ONLY`; update reason string matching | 不适用 · 同上 |
| 42 | Changed Architect AX WebSocket `submit_order`: pass `&OrderInitialized::from(&order)` for identity and side | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 43 | Changed Architect AX `OrderMetadata` literals: add `order_init` and `is_accepted` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 44 | Changed Architect AX `AxMdTrade.d` to required `AxOrderSide`; replace `Some(side)` with `side` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 45 | Changed Binance Spot JSON depth subscriptions to default to 100ms; set `update_speed=1000` for 1000ms | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 46 | Changed Binance Spot SBE `parse_trades_event` and `parse_bbo_event` to return `Result`; handle parse errors | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 47 | Changed Binance Spot SBE `parse_depth_snapshot` and `parse_depth_diff` to return `Result`; handle parse errors | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 48 | Changed Binance spot `BinanceAccountInfo::to_account_state` and `parse_spot_account_position` to return `Result` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 49 | Changed Bybit TradFi perpetuals to `PerpetualContract`; update type checks (#5344), thanks @dxwil | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 50 | Changed Bybit spot xStocks to `TokenizedAsset`; update type checks (#5344), thanks @dxwil | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 51 | Changed Deribit local validation failures from `OrderRejected` to `OrderDenied`; invalid members deny the whole list | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 52 | Changed dYdX mark/index precision to the build maximum; precision-16 recordings require a high-precision reader | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 53 | Changed Hyperliquid `UpdateIsolatedMargin`: replace `delta` with `is_buy` and `ntli` (signed millionths) | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 54 | Changed Hyperliquid account inputs to require lowercase or EIP-55 hex; blank explicit addresses now error | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 55 | Changed `HyperliquidHttpClient::set_account_address` to return `Result`; handle validation errors | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 56 | Changed Interactive Brokers magnified price units; follow the adapter upgrade guide (#5322), thanks @chaneyka1 | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 57 | Changed Interactive Brokers execution config literals; add `base_currency: None` (#5322), thanks @chaneyka1 | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 58 | Changed Lighter `LighterHttpError`: `Http` adds `retry_after`; `RateLimit` uses named `message` and `retry_after` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 59 | Changed Lighter `compute_tx_hash` and `sign_tx` to return `Result`; handle invalid transaction attributes | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 60 | Changed Lighter execution config literals; add `scheduled_cancel_timeout_secs: None` or use the builder | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 61 | Changed Lighter `L2TxAttributes` literals; add the new fields or use `..Default::default()` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 62 | Changed OKX spot stop/touched buys to explicit base or quote sizing; resubmit pending buys | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 63 | Changed OKX unsupported algo quote sizing to local denials; resubmit spot trailing buys with quote quantity | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 64 | Changed OKX algo triggers to deny unsupported feeds and cash/trailing mark/index; use last price | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 65 | Changed OKX WebSocket algo placement to return an error; use `OKXHttpClient` for algo orders | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 66 | Changed OKX `OKXPlaceAlgoOrderRequest` literals to require `ccy`; use quote currency for spot margin, otherwise `None` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 67 | Changed Python `OKXHttpClient.place_algo_order` spot stop-market and market-if-touched buy defaults from quote to base | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 68 | Changed Python OKX quote-budget algo calls to require `quote_quantity=True`, including spot trailing buys | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 69 | Changed OKX `place_algo_order_with_domain_types` to require `quote_quantity`; pass `false` for base sizing | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 70 | Changed OKX execution config literals; add `max_reconciliation_history_pages: None` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 71 | Changed `PolymarketInstrumentDef.gamma_event` from `Option<String>` to `Option<Arc<Value>>` (#5389), thanks @imbolc | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 72 | Changed Polymarket market-order preparation to use `OrderDenied` consistently; handle `on_order_denied` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 73 | Changed Polymarket `PolymarketTradeReport.transaction_hash` from `String` to `Option<String>` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 74 | Changed Polymarket data WebSocket timeouts from 15 to 30 seconds by default; `ws_timeout_secs` must be positive | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 75 | Changed `PolymarketInstrumentDef` to require `market_version: "v1"`; reload cached instruments | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 76 | Changed Polymarket `EventQueryFilter` to reject unsupported inputs; remove unsupported parameters and sort fields | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |


### v2.0.0rc9（2026-11-10 发布，破坏性变更 89 条）

| # | 变更（原文） | 影响判定 |
|---|---|---|
| 1 | Removed Python `RedisCacheDatabase` and `PostgresCacheDatabase`; configure cache persistence through node factories | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 2 | Removed Python `RedisMessageBusBacking`; configure external message bus backing through node factories | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 3 | Removed `BookImbalanceActor` and its config; use `OrderBookImbalance` and `OrderBookImbalanceConfig` | 不适用 · 未 import（sidecar 只有 buy_and_hold / weight_replay / native_sma_cross） |
| 4 | Removed native `GreeksData` and `PortfolioGreeks` records; use `CustomData` for catalog writes and replay | 不适用 · 不用期权/Greeks |
| 5 | Removed CoinAPI ingestion free functions and `CoinApiOhlcvLoader`; register definitions with `CoinApiDataLoader` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 6 | Changed Parquet consolidation to reject gaps by default; pass `ensure_contiguous_files=False` to allow gaps | 不适用 · 不调用 `consolidate_catalog`（sidecar 只读 catalog；export 工具只 `write_bars`） |
| 7 | Changed `BaseAccount.events` to `Arc<Vec<AccountState>>`; use `Arc::make_mut` to edit (#5496), thanks @mi-netizen007 | 不适用 · Rust 字段，Python 侧只读 account report DataFrame |
| 8 | Changed `DataEngine::connect` and `ExecutionEngine::connect` to return `Result`; handle connection errors | 不适用 · Rust 内建连接路径（Python 走 `BacktestNode.run()`） |
| 9 | Changed `NautilusKernel::connect_data_clients` and `connect_exec_clients` to return `Result`; handle errors | 不适用 · 同上 |
| 10 | Changed Redis message retries to at-least-once delivery; deduplicate messages (#5491), thanks @Dworf | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 11 | Changed `SubscribeOptionChain::new` to return `Result`; propagate validation errors | 不适用 · 期权面 |
| 12 | Changed `DataActor::subscribe_option_chain` and `DataActorCore::subscribe_option_chain` to return `Result` | 不适用 · 期权面 |
| 13 | Changed `custom_data` to require `ts_event` and `ts_init` last, in that order, thanks @faysou | 不适用 · 不用 custom data |
| 14 | Changed simulated spread execution to require encoded leg IDs; use `new_generic_spread_id` | 不适用 · 不做 spread |
| 15 | Changed simulated spreads to reject `liquidity_consumption=true` and cancel multi-candidate `FOK` orders | 不适用 · 不做 spread |
| 16 | Changed simulated cash spreads to bypass equity and binary-option short-sale checks; avoid these legs | 不适用 · 不做 spread |
| 17 | Changed `OrderMatchingEngineConfig` literals; add `order_priority_reset_policy: Default::default()` | 不适用 · Rust 配置字面量；Python 侧用 `BacktestVenueConfig` |
| 18 | Changed `SimulatedVenueConfig` literals; add `order_priority_reset_policy: Default::default()` | 不适用 · Rust 字面量（Python 侧 `BacktestVenueConfig` 已含同名字段） |
| 19 | Changed `BacktestEngine::reset` to return trader reset errors; run the engine before resetting | 不适用 · 从不调用 `reset` |
| 20 | Changed local modify/cancel refusals to denied events; handle `on_order_modify_denied` and `on_order_cancel_denied` | 不适用 · 策略不下 modify/cancel |
| 21 | Changed modify/cancel rejection emitters and factories to take `causation_id`; pass the command ID or `None` | 不适用 · 同上 |
| 22 | Changed `ExecutionAlgorithm::spawn_*` to return `Result`; propagate construction errors | 不适用 · 不用执行算法 |
| 23 | Changed native strategy startup to call `Strategy::on_start`; remove explicit calls from `DataActor::on_start` | 命中（行为面）· 实测无差异：`native_sma_cross` 未重写 `on_start`，`test_d7_native_mode` 全绿 |
| 24 | Changed `Strategy::mark_order_pending_update` and `mark_order_pending_cancel` to take the command's UUID | 不适用 · 未调用 |
| 25 | Changed `Strategy::generate_order_pending_update` and `generate_order_pending_cancel` to take the command's UUID | 不适用 · 未调用 |
| 26 | Changed SBE to require matching precision modes and reject version 0; upgrade readers and writers together | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 27 | Changed `PostgresCacheDatabase::connect` to take `PostgresCacheConfig`; replace individual connection arguments | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 28 | Changed Rust `Cache` order/position/account purges to return `Result`; pass `false` for memory only | 不适用 · 不用 cache DB |
| 29 | Changed `CacheDatabaseAdapter` Greek and yield-curve defaults to errors; override supported reads and writes | 不适用 · 不用 cache DB |
| 30 | Changed `Cache::cache_all` to replace preloaded Greeks and yield curves; add transient values after loading | 不适用 · 不用 Greeks |
| 31 | Changed raw `Price` and `Quantity` construction and decoding to reject digits beyond precision; rescale or round first | 命中（已实测）· `Price(12.345, precision=2)` → `12.35`（float 构造仍四舍五入，不抛）；catalog 解码同精度，K13/K14 数值逐字节不变 |
| 32 | Changed `Price.from_decimal` and `Quantity.from_decimal` to round excess decimal places half even | 不适用 · 未用 `from_decimal` |
| 33 | Changed `protection_price_calculate` to return `ProtectionPriceError`; update explicit error types | 不适用 · 未用 |
| 34 | Changed `precision_from_str` to return `CorrectnessResult<u8>`; propagate malformed-exponent errors | 不适用 · 未用 |
| 35 | Changed `bytes_to_string_vec` and `optional_bytes_to_*` to return `Result`; handle JSON decoding errors | 不适用 · 未用 |
| 36 | Changed `trailing_stop_calculate*` to return `TrailingStopError`; use `MissingLast` for missing last/mark prices | 不适用 · 不用 trailing stop |
| 37 | Changed Postgres cache startup to require `greeks` and `yield_curve` tables; run `nautilus database init` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 38 | Changed Redis Greek and yield-curve persistence to log errors; disable `save_market_data` or use Postgres | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 39 | Changed Postgres cache schema in `defi` builds; run `nautilus database init` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 40 | Changed ordinary cache persistence failures to log and continue; use `ERROR` logs or runtime `shutdown_on_error` | 不适用 · 不用 cache DB |
| 41 | Changed Architect AX `AxWhoAmI.is_onboarded` and `is_frozen` to `Option<bool>`; handle missing flags as `None` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 42 | Changed Binance non-GET REST requests to fail at quota gates; retry `RateLimitBlocked` when quota is available | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 43 | Changed Binance HTTP error enums to add `RateLimitBlocked`; update exhaustive matches | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 44 | Changed Binance REST to block on 418 without `Retry-After`; confirm the ban has ended before restarting | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 45 | Changed blockchain ERC-20 currency codes to `SYMBOL@CHAIN` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 46 | Changed Bybit HTTP `modify_order` to take `trigger_price`; pass `None` when unchanged | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 47 | Changed CoinAPI OHLCV fields and APIs to `OhlcvPeriod`; convert string literals with `.into()` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 48 | Changed CoinAPI symbol type and taker side APIs to `SymbolType` and `TakerSide`; use enum variants | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 49 | Changed Coinbase live fills to use polled REST history; raise `retry_delay_max_ms` to reduce REST usage | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 50 | Changed Databento and Interactive Brokers futures year settings to `FuturesYearDigits`; Python keeps `1`/`2` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 51 | Changed Databento futures IDs to two-digit years by default; `futures_year_digits=1` keeps old IDs, thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 52 | Changed Databento futures-option IDs and underlyings to match `futures_year_digits` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 53 | Changed Databento and Interactive Brokers catalog/cache IDs; rebuild stored data when adopting two-digit years | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 54 | Changed Databento definition decoders to preserve native `raw_symbol`; supply `msg.raw_symbol` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 55 | Changed Databento `decode_nautilus_instrument_id`; pass year mode, definitions, and optional request hints | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 56 | Changed Databento `get_nautilus_instrument_id_for_record`; pass year mode, definitions, venues, and request hints | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 57 | Changed Databento `decode_optional_price` and `decode_price_or_undef` to return `Result`; handle errors | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 58 | Changed Databento live precision overrides to take precedence; omit them to use definitions | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 59 | Changed Databento statistics to use at least nine decimal places | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 60 | Changed Databento market decoding to reject extra price digits, including sub-penny equity trades and bars | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 61 | Changed Deribit orders to require cached instruments; include traded product types in execution `product_types` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 62 | Changed Deribit reconciliation to fail on uncached in-scope records; set `load_ids` to limit scope | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 63 | Changed Deribit spot orders to reject `GTD`; use `GTC`, `IOC`, or `FOK` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 64 | Changed `DeribitInstrument` literals; add `is_cbe_routed: None` and `is_csr: None` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 65 | Changed Derive endpoint overrides to `SecretString`; pass strings to builders or use `.into()` in struct literals | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 66 | Changed Interactive Brokers futures IDs to two-digit years by default; use `futures_year_digits=1`, thanks @faysou | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 67 | Changed Interactive Brokers futures-option IDs and underlyings to match `futures_year_digits` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 68 | Changed Interactive Brokers provider config literals; add `futures_year_digits: FuturesYearDigits::Two` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 69 | Changed Kraken `FuturesEditStatus` literals; add `order_id_snake_case: None` (#5567), thanks @zhaow-de | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 70 | Changed Lighter WebSocket enums with account transaction variants; update exhaustive matches | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 71 | Changed Lighter execution to reject `readonly=true` URLs; use only a data client for read-only access | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 72 | Changed Lighter `proxy_url` to require `http://` or `https://`; replace SOCKS proxy URLs | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 73 | Changed Lighter slippage settings and overrides to require integers in `[0, 10_000)`; lower larger values | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 74 | Changed OKX options to require non-blank families; set `instrument_families` before connecting | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 75 | Changed OKX filtered `EVENTS` and derivatives to require separate clients | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 76 | Changed OKX VIP4+ data configs to require complete API credentials | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 77 | Changed OKX retry delays to require `0 < initial <= max` in configs and HTTP clients | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 78 | Changed `OKXRawHttpClient` constructors to `anyhow::Result`; use downcasts for typed error handling | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 79 | Changed OKX `use_mm_mass_cancel` to reject `true`; use ordinary cancellation for non-MMP orders | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 80 | Changed OKX WebSocket batch order tuples; add `quote_quantity` after `reduce_only` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 81 | Changed OKX spot reduce-only orders to local denials; pass `reduce_only=False` for spot closes | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 82 | Changed Polymarket `AssetType` with `ConditionalV2`; update exhaustive matches | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 83 | Changed Polymarket `build_limit_order` expiry to `Option<UnixNanos>`; pass `None` for no expiry | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 84 | Changed Polymarket reports to require instruments for in-scope V2 orders and positions; set `load_ids` | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 85 | Changed Polymarket data/execution credentials and funders to reject blanks; omit them for environment fallback | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 86 | Changed Polymarket execution examples to dry run by default; disable `DRY_RUN` for live orders | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 87 | Changed Polymarket `GammaMarket` literals; add `position_ids` and `resolution_status` fields | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 88 | Changed Polymarket loaders to use Gamma outcome order; require matching Gamma/CLOB IDs and labels | 不适用 · 适配器/存储面（sidecar 零 import 任何 adapter、无 Redis/Postgres 客户端） |
| 89 | Changed `SandboxExecutionClientConfig` literals; add `order_priority_reset_policy: Default::default()` | 不适用 · 不用 sandbox 执行客户端 |

---

## 4. rc6 ↔ rc9 等价性证据

同一份 catalog（`nt-sidecar/catalog`）、同一批 RunSpec，分别在 rc6（宿主 venv，Python 3.12.10）与 rc9（`python:3.13-slim` 容器，Python 3.13.18）上跑，比较侧车返回的**完整业务载荷**（`status` / 指标 / `trades` / `equity_curve` / `nt_stats`）：

| 用例 | 指标 | rc6 | rc9 | 相同 |
|---|---|---|---|---|
| `buy_and_hold`，`600000.SH`+`000001.SZ`，2024-01-02→2024-12-31 | `total_return` | 0.2133 | 0.2133 | ✅ |
| | `sharpe_ratio` | 4.141548856416198 | 4.141548856416198 | ✅ |
| | `sortino_ratio` | 8.121227975145352 | 8.121227975145352 | ✅ |
| | `total_orders` / `total_positions` / `iterations` | 2 / 2 / 522 | 2 / 2 / 522 | ✅ |
| | 期末净值 `nt_end_equity` | 1213300.0 | 1213300.0 | ✅ |
| | `trades` / `equity_curve` 行数 | 2 / 261 | 2 / 261 | ✅ **逐字节** |
| `weight_replay`，`600519.SH`，2024-01-02→2024-01-31 | `total_return` | -0.022411020000000018 | -0.022411020000000018 | ✅ |
| | `sharpe_ratio` / `sortino_ratio` | -2.287227975374291 / -2.6683171011754903 | 同左 | ✅ |
| | `total_orders` / `total_positions` / `iterations` | 3 / 1 / 22 | 3 / 1 / 22 | ✅ |
| | 期末净值 `nt_end_equity` | 977588.98 | 977588.98 | ✅ |
| | `trades` / `equity_curve` 行数 | 3 / 22 | 3 / 22 | ✅ **逐字节** |

两个用例的**整段业务 JSON（含每笔成交与每日净值曲线）逐字节相等**，差异只有 `nt_version` 与 Python 版本字段。这同时说明：

- rc7 把 `BacktestNode` 的 book-delta 批处理改成默认开启（官方明确写「fills can differ」）**对我们没有影响** —— catalog 里没有 order book（`data/` 只有 `bars/` 与 `equity/`），没有 delta 可批。
- rc8 的 `Money` 显示位数变更**没有影响**手续费解析（`engine._parse_money` 走 `str(Money)` 的前半段数字）。
- rc9 的 `Price` / `Quantity` 精度构造与解码变更**没有影响**日线 bar 的 2 位小数。

> 因此 K15（Go 内核 ↔ NT 内核双跑对齐）的**输入面没有变化** —— 侧车吐出的每一笔成交与每一天净值都与 rc6 相同，Go 侧没有需要重算或重对齐的量。K15 门的双腿未在本轮重跑（见 §7），但门所比较的对象本身已被逐字节证明未变。

---

## 5. 本次改了什么

| 文件 | 改动 |
|---|---|
| `nt-sidecar/requirements.txt` | `nautilus_trader==2.0.0rc6` → `==2.0.0rc9`；注释的 Python 区间改为 `3.13–3.15` 并写明 rc7 删除 cp312 轮子这一硬门槛 |
| `nt-sidecar/sidecar/engine.py` | `BacktestDataConfig` 改传 `catalog=DataCatalogConfig(path=…)`（rc8 破坏性变更）；import 增 `DataCatalogConfig`；注释标明变更来源 |
| `nt-sidecar/tests/test_k14_replay.py` | 测试内直接构造 `BacktestDataConfig` 的那处同步改为 `catalog=DataCatalogConfig(path=…)`（否则 24 个引擎用例在 rc9 上直接红） |
| `nt-sidecar/Dockerfile` | 版本注释改 rc9，并写明 base image 必须 3.13+；`FROM python:3.13-slim` 不变（rc9 支持 3.13） |
| `docker-compose.yml` | `tellurion/nt-sidecar:2.0.0rc6` → `:2.0.0rc9` |
| `nt-sidecar/README.md` | 前置条件 `3.12–3.14` → `3.13–3.15`，pin 说明改 rc9，加「版本历史」指针指向本文 |
| `nt-sidecar/docs/nt-2.0.0rc9-upgrade.md` | 本文 |

宿主环境（非提交内容）：本机原先只有 Python 3.12.10，rc9 无 `cp312` 轮子 —— 已安装 Python 3.13.17 并用它重建 `nt-sidecar/.venv`（`pip install -r requirements.txt` 直接成功，不需要 `--pre`）。

---

## 6. 验收记录（真实输出）

**① 容器内全量测试**（`python:3.13-slim` + rc9 + 三个 pin 版本号的科学栈 + pytest）：

```
$ docker exec nt-rc9 python -m pytest tests -q
108 passed, 37 subtests passed in 3.42s
```

**② 改 pin 后的宿主 venv**（按 README 的安装方式，Python 3.13.17）：

```
$ ./.venv/Scripts/python.exe -m unittest discover -s tests -t .
Ran 108 tests in 2.797s
OK
```

**③ 破坏验证（先红后绿，真做真还原）**：本轮先把代码保持 rc6 形态、只换 rc9 依赖跑一遍，得到

```
24 failed, 84 passed         # 全部是 BacktestDataConfig.__new__() got an unexpected keyword argument 'catalog_path'
```

改完 `catalog=DataCatalogConfig(...)` 后同一命令 108/108 绿（① 与 ②）。即「修回去就绿、改坏就红」的对照成立。

**④ 侧车服务冒烟**（宿主，`python -m sidecar --port 9199 --catalog catalog`）：

```
$ curl 127.0.0.1:9199/healthz
{"status":"ok","kernel":"nautilus"}

$ POST /v1/backtest  {"strategy":"buy_and_hold","stock_pool":["600000.SH","000001.SZ"],
                      "start_date":"2024-01-02","end_date":"2024-12-31",
                      "kernel":"nautilus","fill_timing":"same_close"}
200 · status=completed · total_return=0.2133 · sharpe=4.141548856416198
    · orders=2 · trades=2 · equity_points=261
```

**⑤ 镜像构建与镜像内版本**：

```
$ docker build -t tellurion/nt-sidecar:2.0.0rc9 ./nt-sidecar     # exit 0
$ docker run --rm --entrypoint python tellurion/nt-sidecar:2.0.0rc9 \
    -c "import nautilus_trader,sys;print(nautilus_trader.__version__, sys.version.split()[0])"
2.0.0rc9 3.13.18
```

---

## 7. 未覆盖项（如实，不标通过）

| 项 | 状态 | 为什么这轮不做 / 风险有多大 |
|---|---|---|
| K15 `dualrun -gate` 双腿（bh / quarterly）重跑 | **未跑（带硬期限，不构成永久豁免）** | 该门比较「Go 内核 vs NT 侧车」；§4 已证明侧车输出 rc6↔rc9 逐字节相同，故本轮按范围控制未跑。**强制重跑条件（任一命中即执行，不等期限）**：① 侧车数值路径任一文件改动（`engine.py` / `ashare.py` / `weight_replay.py` / `catalog.py` / `runspec.py` / `strategies.py`）；② catalog 重导，或 `ohlcv_daily_qfq` 刷新 / 换算口径变动；③ Go 内核成交或净值口径变动（`pkg/backtest` 撮合 / 费用 / tracker / metrics）或 `cmd/dualrun/gate.go` 阈值 / 对账腿改动；④ 侧车运行时栈任一 pin 变动（`nautilus_trader` 含正式版、`numpy` / `pandas` / `pyarrow`）或 Python 主次版本变动；⑤ K15 阈值裁决被修订。**硬期限：2027-01-31**——到期无论前提是否变化都必须跑一次两腿 `-gate`，否则本升级按「未收口」计（台账条目 `CORE-NT-K15-RERUN-RC9` 由 ⏸ 转 🔶）。 |
| `tools/export_bars.py` 真取数重导 catalog | **未跑** | 需要 Postgres 与 `ohlcv_daily_qfq` 的可用库；且重导会改写 `catalog/`（`catalog/` 是 gitignore 的运行产物）。rc9 的 **写入**路径由 `test_k14_replay`（`catalog.write_instruments` / `write_bars`）覆盖并全绿；本仓 `export_bars.py` 不调用 rc9 新增的 `consolidate_catalog`，因此 rc9 那条「consolidation 拒绝 gap」的变更不在我们路径上。 |
| compose 里以 `network host` 实跑 nt-sidecar 容器 | **未跑** | 与版本无关的既有约束：ADR-031 D5 要求回环绑定，跨容器可达需要宿主网络命名空间，Windows Docker Desktop 支持有限，README 已写明此时直接在宿主 `python -m sidecar`。本轮用 ④ 的宿主形态做冒烟。 |
| 上游 `v2.0.0` 正式版适配 | **待上游** | 截至 2026-12-01 上游仍无 final。正式版发布后按 §8 同一流程再走一遍；本次已把「跨 3 个 RC」的风险提前释放掉。 |

---

## 8. 下一次升级的检查清单（复用本文方法）

1. 用 PyPI JSON API 看 `releases[<ver>]` 的轮子与 `Requires-Python`；**不要**用当前解释器上的 `pip index versions` 判断版本是否存在。
2. 用 GitHub Releases API 抓该 tag 的 `### Breaking Changes` 段，逐条对照本仓 import 面（`backtest` / `common` / `config` / `execution` / `model` / `persistence` / `trading`）。
3. 在**目标 Python 版本的干净容器**里装新 pin，跑一遍 API 探测（本文 §2 那张表就是模板）。
4. 先只换依赖、不改代码跑测试，把红点逐个归因（本轮 24 红全归因到同一处）。
5. 改完再跑测试 + 服务冒烟 + 镜像构建；用**同一 catalog、同一 RunSpec** 与上一版做载荷逐字节对比（`trades` + `equity_curve` 最关键）。
6. pin 三处（`requirements.txt` / `Dockerfile` 注释 / `docker-compose.yml` 镜像 tag）与 README 的版本口径必须同批改。

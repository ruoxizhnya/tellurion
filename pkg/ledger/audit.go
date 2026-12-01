package ledger

// I-V17.P2（E-V17-1）：JSONL 追加审计 + 双格式对账的 core 腿。
//
// 账本的价值不在「存下来」，而在「事后能证明没被改过」。所以这里给每条记录
// 加一条**哈希链**：`hash = sha256(seq, kind, payload, prev_hash)`，
// 第一行 `prev_hash` 是 64 个 0。改任何一行的 payload、删行、换行，都会让
// 后续某一行的 `prev_hash` 对不上 —— 篡改不可能只改一处而不留痕。
//
// 双格式：ADR-048 D4 把「逐笔分解」放在 core 权威账本，「日聚合」由
// data 仓的 `internal/lake` 以**文件协议**消费（不 import 本包）。因此 core
// 这一侧的责任是：
//   1. 产出可被外部逐行重放的 JSONL（本文件 `AuditWriter` / `ReplayAudit`）；
//   2. 从同一批成交算出日聚合，并给出与外部日聚合的**逐字段差异**
//      （`DiffAggregates`）——差异非空即「双写不一致」，调用方必须阻断 TCA。
//
// 不提供「就地修正」接口：审计流一旦可改，链就只能证明「改过之后是一致的」。

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// ErrAuditBroken 表示审计流被篡改或截断（链校验失败）。
var ErrAuditBroken = errors.New("ledger: 审计流的哈希链不成立（被篡改或截断）")

// 审计记录的种类词表。
const (
	auditKindOrder = "order"
	auditKindAck   = "ack"
	auditKindFill  = "fill"
	auditKindLot   = "lot"
	auditKindCash  = "cash"
)

// auditGenesis 是第一行的 prev_hash（64 个 0，内容寻址的「无前驱」）。
const auditGenesis = "0000000000000000000000000000000000000000000000000000000000000000"

// AuditRecord 是一条 JSONL 审计行。
type AuditRecord struct {
	// Seq 是自增序号（从 0 开始，严格连续）。
	Seq uint64 `json:"seq"`
	// Kind 是记录种类（order / fill / lot / cash）。
	Kind string `json:"kind"`
	// Payload 是记录正文（原始 JSON）。
	Payload json.RawMessage `json:"payload"`
	// PrevHash 是上一行的 Hash（首行为 auditGenesis）。
	PrevHash string `json:"prev_hash"`
	// Hash 是本行内容 hash。
	Hash string `json:"hash"`
}

// AuditWriter 把账本记录逐行追加进一个 JSONL 流（文件 / 管道 / 内存）。
//
// 只追加：没有 Seek、没有重写。调用方要先落到 `Book` 再写审计时，
// 两边共用同一份校验（`Validate`），不会出现「账本拒了、审计却收了」。
type AuditWriter struct {
	mu   sync.Mutex
	w    io.Writer
	seq  uint64
	prev string
}

// NewAuditWriter 在 w 上开一条新审计链。
func NewAuditWriter(w io.Writer) *AuditWriter {
	return &AuditWriter{w: w, prev: auditGenesis}
}

// AppendOrder 追加一条订单记录。
func (a *AuditWriter) AppendOrder(e OrderLedgerEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return a.append(auditKindOrder, e)
}

// AppendAck 追加一条落账确认（I-V36.P5）。
//
// 确认必须进审计流：否则「这笔成交被确认过」只在内存里成立，事后重放时
// 账本会按「无确认」拒绝入账 —— 那才是正确结果，不是 bug。
func (a *AuditWriter) AppendAck(e AckEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return a.append(auditKindAck, e)
}

// AppendFill 追加一条成交记录。
func (a *AuditWriter) AppendFill(e FillLedgerEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return a.append(auditKindFill, e)
}

// AppendLot 追加一条持仓批次。
func (a *AuditWriter) AppendLot(l PositionLot) error {
	if err := l.Validate(); err != nil {
		return err
	}
	return a.append(auditKindLot, l)
}

// AppendCash 追加一条现金流水。
func (a *AuditWriter) AppendCash(c CashLedgerEntry) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return a.append(auditKindCash, c)
}

// append 编码一行并写入；写入失败时链停在上一行（seq/prev 不前进）。
func (a *AuditWriter) append(kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("ledger: 审计编码 %s 失败: %w", kind, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	hash, err := auditHash(a.seq, kind, raw, a.prev)
	if err != nil {
		return err
	}
	line, err := json.Marshal(AuditRecord{
		Seq:      a.seq,
		Kind:     kind,
		Payload:  raw,
		PrevHash: a.prev,
		Hash:     hash,
	})
	if err != nil {
		return fmt.Errorf("ledger: 审计编码 %s 行失败: %w", kind, err)
	}
	if _, err := a.w.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("ledger: 写审计流失败: %w", err)
	}
	a.seq++
	a.prev = hash
	return nil
}

// VerifyAudit 逐行校验审计链，返回解析后的记录。
//
// 校验三件事：seq 从 0 严格连续、prev_hash 指向上一条的 hash、本行 hash 可重算。
// 任一不成立返回 `ErrAuditBroken`（不返回「尽力而为」的前缀）。
func VerifyAudit(r io.Reader) ([]AuditRecord, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	var records []AuditRecord
	prev := auditGenesis
	var wantSeq uint64
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec AuditRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("%w: 第 %d 行解析失败: %v", ErrAuditBroken, wantSeq, err)
		}
		if rec.Seq != wantSeq {
			return nil, fmt.Errorf("%w: 第 %d 行 seq=%d（序号必须从 0 严格连续）", ErrAuditBroken, wantSeq, rec.Seq)
		}
		if rec.PrevHash != prev {
			return nil, fmt.Errorf("%w: seq=%d 的 prev_hash 不是上一行 hash（删行/换行/改行都会这样）", ErrAuditBroken, rec.Seq)
		}
		got, err := auditHash(rec.Seq, rec.Kind, rec.Payload, rec.PrevHash)
		if err != nil {
			return nil, err
		}
		if got != rec.Hash {
			return nil, fmt.Errorf("%w: seq=%d 的 hash 与内容不符（payload 被改过）", ErrAuditBroken, rec.Seq)
		}
		records = append(records, rec)
		prev = rec.Hash
		wantSeq++
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("ledger: 读审计流失败: %w", err)
	}
	return records, nil
}

// ReplayAudit 校验审计链并把它重建成账本。
//
// 重放走的是与在线写入**同一套** `Append*` 校验：链没断但内容破坏守恒
// （超量成交、无订单成交）时，重放同样红 —— 只验链不验语义等于没验。
func ReplayAudit(r io.Reader) (*Book, error) {
	records, err := VerifyAudit(r)
	if err != nil {
		return nil, err
	}
	book := NewBook()
	for _, rec := range records {
		switch rec.Kind {
		case auditKindOrder:
			var entry OrderLedgerEntry
			if err := json.Unmarshal(rec.Payload, &entry); err != nil {
				return nil, fmt.Errorf("%w: seq=%d 订单正文解析失败: %v", ErrAuditBroken, rec.Seq, err)
			}
			if err := book.AppendOrder(entry); err != nil {
				return nil, fmt.Errorf("ledger: 重放 seq=%d 订单失败: %w", rec.Seq, err)
			}
		case auditKindAck:
			var ack AckEntry
			if err := json.Unmarshal(rec.Payload, &ack); err != nil {
				return nil, fmt.Errorf("%w: seq=%d 确认正文解析失败: %v", ErrAuditBroken, rec.Seq, err)
			}
			if err := book.AppendAck(ack); err != nil {
				return nil, fmt.Errorf("ledger: 重放 seq=%d 确认失败: %w", rec.Seq, err)
			}
		case auditKindFill:
			var entry FillLedgerEntry
			if err := json.Unmarshal(rec.Payload, &entry); err != nil {
				return nil, fmt.Errorf("%w: seq=%d 成交正文解析失败: %v", ErrAuditBroken, rec.Seq, err)
			}
			if err := book.AppendFill(entry); err != nil {
				return nil, fmt.Errorf("ledger: 重放 seq=%d 成交失败: %w", rec.Seq, err)
			}
		case auditKindLot:
			var lot PositionLot
			if err := json.Unmarshal(rec.Payload, &lot); err != nil {
				return nil, fmt.Errorf("%w: seq=%d 持仓正文解析失败: %v", ErrAuditBroken, rec.Seq, err)
			}
			if err := book.AppendLot(lot); err != nil {
				return nil, fmt.Errorf("ledger: 重放 seq=%d 持仓失败: %w", rec.Seq, err)
			}
		case auditKindCash:
			var cash CashLedgerEntry
			if err := json.Unmarshal(rec.Payload, &cash); err != nil {
				return nil, fmt.Errorf("%w: seq=%d 现金正文解析失败: %v", ErrAuditBroken, rec.Seq, err)
			}
			if err := book.AppendCash(cash); err != nil {
				return nil, fmt.Errorf("ledger: 重放 seq=%d 现金失败: %w", rec.Seq, err)
			}
		default:
			return nil, fmt.Errorf("%w: seq=%d 出现未知种类 %q", ErrAuditBroken, rec.Seq, rec.Kind)
		}
	}
	return book, nil
}

// DailyAggregate 是「某日某标的」的成交聚合（双格式对写的比对单元）。
type DailyAggregate struct {
	// Date 是成交日（UTC，YYYY-MM-DD）。
	Date string `json:"date"`
	// Symbol 是标的。
	Symbol string `json:"symbol"`
	// Fills 是成交笔数。
	Fills int `json:"fills"`
	// BuyQty / SellQty 是买卖成交量（股）。
	BuyQty  float64 `json:"buy_qty"`
	SellQty float64 `json:"sell_qty"`
	// BuyNotional / SellNotional 是买卖成交额（元）。
	BuyNotional  float64 `json:"buy_notional"`
	SellNotional float64 `json:"sell_notional"`
	// Fee 是费用合计（元）。
	Fee float64 `json:"fee"`
}

// AggregateDaily 把成交流聚合成日 × 标的的聚合（按 Date、Symbol 升序）。
//
// 用 UTC 归日：回放/回测的时间戳都带显式时区，按 UTC 归并才与
// `run_spec` 里的时间口径一致（本地时区归日会在夏令时边界切出两种答案）。
func AggregateDaily(fills []FillLedgerEntry) []DailyAggregate {
	type key struct {
		date   string
		symbol string
	}
	buckets := map[key]*DailyAggregate{}
	for _, fill := range fills {
		k := key{date: fill.FilledAt.UTC().Format("2006-01-02"), symbol: fill.Symbol}
		agg, ok := buckets[k]
		if !ok {
			agg = &DailyAggregate{Date: k.date, Symbol: k.symbol}
			buckets[k] = agg
		}
		agg.Fills++
		agg.Fee += fill.Fee
		notional := fill.Price * fill.Quantity
		if fill.Side == SideSell {
			agg.SellQty += fill.Quantity
			agg.SellNotional += notional
			continue
		}
		agg.BuyQty += fill.Quantity
		agg.BuyNotional += notional
	}
	out := make([]DailyAggregate, 0, len(buckets))
	for _, agg := range buckets {
		out = append(out, *agg)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].Symbol < out[j].Symbol
	})
	return out
}

// AggregateDiff 是一条双写差异（core 账本聚合一侧 vs 外部日聚合一侧）。
type AggregateDiff struct {
	// Date / Symbol 定位差异所在的聚合键。
	Date   string `json:"date"`
	Symbol string `json:"symbol"`
	// Field 是差异字段名。
	Field string `json:"field"`
	// Ledger 是本侧（core JSONL 账本）的值。
	Ledger float64 `json:"ledger"`
	// External 是外部（data 仓由同一批成交聚合出的日表）的值。
	External float64 `json:"external"`
}

// DiffAggregates 比对两份日聚合，返回逐字段差异（升序，空 = 一致）。
//
// 只比数值字段：笔数差异同样重要，所以 `Fills` 也参与比较。缺一边的
// 聚合键按 0 处理 —— 「外部少了一天」正是要抓的漏写。
func DiffAggregates(ledgerAgg, externalAgg []DailyAggregate) []AggregateDiff {
	index := func(rows []DailyAggregate) map[string]DailyAggregate {
		out := make(map[string]DailyAggregate, len(rows))
		for _, row := range rows {
			out[row.Date+"|"+row.Symbol] = row
		}
		return out
	}
	left, right := index(ledgerAgg), index(externalAgg)
	keys := make([]string, 0, len(left)+len(right))
	seen := map[string]bool{}
	for k := range left {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range right {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var diffs []AggregateDiff
	for _, k := range keys {
		l, r := left[k], right[k]
		date, symbol := l.Date, l.Symbol
		if date == "" {
			date, symbol = r.Date, r.Symbol
		}
		add := func(field string, lv, rv float64) {
			if absDiff(lv, rv) <= aggregateEpsilon {
				return
			}
			diffs = append(diffs, AggregateDiff{Date: date, Symbol: symbol, Field: field, Ledger: lv, External: rv})
		}
		add("fills", float64(l.Fills), float64(r.Fills))
		add("buy_qty", l.BuyQty, r.BuyQty)
		add("sell_qty", l.SellQty, r.SellQty)
		add("buy_notional", l.BuyNotional, r.BuyNotional)
		add("sell_notional", l.SellNotional, r.SellNotional)
		add("fee", l.Fee, r.Fee)
	}
	return diffs
}

// auditHash 计算一条审计行的内容 hash。
func auditHash(seq uint64, kind string, payload json.RawMessage, prev string) (string, error) {
	canonical, err := json.Marshal(struct {
		Seq      uint64          `json:"seq"`
		Kind     string          `json:"kind"`
		Payload  json.RawMessage `json:"payload"`
		PrevHash string          `json:"prev_hash"`
	}{Seq: seq, Kind: kind, Payload: payload, PrevHash: prev})
	if err != nil {
		return "", fmt.Errorf("ledger: 计算审计 hash 失败: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// aggregateEpsilon 是日聚合比对的浮点容差（元 / 股，1e-6）。
const aggregateEpsilon = 1e-6

// absDiff 返回 |a-b|（避免引入 math 只为一次比较的调用点歧义）。
func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

package mining

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"

	"tellurion/pkg/expression"
)

// Snapshot 是挖掘与治理求值唯一的数据来源：**启动前预加载**好的规范化层
// 数据切片（「考前发资料」，蓝图 §7.2）。
//
// 防偷看（D8 ④ 命根子之二）在这里是结构性的，不是约定：本类型只有读方法，
// 流水线不持有 marketdata.Provider / DB 连接，「运行时查数据」没有入口。
// 于是「同快照 ⇒ 同结果」成立，复现性与可比性都由它兜底。
type Snapshot struct {
	// Fields: field → symbol → 升序日频序列（末点 = as-of 当日）。
	Fields map[string]map[string][]float64
}

// NewSnapshot 由「field → symbol → series」构造快照。
func NewSnapshot(fields map[string]map[string][]float64) *Snapshot {
	if fields == nil {
		fields = map[string]map[string][]float64{}
	}
	return &Snapshot{Fields: fields}
}

// Fingerprint 返回快照的内容指纹（字段名 / 代码 / 逐点数值，升序规范化）。
//
// 用途是把结论钉在**数据身份**上（I-V11.P6 的运行指纹、I-V13.P3 的
// dataset_snapshot_hash 对账）：同一份快照两次跑出的指纹必须相等，改一个
// 点位即变。代价是 O(数据量)，按轮次调用（不是按候选调用）。
func (s *Snapshot) Fingerprint() string {
	if s == nil {
		return ""
	}
	fields := make([]string, 0, len(s.Fields))
	for f := range s.Fields {
		fields = append(fields, f)
	}
	sort.Strings(fields)

	h := sha256.New()
	for _, f := range fields {
		bySymbol := s.Fields[f]
		symbols := make([]string, 0, len(bySymbol))
		for sym := range bySymbol {
			symbols = append(symbols, sym)
		}
		sort.Strings(symbols)
		for _, sym := range symbols {
			fmt.Fprintf(h, "%s\x00%s\x00%d", f, sym, len(bySymbol[sym]))
			for _, v := range bySymbol[sym] {
				fmt.Fprintf(h, "\x00%s", strconv.FormatFloat(v, 'g', -1, 64))
			}
			h.Write([]byte{'\n'})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// MissingFields 返回 fields 中快照**完全没有**的列（字段不在快照，或其下
// 一个 symbol 都没有）。
//
// 用途是海选的「不可评估」判定（I-V11.P1 / E-V09-4）：快照缺一列时，公式
// 在它上面恒 NaN——那是**数据缺口**，不是「这条因子不好」。两者必须分开记，
// 否则缺口会被记成淘汰，统计上把「没测过」投成「测了不行」。
func (s *Snapshot) MissingFields(fields []string) []string {
	if s == nil {
		return slices.Clone(fields)
	}
	var missing []string
	for _, f := range fields {
		bySymbol, ok := s.Fields[f]
		if !ok || len(bySymbol) == 0 {
			missing = append(missing, f)
		}
	}
	sort.Strings(missing)
	return missing
}

// symbols 返回快照内的全部股票代码（升序，确定性）。
func (s *Snapshot) symbols() []string {
	seen := make(map[string]bool)
	for _, bySymbol := range s.Fields {
		for sym := range bySymbol {
			seen[sym] = true
		}
	}
	out := make([]string, 0, len(seen))
	for sym := range seen {
		out = append(out, sym)
	}
	sort.Strings(out)
	return out
}

// provider 把快照适配成表达引擎的 DataProvider，只暴露候选声明用到的字段。
func (s *Snapshot) provider(fields []string) expression.DataProvider {
	fs := make([]string, len(fields))
	copy(fs, fields)
	sort.Strings(fs)
	return &snapshotProvider{snap: s, fields: fs, symbols: s.symbols()}
}

// snapshotProvider 是快照的只读 DataProvider 适配器。
type snapshotProvider struct {
	snap    *Snapshot
	fields  []string
	symbols []string
}

// GetSymbols / Fields 返回副本：调用方（表达式引擎之外的使用者）可以自由
// 修改返回切片，不会破坏 provider 内部状态。
func (p *snapshotProvider) GetSymbols() []string { return slices.Clone(p.symbols) }

func (p *snapshotProvider) Fields() []string { return slices.Clone(p.fields) }

func (p *snapshotProvider) GetField(symbol, field string, lookback int) ([]float64, error) {
	bySymbol, ok := p.snap.Fields[field]
	if !ok {
		// 快照没装这个字段：对该 symbol 一律 NaN。这不是 error——混源
		// universe 下「有行情没财报」是常态，缺失≠0（产出侧即缺失）。
		return []float64{math.NaN()}, nil
	}
	series, ok := bySymbol[symbol]
	if !ok {
		return []float64{math.NaN()}, nil
	}
	// 窗口语义与生产 provider 一致（OHLCVDataProvider.GetField：lookback>0
	// 时只取最近 lookback 根）。沙箱求值若无视 lookback，就会在比生产**更长**
	// 的窗口上判「公式能跑」，于是窗口取窄的定义在沙箱放行、到生产侧变形。
	if lookback > 0 && len(series) > lookback {
		return series[len(series)-lookback:], nil
	}
	return series, nil
}

// describe 渲染快照规模（用于审计留痕 / 报错文案，不参与判定）。
func (s *Snapshot) describe() string {
	fields := make([]string, 0, len(s.Fields))
	for f := range s.Fields {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	return fmt.Sprintf("%d fields %v / %d symbols", len(fields), fields, len(s.symbols()))
}

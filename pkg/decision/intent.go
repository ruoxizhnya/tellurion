package decision

// V-02.P2（E-V02-1，core 侧）：控制面输入的唯一形状 = `domain.IntentEnvelope`。
//
// 控制面（研究 / 模型 / AI）与执行面的边界不是「约定」，而是**类型**：
// `IntentEnvelope` 里没有数量、没有价格、没有方向、没有订单，所以「AI 顺手
// 下一单」在这里连字段都没有。本文件把边界补齐为三个可执行的拒绝：
//
//  1. 可执行载荷：假设 / 推理文本里出现 SQL / 代码 / 命令特征 ⇒ 拒绝
//     （判定复用 contracts `IntentEnvelope.Validate`）；
//  2. 无证据：没有 evidence_refs（或缺 content_hash）⇒ 拒绝；
//  3. 伪意图：JSON 里出现 quantity / price / side / order(s) 等订单指令键
//     ⇒ 拒绝。这一条只能在**解析层**做——结构体里没有的字段，只有原始
//     JSON 还能告诉你有。
//
// 通过校验的意图携带内容寻址 hash（`Intent.Hash`），决策记录引用它，
// 于是「这条订单对应哪次决策、哪份意图」是同一串字节，而不是两次抄写。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// ErrPseudoIntent 表示输入不是意图，而是夹带订单指令 / 可执行载荷的伪意图。
var ErrPseudoIntent = errors.New("decision: 伪意图（意图不承载订单指令与可执行载荷）")

// forbiddenIntentFields 是「出现即说明这不是意图」的顶层 JSON 键。
//
// 判据不是穷举（穷举不可能完备），而是堵住**唯一有意义的那条路**：
// 意图里可以声明目标权重，不可以声明「买多少股、什么价、往哪边」。
var forbiddenIntentFields = map[string]bool{
	"order":        true,
	"orders":       true,
	"quantity":     true,
	"qty":          true,
	"price":        true,
	"limit_price":  true,
	"stop_price":   true,
	"side":         true,
	"direction":    true,
	"instructions": true,
	"payload":      true,
	"script":       true,
	"sql":          true,
	"code":         true,
	"command":      true,
	"exec":         true,
}

// Intent 是**已校验**的意图：只能由 NewIntent / ParseIntent 构造，
// 因此持有 Intent 就等于持有「它已经过了边界检查」这一事实。
type Intent struct {
	envelope cdom.IntentEnvelope
	hash     string
}

// NewIntent 校验信封并计算意图身份。
func NewIntent(env cdom.IntentEnvelope) (Intent, error) {
	if err := env.Validate(); err != nil {
		return Intent{}, fmt.Errorf("decision: 意图未通过边界校验: %w", err)
	}
	canonical, err := json.Marshal(env)
	if err != nil {
		return Intent{}, fmt.Errorf("decision: 意图无法序列化（无法计算身份）: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return Intent{
		envelope: cloneEnvelope(env),
		hash:     hex.EncodeToString(sum[:]),
	}, nil
}

// ParseIntent 从原始 JSON 解析意图：先做伪意图体检，再严格解析。
//
// 严格解析（DisallowUnknownFields）是第二道：结构体没有的字段一律拒绝，
// 而不是静默丢弃 —— 静默丢弃会让「我明明带了 price」变成一条看似合法的意图。
func ParseIntent(raw []byte) (Intent, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Intent{}, fmt.Errorf("decision: 意图不是合法的 JSON 对象: %w", err)
	}
	for key := range probe {
		if forbiddenIntentFields[strings.ToLower(key)] {
			return Intent{}, fmt.Errorf(
				"%w: 顶层字段 %q 是订单指令通道（意图只允许假设 / 目标权重 / 证据）",
				ErrPseudoIntent, key)
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var env cdom.IntentEnvelope
	if err := decoder.Decode(&env); err != nil {
		return Intent{}, fmt.Errorf("decision: 意图解析失败: %w", err)
	}
	return NewIntent(env)
}

// Hash 是意图的内容寻址身份（64 位小写 hex）。
func (i Intent) Hash() string { return i.hash }

// Envelope 返回意图信封的深拷贝（调用方改它不影响意图身份）。
func (i Intent) Envelope() cdom.IntentEnvelope { return cloneEnvelope(i.envelope) }

// cloneEnvelope 复制所有可变部分。
func cloneEnvelope(env cdom.IntentEnvelope) cdom.IntentEnvelope {
	if env.TargetPortfolio != nil {
		holdings := make([]cdom.TargetHolding, len(env.TargetPortfolio))
		copy(holdings, env.TargetPortfolio)
		env.TargetPortfolio = holdings
	}
	if env.EvidenceRefs != nil {
		refs := make([]cdom.EvidenceRef, len(env.EvidenceRefs))
		copy(refs, env.EvidenceRefs)
		env.EvidenceRefs = refs
	}
	if env.Constraints != nil {
		constraints := make(map[string]any, len(env.Constraints))
		for k, v := range env.Constraints {
			constraints[k] = v
		}
		env.Constraints = constraints
	}
	return env
}

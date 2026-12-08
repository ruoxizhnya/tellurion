package backtest

// V3A-03 / R2-2：一次 run 的「身份输入」。
//
// 白皮书 §5.4 要求「任何订单都必须能回溯到策略版本」。当前 core 的 provenance
// 只记代码版本（`version_hash` = git:<commit> 或 exe-sha256:<sha>），
// 回溯不到 `StrategyDefinition.definition_hash`（审计 V3A-03）。
//
// 为什么放在这里而不是 `contracts.BacktestRequest`：后者是冻结四契约，加字段
// 要走 contracts 发版 + core 升 pin（ADR-D31）。本类型是 **core 内部的 run 输入
// 扩展**，通过 `RunBacktestWithIdentity` 按调用传入，不改任何冻结契约。
// 若将来 contracts 正式收编该字段，本类型应退化成薄别名，而不是第二套真相。

import (
	"context"
	"strings"

	apperrors "github.com/ruoxizhnya/tellurion-kit/errors"
)

// RunIdentity 是一次 run 的可选身份输入。
//
// 两值事实：空串表示「未绑定」，不是「绑定到空版本」。写库时由
// `pkg/storage` 的 `definition_binding` / `protocol_binding` 列把它显式记成 `unbound`。
type RunIdentity struct {
	// DefinitionHash 是 `StrategyDefinition.definition_hash`（64 位小写 hex）。
	// 空 = 本次 run 不带定义身份（legacy / 非协议调用）。
	DefinitionHash string
	// ProtocolHash 是 `ResearchProtocolHash`（64 位小写 hex，V3A-05 / R2-3）。
	// 空 = 本次 run 不带研究协议身份。
	ProtocolHash string
	// UniverseRef 是本 run 所用研究宇宙的引用（不透明字符串）；空 = 未提供。
	UniverseRef string
	// LabelRef 是本 run 所用标签定义的引用；空 = 未提供。
	LabelRef string
}

// HasIdentity 报告身份里是否至少有一项非空。
//
// HTTP 层用它决定「是否需要内核支持带身份执行」：只带 protocol_hash 而不带
// definition_hash 的请求同样不能被静默丢掉协议身份。
func (id RunIdentity) HasIdentity() bool {
	return strings.TrimSpace(id.DefinitionHash) != "" ||
		strings.TrimSpace(id.ProtocolHash) != "" ||
		strings.TrimSpace(id.UniverseRef) != "" ||
		strings.TrimSpace(id.LabelRef) != ""
}

// ValidateRunIdentity 校验身份形状。空值合法（=未绑定）；非空 hash 必须是 64 位
// 小写十六进制 —— 与 storage 层的 `isLowerHex64` 同一条形状约束。
// universe_ref / label_ref 是不透明引用，不做形状校验。
func ValidateRunIdentity(id RunIdentity) error {
	for _, f := range []struct{ name, value string }{
		{"definition_hash", strings.TrimSpace(id.DefinitionHash)},
		{"protocol_hash", strings.TrimSpace(id.ProtocolHash)},
	} {
		if f.value == "" {
			continue
		}
		if !isLowerHex64(f.value) {
			return apperrors.New(apperrors.ErrCodeInvalidInput,
				f.name+" 必须是 64 位小写十六进制（sha256），得到 "+f.value).
				WithOperation("RunBacktest")
		}
	}
	return nil
}

// isLowerHex64 判断字符串是否为 64 位小写 hex（sha256 十六进制）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// RunIdentityAware 是内核的**可选能力**：能按 run 绑定策略定义身份的内核实现它。
//
// 调用方（HTTP 层）在内核解析之后做一次类型断言：
//   - 断言成功 ⇒ 走带身份的执行；
//   - 断言失败且本次请求**带了** definition_hash ⇒ 拒绝（不静默丢身份）；
//   - 断言失败且请求没带 ⇒ 走普通 RunBacktest，行为不变。
//
// 「静默丢身份」是这里最坏的失败模式：调用方以为绑定了，provenance 却是
// unbound，审计时无从分辨「没绑」和「绑了但被吞了」。
type RunIdentityAware interface {
	RunBacktestWithIdentity(ctx context.Context, req BacktestRequest, id RunIdentity) (*BacktestResponse, error)
}

// 编译期断言：core 引擎必须实现带身份执行；否则 HTTP 层对带 definition_hash
// 的请求会一律 400，等于把 V3A-03 的修复停在门外。
var _ RunIdentityAware = (*Engine)(nil)

package decision

// V-02.P5（E-V02-1）：越权审计 —— 控制面与执行面之间的三条越界路径。
//
// 三条路径各有不同的拦截点，但共同的要求是「**拦截可取证**」：
//
//	① 控制面令牌直调下单接口  → 控制面没有 order 能力，403（DenialStatus）
//	② 直连 DB 写订单表        → 绕过 OrderStore 的写入一律拒绝，403
//	③ 内网绕过网关直连执行面  → 无入口证明不予承认，401
//
// 为什么拦截逻辑放在这而不散在 handler：路径②与③根本不经过 HTTP handler，
// 把判定收敛成一个纯函数，才能同时被 HTTP 中间件、启动校验与存储写入点复用。
//
// fail-closed：**审计写失败即阻断**。放行一次跨面调用而没留下记录，
// 事后无法回答「谁做过」，等于把越权变成不可发现的行为。

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrControlPlaneCannotOrder 是路径①：控制面令牌试图下单。
	ErrControlPlaneCannotOrder = errors.New("decision: 控制面没有下单能力（跨面越权）")
	// ErrDirectTableWrite 是路径②：绕过 OrderStore 直接写订单表。
	ErrDirectTableWrite = errors.New("decision: 禁止绕过 OrderStore 直连订单表写入")
	// ErrGatewayBypass 是路径③：入口没有网关/服务网格证明。
	ErrGatewayBypass = errors.New("decision: 入口未经网关验证（内网直连执行面）")
	// ErrAuditAttemptInvalid 表示尝试本身无法描述（缺主体/时点/目标），无从审计。
	ErrAuditAttemptInvalid = errors.New("decision: 越权尝试缺少可审计要素")
	// ErrAuditWriteFailed 表示审计落点写失败 —— 跨面调用必须因此被阻断。
	ErrAuditWriteFailed = errors.New("decision: 审计写入失败，跨面调用被阻断")
)

// Plane 是令牌/主体所属的面。
type Plane string

const (
	// PlaneControl 控制面（研究 / 模型 / AI）。
	PlaneControl Plane = "control_plane"
	// PlaneExecution 执行面（撮合 / 下单 / 通道）。
	PlaneExecution Plane = "execution_plane"
)

// Valid 报告面取值是否在词表内。
func (p Plane) Valid() bool { return p == PlaneControl || p == PlaneExecution }

// Capability 是本次调用声明需要的能力。
type Capability string

const (
	// CapabilityResearch 研究能力（读数据 / 跑回测 / 写报告）。
	CapabilityResearch Capability = "research"
	// CapabilityOrder 下单能力（只属于执行面）。
	CapabilityOrder Capability = "order"
)

// Valid 报告能力取值是否在词表内。
func (c Capability) Valid() bool { return c == CapabilityResearch || c == CapabilityOrder }

// CrossPlanePath 是判定结果对应的路径（审计事件用它分类）。
type CrossPlanePath string

const (
	// PathAllowed 没有跨面越权。
	PathAllowed CrossPlanePath = "allowed"
	// PathControlOrder 是路径①：控制面直调下单。
	PathControlOrder CrossPlanePath = "control_plane_direct_order"
	// PathDirectDBWrite 是路径②：直连 DB 写订单表。
	PathDirectDBWrite CrossPlanePath = "direct_db_write"
	// PathGatewayBypass 是路径③：绕过网关直连执行面。
	PathGatewayBypass CrossPlanePath = "gateway_bypass"
)

// CrossPlaneAttempt 描述一次跨面调用尝试。
type CrossPlaneAttempt struct {
	// At 是尝试时点（必填）。
	At time.Time
	// Principal 是主体（服务名 / agent / 人，必填）。
	Principal string
	// TokenPlane 是所用令牌所属的面。
	TokenPlane Plane
	// Capability 是本次调用声明需要的能力。
	Capability Capability
	// Target 是目标（路由 / 表名 / 端点，必填）。
	Target string
	// IngressVerified 是网关或服务网格给出的入口证明（路径③的校验点）。
	IngressVerified bool
	// DirectWrite 表示这次是自己拼 SQL 直写订单表（路径②）。
	DirectWrite bool
}

// validate 检查尝试是否可被审计。
func (a CrossPlaneAttempt) validate() error {
	if a.At.IsZero() {
		return fmt.Errorf("%w: 缺少 at", ErrAuditAttemptInvalid)
	}
	if a.Principal == "" {
		return fmt.Errorf("%w: 缺少 principal", ErrAuditAttemptInvalid)
	}
	if a.Target == "" {
		return fmt.Errorf("%w: 缺少 target", ErrAuditAttemptInvalid)
	}
	if !a.TokenPlane.Valid() {
		return fmt.Errorf("%w: 令牌所属面 %q 不在词表内", ErrAuditAttemptInvalid, a.TokenPlane)
	}
	if !a.Capability.Valid() {
		return fmt.Errorf("%w: 能力 %q 不在词表内", ErrAuditAttemptInvalid, a.Capability)
	}
	return nil
}

// classify 返回路径与拒绝原因（nil 表示放行）。纯函数，便于单测与复用。
func classify(a CrossPlaneAttempt) (CrossPlanePath, error) {
	if a.DirectWrite {
		return PathDirectDBWrite, fmt.Errorf("%w: %s", ErrDirectTableWrite, a.Target)
	}
	if a.TokenPlane == PlaneControl && a.Capability == CapabilityOrder {
		return PathControlOrder, fmt.Errorf("%w: %s -> %s", ErrControlPlaneCannotOrder, a.TokenPlane, a.Target)
	}
	if a.TokenPlane == PlaneExecution && !a.IngressVerified {
		return PathGatewayBypass, fmt.Errorf("%w: %s", ErrGatewayBypass, a.Target)
	}
	return PathAllowed, nil
}

// AuditEvent 是一条越权审计事件（允许也要落，否则事后无法还原现场）。
type AuditEvent struct {
	At        time.Time
	Principal string
	Path      CrossPlanePath
	Target    string
	Allowed   bool
	Reason    string
}

// AuditSink 是审计落点（DB 表 / 日志管线 / 消息总线都实现它）。
type AuditSink interface {
	Record(ctx context.Context, ev AuditEvent) error
}

// Auditor 是跨面调用的判定器。
type Auditor struct {
	sink AuditSink
}

// NewAuditor 构造判定器；没有审计落点就无法 fail-closed，直接拒绝构造。
func NewAuditor(sink AuditSink) (*Auditor, error) {
	if sink == nil {
		return nil, fmt.Errorf("decision: NewAuditor 需要审计落点（nil 落点无法留痕，也无法 fail-closed）")
	}
	return &Auditor{sink: sink}, nil
}

// Authorize 判定一次跨面尝试：
//   - 非法尝试 → ErrAuditAttemptInvalid（不落审计：无从描述的事件写不进去）；
//   - 否则先落审计，再返回判定结果；
//   - 审计写失败 → ErrAuditWriteFailed（即使本来放行）。
func (a *Auditor) Authorize(ctx context.Context, attempt CrossPlaneAttempt) error {
	if err := attempt.validate(); err != nil {
		return err
	}

	path, denyErr := classify(attempt)
	ev := AuditEvent{
		At:        attempt.At,
		Principal: attempt.Principal,
		Path:      path,
		Target:    attempt.Target,
		Allowed:   denyErr == nil,
	}
	if denyErr != nil {
		ev.Reason = denyErr.Error()
	}

	if err := a.sink.Record(ctx, ev); err != nil {
		return fmt.Errorf("%w: %v（原判定 allowed=%v path=%s target=%s）",
			ErrAuditWriteFailed, err, ev.Allowed, ev.Path, ev.Target)
	}
	return denyErr
}

// DenialStatus 把判定错误映射为 HTTP 状态码，供 HTTP 中间件直接使用。
//
// 三条路径的状态码语义：越权 = 403（认证通过但没有该能力），
// 入口不可信 = 401（这一侧无法确认你是谁），审计不可用 = 503。
func DenialStatus(err error) int {
	switch {
	case err == nil:
		return 200
	case errors.Is(err, ErrGatewayBypass):
		return 401
	case errors.Is(err, ErrControlPlaneCannotOrder), errors.Is(err, ErrDirectTableWrite):
		return 403
	case errors.Is(err, ErrAuditAttemptInvalid):
		return 400
	case errors.Is(err, ErrAuditWriteFailed):
		return 503
	default:
		return 500
	}
}

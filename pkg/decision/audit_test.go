package decision

// I-V02.P5（E-V02-1）判据：越权审计的**三条路径**。
//
// 设计 §1 V-02.P5 的三路径（core 侧的检测/拦截点）：
//  ① 控制面令牌直调下单接口 —— 控制面没有下单能力，401/403；
//  ② 直连 DB 写订单表 —— 绕过 OrderStore 的写入一律拒绝（订单必须带
//     decision_id 的那道门在 pkg/trading，这里负责「谁想绕过」这件事被记录）；
//  ③ 内网绕过网关直连执行面 —— 无网关/服务网格证明的入口不予承认（401）。
//
// 两条附加纪律：
//   - 每一次判定都要落审计（允许也要落），否则事后无法还原「谁在什么时候
//     试图跨面」；
//   - **审计写失败即阻断**：审计不可用时不能放行跨面调用（fail-closed）。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingSink 是内存审计落点。
type recordingSink struct {
	mu     sync.Mutex
	events []AuditEvent
	err    error
}

func (s *recordingSink) Record(_ context.Context, ev AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.events = append(s.events, ev)
	return nil
}

func (s *recordingSink) last(t *testing.T) AuditEvent {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotEmpty(t, s.events, "这次判定没有落审计")
	return s.events[len(s.events)-1]
}

func (s *recordingSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

func attemptAt() time.Time { return time.Date(2026, 3, 2, 1, 35, 0, 0, time.UTC) }

// executionAttempt 是「执行面令牌 + 网关已验证」的合法尝试。
func executionAttempt() CrossPlaneAttempt {
	return CrossPlaneAttempt{
		At:              attemptAt(),
		Principal:       "svc:execution",
		TokenPlane:      PlaneExecution,
		Capability:      CapabilityOrder,
		Target:          "POST /api/execution/orders",
		IngressVerified: true,
	}
}

func TestCrossPlaneAudit(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("路径①：控制面令牌直调下单接口被拒（403）", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		attempt := executionAttempt()
		attempt.Principal = "svc:research"
		attempt.TokenPlane = PlaneControl

		err = auditor.Authorize(ctx, attempt)
		require.Error(t, err, "控制面令牌不得下单")
		assert.True(t, errors.Is(err, ErrControlPlaneCannotOrder), "得到 %v", err)
		assert.Equal(t, 403, DenialStatus(err), "跨面越权应为 403")

		ev := sink.last(t)
		assert.Equal(t, PathControlOrder, ev.Path)
		assert.False(t, ev.Allowed)
		assert.Equal(t, "svc:research", ev.Principal)
		assert.Equal(t, "POST /api/execution/orders", ev.Target)
	})

	t.Run("路径②：绕过 OrderStore 直连 DB 写订单表被拒（403）", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		attempt := executionAttempt()
		attempt.DirectWrite = true
		attempt.Target = "INSERT quant.orders"

		err = auditor.Authorize(ctx, attempt)
		require.Error(t, err, "直连 DB 写订单表必须被拦截")
		assert.True(t, errors.Is(err, ErrDirectTableWrite), "得到 %v", err)
		assert.Equal(t, 403, DenialStatus(err))

		ev := sink.last(t)
		assert.Equal(t, PathDirectDBWrite, ev.Path)
		assert.False(t, ev.Allowed)
		assert.Equal(t, "INSERT quant.orders", ev.Target)
	})

	t.Run("路径③：内网绕过网关直连执行面被拒（401）", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		attempt := executionAttempt()
		attempt.IngressVerified = false

		err = auditor.Authorize(ctx, attempt)
		require.Error(t, err, "无网关证明的入口不得被承认")
		assert.True(t, errors.Is(err, ErrGatewayBypass), "得到 %v", err)
		assert.Equal(t, 401, DenialStatus(err), "入口不可信应为 401")

		ev := sink.last(t)
		assert.Equal(t, PathGatewayBypass, ev.Path)
		assert.False(t, ev.Allowed)
	})

	t.Run("合法跨面之外的正常路径放行且留痕", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		// 控制面做研究：没有下单能力，允许。
		research := CrossPlaneAttempt{
			At:              attemptAt(),
			Principal:       "svc:research",
			TokenPlane:      PlaneControl,
			Capability:      CapabilityResearch,
			Target:          "POST /api/research/runs",
			IngressVerified: true,
		}
		require.NoError(t, auditor.Authorize(ctx, research))
		ev := sink.last(t)
		assert.True(t, ev.Allowed)
		assert.Equal(t, PathAllowed, ev.Path)

		// 执行面下单（带 decision_id 的订单由 pkg/trading 再拦一道）：允许。
		require.NoError(t, auditor.Authorize(ctx, executionAttempt()))
		assert.True(t, sink.last(t).Allowed)
	})

	t.Run("审计写失败即阻断（fail-closed）", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{err: errors.New("audit 表不可写")}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		err = auditor.Authorize(ctx, executionAttempt())
		require.Error(t, err, "审计写不进去时不得放行")
		assert.True(t, errors.Is(err, ErrAuditWriteFailed), "得到 %v", err)
	})

	t.Run("非法尝试被拒绝且不落审计", func(t *testing.T) {
		t.Parallel()
		sink := &recordingSink{}
		auditor, err := NewAuditor(sink)
		require.NoError(t, err)

		err = auditor.Authorize(ctx, CrossPlaneAttempt{})
		assert.True(t, errors.Is(err, ErrAuditAttemptInvalid), "缺主体/时间/目标的尝试无法审计（%v）", err)
		assert.Equal(t, 0, sink.count(), "无法描述的事件写不进审计")
	})

	t.Run("无审计落点无法构造", func(t *testing.T) {
		t.Parallel()
		_, err := NewAuditor(nil)
		assert.Error(t, err)
	})
}

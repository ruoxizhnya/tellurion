package backtest

// V-25.P2 · 影子对照口径锁的**生产位**（ORCH-V2-V25-P2-SHADOW-SPEC-HASH-PRODUCER）。
//
// 口径锁的算法已下沉 `tellurion-contracts/shadow`（v0.23.0）：orchestration
// 搬运、core 生产、analytics 装证据三个跨仓消费方必须算出同一个 hex，任一仓
// 私有一份实现就是两套真相。本文件只做两件事：
//   - 用**实际生效值**（`buildRunProvenance` 组装的那份 RunSpecInput）锁一次；
//   - 把锁档交给显式注入的 sink（orchestration worker 随完成上报带给编排）。
//
// 为什么换手项必须是显式两态而不是 `*float64`：`nil` 同时被读成「未配置」与
// 「未接入」正是这一轮要消灭的歧义。本引擎没接换手门（`SetTurnoverRecorder`
// 未被装配）是一个**事实**，记 `not_attached`；接了才记上限值。

import (
	"context"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/shadow"
)

// ShadowSpecSink 接收一次 run 的锁档。
//
// 只在调用方（orchestration worker）显式注入时才会被调用：没有 sink 的路径
// （HTTP 同步回测、纯内存测试）行为与接线前逐字节一致 —— 不产生锁档、也不因
// 「口径未定义」而拒绝一次与影子对照无关的 run。
type ShadowSpecSink func(shadow.Spec)

type shadowSpecSinkKey struct{}

// WithShadowSpecSink 把锁档接收器放进 ctx。nil sink 等价于不接线。
func WithShadowSpecSink(ctx context.Context, sink ShadowSpecSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, shadowSpecSinkKey{}, sink)
}

// shadowSpecSinkFrom 取出锁档接收器；未接线返回 nil。
func shadowSpecSinkFrom(ctx context.Context) ShadowSpecSink {
	sink, _ := ctx.Value(shadowSpecSinkKey{}).(ShadowSpecSink)
	return sink
}

// lockShadowCaliber 用本引擎的**实际生效值**锁一次 run 的评估口径。
//
// RunSpecInput 由调用方传入（与 run_spec_hash 同一份，见 buildRunProvenance）：
// 费率、滑点、成本模型、撮合时点全部是生效值而不是请求原文，两处各算一遍就会
// 出现「跑的是 A、锁的是 B」。
//
// 换手项取装配事实：接了换手记账 ⇒ `attached` + 日比例；没接 ⇒ `not_attached`。
// 两者都不是「0 = 不限」：未接入渲染成 `未接入`，与任何数值上限的指纹都不同。
func (e *Engine) lockShadowCaliber(in contracts.RunSpecInput) (shadow.Spec, error) {
	turnover := shadow.NotAttachedTurnover()
	if cfg, ok := e.TurnoverRecorderConfig(); ok {
		turnover = shadow.AttachedTurnover(cfg.DailyFraction)
	}
	return shadow.Lock(shadow.Caliber{RunSpec: in, Turnover: turnover})
}

// emitShadowCaliber 锁档并交给 sink；未接线时零动作（行为与接线前一致）。
//
// 单独拆出来是为了让「锁档到底有没有交出去」有直接判据：锁成功了但不调用 sink，
// 上游收单就会永远等不到口径证据，而 run 自身看起来一切正常 —— 那种静默断链
// 只能靠「sink 必须被调用」这一条测试守住。
func (e *Engine) emitShadowCaliber(ctx context.Context, in contracts.RunSpecInput) error {
	sink := shadowSpecSinkFrom(ctx)
	if sink == nil {
		return nil
	}
	locked, err := e.lockShadowCaliber(in)
	if err != nil {
		return err
	}
	sink(locked)
	return nil
}

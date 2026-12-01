package main

// factor_ledger.go —— I-V13.P3（登记驱动计算）在分析服务里的**读入口**接线。
//
// 为什么需要它：因子生命周期的写入口（登记 = POST /api/factor/registrations，
// 签核 = pkg/storage 的 MarkFactorRegistrationValidated / ApproveFactorRegistration）
// 已经把状态推进能力补齐了，但分析服务读不到账本 —— 「有哪些因子可用」「这一版
// 批没批」只能靠编译期种子回答，登记/签核对计算没有任何影响。本文件把
// `pkg/mining.RegistrationBook` 接到分析服务上，让读面与计算都以账本为准：
//
//   - 未登记不可发现：账本里没有的名字，目录里就不存在；
//   - 未批准不对外：draft / screened / validated 不进发现列表，也不出现在
//     按名读面（对外按不存在处理）；
//   - 草稿参与计算必须硬失败：计算入口按名解析「可解析版本」，解析不到
//     直接拒（不回退到 pkg/domain 的内置种子定义，也不静默跳过）。
//
// 为什么不缓存账本快照：ADR-045 D1 规定进程内账本不是权威（重启必须重建），
// ADR-045 D3 又要求 approved 后**无需发版**即可被引用（E-V13-2）。启动时缓存
// 一份会让「刚签核通过」的版本在下次重启前一直不可见 —— 那是把发版偷偷塞回
// 治理链路。因此每次查询都从库里重建；重建失败 fail-closed（503），不拿空
// 账本冒充「没有任何已批准因子」。

import (
	"context"
	"fmt"

	"tellurion/pkg/domain"
	"tellurion/pkg/mining"
)

// factorRegistrationLoader 是账本的持久化读能力（*storage.PostgresStore 满足）。
// 窄接口让 handler 单测不必拖真库。
type factorRegistrationLoader interface {
	LoadFactorRegistrations(ctx context.Context) ([]domain.FactorRegistration, error)
}

// factorLedger 是登记账本的只读投影：每次查询都从库里重建，不持启动快照。
type factorLedger struct {
	loader factorRegistrationLoader
}

// newFactorLedger 构造只读账本。loader 为 nil（未接库）时返回 nil —— 调用方
// 据此把「没接线」与「没有已批准因子」区分开：前者 503，后者才是空目录。
func newFactorLedger(loader factorRegistrationLoader) *factorLedger {
	if loader == nil {
		return nil
	}
	return &factorLedger{loader: loader}
}

// snapshot 从库回读全部登记并重建进程内账本（ADR-045 D1）。
//
// 两条失败都必须冒泡：读库失败与「库里有不合规登记」都是**账本不可用**，
// 不是「账本为空」。把失败折成空目录，等于告诉调用方「一个已批准因子都
// 没有」，那是拿假阴性冒充治理结论。
func (l *factorLedger) snapshot(ctx context.Context) (*mining.RegistrationBook, error) {
	regs, err := l.loader.LoadFactorRegistrations(ctx)
	if err != nil {
		return nil, fmt.Errorf("load factor registrations: %w", err)
	}
	book, err := mining.NewRegistrationBookFrom(regs)
	if err != nil {
		return nil, fmt.Errorf("rebuild factor registration ledger: %w", err)
	}
	return book, nil
}

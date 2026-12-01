package mining

// 登记驱动的计算入口（I-V13.P3 / ADR-045 D3/D6）。
//
// 「按名用一条因子」在生产里必须只有一条路：按名 → 账本解析当前可解析版本
// → 编译 → 求值。新增/修改公式型因子是数据变化（登记 + 生命周期迁移），
// 不需要改 Go 代码、不需要发版。
//
// 本文件把这条路收成一次调用。fail-closed：草稿/海选/未批准、已回滚、已退役
// 的名字一律解析不到——「登记了」不等于「能算」。

import (
	"fmt"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/expression"
)

// CompileEffective 解析一个因子名当前的可解析版本并编译成可求值表达式。
//
// 返回编译产物与**版本哈希**：哈希是这一版的内容指纹，provenance 与回测
// 结果都该钉在它上面（同哈希 ⇒ 同定义 ⇒ 可复现）。
func (b *RegistrationBook) CompileEffective(name cdom.FactorType, limits expression.Limits) (*expression.CompiledDefinition, string, error) {
	def, hash, ok := b.ResolveEffective(name)
	if !ok {
		return nil, "", fmt.Errorf("factor %q: 无可解析版本（未批准/已回滚/未登记），拒绝参与计算", name)
	}
	// expression 包不 import 领域包（该反向依赖已被冻结），由调用方做投影。
	compiled, err := expression.CompileDefinition(expression.Definition{
		Name:        string(def.Name),
		Formula:     def.Formula,
		Validity:    def.Validity,
		InputFields: def.InputFields,
	}, limits)
	if err != nil {
		return nil, "", fmt.Errorf("factor %q: 编译失败（账本里的定义必须可编译）：%w", name, err)
	}
	return compiled, hash, nil
}

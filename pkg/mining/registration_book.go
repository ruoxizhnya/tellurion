package mining

// SVC-CORE-DATA-RETIRE（2026-11-08）：本文件是原 `pkg/data/factor_governance.go`
// 的迁移落点。数据面（connector / ETL / 因子计算）整体退役后，挖掘流水线仍
// 需要一套进程内的登记账本做治理留痕，但它不再属于「数据层」——随唯一使用者
// pkg/mining 留在本包，公式闸门见同包 registry.go（代码型内核的 Go 出口
// 随因子计算一并退役，登记只校验结构/公式，不再绑定 FactorComputer）。

import (
	"fmt"
	"strings"
	"sync"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// ErrRegistrationDuplicate：同一 (因子名, 版本哈希) 重复登记——改定义必须
// 改哈希（版本纪律），原样重放同一版是幂等而非新增。
var ErrRegistrationDuplicate = fmt.Errorf("factor version already registered")

// ErrLedgerFrozen：账本因一致性事故被冻结，拒绝一切新变更（I-V13.P5）。
//
// 冻结是**事故响应**而不是常规状态：回滚后校验发现账本与预期不符（钉住引用
// 失了、或回滚版本仍被解析）时，继续接受登记/迁移只会把错误埋得更深。
// 解冻必须走人工流程（本包不提供自动解冻）。
var ErrLedgerFrozen = fmt.Errorf("factor ledger is frozen after an integrity incident")

// RegistrationBook 是因子登记的进程内账本。
//
// 并发安全（REV-03）：它是**可变**账本——Register/Rollback 直接改
// byNameHash / ordered / audit，故自持 mu 串行化写侧、保护读侧。
//
// 注：因含 mu，本类型**不可按值拷贝**（拷贝会复制锁）；一律以 *RegistrationBook
// 传递——构造入口 NewRegistrationBook / NewRegistrationBookFrom 均返回指针。
type RegistrationBook struct {
	mu sync.RWMutex
	// byNameHash 按 (因子名, 版本哈希) 索引登记记录。
	byNameHash map[cdom.FactorType]map[string]*domain.FactorRegistration
	// ordered 保持登记顺序（判定「最新在册版本」时同刻按登记序取后者，
	// 避免 map 遍历的随机性破坏确定性）。
	ordered []*domain.FactorRegistration
	audit   []domain.RegistrationAuditEntry
	// frozen / frozenReason 是事故冻结状态（I-V13.P5）；零值 = 正常。
	frozen       bool
	frozenReason string
	// verifyRollback 是回滚后的解析校验；单测可替换以钉住「校验失败即冻结」。
	verifyRollback func(b *RegistrationBook, name cdom.FactorType, versionHash string) error
}

// NewRegistrationBook 构造空账本。
func NewRegistrationBook() *RegistrationBook {
	return &RegistrationBook{
		byNameHash:     make(map[cdom.FactorType]map[string]*domain.FactorRegistration),
		verifyRollback: verifyRollbackInvariants,
	}
}

// Frozen 返回账本是否因一致性事故被冻结，以及原因。
func (b *RegistrationBook) Frozen() (bool, string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.frozen, b.frozenReason
}

// Freeze 冻结账本：之后一切登记/迁移/回滚都被拒（事故响应入口，人工调用）。
func (b *RegistrationBook) Freeze(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.frozen = true
	b.frozenReason = reason
}

// guardWritable 在写路径最前面检查冻结状态（调用方持有写锁）。
func (b *RegistrationBook) guardWritable(what string) error {
	if !b.frozen {
		return nil
	}
	return fmt.Errorf("%w: %s 被拒（冻结原因：%s）", ErrLedgerFrozen, what, b.frozenReason)
}

// NewRegistrationBookFrom 用一批已存在的登记（如从库回读）重建账本，
// 逐条过四样校验 + 去重（fail-closed）。不重跑注册表表达式闸门——与
// LoadFactorDefinitions 同款：加载只校验「结构与指纹自洽」。
func NewRegistrationBookFrom(regs []domain.FactorRegistration) (*RegistrationBook, error) {
	b := NewRegistrationBook()
	for _, reg := range regs {
		r := reg
		if err := r.Validate(); err != nil {
			return nil, err
		}
		byHash := b.byNameHash[r.Definition.Name]
		if byHash == nil {
			byHash = make(map[string]*domain.FactorRegistration)
			b.byNameHash[r.Definition.Name] = byHash
		}
		if _, dup := byHash[r.VersionHash]; dup {
			return nil, fmt.Errorf("%w: %s@%s", ErrRegistrationDuplicate, r.Definition.Name, r.VersionHash)
		}
		byHash[r.VersionHash] = &r
		b.ordered = append(b.ordered, &r)
	}
	return b, nil
}

// Register 登记一版定义（治理写入口）。
//
// 顺序即纪律：先过四样校验（domain.FactorRegistration.Validate），再过
// 注册表的表达式闸门（公式可解析 / 过 L1 / identifier ↔ 输入字段双向
// 相等 / 输入字段 ⊆ 规范层字段词表）。登记不是「写个字符串进库」，是
// 「这一版定义真的能算」——与注册表判据同源。
//
// 登记产出的是 **draft**（ADR-045 D3）：进库不等于可用，参与计算必须走完
// 六态迁移到 approved/production。旧语义「登记即生效」已随 ADR-045 退役。
func (b *RegistrationBook) Register(def domain.FactorDefinition, registrar, reason string, at time.Time) (*domain.FactorRegistration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.guardWritable("register"); err != nil {
		return nil, err
	}
	reg := &domain.FactorRegistration{
		Definition:   def,
		VersionHash:  def.VersionHash(),
		Registrar:    registrar,
		ProposedBy:   registrar,
		Status:       domain.RegistrationDraft,
		RegisteredAt: at,
	}
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	if _, err := NewRegistry([]domain.FactorDefinition{def}); err != nil {
		return nil, fmt.Errorf("factor %q: registration failed registry gates: %w", def.Name, err)
	}
	byHash := b.byNameHash[def.Name]
	if byHash == nil {
		byHash = make(map[string]*domain.FactorRegistration)
		b.byNameHash[def.Name] = byHash
	}
	if _, dup := byHash[reg.VersionHash]; dup {
		return nil, fmt.Errorf("%w: %s@%s (a content change must change the version hash)", ErrRegistrationDuplicate, def.Name, reg.VersionHash)
	}
	byHash[reg.VersionHash] = reg
	b.ordered = append(b.ordered, reg)
	b.audit = append(b.audit, domain.RegistrationAuditEntry{
		Name:        def.Name,
		VersionHash: reg.VersionHash,
		Action:      domain.ActionRegister,
		Actor:       registrar,
		Reason:      reason,
		Detail:      fmt.Sprintf("kernel=%s caliber=%s effective_from=%s", def.Kernel, def.Caliber, def.EffectiveFrom),
		At:          at,
	})
	return reg, nil
}

// Rollback 回滚某一版登记：新引用不再命中，历史引用照旧命中。
//
// 只有**可解析**（approved / production）的版本能回滚——draft/screened 之类
// 本来就没参与计算，谈不上回滚。找不到版本、状态不可回滚、已回滚、或
// 缺 actor（审计「谁」）都 fail-closed 报错。
//
// 回滚后立即做解析校验（I-V13.P5）：回滚版本不得再被「新引用」解析到，且
// 按 (名, 版本哈希) 钉住的历史引用必须仍能命中。任一不成立 = 账本一致性事故，
// 立即冻结（拒绝后续一切写），错误里带上冻结原因——继续写只会把错误埋更深。
func (b *RegistrationBook) Rollback(name cdom.FactorType, versionHash, actor, reason string, at time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.guardWritable("rollback"); err != nil {
		return err
	}
	byHash := b.byNameHash[name]
	reg, ok := byHash[versionHash]
	if !ok {
		return fmt.Errorf("factor %q: version %s not registered; nothing to roll back", name, versionHash)
	}
	if reg.Status == domain.RegistrationRolledBack {
		return fmt.Errorf("factor %q: version %s already rolled back", name, versionHash)
	}
	if !reg.Status.Resolvable() {
		return fmt.Errorf("factor %q: version %s is %s; only approved/production versions can be rolled back (nothing resolved it)",
			name, versionHash, reg.Status)
	}
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("factor %q: rollback actor missing (audit trail requires 'who')", name)
	}
	reg.Status = domain.RegistrationRolledBack
	reg.RolledBackAt = &at
	reg.RolledBackBy = actor
	reg.RollbackReason = reason
	b.audit = append(b.audit, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionRollback,
		Actor:       actor,
		Reason:      reason,
		Detail:      "new references will no longer resolve this version; pinned (historical) references still hit",
		At:          at,
	})

	if err := b.verifyRollback(b, name, versionHash); err != nil {
		b.frozen = true
		b.frozenReason = fmt.Sprintf("rollback of %s@%s failed post-rollback resolution verification: %v", name, versionHash, err)
		return fmt.Errorf("%w: %s", ErrLedgerFrozen, b.frozenReason)
	}
	return nil
}

// verifyRollbackInvariants 是回滚后的解析校验（调用方持有写锁，直接读字段）。
func verifyRollbackInvariants(b *RegistrationBook, name cdom.FactorType, versionHash string) error {
	var latest *domain.FactorRegistration
	for _, reg := range b.ordered {
		if reg.Definition.Name != name || !reg.Status.Resolvable() {
			continue
		}
		if latest == nil || reg.RegisteredAt.After(latest.RegisteredAt) {
			latest = reg
		}
	}
	if latest != nil && latest.VersionHash == versionHash {
		return fmt.Errorf("rolled-back version still resolves for new references")
	}
	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return fmt.Errorf("rolled-back version disappeared from the ledger")
	}
	if reg.VersionHash != versionHash {
		return fmt.Errorf("pinned resolution of %s returned %s instead of %s", name, reg.VersionHash, versionHash)
	}
	return nil
}

// ResolveEffective 解析一个因子的「新引用」应命中哪一版：最新的**可解析**
// （approved / production）版本。draft/screened/validated 不参与计算，
// 回滚/退役的版本也不参与。无可解析版本 → ok=false。
func (b *RegistrationBook) ResolveEffective(name cdom.FactorType) (domain.FactorDefinition, string, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var best *domain.FactorRegistration
	for _, reg := range b.ordered {
		if reg.Definition.Name != name || !reg.Status.Resolvable() {
			continue
		}
		// 登记序里越靠后的越新；同刻登记（RegisteredAt 相等）取后者。
		if best == nil || !reg.RegisteredAt.Before(best.RegisteredAt) {
			best = reg
		}
	}
	if best == nil {
		return domain.FactorDefinition{}, "", false
	}
	return best.Definition, best.VersionHash, true
}

// ResolvePinned 解析一个因子的「历史引用」：按版本哈希精确锁定，无论该
// 版本是否已回滚都能命中——历史回测钉着当时的哈希跑，回滚不许破坏复现。
func (b *RegistrationBook) ResolvePinned(name cdom.FactorType, versionHash string) (domain.FactorDefinition, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return domain.FactorDefinition{}, false
	}
	return reg.Definition, true
}

// Registrations 返回登记快照（登记序）。
func (b *RegistrationBook) Registrations() []domain.FactorRegistration {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]domain.FactorRegistration, 0, len(b.ordered))
	for _, reg := range b.ordered {
		out = append(out, *reg)
	}
	return out
}

// Audit 返回审计留痕（登记序）。
func (b *RegistrationBook) Audit() []domain.RegistrationAuditEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]domain.RegistrationAuditEntry, len(b.audit))
	copy(out, b.audit)
	return out
}

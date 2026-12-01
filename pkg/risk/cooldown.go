package risk

// V-35.P1 的最小可验收切片：**冷静期状态机**（按标的 / 策略 / 全局）。
//
// 三条纪律：
//   - **无墙钟**：时钟是显式逻辑 tick（`Advance`），跟事件内核的确定性纪律一致
//     （ADR-044 D3）。用 `time.Now` 会让同一个回测在不同机器上解冻时刻不同。
//   - **窗口显式**：冷却区间是半开区间 `[triggerTick, triggerTick+Window)`，
//     到点自动解除；不存在「凭记忆解冻」。
//   - **冷却只挡新开仓/加仓**（`CheckOpen`），不挡减仓/平仓 —— 否则熔断或冷静期
//     会把止损也一起锁住，那是把风控做成了风险（见 `Firewall.AdmitReduce`）。

import "fmt"

// CooldownScope 是冷静期的生效范围。
type CooldownScope string

const (
	// CooldownScopeSymbol 按标的冷却（同一只票触发后短期不再开仓）。
	CooldownScopeSymbol CooldownScope = "symbol"
	// CooldownScopeStrategy 按策略冷却（一个策略触发后整体静默窗口）。
	CooldownScopeStrategy CooldownScope = "strategy"
	// CooldownScopeGlobal 全局冷却（账户级，任何新开仓都停）。
	CooldownScopeGlobal CooldownScope = "global"
)

// CooldownOp 是冷静期状态机一次操作的类别（审计 / 对拍观察面）。
type CooldownOp string

const (
	// CooldownOpAdvance 是逻辑时钟推进。
	CooldownOpAdvance CooldownOp = "advance"
	// CooldownOpTrigger 是某个键进入/续期冷却。
	CooldownOpTrigger CooldownOp = "trigger"
	// CooldownOpCheckOpen 是「是否允许新开仓」判定。
	CooldownOpCheckOpen CooldownOp = "check_open"
	// CooldownOpRelease 是人工提前解除。
	CooldownOpRelease CooldownOp = "release"
	// CooldownOpRestore 是**重启后从持久化状态恢复**（I-V35.P1 的留痕面）。
	//
	// 与 `CooldownOpTrigger` 分开记：恢复不是「又触发了一次」，把两者混在一起，
	// 审计上就看不出「这条冷却来自哪一次亏损、还是来自上一次进程」。
	CooldownOpRestore CooldownOp = "restore"
	// CooldownOpExpired 是窗口自然到期（不是人工解除，必须与 release 分得开）。
	CooldownOpExpired CooldownOp = "expired"
)

// CooldownObserver 观察冷静期状态机的每一次操作（V-35.P6 审计 / E-V35-3 对拍）。
//
// 为什么观察点必须长在**状态机内部**，而不是让回测与实盘各自记一条日志：
// E-V35-3 要证明的是「两条路径落到同一处判定」。一条自己抄了一份冷静期逻辑的
// 路径不会在这里产生任何事件 —— 对拍当场红；而只比较两侧结论数字的话，
// 两份实现同时写错也会「一致」。
//
// nil = 不观察（生产默认，零开销）。实现方需自行保证并发安全（状态机本身
// 在实盘路径可能被报价回调并发调用）。
type CooldownObserver interface {
	ObserveCooldown(op CooldownOp, key string, tick int, allowed bool)
}

// CooldownConfig 是冷静期配置。
type CooldownConfig struct {
	// Scope 是生效范围；必须是已知取值。
	Scope CooldownScope
	// Window 是冷却窗口长度（tick 数，>=1）。
	Window int
}

// Validate 校验配置可用；不可用的配置不能装配（少一道闸门 ≠ 这道闸门放行）。
func (c CooldownConfig) Validate() error {
	switch c.Scope {
	case CooldownScopeSymbol, CooldownScopeStrategy, CooldownScopeGlobal:
	default:
		return fmt.Errorf("risk: 未知冷静期范围 %q（只接受 symbol / strategy / global）", c.Scope)
	}
	if c.Window < 1 {
		return fmt.Errorf("risk: 冷静期窗口必须 >=1 tick，得到 %d", c.Window)
	}
	return nil
}

// CooldownState 是冷静期状态机（确定性：状态只由触发与 `Advance` 决定）。
type CooldownState struct {
	cfg      CooldownConfig
	now      int
	until    map[string]int
	observer CooldownObserver
	// unknown 非空表示「本进程不知道当前有没有冷却」（典型来源：重启后读库失败）。
	//
	// 未知不是「没有冷却」：熔断侧同一纪律（`TakeoverStatusUnknown`）——读不到
	// 就拒绝开仓，否则一次数据库抖动就等于把所有冷却一次性清空。
	unknown string
}

// NewCooldownState 构造状态机；配置不可用即失败。
func NewCooldownState(cfg CooldownConfig) (*CooldownState, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &CooldownState{cfg: cfg, until: map[string]int{}}, nil
}

// SetObserver 装配观察点（审计 / 对拍）。传 nil 卸载。
//
// 观察点必须在装配期一次性设置：状态机本身不带锁，运行期改它会让并发读
// 出现数据竞争（与实盘报价回调共享时）。
func (s *CooldownState) SetObserver(o CooldownObserver) { s.observer = o }

// Config 返回生效配置（装配日志 / 审计用）。
func (s *CooldownState) Config() CooldownConfig { return s.cfg }

// Tick 返回当前逻辑 tick。
func (s *CooldownState) Tick() int { return s.now }

// Advance 推进逻辑时钟；负数 = 时钟倒退，直接拒绝（严格单调是确定性前提）。
func (s *CooldownState) Advance(ticks int) error {
	if ticks < 0 {
		return fmt.Errorf("risk: 冷静期时钟不得倒退（收到 %d）", ticks)
	}
	s.now += ticks
	s.notify(CooldownOpAdvance, "", true)
	return nil
}

// Key 按配置范围把 (symbol, strategy) 折成冷却键。
func (s *CooldownState) Key(symbol, strategy string) (string, error) {
	switch s.cfg.Scope {
	case CooldownScopeGlobal:
		return "*", nil
	case CooldownScopeStrategy:
		if strategy == "" {
			return "", fmt.Errorf("risk: 冷静期范围为 strategy，但请求没有策略名")
		}
		return strategy, nil
	default:
		if symbol == "" {
			return "", fmt.Errorf("risk: 冷静期范围为 symbol，但请求没有标的")
		}
		return symbol, nil
	}
}

// Trigger 让某个键进入冷却：解冻时刻 = 当前 tick + Window。
func (s *CooldownState) Trigger(key string) error {
	if key == "" {
		return fmt.Errorf("risk: 冷静期触发缺少键")
	}
	s.until[key] = s.now + s.cfg.Window
	s.notify(CooldownOpTrigger, key, true)
	return nil
}

// Release 立即解除某个键的冷却（审计场景：人工复核后提前放行）。
func (s *CooldownState) Release(key string) {
	delete(s.until, key)
	s.notify(CooldownOpRelease, key, true)
}

// Until 返回某个键的解冻 tick；第二个返回值为 false 表示当前没有冷却。
func (s *CooldownState) Until(key string) (int, bool) {
	at, ok := s.until[key]
	return at, ok
}

// snapshot 复制当前全部冷却键（读面用；调用方不得改返回值影响状态机）。
func (s *CooldownState) snapshot() map[string]int {
	out := make(map[string]int, len(s.until))
	for key, at := range s.until {
		out[key] = at
	}
	return out
}

// RestoreUntil 把某个键的冷却恢复到 `untilTick`（**只给重启恢复用**，I-V35.P1）。
//
// 语义三条：
//   - `untilTick <= now` ⇒ 已到期，**不恢复**（返回 false）。到期不是解除：调用方
//     应把它记成 `expired`，人工解除才记 `release`；
//   - 恢复**不是**触发：观察点收到的是 `CooldownOpRestore`，不是 `trigger`；
//   - 恢复只能让冷却变长，不会缩短已有窗口（并集取 max）：两次恢复不会互相抵消。
//
// 为什么需要它：`Trigger` 只能把解冻点设成 `now+Window`，而重启后的剩余窗口一定
// **小于**完整窗口（已经冷过几天了），用 `Trigger` 恢复等于每次重启都重新开始冷却。
func (s *CooldownState) RestoreUntil(key string, untilTick int) (bool, error) {
	if key == "" {
		return false, fmt.Errorf("risk: 冷静期恢复缺少键")
	}
	if untilTick <= s.now {
		return false, nil
	}
	if at, ok := s.until[key]; ok && at >= untilTick {
		s.notify(CooldownOpRestore, key, true)
		return true, nil
	}
	s.until[key] = untilTick
	s.notify(CooldownOpRestore, key, true)
	return true, nil
}

// MarkUnknown 声明「本进程不知道当前有没有冷却」（读库失败 / 未接持久化）。
//
// 未知期间 `CheckOpen` 一律拒绝新开仓：读不到冷却状态不等于没有冷却。
func (s *CooldownState) MarkUnknown(reason string) { s.unknown = reason }

// ClearUnknown 在完整读回持久化状态后解除未知标记。
func (s *CooldownState) ClearUnknown() { s.unknown = "" }

// Unknown 返回未知原因（空 = 已知）。
func (s *CooldownState) Unknown() string { return s.unknown }

// CheckOpen 判定某个键当前是否允许新开仓/加仓；冷却中返回错误并点名解冻时刻。
func (s *CooldownState) CheckOpen(key string) error {
	if s.unknown != "" {
		s.notify(CooldownOpCheckOpen, key, false)
		return fmt.Errorf("risk: 冷静期状态未知（%s）—— 未知不是未冷却，禁止新开仓/加仓", s.unknown)
	}
	at, ok := s.until[key]
	if !ok {
		s.notify(CooldownOpCheckOpen, key, true)
		return nil
	}
	if s.now >= at {
		// 自然到期：留一条 expired，并把条目清掉（否则读面永远报「曾冷却过」）。
		delete(s.until, key)
		s.notify(CooldownOpExpired, key, true)
		s.notify(CooldownOpCheckOpen, key, true)
		return nil
	}
	s.notify(CooldownOpCheckOpen, key, false)
	return fmt.Errorf("risk: %s 处于冷静期（当前 tick %d，解冻于 %d）—— 禁止新开仓/加仓，减仓不受限",
		key, s.now, at)
}

// notify 把一次操作交给观察点（nil = 不观察）。
func (s *CooldownState) notify(op CooldownOp, key string, allowed bool) {
	if s.observer == nil {
		return
	}
	s.observer.ObserveCooldown(op, key, s.now, allowed)
}

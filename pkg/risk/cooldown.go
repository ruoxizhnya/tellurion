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
	cfg   CooldownConfig
	now   int
	until map[string]int
}

// NewCooldownState 构造状态机；配置不可用即失败。
func NewCooldownState(cfg CooldownConfig) (*CooldownState, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &CooldownState{cfg: cfg, until: map[string]int{}}, nil
}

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
	return nil
}

// Release 立即解除某个键的冷却（审计场景：人工复核后提前放行）。
func (s *CooldownState) Release(key string) { delete(s.until, key) }

// Until 返回某个键的解冻 tick；第二个返回值为 false 表示当前没有冷却。
func (s *CooldownState) Until(key string) (int, bool) {
	at, ok := s.until[key]
	return at, ok
}

// CheckOpen 判定某个键当前是否允许新开仓/加仓；冷却中返回错误并点名解冻时刻。
func (s *CooldownState) CheckOpen(key string) error {
	at, ok := s.until[key]
	if !ok || s.now >= at {
		return nil
	}
	return fmt.Errorf("risk: %s 处于冷静期（当前 tick %d，解冻于 %d）—— 禁止新开仓/加仓，减仓不受限",
		key, s.now, at)
}

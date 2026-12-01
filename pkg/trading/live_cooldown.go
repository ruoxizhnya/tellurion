package trading

// RISK-V35-COOLDOWN-UNWIRED 的**生产构造入口**（V-35 收口：能力已建、生产未生效）。
//
// ─── 这文件解决什么 ──────────────────────────────────────────────
//
// `LiveEngine` 原来只有 `NewLiveEngine`，它**不接冷却判据**：止损成交走旧口径
// （任何一笔都冷却），并经 onError 报一次「未经判据」。判据控制器、落库、重启恢复
// 三件事都得由宿主自己拼 —— 拼漏一件，冷却就静默退化成「每次止损都冷却」或
// 「重启即解冻」。
//
// `NewWiredLiveEngine` 是**唯一**的生产构造入口：store / policy / 权益口径缺一即
// 构造失败，内部固定走 `NewPersistentCooldownController`（落库），并在构造时
// `Restore`（重启不解冻）。行为上等价于「把三件事绑成一件」。
//
// ─── 为什么还不能说「生产已生效」 ────────────────────────────────
//
// 本仓今天**没有任何进程构造 `LiveEngine`**（真实实盘路径是 `trading.LiveTrader`
// + `cmd/analysis` 的 `ExecutionHandler`，那条路径没有成交回报流）。所以这里交付的
// 是「能力就绪 + 宿主接线只有一条路可走」，**不是**「冷却在真实下单里生效」。
// 详见 core `docs/TASKS.md` 的 `CORE-V2-W5-LIVE-FILL-FEED` 与 risk 仓
// `RISK-V35-COOLDOWN-UNWIRED` 的重开条件。
//
// ─── 权益口径（必须写死，别让实现者自己猜）────────────────────────
//
// 判据的阈值是 `bps of equity`，所以分母必须是**账户总权益（现金 + 持仓市值）**
// 的**点值**，取的是「处理这笔止损成交的那一刻」的值：
//
//   - 不是曲线：本包不重估、不累计、不看历史；`Equity` 每次调用返回当刻的读数。
//   - 不是可用资金：可用资金少了持仓市值，同一个 3% 会被放大成两个不同的亏损额。
//   - 不是初始资金、不是上次值：取不到就返回 error —— 由引擎上报「判据未执行，
//     冷却未生效」，**不允许**用 0 / 上次值 / 初始资金顶替出一次「看起来判过了」。
//
// 这与回测侧的分母同源（`pkg/backtest` 的权益 = 现金 + 持仓按收盘价重估），
// 两侧才可比。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
)

// LiveCooldownWiring 是实盘冷静期的装配依赖（**全部必填**，缺一即构造失败）。
type LiveCooldownWiring struct {
	// Store 是冷却状态的落库端口。生产实现是 `*storage.PostgresStore`
	// （`quant.risk_cooldown_state`），与闸门读面 `CooldownView` 同源。
	Store risk.CooldownStore

	// Scope 是持久化分区（如 `account:default`）。**必填**，不提供默认值：
	// 装配分区与闸门读面必须同源，而「同源」只有在宿主显式写出同一个值时才能被
	// 复核；给一个默认值等于允许两个面各自猜一个，分叉了也看不出来。
	//
	// 这与**冷却键**的作用域（`risk.CooldownScopeSymbol`）是两件事：键决定
	// 「冷却哪个标的」，分区决定「写进哪一账号的行」。装配 scope 与读面不一致，
	// 闸门就会永远读到「没有冷却」。
	Scope string

	// Policy 是触发判据（版本 / 冷却窗口 / 亏损统计窗口 / 阈值 bps / 权益口径）。
	Policy risk.CooldownTriggerPolicy

	// Equity 返回**此刻的账户总权益点值**（元）。取不到必须返回 error，
	// 绝不是 0 —— 见文件头的口径说明。便捷实现见 `EquityFromBroker`。
	Equity func() (float64, error)
}

// NewWiredLiveEngine 构造一个**接了持久化冷却判据**的实盘引擎。
//
// 顺序刻意如此：先把依赖与判据校验干净，再建状态机 → 持久化壳 → 控制器 → 引擎 →
// 恢复。任何一步失败都返回 error，**不返回一个「半接线」的引擎**：半接线的引擎在
// 生产里看起来是好的，只在出事那天才暴露（那正是 RISK-V35-COOLDOWN-UNWIRED 的由来）。
//
// `asOf` 是「今天」的交易日时间点，用于 `Restore` 计算剩余冻结 tick。它必须是调用方
// 的交易时钟（与 `AdvanceCooldown` 同源），不在这里取 `time.Now()`：实盘的重启恢复
// 与日切推进必须用同一个时钟，否则到期边界会漂。
func NewWiredLiveEngine(
	ctx context.Context,
	asOf time.Time,
	broker Broker,
	dataFeed DataFeed,
	config domain.ExecutionConfig,
	cooldown LiveCooldownWiring,
) (*LiveEngine, error) {
	if cooldown.Store == nil {
		return nil, errors.New("trading: 冷静期装配缺落库端口 —— 不落库的冷却重启即丢，不能当作接上了")
	}
	if cooldown.Equity == nil {
		return nil, errors.New("trading: 冷静期装配缺权益口径 —— bps 阈值没有分母，判据不可执行")
	}
	if asOf.IsZero() {
		return nil, errors.New("trading: 冷静期装配缺交易时钟（asOf 为零值）—— 重启恢复与日切必须同一个时钟")
	}
	if err := cooldown.Policy.Validate(); err != nil {
		return nil, fmt.Errorf("trading: 冷静期判据不可用: %w", err)
	}

	if strings.TrimSpace(cooldown.Scope) == "" {
		return nil, errors.New("trading: 冷静期装配缺持久化分区（Scope）—— 装配分区必须与闸门读面同源，空值会让两个面各猜一个")
	}
	scope := strings.TrimSpace(cooldown.Scope)

	// 冷却键的作用域与回测侧一致（按标的）；持久化分区见 Scope 的注释。
	state, err := risk.NewCooldownState(risk.CooldownConfig{
		Scope:  risk.CooldownScopeSymbol,
		Window: cooldown.Policy.WindowDays,
	})
	if err != nil {
		return nil, fmt.Errorf("trading: 冷静期状态机不可用: %w", err)
	}
	pc, err := risk.NewPersistentCooldown(state, cooldown.Store, scope, cooldown.Policy)
	if err != nil {
		return nil, fmt.Errorf("trading: 冷静期持久化装配失败: %w", err)
	}
	ctl, err := risk.NewPersistentCooldownController(pc)
	if err != nil {
		return nil, fmt.Errorf("trading: 冷静期判据控制器装配失败: %w", err)
	}
	// 读不到库里的冷却状态时**不得**当作「没在冷却」（与熔断接管态同一条纪律）：
	// Restore 失败即构造失败，宿主起不来，而不是带着空内存开市。
	if _, err := pc.Restore(ctx, asOf); err != nil {
		return nil, fmt.Errorf("trading: 冷静期状态恢复失败（读不到库里的冷却行就不许开市）: %w", err)
	}

	engine := NewLiveEngine(broker, dataFeed, config)
	if err := engine.SetCooldownController(ctl, cooldown.Equity); err != nil {
		return nil, fmt.Errorf("trading: 冷静期判据接线失败: %w", err)
	}
	return engine, nil
}

// EquityFromBroker 把 `Broker` 的账户读数包成判据要的权益点值。
//
// ⚠️ 语义依赖 `Broker.GetAccountBalance` 的**契约**：它必须返回**账户总权益**
// （现金 + 持仓市值），不是可用资金、不是昨收净资产。契约写在 `Broker` 接口的
// 方法注释里；某实现返回别的量，本判据的分母就错了（同一个 3% 会变成两个金额），
// 这类错误在用例里看不出来，只能靠端口注释与装配方自证。
//
// 取不到 / 非有限 / 非正一律返回 error：判据缺分母时必须让「冷却未生效」可见，
// 而不是拿 0 或初始资金顶出一个「判过了」的假结论。
func EquityFromBroker(b Broker) func() (float64, error) {
	return func() (float64, error) {
		if b == nil {
			return 0, errors.New("账户权益点值取不到：broker 未注入")
		}
		value, err := b.GetAccountBalance()
		if err != nil {
			return 0, fmt.Errorf("账户权益点值取不到（broker 取数失败）: %w", err)
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
			return 0, fmt.Errorf("账户权益点值无效（%v）—— 不用 0/上次值/初始资金顶替", value)
		}
		return value, nil
	}
}

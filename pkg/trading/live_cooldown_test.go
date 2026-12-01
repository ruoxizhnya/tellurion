package trading

// RISK-V35-COOLDOWN-UNWIRED 收口的判据（能力面）：
//   - `NewWiredLiveEngine` 是唯一生产构造入口，缺 store / policy / 权益口径即失败；
//   - 走这个入口时，止损触发**真的落库**，且 sync.Once 的「未经判据」告警**不出现**；
//   - 重启后库里的冷却仍生效（Restore 不出来就构造失败，不带着空内存开市）。
//
// 说明：本仓今天没有进程构造 LiveEngine（真实路径见 CORE-V2-W5-LIVE-FILL-FEED），
// 所以这些用例证明的是「能力就绪 + 接线只有一条路」，**不是**「生产已生效」。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
)

type fakeCooldownStore struct {
	mu       sync.Mutex
	records  []risk.CooldownRecord
	triggers []risk.CooldownTriggerEvent
	releases []risk.CooldownReleaseEvent
	loadErr  error
}

func (f *fakeCooldownStore) LoadCooldowns(_ context.Context, scope string) ([]risk.CooldownRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	out := make([]risk.CooldownRecord, 0, len(f.records))
	for _, r := range f.records {
		if r.Scope == scope {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeCooldownStore) RecordCooldownTrigger(_ context.Context, ev risk.CooldownTriggerEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.triggers = append(f.triggers, ev)
	return nil
}

func (f *fakeCooldownStore) RecordCooldownRelease(_ context.Context, ev risk.CooldownReleaseEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases = append(f.releases, ev)
	return nil
}

func (f *fakeCooldownStore) triggerCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.triggers)
}

func liveWiringFixtureStore() (*fakeCooldownStore, func() (float64, error)) {
	return &fakeCooldownStore{}, func() (float64, error) { return 1_000_000, nil }
}

func TestNewWiredLiveEngine_WiresPersistentCooldown(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	store, equity := liveWiringFixtureStore()

	eng, err := NewWiredLiveEngine(context.Background(), day, nil, nil, domain.ExecutionConfig{}, LiveCooldownWiring{Scope: "account:default",
		Store:  store,
		Policy: tradingTestPolicy(),
		Equity: equity,
	})
	if err != nil {
		t.Fatalf("NewWiredLiveEngine: %v", err)
	}
	if eng.CooldownController() == nil {
		t.Fatal("生产入口必须接上判据控制器（否则止损仍走「任何一笔都冷却」）")
	}

	var errs []error
	eng.onError = func(err error) { errs = append(errs, err) }

	// 4% 权益的止损越线（阈值 3%）：触发 → 冷却 → 落库。
	eng.handleStopLossCooldown("600000.SH", -40_000, day)

	if got := store.triggerCount(); got != 1 {
		t.Fatalf("触发必须落库一次，得到 %d 条（内存冷却但库里没有 = 重启就丢）", got)
	}
	if err := eng.CooldownState().CheckOpen("600000.SH"); err == nil {
		t.Fatal("越线后必须冷却")
	}
	for _, e := range errs {
		if strings.Contains(e.Error(), "未经判据") {
			t.Fatalf("走生产入口时不该再出现「未经判据」：%v", e)
		}
	}
	if len(errs) != 0 {
		t.Fatalf("正常触发不该上报错误：%v", errs)
	}

	// 小亏（0.5%）不冷却 —— 与「任何一笔都冷却」的旧口径区分开。
	eng.handleStopLossCooldown("600001.SH", -5_000, day)
	if err := eng.CooldownState().CheckOpen("600001.SH"); err != nil {
		t.Fatalf("0.5%% 的止损不该冷却：%v", err)
	}
	if got := store.triggerCount(); got != 1 {
		t.Fatalf("未越线不该落库，触发事件仍应为 1 条，得到 %d", got)
	}
}

func TestNewWiredLiveEngine_RejectsMissingDependencies(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	equity := func() (float64, error) { return 1_000_000, nil }
	store := &fakeCooldownStore{}
	policy := tradingTestPolicy()
	brokenPolicy := policy
	brokenPolicy.EquityBasis = ""

	cases := []struct {
		name   string
		asOf   time.Time
		wiring LiveCooldownWiring
		want   string
	}{
		{"缺落库端口", day, LiveCooldownWiring{Scope: "account:default", Policy: policy, Equity: equity}, "缺落库端口"},
		{"缺权益口径", day, LiveCooldownWiring{Scope: "account:default", Store: store, Policy: policy}, "缺权益口径"},
		{"缺交易时钟", time.Time{}, LiveCooldownWiring{Scope: "account:default", Store: store, Policy: policy, Equity: equity}, "缺交易时钟"},
		{"判据不可用", day, LiveCooldownWiring{Scope: "account:default", Store: store, Policy: brokenPolicy, Equity: equity}, "判据不可用"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			eng, err := NewWiredLiveEngine(context.Background(), tc.asOf, nil, nil, domain.ExecutionConfig{}, tc.wiring)
			if err == nil {
				t.Fatal("缺依赖必须构造失败 —— 半接线的引擎在生产里看起来是好的")
			}
			if eng != nil {
				t.Fatal("构造失败不得返回半接线的引擎")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误必须点名缺什么（want %q）：%v", tc.want, err)
			}
		})
	}

	// 分区是必填而不是有默认值：装配分区与闸门读面必须由宿主写出同一个值。
	noScope := LiveCooldownWiring{Scope: "account:default", Store: store, Policy: policy, Equity: equity}
	noScope.Scope = ""
	if _, err := NewWiredLiveEngine(context.Background(), day, nil, nil, domain.ExecutionConfig{}, noScope); err == nil || !strings.Contains(err.Error(), "缺持久化分区") {
		t.Fatalf("缺持久化分区必须构造失败（不许默认一个可能与读面分叉的分区）：%v", err)
	}
}

// TestNewWiredLiveEngine_RestoresAndStaysFrozenAfterRestart 钉「重启不解冻」。
func TestNewWiredLiveEngine_RestoresAndStaysFrozenAfterRestart(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	store, equity := liveWiringFixtureStore()
	store.records = []risk.CooldownRecord{{
		Scope:           "account:default",
		Key:             "600000.SH",
		Active:          true,
		TriggeredAt:     day.AddDate(0, 0, -1),
		TriggerReason:   "测试：上一进程触发的冷却",
		UntilTradingDay: day.AddDate(0, 0, 2),
		LossBps:         420,
		ThresholdBps:    300,
		Samples:         2,
		PolicyVersion:   "cooldown-loss-window-v1",
	}}

	eng, err := NewWiredLiveEngine(context.Background(), day, nil, nil, domain.ExecutionConfig{}, LiveCooldownWiring{Scope: "account:default",
		Store:  store,
		Policy: tradingTestPolicy(),
		Equity: equity,
	})
	if err != nil {
		t.Fatalf("NewWiredLiveEngine: %v", err)
	}
	if err := eng.CooldownState().CheckOpen("600000.SH"); err == nil {
		t.Fatal("重启后必须仍处于冷却（库里的 active 行不得被当成「没在冷却」）")
	}
}

// TestNewWiredLiveEngine_RestoreFailureRefusesToStart 钉「读不到库就不开市」。
func TestNewWiredLiveEngine_RestoreFailureRefusesToStart(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	store, equity := liveWiringFixtureStore()
	store.loadErr = errors.New("connection refused")

	eng, err := NewWiredLiveEngine(context.Background(), day, nil, nil, domain.ExecutionConfig{}, LiveCooldownWiring{Scope: "account:default",
		Store:  store,
		Policy: tradingTestPolicy(),
		Equity: equity,
	})
	if err == nil {
		t.Fatal("读不到冷却状态必须构造失败（读失败 ≠ 没在冷却）")
	}
	if eng != nil {
		t.Fatal("构造失败不得返回引擎")
	}
	if !strings.Contains(err.Error(), "恢复失败") {
		t.Fatalf("错误必须点名恢复失败：%v", err)
	}
}

// TestEquityFromBroker_NeverSubstitutesZero 钉「取不到不许顶替」。
func TestEquityFromBroker_NeverSubstitutesZero(t *testing.T) {
	t.Parallel()

	if v, err := EquityFromBroker(nil)(); err == nil || v != 0 {
		t.Fatalf("broker 未注入必须报错且不返回可用值：v=%v err=%v", v, err)
	}
	if v, err := EquityFromBroker(failingBroker{})(); err == nil || v != 0 {
		t.Fatalf("broker 取数失败必须报错：v=%v err=%v", v, err)
	}

	good := fixedEquityBroker{balance: 2_500_000}
	if v, err := EquityFromBroker(good)(); err != nil || v != 2_500_000 {
		t.Fatalf("正常读数必须原样返回：v=%v err=%v", v, err)
	}
	if v, err := EquityFromBroker(fixedEquityBroker{balance: 0})(); err == nil || v != 0 {
		t.Fatalf("权益非正必须报错（0 会让 bps 阈值除以 0）：v=%v err=%v", v, err)
	}
}

// fixedEquityBroker 只实现权益读数；其余方法不该被调用。
type fixedEquityBroker struct{ balance float64 }

func (b fixedEquityBroker) Connect() error    { return nil }
func (b fixedEquityBroker) Disconnect() error { return nil }
func (b fixedEquityBroker) SubmitOrder(domain.Order) (string, error) {
	return "", fmt.Errorf("not used")
}
func (b fixedEquityBroker) CancelOrder(string) error              { return fmt.Errorf("not used") }
func (b fixedEquityBroker) GetOrderStatus(string) (string, error) { return "", fmt.Errorf("not used") }
func (b fixedEquityBroker) GetPositions() ([]domain.Position, error) {
	return nil, fmt.Errorf("not used")
}
func (b fixedEquityBroker) GetAccountBalance() (float64, error) { return b.balance, nil }

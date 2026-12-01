package mining

import (
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// TestFactorStatesEffectiveSelection 钉住账本到目录视图的「挑哪一版」：
// 可解析版本压过更新的不可解析版本；回滚后没有可解析版本才回落。
func TestFactorStatesEffectiveSelection(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	book := NewRegistrationBook()

	older := goodCandidate()
	older.Formula = "close / ts_delay(close, 10) - 1"
	newer := goodCandidate()
	newer.Formula = "close / ts_delay(close, 5) - 1"

	defOlder, err := older.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	defNewer, err := newer.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	if _, err := book.Register(defOlder, "alice", "older", at(1)); err != nil {
		t.Fatalf("register older: %v", err)
	}
	// older 走到 approved（可解析）。
	for _, step := range []func() error{
		func() error {
			_, err := book.Transition(cdom.FactorMomentum, defOlder.VersionHash(), domain.RegistrationScreened, "s", "海选", at(2))
			return err
		},
		func() error {
			_, err := book.MarkValidated(cdom.FactorMomentum, defOlder.VersionHash(), "bob", "精验", nil, at(3))
			return err
		},
		func() error {
			_, err := book.Approve(cdom.FactorMomentum, defOlder.VersionHash(), "carol", "审批", testEvidence(defOlder), nil, at(4))
			return err
		},
	} {
		if err := step(); err != nil {
			t.Fatalf("lifecycle step: %v", err)
		}
	}

	// newer 只是 draft：更新的不可解析版本不得顶掉可解析的 older。
	if _, err := book.Register(defNewer, "alice", "newer", at(5)); err != nil {
		t.Fatalf("register newer: %v", err)
	}
	states := book.FactorStates()
	if len(states) != 1 {
		t.Fatalf("每个因子名只该有一条投影，got %+v", states)
	}
	if states[0].VersionHash != defOlder.VersionHash() || states[0].Status != domain.RegistrationApproved {
		t.Fatalf("可解析版本必须压过更新的草稿，got %+v", states[0])
	}

	// 回滚唯一可解析版本后：没有可解析版本，回落到最新一版（草稿）。
	if err := book.Rollback(cdom.FactorMomentum, defOlder.VersionHash(), "dave", "数据口径变了", at(6)); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	states = book.FactorStates()
	if states[0].VersionHash != defNewer.VersionHash() || states[0].Status != domain.RegistrationDraft {
		t.Fatalf("回滚后必须回落到最新版本，got %+v", states[0])
	}
}

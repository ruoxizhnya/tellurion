package main

// B5 判据（一）：登记面的 run 身份经读面喂进闸门。
//
// 钉住三件事：
//   - 登记了完整 run 身份 ⇒ `strategy_identity` 报 present、闸门拿到真身份，
//     缺失清单里不再出现 `strategy_identity` / `reproducibility.*`；
//   - 没登记（或字段不齐）⇒ absent + 原因点名缺什么，**不合成半份身份**；
//   - seed=nil 不被读成 0（那会替 run 断言一个它没用过的随机源）。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/evidence"

	"tellurion/internal/champion"
	"tellurion/pkg/domain"
	"tellurion/pkg/mining"
)

// testRunSpec 是一份合法的 run spec（判据专用，数值不重要）。
func testRunSpec() contracts.RunSpecInput {
	return contracts.RunSpecInput{
		Start:                   time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
		End:                     time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC),
		InitialCapital:          1_000_000,
		StrategyVersionHash:     strings.Repeat("b", 64),
		StrategyParamsEffective: map[string]any{"lookback": 20},
		Universe:                []string{"600519.SH"},
		Frequency:               "1d",
		FillTiming:              "next_open",
		Kernel:                  "go",
		EngineVersion:           "v1",
		Fees:                    map[string]float64{"commission": 0.0003},
		Slippage:                0.001,
		DatasetSnapshotHash:     strings.Repeat("d", 64),
		RiskRulesHash:           strings.Repeat("c", 64),
	}
}

// testRegistrationWithIdentity 给登记绑一份合法 run 身份（seed 显式 0）。
func testRegistrationWithIdentity(t *testing.T, name cdom.FactorType, status domain.RegistrationStatus) domain.FactorRegistration {
	t.Helper()
	registration := testFactorRegistration(name, status)
	zero := int64(0)
	identity := &domain.FactorRunIdentity{
		DatasetSnapshotHash: strings.Repeat("e", 64),
		DataVersion:         "1d:2025-12-30+n=9779#c=ab",
		Comparison: domain.RegistrationComparison{
			Segment:   domain.SegmentTest,
			StartDate: "2025-07-01",
			EndDate:   "2025-12-30",
		},
	}
	require.NoError(t, identity.BindRunSpec(testRunSpec(), &zero))
	registration.RunIdentity = identity
	return registration
}

func classOf(t *testing.T, classes []championEvidenceClass, class evidence.Class) championEvidenceClass {
	t.Helper()
	for _, item := range classes {
		if item.Class == class {
			return item
		}
	}
	t.Fatalf("合并结果里没有 %s：%+v", class, classes)
	return championEvidenceClass{}
}

// miningCatalogEntry 把一条登记过一遍账本，取目录投影（顺带钉住
// Catalog → CatalogEntry 的身份传递：账本里没有的东西目录不允许凭空长出来）。
func miningCatalogEntry(t *testing.T, registration domain.FactorRegistration) mining.CatalogEntry {
	t.Helper()
	book, err := mining.NewRegistrationBookFrom([]domain.FactorRegistration{registration})
	require.NoError(t, err)
	catalog := book.Catalog()
	require.Len(t, catalog, 1)
	return catalog[0]
}

// TestIdentityClass_PresentFromRegistry：身份来自登记面，七项齐才 present。
func TestIdentityClass_PresentFromRegistry(t *testing.T) {
	ctx := context.Background()
	registration := testRegistrationWithIdentity(t, cdom.FactorMomentum, domain.RegistrationApproved)
	source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
		regs: []domain.FactorRegistration{registration},
	}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
		RunID: "run-1",
		Items: []evidence.PackItem{
			validShadowItem(evidence.ClassShadowComparison),
			validShadowItem(evidence.ClassOOSConclusion),
		},
	}})

	snapshot, err := source.Snapshot(ctx, string(cdom.FactorMomentum), "run-1")
	require.NoError(t, err)

	identityClass := classOf(t, snapshot.EvidenceClasses, evidence.ClassStrategyIdentity)
	require.Equal(t, evidence.StatusPresent, identityClass.Status, "登记了完整 run 身份就必须 present：%s", identityClass.Reason)
	require.NotEmpty(t, identityClass.Ref)

	identity := snapshot.Evidence.Identity
	wantHash, err := testRunSpec().Hash()
	require.NoError(t, err)
	require.Equal(t, wantHash, identity.RunSpecHash, "身份里的 run_spec_hash 必须就是 spec 派生值")
	require.Equal(t, string(cdom.FactorMomentum), identity.StrategyRef)
	require.Equal(t, registration.VersionHash, identity.VersionHash)
	require.Equal(t, int64(0), identity.Seed)
	require.Equal(t, "2025-07-01", identity.Comparison.StartDate)

	// 闸门吃到了真身份：identity / reproducibility 不再出现在缺失清单里。
	decision := champion.NewStageGate().Evaluate(champion.StageRequest{
		StrategyID: string(cdom.FactorMomentum),
		From:       snapshot.Stage,
		To:         champion.StageProduction,
		Identity:   snapshot.Evidence.Identity,
		Shadow:     snapshot.Evidence.Shadow,
		OOS:        snapshot.Evidence.OOS,
		V1:         snapshot.Evidence.V1,
	})
	for _, missing := range decision.MissingEvidenceNames() {
		require.False(t, strings.HasPrefix(missing, "strategy_identity"), "身份已齐，不该再点名 %s", missing)
		require.False(t, strings.HasPrefix(missing, "reproducibility."), "身份已齐，不该再点名 %s", missing)
	}
	require.False(t, decision.Allowed, "V1 五要素仍缺三项：放行仍被真实缺口挡住")
	require.Equal(t, []string{
		"v1_elements.file_lake",
		"v1_elements.wide_table",
		"v1_elements.event_engine",
		"v1_elements.oos_and_identity",
	}, decision.MissingEvidenceNames(), "V1 只缺真实没有的四项（风控防火墙真栈有实际拒绝与读面）")
}

// TestIdentityClass_AbsentWhenNotRegistered：没登记就报缺席，不补半份。
func TestIdentityClass_AbsentWhenNotRegistered(t *testing.T) {
	entry := miningCatalogEntry(t, testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved))
	class, identity := identityClassOf(entry)
	require.Equal(t, evidence.StatusAbsent, class.Status)
	require.Nil(t, identity, "缺席不得返回身份")
	require.Contains(t, class.Reason, "run_spec_hash")
	require.Contains(t, class.Reason, "seed")
	require.Contains(t, class.Reason, "comparison")
}

// TestIdentityClass_SeedNilIsNotZero：nil 不被读成 0。
//
// 账本本身已经拒收 seed=nil（`Validate`），这里是读面的第二道：即便某条记录
// 从别的路径漏进来，读面也不许把「没给」渲染成 seed=0。
func TestIdentityClass_SeedNilIsNotZero(t *testing.T) {
	registration := testRegistrationWithIdentity(t, cdom.FactorMomentum, domain.RegistrationApproved)
	nilSeed := *registration.RunIdentity
	nilSeed.Seed = nil
	entry := mining.CatalogEntry{
		Name:        cdom.FactorMomentum,
		VersionHash: registration.VersionHash,
		Status:      registration.Status,
		RunIdentity: &nilSeed,
	}

	class, identity := identityClassOf(entry)
	require.Equal(t, evidence.StatusAbsent, class.Status, "seed 为空时不得报 present")
	require.Nil(t, identity)
	require.Contains(t, class.Reason, "seed")

	// 显式 0 是另一回事：它是合法身份。
	class, identity = identityClassOf(miningCatalogEntry(t, registration))
	require.Equal(t, evidence.StatusPresent, class.Status, "seed 显式 0 是合法身份：%s", class.Reason)
	require.NotNil(t, identity)
	require.Equal(t, int64(0), identity.Seed)
}

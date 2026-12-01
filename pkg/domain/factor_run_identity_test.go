package domain

// B5 判据：登记面的 run 身份（run_spec_hash / dataset_snapshot_hash /
// data_version / seed / 比较窗口）。
//
// 三条「缺了长得像有」在这里各有一条反例，任何人把它改回去都会红：
//   - 空串登记（run_spec_hash / dataset / data_version / 窗口起止 / 段别）；
//   - seed 缺省成 0（nil 与指针指向 0 必须可区分）；
//   - 身份块半截（有字段空着，仍是「登记了」）。

import (
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

// validRunSpec 是一份合法的 run spec（时间、票池、成本口径齐备）。
func validRunSpec() contracts.RunSpecInput {
	return contracts.RunSpecInput{
		Start:                   time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
		End:                     time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC),
		InitialCapital:          1_000_000,
		RiskFreeRate:            0.02,
		StrategyVersionHash:     strings.Repeat("b", 64),
		StrategyParamsEffective: map[string]any{"lookback": 20},
		StockPool:               []string{"600519.SH", "000001.SZ"},
		Universe:                []string{"000001.SZ", "600519.SH"},
		Frequency:               "1d",
		FillTiming:              "next_open",
		Kernel:                  "go",
		EngineVersion:           "v1",
		Fees:                    map[string]float64{"commission": 0.0003},
		Slippage:                0.001,
		CostModel:               "default",
		LotSize:                 100,
		TPlus:                   "t+1",
		PriceLimitRule:          "cn",
		RiskRulesHash:           strings.Repeat("c", 64),
		DatasetSnapshotHash:     strings.Repeat("d", 64),
	}
}

// validRunIdentity 是绑定了合法 spec 的 run 身份（seed 显式给 0）。
func validRunIdentity(t *testing.T) *FactorRunIdentity {
	t.Helper()
	zero := int64(0)
	identity := &FactorRunIdentity{
		DatasetSnapshotHash: strings.Repeat("e", 64),
		DataVersion:         "1d:2025-12-30+n=9779#c=ab",
		Comparison: RegistrationComparison{
			Segment:   SegmentTest,
			StartDate: "2025-07-01",
			EndDate:   "2025-12-30",
		},
	}
	if err := identity.BindRunSpec(validRunSpec(), &zero); err != nil {
		t.Fatalf("BindRunSpec: %v", err)
	}
	return identity
}

// TestBindRunSpec_DerivesHashFromSpec：hash 是 spec 的函数，不是客户端自报。
func TestBindRunSpec_DerivesHashFromSpec(t *testing.T) {
	zero := int64(0)
	spec := validRunSpec()
	want, err := spec.Hash()
	if err != nil {
		t.Fatalf("spec.Hash: %v", err)
	}

	identity := &FactorRunIdentity{
		DatasetSnapshotHash: strings.Repeat("e", 64),
		DataVersion:         "1d:x",
		Comparison:          RegistrationComparison{Segment: SegmentTest, StartDate: "2025-07-01", EndDate: "2025-12-30"},
	}
	if err := identity.BindRunSpec(spec, &zero); err != nil {
		t.Fatalf("BindRunSpec: %v", err)
	}
	if identity.RunSpecHash != want {
		t.Fatalf("run_spec_hash 必须等于同一份 spec 的 Hash()：got %s want %s", identity.RunSpecHash, want)
	}
	if identity.Seed == nil || *identity.Seed != 0 {
		t.Fatalf("seed=0 必须落成非 nil 的 0，got %v", identity.Seed)
	}

	// 改 spec 的一个决定性输入 ⇒ hash 必须变（否则就是一份会撒谎的指纹）。
	changed := validRunSpec()
	changed.InitialCapital = 2_000_000
	other := &FactorRunIdentity{Comparison: identity.Comparison}
	if err := other.BindRunSpec(changed, &zero); err != nil {
		t.Fatalf("BindRunSpec(changed): %v", err)
	}
	if other.RunSpecHash == identity.RunSpecHash {
		t.Fatal("改了本金 run_spec_hash 却不变：hash 不是 spec 的函数")
	}

	// 外部传一个 hash ⇒ 拒收（不静默覆盖，也不静默忽略）。
	forged := &FactorRunIdentity{
		RunSpecHash: strings.Repeat("f", 64),
		Comparison:  identity.Comparison,
	}
	if err := forged.BindRunSpec(spec, &zero); err == nil {
		t.Fatal("外部传入的 run_spec_hash 与 spec 派生值不同时必须拒绝，实际通过了")
	}
}

// TestBindRunSpec_SeedMissingIsNotZero：nil 与「就是 0」是两件事。
func TestBindRunSpec_SeedMissingIsNotZero(t *testing.T) {
	identity := &FactorRunIdentity{Comparison: RegistrationComparison{Segment: SegmentTrain, StartDate: "2025-01-02", EndDate: "2025-06-30"}}
	if err := identity.BindRunSpec(validRunSpec(), nil); err == nil {
		t.Fatal("seed 没给（nil）必须拒绝：缺省不得当 0")
	}

	zero := int64(0)
	if err := identity.BindRunSpec(validRunSpec(), &zero); err != nil {
		t.Fatalf("seed 显式给 0 是合法值，got: %v", err)
	}
}

// TestFactorRunIdentityValidate_MissingFields：每一处空串/缺项都必须被点名。
func TestFactorRunIdentityValidate_MissingFields(t *testing.T) {
	base := validRunIdentity(t)

	cases := []struct {
		name    string
		mutate  func(*FactorRunIdentity)
		wantErr string
	}{
		{"缺 run_spec_hash", func(id *FactorRunIdentity) { id.RunSpecHash = "" }, "run_spec_hash missing"},
		{"run_spec_hash 非 64 hex", func(id *FactorRunIdentity) { id.RunSpecHash = "abc" }, "run_spec_hash"},
		{"缺 dataset_snapshot_hash", func(id *FactorRunIdentity) { id.DatasetSnapshotHash = "" }, "dataset_snapshot_hash missing"},
		{"dataset_snapshot_hash 非 64 hex", func(id *FactorRunIdentity) { id.DatasetSnapshotHash = strings.Repeat("A", 64) }, "dataset_snapshot_hash"},
		{"缺 data_version", func(id *FactorRunIdentity) { id.DataVersion = "" }, "data_version missing"},
		{"seed 没给（nil）", func(id *FactorRunIdentity) { id.Seed = nil }, "seed missing"},
		{"seed 为负", func(id *FactorRunIdentity) { neg := int64(-1); id.Seed = &neg }, "negative"},
		{"比较窗口缺段别", func(id *FactorRunIdentity) { id.Comparison.Segment = "" }, "comparison.segment"},
		{"比较窗口段别不在词表", func(id *FactorRunIdentity) { id.Comparison.Segment = "holdout" }, "comparison.segment"},
		{"比较窗口缺起", func(id *FactorRunIdentity) { id.Comparison.StartDate = "" }, "comparison.start_date missing"},
		{"比较窗口缺止", func(id *FactorRunIdentity) { id.Comparison.EndDate = "" }, "comparison.end_date missing"},
		{"比较窗口起止倒置", func(id *FactorRunIdentity) {
			id.Comparison.StartDate = "2025-12-30"
			id.Comparison.EndDate = "2025-07-01"
		}, "is after end_date"},
		{"比较窗口日期格式", func(id *FactorRunIdentity) { id.Comparison.EndDate = "2025/12/30" }, "must be YYYY-MM-DD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			identity := *base
			identity.Comparison = base.Comparison
			identity.Seed = base.Seed
			tc.mutate(&identity)
			err := identity.Validate()
			if err == nil {
				t.Fatalf("必须拒绝（%s），实际通过", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("错误文案应点名 %q，got: %v", tc.wantErr, err)
			}
		})
	}
}

// TestFactorRegistration_RunIdentityAllOrNone：身份块可选，但给了就必须齐。
func TestFactorRegistration_RunIdentityAllOrNone(t *testing.T) {
	registration := validRegistration()
	if err := registration.Validate(); err != nil {
		t.Fatalf("不绑定 run 的登记必须合法（如实报缺席，不是错）：%v", err)
	}

	registration.RunIdentity = validRunIdentity(t)
	if err := registration.Validate(); err != nil {
		t.Fatalf("完整的 run 身份必须通过：%v", err)
	}

	// 半截身份 = 「登记了但字段空」，必须拒收。
	registration.RunIdentity = &FactorRunIdentity{
		RunSpecHash: validRunIdentity(t).RunSpecHash,
	}
	err := registration.Validate()
	if err == nil {
		t.Fatal("只有 run_spec_hash 的半截身份必须被拒收")
	}
	if !strings.Contains(err.Error(), "run identity") {
		t.Fatalf("错误应点名 run identity，got: %v", err)
	}
}

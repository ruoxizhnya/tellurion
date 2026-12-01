package domain

// 登记面上的 run 身份（B5）：`strategy_identity` 这一类的真来源。
//
// 为什么要落在登记账本上：晋级闸门（`internal/champion/stage_gate.go`）要求
// 身份七项齐全，而登记面此前只有「定义名 + 版本哈希 + 状态」——闸门于是永远
// 只能说「缺 strategy_identity」。身份不是从别处读来的，它就是「这一版是在
// 哪一次 run 上被证明的」：run_spec_hash / dataset_snapshot_hash / data_version /
// seed / 比较窗口。
//
// 三条纪律：
//
//  1. **run_spec_hash 由 run 自己的 spec 派生**（BindRunSpec），不接受外部传一个
//     字符串——传进来的 hash 与 spec 对不上时，它证明的就不是这次 run。
//  2. **seed 缺失 ≠ seed 就是 0**：`Seed` 是 `*int64`，nil = 没给（拒收），
//     指针指向 0 = 显式取 0。把 nil 折成 0 等于替 run 断言一个它没用过的随机源。
//  3. **比较窗口必须说清是训练还是测试段**（`Segment`），并带起止日期；只说
//     「2024-01-01..2024-12-31」分不清是样本内还是样本外，两种窗口上的同一份
//     指标不是同一件事。
//
// 这个块是**可选但全有全无**的：nil = 这一版没绑定 run（如实报缺席，不是
// 「有身份但字段空」）；非 nil 就必须处处填满，缺一项即拒收。

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

// RegistrationSegment 是比较窗口的段别（训练 / 测试）。
//
// 段别是窗口的一部分而不是注释：样本内比出来的差异与样本外的差异在晋级
// 判定上不等价（闸门只认样本外），所以它必须能被机器读。
type RegistrationSegment string

const (
	// SegmentTrain 是训练段（样本内）：可用于拟合，不得作为晋级依据。
	SegmentTrain RegistrationSegment = "train"
	// SegmentTest 是测试段（样本外）：影子/OOS 对照应指向这一段。
	SegmentTest RegistrationSegment = "test"
)

// Valid 报告段别是否在词表内（未知值 fail-closed）。
func (s RegistrationSegment) Valid() bool {
	return s == SegmentTrain || s == SegmentTest
}

// RegistrationComparison 是这一版被对照的窗口：段别 + 起止 + 成本口径。
//
// CommissionRate / SlippageRate 由 `BindRunSpec` 从 run spec 派生（不手填）：
// 同一策略在不同成本假设下的收益不可比，成本口径必须与窗口一起冻结。
type RegistrationComparison struct {
	// Segment 是窗口段别（train / test）。
	Segment RegistrationSegment `json:"segment"`
	// StartDate / EndDate 是窗口起止（YYYY-MM-DD，闭区间）。
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	// CommissionRate 是本次 run 生效的佣金费率（取自 run_spec 的 fees）。
	CommissionRate float64 `json:"commission_rate"`
	// SlippageRate 是本次 run 生效的滑点（取自 run_spec）。
	SlippageRate float64 `json:"slippage_rate"`
}

// FactorRunIdentity 是一条登记绑定的 run 身份（champion 七项里登记面负责的部分）。
type FactorRunIdentity struct {
	// RunSpecHash 是 run 的决定性输入指纹，**只能**由 BindRunSpec 从 spec 派生。
	RunSpecHash string `json:"run_spec_hash"`
	// DatasetSnapshotHash 是数据集合身份（六分量），由数据服务签发、随 run 记录。
	DatasetSnapshotHash string `json:"dataset_snapshot_hash"`
	// DataVersion 是数据版本（`1d:<水位>+n=<行数>#c=<指纹>`）。空串在 provenance
	// 侧是「未登记」的合法语义，但身份冻结不接受未登记：冻的是已知的那份数据。
	DataVersion string `json:"data_version"`
	// Seed 是显式随机源。nil = 没给（拒收），指向 0 = 显式取 0。
	Seed *int64 `json:"seed"`
	// Comparison 是这次 run 的比较窗口与成本口径。
	Comparison RegistrationComparison `json:"comparison"`
}

// BindRunSpec 用 run 自己的 spec 派生 run_spec_hash 与成本口径。
//
// seed 单独以指针传入：`RunSpecInput.Seed` 是 int64，零值无法区分「没给」与
// 「就是 0」。这里要求显式 seed，并把它写进 spec 再算 hash —— 于是 hash
// 覆盖的是真正登记的那个 seed（先算 hash 再补 seed 会得到一份骗人的指纹）。
func (id *FactorRunIdentity) BindRunSpec(spec contracts.RunSpecInput, seed *int64) error {
	if seed == nil {
		return fmt.Errorf("run identity: seed missing（run_spec.seed 的零值无法表达「没给」；缺省不等于 0，seed=0 必须显式给）")
	}
	if *seed < 0 {
		return fmt.Errorf("run identity: seed %d is negative（随机源不能是负数）", *seed)
	}
	if spec.Seed != 0 && spec.Seed != *seed {
		return fmt.Errorf("run identity: seed=%d 与 run_spec.seed=%d 不一致（同一次 run 只能有一个随机源）", *seed, spec.Seed)
	}
	spec.Seed = *seed

	derived, err := spec.Hash()
	if err != nil {
		return fmt.Errorf("run identity: 从 run_spec 派生 run_spec_hash 失败: %w", err)
	}
	if id.RunSpecHash != "" && id.RunSpecHash != derived {
		return fmt.Errorf("run identity: run_spec_hash 不接受外部传入（外部值 %s 与 spec 派生值 %s 不一致）",
			id.RunSpecHash, derived)
	}

	id.RunSpecHash = derived
	seedCopy := *seed
	id.Seed = &seedCopy
	id.Comparison.CommissionRate = spec.Fees["commission"]
	id.Comparison.SlippageRate = spec.Slippage
	return nil
}

// Validate 校验 run 身份处处填满（fail-closed）。
//
// 一条错误点名第一处缺项即可 —— 与 `FactorRegistration.Validate` 的分工：
// 那边报「这一版定义/治理缺什么」，这边只回答「绑定的 run 身份齐不齐」。
func (id FactorRunIdentity) Validate() error {
	if strings.TrimSpace(id.RunSpecHash) == "" {
		return fmt.Errorf("run identity: run_spec_hash missing（必须由 run 自己的 spec 派生，不得留空）")
	}
	if !isLowerHex64(id.RunSpecHash) {
		return fmt.Errorf("run identity: run_spec_hash %q 不是 64 位小写 hex（应由 BindRunSpec 从 spec 派生）", id.RunSpecHash)
	}
	if strings.TrimSpace(id.DatasetSnapshotHash) == "" {
		return fmt.Errorf("run identity: dataset_snapshot_hash missing（没有数据集身份就不是可复现的 run）")
	}
	if !isLowerHex64(id.DatasetSnapshotHash) {
		return fmt.Errorf("run identity: dataset_snapshot_hash %q 不是 64 位小写 hex", id.DatasetSnapshotHash)
	}
	if strings.TrimSpace(id.DataVersion) == "" {
		return fmt.Errorf("run identity: data_version missing（身份冻结不接受「未登记的数据」）")
	}
	if id.Seed == nil {
		return fmt.Errorf("run identity: seed missing（缺省不得当 0；seed=0 必须显式给，nil 与 0 是两件事）")
	}
	if *id.Seed < 0 {
		return fmt.Errorf("run identity: seed %d is negative（随机源不能是负数）", *id.Seed)
	}

	cmp := id.Comparison
	if !cmp.Segment.Valid() {
		return fmt.Errorf("run identity: comparison.segment %q 不在词表内（可选：train / test —— 比较窗口必须说清是训练还是测试段）", cmp.Segment)
	}
	if strings.TrimSpace(cmp.StartDate) == "" {
		return fmt.Errorf("run identity: comparison.start_date missing")
	}
	if strings.TrimSpace(cmp.EndDate) == "" {
		return fmt.Errorf("run identity: comparison.end_date missing")
	}
	start, err := time.Parse("2006-01-02", cmp.StartDate)
	if err != nil {
		return fmt.Errorf("run identity: comparison.start_date %q must be YYYY-MM-DD", cmp.StartDate)
	}
	end, err := time.Parse("2006-01-02", cmp.EndDate)
	if err != nil {
		return fmt.Errorf("run identity: comparison.end_date %q must be YYYY-MM-DD", cmp.EndDate)
	}
	if start.After(end) {
		return fmt.Errorf("run identity: comparison.start_date %s is after end_date %s", cmp.StartDate, cmp.EndDate)
	}
	if math.IsNaN(cmp.CommissionRate) || math.IsInf(cmp.CommissionRate, 0) || cmp.CommissionRate < 0 {
		return fmt.Errorf("run identity: comparison.commission_rate %v 不是 [0, +∞) 内的有限数", cmp.CommissionRate)
	}
	if math.IsNaN(cmp.SlippageRate) || math.IsInf(cmp.SlippageRate, 0) || cmp.SlippageRate < 0 {
		return fmt.Errorf("run identity: comparison.slippage_rate %v 不是 [0, +∞) 内的有限数", cmp.SlippageRate)
	}
	return nil
}

// isLowerHex64 报告 s 是否为 64 位小写 hex（sha-256 的线形状）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Package champion 定义 V1 champion 的**身份口径**（CORE-V2-P1D-A）。
//
// v2 目标 §6 P1d 要求冻结「1 个静态、确定性 champion（V1）」及其身份与对照
// 口径。ODR-076 D2 把它拆成两段：
//
//   - **a 段（本包）**：身份怎么表达、怎么复算、改了怎么被发现 —— 零外部依赖；
//   - **b 段（未开工）**：填哪个版本 hash、引哪份实验证据 —— 等 P1b 通过
//     与 strategy 的 `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` /
//     `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` 两单。
//
// 因此本包**不宣告任何真实 champion 已冻结**：冻结值由 b 段填进
// `docs/v1-champion.md`，清单在 a 段保持 `status: unfrozen`。
//
// 设计取舍：`Hash()` 是身份七项字段的规范编码（JSON 固定字段序）+ 版本前缀的
// SHA-256。它刻意**不**把 `run_spec_hash` / `dataset_snapshot_hash` 的算法搬进
// 来 —— 那两项分别归 provenance 与 replay 两条链路，这里只记录它们的值；
// 复制一份算法就会出现「同一个 hash 两个实现」的第二真相源。
package champion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// SchemaVersion 是身份编码的版本号，参与 hash 输入。
//
// 改字段集 / 改编码顺序都必须同步改这里：否则新旧两套编码可能算出同一个
// hash，让「身份变了会被发现」失效。
const SchemaVersion = "v1-champion-identity/v1"

// StatusUnfrozen 是冻结清单在 a 段的唯一合法状态。
//
// 它出现在清单文件首屏与读面字段上，作用是让人一眼看出「这不是冻结证据」——
// 提前宣告冻结等于越过 P1b 与 strategy 两单（ODR-076 D2）。
const StatusUnfrozen = "unfrozen"

// Comparison 是 champion 的对照口径：成本、滑点与区间。
//
// 口径必须与 champion 一起冻结：同一策略在不同成本假设下的收益不可比，
// 只冻身份不冻口径，等于允许「用更便宜的成本重算出更好看的曲线」。
type Comparison struct {
	CommissionRate float64 `json:"commission_rate"`
	SlippageRate   float64 `json:"slippage_rate"`
	StartDate      string  `json:"start_date"`
	EndDate        string  `json:"end_date"`
}

// Identity 是 V1 champion 的身份七项（v2 §6 P1d 的字段集，一项不多一项不少）。
//
// 字段顺序即编码顺序，参与 hash；新增字段必须同步 `SchemaVersion`。
type Identity struct {
	StrategyRef         string     `json:"strategy_ref"`
	VersionHash         string     `json:"version_hash"`
	RunSpecHash         string     `json:"run_spec_hash"`
	DatasetSnapshotHash string     `json:"dataset_snapshot_hash"`
	DataVersion         string     `json:"data_version"`
	Seed                int64      `json:"seed"`
	Comparison          Comparison `json:"comparison"`
}

// Validate 检查身份是否七项齐全且区间合法。
//
// 一条错误里点名**所有**缺失项（而不是只报第一个）：填表的人一次就能补齐，
// 不必来回试。错误文案里的字段名与 `docs/v1-champion.md` 的七字段逐字对应。
func (i Identity) Validate() error {
	var missing []string
	if i.StrategyRef == "" {
		missing = append(missing, "strategy_ref")
	}
	if i.VersionHash == "" {
		missing = append(missing, "version_hash")
	}
	if i.RunSpecHash == "" {
		missing = append(missing, "run_spec_hash")
	}
	if i.DatasetSnapshotHash == "" {
		missing = append(missing, "dataset_snapshot_hash")
	}
	// data_version 空串在 provenance 侧是「未登记」的显式语义（ODR-075 D2），
	// 但身份冻结不接受未登记：冻结的是「已知的那份数据」，不是「当时不知道」。
	if i.DataVersion == "" {
		missing = append(missing, "data_version")
	}
	if i.Comparison.StartDate == "" {
		missing = append(missing, "start_date")
	}
	if i.Comparison.EndDate == "" {
		missing = append(missing, "end_date")
	}
	if len(missing) > 0 {
		return fmt.Errorf("champion identity incomplete: missing %s", strings.Join(missing, ", "))
	}
	// 日期是 YYYY-MM-DD 定长字符串，字典序即时间序。
	if i.Comparison.StartDate > i.Comparison.EndDate {
		return fmt.Errorf("champion identity invalid: start_date %s is after end_date %s",
			i.Comparison.StartDate, i.Comparison.EndDate)
	}
	return nil
}

// Canonical 返回参与 hash 的规范字节串（版本前缀 + JSON 固定字段序）。
//
// 单独导出是为了让「为什么这个 hash 是这个值」可被人工复核：对拍时不需要
// 反推编码，直接看这段字节即可。
func (i Identity) Canonical() ([]byte, error) {
	if err := i.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(i)
	if err != nil {
		return nil, fmt.Errorf("encode champion identity: %w", err)
	}
	return append([]byte(SchemaVersion+"\n"), payload...), nil
}

// Hash 返回身份 hash（`sha256:<hex>`）。身份不完整时拒绝出值 ——
// 半份身份被读成冻结值，比没有冻结更糟。
func (i Identity) Hash() (string, error) {
	canonical, err := i.Canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

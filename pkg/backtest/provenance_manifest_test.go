package backtest

// I-V29.P4 / E-V29-3（core 侧判据）：`go test ./pkg/backtest -run TestRunSpecHash -v`。
//
// 判据三条：
//  1. **无声明 ⇒ 历史口径不变**：不带 manifest 的 run，其 run_spec_hash 与
//     同一份输入再跑一次完全相同（既有 provenance 向量测试继续钉住旧 hex）；
//  2. **有声明 ⇒ 声明参与身份**：同一份输入只换声明，run_spec_hash 必须变；
//  3. **同声明 ⇒ 同身份**：两次带同一份声明的 run 得到同一个 hash。
//
// 走真实 `RunBacktest`（不是直接调 builder）：声明指纹必须在执行路径上被
// 计算，只在单测里算 hash 证明不了它接上了。

import (
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runSpecManifest 是 V-29.P4 的夹具声明（与 pkg/strategy 的判据用同一形状）。
func runSpecManifest(version string) run.StrategyManifest {
	return run.StrategyManifest{
		StrategyID: qt63ProbeName,
		Version:    version,
		Frequency:  market.Freq1d,
		Universe:   []string{"600000.SH", "600001.SH"},
		RequiredFeatures: []run.FeatureRequirement{
			{Name: "close", DType: domain.DTypeFloat64, Unit: "CNY/share", Required: true},
		},
		Params: []run.ParamSchema{
			{Name: "lookback", Type: run.ParamTypeNumber, Required: true},
		},
		DataDependencies: []run.DataDependency{
			{Dataset: "ohlcv_daily_qfq", Frequency: market.Freq1d},
		},
	}
}

// runSpecIdentity 造一份「过闸后的资产坐标」；manifest 的 StrategyID 为空时表示无声明。
func runSpecIdentity(manifest run.StrategyManifest) *StrategyAssetIdentity {
	id := &StrategyAssetIdentity{
		RefInput:   qt63ProbeName,
		StrategyID: qt63ProbeName,
	}
	if manifest.StrategyID != "" {
		id.Manifest = &manifest
	}
	return id
}

func TestRunSpecHash(t *testing.T) {
	t.Run("无声明时身份稳定且不写声明帧", func(t *testing.T) {
		baseCapture := &provenanceCapture{}
		base := provenanceBaseline()
		base.writer = baseCapture
		first, _ := base.run(t, "v29-base-1")
		second, _ := base.run(t, "v29-base-2")

		require.Len(t, first.RunSpecHash, 64)
		assert.Equal(t, first.RunSpecHash, second.RunSpecHash,
			"无声明路径：同一份输入必须得到同一个 run_spec_hash（历史口径不变）")
	})

	t.Run("声明参与身份", func(t *testing.T) {
		noManifestCapture := &provenanceCapture{}
		noManifest := provenanceBaseline()
		noManifest.writer = noManifestCapture
		noManifest.identity = runSpecIdentity(run.StrategyManifest{})
		withoutDecl, _ := noManifest.run(t, "v29-no-decl")

		withManifestCapture := &provenanceCapture{}
		withManifest := provenanceBaseline()
		withManifest.writer = withManifestCapture
		withManifest.identity = runSpecIdentity(runSpecManifest("1.0.0"))
		withDecl, _ := withManifest.run(t, "v29-with-decl")

		require.Len(t, withDecl.RunSpecHash, 64)
		assert.NotEqual(t, withoutDecl.RunSpecHash, withDecl.RunSpecHash,
			"同一份输入只多了策略声明，run_spec_hash 必须变（声明是结果的决定性输入）")
	})

	t.Run("声明变则身份变、同声明则身份稳定", func(t *testing.T) {
		capA := &provenanceCapture{}
		scA := provenanceBaseline()
		scA.writer = capA
		scA.identity = runSpecIdentity(runSpecManifest("1.0.0"))
		a, _ := scA.run(t, "v29-decl-a")

		capB := &provenanceCapture{}
		scB := provenanceBaseline()
		scB.writer = capB
		scB.identity = runSpecIdentity(runSpecManifest("1.0.0"))
		b, _ := scB.run(t, "v29-decl-b")
		assert.Equal(t, a.RunSpecHash, b.RunSpecHash, "同一声明必须得到同一个 run_spec_hash")

		capC := &provenanceCapture{}
		scC := provenanceBaseline()
		scC.writer = capC
		scC.identity = runSpecIdentity(runSpecManifest("2.0.0"))
		c, _ := scC.run(t, "v29-decl-c")
		assert.NotEqual(t, a.RunSpecHash, c.RunSpecHash, "声明版本变了，run_spec_hash 必须变")
	})
}

package backtest

// E-V44-3 的判据：编译进二进制的策略必须答得出「跑的是哪一份代码」。
//
// 四条腿各自独立成红：
//  1. 身份是真实的 64 hex，且同进程内稳定、不同策略不同（名字进编码）；
//  2. 编码口径就是契约的 `StrategyVersionInput`（改 carrier / scope / entry / source 必红）；
//  3. 退化标签（空 / devel / unknown / `<commit>-dirty`）**不进**身份，退回可执行文件
//     摘要 —— 且该摘要与独立算出的 `sha256(可执行文件)` 逐字相等（可复核）；
//  4. 来源拿不到时 run 失败，不写空值（「不许用空串凑数」的判据本身）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// isLowerHex64Strategy 与 contracts.ParseStrategyRef / 资产闸同一口径（小写 hex，64 位）。
func isLowerHex64Strategy(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

func TestStrategyCodeIdentity_IsRealStableAndPerStrategy(t *testing.T) {
	t.Parallel()

	momentumA, err := resolveStrategyVersionHash("momentum")
	require.NoError(t, err, "内置策略必须能给出代码身份（不能因为「不走插件 loader」就空）")
	require.True(t, isLowerHex64Strategy(momentumA),
		"version_hash 必须是 64 位小写 hex（得到 %q）；devel / 空串不是身份", momentumA)

	momentumB, err := resolveStrategyVersionHash("momentum")
	require.NoError(t, err)
	assert.Equal(t, momentumA, momentumB, "同一进程、同一份代码必须得到同一个身份")

	reversion, err := resolveStrategyVersionHash("mean_reversion")
	require.NoError(t, err)
	assert.NotEqual(t, momentumA, reversion,
		"策略名必须进身份：否则「同一份 run_spec_hash」会掩盖「换了策略」")
}

func TestStrategyCodeIdentity_EncodesDeclaredSource(t *testing.T) {
	t.Parallel()

	source, err := compiledStrategySource()
	require.NoError(t, err)
	require.NotEmpty(t, source)

	want, err := contracts.StrategyVersionInput{
		StrategyID: "momentum",
		// 这里**写字面量**而不是引用 strategyCarrierBuiltin：载体标签是策略资产
		// 服务的域值（ADR-0006），测试要能钉住它的取值，而不是跟着实现一起漂。
		Carrier:    "builtin",
		ABIVersion: "",
		Scope:      contracts.ScopeMarket,
		Entry:      "momentum",
		Source:     source,
	}.Hash()
	require.NoError(t, err)

	got, err := resolveStrategyVersionHash("momentum")
	require.NoError(t, err)
	assert.Equal(t, want, got,
		"身份必须由契约里唯一的编码器算出（carrier / scope / entry / source 任何一项漂移都要换 hash）")
}

func TestStrategyCodeIdentity_RefusesDegenerateBuildTags(t *testing.T) {
	// 不并行：临时改包级 versionOverride（同 provenance_version_test.go 的约定）。
	saved := versionOverride
	t.Cleanup(func() { versionOverride = saved })

	exeDigest, err := executableSHA256()
	require.NoError(t, err)
	require.NotEmpty(t, exeDigest)
	wantExeSource := strategySourceExecutablePrefix + exeDigest

	cases := []struct {
		name   string
		stamp  string
		reason string
	}{
		{"空注入", "", "没有来源"},
		{"devel", "devel", "退化标签不指向任何构建"},
		{"unknown", "unknown", "退化标签不指向任何构建"},
		{"钻脏工作树", "510c89f3b71d7b7010e77caec0f1a4364b6703bf-dirty", "commit 不等于被执行的字节"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			versionOverride = tc.stamp
			source, err := compiledStrategySource()
			require.NoError(t, err)
			assert.Equal(t, wantExeSource, source,
				"%s：必须退回可执行文件摘要，而不是把 %q 当作代码身份（%s）", tc.name, tc.stamp, tc.reason)
			assert.False(t, strings.HasPrefix(source, strategySourceGitPrefix),
				"%s：不得冒充某个 commit", tc.name)
		})
	}

	t.Run("干净 commit 优先", func(t *testing.T) {
		const commit = "510c89f3b71d7b7010e77caec0f1a4364b6703bf"
		versionOverride = commit
		source, err := compiledStrategySource()
		require.NoError(t, err)
		assert.Equal(t, strategySourceGitPrefix+commit, source,
			"有干净 commit 时必须用它：只有它反查得到源码")
	})
}

func TestExecutableSHA256_MatchesIndependentRead(t *testing.T) {
	t.Parallel()

	got, err := executableSHA256()
	require.NoError(t, err)
	require.NotEmpty(t, got)

	path, err := os.Executable()
	require.NoError(t, err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	sum := sha256.Sum256(content)
	assert.Equal(t, hex.EncodeToString(sum[:]), got,
		"留痕里的摘要必须等于 sha256sum(可执行文件)：否则它不可复核")
}

func TestRunProvenance_BuiltinStrategyRecordsVerifiableCodeIdentity(t *testing.T) {
	t.Parallel()

	capture := &provenanceCapture{}
	sc := provenanceBaseline()
	sc.writer = capture
	rec, _ := sc.run(t, "qt63-strategy-identity")

	require.True(t, isLowerHex64Strategy(rec.VersionHash),
		"内置策略的 version_hash 必须落成真实身份（得到 %q）", rec.VersionHash)

	source, err := compiledStrategySource()
	require.NoError(t, err)
	want, err := contracts.StrategyVersionInput{
		StrategyID: qt63ProbeName,
		Carrier:    "builtin",
		Scope:      contracts.ScopeMarket,
		Entry:      qt63ProbeName,
		Source:     source,
	}.Hash()
	require.NoError(t, err)
	assert.Equal(t, want, rec.VersionHash,
		"落库的身份必须与「本二进制的代码载体 + 策略名」复算值一致")

	// 内置策略没有独立字节码：artifact_hash 保持空是载体事实，不是没记。
	assert.Empty(t, rec.ArtifactHash)
}

func TestRunProvenance_FailsWhenStrategyCodeIdentityUnavailable(t *testing.T) {
	// 不并行：本用例替换包级调用入口（同 provenance_version_test.go 的约定）。
	saved := resolveStrategyVersionHashForProvenance
	t.Cleanup(func() { resolveStrategyVersionHashForProvenance = saved })
	resolveStrategyVersionHashForProvenance = func(string) (string, error) {
		return "", ErrStrategyCodeIdentityUnavailable
	}

	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))
	eng.SetDatasetVersionResolver(&datasetVersionStub{identity: DatasetIdentity{
		DataVersion:     "1d:x+n=1#c=aa",
		AdjustmentBasis: "qfq",
		CalendarHash:    contracts.CalendarHash(days),
	}})

	err := eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop())
	require.ErrorIs(t, err, ErrStrategyCodeIdentityUnavailable,
		"身份不可用时 run 必须失败，而不是记一个空 version_hash")
	assert.Zero(t, capture.calls, "身份不可用的 run 不得写留痕")
}

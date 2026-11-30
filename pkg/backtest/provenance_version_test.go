package backtest

// P1a② 的 `engine_version` 维度：先证明「标签怎么来」，再证明「它真的进身份」。
//
// 背景（CORE-V2-P1A-REPLAY-BITWISE 施工时发现的洞）：测试二进制的
// `debug.ReadBuildInfo()` 在多数构建形态下不带 `vcs.revision`，`engineVersion()`
// 退回 "devel" —— 于是「两次 run 的 engine_version 相等」是平凡成立，那一维
// 什么也没证明。本文件做两件事：
//
//  1. `TestEngineVersion_DerivationMatchesBuildInfo`：把「标签从哪来」逐分支钉住
//     （注入值优先 / vcs.revision（含 -dirty）/ 模块版本 / "devel" / "unknown"），
//     并在退回 "devel" 时显式声明「该维度未覆盖」，不假装覆盖。
//  2. `TestEngineVersion_DrivesRunSpecHash`：证明 `engine_version` 是
//     `RunSpecInput` 的**活输入**（改它就改 `run_spec_hash`）—— 这样「重放
//     用例比较 engine_version」才有对象可比较，而不是比较一个常量。

import (
	"runtime/debug"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// buildInfoSettings 把 debug.ReadBuildInfo 的 Settings 折成 map（只读）。
func buildInfoSettings(info *debug.BuildInfo) map[string]string {
	out := make(map[string]string, len(info.Settings))
	for _, s := range info.Settings {
		out[s.Key] = s.Value
	}
	return out
}

func TestEngineVersion_DerivationMatchesBuildInfo(t *testing.T) {
	// 不并行：本用例会临时改包级 versionOverride（同包其他用例不得并发读它）。
	saved := versionOverride
	t.Cleanup(func() { versionOverride = saved })

	info, ok := debug.ReadBuildInfo()
	require.True(t, ok, "测试二进制必须能读到 BuildInfo，否则 engineVersion 只能退回 unknown")

	settings := buildInfoSettings(info)
	rev, dirty := settings["vcs.revision"], settings["vcs.modified"] == "true"

	// ① 构建期注入优先于一切（-ldflags -X）。
	versionOverride = "ldflags-injected-abc123"
	assert.Equal(t, "ldflags-injected-abc123", engineVersion(),
		"versionOverride 必须压过构建信息：这是 CI / 发行构建钉「执行核」的唯一入口")

	// ②「没有注入」的场景必须真的清空注入值，而不是恢复成进程启动时的值：
	// CI / make test 会带着 -X 注入运行本用例，恢复成 saved 会让下面的
	// 「退回构建信息」分支永不执行（曾经因此在这里红过一次）。
	versionOverride = ""

	// ② 没有注入时，标签必须与构建信息**逐字段对应**，而不是随便一个常量。
	switch {
	case rev != "" && dirty:
		assert.Equal(t, rev+"-dirty", engineVersion(),
			"有 vcs.revision 且工作树脏 ⇒ 必须带 -dirty 后缀（否则脏构建与干净构建同标签）")
	case rev != "":
		assert.Equal(t, rev, engineVersion(), "有 vcs.revision ⇒ 标签就是该 revision")
	case info.Main.Version != "" && info.Main.Version != "(devel)":
		assert.Equal(t, info.Main.Version, engineVersion(),
			"没有 VCS 信息但有模块版本 ⇒ 退回模块版本")
	default:
		// 这就是今天测试二进制的处境：如实登记「未覆盖」，并在重放用例里
		// 同步打印同一结论（不做「相等 ⇒ 已证明」的假绿）。
		assert.Equal(t, "devel", engineVersion(),
			"没有任何版本来源时只能是 devel；此时 engine_version 维度未覆盖")
		t.Logf("engine_version 维度未覆盖：测试二进制无 vcs.revision 且无模块版本，"+
			"engineVersion()=%q。CI 用 -ldflags \"-X tellurion/pkg/backtest.versionOverride=$(git rev-parse HEAD)\" 注入真值。",
			engineVersion())
	}
}

// runSpecWithEngineVersion 用给定标签构造一次身份的输入（其余字段固定）。
func runSpecWithEngineVersion(t *testing.T, version string) string {
	t.Helper()
	spec := contracts.RunSpecInput{
		Start:          time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC),
		End:            time.Date(2024, 3, 29, 0, 0, 0, 0, time.UTC),
		InitialCapital: 1_000_000,
		RiskFreeRate:   0.03,
		StockPool:      []string{"600000.SH"},
		Frequency:      "1d",
		FillTiming:     contracts.FillTimingNextOpen,
		Kernel:         "go",
		EngineVersion:  version,
	}
	hash, err := spec.Hash()
	require.NoError(t, err)
	require.NotEmpty(t, hash)
	return hash
}

// TestEngineVersion_RejectsDegenerateInGate：门禁判据「标签非退化」。
//
// CORE-V2-P1A-ENGINE-VERSION-STAMP 的核心缺口：CI 里两个 run 的
// engine_version 相等曾经是平凡成立（都是 "devel"）。这里把「什么算退化」
// 定成可机械调用的判据，供 CI 探针（tools/ci/versionstamp）与启动日志共用。
// 注意：`-dirty` 不在退化集合里 —— 它指向一个真实 commit，只是工作树不干净；
// 「标签等于实际 commit」由门禁的等值断言负责，两者不重复判。
func TestEngineVersion_RejectsDegenerateInGate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		version string
		wantErr bool
	}{
		{"空串", "", true},
		{"devel", "devel", true},
		{"unknown", "unknown", true},
		{"完整 commit", "510c89f3b71d7b7010e77caec0f1a4364b6703bf", false},
		{"脏工作树标签", "510c89f-dirty", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEngineVersionStamp(tc.version)
			if tc.wantErr {
				require.Error(t, err, "%q 是退化标签，门禁必须判红", tc.version)
				return
			}
			require.NoError(t, err, "%q 可反查到构建，门禁不应误杀", tc.version)
		})
	}
}

// TestEngineVersionStamp_ReportsSource：标签必须能说出「从哪来」。
//
// 缺注入时启动日志要能点名缺的是哪个来源（versionOverride / vcs.revision /
// 模块版本），否则「标签是 devel」这件事只能靠猜。
func TestEngineVersionStamp_ReportsSource(t *testing.T) {
	// 不并行：临时改包级 versionOverride（同 TestEngineVersion_DerivationMatchesBuildInfo）。
	saved := versionOverride
	t.Cleanup(func() { versionOverride = saved })

	versionOverride = "injected-abc123"
	v, src := EngineVersionStamp()
	assert.Equal(t, "injected-abc123", v)
	assert.Equal(t, EngineVersionSourceInjected, src, "注入优先时来源必须点名 versionOverride")

	versionOverride = ""
	v, src = EngineVersionStamp()
	assert.Equal(t, engineVersion(), v, "来源探针与 engineVersion 必须是同一次派生，不许两套口径")
	switch src {
	case EngineVersionSourceVCS, EngineVersionSourceModule, EngineVersionSourceNone:
	default:
		t.Fatalf("来源 %q 不在已知集合里（vcs.revision / module / none）", src)
	}
}

// 这条是「重放用例比较 engine_version」之所以有意义的前提：如果它不是身份的
// 活输入，那么两次 run 的 engine_version 相等只是在比一个没人用的装饰字段。
func TestEngineVersion_DrivesRunSpecHash(t *testing.T) {
	t.Parallel()

	base := runSpecWithEngineVersion(t, "devel")
	pinned := runSpecWithEngineVersion(t, "commit-abc123")
	assert.NotEqual(t, base, pinned,
		"engine_version 必须参与 run_spec_hash，否则按版本钉「执行核」无从做起")

	// 同一标签两次构造必须同值（身份先进性的另一半）。
	assert.Equal(t, pinned, runSpecWithEngineVersion(t, "commit-abc123"))
}

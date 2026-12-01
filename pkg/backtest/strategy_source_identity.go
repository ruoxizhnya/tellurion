package backtest

// 编译进二进制的策略：代码身份从哪来（E-V44-3 的根因修复）。
//
// 背景（2026-12-01 实测，非推断）：`quant.run_provenance.version_hash` 此前
// 只由 `lookupStrategyGitHash` 从插件 loader 取；14 个内置策略编译进本二进制、
// 从不经过 loader，于是该列**全库恒空**（真栈 `count(nullif(version_hash,''))`
// = 0 / 749）。champion 身份七项里的 `version_hash` 因此无法冻结 —— 换任何票池、
// 任何折数都填不上，因为缺的不是运行产物，是身份来源。
//
// 口径：**编译进二进制的策略，承载它的可执行文件就是它的代码载体。** 身份按
// 可核强度取第一个可用来源：
//
//  1. `git:<commit>` —— 干净构建的 commit（构建期
//     `-X tellurion/pkg/backtest.versionOverride=<sha>` 注入，或 Go 构建信息的
//     `vcs.revision`）。它反查得到源码：
//     `git show <commit>:pkg/strategy/plugins/momentum.go`。
//  2. `exe-sha256:<sha256>` —— 构建信息缺失（`go test`、未注入的本地构建）或
//     工作树脏（`<commit>-dirty`）时使用。它精确到字节，可 `sha256sum <二进制>`
//     复核；反查不到源码，但**不冒充**某个 commit（脏树上的代码可能已经不是
//     那个 commit 的内容）。
//
// 两种来源都不接受 devel / unknown / 空串：退化标签在这里被跳过，不是写进
// 留痕（`ValidateEngineVersionStamp` 是唯一判据）。两者都拿不到才报错 ——
// run 失败，而不是安静地记一个查不到代码的空值。
//
// 插件（.so）策略不在本文件范围：它的代码不在本二进制里，继续用插件 loader
// 的 git 指纹（`lookupStrategyGitHash`，既有口径）。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

const (
	// strategyCarrierBuiltin 是「实现编译在本二进制内」的载体标记，与策略资产
	// 服务的 `carrier=builtin` 同值（ADR-0006：可执行体在二进制里，entry 是它的地址）。
	strategyCarrierBuiltin = "builtin"

	// strategySourceGitPrefix / strategySourceExecutablePrefix 是来源标签前缀。
	// 它进 `StrategyVersionInput.Source`，因此**换了来源就换 version_hash** ——
	// 一个 commit 身份与一个字节码身份即使指向同一次构建，也不该被读成同一个值。
	strategySourceGitPrefix        = "git:"
	strategySourceExecutablePrefix = "exe-sha256:"
)

// ErrStrategyCodeIdentityUnavailable 表示「跑的是哪一份策略代码」答不出来。
//
// 调用方（`buildRunProvenance`）把它当 run 失败处理：一份没有代码身份的
// 留痕，在复现与晋级判定上都不能用，写下来只会让人以为它有。
var ErrStrategyCodeIdentityUnavailable = errors.New("strategy code identity unavailable")

// resolveStrategyVersionHashForProvenance 是 provenance 的调用入口。
//
// 单独成变量只为让「身份不可用 ⇒ run 失败」这条路径可被测试注入：真实环境里
// 要制造「既没有干净 commit、又读不到可执行文件」并不稳定，而这条路径恰恰是
// 「不许用空串凑数」的判据本身。
var resolveStrategyVersionHashForProvenance = resolveStrategyVersionHash

// resolveStrategyVersionHash 返回一个策略的代码身份，供 `version_hash` 落库。
//
// 插件策略沿用既有口径（插件文件自身的 git 指纹）；其余策略视为编译进本
// 二进制，按 `compiledStrategySource` 取来源。身份由契约里唯一的编码器
// （`contracts.StrategyVersionInput`，与策略资产服务同一域标签）算出，不另造
// 一套哈希口径。
func resolveStrategyVersionHash(strategyName string) (string, error) {
	name := strings.TrimSpace(strategyName)
	if name == "" {
		return "", fmt.Errorf("%w: 策略名为空，无法回答「跑的是哪一份策略代码」", ErrStrategyCodeIdentityUnavailable)
	}
	if gitHash := lookupStrategyGitHash(name); gitHash != "" {
		return gitHash, nil
	}

	source, err := compiledStrategySource()
	if err != nil {
		return "", fmt.Errorf("strategy %s: %w", name, err)
	}
	identity, err := contracts.StrategyVersionInput{
		StrategyID: name,
		Carrier:    strategyCarrierBuiltin,
		// 内置策略没有 wasm / so 的 ABI 声明 —— 留空就是「无 ABI 声明」，不是漏填。
		ABIVersion: "",
		// 内置策略一次拿整张 bars + portfolio（strategy.SignalGenerator），是 market scope。
		Scope:  contracts.ScopeMarket,
		Entry:  name,
		Source: source,
	}.Hash()
	if err != nil {
		return "", fmt.Errorf("strategy %s: 代码身份编码失败: %w", name, err)
	}
	return identity, nil
}

// compiledStrategySource 取「本二进制里的策略代码」的来源标签。
//
// 优先干净 commit（可反查源码）；没有就退回可执行文件摘要（精确到字节）。
// 两者都没有 ⇒ 报错，绝不返回空串：空来源会让身份看起来「算出来了」。
func compiledStrategySource() (string, error) {
	if commit, ok := cleanBuildCommit(); ok {
		return strategySourceGitPrefix + commit, nil
	}
	digest, err := executableSHA256()
	if err != nil {
		return "", fmt.Errorf("%w: 构建信息里没有干净的 commit，且可执行文件摘要读取失败: %v",
			ErrStrategyCodeIdentityUnavailable, err)
	}
	if digest == "" {
		return "", fmt.Errorf("%w: 可执行文件摘要为空", ErrStrategyCodeIdentityUnavailable)
	}
	return strategySourceExecutablePrefix + digest, nil
}

// cleanBuildCommit 从执行核版本标签里取「可反查源码」的 commit。
//
// 三处拒绝（都会退回可执行文件摘要，而不是硬用这个标签）：
//   - 退化标签（空 / devel / unknown）：不指向任何构建；
//   - `<commit>-dirty`：commit 指向的源码不等于被执行的字节；
//   - 模块版本（如 `v0.16.0`）：指向一个发行版，不是一份可 show 的源码树。
//
// 判据复用 `ValidateEngineVersionStamp` —— 与 CI 探针（tools/ci/versionstamp）
// 和启动日志同一份，不另写一套。
func cleanBuildCommit() (string, bool) {
	version, source := EngineVersionStamp()
	if source == EngineVersionSourceModule {
		return "", false
	}
	if err := ValidateEngineVersionStamp(version); err != nil {
		return "", false
	}
	if strings.HasSuffix(version, engineVersionDirtySuffix) {
		return "", false
	}
	return version, true
}

var (
	executableDigestOnce sync.Once
	executableDigest     string
	executableDigestErr  error
)

// executableSHA256 返回当前进程可执行文件的 sha256（hex），首次调用算一次后缓存。
//
// 为什么这是可核来源：`sha256sum $(which analysis-service)` 与留痕逐字相同；
// 同一个二进制上的两次 run 因此必然同身份。为什么不是首选：它反查不到源码，
// 所以有干净 commit 时优先用 commit。
func executableSHA256() (string, error) {
	executableDigestOnce.Do(func() {
		path, err := os.Executable()
		if err != nil {
			executableDigestErr = fmt.Errorf("定位可执行文件: %w", err)
			return
		}
		file, err := os.Open(path)
		if err != nil {
			executableDigestErr = fmt.Errorf("打开可执行文件 %s: %w", path, err)
			return
		}
		defer func() { _ = file.Close() }()

		hasher := sha256.New()
		if _, err := io.Copy(hasher, file); err != nil {
			executableDigestErr = fmt.Errorf("读取可执行文件 %s: %w", path, err)
			return
		}
		executableDigest = hex.EncodeToString(hasher.Sum(nil))
	})
	return executableDigest, executableDigestErr
}

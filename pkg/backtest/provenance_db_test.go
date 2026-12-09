package backtest

// V-35.P6 的**真库腿**：判据身份不只是「在内存里算对了」，还要「落进
// `quant.run_provenance` 之后按 run_id 读回来，仍是同一份身份」。
//
// 为什么要单独一条：`verifyCooldownIdentity` 与 `buildRunProvenance` 的用例证明的是
// 「执行前算出的 hash 包含判据帧」；它们一个字都没有经过 PG。而 `run_spec_hash`
// 的用途是「事后按 hash 查同一份输入」——写不进去、或读回来对不上，前者白算。
//
// 口径（与 `pkg/storage/cooldown_test.go` 同一条纪律）：
//   - 缺 `TEST_DATABASE_DSN` **默认红**：这条用例问的是库层往返，跳过等于没验；
//   - 只有显式 `SKIP_DB_TESTS=1` 才跳过，且跳之前打印「未验证」横幅 ——
//     `ok tellurion/pkg/backtest` 不许单独冒充「库层往返验过了」。
//
// 连接预算：与 `pkg/storage` 的测试池同源（`storage.NewPostgresStore` 走生产默认
// MinConns，本文件只用两个池，远低于宿主的 max_connections）。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
)

func newProvenanceDBStore(t *testing.T) *storage.PostgresStore {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		if os.Getenv("SKIP_DB_TESTS") == "1" {
			fmt.Fprintln(os.Stderr, "[testdb] 本套件未验证任何数据库语义：TestRunProvenance_CooldownIdentityRoundTrip 因 SKIP_DB_TESTS=1 被跳过（TEST_DATABASE_DSN 未设置）—— 这是「没跑」，不是「通过」。")
			t.Skip("SKIP_DB_TESTS=1：显式放行；本套件未验证任何数据库语义")
		}
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。" +
			"这条用例钉的是「判据身份落进 quant.run_provenance 后读回来仍是同一份」，跳过等于没验。" +
			"无库环境请显式设 SKIP_DB_TESTS=1（会打印「未验证」横幅）。")
	}

	// 用**不跑迁移**的构造器：默认构建的测试调会执行 migrate() 的那个入口，
	// 一次 `go test` 就会真的改共享开发库（DATA-09，由 repoguard 的
	// TestMigratingStoreConstructorHasNoDefaultBuildTestCallers 钉住）。
	// 迁移由启动路径 / deploy 负责，这条腿只验「写进去、读回来」。
	store, err := storage.NewPostgresStoreConnected(ctx, dsn)
	require.NoError(t, err, "[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud：显式配置的 DSN 不通 = 环境坏）")
	t.Cleanup(store.Close)

	// 表不存在就明说「这条腿没验」—— 不把「schema 没迁移」混成「逻辑不对」。
	if _, err := store.DB().Exec(ctx, `SELECT 1 FROM quant.run_provenance LIMIT 1`); err != nil {
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：quant.run_provenance 不可用（这个库还没迁移到含该表）: %v", err)
	}
	return store
}

// TestRunProvenance_CooldownIdentityRoundTrip 是「落库后读回来一致」。
func TestRunProvenance_CooldownIdentityRoundTrip(t *testing.T) {
	store := newProvenanceDBStore(t)
	ctx := context.Background()

	policy := cooldownPolicyFixture(3, 3, 300)
	eng, state, days, pool := datasetIdentityFixture(t, WithStore(store))
	require.NoError(t, eng.SetCooldownConfig(risk.CooldownConfig{
		Scope:  risk.CooldownScopeSymbol,
		Window: 3,
	}))
	require.NoError(t, eng.SetCooldownTriggerPolicy(policy))

	rc := newRunContext(context.Background(), eng, state.Params)
	require.NotNil(t, rc.cooldownCtl, "夹具必须真的接上判据控制器，否则这条腿验的是「没判据」那条路")

	// 唯一 run_id：真库里同一 id 是主键，跨次运行不能互相踩。
	runID := fmt.Sprintf("v35p6-cooldown-%d", time.Now().UnixNano())
	state.ID = runID
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.DB().Exec(cleanupCtx, `DELETE FROM quant.run_provenance WHERE run_id = $1`, runID)
	})

	require.NoError(t, eng.recordRunProvenance(ctx, state, days, pool, nil, rc, zerolog.Nop()),
		"接上判据的 run 必须能落一行 provenance")

	// 换一个**独立的池**读回：证明这是库上的行，不是本进程里谁缓存着的那份。
	// 同样走「不跑迁移」的入口（见 newProvenanceDBStore 的说明）。
	reader, err := storage.NewPostgresStoreConnected(ctx, testenv.DatabaseDSN())
	require.NoError(t, err)
	t.Cleanup(reader.Close)

	got, err := reader.GetRunProvenance(ctx, runID)
	require.NoError(t, err)
	require.NotNil(t, got, "落库后必须能按 run_id 读回 —— 读不回来说明这一行等于只写在日志里")

	identity, err := rc.cooldownCtl.Policy().Identity()
	require.NoError(t, err)
	require.NotEmpty(t, identity)

	// ① 读回的 hash == 「带判据帧」的复算值。复算用的是同一条 builder，
	//    唯一差别就是 identity 这一项 —— 所以它对不上只可能是「库里那一行
	//    记的不是这份身份」。
	withIdentity, _, err := eng.buildRunProvenance(state, days, pool, nil,
		got.RiskRulesHash, "", adjustmentBasisUnpinned, identity, nil)
	require.NoError(t, err)
	assert.Equal(t, withIdentity.RunSpecHash, got.RunSpecHash,
		"读回的 run_spec_hash 必须等于「带判据帧」的复算值（落库无损）")

	// ② 同一份输入、不带判据帧 ⇒ 另一个 hash：证明库里的这一行确实把参数算进了身份，
	//    而不是「有没有判据都撞成同一个 hash」。
	withoutIdentity, _, err := eng.buildRunProvenance(state, days, pool, nil,
		got.RiskRulesHash, "", adjustmentBasisUnpinned, "", nil)
	require.NoError(t, err)
	assert.NotEqual(t, withoutIdentity.RunSpecHash, got.RunSpecHash,
		"库里的这一行必须带判据帧 —— 否则判据参数没有进身份")

	// ③ 其它列的无损往返（身份是一份记录，不是只有一个 hash）。
	assert.Equal(t, withIdentity.ParamsHash, got.ParamsHash)
	assert.Equal(t, withIdentity.Kernel, got.Kernel)
	assert.Equal(t, withIdentity.EngineVersion, got.EngineVersion)
	assert.Equal(t, withIdentity.FillTiming, got.FillTiming)
	assert.Equal(t, withIdentity.DatasetSnapshotHash, got.DatasetSnapshotHash)
	assert.Equal(t, withIdentity.Seed, got.Seed)

	// ④ 身份在库层是**绑定**的：同一个 run_id 换一份判据（阈值 300 → 400bps），
	//    写入必须冲突，而不是静默改账。
	otherPolicy := cooldownPolicyFixture(3, 3, 400)
	otherIdentity, err := otherPolicy.Identity()
	require.NoError(t, err)
	withOther, _, err := eng.buildRunProvenance(state, days, pool, nil,
		"", "", adjustmentBasisUnpinned, otherIdentity, nil)
	require.NoError(t, err)
	require.NotEqual(t, withIdentity.RunSpecHash, withOther.RunSpecHash)

	err = store.SaveRunProvenance(ctx, withOther)
	require.ErrorIs(t, err, storage.ErrRunProvenanceConflict,
		"同一 run_id 换判据必须报身份冲突 —— 静默覆盖会让结果指向另一份输入")

	// 冲突写失败之后，原来的行必须还在且未被改写。
	afterConflict, err := reader.GetRunProvenance(ctx, runID)
	require.NoError(t, err)
	require.NotNil(t, afterConflict)
	assert.Equal(t, withIdentity.RunSpecHash, afterConflict.RunSpecHash,
		"冲突写不得改动已存在的身份")
}

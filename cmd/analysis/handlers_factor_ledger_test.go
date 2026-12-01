package main

// handlers_factor_ledger_test.go —— I-V13.P3 读入口的判据：
//   1. 未登记不可发现（账本里没有的名字不出现）；
//   2. 未批准不对外（draft/screened/validated 不进发现列表）；
//   3. 签核后无需重启即可见（每次请求从库重建，E-V13-2）；
//   4. 账本不可用 fail-closed（503，不拿空列表冒充「一个都没有」）。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// fakeFactorRegistrationLoader 是账本持久化读能力的替身：regs 可随时改，
// 用来证明读入口没有启动快照（每次请求都回读）。
type fakeFactorRegistrationLoader struct {
	regs []domain.FactorRegistration
	err  error
}

func (f *fakeFactorRegistrationLoader) LoadFactorRegistrations(context.Context) ([]domain.FactorRegistration, error) {
	return f.regs, f.err
}

// testFactorDefinition 造一条结构自洽的定义（公式/输入字段/生效日/前视声明）。
// 只过 domain 结构校验；表达式闸门在登记写入口，读路径不重跑。
func testFactorDefinition(name cdom.FactorType) domain.FactorDefinition {
	formula, fields := "close", []string{"close"}
	switch name {
	case cdom.FactorMomentum:
		formula = "close / ts_delay(close, 20) - 1"
	case cdom.FactorValue:
		formula, fields = "1 / pe", []string{"pe"}
	case cdom.FactorQuality:
		formula, fields = "roe", []string{"roe"}
	}
	return domain.FactorDefinition{
		Name:          name,
		Kernel:        domain.KernelFormula,
		Formula:       formula,
		Caliber:       domain.CaliberZScore,
		InputFields:   fields,
		EffectiveFrom: "2026-01-01",
		Lookahead:     "trade_date",
	}
}

// testFactorRegistration 造一条可被 NewRegistrationBookFrom 加载的登记。
// approved 必须带证据包（definition_hash = 本版哈希），三角色由三人分任。
func testFactorRegistration(name cdom.FactorType, status domain.RegistrationStatus) domain.FactorRegistration {
	def := testFactorDefinition(name)
	hash := def.VersionHash()
	reg := domain.FactorRegistration{
		Definition:   def,
		VersionHash:  hash,
		Registrar:    "alice",
		ProposedBy:   "alice",
		Status:       status,
		RegisteredAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC),
	}
	if status == domain.RegistrationApproved || status == domain.RegistrationProduction {
		reg.ValidatedBy = "bob"
		reg.ApprovedBy = "carol"
		reg.Evidence = &domain.FactorPromotionEvidence{
			RefinementReportRef: "orch://evidence/refinement/" + string(name),
			FivePlusOneRef:      "orch://evidence/five-plus-one/" + string(name),
			OOSReportRef:        "orch://evidence/oos/" + string(name),
			SnapshotHash:        "snapshot-" + string(name),
			DefinitionHash:      hash,
		}
	}
	return reg
}

func newFactorLedgerRouter(ledger *factorLedger) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewFactorLedgerHandler(ledger, zerolog.Nop()).RegisterRoutes(r)
	return r
}

func getFactorLedger(t *testing.T, r *gin.Engine) (int, factorLedgerResponse) {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/factor/registrations", nil))
	var body factorLedgerResponse
	if w.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	}
	return w.Code, body
}

func TestFactorLedgerReadEntryHidesUnapprovedAndUnregistered(t *testing.T) {
	loader := &fakeFactorRegistrationLoader{regs: []domain.FactorRegistration{
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		testFactorRegistration(cdom.FactorValue, domain.RegistrationDraft),
	}}
	r := newFactorLedgerRouter(newFactorLedger(loader))

	code, body := getFactorLedger(t, r)
	require.Equal(t, http.StatusOK, code)

	// 未批准不对外：draft 的 value 不在发现列表里。
	// 未登记不可发现：quality 从未登记，也不在。
	names := make(map[cdom.FactorType]bool, len(body.Factors))
	for _, e := range body.Factors {
		names[e.Name] = true
		assert.True(t, e.Discoverable, "%s 出现在发现列表里就必须标 discoverable", e.Name)
		assert.Equal(t, domain.RegistrationApproved, e.Status)
	}
	require.Equal(t, 1, body.Count)
	assert.True(t, names[cdom.FactorMomentum], "approved 的 momentum 必须可发现")
	assert.False(t, names[cdom.FactorValue], "draft 的 value 不得对外")
	assert.False(t, names[cdom.FactorQuality], "未登记的 quality 不得出现")
}

func TestFactorLedgerReadEntryReflectsSignOffWithoutRestart(t *testing.T) {
	loader := &fakeFactorRegistrationLoader{regs: []domain.FactorRegistration{
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
	}}
	r := newFactorLedgerRouter(newFactorLedger(loader))

	code, body := getFactorLedger(t, r)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, 1, body.Count)

	// 模拟「库里刚签核通过一版」：读入口必须立刻看见，不依赖重启/发版
	// （ADR-045 D3；E-V13-2「无发版生效」）。
	loader.regs = append(loader.regs, testFactorRegistration(cdom.FactorValue, domain.RegistrationApproved))

	code, body = getFactorLedger(t, r)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, 2, body.Count, "签核后必须无需重启即可被读入口发现")
}

func TestFactorLedgerReadEntryFailsClosed(t *testing.T) {
	t.Run("账本未接线", func(t *testing.T) {
		code, _ := getFactorLedger(t, newFactorLedgerRouter(nil))
		assert.Equal(t, http.StatusServiceUnavailable, code)
	})

	t.Run("库不可读", func(t *testing.T) {
		loader := &fakeFactorRegistrationLoader{err: errors.New("db down")}
		code, _ := getFactorLedger(t, newFactorLedgerRouter(newFactorLedger(loader)))
		assert.Equal(t, http.StatusServiceUnavailable, code,
			"读库失败不得折成空列表（那是拿假阴性冒充治理结论）")
	})

	t.Run("库里有不合规登记", func(t *testing.T) {
		dup := testFactorRegistration(cdom.FactorMomentum, domain.RegistrationDraft)
		loader := &fakeFactorRegistrationLoader{regs: []domain.FactorRegistration{dup, dup}}
		code, _ := getFactorLedger(t, newFactorLedgerRouter(newFactorLedger(loader)))
		assert.Equal(t, http.StatusServiceUnavailable, code,
			"账本重建失败（重复登记）必须 fail-closed，不是跳过坏行继续")
	})
}

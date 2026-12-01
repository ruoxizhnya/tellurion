package job

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/persistence"
)

// JobService 是 core 侧作业的**只读面 + 同步结果写面**。
//
// SVC-ORCH-G3 收尾腿（2026-11-09）：本地异步队列（CreateJob / StartJob /
// CancelJob / Shutdown / CleanupStaleRunning）整条退役——异步任务的生命周期
// 归编排服务的 run.backtest_jobs 所有，core 不再持有第二条任务真相。本类型
// 只剩两件事：
//   - 读：GET /api/backtest/{id} 与作业列表（数据源由装配方的 JobStore 决定：
//     结果面 + 任务面，不再有本地队列表）；
//   - 写：同步回测的结论写 core 结果面 run.backtest_results（SaveSyncResult）。
type JobService struct {
	store JobStore
	// resultFace 是 core 结果面 run.backtest_results 的最小写口。必需依赖：
	// 为空时 SaveSyncResult fail-closed（不再回退到已退役的 backtest_jobs）。
	resultFace ResultFaceWriter
	logger     zerolog.Logger
}

// JobStore 是读面需要的最小存储子集（SVC-ORCH-G3 收尾腿后只剩读）。
// Uses plain types to avoid import cycles with pkg/storage.
type JobStore interface {
	GetBacktestJob(ctx context.Context, jobID string) (map[string]any, error)
	ListBacktestJobs(ctx context.Context, limit int) ([]map[string]any, error)
}

// JobRecord holds the raw fields of a backtest job as stored in the DB.
// The Params and Result fields are stored as JSON bytes.
type JobRecord struct {
	ID           string
	StrategyID   string
	Params       []byte // JSONB
	Universe     string
	StartDate    string
	EndDate      string
	Status       string
	ResultStatus string // K9 三值：completed / invalid / failed；pending/running 为空
	Result       []byte // JSONB
	ErrorMsg     string
	CreatedAt    time.Time
	StartedAt    *time.Time
	CompletedAt  *time.Time
	// DetailPurgedAt 非空表示明细已按保留期策略清理（CORE-RESULT-RETENTION）。
	DetailPurgedAt *time.Time
	// LockedParamsVerification 见 Job 的同名字段（空 = 结果面还没这一列，
	// 由读面回落成 unrecorded）。
	LockedParamsVerification string
	// GateOrderVersion / GateOrderHash / GateOrderStatus 见 Job 的同名字段。
	// 缺键（存量读面）一律回落 unrecorded，不回落成当前版本。
	GateOrderVersion string
	GateOrderHash    string
	GateOrderStatus  string
}

// mapToJobRecord converts a map back to JobRecord.
func mapToJobRecord(m map[string]any) *JobRecord {
	j := &JobRecord{
		ID:         m["id"].(string),
		StrategyID: m["strategy_id"].(string),
		Universe:   m["universe"].(string),
		StartDate:  m["start_date"].(string),
		EndDate:    m["end_date"].(string),
		Status:     m["status"].(string),
	}
	if v, ok := m["params"].([]byte); ok {
		j.Params = v
	}
	if v, ok := m["result"].([]byte); ok {
		j.Result = v
	}
	if v, ok := m["result_status"].(string); ok {
		j.ResultStatus = v
	}
	if v, ok := m["error_msg"].(string); ok {
		j.ErrorMsg = v
	}
	if v, ok := m["created_at"].(time.Time); ok {
		j.CreatedAt = v
	}
	if v, ok := m["started_at"].(time.Time); ok {
		j.StartedAt = &v
	}
	if v, ok := m["completed_at"].(time.Time); ok {
		j.CompletedAt = &v
	}
	if v, ok := m["detail_purged_at"].(time.Time); ok {
		j.DetailPurgedAt = &v
	}
	// 存量行 / 老读面没有这个键：回落成 unrecorded（「没记」），绝不回落成
	// verified —— 那会给一条从没被标注过的 run 编造结论。
	if v, ok := m["locked_params_verification"].(string); ok && v != "" {
		j.LockedParamsVerification = v
	} else {
		j.LockedParamsVerification = persistence.LockedParamsUnrecorded
	}
	// 门序身份同理：缺键 = 本列引入前的读面，只能读成「未登记」。回落成当前
	// 版本（risk.GateOrderVersion）等于给一条从没记过顺序的 run 编造身份。
	for key, dst := range map[string]*string{
		"gate_order_version": &j.GateOrderVersion,
		"gate_order_hash":    &j.GateOrderHash,
	} {
		if v, ok := m[key].(string); ok {
			*dst = v
		}
	}
	j.GateOrderStatus = persistence.GateOrderStatusOf(j.GateOrderVersion, j.GateOrderHash)
	return j
}

// NewJobService creates a new JobService.
//
// 读面 store 必需；结果面经 WithResultFace 注入（装配方必须注入，否则
// SaveSyncResult 拒绝写入）。
func NewJobService(store JobStore, logger zerolog.Logger, opts ...JobServiceOption) *JobService {
	if store == nil {
		panic("job: NewJobService requires a non-nil JobStore")
	}
	s := &JobService{
		store:  store,
		logger: logger.With().Str("component", "job_service").Logger(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// JobServiceOption 配置 JobService 的可选依赖。
type JobServiceOption func(*JobService)

// ResultFaceWriter 是 core 结果面（run.backtest_results）的最小写口
// （SVC-ORCH-G3）。接口用原始类型表达，job 包不依赖 storage 的数据结构。
type ResultFaceWriter interface {
	// SaveBacktestResult 写一条结果行。
	//
	// lockedParamsVerification 是**必填表态**（V-40 · LOCKED-PARAMS-RECORD）：
	// 同步回测传 persistence.LockedParamsVerified —— 因为入口闸门与执行在同一个
	// 请求里，锁定值比的就是马上要跑的口径。异步车道的写入在 worker 侧，那条
	// 路径传 persistence.LockedParamsUnverifiable。签名里带这个参数，是为了让
	// 「哪条车道写进来」在编译期就必须被想一次。
	//
	// gateOrder 同理（V-42.P4）：这条结论是哪一版闸门顺序算出来的。签名强制
	// 每条写入路径表态 —— 漏掉即编译不过，而不是留空由默认值兜底。结果面在
	// 覆盖写（重算）时用它判定旧结论是否可比。
	SaveBacktestResult(ctx context.Context, runID, resultStatus string, result []byte, lockedParamsVerification string, gateOrder persistence.GateOrderIdentity) error
}

// WithResultFace 注入 core 结果面写口（同步回测结论的唯一归属）。
func WithResultFace(w ResultFaceWriter) JobServiceOption {
	return func(s *JobService) {
		s.resultFace = w
	}
}

// Job is the public API response for a job.
type Job struct {
	ID           string          `json:"id"`
	StrategyID   string          `json:"strategy_id"`
	Params       json.RawMessage `json:"params"`
	Universe     string          `json:"universe"`
	StartDate    string          `json:"start_date"`
	EndDate      string          `json:"end_date"`
	Status       string          `json:"status"`
	ResultStatus string          `json:"result_status,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Error        string          `json:"error,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	CompletedAt  *time.Time      `json:"completed_at,omitempty"`
	// DetailPurgedAt 只在明细被保留期清理后出现；从未有过明细的 run 无此字段。
	DetailPurgedAt *time.Time `json:"detail_purged_at,omitempty"`
	// LockedParamsVerification 是这条 run 的锁定参数校验结论（V-40）。
	//
	// 永远出现（含存量行）：verified / unverifiable / unrecorded。刻意不加
	// omitempty —— 「没这个键」与「不可验证」在消费侧会被读成同一件事。
	LockedParamsVerification string `json:"locked_params_verification"`
	// GateOrderVersion / GateOrderHash 是这条 run 所用闸门顺序的身份（V-42.P4）；
	// 存量行两列为空，GateOrderStatus 显式给 unrecorded。
	GateOrderVersion string `json:"gate_order_version"`
	GateOrderHash    string `json:"gate_order_hash"`
	// GateOrderStatus 永远出现：registered / unrecorded。不加 omitempty，
	// 理由同 LockedParamsVerification。
	GateOrderStatus string `json:"gate_order_status"`
}

// GetJob retrieves the current state of a job.
func (s *JobService) GetJob(ctx context.Context, jobID string) (*Job, error) {
	recordMap, err := s.store.GetBacktestJob(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("failed to get job: %w", err)
	}
	if recordMap == nil {
		return nil, nil
	}
	return recordToJob(mapToJobRecord(recordMap)), nil
}

// ListJobs returns the most recent jobs.
func (s *JobService) ListJobs(ctx context.Context, limit int) ([]*Job, error) {
	if limit <= 0 {
		limit = 20
	}
	records, err := s.store.ListBacktestJobs(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list jobs: %w", err)
	}
	jobs := make([]*Job, len(records))
	for i, r := range records {
		jobs[i] = recordToJob(mapToJobRecord(r))
	}
	return jobs, nil
}

// SaveSyncResult persists a completed synchronous backtest result.
//
// 同步回测没有任务生命周期，只有结论：写 core 结果面 run.backtest_results
// （SVC-ORCH-G3）。结果面未装配 ⇒ fail-closed 报错，**不**回退到已退役的
// 本地队列表——静默回退会让「结果写到了哪里」变成部署偶然。
func (s *JobService) SaveSyncResult(ctx context.Context, resp *contracts.BacktestResponse) error {
	if resp == nil {
		return fmt.Errorf("nil backtest result")
	}
	if s.resultFace == nil {
		return fmt.Errorf("job: result face not configured (WithResultFace); refusing to persist a sync result")
	}
	if resp.ID == "" {
		return fmt.Errorf("backtest result has an empty id")
	}
	resultJSON, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("failed to marshal result: %w", err)
	}
	if err := s.resultFace.SaveBacktestResult(ctx, resp.ID, resultStatusOf(resp.Status), resultJSON,
		persistence.LockedParamsVerified, persistence.CurrentGateOrderIdentity()); err != nil {
		return fmt.Errorf("failed to persist result face: %w", err)
	}
	return nil
}

// recordToJob converts an internal JobRecord to a public Job.
func recordToJob(r *JobRecord) *Job {
	return &Job{
		ID:             r.ID,
		StrategyID:     r.StrategyID,
		Params:         r.Params,
		Universe:       r.Universe,
		StartDate:      r.StartDate,
		EndDate:        r.EndDate,
		Status:         r.Status,
		ResultStatus:   r.ResultStatus,
		Result:         r.Result,
		Error:          r.ErrorMsg,
		CreatedAt:      r.CreatedAt,
		StartedAt:      r.StartedAt,
		CompletedAt:    r.CompletedAt,
		DetailPurgedAt: r.DetailPurgedAt,

		LockedParamsVerification: r.LockedParamsVerification,

		GateOrderVersion: r.GateOrderVersion,
		GateOrderHash:    r.GateOrderHash,
		GateOrderStatus:  r.GateOrderStatus,
	}
}

// resultStatusOf 把 ResultSpec.Status 映射成结果行上的 K9 result_status。
// 只有 completed / invalid 会走到这里（失败行由调用方以 failed 直接写）。
// 未知/空值按 completed 处理：它们是「跑完且有结果体」的调用方契约，不能因为
// 内核少填一个字段就把有效结果读成失败。
func resultStatusOf(respStatus string) string {
	if respStatus == contracts.StatusInvalid {
		return contracts.StatusInvalid
	}
	return contracts.StatusCompleted
}

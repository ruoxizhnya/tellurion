package main

// CORE-V2-V40-BACKTEST-IDEMPOTENCY：`POST /api/backtest` 的幂等入口。
//
// 为什么需要（而不是「多跑一次也无所谓」）：编排的技能宿主重试会重复建 run。
// 在回测上代价是多跑一次；一旦这条路径接到真实下单，代价就是重复下单。
// 编排自己在 ADR 0005 里把「core 不认 Idempotency-Key」记成了已知代价 —— 本文件
// 是 core 侧的收口。
//
// 三条不变量，一条也不许合并：
//  1. 同键 + 同口径 ⇒ 返回**同一个 run**（同 run_id），不重复执行、不重复落库、
//     不重复提交编排；响应带可识别标记（异步在 body 的 `idempotent_replay`，
//     同步在 `Idempotent-Replay` 头 —— 同步 body 是冻结契约，不能加字段）。
//  2. 同键 + 不同口径 ⇒ **409 `idempotency_conflict`**，并逐项说明哪里不同。
//     不许静默当成同一次，也不许悄悄跑第二次。
//  3. 不带键 ⇒ 行为与今天逐字节一致（幂等是可选的加强，不是新门槛）。
//
// 「口径」的定义（fingerprint 的输入）：这次提交里**决定 run 是什么**的全部输入
// —— 请求 DTO 的每个字段 + `locked_params` 块。刻意不包含服务端时钟、run_id、
// 部署配置（同一实例内恒定）。口径相同 = 语义上就是同一次提交。
//
// 存储与并发边界（如实写在这里，也已写进 `docs/openapi.yaml` 与 `docs/SPEC.md`）：
//
//   - **同步腿**：只有进程内内存表（本文件）。适用边界 = 单实例 core + 24h TTL +
//     进程存活期内。重启丢记录、多副本各自一份 —— 这两种情况下同键会再跑一次。
//     同步腿是 legacy 兼容腿（响应带 `Deprecation` 头），没有编排侧的事，因此
//     **没有**跨进程的唯一键可借。要做到跨重启/多副本，必须落一张
//     `run.idempotency_keys`（唯一键 = key，值 = caliber 指纹 + run_id + 响应），
//     并在同一个事务里与建 run 一起提交；触发条件见 SPEC「幂等入口」一节。
//   - **异步腿**：内存表只承担「同进程内不重复提交 + 逐字段 409」。真正跨重启 /
//     跨副本的判重由**编排侧**的库表唯一键承担（`run.backtest_jobs.idempotency_key`
//     唯一索引 + request_hash）：core 把客户端的键命名空间化为
//     `core-backtest:<key>` 后透传，编排侧据此返回同一个 job 并置
//     `idempotent_replay=true`；键相同但 run_spec 不同则编排侧回 409
//     `idempotency_conflict`，core 原样映射成自己的 409。
//
//     残留（已知、不在本单改）：`locked_params` 不进 run_spec，所以「重启后同键 +
//     run_spec 相同但 locked_params 不同」编排侧看不见，会被当作同一次。关闭它
//     依赖 `CORE-V2-V40-LOCKED-PARAMS-RECORD`（锁定值随 run 持久化并在执行期复验）。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"

	"tellurion/internal/orchestrationworker"
)

const (
	// idempotencyKeyHeader 是调用方声明幂等的入口。选头而不是 body 字段：
	// body 的形状由 `classifyBacktestRequest` 按字段判别两条腿，加一个 body 字段
	// 会让同一条请求的形状判别多一个维度（也给「混用字段」多一种 400 的理由）。
	idempotencyKeyHeader = "Idempotency-Key"
	// idempotencyReplayHeader 是「本次响应是重放」的标记（两条腿都带）。
	// 异步腿另外在 body 里带 `idempotent_replay`（同样的事实，两个读面）。
	idempotencyReplayHeader = "Idempotent-Replay"
	// idempotencyConflictCode 与编排侧的 wire code 同名（`idempotency_conflict`）：
	// 同一个语义不另造第二种命名。
	idempotencyConflictCode = "idempotency_conflict"
	// invalidIdempotencyKeyCode 是键本身不合规（超长）。
	invalidIdempotencyKeyCode = "invalid_idempotency_key"

	// maxIdempotencyKeyLen 取 100：转发给编排时前缀 `core-backtest:`（14 字节）
	// 之后仍不超过编排的 `queue.MaxIdempotencyKeyLen = 128`。
	maxIdempotencyKeyLen = 100
	// orchIdempotencyPrefix 让 core 的键在编排侧有命名空间：同一编排实例还接
	// 别的提交方，裸键会互撞。
	orchIdempotencyPrefix = "core-backtest:"
	// defaultIdempotencyTTL 是内存记录的生命周期。与常见幂等实现同量级
	// （24h）；过期后同键会被当成新提交 —— 这是内存实现的能力边界，不是漏洞。
	defaultIdempotencyTTL = 24 * time.Hour

	jsonContentType = "application/json; charset=utf-8"
)

// idempotencyOutcome 是一次执行的结果，供 owner 与重放共用。
//
// render(replay) 而不是「一份 body」：重放时**必须**能改变标记（异步的
// `idempotent_replay`），否则调用方分不清「新跑了一次」和「拿到了上次的结果」。
type idempotencyOutcome struct {
	status int
	runID  string
	render func(replay bool) []byte
}

// idempotencyEntry 是一次（键 → 结论）的记录。
//
// status/body/render 由 owner 写好后再 close(done)，读者在 `<-done` 之后读 ——
// channel close 提供 happens-before，因此这些字段不需要额外的锁。
type idempotencyEntry struct {
	key         string
	mode        string
	fingerprint string
	caliber     map[string]string
	created     time.Time
	done        chan struct{}

	status   int // 0 = 没产出 run（键已释放）
	outcome  *idempotencyOutcome
	finished bool // 仅持锁时读写（sweep 用）
}

// idempotencyStore 是进程内的（键 → 结论）表。
//
// 单实例内存的理由：core 的执行面本来就是单实例的（引擎状态在进程内存里），
// 跨实例的判重只能在编排侧（异步腿）或库表（同步腿）—— 见文件头。
type idempotencyStore struct {
	mu      sync.Mutex
	entries map[string]*idempotencyEntry
	ttl     time.Duration
	now     func() time.Time
}

func newIdempotencyStore(ttl time.Duration, now func() time.Time) *idempotencyStore {
	if now == nil {
		now = time.Now
	}
	return &idempotencyStore{entries: make(map[string]*idempotencyEntry), ttl: ttl, now: now}
}

// idempotencyConflict 是同键但口径不同（或跨腿复用同一个键）。
type idempotencyConflict struct {
	diffs []string
}

func (c *idempotencyConflict) message(key string) string {
	return fmt.Sprintf("%s %q was already used by a different backtest submission; "+
		"refusing to treat these as the same run (changed: %s)",
		idempotencyKeyHeader, key, strings.Join(c.diffs, "; "))
}

// claim 返回（记录, 是否本次由调用方执行, 冲突）。
//
// 三种结果互斥：新键 ⇒ owner=true；同键同口径 ⇒ owner=false（调用方等 done 后重放）；
// 同键不同口径 ⇒ conflict。
func (s *idempotencyStore) claim(key, mode string, caliber map[string]string) (*idempotencyEntry, bool, *idempotencyConflict) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(s.now())

	if existing, ok := s.entries[key]; ok {
		if existing.mode != mode {
			return nil, false, &idempotencyConflict{diffs: []string{fmt.Sprintf("mode: %q → %q", existing.mode, mode)}}
		}
		fingerprint := fingerprintOf(caliber)
		if existing.fingerprint != fingerprint {
			return nil, false, &idempotencyConflict{diffs: caliberDiff(existing.caliber, caliber)}
		}
		return existing, false, nil
	}

	entry := &idempotencyEntry{
		key:         key,
		mode:        mode,
		fingerprint: fingerprintOf(caliber),
		caliber:     caliber,
		created:     s.now(),
		done:        make(chan struct{}),
	}
	s.entries[key] = entry
	return entry, true, nil
}

// complete 固化结论并放行所有等待者。只有 owner 调用一次。
func (s *idempotencyStore) complete(entry *idempotencyEntry, outcome *idempotencyOutcome) {
	s.mu.Lock()
	entry.status = outcome.status
	entry.outcome = outcome
	entry.finished = true
	s.mu.Unlock()
	close(entry.done)
}

// release 表示 owner 没产出 run（校验失败 / 编排拒绝 / 引擎报错）：
// 键**不**被消费掉，否则调用方用同一个键改对参数重试会永远拿不到 run。
func (s *idempotencyStore) release(entry *idempotencyEntry) {
	s.mu.Lock()
	entry.finished = true
	delete(s.entries, entry.key)
	s.mu.Unlock()
	close(entry.done)
}

// sweepLocked 惰性淘汰过期记录。只淘汰**已完成**的：在飞的记录一旦被淘汰，
// 后来的同键请求会再执行一次（正是本单要防的事）。
func (s *idempotencyStore) sweepLocked(now time.Time) {
	if s.ttl <= 0 {
		return
	}
	for key, entry := range s.entries {
		if entry.finished && now.Sub(entry.created) > s.ttl {
			delete(s.entries, key)
		}
	}
}

// run 是两条腿共用的一次性执行入口。
//
// 空键 ⇒ 直接执行并写响应（行为与没有本单时一致：不读表、不加头）。
// execute 返回 nil 表示「没产出 run」，此时它必须已经自己写过错误响应。
func (s *idempotencyStore) run(
	c *gin.Context,
	key, mode string,
	caliber map[string]string,
	execute func() *idempotencyOutcome,
) {
	if key == "" {
		if outcome := execute(); outcome != nil {
			c.Data(outcome.status, jsonContentType, outcome.render(false))
		}
		return
	}

	for {
		entry, owner, conflict := s.claim(key, mode, caliber)
		if conflict != nil {
			httpserver.FailCode(c, http.StatusConflict, idempotencyConflictCode, conflict.message(key))
			return
		}
		if owner {
			outcome := execute()
			if outcome == nil {
				s.release(entry)
				return
			}
			s.complete(entry, outcome)
			c.Data(outcome.status, jsonContentType, outcome.render(false))
			return
		}

		select {
		case <-entry.done:
			if entry.status != 0 && entry.outcome != nil {
				// 重放：同一个 run、同一份结论，但**标记**必须不同。
				c.Header(idempotencyReplayHeader, "true")
				c.Data(entry.outcome.status, jsonContentType, entry.outcome.render(true))
				return
			}
			// 上一位没产出 run（键已释放）⇒ 重新竞争，由本次执行。
		case <-c.Request.Context().Done():
			// 等待方客户端走了：不替它跑，也不占用键（key 未消费）。
			httpserver.FailCode(c, http.StatusConflict, idempotencyConflictCode,
				"client cancelled while waiting for the in-flight request with the same "+
					idempotencyKeyHeader+" (this is not the result of a run)")
			return
		}
	}
}

// requestIdempotencyKey 取出并校验客户端声明的键。返回的 err 是可直接回给
// 调用方的 400 文案（键超长不截断、不改写：悄悄改写键等于让幂等失效）。
func requestIdempotencyKey(c *gin.Context) (string, string) {
	key := strings.TrimSpace(c.GetHeader(idempotencyKeyHeader))
	if len(key) > maxIdempotencyKeyLen {
		return "", fmt.Sprintf("%s must be 1..%d bytes (got %d); core forwards it to orchestration "+
			"prefixed with %q, so the limit leaves room for that prefix",
			idempotencyKeyHeader, maxIdempotencyKeyLen, len(key), orchIdempotencyPrefix)
	}
	return key, ""
}

// caliberOf 把一次提交摊平成「一层 key → 规范 JSON」。
//
// request 是这次提交的 API 层 DTO（同步信封去掉 market 之后的 BacktestRequest、
// 异步的 asyncBacktestRequest）—— 两条腿的 DTO 都是 buildAsyncRunSpec 这类纯函数
// 的**全部**输入，所以它足以代表口径。locked_params 单独摊平：它不进 run_spec，
// 但决定了这次 run 允许用什么口径执行，「锁不同的值」必须算不同口径。
func caliberOf(mode string, request any, lockedParams json.RawMessage) (map[string]string, error) {
	caliber := map[string]string{"mode": mode}

	raw, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode %s request: %w", mode, err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("decode %s request: %w", mode, err)
	}
	for name, value := range fields {
		caliber["request."+name] = canonicalJSON(value)
	}

	if len(lockedParams) > 0 {
		var block any
		if err := json.Unmarshal(lockedParams, &block); err != nil {
			return nil, fmt.Errorf("decode locked_params: %w", err)
		}
		if block != nil {
			caliber["locked_params"] = canonicalJSON(block)
		}
	}
	return caliber, nil
}

// canonicalJSON 是这层「规范形式」的定义：encoding/json 对 map 键排序，
// 所以同一份对象的不同书写（键序、空白）落到同一个字符串。
func canonicalJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		// 已经过 json.Marshal/Unmarshal 的值不会走这里；保底返回 fmt 形态而不是 panic
		// （fingerprint 只需要稳定，不需要漂亮）。
		return fmt.Sprintf("%v", value)
	}
	return string(raw)
}

// fingerprintOf 把口径表压成指纹。带分隔符的逐项写入，避免
// {"ab":"c"} 与 {"a":"bc"} 这类拼接歧义。
func fingerprintOf(caliber map[string]string) string {
	names := make([]string, 0, len(caliber))
	for name := range caliber {
		names = append(names, name)
	}
	sort.Strings(names)

	sum := sha256.New()
	for _, name := range names {
		_, _ = sum.Write([]byte(name))
		_, _ = sum.Write([]byte{0})
		_, _ = sum.Write([]byte(caliber[name]))
		_, _ = sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// caliberDiff 逐项给出「哪里不同」，供 409 的报文明说而不是只说一句冲突。
func caliberDiff(previous, current map[string]string) []string {
	names := make([]string, 0, len(previous)+len(current))
	seen := make(map[string]bool, len(previous)+len(current))
	for name := range previous {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for name := range current {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)

	diffs := make([]string, 0, len(names))
	for _, name := range names {
		before, hadBefore := previous[name]
		after, hadAfter := current[name]
		if hadBefore && hadAfter && before == after {
			continue
		}
		diffs = append(diffs, fmt.Sprintf("%s: %s → %s", name, diffValue(before, hadBefore), diffValue(after, hadAfter)))
	}
	return diffs
}

// diffValue 渲染一侧的值；缺失时说「未给出」而不是空串（空串是合法取值）。
func diffValue(value string, present bool) string {
	if !present {
		return "(absent)"
	}
	const maxLen = 120
	if len(value) > maxLen {
		return value[:maxLen] + "…"
	}
	return value
}

// isOrchestrationIdempotencyConflict 判断编排侧是不是以「同键不同 run_spec」
// 拒绝了这次提交。只看 status + wire code，不看文案（文案不是契约）。
func isOrchestrationIdempotencyConflict(err error) bool {
	var apiErr *orchestrationworker.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusConflict && apiErr.Code == idempotencyConflictCode
}

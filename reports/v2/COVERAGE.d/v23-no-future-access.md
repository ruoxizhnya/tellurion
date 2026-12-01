# V2.0 · I-V23.P4 前视访问静态守卫（E-V23-2）· core 仓登记

- 会话/任务：`W1-00-EVIDENCE-GATE`（门禁实现归口）；设计点 `I-V23.P4`，验收 `E-V23-2`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-23 `I-V23.P4`（落点 core:`internal/repoguard/no_future_access_test.go`）
- 本会话文件域：`internal/repoguard/no_future_access_test.go` 与本编号的证据目录

## [T] 单测证据

- `E-V23-2` — 前视访问静态守卫 `TestNoFutureAccess`：以 go/ast 判「计算路径取用了晚于决策时点的数据」三类形态 —— FA-1 未来元素下标（`xs[i+1]`）、FA-2 未来窗口切片（`xs[i+1:]`）、FA-3 墙钟参与判定（`time.Now()` 进比较 / Before/After/Sub 等）；扫描 `pkg/strategy` + `pkg/backtest` 的 98 个生产文件、1013 个函数/方法/闭包；判据 `go test ./internal/repoguard -run TestNoFutureAccess -v`（自检腿 `TestNoFutureAccessSelfTest` 被同一命令覆盖：喂已知前视必须红，正确写法必须不红）。白名单 2 条（日界判定只读下一根的日期），理由与复核条件写在守卫的 `noFutureAllow`；破坏验证（独立 worktree 注入 `bars[i+1]` → 红 → 还原 → 绿，前后 SHA256 逐字节一致）见本编号证据目录的 `mutation.log`

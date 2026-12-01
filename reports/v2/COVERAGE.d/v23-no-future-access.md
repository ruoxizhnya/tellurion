# V2.0 · I-V23.P4 前视访问静态守卫（E-V23-2）· core 仓登记

- 会话/任务：`W1-00-EVIDENCE-GATE`（门禁实现归口）；设计点 `I-V23.P4`，验收 `E-V23-2`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-23 `I-V23.P4`（落点 core:`internal/repoguard/no_future_access_test.go`）
- 本会话文件域：`internal/repoguard/no_future_access_test.go` 与本编号的证据目录

## [T] 单测证据

- `E-V23-2` — 前视访问静态守卫 `TestNoFutureAccess`：以 go/ast 判「计算路径取用了晚于决策时点的数据」三类形态 —— FA-1 未来元素下标（`xs[i+1]`）、FA-2 未来窗口切片（`xs[i+1:]`）、FA-3 墙钟参与判定（`time.Now()` 进比较 / Before/After/Sub 等）；扫描 `pkg/strategy` + `pkg/backtest` 的 98 个生产文件、1013 个函数/方法/闭包；判据 `go test ./internal/repoguard -run TestNoFutureAccess -v`（自检腿 `TestNoFutureAccessSelfTest` 被同一命令覆盖：喂已知前视必须红，正确写法必须不红）。白名单 2 条（日界判定只读下一根的日期），理由与复核条件写在守卫的 `noFutureAllow`；破坏验证（独立 worktree 注入 `bars[i+1]` → 红 → 还原 → 绿，前后 SHA256 逐字节一致）见本编号证据目录的 `mutation.log`

## 备注（不计入登记）

- **未建仓的决定**：strategy / broker / orchestration / contracts / kit 五个仓**不新建**
  `internal/repoguard`。设计 §3 的 E-V23-2 只点到 core / data / analytics / risk / agent；
  给其余仓新建目录等于替它们另立门禁归口，会形成「一个仓两套护栏布局」。等这些仓接入
  W1-00 证据门禁时一并落地，届时再判它们各自的计算路径要判哪一类前视。
- **提交纪律**（并行会话共用工作树时）：共享 main 只增不改 —— 不 amend / rebase / reset
  别人已推的提交；要修提交信息就新起一笔，或等没有并行施工的窗口再动。推送被拒时把本笔
  cherry-pick 到远端 head 的临时 worktree 再推，然后本地 `git reset --keep` 对齐，
  不用 `reset --hard`。同一份约束写在守卫文件头（core 的 `no_future_access_test.go`）。
- **门禁实现归口**：`internal/repoguard/**` 只由 W1-00 证据门禁维护者改（见 `reports/v2/COVERAGE.md`）。

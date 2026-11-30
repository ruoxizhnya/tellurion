---
status: unfrozen
schema_version: v1-champion-identity/v1
last-verified: 2026-11-30
owner: core
task: CORE-V2-P1D-A-CHAMPION-IDENTITY
---

# V1 champion 冻结清单（骨架，**未冻结**）

> **本文件现在不是冻结证据。** `status: unfrozen` 的意思是：身份口径的**机制**
> 已就位（是否可复算、改了会不会被发现），但**没有任何 champion 被选定或冻结**。
> 谁看到本文件都不应据此认为 v2 §6 的 P1d 门禁已通过。

## 为什么是骨架

ODR-076 D2 把 P1d 拆成两段：

- **a 段（已落，2026-11-30）**：`internal/champion` 提供身份七项的编码、校验与
  hash；本文件给出冻结节形状与填写规则；`TestV1ChampionIdentityStable` 钉住
  「重复计算恒等 / 任一字段改动 ⇒ hash 变 / 缺字段拒绝出值」。
- **b 段（未开工）**：真正填值需要三件事同时成立 ——
  ① P1b 通过（至少 1 个产业链假设因子完成完整验证 + `hypothesis_source`）；
  ② `tellurion-strategy:STRATEGY-V2-P1D-EVIDENCE-REGISTRATION`（精验凭证）；
  ③ `tellurion-strategy:STRATEGY-V2-P1D-FROZEN-V1-IDENTITY`（不可变身份）。
  三件未齐时填任何值都等于越过门禁。

## 冻结节形状（七字段，缺一不可）

字段名与 `internal/champion.Identity` 的 JSON 名逐字对应；`Validate()` 缺任一项
即拒绝出 hash。

| 字段 | 值 | 未定原因 |
|---|---|---|
| `strategy_ref` | 未定 | 选哪个策略作 champion 属 b 段（需 P1b 的实验结论作依据） |
| `version_hash` | 未定 | 归 `tellurion-strategy` 的 `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` |
| `run_spec_hash` | 未定 | 由确定性 run 产出，随上两项一起定 |
| `dataset_snapshot_hash` | 未定 | 由 data `/datasets/resolve` 与 core provenance 同源产出（ODR-075 D2） |
| `data_version` | 未定 | 同上；空串在这里不接受（冻结的是已知的那份数据） |
| `seed` | 未定 | 随 `run_spec_hash` 一起定；改 seed ⇒ 身份 hash 必变 |
| `comparison`（成本 / 滑点 / 区间） | 未定 | 口径必须与身份一起冻结，避免「更便宜的成本重算出更好看的曲线」 |

## 冻结节 hash

- **当前值：无。** unfrozen 状态下不得填 `identity_hash` —— 守卫用例
  `TestV1ChampionDocStaysUnfrozen` 会因此变红。
- 计算方式（b 段填值时照此复核）：

```text
identity_hash = "sha256:" + hex( sha256( "v1-champion-identity/v1\n" + json(Identity) ) )
```

`json(Identity)` 的字段序即 `internal/champion.Identity` 的声明序；
`Identity.Canonical()` 直接返回这段字节，`Identity.Hash()` 返回最终串。

## 解冻（升级为冻结）的步骤

1. 上表七项全部填实值，且每项的来源可复核（strategy 的 promote 审计 / provenance 读面）；
2. 把 `status: unfrozen` 改为 `status: frozen`，并填 `identity_hash`；
3. 同一提交里新增一条施工记录到 `docs/TASKS.md` 的 `CORE-V2-P1D-FREEZE-V1`；
4. 冻结后**改 champion 必须新立单**（本门禁单完成后不得原地改身份，见
   `CORE-V2-P1D-FREEZE-V1` ⑤⑤）。

## 相关

- 裁决：`tellurion-docs:docs/archive/odr/odr-076-p1b-block-and-p1d-p2a-split.md`（D2）
- 门禁单：`docs/TASKS.md` → `CORE-V2-P1D-FREEZE-V1`（⏸，重开条件见该单）
- 机制：`internal/champion/champion.go`、`internal/champion/champion_test.go`

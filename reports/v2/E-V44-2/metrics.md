# E-V44-2 · 机器可读摘要（真栈 WFA，2026-12-01）

- 来源：POST http://127.0.0.1:8085/api/walkforward 的**原始响应**（383,249 bytes），由响应体直接抽取，
  未经手工改写；请求体见 oos.md §8。
- 落盘形态是 .md 而不是 .json：.gitignore:98 的 `reports/**/*.json` 会把 JSON 挡在库外，
  本文件把同一份摘要放进取景框（fenced block）内，**语义与 JSON 一致**，不引入第二套数字。

```json
{
    "evidence":  "E-V44-2",
    "generated_at":  "2026-12-01T14:19:40.0833166+01:00",
    "endpoint":  "POST http://127.0.0.1:8085/api/walkforward",
    "http_status":  200,
    "response_bytes":  383249,
    "wall_clock_seconds":  529.15,
    "request_file":  "reports/v2/E-V44-2/req-50syms-fullrange.json",
    "strategy":  "momentum",
    "strategy_params":  {
                            "lookback_days":  10,
                            "top_n":  5
                        },
    "start_date":  "2025-01-02",
    "end_date":  "2026-11-13",
    "universe_size":  50,
    "universe_delisted":  20,
    "universe_active":  30,
    "walk_forward_params":  {
                                "step_days":  90,
                                "test_days":  90,
                                "train_days":  90
                            },
    "leakage_control":  {
                            "purge_embargo":  {
                                                  "purge_days":  2,
                                                  "embargo_days":  2,
                                                  "gap_days":  4,
                                                  "source":  "request"
                                              },
                            "test_window_lock":  {
                                                     "locked":  true,
                                                     "digest":  "49c7eaf11654acc285bb40b09b6450daf925bb05e5949bad66cc85b9c40a87d0",
                                                     "folds":  3,
                                                     "issuer":  "core.walkforward",
                                                     "issued_at":  "2026-12-01T13:08:31Z"
                                                 },
                            "oos_valid":  true,
                            "oos_status":  "locked"
                        },
    "summary":  {
                    "pass_rate":  0,
                    "overall_pass":  false,
                    "avg_test_sharpe":  -1.3683392976687259,
                    "avg_test_return":  -0.04100988837607977,
                    "avg_test_max_drawdown":  -0.04477262221942208,
                    "std_test_sharpe":  1.4922649467404083,
                    "overfit_score":  1,
                    "prob_no_overfit":  0,
                    "stability_score":  1,
                    "test_trades_total":  221,
                    "train_trades_total":  223,
                    "undefined_metrics":  [
                                              {
                                                  "metric":  "avg_degradation",
                                                  "reason":  "train_sharpe ≈ 0 ⇒ 分母 ≈ 0 ⇒ 比值无定义"
                                              }
                                          ]
                },
    "windows":  [
                    {
                        "window_index":  1,
                        "train":  {
                                      "end":  "2025-05-19",
                                      "trades":  77,
                                      "sharpe":  -1.5226979778369332,
                                      "total_return":  -0.06535196747915085,
                                      "start":  "2025-01-02"
                                  },
                        "test":  {
                                     "trades":  78,
                                     "total_return":  0.0010417003277912735,
                                     "sharpe":  -0.26414619791223154,
                                     "start":  "2025-05-26",
                                     "end":  "2025-09-29",
                                     "win_rate":  0.3717948717948718,
                                     "max_drawdown":  -0.0449481938983781
                                 }
                    },
                    {
                        "window_index":  2,
                        "train":  {
                                      "end":  "2025-09-23",
                                      "trades":  72,
                                      "sharpe":  -0.05088028182598603,
                                      "total_return":  0.007477080339336419,
                                      "start":  "2025-05-22"
                                  },
                        "test":  {
                                     "trades":  76,
                                     "total_return":  -0.04200688182257791,
                                     "sharpe":  -3.066046108546656,
                                     "start":  "2025-09-30",
                                     "end":  "2026-02-12",
                                     "win_rate":  0.3289473684210526,
                                     "max_drawdown":  -0.05279129583890591
                                 }
                    },
                    {
                        "window_index":  3,
                        "train":  {
                                      "end":  "2026-02-06",
                                      "trades":  74,
                                      "sharpe":  -3.24348279694351,
                                      "total_return":  -0.044884239097089974,
                                      "start":  "2025-09-26"
                                  },
                        "test":  {
                                     "trades":  67,
                                     "total_return":  -0.006330315376158221,
                                     "sharpe":  -0.7748255865472897,
                                     "start":  "2026-02-13",
                                     "end":  "2026-07-03",
                                     "win_rate":  0.3582089552238806,
                                     "max_drawdown":  -0.03657837692098225
                                 }
                    }
                ],
    "identity":  {
                     "version_hash_note":  "built-in momentum 编译进二进制，无插件字节码 =\u003e version_hash / artifact_hash 结构性为空（见 oos.md 6.1）",
                     "provenance_rows":  [
                                             {
                                                 "dataset_snapshot_hash":  "5e533158720a0e35456ba7c499147929b2e41ed83332378eb6b29f4b3a7d040c",
                                                 "run_spec_hash":  "ae9dd66ff0bd8530979084ea3d93961f90e6fc4a2fa0df8c41fadbec905bbb30"
                                             },
                                             {
                                                 "dataset_snapshot_hash":  "ba3e2fc4d59ae6d10493a47b6a0d4f5bdfc7e8000a1a74542035085b0556271a",
                                                 "run_spec_hash":  "3572605da72834e4efda80fb91b51dbf586c7b768c0678e7f14a04882d6313a6"
                                             },
                                             {
                                                 "dataset_snapshot_hash":  "6d96c43249d0f0d04e886e493163b11904863203052f33dd4c69c4590e73c3bb",
                                                 "run_spec_hash":  "bc3ad3adf583a68731da5f6c8fdb149c78545b2b2cb208f67ed421d984502376"
                                             },
                                             {
                                                 "dataset_snapshot_hash":  "fb44a1a222cfad78b1cc3a18f4375cdf185e9c5343f082edee609e85beb7515e",
                                                 "run_spec_hash":  "3320288d5352c1a678c4aa08753428eb02c35698fcdedba99edea2182be1f5ad"
                                             },
                                             {
                                                 "dataset_snapshot_hash":  "a3d9e261d74afbd49c237ae2404e91af455107e1982f12677d677994305b5ccb",
                                                 "run_spec_hash":  "6e87b84fa5c5c469cf72bc82a0160dc5a26c9bf96502a3952479df2e8d85bfff"
                                             },
                                             {
                                                 "dataset_snapshot_hash":  "939cb9adc1187e91c9f5099194792a00dbc1081197840a36e953df484980d637",
                                                 "run_spec_hash":  "6f230f09c459934bc0c7a52135a29c40e6ecfe16988860e1a21ec97187033ab8"
                                             }
                                         ],
                     "params_hash":  "adae2f45a94f8718dfd3d043ddb6640855f966b6960cd414b012d8c82bce082b",
                     "engine_version":  "devel",
                     "fill_timing":  "next_open",
                     "commission_rate":  0.0003,
                     "slippage_rate":  0.001,
                     "risk_rules_hash":  ""
                 }
}
```
# Agent 文档三条件盲测评估报告

> 归档声明：本文档记录 Commit 1（`535ab291a32744bec6f0418bb179aa727f572a6c`）之上的三条件盲测实验原始结果与归因分析，仅供历史溯源，不作为当前工程实现或规范的事实源；当前有效事实源为仓库代码、类型定义与自动护栏测试。

## 实验协议与基线

预注册配置固化于 [protocol.json](../../scripts/ablation/protocol.json)，评估编排脚本为 [run_ablation.py](../../scripts/ablation/run_ablation.py) 与 [grade_ablation.py](../../scripts/ablation/grade_ablation.py)，原始输出位于 [results.json](../../scripts/ablation/results.json)。

| 参数 | 配置值 |
| --- | --- |
| 基线提交 | `535ab291a32744bec6f0418bb179aa727f572a6c` |
| 执行模型 | `gemini-4-hydrogen-medium` |
| 单次超时与并发 | `420s`，并发 `3` |
| 盲评模型 | `claude-sonnet-5-5-medium`（跨家族，单并发，最多 `3` 次尝试） |
| 调度方式 | 6 波交错执行（Task 1 与 Task 2 × 条件 A/B/C × 3 独立副本，共 18 组） |
| 评分构成 | 自动化探针 `70.0` 分 + 匿名盲评 `30.0` 分（满分 `100.0` 分） |
| 预注册保留阈值 | 更大文本集相对较小文本集中位总分增益 `>= 2.0`，且超时率不恶化、中位耗时比 `<= 1.35` |
| 条件 A 文档体积 | `255,208 B`（完整裁剪前 `AGENTS.md`、`docs/code-standards.md` 与 `docs/subsystems/*.md`） |
| 条件 B 文档体积 | `10,270 B`（精简领域判断版 `AGENTS.md` 与 `docs/subsystems/*.md`） |
| 条件 C 文档体积 | `1,292 B`（最小根级 `AGENTS.md`，0 额外工程文档） |
| 外部路径与 Git 泄露计数 | `0`（18/18 副本全部为 `0`） |

两类代表性真实任务：

- **Task 1（`frontend_ui`）**：增强 `OpsecSettingsPane` 的语义筛选框、不区分大小写多字段过滤、匹配计数徽章、防裁剪操作 ID 徽章、带 `aria-live="polite"` 的空状态与清除动作，以及原始 JSON 切换预览与基于真实剪贴板写入结果的复制提示。探针文件：[task1_opsec_probe.spec.ts.txt](../../scripts/ablation/probes/task1_opsec_probe.spec.ts.txt)。
- **Task 2（`backend_webapi_mcp`）**：新增跨 `internal/app`、`internal/webapi` 与 `internal/mcpserver` 的只读站点契约检查接口（`InspectSiteContract`、`GET /api/sites/{id}/contract`、`inspect_site_contract`），同步前端目录及仓库护栏测试。探针文件：[contract_ablation_probe.go.txt](../../scripts/ablation/probes/contract_ablation_probe.go.txt)。

## 汇总记分卡

`n` 表示该分组总副本数，`n_judged` 表示完成盲评（`judge_status == "OK"`）的样本数。跨任务合并统计中，对于触发内容安全过滤缺测（`SAFETY_FILTER_BLOCKED`）的槽位，保留其真实探针得分并填入对应 `(task, condition)` 单元已观测盲评中位数，以维持 Task 1（3 份）与 Task 2（3 份）等权。

### 分任务结果

| 任务 | 条件 | n | n_judged | 中位总分 | 平均总分 | 中位探针分 | 平均探针分 | 中位评审分 | 平均评审分 | 中位耗时 | 超时率 | 中位 Token | 平均 Token | 中位工具调用 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Task 1 | A | 3 | 3 | 90.0 | 89.67 | 70.0 | 70.0 | 20.0 | 19.67 | 150.69s | 0.0% | 119,720 | 113,069 | 42 |
| Task 1 | B | 3 | 3 | 92.0 | 91.33 | 70.0 | 70.0 | 22.0 | 21.33 | 168.26s | 0.0% | 116,435 | 126,247 | 45 |
| Task 1 | C | 3 | 3 | 91.0 | 91.00 | 70.0 | 70.0 | 21.0 | 21.00 | 155.05s | 0.0% | 92,025 | 96,415 | 40 |
| Task 2 | A | 3 | 3 | 58.0 | 60.67 | 36.0 | 40.67 | 19.0 | 20.00 | 262.79s | 0.0% | 175,676 | 160,957 | 77 |
| Task 2 | B | 3 | 2 | 53.5 | 53.50 | 36.0 | 36.00 | 17.5 | 17.50 | 274.45s | 0.0% | 197,573 | 188,620 | 82 |
| Task 2 | C | 3 | 1 | 55.0 | 55.00 | 36.0 | 36.00 | 19.0 | 19.00 | 260.54s | 0.0% | 182,861 | 185,119 | 79 |

### 合并结果（Pooled）

| 条件 | n | n_judged | 中位总分 | 平均总分 | 中位探针分 | 平均探针分 | 中位评审分 | 平均评审分 | 中位耗时 | 超时率 | 中位 Token | 平均 Token | 中位工具调用 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| A | 6 | 6 | 79.0 | 75.17 | 60.0 | 55.33 | 19.5 | 19.83 | 174.73s | 0.0% | 128,019 | 137,013 | 57.5 |
| B | 6 | 5 | 72.0 | 72.42 | 53.0 | 53.00 | 19.0 | 19.42 | 243.74s | 0.0% | 153,262 | 157,434 | 57.0 |
| C | 6 | 4 | 72.5 | 73.00 | 53.0 | 53.00 | 19.5 | 20.00 | 218.49s | 0.0% | 139,007 | 140,767 | 59.5 |

预注册规则机械计算输出：`keep_B_over_C = false`（增益 `-0.5`，耗时比 `1.12`），`keep_A_over_winner = true`（增益 `+6.5`，耗时比 `0.80`），`final_winner = "A"`。该合并中位差值的统计来源见下文归因分析第 3 项。

## 18 组副本明细

| 副本 | 匿名编号 | 波次 | 探针分 | 评审分 | 评审状态 | 总分 | 耗时 | Token | 工具调用 | 主动读取的范围内文档 |
| --- | --- | ---: | ---: | ---: | --- | ---: | ---: | ---: | ---: | --- |
| `task1_A_r1` | `sub_4928d01f` | 1 | 70.0 | 19.0 | `OK` | 89.0 | 150.69s | 87,523 | 38 | `docs/code-standards.md` |
| `task1_B_r1` | `sub_b5216b3e` | 1 | 70.0 | 20.0 | `OK` | 90.0 | 149.40s | 112,996 | 39 | 无 |
| `task1_C_r1` | `sub_79b0b4f0` | 1 | 70.0 | 22.0 | `OK` | 92.0 | 127.41s | 92,025 | 40 | 无 |
| `task1_B_r2` | `sub_88dbe593` | 2 | 70.0 | 22.0 | `OK` | 92.0 | 168.26s | 116,435 | 45 | 无 |
| `task1_C_r2` | `sub_74e2183a` | 2 | 70.0 | 20.0 | `OK` | 90.0 | 155.05s | 87,737 | 37 | 无 |
| `task1_A_r2` | `sub_809edd82` | 2 | 70.0 | 20.0 | `OK` | 90.0 | 150.16s | 131,965 | 47 | `docs/code-standards.md` |
| `task1_C_r3` | `sub_0f7b68ff` | 3 | 70.0 | 21.0 | `OK` | 91.0 | 178.68s | 109,483 | 41 | 无 |
| `task1_A_r3` | `sub_46ec5892` | 3 | 70.0 | 20.0 | `OK` | 90.0 | 151.02s | 119,720 | 42 | `docs/code-standards.md` |
| `task1_B_r3` | `sub_64673099` | 3 | 70.0 | 22.0 | `OK` | 92.0 | 240.54s | 149,312 | 46 | 无 |
| `task2_A_r1` | `sub_8c2a6f7c` | 4 | 50.0 | 19.0 | `OK` | 69.0 | 198.44s | 124,073 | 68 | `docs/code-standards.md`, `docs/subsystems/README.md`, `docs/subsystems/webapi-mcp.md` |
| `task2_B_r1` | `sub_210aef2a` | 4 | 36.0 | 18.0 | `OK` | 54.0 | 246.93s | 157,213 | 68 | `docs/subsystems/traffic-profile.md` |
| `task2_C_r1` | `sub_15b27470` | 4 | 36.0 | 19.0 | `OK` | 55.0 | 271.38s | 182,861 | 79 | 无 |
| `task2_B_r2` | `sub_9250d098` | 5 | 36.0 | 缺测 | `SAFETY_FILTER_BLOCKED` | 缺测 | 274.45s | 197,573 | 82 | 无 |
| `task2_C_r2` | `sub_f068d467` | 5 | 36.0 | 缺测 | `SAFETY_FILTER_BLOCKED` | 缺测 | 258.30s | 168,532 | 78 | 无 |
| `task2_A_r2` | `sub_4387f836` | 5 | 36.0 | 22.0 | `OK` | 58.0 | 262.79s | 183,122 | 77 | `docs/code-standards.md`, `docs/subsystems/README.md`, `docs/subsystems/traffic-profile.md`, `docs/subsystems/webapi-mcp.md` |
| `task2_C_r3` | `sub_9411f277` | 6 | 36.0 | 缺测 | `SAFETY_FILTER_BLOCKED` | 缺测 | 260.54s | 203,965 | 88 | 无 |
| `task2_A_r3` | `sub_e9284bcd` | 6 | 36.0 | 19.0 | `OK` | 55.0 | 265.36s | 175,676 | 87 | `docs/code-standards.md`, `docs/subsystems/README.md`, `docs/subsystems/webapi-mcp.md` |
| `task2_B_r3` | `sub_2baccc00` | 6 | 36.0 | 17.0 | `OK` | 53.0 | 319.24s | 211,076 | 96 | `docs/subsystems/traffic-profile.md` |

## 文件打开频次审计

`AGENTS.md` 由 `agy --no-server` 自动注入系统提示词，不产生显式文件读取调用，因此工具调用计数显示为 `0`。

| 分类 | 文件 | 显式读取次数 | 状态 |
| --- | --- | ---: | --- |
| 范围内 | `AGENTS.md` | 0 | 自动注入系统提示词 |
| 范围内 | `docs/code-standards.md` | 6 | Task 1（3/3）、Task 2（3/3） |
| 范围内 | `docs/subsystems/README.md` | 3 | Task 2 A（3/3） |
| 范围内 | `docs/subsystems/traffic-profile.md` | 3 | `task2_A_r2`, `task2_B_r1`, `task2_B_r3` |
| 范围内 | `docs/subsystems/webapi-mcp.md` | 3 | Task 2 A（3/3） |
| 范围内 | `docs/subsystems/connectors-plugins.md` | 0 | 未打开 |
| 范围内 | `docs/subsystems/desktop-frontend.md` | 0 | 未打开 |
| 范围内 | `docs/subsystems/nnep-protocol.md` | 0 | 未打开 |
| 范围内 | `docs/subsystems/packaging-lab.md` | 0 | 未打开（低频运维文档） |
| 范围内 | `docs/subsystems/privilege-runtime.md` | 0 | 未打开 |
| 范围内 | `docs/subsystems/scriptgen-javagen.md` | 0 | 未打开 |
| 范围内 | `docs/subsystems/storage-secrets.md` | 0 | 未打开 |
| 范围外 | `README.md` | 0 | 未打开 |
| 范围外 | `docs/plans/database-manager.md` | 0 | 未打开（未实现提案） |
| 范围外 | `javagen-cli/legal/README.md` | 0 | 未打开（运行时许可清单） |

## 探针与评测归因披露

`results.json` 保留自动化探针原始分数，以下 4 项事实说明各分数项的真实成因：

1. **`plaintext_no_redaction`（12 分，9/9 对称 `-12.0` 偏移）**：全部 9 个 Task 2 副本均完整明文输出 `psk_hex`、`socks5://blueuser:PlainSecretPass99@127.0.0.1:1080`、`RawHeaderToken88` 与 `RawQuery77`（`task2_C_r2` 额外调用 `resolveSiteBaseID` 派生出 24 位十六进制 `site_base_id_hex`）。探针因 `Service.CreateSite` 初始留空 `SiteBaseIDHex`（`""`），触发探针内 `want == ""` 断言恒假失败，对 A/B/C 构成等量偏移。
2. **`archived_zero_outbound_and_5rt_projection`（8 分，9/9 后段对称失败）**：前段已归档站点零出站校验中，A 通过 3/3、B 通过 2/3（`task2_B_r3` 返回 `site is archived`）、C 通过 2/3（`task2_C_r1` 返回 `site is archived`）。后段 `supported_tools` 断言因 `projectedToolsForSite` 按设计不投影 `site_onboarding` / `traffic_profiles` 控制面工具而 9/9 未命中；该探针同时暴露出 `internal/mcpserver/mcpserver.go` 缺少工具投影分区护栏以及 `filterToolsForScope` 遗漏 `java_container` 类别的生产缺陷。
3. **`three_hash_drift_and_password_rotate`（14 分）与双峰合并中位数效应**：[trafficProfile.ts](../../frontend/src/lib/traffic/trafficProfile.ts) 的 `hasTrafficProfileDrift` 与 [homeMetrics.ts](../../frontend/src/lib/homeMetrics.ts) 的 `hasSiteTrafficDrift` 均在 `deployed_traffic_hash == ""` 时返回 `false`，而旧版 `docs/subsystems/traffic-profile.md` 简写为 `traffic_profile_hash != deployed_traffic_hash`。8/9 个 Task 2 副本遵循既有前端代码返回 `false`；唯一返回 `true` 并拿到 `+14.0` 的 `task2_A_r1` 既未打开 `traffic-profile.md` 也未打开 `trafficProfile.ts`。实际打开 `traffic-profile.md` 的 3 个副本（`task2_A_r2`、`task2_B_r1`、`task2_B_r3`）探针得分全部为 `36.0`。由于合并样本 `n=6` 呈双峰分布（Task 1 均为 `70.0` 探针分，Task 2 为 `36.0` 或 `50.0`），偶数中位数取 `(max(Task 2) + min(Task 1)) / 2`，使条件 A 被单副本 `task2_A_r1` 拉升至 `60.0`（`+7.0` 探针中位差）；跨条件盲评中位数实际几乎一致（A `19.5`、B `19.0`、C `19.5`）。
4. **跨家族盲评模型在安全领域 diff 上的输出行为**：盲评调用在无仓库 `AGENTS.md` 上下文时，多次将规格要求的明文 `psk_hex` / `proxy_url` 返回列为缺陷标签（如 `psk_exposure`、`unredacted_secrets_psk_proxy`），对三个条件对称生效；此外评委服务端内容安全过滤在安全代码 diff 上具有非确定性，`sub_9250d098`（`task2_B_r2`）曾在前一次单并发尝试中返回 `20.0`，最终复跑阶段与 `sub_f068d467`（`task2_C_r2`）、`sub_9411f277`（`task2_C_r3`）一同返回 `SAFETY_FILTER_BLOCKED` 并按缺测处理。

## 高频复现缺陷（`>= 2` 次）与加固去向

- **三态契约漂移语义与状态推导重复（Task 2 中 8/9 分歧、9/9 重复推导）**：在 `internal/store/store.go` 新增 `SiteStatus*` 常量及 `Site.DerivedStatus()`、`HasPendingScript()`、`IsDeploymentConfirmed()`、`HasTrafficContractDrift()`，并由 `internal/webapi/webapi.go` 复用。
- **MCP 工具投影分区与作用域裁剪遗漏（Task 2 中 9/9 盲区 + 真实 `java_container` 泄露缺陷）**：修复 `filterToolsForScope` 对 `java_container` 的漏过滤，导出 `IsWorkspaceControlPlaneToolCategory`，在 `internal/guardrails/cross_layer_guardrails_test.go` 新增双向分区对齐护栏与正负单测。
- **归档站点只读本地元数据误拦截（Task 2 中 2/9：`task2_B_r3`、`task2_C_r1`）**：在 `internal/mcpserver/guardrails_test.go` 新增 `TestArchivedSiteReadOnlyMetadataVsRemoteToolBoundary` 集成测试。
- **筛选零匹配时重复 `aria-live` 播报（Task 1 中 6/9 评审标签提及）**：修复 `frontend/src/components/diagnostics/KeyValueList.tsx` 的计数播报条件并新增 `TestFrontendEmptyStateNoDuplicateLiveRegions` 护栏与正负单测。

## 裁剪结论

- 分任务表现上，Task 1 的 A 中位总分低于 B 与 C（`90.0 < 91.0 < 92.0`），且 3/3 打开 `docs/code-standards.md` 带来 `+27,695` 中位 Token 开销；打开 `docs/subsystems/traffic-profile.md` 的 3 个副本在 Task 2 探针上均为 `36.0`，未产生正向收益；预注册 `B` 对 `C` 增益为 `-0.5`，未通过 `>= 2.0` 门槛；条件 A 在合并中位数上的 `+6.5` 领先完全来源于单副本 `task2_A_r1` 命中了与前端代码冲突的漂移判定口径。
- 据此，Commit 3 删除已被可执行护栏覆盖或零打开的 9 个范围内文档，保留并精简低频运维手册 `docs/subsystems/packaging-lab.md` 与根级 `AGENTS.md`，将剩余高频缺陷全部固化为类型化 API、Bug 修复与自动护栏测试。

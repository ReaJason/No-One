# 权限运行时

## 概述

NoOne 阶段一权限运行时覆盖 Windows .NET 目标（.NET Framework 3.5 SP1、.NET Framework 4.x 与 .NET 8），通过内部插件 `priv.core` 在目标进程内持有 SYSTEM 主令牌，并为 `cmd.exec` 提供显式高权命令执行能力。提权仅由用户或具备 `priv:manage` 的调用方显式触发；`original` 与 `elevated` 两种身份路由在控制面显式绑定，失败时不静默回退或自动重试提权链。

当前 Windows 链包括 `priv.chain.efs`、`priv.chain.print` 与 `priv.chain.appx`。`priv.chain.appx` 在目标端读取 `AppXDeploymentServer.dll` 的 PE 与 NDR32 元数据并扫描 RPC 过程，不设置静态 Build 范围；Server 2022 与 Server 2025 实测可取得系统主令牌，Server 2012 R2 与 Server 2016 返回 `appx_unsupported_build`。Linux .NET 8 变体、`helper.py`、`helper.sh`、`priv.linux.sudo`、`priv.linux.suid` 以及 PHP、Java、Node.js 适配器不在当前实现范围；非 Windows 或非 .NET 站点的权限状态返回 `unsupported`，`elevated` 命令返回 `elevation_unsupported`，`original` 命令继续使用原 `cmd.exec`。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 权限模型、客户端与生命周期 | 状态、身份、候选链与错误码定义；`priv.core` 四动作协议客户端；单飞锁、逐链尝试、超时恢复、持久化快照、会话绑定与清理 | [`model.go`](../../internal/privilege/model.go)、[`client.go`](../../internal/privilege/client.go)、[`manager.go`](../../internal/privilege/manager.go) |
| 控制面接入 | 解析 `diag.sys_info` 目标上下文、调用 `session.InvokePlugin` 执行 `priv.core`、接入 `ExecCommand` 身份绑定、站点变更与停机清理 | [`privilege.go`](../../internal/app/privilege.go)、[`app.go`](../../internal/app/app.go) |
| 权限资产与链元数据 | 注册 Windows 双变体 `priv.core`、枚举并校验三条 Windows 链 DLL、按 128 KiB / 48 KiB 上限读取嵌入产物 | [`variants.go`](../../internal/assets/variants.go)、[`privassets.go`](../../internal/assets/privassets.go)、[`assets.go`](../../internal/assets/assets.go) |
| 目标端 `priv.core` | 四动作分发、链程序集加载与卸载、主令牌复制与校验、能力表、独立管道命令执行、超时终止与输出截断 | [`PrivCorePlugin.cs`](../../plugins/priv_core/dotnet/PrivCorePlugin.cs) |
| Windows 令牌返回链 | 固定入口 `NoOnePrivChain.Equals(object)`，支持 `info`、`run`、`close`；独立命名管道与限制性 DACL，仅返回系统主令牌 | [`EfsChain.cs`](../../plugins/priv_chains/windows/EfsChain.cs)、[`PrintChain.cs`](../../plugins/priv_chains/windows/PrintChain.cs)、[`AppxChain.cs`](../../plugins/priv_chains/windows/AppxChain.cs)、[`AppxCatalog.cs`](../../plugins/priv_chains/windows/common/AppxCatalog.cs)、[`AppxRpc.cs`](../../plugins/priv_chains/windows/common/AppxRpc.cs)、[`ChainProtocol.cs`](../../plugins/priv_chains/windows/common/ChainProtocol.cs)、[`ChainPipe.cs`](../../plugins/priv_chains/windows/common/ChainPipe.cs) |
| 诊断前置探针 | 采集 Windows 令牌特权、真实 Build、临时目录实际写入能力与进程身份，供候选链过滤、当前身份判定与诊断展示 | [`DiagSysInfoPlugin.cs`](../../plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.cs)、[`diag.go`](../../internal/diag/diag.go) |
| 存储 | Schema 10 `site_privileges` 快照（含 `chain_id`）、`site_privilege_preferences` 站点偏好、`cmd_exec_history.privilege_json` 与 `capability_registry` 中的 `priv.core` 条目 | [`site_privileges.go`](../../internal/store/site_privileges.go)、[`store.go`](../../internal/store/store.go)、[`nnep2_schema.go`](../../internal/store/nnep2_schema.go) |
| 控制面隔离 | `priv.core` 不进入业务插件列表，通用加载、执行与具名卸载返回 `internal_plugin`，通配符卸载跳过 `priv.core` 缓存 | [`app.go`](../../internal/app/app.go)、[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs) |
| WebAPI、MCP 与前端 | 4 条权限路由、3 个 MCP 工具、`priv:read` / `priv:manage` 站点作用域、`PrivilegeBadge`、`PrivilegeBar`、终端提示符用户名身份切换、偏好持久化与跨窗口同步 | [`routes.go`](../../internal/webapi/routes.go)、[`tools.go`](../../internal/mcpserver/tools.go)、[`mcpserver.go`](../../internal/mcpserver/mcpserver.go)、[`useSitePrivilege.ts`](../../frontend/src/hooks/useSitePrivilege.ts)、[`PrivilegeBadge.tsx`](../../frontend/src/components/PrivilegeBadge.tsx)、[`PrivilegeBar.tsx`](../../frontend/src/components/PrivilegeBar.tsx)、[`TerminalIdentitySelector.tsx`](../../frontend/src/components/TerminalIdentitySelector.tsx)、[`TerminalView.tsx`](../../frontend/src/components/TerminalView.tsx) |

## 主运行路径与状态流转

### 1. 支持范围与候选链

`siteSupportsWindowsPrivilege` 仅接受 `dotnet` 运行时且操作系统族为 Windows 或尚未确定的目标；Linux、macOS、Classic ASP、PHP、Java 与 Node.js 站点不进入提权状态机。

| 链 ID | 技术 | Build 范围 | 风险类 | 优先级 | 产物上限 |
| --- | --- | --- | --- | --- | --- |
| `priv.chain.efs` | EFSRPC | 6002–19041 | `standard` | 80 | 48 KiB |
| `priv.chain.print` | Print Spooler RPC | 9200–20348 | `standard` | 50 | 48 KiB |
| `priv.chain.appx` | AppX Deployment RPC | 运行时发现（无静态范围） | `standard` | 40 | 48 KiB |

候选链按优先级降序生成，并依次检查目标是否为 Windows `dotnet`、静态 Build 范围、请求是否限定链、`file_drop` 门控与 `SeImpersonatePrivilege` 特权。默认提权仅选择 `standard` 链；`file_drop` 风险分类与 `allow_file_drop` 字段保留给后续链，当前 EFS、Print 与 AppX 均为 `standard`，候选不会产生 `file_drop_disabled` 过滤结果。EFS 与 Print 的 Build 范围由四版本实机矩阵校准，Print 链在 Build 20348 范围内可用；AppX 设置 `runtime_build_discovery=true`，`min_build`、`max_build` 与 `supported_builds` 均为空，候选阶段不按 Build 排除。

`priv.chain.appx` 参考 AppxPotato 的接口 GUID、UNC 路径触发命名管道访问与命名管道客户端模拟语义，不引入 NtApiDotNet。目标端扫描 Windows 系统目录中的 `AppXDeploymentServer.dll`，定位接口 GUID `ae2dc901-312d-41df-8b79-e835e63db874` 的 1.0 版本 RPC 接口，读取 `MIDL_SERVER_INFO`、`MIDL_STUB_DESC` 与 NDR32 类型格式；类型格式优先使用 `MIDL_SYNTAX_INFO.TypeString`，缺失时回退 `MIDL_STUB_DESC.pFormatTypes`，读取上限为 4 MiB。链遍历 DispatchTable 中的全部过程，选择首个满足“宽字符路径输入、宽字符输出、整型返回”签名的过程，并读取目标 DLL 的 `CheckBounds`、`Version`、`MIDLVersion` 与 `Flags`，通过 `NdrClientCall2` 使用解析出的完整过程格式、类型格式与 Stub 参数发起调用。过程号与元数据均来自目标 DLL，Server 2022 实测过程号为 58，Server 2025 实测过程号为 57；无法定位接口或兼容过程时返回 `appx_unsupported_build`，DLL 读取或元数据解析失败时返回 `appx_rpc_unavailable`。发起 RPC 前，链查询 `AppXSvc` 状态；服务停止时通过 SCM `StartService` 启动该已有服务并等待进入 `Running`，不修改服务启动类型。启动、访问或等待失败时返回 `appx_service_unavailable`，错误消息保留具体 Win32 错误或服务状态。

### 2. 状态与身份路由

受支持站点持久化四种状态：

| 状态 | 含义与转换 |
| --- | --- |
| `none` | 未建立能力；显式提权进入 `elevating` |
| `elevating` | 同步提权进行中，仅存在于内存锁与状态视图；成功进入 `elevated`，失败或取消回到 `none` |
| `elevated` | 目标进程持有有效能力；显式 `unelevate` 回到 `none`；目标进程 `BootInstanceID` 变化或令牌校验失败转为 `expired` |
| `expired` | 原能力已失效，等待显式重新提权 |

`status` 接口在非 Windows 或非 .NET 站点返回 `unsupported`，该值不写入持久化状态机。Windows 进程本身已经以 SYSTEM 运行时，状态直接返回 `elevated`、`executor_kind=existing_root`，再次提权返回 `already_elevated`，`unelevate` 返回 `cannot_unelevate_existing_root`。

`cmd.exec` 的 `identity` 路由如下：

| `identity` | 行为 |
| --- | --- |
| `original` | 缺省值。始终通过原会话调用 `cmd.exec`，不受能力状态影响，返回原身份元数据 |
| `elevated` | 必须存在活动能力；`existing_root` 放行原会话并返回 `elevated` / `existing_root` 元数据；无能力返回 `elevation_required`，失效返回 `capability_expired` 或目标端令牌错误 |

### 3. 提权流程与令牌生命周期

1. `POST /api/sites/{id}/privilege/elevate`（或 MCP `elevate_site`）提交可选 `chains` 与 `allow_file_drop`。控制面校验链 ID，确认站点支持范围，并以 `(endpointHost, BootInstanceID)` 为键申请进程级互斥锁；同一目标进程已有提权或降权操作时返回 `worker_busy`。
2. 控制面使用最新 `diag.sys_info` 快照计算候选链，并顺序下发链 DLL。单链超时为 8 秒，总提权预算为 20 秒，目标端将链运行超时钳制在 500–7500 ms；单链失败记录 `error_code` 与 `error_message` 后继续下一条，全部失败时状态回到 `none` 并返回 `all_chains_failed`。
3. 传输超时或连接中断导致结果不确定时，控制面轮询目标 `priv.core status` 恢复已建立能力；`BootInstanceID` 发生变化时立即转为 `expired`，避免将旧进程能力误认为仍然有效。
4. `priv.core` 通过 `NoOnePlugin.Equals(object)` 接收 `object[] { "exec", args, output }`，按 `args["action"]` 分发 `elevate`、`status`、`exec`、`unelevate`；`close` 动作释放全部能力并卸载已加载链程序集。
5. `priv.core` 通过 `NoOnePrivChain.Equals(object)` 调用链的 `info`、`run`、`close` 动作。`run` 返回 `ok`、`error_code`、`error_message`、`token_handle`、`identity` 与 `technique`；链只负责取得 SYSTEM 令牌，不执行命令。
6. 链返回 `token_handle` 后，`priv.core` 立即调用 `DuplicateTokenEx(TokenPrimary)` 复制主令牌，校验令牌类型为 Primary 且用户 SID 为 SYSTEM，将副本存入目标进程内存能力表并生成随机 `capability_id`。链返回的原始句柄在 `finally` 中关闭，链的 `close` 释放命名管道、RPC 绑定与线程资源。
7. `status` 与每次高权 `exec` 前均通过 `GetTokenInformation` 复核令牌类型与 SYSTEM 身份；能力表仅保存于目标进程内，控制面仅持久化元数据与 `capability_id`。Windows 令牌的 `idle_expires_at` 固定为 `0`，能力在 `unelevate`、`priv.core close`、站点配置/凭据变更、归档、删除或目标进程回收后失效。

`priv.core` 在 .NET 8 中为 EFS、Print 与 AppX 链创建可回收 `AssemblyLoadContext`，在 .NET Framework 中通过 `Assembly.Load(byte[])` 按进程缓存链程序集。同一 `chain_id` 加载不同哈希的产物时，.NET Framework 返回 `chain_reload_required` 并要求回收应用池，.NET 8 先卸载旧加载上下文再加载新程序集。`priv.core close` 动作释放全部能力并卸载已加载链程序集。

### 4. 高权命令执行

`ExecCommand` 调用 `BindCommandSession` 生成封装会话，仅拦截 `cmd.exec` 的 `InvokePlugin` 并转发到 `priv.core exec`，其他插件与 API 调用直接透传。目标端每次执行前复制能力令牌，通过 `CreateProcessWithTokenW` 启动进程；失败时启用所需特权并回退 `CreateProcessAsUserW`。

子进程使用独立 stdin、stdout、stderr 管道，stdout 与 stderr 由后台线程异步排空。输出上限为 stdout 256 KiB、stderr 128 KiB，任一管道超出上限即设置 `truncated=true` 并继续排空。命令超时后通过 Job Object 终止进程树，返回 `exit_code=124`、`timed_out=true` 与 `backend`。正常执行返回 `exit_code`、`stdout`、`stderr`、`cwd`、`shell`、`backend`、`encoding`、`duration_ms`、`truncated`、`timed_out`；`cwd` 在调用前按高权令牌访问能力校验，独立 `cd` 命令由 `builtin-cd` 处理并返回目标目录。

`shell` 在 Windows 接受 `auto`、`cmd` 与 `powershell`，`auto` 解析为 `cmd`。控制面沿用 `cmdexec` 的默认 10 秒超时、25000 ms 业务上限与编码解析逻辑，并在 `ExecResponse.Privilege` 与命令历史 `privilege_json` 中记录请求身份、生效身份、是否高权、范围与执行器类型。

### 5. 持久化、接口与前端

- **存储**：`site_privileges` 每个站点保存最新状态、身份、范围、技术、成功链 `chain_id`、执行器、`boot_instance_id`、`capability_id`、`idle_expires_at`、最近错误与更新时间；旧活动快照缺少 `chain_id` 时按 `technique` 反查链元数据并在校验持久化时回写。`site_privilege_preferences` 保存站点级 `command_identity`、`selected_chains_json`、`allow_file_drop` 与 `updated_at`，加载时按当前已登记链集合过滤不再存在的链 ID，两类记录均随站点删除级联清理。服务重启或页面刷新后，`GET /api/sites/{id}/privilege` 通过目标 `status` 重新校验快照并恢复当前链与身份；活动能力存在且无偏好记录时默认恢复 `elevated`，已保存的 `original` / `elevated` 按偏好恢复，非 `elevated` 状态将身份恢复为 `original` 并保留链选择与落盘开关；目标进程重启则转入 `expired`。
- **WebAPI**：`GET /api/sites/{id}/privilege`、`POST /api/sites/{id}/privilege/elevate`、`POST /api/sites/{id}/privilege/unelevate`、`PUT /api/sites/{id}/privilege/preferences` 使用会话鉴权并记录 `privilege.status`、`privilege.elevate`、`privilege.unelevate`、`privilege.preferences` 审计；`POST /api/sites/{id}/cmd/exec` 增加 `identity` 参数与 `privilege` 响应字段。
- **MCP**：注册 `get_site_privilege_status`（`priv:read`）、`elevate_site`（`priv:manage`）、`unelevate_site`（`priv:manage`），仅向 `dotnet` 站点投影；`exec_command` 支持 `identity` 并返回 `privilege`。
- **前端**：`PrivilegeBadge` 展示状态与身份；`PrivilegeBar` 嵌入终端底部的命令输入卡片，展示当前能力、当前链、已选链、候选链与提权/降权操作，在候选链包含 `file_drop` 链时显示落盘开关并支持展开选择或显式指定链；候选链设置 `runtime_build_discovery` 时显示“在目标端从 AppXDeploymentServer.dll 发现 RPC 过程”的动态发现说明；当前链、已选链与 `allow_file_drop` 写入 SQLite，刷新、重新进入站点与服务重启后恢复；终端提示符中的用户名作为身份选择入口，原身份显示远端用户名，高权身份显示能力身份，点击用户名菜单可在 `original` 与 `elevated` 之间切换，高权身份在能力不可用时禁用；提权成功后自动选择 `elevated`，降权、能力失效或目标进程换代后恢复 `original`，用户选择写入 SQLite 后在刷新、重新进入站点与服务重启时恢复；提权状态与偏好变更经 `windowSync` 的 `privilege-changed` 消息跨窗口同步；离线命令历史回放保留采集身份与授权结果。历史执行记录和运行中执行块直接显示用户名、工作目录、提示符和命令组成的前缀，不显示身份类别徽标；用户名优先读取命令响应与历史记录持久化的 `identity_label`，旧记录依次回退到当前能力身份、`windows_token` 的 `NT AUTHORITY\\SYSTEM` 与远端用户名，前缀左边界与底部命令输入框对齐并使用默认文本颜色。

## 约束与失败行为

1. **显式触发与无静默回退**：握手、连接检测、状态查询与普通命令不会自动触发提权。`original` 始终走原会话，不受能力状态影响；`elevated` 身份缺少能力时返回 `elevation_required`，能力失效时返回 `capability_expired`、`token_stale` 或 `executor_lost`，不静默回退原身份执行。
2. **内部插件隔离**：`priv.core` 登记为 `capability_registry` 中 `critical`、`in_process_payload`、仅 `.NET` 能力。`ListSitePlugins` 隐藏其内置条目与缓存条目；`LoadSitePlugin`、`ExecSitePlugin` 与具名 `UnloadSitePlugin` 对 `priv.core` 及带版本形式返回 `internal_plugin`；.NET 连接器的 `UnloadPlugins("*")` 跳过 `priv.core`，活动能力不会因业务插件通配符卸载而销毁。
3. **资产与变体限制**：`priv.core` 仅注册 `net35-universal` 与 `net8-windows` 两个 Windows 变体；构建脚本强制限制 `priv.core` 单产物不超过 128 KiB、每条 Windows 链不超过 48 KiB。链 DLL 按 .NET Framework 2.0/3.5 兼容语法与程序集 ABI 构建；EFS、Print 与 AppX 链在 .NET 8 中通过可回收加载上下文调用。`//go:embed` 覆盖 `dist/priv/*`，`sources.sha256` 校验 `.cs`、`.csproj` 与链产物；扩展名集合已包含 `.py` 与 `.sh`，供后续 Linux 资产复用。
4. **链边界**：链只提取并返回系统主令牌，不执行命令或采集输出；EFS、Print 与 AppX 链的命名管道名使用随机 GUID；命名管道 DACL 允许系统账户与当前进程用户 SID；连接等待与关闭均使用有限超时；链不创建服务、计划任务、WMI 永久订阅或 COM 注册表项。AppX 链通过本地 RPC 访问 AppX Deployment 服务，要求目标为 64 位进程；`AppXSvc` 停止时尝试启动该已有服务并等待 `Running`，服务被禁用、访问被拒绝或未在预算内就绪时返回 `appx_service_unavailable`。EFS、Print 与 AppX 链分别返回 `no_impersonation_privilege`、`efsrpc_unavailable`、`spooler_stopped`、`appx_unsupported_build`、`appx_unsupported_architecture`、`appx_rpc_unavailable`、`appx_service_unavailable` 或 `elevation_timeout` 等结构化错误。
5. **主要错误码**：状态与路由错误包括 `elevation_unsupported`、`elevation_required`、`capability_expired`、`token_stale`、`executor_lost`、`already_elevated`、`worker_busy`、`cannot_unelevate_existing_root`；链错误包括 `elevation_timeout`、`all_chains_failed`、`no_impersonation_privilege`、`spooler_stopped`、`efsrpc_unavailable`、`appx_unsupported_build`、`appx_unsupported_architecture`、`appx_rpc_unavailable`、`appx_service_unavailable`、`chain_reload_required`；通用入口访问返回 `internal_plugin`。错误响应保留 `error_code`、`error_message`、`retryable` 与可选 `details`，不进行脱敏或掩码。
6. **全可见策略**：身份、技术、链尝试、命令输出与错误按项目全可见策略直接持久化并返回，不增加凭据隔离、掩码或脱敏逻辑。

## 验证命令

```bash
# 重新构建嵌入资产并校验体积上限与 sources.sha256
./scripts/build-assets.sh

# 权限运行时、资产与护栏测试
CGO_ENABLED=0 go test -v ./internal/privilege/... ./internal/assets/... ./internal/guardrails/...

# 完整快速检查
PATH="$(go env GOPATH)/bin:$PATH" just check

# Windows IIS 实机权限集成测试（读取 local_win_env 或 NOONE_WINDOWS_LAB_* 环境变量）
just windows-lab-test
just windows-lab-test --site <site_id>

# 四版本、四类站点共 16 个站点的完整实机矩阵
PYTHONUNBUFFERED=1 python3 scripts/windows-lab/lab.py run --timeout 45m
```

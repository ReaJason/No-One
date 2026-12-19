# 跨平台提权运行时实施方案（Windows / Linux）

## 文档状态

- 类型：实施方案，尚未落地。
- 归属：NoOne 控制面、连接器插件体系、WebAPI 与桌面前端。
- 适用代码基线：当前 `master`。
- 维护要求：落地过程中出现契约变化时同步修订本文件；落地完成后，将生效行为迁入 `docs/subsystems/` 下的子系统参考。

## 1. 目标

为 NoOne 增加跨平台提权运行时，使站点在用户显式操作后获得高权限执行能力：

1. Windows IIS 宿主：识别 IIS、应用池与 .NET 运行时，在用户显式触发后通过链取得 SYSTEM 令牌。
2. Windows 非 IIS 的 .NET 宿主：支持被动探测与手动提权。
3. Linux 宿主：识别当前 UID、容器边界与可用提权路径，在用户显式触发后通过配置类链、CVE 链或容器逃逸链启动 root helper。
4. 提权建立与业务执行分离。提权成功后，`cmd.exec`、`fs.manager`、`sys.proc_net`、`diag.sys_info` 及声明式、流式、异步文件路径按执行器能力在高权限身份下运行；控制面业务解析器继续读取既有插件响应结构。
5. 站点只提供手动触发模式。业务操作、连接恢复、应用池回收、worker 重建和探测都不会自动触发链；只有用户或具备 `priv:manage` 的调用方显式发起提权任务时才尝试链。
6. 执行请求显式选择身份模式。高权限能力不可用、已失效或当前执行器不支持该操作时返回结构化错误，不静默回退原身份，也不在操作请求内触发链。
7. 提权链按平台、运行时档位、架构、发行版、内核、容器与前置条件拆分下发和暂存，单链失败后由控制面继续尝试后续候选链。
8. 提权状态、任务、逐链尝试、确认记录、执行身份与失败原因持久化，并在 WebAPI、MCP、前端与离线缓存中完整可见。
9. 识别共享 worker 边界。同一应用池、同一常驻进程或同一 FPM 池内的站点共享执行上下文时，提权任务串行化，worker 换代使相关站点的能力失效并同步刷新状态。

## 2. 范围与语言覆盖

| 平台 | 站点运行时 | 首版 | 后续阶段 |
| --- | --- | --- | --- |
| Windows | .NET Framework 3.5 SP1 / 4.x | 支持 | — |
| Windows | .NET 8（IIS 进程内/进程外） | 支持 | — |
| Linux | .NET 8 | 支持 | — |
| Linux | PHP 7.x / 8.x | 阶段 7 | 复用同一控制面契约、helper 与链资产 |
| Linux | Java 8 / 11 / 17 | 阶段 7 | 复用同一控制面契约、helper 与链资产 |
| Linux | Node.js 16+ | 阶段 7 | 复用同一控制面契约、helper 与链资产 |
| Windows / Linux | Classic ASP、其他未列出的运行时 | 不支持 | 不在计划内 |

不支持的含义：控制面状态为 `unsupported` 或 `no_privilege`，操作按站点原身份执行，显式提权请求返回 `elevation_unsupported` 或 `no_privilege`，不进行链尝试。

## 3. 平台模型

### 3.1 运行时能力与控制面元数据

目标端生成并持有进程内运行时对象 `RuntimeCapability`。令牌句柄、helper socket、认证 token 属于目标进程或 worker 内对象，在进程重启、应用池回收或 helper 退出后失效。控制面持久层只保存能力引用与可见元数据 `CapabilityMetadata`，实时有效性由目标端 `status` 校验。

```go
type RuntimeCapability struct { // 仅存在于目标端
    Kind         string // windows_token | linux_helper | linux_shell | existing_root
    Handle       string // Windows 主令牌句柄
    HelperSocket string // Linux helper 抽象 socket
    AuthToken    string // Linux helper 会话认证 token
    Identity     string
    Scope        string // process | container | host
    Technique    string
    ExpiresAt    int64
    IdleExpiresAt int64
}

type WorkerRef struct {
    ScopeKey string `json:"scope_key"` // 共享执行上下文标识
    Epoch    string `json:"epoch"`     // 上下文换代标识
    Kind     string `json:"kind"`      // iis_app_pool | process | php_fpm_pool | jvm | node_process
    AppPool  string `json:"app_pool"`
    PID      int    `json:"pid"`
    UID      int    `json:"uid"`
}

type CapabilityMetadata struct {
    CapabilityID    string          `json:"capability_id"` // 目标端不透明引用
    Generation      string          `json:"generation"`
    Kind            string          `json:"kind"`
    Identity        string          `json:"identity"`
    Scope           string          `json:"scope"`
    Technique       string          `json:"technique"`
    ExecutorKind    string          `json:"executor_kind"`
    CapabilityMatrix map[string]bool `json:"capability_matrix"`
    ExpiresAt       int64           `json:"expires_at"`
    IdleExpiresAt   int64           `json:"idle_expires_at"`
    Worker          WorkerRef       `json:"worker"`
}
```

`Scope` 区分 Linux 容器 root 与宿主 root：

- `process`：Windows 进程内令牌模拟，执行范围为站点所在进程。
- `container`：容器命名空间内 root，文件与进程可见范围受容器限制。
- `host`：容器外或宿主 root。

`RuntimeCapability` 仅由目标端维护；`CapabilityMetadata` 可由目标端 `status` 更新并持久化到控制面。身份、技术、范围、错误与路径遵循项目全可见策略，明文存储和展示。

### 3.2 执行器与操作能力矩阵

控制面通过 `priv.core` 的 `exec` 动作执行操作，不直接接触执行器内部句柄。目标端执行器实现统一接口，内部处理平台差异，并把结果转换为既有插件输出字段。

```go
type Executor interface {
    Status(ctx context.Context) (ExecutorStatus, error)
    Invoke(ctx context.Context, req OperationRequest) (map[string]any, error)
    Close(ctx context.Context) error
}
```

操作组：

| 操作组 | 覆盖路径 |
| --- | --- |
| `command` | `cmd.exec` 的原始 stdout/stderr 字节与退出码 |
| `fs.unary` | `fs.manager` 的列目录、stat、读、写、删除、重命名、创建目录、哈希等单次操作 |
| `fs.declarative` | `fs.stat_read` 等声明式 API 的高权等价实现 |
| `fs.stream` | `fs.upload`、`fs.download` 的分块、临时分片、校验、断点续传与原子替换 |
| `proc.list` | `sys.proc_net` 的进程列表及 `wp` 五列格式 |
| `proc.net` | `sys.proc_net` 的网络连接、压缩字段与受限告警 |
| `diag.sys_info` | `diag.sys_info` 完整快照结构与校验字段 |
| `log.tail` | `log.tail` 的高权读取与流式跟随 |

执行器实现：

| 执行器 | 平台 | 工作方式 |
| --- | --- | --- |
| `WindowsTokenExecutor` | Windows | 在线程模拟上下文中加载已暂存的子插件，按插件 ABI 执行 |
| `ExistingRootExecutor` | Linux | 站点进程已是 root，沿用现有进程内插件路径执行 |
| `LinuxHelperExecutor` | Linux | 通过 Unix socket 连接 root helper，helper 返回与插件一致的结果字段 |
| `LinuxShellExecutor` | Linux | root shell 通道，仅支持 `command`；其余操作组返回 `executor_limited` |

不存在自动回退或静默切换身份。执行请求携带身份模式：

| 身份模式 | 路由行为 |
| --- | --- |
| `current` | 站点存在实时有效的高权限能力时按该能力执行；不存在能力时按原身份执行；状态显示已提权但目标校验失效时返回 `capability_expired` |
| `original` | 始终按站点原身份执行，即使当前存在高权限能力 |
| `elevated` | 需要实时高权限能力以及执行器支持对应操作组；缺少能力返回 `elevation_required`，能力失效返回 `capability_expired`，操作组不支持返回 `executor_limited`。该模式不触发链 |

控制面插件元数据声明插件支持的操作组，不声明“优先提权”。`diag.sys_info` 支持 `diag.sys_info` 操作组，视图默认以 `original` 身份采集；`cmd.exec`、`fs.manager`、`sys.proc_net` 支持对应操作组；普通插件声明空支持集。护栏测试 `TestBuiltinPluginsDeclarePrivilegeSupport` 要求每个内置插件有显式条目。

### 3.3 链

提权链为独立资产，不注册为内置业务插件，使用统一 ABI：

```csharp
public override bool Equals(object obj)
{
    object[] ctx = obj as object[];
    if (ctx == null) return false;
    string action = ctx[0] as string;
    if (action == "info" && ctx.Length >= 2) { ctx[1] = Info(); return true; }
    if (action == "run" && ctx.Length >= 3)
    {
        Dictionary<string, object> args = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> output = ctx[2] as Dictionary<string, object>;
        return Run(args, output);
    }
    if (action == "close") { Cleanup(); return true; }
    return false;
}
```

`info` 输出包含：

```json
{
  "id": "priv.chain.efs",
  "display_name": "EfsPotato",
  "technique": "EfsPotato",
  "platform": "windows",
  "runtime_variant": "net35",
  "risk_class": "standard",
  "fileless": true,
  "requires": ["efsrpc"],
  "arch": ["x86", "x64"],
  "distros": [],
  "kernel_min": "",
  "kernel_max": "",
  "container": "any",
  "min_build": 6002,
  "max_build": 19041,
  "priority": 80
}
```

`risk_class` 取值：

| 值 | 含义 | 确认要求 |
| --- | --- | --- |
| `standard` | 不落地文件的标准提权链 | 显式提权任务即可执行 |
| `file_drop` | 需要写入临时文件或可写目录 | 首次尝试前逐链确认 |
| `cve` | 内核或用户态漏洞利用 | 首次尝试前逐链确认，默认偏好关闭 |
| `container_escape` | 跨容器边界进入宿主范围 | 首次尝试前逐链确认，默认偏好关闭 |

`run` 输出将运行时对象交给 `priv.core` 消费；`priv.core` 不把句柄、socket 或认证 token 返回控制面：

```json
{
  "ok": "1",
  "runtime_capability": {
    "kind": "windows_token",
    "handle": "1234",
    "identity": "NT AUTHORITY\\SYSTEM",
    "scope": "host",
    "technique": "EfsPotato"
  },
  "duration_ms": 1200,
  "log": ""
}
```

失败输出：

```json
{
  "ok": "0",
  "error_code": "efsrpc_unavailable",
  "error_message": "EfsRpcOpenFileRaw returned RPC_S_SERVER_UNAVAILABLE",
  "duration_ms": 15
}
```

链资产按平台分为：

- Windows：.NET 程序集，按运行时档位编译 `net35` 与 `net8` 资产，由 `priv.core` 对应档位加载。
- Linux：Python 3 脚本、POSIX shell 脚本与可选静态 ELF helper；CVE 链依赖的 ELF 利用代码按架构和 libc 选择，作为链资产资源随资产摘要管理。

## 4. 总体架构

```text
控制面（Go）
  ├─ 站点接入 / 握手 / 诊断 / 站点生命周期
  ├─ internal/privilege
  │    ├─ types.go          能力元数据、身份模式、操作能力
  │    ├─ detect.go         宿主与平台识别结果映射
  │    ├─ state.go          状态机与持久化映射
  │    ├─ chains.go         候选裁剪、排序与偏好
  │    ├─ jobs.go           手动提权任务、确认、退避、预算
  │    ├─ worker_scope.go   共享 worker 标识、锁与失效传播
  │    ├─ routing.go        身份路由、错误与能力矩阵
  │    ├─ session.go        EndpointSession 包装与流/声明式拦截
  │    └─ errors.go         错误码与结构化错误
  ├─ internal/assets/privassets.go   链与 helper 资产注册、变体选择
  ├─ webapi / mcpserver
  └─ frontend

目标端
  Windows IIS / .NET
    └─ priv.core（net35-universal / net8-windows）
         ├─ 被动/主动探测、资产暂存、单链尝试、状态校验
         ├─ WindowsTokenExecutor
         └─ ChildPluginHost（通过统一暂存区加载子插件）

  Linux .NET
    └─ priv.core（net8-linux）
         ├─ 探测、资产暂存、单链尝试、状态校验
         ├─ ExistingRootExecutor / LinuxHelperExecutor
         └─ Linux helper（Python 3 / POSIX sh，按能力矩阵协商）

  Linux PHP / Java / Node（阶段 7）
    └─ priv.core.<runtime>
         └─ 同一探测、资产暂存、链与 helper 协议
```

控制面不直接访问目标端 Unix socket。Linux helper 由目标端 `priv.core` 启动和连接，`priv.core` 将 helper 结果转换为既有插件输出契约后经 NNEP 返回。

## 5. 目标端设计

### 5.1 priv.core 插件

| 属性 | Windows | Linux |
| --- | --- | --- |
| 插件 ID | `priv.core` | `priv.core` |
| 变体 | `net35-universal`、`net8-windows` | `net8-linux` |
| 入口 | `NoOnePlugin` | `NoOnePlugin` |
| 连接器 ABI | 现有 `exec` 动作 | 现有 `exec` 动作 |
| 插件属性 | 内部插件，禁止通用插件管理接口操作 | 内部插件，禁止通用插件管理接口操作 |

`priv.core` 的动作：

| 动作 | 输入 | 输出 |
| --- | --- | --- |
| `probe` | `mode: passive \| active` | 平台、宿主、worker、身份、权限、候选链、能力矩阵 |
| `stage` | 资产列表（kind、id、version、variant、entry、sha256、size、payload） | 每个资产的暂存状态与缓存统计 |
| `elevate` | `attempt_id`、`job_id`、单条 `chain_id`、`chain_sha256`、`params`、`timeout_ms` | 单链尝试结果与 `CapabilityMetadata` |
| `status` | `capability_id` 或空 | 实时能力状态、过期/失效原因、worker 信息、能力矩阵 |
| `exec` | `capability_id`、目标操作与参数、`timeout_ms` | 既有插件结果字段与本次执行元数据 |
| `unelevate` | 无 | 令牌/helper 清理结果 |

`stage` 输入示例：

```json
{
  "op": "stage",
  "assets": [
    {
      "kind": "chain",
      "id": "priv.chain.efs",
      "version": "1",
      "variant": "net35",
      "entry": "NoOnePlugin",
      "sha256": "<hex>",
      "size": 18240,
      "payload": "<bytes>"
    },
    {
      "kind": "plugin",
      "id": "cmd.exec",
      "version": "1.0.0",
      "variant": "net35-universal",
      "entry": "NoOnePlugin",
      "sha256": "<hex>",
      "size": 24576,
      "payload": "<bytes>"
    }
  ]
}
```

资产通过现有插件载荷传输与分片通道传送，不放入 `elevate` 或 `exec` 的参数中。`stage` 按批接收分片：控制面为每个资产生成 `upload_id`，按偏移发送分片，单批载荷与消息转换后不超过现有 1 MiB 帧上限，单批超时 10 秒；目标端组装后按 `size` 与 `sha256` 校验，以 `(worker_epoch, sha256)` 暂存，全部分片完成后该项返回 `present`，重复暂存直接命中。下文示例中的 `payload` 表示单批分片载荷，完整资产由多个批次组装。当站点流量配置无法承载资产载荷时返回 `payload_transport_unsupported`，控制面在任务启动前暴露该错误。

`elevate` 输入示例：

```json
{
  "op": "elevate",
  "attempt_id": "att-01",
  "job_id": "job-01",
  "chain_id": "priv.chain.efs",
  "chain_sha256": "<hex>",
  "params": {"timeout_ms": 8000},
  "timeout_ms": 8000
}
```

`elevate` 输出示例：

```json
{
  "ok": true,
  "attempt_id": "att-01",
  "capability": {
    "capability_id": "cap-01",
    "generation": "cap-01",
    "kind": "windows_token",
    "identity": "NT AUTHORITY\\SYSTEM",
    "scope": "host",
    "technique": "EfsPotato",
    "executor_kind": "windows_token",
    "capability_matrix": {
      "command": true,
      "fs.unary": true,
      "fs.stream": true,
      "proc.list": true,
      "proc.net": true,
      "diag.sys_info": true
    },
    "expires_at": 0,
    "idle_expires_at": 0,
    "worker": {
      "scope_key": "iis:DefaultAppPool:win2019:pid-4820-start",
      "epoch": "4820:1749720000",
      "kind": "iis_app_pool",
      "app_pool": "DefaultAppPool",
      "pid": 4820,
      "uid": 0
    }
  },
  "duration_ms": 1200,
  "log": ""
}
```

`elevate` 每次只尝试一条链，链选择、总预算、确认暂停与进度由控制面任务 `jobs.go` 编排。目标端以 `attempt_id` 保证重试幂等：同一 `attempt_id` 已成功完成时返回原结果；已存在活跃能力时返回 `already_elevated`。目标端对单链执行施加 `timeout_ms`，超时后清理链产生的临时资源并返回结构化错误。

`exec` 请求中的目标操作用插件 ID、版本、摘要与参数描述，目标端根据执行器决定调用已暂存子插件还是 helper 原语：

```json
{
  "op": "exec",
  "capability_id": "cap-01",
  "operation": {
    "kind": "plugin",
    "plugin_id": "cmd.exec",
    "plugin_ver": "1.0.0",
    "variant": "net35-universal",
    "entry": "NoOnePlugin",
    "sha256": "<hex>",
    "action": "exec"
  },
  "args": {"cmd": "<bytes>", "timeout_ms": "10000"},
  "timeout_ms": 14000
}
```

`exec` 成功时返回 `plugin_result` 字段，字段名与现有 `plugin_exec` 响应一致，控制面 `cmdexec`、`fsmanager`、`procnet`、`diag` 继续使用现有解析器。失败返回 `capability_expired`、`token_stale`、`executor_lost`、`executor_limited`、`asset_not_staged` 或 `child_plugin_error`，不返回链尝试结果。`exec` 对修改型操作不做自动重试；网络失败后由调用方决定是否重新执行。

`status` 输入 `{"op":"status","capability_id":"cap-01"}`，返回能力是否有效、失效原因、过期时间、剩余空闲时间、worker 与能力矩阵。`status` 为只读操作，不发起主动系统探测，不触发链。

### 5.2 探测

探测分为被动模式与主动模式。被动模式只读取当前进程、令牌、文件系统元数据和本地服务状态，不发起网络 RPC、DCOM 激活、`sudo` 试运行或漏洞验证；主动模式执行候选链前置检查，会产生目标系统审计事件。

Windows 探针：

| 模式 | 字段 | 来源 |
| --- | --- | --- |
| 被动 | 身份 | `OpenProcessToken`、`TokenUser`、`LookupAccountSid` |
| 被动 | 令牌权限与完整性 | `GetTokenInformation(TokenPrivileges/TokenIntegrityLevel)` |
| 被动 | 宿主与应用池 | `APP_POOL_ID`、`APP_POOL_CONFIG`、进程名、`HKLM\SOFTWARE\Microsoft\InetStp` |
| 被动 | 运行时与架构 | CLR/CoreCLR 版本、`IntPtr.Size`、`IsWow64Process` |
| 被动 | OS | `RtlGetVersion` 或 `Environment.OSVersion` 与注册表 `CurrentBuildNumber` |
| 被动 | worker 标识 | 进程启动时间、PID、应用池名、宿主名 |
| 被动 | Spooler 服务状态 | `OpenSCManager` + `QueryServiceStatus`（本地 SCM 查询） |
| 被动 | 可写临时目录 | `%TEMP%`、`C:\Windows\Temp` 的访问检查 |
| 被动 | 容器标识 | 注册表或 `DOTNET_RUNNING_IN_CONTAINER` |
| 主动 | EFSRPC 可用性 | 轻量 `EfsRpcOpenFileRaw` 调用 |
| 主动 | DCOM 激活 | `CoInitializeEx` + `CoCreateInstance` 测试 |
| 主动 | Spooler 管道可用性 | 本地命名管道/打印 RPC 检查 |
| 主动 | 文件落地链可写性 | 临时目录实际写入并立即删除验证 |

Linux 探针：

| 模式 | 字段 | 来源 |
| --- | --- | --- |
| 被动 | 身份 | `/proc/self/status` 的 `Uid`/`Gid`，`id -u` 辅助核对 |
| 被动 | 能力 | `/proc/self/status` 的 `CapEff`/`CapPrm`，文件 capabilities 读取 |
| 被动 | 宿主与容器 | `container` 环境变量、`/proc/1/cgroup`、`/.dockerenv`、`/run/.containerenv` |
| 被动 | 发行版与内核 | `/etc/os-release`、`uname -r` |
| 被动 | worker 标识 | 进程启动时间、PID、UID、应用池/服务名或宿主适配器提供的共享上下文标识 |
| 被动 | Docker socket | `/var/run/docker.sock` 存在性与权限位 |
| 被动 | cron/systemd 目标 | 可写脚本路径与权限位 |
| 被动 | 候选前置版本 | `pkexec`、sudo、内核、glibc 版本文件读取 |
| 主动 | sudo 可用性 | `sudo -n true` 与 `sudo -l` |
| 主动 | SUID/capability 可利用性 | 候选二进制执行验证与 GTFOBins 行为检查 |
| 主动 | CVE 前置验证 | 受控版本/内核探测，不执行利用代码 |
| 主动 | SUID 扫描 | 常见目录的可利用权限扫描 |

被动探测把依赖主动检查的候选标记为 `availability: "unverified"`；显式主动探测更新为 `available` 或 `unavailable` 并给出原因。提权任务在真正尝试链时仍校验前置条件，探测结果只用于排序与展示。

探测输出包含 `worker`：

```json
{
  "ok": true,
  "mode": "passive",
  "worker": {
    "scope_key": "iis:DefaultAppPool:win2019:pid-4820-start",
    "epoch": "4820:1749720000",
    "kind": "iis_app_pool",
    "app_pool": "DefaultAppPool",
    "pid": 4820,
    "uid": 0
  },
  "host": {
    "platform": "windows",
    "host_kind": "iis",
    "container_runtime": "none",
    "os": {"caption": "Windows Server 2019", "build": 17763},
    "arch": "x64"
  },
  "identity": {
    "user": "IIS APPPOOL\\DefaultAppPool",
    "privileges": ["SeImpersonatePrivilege"],
    "integrity": "Medium"
  },
  "candidates": [
    {
      "id": "priv.chain.efs",
      "display_name": "EfsPotato",
      "technique": "EfsPotato",
      "risk_class": "standard",
      "fileless": true,
      "priority": 80,
      "sha256": "<hex>",
      "availability": "unverified",
      "unavailable_reason": ""
    }
  ],
  "capability_matrix": {"command": true, "fs.unary": true, "fs.stream": true, "proc.list": true, "proc.net": true, "diag.sys_info": true}
}
```

`host_kind` 表示宿主进程模型，取值为 `iis`、`standalone`、`php_fpm`、`jvm`、`node_process`；`container_runtime` 独立取值为 `none`、`docker`、`containerd`、`other`。宿主类型与当前身份在界面中分开显示。

### 5.3 WindowsTokenExecutor

1. 链在 `priv.core` 内返回 `RuntimeCapability`。
2. `priv.core` 立即 `DuplicateTokenEx(TokenPrimary)` 复制主令牌。
3. 调用链 `close` 释放链持有的句柄。
4. 子插件执行入口通过 `WindowsIdentity.RunImpersonated` 或固定模拟线程包裹整个调用链；异步续体、线程池回调和日志回调都在模拟上下文内执行，禁止跨越 `await` 后丢失线程令牌。
5. 子进程需要 SYSTEM 令牌时使用 `CreateProcessAsUser` 或 `CreateProcessWithTokenW` 并校验所需特权；实现与测试覆盖进程令牌继承行为。
6. 每次执行前调用 `GetTokenInformation` 与 `OpenProcessToken` 校验令牌有效性；失效返回 `token_stale`。
7. `unelevate`、`executor_lost` 或 worker 回收时关闭主令牌并释放子插件引用。

限制：

- 模拟是线程级状态，同一进程内多个站点共享 worker 时提权任务由控制面按 worker 串行化；不同站点的执行上下文使用各自的 `priv.core` 状态。
- 应用池回收后目标端状态与令牌消失；worker epoch 变化后控制面将状态标记为 `expired`，等待用户显式重新提权。
- 32 位应用池使用 x86 链资产与 P/Invoke 布局。

### 5.4 LinuxHelperExecutor

#### 启动

1. 链在 root 上下文中生成 32 字节随机认证 token 与抽象 socket 名 `\0nnep-<hex>`。
2. 链通过 `memfd_create` + `fexecve` 启动 helper；内核不支持时回退 `/dev/shm/nnep-<random>`，启动后删除文件。
3. helper 监听抽象 Unix socket，`setsid` 脱离父进程。
4. 链把 `RuntimeCapability` 返回给 `priv.core`；`priv.core` 保存认证 token 与 socket，控制面只接收 `CapabilityMetadata`。
5. helper 空闲 300 秒退出；`unelevate`、站点归档、会话关闭或能力失效时发送 `cleanup` 并等待退出确认。

#### 协议

长度前缀 4 字节大端 + UTF-8 JSON，二进制字段使用显式 base64 编码字段名（如 `stdout_b64`、`content_b64`），单条消息与分块大小保证转换后不超过现有 NNEP 1 MiB 帧上限：

```json
请求: {"op": "fs.read", "auth": "<token>", "args": {"path": "/etc/shadow", "offset": 0, "length": 262144}}
响应: {"ok": true, "data": {"content_b64": "...", "offset": 0, "next_offset": 4096, "eof": true, "size": 4096, "sha256": "<hex>"}, "error": ""}
```

helper 返回的 `data` 字段使用与现有插件相同的 JSON 字段名；控制面业务解析器读取既有插件输出。helper 必须逐项覆盖以下语义：

| 操作组 | 输入语义 | 输出契约与要求 |
| --- | --- | --- |
| `command` | `cmd`、`cwd`、`shell`、`encoding`、`timeout_ms` | `exit_code`、`stdout_b64`、`stderr_b64`、`duration_ms`、`truncated`、`timed_out`；控制面按既有 `DecodeOutput` 解码 |
| `fs.unary` | 与 `fs.manager` 现有单次动作一致：stat、list、read、write、delete、mkdir、rename、copy、hash 等 | 字段名、分页、排序、权限位、mtime、符号链接解析与错误码与现有插件一致；分块读取包含 `offset`、`next_offset`、`eof`、`size`、`sha256` |
| `fs.declarative` | `fs.stat_read` 的路径、偏移、长度、编码与哈希参数 | 输出与声明式 API 契约一致；切片、越界、编码错误与 `allowed_roots` 拒绝语义与现有路径一致 |
| `fs.stream` | `init`、分块 `write/read`、`finalize`、`abort`；含总大小、偏移、`sha256`、覆盖标志、临时分片路径与断点位置 | 临时分片位于目标目录的 `allowed_roots` 内；`finalize` 前校验完整性与大小，原子替换目标；`abort` 清理分片；能力失效时返回 `capability_expired`/`executor_lost`，不切换身份 |
| `proc.list` | 无 | `wp` 五列格式与字段类型与 `sys.proc_net` 解析器一致 |
| `proc.net` | 无 | 网络连接字段、压缩标志与 `z` 数据、告警字段与现有插件一致；二进制字段使用 base64 |
| `diag.sys_info` | 与现有诊断插件参数一致 | 输出字段完整通过 `diag.ParseAndValidateSysInfo` 校验；不得缺少平台字段 |
| `log.tail` | 路径、偏移、限制、跟随模式 | 与既有流式/声明式接口字段一致，越出 `allowed_roots` 时拒绝 |

helper 在启动握手时返回能力协商结果 `capabilities`（包含 `command`、`fs.unary`、`fs.declarative`、`fs.stream`、`proc.list`、`proc.net`、`diag.sys_info`、`log.tail`、`binary_base64`）。缺少 `binary_base64` 的 helper 不接受二进制内容操作；`POSIX sh` helper 仅开放 `command`，其余操作组在 `CapabilityMatrix` 中标记为 `false`，控制面执行请求返回 `executor_limited`。

`LinuxShellExecutor` 只实现 `command`；`fs`、`proc`、`diag` 操作组返回 `executor_limited`，界面与 API 按操作展示限制，不把站点级 `elevated=true` 当作全部操作可用。

容器逃逸链的 `scope=host` 结果需要额外传输设计。helper 或宿主侧执行通道必须通过继承的 socketpair、可达中继或链声明的受控通道与 `priv.core` 保持连接；链元数据包含 `transport` 字段，缺少可用通道的逃逸链标记为 `transport_unavailable`，不允许假定容器网络命名空间可以访问宿主抽象 socket。

#### 认证与隔离

- helper 只接受携带正确 token 的连接；token 在一次 helper 会话内有效，helper 重启后由新的提权任务生成。
- 使用 `SO_PEERCRED` 校验连接进程 UID 与站点进程 UID 一致。
- helper 不监听 TCP 端口。
- helper 的每个文件操作接收站点 `allowed_roots` 并在服务端解析真实路径、符号链接与临时分片路径，拒绝越界路径；root 权限不绕过控制面白名单。
- 能力过期、空闲退出或 worker 失效后，控制面状态更新为 `expired`，后续操作返回 `capability_expired` 或 `executor_lost`。

#### helper 形态

| 形态 | 条件 | 能力 |
| --- | --- | --- |
| Python 3 helper | `python3` 存在且支持所需模块 | 完整 `command`、`fs`、`proc`、`diag`、`log` 与流式语义 |
| POSIX sh helper | 无 Python 3 | `command`；其余操作组标记为不支持并返回 `executor_limited` |
| 静态 ELF helper | 后续可选 | 不依赖解释器，按 amd64/arm64 分发，必须通过同一契约测试 |

### 5.5 ChildPluginHost（Windows）

- 子插件资产由 `stage` 动作进入目标端统一暂存区，以 `(worker_epoch, plugin_id, version, sha256)` 为键，按 LRU 限制总量与条目数；`priv.core` 不再维护与连接器 `InstanceCache` 重复的载荷缓存。
- `ChildPluginHost` 只负责从统一暂存区解析摘要、校验字节并把插件加载到运行时程序集注册表，按 `(worker_epoch, plugin_id, version, sha256)` 去重加载。
- .NET Framework 使用 `Assembly.Load(byte[])`，已加载程序集无法卸载；同一 worker epoch 内同一摘要只加载一次，插件升级产生新摘要后旧程序集保留到应用池回收，控制面通过版本与摘要校验避免调用旧程序集，并限制单 worker 内升级次数。
- .NET 8 使用 collectible `AssemblyLoadContext`，在资产淘汰、`unelevate` 或 worker 销毁时解除引用并尝试卸载。
- 通过现有 `Equals(["exec", args, out])` ABI 调用子插件；子插件异常映射为 `child_plugin_error`，不影响令牌状态。
- 执行前校验目标资产已暂存；缺失时返回 `asset_not_staged`，控制面重新暂存后仅对只读操作自动重试一次，修改型操作由调用方决定是否重试。

### 5.6 ExistingRootExecutor（Linux）

站点进程被动探测到 `euid=0` 时：

- 状态直接为 `elevated`，`technique=existing_root`，`executor_kind=existing_root`，`scope` 由容器探测结果决定为 `container` 或 `host`。
- 不启动 helper，不尝试链，不显示“提权”按钮；操作沿用站点进程现有插件路径执行，元数据标注当前 root 身份。
- 不提供 `unelevate`；`existing_root` 不能通过接口降权，worker epoch 变化后重新探测。

## 6. 提权链与资产

### 6.1 Windows 链

| 链 ID | 技术 | 适用 build | 前置 | 文件落地 | 风险类别 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| `priv.chain.debug` | SeDebug 令牌窃取 | 2600+ | `SeDebugPrivilege` | 无 | `standard` | 100 |
| `priv.chain.efs` | EfsPotato | 6002–19041 | EFSRPC | 无 | `standard` | 80 |
| `priv.chain.sweet` | SweetPotato（DCOM 组合） | 6002–19041 | Spooler/EFSRPC/DCOM | 无 | `standard` | 70 |
| `priv.chain.bad` | BadPotato | 10240–22000 | DCOM + 本地回环 | 无 | `standard` | 60 |
| `priv.chain.print` | PrintSpoofer | 9200–26100 | Spooler | 无 | `standard` | 50 |
| `priv.chain.god` | GodPotato | 9200–26100 | DCOM + EFS + 可写临时目录 | 临时文件 | `file_drop` | 40 |
| `priv.chain.legacy` | JuicyPotato | 6002–17763 | DCOM + 本地 COM 服务器 | 无 | `standard` | 10 |

参数约定参考 Godzilla 的独立插件模型：

- `priv.chain.efs`：`pipe_name`、`exploit_method`、`timeout_ms`。
- `priv.chain.sweet`：`clsid`、`timeout_ms`。
- `priv.chain.bad`：`clsid`、`timeout_ms`。
- 其余链使用 `timeout_ms` 与自动探测得到的构建参数。

链实现要求：

- 单文件、零外部依赖、P/Invoke 自包含。
- 不加载第三方程序集，避免 AMSI 程序集扫描。
- 临时文件使用随机名并在 `finally` 删除。
- 命名管道随机化，安全描述符限制为 SYSTEM 与当前进程身份。
- 不在链内创建服务、计划任务、WMI 永久订阅或 COM 注册表项。

### 6.2 Linux 链

#### 配置类

| 链 ID | 技术 | 前置 | 文件落地 | 风险类别 | 优先级 |
| --- | --- | --- | --- | --- | --- |
| `priv.linux.sudo` | sudo NOPASSWD | `sudo -n true` 成功 | 无 | `standard` | 90 |
| `priv.linux.suid` | SUID/GTFOBins | 可利用的 SUID 二进制 | 无 | `standard` | 80 |
| `priv.linux.cap` | capabilities | 有效 capability | 无 | `standard` | 70 |
| `priv.linux.docker` | Docker socket | `/var/run/docker.sock` 可写 | 无 | `standard` | 60 |
| `priv.linux.cron` | 可写 cron/systemd 脚本 | root 执行的脚本可写 | 临时文件 | `file_drop` | 50 |

#### CVE 类

| 链 ID | CVE | 前置 | 风险类别 | 优先级 |
| --- | --- | --- | --- | --- |
| `priv.linux.pkexec` | CVE-2021-4034 | `pkexec` 存在且版本受影响 | `cve` | 40 |
| `priv.linux.sudo_cve` | CVE-2021-3156 | sudo 版本受影响 | `cve` | 35 |
| `priv.linux.dirtypipe` | CVE-2022-0847 | 内核 5.8–5.16 未打补丁 | `cve` | 30 |
| `priv.linux.overlayfs` | CVE-2021-3493 / CVE-2023-0386 | 内核受影响且允许用户命名空间 | `cve` | 25 |
| `priv.linux.glibc` | CVE-2023-4911 | glibc 受影响 | `cve` | 20 |
| `priv.linux.nftables` | CVE-2023-32233 | 内核受影响 | `cve` | 15 |

#### 容器逃逸

| 链 ID | 技术 | 前置 | 风险类别 | 优先级 |
| --- | --- | --- | --- | --- |
| `priv.linux.cgroup` | cgroup release_agent | privileged + cgroup v1 | `container_escape` | 40 |
| `priv.linux.hostmount` | hostPath 逃逸 | 挂载 `/proc` 或 `/sys` | `container_escape` | 30 |
| `priv.linux.runc` | runc CVE | runc 版本受影响 | `container_escape` | 10 |

容器逃逸链默认偏好关闭，需用户在偏好中显式允许并在任务中逐链确认。成功时 `scope=host`，且必须满足 §5.4 的传输通道要求。

#### Linux 链资产形式

- 每条链一个 Python 3 脚本或 POSIX sh 脚本，附元数据头：

```python
# noone-chain
# id: priv.linux.sudo
# display_name: sudo NOPASSWD
# technique: sudo_nopasswd
# platform: linux
# runtime_variant: python3
# risk_class: standard
# requires: sudo
# fileless: true
# priority: 90
# transport: local
# distros: debian,ubuntu,rhel,centos,fedora
# kernel_min:
# kernel_max:
```

- `priv.core` 解析元数据，按 `probe`、单链 `elevate` 与 `close` 调用链脚本。
- `elevate` 成功时启动 helper 并输出 `runtime_capability`；helper 脚本与链资产一起暂存。
- CVE 链需要的 ELF 载荷按 `arch` 与 `libc` 选择，作为链目录资源记录摘要；缺失时候选标记 `unavailable`，原因写入 `unavailable_reason`。

### 6.3 链选择与偏好

控制面候选裁剪流程：

1. 按 `platform`、`runtime_variant`、`arch`、`distros`、`kernel_min/max`、`container` 过滤。
2. 按 `requires` 与被动/主动探测结果筛选；被动结果为 `unverified` 的候选保留并标记待验证。
3. 应用站点偏好：`allow_fileless_only` 排除 `fileless=false` 的链；`allow_cve_chains` 默认 `false`，排除 `risk_class=cve`；`allow_container_escape` 默认 `false`，排除 `risk_class=container_escape`。
4. 排序分为两段：先排 `risk_class=standard` 的链，按 `priority` 降序、`id` 升序；再排危险链，按 `priority` 降序、`id` 升序。安全链始终先于需要确认的危险链尝试。
5. 最多保留 4 条候选，单链超时 8 秒，链执行总预算 20 秒。
6. 同一 `probe`、偏好与资产版本产生确定性的候选序列。

候选元数据包含 `id`、`display_name`、`technique`、`risk_class`、`fileless`、`priority`、`sha256`、`availability`、`unavailable_reason`，界面与 MCP 直接展示这些字段。

### 6.4 兼容矩阵

Windows：

| OS | build | 默认候选 |
| --- | --- | --- |
| Server 2008 / 2008 R2 / Win7 | 6002–7601 | efs、sweet、legacy、debug |
| Server 2012 / 2012 R2 / Win8.1 | 9200–9600 | print、efs、sweet、legacy |
| Server 2016 / Win10 1607–1803 | 14393–17134 | print、efs、bad、sweet |
| Server 2019 / Win10 1809+ / Win11 | 17763+ | print、god、bad、efs |
| Server 2022 / 2025 | 20348+ | print、god、bad |

Linux：

| 发行版 | 默认候选 |
| --- | --- |
| Ubuntu / Debian | sudo、suid、cap、pkexec、glibc、dirtypipe |
| RHEL / CentOS / Fedora | sudo、suid、cap、pkexec、dirtypipe |
| Alpine | suid、cap、docker、dirtypipe |
| 任意容器 root | `existing_root`（直接为 `elevated`，不进入链候选） |
| privileged 容器 | cgroup、hostmount（需显式偏好与确认） |

实际候选以 `probe`、偏好与资产版本为准。矩阵定义偏好过滤前的平台候选范围与默认顺序；CVE 与容器逃逸链默认偏好关闭。

## 7. 控制面设计

### 7.1 新增包与状态模型

```text
internal/privilege/
  types.go           CapabilityMetadata、WorkerRef、IdentityMode、Operation、Job、Attempt
  detect.go          探测结果映射、平台与宿主规范化
  state.go           站点状态机、持久化字段换算
  chains.go          候选过滤、偏好、确定性排序
  jobs.go            手动提权任务、逐链执行、确认暂停、取消、退避、预算
  worker_scope.go    共享 worker 域键、锁、世代失效传播
  routing.go         身份路由、执行器能力矩阵、错误封装
  session.go         EndpointSession 包装、声明式/流式/异步任务路由
  errors.go          错误码与结构化错误
internal/assets/
  privassets.go      链与 helper 资产注册、摘要和变体选择
internal/app/
  privilege.go       应用层提权用例入口，供 WebAPI 与 MCP 共用
```

站点状态取值：

```text
unknown
probing
unsupported
probe_failed
no_privilege
elevatable
elevating
awaiting_confirmation
elevated
expired
```

运行模式固定为 `trigger_mode = manual`，数据库表带约束 `CHECK (trigger_mode = 'manual')`，WebAPI 与 MCP 只读返回该字段。业务操作、重连、探测、降权与 worker 回收均不创建提权任务，只有显式提权接口创建任务。任务状态独立存储于 `site_privilege_jobs`，尝试记录存储于 `site_privilege_attempts`，危险链确认存储于 `site_privilege_confirmations`。

### 7.2 身份路由与执行边界

所有业务客户端通过实现了 `session.EndpointSession` 的会话包装器访问目标端。包装器拦截 `InvokePlugin`、`CallAPI`、`OpenStream`、`PluginLoad`、`PluginUnload` 与流帧，把操作交给 `internal/privilege/routing.go`：

- 普通插件、`fsmanager`、`cmdexec`、`procnet`、`diag`、`logs` 与异步文件传输均使用同一包装后的会话；`internal/app/transfers.go` 新建的 `FSClient` 也使用包装会话。
- `executor_kind=existing_root` 的站点由包装器放行到底层会话既有插件路径，记录 `effective_identity=原进程 root 身份`、`executor_kind=existing_root` 与 `scope`；该路径不调用 `priv.core exec`，不启动 helper，也不触发链。
- 对内部插件 `priv.core` 的通用加载、执行、卸载请求由包装器拒绝并返回 `internal_plugin`；只有控制面内部路由能够调用 `priv.core`。包装器只向 `internal/privilege` 暴露内部会话入口，由权限服务按目标 profile 加载 `priv.core` 变体；加载 `priv.core` 不触发链，被动探测在首次成功握手后通过该入口执行。
- `identity=original` 直接使用底层会话调用既有路径。
- `identity=current` 在无实时高权能力时使用原身份；存在高权能力且目标端校验有效时通过 `priv.core` 的 `exec` 执行。操作组不在能力矩阵中返回 `executor_limited`，不降级原身份。目标端返回能力失效时控制面将状态置为 `expired` 并返回 `capability_expired`。
- `identity=elevated` 需要实时高权能力及对应操作组；缺少能力返回 `elevation_required`，能力失效返回 `capability_expired`，操作组不支持返回 `executor_limited`。
- 路由层不调用链，不创建提权任务，不在失败时切换身份。

声明式 API 的处理规则：

- `fs.stat_read`、`log.tail` 由 `CapabilityMatrix` 中的 `fs.declarative`、`log.tail` 决定是否支持高权执行。
- 已激活高权能力且矩阵支持时，包装器通过 `priv.core` 的 `exec` 调用 helper 或子插件的等价实现，返回字段与声明式 API 一致。
- 矩阵不支持时返回 `executor_limited`；业务客户端可以显式以 `identity=original` 重试，控制面不隐式改用原有声明式路径。

流式与异步文件传输：

- `fs.upload`、`fs.download` 的高权流绑定 `CapabilityMetadata.Generation`，每个分块通过 `priv.core` 的 `exec`（`fs.stream` 操作组）执行，临时分片、偏移、校验、原子替换和断点信息保持在目标端暂存区。
- 能力在流中途失效时，流以 `capability_expired` 或 `executor_lost` 终止；传输任务记录已传输偏移并进入 `paused_needs_elevation` 或失败状态，不切换身份继续传输。用户重新提权后可以从断点显式续传，原身份续传需要用户显式选择。
- 文件传输任务创建时记录身份快照：`requested_identity`、`effective_identity`、`capability_generation`（使用高权时）。列表、详情与离线记录展示该身份。
- 所有文件操作在控制面路由前按站点 `allowed_roots` 校验，并把 `allowed_roots` 传入 `priv.core` 与 helper；目标端再次解析真实路径、符号链接与临时分片路径，越界返回 `path_outside_allowed_roots`。

异步任务与并发：

- 同一站点的提权任务在控制面串行化，运行中的任务通过站点任务锁防止重复启动；不同站点共享 worker 时通过 `worker_scope.go` 的锁串行化提权与降权。
- 普通执行请求复用当前活跃能力，不重新执行链；目标端按站点能力锁处理并发 `exec`，`fs.stream` 版本校验失败返回 `capability_expired`。

### 7.3 探测与状态生命周期

触发时机：

1. 站点第一次成功完成握手后触发被动探测：`CheckConnection`、`ConnectSite` 或首次业务调用拿到握手结果时，以单飞方式把站点状态置为 `probing`，异步执行 `probe(passive)`，不阻塞业务调用与部署确认。
2. `ConfirmDeployment` 只写入流量模板确认与审计，不建立连接，不触发探测。
3. 打开站点工作台、站点详情或权限状态查询时，若状态为 `unknown`、`probe_failed`、`expired` 或检查时间超过有效期，触发被动探测；`expired` 在响应中先返回失效状态，再异步转入 `probing`；探测进行中返回 `probing`。
4. `boot_instance_id`、worker epoch、运行时、端点或 PSK 发生变化后，使旧状态、进行中的任务和旧 worker 的确认记录失效，随后重新被动探测。
5. 主动探测只能由 `priv:manage` 调用 `probe(mode=active)` 或界面“主动检测”按钮显式触发；每次主动探测写入审计，界面说明其会产生系统审计事件。

状态转换：

- `unknown → probing → unsupported | probe_failed | no_privilege | elevatable | elevated(existing_root)`。
- `elevated` 的能力由目标端 `status` 校验；返回失效、worker epoch 改变、helper 空闲退出或令牌失效时进入 `expired`，不自动重提权。
- `expired` 经被动探测或用户重新提权成功后转为 `elevatable` 或 `elevated`。
- 状态刷新在窗口获得焦点、工作台打开、状态查询和显式刷新时执行；结果通过站点事件广播到其他窗口。

站点生命周期：

- `ArchiveSite` 在撤销会话前尽力调用 `unelevate`，取消该站点活动任务，清除该站点的旧 worker 确认记录，提权状态置为 `unknown`；归档期间拒绝新的探测、提权与降权请求；`UnarchiveSite` 保持 `unknown`，等待下一次握手探测。
- `DeleteSite` 在删除记录和会话前尽力调用 `unelevate`，数据库级联删除提权状态、任务、尝试与确认记录。
- 站点端点、PSK、运行时或凭据变更在撤销会话前尽力 `unelevate`，随后使旧能力与任务失效。
- 控制面重启后将 `queued`、`running`、`awaiting_confirmation` 任务标记为 `interrupted`；已有 `elevated` 状态在首次状态查询时通过目标端 `status` 重新校验，不自动启动提权任务。

### 7.4 共享 worker 边界与并发

同一共享执行上下文内的站点可能共享进程、权限令牌上下文、APCu/静态缓存、helper 池或应用池回收事件。仅按站点保存状态不足以处理互斥和换代：

- 目标端探测返回 `worker.scope_key` 与 `worker.epoch`。共享域键为 `(endpoint 主机标识, worker.scope_key, worker.epoch)`；同一键下的站点共享提权锁、主动探测锁与失效传播，站点身份和授权仍独立。
- 同一共享域同时只允许一个持有锁的提权操作、降权操作或主动探测；冲突请求返回 `worker_busy`，不排队等待另一次最长 20 秒的任务，MCP 响应不包含其他站点的身份信息。任务进入 `awaiting_confirmation` 时释放 worker 锁，确认恢复时重新获取；同一站点在等待确认期间仍保持活动任务，阻止重复发起。
- 一个站点的 `elevate` 任务成功后只把该站点标记为 `elevated`；同一 worker 内其他站点不会因此直接获得该站点的令牌引用。应用池回收或 worker epoch 变化时，同域所有已登录站点在下一次 `status` 校验或工作台刷新时转为 `expired`。
- 站点的确认记录绑定 `(site_id, chain_id, asset_sha256, worker_scope_key, worker_epoch)`；worker epoch 变化后旧确认记录不再命中，任务重新要求确认。
- 界面对共享 worker 站点显示“共享执行上下文”提示与影响范围；应用池回收后提示“执行上下文已重建，原提权已失效”。

### 7.5 手动提权任务、危险链确认与退避

站点没有自动提权入口。提权只由 `POST /api/sites/{id}/privilege/elevate`、MCP `elevate_site` 或界面显式“提权”按钮创建任务；任务由控制面编排，目标端每次只执行一条链。

任务执行流程：

1. 读取站点状态与资产目录。状态为 `unsupported`、`no_privilege` 时返回对应错误；状态为 `unknown`、`probing`、`expired` 时先执行或等待被动探测，再进入候选选择，该被动探测不执行链；状态为 `probe_failed` 返回 `probe_failed`。
2. 检查退避与活动任务。退避期内且未携带 `retry=true` 返回 `elevation_backoff`（含 `retry_after`）；已有活动任务返回现有 `job_id` 与状态 `elevation_job_active`。
3. 生成有界候选列表（最多 4 条），标准链在前，危险链在后；按偏好过滤 `cve`、`container_escape`、文件落地链。
4. 获取共享 worker 锁；冲突时返回 `worker_busy`，不创建任务记录、不暂存资产、不排队等待。
5. 创建 `site_privilege_jobs` 记录（`queued`），站点状态置为 `elevating`；为候选链及其 helper、执行所需的子插件调用 `stage` 暂存资产，暂存以 worker epoch 与摘要为键，重复资产直接命中。暂存失败时任务置为 `failed`，状态回到 `elevatable`，记录逐项错误。暂存完成后任务进入 `running`，开始计算链执行总预算 20 秒并释放暂存阶段的计时。
6. 顺序处理候选链：
   - 若下一条链为 `file_drop`、`cve` 或 `container_escape` 且没有匹配当前 `(site_id, chain_id, asset_sha256, worker_scope_key, worker_epoch)` 的有效确认记录，任务暂停为 `awaiting_confirmation` 并释放共享 worker 锁，返回该链的完整展示元数据与已完成尝试；不执行该链，也不阻塞此前标准链的尝试。
   - 对已允许的链调用 `elevate`，传入 `attempt_id`、`job_id`、链 ID、摘要与超时；等待结果并写入 `site_privilege_attempts`。
   - 成功时写入 `CapabilityMetadata`，状态置为 `elevated`，清零 `fail_streak` 与 `retry_after`，任务置为 `succeeded`；失败时记录逐链错误，继续下一条候选链。
7. 候选耗尽且无成功能力时任务置为 `failed`；总预算耗尽或剩余候选无法在预算内继续时任务置为 `timed_out`；单链超时记录 `elevation_timeout` 后按剩余预算继续后续链。任务未成功时状态回到 `elevatable`，`fail_streak` 加一，连续 3 次失败后设置 `retry_after = now + 300s`。单链失败不中断后续链。
8. 用户取消任务时，停止调度后续链，已进行中的单链受 8 秒超时约束；若取消发生在能力建立前或任务被中止，调用 `unelevate` 清理目标端。取消与等待确认不计入 `fail_streak`。

危险链确认：

- 控制面通过任务响应返回待确认链的 `id`、`display_name`、`technique`、`risk_class`、`fileless`、`sha256`、前置条件与不可用原因。
- 用户勾选确认的链后调用任务确认接口，控制面校验链在当前候选中、摘要一致、worker epoch 一致，再获取共享 worker 锁；锁冲突返回 `worker_busy` 且不改变任务状态，获取成功后写入 `site_privilege_confirmations`、将任务置回 `running` 并继续执行；用户未勾选的剩余危险链在本次任务中跳过，任务在无后续链时结束。
- 资产摘要变化、worker epoch 变化或候选更新后，旧确认返回 `confirmation_stale`，任务重新进入待确认状态。用户可在站点权限卡片中撤销已记录的确认。
- 确认记录与逐链尝试写入活动审计，包含操作者、链、资产摘要、worker 与时间。

退避与重试：

- 连续 3 次任务失败后 300 秒内普通 `elevate` 返回 `elevation_backoff`；显式“重试提权”携带 `retry=true`，清除 `fail_streak` 与 `retry_after` 后创建新任务并写入审计。
- 能力失效、worker 回收、helper 空闲退出、应用池回收不自动发起新任务；用户需要显式点击“重新提权”或重新提交提权请求。

降权：

- `unelevate` 对非 `existing_root` 站点执行：有活跃能力时关闭令牌或向 helper 发送 `cleanup`，清理临时文件、命名管道、socket 与暂存能力；无活跃能力时执行残留清理并返回当前状态，不创建任务；`existing_root` 返回 `cannot_unelevate_existing_root`。
- 对共享 worker，`unelevate` 遵守同一 worker 锁；只释放当前站点持有的能力引用，不影响其他站点，但记录同一 worker 的上下文变化。

### 7.6 超时

| 路径 | 超时 |
| --- | --- |
| 被动探测 | 5 秒 |
| 主动探测 | 8 秒（单项检查设有独立短超时） |
| 资产暂存单批 | 10 秒，分块传输沿用现有载荷传输超时 |
| 单链尝试 `elevate` | 8 秒 |
| 链执行总预算 | 20 秒，不含等待用户确认时间与共享 worker 锁冲突返回时间 |
| 能力 `status` 校验 | 5 秒 |
| 降权 `unelevate` | 5 秒 |
| 普通插件调用 | 沿用现有超时，`session.MaxTimeoutMS = 30000` |
| 高权 `exec` 调用 | 沿用对应插件既有超时；`cmd.exec` 最大业务超时 25 秒，插件调用超时 `min(timeout + 4000, 30000)`，不叠加提权预算 |

提权与业务执行分离后，单次执行请求不包含链尝试时间。`exec` 的超时由目标操作决定，提权任务的预算只约束链尝试。

### 7.7 审计

活动审计记录以下事件与字段，全部明文存储和展示：

- 站点、平台、宿主、worker、触发方式固定为手动、操作者、任务 ID、尝试 ID。
- 被动/主动探测的模式、结果、耗时与错误；主动探测单独标识。
- 每次提权任务发起、链候选、资产摘要、逐链结果、耗时、身份、执行范围与结构化错误。
- 危险链确认与撤销：链 ID、资产摘要、worker、操作者、时间。
- 任务取消、退避、显式重试、降权、偏好修改。
- 高权操作执行身份、操作组、声明式/流式/异步路径与能力失效原因。

审计接口沿用 `RouteSpec` 的 `Audit` 与 `AuditActions` 约束；前端 `auditMeta.ts` 与活动详情视图展示新增动作与参数。

## 8. 存储、历史与离线视图

### 8.1 Schema 迁移

数据库 `SchemaVersion` 从 9 升至 10。所有新表使用 `REFERENCES sites(id) ON DELETE CASCADE`，沿用现有迁移前备份命名 `<db>.schema10.<ts>.bak`、版本拒绝与迁移测试；迁移失败保持原版本数据。提权表不保存目标端令牌句柄、helper socket 路径或认证 token，保存目标端不透明能力引用与可见元数据。

```sql
CREATE TABLE site_privileges (
    site_id                TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
    trigger_mode           TEXT NOT NULL DEFAULT 'manual' CHECK (trigger_mode = 'manual'),
    status                 TEXT NOT NULL DEFAULT 'unknown',
    platform               TEXT NOT NULL DEFAULT '',
    host_kind              TEXT NOT NULL DEFAULT '',
    container_runtime      TEXT NOT NULL DEFAULT '',
    os_arch                TEXT NOT NULL DEFAULT '',
    distro                 TEXT NOT NULL DEFAULT '',
    kernel                 TEXT NOT NULL DEFAULT '',
    scope                  TEXT NOT NULL DEFAULT '',
    identity               TEXT NOT NULL DEFAULT '',
    technique              TEXT NOT NULL DEFAULT '',
    executor_kind          TEXT NOT NULL DEFAULT '',
    boot_instance_id       TEXT NOT NULL DEFAULT '',
    worker_scope_key       TEXT NOT NULL DEFAULT '',
    worker_epoch           TEXT NOT NULL DEFAULT '',
    worker_json            TEXT NOT NULL DEFAULT '{}',
    capability_generation  TEXT NOT NULL DEFAULT '',
    capability_json        TEXT NOT NULL DEFAULT '{}',
    capability_matrix_json TEXT NOT NULL DEFAULT '{}',
    preferences_json       TEXT NOT NULL DEFAULT '{}',
    candidates_json        TEXT NOT NULL DEFAULT '[]',
    probe_json             TEXT NOT NULL DEFAULT '{}',
    checked_at             INTEGER NOT NULL DEFAULT 0,
    capability_expires_at  INTEGER NOT NULL DEFAULT 0,
    idle_expires_at        INTEGER NOT NULL DEFAULT 0,
    fail_streak            INTEGER NOT NULL DEFAULT 0,
    retry_after            INTEGER NOT NULL DEFAULT 0,
    last_error_code        TEXT NOT NULL DEFAULT '',
    last_error_message     TEXT NOT NULL DEFAULT '',
    updated_at             TEXT NOT NULL
);

CREATE TABLE site_privilege_jobs (
    id                   TEXT PRIMARY KEY,
    site_id              TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    status               TEXT NOT NULL,
    actor_json           TEXT NOT NULL DEFAULT '{}',
    trigger_source       TEXT NOT NULL DEFAULT 'manual' CHECK (trigger_source = 'manual'),
    requested_at         TEXT NOT NULL,
    started_at           TEXT NOT NULL DEFAULT '',
    finished_at          TEXT NOT NULL DEFAULT '',
    updated_at           TEXT NOT NULL,
    budget_ms            INTEGER NOT NULL DEFAULT 20000,
    budget_used_ms       INTEGER NOT NULL DEFAULT 0,
    chain_limit          INTEGER NOT NULL DEFAULT 4,
    attempt_count        INTEGER NOT NULL DEFAULT 0,
    current_chain_id     TEXT NOT NULL DEFAULT '',
    pending_chains_json  TEXT NOT NULL DEFAULT '[]',
    error_code           TEXT NOT NULL DEFAULT '',
    error_message        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE site_privilege_attempts (
    id                 TEXT PRIMARY KEY,
    job_id             TEXT NOT NULL REFERENCES site_privilege_jobs(id) ON DELETE CASCADE,
    site_id            TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    attempt_index      INTEGER NOT NULL,
    chain_id           TEXT NOT NULL,
    chain_display_name TEXT NOT NULL DEFAULT '',
    chain_sha256       TEXT NOT NULL DEFAULT '',
    risk_class         TEXT NOT NULL DEFAULT '',
    worker_scope_key   TEXT NOT NULL DEFAULT '',
    worker_epoch       TEXT NOT NULL DEFAULT '',
    started_at         TEXT NOT NULL,
    finished_at        TEXT NOT NULL DEFAULT '',
    duration_ms        INTEGER NOT NULL DEFAULT 0,
    ok                 INTEGER NOT NULL DEFAULT 0,
    error_code         TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    identity           TEXT NOT NULL DEFAULT '',
    scope              TEXT NOT NULL DEFAULT '',
    executor_kind      TEXT NOT NULL DEFAULT '',
    actor_json         TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE site_privilege_confirmations (
    site_id          TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    chain_id         TEXT NOT NULL,
    asset_sha256     TEXT NOT NULL,
    worker_scope_key TEXT NOT NULL,
    worker_epoch     TEXT NOT NULL,
    confirmed_by_json TEXT NOT NULL DEFAULT '{}',
    confirmed_at     TEXT NOT NULL,
    revoked_at       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (site_id, chain_id, asset_sha256, worker_scope_key, worker_epoch)
);

CREATE INDEX idx_site_privilege_jobs_site_requested
    ON site_privilege_jobs(site_id, requested_at DESC);
CREATE INDEX idx_site_privilege_attempts_site_started
    ON site_privilege_attempts(site_id, started_at DESC);
CREATE INDEX idx_site_privilege_attempts_job
    ON site_privilege_attempts(job_id, attempt_index);
CREATE INDEX idx_site_privilege_confirmations_site
    ON site_privilege_confirmations(site_id, worker_epoch);
```

`job.status` 取值：`queued`、`running`、`awaiting_confirmation`、`succeeded`、`failed`、`cancelled`、`timed_out`、`interrupted`。任务取消、等待确认、退避字段与逐链尝试分别存储，`site_privileges.status` 不承担失败原因。

### 8.2 历史身份快照与离线缓存

离线缓存模式覆盖命令执行、文件管理、进程端口、诊断等视图。历史记录与缓存必须记录采集时的执行身份，否则离线回放无法区分原身份与高权身份：

- `cmd_exec_history` 增加 `privilege_json TEXT NOT NULL DEFAULT '{}'`。
- `site_proc_net_history` 增加 `privilege_json`，记录操作身份、范围、执行器类型、能力代次与告警完整度。
- `site_plugin_history` 增加 `privilege_json`，记录插件执行身份与实际执行路径。
- 文件传输任务在 `task_json` 中持久化 `requested_identity`、`effective_identity`、`capability_generation`、`privilege_status` 与暂停/续传原因；`FileTransfersView` 与 API 返回这些字段。
- 诊断快照、插件快照与文件目录/文件缓存写入执行身份快照；读取离线缓存时原样展示采集身份与已知的“历史状态”标记。
- 历史记录结构升级随 Schema 10 迁移完成，保留旧记录默认空对象。

离线模式下，界面顶部显示“离线缓存”，不调用权限状态、探测、提权、降权或流接口；身份条隐藏在线操作，历史条目显示其采集时的身份与能力范围。在线查看历史记录时，同样展示记录内的执行身份，不按当前站点身份覆盖历史身份。

### 8.3 缓存清理与保留

- `site_privileges`、`site_privilege_jobs`、`site_privilege_attempts`、`site_privilege_confirmations` 随站点删除级联删除。
- 站点缓存清理清除命令、进程、文件、插件历史与离线缓存内容，保留当前提权状态、活动任务与确认记录；历史提权尝试按站点历史保留策略裁剪，活动审计保留完整事件。
- 归档站点保留状态记录但取消活动任务并清理旧 worker 确认；恢复后重新探测。

## 9. 交互设计

### 9.1 站点接入与列表

1. 创建站点、下载脚本、部署、确认部署。确认部署只完成模板校验与审计。
2. 首次成功握手后发起被动探测，状态从 `unknown` 经 `probing` 进入明确状态；站点列表自动显示权限状态。
3. 业务操作默认按站点原身份执行，不显示降级告警，不触发链。
4. 用户在站点工作台身份控件点击“提权”后进入显式提权任务；权限卡片与业务视图的快捷入口调用同一提权接口，不维护独立身份状态。

列表徽章以当前执行身份为主，宿主类型单独展示，避免将宿主与身份拼成同一字段：

| 状态 | 列表徽章 | 工作台身份控件 |
| --- | --- | --- |
| `unknown` | `未探测` | 原身份，提供被动探测 |
| `probing` | `检测中` | 原身份，显示探测进度 |
| `unsupported` | `不支持` | 原身份，不提供提权 |
| `probe_failed` | `探测失败` | 原身份，提供重新探测 |
| `no_privilege` | `无可提权路径` | 原身份，不提供提权 |
| `elevatable` | 原身份文本（中性） | 原身份，提供“提权”与偏好入口 |
| `elevating` | `提权中` | 显示任务进度与取消 |
| `awaiting_confirmation` | `等待确认` | 显示待确认危险链与确认入口 |
| `elevated` | 身份文本，如 `SYSTEM`、`root`、`容器 root` | 显示身份、技术、范围、过期/空闲时间与“降权” |
| `expired` | `提权已失效` | 显示原身份，提供“重新提权” |

`elevatable` 站点使用中性样式，不逐行显示醒目的“提权可用”。仅在 `elevating`、`awaiting_confirmation`、`elevated`、`expired`、`probe_failed` 使用状态强调色。`existing_root` 显示“已是 root”，不显示“提权”与“降权”。

### 9.2 工作台身份控件与权限卡片

工作台顶部设置统一身份控件，作为各视图共享的唯一身份状态源：

- 显示宿主类型（IIS、独立进程、FPM、JVM、Node 等）、当前身份、执行范围、提权技术、执行器类型、能力矩阵摘要、共享 worker 提示、状态新鲜度与过期/空闲时间。
- 主操作：`提权`、`重新提权`、`降权`；任务进行中显示“查看任务”与“取消”；探测相关操作放在详情入口，避免与提权按钮混排。
- 多窗口通过 `windowSync` 的站点/权限变更事件同步身份与任务状态；窗口获得焦点、重新可见或打开站点工作台时刷新能力状态。已提权但目标端校验失效时立即转为“提权已失效”，显示原身份；不自动发起新任务。

权限卡片负责配置与诊断，不承担重复的全局身份切换：

- 展示平台、宿主、容器、worker 标识、身份、令牌权限或 Linux capabilities、候选链与 `availability`、能力矩阵、探测详情与错误。
- 提供“被动探测”与“主动检测”两个独立操作；主动检测按钮标注会在目标系统产生审计事件，并写入活动审计。
- 偏好设置：仅无文件链、允许 CVE 链、允许容器逃逸链、候选链上限、总预算；CVE 与容器逃逸默认关闭。偏好修改写入审计。
- 任务与尝试记录：活动任务进度、历史任务、逐链尝试时间线、错误码与错误详情、身份与范围。
- 确认管理：列出已确认的危险链与作用域，支持逐条撤销。

界面不提供普通执行与提权执行双按钮，也不提供模式选择；提权入口统一为“提权/重新提权”，降权入口统一为“降权”，任务编排与候选排序由控制面按固定规则执行。

### 9.3 提权任务与危险链确认

提权任务在独立面板或对话框展示，避免将 8 至 20 秒的链执行挤压在单个业务请求中：

- 进度显示当前链序号、当前链名称、已完成尝试、耗时与剩余预算、当前阶段（暂存、尝试中、等待确认）。前端在任务运行期间轮询任务接口；窗口关闭或刷新后可从任务 ID 恢复查看。
- 提供“取消”操作；取消后停止后续链，当前链受 8 秒超时约束。
- 任务暂停为 `awaiting_confirmation` 时打开危险链确认对话框，按链列出名称、技术、风险类别、文件落地情况、前置条件、资产摘要与不可用原因，支持逐链勾选；确认后恢复任务并再次调用 `elevate` 执行已确认链。共享 worker 被占用时保留勾选并显示 `worker_busy`，由用户稍后重试确认。用户取消确认时任务保持等待或由用户显式取消。
- 确认记录在资产摘要或 worker epoch 变化后自动失效，界面展示 `confirmation_stale` 原因并重新列出候选。
- 对话框处理初始焦点、焦点循环、Esc 关闭、键盘操作与 `aria-live` 状态播报；按钮在任务进行中防止重复提交。

### 9.4 业务视图

所有操作视图以工作台身份控件显示的身份执行，不各自提供“普通执行/提权执行”双按钮，避免单视图操作改变其他视图的全局身份。视图内的“提权并重试”“提权并重新采集”“以高权限重新采集”均为显式手动任务的快捷入口，调用同一提权接口，任务成功后更新全局身份；失败时展示错误，不自动重新发起任务，不自动切换原身份：

- 命令执行视图（实际文件为 `frontend/src/components/TerminalView.tsx`）：输入区显示当前身份；执行请求默认 `identity=current`；历史记录显示每条命令的执行身份与范围。命令失败且用户主动点击“提权并重试”时，先发起显式提权任务，成功后将原命令以 `identity=elevated` 重试一次；能力失效时提供“重新提权并重试”与“以原身份重跑”。
- 文件管理视图：顶部显示当前身份；目录、读取、写入、删除、上传、下载按当前身份路由；移出 `allowed_roots` 的操作由控制面拒绝并显示 `path_outside_allowed_roots`。高权流不受执行器支持时返回 `executor_limited`，提供“以原身份执行”显式按钮，不自动切换。文件传输任务列表显示身份与中断原因。
- 进程与端口视图：顶部显示当前身份；原身份下保留现有“部分详情受限”告警；提供“提权并重新采集”按钮；`proc.net`/`proc.list` 不在执行器能力矩阵时禁用按钮并显示受限原因。重新采集结果记录执行身份与完整度。
- 系统诊断视图：打开视图或首次自动采集固定使用 `identity=original`，不受当前是否存在高权能力影响；提供“以高权限重新采集”，点击后如无活跃高权能力则先进入显式提权任务，成功后以 `identity=elevated` 采集一次；若已有活跃高权能力则直接以该能力采集。结果标注执行身份、技术、范围与探测时间。
- 文件传输视图：任务展示请求身份、实际执行身份、能力代次与状态；能力失效后任务进入 `paused_needs_elevation` 或失败，不自动切换身份续传；用户重新提权后可显式续传，或以原身份重新开始。

### 9.5 离线模式、跨窗口与本地化

- 离线缓存模式下所有操作视图只读取缓存记录，保留历史身份展示；实时权限操作与身份切换按钮隐藏或禁用，不发起在线请求。
- 跨窗口事件与站点变更事件广播状态、任务进度与确认状态；活动任务刷新通过任务接口同步。
- 新增状态、按钮、错误码、风险类别与确认说明全部进入 `frontend/src/lib/i18n.tsx` 的中英文文案，错误码通过 `frontend/src/lib/errors.ts` 或 `frontend/src/lib/privilegeErrors.ts` 转换为可读说明，界面同时展示原始错误码与后端错误详情。
- 所有可提权与提权状态变更通过 `aria-live` 区域播报，按钮提供明确 `aria-label`，颜色不作为唯一状态标识。遵循全可见策略，界面直接展示身份、路径、链、错误与技术细节，不增加掩码或占位替换。

## 10. MCP、WebAPI 与前端接入

### 10.1 MCP 作用域与内部插件边界

新增作用域：

```text
priv:read
priv:manage
```

`priv:manage` 加入 `IsHighRiskMCPScope`；两个作用域加入 `AllMCPPluginScopes`、`filterToolsForScope`、`projectedToolsForSite`、`contract_test.go` 作用域表、`guardrails_test.go` 工具映射、`MCPView` 站点作用域选择器与高风险说明。

`priv.core` 为内部插件：

- 通用 WebAPI `/api/sites/{id}/plugins/load`、`/plugins/exec`、`/plugins/unload` 以及 MCP `load_plugin`、`exec_plugin`、`unload_plugin` 在解析插件 ID 后拒绝 `priv.core` 与阶段 7 的 `priv.core.php`、`priv.core.java`、`priv.core.node`，返回 `internal_plugin`，不触发目标端加载、执行或卸载。
- 插件清单与能力登记可以展示上述内部插件元数据并标记为内部插件，通用插件选择器不提供加载、执行、卸载操作。
- 所有提权能力调用统一经权限端点与 `priv:manage` 授权、站点授权与活动审计；内部插件执行动作不暴露在通用插件工具中。

### 10.2 MCP 工具

| 工具 | 作用域 | 说明 |
| --- | --- | --- |
| `get_site_privilege_status` | `priv:read` | 状态、身份、worker、候选链、能力矩阵、活动任务、最近尝试；读取必要目标状态校验当前能力 |
| `probe_site_privilege` | `priv:manage` | `mode=passive\|active`；主动探测写入审计 |
| `elevate_site` | `priv:manage` | 创建手动提权任务；支持 `retry=true` 清除退避；返回任务状态与待确认链 |
| `confirm_site_privilege_chains` | `priv:manage` | 确认任务中的危险链并恢复任务；校验任务、摘要与 worker |
| `cancel_site_privilege_elevation` | `priv:manage` | 取消活动提权任务 |
| `set_site_privilege_preferences` | `priv:manage` | 修改链偏好与预算 |
| `revoke_site_privilege_confirmations` | `priv:manage` | 撤销已记录的危险链确认 |
| `unelevate_site` | `priv:manage` | 关闭当前令牌或 helper 并清理 |

现有执行类工具增加可选 `identity` 参数，取值 `current | original | elevated`，缺省 `current`：

- `exec_command`、`file_list`、`file_read`、`file_write`、`file_upload`、`file_delete`、`inspect_process_ports` 与诊断采集工具都经由统一会话包装路由。
- 执行类工具不触发链，不自动提权；`identity=elevated` 且无实时能力时返回 `elevation_required`，能力失效返回 `capability_expired`，操作组不支持返回 `executor_limited`。
- 所有执行工具响应增加 `privilege` 字段，包含 `requested_identity`、`effective_identity`、`elevated`、`scope`、`executor_kind`、`capability_generation`、`operation_limited` 与错误原因。

MCP 投影与护栏：

- 权限工具按运行时支持情况投影到站点：`priv.core` 覆盖 dotnet，阶段 7 的 adapter 分别覆盖 php、java、nodejs；尚未注册 adapter 的站点不投影权限工具。对无适配器运行时的状态查询或直接接口调用返回 `status=unsupported` 与 `elevation_unsupported`，不触发探测链尝试。站点级授权与 `priv:read`、`priv:manage` 作用域校验对所有已投影站点生效。
- `capability_registry` 预置 `priv.core` 与阶段 7 adapter 条目及 `runtime_scope` 说明；`TestBuiltinPluginsCoveredByMCPTools` 将每个内部插件映射到权限工具，并按运行时注册情况校验 `projectedToolsForSite` 输出，投影范围与插件支持运行时一致。阶段 7 前，php、java、nodejs 站点不投影权限工具；阶段 7 注册 adapter 后，对应运行时站点投影权限工具。
- 新增工具数量同步更新 `MCPView`、契约测试与 `e2e/tests/traffic-profile.spec.ts` 的工具数量断言。

### 10.3 WebAPI

```text
GET  /api/sites/{id}/privilege
POST /api/sites/{id}/privilege/probe
POST /api/sites/{id}/privilege/elevate
GET  /api/sites/{id}/privilege/jobs/{jobId}
POST /api/sites/{id}/privilege/jobs/{jobId}/confirm
POST /api/sites/{id}/privilege/jobs/{jobId}/cancel
POST /api/sites/{id}/privilege/unelevate
PUT  /api/sites/{id}/privilege/preferences
POST /api/sites/{id}/privilege/confirmations/revoke
```

所有路由使用 `RouteAuthSession`，通过 `RouteSpec` 登记 `Category: "privilege"` 与审计动作：

- `site.privilege.probe`（区分 passive/active）
- `site.privilege.elevate`
- `site.privilege.confirm`
- `site.privilege.cancel`
- `site.privilege.unelevate`
- `site.privilege.preferences.update`
- `site.privilege.confirmation.revoke`

请求与响应约定：

- `probe` 请求体 `{"mode":"passive"|"active"}`；响应包含探测结果与更新后的状态。
- `elevate` 请求体 `{"retry":false}`；无活动任务时返回 `202` 与任务对象，已有活动任务返回 `409` 与现有 `job_id`，退避返回 `409` 与 `retry_after`，危险链待确认返回任务状态 `awaiting_confirmation` 与 `pending_chains`。
- `confirm` 请求体：

```json
{
  "chains": [
    {"id": "priv.chain.god", "sha256": "<hex>"}
  ]
}
```

- `confirm` 校验链属于当前任务候选、摘要与当前 worker epoch 一致，获取共享 worker 锁后写入确认记录并恢复执行；锁冲突返回 `409` 与 `worker_busy`，任务保持等待确认；过期返回 `confirmation_stale` 并返回最新候选。
- `preferences` 请求体仅接受偏好字段；包含未知字段或非法取值返回 `invalid_preferences`，不部分写入。
- 响应结构示例：

```json
{
  "site_id": "site-01",
  "trigger_mode": "manual",
  "status": "elevated",
  "platform": "linux",
  "host_kind": "standalone",
  "container_runtime": "docker",
  "scope": "container",
  "identity": "root",
  "technique": "sudo_nopasswd",
  "executor_kind": "linux_helper",
  "worker": {
    "scope_key": "process:site-01:pid-1423",
    "epoch": "1423:1766000000",
    "kind": "process",
    "app_pool": "",
    "pid": 1423,
    "uid": 33
  },
  "capability": {
    "generation": "cap-01",
    "capability_matrix": {
      "command": true,
      "fs.unary": true,
      "fs.declarative": true,
      "fs.stream": true,
      "proc.list": true,
      "proc.net": true,
      "diag.sys_info": true
    },
    "expires_at": 0,
    "idle_expires_at": 1766012000
  },
  "candidates": [
    {
      "id": "priv.linux.sudo",
      "display_name": "sudo NOPASSWD",
      "technique": "sudo_nopasswd",
      "risk_class": "standard",
      "fileless": true,
      "priority": 90,
      "sha256": "<hex>",
      "availability": "available",
      "unavailable_reason": ""
    }
  ],
  "active_job": null,
  "last_attempt": {
    "job_id": "job-01",
    "chain_id": "priv.linux.sudo",
    "duration_ms": 320,
    "ok": true,
    "error_code": "",
    "finished_at": "2026-12-19T10:00:00Z"
  },
  "checked_at": 1766000000
}
```

- 能力状态校验结果在响应中更新；目标端返回失效时控制面更新 `status=expired` 并在响应中返回 `capability_expired` 原因，不发起新任务。

### 10.4 前端文件接入

| 文件 | 改动 |
| --- | --- |
| `frontend/src/components/sites/PrivilegeBadge.tsx`（新增） | 紧凑身份与状态徽章，宿主与身份分离 |
| `frontend/src/components/sites/siteBadges.tsx` | 接入权限徽章渲染 |
| `frontend/src/components/sites/SitesTable.tsx` | 身份/状态列与共享 worker 提示 |
| `frontend/src/components/sites/SiteInspectorSheet.tsx` | 承载权限卡片入口 |
| `frontend/src/components/SiteWorkspaceWindow.tsx` | 统一身份控件、任务入口、跨窗口同步、离线模式 |
| `frontend/src/components/privilege/PrivilegeCard.tsx`（新增） | 站点权限卡片：状态、偏好、探测、任务、尝试与确认记录 |
| `frontend/src/components/privilege/PrivilegeIdentityBar.tsx`（新增） | 宿主、身份、范围、技术、新鲜度与主操作 |
| `frontend/src/components/privilege/ElevationJobPanel.tsx`（新增） | 任务进度、支出预算、取消、历史尝试 |
| `frontend/src/components/privilege/ChainConfirmDialog.tsx`（新增） | 逐链确认、风险说明、焦点与可访问性 |
| `frontend/src/components/TerminalView.tsx` | 身份条、单命令入口、提权后重试、历史身份 |
| `frontend/src/components/FileManagerView.tsx` | 当前身份、`allowed_roots` 错误展示、流式限制与显式重试 |
| `frontend/src/components/FileTransfersView.tsx` | 身份快照、能力失效暂停与显式续传 |
| `frontend/src/components/ProcNetView.tsx` | 身份、受限提示、提权并重新采集、能力矩阵限制 |
| `frontend/src/components/DiagnosticsView.tsx` | 默认原身份采集、高权重新采集、结果身份与历史 |
| `frontend/src/components/MCPView.tsx` | 新作用域、高风险提示、工具清单与权限说明 |
| `frontend/src/lib/privilege.ts`（新增） | 状态、任务、确认与错误类型 |
| `frontend/src/lib/privilegeErrors.ts`（新增） | 后端错误码到界面说明的映射 |
| `frontend/src/lib/i18n.tsx`、`frontend/src/lib/errors.ts` | 新增中英文文案与提权错误结构透传 |
| `frontend/src/lib/windowSync.ts` | 站点与权限变更事件定义 |
| `frontend/src/api.ts`、`frontend/src/types.ts` | 权限、任务、确认、偏好与历史身份类型 |
| `frontend/src/components/audit/auditMeta.ts`、`ActivityDetailSheet.tsx` | 提权审计动作与详情展示 |
| `e2e/tests/privilege.spec.ts`（新增） | 手动任务、免自动触发、确认、取消、失效、受限与离线回放 |
| `e2e/tests/cached-replay.spec.ts`、`traffic-profile.spec.ts` | 离线身份展示与工具数量断言更新 |

## 11. 无痕与安全边界

### 11.1 无痕措施

Windows：

- 链与子插件在内存加载，不落业务磁盘；暂存区位于进程内存，worker 回收后清除。
- 命名管道随机名，安全描述符限制为 SYSTEM 与当前进程身份，用后关闭。
- 文件落地链的临时文件使用随机名，`finally` 删除；任务取消或超时同样清理。
- 命令文本经 stdin 传递，不生成脚本文件。
- 不创建服务、计划任务、WMI 永久订阅或 COM 注册表项，不修改 IIS 配置。

Linux：

- 链脚本经 NNEP 下发并暂存于目标端内存，helper 使用 `memfd_create` + `fexecve`，无磁盘文件；回退 `/dev/shm` 的文件在启动后删除。
- 抽象 Unix socket 无文件系统痕迹；helper 只接受单会话认证 token 与匹配 UID 的本机连接。
- 不修改 sudoers、passwd、cron、systemd 配置，不安装软件包，不创建服务。
- helper 空闲 300 秒退出，`unelevate`、任务取消、worker 换代与会话关闭发送清理。

公共：

- 应用池或站点进程回收后，令牌、helper 与内存暂存状态失效；控制面通过 worker epoch 标记状态失效。
- 控制面不修改目标主机系统日志；系统审计面（DCOM 激活、EFSRPC 调用、sudo 日志、内核日志、进程创建、Unix socket 连接）保留在目标主机。
- 被动探测不执行 EFSRPC、DCOM、`sudo -n`、SUID 可利用性执行或 CVE 验证；主动探测由用户或 `priv:manage` 调用显式触发并记录审计，界面提示目标系统会产生审计事件。

### 11.2 安全边界与可见性

- 提权仅对用户在 NoOne 中配置、成功握手并显式发起任务的站点执行；不存在自动提权路径。
- 文件操作与文件流受 `allowed_roots` 约束，控制面、helper 与子插件三层校验真实路径、符号链接与临时分片路径；root 权限不绕过白名单。
- MCP 提权与偏好修改要求 `priv:read`/`priv:manage` 对应作用域与站点级授权；`priv:manage` 标记为高风险；通用插件管理接口不能操作 `priv.core`。
- 站点归档、删除、端点、PSK 或运行时变更前尽力关闭令牌/helper 并清理临时资源。
- 遵循项目全可见策略，不增加脱敏、掩码、占位替换、密码输入框或外部密钥库隔离。提权身份、链、路径、错误详情、命令与文件数据在本机 SQLite 与界面中明文存储和展示。
- 目标端保存令牌句柄、helper socket 与认证 token 的目的是维持目标进程内能力对象与生命周期一致性；控制面持久层保存 `CapabilityMetadata` 与目标端不透明能力引用，并在每次状态校验时以目标端结果更新有效状态。
- 容器 root 与宿主 root 通过 `scope` 区分；容器逃逸链必须提供经校验的宿主传输通道，缺少通道时标记 `transport_unavailable`。
- 同一共享 worker 的站点串行化提权与降权，worker 换代使同域旧能力与旧确认失效；界面提示共享影响范围。

## 12. 构建、资产与护栏

### 12.1 目录

```text
plugins/priv_core/dotnet/
  PrivCorePlugin.cs
  PrivEngine.cs
  AssetStore.cs
  TokenBroker.cs
  ChildPluginHost.cs
  HelperProtocol.cs
  NativeMethods.cs
  LinuxHelperClient.cs
  PrivCorePlugin.csproj           net35
  PrivCorePluginModern.csproj     net8

plugins/priv_chains/windows/
  debug/DebugTokenChain.cs
  efs/EfsPotatoChain.cs
  sweet/SweetPotatoChain.cs
  bad/BadPotatoChain.cs
  print/PrintSpooferChain.cs
  god/GodPotatoChain.cs
  legacy/JuicyPotatoChain.cs
  shared/ChainRuntime.cs

plugins/priv_chains/linux/
  sudo/chain.py
  suid/chain.py
  cap/chain.py
  docker/chain.py
  cron/chain.py
  pkexec/chain.py
  sudo_cve/chain.py
  dirtypipe/chain.py
  overlayfs/chain.py
  glibc/chain.py
  nftables/chain.py
  cgroup/chain.py
  hostmount/chain.py
  runc/chain.py
  helper/helper.py
  helper/helper.sh
  helper/protocol.py
```

阶段 7 在 `plugins/priv_core/php/`、`plugins/priv_core/java/`、`plugins/priv_core/node/` 增加对应 adapter 插件，插件 ID 为 `priv.core.php`、`priv.core.java`、`priv.core.node`，沿用同一组 `probe`、`stage`、`elevate`、`status`、`exec`、`unelevate` 动作与内部插件隔离规则。

### 12.2 资产注册与变体

`internal/assets/privassets.go` 定义：

```go
type PrivAssetSpec struct {
    ID             string
    DisplayName    string
    Technique      string
    Platform       string
    RuntimeVariant string // net35 | net8 | python3 | sh | elf
    RiskClass      string // standard | file_drop | cve | container_escape
    Transport      string // local | inherited_socketpair | relay
    Arch           []string
    Distros        []string
    KernelMin      string
    KernelMax      string
    Container      string
    Fileless       bool
    Priority       int
    DistPath       string
    SourcePath     string
    SizeLimit      int
    SHA256         string
    ELFResources   []PrivELFResource
}

func ResolvePrivChain(profile TargetProfile, chainID string) (ResolvedPrivAsset, error)
func ListPrivChains(platform string) []PrivAssetSpec
```

`priv.core` 注册进 `builtinPluginVariants`，沿用现有变体评分与基线规则：

| VariantID | PluginID | MinMajor | RequireCore | OSFamilies | Baseline |
| --- | --- | --- | --- | --- | --- |
| `net35-universal` | `priv.core` | 0 | false | windows | true |
| `net8-windows` | `priv.core` | 8 | true | windows | false |
| `net8-linux` | `priv.core` | 8 | true | linux | false |

`.NET Framework 3.5` 在握手中报告 CLR 主版本 2.0，`net35-universal` 不设置 `MinMajor` 门槛，仅在 `windows` 系统匹配；Linux 站点只能匹配 `net8-linux`，不会回落到 net35 资产。`net8-windows` 与 `net8-linux` 需要 CoreCLR 8 与对应 OS。链资产不注册为 `builtinPluginVariants`，由 `privassets.go` 按平台、运行时档位、架构、发行版、内核、容器与探测结果选择。

阶段 7 的 adapter 在 `builtinPluginVariants` 中以 `priv.core.php`、`priv.core.java`、`priv.core.node` 为插件 ID，分别登记 `php`、`java`、`nodejs` 运行时的基线变体与现代版本变体，并同步进入对应运行时的全插件矩阵；adapter 不登记到 .NET、ASP 或其他运行时。

新增护栏 `TestPrivChainsCoveredByBuild` 校验链源码、产物、摘要、风险类别、传输通道、大小与平台元数据；`TestBuiltinPluginsCoveredByFullPluginIntegrationSuites` 要求 `priv.core` 进入 dotnet 变体映射、全动作子用例、生命周期缓存检查；阶段 7 的 `priv.core.php`、`priv.core.java`、`priv.core.node` 按相同要求进入 php、java、nodejs 的变体映射、全动作子用例、生命周期缓存检查与 PHP APCu 覆盖；`TestBuiltinPluginsCoveredByMCPTools` 要求能力登记、MCP 工具映射与站点投影规则同步。

内部插件的全插件矩阵子用例通过权限内部路径验证 `probe`/`status` 与远端缓存条目，并断言通用插件 `exec` 路由返回 `internal_plugin`；生命周期缓存检查确认内部插件已加载到目标端缓存，不通过通用卸载入口操作。

### 12.3 构建脚本与资产限制

`scripts/build-assets.sh` 增加：

1. `priv.core` net35 与 net8 编译。
2. 阶段 7 的 `priv.core.php`、`priv.core.java`、`priv.core.node` 使用各自语言工具链构建产物并执行语法检查。
3. Windows 链 DLL 编译（共享源码，条件编译）。
4. Linux 链脚本与 helper 同步、语法检查（`python3 -m py_compile`、`sh -n`）及元数据校验。
5. 大小断言：

| 资产 | 上限 |
| --- | --- |
| `priv.core` 单变体 | 128 KiB |
| adapter 单变体 | 128 KiB |
| Windows 单链 | 48 KiB |
| Linux 单链脚本 | 32 KiB |
| helper 脚本 | 128 KiB |
| 单架构 ELF 资源 | 256 KiB |

6. `sources.sha256` 覆盖新增源码、脚本与产物映射；dist 产物一致性、变体清单、插件体积与 `TestNoRedactionOrSecretIsolationGuardrail` 全部通过 `just check`。

### 12.4 能力登记与文档同步

- `internal/store/nnep2_schema.go` 的 `seedBuiltinCapabilities` 增加 `priv.core` 能力条目，说明内部插件属性、支持运行时尚无适配器时的 `unsupported` 行为与权限工具映射；阶段 7 同步增加 `priv.core.php`、`priv.core.java`、`priv.core.node` 条目。
- 修改 `internal/assets/variants.go`、`internal/assets/dist/sources.sha256`、`tests/integration/dotnet_matrix_helpers_test.go`、`tests/integration/dotnet_plugin_matrix_helpers_test.go`、`internal/mcpserver/guardrails_test.go` 与 `internal/guardrails/plugin_matrix_guardrails_test.go`。阶段 7 同步 `tests/integration/tomcat_matrix_integration_test.go`、`tests/integration/java_plugin_matrix_helpers_test.go`、`tests/integration/node_matrix_integration_test.go`、`tests/integration/node_plugin_matrix_helpers_test.go`、`tests/integration/php_matrix_helpers_test.go`、`tests/integration/php_plugin_matrix_helpers_test.go`、`tests/integration/php_sapi_matrix_integration_test.go` 与 `internal/store/nnep2_schema.go` 中三个 adapter 的能力登记。
- `internal/guardrails/plugin_matrix_guardrails_test.go` 保持对全部已注册运行时的自动覆盖检查，并新增内部插件拒绝通用入口与提权操作组声明检查。
- 落地后新增 `docs/subsystems/privilege-runtime.md`，并更新 `docs/subsystems/README.md`、`storage-secrets.md`、`webapi-mcp.md`、`desktop-frontend.md`、`connectors-plugins.md`、`nnep-protocol.md`、`packaging-lab.md`；修改接口、状态、存储表与失败行为时同步对应参考。

## 13. 测试

### 13.1 分层

| 层 | 内容 | 环境 |
| --- | --- | --- |
| Go 集成 | 状态机、任务编排、身份路由、会话包装、退避、确认、MCP/WebAPI 契约 | 本机，`internal/testenv` 真实目标端 |
| 目标端契约 | `priv.core` 探测、暂存、单链尝试、状态校验、`exec`、`unelevate`、helper 协议、子插件宿主 | Linux .NET 8 容器与 Windows 容器/VM |
| 互操作 | 链元数据、NTLV 与 JSON 字段、资产摘要、风险类别 | `tests/interop` |
| Windows 矩阵 | 真实链、线程模拟、子进程令牌、兼容版本、清理、worker 换代 | Windows VM |
| Linux 矩阵 | 配置类链、CVE 链、helper 认证、字节协议、流式语义、容器边界 | Linux VM / 特权容器 |
| 共享 worker | IIS 应用池多站点、FPM/APCu、JVM/Node 常驻进程、worker 锁与失效传播 | Windows IIS、Linux 多运行时 |
| E2E | 手动提权、无自动触发、身份模式、确认、取消、失效、受限、离线回放 | Playwright，Windows/Linux 靶场 |
| 护栏 | Schema 迁移、变体产物、资产摘要与大小、MCP 覆盖、路由审计、文档同步、无脱敏 | `just check` |

### 13.2 Windows 用例

1. 被动探测不调用 EFSRPC、DCOM 激活或 Spooler 主动检查；握手后状态在 5 秒内出现，主动检查仅在显式调用时发生。
2. Server 2019 + .NET 4.8 + ApplicationPoolIdentity：`print` 标准链成功；用户显式提权任务完成后子插件以 SYSTEM 执行。
3. 关闭 Spooler：`print` 返回 `spooler_stopped`，任务继续尝试下一条安全链；当只剩 `god` 等文件落地链时进入 `awaiting_confirmation`，用户确认后执行，取消则不执行。
4. Server 2012 R2：`print`/`efs`/`sweet` 至少一条成功；Server 2008 R2：`efs`/`sweet`/`legacy` 至少一条成功。
5. 无 SeImpersonatePrivilege：被动探测得到 `no_privilege`，显式提权返回对应错误，不尝试链，不执行原身份降级。
6. 32 位应用池：选择 x86 链资产，链加载与令牌捕获正常。
7. 应用池回收或 worker epoch 变化：状态转为 `expired`，不自动发起任务；用户显式重新提权成功后恢复。
8. `unelevate`、任务取消与超时后无残留命名管道、临时文件与子插件引用。
9. .NET 8 IIS：匹配 `net8-windows` 与 `net8` 链，完整覆盖命令、文件单次/流式、进程与诊断操作。
10. .NET Framework 3.5 SP1：匹配 `net35-universal`，不会因 CLR 主版本 2.0 被过滤；.NET Framework 4.8 同样匹配 `net35-universal`。
11. 模拟线程保持：子插件内的异步回调、日志回调与子进程启动保持 SYSTEM 身份；并发请求之间不泄漏模拟令牌。
12. 资产暂存篡改：摘要不匹配返回 `asset_checksum_mismatch`；非 Body 流量配置无法承载资产时在任务启动前返回 `payload_transport_unsupported`。
13. 高权 `fs.upload`/`fs.download` 断点续传；中途模拟令牌失效返回 `token_stale`/`capability_expired`，流终止且不切换身份。
14. 危险链确认：`god`、`cve`、`container_escape` 逐链确认；标准链失败后任务才暂停等待危险链确认，确认其他链不会触发未确认链。

### 13.3 Linux 用例

1. Debian/Ubuntu 非 root 站点 + `sudo -n` 可用：`priv.linux.sudo` 成功；helper 覆盖命令原始字节、文件单次/声明式/流式、`proc` 的 `wp` 与压缩字段、`diag.sys_info` 完整校验与 `log.tail`。
2. `fs.stream` 分块上传、下载、`init`/`finalize`/`abort`、临时分片、哈希校验、原子替换与断点续传；越界路径、符号链接与临时分片越界均被拒绝。
3. 仅 posix sh helper：能力协商只开放 `command`，`fs`/`proc`/`diag` 返回 `executor_limited`，不降级原身份。
4. 可写 SUID 二进制、有效 capability、Docker socket：对应标准链成功；`scope=container`。
5. 容器 root：被动探测直接得到 `existing_root`、`status=elevated`、`scope=container`，不尝试链，不提供降权。
6. 无提权路径：状态 `no_privilege`，显式提权返回错误，不执行链。
7. `pkexec` 受影响：偏好默认关闭时不在候选中；显式开启偏好并逐链确认后成功；已修补时返回 `not_vulnerable` 并继续后续链；缺少对应架构/libc ELF 资源时标记 `unavailable`。
8. helper 认证：错误 token 被拒绝；错误 UID 被拒绝；helper 空闲 300 秒退出后状态转为 `expired`；`unelevate` 后 socket 不可连接且无残留进程。
9. helper 协议契约测试：Python helper、sh helper、后续 ELF helper 对各自协商能力集合内的请求返回与现有插件解析器一致的结构；二进制字段 base64 往返后字节一致；分页、截断、超时、错误码一致；能力集合外的请求返回 `executor_limited`。
10. `allowed_roots` 在控制面、helper 与临时分片三层生效；root 身份无法绕过。
11. Alpine + musl 的 sh helper 路径可用；arm64 链脚本与 helper 正常；无 Python 3 时不加载 Python helper。
12. 容器逃逸链默认偏好关闭；开启并逐链确认后在 privileged 容器中成功；必须提供经测试的宿主传输通道，缺少时返回 `transport_unavailable`。
13. 被动探测不执行 `sudo -n true`、SUID 执行验证或 CVE 探测；主动探测仅在显式调用后执行并记录审计。
14. PHP、Java、Node adapter 在阶段 7 通过同一控制面契约、helper 能力协商与执行路由测试。

### 13.4 控制面与会话路由用例

1. 无自动提权：握手、首次业务操作、重连、worker 回收、能力过期、探测完成后均不产生链尝试；只有显式 `elevate` 创建任务。
2. `ConfirmDeployment` 不建立连接、不触发探测；首次成功握手后被动探测完成并写入状态。
3. 身份模式：普通操作按原身份执行且无降级标记；`identity=elevated` 无能力返回 `elevation_required`；能力失效返回 `capability_expired` 且不执行原身份；`executor_limited` 不执行原身份；已提权时 `identity=original` 仍按原身份执行。
4. 会话包装覆盖 `InvokePlugin`、`CallAPI("fs.stat_read")`、`CallAPI("log.tail")`、`OpenStream("fs.upload")`、`OpenStream("fs.download")` 与异步文件传输；高权路径与限制按能力矩阵生效。
5. 两阶段协议：`elevate` 与 `exec` 不携带链资产或子插件载荷；资产按 worker epoch 与摘要暂存一次；`exec` 返回既有插件字段且不包含链尝试信息。
6. 任务编排：标准链先于危险链；危险链未确认暂停，确认后恢复；取消在单链超时内结束；连续 3 次失败退避 300 秒，显式 `retry=true` 清除退避并记录审计；已有活动任务返回现有任务。
7. 确认失效：资产摘要变化、worker epoch 变化或候选更新后确认返回 `confirmation_stale`；撤销确认后重新要求确认。
8. 共享 worker：同一 IIS 应用池或 FPM 池的并发提权返回 `worker_busy`；等待确认的任务释放 worker 锁，同域其他站点可执行提权，确认恢复时锁冲突返回 `worker_busy` 并保持等待状态；worker 换代后同域站点状态全部失效；站点所有权与授权仍按各自站点校验。
9. 生命周期：归档、删除、PSK/端点/运行时更新前尽力 `unelevate`，旧任务取消、旧确认清理；控制面重启后运行中任务标记 `interrupted`，已有能力在首次状态查询时重新校验。
10. 历史与离线：命令、进程、插件、传输与快照记录保存执行身份；缓存视图回放展示历史身份且不调用在线接口。
11. MCP 与 WebAPI：`priv:manage` 为高风险作用域；执行类工具 `identity` 参数不触发链；通用插件接口拒绝 `priv.core`；所有新路由登记审计动作；工具数量断言与契约测试通过。
12. 不模拟系统调用：集成测试使用 `internal/testenv` 真实目标端、Linux .NET 8 容器与 Windows 目标端；不使用 Mock 替代目标端行为。

## 14. 实施阶段

### 阶段 1：契约、存储与执行边界

- 新增 `internal/privilege` 类型、状态、错误码、worker 标识与任务 DTO。
- 冻结 `priv.core` 动作契约（`probe`、`stage`、`elevate`、`status`、`exec`、`unelevate`）与链元数据格式。
- 冻结 helper 字节协议、能力协商、分块、错误码与插件字段映射契约，建立契约测试夹具。
- 实现 `EndpointSession` 包装器与执行路由骨架，覆盖 `InvokePlugin`、`CallAPI`、`OpenStream`、流与异步传输入口。
- Schema 10 迁移：新增四张提权表与历史 `privilege_json` 字段，完成备份与迁移测试。
- `priv.core` 插件骨架与 `internal/assets/privassets.go` 注册；`priv.core` 内部插件标记与通用入口拒绝逻辑。
- 验收：协议与契约测试通过；迁移测试通过；代码中不存在从业务操作、重连或 worker 换代进入链尝试的路径。

### 阶段 2：被动探测、手动任务与最小界面

- 握手成功后触发被动探测；实现 `probing`、状态持久化、worker epoch、探测有效期与生命周期钩子。
- 实现手动任务编排、资产暂存调用、逐链尝试记录、危险链确认暂停、取消、退避、共享 worker 锁。
- 实现 WebAPI 权限路由与核心 MCP 工具（状态、探测、提权、确认、取消、降权、偏好、撤销确认）；接入站点授权、高风险作用域、审计动作与通用插件隔离。
- 实现最小界面：站点列表身份徽章、工作台身份控件、权限卡片基本信息、任务启动与进度查看。
- 验收：Linux .NET 8 容器 root 可完成被动探测、身份展示与操作路由；无提权站点正确显示 `unsupported`/`no_privilege`；`priv.core` 无法经通用插件入口操作。

### 阶段 3：Linux .NET 8 执行链路

- 实现 `ExistingRootExecutor` 与 `LinuxHelperExecutor`；完成 helper 认证、启动、清理与能力协商。
- 实现 Python helper 全部操作组：命令原始字节、文件单次/声明式/流式、进程列表与网络、诊断快照、日志跟随；实现声明式 API 高权映射与 `allowed_roots` 双层校验。
- 接入 `fsmanager` 流式与断点续传、异步传输身份快照、能力失效暂停与显式续传。
- 实现 `sudo` 标准链与单链 `elevate`、`status`、`exec`、`unelevate` 验收。
- 验收：容器 root 与 sudo NOPASSWD 场景全链路成功；命令、文件、进程、诊断输出与现有解析器一致；helper 清理无残留。

### 阶段 4：Windows 首个无文件链与令牌执行器

- 实现 `AssetStore` 暂存、`ChildPluginHost` 统一缓存与程序集注册表、`WindowsTokenExecutor` 线程模拟。
- 实现 `EfsPotato`、`PrintSpoofer` 等 `standard` 链；验证 `CreateProcessAsUser`/`CreateProcessWithTokenW` 子进程令牌。
- 覆盖 Windows 子插件 `cmd.exec`、`fs.manager`、`sys.proc_net`、`diag.sys_info` 的单次与流式操作。
- 验收：Server 2012 R2/2019 取得 SYSTEM 令牌；异步与并发下身份保持；`unelevate` 清理无残留；worker 换代不自动重提权。

### 阶段 5：Linux 配置类链与 helper 形态扩展

- 实现 sudo、suid、cap、docker、cron 链与 sh helper 能力协商。
- 多发行版容器矩阵：Debian、Ubuntu、RHEL/CentOS、Alpine；amd64 与 arm64。
- 验证文件落地链逐链确认、偏好过滤与危险链安全排序。
- 验收：各发行版至少一条配置类链成功；sh helper 受限矩阵正确返回 `executor_limited`；被动/主动探测边界通过测试。

### 阶段 6：Windows 链扩展与兼容矩阵

- 实现 `debug`、`sweet`、`bad`、`god`、`legacy` 链；`god` 作为 `file_drop` 链进入逐链确认。
- 2008 R2–2025、x86/x64、.NET Framework 3.5/4.x 与 .NET 8 变体矩阵。
- IIS 应用池共享 worker 的多站点锁、epoch 失效传播、跨站点影响提示。
- 验收：兼容矩阵通过或记录环境限制；共享应用池并发与换代测试通过；无自动重提权。

### 阶段 7：Linux 多语言 adapter 与共享 worker

- PHP、Java、Node adapter 接入同一探测、暂存、单链尝试、状态、执行与 helper 契约。
- 覆盖 PHP-FPM/APCu 池、Java 容器/JVM、Node 常驻进程的 worker 标识、共享锁与失效传播。
- 验收：三种语言 adapter 完成探测、手动提权、命令/文件/进程/诊断执行与清理；与 .NET 8 站点共享 worker 语义一致。

### 阶段 8：完整界面、MCP 与护栏

- 完成工作台身份控件、权限卡片、任务进度、危险链逐链确认、各业务视图单入口流程、文件传输身份展示、离线缓存身份回放、跨窗口同步与可访问性。
- 完成 MCP 工具、作用域、内部插件隔离、工具数量断言、审计展示与契约测试。
- 完成能力登记、变体/资产/插件矩阵护栏、文档更新与 `docs/subsystems/privilege-runtime.md` 落地。
- 验收：`just check`、E2E 场景、文档一致性与护栏测试通过；离线模式无在线请求。

### 阶段 9：CVE 链、容器逃逸与最终验收

- 实现 pkexec、sudo_cve、dirtypipe、overlayfs、glibc、nftables 链及其 ELF 资源选择。
- 实现 cgroup、hostmount、runc 容器逃逸链与宿主传输通道验证；默认偏好关闭并逐链确认。
- 完成全量 Windows/Linux 矩阵、共享 worker、离线视图、性能与清理验收。
- 验收：受控 VM 上至少两条 CVE 链成功；容器逃逸仅在显式开启、确认且传输通道有效时成功；全部验收标准通过。

## 15. 验收标准

### 平台与手动模式

- Windows IIS 与 Linux 站点首次成功握手后 5 秒内出现被动探测结果；`ConfirmDeployment` 不建立连接、不触发探测。
- 站点仅提供手动模式：握手、首次业务操作、重连、worker 回收、能力过期与探测完成均不触发链；只有显式 `elevate` 创建任务。
- 原身份执行为普通操作，不显示降级标记，不附带链尝试；用户显式提权成功后，后续操作默认以高权身份执行，直到降权、能力过期或 worker 换代。
- `identity=elevated` 在无活跃能力时返回 `elevation_required`，能力失效返回 `capability_expired`，执行器不支持返回 `executor_limited`；三种情况均不静默执行原身份。
- 已提权时 `identity=original` 仍可按原身份执行；`existing_root` 直接为 `elevated`，不触发链，不提供降权。
- 安全链先于危险链尝试；`file_drop`、`cve`、`container_escape` 逐链确认，确认绑定链 ID、资产 sha256、worker 与 epoch；CVE 与容器逃逸默认偏好关闭。
- 共享 worker 的提权任务串行化，等待确认期间释放锁；并发任务或确认恢复时的锁冲突返回 `worker_busy`；worker epoch 变化使同域站点状态失效，等待用户显式重新提权。

### 超时、性能与清理

- 资产已暂存且单链前置条件满足时，单链提权从任务开始到能力激活 P95 不超过 5 秒；单链超时 8 秒；完整链执行总预算 20 秒，不含等待用户确认时间。
- 高权能力复用后的路由额外开销 P95 不超过 100 毫秒，不含目标插件执行时间、文件流数据面时间与首次资产暂存。
- `cmd.exec` 保持最大 25 秒业务超时与现有插件调用超时上限，不叠加提权时间；执行请求不携带链或资产载荷。
- 能力失效、helper 空闲退出、应用池回收后状态在状态校验或工作台刷新时转为 `expired`，不自动重提权。
- `unelevate`、任务取消与超时后无命名管道、Unix socket、helper 进程与临时文件残留；流式任务在能力失效时终止且不切换身份。

### 兼容矩阵

- Windows：Server 2008 R2、2012 R2、2016、2019、2022 各至少一条标准链成功。
- Windows：.NET Framework 3.5 SP1、4.8 与 .NET 8 站点均可用；x86 与 x64 应用池均可用。
- Linux：Debian/Ubuntu、RHEL/CentOS、Alpine 各至少一条配置类链成功；amd64 与 arm64 可用。
- Linux：PHP、Java、Node adapter 通过同等探测、提权、执行与清理用例；容器 root 识别为 `existing_root`，`scope=container`；容器逃逸成功时 `scope=host` 且使用经测试的传输通道。

### 安全、可见性与离线

- 文件单次操作、声明式读取、流式上传下载、临时分片与符号链接路径在 `allowed_roots` 外均被拒绝；控制面与目标端两层校验均生效。
- MCP 提权与管理工具要求 `priv:read`/`priv:manage` 与站点授权；`priv:manage` 为高风险；`priv.core` 无法通过通用插件加载、执行或卸载接口操作。
- 所有提权任务、链尝试、确认/撤销、取消、降权、偏好修改与主动探测记录在活动审计中，身份、链、错误、路径与结果明文展示。
- 离线缓存回放展示历史执行身份，不调用在线权限、探测或执行接口。
- 测试不采用 Mock：Go 集成使用真实本地目标端，目标端契约使用 Linux/Windows 真实运行时矩阵。
- `just check`、`just test-interop`、Windows 矩阵、Linux 矩阵与 E2E 场景通过。

## 16. 风险与前置条件

| 事项 | 说明 | 处理 |
| --- | --- | --- |
| Windows VM | 阶段 4 起需要 Server 2012 R2/2016/2019/2022 环境 | 阶段 1–2 在 macOS 验证契约与不支持分支；VM 在阶段 4 前就绪 |
| Linux VM | 阶段 3 起需要 Debian/Ubuntu、RHEL、Alpine 与 arm64 环境 | 容器矩阵覆盖基础场景；CVE 链使用可回滚 VM 快照 |
| 补丁差异 | 链成功率随累积补丁变化 | 候选由被动/主动探测与链内前置校验决定，错误结构化返回 |
| 内核 CVE 稳定性 | 内核漏洞利用可能使目标崩溃 | CVE 链默认偏好关闭，显式开启并逐链确认；标准链优先 |
| helper 认证 | 抽象 socket 无文件系统权限 | 32 字节随机 token、`SO_PEERCRED` UID 校验、单会话有效与空闲退出 |
| 容器边界与传输 | 容器 root 与宿主 root 可见范围不同；宿主 helper 可能无法通过容器命名空间 socket 访问 | `scope` 区分；逃逸链声明并验证传输通道，缺失标记 `transport_unavailable` |
| 多语言 adapter | PHP/Java/Node 接入工作量与共享 worker 差异 | 阶段 7 在 CVE 链前实施；阶段 1 冻结契约与能力协商 |
| 提权审计 | 链尝试与主动探测产生系统审计事件 | 站点仅手动提权；被动探测不执行主动检查；活动审计记录触发方式与结果 |
| 应用池与 worker 回收 | 令牌、helper 与暂存资产失效 | worker epoch 检测后标记 `expired`，等待显式重新提权；不修改 IIS 配置 |
| .NET Framework 程序集卸载 | `Assembly.Load(byte[])` 无法卸载 | 每 worker epoch 同摘要只加载一次；插件升级受摘要与版本约束，应用池回收释放 |
| 非 Body 流量载体 | 单帧载荷受限，资产无法内联在参数中 | 通过现有分片载荷通道暂存一次；不支持的配置返回 `payload_transport_unsupported` |
| 模拟线程 | 线程级令牌在异步回调或线程池切换时丢失 | 使用 `WindowsIdentity.RunImpersonated` 或固定线程；子进程用显式令牌 API 并纳入并发测试 |
| 32 位应用池 | P/Invoke 结构差异 | 按架构选择 x86 链与插件变体 |
| 第三方链资产 | Godzilla 等工具的实现参考 | 按同一技术路线自研，不嵌入第三方二进制 |
| 控制面重启 | 运行中任务中断、能力状态陈旧 | 重启标记 `interrupted`，首次状态查询重新校验目标能力，不自动重提权 |
| 离线缓存身份 | 历史记录缺少执行身份导致回放误导 | Schema 10 增加身份快照字段，离线视图展示采集身份并禁止在线操作 |

## 附录 A：错误码

所有错误以结构化错误返回：`code`、`message`、`details`、`retryable`。`details` 携带站点、链、资产摘要、worker、任务与尝试等上下文；消息与详情遵循全可见策略明文展示。

### A.1 状态、探测与任务调度

| 错误码 | 触发场景 | 控制面与界面行为 |
| --- | --- | --- |
| `elevation_unsupported` | 目标运行时没有提权适配器，或站点平台不在支持范围 | 站点状态置为 `unsupported`，隐藏提权入口，显式提权请求返回该错误 |
| `runtime_too_old` | 运行时低于支持版本或缺少可匹配的 `priv.core` 变体，例如低于 .NET Framework 3.5 | 站点状态置为 `unsupported`，显示检测到的运行时版本与最低要求 |
| `no_privilege` | 适配器可用，被动探测未发现可用提权路径或所需令牌权限 | 站点状态置为 `no_privilege`，展示缺失条件，显式提权返回该错误，不尝试链 |
| `probe_failed` | 被动探测超时或内部错误 | 站点状态置为 `probe_failed`，保留错误详情，提供重新探测；不创建任务 |
| `elevation_required` | `identity=elevated` 请求到达时站点没有实时高权能力 | 不执行操作，不切换原身份，提示用户显式发起提权任务 |
| `capability_expired` | 能力被目标端判定失效、达到空闲时间、流式版本失效或 worker 换代 | 状态置为 `expired`，终止关联流，传输任务进入 `paused_needs_elevation`，等待显式重新提权或原身份续传 |
| `token_stale` | Windows 令牌在执行前校验失败 | 清空目标端令牌与子插件引用，状态置为 `expired`，不切换身份 |
| `executor_lost` | helper 进程退出、Unix socket 不可连接、目标端执行器消失或 worker 回收 | 状态置为 `expired`，活动任务置为 `interrupted`，流终止 |
| `already_elevated` | 已有活跃能力时再次显式发起提权 | 不创建新任务，响应返回当前 `CapabilityMetadata` 与任务历史 |
| `elevation_job_active` | 站点已有 `queued`、`running` 或 `awaiting_confirmation` 任务时再次发起提权 | 不创建新任务，响应返回现有 `job_id` 与该任务当前状态 |
| `elevation_backoff` | 连续失败达到 3 次且处于 300 秒退避期，请求未携带 `retry=true` | 不创建任务，返回 `retry_after`；界面展示等待时间与“重试提权” |
| `elevation_cancelled` | 任务被用户取消，或单链尝试被取消中止 | 任务置为 `cancelled`，清理目标端，不计入 `fail_streak` |
| `elevation_timeout` | 单链尝试超过 8 秒，或任务总预算 20 秒耗尽 | 清理超时链资源并记录逐链错误；单链超时后按剩余预算继续后续链，预算耗尽时任务置为 `timed_out` |
| `all_chains_failed` | 候选链全部失败且没有剩余候选 | 任务置为 `failed`，状态回到 `elevatable`，累计 `fail_streak`，保留逐链错误 |
| `worker_busy` | 同一共享 worker 上已有其他提权、降权或主动探测操作，或等待确认的任务恢复时锁被占用 | 不排队，不泄露其他站点身份，返回共享上下文忙状态；确认恢复冲突时保持 `awaiting_confirmation` 供用户稍后重试 |
| `chain_confirmation_required` | 确认请求未包含任何待确认危险链，或包含非待确认链 | 确认请求整体拒绝，任务保持 `awaiting_confirmation` |
| `confirmation_stale` | 资产摘要、候选或 worker epoch 已变化，旧确认不再匹配 | 丢弃旧确认记录，返回最新待确认链，任务保持或重新进入 `awaiting_confirmation` |
| `cannot_unelevate_existing_root` | 对 `existing_root` 站点调用降权接口 | 不修改状态，保持 `elevated`；界面不展示降权操作 |

### A.2 资产、链与执行器

| 错误码 | 触发场景 | 控制面与界面行为 |
| --- | --- | --- |
| `payload_transport_unsupported` | 站点流量配置无法承载分片资产载荷 | 在任务创建与链尝试前失败，提示调整流量配置或部署，不执行链 |
| `asset_stage_failed` | 资产传输超时、暂存区容量不足或目标端写入失败 | 任务失败并记录逐资产错误，不执行未暂存链 |
| `asset_checksum_mismatch` | 暂存载荷大小或 sha256 与资产登记不一致 | 拒绝暂存，记录摘要与错误，重新获取构建产物 |
| `chain_asset_mismatch` | 尝试执行的链 ID、摘要与当前候选或暂存记录不一致 | 拒绝该次尝试，刷新候选与资产状态，要求用户重新发起任务 |
| `asset_not_staged` | `exec` 目标子插件或链资源不在暂存区 | 只读操作由控制面重新暂存并重试一次；修改型操作由调用方决定是否重试 |
| `executor_limited` | 当前执行器能力矩阵不支持请求的操作组，例如 sh helper 上的文件操作 | 不执行、不切换原身份；界面显示受限提示，提供显式原身份执行或更换提权路径 |
| `no_impersonation_privilege` | 当前进程缺少令牌模拟或主令牌相关权限 | 对应链尝试失败并继续下一条候选，记录缺失权限 |
| `spooler_stopped` | Print Spooler 未运行或管道不可用 | 依赖 Spooler 的链失败，继续下一条候选 |
| `efsrpc_unavailable` | EFSRPC 接口不可用或调用失败 | 对应链失败，继续下一条候选 |
| `dcom_activation_denied` | DCOM 激活被拒绝、超时或对象不可用 | 对应链失败，继续下一条候选 |
| `not_vulnerable` | 版本、内核或补丁状态不满足链前置条件 | 对应链失败或标记不可用，继续下一条候选 |
| `no_sudo_nopasswd` | `sudo -n` 无法免密执行或权限不满足 | `sudo` 链失败，继续下一条候选 |
| `transport_unavailable` | 容器逃逸链没有可用的宿主传输通道，或链声明通道无法建立 | 候选不可用或链尝试失败，不执行宿主范围操作 |
| `helper_auth_failed` | helper 认证 token 不匹配或会话已失效 | 目标端关闭连接、终止 helper；提权阶段返回链失败，执行阶段使能力失效并置为 `expired` |
| `helper_peer_rejected` | `SO_PEERCRED` 校验的连接 UID 与站点进程 UID 不一致 | 拒绝连接并记录审计；重复出现时终止 helper 并置为 `expired` |
| `child_plugin_error` | 已暂存子插件返回错误或抛出异常 | 保留当前能力与令牌状态，返回子插件明文错误，不清理能力 |

### A.3 执行路由与接口边界

| 错误码 | 触发场景 | 控制面与界面行为 |
| --- | --- | --- |
| `path_outside_allowed_roots` | 文件单次、声明式、流式、临时分片或符号链接解析后的真实路径超出站点 `allowed_roots` | 控制面与目标端均拒绝，不执行操作，展示拒绝路径与站点白名单 |
| `internal_plugin` | 通用 WebAPI 或 MCP 插件接口尝试加载、执行、卸载 `priv.core` 或 adapter 内部插件 | 拒绝请求并记录审计；提权操作只能经专用权限接口或工具 |
| `invalid_preferences` | 偏好请求包含未知字段、不支持的设置或超出范围的值 | 整体拒绝，不部分写入，返回字段级原因 |

## 附录 B：状态机

### B.1 站点提权状态

| 当前状态 | 事件 | 下一状态 | 说明 |
| --- | --- | --- | --- |
| `unknown` | 首次成功握手、打开工作台或状态查询触发被动探测 | `probing` | 单飞执行，不阻塞业务调用 |
| `probing` | 无适配器或运行时过低 | `unsupported` | 返回 `elevation_unsupported`/`runtime_too_old` |
| `probing` | 被动探测超时或失败 | `probe_failed` | 可重新触发 |
| `probing` | 适配器可用且无提权路径 | `no_privilege` | 展示缺失条件 |
| `probing` | 存在候选链 | `elevatable` | 仍需用户显式发起任务 |
| `probing` | 检测到 `euid=0` 或高权原身份 | `elevated` | `technique=existing_root`，不显示提权与降权 |
| `probing` | 检测到活跃能力需要校验 | `elevated` 或 `expired` | 目标端 `status` 返回有效或失效 |
| `unsupported`、`no_privilege`、`probe_failed` | 端点、PSK、运行时变化或用户重新探测 | `probing` | 环境变化后重新评估 |
| `elevatable` | 显式 `elevate` 创建任务 | `elevating` | 仅手动接口触发 |
| `elevating` | 下一条候选为未确认危险链 | `awaiting_confirmation` | 安全链已尝试完毕，不执行未确认链 |
| `elevating` | 链成功并建立能力 | `elevated` | 写入 `CapabilityMetadata`，清零失败计数 |
| `elevating` | 资产暂存失败、全部失败、超时、取消且无能力建立 | `elevatable` | 任务进入 `failed`、`timed_out` 或 `cancelled` |
| `awaiting_confirmation` | 有效确认所选危险链并获取共享 worker 锁 | `elevating` | 按确认集合继续，未确认链跳过；锁冲突保持等待确认 |
| `awaiting_confirmation` | 取消任务 | `elevatable` | 不计入 `fail_streak` |
| `awaiting_confirmation` | worker epoch、运行时、端点或会话变化 | `elevatable` 或 `probing` | 任务 `interrupted`，旧确认清空 |
| `elevated` | 显式降权成功（非 `existing_root`） | `elevatable` | 清理令牌、helper、管道与暂存能力 |
| `elevated` | `status` 校验失效、令牌过期、helper 空闲退出、worker 换代 | `expired` | 不自动重新创建提权任务 |
| `expired` | 工作台打开、窗口聚焦、状态查询或显式提权触发被动探测 | `probing` | 探测只更新候选，不执行链 |
| 任意状态 | 站点归档 | `unknown` | 取消活动任务、清理确认记录，归档期间拒绝新任务 |
| 任意状态 | 站点端点、PSK、运行时或凭据变更 | `probing` | 旧能力、任务与确认失效后重新被动探测 |

约束：

- 进入 `elevating` 只能由显式提权接口创建任务或待确认任务恢复触发；握手、业务执行、重连、探测、降权与 worker 回收均无进入 `elevating` 的转换。
- `existing_root` 始终保持 `elevated`，仅在 worker 重建或重新探测后更新身份信息。
- `expired` 不自动创建提权任务；被动探测只影响展示与候选状态。

### B.2 提权任务状态

| 当前状态 | 事件 | 下一状态 | 说明 |
| --- | --- | --- | --- |
| `queued` | 候选资产暂存完成并开始链处理 | `running` | 从此时开始计算链执行预算，目标端一次只执行一条链 |
| `queued` | 资产暂存失败 | `failed` | 记录逐资产错误，状态回到 `elevatable` |
| `queued` | 用户取消 | `cancelled` | 释放 worker 锁，清理已暂存资产引用 |
| `queued` | 控制面重启或站点上下文变化 | `interrupted` | 不恢复执行 |
| `running` | 下一条候选为未确认危险链 | `awaiting_confirmation` | 已有标准链尝试与错误完整保留 |
| `running` | 单链成功建立能力 | `succeeded` | 状态置为 `elevated`，清零 `fail_streak` 与 `retry_after` |
| `running` | 候选全部失败 | `failed` | 记录 `all_chains_failed` 与逐链错误 |
| `running` | 总预算耗尽 | `timed_out` | 清理当前链资源，记录 `elevation_timeout` |
| `running` | 用户取消 | `cancelled` | 清理未完成链，不计入 `fail_streak` |
| `running` | worker epoch、会话、端点或运行时变化，或控制面重启 | `interrupted` | 旧能力与旧确认失效 |
| `awaiting_confirmation` | 有效确认所选危险链并获取共享 worker 锁 | `running` | 继续执行已确认链，跳过未选链；锁冲突保持等待确认 |
| `awaiting_confirmation` | 用户取消 | `cancelled` | 清理等待状态，不计入 `fail_streak` |
| `awaiting_confirmation` | 资产摘要、候选或 worker epoch 变化 | `interrupted` | 旧确认失效，由新任务重新请求确认 |
| `awaiting_confirmation` | 撤销确认 | `awaiting_confirmation` | 清除已记录确认供后续任务使用，不改变当前任务 |
| `succeeded`、`failed`、`cancelled`、`timed_out`、`interrupted` | 无 | 终态 | 后续尝试必须由用户显式创建新任务 |

约束：

- 单站点同一时刻最多一个非终态任务；同一共享 worker 域同一时刻最多一个持有锁的提权、降权或主动探测操作。任务在 `queued` 与 `running` 持有 worker 锁，在 `awaiting_confirmation` 释放锁。
- `fail_streak` 仅在任务以 `failed` 或 `timed_out` 结束时递增；`succeeded` 清零；`cancelled`、`interrupted` 与等待确认时间不递增。
- 单链失败不终止任务，控制面按候选顺序继续；等待用户确认时间与 worker 忙返回时间不计入 20 秒链执行预算。
- 任务响应与尝试记录包含逐链状态、耗时、错误码与身份元数据。

## 附录 C：站点提权配置与请求示例

站点创建时固定使用手动模式，`trigger_mode` 由服务端返回，禁止客户端修改。

```json
{
  "site_id": "site-01",
  "name": "Linux .NET 站点",
  "runtime": "dotnet",
  "allowed_roots": ["/var/www/app", "/tmp/noone-site-01"],
  "privilege": {
    "trigger_mode": "manual",
    "preferences": {
      "allow_fileless_only": false,
      "allow_cve_chains": false,
      "allow_container_escape": false,
      "chain_limit": 4,
      "budget_ms": 20000
    }
  }
}
```

偏好默认值与取值范围：

| 字段 | 默认值 | 范围与说明 |
| --- | --- | --- |
| `allow_fileless_only` | `false` | 开启后只保留 `fileless=true` 的链 |
| `allow_cve_chains` | `false` | 开启后 `cve` 链进入候选，执行前仍逐链确认 |
| `allow_container_escape` | `false` | 开启后 `container_escape` 链进入候选，执行前仍逐链确认且必须有可用传输通道 |
| `chain_limit` | `4` | 1–4，任务候选上限 |
| `budget_ms` | `20000` | 1000–20000，链执行总预算，不含等待确认时间 |

偏好修改请求：

```json
PUT /api/sites/site-01/privilege/preferences
{
  "allow_fileless_only": true,
  "allow_cve_chains": false,
  "allow_container_escape": false,
  "chain_limit": 3,
  "budget_ms": 18000
}
```

包含未知字段的请求被拒绝：

```json
{
  "unknown_field": true,
  "allow_cve_chains": true
}
```

响应错误码为 `invalid_preferences`，偏好保持原值。显式提权请求只包含重试标志，候选链由控制面生成：

```json
POST /api/sites/site-01/privilege/elevate
{
  "retry": false
}
```

等待危险链确认时，仅提交从当前待确认集合勾选的链：

```json
POST /api/sites/site-01/privilege/jobs/job-01/confirm
{
  "chains": [
    {"id": "priv.linux.pkexec", "sha256": "<hex>"}
  ]
}
```

## 附录 D：文件清单

### D.1 新增文件

| 路径 | 内容 |
| --- | --- |
| `internal/privilege/types.go` | `CapabilityMetadata`、`WorkerRef`、身份模式、操作组、任务与尝试类型 |
| `internal/privilege/detect.go` | 探测结果解析、宿主与容器规范化 |
| `internal/privilege/state.go` | 站点状态机与持久字段换算 |
| `internal/privilege/chains.go` | 候选过滤、偏好、排序与资产选择 |
| `internal/privilege/jobs.go` | 手动任务编排、确认暂停、取消、退避、预算 |
| `internal/privilege/worker_scope.go` | 共享 worker 域键、锁、epoch 失效传播 |
| `internal/privilege/routing.go` | 身份路由、能力矩阵检查、结构化错误 |
| `internal/privilege/session.go` | `EndpointSession` 包装、声明式/流式/异步拦截 |
| `internal/privilege/errors.go` | 错误码定义与封装 |
| `internal/privilege/{state,chains,jobs,worker_scope,routing,session}_test.go` | 集成测试 |
| `internal/assets/privassets.go` | 链、helper 与 adapter 资产登记、摘要、变体选择 |
| `internal/assets/privassets_test.go` | 资产解析、摘要、大小与变体测试 |
| `internal/guardrails/privassets_guardrails_test.go` | `TestPrivChainsCoveredByBuild`、内部插件拒绝、操作组声明护栏 |
| `internal/store/site_privileges.go` | 提权表 CRUD、任务、尝试、确认与清理查询 |
| `internal/store/site_privileges_test.go` | 存储与迁移集成测试 |
| `internal/app/privilege.go` | 应用层提权服务、WebAPI 与 MCP 共用用例入口 |
| `internal/app/privilege_test.go` | 应用层集成测试 |
| `internal/webapi/privilege.go` | 权限路由处理、参数校验、审计动作 |
| `internal/webapi/privilege_test.go` | 路由、鉴权、审计与错误契约测试 |
| `internal/mcpserver/privilege_tools.go` | 8 个权限工具注册、作用域与站点授权 |
| `internal/mcpserver/privilege_tools_test.go` | MCP 工具契约、站点作用域与错误测试 |
| `plugins/priv_core/dotnet/PrivCorePlugin.cs` | 插件入口与动作分发 |
| `plugins/priv_core/dotnet/PrivEngine.cs` | 探测、单链尝试、状态、执行与降权编排 |
| `plugins/priv_core/dotnet/AssetStore.cs` | 按 worker epoch 与摘要暂存资产 |
| `plugins/priv_core/dotnet/TokenBroker.cs` | 令牌复制、校验与释放 |
| `plugins/priv_core/dotnet/ChildPluginHost.cs` | 子插件程序集加载、缓存与调用 |
| `plugins/priv_core/dotnet/HelperProtocol.cs` | helper 长度前缀 JSON 协议与 base64 转换 |
| `plugins/priv_core/dotnet/NativeMethods.cs` | Windows 与 Linux P/Invoke |
| `plugins/priv_core/dotnet/LinuxHelperClient.cs` | Unix socket 连接、认证、空闲与清理 |
| `plugins/priv_core/dotnet/PrivCorePlugin.csproj` | .NET Framework 3.5 构建 |
| `plugins/priv_core/dotnet/PrivCorePluginModern.csproj` | .NET 8 构建 |
| `plugins/priv_core/php/PrivCorePlugin.php` | PHP adapter，阶段 7 |
| `plugins/priv_core/java/PrivCorePlugin.java` | Java adapter，阶段 7 |
| `plugins/priv_core/node/priv_core.js` | Node adapter，阶段 7 |
| `plugins/priv_chains/windows/{debug,efs,sweet,bad,print,god,legacy}/*Chain.cs`、`shared/ChainRuntime.cs` | Windows 链与共享运行时 |
| `plugins/priv_chains/linux/{sudo,suid,cap,docker,cron,pkexec,sudo_cve,dirtypipe,overlayfs,glibc,nftables,cgroup,hostmount,runc}/chain.py` | Linux 链脚本 |
| `plugins/priv_chains/linux/helper/helper.py`、`helper/helper.sh`、`helper/protocol.py` | Linux helper 与协议实现 |
| `frontend/src/components/sites/PrivilegeBadge.tsx` | 紧凑身份与状态徽章 |
| `frontend/src/components/privilege/PrivilegeCard.tsx` | 权限卡片、偏好、探测、任务与确认记录 |
| `frontend/src/components/privilege/PrivilegeIdentityBar.tsx` | 工作台统一身份控件 |
| `frontend/src/components/privilege/ElevationJobPanel.tsx` | 任务进度、预算、取消与尝试历史 |
| `frontend/src/components/privilege/ChainConfirmDialog.tsx` | 危险链逐链确认对话框 |
| `frontend/src/lib/privilege.ts` | 权限类型与状态辅助函数 |
| `frontend/src/lib/privilegeErrors.ts` | 错误码到界面说明的映射 |
| `e2e/tests/privilege.spec.ts` | 提权端到端场景 |
| `tests/interop/privilege_contract_test.go` | 链元数据、helper 协议与字段契约互操作测试 |
| `tests/integration/privilege_controlplane_test.go` | 手动任务、路由、共享 worker、离线与生命周期集成测试 |
| `tests/integration/privilege_helper_contract_test.go` | helper 能力协商、字节协议与现有插件语义一致性测试 |
| `tests/integration/privilege_linux_test.go` | Linux 矩阵测试 |
| `tests/integration/privilege_windows_test.go` | Windows 矩阵测试 |
| `docs/subsystems/privilege-runtime.md` | 落地后的提权运行子系统参考 |

### D.2 修改文件

| 路径 | 改动 |
| --- | --- |
| `internal/app/app.go` | 握手后被动探测、会话包装、站点生命周期清理、诊断执行身份 |
| `internal/app/comm_features.go` | `log.tail` 身份路由与能力失效处理 |
| `internal/app/transfers.go` | 异步传输身份快照、能力失效暂停与显式续传 |
| `internal/app/activity_details.go` | 提权审计动作与详情展示数据 |
| `internal/app/site_cache.go`、`internal/store/site_cache.go`、`site_cache_test.go` | 离线视图身份快照、缓存身份字段与默认清理策略 |
| `internal/app/guardrails_test.go` | 手动模式与生命周期护栏 |
| `internal/cmdexec/cmdexec.go` | 显式身份请求参数与结果身份元数据 |
| `internal/fsmanager/fsmanager.go` | 单次、声明式、流式路由身份与受限/失效错误透传 |
| `internal/procnet/procnet.go` | 进程与网络采集的身份参数及受限错误 |
| `internal/store/store.go` | Schema 10 迁移与备份 |
| `internal/store/nnep2_schema.go`、`nnep2_schema_test.go` | `priv.core` 与 adapter 能力登记 |
| `internal/store/cmd_exec_history.go`、`cmd_exec_history_test.go` | 命令历史 `privilege_json` |
| `internal/store/guardrails_test.go` | 迁移、级联与历史表护栏 |
| `internal/assets/variants.go`、`variants_test.go` | `priv.core` 与 adapter 变体、内部插件标记 |
| `internal/assets/dist/sources.sha256` | 新增源码与产物摘要 |
| `internal/webapi/routes.go` | 权限路由注册、`Category: "privilege"` 与审计动作 |
| `internal/webapi/transfers.go` | 传输身份字段、暂停状态与续传接口语义 |
| `internal/webapi/guardrails_test.go` | 路由审计、会话鉴权与文档同步护栏 |
| `internal/mcpserver/tools.go`、`mcpserver.go` | 作用域、站点授权、执行工具 `identity` 参数、`priv.core` 隔离与投影 |
| `internal/mcpserver/contract_test.go`、`guardrails_test.go` | 工具契约、作用域投影、内置插件覆盖与工具数量断言 |
| `internal/guardrails/plugin_matrix_guardrails_test.go` | 全插件矩阵与内部插件操作组护栏 |
| `tests/integration/dotnet_matrix_helpers_test.go`、`dotnet_plugin_matrix_helpers_test.go` | `priv.core` 变体映射、全动作子用例、生命周期缓存检查 |
| `tests/integration/dotnet_mono_matrix_integration_test.go`、`dotnet_aspnetcore_matrix_integration_test.go`、`plugin_matrix_assertions_test.go` | `priv.core` 矩阵场景与断言 |
| `tests/integration/tomcat_matrix_integration_test.go`、`java_plugin_matrix_helpers_test.go`、`node_matrix_integration_test.go`、`node_plugin_matrix_helpers_test.go`、`php_matrix_helpers_test.go`、`php_plugin_matrix_helpers_test.go`、`php_sapi_matrix_integration_test.go` | 阶段 7 adapter 变体映射、全动作子用例、生命周期与 PHP APCu 覆盖 |
| `tests/interop/plugin_interop_test.go`、`interop_test.go` | 链与 helper 互操作用例 |
| `scripts/build-assets.sh` | `priv.core`、链、helper 与 ELF 资源构建、校验与大小断言 |
| `frontend/src/api.ts`、`frontend/src/types.ts` | 权限 API、任务、确认、偏好与历史身份类型 |
| `frontend/src/lib/i18n.tsx`、`errors.ts`、`windowSync.ts` | 文本、错误映射与跨窗口事件 |
| `frontend/src/components/SiteWorkspaceWindow.tsx` | 统一身份控件、任务面板与离线模式 |
| `frontend/src/components/sites/siteBadges.tsx`、`SitesTable.tsx`、`SiteInspectorSheet.tsx` | 徽章、列表列、检查面板入口 |
| `frontend/src/components/TerminalView.tsx` | 身份条、单命令入口、提权后重试、历史身份 |
| `frontend/src/components/FileManagerView.tsx` | 当前身份、`allowed_roots` 错误与显式重试 |
| `frontend/src/components/FileTransfersView.tsx` | 身份快照、暂停与续传 |
| `frontend/src/components/ProcNetView.tsx` | 身份、受限提示与重新采集 |
| `frontend/src/components/DiagnosticsView.tsx` | 默认原身份采集、高权重新采集与结果身份 |
| `frontend/src/components/MCPView.tsx` | 新作用域、高风险提示与工具清单 |
| `frontend/src/components/audit/auditMeta.ts`、`audit/ActivityDetailSheet.tsx` | 提权审计动作与详情 |
| `e2e/tests/cached-replay.spec.ts`、`traffic-profile.spec.ts` | 离线身份展示与工具数量断言 |
| `docs/subsystems/README.md`、`storage-secrets.md`、`webapi-mcp.md`、`desktop-frontend.md`、`connectors-plugins.md`、`nnep-protocol.md`、`packaging-lab.md` | 子系统参考同步 |
| `docs/plans/privilege-runtime-implementation.md` | 实施过程中的契约与阶段同步 |

# .NET 代码执行（`dotnet_exec`）

本文记录 `.NET` 站点代码执行工作台（`dotnet_exec`）的架构设计、连接器微内核原语、运行时分级、五面板插件实现、控制面/存储/WebAPI/MCP/OPSEC 契约以及安全边界。

| 面板 / 能力 | 插件 ID | 版本 | 源文件 |
| --- | --- | --- | --- |
| 程序集装载与执行 | `dotnet.assembly` | `1.0.0` | [`DotNetAssemblyPlugin.cs`](../../plugins/dotnet_assembly/dotnet/DotNetAssemblyPlugin.cs) |
| C# 源码片段编译执行 | `dotnet.snippet` | `1.0.0` | [`DotNetSnippetPlugin.cs`](../../plugins/dotnet_snippet/dotnet/DotNetSnippetPlugin.cs) |
| C-ABI 原生库调用与内存操作 | `dotnet.interop` | `1.0.0` | [`DotNetInteropPlugin.cs`](../../plugins/dotnet_interop/dotnet/DotNetInteropPlugin.cs) |
| 依赖包（`.dll`/`.zip`/`.nupkg`）挂载 | `dotnet.bundle` | `1.0.0` | [`DotNetBundlePlugin.cs`](../../plugins/dotnet_bundle/dotnet/DotNetBundlePlugin.cs) |
| 隔离原生 Helper 与 Shellcode / PE | `dotnet.native_loader`（内部实现 `dotnet.native.helper`） | `1.0.0` | [`DotNetNativeHelperPlugin.cs`](../../plugins/dotnet_native_helper/dotnet/DotNetNativeHelperPlugin.cs) |

## 1. 连接器微内核原语（`NoOneConnector`）

[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs) 维持 [`ProtocolVer`](../../connectors/dotnet/NoOneConnector.cs) 为 `4`（NNEP/4.0），不在连接器内嵌入编译器、程序集解析器、归档解析器或原生加载业务逻辑，仅提供三项通用微内核原语，并将插件缓存字节上限 [`MaxCacheBytes`](../../connectors/dotnet/NoOneConnector.cs) 从 `2 MiB` 提升至 `4194304` 字节（`4 MiB`），同时在 [`TestLightweightDefaultConnectorsAndAdapters`](../../internal/guardrails/arch_test.go) 与 [`build-assets.sh`](../../scripts/build-assets.sh) 中将 `NoOneConnector.dll` / `NoOneConnector_net8.dll` 的体积上限设为 `44,032` 字节（43 KiB）；各目标引导存根仍受 [`TestBootstrapStubContainsNoConnectorCoreAndFitsBudget`](../../internal/guardrails/arch_test.go) 的 `24,576` 字节预算约束。

为控制编译体积，[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs) 不使用 C# Lambda、闭包类、`yield` 迭代器与匿名类型，确保 `net35` 与 `net8` 双变体稳定保持在 43 KiB 预算内。

### 1.1 共享宿主上下文 `hostCtx`

[`HandlePluginExec`](../../connectors/dotnet/NoOneConnector.cs) 在每次插件调用时构造连接器级 `hostCtx`（纯 `mscorlib` `Dictionary<string, object>`）：

- 标准插件（包括 `dotnet.assembly`、`dotnet.snippet`、`dotnet.interop`、`dotnet.bundle`、`dotnet.native.helper`）接收 `new object[] { "exec", args, o, hostCtx }`；
- 保留 `_hostHook` 的插件（`dotnet.container.*` 与 `dotnet.config_audit`）在 `ctx[3]` 保持 `_hostHook` 不变，并将 `hostCtx` 置于 `ctx[4]`（`new object[] { "exec", args, o, _hostHook, hostCtx }`）。

`hostCtx` 固定包含四个键：

- `"host_id"`（`string`）：`"host_" + _bootInstanceId`，随连接器实例重载或宿主进程重启变化；
- `"plugin_id"`（`string`）：当前执行的插件 ID；
- `"services"`（`Dictionary<string, object>`）：连接器作用域共享服务注册表，跨插件通过 `lock (services)` 互斥同步，用于注册 `bundle:<bnd_id>` 与 `tools:interop` 等纯 `mscorlib` 桥接对象；
- `"blob"`（`object`）：私有 [`HostBlobBridge`](../../connectors/dotnet/NoOneConnector.cs) 实例，通过 `Equals(object[])` 提供零外部类型依赖的跨上下文（ALC / AppDomain）分片读取能力，支持 `"take"`（读取后移除）、`"read"`（读取不移除）与 `"release"`（显式释放）。

### 1.2 通用分片暂存 `blob_stage`

[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs) 新增三项分片 `Dispatch` 操作，配合配额约束（单 Blob 上限 `32 MiB`、总活动 Blob 上限 `64 MiB`、最多 `8` 个并发会话、单片上限 `256 KiB`、默认 TTL `10` 分钟、最大 TTL `15` 分钟）：

- [`HandleBlobBegin`](../../connectors/dotnet/NoOneConnector.cs)（`op = "blob_begin"`）：校验 `total_size` 与配额，返回 `blob_<16hex>` 及 `max_chunk_bytes`（`262144`）；
- [`HandleBlobAppend`](../../connectors/dotnet/NoOneConnector.cs)（`op = "blob_append"`）：强制校验连续偏移 `offset == Written` 与非空分片长度，完成接收时校验可选 32 字节/64 位十六进制 SHA-256（失配即销毁会话并返回 `digest_mismatch`），同时刷新 TTL；
- [`HandleBlobAbort`](../../connectors/dotnet/NoOneConnector.cs)（`op = "blob_abort"`）：主动释放暂存字节并扣减配额。

每次 `handshake`、`plugin_list`、`plugin_pin` 与 `blob_*` 调用都会顺带清扫过期会话，连接器关闭（[`ShutdownConnector`](../../connectors/dotnet/NoOneConnector.cs)）时清空全部活动 Blob。Go 会话层 [`plugin_client.go`](../../internal/comm/session/plugin_client.go) 提供 [`BlobBegin`](../../internal/comm/session/plugin_client.go)、[`BlobAppend`](../../internal/comm/session/plugin_client.go)、[`BlobAbort`](../../internal/comm/session/plugin_client.go) 与自动分片 [`UploadBlob`](../../internal/comm/session/plugin_client.go)（标记上传请求类，任意分片失败即发起 best-effort `BlobAbort`）。

### 1.3 插件钉选保活 `pinned` 与 `plugin_pin`

- [`HandlePluginLoad`](../../connectors/dotnet/NoOneConnector.cs) 与带 `cache=true` 的 [`HandlePluginExec`](../../connectors/dotnet/NoOneConnector.cs) 接受可选 `pinned`（`bool`）标志；
- [`HandlePluginPin`](../../connectors/dotnet/NoOneConnector.cs)（`op = "plugin_pin"`）与 Go 会话方法 [`PluginPin`](../../internal/comm/session/plugin_client.go) 可按插件 ID 动态更新钉选状态；
- [`PutPlugin`](../../connectors/dotnet/NoOneConnector.cs) 在执行 LRU 淘汰时跳过 `Pinned == true` 的条目；
- [`UnloadPlugins`](../../connectors/dotnet/NoOneConnector.cs) 在 `id == "*"` 且 `includeInternal == false` 时保留已钉选与特权内部插件，仅在显式指定 `plugin_id` 卸载或 `internal=true` / `ShutdownConnector` 时清理；
- [`HandlePluginList`](../../connectors/dotnet/NoOneConnector.cs) 在 `plugin_details` 中返回各缓存项的 `pinned` 状态。

### 1.4 握手能力与旧版连接器回退

[`Capabilities`](../../connectors/dotnet/NoOneConnector.cs) 与 [`capabilities.go`](../../internal/comm/handshake/capabilities.go) 新增 `"host_ctx"`、`"blob_stage"`、`"plugin_pin"`（均为 `bool`）及 `"host_id"`（`string`），并在 [`EncodeResponseMap`](../../internal/comm/handshake/capabilities.go)、[`DecodeResponse`](../../internal/comm/handshake/capabilities.go) 与 [`HasCapability`](../../internal/comm/handshake/capabilities.go) 中同步编解码。当目标运行未升级的旧版连接器（`HostCtx == false` 或 `BlobStage == false`）时，控制面继续允许 `<= 512 KiB` 的无状态内联程序集与默认 CodeDom/内联片段，对依赖 `blob_stage` 分片、Roslyn 包安装、`parent.kind = "bundle"` 或 `tools:interop` 桥接的请求返回 `connector_upgrade_required`（HTTP `412`）。

## 2. 运行时分级、`diag.sys_info` 扩展与状态聚合

### 2.1 三档运行时分级与双变体构建

连接器握手上报 [`RuntimeTierNet35`](../../internal/comm/handshake/capabilities.go)（`net35`）、[`RuntimeTierNet45`](../../internal/comm/handshake/capabilities.go)（`net45` IIS / Mono）与 [`RuntimeTierNet8`](../../internal/comm/handshake/capabilities.go)（`net8` ASP.NET Core）三档运行时分级。四个新公开插件在 [`variants.go`](../../internal/assets/variants.go) 中均注册为 `net35-universal` 与 `net8-universal` 两个变体（以及 `net35` `LangVersion=3` 与 `net8.0` `NET8_MODERN` 双工程），并通过 [`build-assets.sh`](../../scripts/build-assets.sh) 的本地 SDK 与 Docker `mcr.microsoft.com/dotnet/sdk:8.0-alpine` 双构建路径打包嵌入 `internal/assets/dist/plugins/`。

| 插件 ID | `net35` / `net45` 行为边界 | `net8` 行为边界 |
| --- | --- | --- |
| `dotnet.assembly` | 加载进当前 `AppDomain`（`unload_supported=false`、`resident_until_recycle=true`）；拒绝 `bcl_only`/`bundle` 父上下文 | 独立可回收 `AssemblyLoadContext`（支持 `unload` 释放内存）；支持 `target_default`、`bcl_only` 与 `bundle` 父上下文 |
| `dotnet.snippet` | 使用目标端 `CSharpCodeProvider`（CodeDom）在可写临时目录编译并立即清理临时文件 | 使用上传至内存可回收 ALC 的 Roslyn 编译器包编译，零第三方 NuGet 依赖 |
| `dotnet.interop` | Windows 使用 `LoadLibraryW`/`GetProcAddress`/`FreeLibrary`，Unix/Mono 使用 `dlopen`/`dlsym`/`dlclose` | 使用 `NativeLibrary.Load`/`GetExport`/`Free`（保留 P/Invoke 回退），`DynamicMethod` + `EmitCalli` 动态调用 |
| `dotnet.bundle` | 挂载进当前 `AppDomain` 并维护可摘除的 `AssemblyResolve` 处理器；通过零依赖 PKZIP 解析器读包 | 为每个 `bnd_*` 创建独立可回收 ALC 与依赖租约，通过 `hostCtx["services"]` 跨插件解析引用 |

### 2.2 `diag.sys_info` 向后兼容扩展

[`DiagSysInfoPlugin.cs`](../../plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.cs) 与 [`diag.go`](../../internal/diag/diag.go) 维持 [`DiagPluginVersion`](../../internal/diag/diag.go) 为 `"1.0.0"` 不变，并在原有结构体上补充可选字段：

- [`DotNetDetails`](../../internal/diag/diag.go)（`runtime.details.dotnet`）：`dynamic_code_supported`、`dynamic_code_compiled`、`codedom_available`（仅通过 `CodeDomProvider.IsDefinedLanguage("CSharp")` 反射检查，不启动 `csc.exe`）、`shadow_copy_enabled`；
- [`SecurityContext`](../../internal/diag/diag.go)（`security_context`）：`fully_trusted`（.NET 4+/Core 下反射读取 `AppDomain.IsFullyTrusted`）；
- [`HostInfo`](../../internal/diag/diag.go)（`host`）：`libc_family`（Linux 探测 `/lib/ld-musl-*` 与 `/proc/self/maps` 区分 `"musl"` 与 `"glibc"`）；
- [`MountInfo`](../../internal/diag/diag.go)（`filesystem.mounts[]`）：`noexec`（`include_mounts=true` 时在 Linux 上按 `/proc/self/mountinfo` / `/proc/mounts` 最长前缀匹配挂载标志）。

### 2.3 单一本地聚合事实源 `GET /api/sites/{id}/dotnet-exec/status`

[`GetDotNetExecStatus`](../../internal/app/dotnet_exec.go) 与 [`GetDotNetExecStatusWithOptions`](../../internal/app/dotnet_exec.go) 为前端工作台与 MCP `inspect_dotnet_code_exec` 提供统一状态视图，仅在控制面本地聚合以下信息，**不主动发起远端网络探测**：

1. 站点运行态缓存中的握手能力（`runtime_tier`、`host_track`、`host_id`、`connector_primitives`、`pinned_plugins`、活动句柄/租约/包计数）；
2. 控制面最新落盘的 `diag.sys_info` 快照（`runtime_version`、`os_name`、`os_family`、`os_arch`、`bits`、`libc_family`、`fully_trusted`、`dynamic_code_supported`、`dynamic_code_compiled`、`codedom_available`、`shadow_copy_enabled`、`staging_dir`、`staging_noexec`）；
3. 本地 Roslyn 编译器包探测结果（`NOONE_DOTNET_ROSLYN_PACK` 或 `~/.noone/assets/dotnet-code-exec/roslyn-net8/roslyn-net8.zip`）与内嵌 [`ResolveNativeHelperBinary`](../../internal/assets/nativehelper.go) 平台适配状态；
4. 自动生成的环境告警（如旧版连接器缺少 `host_ctx`、`IsDynamicCodeSupported=false`、CodeDom 不可用或暂存挂载含 `noexec`）。

## 3. 五面板插件能力与 Roslyn 编译包

### 3.1 `dotnet.assembly`（程序集检查与执行）

- **载荷输入**：支持 `<= 512 KiB` 内联 `payload`、大于 `512 KiB` 至 `16 MiB` 自动经 `blob_stage` 分片传输的 `blob_id`、片段编译缓存 `artifact_id`（`dna_*`）或已加载句柄 `asm_id`（`asm_*`）。
- **纯托管 PE/IL 预检**：在加载前解析 DOS/PE/CLI 头，校验 `MZ`、`PE\0\0`、CLI DataDirectory[14] 与 `COMIMAGE_FLAGS_ILONLY`（拒绝纯原生 PE `native_image_unsupported`、混合模式程序集 `mixed_mode_unsupported` 与异常镜像 `bad_image_format`），并检查 TFM 兼容性与动态代码支持状态。
- **上下文隔离与异步入口点**：`net8` 支持 `target_default`、`bcl_only` 与 `bundle`（支持单/多 `bundle_id` 租约）；`run_main` 在 `NET8_MODERN` 下直接处理 `Task`/`Task<int>`，在 `net35-universal` 下通过反射 `GetAwaiter().GetResult()` 或 `Wait()`/`Result` 解包在 .NET 4.5+ IIS/Mono 上返回的异步任务（真 CLR 2.0/3.5 返回未知可等待对象时返回 `unsupported_async_entrypoint`）。
- **并发控制台捕获与超时保护**：使用进程级 `Monitor.TryEnter` 串行化 `Console.SetOut`/`SetError` 重定向并在 `finally` 恢复（并发争用返回 `console_capture_busy`），单路输出上限 `160 KiB`；通过后台 `Thread` + `ManualResetEvent.WaitOne` 强制超时（默认 `30s`、上限 `180s`），不使用 `Thread.Abort`。

### 3.2 `dotnet.snippet`（CodeDom / Roslyn 编译与执行）

- **双引擎编译策略**：
  - `net35` / `net45` / Mono：调用 `Microsoft.CSharp.CSharpCodeProvider` 在可写临时目录编译后立即读取字节并删除临时文件，受限环境返回 `compiler_temp_unavailable` / `compiler_exec_failed`；
  - `net8`：插件自身零第三方 NuGet 依赖，通过 `compiler_status` / `compiler_install` / `compiler_uninstall` 管理 Roslyn 编译包。`compiler_install` 接收 `blob_stage` 上传的 `roslyn-net8.zip`，使用 BCL `ZipArchive` 解压至内存并装入可回收 `AssemblyLoadContext`，通过 `Resolving` 回调回退到宿主 TPA 默认上下文以保障 `System.Collections.Immutable`、`System.Reflection.Metadata` 与 `netstandard` 类型一致，然后反射缓存 `CSharpSyntaxTree`、`CSharpCompilation`、`CSharpCompilationOptions` 与 `MetadataReference`。未安装时 `compile`/`run` 返回 `compiler_unavailable`。
- **Roslyn 编译包构建脚本**：[`build-roslyn-pack.sh`](../../scripts/build-roslyn-pack.sh) 使用锁定版本的 `Microsoft.CodeAnalysis.CSharp` `4.8.0`（MIT 许可）在临时目录执行 `dotnet publish` 后仅打包托管 DLL，生成确定性时间戳的 `roslyn-net8.zip`、`manifest.json` 与 `SHA256SUMS` 至 `ROSLYN_PACK_OUT_DIR`（默认 `~/.noone/assets/dotnet-code-exec/roslyn-net8/`）。控制面按环境变量 `NOONE_DOTNET_ROSLYN_PACK` 优先解析，也可在 `compiler/install` 请求中传入 `pack_path` 或 `pack_base64`。
- **模板包装、行号映射、超时约束与产物缓存**：支持 `mode=body`（默认 `capture_console=false`，不抢占全局 `Console.Out`，使用独立 `Print`/`Println` 缓冲输出并注入 `string[] Args`、`Dictionary<string, string> Params`）与 `mode=class`（默认 `capture_console=true`，支持 `allow_default_to_string` 或显式 `method`）。编译与执行超时通过 [`ClampSnippetCompileTimeoutMS`](../../internal/dotnetexec/dotnetexec.go)（默认 `10s`、上限 `30s`）与 [`ClampSnippetExecTimeoutMS`](../../internal/dotnetexec/dotnetexec.go)（默认 `10s`、上限 `60s`）收敛。[`CompileDotNetSnippet`](../../internal/app/dotnet_exec.go) 与 [`RunDotNetSnippet`](../../internal/app/dotnet_exec.go) 维护 `user_line` 偏移映射，并将成功编译的 DLL 字节缓存在内存 `dotNetExecArtifacts`（`dna_*`，TTL `1h`、每站点上限 `16` 份）；当原始编译产物大于 `120 KiB` 或合并响应体超过 `160 KiB` 时，响应省略内联 `assembly_bytes_b64` 并标记 `truncated=true`，保留 `artifact_id` 供 `GET /api/sites/{id}/dotnet-exec/artifacts/{artifactId}` 下载或投喂至 `assembly` / `bundle` 面板。源码上限 `64 KiB`、产物上限 `256 KiB`。

### 3.3 `dotnet.interop`（`DynamicMethod` `EmitCalli` 与跨插件桥接）

- **零额外目标端资产**：`net8` 使用 `NativeLibrary`，`net35`/`net45` 使用 `LoadLibraryW`/`GetProcAddress`/`FreeLibrary`（Windows）或 `dlopen`/`dlsym`/`dlclose`（Linux/macOS/Mono）。凡含 `/`、`\`、`:`、`..` 或以 `.dll`/`.so`/`.dylib`/`.so.` 结尾的库名称（[`InteropLibraryNeedsAllowedRoots`](../../internal/dotnetexec/dotnetexec.go)）均须通过控制面 [`CheckAllowedRoots`](../../internal/dotnetexec/dotnetexec.go) 与目标端规范路径/重解析点校验（越界返回 `path_not_allowed`）。
- **自定义 Trampoline 与即时错误码捕获**：通过 `DynamicMethod` + `ILGenerator.EmitCalli` 生成调用桩并按签名缓存至自定义委托 `CalliInvoker` / `CalliInvokerWithError`（规避 `net35` 仅支持最多 4 参数 `Func<>` 的限制），不产生 `AssemblyBuilder` 泄漏。开启 `capture_last_error=true` 时，直接在 `EmitCalli` 指令后的 IL 流内调用 `GetLastError`（Windows）、`__errno_location`（Linux）或 `__error`（macOS）捕获错误码，避免托管胶水代码覆盖线程局部错误状态。
- **类型、ABI 与非托管内存边界**：单次调用最多 `16` 个参数，支持 `void`、`int8`..`uint64`、`float`、`double`、`bool`（1 字节 C99 `_Bool`）、`bool32`/`winbool`（4 字节 Win32 `BOOL`）、`cstring`（UTF-8）、`wide_string`（UTF-16LE）与 `pointer`/`intptr`，Windows x86 支持 `cdecl` / `stdcall`，支持 `call`/`invoke`、`release_library`/`unload_library`、`release_handle` 与 `list_leases` 动作。非托管内存操作（`alloc`、`free`、`alloc_string`、`read_memory`、`write_memory`、`read_string`、`write_string`、`read_cstring`、`write_cstring`）限制单块 `<= 16 MiB`、活跃总分配 `<= 64 MiB`、单次读取 `<= 160 KiB`。
- **跨插件 `tools:interop` 服务**：在 `hostCtx["services"]["tools:interop"]` 注册纯 `mscorlib` 分发器，向其它插件提供 `has`/`describe`/`acquire`/`invoke`/`release`/`status` 与消费者租约计数；句柄仍有活跃租约时拒绝非 `force` 卸载（`handle_in_use`）。

### 3.4 `dotnet.bundle`（多格式程序集包与依赖解析）

- **双装载模式与配额**：
  - **磁盘模式**：经 `allowed_roots` 与规范路径校验后以只读共享流按需读取 `.dll`/`.exe`/`.zip`/`.nupkg`（单包 `<= 128 MiB`、最多 `8192` 条目、解压总计 `<= 512 MiB`），不向磁盘解包；
  - **内存模式**：支持 `<= 256 KiB` 内联或 `blob_stage` 上传至 `16 MiB`（插件侧限制 `MaxMemBlobBytes = 16 MiB`，最多 `4096` 条目、解压总计 `<= 64 MiB`）；
  - 双模式均复用 [`ArchivePackPlugin.cs`](../../plugins/archive_pack/dotnet/ArchivePackPlugin.cs) 的零依赖 PKZIP 中央目录解析模式，严格校验单程序集 `<= 64 MiB`、累计加载 `<= 256 MiB`、压缩比 `<= 200:1`、CRC32、ZIP-slip、NUL 字节、重复条目与符号链接条目。
- **`.nupkg` TFM 筛选与跨插件解析**：自动按目标框架优先级挑选 `lib/<tfm>/*.dll`（支持显式 `tfm` 覆盖），忽略 `runtimes/` 原生资产与 `.nuspec`。在 `net8` 上为每个 `bnd_*` 创建可回收 `BundleAlc` 并通过 `hostCtx["services"]["bundle:" + bndId]` 提供 `resolve_assembly_bytes`、`list_assembly_bytes`、`acquire_lease`、`release_lease` 与 `get_alc`；被子程序集或其它 bundle 租约引用时拒绝非 `force` 卸载（`bundle_in_use`）。在 `net35`/`net45` 上向 `AppDomain.AssemblyResolve` 注册作用域解析器并在卸载时摘除。

### 3.5 `dotnet.native_loader`（复用 `DotNetNativeHelperPlugin`）

工作台第 5 个面板直接复用已有的 [`DotNetNativeHelperPlugin.cs`](../../plugins/dotnet_native_helper/dotnet/DotNetNativeHelperPlugin.cs)、6 平台确定性 C helper 资产（[`nativehelper.go`](../../internal/assets/nativehelper.go)）与 [`dotnet_native.go`](../../internal/app/dotnet_native.go) / [`dotnet_native.go`](../../internal/webapi/dotnet_native.go) 链路，不重复注册路由或 MCP 工具：

- **分片载荷与平台缓存**：[`ExecuteDotNetNativeShellcode`](../../internal/app/dotnet_native.go) 与 [`ExecuteDotNetNativePE`](../../internal/app/dotnet_native.go) 在载荷或 helper 超过 `512 KiB` 且连接器具备 `blob_stage` + `host_ctx` 时自动经 `payload_blob_id` / `helper_blob_id` 分片传输（旧版连接器返回 `connector_upgrade_required`），并优先复用本地最新 `diag.sys_info` 快照缓存的 OS/架构/位宽信息，仅在缺失时回退远端 `native_probe`；
- **`in_process` 模式与明确确认**：`exec_shellcode` 支持 `execution_mode = "in_process"`，但控制面与目标端双端强制要求 `confirm_in_process = true`（缺省仍为隔离进程 `"helper"` 模式，未确认返回 `invalid_argument`）。进程内路径先通过 `DynamicMethod`/`EmitCalli` 校验动态代码可用性，在 Windows 使用 `VirtualAlloc` + `FlushInstructionCache` + `VirtualProtect(RX)`，在 macOS 优先尝试 W^X `mmap(RW)` + `sys_icache_invalidate` + `mprotect(RX)`，失败后回退 `MAP_JIT` 与 `pthread_jit_write_protect_np` 切换，并在异常/不可用时返回结构化 `mem_protect` / `dynamic_code_unsupported` 错误；
- **统一历史记录**：每次 `probe`、`shellcode`、`pe` 执行均调用 `persistDotNetNativeHistory` 写入 `site_dotnet_exec_history`（`panel = "native"`）。

## 4. 控制面、SQLite 存储、WebAPI、OPSEC 与 MCP 边界

### 4.1 控制面生命周期与状态同步

控制面共享逻辑位于 [`dotnetexec.go`](../../internal/dotnetexec/dotnetexec.go)，应用服务位于 [`dotnet_exec.go`](../../internal/app/dotnet_exec.go)、[`dotnet_exec_bundle.go`](../../internal/app/dotnet_exec_bundle.go)、[`dotnet_exec_interop.go`](../../internal/app/dotnet_exec_interop.go) 与 [`dotnet_native.go`](../../internal/app/dotnet_native.go)：

- 控制面按站点维护 `dotNetExecRuntimes`（记录 `hostID`、连接器原语标志、`roslynInstalled`、`pinnedPlugins`、`loadedBundles` 与各类活动计数）及 `dotNetExecArtifacts`，全部 15 个服务方法均通过 [`PluginRunLogEntry`](../../internal/app/plugin_run_log.go) 记录结构化运行追踪日志（`prepare`、`stage`、`compile`、`dispatch`、`response`、`complete` / `error`），在 `env.logs` 与历史记录中可观测回放；
- 每次连接器返回的 `host_id` 变更时，自动清空旧的 `roslynInstalled`、`pinnedPlugins`、`loadedBundles`、活动计数及制品缓存；
- 插件持有活动状态（`asm_*` 句柄、Roslyn ALC、Interop 句柄/租约、`bnd_*` 句柄）时控制面自动调用 `PluginPin(..., true)` 保活，全部卸载后自动取消钉选；
- [`UnloadSitePlugin`](../../internal/app/plugins.go) 在卸载前先调用 `unpinDotNetExecPluginBeforeUnload` 取消钉选，并在目标卸载成功后同步重置 `dotNetExecRuntimes` 与制品缓存；`DeleteSite` 同步调用 `cleanupSiteDotNetExecState`。

### 4.2 SQLite Schema 18 与只追加历史

[`store.go`](../../internal/store/store.go) 当前 [`SchemaVersion`](../../internal/store/store.go) 为 `18`（从 v17 升级时自动生成 `schema18` 迁移备份），[`capability_audit_schema.go`](../../internal/store/capability_audit_schema.go) 为 `dotnet.assembly`、`dotnet.snippet`、`dotnet.interop` 与 `dotnet.bundle` 注册 `version = "1.0.0"`、`risk_level = "critical"`、`execution_mode = "in_process_payload"` 与 `supported_runtimes = ["dotnet"]`。

[`site_cache.go`](../../internal/store/site_cache.go) 新增只追加历史表 `site_dotnet_exec_history`（`ON DELETE CASCADE` 外键至 `sites(id)`），全部只读查询均经只读连接池 `s.reader()` 执行：

- 不提供任何面向用户的删除或清空接口（仅在 [`AppendDotNetExecHistory`](../../internal/store/site_cache_exec.go) 事务内按站点保留最新 `50` 条，[`ListDotNetExecHistory`](../../internal/store/site_cache_exec.go) 查询上限 `200` 条，支持 `panel`、`status`、`entry_id` 按站点作用域懒加载单条完整响应以及 `include_response=all|latest|none`）；
- [`SiteCacheSummary`](../../internal/store/site_cache.go) 新增 `DotNetExec`（JSON 键 `dotnet_exec`）字段并在 [`GetSiteCacheSummary`](../../internal/store/site_cache.go) 中聚合计数，与 `site_plugin_history` 彼此独立；
- **全明文零脱敏（Full-Visibility / No-Redaction）**：遵循 `AGENTS.md` 策略，所有源码、程序集字节、原生调用参数/返回值、控制台输出、异常堆栈、运行日志与历史快照均以明文存储、回显与返回，不做掩码或占位符替换。

### 4.3 WebAPI 路由（16 个端点 + 3 个复用原生端点）

路由注册于 [`routes.go`](../../internal/webapi/routes.go)，处理器位于 [`dotnet_exec.go`](../../internal/webapi/dotnet_exec.go) 与 [`dotnet_native.go`](../../internal/webapi/dotnet_native.go)，全部要求会话鉴权（`RouteAuthSession`）与回环 Host/Origin 校验；[`webapi.go`](../../internal/webapi/webapi.go) 的 `handleOpenSiteWindow` 标签白名单同步纳入 `"dotnet_exec"`：

| 方法 | 路径 | 审计动作 / OPSEC ID | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/sites/{id}/dotnet-exec/status` | 无（`RouteAuditNone`） | 本地聚合运行态、快照能力、Roslyn 与 helper 状态 |
| `POST` | `/api/sites/{id}/dotnet-exec/assembly/inspect` | `dotnet.code_exec.inspect` | 检查程序集元数据与类型列表（默认 `cache=false`）或列举 `asm_*` |
| `POST` | `/api/sites/{id}/dotnet-exec/assembly/invoke` | `dotnet.code_exec.assembly` | 调用方法、`run_main` 或卸载 `asm_*`（载荷 `> 512 KiB` 自动走 `blob_stage`） |
| `POST` | `/api/sites/{id}/dotnet-exec/snippet/compile` | `dotnet.code_exec.snippet` | 编译 C# 源码并缓存 `dna_*` 制品 |
| `POST` | `/api/sites/{id}/dotnet-exec/snippet/run` | `dotnet.code_exec.snippet` | 编译并执行 C# 源码 |
| `POST` | `/api/sites/{id}/dotnet-exec/compiler/status` | `dotnet.code_exec.inspect` | 查询目标端编译器状态 |
| `POST` | `/api/sites/{id}/dotnet-exec/compiler/install` | `dotnet.code_exec.compiler_install` | 通过 `blob_stage` 安装或卸载 `net8` Roslyn 包 |
| `POST` | `/api/sites/{id}/dotnet-exec/interop/inspect` | `dotnet.code_exec.inspect` | 查询 Interop 状态、句柄、导出符号或最近错误 |
| `POST` | `/api/sites/{id}/dotnet-exec/interop/runtime` | `dotnet.code_exec.interop_runtime` | 加载/释放原生库、管理 `tools:interop` 租约与清理 |
| `POST` | `/api/sites/{id}/dotnet-exec/interop/native` | `dotnet.code_exec.native_library` | `EmitCalli` C-ABI 调用与非托管内存读写 |
| `POST` | `/api/sites/{id}/dotnet-exec/bundle/load` | `dotnet.code_exec.bundle_load` | 磁盘或内存模式挂载 `.dll`/`.zip`/`.nupkg` |
| `POST` | `/api/sites/{id}/dotnet-exec/bundle/inspect` | `dotnet.code_exec.inspect` | 列举与检视 `bnd_*` 程序集、类型、资源与成员 |
| `POST` | `/api/sites/{id}/dotnet-exec/bundle/invoke` | `dotnet.code_exec.bundle_invoke` | 调用已挂载 bundle 内的方法或 `run_main` |
| `POST` | `/api/sites/{id}/dotnet-exec/bundle/unload` | `dotnet.code_exec.bundle_unload` | 卸载 bundle（支持 `force`） |
| `GET` | `/api/sites/{id}/dotnet-exec/history` | 无（`RouteAuditNone`） | 查询 `site_dotnet_exec_history` 只追加历史（支持 `panel`、`status`、`entry_id`、`include_response`） |
| `GET` | `/api/sites/{id}/dotnet-exec/artifacts/{artifactId}` | 无（`RouteAuditNone`） | 下载编译缓存 DLL（`Content-Disposition` 文件名归一化 + `nosniff`） |
| `POST` | `/api/sites/{id}/dotnet-native/{probe,shellcode,pe}` | `dotnet.native.read` / `dotnet.native.payload` | 复用原生面板，支持 `execution_mode="in_process"` + `confirm_in_process=true` |

### 4.4 OPSEC 目录（9 个新增操作）

[`opsec.go`](../../internal/opsec/opsec.go) 注册 9 个 `NoOpsec: true` 操作，与 WebAPI 路由及 MCP 工具一一对应。当全局 OPSEC 提醒启用时，已执行的 NO OPSEC WebAPI 响应会附加 `X-NoOne-OPSEC: no-opsec` 与 `X-NoOne-OPSEC-Operation: <op_id>` 响应头（前置校验失败如 `412` 不会发出响应头），MCP 响应会附加 `opsec_operation` 与 `opsec_warning` 字段：

- `dotnet.code_exec.inspect`（检视程序集、编译器、Interop 句柄与 Bundle 元数据）
- `dotnet.code_exec.assembly`（内存加载与调用 IL 程序集）
- `dotnet.code_exec.snippet`（CodeDom / Roslyn 编译并执行 C# 片段）
- `dotnet.code_exec.compiler_install`（暂存并装载/卸载 `net8` Roslyn 编译器包）
- `dotnet.code_exec.interop_runtime`（加载/释放共享库与管理 `tools:interop` 租约）
- `dotnet.code_exec.native_library`（解析符号、`EmitCalli` 调用与非托管内存读写）
- `dotnet.code_exec.bundle_load`（挂载磁盘或内存 bundle）
- `dotnet.code_exec.bundle_invoke`（调用已挂载 bundle 方法/入口）
- `dotnet.code_exec.bundle_unload`（卸载已挂载 bundle）

### 4.5 MCP 作用域与 11 个 `.NET` 工具投影

作用域常量定义在 [`app.go`](../../internal/app/app.go)：[`ScopeCodeExecRead`](../../internal/app/app.go)（`codeexec:read`）、[`ScopeCodeExecManage`](../../internal/app/app.go)（`codeexec:manage`，高危）、[`ScopeNativeExecute`](../../internal/app/app.go)（`native:execute`，高危）与 [`ScopeDiagRead`](../../internal/app/app.go)（`diag:read`）。[`tools_dotnet_exec.go`](../../internal/mcpserver/tools_dotnet_exec.go) 注册以下 11 个工具至 `"dotnet_code_exec"` 分类（由 [`mcpserver.go`](../../internal/mcpserver/mcpserver.go) 仅在 `site.Runtime == "dotnet"` 时投影，全仓 MCP 工具总数达到 `101`）：

| MCP 工具 | 所需作用域 | OPSEC 操作 ID | 关键路径与权限边界 |
| --- | --- | --- | --- |
| `inspect_dotnet_code_exec` | `codeexec:read` | `dotnet.code_exec.inspect` | 支持 `include_history`/`panel`/`limit` 与可选 `probe_live`（默认 `false`）；仅当站点同时具备有效 `diag:read` 授权时返回快照摘要，否则设 `snapshot_omitted=true` |
| `inspect_dotnet_assembly` | `codeexec:read` | `dotnet.code_exec.inspect` | 仅允许 `inspect`（`cache=false`）与 `list_handles`，禁止 `unload`；`codeexec:read` 限制内联载荷 `<= 512 KiB` 且在 `net35`/`net45` 上拒绝未持 `codeexec:manage` 的原始字节装载 |
| `run_dotnet_assembly` | `codeexec:manage` | `dotnet.code_exec.assembly` | 内存程序集调用、`run_main` 或 `unload`（含 `force`；超 512 KiB 自动 `blob_stage`） |
| `run_dotnet_snippet` | `codeexec:manage` | `dotnet.code_exec.snippet` | 支持 `compile_only`；`references` 中非 `bnd_*` 的磁盘引用受 `allowed_roots` 校验 |
| `manage_dotnet_compiler` | `codeexec:read`（`status`） / `codeexec:manage`（`install`/`uninstall`） | `dotnet.code_exec.inspect` / `dotnet.code_exec.compiler_install` | `status`/`install`/`uninstall`（`install` 经 `blob_stage` 传输） |
| `manage_dotnet_interop_tool` | `codeexec:manage` | `dotnet.code_exec.interop_runtime` | 仅允许 `status`/`list_handles`/`list_leases`/`bridge_status`/`bridge_release`/`release_handle`/`cleanup`；库装卸载迁至 `invoke_dotnet_native` |
| `invoke_dotnet_native` | `native:execute` | `dotnet.code_exec.native_library` | 含 `load_library`/`release_library`/`unload_library`/`call`/`invoke` 及 `bool32`；含路径分隔符、`..` 或 `.dll`/`.so`/`.dylib`/`.so.` 的 `library` 强制执行 `allowed_roots` 校验 |
| `load_dotnet_bundle` | `codeexec:manage` | `dotnet.code_exec.bundle_load` | `mode=disk` 的 `path` 强制经过控制面与目标端规范路径双重 `allowed_roots` 校验 |
| `inspect_dotnet_bundle` | `codeexec:read` | `dotnet.code_exec.inspect` | `list_bundles`/`inspect`/`list_assemblies`/`list_types`/`list_resources`/`describe` |
| `invoke_dotnet_bundle` | `codeexec:manage` | `dotnet.code_exec.bundle_invoke` | 调用已挂载 bundle 内的方法或 `run_main` |
| `unload_dotnet_bundle` | `codeexec:manage` | `dotnet.code_exec.bundle_unload` | 卸载指定 `bnd_*` 或 `*` |

原有 [`tools_containers_dotnet.go`](../../internal/mcpserver/tools_containers_dotnet.go) 中的 `inspect_dotnet_native`、`execute_dotnet_native_shellcode`（已补充 `execution_mode` 与 `confirm_in_process` 参数）及 `execute_dotnet_native_pe` 继续一并向 `.NET` 站点投影。

## 5. 前端工作台、离线回放与本地验证

### 5.1 前端工作台与导航快捷键

[`DotNetExecView.tsx`](../../frontend/src/components/DotNetExecView.tsx) 复用 [`JavaWorkbenchShell.tsx`](../../frontend/src/components/workbench/JavaWorkbenchShell.tsx) 与 [`PluginRunLogPanel.tsx`](../../frontend/src/components/plugins/PluginRunLogPanel.tsx)（补充 `stage` 阶段标签），整合五个功能子面板与高风险二次确认弹窗（[`DotNetExecConfirmDialog.tsx`](../../frontend/src/components/dotnet-exec/DotNetExecConfirmDialog.tsx)）：

- [`DotNetAssemblyPanel.tsx`](../../frontend/src/components/dotnet-exec/DotNetAssemblyPanel.tsx)、[`DotNetSnippetPanel.tsx`](../../frontend/src/components/dotnet-exec/DotNetSnippetPanel.tsx)、[`DotNetInteropPanel.tsx`](../../frontend/src/components/dotnet-exec/DotNetInteropPanel.tsx)、[`DotNetBundlePanel.tsx`](../../frontend/src/components/dotnet-exec/DotNetBundlePanel.tsx)、[`DotNetNativePanel.tsx`](../../frontend/src/components/dotnet-exec/DotNetNativePanel.tsx)（内含 `in_process` 模式复选确认及跳转至 `interop` 面板入口）；
- [`SiteWorkspaceWindow.tsx`](../../frontend/src/components/SiteWorkspaceWindow.tsx) 将 `'dotnet_exec'` 置于 `'container'` 之后、`'plugins'` 之前，仅在 `site.runtime === 'dotnet'` 时显示（`data-testid="site-nav-dotnet-exec"`）；侧边栏遵循全仓统一的数字快捷键策略（通过 `getWorkspaceTabShortcutNumber` 按实际渲染顺序分配数字键，不使用 `Mod+Shift+E` 组合键），并同步接入 `QuickSwitcher` 快速跳转；
- 支持 `?tab=dotnet_exec&panel=assembly|snippet|interop|bundle|native&action=...` 深链解析（[`dotnetExecHelpers.ts`](../../frontend/src/lib/dotnet/dotnetExecHelpers.ts)）与 `?mode=cached` 离线只读回放（展示 `site-nav-dotnet-exec-cache-count` 徽标并禁用全部远端执行/安装按钮，历史记录与日志可离线检索回填）；
- [`pluginCatalog.ts`](../../frontend/src/components/plugins/pluginCatalog.ts) 在 [`WORKBENCH_PLUGIN_OWNERS`](../../frontend/src/components/plugins/pluginCatalog.ts) 中将 `dotnet.assembly`、`dotnet.snippet`、`dotnet.interop`、`dotnet.bundle` 归属为 `'dotnet_exec'` 以避免在插件管理扩展目录中重复展示；[`MCPView.tsx`](../../frontend/src/components/MCPView.tsx) 的后备工具目录已同步收录全部 11 个新工具。

### 5.2 本地验证命令

- 全仓快速护栏与单测：`just check`
- 重建内嵌连接器与插件二进制：`./scripts/build-assets.sh`
- 构建 `net8` Roslyn 编译器包（测试或本地使用 `dotnet.snippet` on `net8` 前执行）：`./scripts/build-roslyn-pack.sh`
- 跨语言连接器与插件互操作套件：`./scripts/run-interop.sh`
- `.NET` 真实容器集成矩阵（ASP.NET Core 6/7/8/8-alpine/9/10 与 Mono ASHX）：`just test-matrix-dotnet`
- 文档链接、锚点与符号护栏：`go test -count=1 ./internal/guardrails -run '^Test(Docs|Subsystems)'`

# Java 代码执行（`java_exec`）

本文记录 Java 站点代码执行工作台（`java_exec`）四个阶段已交付的架构、协议边界、插件分层、安全护栏与验证方式（对应 issue #20）：

| 阶段 | 状态 | 能力范围 |
| --- | --- | --- |
| Phase 1 | 已交付 | `java_exec` 侧边栏工作台骨架、统一响应信封与运行日志、只追加历史与离线缓存回放、`java.bytecode` v1.1.0（纯内存 `defineClass` / 守护线程超时与悬挂线程保护 / 父类加载器选择 / 大字节码分片组装 / 结构化异常堆栈）、`java.snippet` v1.0.0（本地 ECJ 编译 + 守护线程执行 + 产物缓存与下载） |
| Phase 2 | 已交付 | `java.jar` v1.0.0 隔离 JAR 装载器（磁盘 `<= 128 MiB` 与纯内存 `<= 16 MiB` 双模式、ZIP Central Directory 解析、实际解压字节硬上限、Multi-Release 解析、父类加载器链、类/资源浏览、`invoke`/`run_main` 与 TCCL 恢复、卸载） |
| Phase 3 | 已交付 | `java.jna` v1.0.0 类型化 C-ABI / FFI 调用与工具提供者（按平台精简 JNA 5.13.0 JAR、暂存目录可写与 `noexec` 校验、纯反射调用、严格位宽整数/宽字符串与内存句柄边界、跨插件 `tools` 桥接租约与子动作白名单） |
| Phase 4 | 已交付 | `native.loader` v1.0.0 隔离原生 helper（6 平台确定性编译二进制与清单/条件 Ed25519 验签、NNHP 二进制 stdin 协议、stdout+stderr 共享 `160 KiB` 预算、进程组/Job Object 超时终止、崩溃隔离、Windows PE 用户态装载器与显式确认的 JNA 进程内 shellcode 模式） |

## 1. 常驻宿主 `java.code_exec.host` 与分层隔离

[`NoOneConnector.java`](../../connectors/java/NoOneConnector.java) 维持 16 槽、总载荷上限 `2097152` 字节（2 MiB）、单插件载荷上限 `262144` 字节（256 KiB）的插件 LRU 缓存。`java.code_exec.host` v1.0.0（[`JavaCodeExecHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecHostPlugin.java)，单个顶层类、Java 1.5 / major `49.0`、零内部类/匿名类）不新增协议或连接器改动，而是常驻占用 16 槽中的单个槽位，统一管理：

- 连接绑定的 `host_id`（构造时生成 `host_` + 8 字节随机数的十六进制，共 16 位十六进制字符）；
- 按需装载、摘要校验并支持按层独立卸载（`layer_unload`）的内部分层插件；
- 分片上传会话（最多 `4` 个并发、TTL `10` 分钟、单会话上限 `16 MiB`、单分片 `1..262144` 字节，`upload_id` 形如 `upl_...`）；
- 活动 JAR 句柄注册表（`jar_*`）；
- 跨插件、仅使用 JDK 类型的工具提供者（`toolProviders`）与消费者租约表（`toolLeases`）；
- 由宿主统一登记并在关闭或按层卸载时递归清理的暂存临时目录。

### 1.1 内部分层与 `IsInternalPluginID`

控制面通过 [`IsInternalPluginID`](../../internal/javaexec/javaexec.go) 将 `java.code_exec.host`、`native.loader.helper` 及所有 `java.code_exec.*` 前缀识别为内部层：

- [`ListSitePlugins`](../../internal/app/plugins.go) 在插件列表中隐藏这些内部 ID，并同步从 `CacheCount` / `CacheBytes` 中扣除；
- `LoadSitePlugin`、`UnloadSitePlugin`、`ExecSitePlugin` 直接以 `invalid_input` 拒绝外部对内部层的直接加载、卸载与执行；
- 内部层载荷由 [`codeexecassets.go`](../../internal/assets/codeexecassets.go) 内嵌并校验魔数 `0xCAFEBABE`、major `49` 与体积上限 `262144` 字节，控制面按连接密钥哈希缓存 Java 5 通用变体并在发送前随机化类名。

各层标识与职责如下：

| 层/插件 ID | 版本 | 角色 | 源文件 |
| --- | --- | --- | --- |
| `java.code_exec.host` | `1.0.0` | 常驻宿主（单槽） | [`JavaCodeExecHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecHostPlugin.java) |
| `java.code_exec.snippet.runner` | `1.0.0` | 内部片段执行层 | [`JavaCodeExecRunnerPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecRunnerPlugin.java) |
| `java.code_exec.jar.host` | `1.0.0` | 内部 JAR 宿主分层 | [`JavaCodeExecJarHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java) |
| `java.code_exec.jna.adapter` | `1.0.0` | 内部 JNA 适配层 | [`JavaCodeExecJnaAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java) |
| `java.code_exec.ffm.adapter` | `1.0.0` | 内部 FFM 零落盘原生适配层（JDK 22+ `java.lang.foreign` 纯反射 + Linux `memfd_create`） | [`JavaCodeExecFfmAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecFfmAdapterPlugin.java) |
| `native.loader.helper` | `1.0.0` | 内部原生 helper 分层 | [`JavaCodeExecNativeHelperPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecNativeHelperPlugin.java) |
| `java.bytecode` | `1.1.0` | 公共字节码插件（`parent_kind=jar` 时经宿主层路由） | [`BytecodeLoaderPlugin.java`](../../plugins/bytecode_loader/java/BytecodeLoaderPlugin.java) |

`layer_exec` 在宿主内为每个层创建独立的子 `JavaCodeExecHostPlugin(parent)` ClassLoader 并用 `defineClass` 装载层字节码，随后以 `host_bind` 注入宿主回调（`host_id`、`take_upload`、`register_jar`/`get_jar`/`remove_jar`/`list_jars`、`resolve_parent_loader`、`tool_register`/`tool_unregister`/`tool_active_leases`、`register_temp_dir`、`tools`）。层载荷上限 `262144` 字节，宿主以常量时间比较校验 SHA-256，失配返回 `digest_mismatch`；宿主记录层摘要，摘要变化时关闭并重载旧层。控制面另有 `stagedHostLayers[layerID]` SHA 缓存，已暂存时省略 `layer_payload`，若目标返回 `layer_not_staged` 再携带载荷重试。

### 1.2 `host_id` 生命周期与分片上传

控制面 [`invokeJavaExecHost`](../../internal/app/java_exec_host.go) 在每次宿主响应中提取 `host_id` 并记录到站点连接缓存的 `codeExecHostID`：当目标返回的 `host_id` 与缓存不同（重连、进程重启或宿主重载）时，清空 `stagedHostLayers`、`loadedJarBytes`、`loadedJarSHA` 与 `pendingJarUploads`，避免沿用失效的层/句柄状态。

[`uploadChunkedToHost`](../../internal/app/java_exec_host.go) 与面向 JAR/JNA 的显式/自动分片使用宿主 `assemble_begin`（`total_bytes` 1..`16777216`、可选 64 位十六进制 `sha256`、`purpose` 默认 `jar`）→ `assemble_append`（严格校验 `1 <= chunk <= 262144` 字节，超限返回 `payload_too_large`，空块返回 `invalid_argument` 且不刷新 TTL，有效分片刷新 TTL 且累计不得超过声明总量）→ 失败时 `assemble_abort`；`assemble_status` 可查询接收进度。层插件通过 `take_upload` 取走并移除会话，宿主再次校验总长度与期望 SHA-256。控制面 `pendingJarUploads` 以会话对象镜像宿主的最多 `4` 个并发会话（超限返回 `too_many_uploads`）、`16 MiB` 单会话上限与 `10` 分钟 TTL，以会话级互斥锁串行化同 `upload_id` 追加，并在 `commit` 时核对本地拼装缓冲与宿主返回 `sha256` 一致后才写入 `loadedJarBytes` 缓存。

### 1.3 全层目标端规范路径 `allowed_roots` 复核与 Linux `staging_noexec`

当 MCP 调用携带非空 `allowed_roots` 时，控制面在完成词法边界预检（`fsmanager.CheckAllowedRoots`）的基础上，统一将允许根目录以换行（`\n`）拼接注入所有涉及目标端文件系统的宿主与层请求参数（`probe`、`load_disk`、`export_classpath_jar`、针对磁盘模式 JAR 的 `list_classes`/`describe`/`invoke`/`run_main`、JNA `install`/`load_library`、原生 helper 暂存/`inspect_pe_file`/`payload_path` 以及 `selectStagingDir`）。目标端各层统一通过 Java 5 兼容的规范路径校验器（优先反射调用 Java 7+ `Path.toRealPath()` 覆盖符号链接与 Windows NTFS Junction，回退 `File.getCanonicalPath()`；非空 `allowed_roots` 下 fail-closed、强制目录分隔符边界匹配、Windows 大小写无关）将输入路径解析为真实规范路径后再执行打开、暂存、句柄登记与回显，阻断软链接穿越与二次打开 TOCTOU。

`action="probe"` 的宿主实现 `selectStagingDir` 按以下优先级挑选暂存目录候选并经规范路径校验：

1. 显式 `staging_path`（若有）；
2. 当传入非空 `allowed_roots`（按行分隔）时，依次尝试每个允许根目录；
3. 未提供 `allowed_roots` 时，依次尝试目标 JVM 的 `java.io.tmpdir` 与 `user.dir`。

宿主对候选目录执行真实临时文件写入探测（`probeWritable`），返回首个存在且可写的规范目录；若都不写但存在合规候选，则返回首个候选并在结果中标记 `staging_writable=0`。控制面 [`ProbeJavaCodeExec`](../../internal/app/java_exec.go) 与 `probeTargetPlatformForCodeExec` 在携带 `allowed_roots` 时，无条件对远端实际返回的 `staging_dir` 再次执行跨平台根目录包含复核（兼容 POSIX、Windows 盘符与 Windows UNC 大小写无关匹配），为空或越界时记录 `decision="deny"`、`result_code="path_not_allowed"` 的活动审计并以 `path_not_allowed` 拒绝。

Linux 上 `detectNoExec` 依次解析 `/proc/self/mountinfo` 与 `/proc/mounts`，按最长挂载点前缀匹配目标路径，合并 `mountinfo` 的超级块选项后检查 `noexec` 标志，返回 `staging_noexec`（`"1"` 为落在 `noexec` 挂载，`"0"` 为可执行挂载，`"unknown"` 为非 Linux 或无法解析挂载表）。

`probe` 完整返回并透传以下字段：

- 目标 JVM 与平台：`java_version`、`java_vm_version`、`java_vendor`、`java_vm_name`、`class_version`、`class_major`、`pid`、`os_name`、`os_arch`、`bits`、`endian`；
- 目录与挂载属性：`tmp_dir`、`work_dir`、`staging_dir`、`staging_writable`、`staging_noexec`；
- 宿主活动运行态计数与 FFM/`memfd` 能力：`jna_status`、`ffm_supported`（目标 `class_major >= 66` 且存在 `java.lang.foreign.Linker`）、`ffm_available`（`Linker.nativeLinker()` 原生访问已放行）、`ffm_status`（`available`/`installed`/`restricted`/`unsupported`）、`active_jars`、`active_uploads`、`active_jna_handles`、`active_tool_leases`、`helper_staged`、`hung_exec_threads`（单宿主未退出的超时悬挂执行线程总数）；其中 FFM `probe` 与 `native/probe` 进一步上报 `memfd_available`、`memory_load_mode`（`auto`/`memfd`/`disk`）、`load_method` 与 `noexec_bypassed`；
- 控制面增补字段：`recommended_target_release`（由 [`RecommendedTargetRelease`](../../internal/javaexec/javaexec.go) 根据 `class_major` 计算，支持至 JDK `25`）、`compiler` ECJ 能力矩阵、`helper_available`（内嵌平台 helper 校验通过或目标已暂存）与 `bytecode_loaded`/`runner_loaded`。

### 1.4 按公开插件 ID 的细粒度 `UnloadSitePlugin`（`layer_unload`）与级联清理

宿主提供 `layer_unload`（入参 `layer_id`、`force`）按层精细回收单个内部层及其专属句柄与暂存目录，避免误伤同站点共享宿主上的其他活动层；控制面 [`UnloadSitePlugin`](../../internal/app/plugins.go) 按公开插件 ID 执行细粒度清理：

- `java.snippet`：卸载独立 runner 槽与宿主 `java.code_exec.snippet.runner` 层，并调用 `cleanupSiteJavaExecArtifacts` 清空该站点的内存编译产物缓存；
- `java.jar`：向宿主发送 `layer_unload`（`java.code_exec.jar.host`，`force=true`）强制关闭全部 JAR 句柄与 `ZipFile`/内存字节引用，同时清空控制面 `loadedJarBytes`、`loadedJarSHA` 与 `pendingJarUploads`；
- `java.jna`：向宿主发送 `layer_unload`（`java.code_exec.jna.adapter`，`force=true`）强制回收租约、释放原生库与内存句柄、删除 `noone-jna-*` 提取目录并卸载 JNA 层；
- `native.loader`：向宿主发送 `layer_unload`（`native.loader.helper`，`force=true`）递归删除 `noone-helper-*` 暂存目录并卸载 helper 层；
- `java.bytecode`：卸载顶层 `java.bytecode` 插件槽与宿主 `java.bytecode` 层；**仅当宿主已无活动 JAR、JNA 句柄/租约、已暂存 helper、挂起上传会话及其他已加载层时**才一并卸载空宿主 `java.code_exec.host`；
- `*`（全量卸载）：卸载连接器全部插件槽（触发宿主 `close` 释放上传会话、工具租约、提供者、JAR 句柄、各内部层与登记临时目录），重置站点连接缓存的全部 `codeExec*` 状态及 `javaPayloads`，并调用 `cleanupSiteJavaExecArtifacts`；
- 其他普通插件 ID：若站点宿主已装载，向宿主发送 `tools_bridge` 的 `consumer_unloaded` 批量回收该消费者的工具租约。
- `DeleteSite` 同步调用 `cleanupSiteJavaExecArtifacts` 清理站点产物缓存并移除站点连接缓存与会话状态。

## 2. Phase 1：`java.bytecode` v1.1.0 与 `java.snippet` v1.0.0

### 2.1 `java.bytecode` v1.1.0

- **零临时文件与单次调用子实例隔离**：[`BytecodeLoaderPlugin.java`](../../plugins/bytecode_loader/java/BytecodeLoaderPlugin.java) 继承 `ClassLoader` 并实现 `Runnable`（单顶层类、零内部类），每次执行创建隔离的工作子实例：`synchronized loadClass` 完成目标类 `defineClass` 后立即置空 `targetClassBytes`，并在超时与结束路径由 `synchronized clearTargetBytes()` 兜底释放类字节引用。
- **守护线程超时与单宿主悬挂线程保护**：控制面 `RunJavaBytecode` 与 `ExecSitePlugin` 统一向目标下发归一化 `timeout_ms`（范围 `100 ms`–`180000 ms`，默认 `30000 ms`，传输层 RPC 超时为 `timeout_ms + 4000 ms`）。请求线程捕获调用前 TCCL 后启动守护线程 `noone-bytecode-exec` 覆盖 `Class.forName`、实例化、方法调用与结果格式化（`finally` 恢复线程 TCCL），工作线程仅写子实例 `volatile` 字段而不触碰连接器响应 Map；`join(timeout_ms)` 超时未完成时中断守护线程、释放字节引用并返回 `execution_timeout` / `timed_out=1`。由于 JVM 无法强杀死循环或阻塞系统调用线程，插件维护未退出超时线程原子计数（上限 `8`），超限拒绝新请求返回 `too_many_active_executions`。
- **父 ClassLoader 选择**：支持 `tccl`（默认，线程上下文类加载器）、`jdk_only`（隔离应用依赖的 JDK/Platform 加载器）与 `jar`。当 `parent_kind="jar"` 时，控制面将 `java.bytecode` 作为层经 `java.code_exec.host` 的 `layer_exec` 路由，传入 `parent_jar_id`，由宿主 `resolve_parent_loader` 返回对应 JAR 句柄的 ClassLoader。
- **大字节码分片组装**：超过 `512 KiB`（`MaxBytecodeInlineBytes`）且不超过 `2 MiB`（`MaxBytecodeTotalBytes`）的类字节由控制面透明执行 `assemble_begin`（初始缓冲按需增长）→ `assemble_append`（严格 `1..262144` 字节/片）→ `exec`（携带 `upload_id`），失败自动 `assemble_abort`；支持 `artifact_id`/`artifact_class_name` 从片段产物直接取类。
- **版本校验与异常**：`defineClass` 前校验类文件主/次版本不超过目标 JVM 的 `java.class.version`，否则返回 `class_version_unsupported`；结果上限 `160 KiB`，结构化异常包含 `exception_class`、`exception_message` 与最多 `64 KiB` 的 `stack_trace`（`stack_truncated` 标记）。

### 2.2 `java.snippet` v1.0.0（ECJ 编译、编译期 classpath 与 SHA-256 校验）

- **本地编译器**：[`build.gradle.kts`](../../javagen-cli/build.gradle.kts) 以 `runtimeOnly` 引入 `org.eclipse.jdt:ecj:3.44.0`（支持 `-source/-target` `1.5` 至 `25`，即 `5, 6, 7, 8, 11, 17, 21, 25`），复用 `build/javagen/jre`（含 `java.xml`、`java.net.http` 等常用标准模块）。[`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java)（`compile` 标准输入上限 `24 MiB` 以承载 Base64 编码的依赖 JAR）与 [`SnippetCompiler.java`](../../javagen-cli/src/main/java/com/noone/javagen/SnippetCompiler.java)（优先显式加载 ECJ，宿主具备 `ct.sym` 且目标 `>= 8` 时启用 `--release`）提供 `--compiler-info` 与 `compile` 子命令；控制面经 [`compile.go`](../../internal/javagen/compile.go) 的 `Runner.CompileSnippet` 调用。
- **模板与诊断行号映射**：[`BuildBodySnippetSource`](../../internal/javaexec/javaexec.go) 归一化换行符并将 `body` 模板包装为随机化类名，注入 `args`、`params` 与 `StringWriter`/`PrintWriter`（`print`/`println`/`printf`；当无显式返回值回退采用缓冲输出时自动抑制双倍回传）；`class` 模式通过 [`WrapSource`](../../internal/javaexec/javaexec.go) 推断源码文件名与主类 FQCN。`/snippet/compile`、`/snippet/run` 与 `run_java_snippet` 同时兼容 `"mode"` 作为 `"template"` 的别名。控制面 [`java_exec.go`](../../internal/app/java_exec.go) 将 ECJ 诊断行号与顶层错误消息回算并钳位为用户编辑器行号 `user_line`。限制：源码上限 `64 KiB`、单次最多 `16` 个类、总产物上限 `256 KiB`。
- **编译期 classpath 与运行时父 JAR 摘要解耦**：控制面同时支持显式 `classpath_jar_b64`（解码上限 `16 MiB`）与运行时 `parent_kind="jar"`（`parent_jar_id`）：
  - `classpath_jar_b64` 仅追加入编译期 `classpath_jars_b64`（例如为 `> 16 MiB` 磁盘父 JAR 提供轻量接口 stub），不覆盖运行时父 JAR 期望摘要；
  - `parent_kind="jar"` 未传 `classpath_jar_b64` 时，从站点缓存 `loadedJarBytes` 或经宿主层 `export_classpath_jar`（`256 KiB` 分片、上限 `16 MiB`、首片/文件变更哈希核对 + 控制面终态整包 SHA-256 校验）拉取父 JAR 加入编译 classpath 并取其 SHA-256；已传 `classpath_jar_b64` 时则从缓存或宿主 `list_jars` 单独解析 `parent_jar_id` 的运行时登记 `sha256`（并复核磁盘路径 `allowed_roots`）作为 `expected_parent_jar_sha256` 下发给 `JavaCodeExecRunnerPlugin`，防止误报 `jar_digest_mismatch`。
- **守护线程执行与输入回收**：目标端 `run_snippet` 在守护线程 `noone-snippet-exec` 中实例化无参构造并调用 `toString()`（执行超时 `100 ms`–`60000 ms`，默认 `10000 ms`）；`synchronized loadClass` 定义单类后即移除对应类字节，请求线程在超时与正常结束时调用 `synchronized disposeInputs()` 断链清空剩余类映射与参数引用，并同样实施单层最多 `8` 个悬挂超时线程上限（`too_many_active_executions`）。
- **产物缓存与下载**：编译产物按站点缓存在内存中（TTL `1h`、每站点最多 `16` 份），[`GetJavaExecArtifact`](../../internal/app/java_exec.go) 前置校验 Java 站点（非 Java 返回 `400 unsupported_runtime`），支持单类 `.class`（`application/java-vm`）与多类内存 `.jar`（`application/java-archive`）下载，响应头清洗控制字符与路径分隔符后以 `mime.FormatMediaType` 输出合规 `Content-Disposition`。

## 3. Phase 2：`java.jar` v1.0.0

[`JavaCodeExecJarHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java) 作为内部层 `java.code_exec.jar.host` v1.0.0 运行，既是宿主句柄分发器、JAR ClassLoader 也是 `Runnable` 工作线程。宿主在 `jarHandles` 中保存每个句柄的 `mode`、`label`、规范化真实 `path`、`sha256`、`size_bytes`、`class_count`、`resource_count`、`main_class`、`multi_release`、`parent_kind`/`parent_jar_id`、`loaded_at_ms` 及加载器对象。

- **双模式装载与卸载内存释放**：
  - **磁盘模式**：上限 `128 MiB`（`MAX_DISK_JAR_BYTES`），对路径执行规范化与 `allowed_roots` 校验后以 `ZipFile` 按需读取、不解包类字节到磁盘；当后续请求携带 `allowed_roots` 按 `jar_id` 操作磁盘句柄时，再次复核该句柄规范路径满足当前调用方的 `allowed_roots`；
  - **纯内存模式**：内联 `<= 256 KiB` 或分片上传 `<= 16 MiB`（`MAX_MEM_JAR_BYTES`），在内存中解析 ZIP End-of-Central-Directory（`0x06054b50`）与 Central Directory（`0x02014b50`），支持 `STORED`（0）与 `DEFLATED`（8）并做 CRC32 校验，零磁盘产物；`synchronized closeJar()` 显式置空 `memZipBytes` 并清空类/资源索引，确保即使存在未退出的超时线程也不会钉死 `16 MiB` JAR 字节。
- **ZIP-slip / ZIP-bomb 与实际解压字节护栏**：两种模式均限制条目数 `<= 65536`、解压总量 `<= 512 MiB`、单条目实际解压字节上限 `64 MiB`（磁盘模式 `readStreamAll` 与内存模式 `inflateMemEntry` 按声明大小与 `64 MiB` 双重硬上限实时截停伪造 Central Directory 长度的压缩流，超限立即返回 `zip_bomb_detected`；单条目 `> 4 MiB` 且压缩比 `> 100` 同样拦截）；条目路径经 `isSafeZipEntryName` 拒绝绝对路径、`..` 逃逸与盘符/反斜杠穿越（`zip_slip_detected`）。
- **Multi-Release 解析**：读取 `META-INF/MANIFEST.MF` 的 `Multi-Release: true`，当目标 JVM 支持且 feature `>= 9` 时，从 `META-INF/versions/<v>/` 中为每个逻辑条目选择不超过目标版本的最高版本，过滤 `module-info.class` 与版本化 `META-INF/` 条目，句柄元数据标记 `multi_release=1`。
- **父 ClassLoader 链**：支持 `jdk_only`（默认）、`target_tccl`、`target_system` 与 `jar`（通过宿主 `resolve_parent_loader` 递归引用另一 JAR 句柄）。仍被子句柄引用的父 JAR 在非 `force` 卸载时返回 `handle_in_use`，`force=true` 可强制解除。
- **浏览、描述与守护线程调用**：`list_jars`、`list_classes`（`limit <= 500`）、`describe`（`Class.forName(name, false, jar)` 不触发 `<clinit>`）、`invoke`（`noone-jar-invoke`）与 `run_main`（`noone-jar-main`，`finally` 恢复 `prevTccl`）。执行默认超时 `10000 ms`、上限 `60000 ms`，同步接入单层悬挂超时线程上限 `8`（`too_many_active_executions`）。

## 4. Phase 3：`java.jna` v1.0.0

[`JavaCodeExecJnaAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java) 作为内部层 `java.code_exec.jna.adapter` v1.0.0 运行，保持 Java 1.5（major `49.0`）兼容且**不依赖编译期 JNA 类型**：所有 `com.sun.jna.*` 访问均通过反射完成。

- **确定性单平台精简 JNA 资产**：[`exportSlimJnaAssets`](../../javagen-cli/build.gradle.kts) 使用锁定的 `jna-5.13.0.jar`（排除 `jna-platform`），为 8 个平台导出确定性精简 JAR `internal/assets/dist/codeexec/jna/jna-<platform>.jar`（`linux-x86-64`、`linux-aarch64`、`linux-x86`、`darwin-aarch64`、`darwin-x86-64`、`win32-x86-64`、`win32-x86`、`win32-aarch64`）。Go 侧 [`ResolveSlimJNAJar`](../../internal/assets/codeexecassets.go) 按目标 `os.name`/`os.arch` 读取对应内嵌 JAR 并计算 SHA-256。
- **安装与暂存校验**：`install` 检查目标类版本 major `>= 50`（Java 6+），对暂存目录执行规范路径 `allowed_roots`、可写（`staging_not_writable`）及非 Linux `noexec`（`staging_noexec`）校验，过滤 `nativeFileName` 路径分隔符后将 `jnidispatch` 提取至 `<staging_dir>/noone-jna-<hostId>-<randomHex(3)>/` 并向宿主登记临时目录，强制触发 `Native.getNativeSize(Pointer.class)` 即时验证原生库可加载性，成功后注册工具提供者 `jna`。
- **严格位宽整数、宽字符串与内存配额边界**：
  - 所有有符号/无符号整型（`int8`..`int64`、`uint8`..`uint64`）、`pointer` 裸地址与 `float`/`double` 均执行严格格式与位宽上下界校验（支持十进制、前导 `+`、`0x` 十六进制，越界或非法格式一律返回 `invalid_argument`，不再静默归零）；`uint64` 校验 `[0, 2^64-1]` 后以 64 位 `Long` 传入 JNA，负返回值还原为无符号十进制字符串并附带 `result_hex`；浮点返回值始终以字符串 + `result_hex` 位模式编码以适配 NTLV；
  - `alloc` 在同一同步锁内校验 `installed` 并原子预占 `totalAllocated` 配额（单次 `<= 16 MiB`、累计 `<= 64 MiB`、单次读取 `<= 128 KiB`），所有 `mem_`/`str_` 句柄读写执行无溢出区间校验 `offset < 0 || len < 0 || offset > cap || len > cap - offset`；
  - 宽字符串反射读取 `com.sun.jna.Native.WCHAR_SIZE`（Windows 为 `2` 字节 UTF-16LE，Linux/macOS 为 `4` 字节 UTF-32）分配容量与对齐扫描终止符，`read_string` 在有界字节缓冲内扫描 NUL 终止符，杜绝无终止符原生堆越界 `strlen`/`wcslen`。
- **跨插件 `tools` 桥接与子动作隔离**：宿主 `tools_bridge` 子动作包括 `has`、`status`、`describe`、`acquire`、`invoke`、`release`、`consumer_unloaded`。`JnaAdapter.handleToolCall` 与控制面双端对 `tools` 桥调用实施显式子动作白名单（仅开放 `status`、`list_handles`、`load_library`、`get_function`、`invoke`、`alloc`、`alloc_string`、`read_memory`、`write_memory`、`read_string`、`write_string`、`free`、`release_library`），拒绝经工具桥调用 `install`、`uninstall` 或 `exec_in_process_shellcode`。
- **JDK 22+ FFM 零落盘原生适配层（`java.code_exec.ffm.adapter`）**：[`JavaCodeExecFfmAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecFfmAdapterPlugin.java) 保持 Java 1.5（major `49.0`）单顶层类且零静态引用 `java.lang.foreign.*` / `java.lang.invoke.*`，在 JDK 22+ 且原生访问已放行时以纯反射驱动 `Linker.nativeLinker()`，向宿主注册 `ffm` 工具提供者（供 `POST /api/sites/{id}/java-exec/jna/runtime` 经 `action="bridge_invoke"`、`tool_id="ffm"` 调用）。支持 `probe`（返回 `ffm_supported`、`ffm_available`、`memfd_available`）、`call`、`alloc`/`read_memory`/`write_memory`/`free`（配额同为单次 `<= 16 MiB`、累计 `<= 64 MiB`、单次读取 `<= 128 KiB`）、`load_library`/`release_library`、`list_handles`、`upcall_test`，以及 Linux 专用 `dlopen_memfd`/`create_memfd`/`close_fd`（经 `memfd_create` 将共享库或原生 helper 写入内存描述符 `/proc/self/fd/<fd>` 加载，在 `memory_load_mode=auto|memfd` 下实现零落盘执行与 `noexec` 挂载绕过）。

## 5. Phase 4：`native.loader` v1.0.0

`native.loader` v1.0.0 由内部层 `native.loader.helper`（[`JavaCodeExecNativeHelperPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecNativeHelperPlugin.java)）实现，C 源码位于 [`native/helper/`](../../native/helper/helper_common.h)：`helper_common.h`、`helper_posix.c`、`helper_windows.c`。

### 5.1 确定性构建、Docker MinGW 回退与 Ed25519 条件验签

[`build-native-helper.sh`](../../scripts/build-native-helper.sh) 支持 `NATIVE_HELPER_OUT_DIR` 输出目录覆盖（默认 `internal/assets/dist/native_helper`），构建前先行清理旧 `SHA256SUMS.sig`，生成 6 个平台确定性二进制、排序固定的 `SHA256SUMS` 与 `manifest.json`（`schema_version: 1`）：

| `platform_id` | OS / 架构 / 位宽 | 文件名 | 二进制格式与确定性编译参数 |
| --- | --- | --- | --- |
| `darwin-arm64` | darwin / arm64 / 64 | `noone-native-helper-darwin-arm64` | Mach-O 64（宿主机 `ZERO_AR_DATE=1 clang -arch arm64 -Os -Wl,-dead_strip -Wl,-reproducible -frandom-seed=noone-native-helper`，保留 macOS `dyld` 必需的确定性内容哈希 `LC_UUID`） |
| `darwin-x86_64` | darwin / x86_64 / 64 | `noone-native-helper-darwin-x86_64` | Mach-O 64（宿主机 `ZERO_AR_DATE=1 clang -arch x86_64 -Os -Wl,-dead_strip -Wl,-reproducible -frandom-seed=noone-native-helper`） |
| `linux-x86_64` | linux / x86_64 / 64 | `noone-native-helper-linux-x86_64` | 静态 musl ELF64（`alpine:3.20` `gcc -static -Os -s -frandom-seed=noone-native-helper`） |
| `linux-aarch64` | linux / aarch64 / 64 | `noone-native-helper-linux-aarch64` | 静态 musl ELF64（`alpine:3.20` `gcc -static -Os -s -frandom-seed=noone-native-helper`） |
| `windows-x86_64` | windows / x86_64 / 64 | `noone-native-helper-windows-x86_64.exe` | PE32+（MinGW-w64 `-Wl,--nxcompat,--dynamicbase,--no-insert-timestamp -frandom-seed=noone-native-helper`） |
| `windows-x86` | windows / x86 / 32 | `noone-native-helper-windows-x86.exe` | PE32（MinGW-w64 `-Wl,--nxcompat,--dynamicbase,--no-insert-timestamp -frandom-seed=noone-native-helper`） |

- **Docker MinGW 自动回退**：当宿主机未安装 `x86_64-w64-mingw32-gcc` 或 `i686-w64-mingw32-gcc` 但存在 `docker` 时，脚本自动通过 `alpine:3.20`（`--platform linux/amd64`，安装 `mingw-w64-gcc` 与 `i686-mingw-w64-gcc`）交叉编译 `windows-x86_64.exe` 与 `windows-x86.exe`。
- **离线 Ed25519 签名与自检**：当配置了 `NOONE_UPDATE_SIGNING_KEY` 时，脚本读取 `NOONE_UPDATE_PUBLIC_KEY`（未设置则解析 [`key.go`](../../internal/update/key.go) 中的 `DefaultPublicKey`），调用 `go run ./scripts/tools/packaging update-sign -version "native-helper-v1" -expected-pub` 生成 `SHA256SUMS.sig`，并立即执行 `update-verify` 完成离线自检。
- **控制面清单、魔数与条件验签**：[`ResolveNativeHelperBinary`](../../internal/assets/nativehelper.go)（调用 [`VerifyNativeHelperArtifact`](../../internal/assets/nativehelper.go)）同时校验 `SHA256SUMS`、`manifest.json`（`schema_version=1`、`platform_id`、`filename`、`size == len(raw)`、双清单 SHA-256 一致）、可执行文件头魔数（`linux-*` 为 `\x7fELF`，`darwin-*` 为 Mach-O 64 `0xfeedfacf`，`windows-*` 为 PE `MZ`）及内嵌字节实时 SHA-256；当内嵌资产存在 `dist/native_helper/SHA256SUMS.sig` **或**环境变量 `NOONE_REQUIRE_SIGNED_HELPER=1` 时，强制调用 [`VerifySignedChecksums`](../../internal/update/signed.go)（版本域 `"native-helper-v1"`）完成 Ed25519 验签，缺签名或验签失败直接拒绝加载。架构护栏 [`TestNativeHelperManifestAndBinaryHeaders`](../../internal/guardrails/arch_test.go) 在每次 `just check` 中静态校验全部 6 个二进制的 ELF/Mach-O/PE 机器架构头、双清单一致性及 `sources.sha256` 锁定状态；PR CI 在 Linux 与 macOS 运行器上从 C 源码开启 `-Wall -Wextra -Werror` 交叉编译并向本机产物发送真实 20 字节 NNHP `probe` 帧冒烟验证。

### 5.2 NNHP 二进制 stdin 协议与 helper 执行

- **NNHP 帧**：20 字节大端头，依次为魔数 `"NNHP"`（4 字节）、`version`（1，当前为 `1`）、`mode`（1：`1=probe`、`2=shellcode`、`3=PE`）、`flags`（2：`0x0001=IS_DLL`、`0x0002=HAS_EXPORT`）、`entry_offset`（4）、`payload_len`（4）、`arg_len`（4）；随后紧跟 `payload` 与 `arg` 字节，经子进程 stdin 写入。上限：`payload_len <= 16 MiB`、`arg_len <= 64 KiB`；probe 模式输出 `NNHP_OK platform=<platform> pid=<pid>`；错误输出 `NNHP_ERR:<error_code>:<message>`，退出码 `64=unsupported`、`65=bad_frame`、`66=bad_payload`、`67=mem_protect`、`68=pe_import`。
- **双槽暂存与规范路径校验**：Java 层对暂存目录、`inspect_pe_file` 与 `payload_path` 全面执行规范路径 `allowed_roots` 校验，校验 `helper_sha256`、可写性与非 Linux `noexec`，按 `helper_sha256` 维护最多 2 个同步暂存槽位（支持 64 位 Windows 上 x86 与 x64 helper 并存复用，避免运行中 `.exe` 删除冲突）。
- **并发输出、前置超时看门狗与进程树强杀**：`runHelperFrame` 在向子进程 `stdin.write` 之前即启动超时看门狗（默认 `10000 ms`、上限 `60000 ms`），由两个守护线程并发排空 stdout/stderr 并共享 `MAX_COMBINED_OUTPUT_BYTES = 160 * 1024` 预算。超时后：POSIX 优先通过公开基类反射 `Process.class.getMethod("pid")`（兼容 JDK 9–21+ 模块强封装，Java 5–8 回退 `UNIXProcess.pid`）获取 PID 并执行 `kill -KILL -- -<pid>` 强杀整个 `setpgid` 进程组，随后反射调用 `destroyForcibly`（回退 `destroy`）并关闭子进程流；Windows 由 helper 启动时绑定的 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` Job Object 保证整个子进程树随 helper 退出。
- **崩溃与错误码判定**：按行扫描 `stderr` 中的 `NNHP_ERR:` 且对退出码 `64..68` 强制映射结构化错误；非超时崩溃标记按目标 OS 区分（POSIX 为 `exitCode < 0 || exitCode >= 128` 且排除 `64..68`，Windows 仅对有符号 `exitCode < 0` 的 NTSTATUS 异常标记 `crashed=1`），崩溃仅终止隔离 helper 子进程，目标 JVM 保持存活。
- **Windows PE 用户态装载器与 COFF/BOF 执行**：`helper_windows.c` 在隔离 helper 进程内支持 `run_pe` 与 Windows x86/x64 COFF Beacon Object File（BOF）执行。PE 装载前由控制面 [`DetectPEMachine`](../../internal/javaexec/javaexec.go) 或远端 `inspect_pe_file` 校验 PE 架构（x86 `0x014c` / x86_64 `0x8664`）并分派对应位宽 helper，C 层基于 64 位无溢出区间检查全面校验 DOS/NT/OptionalHeader、`DataDirectory` 计数、节原始与虚拟边界、重定位块及每条重定位写入边界（基址偏移非零但缺失重定位时报错中止）、导入表与 `FirstThunk`/`OriginalFirstThunk` 逐项边界、导出表三数组与转发导出拦截、TLS 目录与回调指针范围及入口点边界。BOF 执行（[`bof.go`](../../internal/javaexec/bof.go)）支持默认入口 `go`、BeaconDataPack 结构化参数 `args` 或原始 `bof_args_b64`（上限 `1 MiB`），在隔离 helper 中捕获 `BeaconOutput` 与 `stdout`/`stderr` 并以明文返回；Linux 目标的原生 helper 还可结合 `memory_load_mode`（`auto`/`memfd`/`disk`）优先通过 FFM/JNA `memfd_create` 内存执行。
- **显式确认的进程内模式**：`execution_mode=in_process` 要求 `confirm_in_process=true`（否则返回 `confirmation_required`），仅接受内联载荷并双端校验声明平台三元组一致。适配层 `exec_in_process_shellcode` 按目标指针位宽与 32 位 Windows `StdCallLibrary` 适配系统调用签名：Windows 校验 `VirtualProtect` 返回非零后再跳转并在 `finally` 释放缓冲与映射；POSIX 使用标准 W^X `mmap(RW) + mprotect(RX)`，当 `darwin/arm64` 因硬化运行时拒绝 `mprotect(RX)` 时安全释放映射并返回 `mem_protect_failed`（不在 Java/JNI 边界切换线程级 `MAP_JIT` 写保护，引导改用纯 C 闭环的隔离 `helper` 模式）。

## 6. 统一信封、WebAPI、MCP 与 OPSEC

### 6.1 统一响应信封、只追加历史与缓存回放

- **统一信封与前置运行时校验**：[`JavaExecEnvelope`](../../internal/app/java_exec.go) 携带 `entry_id`、`panel`、`action`、`source`、`plugin_id`、`layer_id`、`plugin_ver`、`run_id`、`host_id`、`status`、`target_summary`、`cache_hit`、`duration_ms`、`truncated`、`error_code`、`error_message`、`data` 与明文运行 `logs`（遵循 NoOne 全可见零脱敏策略）。全部 15 个服务方法入口均前置本地校验 `site.Runtime == "java"`，非 Java 站点立即返回 `400 unsupported_runtime`。
- **只追加历史**：[`site_java_exec_history`](../../internal/store/site_cache.go) 不提供删除/清空接口，入库前先生成 `entry_id`（`jex_*`）写入信封再序列化 `response_json`，事务内每站点保留最新 `50` 条（查询上限 `200`）；支持按 `panel` 与 `include_response=all|latest|none` 查询及 `?mode=cached` 离线只读回放（离线模式下全部子面板交互控件与类/资源条目点击均置禁用态）。

### 6.2 WebAPI 路由

路由定义位于 [`routes.go`](../../internal/webapi/routes.go)，处理函数位于 [`java_exec.go`](../../internal/webapi/java_exec.go)，全部使用 `RouteAuthSession` 会话鉴权，错误码经 `javaExecHTTPStatus` 映射为 `400`、`413`、`404`、`409`、`503` 或默认 `422`。核心端点如下：

| 方法 | 路径 | 审计动作 | 请求体上限/说明 |
| --- | --- | --- | --- |
| `POST` | `/api/sites/{id}/java-exec/probe` | `java.code_exec.probe` | 可选 `staging_path` |
| `POST` | `/api/sites/{id}/java-exec/bytecode` | `java.code_exec.bytecode` | `6 MiB`（最多 2 MiB 类字节的 Base64/Hex JSON） |
| `POST` | `/api/sites/{id}/java-exec/snippet/compile` | `java.code_exec.snippet.compile` | `24 MiB`（可含编译期 classpath JAR） |
| `POST` | `/api/sites/{id}/java-exec/snippet/run` | `java.code_exec.snippet.run` | `24 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jna/runtime` | `java.code_exec.jna_runtime` | `2 MiB`（含 `tool_id="ffm"` 桥接调用） |
| `POST` | `/api/sites/{id}/java-exec/jna/native` | `java.code_exec.native_library` | `24 MiB`（可含最多 16 MiB 内联数据） |
| `POST` | `/api/sites/{id}/java-exec/jar/load` | `java.code_exec.jar_load` | `24 MiB`（可含最多 16 MiB 内存 JAR 的 Base64） |
| `POST` | `/api/sites/{id}/java-exec/jar/inspect` | `java.code_exec.jar_inspect` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jar/invoke` | `java.code_exec.jar_invoke` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jar/unload` | `java.code_exec.jar_unload` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/native/probe` | `java.code_exec.native_probe` | `1 MiB`（返回 `ffm_available`、`memfd_available`、`memory_load_mode` 等能力） |
| `POST` | `/api/sites/{id}/java-exec/native/shellcode` | `java.code_exec.native_payload` | `2 MiB`（最多 256 KiB 内联载荷） |
| `POST` | `/api/sites/{id}/java-exec/native/pe` | `java.code_exec.native_payload` | `2 MiB` |
| `POST` | `/api/sites/{id}/java-exec/native/bof` | `java.code_exec.native_bof` | `2 MiB`（Windows x86/x64 COFF BOF 载荷、`bof_entry` 与 BeaconDataPack `args`/`bof_args_b64`） |
| `GET` | `/api/sites/{id}/java-exec/history` | 无 | `limit` 默认 50、最大 200；`panel`；`include_response=all|latest|none` |
| `GET` | `/api/sites/{id}/java-exec/artifacts/{artifactId}` | 无 | 单类返回 `.class`（`application/java-vm`），多类返回内存 `.jar`（`application/java-archive`）；可选 `?class=` 选取多类中的指定类，响应带 `X-Content-Type-Options: nosniff` |

### 6.3 MCP 作用域、Java 投影工具与 `allowed_roots` 边界

作用域常量定义于 [`app.go`](../../internal/app/app.go)：`codeexec:read`（非高危）、`codeexec:manage`（高危）与 `native:execute`（`ScopeNativeExecute`，高危）。工具定义于 [`tools_java.go`](../../internal/mcpserver/tools_java.go) 的 `javaCodeExecTools`，按站点权限与投影筛选定义在 [`mcpserver.go`](../../internal/mcpserver/mcpserver.go)，仅对拥有未过期授权且 `runtime == "java"` 的站点暴露。

| MCP 工具 | 作用域 | 关键边界与路径校验 |
| --- | --- | --- |
| `inspect_java_code_exec` | `codeexec:read` | `action=probe`（默认）/`jar_list`/`jar_classes`/`jar_describe`/`native_probe`；`staging_path`、返回的 `staging_dir` 及磁盘模式 `jar_id` 的规范路径均受 `allowed_roots` 复核 |
| `run_java_bytecode` | `codeexec:manage` | 支持内联 Base64/Hex `<= 2 MiB`（>512 KiB 自动分片）或 `artifact_id`；守护线程 `timeout_ms` 超时保护；父加载器 `tccl`/`jdk_only`/`jar` + `parent_jar_id` |
| `run_java_snippet` | `codeexec:manage` | `compile_only=true` 仅本地 ECJ 编译并缓存产物；支持同时传入 `classpath_jar_b64` 与 `parent_jar_id`；磁盘父 JAR 规范路径受 `allowed_roots` 复核 |
| `manage_java_jna_tool` | `codeexec:manage`（`bridge_invoke` 写动作强制升级 `native:execute`） | `status`/`install`/`uninstall` 与 `bridge_*`；`bridge_invoke` 实施显式 `tool_action` 白名单（拒绝 `install`、`uninstall`、`exec_in_process_shellcode` 及未知动作），且**凡 `tool_action` 非只读（`status`、`list_handles`），无论 `tool_id` 取值或是否携带 `lease_id`，一律强制校验 `ScopeNativeExecute`**；`call_args` 中路径键非字符串类型直接报 `invalid_input`，配置 `allowed_roots` 时对 `staging_dir`/`path` 及含分隔符、`..` 或 `.dll`/`.so`/`.dylib` 后缀的库名执行控制面与目标端规范路径双重校验 |
| `invoke_java_native` | `native:execute` | 配置 `allowed_roots` 时，含路径分隔符、`..` 或 `.dll`/`.so`/`.dylib` 扩展名的 `library` 必须为允许根内的显式绝对路径并通过目标端规范路径校验 |
| `load_java_jar` | `codeexec:manage` | `action=load_disk` 的 `path` 经控制面与目标端规范路径双重 `allowed_roots` 校验；`load_memory`/`assemble_*` 支持 Base64、256 KiB 分片上传与 `artifact_id` |
| `invoke_java_jar` | `codeexec:manage` | `invoke`（默认）或 `run_main`；配置 `allowed_roots` 时复核磁盘模式 `jar_id` 的规范路径，`run_main` 在 `finally` 恢复 TCCL |
| `unload_java_jar` | `codeexec:manage` | 卸载句柄并关闭 ClassLoader/释放内存字节，`force=true` 可越过父引用检查；保留原始磁盘文件 |
| `execute_native_shellcode` | `native:execute` | `payload_path` 与 `staging_path` 经控制面与目标端规范路径双重 `allowed_roots` 校验；`execution_mode=helper`（默认）或 `in_process`（必须 `confirm_in_process=true`） |
| `execute_native_pe` | `native:execute` | 仅 Windows 目标与 x86/x64 PE；`payload_path` 与 `staging_path` 经双重 `allowed_roots` 校验；可选 `export_name` 调用 DLL 导出 |
| `java_exec_native_bof` | `native:execute` | Windows x86/x64 COFF BOF 隔离执行；`bof_path` 与 `staging_path` 经控制面与目标端规范路径双重 `allowed_roots` 校验；支持 `bof_bytes_b64`/`bof_bytes_hex`/`bof_path`、`bof_entry`（默认 `go`）、BeaconDataPack `args`/`bof_args_b64` 与 `memory_load_mode` |

### 6.4 OPSEC 目录操作

[`opsec.go`](../../internal/opsec/opsec.go) 将全部代码执行相关操作登记为 `NoOpsec: true`（NO OPSEC），并按路由/工具映射：

| OPSEC 操作 ID | 标题 | 映射的 WebAPI 路由 | 映射的 MCP 工具 |
| --- | --- | --- | --- |
| `java.code_exec.read` | Java code execution probe | `POST /api/sites/{id}/java-exec/probe`、`POST .../jar/inspect`、`POST .../native/probe` | `inspect_java_code_exec` |
| `java.code_exec.bytecode` | Java bytecode execution | `POST .../bytecode` | `run_java_bytecode` |
| `java.code_exec.snippet` | Java snippet execution | `POST .../snippet/compile`、`POST .../snippet/run` | `run_java_snippet` |
| `java.code_exec.jna_runtime` | JNA runtime management | `POST .../jna/runtime` | `manage_java_jna_tool` |
| `java.code_exec.native_library` | Native library invocation | `POST .../jna/native` | `invoke_java_native` |
| `java.code_exec.jar_load` | Java JAR load | `POST .../jar/load` | `load_java_jar` |
| `java.code_exec.jar_invoke` | Java JAR execution | `POST .../jar/invoke` | `invoke_java_jar` |
| `java.code_exec.jar_unload` | Java JAR unload | `POST .../jar/unload` | `unload_java_jar` |
| `java.code_exec.native_payload` | Native payload execution | `POST .../native/shellcode`、`POST .../native/pe` | `execute_native_shellcode`、`execute_native_pe` |
| `java.code_exec.native_bof` | Native COFF/BOF execution | `POST .../native/bof` | `java_exec_native_bof` |

### 6.5 前端工作台、一步 JNA、FFM/BOF、实战模板与跨工作台联动

[`JavaExecView.tsx`](../../frontend/src/components/JavaExecView.tsx) 基于共享壳层 [`JavaWorkbenchShell.tsx`](../../frontend/src/components/workbench/JavaWorkbenchShell.tsx) 与 [`java-exec/`](../../frontend/src/components/java-exec) 下的 `JavaExecJarPanel.tsx`、`JavaExecJnaPanel.tsx`、[`JavaExecFfmPanel.tsx`](../../frontend/src/components/java-exec/JavaExecFfmPanel.tsx)、`JavaExecNativePanel.tsx`、`JavaExecConfirmDialog.tsx` 组成**三视图工作台**（`Java 执行` / `依赖库 (JAR)` / `原生调用`）加右侧可折叠「历史与运行日志」抽屉，仅对 Java 站点展示 `site-nav-java-exec`；站点侧边栏按 `核心运维` → `网络与探测` → `容器与运行时` → `扩展`（`插件管理` 固定置底）划分，并严格按可见顺序为前 9 项分配数字快捷键 `⌘1..⌘9` / `Ctrl+1..Ctrl+9`（第 10 项起不绑定字母快捷键以避免冲突）。目标环境与运行态信息由系统诊断（`diag.sys_info`）统一采集，前端通过 `latestSnapData`（回退 `site.capabilities.runtime`）同步推导推荐编译目标版本与原生平台三元组（OS / Arch / 位宽），工作台顶部与原生子页保持单行导航，不重复提供环境探测按钮与环境摘要浮层；后端 `POST /api/sites/{id}/java-exec/probe`、`POST /api/sites/{id}/java-exec/native/probe` 与 MCP `inspect_java_code_exec` 保持兼容供无头 API/MCP 场景使用：

- **Java 执行（合并源码与字节码）**：默认智能 `WrapSource`（自动识别代码片段或完整类源码并提升顶层 `import`、自动探测入口方法与编译期 Servlet/Spring API Stub），支持线程级无全局污染 `stdout` / `stderr` 明文捕获与回显；工具栏内置 6 个开箱实战模板（[`javaRecipes.ts`](../../frontend/src/lib/java/javaRecipes.ts)）以及「保存为脚本插件」弹窗，可将任意 Java 片段及其参数 schema 持久化至本地工作区并在 `PluginsView` 的「脚本插件」分组中通过 `PluginSchemaForm` 一键参数化运行。
- **依赖库 (JAR) 与零落盘 JDBC 驱动**：支持拖放内存挂载、父加载器多选（`jars` / `loader`）、类与方法浏览及构造调用；数据库管理配置弹窗在 Java 站点下自动静默列举已挂载 `jar_*` 句柄，点击芯片一键追加 `jar:<jar_id>` 至 `java.driver_libs` 实现目标端零落盘加载 JDBC 驱动。
- **原生调用（JNA / FFM / Shellcode / Windows PE / BOF）**：`C-ABI (JNA)` 默认采用**一步调用 (`action="call_once"`)** 视图（支持常用库快捷选择、`out_buffer`/`out_string` 自动分配与读回、按需自动安装 JNA 与自动释放句柄，并明文渲染 `return_value`、`last_error` 与 `out_params[]` 的 UTF-8/Hex/Base64），原有的分步有状态句柄会话保留在可折叠的「高级句柄会话模式」中；[`JavaExecFfmPanel.tsx`](../../frontend/src/components/java-exec/JavaExecFfmPanel.tsx) 为 JDK 22+ 提供 FFM 能力探测、零落盘 C-ABI 符号调用、Linux `memfd_create` 内存 `.so` 加载（`dlopen_memfd`）与活动句柄查看；`JavaExecNativePanel.tsx` 同时承载 `Shellcode`、`Windows PE` 与 `COFF/BOF`（结构化 BeaconDataPack 参数或 Base64 参数、显式确认弹窗）执行表单。
- **跨工作台联动与深链回放**：支持 `?tab=java_exec&panel=...&action=...` 深链与旧面板别名归一化、离线 `?mode=cached` 只读回放，以及接收来自 `JavaInspectorView` 的 ClassLoader 绑定（`parent: { kind: "loader", loader_id }`）与反射调用样板预填。

## 7. 本地验证命令

- 全仓快速护栏（Go/前端格式、单元测试、lint、i18n、类型检查与前端构建）：`just check`。
- Java 代码执行真实 JVM 集成测试（需要本地 JDK 17、`internal/assets/dist/NoOneConnector.class` 与 `build/javagen`）：`CGO_ENABLED=0 go test ./internal/app -run TestJavaCodeExecRealJVMAndECJ -v`。
- 资产/分层/协议/文档与 E2E 护栏：`CGO_ENABLED=0 go test ./internal/assets ./internal/javaexec ./internal/opsec ./internal/mcpserver ./internal/app ./internal/guardrails`。
- 前端单元测试（含 `javaExecHelpers.test.ts`）：`pnpm --dir frontend test`。
- 重建 JavaGen CLI 并校验：`just test-javagen && ./scripts/build-javagen.sh build/javagen`。
- 重建内嵌 Java 插件类与精简 JNA 资产（修改 `plugins/java_code_exec/java/*.java` 或 JNA 锁定版本后）：`just build-assets`；修改 `native/helper/` 后重建 6 平台确定性 helper：`./scripts/build-native-helper.sh`（macOS 使用宿主机 `clang`，Linux 与缺少本地 MinGW-w64 时的 Windows 自动通过 Docker `alpine:3.20` 交叉编译；可通过 `NATIVE_HELPER_OUT_DIR` 指定临时验证输出目录）。
- Playwright E2E：`pnpm --dir e2e exec playwright test --config playwright.headless.config.ts tests/java-code-exec.spec.ts`（或 `just e2e-headless tests/java-code-exec.spec.ts`）。

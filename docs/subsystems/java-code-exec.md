# Java 代码执行（`java_exec`）

本文记录 Java 站点代码执行工作台（`java_exec`）四个阶段已交付的架构、协议边界、插件分层、安全护栏与验证方式（对应 issue #20）：

| 阶段 | 状态 | 能力范围 |
| --- | --- | --- |
| Phase 1 | 已交付 | `java_exec` 侧边栏工作台骨架、统一响应信封与运行日志、只追加历史与离线缓存回放、`java.bytecode` v1.1.0（纯内存 `defineClass` / 父类加载器选择 / 大字节码分片组装 / 结构化异常堆栈）、`java.snippet` v1.0.0（本地 ECJ 编译 + 守护线程执行 + 产物缓存与下载） |
| Phase 2 | 已交付 | `java.jar` v1.0.0 隔离 JAR 装载器（磁盘 `<= 128 MiB` 与纯内存 `<= 16 MiB` 双模式、ZIP Central Directory 解析、Multi-Release 解析、父类加载器链、类/资源浏览、`invoke`/`run_main` 与 TCCL 恢复、卸载） |
| Phase 3 | 已交付 | `java.jna` v1.0.0 类型化 C-ABI / FFI 调用与工具提供者（按平台精简 JNA 5.13.0 JAR、暂存目录可写与 `noexec` 校验、纯反射调用、内存句柄与跨插件 `tools` 桥接租约） |
| Phase 4 | 已交付 | `native.loader` v1.0.0 隔离原生 helper（6 平台预编译二进制、NNHP 二进制 stdin 协议、stdout+stderr 共享 `160 KiB` 预算、进程组/Job Object 超时终止、崩溃隔离、Windows PE 用户态装载器与显式确认的 JNA 进程内 shellcode 模式） |

## 1. 常驻宿主 `java.code_exec.host` 与分层隔离

[`NoOneConnector.java`](../../connectors/java/NoOneConnector.java) 维持 16 槽、总载荷上限 `2097152` 字节（2 MiB）、单插件载荷上限 `262144` 字节（256 KiB）的插件 LRU 缓存。`java.code_exec.host` v1.0.0（[`JavaCodeExecHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecHostPlugin.java)，单个顶层类、Java 1.5 / major `49.0`、零内部类/匿名类）不新增协议或连接器改动，而是常驻占用 16 槽中的单个槽位，统一管理：

- 连接绑定的 `host_id`（构造时生成 `host_` + 8 字节随机数的十六进制，共 16 位十六进制字符）；
- 按需装载并缓存的内部分层插件；
- 分片上传会话（最多 `4` 个并发、TTL `10` 分钟、单会话上限 `16 MiB`，`upload_id` 形如 `upl_...`）；
- 活动 JAR 句柄注册表（`jar_*`）；
- 跨插件、仅使用 JDK 类型的工具提供者（`toolProviders`）与消费者租约表（`toolLeases`）；
- 由宿主统一登记并在关闭时递归清理的暂存临时目录。

### 1.1 内部分层与 `IsInternalPluginID`

控制面通过 [`IsInternalPluginID`](../../internal/javaexec/javaexec.go) 将 `java.code_exec.host`、`native.loader.helper` 及所有 `java.code_exec.*` 前缀识别为内部层：

- [`ListSitePlugins`](../../internal/app/app.go) 在插件列表中隐藏这些内部 ID，并同步从 `CacheCount` / `CacheBytes` 中扣除；
- `LoadSitePlugin`、`UnloadSitePlugin`、`ExecSitePlugin` 直接以 `invalid_input` 拒绝外部对内部层的直接加载、卸载与执行；
- 内部层载荷由 [`codeexecassets.go`](../../internal/assets/codeexecassets.go) 内嵌并校验魔数 `0xCAFEBABE`、major `49` 与体积上限 `262144` 字节，控制面按连接密钥哈希缓存 Java 5 通用变体并在发送前随机化类名。

各层标识与职责如下：

| 层/插件 ID | 版本 | 角色 | 源文件 |
| --- | --- | --- | --- |
| `java.code_exec.host` | `1.0.0` | 常驻宿主（单槽） | [`JavaCodeExecHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecHostPlugin.java) |
| `java.code_exec.snippet.runner` | `1.0.0` | 内部片段执行层 | [`JavaCodeExecRunnerPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecRunnerPlugin.java) |
| `java.code_exec.jar.host` | `1.0.0` | 内部 JAR 宿主分层 | [`JavaCodeExecJarHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java) |
| `java.code_exec.jna.adapter` | `1.0.0` | 内部 JNA 适配层 | [`JavaCodeExecJnaAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java) |
| `native.loader.helper` | `1.0.0` | 内部原生 helper 分层 | [`JavaCodeExecNativeHelperPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecNativeHelperPlugin.java) |
| `java.bytecode` | `1.1.0` | 公共字节码插件（`parent_kind=jar` 时经宿主层路由） | [`BytecodeLoaderPlugin.java`](../../plugins/bytecode_loader/java/BytecodeLoaderPlugin.java) |

`layer_exec` 在宿主内为每个层创建独立的子 `JavaCodeExecHostPlugin(parent)` ClassLoader 并用 `defineClass` 装载层字节码，随后以 `host_bind` 注入宿主回调（`host_id`、`take_upload`、`register_jar`/`get_jar`/`remove_jar`/`list_jars`、`resolve_parent_loader`、`tool_register`/`tool_unregister`/`tool_active_leases`、`register_temp_dir`、`tools`）。层载荷上限 `262144` 字节，宿主以常量时间比较校验 SHA-256，失配返回 `digest_mismatch`；宿主记录层摘要，摘要变化时关闭并重载旧层。控制面另有 `stagedHostLayers[layerID]` SHA 缓存，已暂存时省略 `layer_payload`，若目标返回 `layer_not_staged` 再携带载荷重试。

### 1.2 `host_id` 生命周期与分片上传

控制面 [`invokeJavaExecHost`](../../internal/app/java_exec_host.go) 在每次宿主响应中提取 `host_id` 并记录到站点连接缓存的 `codeExecHostID`：当目标返回的 `host_id` 与缓存不同（重连、进程重启或宿主重载）时，清空 `stagedHostLayers`、`loadedJarBytes`、`loadedJarSHA` 与 `pendingJarUploads`，避免沿用失效的层/句柄状态。

[`uploadChunkedToHost`](../../internal/app/java_exec_host.go) 与面向 JAR/JNA 的自动分片使用宿主 `assemble_begin`（`total_bytes` 1..`16777216`、可选 `sha256`、`purpose` 默认 `jar`）→ `assemble_append`（每片 `256 KiB`，刷新 TTL，累计不得超过声明总量）→ 失败时 `assemble_abort`；`assemble_status` 可查询接收进度。层插件通过 `take_upload` 取走并移除会话，宿主再次校验总长度与期望 SHA-256。上传会话被 `pruneUploadsLocked` 按 TTL 清理，超过 `4` 个并发会话返回 `too_many_uploads`。

### 1.3 `allowed_roots` 感知的暂存目录选择与 Linux `staging_noexec`

`action="probe"` 的宿主实现 `selectStagingDir` 按以下优先级挑选暂存目录候选：

1. 显式 `staging_path`（若有）；
2. 当传入非空 `allowed_roots`（按行分隔）时，依次尝试每个允许根目录；
3. 未提供 `allowed_roots` 时，依次尝试目标 JVM 的 `java.io.tmpdir` 与 `user.dir`。

宿主对候选目录执行真实临时文件写入探测（`probeWritable`），返回首个存在且可写的目录；若都不写但存在候选，则返回首个候选并在结果中如实标记 `staging_writable=0`。控制面 [`ProbeJavaCodeExec`](../../internal/app/java_exec.go) 与 `probeTargetPlatformForCodeExec` 在 MCP 授权带有 `allowed_roots` 时，把允许根目录以换行拼接为 `allowed_roots` 传给宿主（隐式暂存目录探测），并在返回后再次以 `fsmanager.CheckAllowedRoots` 复核 `staging_dir`；MCP 工具的显式路径参数同样在控制面经 `fsmanager.CheckAllowedRoots` 词法边界校验。此外，`JavaCodeExecNativeHelperPlugin` 与 `JavaCodeExecJnaAdapterPlugin` 在复用已暂存 helper 或返回 `already_installed` 时都会校验当前请求目录的规范路径包含关系，防止越权复用或回显其他暂存根目录。

Linux 上 `detectNoExec` 依次解析 `/proc/self/mountinfo` 与 `/proc/mounts`，按最长挂载点前缀匹配目标路径，合并 `mountinfo` 的超级块选项后检查 `noexec` 标志，返回 `staging_noexec`：

- `"1"`：落在 `noexec` 挂载；
- `"0"`：命中可执行挂载；
- `"unknown"`：非 Linux、无法读取挂载表或未匹配到挂载点。

`probe` 还返回 `java_version`、`java_vm_version`、`java_vendor`、`java_vm_name`、`class_version`、`class_major`、`pid`、`os_name`/`os_arch`/`bits`/`endian`、`tmp_dir`/`work_dir`、`staging_dir`/`staging_writable`/`staging_noexec`、`jna_status`、`active_jars`、`active_uploads`、`active_jna_handles`、`active_tool_leases`、`helper_staged`。控制面补齐 `recommended_target_release`（由 [`RecommendedTargetRelease`](../../internal/javaexec/javaexec.go) 根据 `class_major` 计算）、`compiler` ECJ 能力矩阵、`helper_available`（内嵌平台 helper 存在或目标已暂存）与缓存的 `bytecode_loaded`/`runner_loaded`。

### 1.4 级联卸载与清理

- 宿主 `close` 依次清理上传会话、释放全部工具租约（调用提供者 `tool_release_lease`）、对提供者调用 `tool_close`、强制移除所有 JAR 句柄（关闭 ClassLoader/`ZipFile`）、对全部层调用 `close`、递归删除登记过的临时目录。
- 控制面 `UnloadSitePlugin`：卸载 `java.bytecode` 或 `*` 时会级联卸载 `java.code_exec.snippet.runner` 与 `java.code_exec.host`（若曾装载），并清空该站点的 `codeExecHostID`、层暂存摘要、内存 JAR 字节与挂起上传；卸载 `*` 同时清空 `javaPayloads`；卸载其他插件时，若宿主存在则向宿主发送 `tools_bridge` 的 `consumer_unloaded` 以回收该消费者的租约；JAR 卸载拒绝仍被其他句柄作为父加载器引用的句柄，除非 `force=true`（返回 `handle_in_use`）。
- `DeleteSite` 调用 [`cleanupSiteJavaExecArtifacts`](../../internal/app/java_exec.go) 清理站点产物缓存，并移除站点连接缓存与会话状态。

## 2. Phase 1：`java.bytecode` v1.1.0 与 `java.snippet` v1.0.0

### 2.1 `java.bytecode` v1.1.0

- **零临时文件**：插件继承 `ClassLoader` 并以 `defineClass` 纯内存装载类，移除 `java.io.tmpdir` 与 `URLClassLoader`，执行后清空 `targetClassBytes`。
- **父 ClassLoader 选择**：支持 `tccl`（默认，线程上下文类加载器）、`jdk_only`（隔离应用依赖的 JDK/Platform 加载器）与 `jar`。当 `parent_kind="jar"` 时，控制面将 `java.bytecode` 作为层经 `java.code_exec.host` 的 `layer_exec` 路由，传入 `parent_jar_id`，由宿主 `resolve_parent_loader` 返回对应 JAR 句柄的 ClassLoader；非 `jar` 模式走既有内置插件直接调用路径。
- **大字节码分片组装**：超过 `512 KiB`（`MaxBytecodeInlineBytes`）且不超过 `2 MiB`（`MaxBytecodeTotalBytes`）的类字节由控制面透明执行 `assemble_begin` → `assemble_append`（每片 `256 KiB`）→ `exec`（携带 `upload_id`），失败自动 `assemble_abort`。`parent_kind=jar` 时使用宿主层分片上传（`uploadChunkedBytecodeHostLayer`），其余模式使用 `java.bytecode` 插件自身分片会话；两条路径均为最多 `4` 个并发会话、TTL `10` 分钟并校验 SHA-256，支持 `artifact_id`/`artifact_class_name` 从片段产物直接取类。
- **版本校验与异常**：`defineClass` 前校验类文件主/次版本是否超过目标 JVM 的 `java.class.version`，否则返回 `class_version_unsupported`；结果上限 `160 KiB`，结构化异常包含 `exception_class`、`exception_message` 与最多 `64 KiB` 的 `stack_trace`（`stack_truncated` 标记），超时默认 `30000 ms`、最大 `180000 ms`。

### 2.2 `java.snippet` v1.0.0（ECJ 编译、编译期 classpath 与 SHA-256 校验）

- **本地编译器**：[`build.gradle.kts`](../../javagen-cli/build.gradle.kts) 以 `runtimeOnly` 引入 `org.eclipse.jdt:ecj:3.38.0`（支持 `-source/-target` `1.5` 至 `21`），复用既有 `build/javagen/jre`。[`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java) 与 [`SnippetCompiler.java`](../../javagen-cli/src/main/java/com/noone/javagen/SnippetCompiler.java) 提供 `--compiler-info` 与 `compile` 子命令；控制面经 [`compile.go`](../../internal/javagen/compile.go) 的 `Runner.CompileSnippet` 调用。
- **模板与诊断行号映射**：[`BuildBodySnippetSource`](../../internal/javaexec/javaexec.go) 将 `body` 模板包装为随机化类名并注入 `args`、`params` 与 `StringWriter`/`PrintWriter`（`print`/`println`/`printf`）；`class` 模式通过 [`InferPrimarySourceName`](../../internal/javaexec/javaexec.go) 与 [`InferDeclaredPackage`](../../internal/javaexec/javaexec.go) 推断源码文件名与主类 FQCN。`/snippet/compile`、`/snippet/run` 与 `run_java_snippet` 同时兼容 `"mode"` 作为 `"template"` 的别名（两者冲突或取值非法时返回 `400 invalid_input`）。控制面 [`java_exec.go`](../../internal/app/java_exec.go) 将 ECJ 诊断行号回算为用户编辑器行号 `user_line`。限制：源码上限 `64 KiB`、单次最多 `16` 个类、总产物上限 `256 KiB`。
- **编译期 classpath**：控制面输入支持显式 `classpath_jar_b64`（解码上限 `16 MiB`）或已加载 `parent_jar_id` 的原始字节：内存 JAR 来自站点缓存 `loadedJarBytes`，`load_disk` 磁盘父 JAR 在缓存未命中时通过层动作 `export_classpath_jar`（`256 KiB` 分片、上限 `16 MiB`、实时核对磁盘 SHA-256）拉取到控制面，并传入 ECJ `compile` 请求的 `classpath_jars_b64`。`SnippetCompiler` 最多接受 `4` 个 JAR、总大小 `16 MiB`；它把 classpath JAR 写入短期目录下的 `cp-*.jar`，以 `-classpath` 交给 ECJ，并在 `finally` 中与源码临时文件一并删除。每个编译产物条目包含 `sha256` 与主/次版本、无参构造与 `toString()` 覆写检测元数据。
- **`parent_kind="jar"` 宿主动态绑定与摘要校验**：`RunJavaSnippet` 在 `parent_kind="jar"` 时经宿主层 `java.code_exec.snippet.runner` 路由，并把编译期使用的父 JAR SHA-256 作为 `expected_parent_jar_sha256` 传给执行层；Runner 与宿主的 `resolveParentLoader` 在登记表及磁盘文件层面实时比对 SHA-256，磁盘 JAR 被篡改或删除即返回 `jar_digest_mismatch`。`java.snippet` 的执行层同样支持 `tccl` 与 `jdk_only`。
- **守护线程执行与版本对齐**：目标端 `run_snippet` 在名为 `noone-snippet-exec` 的守护线程中实例化无参构造并调用 `toString()`（`class` 模式默认禁止退回到 `Object.toString()`，需显式 `allow_default_to_string`），执行超时范围 `100 ms`–`60000 ms`（默认 `10000 ms`），超时后中断守护线程并返回 `execution_timeout` / `timed_out=1`（受 JVM 限制无法强制终止阻塞系统调用）。未显式指定 `target_release` 时按目标 `java_version`/`class_major` 自动对齐，若站点能力缺少版本信息则先探测宿主。目标端还校验类文件版本、类数量与产物总字节上限。
- **产物缓存与下载**：编译产物按站点缓存在内存中（TTL `1h`、每站点最多 `16` 份），[`GetJavaExecArtifact`](../../internal/app/java_exec.go) 支持单类 `.class`（`application/java-vm`）下载，多类在内存打包为 `.jar`（`application/java-archive`，`META-INF/MANIFEST.MF` 带 `Main-Class`），并支持 `?class=` 选取多类产物中的指定类；站点删除时清理缓存。

## 3. Phase 2：`java.jar` v1.0.0

[`JavaCodeExecJarHostPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java) 作为内部层 `java.code_exec.jar.host` v1.0.0 运行，既是宿主句柄分发器、JAR ClassLoader 也是 `Runnable` 工作线程。宿主在 `jarHandles` 中保存每个句柄的 `mode`、`label`、`path`、`sha256`、`size_bytes`、`class_count`、`resource_count`、`main_class`、`multi_release`、`parent_kind`/`parent_jar_id`、`loaded_at_ms` 及加载器对象；控制面 `cacheJavaExecArtifact` 外的 `loadedJarBytes` 也为 `parent_jar_id` 编译期 classpath 保留最多 `16 MiB` 原始 JAR 字节，卸载时遗忘。

- **双模式装载**：
  - **磁盘模式**：上限 `128 MiB`（`MAX_DISK_JAR_BYTES`），使用 `ZipFile` 按需读取、不解包类字节到磁盘，卸载仅关闭 `ZipFile` 并保留原始磁盘文件；
  - **纯内存模式**：内联 `<= 256 KiB` 或分片上传 `<= 16 MiB`（`MAX_MEM_JAR_BYTES`），在内存中解析 ZIP End-of-Central-Directory（`0x06054b50`）与 Central Directory（`0x02014b50`），支持 `STORED`（0）与 `DEFLATED`（8）并做 CRC32 校验，零磁盘产物；控制面在内存 JAR 超过 `256 KiB` 时自动通过宿主的 `assemble_begin/append`（`purpose=jar`）上传并由 `load_memory` 携带 `upload_id` 取回。
- **ZIP-slip / ZIP-bomb 护栏**：两种模式均限制条目数 `<= 65536`、解压总量 `<= 512 MiB`、单条目 `uncompressed > 4 MiB` 且压缩比 `> 100` 时判定可疑并返回 `zip_bomb_detected`；条目路径经 `isSafeZipEntryName` 拒绝绝对路径、`..` 逃逸与盘符/反斜杠穿越（`zip_slip_detected`）；非法目录/截断条目返回 `invalid_jar`，缺失或损坏的 `jnidispatch`/类结构按具体错误码返回。
- **Multi-Release 解析**：读取 `META-INF/MANIFEST.MF` 的 `Multi-Release: true`，当目标 JVM 支持且 feature `>= 9` 时，从 `META-INF/versions/<v>/` 中为每个逻辑条目选择不超过目标版本的最高版本，构建 `logicalToPhysical` 映射；版本化条目不会重复进入 `classes`/`resources` 列表，句柄元数据标记 `multi_release=1`。
- **父 ClassLoader 链**：支持 `jdk_only`（默认）、`target_tccl`、`target_system` 与 `jar`（通过宿主 `resolve_parent_loader` 递归引用另一 JAR 句柄）。注册为其他句柄父加载器的 JAR 在非 `force` 卸载时返回 `handle_in_use`，`force=true` 可强制解除；卸载时关闭 ClassLoader/`ZipFile` 并从宿主注册表移除，保留原始磁盘文件。
- **浏览、描述与调用**：
  - `list_jars` 返回活动句柄列表与元数据；
  - `list_classes` 支持 `query` 子串过滤、分页 `offset`/`limit`（`limit` 上限 `500`）与 `include_resources`；
  - `describe` 可检查类或资源：类路径返回 `physical_entry`、`size_bytes`、`class_major`/`class_minor`、`sha256`，以 `Class.forName(name, false, jar)` 禁止初始化 `<clinit>`，反射列出构造器（上限 100）、方法（上限 200）与字段（上限 100）；资源返回物理条目、大小与 `sha256`；
  - `invoke` 在守护线程 `noone-jar-invoke` 中按名称与字符串参数数量匹配公共/声明方法，必要时实例化无参构造；`run_main` 在 `noone-jar-main` 中以 `Main-Class`（或显式 `class_name`）调用 `public static void main(String[])`，并在 `finally` 中把线程上下文类加载器恢复为调用前的 `prevTccl`。默认超时 `10000 ms`、上限 `60000 ms`，结果上限 `160 KiB`，异常堆栈上限 `64 KiB`；超时返回 `execution_timeout`。
- **多类片段产物移交**：前端 `java-exec-stage-jar-btn` 仅在片段产物类数大于 `1` 时出现；`jar-load-staged-btn` 调用 `/jar/load` 的 `action=load_memory` 并携带 `artifact_id`。控制面 `buildInMemoryJARFromArtifact` 在内存合成 `META-INF/MANIFEST.MF`（`Main-Class` 为主类）与全部 `.class` 条目，再按内存模式（必要时自动分片）挂载到宿主。

## 4. Phase 3：`java.jna` v1.0.0

[`JavaCodeExecJnaAdapterPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java) 作为内部层 `java.code_exec.jna.adapter` v1.0.0 运行，保持 Java 1.5（major `49.0`）兼容且**不依赖编译期 JNA 类型**：所有 `com.sun.jna.*` 访问均通过反射完成。

- **确定性单平台精简 JNA 资产**：[`exportSlimJnaAssets`](../../javagen-cli/build.gradle.kts) 使用锁定的 `jna-5.13.0.jar`（排除 `jna-platform`），为 8 个平台导出 `internal/assets/dist/codeexec/jna/jna-<platform>.jar`：`linux-x86-64`、`linux-aarch64`、`linux-x86`、`darwin-aarch64`、`darwin-x86-64`、`win32-x86-64`、`win32-x86`、`win32-aarch64`。每个 JAR 仅包含 `META-INF/MANIFEST.MF`、该平台的 `com/sun/jna/<platform>/`（含 `jnidispatch`）与不重复的 `com/sun/jna/*.class`/`.properties`；条目按名称排序、时间戳置 `0`、清空 extra 并用 `BEST_COMPRESSION` 保证确定性。Go 侧 [`ResolveSlimJNAJar`](../../internal/assets/codeexecassets.go) 按目标 `os.name`/`os.arch` 归一化到平台 ID，读取对应 JAR 并计算 SHA-256。
- **安装与暂存校验**：`install` 先探测目标平台并选择精简 JAR，超过 `256 KiB` 时经宿主分片上传（`purpose=jna`），否则内联 `jna_jar_bytes`。适配层检查 JNA 5.13.0 要求目标类版本 major `>= 50`（Java 6+），校验暂存目录存在且可写（否则 `staging_not_writable`）且非 Linux `noexec` 挂载（否则 `staging_noexec`），将 `jnidispatch` 写入 `<staging_dir>/noone-jna-<hostId>-<randomHex(3)>/` 并向宿主登记临时目录；临时设置并随后恢复 `jna.boot.library.path`、`jna.tmpdir`、`jna.nounpack=true`，通过 `Native.getNativeSize(Pointer.class)` 强制加载原生库以即时验证 `noexec`/架构兼容性。成功后把提供者以 ID `jna` 注册到宿主工具表（元数据含 `status`、`jna_version`、`platform_id`）；失败则递归清理提取目录。卸载时先向宿主 `tool_unregister("jna", force, ...)`，存在活动租约且未 `force` 时返回 `handle_in_use`；`force=true` 回收租约并在响应中带 `reclaimed_leases`；随后关闭全部内存句柄、释放全部 `NativeLibrary`、清空函数/库表并删除提取目录。
- **反射式 C-ABI 调用**：动作包括 `status`、`install`、`uninstall`、`load_library`、`get_function`、`invoke`、`alloc`、`alloc_string`、`read_memory`、`write_memory`、`read_string`、`write_string`、`free`、`release_library`、`list_handles`，以及 Phase 4b 的 `exec_in_process_shellcode`。参数类型支持 `string`、`wide_string`、`int8`/`uint8`/`byte`、`int16`/`uint16`/`short`、`int32`/`uint32`/`int`、`int64`/`uint64`/`long`、`float`、`double`、`bool`/`boolean`、`pointer`、`bytes`、`null`；返回类型支持 `void`、各类整数宽度、`float`、`double`、`bool`、`string`、`wide_string`、`pointer`、`bytes`。句柄 ID 前缀分别为 `lib_`、`fn_`、`mem_`、`str_`（随机十六进制）。内存单次分配上限 `16 MiB`、宿主累计上限 `64 MiB`、单次读取上限 `128 KiB`（`MAX_SINGLE_ALLOC_BYTES` / `MAX_TOTAL_ALLOC_BYTES` / `MAX_MEMORY_READ_BYTES`）。
- **NTLV 安全的 `float`/`double` 序列化**：由于 NNEP NTLV 不支持 `Float`/`Double` 对象，适配层从不把浮点对象放入输出 Map：`float` 返回 `Float.toString` 字符串与 `result_hex` 原始位模式，`double` 返回 `Double.toString` 字符串与 `result_hex` 原始位模式。
- **跨插件 `tools` 桥接与租约**：宿主 `tools_bridge` 子动作包括 `has`、`status`、`describe`、`acquire`、`invoke`、`release`、`consumer_unloaded`。提供者通过 `tool_register`/`tool_unregister`/`tool_active_leases`/`tool_describe`/`tool_init`/`tool_call`/`tool_release_lease`/`tool_close` 接入；`acquire` 生成 `lease_<randomHex(8)>` 并记录 `tool_id`/`consumer_id`/获取时间/自有句柄列表；`invoke` 自动记录返回 Map 中出现的 `lib_id`、`fn_id`、`mem_id`、`str_id` 到该租约，`release` 释放租约时调用提供者回收这些句柄。消费者插件卸载时控制面通知 `consumer_unloaded` 批量回收该消费者的全部租约；宿主关闭时释放全部租约并调用提供者 `tool_close`。`unregisterTool` 若仍有活动租约且未强制则返回 `handle_in_use`，强制模式下先回收租约再移除提供者。

## 5. Phase 4：`native.loader` v1.0.0

`native.loader` v1.0.0 由内部层 `native.loader.helper`（[`JavaCodeExecNativeHelperPlugin.java`](../../plugins/java_code_exec/java/JavaCodeExecNativeHelperPlugin.java)）实现，C 源码位于 [`native/helper/`](../../native/helper/helper_common.h)：`helper_common.h`、`helper_posix.c`、`helper_windows.c`。

### 5.1 预编译 helper 资产

[`build-native-helper.sh`](../../scripts/build-native-helper.sh) 生成 6 个平台二进制、排序确定的 `SHA256SUMS` 与 `manifest.json`（`schema_version: 1`），并可选在配置 `NOONE_UPDATE_SIGNING_KEY` 时生成 `SHA256SUMS.sig`：

| `platform_id` | OS / 架构 / 位宽 | 文件名 | 大小 |
| --- | --- | --- | --- |
| `darwin-arm64` | darwin / arm64 / 64 | `noone-native-helper-darwin-arm64` | 34528 |
| `darwin-x86_64` | darwin / x86_64 / 64 | `noone-native-helper-darwin-x86_64` | 9432 |
| `linux-x86_64` | linux / x86_64 / 64 | `noone-native-helper-linux-x86_64` | 38616 |
| `linux-aarch64` | linux / aarch64 / 64 | `noone-native-helper-linux-aarch64` | 67176 |
| `windows-x86_64` | windows / x86_64 / 64 | `noone-native-helper-windows-x86_64.exe` | 20992 |
| `windows-x86` | windows / x86 / 32 | `noone-native-helper-windows-x86.exe` | 19456 |

构建方式：macOS 使用宿主机 clang（`-arch arm64/x86_64 -Os -Wl,-dead_strip`）；Windows 使用 MinGW-w64（`-Wl,--nxcompat,--dynamicbase`）；Linux 通过 Alpine 3.20 容器静态编译 musl ELF（`gcc -static`）。`manifest.json` 记录每个 helper 的 `platform_id`、`os`、`arch`、`bits`、`filename`、`size`、`sha256`；控制面 [`ResolveNativeHelperBinary`](../../internal/assets/codeexecassets.go) 从 `internal/assets/dist/native_helper/SHA256SUMS` 查找对应文件并对内嵌字节重新计算 SHA-256 校验，缺失或不匹配即报错；Windows 还可按 PE 目标架构覆盖为 x86/x86_64 helper。

### 5.2 NNHP 二进制 stdin 协议与 helper 执行

- **NNHP 帧**：20 字节大端头，依次为魔数 `"NNHP"`（4 字节）、`version`（1，当前为 `1`）、`mode`（1：`1=probe`、`2=shellcode`、`3=PE`）、`flags`（2：`0x0001=IS_DLL`、`0x0002=HAS_EXPORT`）、`entry_offset`（4）、`payload_len`（4）、`arg_len`（4）；随后紧跟 `payload` 与 `arg` 字节，经子进程 stdin 写入。上限：`payload_len <= 16 MiB`、`arg_len <= 64 KiB`；probe 模式输出 `NNHP_OK platform=<platform> pid=<pid>`；错误输出 `NNHP_ERR:<error_code>:<message>`，退出码 `64=unsupported`、`65=bad_frame`、`66=bad_payload`、`67=mem_protect`、`68=pe_import`。shellcode 入口签名为 `long (*)(void *arg_buf, size_t arg_len)`，POSIX 返回码最终取 `rc & 0x7f`，Windows 取 `rc & 0xff`。
- **暂存与复用**：Java 层校验 `helper_sha256`（缺失字节返回 `helper_not_available`，摘要不符返回 `digest_mismatch`），要求暂存目录存在可写（`staging_not_writable`）且非 Linux `noexec`（`staging_noexec`），创建 `noone-helper-<hostId>-<randomHex(3)>/` 并写入 `noone-native-helper`（Windows 为 `noone-native-helper.exe`），POSIX 尽力设置可执行权限（先 `File.setExecutable`，失败回退 `chmod 700`），向宿主登记临时目录；同一 SHA 的已暂存 helper 会被复用，重暂存或关闭时递归清理旧目录。
- **并发输出与 `160 KiB` 共享预算**：`runHelperFrame` 启动子进程后由 `noone-helper-stdout` 与 `noone-helper-stderr` 两个守护线程并发排空 stdout/stderr，共享剩余计数 `MAX_COMBINED_OUTPUT_BYTES = 160 * 1024`，任一流超出预算即设置 `truncated=1` 并停止继续追加；输出 `exit_code`、`stdout`、`stderr`、`truncated`、`timed_out`、`crashed`、`output_bytes`。
- **超时终止与进程树**：默认超时 `10000 ms`、上限 `60000 ms`；超时后 POSIX 上 helper 启动时已调用 `setpgid(0, 0)`，Java 侧通过反射/字段读取 PID 并执行 `kill -KILL -- -<pid>` 杀整个进程组，再 `Process.destroy()` 兜底；Windows helper 在启动时创建 Job Object 并设置 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 后把自身 `AssignProcessToJobObject`，Java 侧 `destroy()` 终止 helper 时由 Job 关闭保证子进程树退出。超时返回 `timed_out=1` 与 `execution_timeout`。
- **崩溃隔离**：helper 在独立子进程中运行，崩溃不会终止目标 JVM；非超时且退出码 `>= 128` 或 `< 0`（排除已定义的 NNHP 退出码 64–68）时标记 `crashed=1`，前端显示 `native-crash-badge`，但目标 JVM 保持存活。
- **Windows PE 用户态装载器**（`helper_windows.c` 的 `run_pe`）：仅 Windows 目标启用（非 Windows 在控制面返回 `unsupported_platform`）；控制面 [`DetectPEMachine`](../../internal/javaexec/javaexec.go) 校验 `MZ`/`PE` 头与 machine（x86 `0x014c` 或 x86_64 `0x8664`），当使用远端 `payload_path` 时先经层动作 `inspect_pe_file` 探测磁盘 PE 头，并按实际 PE 架构自动分派对应 `windows-x86` 或 `windows-x86_64` helper。helper 校验 DOS/NT 头、`SizeOfImage <= 256 MiB`、节原始/虚拟范围边界，`VirtualAlloc` 优先按 `ImageBase`、失败则 `NULL`，复制头与节，应用 `IMAGE_REL_BASED_HIGHLOW`/`DIR64` 基址重定位，经 `LoadLibraryA`/`GetProcAddress` 解析导入（序号与名称），按节权限 `VirtualProtect`、`FlushInstructionCache`、执行 TLS 回调；DLL 调用 `DllMain(DLL_PROCESS_ATTACH)`，可按 `export_name` 调用无参导出函数（转发导出暂不支持），EXE 直接调用入口点；全部在隔离 helper 进程内完成，失败输出 `NNHP_ERR:pe_*` 并返回 `pe_import` 等错误码。
- **显式确认的进程内模式**：`execution_mode=in_process` 时控制面强制要求 `confirm_in_process=true`，否则返回 `confirmation_required`；仅接受内联 `payload_b64`/`payload_hex`，不允许 `payload_path`，并在控制面与适配层两次校验声明平台三元组与目标一致。若目标尚未安装 JNA 会自动触发安装，然后调用适配层 `exec_in_process_shellcode`：Windows 使用 `VirtualAlloc` RW → 写入 → `FlushInstructionCache` → `VirtualProtect` RX → 调用入口 → `VirtualFree`；POSIX 使用 `mmap` RW → `mprotect` RX。macOS arm64 先尝试标准 W^X 的 `mmap` RW + `mprotect` RX，失败时回退 `MAP_JIT`（`PROT_READ|PROT_WRITE|PROT_EXEC` 与 `MAP_PRIVATE|MAP_ANON|MAP_JIT`，即映射标志 `0x1802`），通过 `pthread_jit_write_protect_np` 切换写入保护并刷新 `sys_icache_invalidate`。结果包含 `exit_code` 与 `return_value`。前端在 `in_process` 模式下要求勾选 `java-exec-confirm-checkbox` 后才启用 `java-exec-confirm-proceed`；取消对话框不会发送请求，从而避免 E2E 中触发目标 JVM 崩溃风险。

## 6. 统一信封、WebAPI、MCP 与 OPSEC

### 6.1 统一响应信封、只追加历史与缓存回放

- **统一信封**：[`JavaExecEnvelope`](../../internal/app/java_exec.go) 携带 `entry_id`、`panel`、`action`、`source`、`plugin_id`、`layer_id`、`plugin_ver`、`run_id`、`host_id`、`status`、`target_summary`、`cache_hit`、`duration_ms`、`truncated`、`error_code`、`error_message`、`data` 与 `logs`（插件运行日志阶段含 `prepare`/`artifact`/`compile`/`dispatch`/`response`/`complete`/`error` 等，按 NoOne 全可见策略不脱敏）。
- **只追加历史**：[`site_java_exec_history`](../../internal/store/site_cache.go) 不提供删除/清空接口，`AppendJavaExecHistory` 在事务内仅保留每站点最新 `50` 条（`DefaultJavaExecHistoryLimit=50`，查询上限 `MaxJavaExecHistoryLimit=200`）。除 `java_exec` 工作台外，从 Plugins 页（`source="plugins"`）或 MCP `run_target_toolkit`（`source="run_target_toolkit"`）发起的 `java.bytecode` 执行也会镜像写入该表；MCP 专用工具来源记录对应工具名（如 `run_java_bytecode`、`load_java_jar`）。历史查询支持按 `panel` 过滤（`bytecode`/`snippet`/`jna`/`jar`/`native`/`probe`，前端选择 `all` 时省略该参数）与 `include_response=all|latest|none`，离线 `?mode=cached` 只读回放，工作台历史面板不渲染任何删除/清空按钮。

### 6.2 WebAPI 路由（15 个端点）

路由定义位于 [`routes.go`](../../internal/webapi/routes.go)，处理函数位于 [`java_exec.go`](../../internal/webapi/java_exec.go)，全部使用 `RouteAuthSession` 会话鉴权，错误码经 `javaExecHTTPStatus` 映射为 `400`（参数/载荷非法）、`413`（`payload_too_large`）、`404`（未找到）、`409`（`handle_in_use`）、`503`（`javagen_unavailable`/`compiler_unavailable`/`helper_not_available`）或默认 `422`。

| 方法 | 路径 | 审计动作 | 请求体上限/说明 |
| --- | --- | --- | --- |
| `POST` | `/api/sites/{id}/java-exec/probe` | `java.code_exec.probe` | 可选 `staging_path` |
| `POST` | `/api/sites/{id}/java-exec/bytecode` | `java.code_exec.bytecode` | `6 MiB`（最多 2 MiB 类字节的 Base64/Hex JSON） |
| `POST` | `/api/sites/{id}/java-exec/snippet/compile` | `java.code_exec.snippet.compile` | `24 MiB`（可含编译期 classpath JAR） |
| `POST` | `/api/sites/{id}/java-exec/snippet/run` | `java.code_exec.snippet.run` | `24 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jna/runtime` | `java.code_exec.jna_runtime` | `2 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jna/native` | `java.code_exec.native_library` | `24 MiB`（可含最多 16 MiB 内联数据） |
| `POST` | `/api/sites/{id}/java-exec/jar/load` | `java.code_exec.jar_load` | `24 MiB`（可含最多 16 MiB 内存 JAR 的 Base64） |
| `POST` | `/api/sites/{id}/java-exec/jar/inspect` | `java.code_exec.jar_inspect` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jar/invoke` | `java.code_exec.jar_invoke` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/jar/unload` | `java.code_exec.jar_unload` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/native/probe` | `java.code_exec.native_probe` | `1 MiB` |
| `POST` | `/api/sites/{id}/java-exec/native/shellcode` | `java.code_exec.native_payload` | `2 MiB`（最多 256 KiB 内联载荷） |
| `POST` | `/api/sites/{id}/java-exec/native/pe` | `java.code_exec.native_payload` | `2 MiB` |
| `GET` | `/api/sites/{id}/java-exec/history` | 无 | `limit` 默认 50、最大 200；`panel`；`include_response=all|latest|none` |
| `GET` | `/api/sites/{id}/java-exec/artifacts/{artifactId}` | 无 | 单类返回 `.class`（`application/java-vm`），多类返回内存 `.jar`（`application/java-archive`）；可选 `?class=` 选取多类中的指定类，响应带 `X-Content-Type-Options: nosniff` |

### 6.3 MCP 作用域、10 个 Java 投影工具与 `allowed_roots` 边界

作用域常量定义于 [`app.go`](../../internal/app/app.go)：`codeexec:read`（非高危）、`codeexec:manage`（高危）与 `native:execute`（高危）。工具定义于 [`tools.go`](../../internal/mcpserver/tools.go) 的 `javaCodeExecTools`，按站点权限与投影筛选定义在 [`mcpserver.go`](../../internal/mcpserver/mcpserver.go)：`java_code_exec` 类别仅在存在 Java 站点时进入工具列表，`projectedToolsForSite` 仅对 `runtime == "java"` 的站点追加这 10 个工具，非 Java 站点不暴露。所有调用先经 `authorizePluginTool` 校验对应站点存在未过期的 MCP 权限、所需作用域与代理链权限，未授权/过期/缺失路径返回 `authorization_required`/`authorization_expired`/`path_not_allowed` 等错误并记录审计活动（含 `AuthScope` 与 `allowed_roots`，写操作标记 `HighRisk`）。

| MCP 工具 | 作用域 | 关键边界与路径校验 |
| --- | --- | --- |
| `inspect_java_code_exec` | `codeexec:read` | `action=probe`（默认）/`jar_list`/`jar_classes`/`jar_describe`/`native_probe`；`staging_path` 在配置 `allowed_roots` 时经 `fsmanager.CheckAllowedRoots` 校验；`verify_helper` 触发 helper 暂存与探针 |
| `run_java_bytecode` | `codeexec:manage` | 支持内联 Base64/Hex `<= 2 MiB`（>512 KiB 自动分片）或 `artifact_id`；父加载器 `tccl`/`jdk_only`/`jar` + `parent_jar_id` |
| `run_java_snippet` | `codeexec:manage` | `compile_only=true` 仅本地 ECJ 编译并缓存产物；否则编译并在目标守护线程执行；支持编译期 `classpath_jar_b64`/`parent_jar_id`、`target_release` 自动对齐与 `allow_default_to_string` |
| `manage_java_jna_tool` | `codeexec:manage` | `status`/`install`/`uninstall` 与 `bridge_*`；`staging_path` 经 `allowed_roots` 校验；`bridge_invoke` 在默认/`jna` 提供者且 `tool_action` 非 `status`/`list_handles` 时升级要求 `native:execute`（`authorizeJavaJNABridgeInvoke`），并对 `call_args` 的 `library`/`name`/`staging_dir` 做路径型 `allowed_roots` 校验（`staging_dir` 总是路径，其余含 `/`、`\`、`:` 或 `..` 时校验） |
| `invoke_java_native` | `native:execute` | `library` 为路径型（含 `/`、`\`、`:` 或 `..`）时经 `allowed_roots` 校验；支持加载库、解析符号、类型化调用与内存/字符串句柄操作 |
| `load_java_jar` | `codeexec:manage` | `action=load_disk` 的 `path` 经 `allowed_roots` 校验；`load_memory`/`assemble_*` 支持 Base64、分片上传与 `artifact_id`；`parent_kind` 支持 `jdk_only`/`target_tccl`/`target_system`/`jar` |
| `invoke_java_jar` | `codeexec:manage` | `invoke`（默认）或 `run_main`；按 `jar_id` 授权，`run_main` 切换并在 `finally` 恢复 TCCL |
| `unload_java_jar` | `codeexec:manage` | 卸载句柄并关闭 ClassLoader/资源，`force=true` 可越过父引用检查；保留原始磁盘文件 |
| `execute_native_shellcode` | `native:execute` | `payload_path` 与 `staging_path` 经 `allowed_roots` 校验；内联载荷上限 256 KiB、文件上限 16 MiB；`execution_mode=helper`（默认）或 `in_process`（必须 `confirm_in_process=true`） |
| `execute_native_pe` | `native:execute` | 仅 Windows 目标与 x86/x64 PE；`payload_path` 与 `staging_path` 经 `allowed_roots` 校验；可选 `export_name` 调用 DLL 导出 |

`fsmanager.CheckAllowedRoots` 的语义：未配置 `allowed_roots` 时放行；配置后要求显式绝对路径（空路径返回 `permission_denied: explicit path required when allowed_roots is configured`，相对路径返回 `permission_denied: relative path rejected when allowed_roots is configured`），统一斜杠/清理 `..`，Windows 盘符路径大小写不敏感，目标必须等于某允许根或其子路径，否则返回 `permission_denied: path outside allowed_roots` 并以 `path_not_allowed` 工具结果拒绝。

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

警告文案覆盖目标侧痕迹与崩溃风险，包括：`java.code_exec.native_library` 在目标 JVM 进程内加载原生共享库并调用 C-ABI，非法指针/签名可终止 JVM；`java.code_exec.native_payload` 暂存隔离 helper 或执行原始 shellcode/Windows PE，`in_process` 模式可导致目标 JVM 崩溃；其余操作提示暂存、编译/执行、JAR 装载/卸载和运行时管理会在目标侧留下可观测痕迹。

### 6.5 前端工作台

[`JavaExecView.tsx`](../../frontend/src/components/JavaExecView.tsx) 与 [`java-exec/`](../../frontend/src/components/java-exec) 下的 `JavaExecJarPanel.tsx`、`JavaExecJnaPanel.tsx`、`JavaExecNativePanel.tsx`、`JavaExecConfirmDialog.tsx` 组成二级侧边栏工作台（面板 `bytecode`/`snippet`/`jna`/`jar`/`native`/`history`），仅对 Java 站点展示 `site-nav-java-exec`，保留既有 `⌘1..⌘9` 编号并新增 `⌘⇧E` / `Ctrl+Shift+E` 快捷键；支持 `?tab=java_exec&panel=...&action=...` URL 状态同步、离线 `?mode=cached` 只读回放、统一状态条、运行日志与显式确认对话框（`java-exec-confirm-dialog`，`in_process` 需勾选 `java-exec-confirm-checkbox` 才启用 `java-exec-confirm-proceed`）。面板侧栏不渲染任何 `P2`/`P3`/`P4` 规划占位徽标，全部四阶段能力已接入真实调用。

## 7. 本地验证命令

- 全仓快速护栏（Go/前端格式、单元测试、lint、i18n、类型检查与前端构建）：`just check`。
- Java 代码执行真实 JVM 集成测试（需要本地 JDK 17、`internal/assets/dist/NoOneConnector.class` 与 `build/javagen`）：`CGO_ENABLED=0 go test ./internal/app -run TestJavaCodeExecRealJVMAndECJ -v`。
- 资产/分层/协议/文档与 E2E 护栏：`CGO_ENABLED=0 go test ./internal/assets ./internal/javaexec ./internal/opsec ./internal/mcpserver ./internal/app ./internal/guardrails`。
- 前端单元测试（含 `javaExecHelpers.test.ts`）：`pnpm --dir frontend test`。
- 重建 JavaGen CLI 并校验：`just test-javagen && ./scripts/build-javagen.sh build/javagen`。
- 重建内嵌 Java 插件类与精简 JNA 资产（修改 `plugins/java_code_exec/java/*.java` 或 JNA 锁定版本后）：`just build-assets`；修改 `native/helper/` 后重建 6 平台 helper：`just build-native-helper`（需要 clang、MinGW-w64 与 Docker）。
- Playwright E2E（构建 `bin/noone-desktop` 与 `frontend/dist` 后运行，用例会跳过缺少 JDK/连接器/`build/javagen` 的环境，并使用真实 `E2ENNEPServer`、`NOONE_JAVAGEN_DIR=build/javagen` 验证四阶段）：`pnpm --dir e2e exec playwright test --config playwright.headless.config.ts tests/java-code-exec.spec.ts`（或 `just e2e-headless tests/java-code-exec.spec.ts`）。
- 仅校验 spec 解析与收集：`pnpm --dir e2e exec playwright test --list --config playwright.headless.config.ts tests/java-code-exec.spec.ts`。

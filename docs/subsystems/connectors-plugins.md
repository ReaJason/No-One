# 连接器与内置插件

NoOne 通过零外部依赖的单文件连接器（`NoOneConnector`）与三个内置插件（`diag.sys_info`、`fs.manager`、`cmd.exec`）适配五种目标运行时（Java、PHP、.NET、Node.js、Classic ASP），由构建脚本编译并嵌入 Go 二进制的 `internal/assets/dist/`。连接器协议、密钥和 NTLV 契约见 [NNEP/2.0 协议与传输](nnep-protocol.md)。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 连接器源码 | 五语言轻量 NNEP/2.0 帧处理、NTLV、能力协商、声明式 API 与插件生命周期；默认仅提供 Unary HTTP | [`NoOneConnector.java`](../../connectors/java/NoOneConnector.java)、[`NoOneConnector.php`](../../connectors/php/NoOneConnector.php)、[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs)、[`NoOneConnector.ashx`](../../connectors/dotnet/NoOneConnector.ashx)、[`NoOneConnector.js`](../../connectors/node/NoOneConnector.js)、[`NoOneConnector.asp`](../../connectors/asp/NoOneConnector.asp) |
| 按需流扩展 | Java、.NET 与 Node.js 的 EnvelopeMux 状态机和宿主流桥接；经 `transport_stage` 动态装载，卸载后释放全部流状态 | [`NoOneMuxEngine.java`](../../connectors/java/mux/NoOneMuxEngine.java)、[`node_mux_ext.js`](../../connectors/node/mux/node_mux_ext.js)、[`connectors/dotnet/mux`](../../connectors/dotnet/mux)、[`connectors/dotnet/bridge`](../../connectors/dotnet/bridge)、[`javagen-cli/bridge`](../../javagen-cli/src/main/java/com/noone/javagen/bridge) |
| 内置插件源码 | `diag.sys_info`（5 语言）、`fs.manager`（4 语言）、`cmd.exec`（4 语言）服务端实现 | [`plugins/diag_sys_info`](../../plugins/diag_sys_info)、[`plugins/fs_manager`](../../plugins/fs_manager)、[`plugins/cmd_exec`](../../plugins/cmd_exec) |
| 嵌入式产物访问层 | `//go:embed dist/* dist/plugins/* dist/mux/*` 只读缓存访问，提供连接器、插件、`StreamExtensionForTrack` 动态扩展查询与无状态源码裁剪 | [`assets.go`](../../internal/assets/assets.go)、[`prune.go`](../../internal/assets/prune.go) |
| Java 类名随机化与字节码重写 | 与上游 Java `NameSampler` 同源词表采样（`SampledName`、`Sample`、`SampleClassName`）与 Java 1.5 ClassFile 常量池类名重写（`ReadClassName`、`RenameClass`、`RandomizeClassName`） | [`sampler.go`](../../internal/javaclass/sampler.go)、[`rename.go`](../../internal/javaclass/rename.go) |
| 控制面插件客户端 | 封装 `fs.manager` 分块读写/目录分页/路径边界校验与 `cmd.exec` 命令超时控制 | [`fsmanager.go`](../../internal/fsmanager/fsmanager.go)、[`cmdexec.go`](../../internal/cmdexec/cmdexec.go) |
| 产物构建与清单同步 | 编译 Java 1.5 `.class` 与 .NET `.dll`、同步脚本文本、生成 `internal/assets/dist/sources.sha256` | [`build-assets.sh`](../../scripts/build-assets.sh) |

## 主运行路径与状态流转

### 1. 运行时与内置插件支持矩阵

| 运行时 | 连接器产物 | `diag.sys_info` (`v1.0.0`) | `fs.manager` (`v1.1.0`) | `cmd.exec` (`v1.0.0`) |
| --- | --- | --- | --- | --- |
| `java` | `NoOneConnector.class` | `DiagSysInfoPlugin.class` | `FsManagerPlugin.class` | `CmdExecPlugin.class` |
| `php` | `NoOneConnector.php` | `diag_sys_info.php` | `fs_manager.php` | `cmd_exec.php` |
| `dotnet` | `NoOneConnector.dll`（入口 `NoOnePlugin`） | `DiagSysInfoPlugin.dll` | `FsManagerPlugin.dll` | `CmdExecPlugin.dll` |
| `nodejs` | `NoOneConnector.js` | `diag_sys_info.js` | `fs_manager.js` | `cmd_exec.js` |
| `asp` | `NoOneConnector.asp` | `diag_sys_info.asp.js` | 不支持 | 不支持 |

按需流扩展位于 `internal/assets/dist/mux/`，与业务插件缓存分离：

| `host_track` | 动态产物 |
| --- | --- |
| `java_servlet`、`java_jsp` | `NoOneMuxEngine.class` + `ServletStreamBridge.class` |
| `java_jakarta_servlet`、`java_jakarta_jsp` | `NoOneMuxEngine.class` + `JakartaServletStreamBridge.class` |
| `java_webflux` | `NoOneMuxEngine.class` + `WebFluxStreamBridge.class` |
| `java_netty` | `NoOneMuxEngine.class` + `NettyStreamBridge.class` |
| `java_raw_ws` | `NoOneMuxEngine.class` |
| `dotnet_aspnetcore` | `NoOneMuxEngine.dll` + `DotNetCoreStreamBridge.dll` |
| `dotnet_ashx` | `NoOneMuxEngine.dll` |
| `nodejs_http` | `node_mux_ext.js` |
| PHP、Classic ASP | 无；仅支持 Unary HTTP |

### 2. 产物构建与嵌入流程

1. 修改 `connectors/` 或 `plugins/` 下的任意源码后，必须执行 `./scripts/build-assets.sh`（`just build-assets`）。
2. 脚本使用 JDK 8 `javac -g:none -source 1.5 -target 1.5` 编译 Java 核心、`NoOneMuxEngine` 与全部 Java 插件，并断言每个源文件仅产出单个顶层 `.class`；调用 JavaGen `exportStreamBridges` 导出 Servlet、Jakarta Servlet、WebFlux、Netty 四个独立桥接类；使用 .NET SDK 编译核心、流引擎与 ASP.NET Core 桥接程序集；同步 PHP、Node.js、Classic ASP、`.ashx` 与 Node 流扩展文本。
3. 脚本对 `connectors/`、`plugins/` 全部源码和 `internal/assets/dist/mux/` 全部产物计算 SHA-256，写入 `internal/assets/dist/sources.sha256`。
4. 控制面通过 `internal/assets` 的 `embed.FS` 读取并缓存只读字节切片，运行期无需外部文件目录。
5. 五语言连接器产物保留为控制面按需下发的事实源，生成脚本不再内嵌连接器核心。`bootstrap.PrepareConnectorBundle` 读取这些产物，Java 在每次下发时使用 `javaclass.SampleClassName` 与 `javaclass.RenameClass` 生成随机 FQCN 并重写 ClassFile；PHP 和 Classic ASP 在下发前裁剪流扩展及 HTTP Adapter。核心经过可选 Gzip 和完整 SHA-256 校验后由引导加载器装载，协议路径见 [NNEP/2.0 协议与传输](nnep-protocol.md)。
6. 向站点下发内置 Java 插件时，通过 `internal/javaclass` 的 `RandomizeClassName`（调用 `SampleClassName` 采样随机 FQCN，后缀 `"Plugin"`）重写字节码类名。`StreamExtensionForTrack` 在每次手动升级前对 Mux 与 Bridge 使用 `"Engine"` / `"Bridge"` 后缀重新随机化，避免固定类名与重复定义。内置 Java 插件的随机化字节码按站点会话缓存在控制面 `app.Service` 中，卸载插件或切换密钥/端点后重新采样；流扩展由目标端独立加载器持有，不经业务插件 LRU 淘汰。

### 3. 插件控制面客户端边界

- **`diag.sys_info`**：诊断快照通过 NTLV `data` 字段携带 JSON 字符串，不重复传输 NTLV 结构化快照。负载均值、缓存命中率等浮点值保留为 JSON number，避免超出 NTLV 整数类型边界；控制面通过 `ParseAndValidateSysInfo` 解析并校验。Java 插件根据容器类与系统属性识别 WebLogic、Traditional WebSphere、Open Liberty 和 Resin，`wlp.install.dir` 用于区分 Open Liberty；同一进程同时具有 Spring MVC 与 WebFlux 类时，根据诊断调用栈中的 `DispatcherHandler` 判定实际请求框架；操作系统 MXBean 初始化失败时记录 `host.operating_system:unavailable` 警告并继续采集其他字段。
- **`fs.manager`（`internal/fsmanager`）**：提供目录列表（分页与排序）、按字节/行读取、写入（`MaxWriteBytes = 512 KiB`）、分块上传/下载（`MinChunkSize = 1 KiB`、`DefaultChunkSize = 256 KiB`、`MaxChunkSize = 1 MiB`；通过 `TransferOptions` 与 `UploadReaderWithOptionsContext` / `UploadFileWithOptionsContext` / `DownloadToFileWithOptionsContext` 显式配置分片大小、`Overwrite` 覆盖控制与完整性校验算法 `sha256` / `md5` / `none`；远端握手声明 `builtin_apis` 包含 `fs.stat_read` 时，单页默认按目录优先且名称升序的目录列表、单次不超 256 KiB 的字节读取与文件哈希优先通过核心声明式 `api.call("fs.stat_read")` 完成，缺失能力、跨页目录列表或非声明式参数（如按大小/时间排序、按行读取、超 256 KiB 读取）自动回退至 `fs.manager` 插件 Unary RPC（四语言 `fs.manager` 插件在全部排序列与升降序下均保持目录优先于文件）；已手动升级持久流传输时，下载在流会话活跃时先经 `fs.stat_read` 校验元信息与修改时间、再打开 `fs.download` 流并在首块确认正常后将接收窗口扩展至 2 MiB，完成后执行 `action=hash` 或尾校验，遭遇限速代理（如 `http_duplex` SSE 下行严重限速）或中途断流时自动经 `ForceUnary` 回退至独立 Unary HTTP 分片下载与校验（保留已升级的流会话）；上传在无需创建父目录时优先打开 `fs.upload` 流写入并在对端关闭后执行哈希/元信息校验，未升级或流不支持时无缝回退至分块 Unary RPC；超过 `16 MiB` 的分块上传/下载自动拆分末块写入与独立校验提交，其中下载优先调用 `action=hash` 并在旧插件返回 `invalid_action` 时回退尾偏移校验；上传失败或取消时默认执行短超时 `AbortUploadContext` 清理远端临时分片）、独立文件哈希（`HashFileContext`）、创建目录、重命名与删除，并在调用前与返回后校验 `AllowedRoots` 路径白名单边界（Windows 盘符与路径忽略大小写；`EnsureWithinLocalDir` 拒绝符号链接越界与 Windows 驱动器相对路径）。四语言插件统一对临时分片施加 `0600` 权限与非符号链接校验，在 `offset=0` 与提交阶段校验 `overwrite` / 目标文件类型，并在 `download` 阶段拦截悬空符号链接。
- **文件结果表示**：单次读取上限 `MaxReadBytes = 512 KiB`。目录页通过 `entries` JSON 字符串返回，文件内容仅返回原始 `content` 字节。控制面从原始字节生成有上限的 `ContentHex`，默认预览 `DefaultBinaryHexPreviewBytes = 256` 字节；WebAPI 预览入口通过 `ReadRequest.MaxBinaryHexBytes` 放开至 `MaxReadBytes`。插件不重复传输完整 `content_hex` 或目录结构。
- **`cmd.exec`（`internal/cmdexec`）**：封装命令、工作目录、`shell`（`auto` / `sh` / `bash` / `cmd` / `powershell`）与执行超时（默认 `DefaultTimeoutMS = 10000`，范围 `[500, 25000]` ms；外层插件调用超时自动叠加 4000 ms 缓冲且不超过 `session.MaxTimeoutMS`）。

## 约束与失败行为

1. **Java 1.5 单类硬约束**：Java 连接器与全部 Java 插件必须声明恰好 1 个顶层类，禁止内部类、匿名类、Lambda 表达式（`->`）及 Java 1.5 之后的编译期 API（如 `java.nio.file.*`、`java.util.Base64`、`java.time.*`、`StandardCharsets`、`java.util.stream.*`），字节码主版本号不得超过 `49`（Java 1.5）。该约束由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestJavaSingleClassAndBytecodeVersions` 强制检验。
2. **运行时兼容边界**：Node.js 连接器与插件支持 Node.js 16 及以上版本，仅允许 `require` 内置核心模块白名单（`async_hooks`、`crypto`、`vm`、`os`、`v8`、`path`、`util`、`zlib`、`perf_hooks`、`url`、`querystring`、`fs`、`http`、`https`、`child_process`）；PHP 源码与生成脚本兼容 PHP 5.3 至 8.x，禁用短数组和依赖高版本运行时的哈希比较函数；.NET 核心遵循 `net35` 与 C# 3.0；Classic ASP 产物遵循 ES3 语法兼容 IIS JScript。对应语法和依赖约束由 `internal/guardrails` 静态检查。
3. **源码与产物强一致**：`TestDistSourceParityAndZeroExternalNodeDeps`、`TestCompiledAndScriptAssetsMatchSourceManifest` 与 `TestGitignoreDoesNotIgnoreEmbeddedDist` 保证任何源码变更未同步重新构建时测试立即失败，且 `.gitignore` 不得使用裸 `dist/` 规则屏蔽 `internal/assets/dist/`。
4. **JavaGen 同源联动**：修改 `connectors/java/NoOneConnector.java` 并重建 `internal/assets/dist/NoOneConnector.class` 后，需同步重建 `javagen-cli` 分发产物（`just build-javagen build/javagen`）以保持 `connector_sha256` 一致（见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)）。
5. **路径白名单参数**：声明式文件 API 未提供 `allowed_roots` 或传入空字符串时继承连接器实例白名单；空数组显式取消本次调用的白名单限制。启用白名单时，规范化后的目标路径必须等于允许根目录或位于其路径分隔符边界内。
6. **流与插件结束语义**：流式上传在 `OPEN` 阶段校验路径白名单、覆盖标志和父目录，零字节 `OPEN -> CLOSE` 与数据上传使用相同的提交约束。流式下载先消费窗口限制产生的残留分片，再读取下一文件块；空文件直接以 `StreamClose` 结束。插件流 `fin` 的非零 `exit_code` 映射为带 `FlagError` 的 `StreamReset`，零退出码正常关闭。插件缓存命中、插入、替换和淘汰统一维护最近使用顺序。
7. **环境探测结构**：`sys.env_probe` 通过 `data` 返回运行时信息；内存、临时目录、磁盘与挂载字段按运行时能力提供。`env` 和 `environment` 均为环境变量 Map。
8. **轻量首包边界**：连接器事实源 Java 核心不超过 25,600 字节，.NET 核心与 Node.js 核心均不超过 32,768 字节。生成脚本与 JavaGen 扁平化适配器不得嵌入这些核心。Java 扁平化 `.class` 不超过 20,480 字节，Java JSP、.NET 与 Classic ASP 各不超过 24,576 字节，Node.js 不超过 14,336 字节，PHP 不超过 18,432 字节。所有源码和模板保持语义化命名，禁止单行压缩产物。Java 核心与 `NoOneMuxEngine` 保持 major 49；Servlet 与 Jakarta Servlet 桥接类保持 major 50，WebFlux 与 Netty 桥接类保持 major 52。所有动态 Java 扩展均为单类文件，Servlet 桥接类不得引用 WebFlux 或 Netty。默认生成脚本不得包含 `X-NNEP-Upgrade`、`X-NNEP-Duplex` 或 `application/grpc+nnep`。
9. **ASHX 双工生命周期**：双工建连与上行请求先经宿主 `TrafficProfile` 解码，未 Stage 或认证失败的带内 `FlagDuplex` 请求按宿主拒绝路径处理；Stage 后由动态 Bridge 校验控制帧中的 Channel ID、NTLV `frames` 列表与内层帧。Unstage 关闭活动 Downlink 并卸载 Bridge，重复 Unstage 不重复调用宿主卸载钩子；Downlink 退出时使用自身固定的连接器引用关闭通道。

## 验证命令

```bash
# 重建嵌入式连接器与插件产物（需 JDK 8 + .NET 8 SDK）
just build-assets

# 架构护栏与 fsmanager/cmdexec 单测
just check
CGO_ENABLED=0 go test -v ./internal/guardrails/... ./internal/fsmanager/... ./internal/cmdexec/...

# 五语言协议与插件互通测试
just test-interop
```

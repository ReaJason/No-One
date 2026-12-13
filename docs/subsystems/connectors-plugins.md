# 连接器与内置插件

NoOne 通过零外部依赖的单文件连接器（`NoOneConnector`）与三个内置插件（`diag.sys_info`、`fs.manager`、`cmd.exec`）适配五种目标运行时（Java、PHP、.NET、Node.js、Classic ASP），由构建脚本编译并嵌入 Go 二进制的 `internal/assets/dist/`。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 连接器源码 | 五语言 NNEP/1.0 帧处理、插件加载/卸载/执行分发与内存缓存管理 | [`NoOneConnector.java`](../../connectors/java/NoOneConnector.java)、[`NoOneConnector.php`](../../connectors/php/NoOneConnector.php)、[`NoOneConnector.cs`](../../connectors/dotnet/NoOneConnector.cs)、[`NoOneConnector.ashx`](../../connectors/dotnet/NoOneConnector.ashx)、[`NoOneConnector.js`](../../connectors/node/NoOneConnector.js)、[`NoOneConnector.asp`](../../connectors/asp/NoOneConnector.asp) |
| 内置插件源码 | `diag.sys_info`（5 语言）、`fs.manager`（4 语言）、`cmd.exec`（4 语言）服务端实现 | [`plugins/diag_sys_info`](../../plugins/diag_sys_info)、[`plugins/fs_manager`](../../plugins/fs_manager)、[`plugins/cmd_exec`](../../plugins/cmd_exec) |
| 嵌入式产物访问层 | `//go:embed dist/* dist/plugins/*` 只读缓存访问，提供 `ConnectorArtifact`、`DiagPluginArtifact`、`FsManagerPluginArtifact`、`CmdExecPluginArtifact` | [`assets.go`](../../internal/assets/assets.go) |
| Java 类名随机化与字节码重写 | 同源 `NameSampler` 词表采样与 Java 1.5 ClassFile 常量池类名重写，提供 `Sample`、`SampleClassName`、`RenameClass`、`RandomizeClassName` | [`sampler.go`](../../internal/javaclass/sampler.go)、[`rename.go`](../../internal/javaclass/rename.go) |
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

### 2. 产物构建与嵌入流程

1. 修改 `connectors/` 或 `plugins/` 下的任意源码后，必须执行 `./scripts/build-assets.sh`（`just build-assets`）。
2. 脚本使用 JDK 8 `javac -g:none -source 1.5 -target 1.5` 编译 Java 连接器与全部 Java 插件，并断言每个源文件仅产出单个顶层 `.class`；使用 .NET SDK 编译 `.dll` 产物；将 PHP、Node.js、Classic ASP 与 `.ashx` 文本同步至 `internal/assets/dist/`。
3. 脚本对 `connectors/` 与 `plugins/` 全部源码文件计算 SHA-256 写入 `internal/assets/dist/sources.sha256`。
4. 控制面通过 `internal/assets` 的 `embed.FS` 读取并缓存只读字节切片，运行期无需外部文件目录。
5. 对 `java` 目标，嵌入式 `.class` 作为只读同源基底保留原始编译产物与哈希；实际生成内置 JSP 或向站点下发内置 Java 插件时，分别通过 `internal/javaclass` 的 `RandomizeClassName` 按 `NameSampler` 规则采样随机 FQCN（后缀 `"Connector"` / `"Plugin"`）并重写字节码类名（保留 Java 1.5 / major 49.0）。内置 Java 插件的随机化字节码按站点会话缓存在控制面 `app.Service` 中，卸载插件或切换密钥/端点后重新采样。

### 3. 插件控制面客户端边界

- **`fs.manager`（`internal/fsmanager`）**：提供目录列表（分页与排序）、按字节/行读取（单次读取上限 `MaxReadBytes = 512 KiB`；二进制响应 `ContentHex` 默认截断为 `DefaultBinaryHexPreviewBytes = 256` 字节以控制 MCP 上下文体积，WebAPI 预览入口通过 `ReadRequest.MaxBinaryHexBytes` 放开至 `MaxReadBytes`）、写入（`MaxWriteBytes = 512 KiB`）、分块上传/下载（`MinChunkSize = 1 KiB`、`DefaultChunkSize = 256 KiB`、`MaxChunkSize = 1 MiB`；通过 `TransferOptions` 与 `UploadReaderWithOptionsContext` / `UploadFileWithOptionsContext` / `DownloadToFileWithOptionsContext` 显式配置分片大小、`Overwrite` 覆盖控制与完整性校验算法 `sha256` / `md5` / `none`；超过 `16 MiB` 的上传/下载自动拆分末块写入与独立校验提交，其中下载优先调用 `action=hash` 并在旧插件返回 `invalid_action` 时回退尾偏移校验；上传失败或取消时默认执行短超时 `AbortUploadContext` 清理远端临时分片）、独立文件哈希（`HashFileContext`）、创建目录、重命名与删除，并在调用前与返回后校验 `AllowedRoots` 路径白名单边界（Windows 盘符与路径忽略大小写；`EnsureWithinLocalDir` 拒绝符号链接越界与 Windows 驱动器相对路径）。四语言插件统一对临时分片施加 `0600` 权限与非符号链接校验，在 `offset=0` 与提交阶段校验 `overwrite` / 目标文件类型，并在 `download` 阶段拦截悬空符号链接。
- **`cmd.exec`（`internal/cmdexec`）**：封装命令、工作目录、`shell`（`auto` / `sh` / `bash` / `cmd` / `powershell`）与执行超时（默认 `DefaultTimeoutMS = 10000`，范围 `[500, 25000]` ms；外层插件调用超时自动叠加 4000 ms 缓冲且不超过 `nnep.MaxTimeoutMS`）。

## 约束与失败行为

1. **Java 1.5 单类硬约束**：Java 连接器与全部 Java 插件必须声明恰好 1 个顶层类，禁止内部类、匿名类、Lambda 表达式（`->`）及 Java 1.5 之后的编译期 API（如 `java.nio.file.*`、`java.util.Base64`、`java.time.*`、`StandardCharsets`、`java.util.stream.*`），字节码主版本号不得超过 `49`（Java 1.5）。该约束由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestJavaSingleClassAndBytecodeVersions` 强制检验。
2. **零外部依赖约束**：Node.js 连接器与插件仅允许 `require` 内置核心模块白名单（`crypto`、`vm`、`os`、`v8`、`path`、`util`、`zlib`、`perf_hooks`、`url`、`querystring`、`fs`、`http`、`https`、`child_process`）；Classic ASP 产物遵循 ES3 语法兼容 IIS JScript。
3. **源码与产物强一致**：`TestDistSourceParityAndZeroExternalNodeDeps`、`TestCompiledAndScriptAssetsMatchSourceManifest` 与 `TestGitignoreDoesNotIgnoreEmbeddedDist` 保证任何源码变更未同步重新构建时测试立即失败，且 `.gitignore` 不得使用裸 `dist/` 规则屏蔽 `internal/assets/dist/`。
4. **JavaGen 同源联动**：修改 `connectors/java/NoOneConnector.java` 并重建 `internal/assets/dist/NoOneConnector.class` 后，需同步重建 `javagen-cli` 分发产物（`just build-javagen build/javagen`）以保持 `connector_sha256` 一致（见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)）。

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

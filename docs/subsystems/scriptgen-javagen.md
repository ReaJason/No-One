# 脚本生成与 JavaGen CLI

本子系统负责五种目标运行时的内置单文件脚本生成，以及面向 Java 容器/框架的高级产物编译。Go 控制面内置五语言零依赖生成器作为基础路径；当目标运行时为 `java` 且传入强类型 `JavaOptions` 时，通过短生命周期 `os/exec` 调用一次性 `javagen-cli.jar` 进程生成适配器产物，不存在常驻 JVM、REST Sidecar、外接 Bridge 或在线 JRE 下载器。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 内置脚本生成入口 | 五语言部署 profile 定义、单文件脚本生成、预览脱敏（`RedactedPSKPlaceholder`）、高级 Java 路由分发（`GenerateWithOptions`） | [`scriptgen.go`](../../internal/scriptgen/scriptgen.go)、[`javagen.go`](../../internal/scriptgen/javagen.go)、[`types.go`](../../internal/scriptgen/types.go) |
| 多语言流量模板注入 | 将 `TrafficProfile` 编解码、门控、载体与 Fallback 注入 PHP、Node.js、Java JSP、.NET 与 Classic ASP 脚本 | [`traffic_emit.go`](../../internal/scriptgen/traffic_emit.go) |
| JavaGen Runner | 运行时目录发现、manifest 与依赖闭包完整性校验、前置能力矩阵校验（`ValidateOptions`）、进程组隔离与超时清理、响应与产物哈希复核 | [`runner.go`](../../internal/javagen/runner.go)、[`types.go`](../../internal/javagen/types.go)、[`proc_unix.go`](../../internal/javagen/proc_unix.go)、[`proc_windows.go`](../../internal/javagen/proc_windows.go) |
| 动态目录查询 | 通过 `--list-servers` 与 `--list-packers` 查询并缓存运行时容器目录与 Packer 分组目录 | [`servers.go`](../../internal/javagen/servers.go)、[`packers.go`](../../internal/javagen/packers.go) |
| Java CLI 与适配器 | 一次性 stdin/stdout JSON 协议、矩阵与 `TrafficProfile` 复核、内置 `NoOneConnector.class` 哈希核对与随机类名重映射、自包含 NNEP 适配器字节码生成 | [`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java)、[`ClassNameRandomizer.java`](../../javagen-cli/src/main/java/com/noone/javagen/ClassNameRandomizer.java)、[`NoOneConnectorToolProvider.java`](../../javagen-cli/src/main/java/com/noone/javagen/NoOneConnectorToolProvider.java)、[`NoOneConnectorGenerator.java`](../../javagen-cli/src/main/java/com/noone/javagen/NoOneConnectorGenerator.java)、[`NoOneAdapterBase.java`](../../javagen-cli/src/main/java/com/noone/javagen/adapter/NoOneAdapterBase.java) |
| 打包与离线 JRE | 构建并校验 `javagen-cli.jar`、`lib/*.jar`、`manifest.json`、`sbom.json`、`licenses/` 与交叉 `jlink` 精简 JRE | [`build-assets.sh`](../../scripts/build-assets.sh)、[`build-javagen.sh`](../../scripts/build-javagen.sh)、[`javagen_distribution.py`](../../scripts/javagen_distribution.py)、[`build-jre.sh`](../../scripts/build-jre.sh) |

## 主运行路径与状态流转

### 1. 内置五语言生成路径

`ProfilesForRuntime` 定义内置单文件部署 profile（首项为默认值），与 `javagen` 可用性解耦：

| 运行时 | 支持 profile | 默认产物文件 |
| --- | --- | --- |
| `java` | `jsp` | `noone.jsp` |
| `php` | `standalone`、`prepend` | `noone.php`、`noone-prepend.php` |
| `dotnet` | `aspnet-core`、`iis-ashx` | `NoOneMiddleware.cs`、`noone.ashx` |
| `nodejs` | `cjs`、`esm` | `noone-middleware.js`、`noone-middleware.mjs` |
| `asp` | `standalone` | `noone.asp` |

### 2. JavaGen CLI 调用与发现路径

1. **运行时发现（`discoverRuntimeWith`）**：按顺序查找 `NOONE_JAVAGEN_DIR` 环境变量（允许回退系统 `java`）、可执行文件同级 `javagen/`、macOS bundle `../Resources/javagen/`（发布路径仅使用随包 `jre/bin/java`）；开发态（`MYGO_DEV` / `.mygo/dev/`）额外探测 `build/javagen` 与 `javagen-cli/build/javagen-dist` 并允许回退 `JAVA_HOME` 或 `PATH` 中的 `java`。未找到时返回 `ErrUnavailable`，控制面平滑降级为仅内置模式。
2. **启动前完整性校验（`verifyRuntimeIntegrity` / `verifyIntegrityCached`）**：校验 `manifest.json` 的 `schema_version`（`noone.javagen.v1`）、`connector_sha256` 与内置 `internal/assets/dist/NoOneConnector.class` 一致、`cli_jar_sha256` 匹配 `javagen-cli.jar`，并对 `lib/*.jar` 与 `dependency_lock` 做双向 SHA-256 核对（拒绝缺失或未声明 JAR）。目录指纹未变化时复用内存缓存。
3. **请求校验与子进程执行（`ValidateOptions` → `runCLI`）**：
   - Go 侧与 Java 侧分别校验容器/组件/JDK/Packer 组合、`TrafficProfile` 规则和独立入口必填项；非法组合返回 `unsupported_combination`。
   - 受信号量并发上限（`maxConcurrency = 2`）、单次超时（`defaultTimeout = 15s`）、stdout 上限（16 MiB）和 stderr 上限（64 KiB）保护；超时或取消时通过进程组（Unix `Setpgid` / Windows Job Object）终止整棵进程树。
   - 清理子进程环境变量中的 `MEMSHELL_PLUGINS_DIR` 并设置 JVM 属性 `memshell.plugins.dir=/nonexistent-noone-disabled`，禁止外部插件目录扫描。
   - 请求以单行 JSON 通过 `stdin` 发送（含 `psk_hex`），`stdout` 返回单行 JSON，`stderr` 脱敏过滤 `psk_hex` 后仅用于诊断。
4. **响应复核（`validateResponse`）**：逐项校验 `schema_version`、`protocol`（`noone-nnep-1`）、`connector_sha256`、`traffic_profile_id`、`traffic_profile_hash` 以及每个 artifact 的编码（`utf8` / `base64`）与 SHA-256。
5. **动态能力目录（`StatusWithCatalogs`）**：WebAPI `GET /api/javagen/status` 通过 `PackerCatalog`（`--list-packers`）与 `ServerCatalog`（`--list-servers`）向前端透出当前运行时支持的容器、最低目标 JRE 版本、组件类型与 Packer 分组。

### 3. 能力矩阵与参数归一化

Go `supportedContainerComponents` 与 `Main.java` 共同维护允许生成的容器与组件集合：

| 维度 | 当前支持范围 |
| --- | --- |
| 容器（18 类） | `tomcat`、`jetty`、`jetty5`、`undertow`、`spring_mvc`、`spring_webflux`、`struts2`、`jboss`、`resin`、`resin2`、`weblogic`、`websphere`、`glassfish`、`tongweb`、`bes`、`inforsuite`、`apusic`、`xxljob` |
| 核心组件类别 | Servlet/Jakarta Servlet 系列的 `filter`、`valve`、`listener`、`servlet`、`upgrade`、`customizer`、`raw_websocket` 与 Agent 挂载点；Spring MVC 的 `spring_interceptor`、`spring_controller`、`spring_agent_framework_servlet`；Spring WebFlux 的 `spring_webflux_filter`、`spring_webflux_netty_handler`、`spring_webflux_handler_method`、`spring_webflux_handler_function`；`struts2_action`；`xxljob_netty_handler` |
| 目标 JDK | `6`、`8`、`11`、`17`、`21`；省略时 Jakarta 组件默认 `17`，其余默认 `8` |
| Packer | 由 `PackerRegistry` 动态提供，支持合法标识符与 `class`（原始注入器字节码）；缺省或 `base64` 归一化为 `DefaultBase64`，`jsp` 归一化为 `ClassLoaderJSP` |
| 门控与流量契约 | 完整支持 `TrafficProfile`（规则、载体、编码、响应头、Fallback 见 [HTTP 流量模板](traffic-profile.md)）；独立入口组件（`servlet`、`jakarta_servlet`、`spring_controller`、`spring_jakarta_controller`）要求非空 `url_pattern`；非独立入口组件要求提供 `TrafficMatch` 或包含非 Body 规则的 `TrafficProfile` |
| 类名生成策略 | 省略 `class_name` 时容器适配器类与注册类均走上游 `MemShellGenerator` 默认随机类名生成（SpEL 约束 Packer 自动生成 `org.springframework.expression.*` 注册类）；传入 `class_name` 时精确覆盖适配器类名；内嵌核心 Connector 类在生成期由 `ClassNameRandomizer` 调用 `NameSampler.sample("Connector")` 随机命名并通过 ASM `ClassRemapper` 重写后打入适配器（内置 JSP 路径由 Go `internal/javaclass` 执行同源采样与重写） |

### 4. 生成事务、密钥轮换与回滚

- **生成与预览隔离**：`POST /api/scripts/preview` 无持久化副作用；`POST /api/sites/{id}/script` 与 MCP `download_script` 仅用目标 `TrafficProfile` 编译产物并在成功后更新 `pending_hash`，不修改站点当前生效 `TrafficProfile` 或 `deployed_traffic_hash`。
- **密钥轮换回滚**：`POST /api/sites/{id}/rotate-key` 先生成并校验新脚本，成功后写入 `internal/secrets` 与绑定状态；任一步失败时通过独立回滚上下文恢复旧密钥、旧绑定状态、旧运行时和旧 `pending_hash`。
- **落盘与清理**：脚本下载写临时文件（权限 `0600`）校验通过后原子重命名，失败时删除临时文件。已部署 JSP 在加载成功后应从磁盘移除；内存型组件通过容器注销或重启清理。

## 约束与失败行为

1. **单一协议源**：`internal/assets/dist/NoOneConnector.class`（由 `./scripts/build-assets.sh` 编译 `connectors/java/NoOneConnector.java` 产出，Java 1.5 / major 49.0 单类）是唯一内置来源。CLI 构建期将其打入 `META-INF/noone/NoOneConnector.class` 与 `connector.sha256`，运行期不从 Go 接收字节码，由 Go 与 Java 双向校验 SHA-256。
2. **上游依赖全量保留与许可证门槛**：`memshell-party-core`、对应 `server` 与 `packer` 模块及其全部直接/传递依赖（含 `class-obf`、Byte Buddy、ASM）按原始 JAR 保留在独立 `lib/*.jar` classpath 中，禁止精简 fat JAR、排除依赖或删改字节码。`jlink` 仅用于裁剪平台 JRE 模块。`manifest.json`、`sbom.json` 与 `licenses/` 随构建生成；许可证审查状态为 `pending` 时仅允许本地调试产物，发布打包拒绝。
3. **凭据零泄漏**：`psk_hex` 只允许出现在 `stdin` JSON 中，禁止通过 `argv`、环境变量、URL、文件名、预览内容（`PreviewContent` 替换为 `<SITE_PSK_REDACTED>`）或日志输出；`sanitizeLog` 与 `Main.redactSecrets` 在异常路径上额外抹除 64 位十六进制密钥。
4. **严格拒绝语义**：不支持的容器/组件/JDK/Packer/载体/编码/规则组合在启动生成器前直接失败，不回退到相近组件或截取第一条规则；生成失败不替换旧产物、不改写站点生效配置与密钥。

## 验证命令

```bash
# Go 控制面与护栏单测（含 internal/javagen、internal/scriptgen 与 arch_test）
just check
CGO_ENABLED=0 go test -v ./internal/javagen/... ./internal/scriptgen/...

# javagen-cli Gradle 单测、分发脚本 Python 单测与构建校验
just test-javagen
just build-javagen build/javagen

# 跨语言互通与 JavaGen E2E
just test-interop
just e2e-javagen
```

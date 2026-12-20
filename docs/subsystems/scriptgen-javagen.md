# 脚本生成与 JavaGen CLI

本子系统负责五种目标运行时的内置单文件脚本生成，以及面向 Java 容器/框架的高级产物编译。Go 控制面内置五语言零依赖生成器作为基础路径；当目标运行时为 `java` 且传入强类型 `JavaOptions` 时，通过短生命周期 `os/exec` 调用一次性 `javagen-cli.jar` 进程生成适配器产物，不存在常驻 JVM、REST Sidecar、外接 Bridge 或在线 JRE 下载器。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 兼容脚本生成门面 | 保留 `scriptgen.Generate*` 与 `GenerateWithOptions` 调用契约与五语言 profile 查询，将内置生成委托给 `internal/builder`，将高级 Java 请求委托给 JavaGen Runner | [`scriptgen.go`](../../internal/scriptgen/scriptgen.go)、[`javagen.go`](../../internal/scriptgen/javagen.go)、[`types.go`](../../internal/scriptgen/types.go) |
| 内置脚本构建器 | 校验构建参数、派生或接收 `SiteBaseID`、为 Java 计算 `ConnectorSHA256` 元数据、生成五语言引导部署产物与非敏感连接建议 | [`builder.go`](../../internal/builder/builder.go)、[`contract.go`](../../internal/builder/contract.go) |
| 多语言宿主钩子 | 将 `TrafficProfile` 编解码、门控、载体、Fallback 与 PSK/`SiteBaseID` 注入五种宿主脚本，并生成不含连接器核心的认证引导加载器 | [`hooks`](../../internal/builder/hooks) |
| 无状态源码裁剪 | 运行期按需下发 PHP 与 Classic ASP 核心时移除 `@mux:begin` 至 `@mux:end` 的持久流实现，并拒绝未配对标记 | [`prune.go`](../../internal/assets/prune.go)、[`bootstrap.go`](../../internal/comm/bootstrap/bootstrap.go) |
| JavaGen Runner | 运行时目录发现、manifest 与依赖闭包完整性校验、前置能力矩阵校验（`ValidateOptions`）、进程组隔离与超时清理、响应与产物哈希复核 | [`runner.go`](../../internal/javagen/runner.go)、[`types.go`](../../internal/javagen/types.go)、[`proc_unix.go`](../../internal/javagen/proc_unix.go)、[`proc_windows.go`](../../internal/javagen/proc_windows.go) |
| 动态目录查询 | 通过 `--list-servers` 与 `--list-packers` 查询并缓存运行时容器目录与 Packer 分组目录 | [`servers.go`](../../internal/javagen/servers.go)、[`packers.go`](../../internal/javagen/packers.go) |
| Java CLI 与适配器 | 一次性 stdin/stdout JSON 协议、矩阵与 `TrafficProfile` 复核、内置 `NoOneConnector.class` 哈希核对与随机类名重映射、自包含 NNEP 适配器字节码生成 | [`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java)、[`ClassNameRandomizer.java`](../../javagen-cli/src/main/java/com/noone/javagen/ClassNameRandomizer.java)、[`NoOneConnectorToolProvider.java`](../../javagen-cli/src/main/java/com/noone/javagen/NoOneConnectorToolProvider.java)、[`NoOneConnectorGenerator.java`](../../javagen-cli/src/main/java/com/noone/javagen/NoOneConnectorGenerator.java)、[`NoOneAdapterBase.java`](../../javagen-cli/src/main/java/com/noone/javagen/adapter/NoOneAdapterBase.java)、[`NoOneWebFluxAdapterBase.java`](../../javagen-cli/src/main/java/com/noone/javagen/adapter/NoOneWebFluxAdapterBase.java)、[`NoOneNettyAdapterBase.java`](../../javagen-cli/src/main/java/com/noone/javagen/adapter/NoOneNettyAdapterBase.java)、[`bridge`](../../javagen-cli/src/main/java/com/noone/javagen/bridge) |
| 打包与离线 JRE | 构建并校验 `javagen-cli.jar`、`lib/*.jar`、`manifest.json`、`sbom.json`、`licenses/`、开发态增量同步与交叉 `jlink` 精简 JRE | [`build-assets.sh`](../../scripts/build-assets.sh)、[`build-javagen.sh`](../../scripts/build-javagen.sh)、[`ensure-dev-javagen.sh`](../../scripts/ensure-dev-javagen.sh)、[`javagen_distribution.py`](../../scripts/javagen_distribution.py)、[`build-jre.sh`](../../scripts/build-jre.sh) |

## 主运行路径与状态流转

### 1. 内置五语言生成路径

`ProfilesForRuntime` 定义内置单文件部署 profile（首项为默认值），与 `javagen` 可用性解耦。`builder.Engine.Build` 规范化 `TrafficProfile`，仅在 `runtime == "java"` 分支读取嵌入的 `NoOneConnector.class` 计算 `ConnectorSHA256` 摘要元数据（其余四种语言构建期不读取或裁剪连接器产物），并将 PSK 与 `SiteBaseID` 交给语言钩子，生成仅包含门控、载体、NNEP/2.0 认证信封和动态装载槽的部署脚本。连接器核心由控制面首次通信时经 `bootstrap.PrepareConnectorBundle`（PHP 与 Classic ASP 在下发前调用 `assets.PruneMuxSource` 裁剪流段落）按 [连接器按需引导](nnep-protocol.md) 透明下发，生成产物不包含 NTLV、插件沙箱或流引擎主体。未指定站点身份时使用 `envelope.DefaultSiteBaseID` 派生。所有内置 profile 默认只生成 Unary HTTP 首包，连接与业务调用不自动探测或升级持久流；Java、.NET 的 ASP.NET Core 与 IIS `.ashx`、Node.js 在显式升级时通过 `transport_stage` 接收独立流扩展。PHP、Classic ASP 以及 .NET 的 IIS Web Forms `.aspx` 与 ASMX `.asmx` 不提供流扩展；其中 .NET Web Forms 与 ASMX 的 `transport_stage` 返回 `capability_unsupported`，显式传输升级返回 `stream_unsupported`。`BuildResult.SiteBaseIDHex` 返回实际写入产物的站点身份，`Content` 包含完整内联 PSK 并直接用于预览、复制与下载（独立载荷生成器 [`GeneratorView.tsx`](../../frontend/src/components/GeneratorView.tsx) 在右侧结果面板内联展示明文源码、单行载荷自动换行或二进制产物的十六进制/Base64 预览，站点编辑弹窗 [`ScriptPreviewPanel.tsx`](../../frontend/src/components/site-config/ScriptPreviewPanel.tsx) 通过复制或下载获取产物）。

| 运行时 | 支持 profile | 默认产物文件 |
| --- | --- | --- |
| `java` | `jsp`、`jspx` | `noone.jsp`、`noone.jspx` |
| `php` | `standalone`、`prepend` | `noone.php`、`noone-prepend.php` |
| `dotnet` | `iis-aspx`、`aspnet-core`、`iis-ashx`、`iis-asmx` | `noone.aspx`、`NoOneMiddleware.cs`、`noone.ashx`、`noone.asmx` |
| `nodejs` | `cjs`、`esm` | `noone-middleware.js`、`noone-middleware.mjs` |
| `asp` | `standalone` | `noone.asp` |

内置 JSP/JSPX、ASP.NET Core、IIS `.ashx`、IIS Web Forms `.aspx`、ASMX `.asmx` 与 Node.js 宿主仅保留轻量请求门控、Unary 编解码和动态桥接槽。未 Stage 时请求入口不产生 `X-NNEP-Upgrade`、`X-NNEP-Duplex`、`Upgrade: websocket` 或 `application/grpc+nnep` 特征。显式升级后，JSP/JSPX 与 Servlet 宿主委托对应 Servlet 桥接器，ASP.NET Core 使用可回收 `AssemblyLoadContext` 安装 `DotNetCoreStreamBridge`，IIS `.ashx` 使用 `NoOneMuxEngine.dll` 内置 BCL Stream 桥接，Node.js 编译 `node_mux_ext.js` 并注册可卸载的 `upgrade` 监听器。未通过 NoOne 认证的宿主升级请求继续执行原业务中间件或监听器。`iis-aspx` 通过 `Page_Load` 截获请求，`iis-asmx` 通过 `WebService` 与 `SoapExtensionAttribute` 截获请求并在生成前强制校验 SOAP 兼容流量模板；两者仅支持 Unary HTTP，生成代码兼容 .NET 3.5 / C# 3 语法。

### 2. JavaGen CLI 调用与发现路径

1. **运行时发现（`discoverRuntimeWith`）**：按顺序查找 `NOONE_JAVAGEN_DIR` 环境变量（允许回退系统 `java`）、可执行文件同级 `javagen/`、macOS bundle `../Resources/javagen/`（发布路径仅使用随包 `jre/bin/java`）；开发态（`MYGO_DEV` / `.mygo/dev/`）额外探测 `build/javagen` 与 `javagen-cli/build/javagen-dist`，在缺少 `build/javagen/jre` 时依次回退 `build/jre/<os>-<arch>/jre/bin/java`、`JAVA_HOME` 或 `PATH` 中的 `java`。`just dev` 启动前先运行 `ensure-dev-javagen.sh`（调用 `javagen_distribution.py check-fresh`），当 `build/javagen` 缺失、`connector_sha256` 落后于 `NoOneConnector.class` 或 `javagen-cli` 主源码变更时自动增量执行 `stageDist` 并原子发布，未设置外部 `NOONE_JAVAGEN_DIR` 时确保开发态开箱可用；未找到时返回 `ErrUnavailable`，控制面平滑降级为仅内置模式。
2. **启动前完整性校验（`verifyRuntimeIntegrity` / `verifyIntegrityCached`）**：校验 `manifest.json` 的 `schema_version`（`noone.javagen.v1`）、`connector_sha256` 与内置 `internal/assets/dist/NoOneConnector.class` 一致、`cli_jar_sha256` 匹配 `javagen-cli.jar`，并对 `lib/*.jar` 与 `dependency_lock` 做双向 SHA-256 核对（拒绝缺失或未声明 JAR）。目录指纹未变化时复用内存缓存。
3. **请求校验与子进程执行（`ValidateOptions` → `runCLI`）**：
   - Go 侧与 Java 侧分别校验容器/组件/JDK/Packer 组合、`TrafficProfile` 规则和独立入口必填项；非法组合返回 `unsupported_combination`。
   - 受信号量并发上限（`maxConcurrency = 2`）、单次超时（`defaultTimeout = 15s`）、stdout 上限（16 MiB）和 stderr 上限（64 KiB）保护；超时或取消时通过进程组（Unix `Setpgid` / Windows Job Object）终止整棵进程树。
   - 清理子进程环境变量中的 `MEMSHELL_PLUGINS_DIR` 并设置 JVM 属性 `memshell.plugins.dir=/nonexistent-noone-disabled`，禁止外部插件目录扫描。
   - 请求以单行 JSON 通过 `stdin` 发送（含 `psk_hex`），`stdout` 返回单行 JSON，`stderr` 原样用于诊断输出。
4. **响应复核（`validateResponse`）**：逐项校验 `schema_version`、`protocol`（`noone-nnep-2`）、`connector_sha256`、`traffic_profile_id`、`traffic_profile_hash` 以及每个 artifact 的编码（`utf8` / `base64`）与 SHA-256。
5. **动态能力目录（`StatusWithCatalogs`）**：WebAPI `GET /api/javagen/status` 并行调用 `PackerCatalog`（`--list-packers`）与 `ServerCatalog`（`--list-servers`）向前端透出当前运行时支持的容器、最低目标 JRE 版本、组件类型与 Packer 分组；目录查询失败时在 `Status.PackersError` / `Status.ServersError` 中显式返回错误信息，同时保持运行时可用性（`Status.Available`）与目录加载状态独立；目录缓存绑定运行时完整性指纹（`runtimeIntegrityFingerprint`）并在桌面控制面启动时于后台非阻塞预热。
6. **适配器展平与动态流桥接**：`flattenAdapterTemplate` 合并父类及引导协议接口，以子类入口和 Host ABI `equals` 为可达性根裁剪方法，移除 `InvocationHandler.invoke` 根与全部流宿主实现，并通过 `ClassWriter.COMPUTE_FRAMES` 重算栈映射帧。三个默认基类不再包含 `cfgConnectorChunks`、`cfgConnectorClassName` 或 `loadConnectorBytes`，仅保留流量门控、认证引导、共享连接器引用与动态桥接槽；连接器核心在首次通信时由控制面下发，经独立子 `ClassLoader` 定义随机类名并绑定宿主钩子。`exportStreamBridges` 导出 Servlet/Jakarta Servlet（major 50）和 WebFlux/Netty（major 52）四个产物，Jakarta 版本通过 ASM 重映射 `javax/servlet/` 引用。WebSocket、HTTPDuplex、gRPC、gRPC-Web、会话隔离与 60 秒空闲回收均位于动态桥接器；`NoOneRawWebSocketAdapter` 采用纯 WebSocket 引导架构：仅匹配 `GET` + `Upgrade: websocket` + 有效 `X-NNEP-Upgrade` 的升级请求，非 WebSocket 请求（含 HTTP `POST`）直接交由 `chain.doFilter` 透传；`onStart` 在未引导连接器或未装载 `NoOneMuxEngine` 时保持连接开放以通过二进制帧完成 `OpStageChunk` 引导、握手与 `transport_stage`，装载完成后升级为全双工 `mux_open`/`mux_feed` 会话；字节码生成阶段对 `NoOneAdapterBase` 适配器将流量与响应静态配置字段常量折叠、消除 `raw`/`raw_body` 透传包装并在全系列适配器中裁剪不可达方法与未引用字段（目标 JDK 11+ 同时切换为 JDK 内置 `ChaCha20`），对 `NoOneRawWebSocketAdapter` 额外跳过全部 HTTP 载体与响应方法特化。Servlet、WebFlux、Netty 适配器在请求载体解码后识别 `FlagDuplex`，将响应载体、编码、模板前后缀、响应头与状态码传给桥接器；桥接器验证带内控制帧后建立 SSE 下行或生成上行认证 ACK。Listener 适配器保持 Servlet 2.5 接口兼容。

### 3. 能力矩阵与参数归一化

Go `supportedContainerComponents` 与 `Main.java` 共同维护允许生成的容器与组件集合：

| 维度 | 当前支持范围 |
| --- | --- |
| 容器（17 类） | `tomcat`、`jetty`、`jetty5`、`undertow`、`spring_mvc`、`spring_webflux`、`jboss`、`resin`、`resin2`、`weblogic`、`websphere`、`glassfish`、`tongweb`、`bes`、`inforsuite`、`apusic`、`xxljob` |
| 核心组件类别 | Servlet/Jakarta Servlet 系列的 `filter`、`valve`、`listener`、`servlet`、`customizer`、`raw_websocket` 与 Agent 挂载点；Spring MVC 的 `spring_interceptor`、`spring_controller`、`spring_agent_framework_servlet`；Spring WebFlux 的 `spring_webflux_filter`、`spring_webflux_netty_handler`、`spring_webflux_handler_method`、`spring_webflux_handler_function`；`xxljob_netty_handler`（已移除 `struts2_action` 与 `upgrade` 适配器） |
| 目标 JDK | `6`、`8`、`11`、`17`、`21`；省略时 Jakarta 组件默认 `17`，其余默认 `8` |
| Packer | 由 `PackerRegistry` 动态提供，支持合法标识符与 `class`（原始注入器字节码）；缺省或 `base64` 归一化为 `DefaultBase64`，`jsp` 归一化为 `ClassLoaderJSP` |
| 门控与流量契约 | 完整支持 `TrafficProfile`（规则、载体、编码、响应头、Fallback 见 [HTTP 流量模板](traffic-profile.md)）；独立入口组件（`servlet`、`jakarta_servlet`、`spring_controller`、`spring_jakarta_controller`）要求非空 `url_pattern`；非独立入口组件要求提供 `TrafficMatch` 或包含非 Body 规则的 `TrafficProfile` |
| 类名生成策略 | 省略 `class_name` 时容器适配器类与注册类均走上游 `MemShellGenerator` 默认随机类名生成（SpEL 约束 Packer 自动生成 `org.springframework.expression.*` 注册类）；传入 `class_name` 时精确覆盖适配器类名；连接器核心在控制面每次下发时由 Go `internal/javaclass` 采样随机 FQCN 并重写字节码，适配器从 Stage `Meta` 读取类名后动态定义 |

### 4. Open Liberty Raw WebSocket 通道适配

`websphere` 容器的 Raw WebSocket 在 `server_version` 包含 `Liberty` 时，先完成上游生成，再由 [`LibertyRawWsHelperGenerator`](../../javagen-cli/src/main/java/com/noone/javagen/LibertyRawWsHelperGenerator.java) 替换 Helper 并重建注入器。模板 [`LibertyRawWsHelper`](../../javagen-cli/src/main/java/com/noone/javagen/LibertyRawWsHelper.java) 经 `IRequest.getHttpInboundConnection()` 解包到 `HttpDispatcherLink.isc`，并使用 Liberty 的 `com.ibm.wsspi.bytebuffer.WsByteBuffer` 缓冲接口；Traditional WebSphere 保留上游 `WCCRequestImpl.isc` 与 `buffermgmt` 接口路径。随机 Helper 类名、目标 JDK 字节码版本、握手与帧处理契约保持不变；替换后同步更新 `MemShellResult` 的注入器与 Helper Base64、长度和类名元数据，JSP Packer 使用更新后的注入器。

### 5. Spring 兼容注册与版本验证

Spring MVC（Interceptor、Controller）与 Spring WebFlux（WebFilter、NettyHandler、HandlerMethod、HandlerFunction）全部直接使用上游 `memshell-party`（`3.4.0-SNAPSHOT`）注册模板与路径。JDK 8 响应式适配器保留 Java 6 兼容的 ChaCha 实现，JDK 11 及以上使用 JDK ChaCha API。

WebFlux 适配器与桥接类在 Spring 5.0 至 7.1 间通过反射调用 `ServerHttpResponse.setStatusCode` 设置整数状态码（桥接类缓存方法句柄），并使用 `ResponseEntity.status(int)` 与 `BodyBuilder` 构造实体响应；直接响应写入路径仅调用 `HttpHeaders` 自有存取方法，避免依赖 Spring 6 前的状态码描述符和 Spring 7 移除的 `Map` 继承契约。HandlerFunction 通过反射（优先公开方法、回退声明方法）调用 `exchange` 取得 `ServerWebExchange`，覆盖 Spring 5.0 未在 `ServerRequest` 接口公开该方法的版本以及子类包装器。Unary 请求提交到 `CompletableFuture` 工作线程时传播适配器类加载器作为线程上下文类加载器，并在 `finally` 中恢复原值，使 Spring Boot 嵌套 JAR 类在首次插件加载与后续调用中均可解析。NettyHandler 聚合非 `FullHttpRequest` 与后续 `HttpContent`，在 `autoRead=false` 时于分片聚合、HTTP 响应及流结束阶段显式继续读取；跨线程处理请求前后配对 `retain`/`release`，WebSocket 升级将非聚合请求包装为 `DefaultFullHttpRequest`，握手前移除 `reactor.left.httpTrafficHandler` 与 `reactor.left.httpServerHandler`，避免未经该处理器入站事务的 `101` 出站响应被改写为 `Connection: close`，握手完成后恢复 `autoRead=true`。

WebFlux 与 Netty 扁平化产物在不可达方法裁剪后移除私有方法泛型签名，并缩短私有方法及对应调用句柄的名称；宿主入口、受保护方法和 Servlet 系列私有方法名保持不变，以满足 20 KiB 首包体积护栏。

[`spring_matrix_integration_test.go`](../../tests/integration/spring_matrix_integration_test.go) 使用 Maven 构建真实 Spring 应用并启动独立容器，覆盖 MVC 3.2 至 7.1 每个小版本系列的最新补丁版及 Interceptor、Controller，共 14 个版本、28 条用例；覆盖 WebFlux 5.0 至 7.1 每个小版本系列及 WebFilter、NettyHandler、HandlerMethod、HandlerFunction，共 9 个版本、36 条用例。每项检查实际 Spring Jar 与 JDK 版本、组件注册、业务请求、自动诊断和持久化；WebFlux 还验证 WebSocket 升级、升级后连接检查与快照、降级和降级后连接检查。WebFlux 夹具按目标版本选择 Reactor Netty Maven 坐标：0.7 使用 `io.projectreactor.ipc:reactor-netty`，0.8 与 0.9 使用 `io.projectreactor.netty:reactor-netty`，1.x 使用 `io.projectreactor.netty:reactor-netty-http`。子测试按 `<target>/<component>` 两层分组，同版本在首个命中叶子组件时按需启动并复用单个容器；使用 Go `-run` 定向筛选时须采用两层路径（如 `-run 'TestSpringWebFluxMatrix/spring-6\.1\.21-jdk17-boot-3\.1\.12-reactor-netty-1\.1\.19/spring_webflux_handler_function'` 或 `-run 'TestSpringMVCMatrix/spring-6\.1\.21-jdk17-jakarta\.servlet_6\.0/spring_jakarta_interceptor'`），旧单层 `-run '<Test>/<target>-<component>'` 不再匹配且会触发零叶子执行保护直接失败；`NOONE_SPRING_MATRIX_FILTER` 按 `<target>/<component>`（同时兼容旧 `<target>-<component>` 与空格形式）子串筛选，未匹配任何用例或最终未执行任何叶子组件子测试时测试失败；`NOONE_SPRING_MATRIX_CONCURRENCY` 设置并发数。

### 6. 生成事务、密钥轮换与回滚

- **生成与预览隔离**：`POST /api/scripts/preview` 无持久化副作用，支持直接传入 `traffic_profile_id` 或内联 `traffic_profile` 按模板连接密码确定性派生 PSK 编译产物（独立生成器 [`GeneratorView.tsx`](../../frontend/src/components/GeneratorView.tsx) 通过该入口编译单文件或多产物列表后经 `/api/generator/history` 将生成参数与完整产物持久化至工作区 SQLite `generator_history`，跨标签页切换保留当前活跃会话并在当前页面直接弹出新建站点配对弹窗透传 `connection_patch` 自动预填建议门控头与查询参数）；`POST /api/sites/{id}/script` 与 MCP `download_script` 仅用目标 `TrafficProfile` 编译产物并在成功后更新 `pending_hash`，不修改站点当前生效 `TrafficProfile` 或 `deployed_traffic_hash`。
- **密钥轮换回滚**：`POST /api/sites/{id}/rotate-key` 先生成并校验新脚本，成功后写入 SQLite `sites.psk_hex` 与绑定状态；任一步失败时通过独立回滚上下文恢复旧密钥、旧绑定状态、旧运行时和旧 `pending_hash`。
- **落盘与清理**：脚本下载写临时文件（权限 `0600`）校验通过后原子重命名，失败时删除临时文件。已部署 JSP/JSPX 在加载成功后应从磁盘移除；内存型组件通过容器注销或重启清理。

### 7. Suo5 内存马工具

`JavaOptions.ShellTool` / CLI `shell_tool` 选择内存马工具：空或 `noone` 走默认 NoOne 连接器适配器，`suo5` 走 `memshell-party-shelltool-suo5`（3.0.0，Suo5 2.x 客户端协议）。`javagen.NormalizeShellTool` 在 Go 侧规范并拒绝未知值；`Runner.Generate` 对 Suo5 清除 `TrafficProfile` 与 `TrafficMatch`（Suo5 有独立的 HTTP 隧道协议与 Header 入口门控，不使用 NNEP 流量契约/PSK），`ValidateOptions` 仍校验容器/组件/目标 JDK/Packer 与 URL Pattern，并校验 `suo5_header_name`（HTTP token，最长 128）与 `suo5_header_value`（禁止 CR/LF，最长 512）。Java CLI 的 `generateSuo5` 以 `ShellConfig.shellTool("Suo5")`、`Suo5Config` 的 `headerName`/`headerValue` 生成 `MemShellResult`，复用同一套 `buildArtifact`（class / JSP / Base64 / Agent / FilelessAgent 等 Packer）与回滚指南；`suo5_header_name` 默认 `User-Agent`，`suo5_header_value` 留空时由 memshell-party 随机采样并在部署指南中回报实际值。部署指南固定包含 `Shell Tool: Suo5`、门控 Header 与原值、`./suo5 -t http://<target-url> --ua <value>`（User-Agent）或 `-H '<Header>: <value>'`（其他 Header）连接命令。

`--list-servers` 的每个 `ServerCatalogEntry` 增加可选 `suo5_shell_types`（Go `ServerCatalogEntry.Suo5ShellTypes`），仍只输出拥有 NoOne 类型的服务器（例如 Struts2 仅被 Suo5 支持但不在目录中），前端 `JavaGenAdvancedForm` 的内存马工具选择器在选择 Suo5 时按 `suo5_shell_types` 过滤可选组件并自动回退到该工具支持的首个容器/组件；选择器下方显示 `Suo5 门控 Header` 与 `门控值` 字段（`data-testid="javagen-shell-tool"`、`javagen-suo5-header-name`、`javagen-suo5-header-value`）。JavaGen 运行时分发新增 `lib/memshell-party-shelltool-suo5-3.0.0.jar`、对应 SBOM 条目与 `gradle/verification-metadata.xml` 哈希；`just build-javagen build/javagen` 重新生成并校验 manifest/dependency_lock。

### 8. 文件马转无文件内存注入

`POST /api/scripts/file-to-memory`（`handleConvertFileToMemory` → `app.Service.ConvertFileToMemory`）把由 NoOne 生成的 Java JSP 文件马转换为同等连接身份的内存马注入载荷：`ExtractFileShellIdentity` 以正则从 `source_script` 中解析 `NN_PSK_HEX`（64 hex）与 `NN_SITE_BASE_ID_HEX`（24 hex），`JavaOptions.SiteBaseIDHex`（`Runner.Generate` / `ValidateOptions` 校验 24 hex）把显式站点身份传给 JavaGen；转换强制 `shell_tool=noone`，保留解析出的 PSK 与站点身份，复用当前选择/请求中的 `TrafficProfile` 与当前高级 JavaGen 选项（容器、组件、Packer、URL Pattern、流量门控）重新调用 `scriptgen.GenerateWithOptions`，输出 `PreviewScriptResult{script, psk_hex}`。请求体为 `{runtime:"java", profile, traffic_profile_id | traffic_profile, source_script, java_options}`；`source_script` 上限 `MaxFileShellSourceBytes = 4 MiB`，仅支持 Java JSP 文件马身份格式（其他运行时、缺失常量或空 `java_options` 返回 `invalid_input`）。生成的成功结果包含常规 `artifacts`/`deploy_guide`/`rollback_guide`（注入内存组件并删除原文件是操作员显式动作）。

前端 `GeneratorView` 的 Java 运行时标题操作区提供「文件马转无文件」按钮（`generator-file-to-memory-btn`），打开 `FileToMemoryDialog`（`fs-file-to-memory-dialog`）：可粘贴或选择 `.jsp/.jspx/.txt/.java` 文件，实时解析并明文展示 PSK 与站点身份，显示当前高级 JavaGen 目标（容器/组件/Packer），提交后调用接口、写入生成载荷并切换到高级模式展示产物与指南。`JavaGenAdvancedForm` 的 Suo5 选项不影响本转换（转换始终产出 NoOne 内存马）；`api.convertFileToMemory` 收口前端请求。

## 约束与失败行为

1. **单一协议源**：`internal/assets/dist/NoOneConnector.class`（由 `./scripts/build-assets.sh` 编译 `connectors/java/NoOneConnector.java` 产出，Java 1.5 / major 49.0 单类）是唯一内置来源。CLI 构建期将其打入 `META-INF/noone/NoOneConnector.class` 与 `connector.sha256`，用于分发完整性校验；生成适配器不接收或嵌入核心字节码，运行时由 Go 控制面读取同一事实源、重写随机类名并下发，端点校验原始 SHA-256 后装载。
2. **上游依赖全量保留与许可证清单**：`memshell-party-core`、对应 `server` 与 `packer` 模块及其全部直接/传递依赖（含 `class-obf`、Byte Buddy、ASM）按原始 JAR 保留在独立 `lib/*.jar` classpath 中，禁止精简 fat JAR、排除依赖或删改字节码。`jlink` 仅用于裁剪平台 JRE 模块。`manifest.json`、`sbom.json` 与 `licenses/` 随构建生成；`manifest.json` 的 `license_inventory` 记录每个 JAR 的坐标、SHA-256、SBOM bom-ref、许可证声明与内嵌许可证文本，打包前校验 JAR 哈希、SBOM 与清单的一致性。
3. **完整明文输出**：`psk_hex` 通过 `stdin` JSON 传入子进程；生成结果 `Content` 与异常 `stderr` 直接保留原始完整内容，不执行占位符脱敏。
4. **严格拒绝语义**：不支持的容器/组件/JDK/Packer/载体/编码/规则组合在启动生成器前直接失败，不回退到相近组件或截取第一条规则；生成失败不替换旧产物、不改写站点生效配置与密钥。
5. **适配器字节码版本**：`compileJava` 后将 `NoOneAdapterBase.class` 重写为 Java 6 / major 50，并禁用该任务输出缓存；WebFlux 与 Netty 基类及其桥接器保持 major 52。按需下发的 Connector 与 `NoOneMuxEngine` 保持 major 49，Servlet 与 Jakarta Servlet 桥接器保持 major 50。每个动态桥接产物必须恰好包含一个顶层 `.class`，禁止 `$` 附属类。
6. **首包体积与可读性**：生成脚本与 JavaGen 扁平化适配器的首包体积上限和反混淆边界统一维护于 [连接器与内置插件](connectors-plugins.md)。Go 架构护栏测量五语言真实生成产物并拒绝旧嵌入标记和连接器核心主体；JavaGen 的 `AdapterOptimizationTest` 测量 Tomcat Filter、WebFlux WebFilter、HandlerFunction、HandlerMethod 与 NettyHandler 五个代表扁平化适配器。
7. **.NET IIS 静态入口约束**：`iis-aspx` 与 `iis-asmx` 生成产物保持 .NET 3.5 / C# 3 语法兼容，不包含流扩展或传输升级逻辑。`iis-asmx` 使用非 SOAP 兼容模板时，构建器在生成前返回 `ErrInvalidInput`（WebAPI 状态码 400），不替换为用户模板或回退到默认模板。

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

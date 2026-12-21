# NoOne NNEP/3.0 通信链重构、分级高性能连接器与原生隧道代理实施方案

> 归档声明：本文档记录 NNEP/3.0 通信链重构、分级高性能连接器与原生隧道代理实施前期的设计方案，仅供历史溯源，不作为当前工程实现或规范的事实源；当前有效事实源为仓库代码、自动化护栏测试及 [NNEP/3.0 通信链与原生隧道代理](../subsystems/tunnel-proxy.md)。

适用范围：以全新单一协议 **NNEP/3.0（`ProtocolVer = 3`）** 完整重构 NoOne 站点通信链（密码套件、48B 无状态信封、25B 有状态会话帧、二进制流水线流载体、微内核连接器与分级运行时产物），并在同一多路复用引擎上提供原生 TCP 隧道能力，支持站点链式跳板与本机回环 SOCKS5 / HTTP / WebSocket 代理监听器。本方案不兼容已部署的 NNEP/2.0 端点组件，亦不包含 Suo5 客户端或 Suo5 协议兼容。

## 1. 现有系统分析与全栈重构动因

### 1.1 现有代理与连接栈现状

| 组件 | 现有实现 | 现状与瓶颈 |
| --- | --- | --- |
| 站点模型 | `store.Site.ProxyURL`、`ProxyHasAuth` | 保存站点级外部代理 URL，站点之间无路由依赖拓扑 |
| 出站 TLS 与连接池 | `internal/comm/tlsfp/transport.go`、`internal/comm/carrier/*.go` | `utlsConnAdapter` 已支持 Go 1.27 `net/http.Transport` 的 ALPN `"h2"` 协商；`WebSocketCarrier.Dial`、`GRPCStreamCarrier.Dial`、`HTTPDuplexCarrier.Dial`（单次拨号建双连接池）与 `UnaryWebSocketCarrier.Exchange` 每次拨号重复解析 CA/JA3 并新建独立 `*http.Client`，`wsFrameTransport.Close` 未回收底层客户端空闲连接 |
| 会话管理 | `internal/comm/session/manager.go` | `RevokeSite` 仅关闭 `mux`，未关闭空闲 HTTP 连接池；`UpgradeTransport` 维护独立的 `manualUpgraded` 状态 |
| 应用与接口 | `internal/app/app.go`、`internal/webapi`、`internal/mcpserver` | 仅处理外部代理 URL；`SaveSitePreferences`、`UpdateTrafficProfile` 与 `GenerateScriptWithRuntime` 未接入路由失效协调 |

### 1.2 现有 NNEP/2.0 通信链与多语言连接器瓶颈

| 维度 | 现有实现 | 核心问题 |
| --- | --- | --- |
| 密码学原语 | Go `internal/comm/envelope/crypto.go`、Java/C#/JS/PHP/ASP 五端连接器与引导模板 | 全仓固定使用手写标量 `ChaCha20` + `HMAC-SHA256`。Go `PackFrame`/`UnpackFrame` 每帧多次分配切片；Java 每帧调用 `Mac.getInstance("HmacSHA256")` 触发全局 JCA 查找；.NET `ChaCha20Xor` 每 64 字节执行 16 次 `BitConverter.GetBytes`（每 1 GiB 分配 2.68 亿个 `byte[4]`）；所有引导脚本均被迫内嵌冗长的软件 ChaCha20 代码 |
| 帧头与防重放 | `internal/comm/envelope/frame.go`、`replay.go`、`internal/comm/mux/session.go` | 持久流每帧（含 4B `WINDOW`、0B `KEEPALIVE`）固定携带 72 字节开销（重复 16B `EndpointID`、12B `Nonce`、16B `TraceID`）；`StreamID=0` 帧在持久流上仍使用无状态系统时钟检查（`MaxSkewSec=120`）与 256 槽 `ReplayCache`，时钟偏移超 2 分钟即断连 |
| `HTTPDuplex` 载体 | `internal/comm/carrier/http_duplex.go` | 对已加密的 `mux` 帧再次封装 NTLV `{"op":"duplex_up","frames":...}` 并执行第二次全量加密；上行单并发阻塞 POST 停等（80 ms RTT 下吞吐上限 10 MiB/s）；下行无视 `raw_body + raw` 配置强制 Base64URL + SSE 编码（体积膨胀 33%，在 .NET 触发 LOH 分配）；无周期心跳与各端 Bridge 60,000 ms 空闲超时冲突；非 Body Profile 对首帧未限长导致整会话断开 |
| 核心体积与 Bridge 缺陷 | `internal/guardrails/arch_test.go`、`javagen-cli/.../bridge/*`、`connectors/*` | `TestLightweightDefaultConnectorsAndAdapters` 限制核心体积：`NoOneConnector.class <= 28,672 B`（现 `26,441 B`）、`NoOneConnector.dll <= 36,864 B`（现 `36,352 B`，余 `512 B`）、`NoOneConnector.js <= 32,768 B`（现 `32,474 B`，余 `294 B`）；`NoOneServletStreamBridge` 无 WebSocket/Servlet 3.1 Upgrade；`NoOneWebFluxStreamBridge` 每收一帧新建销毁 `Executors.newCachedThreadPool()` 且下行 `FluxSink.BUFFER` 无背压；`NoOneNettyStreamBridge` 缺写背压且上行 O(N²) 拷贝；`DotNetCoreStreamBridge` 用 `.GetAwaiter().GetResult()` 阻塞 Kestrel 线程；Node `NoOneConnector.js` 第 642 行 `requireAllowed` 仅放行 `'crypto'`；三语言 `mux_feed` 达 16 流上限返回 `false` 触发 Bridge 关闭整个会话 |
| 运行时产物分级缺口 | `internal/assets/assets.go`、`internal/builder/hooks/dotnet.go`、`javagen-cli` | Java 高级连接器选定 `target_jdk >= 8` 时仍引导 Java 5（major 49）核心与引擎；`.NET` 缺少目标版本选择，ASP.NET Core（.NET 8）仍加载 `net35` 核心与引擎，IIS 8+（.NET 4.5+）ASHX 亦无法启用原生 WebSocket |

### 1.3 NNEP/3.0 全栈重构设计结论

1. **统一单一协议 NNEP/3.0（`ProtocolVer = 3`）**：彻底移除 NNEP/2.0 线级兼容分支、历史 NTLV `RESET` 兼容解析与 72B 持久帧回退路径。无状态帧精简为 **64B 最小帧（48B AAD 头含 1B `CipherSuite` + 16B Tag）**，有状态持久流帧精简为 **25B 最小帧（9B AAD 头 + 16B Tag）** 并全流共享单向递增 `uint64` 隐式 Nonce。
2. **原生密码套件与零手写 ChaCha20 现代栈**：从 Java（5/6/8+）、.NET（3.5/4.5/8）与 Node.js 的全部引导模板及核心连接器中彻底移除手写标量 ChaCha20；现代分级全程使用硬件加速 `AES-128-GCM`（`0x01`），老旧运行时全程使用平台原生 `AES-128-CTR + HMAC-SHA256`（`0x02`），仅 Classic ASP 与缺 `ext-openssl` 的极简 PHP 保留无状态流密码套件（`0x04`）。
3. **微内核核心 + 多运行时版本分级产物**：精简核心连接器解除体积红线；保留 Java 5/6 与 `.NET 3.5` 目标运行环境支持，同时在 Java 高级连接器设定 `target_jdk >= 8` 时自动启用 JDK 8+ 高性能核心/引擎/Servlet 全双工 Bridge，为 `.NET` 新增 `dotnet_options.target_version`（`net35`/`net45`/`net8`）分别支持兼容基线、IIS 8+ 原生 WebSocket 与 `.NET 8` 硬件 `AesGcm` 零拷贝链路。
4. **原生二进制流载体与会话内自协商**：重构 `HTTPDuplex` 消除二次加密、停等瓶颈与强制 Base64URL SSE；持久载体连通后由控制面与 `MuxEngine` 直接在 `StreamID=0` 交换二进制 `MUX_HELLO` 与预编译二进制 `POLICY_SYNC`，核心连接器与 Bridge 彻底解耦隧道业务参数。
5. **每站点唯一 `EndpointStack`、无锁 `TopologySnapshot` 与统一 `EnsureStreamSession`**：收敛全部 HTTP 客户端至单站点唯一连接栈并建立 75% 水位跨站点空闲驱逐；读路径无锁读取不可变拓扑快照，解除与 SQLite `MaxOpenConns=1` 的锁竞争；统一手动升级与隧道准备状态机，草稿测试零污染隔离并纳入 OPSEC 与 MCP 跳板授权门控。

---

## 2. 范围、目标、约束与分级运行时能力矩阵

### 2.1 功能目标

1. 以 NNEP/3.0 完整重构控制面与五语言连接器的信封层、引导层（`NNBS\x03`）、载体层、多路复用层与会话管理层。
2. 完整支持目标运行时平台覆盖：Java 5/6 及 JDK 8/11/17/21、.NET Framework 3.5/4.5+ 与 .NET 8+、Node.js 16+、PHP 5.3+、Classic ASP（`"asp"`）。
3. 实现分级高性能产物自动分发：Java 高级连接器设定 `target_jdk >= 8` 时自动启用 JDK 8+ 高性能连接器、Mux 引擎与支持全双工升级的 Servlet Bridge；`.NET` 新增 `dotnet_options.target_version`（`net35` / `net45` / `net8`），在 `aspnet-core` 默认启用 `.NET 8` 硬件 AEAD 零拷贝产物，在 IIS `iis-ashx` 可选 `net45` 启用 IIS 8+ 原生 WebSocket。
4. 站点创建、编辑与草稿测试支持显式代理模式 `proxy_mode`（`none` / `url` / `site`）与 `proxy_site_id`，支持一跳与多跳 DAG 链式跳板，覆盖全部五种目标站点运行时。
5. 提供本机回环单端口代理监听器（`internal/tunnelproxy`），支持无认证 SOCKS5 TCP CONNECT、HTTP `CONNECT`、流式绝对 URI 与明文 `ws://` `101 Upgrade`，仅允许绑定 `127.0.0.1` 或 `::1`。
6. 全链路遵守 Full-Visibility / No-Redaction 政策，提供可观测状态、审计记录与 B1 至 B9 基准验收门禁。

### 2.2 非目标

- **不兼容已部署的 NNEP/2.0 端点组件**：控制面升级至 NNEP/3.0 后需重新生成并部署 NNEP/3.0 脚本与引导组件，不保留 NNEP/2.0 72B 帧、旧版 NTLV `RESET` 或旧核心兼容分支。
- Suo5 客户端、Suo5 服务端兼容与 Suo5 代理后端；JavaGen 既有 Suo5 生成路径保持独立现状。
- SOCKS5 `BIND`、`UDP ASSOCIATE`、HTTP/3、目标侧反向端口监听、透明系统代理自动配置。
- 将本机站点 ID 写入跨工作区分享链接。
- 为 PHP、Classic ASP（`runtime = "asp"`）提供隧道跳板出口能力。
- 在跳板策略为空时默认拦截内网或回环地址；策略为空表示允许全部可达目标，限制由 `site_tunnel_policies` 显式配置。

### 2.3 工程与架构守卫约束

| 分类 | 仓库约束与依据 | 方案要求 |
| --- | --- | --- |
| 全可见政策 | `AGENTS.md`、`internal/guardrails/no_redaction_guardrails_test.go` | 凭据、代理 URL、链路、监听地址、策略、原始错误与 MCP 响应全程明文；禁止 `type="password"`、掩码、`[REDACTED]` 或剪贴板自动清除 |
| 测试策略 | 仓库禁用 Mock，采用真实依赖集成测试与文档驱动端到端测试 | 使用真实 TCP/TLS/HTTP/WS/gRPC 服务、真实 SQLite、真实 JVM/.NET/Node 运行时与隔离容器网络 |
| 核心体积守卫 | `internal/guardrails/arch_test.go`（`TestLightweightDefaultConnectorsAndAdapters`） | `NoOneConnector.class <= 28,672 B`、`NoOneConnector.dll <= 36,864 B`、`NoOneConnector.js <= 32,768 B`；新增 `NoOneConnector_j8.class` 与 `NoOneConnector_net8.dll` 纳入同等上限 |
| Java 单类随机化 | `internal/javaclass/rename.go`、`scripts/build-assets.sh`、`arch_test.go` | `NoOneConnector*.class`、`NoOneMuxEngine*.class` 与全部导出 Bridge `.class` 必须编译为单一顶层 `.class` 文件，无内部类/匿名类产物 |
| `.NET` 离线构建 | `connectors/dotnet/*.csproj`、`scripts/build-assets.sh` | 编译目标严格限定为离线可用的 `net35`（复用已缓存 `Microsoft.NETFramework.ReferenceAssemblies.net35` 1.0.3）与 `net8.0`（SDK 内建）；IIS `net45` 能力由 `.ashx` 模板在目标 IIS 宿主编译生效，零新增外部 NuGet 依赖 |
| Node 沙箱守卫 | `connectors/node/NoOneConnector.js`、`arch_test.go` | 顶层 `ALLOWED_MODS` 与第 642 行 `transportStage` 内 `requireAllowed` 同步放行 `'crypto'`、`'net'`、`'dns'`，其余内置模块保持禁止 |
| 前端单包守卫 | `frontend/scripts/check-chunk-size.mjs`（`<= 500,000 B`） | 当前 `i18n-*.js` 为 `480,706 B`；按语种拆分 `i18n-en` 与 `i18n-zh` 确保全部 JS chunk 远低于 500 KB；含 `React.lazy` 文件包裹 `RouteErrorBoundary`；遵循 4pt 空间栅格且 `<Badge>` 禁直接声明 `truncate`/`overflow-hidden` |
| SQLite 单连接与迁移 | `internal/store/store.go`（`MaxOpenConns=1`）、`store/guardrails_test.go` | Schema 12→13 沿用“升级前 `VACUUM INTO` 生成 `.schema13.*.bak` + 只读校验 + 无外层事务逐句执行 + 失败自动还原”（确保 `PRAGMA foreign_keys = OFF` 生效）；修复 `ensureSitesRuntimeSupportsASP` 遗漏列与索引/触发器销毁缺陷 |
| 运行时枚举 | `internal/store/store.go`、`internal/app/app.go`、`internal/mcpserver/tools.go` | Classic ASP 持久化与校验枚举固定为 `"asp"` |
| MCP 与 OPSEC 守卫 | `internal/mcpserver/guardrails_test.go`、`internal/opsec/opsec.go`、`internal/webapi/guardrails_test.go` | MCP 工具数维持 42、插件 scope 数维持 14；MCP 绑定 `proxy_site_id` 须校验跳板链 `mcp_site_permissions` 授权；隧道自动升级与本地代理启停纳入 OPSEC；全路由补齐结构化错误与审计探针 |
| E2E 与文档守卫 | `internal/guardrails/e2e_guardrails_test.go`、`docs_guardrails_test.go` | 新增 Playwright spec 登记至 `.github/workflows/test.yml` 或 `interop-lab.yml` + `e2e/playwright.headless.config.ts`；阶段 5 落地后新增 `docs/subsystems/tunnel-proxy.md` 并将本文档归档至 `docs/archive/` |

### 2.4 分级运行时与目标版本能力矩阵

| 运行时与目标版本 | Stub `RuntimeFlags` 标识 | 下发核心连接器 | 下发流引擎与 Bridge | 引导与会话密码套件 | 持久载体能力与角色 |
| --- | --- | --- | --- | --- | --- |
| Java 内置 `jsp`/`jspx` 或高级 `target_jdk = 6` | 高位 `0`（原轨道位 `0..7` 不变） | `NoOneConnector.class`（Java 5，major 49） | `NoOneMuxEngine.class`（major 49）+ `ServletStreamBridge.class`（major 50） | 全程 `0x02` `AES-128-CTR + HMAC-SHA256`（SunJCE 原生 + 复用 `Mac`，零手写 ChaCha20） | gRPC H2、二进制流水线 `HTTPDuplex`；目标与跳板（阶段 1） |
| Java 高级连接器 `target_jdk >= 8`（`8\|11\|17\|21`） | `RUNTIME_FLAG_JDK8_PLUS (0x0100)`；`>=11` 附加 `0x0200` | `NoOneConnector_j8.class`（JDK 8+，major 52） | `NoOneMuxEngine_j8.class`（major 52）+ `ServletStreamBridge_j8.class` / `JakartaServletStreamBridge.class` / `WebFluxStreamBridge.class` / `NettyStreamBridge.class`（`java_raw_ws` 无 Bridge） | 全程 `0x01` `AES-128-GCM`（硬件加速 + `ByteBuffer` 零拷贝原位加解密） | 原生 WebSocket（Servlet 含 JSR-356 / Servlet 3.1 Upgrade）、gRPC H2、二进制 `HTTPDuplex`；高性能跳板（阶段 1） |
| `.NET` `target_version = "net35"`（IIS 默认，`aspnet-core` 兼容可选） | 高位 `0` | `NoOneConnector.dll`（`net35`） | `NoOneMuxEngine.dll`（`net35`，内含 `NoOneAshxStreamBridge`）；`aspnet-core` 附加 `DotNetCoreStreamBridge.dll` | 全程 `0x02` `AES-128-CTR + HMAC-SHA256`（CAPI/CNG `AesCryptoServiceProvider` / Mono `RijndaelManaged` 批量 ECB 计数器单次调用 + 复用 `HMACSHA256`，零手写 ChaCha20） | `iis-ashx` 支持二进制 `HTTPDuplex`，`aspnet-core` 支持 WS/gRPC/Duplex；`iis-aspx`/`iis-asmx` 仅作目标；跳板（阶段 1） |
| `.NET` `target_version = "net45"`（`iis-ashx`/`iis-aspx`/`iis-asmx` 可选） | `DOTNET_FLAG_NET45 (0x0100)` | `NoOneConnector.dll`（`net35`） | `NoOneMuxEngine.dll`（`net35`，支持 `AspNetWebSocket` 桥接） | 全程 `0x02` `AES-128-CTR + HMAC-SHA256`（Windows CNG AES-NI） | `iis-ashx` 启用 IIS 8+ `AcceptWebSocketRequest` 原生全双工 WebSocket + 二进制 `HTTPDuplex`；高性能 IIS 跳板（阶段 1） |
| `.NET` `target_version = "net8"`（`aspnet-core` 默认；IIS 模板拒绝） | `DOTNET_FLAG_NET8 (0x0200)` | `NoOneConnector_net8.dll`（`net8.0`） | `NoOneMuxEngine_net8.dll`（`net8.0`）+ 纯异步 `DotNetCoreStreamBridge.dll`（`net8.0`） | 全程 `0x01` `AES-128-GCM`（`System.Security.Cryptography.AesGcm` + `Span<byte>` 原位加解密） | 原生 WebSocket、gRPC H2、二进制 `HTTPDuplex`（全异步 `ValueTask` / `PipeWriter`）；高性能跳板（阶段 1） |
| Node.js `nodejs_http`（Node 16+） | 既有标识 | `NoOneConnector.js`（微内核 + `requireAllowed` 放行 `net`/`dns`） | `node_mux_ext.js` | 全程 `0x01` `AES-128-GCM`（OpenSSL 硬件加速 + `Buffer.subarray`） | 原生 WebSocket、gRPC H2、二进制 `HTTPDuplex`；高性能跳板（阶段 1） |
| PHP 5.3+（`"php"`） | 无持久流 | `NoOneConnector.php`（纯 NNEP/3.0 无状态，清除 `@mux` 死代码） | 无 | 优先 `0x01`（PHP 7.1+ `ext-openssl`）或 `0x02`（PHP 5.3+ `ext-openssl`）；无 `ext-openssl` 时用 `0x04` | 仅作为目标站点经跳板透明访问；选作跳板返回 `proxy_site_unsupported` |
| Classic ASP（`"asp"`） | 无持久流 | `NoOneConnector.asp`（纯 NNEP/3.0 无状态，清除 `@mux` 死代码） | 无 | `0x04` `ChaCha20-HMAC-SHA256`（ES3 JScript 纯软件） | 仅作为目标站点经跳板透明访问；选作跳板返回 `proxy_site_unsupported` |

---

## 3. NNEP/3.0 总体架构（四层正交深模块）

```mermaid
flowchart TB
  subgraph L4["第 4 层：拓扑快照、会话编排与业务消费"]
    UI["React 主控台与站点配置 UI"] --> API["WebAPI / MCP / OPSEC"]
    API --> APP["internal/app：topologyWriteMu 与不可变 TopologySnapshot"]
    APP --> STORE["SQLite Schema 13（单连接 + 文件备份恢复）"]
    APP --> SESS["session.Manager：统一 EnsureStreamSession"]
    APP --> LP["internal/tunnelproxy：本机 SOCKS5 / HTTP / WS 监听器"]
    APP --> TM["internal/tunnel.Manager：单例热更新、准入、预算与空闲驱逐"]
    LP --> TM
  end

  subgraph L3["第 3 层：NNEP/3.0 有状态多路复用与二进制微协议"]
    MUX["internal/comm/mux：25B 会话帧、隐式单向 Nonce、两级时间片调度"]
    PROTO["MUX_HELLO 自协商 / POLICY_SYNC 二进制前缀表 / 统一二进制 OPEN 与 RESET"]
    TM --> MUX
    SESS --> MUX
    MUX --- PROTO
  end

  subgraph L2["第 2 层：无二次加密二进制流载体与纯字节 Bridge"]
    CAR["internal/comm/carrier：WebSocket / gRPC H2 / 二进制流水线 HTTPDuplex"]
    MUX --> CAR
  end

  subgraph L1["第 1 层：NNEP/3.0 原位 AEAD 信封与每站点唯一 EndpointStack"]
    AEAD["internal/comm/envelope：48B 无状态帧 + 25B 会话帧 + SealInPlace / OpenInPlace"]
    STACK["internal/comm/netdial + tlsfp：唯一 EndpointStack（直连 / 外部代理 / 站点隧道 DialFunc）"]
    CAR --> AEAD
    CAR --> STACK
    STACK -.->|"站点代理模式注入 DialFunc"| TM
  end

  STACK -->|"经跳板 P 的 NNEP/3.0 持久载体"| BRG["跳板 P：StreamBridge（仅字节收发与背压）"]
  BRG --> ENG["跳板 P：分级 MuxEngine（Java5 / JDK8+ / net35 / net8 / Node）"]
  ENG -->|"跳板端 DNS + 预编译策略匹配 + TCP"| TGT["内网目标服务或目标站点 T（uTLS 端到端）"]
```

### 3.1 四层职责与边界

| 层级 | 包与组件 | 承担职责 | 隔离边界 |
| --- | --- | --- | --- |
| 第 1 层 | `internal/comm/envelope`、`internal/comm/netdial`、`internal/comm/tlsfp` | NNEP/3.0 四套密码套件、64B 最小无状态帧、25B 最小会话帧与 `SealInPlace`/`OpenInPlace` 零拷贝原位接口；每站点唯一 `EndpointStack`（单次解析 CA/JA3、统一 `DialFunc`、共享 H1/H2 连接池、统一 `Close` 回收） | 不感知站点拓扑图、SQLite 或隧道预算 |
| 第 2 层 | `internal/comm/carrier`、多语言 `StreamBridge` | 纯帧收发与流载体建链（Unary、WebSocket、gRPC H2、二进制流水线 `HTTPDuplex`）；暴露 `MaxFrameBytes()`；Bridge 仅负责宿主流接入、字节收发与写背压通知（`open`/`feed`/`write`/`onWritable`） | 不解析 CA/代理配置，不感知隧道选项、策略或能力字段 |
| 第 3 层 | `internal/comm/mux`、多语言分级 `MuxEngine` | NNEP/3.0 25B 有状态会话帧收发、全流统一隐式递增 Nonce、`MUX_HELLO` 自协商、`POLICY_SYNC` 二进制前缀表匹配、统一二进制 `OPEN`/`RESET`、惰性接收缓冲、自适应窗口、时间片公平调度、系统管理保留流槽 | 不管理跨站点依赖图、审批或 UI 展现 |
| 第 4 层 | `internal/tunnel`、`internal/comm/session`、`internal/app`、`internal/tunnelproxy` | 不可变 `atomic.Pointer[TopologySnapshot]`、统一 `EnsureStreamSession`、单例热更新 `tunnel.Manager`（`SiteNetDialer` 出口原语、75% 水位空闲驱逐）、OPSEC/MCP 跳板授权、本机回环代理监听器 | 数据面不访问 SQLite，不逐帧序列化日志 |

### 3.2 隧道流建立时序

```mermaid
sequenceDiagram
  participant TargetStack as 目标站点 T 的 EndpointStack
  participant TM as tunnel.Manager
  participant Topo as atomic TopologySnapshot
  participant Sess as 跳板 P 的 EnsureStreamSession
  participant Eng as 跳板 P 分级 MuxEngine
  participant Target as 内网目标或 T 端点

  TargetStack->>TM: Dial(hop=P, expectedRouteKey, host, port)
  TM->>Topo: 无锁读取 P 路由、策略与世代
  TM->>Sess: EnsureStreamSession(P, AllowAutoStage=true)
  Sess->>Eng: 首次或重启时幂等 transport_stage + 建 NNEP/3.0 持久载体（派生会话密钥）
  Sess->>Eng: Stream 0 交换二进制 MUX_HELLO 与 POLICY_SYNC（预编译前缀表）
  Eng-->>Sess: 生效分级、密码套件、流槽与 PolicyEpoch
  TM->>TM: 校验流槽（>=75% 触发下游空闲驱逐）、拨号槽与预算预留
  TM->>Eng: 二进制 OPEN(TargetType=0x01, Family, Port, PolicyEpoch, Timeouts, Host)
  Eng->>Eng: 非阻塞入队，DNS 解析后 O(N) 二进制前缀匹配，直接连接允许 IP
  Eng->>Target: 异步/非阻塞 TCP Connect
  Target-->>Eng: TCP 已建立
  Eng-->>TM: 4 字节成功序言 [0x01, 0x00, 0x00, 0x00]
  TM-->>TargetStack: 返回 tunnel.Conn（实现 net.Conn + CloseWrite）
  TargetStack->>Target: 端到端 uTLS 握手（含 H2 ALPN）与 HTTP/WS/gRPC 流量
```

---

## 4. NNEP/3.0 通信协议与多路复用规范

### 4.1 密码套件与密钥派生（HKDF 域 `"nnep3/..."`）

全栈采用单一协议版本 `ProtocolVer = 3`，无状态帧与有状态会话共用同一套 1 字节 `CipherSuite` 定义：

| `CipherSuite` ID | 名称 | 算法与参数 | 适用运行时 |
| --- | --- | --- | --- |
| `0x01` | `SUITE_AES_128_GCM` | `AES-128-GCM`（16B Key，12B Nonce，16B Tag） | **主力硬件 AEAD 套件**：Go `crypto/aes`+GCM、Java JDK 8+ `AES/GCM/NoPadding`、.NET 8 `AesGcm`、Node 16+ `aes-128-gcm`、PHP 7.1+ `ext-openssl` |
| `0x02` | `SUITE_AES_128_CTR_HMAC_SHA256` | NIST SP 800-38A `AES-128-CTR`（`IV16 = Nonce12 \|\| uint32_be(1)`）+ `HMAC-SHA256`（前 16B Tag） | **老旧运行时原生套件**：Java 5/6 SunJCE `AES/CTR/NoPadding` + 复用 `Mac`、.NET 3.5/4.5 `AesCryptoServiceProvider`/`RijndaelManaged` 批量 ECB 计数器单次 `TransformBlock` + 复用 `HMACSHA256`、PHP 5.3+ `ext-openssl` |
| `0x03` | `SUITE_CHACHA20_POLY1305` | `ChaCha20-Poly1305`（32B Key，12B Nonce，16B Tag） | 无 AES 硬件指令集的现代平台备选（Go `x/crypto/chacha20poly1305`、JDK 11+、.NET 8、Node 16+） |
| `0x04` | `SUITE_CHACHA20_HMAC_SHA256` | `ChaCha20`（32B Key，counter=1）+ `HMAC-SHA256`（前 16B Tag） | 仅用于 Classic ASP（ES3 JScript）及缺失 `ext-openssl` 的极简 PHP 无状态目标站点 |

**密钥派生**：
- 站点根密钥：`PRK = HMAC-SHA256(salt=SiteBaseID[12B], IKM=PSK[32B])`，`Magic = HMAC-SHA256(PRK, "nnep3/magic\x01")[0:2]`。
- 无状态方向密钥：`c2e_enc`/`c2e_mac`/`e2c_enc`/`e2c_mac` 由 `HMAC-SHA256(PRK, "nnep3/{c2e,e2c}/{enc,mac}\x01")` 派生（`0x01`/`0x02` 加密密钥截取前 16 字节）。
- 有状态会话密钥：持久载体建链首包（`X-NNEP-Upgrade` 或 `duplex_open`）携带客户端支持的 `cipher_suites` 与 `client_salt(16B)`，服务端确认选定的 `cipher_suite` 与 `server_salt(16B)`；两端基于 `session_seed = client_salt || server_salt` 派生本会话独立方向材料：
  ```
  c2e_enc_key = HMAC-SHA256(PRK, "nnep3/sess/c2e/enc" || session_seed)[0:keyLen]
  c2e_mac_key = HMAC-SHA256(PRK, "nnep3/sess/c2e/mac" || session_seed)   (仅 0x02 使用)
  c2e_iv      = HMAC-SHA256(PRK, "nnep3/sess/c2e/iv"  || session_seed)[0:12]
  e2c_enc_key = HMAC-SHA256(PRK, "nnep3/sess/e2c/enc" || session_seed)[0:keyLen]
  e2c_mac_key = HMAC-SHA256(PRK, "nnep3/sess/e2c/mac" || session_seed)   (仅 0x02 使用)
  e2c_iv      = HMAC-SHA256(PRK, "nnep3/sess/e2c/iv"  || session_seed)[0:12]
  ```

### 4.2 64B 无状态信封、25B 有状态会话帧与零拷贝缓冲契约

1. **NNEP/3.0 无状态信封（Unary HTTP / Bootstrap `NNBS\x03` / 持久载体升级首包）**：
   采用 **48 字节对齐明文头（作为 AAD）+ 密文 + 16 字节 Tag = 64 字节最小帧**，移除恒为 0 的 `StreamID` 字段并内置 `CipherSuite`：
   ```
   [0..2]   Magic (2B)
   [2]      VerMode (1B): 高 4 位 = 3 (ProtocolVer)，低 4 位 = Mode
   [3]      Flags (1B): 0x01 Response | 0x04 Inline | 0x08 Gzip | 0x10 Error | 0x20 Bootstrap | 0x40 DuplexOpen
   [4]      CipherSuite (1B): 0x01 | 0x02 | 0x03 | 0x04
   [5..8]   PayloadLen (3B uint24 BE, 协议上限 1,048,576 = 1 MiB)
   [8..24]  EndpointID (16B: 12B SiteBaseID + 4B WorkerSubID)
   [24..36] Nonce (12B: 4B UnixSec + 8B Random/Deterministic)
   [36..48] TraceID (12B)
   [48..48+N] Ciphertext (N 字节)
   [48+N..64+N] AuthTag (16B)
   ```
   Bootstrap 引导协议升级为 `NNBS\x03`（24B 挑战头保持字段位置对齐，`plain[0..5] = "NNBS\x03"`，`plain[8..12] = RuntimeFlags` 携带分级位）。控制面在站点未握手前按端点生成配置或探测回落顺序发起首个无状态包（Java 现代 / .NET 8 / Node 优先 `0x01`，Java 5 / .NET 3.5/4.5 优先 `0x02`，PHP 优先 `0x01`/`0x02` 回落 `0x04`，ASP 使用 `0x04`）。
2. **NNEP/3.0 有状态会话帧（持久载体建链后全部帧，含 `StreamID = 0`）**：
   固定开销 **25 字节（9B AAD 头 + 16B Tag）**：
   ```
   +-------------------+-------------------+-------------------+--------------------+----------------+
   | CarrierPrefix(8B) | TypeAndFlags (1B) | StreamID (4B BE)  | PayloadLen (4B BE) | Payload + Tag  |
   |  (仅本地池预留)   | <--- 9 字节明文头，作为 AEAD AAD --->  |                    | (N + 16 字节)  |
   +-------------------+-------------------+-------------------+--------------------+----------------+
   ```
   - `TypeAndFlags`：高 4 位为帧模式（`0x0` UnaryRPC、`0x1` MuxHello、`0x2` StreamOpen、`0x3` StreamData、`0x4` StreamWindow、`0x5` StreamClose、`0x6` StreamReset、`0x7` Keepalive、`0x8` PolicySync），低 4 位为标志（`0x01` Response、`0x02` FIN、`0x04` Error）。
   - **全流统一单向隐式 Nonce**：每方向维护单一严格递增 `uint64 seq`（覆盖 `StreamID = 0` 与 `StreamID > 0` 全部帧），`Nonce(12B) = dir_iv XOR (0x00000000 || BigEndian64(seq))`。持久流会话完全独立于系统时钟且不使用 `ReplayCache`；`seq` 接近 `2^48` 前由会话自动无缝重建。
   - **原位缓冲契约 `SealInPlace` / `OpenInPlace`**：池块统一采用 `[CarrierPrefix(8B)][Header(9B)][Payload(cap)][Tag(16B)]` 布局，发送侧读入 `buf[17:17+n]` 原位加密并前填 WebSocket/gRPC 载体头写出，接收侧读入 `buf[8:8+9+n+16]` 原位解密后移交切片所有权，热路径 0 载荷拷贝、0 稳态堆分配。

### 4.3 `MUX_HELLO` 自协商与 `POLICY_SYNC` 二进制前缀表

持久载体连通后，控制面立即在 `StreamID = 0` 发送二进制 `MUX_HELLO`（模式 `0x1`），由端点 `MuxEngine` 直接处理并回复，核心连接器与 Stream Bridge 不解析任何隧道参数：

| 字段 | 类型 | 含义与生效规则 |
| --- | --- | --- |
| `mux_version` | uint16 | 固定 `3` |
| `runtime_tier` | uint8 | `1=java5`、`2=java8`、`3=java11+`、`4=net35`、`5=net45`、`6=net8`、`7=node16` |
| `flags` | uint16 | 位 0：`tunnel_proxy_supported`；位 1：`in_place_aead` |
| `max_total_streams` | uint16 | 单会话总并发流上限，取控制面请求与端点上限（128）的较小值 |
| `reserved_admin_streams` | uint16 | 为跳板自身管理操作（`fs.*`、`cmd.*`、`log.tail`、插件流）预留的保底流槽，默认 `8` |
| `max_tunnel_streams` | uint16 | 单会话隧道流并发上限，范围 `1..(max_total_streams - reserved_admin_streams)`，默认 `64` |
| `initial_window_bytes` | uint32 | 单流初始接收窗口，默认 `262,144`（256 KiB） |
| `max_window_bytes` | uint32 | 单流可扩展窗口上限，默认 `2,097,152`（2 MiB），最高 `4,194,304`（4 MiB） |
| `session_buffer_bytes` | uint32 | 端点单会话隧道接收预算，默认 `67,108,864`（64 MiB） |
| `max_connect_concurrency` | uint16 | 端点并发拨号任务上限，默认 `16` |
| `max_chunk_bytes` | uint32 | 单帧数据块上限，受载体 `MaxFrameBytes()` 钳制，默认 `65,536`（64 KiB） |

**会话级 `POLICY_SYNC`（模式 `0x8`，`StreamID = 0`）**：
控制面将跳板 `site_tunnel_policies` 预编译为紧凑二进制表，在 `MUX_HELLO` 完成后及策略变更时下发一次：
`[2B PolicyEpoch][2B AllowV4Cnt][5B × IPv4项][2B DenyV4Cnt][5B × IPv4项][2B AllowV6Cnt][17B × IPv6项][2B DenyV6Cnt][17B × IPv6项][2B AllowPortCnt][4B × 端口区间][2B DenyPortCnt][4B × 端口区间]`。
端点执行“拒绝优先、允许为空即全放行”的 O(N) 原生位运算匹配，对 IPv4-mapped IPv6 地址（`::ffff:0:0/96`）同时核验 IPv4 与 IPv6 规则表。

### 4.4 统一二进制 `OPEN`、成功序言与 `RESET` 规范

1. **统一 `ModeStreamOpen` 二进制分发格式**（取消旧版外层 `{"target","args"}` NTLV 包装）：
   - **隧道流（`TargetType = 0x01`）**：
     ```
     [1B TargetType = 0x01][1B Version = 1][1B Family (0=any, 4=ipv4, 6=ipv6)]
     [2B Port (1..65535)][2B PolicyEpoch][4B ConnectTimeoutMs (1000..30000)]
     [4B IdleTimeoutMs (0 或 10000..86400000)][1B HostLen (1..253)][HostASCII]
     ```
     `HostASCII` 拒绝空串、控制字符、空白、`/`、`@`、方括号、区域 ID `%` 与非 ASCII 字符；端点 `PolicyEpoch` 不一致时回复 `RESET(0x0016)` 触发控制面重同步一次 `POLICY_SYNC` 后自动重试。
   - **通用 / 插件流（`TargetType = 0x00`）**：
     `[1B TargetType = 0x00][1B TargetLen][TargetUTF8][NTLV ArgsMap]`，供 `fs.download`、`fs.upload`、`log.tail`、`cmd.exec` 与插件流统一复用。
2. **成功序言**：目标 TCP 建连且策略放行后，端点写入 4 字节 `[0x01, 0x00, 0x00, 0x00]`，随后直接透传原始字节流。
3. **单一二进制 `RESET` 格式**（模式 `0x6`，标志 `Error`，四端彻底取消 NTLV `RESET`）：
   `[2B ErrorCodeUint16][UTF8 RawMessage (<= 8192B，超限截断并在末尾标明原始字节数)]`。

| `uint16` | 字符串错误码 | 含义 |
| --- | --- | --- |
| `0x0001` | `tunnel_protocol_error` | 序言、版本、帧格式或二进制头非法 |
| `0x0002` | `tunnel_invalid_argument` | host、port、family、超时或策略语法非法 |
| `0x0003` | `tunnel_unsupported` | 跳板未启用隧道、缺少流扩展或目标不支持 |
| `0x0004` | `tunnel_denied` | 目标 IP 或端口命中跳板拒绝策略 |
| `0x0005` | `tunnel_dns_failed` | 跳板端域名解析失败或无匹配地址族 |
| `0x0006` | `tunnel_connect_timeout` | 解析、遍历与 TCP 建连总时长超时 |
| `0x0007` | `tunnel_connect_refused` | 目标端口拒绝连接 |
| `0x0008` | `tunnel_network_unreachable` | 跳板到目标网络不可达 |
| `0x0009` | `tunnel_host_unreachable` | 跳板到目标主机不可达 |
| `0x000A` | `tunnel_connect_failed` | 其他连接错误，`RawMessage` 保留系统原文 |
| `0x000B` | `tunnel_connection_reset` | 已建立目标 Socket 收到对端 TCP RST |
| `0x000C` | `tunnel_io_failed` | 字节搬运系统 I/O 错误，`RawMessage` 保留原文 |
| `0x000D` | `tunnel_idle_timeout` | 双向无用户字节流动达到 `idle_timeout_ms` |
| `0x000E` | `tunnel_stream_limit` | 总流、隧道流类或单跳配额达到上限 |
| `0x000F` | `tunnel_busy` | 端点会话接收预算或拨号队列已满 |
| `0x0010` | `tunnel_resource_exhausted` | 端点线程、Socket 或缓冲池分配失败 |
| `0x0011` | `tunnel_cancelled` | 调用方上下文取消 |
| `0x0012` | `tunnel_deadline_exceeded` | 调用方截止时间到达 |
| `0x0013` | `tunnel_closed` | 本地关闭通知对端释放残留资源 |
| `0x0014` | `tunnel_session_closed` | 底层 `mux` 会话关闭或站点被吊销 |
| `0x0015` | `tunnel_route_invalidated` | 跳板配置、密钥或策略变更关闭旧世代流 |
| `0x0016` | `tunnel_policy_epoch_mismatch` | 端点策略世代落后，触发重同步 `POLICY_SYNC` |
| `0x0017` | `tunnel_window_violation` | 对端发送字节超过已授接收窗口 |

控制面专属错误码补充：`proxy_conflict`、`proxy_site_not_found`、`proxy_site_unavailable`、`proxy_site_unsupported`、`proxy_chain_cycle`、`proxy_chain_too_deep`、`site_in_use_as_proxy`、`proxy_hop_not_staged`、`proxy_carrier_capacity_insufficient`、`mcp_proxy_site_unauthorized`、`tunnel_hop_unreachable`、`tunnel_route_blocked`、`tunnel_queue_timeout`。

### 4.5 字节流状态机、`Close()` 尾部排空保护与 `AbortLocal()`

每条流维护 `connecting`、`open`、`half_closed_local`、`half_closed_remote`、`draining_close`、`closed` 状态：

- **`CloseWrite()`**：在流待发队列尾追加 `FIN`，待已入队 `DATA` 全部写出后发送 `CLOSE|FIN`；对端将此前数据写完至目标 Socket 后调用 `shutdownOutput`，继续读取目标 Socket 至 EOF。
- **`Close()`（正常完整关闭）**：两端已收发 `FIN` 时直接释放；否则标记本地放弃读取（`discardInbound=true`，清空接收缓冲并唤醒阻塞 `Read`，后续入站 `DATA` 丢弃且不再回补信用），保留待发队列继续排空并在队尾发 `FIN`（进入 `draining_close`），启动 5 秒排空保护定时器，超时或写出错时升级发送 `RESET(0x0013)`。该机制保证调用方 `Write()` 已返回成功的尾部数据不会因高优先级 `RESET` 插队而截断。
- **`AbortLocal(code, msg)`（异常中止/取消/失效）**：立即清空该流本地收发队列，置为 `closed`，以最高优先级发送 `RESET` 并唤醒全部阻塞读写。

### 4.6 惰性缓冲、自适应窗口与双端内存预算

- **逻辑窗口与物理缓冲分离**：流创建时逻辑窗口与预留预算为 `initial_window_bytes`（256 KiB），接收缓冲使用池化块链按到达数据懒借出，64 条空闲流实际数据缓冲接近 0 B。
- **自适应扩展**：当 `consumed_since_expand >= 当前窗口 / 2` 且 `peak_queued >= 当前窗口 * 3 / 4` 时，向本端预算分配器申请按档升窗（`256 KiB → 512 KiB → 1 MiB → 2 MiB`，最高 `4 MiB`），获批后立即发增量 `WINDOW` 帧；常规信用按 `max(64 KiB, 当前窗口 / 4)` 合并发送。
- **双端独立记账**：控制面 `controller_buffer_bytes`（64 MiB）与端点 `session_buffer_bytes`（64 MiB）各自独立校验与释放。

### 4.7 无二次加密二进制流水线 `HTTPDuplex` 载体

针对不支持原生 WebSocket 或 gRPC H2 的容器（如传统 Servlet 2.5/3.0 或 `net35` IIS ASHX）：

1. **零二次加密上行流水线**：建链通过单次 NNEP/3.0 无状态 `duplex_open` 认证注册 `ChannelToken(16B)` 并派生会话密钥；上行 `POST` 请求体（Body + `raw` 配置）直接写入 `[16B ChannelToken][8B BatchSeq (uint64 BE)][连续拼接的 NNEP/3.0 25B 会话帧]`，彻底消除外层 NTLV 包装与二次加密；控制面维持 `2` 路（可配 `1..4`）并发流水线 `POST`，服务端按 `BatchSeq` 在容量 8 的重排窗口内保序投递。
2. **按需原始二进制下行流**：`raw_body + raw` 配置下行响应使用 `Content-Type: application/octet-stream` 分块传输连续写出 25B 会话帧，零 Base64URL 膨胀与字符串分配；仅在显式配置了文本模板或非 `raw` 编码时启用模板/SSE 编码。
3. **载体容量断言与 25s 活跃流心跳**：`StreamCarrier.MaxFrameBytes()` 对 Header/Cookie/Query 等非 Body 载体（`<= 2 KiB`）拒绝升级为隧道跳板并返回 `proxy_carrier_capacity_insufficient`；会话持有任何活跃流且连续 25 秒无帧收发时自动发 25B `KEEPALIVE` 刷新端点 Bridge 60 秒空闲超时与反向代理超时。

### 4.8 两级公平调度与时间片批量写出

发送器采用单发送泵架构保证 Nonce 严格顺序且无锁竞争：控制意图（异常 `RESET`、已排空流的 `FIN`、`WINDOW` 合并信用、`KEEPALIVE`、`POLICY_SYNC`、`Stream 0` 控制帧）优先于新数据块写出；活跃数据流按 `data_chunk_bytes`（64 KiB）轮转取块，单轮写出受 **2 ms 时间片与 512 KiB 批次上限** 共同约束；单流待发上限 `512 KiB`、会话待发总量上限 `8 MiB`，满时向上游与目标 Socket 传导确定性背压。

---

## 5. 控制面连接栈、无锁拓扑、分级生成器与站点代理

### 5.1 每站点唯一 `EndpointStack`（`internal/comm/netdial`）

```go
package netdial

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type PoolOptions struct {
	DialTimeout           time.Duration
	KeepAlive             time.Duration
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	MaxConnsPerHost       int
	IdleConnTimeout       time.Duration
	TLSHandshakeTimeout   time.Duration
	ExpectContinueTimeout time.Duration
	HTTP2SendPingTimeout  time.Duration
	HTTP2PingTimeout      time.Duration
}

type StackConfig struct {
	RouteKey       string
	ProxyURL       string
	DialContext    DialFunc // 与 ProxyURL 互斥
	TLSVerify      bool
	CACertPEM      string
	TLSFingerprint string
	TLSJA3         string
	Pool           PoolOptions
}

type EndpointStack struct { ... }

func NewEndpointStack(cfg StackConfig) (*EndpointStack, error)
func (s *EndpointStack) HTTPClient(enableHTTP2 bool) *http.Client
func (s *EndpointStack) CloseIdleConnections()
func (s *EndpointStack) Close()
```

每个站点会话仅构建 1 个 `*EndpointStack`，单次解析 CA 根池、JA3 规范与 uTLS 会话缓存，内部共享 H2+H1 客户端（Unary HTTP / gRPC Stream / Duplex Uplink）与 H1 流式无超时客户端（WebSocket Upgrade / Duplex Downlink）。注入隧道 `DialContext` 时保留 `utlsConnAdapter` 端到端 HTTP/2 ALPN；`ws://`/`wss://` 站点优先复用持久 WebSocket 会话；`EndpointStack.Close()` 一次性释放全部空闲与活跃连接。

### 5.2 动态空闲连接驱逐与连接池参数

| `PoolOptions` 字段 | 直连 / 外部代理站点 | 站点代理目标站点 | 设计依据 |
| --- | --- | --- | --- |
| `MaxIdleConns` | 32 | 16 | 控制单站点空闲连接总量 |
| `MaxIdleConnsPerHost` | 8 | 1 | HTTP/1.1 单主机保留 1 条热连接；HTTP/2 目标单流多路复用全部并发请求 |
| `MaxConnsPerHost` | 0（不限） | 16 | 限制单目标占用跳板流峰值 |
| `IdleConnTimeout` | 60 s | 10 s | 空闲 10 秒主动释放跳板流与目标 Socket |

每个站点代理 `EndpointStack` 与本机代理 `upstreamTransport` 向 `tunnel.Manager` 按 `hopSiteID` 注册 `EvictIdle()` 回调。当跳板活动隧道流达 `max_streams_per_hop * 75%` 时，`tunnel.Manager` 先并发触发挂载在该跳板上的全部 `EvictIdle()` 回调释放闲置 HTTP/1.1 keep-alive 流，再受理新连接请求。

### 5.3 显式 `ProxyMode` 数据模型

`store.Site` 增加 `ProxySiteID string`；创建、编辑与草稿测试接口显式支持 `proxy_mode`（`"none" | "url" | "site"`）、`proxy_url`、`proxy_site_id`：
- 传入 `proxy_mode` 时严格按模式校验：`"none"` 要求两字段均空、`"url"` 要求 `proxy_url` 合法且 `proxy_site_id` 为空、`"site"` 要求 `proxy_site_id` 通过图校验且 `proxy_url` 为空，冲突返回 `400 proxy_conflict`。
- 省略 `proxy_mode` 时按三分支确定性推导：两字段均非空返回 `400 proxy_conflict`；仅 `proxy_site_id` 非空为 `"site"`；仅 `proxy_url` 非空为 `"url"`；均空为 `"none"`。

### 5.4 无锁 `TopologySnapshot`、全入口写协调与单例热更新

- **无锁读路径**：`internal/app/site_proxy.go` 维护 `atomic.Pointer[TopologySnapshot]`（内含站点代理索引、正反向邻接表、递归 `RouteKey`、展开 `RouteChain` 与预编译 `CompiledPolicy`）。`acquireSiteSession`、`ListSites`、`GetSite`、`PreviewProxyRoute`、`tunnel.Manager.Dial` 全部无锁读取内存快照，零 SQLite 查询，彻底消除与 SQLite `MaxOpenConns=1` 单连接锁的阻塞耦合。
- **全入口写协调（`topologyWriteMu`）**：串行拦截以下全部写入口，依次完成“构图与环/深度校验 → SQLite 写入 → 发布新快照 → 锁外按 `RouteKey` 差异精准排空受影响分支”：
  1. `CreateSiteAs`、`UpdateSiteAs`、`UpdateSiteFromImport`
  2. `SaveSitePreferences`（`OperationURLs`、`UploadURLs`、`RouteStrategy` 纳入 `RouteKey`）
  3. `UpdateTrafficProfile`（批量同步绑定站点后重算全部下游 `RouteKey`）
  4. `GenerateScriptWithRuntime`（站点被引用为跳板时拒绝切换 `Runtime` 为 `"php"` 或 `"asp"`，返回 `409 site_in_use_as_proxy`）
  5. `RotateSiteKey*`、`SetSitePSKHex`、`DeleteSiteCredential`、`ConfirmCredentialBinding`
  6. `ArchiveSite`、`UnarchiveSite`、`RevokeSite`、`DeleteSite`（不可用判定：`ArchivedAt != nil || Status == "revoked" || !CredentialBound || Endpoint == ""`；不支持跳板运行时：`Runtime == "php" || Runtime == "asp"`；删除前显式检查 `sites` 与 `tunnel_proxies` 引用并返回 `409 site_in_use_as_proxy` 及引用方列表）
  7. `UpsertSiteTunnelPolicy`、`DeleteSiteTunnelPolicy`（同步递增 `PolicyEpoch` 并向活跃跳板推送 `POLICY_SYNC`）
- **单例热更新 `tunnel.Manager`**：通过 `atomic.Pointer[TunnelSettings]` 热更新全局配额与超时，`PUT /api/tunnel/settings` 立即对新流与限流器生效，不中断正在传输的活跃隧道流。

### 5.5 统一 `EnsureStreamSession`、OPSEC 门控、草稿隔离与下游清理

1. **统一 `EnsureStreamSession`**：在 `session.EndpointSession` 中以单一 `EnsureStreamSession(ctx, EnsureStreamOptions{PreferredMode, AllowAutoStage, RecordCooldown, RequireTunnel})` 取代 `UpgradeTransport` 与 `PrepareTunnel` 双轨状态机，按 `(siteID, RouteKey)` 单飞执行幂等 Stage、持久载体建链、`MUX_HELLO` 与 `POLICY_SYNC`，并在检测到 `BootInstanceID` 变更时自动无缝重部署。
2. **OPSEC 门控**：跨站点自动触发 `transport_stage` 与启动本机代理统一接入 `internal/opsec/opsec.go`。
3. **`TestDraftConnection` 零污染隔离**：草稿测试调用跳板时固定 `RecordCooldown: false`（不污染线上 10 分钟 `LinkCooldowns`），且默认 `AllowAutoStage: false`；若跳板尚未部署流扩展，返回 `409 proxy_hop_not_staged` 提示用户先升级跳板或显式传入 `allow_hop_upgrade: true`（经 OPSEC 校验并写入 `site.transport.upgrade` 审计）。
4. **有状态业务子系统联动清理**：跳板路由失效导致下游站点 `D` 不可达或切换出口时，同步通知 `transfers` 取消挂起在旧会话上的后台流传输，并通知 `dbMgr` 清理失效连接探测与导出缓存。

### 5.6 Java `target_jdk` 与 `.NET` 目标版本选择的端到端生成与分发链

1. **`.NET` 目标版本选项模型（`DotNetOptions`）**：
   ```go
   type DotNetOptions struct {
       TargetVersion string `json:"target_version"` // "net35" | "net45" | "net8"
   }
   ```
   | `.NET` 部署模板 | 默认 `target_version` | 允许取值 | 拒绝组合 |
   | --- | --- | --- | --- |
   | `aspnet-core` | `"net8"` | `"net8"`、`"net35"` | `"net45"` 返回 `400 invalid_input` |
   | `iis-ashx`、`iis-aspx`、`iis-asmx` | `"net35"` | `"net35"`、`"net45"` | `"net8"` 返回 `400 invalid_input`（IIS 运行于 .NET Framework CLR） |

2. **Stub `RuntimeFlags` 编码与 Bootstrap `NNBS\x03` 选型**：
   - Java：`javagen-cli`（`NoOneConnectorGenerator.java`）在 `target_jdk >= 8` 时向 `cfgRuntimeFlags()` 置位 `RUNTIME_FLAG_JDK8_PLUS (0x0100)`，`target_jdk >= 11` 附加置位 `0x0200`；内置 `jsp`/`jspx` 与 `target_jdk = 6` 高位为 `0`。
   - `.NET`：`internal/builder/hooks/dotnet.go` 在 `target_version == "net45"` 时置位 `DOTNET_FLAG_NET45 (0x0100)`，`target_version == "net8"` 时置位 `DOTNET_FLAG_NET8 (0x0200)`。
   - `bootstrap.PrepareConnectorBundle(challenge)` 读取 `Challenge.RuntimeFlags`：
     - Java：`(RuntimeFlags & 0x0100) != 0` 下发 `dist/NoOneConnector_j8.class`（major 52）；否则下发 `dist/NoOneConnector.class`（major 49）。
     - `.NET`：`(RuntimeFlags & 0x0200) != 0` 下发 `dist/NoOneConnector_net8.dll`（`net8.0`）；否则下发 `dist/NoOneConnector.dll`（`net35`）。
3. **流扩展与 Bridge 分级选型（`assets.StreamExtensionForEndpoint(hostTrack, runtimeTier)`）**：
   - Java：`java8`/`java11+` 分级下发 `dist/mux/NoOneMuxEngine_j8.class` 与支持 JSR-356 / Servlet 3.1 Upgrade 的 `dist/mux/ServletStreamBridge_j8.class`（及 `JakartaServletStreamBridge.class`）；`java5` 基线下发 `NoOneMuxEngine.class` 与 `ServletStreamBridge.class`。
   - `.NET`：`dotnet_aspnetcore` + `net8` 下发 `dist/mux/NoOneMuxEngine_net8.dll` + 纯异步 `dist/mux/DotNetCoreStreamBridge.dll`；`net35` 兼容与 `dotnet_ashx`（含 `net35` 及 `net45` IIS WebSocket）下发 `dist/mux/NoOneMuxEngine.dll`。

---

## 6. 多语言微内核连接器、分级引擎与宿主 Bridge 实现

### 6.1 核心连接器微内核化与幂等热替换

1. **彻底移除 Java/.NET/Node 全栈手写 ChaCha20 与重复内置 API**：核心连接器将重复的 `fs.stat_read`、`log.tail` 与冗余环境探测交由业务插件承担，并改用平台原生 AES 套件（`0x01`/`0x02`），使 `NoOneConnector.class`、`NoOneConnector.dll`、`NoOneConnector.js` 及现代变体 `_j8.class`、`_net8.dll` 各自保持 8~12 KiB 体积安全余量。
2. **摘要幂等热替换 `transport_stage`**：核心记录已加载引擎与 Bridge 的 SHA-256，摘要一致直接短路返回，摘要变化自动卸载旧实例并装载新载荷。Bridge 仅实现 `open`/`feed`/`write`/`onWritable` 四个纯传输原语。
3. **流槽隔离与单流限额保护**：三语言 `MuxEngine` 均在总流数（128）内预留 `reserved_admin_streams`（默认 8）专供管理流；超限时对新流回复二进制 `RESET(0x000E)`，严禁使 `mux_feed` 返回 `false` 断开共享会话。

### 6.2 Java 双轨连接器、引擎与宿主 Bridge

全套 Java 产物保持单一顶层 `.class` 文件以兼容 `javaclass.RandomizeClassName`。

- **并发与 `Selector` 架构（Java 5 与 JDK 8+ 共用）**：
  - 每会话固定 **1 个输出发送器线程 + 1 个 NIO `Selector` 线程 + 0..8 个按需伸缩 DNS 线程（空闲 30s 回收）**；IP 字面量免 DNS 直接建连，全部非阻塞 `SocketChannel.connect` 由 `Selector` 的 `OP_CONNECT` 与超时最小堆管理。
  - **全部线程保持 JVM 默认栈大小**（避免输出发送器深入容器 Filter/SSL/Netty/Reactor 调用栈或 DNS 进入 C 库时触发 256 KiB 小栈 `StackOverflowError`）。
  - **单线程 `Selector` 命令队列**：严禁跨线程直接调用 `channel.register` 或 `key.interestOps`；所有注册、掩码修改与通道关闭请求投递至并发队列并调用 `selector.wakeup()`，由 `Selector` 线程循环顶部单线程执行。
- **Java 5 基线轨 vs JDK 8+ 高性能轨**：

| 维度 | Java 5 兼容基线（`NoOneConnector.class` + `NoOneMuxEngine.class`） | JDK 8+ 高性能（`NoOneConnector_j8.class` + `NoOneMuxEngine_j8.class`） |
| --- | --- | --- |
| 编译与字节码 | `-source 1.5 -target 1.5`（major 49） | `--release 8`（major 52），无内部类/合成类 |
| 密码套件与缓冲 | `0x02` SunJCE `AES/CTR/NoPadding` + `ThreadLocal<Mac>` 复用 `HmacSHA256`；池化 `byte[]` + `ByteBuffer.wrap`（不使用 `DirectByteBuffer` 避免跨堆复制） | `0x01` 硬件加速 `AES/GCM/NoPadding` + `GCMParameterSpec`；池化 `ByteBuffer` 配合 `Cipher.doFinal(ByteBuffer, ByteBuffer)` 原位零拷贝加解密 |
| Servlet Bridge | `ServletStreamBridge.class`（major 50）：gRPC H2 + 二进制流水线 `HTTPDuplex` | `ServletStreamBridge_j8.class` 与 `JakartaServletStreamBridge.class`（major 52）：新增 JSR-356 WebSocket 与 Servlet 3.1 `HttpUpgradeHandler` 原生全双工升级，缺失 API 时自动回落二进制 `HTTPDuplex` |
| WebFlux / Netty Bridge | 复用升级后 Bridge | `NoOneWebFluxStreamBridge` 移除每帧 `Executors.newCachedThreadPool()`，改为非阻塞队列 + `FluxSink.onRequest` 背压；`NoOneNettyStreamBridge` 接入 `Channel.isWritable()` 写背压并用环形分片缓冲取代 O(N²) `toByteArray()` |

### 6.3 .NET 三级版本（`net35` / `net45` / `net8`）实现

- **上下行独立驱动（消除交叉死锁）**：目标 Socket 下行写（`BeginSend`/`SendAsync`）**仅由该流下行接收队列非空且无在途写操作独立触发**，与上行 `mux 发送窗口` 完全解耦；上行 Socket 读（`BeginReceive`/`ReceiveAsync`）仅受上行发送窗口与队列高/低水位（512 KiB / 256 KiB）控制。
- **三级产物分工**：
  - `net35`（`NoOneConnector.dll` + `NoOneMuxEngine.dll`）：采用 `AesCryptoServiceProvider`（Windows CAPI AES-NI）或 `RijndaelManaged`（Mono）的 `CipherMode.ECB` 单次批量 `TransformBlock` 生成标准 NIST `AES-128-CTR` 密钥流 + 复用 `HMACSHA256.TransformBlock`（`0x02`），零手写 ChaCha20，使用 `SocketAsyncEventArgs` 池化缓冲。
  - `net45` IIS（`iis-ashx` 脚本模板 + `NoOneAshxStreamBridge`）：在 `iis-ashx` 接入 `context.IsWebSocketRequest` → `context.AcceptWebSocketRequest`，将 `AspNetWebSocketContext.WebSocket` 桥接至 `NoOneAshxStreamBridge` 承载二进制 NNEP/3.0 全双工流。
  - `net8` 高性能（新增 `NoOneConnectorModern.csproj` → `NoOneConnector_net8.dll`、`NoOneMuxEngineModern.csproj` → `NoOneMuxEngine_net8.dll` 及纯异步 `DotNetCoreStreamBridge.dll`）：采用 `System.Security.Cryptography.AesGcm`（`0x01`）+ `Span<byte>` 原位加解密、`ArrayPool<byte>.Shared`、`ValueTask` `Socket.ConnectAsync/ReceiveAsync/SendAsync`，重写 `DotNetCoreStreamBridge` 移除全部 `.GetAwaiter().GetResult()` 同步阻塞与逐次 64 KiB 数组分配。

### 6.4 Node.js 连接器与引擎

改造 `connectors/node/NoOneConnector.js` 与 `connectors/node/mux/node_mux_ext.js`：同步在 `ALLOWED_MODS` 与第 642 行 `requireAllowed` 放行 `'crypto'`、`'net'`、`'dns'`；全程使用 OpenSSL 原生 `aes-128-gcm`（`0x01`）与池化 `Buffer.subarray`；WebSocket/gRPC 接收端改用 `Buffer[]` 块队列消除 O(N²) `Buffer.concat`；发送泵按 **2 ms 时间片 / 512 KiB 批次上限 + `socket.cork()/uncork()`** 轮转调度；Socket 读取采用 **512 KiB 暂停 / 256 KiB 恢复的高低双水位迟滞背压**，消除逐包 `pause/resume` 系统调用抖动。

### 6.5 PHP、Classic ASP 与 `build-assets.sh` 构建同步

- `connectors/php/NoOneConnector.php` 与 `connectors/asp/NoOneConnector.asp` 同步升级至 NNEP/3.0 64B 无状态帧，直接删除其中遗留的 `@mux:begin ... @mux:end` 死代码（同步移除 `internal/assets/prune.go` 的运行时裁剪步骤）。PHP 优先使用 `ext-openssl` 的 `0x01`（PHP 7.1+）/`0x02`（PHP 5.3+），缺失 `ext-openssl` 时与 Classic ASP 共用 `0x04`。
- `scripts/build-assets.sh` 扩展编译：`javac8 -source 1.5 -target 1.5` 产出 `NoOneConnector.class` / `NoOneMuxEngine.class`；`modern_javac --release 8` 产出 `NoOneConnector_j8.class` / `NoOneMuxEngine_j8.class`；Gradle `exportStreamBridges` 导出 5 个 Java Bridge；`dotnet build`（本机与 Docker `sdk:8.0-alpine` 双路径）产出 `net35` 与 `net8.0` 全套 DLL；同步刷新 `sources.sha256`。

---

## 7. 本机回环隧道代理监听器（`internal/tunnelproxy`）

### 7.1 配置模型、绑定规则与防泄漏防串线清理

配置持久化于 `tunnel_proxies`，运行态保存于内存，复用同一 `tunnel.Manager`。`listen_host` 仅允许字面量 `127.0.0.1` 或 `::1`（拒绝主机名、`localhost`、`0.0.0.0`、`::` 与局域网地址）；`listen_port = 0` 由系统分配并在运行态返回 `bound_port`；`auto_start` 默认关闭。

**强制连接池回收与防路由串线规则**：每个配置持有明文 HTTP 专属 `upstreamTransport` 与已拨出 `tunnel.Conn` 登记表。在**停止/删除配置、运行态修改 `outlet_site_id`/超时/限额、重绑监听地址或出口站点 `TopologySnapshot` 世代失效**时，必须立即调用 `upstreamTransport.CloseIdleConnections()`、销毁替换 `upstreamTransport` 实例并关闭全部已登记连接，根除停止后空闲流泄漏与热切换出口站点后的跨出口路由串线。

### 7.2 单端口协议分派

接受连接后设置 `TCP_NODELAY`，经 `bufio.Reader.Peek(1)`（15 秒首字节超时）单字节分派：`0x05` 移交 SOCKS5；`0x04`（SOCKS4）与 `0x16`（TLS ClientHello）记录明文错误计数并立即关闭；ASCII 字母包装为 `bufferedConn` 移交该配置专属 `http.Server`（`ReadHeaderTimeout: 15s`）；其余字节计数并关闭。

### 7.3 SOCKS5 处理（严格遵循 RFC 1928）

1. **方法协商**：`VER != 0x05` 直接关闭连接（不回写 10 字节请求阶段报文）；仅接受无认证 `0x00`（回 `05 00`，否则回 `05 FF` 并关闭）。
2. **请求解析**：`VER != 0x05` 或 `RSV != 0x00` 回 `05 01 00 01 00000000 0000` 并关闭；仅接受 `CMD = 0x01 (CONNECT)`（`BIND`/`UDP ASSOCIATE` 回 `REP = 0x07`）；支持 `ATYP = 0x01`（IPv4）、`0x03`（ASCII 域名，本地不解析）、`0x04`（IPv6 裸文本，拼接 `host:port` 统一调用 `net.JoinHostPort`）。
3. **建连与转发**：调用 `tunnel.Manager.Dial`，成功读序言后回 `05 00 00 01 00000000 0000` 并进入池化 64 KiB 双向半关闭转发；失败按表 7-1 映射 `REP`。

表 7-1 隧道错误码到 SOCKS5 与 HTTP 状态映射：

| 隧道错误码 | SOCKS5 `REP` | HTTP 状态 |
| --- | --- | --- |
| `tunnel_denied`、`proxy_site_unsupported`、`tunnel_route_blocked`、`mcp_proxy_site_unauthorized` | `0x02` | `403` |
| `tunnel_network_unreachable` | `0x03` | `502` |
| `tunnel_host_unreachable`、`tunnel_dns_failed` | `0x04` | `502` |
| `tunnel_connect_refused`、`tunnel_connect_failed`、`tunnel_hop_unreachable` | `0x05` | `502` |
| `tunnel_connect_timeout`、`tunnel_deadline_exceeded`、`tunnel_idle_timeout` | `0x06` | `504` |
| `tunnel_stream_limit`、`tunnel_busy`、`tunnel_resource_exhausted`、`tunnel_queue_timeout` | `0x01` | `503` |
| `tunnel_invalid_argument` | `0x08` | `400` |
| 其他隧道错误（`tunnel_route_invalidated`、`tunnel_session_closed`、`tunnel_io_failed`、`tunnel_connection_reset`、`tunnel_protocol_error`、`tunnel_unsupported`、`proxy_carrier_capacity_insufficient`） | `0x01` | `502` |

### 7.4 HTTP 代理处理（`CONNECT`、流式绝对 URI 与明文 `ws://` `Upgrade`）

- **`CONNECT`**：校验 authority 后先 `tunnel.Manager.Dial`，成功后 `http.Hijacker` 接管连接，写 `HTTP/1.1 200 Connection Established\r\n\r\n`，连同 `bufio.Reader` 残留字节进入 `relayBidirectional`；失败在劫持前返回表 7-1 状态码与明文 `text/plain; charset=utf-8` 错误正文。
- **明文 HTTP 绝对 URI 与 `ws://` `101 Upgrade`**：接受 `http://` 绝对 URI，经专属 `upstreamTransport` 流式转发请求体与响应体并逐块 `Flush`，剥离逐跳头且不跟随重定向；当请求携带 `Connection: Upgrade` / `Upgrade` 头且目标返回 `101 Switching Protocols` 时，回写响应头并通过 `http.Hijacker` 将客户端连接与 Go `resp.Body`（`io.ReadWriteCloser`）接入同一 `relayBidirectional` 循环，原生支持经 HTTP 代理的明文 `ws://` 连接。


---

## 8. 存储迁移、WebAPI、MCP、OPSEC、分享与观测

### 8.1 SQLite Schema 13 与非事务迁移规范

`internal/store/store.go` 当前 `currentSchemaVersion = 12` 且仅配置单个连接（`MaxOpenConns=1`）。SQLite 规定 `PRAGMA foreign_keys = OFF` 在事务内部为无操作，且 `ensureSitesRuntimeSupportsASP` 历史重建 `sites` 表时仅复制旧 28 列并遗漏索引与触发器。本次统一按以下约束升级至 Schema 13：

1. **非事务全量表迁移与备份回滚**：迁移 `v12 -> v13` 在显式事务外执行，进入迁移前先将数据库文件备份至 `<dbPath>.schema13.<unixNano>.bak`；按序执行 `PRAGMA foreign_keys = OFF`、校验与建表、`PRAGMA foreign_key_check`、`PRAGMA foreign_keys = ON`；失败时关闭连接、用备份覆盖原文件并返回错误。同步更新 `internal/store/database_test.go` 中的自动备份与升级验证用例。
2. **修复 `ensureSitesRuntimeSupportsASP` 完整列复制**：同步复制 `sites` 表全部 34 列（含 NNEP/3.0 连接与载体字段及新增 `proxy_site_id`），重建全部二级索引与时间戳触发器。
3. **`sites` 与 `generator_history` 列扩展**：
   - `sites` 新增 `proxy_site_id TEXT NOT NULL DEFAULT '' REFERENCES sites(id) ON DELETE RESTRICT`（以及索引 `idx_sites_proxy_site_id`）；存储层同时保留 `proxy_url` 与 `proxy_site_id` 二选一校验（两者均非空返回 `400`）。
   - `generator_history` 新增 `dotnet_options_json TEXT NOT NULL DEFAULT ''`，用于完整持久化 `DotNetOptions` 并支持历史记录精确重新下载。
4. **新增三张持久化表**：
   - `site_tunnel_policies`：`site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE`、`policy_mode TEXT NOT NULL DEFAULT 'allow_all'`（`allow_all` / `allowlist` / `denylist`）、`rules_json TEXT NOT NULL DEFAULT '[]'`、`max_concurrent_streams INTEGER NOT NULL DEFAULT 64`、`max_streams_per_client INTEGER NOT NULL DEFAULT 32`、`updated_at DATETIME NOT NULL`。
   - `tunnel_settings`：单行工作区配置表（`id INTEGER PRIMARY KEY CHECK (id = 1)`），见 8.2 节。
   - `tunnel_proxies`：`id TEXT PRIMARY KEY`、`name TEXT NOT NULL`、`outlet_site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE RESTRICT`、`listen_host TEXT NOT NULL`、`listen_port INTEGER NOT NULL`、`auto_start INTEGER NOT NULL DEFAULT 0`、`connect_timeout_ms INTEGER NOT NULL`、`idle_timeout_ms INTEGER NOT NULL`、`max_concurrent_streams INTEGER NOT NULL`、`created_at DATETIME NOT NULL`、`updated_at DATETIME NOT NULL`。

### 8.2 工作区 `tunnel_settings` 显式字段与取值范围

表 8-1 工作区隧道全局配置默认值与校验范围（仅面向用户界面提供默认值，内部 API 显式传递完整结构）：

| 字段名 | 类型 | 默认值 | 合法范围 | 说明 |
| --- | --- | --- | --- | --- |
| `default_connect_timeout_ms` | `int` | `15000` | `1000..120000` | 远端 TCP 拨号默认超时 |
| `default_idle_timeout_ms` | `int` | `300000` | `10000..3600000` | 隧道流默认空闲回收超时 |
| `max_hop_depth` | `int` | `4` | `1..8` | 站点多跳链最大跳数 |
| `global_max_streams` | `int` | `512` | `16..4096` | 进程级隧道流总上限 |
| `auto_upgrade_site_proxy` | `bool` | `true` | `true / false` | 经站点代理拨号时是否自动确保上游处于持久会话模式 |
| `drain_timeout_ms` | `int` | `30000` | `1000..120000` | 站点策略或路由变更时旧流排空超时 |

### 8.3 Store 引用检查与删除保护

在 `store.DeleteSite` 执行 SQL 删除前，显式查询 `sites.proxy_site_id = ?` 与 `tunnel_proxies.outlet_site_id = ?`。若存在引用记录，返回携带引用对象 ID 与名称列表的结构化错误 `ErrSiteInUseAsProxy`，供 WebAPI 统一映射为 HTTP `409 site_in_use_as_proxy`，前端在删除确认弹窗中直接展示关联站点与本地监听器列表。

### 8.4 WebAPI 扩展、OPSEC 门禁与错误映射

1. **站点接口字段扩展**（`POST/PUT /api/sites`、`GET /api/sites/{id}`、`POST /api/sites/test`）：
   - 请求与响应新增 `proxy_site_id`（与 `proxy_url` 互斥）、只读推导字段 `proxy_mode`（`direct` / `external_proxy` / `site_proxy`）、`proxy_chain_depth` 与 `proxy_chain_ids`。
   - 草稿连通测试（`POST /api/sites/test`）显式接收 `allow_hop_upgrade: bool`；当目标走站点代理且任一上游站点尚未连接且 `allow_hop_upgrade = false` 时，直接返回 `409 tunnel_hop_upgrade_required`（包含需自动建立会话的上游站点 ID 列表），由前端弹窗确认后再显式携带 `allow_hop_upgrade = true` 重试。
2. **生成器与轮换接口 `.NET` 版本字段扩展**：
   - `POST /api/script/generate`、`POST /api/script/preview`、`POST /api/sites/{id}/rotate-key` 与 `GET /api/generator/history` 请求体新增可选 `dotnet_options: { target_version: "net35" | "net45" | "net8" }`。
   - 生成与预览响应同时返回只读元信息 `target_tier`（`java5_baseline` / `jdk8_modern` / `net35_baseline` / `net45_iis_ws` / `net8_modern` / `node_modern` / `php_openssl` / `stateless_fallback`）与 `preferred_cipher_suite`（`0x01`..`0x04`）。
   - 非法组合（如 `iis-ashx`/`iis-aspx`/`iis-asmx` 传入 `net8`，或 `aspnet-core` 传入 `net45`）统一返回 `400 invalid_input`。
3. **新增隧道路由（全部登记至 `internal/webapi/guardrails_test.go` 与 `internal/opsec/opsec.go`）**：

表 8-2 新增隧道与本地代理 WebAPI 路由清单：

| HTTP 方法与路径 | 用途 | OPSEC 门禁 | 审计记录 |
| --- | --- | --- | --- |
| `GET /api/tunnel/settings` | 读取工作区隧道全局配置 | 放行 | 否 |
| `PUT /api/tunnel/settings` | 更新工作区隧道全局配置 | 受控检查 | 是 |
| `GET /api/sites/{id}/tunnel-policy` | 查询站点隧道目标策略 | 放行 | 否 |
| `PUT /api/sites/{id}/tunnel-policy` | 更新站点策略并推送 `POLICY_SYNC` | 受控检查 | 是 |
| `DELETE /api/sites/{id}/tunnel-policy` | 重置站点策略为默认 `allow_all` | 受控检查 | 是（固定记录） |
| `GET /api/tunnel-proxies` | 列出本机回环代理配置与运行态 | 放行 | 否 |
| `POST /api/tunnel-proxies` | 创建本机回环代理配置 | 受控检查 | 是 |
| `PUT /api/tunnel-proxies/{id}` | 更新代理配置（运行时触发连接清理） | 受控检查 | 是 |
| `DELETE /api/tunnel-proxies/{id}` | 停止并删除代理配置 | 受控检查 | 是 |
| `POST /api/tunnel-proxies/{id}/start` | 启动本机回环监听器 | 受控检查 | 是 |
| `POST /api/tunnel-proxies/{id}/stop` | 停止监听器并回收全部活跃隧道流 | 受控检查 | 是 |
| `GET /api/tunnel/metrics` | 读取内存实时观测快照（按站点/监听器聚合） | 放行 | 否 |

4. **WebAPI 错误码映射**：
   - `400 invalid_input`：非法 `dotnet_options`、同时指定 `proxy_url` 与 `proxy_site_id`、非法 `listen_host`、策略 CIDR/规则格式错误、环路或深度超限。
   - `403 opsec_blocked`：OPSEC 策略拦截会话升级或本地代理启停。
   - `409 site_in_use_as_proxy`：尝试删除仍被下游站点或本地代理引用的站点。
   - `409 tunnel_hop_upgrade_required`：草稿测试需要升级上游站点但 `allow_hop_upgrade = false`。
   - `409 tunnel_proxy_listen_conflict`：回环监听端口被占用。

### 8.5 MCP 权限边界与工具扩展

`internal/mcpserver` 保持现有 **42 个工具与 14 个权限作用域不变**，不新增独立隧道管理工具，避免扩大模型工具面：

- `create_site` 与 `update_site` 参数新增 `proxy_site_id`（与 `proxy_url` 互斥）。由于该两个工具原有 `RequiredScope` 为空，本次在执行层新增强制链式权限校验：解析目标 `proxy_site_id` 完整上游链路，对链路中每一跳站点依次核验当前 MCP Token 在 `mcp_site_permissions` 中具备该站点访问权限；任一跳未授权立即拒绝并返回 `403 mcp_proxy_site_unauthorized`。
- `download_script` 参数新增可选 `dotnet_options`（`target_version`），复用与 WebAPI 一致的后端校验逻辑并返回 `target_tier` 与 `preferred_cipher_suite`。

### 8.6 站点分享与导入（保持 `SiteSharePayload` v1 结构）

`SiteSharePayload` 保持 v1 格式不变，不序列化本地拓扑 ID：

- 导出站点时，若站点配置了 `proxy_site_id`，将导出体中的 `proxy_site_id` 留空，并在只读元信息标记 `has_site_proxy: true`，提示接收方导入后按本地站点拓扑重新绑定上游代理。
- 覆盖导入现有站点时，若被覆盖站点原本绑定了 `proxy_site_id` 且导入包为直连或外部代理，预览阶段返回 `clears_site_proxy: true`，执行完成后在导入结果返回 `site_proxy_cleared: true`。

### 8.7 审计日志与内存实时观测

- 所有隧道策略变更（含 `DELETE /api/sites/{id}/tunnel-policy`）、本地代理配置增删改启停、站点 `proxy_site_id` 变更及多跳会话自动建立均写入统一审计表，遵循全可见明文原则记录完整目标主机、端口、监听器地址与错误码。
- `internal/comm/tunnel` 与 `internal/tunnelproxy` 维护零锁竞争原子计数器（`atomic.Int64`），记录按站点与监听器维度的：活跃流数、累计拨号成功/失败数、上下行明文字节数、首包延迟直方图（p50/p95）、协商套件（`0x01`..`0x04`）与当前承载载体类型，供 `GET /api/tunnel/metrics` 与前端状态面板实时展示。

---

## 9. 前端实现（TypeScript、i18n 分块与工作区视图）

### 9.1 类型定义与 `i18n` 按语言拆块（满足 500 KB 分包守卫）

`frontend/scripts/check-chunk-size.mjs` 强制所有构建产物 JS chunk 体积 `<= 500,000 B`，而当前合并的 `i18n-*.js` 已达 `480,706 B`。为容纳隧道代理、多跳拓扑与 `.NET` 版本选择器文案并保留长期余量，按以下方案拆分：

1. 将 `frontend/src/lib/i18n.tsx` 拆分为 `frontend/src/lib/i18n/en.ts`、`frontend/src/lib/i18n/zh.ts` 与轻量入口 `frontend/src/lib/i18n.tsx`，并在 `frontend/vite.config.ts` 的 `build.rollupOptions.output.manualChunks` 中配置 `i18n-en` 与 `i18n-zh` 两个独立 chunk，确保单语言 chunk 体积稳定控制在 `280,000 B` 以下。
2. 在 `frontend/src/types.ts` 中新增强类型定义：`DotNetTargetVersion = 'net35' | 'net45' | 'net8'`、`DotNetGenOptions`、`SiteProxyMode = 'direct' | 'external_proxy' | 'site_proxy'`、`SiteTunnelPolicy`、`TunnelSettings`、`TunnelProxyConfig` 与 `TunnelMetricsSnapshot`。

### 9.2 站点代理选择器（`SiteProxyField.tsx` 与 `siteProxy.ts`）

- 新增 `frontend/src/lib/siteProxy.ts` 处理前端候选上游站点过滤（自动排除自身、后代站点、不支持会话的 PHP/ASP 站点以及会超过 `max_hop_depth` 的链）与链式路径预览计算。
- 新增 `frontend/src/components/SiteProxyField.tsx`，显式提供三态模式切换（`direct` / `external_proxy` / `site_proxy`）：选择 `site_proxy` 时展示可选上游站点下拉列表、当前链跳数与各跳协商层级/密码套件徽章（如 `JDK 8+ · AES-GCM`、`.NET 8 · AES-GCM`）。

### 9.3 生成器 `.NET` 版本选择与草稿测试确认

- **`.NET` 版本选择器**：在高级生成器面板中针对 `.NET` 运行时新增 `dotnet-target-version-select` 下拉框，依据所选框架自动联动合法选项与默认值：
  - `aspnet-core`：默认 `net8`（可选 `net35` 兼容；禁用 `net45`）。
  - `iis-ashx`：默认 `net35`（可选 `net45` 启用 IIS WebSocket 全双工；禁用 `net8`）。
  - `iis-aspx` / `iis-asmx`：默认 `net35`（可选 `net45`；禁用 `net8`）。
- **Java JDK 8+ 性能徽章**：当用户选择高级生成器且 `target_jdk >= 8` 时，实时展示 `JDK 8+ 现代连接器（AES-128-GCM / JSR-356 & Servlet 3.1）` 状态标签；选择 `target_jdk = 6` 或基础 JSP/JSPX 时展示 `Java 5 兼容基线（AES-128-CTR-HMAC）`。
- **草稿测试上游升级确认**：点击测试按钮收到 `409 tunnel_hop_upgrade_required` 时，弹出明确列出待升级上游站点名称的确认框，用户确认后以 `allow_hop_upgrade: true` 重新发起测试。

### 9.4 站点列表、检视器与空间守卫约束

- 站点表格与侧边检视器新增代理链路与隧道状态展示；删除站点遇到 `409 site_in_use_as_proxy` 时展示阻塞引用列表与一键跳转按钮。
- 严格遵循 `internal/guardrails/spatial_guardrails_test.go` 与 `cross_layer_guardrails_test.go` 规范：全部间距使用 4pt 网格类（`gap-1`/`gap-2`/`p-4` 等），**禁止在 `<Badge>` 组件上直接挂 `truncate` 或 `overflow-hidden`**（超长文本通过内层 `<span>` 截断或换行包裹）。

### 9.5 工作区 Hub 路由挂载（`TunnelProxiesView.tsx` 与 `SiteTunnelPolicyEditor.tsx`）

- 新增 `frontend/src/components/TunnelProxiesView.tsx`（含本机回环代理监听器管理、实时吞吐/流数观测与工作区 `tunnel_settings` 表单），通过 `React.lazy` + `RouteErrorBoundary` 挂载至工作区顶层路由 `frontend/src/App.tsx` 与 `frontend/src/lib/hubRoute.ts`（路由路径 `/tunnel-proxies`）。
- 单站点窗口 `frontend/src/components/SiteWorkspaceWindow.tsx` 保持按单站点聚焦，仅在其设置标签页内嵌 `frontend/src/components/SiteTunnelPolicyEditor.tsx`（编辑当前站点的 `allow_all`/`allowlist`/`denylist` 规则与并发流配额）。

---

## 10. 性能设计与分级基准验收

### 10.1 热路径零拷贝与 Slab 缓冲生命周期

为消除高频小包与大文件流下的 GC 抖动与二次复制，NNEP/3.0 在控制端与现代连接器统一实施 `[8B CarrierPrefix][9B SessionHeader][Payload (<=64KiB)][16B Tag]` 单一连续切片布局：

| 运行时层级 | 缓冲区池化策略 | 加解密与帧封装路径 | 零拷贝与背压机制 |
| --- | --- | --- | --- |
| Go 控制端 (`internal/comm`) | `sync.Pool` 分级 Slab（`4 KiB` / `16 KiB` / `64 KiB + 33 B`） | `SealInPlace` / `OpenInPlace` 原位操作，单次 `net.Conn.Write` 写出前缀与密文帧 | 64 KiB 写批合并 + 单流信用窗口流控 |
| Java JDK 8+ 现代轨 | `ByteBuffer` 环形对象池（固定上限 256 块） | `Cipher.doFinal(ByteBuffer, ByteBuffer)` 原位 AES-GCM + JSR-356/Servlet 3.1 直接写出 | `Selector` 单线程命令队列 + WebFlux/Netty 写背压 |
| Java 5 兼容基线轨 | `byte[]` 池化分片（`ByteBuffer.wrap` 复用） | SunJCE `AES/CTR/NoPadding` + `ThreadLocal<Mac>` 复用，零 `DirectByteBuffer` 跨堆拷贝 | `Selector` 非阻塞 I/O + 512 KiB/256 KiB 双水位暂停读取 |
| `.NET 8` 现代轨 | `ArrayPool<byte>.Shared` 租借与归还 | `AesGcm.Encrypt/Decrypt(Span<byte>)` 原位操作 + `ValueTask` 纯异步 Socket 与 Pipe | 上下行独立异步泵 + 零 `.GetAwaiter().GetResult()` 阻塞 |
| `.NET 3.5 / 4.5` 基线轨 | `SocketAsyncEventArgs` 固定连续缓冲池 | `AesCryptoServiceProvider`/`RijndaelManaged` ECB 批量 `TransformBlock` CTR + 复用 `HMACSHA256` | 上下行独立触发（消除交叉死锁），`net45` `iis-ashx` 走原生 WebSocket |
| Node.js 16+ | 预分配大块 `Buffer` 切片池（`Buffer.subarray`） | OpenSSL 原生 `aes-128-gcm` + `Buffer[]` 块队列 | `2 ms / 512 KiB` 时间片 + `cork()/uncork()` + 双水位迟滞背压 |

### 10.2 窗口尺寸与 BDP 配置表

表 10-1 不同网络延迟环境下的默认与可调流控参数（单帧有效载荷默认上限 64 KiB）：

| 场景类型 | 典型 RTT | 单流接收窗口 | 单会话聚合背压水位（高 / 低） | 理论单流峰值带宽 |
| --- | --- | --- | --- | --- |
| 局域网 / 回环（B1–B6 基准） | `< 2 ms` | `256 KiB` | `1 MiB / 512 KiB` | `>= 128 MiB/s` |
| 常规公网 / 跨区（默认推荐） | `20~80 ms` | `2 MiB` | `4 MiB / 2 MiB` | `25~100 MiB/s` |
| 高延迟高带宽链路（可配） | `100~200 ms` | `4 MiB` | `8 MiB / 4 MiB` | `20~40 MiB/s` |

### 10.3 分级性能基准套件（B1–B9）

全部基准测试构建为 Go 可复用基准与真实容器集成测试套件（`internal/comm/tunnel/bench_test.go` 与 `e2e/tunnel-bench`），对比基线为 **同环境原始直连 TCP / 直连 uTLS HTTP 吞吐** 以及 **同语言不同运行时层级间的横向对比**：

| 编号 | 测试场景 | 对比基线 | 验收指标（目标值） |
| --- | --- | --- | --- |
| **B1** | 本机单流 256 MiB 吞吐（Go ↔ Node / JDK 8+ / `.NET 8` WebSocket） | 同宿主直连 TCP 吞吐 | 单流吞吐 `>= 120 MiB/s`（不低于直连 TCP 吞吐的 `35%`），内存稳态无持续增长 |
| **B2** | 64 并发流混合读写（32 吞吐流 + 32 小包 RPC 流） | 独立单流延迟基线 | 小包 RPC 流 p95 延迟 `<= 15 ms`，管理流 `StreamID 1..8` p99 延迟 `<= 25 ms`，零断链 |
| **B3** | 二进制 `HTTPDuplex` 长轮询单流吞吐（模拟无 WS/H2 反向代理） | 原始直连 HTTP 分块上传下载 | 吞吐 `>= 45 MiB/s`，端到端往返延迟相比直连 HTTP 增量 `<= 12 ms` |
| **B4** | 2 跳与 4 跳站点代理级联（含 uTLS 嵌套与明文回环入口） | 单跳直连隧道吞吐 | 2 跳保留单跳吞吐 `>= 60%`，4 跳保留 `>= 30%`，4 跳建连首字节 `<= 4 × RTT + 40 ms` |
| **B5** | `100 ms RTT + 0.5% 丢包` 弱网仿真（`netem`）单流持续传输 | `2 MiB` 窗口 BDP 理论值 | 有效吞吐 `>= 8 MiB/s`，单流背压生效期间不触发会话级超时断连 |
| **B6** | 频繁短连接压测（1,000 次连续 SOCKS5/HTTP `CONNECT` 拨号与关闭） | 进程初始内存与 FD 基线 | 100% 成功无 `RESET` 错配；压测后 5 秒内活跃 Goroutine、Socket FD 与 `tunnel.Conn` 归零 |
| **B7** | 弱算力无状态 64B 帧开销验证（PHP 5.3+ / Classic ASP） | 直连 HTTP 请求延迟 | `0x01`/`0x02`（PHP OpenSSL）单次 64 KiB 加解密 `< 1 ms`；`0x04` 4 KiB 报文加解密 `< 15 ms` |
| **B8** | 突发背压与快速 `CloseWrite` 半关闭正确性（大响应慢消费者） | 标准 TCP 半关闭语义 | 严格保序无字节丢失；发送端半关闭后接收端完整读完剩余数据并收到精确 `EOF` |
| **B9** | **Java 与 `.NET` 运行时分级横向对比**（Java 5 基线 vs JDK 8+ 现代；`.NET` `net35` vs `net45` IIS WS vs `net8` 现代） | 同语言低版本基线产物 | JDK 8+（`0x01` + JSR-356/Servlet 3.1）吞吐达到 Java 5（`0x02` + `HTTPDuplex`）的 `>= 2.5x`；`.NET 8` 达到 `net35` 的 `>= 2.5x`；`.NET 4.5` IIS WS 往返延迟较 `net35` 轮询降低 `>= 50%` |

---

## 11. 安全边界与全可见原则

### 11.1 信任与授权边界

表 11-1 隧道与代理链路控制边界：

| 边界域 | 强制执行点 | 防护规则 |
| --- | --- | --- |
| 本机监听暴露面 | `internal/tunnelproxy` | `listen_host` 严格白名单 `127.0.0.1` 与 `::1`，拒绝域名、通配地址与局域网接口；WebAPI 保持既有 loopback Host/Origin 校验 |
| 远端出站目标访问控制 | 远端 `MuxEngine` (`POLICY_SYNC`) + 控制端预检 | `site_tunnel_policies` 双端校验（控制端前置拦截 + 远端内核最终兜底），支持 `allow_all` / `allowlist` / `denylist` 与域名/IP/CIDR/端口规则 |
| MCP 多跳越权防护 | `internal/mcpserver` | `create_site` / `update_site` 沿 `proxy_site_id` 递归检验整条上游链的 `mcp_site_permissions`，任一跳未授权返回 `403 mcp_proxy_site_unauthorized` |
| OPSEC 运行时门禁 | `internal/opsec/opsec.go` | 多跳自动升级、策略修改与本地代理启停统一过 OPSEC 检查与审计 |
| 协议防重放与完整性 | `internal/comm` + 远端核心 | 无状态 64B 帧使用随机 12B Nonce + 时间窗 + `ReplayCache` + 全头 AAD；有状态 25B 帧使用每会话独立派生密钥 + 方向单调 `uint64` 隐式 Nonce + 9B 帧头 AAD |
| 多跳拓扑安全 | `internal/comm/tunnel` + `internal/store` | 静态保存与运行时拨号双阶段环路检测与 `max_hop_depth` 限制；删除被引用站点触发 `ON DELETE RESTRICT` + `409 site_in_use_as_proxy` |

### 11.2 全可见 / 无脱敏原则遵循

严格遵循 `AGENTS.md` 中的 Full-Visibility / No-Redaction Policy（受 `TestNoRedactionOrSecretIsolationGuardrail` 守卫验证）：

- 所有站点 PSK、自定义请求头、外部代理凭据、生成器输出脚本、诊断日志、隧道目标地址与错误详情均以明文存储、日志记录、界面展示及 API/MCP 返回。
- 本方案不引入任何掩码（`***`、`••••`、`type="password"`）、占位符替换（`[REDACTED]`）、凭据黑名单过滤或外部密钥库隔离机制。

---

## 12. 文件级改动清单

### 12.1 协议与核心通信层（`internal/comm`）

| 文件路径 | 改动类型 | 改动内容 |
| --- | --- | --- |
| `internal/comm/envelope/` | 重构 | 升级至 NNEP/3.0（`ProtocolVer = 3`、4 密码套件枚举、`RUNTIME_FLAG_JDK8_PLUS` / `JDK11_PLUS` / `DOTNET_NET8` / `DOTNET_NET45_WS` 常量）、48B 对齐 AAD 帧头 + 16B Tag（64B 无状态最小帧）、`nnep3/...` HKDF 密钥派生、`SealInPlace`/`OpenInPlace` 与 Slab 池，移除 NNEP/2.0 旧帧路径 |
| `internal/comm/bootstrap/` & `internal/comm/handshake/` | 重构 | 升级引导前缀为 `NNBS\x03`，实现 4 套件与运行时分级自动协商、摘要幂等 `transport_stage`，移除 NNEP/2.0 回退探测 |
| `internal/comm/mux/` | 重构 | 实现 25B 有状态会话帧、方向单调 `uint64` 隐式 Nonce（移出时钟偏移校验与会话级 `ReplayCache`）、统一二进制 `ModeStreamOpen` / `RESET` / `MUX_HELLO` / `POLICY_SYNC` |
| `internal/comm/carrier/` | 重构 | 将 `HTTPDuplex` 载体由 NTLV 升级为 `[4B TotalLen][Frames...]` 连续二进制批封装与双向流水线；适配 `net45` IIS WS 与 JDK 8+ JSR-356/Servlet 3.1 |
| `internal/comm/session/` & `internal/comm/tlsfp/` | 修改 | 集成 NNEP/3.0 单一路径、基于 `runtime_flags` 的套件与载体优先级调度，以及 `tunnel.Manager` 自定义 `DialContext` 嵌套 uTLS/HTTP/WS/gRPC 建连 |
| `internal/comm/tunnel/manager.go` | 新增 | `tunnel.Manager`：拓扑快照世代管理、环路/深度校验、单跳 `singleflight` 建连、并发配额与 `POLICY_SYNC` 下发 |
| `internal/comm/tunnel/conn.go` | 新增 | `tunnel.Conn`（实现 `net.Conn` + `CloseWrite`/`CloseRead`）、单流窗口流控、无感缓冲与零拷贝转发 |
| `internal/comm/tunnel/policy.go` | 新增 | 站点隧道策略模型、预编译二进制前缀表序列化与控制端前置匹配器 |
| `internal/comm/tunnel/errors.go` | 新增 | 统一二进制 `RESET` 错误码（`0x0001`..`0x0017`）与结构体错误映射 |

### 12.2 生成器、存储、控制面与本机代理（`internal/*`、`javagen-cli/`）

| 文件路径 | 改动类型 | 改动内容 |
| --- | --- | --- |
| `internal/assets/assets.go` & `variants.go` | 修改 | 嵌入新增分级产物（`NoOneConnector_j8.class`、`NoOneMuxEngine_j8.class`、`ServletStreamBridge_j8.class`、`NoOneConnector_net8.dll`、`NoOneMuxEngine_net8.dll`）与更新 `sources.sha256` |
| `internal/assets/prune.go` & `prune_test.go` | 删除 | 移除 PHP/ASP 运行时 `@mux` 裁剪器（死代码直接从源文件清理） |
| `internal/builder/builder.go`、`contract.go` & `inject.go` | 修改 | 实现 `DotNetOptions{ TargetVersion }` 解析、框架合法性矩阵校验、`net35`/`net45`/`net8` 产物选择以及 `target_jdk >= 8` 的 `_j8.class` 分发 |
| `internal/scriptgen/scriptgen.go`、`types.go` & `javagen.go` | 修改 | 更新 Java/.NET 引导模板支持 NNEP/3.0、`net45` `iis-ashx` `AcceptWebSocketRequest`、`net8` `aspnet-core` 零阻塞路径与内置 JSP/JSPX 原生 AES 套件 |
| `javagen-cli/`（生成器与字节码桥接源） | 修改 | 同步升级至 NNEP/3.0 协议常量，支持 `target_jdk >= 8` 输出 JDK 8+ 现代字节码路径 |
| `internal/store/store.go` | 修改 | 升级 Schema 13、实现非事务 `.schema13.*.bak` 备份回滚、修复 `ensureSitesRuntimeSupportsASP` 34 列+索引+触发器复制、新增 `site_tunnel_policies`/`tunnel_settings`/`tunnel_proxies` 表与引用删除保护 |
| `internal/store/tunnel.go` | 新增 | 隧道策略、工作区设置、本机代理配置与 `generator_history.dotnet_options_json` 的 CRUD 实现 |
| `internal/store/database_test.go` | 修改 | 更新 Schema 12 -> 13 自动备份、回滚与 ASP 兼容重建的集成测试 |
| `internal/tunnelproxy/manager.go` | 新增 | 本机回环代理生命周期管理、仅允许 `127.0.0.1`/`::1` 校验、配置变更/停止/世代失效时的强制连接池与活跃流回收 |
| `internal/tunnelproxy/socks5.go` | 新增 | 严格遵循 RFC 1928 的单端口 SOCKS5 处理器与错误码映射 |
| `internal/tunnelproxy/httpproxy.go` | 新增 | HTTP `CONNECT`、明文绝对 URI 流式转发与 `ws://` `101 Upgrade` 双向中继 |
| `internal/opsec/opsec.go` | 修改 | 注册隧道策略变更、自动会话升级与本机代理启停的 OPSEC 规则与审计点 |
| `internal/app/app.go` | 修改 | 装配 `tunnel.Manager` 与 `tunnelproxy.Manager`，接入应用启动（按 `auto_start` 启动监听器）与优雅关闭清理 |
| `internal/webapi/routes.go`、`webapi.go`、`generator_history.go`、`site_share.go` & `tunnel.go` | 修改/新增 | 注册表 8-2 全部新路由、站点 `proxy_site_id` / `allow_hop_upgrade`、生成器 `dotnet_options` 与分享导入标记 |
| `internal/webapi/guardrails_test.go` | 修改 | 同步登记所有新增 WebAPI 路由与方法，维持路由覆盖率守卫 |
| `internal/mcpserver/tools.go` & `mcpserver.go` | 修改 | 扩展 `create_site`/`update_site`（`proxy_site_id` + 上游链 `mcp_site_permissions` 校验）与 `download_script`（`dotnet_options`），维持 42 工具 / 14 作用域 |
| `internal/guardrails/arch_test.go` | 修改 | 更新多语言核心连接器（含 `_j8.class`、`_net8.dll`）体积上限校验与 NNEP/3.0 产物清单 |

### 12.3 多语言连接器、引擎与宿主 Bridge（`connectors/`、`javagen-cli/`、`scripts/`）

| 文件路径 | 改动类型 | 改动内容 |
| --- | --- | --- |
| `connectors/java/NoOneConnector.java` | 重构 | Java 5 兼容基线（`-source 1.5 -target 1.5`），移除手写 ChaCha20 与重复内置 API，改用 SunJCE `0x02` 与 NNEP/3.0 帧 |
| `connectors/java/NoOneConnector_j8.java` | 新增 | JDK 8+ 现代连接器（`--release 8`），原生 `AES/GCM/NoPadding`（`0x01`）与 `ByteBuffer` 原位加解密 |
| `connectors/java/mux/NoOneMuxEngine.java` | 重构 | Java 5 NIO `Selector` 单线程命令队列、按需 DNS 池、25B 帧、二进制 `ModeStreamOpen`/`POLICY_SYNC`/`RESET` 与管理流槽位预留 |
| `connectors/java/mux/NoOneMuxEngine_j8.java` | 新增 | JDK 8+ 现代多路复用引擎（AES-GCM 原位加解密 + 池化 `ByteBuffer`） |
| `javagen-cli/src/main/java/com/noone/javagen/bridge/NoOneServletStreamBridge.java`（及 `_j8` / Jakarta 导出） | 重构/新增 | Java 6 兼容 Servlet Bridge 升级 gRPC H2 与二进制 `HTTPDuplex`；JDK 8+ / Jakarta 变体新增 JSR-356 WebSocket 与 Servlet 3.1+ `HttpUpgradeHandler` 全双工升级及自动回落 |
| `javagen-cli/src/main/java/com/noone/javagen/bridge/NoOneWebFluxStreamBridge.java` | 重构 | 移除每帧线程池分配，改为非阻塞队列 + `FluxSink.onRequest` 背压 |
| `javagen-cli/src/main/java/com/noone/javagen/bridge/NoOneNettyStreamBridge.java` | 重构 | 接入 `Channel.isWritable()` 背压与环形分片缓冲 |
| `connectors/dotnet/NoOneConnector.cs` & `NoOneConnectorModern.csproj` | 重构/新增 | `net35` 改用 `AesCryptoServiceProvider`/`RijndaelManaged` ECB 批量 CTR + `HMACSHA256`（`0x02`）；新增 `net8.0` 工程采用 `AesGcm`（`0x01`）+ `Span<byte>` |
| `connectors/dotnet/mux/NoOneMuxEngine.cs` & `NoOneMuxEngineModern.csproj` | 重构/新增 | 上下行独立驱动消除交叉死锁；新增 `net8.0` 现代引擎（`ValueTask` 异步 Socket + `ArrayPool<byte>`） |
| `connectors/dotnet/mux/NoOneAshxStreamBridge.cs` & `connectors/dotnet/bridge/DotNetCoreStreamBridge.cs` | 重构 | `NoOneAshxStreamBridge` 接入 `net45` IIS `AspNetWebSocketContext`；`DotNetCoreStreamBridge` 改写为纯异步无 `.GetAwaiter().GetResult()` |
| `connectors/node/NoOneConnector.js` & `connectors/node/mux/node_mux_ext.js` | 重构 | 同步在 `ALLOWED_MODS` 与 `requireAllowed` 放行 `'crypto'`/`'net'`/`'dns'`；改用 OpenSSL `0x01`、`Buffer[]` 队列、`cork/uncork` 发送泵与双水位迟滞背压 |
| `connectors/php/NoOneConnector.php` & `connectors/asp/NoOneConnector.asp` | 重构 | 升级 NNEP/3.0 64B 无状态帧与 `0x01`/`0x02`/`0x04` 套件；直接删除遗留 `@mux:begin ... @mux:end` 死代码 |
| `scripts/build-assets.sh` | 修改 | 扩展多轨 Java（Java 5 + JDK 8+）与 `.NET`（`net35` + `net8.0` 本机/Docker 双路径）构建并刷新 `sources.sha256` |

### 12.4 前端、构建配置与 CI 工作流

| 文件路径 | 改动类型 | 改动内容 |
| --- | --- | --- |
| `frontend/src/lib/i18n.tsx`、`frontend/src/lib/i18n/{en.ts,zh.ts}` & `frontend/vite.config.ts` | 重构/修改 | 拆分中英文文案为独立 chunk，确保全量 JS chunk 体积显著低于 500,000 B |
| `frontend/src/types.ts` | 修改 | 补充站点代理、`.NET` 版本选项、隧道策略、本地监听器与实时指标类型 |
| `frontend/src/lib/{siteProxy.ts,hubRoute.ts}` | 新增/修改 | 站点代理候选过滤与链计算；在工作区 Hub 路由表登记 `/tunnel-proxies` |
| `frontend/src/components/{SiteProxyField.tsx,SiteTunnelPolicyEditor.tsx}` | 新增 | 三态代理选择器与单站点策略编辑器 |
| `frontend/src/components/{TunnelProxiesView.tsx,SiteWorkspaceWindow.tsx}` & `frontend/src/App.tsx` | 新增/修改 | 在 `App.tsx` 通过 `React.lazy` + `RouteErrorBoundary` 挂载 `TunnelProxiesView`；在 `SiteWorkspaceWindow` 嵌入策略编辑标签页 |
| `frontend/src/components/GeneratorView.tsx`（及 `SitesView.tsx` / `SiteConfigModal.tsx` 等关联视图） | 修改 | 新增 `dotnet-target-version-select`、JDK 8+ 性能徽章、草稿测试 `allow_hop_upgrade` 确认弹窗与 `409 site_in_use_as_proxy` 阻塞提示 |
| `e2e/playwright.headless.config.ts` & `e2e/specs/tunnel-proxy.spec.ts` | 修改/新增 | 新增隧道代理、站点多跳配置与 `.NET` 版本选择器端到端用例并登记配置 |
| `.github/workflows/test.yml` & `.github/workflows/interop-lab.yml` | 修改 | 登记新 Playwright spec（满足 `e2e_guardrails_test.go`）与多语言分级互联矩阵 |

### 12.5 测试、基准与落地后文档归档

| 文件路径 | 改动类型 | 改动内容 |
| --- | --- | --- |
| `internal/comm/*_test.go`、`internal/comm/tunnel/*_test.go`、`internal/tunnelproxy/*_test.go` | 新增/修改 | NNEP/3.0 协议、4 密码套件、分级引擎、多跳代理、本地 SOCKS5/HTTP/WS 监听器集成测试与 B1–B9 基准套件 |
| `docs/subsystems/tunnel-proxy.md`（Phase 5 创建） | 新增 | 全部实施验收完成后沉淀为正式子系统文档并登记至子系统索引 |
| `docs/archive/tunnel-proxy-plan.md`（Phase 5 归档） | 迁移 | 实施完成后将本设计方案归档至 `docs/archive/` |

---

## 13. 测试与验收

### 13.1 纯 NNEP/3.0 集成测试矩阵（禁用 Mock，真实运行时验证）

| 验证维度 | 覆盖用例 | 预期结果 |
| --- | --- | --- |
| **NNEP/3.0 协议与 4 密码套件** | 跨 Go / Java 5 / JDK 8+ / `.NET` `net35` / `.NET` `net45` / `.NET 8` / Node 16+ / PHP 7.1+ / PHP 5.3 / Classic ASP 的 64B 无状态帧与 25B 有状态帧互操作测试 | 全部平台握手、加解密、AAD 完整性校验通过；篡改帧头任意字节均拒绝 |
| **有状态隐式 Nonce 与时钟抗偏移** | 在模拟远端系统时钟快/慢 `+/- 1 小时` 的条件下，经长连接执行连续 RPC 与 100 MiB 隧道传输 | 无时钟偏移误判，零断链；单调计数防重放生效 |
| **二进制控制帧与管理流隔离** | 占满 120 条数据流后，继续打开第 121 条数据流与第 1..8 条管理流；在线下发 `POLICY_SYNC` | 第 121 条数据流收到 `RESET(0x000E)`，共享会话不断开；管理流正常响应；策略秒级生效且不中断已有合法流 |
| **Java 双轨分级矩阵** | 真实容器测试 Tomcat 7（JDK 6 + Java 5 产物）、Tomcat 9/10（JDK 8/17 + `_j8` 产物）、Spring WebFlux 与 Netty | JDK 8+ 自动协商 `0x01` + JSR-356/Servlet 3.1；Servlet 2.5/3.0 无 Upgrade API 时自动回落二进制 `HTTPDuplex`；`Selector` 跨线程高并发压测无 `CancelledKeyException` 与死锁 |
| **`.NET` 三级版本矩阵** | 真实容器测试 Mono/`net35`、Windows IIS `iis-ashx`（`net35` vs `net45` WS）与 ASP.NET Core 8（`net8` vs `net35`） | `net45` `iis-ashx` 成功升级 WebSocket 全双工；`net8` 零同步阻塞通过高并发压测；非法框架与版本组合均返回 `400 invalid_input` |
| **多跳站点代理与草稿测试** | 1 跳 / 2 跳 / 4 跳站点代理执行文件管理、命令执行、数据库与嵌套 TLS 站点连接；构造环路与 5 跳超限配置 | 合法链全链路畅通，单跳断开精准清理下游；环路与超限返回 `400`；草稿测试未传 `allow_hop_upgrade` 时返回 `409` |
| **本机回环代理与连接清理** | 经同一回环端口并发运行 SOCKS5、HTTP `CONNECT`、明文 HTTP 流式转发与明文 `ws://` `101 Upgrade`；运行态切换出口站点与停止监听器 | 全部协议正确转发；停止或切换出口站点后旧 `upstreamTransport` 与活跃 `tunnel.Conn` 立即关闭，无泄漏、无跨出口串线 |
| **SQLite 迁移、MCP 与 OPSEC** | Schema 12 生产样本数据库升级至 13（含故障注入回滚验证与 ASP 运行时重建）；MCP 越权多跳创建测试；删除被引用站点测试 | 升级成功且保留全部 34 列与索引触发器；故障自动从 `.schema13.*.bak` 恢复；MCP 越权返回 `403 mcp_proxy_site_unauthorized`；删除被引用站点返回 `409 site_in_use_as_proxy` |
| **前端与端到端浏览器验证** | 真实桌面/无头浏览器运行 `e2e/specs/tunnel-proxy.spec.ts`：配置 `.NET` 版本、选择 JDK 8+、配置站点代理链、启停本机回环监听器、查看实时指标与 chunk 体积检查 | 控制台无报错，界面交互与接口状态一致，全部 JS chunk `< 500,000 B` |

### 13.2 必备验证命令

```bash
# 1. 重建全套多语言连接器与 Bridge 资产，及 JavaGen CLI
just build-assets
just test-javagen && ./scripts/build-javagen.sh build/javagen

# 2. 运行全量快速守卫、Go 单测/集成测试、i18n 检查、TypeScript 类型检查与前端构建（含 500 KB chunk 守卫）
just check

# 3. 运行隧道与本机代理专项集成测试及 B1–B9 性能基准
go test -v -race ./internal/comm/... ./internal/tunnelproxy/... ./internal/store/... ./internal/mcpserver/... ./internal/webapi/...
go test -bench=BenchmarkTunnel -benchmem ./internal/comm/tunnel/...

# 4. 运行 Playwright 前端端到端验证
cd frontend && npx playwright test ../e2e/specs/tunnel-proxy.spec.ts --config=../e2e/playwright.headless.config.ts
```

---

## 14. 实施阶段

### Phase 0：协议底座与多语言密码套件切换（NNEP/3.0）
- 完成 `internal/comm` NNEP/3.0 协议、4 密码套件、`SealInPlace`/`OpenInPlace` Slab 缓冲、64B 无状态帧、25B 有状态帧、方向隐式 Nonce、二进制 `HTTPDuplex`、`MUX_HELLO`、`POLICY_SYNC` 与二进制 `RESET` 重构，直接移除旧 NNEP/2.0 协议分支。
- 升级 Java 5 / `.NET` `net35` / Node / PHP / Classic ASP 核心连接器至 NNEP/3.0，删除 PHP/ASP `@mux` 死代码与 `internal/assets/prune.go`。
- 验收：全语言基础连通、无状态/有状态帧互操作与 `+/- 1h` 时钟偏移测试通过。

### Phase 1：Java JDK 8+ 与 `.NET` 三级产物、构建链路与生成器集成
- 实现 `NoOneConnector_j8.class`、`NoOneMuxEngine_j8.class`、`ServletStreamBridge_j8.class`、WebFlux/Netty 背压重写，以及 `.NET` `net8.0` 现代连接器/引擎、无阻塞 `DotNetCoreStreamBridge` 和 `net45` `iis-ashx` WebSocket 升级。
- 扩展 `scripts/build-assets.sh`、`internal/assets`、`internal/builder`、`internal/scriptgen`、`javagen-cli` 与 `arch_test.go`。
- 验收：`just build-assets`、`just test-javagen` 与 B9 同语言跨层级基准对比达标。

### Phase 2：控制端隧道管理器与站点多跳代理
- 实现 `internal/comm/tunnel`（拓扑快照、并发流控、策略预编译、错误映射）与 `internal/comm/session` / `internal/comm/tlsfp` 多跳嵌套拨号。
- 完成 SQLite Schema 13 非事务备份迁移、`ensureSitesRuntimeSupportsASP` 34 列修复、`store.DeleteSite` 引用保护。
- 验收：1/2/4 跳嵌套代理集成测试、环路拦截测试与 Schema 12 -> 13 迁移及回滚测试通过。

### Phase 3：本机回环监听器、WebAPI、MCP 与 OPSEC
- 实现 `internal/tunnelproxy`（单端口 SOCKS5 / HTTP `CONNECT` / 流式绝对 URI / `ws://` `101 Upgrade` 及强制连接清理）。
- 实现全部新增 WebAPI 路由、OPSEC 门禁、审计日志、内存观测快照、MCP 多跳权限校验与站点分享标记；更新 `internal/webapi/guardrails_test.go`。
- 验收：本机代理全协议集成测试、MCP 越权测试、B1–B8 性能基准测试全部通过。

### Phase 4：前端重构、`i18n` 拆块与 E2E 验证
- 拆分 `frontend/src/lib/i18n/{en.ts,zh.ts}` 并在 `vite.config.ts` 配置分块。
- 实现 `SiteProxyField`、生成器 `.NET` 版本选择器与 JDK 8+ 徽章、`SiteTunnelPolicyEditor`、`TunnelProxiesView`（挂载至 `App.tsx` + `frontend/src/lib/hubRoute.ts`）及 `409` 交互弹窗。
- 编写并执行 `e2e/specs/tunnel-proxy.spec.ts`，登记至 CI 工作流。
- 验收：`just check` 与 Playwright 真实浏览器端到端验证全部通过。

### Phase 5：文档沉淀与归档
- 新增正式文档 `docs/subsystems/tunnel-proxy.md` 并更新子系统目录索引。
- 将本设计方案归档至 `docs/archive/tunnel-proxy-plan.md`，确保 `TestDocs` / `TestPlanDocs` / `TestArchiveDocs` / `TestSubsystemsIndex` 全量通过。

---

## 15. 风险、前提与处理

### 前提条件
- **全量重建与重新部署**：NNEP/3.0 移除了与旧版 NNEP/2.0 端点的线级兼容，升级控制端后所有目标站点需使用新版生成器重新生成并部署连接器端点。
- **构建环境要求**：离线构建全套多语言产物需具备 JDK 8（生成 Java 5 兼容基线字节码）、JDK 8+ 现代编译器（`--release 8`）与 `.NET 8 SDK`（本机或 Docker `mcr.microsoft.com/dotnet/sdk:8.0-alpine`）。

### 主要风险与缓解措施

| 风险项 | 现象与影响 | 缓解与处理措施 |
| --- | --- | --- |
| 旧版 Servlet 2.5/3.0 容器缺失 WebSocket/Upgrade API | JDK 8+ 宿主上 `ServletStreamBridge_j8` 尝试调用 JSR-356 或 `Servlet 3.1 Upgrade` 失败 | 启动阶段通过反射探测 API 可用性，缺失时自动平滑回落至二进制流水线 `HTTPDuplex`，保持功能与稳定吞吐 |
| IIS 宿主误选 `.NET 8` 产物 | 传统 IIS `ashx/aspx/asmx` 仅运行于 .NET Framework CLR，加载 `net8.0` DLL 会触发运行时异常 | 后端 `internal/builder` 与前端生成器双端强校验，`iis-*` 框架拒绝 `net8` 并返回 `400 invalid_input` |
| Java 5 宿主突发大量不可达域名 DNS 查询 | 阻塞式 `InetAddress.getAllByName` 积压导致内存或线程失控 | DNS 线程池硬上限 8 线程 + 有界任务队列，队满直接向该流返回 `RESET(0x000F)`（`tunnel_resource_exhausted`），IP 字面量绕过 DNS 池 |
| 多跳站点代理级联叠加延迟与带宽衰减 | 3~4 跳链路下外层嵌套加密与多次 RTT 导致首字节延迟升高 | 默认 `max_hop_depth = 4`，上游站点复用单一长连接会话避免重复握手，配合 2 MiB 流窗口与 64 KiB 写批合并控制衰减 |
| 本机回环代理无认证被本机其他进程访问 | 本机同宿主机进程可经 `127.0.0.1` / `::1` 复用已启动监听器 | `listen_host` 强制限定回环地址、`auto_start` 默认关闭、接入 OPSEC 启动门禁，并由目标站点 `site_tunnel_policies` 控制出站目标白名单 |
| 大型前端文案增量触发 500 KB chunk 守卫失败 | 未拆分的 `i18n` bundle 超过 `check-chunk-size.mjs` 上限导致构建中断 | Phase 4 优先拆分 `i18n/en.ts` 与 `i18n/zh.ts` 独立 chunk，释放约 220 KB 体积余量 |

---

## 16. 参考来源

- 协议与通信核心：[internal/comm/](../../internal/comm/)
- 多语言连接器与桥接资产：[connectors/](../../connectors/)、[internal/assets/](../../internal/assets/)、[scripts/build-assets.sh](../../scripts/build-assets.sh)
- 脚本与字节码生成器：[internal/builder/](../../internal/builder/)、[internal/scriptgen/](../../internal/scriptgen/)、[javagen-cli/](../../javagen-cli/)
- 存储与数据库管理规范：[internal/store/store.go](../../internal/store/store.go)、[internal/store/database_test.go](../../internal/store/database_test.go)、[docs/subsystems/database-manager.md](../subsystems/database-manager.md)
- WebAPI、MCP 与 OPSEC 守卫：[internal/webapi/](../../internal/webapi/)、[internal/mcpserver/](../../internal/mcpserver/)、[internal/opsec/opsec.go](../../internal/opsec/opsec.go)
- 工程守卫与打包规范：[internal/guardrails/](../../internal/guardrails/)、[frontend/scripts/check-chunk-size.mjs](../../frontend/scripts/check-chunk-size.mjs)、[docs/subsystems/packaging-lab.md](../subsystems/packaging-lab.md)
- 前端应用与 E2E 配置：[frontend/src/App.tsx](../../frontend/src/App.tsx)、[frontend/src/lib/hubRoute.ts](../../frontend/src/lib/hubRoute.ts)、[frontend/vite.config.ts](../../frontend/vite.config.ts)、[e2e/playwright.headless.config.ts](../../e2e/playwright.headless.config.ts)

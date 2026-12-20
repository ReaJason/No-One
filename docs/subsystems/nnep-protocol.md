# NNEP/2.0 协议与传输

NNEP/2.0 定义控制面与五语言连接器之间的认证加密信封、多维 NTLV 载荷、能力协商、插件调用和 EnvelopeMux 流复用。所有默认连接器以 `unary_http` 工作，持久流仅在用户显式升级后建立。HTTP 门控、载体与 Fallback 规则见 [HTTP 流量模板](traffic-profile.md)。

## 职责与事实源

| 组件 | 职责 | 源码入口 |
| --- | --- | --- |
| 密钥与帧 | 以 `SiteBaseID` 和 PSK 派生方向隔离密钥；编解码 56 字节帧头；执行 Encrypt-then-MAC 与时间窗校验 | [`crypto.go`](../../internal/comm/envelope/crypto.go)、[`frame.go`](../../internal/comm/envelope/frame.go) |
| 防重放 | 无状态 Nonce 环形缓存与持久流严格递增序号 | [`replay.go`](../../internal/comm/envelope/replay.go) |
| 连接器引导 | 解析 24 字节质询、从嵌入事实源准备核心载荷、Gzip、Java 随机类名、1 至 64 分片下发、内联执行与业务帧单次重发；支持 Unary HTTP 与纯 WebSocket 二进制帧引导 | [`bootstrap.go`](../../internal/comm/bootstrap/bootstrap.go)、[`http_unary.go`](../../internal/comm/carrier/http_unary.go)、[`ws_unary.go`](../../internal/comm/carrier/ws_unary.go) |
| NTLV | 八种标签的确定性递归编解码、类型化访问器与兼容转换，限制嵌套深度、元素数量和声明长度 | [`codec.go`](../../internal/comm/ntlv/codec.go)、[`accessors.go`](../../internal/comm/ntlv/accessors.go)、[`compat.go`](../../internal/comm/ntlv/compat.go)、[`vectors.go`](../../internal/comm/ntlv/vectors.go) |
| 能力协商 | 编解码运行时、缓存介质、流传输候选能力、`stream_staged`、`host_track`、限额和已装载插件 | [`capabilities.go`](../../internal/comm/handshake/capabilities.go) |
| 传输载体 | Unary HTTP、WebSocket、gRPC Stream、HTTPDuplex；支持 `http://`、`https://`、`ws://`、`wss://` Endpoint URL 协议映射，应用代理、TLS 和自定义连接参数；分类 URL 池由 [`endpoint_routes.go`](../../internal/comm/carrier/endpoint_routes.go) 按请求类别选择 | [`carrier`](../../internal/comm/carrier) |
| 出站 TLS/JA3 指纹与随机浏览器 UA | 基于 `refraction-networking/utls` 的出站 `https://`/`wss://` ClientHello 模拟（默认随机主流浏览器）、5 段自定义 JA3 解析与构造、ALPN `h2`/`http/1.1` 协商、SOCKS5/HTTP `CONNECT` 隧道代理及同家族随机浏览器 `User-Agent` 注入 | [`tlsfp.go`](../../internal/comm/tlsfp/tlsfp.go)、[`ja3.go`](../../internal/comm/tlsfp/ja3.go)、[`transport.go`](../../internal/comm/tlsfp/transport.go)、[`useragent.go`](../../internal/comm/tlsfp/useragent.go) |
| 会话与插件客户端 | 握手预热、声明式 API、按实例 LRU 缓存插件（`InstanceCache`）、显式传输升降级和站点吊销 | [`manager.go`](../../internal/comm/session/manager.go)、[`instance_cache.go`](../../internal/comm/session/instance_cache.go)、[`plugin_client.go`](../../internal/comm/session/plugin_client.go)、[`plugin_consts.go`](../../internal/comm/session/plugin_consts.go) |
| 流复用 | 奇偶 StreamID、信用窗口背压、半关闭和会话清理 | [`session.go`](../../internal/comm/mux/session.go)、[`stream.go`](../../internal/comm/mux/stream.go) |
| 应用业务客户端 | 连接检测与诊断、文件分块传输、命令执行和插件生命周期均通过 `session.EndpointSession` 调用 NNEP/2.0；在会话边界通过 `carrier.NormalizeErrorCode` 将 `*carrier.TransportError` 归一化为标准错误码 | [`app.go`](../../internal/app/app.go)、[`fsmanager.go`](../../internal/fsmanager/fsmanager.go)、[`cmdexec.go`](../../internal/cmdexec/cmdexec.go)、[`errors.go`](../../internal/comm/session/errors.go) |
| HTTP 表示 | 统一 `TrafficProfile` 模型、载体编码和请求匹配，供 Unary HTTP 载体复用 | [`profile.go`](../../internal/comm/traffic/profile.go) |

## 主运行路径与状态流转

### 帧与密钥

每帧由 56 字节头、密文和 16 字节认证标签组成，最小 72 字节，明文上限 1 MiB。头部包含 `Magic`、四位版本（固定 `0x2`）、四位 Mode（`0x0=UnaryRPC`、`0x1=Handshake`、`0x2=StreamOpen`、`0x3=StreamData`、`0x4=StreamWindow`、`0x5=StreamClose`、`0x6=StreamReset`、`0x7=Keepalive`）、Flags（`FlagResponse=0x01`、`FlagFIN=0x02`、`FlagInlinePayload=0x04`、`FlagGzip=0x08`、`FlagError=0x10`、`FlagBootstrap=0x20`、`FlagDuplex=0x40`）、16 字节 `EndpointID`、12 字节 Nonce、16 字节 `TraceID`、`StreamID` 和明文长度。

```text
PRK       = HMAC-SHA256(SiteBaseID, PSK)
Magic     = HMAC-SHA256(PRK, "nnep2/magic\x01")[0:2]
C2EEncKey = HMAC-SHA256(PRK, "nnep2/c2e/enc\x01")
C2EMacKey = HMAC-SHA256(PRK, "nnep2/c2e/mac\x01")
E2CEncKey = HMAC-SHA256(PRK, "nnep2/e2c/enc\x01")
E2CMacKey = HMAC-SHA256(PRK, "nnep2/e2c/mac\x01")
```

未显式指定 `SiteBaseID` 时取 `SHA256("NNEP2-EP" || PSK)[0:12]`。`EndpointID` 由 12 字节 `SiteBaseID` 和 4 字节 `WorkerSubID` 组成。发送方向决定加密和认证密钥，认证覆盖完整帧头及密文。接收端校验帧长、Magic、版本、方向、站点身份、时间窗和 HMAC 后才解密。

无状态帧使用 4 字节 Unix 秒和 8 字节随机 Nonce，时间窗为 ±120 秒；接收端维护 256 槽 Nonce 防重放缓存。持久流使用 4 字节纪元盐和严格递增的 8 字节序号。Classic ASP 使用 `HMAC-SHA256(E2CMacKey, ReqNonce || NowMillisString || Counter)` 构造响应 Nonce 的随机部分。

### 连接器按需引导

生成脚本和 Java 容器适配器仅包含认证引导加载器。引导加载器先匹配 `TrafficProfile` 门控并提取载体，再校验标准 NNEP/2.0 信封的方向、版本、站点、时间窗、HMAC 和 256 槽 Nonce 防重放，随后才处理连接器装载或返回质询。已装载连接器的普通业务帧直接交给核心处理，引导层不重复消费 Nonce。

未装载连接器时，端点返回 `FlagChallenge`（`FlagResponse | FlagBootstrap | FlagError`，`0x31`）的 24 字节 `NNBS\x01` 质询，包含 `RuntimeCode`（`1=Java`、`2=.NET`、`3=Node.js`、`4=PHP`、`5=Classic ASP`）、`StubCaps` 位掩码（`0x01=CapPersistMemory`、`0x02=CapPersistEncryptedTemp`、`0x04=CapGzipAccepted`）、保留字节 `0x00`、`RuntimeFlags`（4 字节）、`MaxChunkBytes`（4 字节，上限 `262144`）和 `StubBootID`（8 字节）。控制面对于 `http://`/`https://` 站点由 `UnaryHTTPCarrier.Exchange`、对于 `ws://`/`wss://` 站点由 `UnaryWebSocketCarrier.Exchange` 识别质询并调用 `bootstrap.StageOrInline`，不递归触发第二次引导。`UnaryWebSocketCarrier` 优先通过 `GET Upgrade: websocket` + `X-NNEP-Upgrade` 建立二进制帧信道并在同一条 WebSocket 上完成质询、分片下发与业务帧重发（仅当远端以非 101 拒绝升级时兼容回退至 `UnaryHTTPCarrier`），且在热启动复用端点主动推送全零 `TraceID` 的 `mux_open` 握手帧时自动跳过以匹配请求 `TraceID`。

持久化端点接收 `FlagBootstrap`（`0x20`）的 `OpStageChunk`（`0x01`）请求。56 字节定长头携带操作码、压缩标志、`MetaLen`（Java 随机全限定类名长度）、8 字节 `TransferID`、2 字节 `ChunkIndex`、2 字节 `TotalChunks`（`1..64`）、4 字节传输总长和 32 字节原始核心 SHA-256。端点最多同时维护 4 个分片事务、每事务不超过 64 片，60 秒淘汰，解压后的核心不超过 262,144 字节。每个中间 ACK（`FlagStageAck = 0x21`）返回 8 字节 `NNBS\x01\x00` 加 2 字节期望下一片序号；末片或并发已激活时返回 8 字节 `NNBS\x01\x01\x00\x00`；拒绝时返回 `0x31` 帧承载 `NNBS\x01\xff` 加 UTF-8 错误码。`ComputeMaxChunkPayload` 按载体计算单片容量：请求体载体上限 `min(stubMax, 196608)`，非请求体载体基于 `MaxNonBodyCarrierBytes`（`4096`）按编码折算（`hex` 除 2、`base64`/`base64url` 乘 3/4，`query` 再乘 3/4）并扣除帧头与分片头开销。控制面随后使用新 Nonce 重发保留原 Mode、Flags、EndpointID、TraceID、StreamID 和明文的业务帧。

不具备持久化能力且使用请求体载体的端点接收 `OpStageInlineExec`（`0x02`），其载荷为四字节连接器长度、连接器字节和完整内层业务帧。临时连接器采用 `ephemeral` 模式执行该帧，响应直接返回业务结果。不具备持久化能力的 4 KiB 非请求体载体返回 `ErrBootstrapPersistenceRequired`。

PHP 按四级策略驻留核心：Swoole/OpenSwoole/RoadRunner 进程静态变量 → APCu/APC → 经 ChaCha20 认证加密的临时文件（仅含 Nonce、密文与 HMAC）→ `OpStageInlineExec`；Classic ASP 按三级策略驻留核心：IIS `Application` → `Scripting.FileSystemObject` 加密临时文件（上报 `CapPersistEncryptedTemp`）→ `OpStageInlineExec`。引导完成后 `EndpointConfig.OnBootstrap` 回调触发 `session.Manager.handleBootstrap` / `InstanceCache.ResetBootstrap`，仅清除对应 Worker 的旧插件与流状态并关闭旧 Mux，回落至 `unary_http`，保留其他 Worker 的缓存，后续握手重新协商实例能力。

### NTLV 与操作

`UnaryRPC`、`Handshake`、`StreamOpen`、`StreamReset` 的根值为 NTLV Map。`StreamData` 为原始字节，`StreamWindow` 为四字节大端增量，`StreamClose` 和 `Keepalive` 无载荷。NTLV 支持 Null、Bool、Int32、Int64、String、Bytes、List、Map；Map 键按 UTF-8 字节排序，最大深度 16，最大累计元素数 16384。

| 操作 | 载荷与行为 |
| --- | --- |
| 握手 | `{"ver": 2}`，返回运行时、能力、限额、`boot_instance_id`、已装载插件与声明式 API 列表 |
| `api.call` | `method` 为 `sys.env_probe`、`fs.stat_read` 或 `log.tail`，`args` 为多维 NTLV Map |
| `plugin_exec` | 携带 `plugin_id`、`plugin_ver`、`args` 和可选 `payload`；携带 `payload` 时由 `cache` 决定写入缓存或无状态内联执行（`FlagInlinePayload`），省略 `payload` 时直接从远端插件缓存查找执行 |
| `plugin_load`、`plugin_list`、`plugin_unload` | 管理连接器插件生命周期，响应包含状态和错误字段 |
| `transport_stage` | 校验 `mux_payload` 及可选 `bridge_payload` 的原始 SHA-256，在独立加载器或上下文中原子装载流扩展；重复调用幂等返回当前能力，失败时回滚已安装引用；`host_track=dotnet_webforms`、`dotnet_asmx` 以及 PHP、Classic ASP 返回 `capability_unsupported` |
| `transport_unstage` | 关闭目标端全部流会话，卸载宿主桥接器与流引擎并返回 `stream_staged=false`；PHP 与 Classic ASP 返回 `capability_unsupported` |

- `UnaryHTTPCarrier` 与 `UnaryWebSocketCarrier`、`HTTPDuplex`、`gRPC` 等全部出站 `https://` / `wss://` 握手统一经由 `internal/comm/tlsfp` 使用 `github.com/refraction-networking/utls` 替代 Go 默认 `crypto/tls` ClientHello。未显式指定时默认采用 `random`（在 Chrome / Edge / Firefox / Safari 之间随机挑选主流浏览器指纹）；同时支持显式预设（`chrome`、`chrome_120`、`edge`、`firefox`、`safari`、`ios`、`android`、`randomized`）与 5 段自定义 JA3 完整字符串（`TLSVersion,Ciphers,Extensions,EllipticCurves,EllipticCurvePointFormats`），支持 ALPN `h2`/`http/1.1` 协商与 SOCKS5 / HTTP `CONNECT` 代理隧道（`https://` 目标始终经由 `DialTLSContext` 完成 uTLS 握手，绕过 Go `http.Transport.Proxy` 对 HTTPS 的标准库拨号）。
- 当站点 `CustomHeaders` 与 `TrafficProfile` 均未显式定义 `User-Agent` 时，所有出站 HTTP/HTTPS/WebSocket/gRPC/HTTPDuplex 与代理 `CONNECT` 请求自动使用 `crypto/rand` 生成与当前 TLS 指纹家族匹配的随机浏览器 `User-Agent`，不再发送 Go 默认 `Go-http-client/*`；显式配置的 `User-Agent` 原样保留。

### 会话与流传输

`session.Manager` 首次请求握手并按响应的 `EndpointID` 和 `boot_instance_id` 维护每站点最多 `MaxTrackedInstancesPerSite = 32` 个 Worker 实例的 LRU 插件暂存表（`InstanceCache`），同时按 `(plugin_id, version, sha256)` 校验已暂存插件摘要。握手返回的 `cached_plugins` 仅通过 `ObserveRemotePlugin` 记录远端已存在的 `plugin_id@version`（未校验摘要，不覆盖当前会话已验证的摘要）；调用 `InvokePlugin` 时仅当版本号与 `SHA-256` 同时命中才省略载荷，若目标 Worker 已有未验证或摘要不一致的同名插件（如长驻内存的 IIS `w3wp.exe`/Tomcat 跨控制面重启或同版本号插件变体升级），控制面先经 `plugin_load` 原子替换远端缓存再执行，兼容旧版连接器；五语言连接器在 `plugin_load` 命中同版本同摘要时返回 `already_loaded`，在 `plugin_exec` 检测到缓存摘要与请求 `payload`/`sha256` 不一致时携带载荷直接重载替换、省略载荷返回 `plugin_version_mismatch` 触发控制面重装重试。无内存缓存的端点使用内联载荷。传输配置不变的重复注册复用同一会话，业务超时不参与配置身份比较；`Revoked` 状态按最新注册参数更新。传输配置变化时关闭旧 Mux、关闭空闲 HTTP 连接并重建实例缓存；`RemoveSite` 和 `Close` 同样释放会话资源。应用主动连接检测调用 `Handshake` 发起真实请求并刷新能力缓存，其他业务调用通过 `Capabilities` 复用已协商结果。

普通 HTTP 站点（`http://`/`https://` 且非 `java_raw_ws`）在未显式升级过时于握手与常规业务调用阶段保持 `unary_http`，绝不发送流升级探测；未手动升级时，`OpenStream` 返回 `ErrCodeStreamNotUpgraded`，文件和日志业务继续使用 Unary HTTP 路径。用户通过 `UpgradeSiteTransport` 成功升级后，控制面将本次选择的流模式（`"auto"` / `"websocket"` / `"grpc_stream"` / `"http_duplex"`）持久化到站点 `preferred_stream_mode`；后续再次进入站点（`CheckConnection` / `ConnectSite`）且远端具备内存驻留与候选流能力时，控制面在握手后自动调用 `UpgradeTransport` 恢复持久流（非上下文取消导致的拨号失败保留 `unary_http` 在线而不阻塞进站），直至用户调用 `DowngradeSiteTransport` 卸载流扩展并清空 `preferred_stream_mode`。原生 WebSocket 站点（`ws://`/`wss://` 或 `host_track=java_raw_ws`）的宿主接入通道本身即为 WebSocket 流式协议，不存在从 HTTP 协议升降级的概念；当远端具备 `websocket_upgrade` 能力时，应用层在建连握手（`CheckConnection` / `ConnectSite` / `TestDraftConnection`）阶段直接通过 `UpgradeTransport(websocket)` 完成 `NoOneMuxEngine` 装载并建立持久 WebSocket 流会话，无需用户手动升级或降级。对于普通 HTTP 站点，`UpgradeTransport` 读取能力与 `host_track`，在 `stream_staged=false` 时通过 Unary RPC 下发经类名随机化的流扩展，再按 `WebSocket -> gRPC Stream -> HTTPDuplex` 的交集优先级建立持久 `MuxSession`；调用方可通过 `preferredStreamMode` 限定单一载体。`host_track=dotnet_webforms` 与 `dotnet_asmx` 没有可用流扩展，`UpgradeTransport` 返回 `stream_unsupported` 并保持 `unary_http`。非上下文取消导致的拨号失败保持 Unary HTTP 并记录对应载体冷却（`DefaultProxyCooldownTTL = 10m`）。`DowngradeTransport` 关闭活动 Mux、清除手动升级状态，通过 Unary HTTP 执行 `transport_unstage` 并刷新能力。

活动 `MuxSession` 建立后，单会话并发逻辑流上限为 `mux.DefaultMaxStreams = 16`，异步流（WebSocket/gRPC）空闲超时 `DefaultAsyncIdleTimeout = 5m` 并每 `mux.DefaultKeepaliveInterval = 20s` 发送保活，HTTPDuplex 空闲超时 `mux.DefaultIdleTimeout = 60s`（不发周期心跳）；客户端 `StreamID = 0` 的单次 RPC（`ExchangeUnary`）可复用该流通道并刷新空闲计时器；已手动升级的 HTTPDuplex 因 60 秒无活动回收底层连接后，`OpenStream` 可按原选择重连。检测到 `EndpointID` 或 `boot_instance_id` 变化时，会话清除手动升级状态与暂存能力，回到 `unary_http`，不自动补发流扩展。WebSocket 消息承载完整帧，gRPC 使用五字节长度前缀。HTTPDuplex 使用 `ModeUnaryRPC | FlagDuplex`（`0x40`）、`StreamID = 0` 的认证信封携带 `duplex_down` / `duplex_up` NTLV 控制载荷，Channel ID 与上行内层帧均位于加密载荷内；HTTP 请求沿用站点 `TrafficProfile`，不发送 `X-NNEP-Upgrade`、`X-NNEP-Duplex` 或 `X-NNEP-Channel`。下行以 `Content-Type: text/event-stream` 的 SSE 事件传输内层帧，上行返回 `FlagResponse | FlagDuplex` 且回显 `TraceID` 的 `{"status":"ok"}` 认证 ACK，HTTP 表示见 [HTTP 流量模板](traffic-profile.md)。控制面仅在已有上行请求在途时合批，通过 `mux.QueuedFrameTransport` 解耦序号入队锁与网络往返（`ModeKeepalive` 与 `ModeStreamClose` 在释放入队锁后同步等待上行 ACK），Body 载体单批上限 800 KiB（可容纳 3 个满载 256 KiB 加密数据帧及控制帧），非 Body 载体单批上限 2048 字节。`HTTPDuplexCarrier.Dial` 对下行响应头施加建连超时，拒绝非 SSE 的 200 降级响应与携带定长 `Content-Length` 的已缓冲响应；`UpgradeTransport` 在建连后发送 `StreamID = 0` 保活帧确认双向通路活性，若远端先前已暂存旧流扩展但首轮建连失败则自动执行 `transport_unstage` 与重新 `transport_stage` 后重试一次。ASP.NET Core 在 gRPC 响应启动后以 `grpc-status=3` 报告非法标志、长度或截断记录，以 `grpc-status=13` 报告连接器处理失败；gRPC-Web 使用 `0x80` trailer 记录携带相同状态。

控制面流使用奇数 StreamID，端点流使用偶数 StreamID。新流默认初始窗口为 `DefaultInitialWindow = 256 KiB`、单帧数据上限 `MaxStreamDataChunk = 256 KiB`；接收端消费达 `WindowUpdateThreshold = 64 KiB` 后通过异步合并协程发送 `StreamWindow` 补充额度，不阻塞 `Read`，并可通过 `ExpandReceiveWindow` 将接收窗口扩展至 `DefaultReceiveWindow = 2 MiB`（上限 `MaxReceiveWindow = 16 MiB`），各语言流引擎按对端授予的信用窗口放开至 16 MiB 上限；远端流引擎（Java、.NET、Node.js）在 `fs.upload` 打开校验通过后同样主动发送 `StreamWindow` 将上传接收窗口扩展至 2 MiB，并按 512 KiB 消费阈值合并回发窗口额度。发送窗口为零时阻塞该逻辑流写入。站点吊销立即关闭活动 MuxSession 并拒绝后续调用。

### 分类连接与上传载荷拆分

站点工作台偏好 `connection`（`store.SiteConnectionPreferences`：`operation_urls`、`upload_urls`、`strategy`、`payload_split_bytes`）容许上传流量与功能使用流量分别配置多个 URL。`store.ValidateSiteConnectionPreferences` 限制每类最多 16 个 `http`/`https`/`ws`/`wss` URL、单条不超过 2048 字节、不得内嵌凭据或携带 Query/Fragment、不得重复；`strategy` 为空/`random` 时每次请求用 `crypto/rand` 抽取，`round_robin` 按原子计数循环；`payload_split_bytes` 为 0 或 1 KiB–1 MiB。`app.Service.acquireSiteSession` 将偏好写入 `session.SiteSpec` 并进入 `carrier.EndpointConfig`，`endpointSession.matches` 同时比较两个 URL 列表与策略，因此保存后下一次调用会重建会话。缺省 `operation_urls` 回退主 Endpoint，缺省 `upload_urls` 回退功能使用 URL 池。

`carrier.EndpointRouteSelector` 实现两类 URL 池：`WithRequestClass(ctx, RequestClassUpload)` 标记的上下文使用上传 URL 池，其他请求使用功能使用 URL 池；UA 分页、WebSocket/gRPC/HTTPDuplex 等所有 HTTP 载体均通过 `routes.Pick` 选取本轮 URL（HTTPDuplex 上行与下行、WebSocket/gRPC 拨号同样适用；直接构造的 `httpDuplexTransport` 缺少 selector 时回退 `cfg.Endpoint`）。`fsmanager.Client.execContextWithOptions` 对 `action=upload`（含分片上传、offset probe、abort）以及 `uploadReaderStream` 上下文标记上传类，`session.pluginLoadWithCarrier` 对插件载荷下发同样标记上传类。`uploadPayloadSplitBytes` 在上传类操作中覆盖分片大小（同步 `FileUploadReaderWithOptions` / `FileUploadLocalWithOptions` 与异步 `StartFileUploadTransfer`），使每个分片成为独立请求并可在多个上传 URL 间随机/轮询路由；未配置拆分时沿用传输设置。该拆分依赖 `fs.manager` 既有的分块协议与远端 reassembly，不改变 NNEP 帧格式；每个 URL 必须部署同一份连接器脚本。已升级的持久流分片传输在建立的 Mux 会话上顺序发送，不保证逐分片重新选择 URL。

## 约束与失败行为

- 非 72 字节以上的帧、方向错误、版本错误、站点不匹配、长度不匹配、超窗、重放、序号错误、HMAC 不匹配均拒绝处理。
- 插件响应设置 `status=error` 或 `FlagError` 时映射为会话或插件错误码。
- 请求不满足 TrafficProfile 门控时按宿主配置透传或返回 Fallback；认证失败不得进入连接器装载或插件执行。
- 引导分片跳片、重复、元数据变化、事务上限、解压上限、摘要不匹配或装载失败时清除对应事务并返回 `0x31` 错误帧；引导 ACK 的 Mode、TraceID、StreamID 和 Flags 不匹配时控制面拒绝继续。
- PHP 磁盘缓存严禁出现明文 PHP 源码；缓存读取必须先校验 HMAC 再在内存中解密。
- HTTPDuplex 上行请求失败时先结束上行循环，再执行传输关闭；`Close` 关闭下行、取消请求并等待上行 goroutine 退出。
- 载荷大于 1 MiB 时发送端拒绝封包；大文件使用流式分片或声明式 Offset 读取，不通过扩大单帧上限传输。

## 验证命令

```bash
CGO_ENABLED=0 go test -v -race ./internal/comm/...
CGO_ENABLED=0 go test -v ./internal/scriptgen -run 'TestJavaJSPRealRuntimeEndToEnd|TestNodeTrafficProfileRealRuntimeRoundTripAndPassthrough|TestClassicASPInlineAndReplay'
just build-assets
just test-interop
just check
```

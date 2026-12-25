# NNEP/4.0 通信链与原生隧道代理

本参考记录 NNEP/4.0 通信协议边界、五语言分级连接器产物、站点链式跳板拓扑与本机回环隧道代理监听器的运维与实现约束；历史设计方案见 [tunnel-proxy-plan.md](../archive/tunnel-proxy-plan.md)。

## 协议与密码套件边界

- **单一协议 NNEP/4.0（`ProtocolVer = 4`）**：[`internal/comm/envelope/`](../../internal/comm/envelope/) 实现无状态 64 字节最小帧（48 字节 AAD 头含 1 字节 `CipherSuite`、`FlagGzip` 自适应压缩标志 + 16 字节 Tag）与有状态持久会话 25 字节最小帧（9 字节 AAD 头含 `SessFlagGzip` + 16 字节 Tag，全流共享单向递增 `uint64` 隐式 Nonce），移除旧版协议线级兼容分支。
- **密码套件与运行时分级**：支持 4 种套件：`0x01`（`AES-128-GCM`）、`0x02`（`AES-128-CTR + HMAC-SHA256`）、`0x03`（`ChaCha20-Poly1305`）与 `0x04`（`ChaCha20 + HMAC-SHA256`）。现代分级运行时（Java JDK 8+、.NET 8、Node.js 16+、PHP 7.1+ `ext-openssl`）优先使用硬件加速 `0x01`；传统运行时（Java 5/6、.NET 3.5/4.5/Mono、PHP 5.3+ `ext-openssl`）使用平台原生 `0x02`；仅 Classic ASP 与缺 `ext-openssl` 的 PHP 使用 `0x04`。
- **引导协议（`NNBS\x04`）、1-RTT 内联建链与二进制 `HTTPDuplex`**：[`internal/comm/bootstrap/`](../../internal/comm/bootstrap/) 依据 24 字节挑战响应中的 `RuntimeFlags` 自动下发对应分级核心连接器；[`internal/comm/carrier/`](../../internal/comm/carrier/) 在 WebSocket、gRPC H2 与 `HTTPDuplex` 的 `session_open`/`duplex_open` 握手中内联完成 `MUX_HELLO` 与 `POLICY_SYNC` 协商，建链后全链路直接传输 25 字节有状态会话帧（WebSocket 支持多帧合并收发，`HTTPDuplex` 原生二进制上行返回 `204 No Content` 并支持多路流水线与窗口更新微批聚合）。
- **二进制微协议与流多路复用**：[`internal/comm/mux/`](../../internal/comm/mux/) 负责 `StreamID=0` 一元 RPC（含活跃会话内保活探测复用）、通用流打开（`0x00` 前缀）、隧道流打开（`0x01` 前缀）、0 字节 `ModeStreamOpen | SessFlagResponse` 隧道连接就绪确认帧（同步策略纪元下支持乐观 0-RTT 首包流水线）、二进制 `POLICY_SYNC` 与 `0x0001..0x0017` 结构化 `RESET` 错误码。

## 五语言连接器与分级产物

- **Java 双轨单类产物**：Java 5 基线使用 `NoOneConnector.class`（major 49，套件 `0x02`）与 `NoOneMuxEngine.class`；Java 高级连接器设定 `target_jdk >= 8` 时引导 `NoOneConnector_j8.class`（major 52，套件 `0x01`）、`NoOneMuxEngine_j8.class` 及对应单类流 Bridge（含 JSR-356 / Servlet 3.1 Upgrade、WebFlux、Netty）。核心连接器仅保留内置 `sys.env_probe`，文件与命令能力统一由插件提供。
- **.NET 三档目标版本**：[`internal/builder/hooks/dotnet.go`](../../internal/builder/hooks/dotnet.go) 通过 `DotNetOptions`（`net35`/`net45`/`net8`）控制目标编译与引导标志；`aspnet-core` 默认 `net8` 并下发 `NoOneConnector_net8.dll` + `NoOneMuxEngine_net8.dll` + 异步 `DotNetCoreStreamBridge.dll`，`iis-ashx` 默认 `net35` 并在 `net45` 档位启用 IIS 8+ 原生 WebSocket 升级。Advanced Generator 在同一版本矩阵上生成 11 类宿主组件与六产物，具体契约见 [.NET Advanced Generator](dotnet-generator.md)。所有产物均为离线 `net35`/`net8.0` 构建。
- **Node.js / PHP / Classic ASP**：Node.js（`NoOneConnector.js` + `node_mux_ext.js`）使用 `0x01` 硬件 `AES-128-GCM` 并放行 `crypto`/`net`/`dns` 模块支持跳板出口；PHP（`NoOneConnector.php`）与 Classic ASP（`NoOneConnector.asp`，`runtime = "asp"`）仅作为目标站点经跳板透明访问，选作跳板出口时返回 `proxy_site_unsupported`。

## 拓扑路由、本地代理与安全边界

- **无锁拓扑快照与连接栈收敛**：[`internal/comm/session/`](../../internal/comm/session/) 与 [`internal/comm/tunnel/`](../../internal/comm/tunnel/) 为每站点维护唯一 `EndpointStack` 并统一 `EnsureStreamSession` 升级入口；[`internal/app/`](../../internal/app/) 通过 `topologyWriteMu` 串行化写操作并发布不可变 `TopologySnapshot`，支持 `proxy_mode`（`none`/`url`/`site`）与 `proxy_site_id` 多跳 DAG 路由、草稿配置隔离测试及基于 `RouteKey` 的选择性连接失效。
- **本机回环隧道代理监听器**：[`internal/tunnelproxy/`](../../internal/tunnelproxy/) 提供单端口复用监听器，仅允许绑定 `127.0.0.1` 或 `::1`，同时支持无认证 SOCKS5 TCP `CONNECT`、HTTP `CONNECT`、流式绝对 URI 与明文 `ws://` `101 Upgrade`，支持不停服热切换 `outlet_site_id`。
- **SQLite Schema 14、WebAPI、MCP 与 OPSEC**：[`internal/store/`](../../internal/store/) 当前 Schema 为 14。升级前执行 `VACUUM INTO` 生成 `<db>.schema14.<unixnano>.bak` 备份，将权限收紧为 `0600`，通过只读连接执行完整性校验，迁移失败时自动恢复备份，并只保留最新一份迁移备份。Schema 13 引入 `sites.proxy_site_id`（`ON DELETE RESTRICT`）、`generator_history.dotnet_options_json`、`site_tunnel_policies`、`tunnel_settings` 与 `tunnel_proxies`；Schema 14 新增 `site_dotnet_container_history` 并通过临时表重建 `generator_history`，将 `mode` 扩展为 `builtin`、`javagen`、`dotnetgen` 且保留既有历史。备份与迁移细节见 [.NET 容器组件管理](dotnet-container.md)。[`internal/webapi/`](../../internal/webapi/) 暴露站点隧道策略、会话控制、全局隧道设置与本地代理 CRUD/启停路由，冲突状态返回 `409` 结构化错误码；[`internal/mcpserver/`](../../internal/mcpserver/) 当前为 56 工具 / 14 作用域，并在跨站跳板调用时校验整条跳板链的 `mcp_site_permissions`；[`internal/opsec/`](../../internal/opsec/) 覆盖隧道策略与本地代理变更门控。所有凭据、代理配置、策略与诊断输出遵守仓库全明文政策。

## 前端工作台与自动化验证

- **管理界面与 i18n 语种分包**：[`TunnelProxiesView.tsx`](../../frontend/src/components/TunnelProxiesView.tsx) 提供本地回环代理监听器管理，站点配置与单站面板提供跳板链选择与出口策略编辑，生成器界面提供 `.NET` 目标版本选择与 Java JDK 8+ 分级提示。前端翻译字典按 `en`/`zh` 拆分为独立 Rollup chunk，全部单包体积低于 500 KB。
- **回归与基准验证**：无头浏览器端到端用例位于 [`tunnel-proxy.spec.ts`](../../e2e/tests/tunnel-proxy.spec.ts) 并登记在 [`.github/workflows/test.yml`](../../.github/workflows/test.yml)；隧道核心基准位于 [`internal/comm/tunnel/`](../../internal/comm/tunnel/)（`BenchmarkTunnel`）；跨语言协议与插件互操作验证由 `just test-interop --skip-build` 覆盖。

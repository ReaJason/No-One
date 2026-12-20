# HTTP 流量模板

`TrafficProfile` 定义连接密码/派生 PSK 以及 NNEP 帧在 HTTP 层的线级表示（方法、门控规则、请求/响应载体、编码、附加头与 Fallback 响应），由 Go 客户端传输层与五种运行时的生成适配器共同遵守，并通过 `traffic_profile_hash`、`pending_hash`、`deployed_traffic_hash` 三个哈希字段管理站点契约生命周期。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 模型、校验与编解码 | `TrafficProfile` 数据结构、规范化（`Normalized`）、线级契约哈希（`ContractHash`）、契约校验（`Validate`）、SOAP 兼容判定（`IsSOAPCompatible`）、`HTTPFrameCodec`、7 个内置预设（`BuiltinTrafficProfiles`）、报文预览（`PreviewHTTPExchange`）、前端 Burp 风格双向原始 HTTP 模板编解码以及剪贴板 JSON 复制与导入解析/冲突规划 | [`profile.go`](../../internal/comm/traffic/profile.go)、[`trafficHttpCodec.ts`](../../frontend/src/lib/trafficHttpCodec.ts)、[`trafficProfileTransfer.ts`](../../frontend/src/lib/trafficProfileTransfer.ts) |
| NNEP/2.0 Unary HTTP 载体 | 应用流量契约、校验与合并站点自定义 Header/Query（`ValidateCustomHeaders` / `ValidateCustomQueryParams`）及 Cookie、执行 gzip 解压与容量限制 | [`carrier.go`](../../internal/comm/carrier/carrier.go)、[`http_unary.go`](../../internal/comm/carrier/http_unary.go)、[`http_profile_request.go`](../../internal/comm/carrier/http_profile_request.go)、[`helpers.go`](../../internal/comm/carrier/helpers.go) |
| NNEP/2.0 HTTPDuplex 载体 | 带内认证控制帧、TrafficProfile 双向请求、SSE 下行解析与上行 ACK 校验 | [`http_duplex.go`](../../internal/comm/carrier/http_duplex.go) |
| 多语言适配器生成 | 为 PHP、Node.js、Java JSP、.NET、Classic ASP 生成与 Go 一致的门控、编解码、载体与 Fallback 逻辑；Java 高级组件通过 CLI 注入 | [`hooks`](../../internal/builder/hooks)、[`NoOneConnector.asp`](../../connectors/asp/NoOneConnector.asp)、[`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java) |
| 部署 profile 校验 | 校验 hooks 部署 profile 的门控要求与 .NET ASMX 的 SOAP 兼容约束（`ValidateProfileForDeployment`） | [`common.go`](../../internal/builder/hooks/common.go) |
| 控制面服务与持久化 | 模板库 CRUD、Profile 密码与派生 PSK 管理、已引用模板只读锁定（`CountSitesByTrafficProfile` / `ErrTrafficProfileInUse`）、Schema 11 站点三态 Hash 列与统一 SQLite 存储迁移 | [`traffic_profile_service.go`](../../internal/app/traffic_profile_service.go)、[`app.go`](../../internal/app/app.go)、[`store.go`](../../internal/store/store.go) |
| 外部接口 | WebAPI 模板库/预览/脚本生成/部署确认路由与 MCP 工具定义 | [`routes.go`](../../internal/webapi/routes.go)、[`tools.go`](../../internal/mcpserver/tools.go) |

## 主运行路径与状态流转

### 1. 数据模型与内置预设

`TrafficProfile` 包含 `Protocol`（`http` / `ws`，省略默认 `http`）、`Password` / `PSKHex`（连接密码与确定性派生 32 字节 PSK）、可选的客户端出站 TLS/JA3 覆盖字段（`TLSFingerprint` / `TLSJA3`）、`Request`（`RequestSpec`）与 `Response`（`ResponseSpec`）。`DerivePSKFromPassword` 将 64 位十六进制密钥原样解码为 32 字节，将任意明文口令通过 `SHA-256("noone/profile-psk/v1:" + trimmedPassword)` 确定性派生为 32 字节密钥；`ContractHash` 仅对规范化后的 `{Request, Response}` 线级契约计算摘要，忽略 `Name`、`Description`、`Password` / `PSKHex`、`TLSFingerprint` / `TLSJA3` 与 `Request.Random`。工作区初始化时为 7 个内置预设各自生成唯一随机密码并跨重启保留（线级规格仍不可变），自定义 Profile 创建/克隆时支持指定或自动生成密码。 `RequestSpec.Random`（`RandomTrafficSpec`）可选配置每次请求追加的随机参数：`query_params`/`headers`/`cookies` 各 0–8 且合计 1–12、`name_length` 4–32、`value_length` 1–512、`alphabet`（仅 ASCII 字母、数字、`-`、`_`，2–64 个不重复字符）；启用但未填计数时默认 query=1、名称 8、值 12、字母表 `a-z0-9`。`RandomTrafficSpec.Generate` 每次使用 crypto/rand 重新采样名称和值，`carrier.newProfileHTTPRequest` 在请求构造末尾追加不与已有自定义/载体参数冲突的 Query 参数、Header 与 Cookie（`mergeCookieHeader` 合并），使每次实际流量都不同；噪声属于外层 HTTP 流量，不改变 NNEP 帧，服务端适配器无需处理并忽略未知参数。静态预览（`PreviewHTTPExchange`）不展示随机噪声。模板仅在尚无任何站点引用前允许修改密码（`PATCH /api/traffic-profiles/{id}/password`）、更新自定义配置或删除；一旦存在引用站点（含已归档站点），模板整体进入只读锁定，变更须通过克隆新模板并切换或重部署站点完成。控制面内置 7 个预设（`BuiltinTrafficProfiles`）：

| 预设 ID | 方法 | 请求载体 / 编码 | 响应载体 / 编码 |
| --- | --- | --- | --- |
| `nnep-http-raw-v1`（默认） | `POST` | `raw_body` / `raw` | `raw_body` / `raw` |
| `nnep-json-api-v1` | `POST` | `template`（JSON） / `base64url` | `template`（JSON） / `base64url` |
| `nnep-form-submit-v1` | `POST` | `form_field` / `base64url` | `template`（JSON） / `base64url` |
| `nnep-multipart-upload-v1` | `POST` | `multipart_field` / `raw` | `template`（JSON） / `base64url` |
| `nnep-get-header-v1` | `GET` | `header` / `base64url` | `header` / `base64url` |
| `nnep-soap-v1` | `POST` | `template`（SOAP 1.1 Envelope） / `base64url`；`SOAPAction` exact 门控 | `template`（SOAP 1.1 Envelope） / `base64url`；Fallback 返回 XML SOAP 响应 |
| `nnep-ws-channel-v1`（`protocol=ws`） | `GET Upgrade: websocket`（纯 WebSocket 二进制帧） | 握手门控 `X-WS-Channel: live` / 二进制原始帧 | `101 Switching Protocols` / 二进制原始帧 |

### 2. 载体、编码、门控与响应契约

- **支持载体**：请求支持 `raw_body`、`template`、`form_field`、`multipart_field`、`header`、`cookie`、`query`；响应支持 `raw_body`、`template`、`header`、`cookie`。`GET` 请求禁止 Body 类载体（Java `raw_websocket` 适配器除外）；响应模板禁止使用动态时间/随机占位符（`{{timestamp}}`、`{{timestamp_ms}}`、`{{uuid}}`、`{{rand_hex:...}}`）。`protocol=ws` 模板（及 Java `raw_websocket`/`jakarta_raw_websocket` 组件）禁止 `content_type` 门控规则，并限定兼容载体为 `raw_body` 或 `template`；Java `RawWebSocket` / `JakartaRawWebSocket` 适配器仅处理 `GET Upgrade: websocket` 握手门控与二进制帧引导，不响应 HTTP POST 请求。
- **支持编码**：`raw`、`base64`（标准带 `=` 填充）、`base64url`（无填充编码，解码前兼容补齐）、`hex`。非二进制文本载体禁止 `raw` 编码。
- **门控规则（`MatchRule`）**：请求侧按 AND 关系逐条执行全部规则，支持位置 `header`、`query`、`cookie`、`content_type`、`path` 及操作 `exact`、`prefix`、`contains`、`exists`。
  - `HTTPFrameCodec.EncodeRequest` 是客户端门控字段的唯一自动补齐入口：对 `header`/`query`/`cookie` 且 `op == exact` 的缺失字段自动补齐。
  - `Validate` 使用样例帧执行 `EncodeRequest → MatchRequest` 自检（`validateProfileSelfMatch`），显式配置与 `exact` 规则冲突时直接拒绝保存或编译。
  - 生成器的 `ConnectionPatch` 仅输出非敏感、不含模板占位符的 `exact` Header/Query 建议值，不猜测 `prefix`、`contains` 或动态模板值。
- **Fallback 与响应头统一语义**：
  - 全语言统一缺省值：`FallbackStatus = 200`，`FallbackContentType` 优先沿用响应 `Content-Type`（仍为空时为 `application/json`），`FallbackBody = {"status":"ok"}`。
  - `Response.Carrier.Type = cookie` 时，服务端写入 `Set-Cookie: <field>=<encoded>; Path=/; HttpOnly`，客户端按名称提取首个匹配 Cookie 解码。
  - `Response.Headers` 禁止覆盖由载体或帧层管理的保留头（如 `Set-Cookie`、`Content-Length`）；未显式配置 `Cache-Control`（大小写不敏感）时服务端默认写入 `Cache-Control: no-store`。
  - 请求侧站点业务 `Cookie` 与 Profile `Cookies` 合并时，Profile 同名项覆盖业务项，其余项保留。
  - Unary HTTP 拒绝 3xx 重定向并返回 `redirect_blocked`，保留原始 HTTP 状态。完成响应载体解码后，载荷长度不足 `envelope.MinFrameSize` 或 Magic 不匹配时返回认证/协议错误，Fallback 文本不进入帧解码。
- **SOAP 兼容判定（`IsSOAPCompatible`）**：profile 须使用 HTTP 协议、请求方法为 `POST`、请求 `Content-Type` 为 XML 媒体类型（`text/xml`、`application/xml`、`application/soap+xml` 或 `+xml` 后缀）、请求与响应载体均为 `template`，请求门控至少包含一条 `header`、`query`、`cookie` 或 `path` 规则，且请求与响应模板替换占位符后均解析为合法 XML、根节点为 SOAP 1.1 或 SOAP 1.2 `Envelope` 并包含同命名空间的 `Body`。`nnep-soap-v1` 使用 `text/xml; charset=utf-8`、`SOAPAction` 精确门控与 SOAP 1.1 Envelope 模板，默认 Fallback 为 `ExecuteResponse` XML 响应。
- **HTTPDuplex 表示**：建连与上行请求均使用 `HTTPFrameCodec.EncodeRequest` 封装认证 `FlagDuplex` 控制帧，并复用站点自定义 Header、Query、Cookie 与 `TrafficProfile.Request` 的合并规则。控制载荷为 NTLV Map：`duplex_down` 包含 `op` 与 32 位小写十六进制 `channel`；`duplex_up` 额外包含 `frames` List，每项为完整内层加密帧的 Bytes。上下行请求均不发送 `X-NNEP-*` 协议头。上行 ACK 由宿主按 `TrafficProfile.Response` 输出，控制面解码后验证加密帧的方向、模式、标志与 `TraceID`，并要求 `status=ok`。
  - 下行响应使用配置的 `Response.StatusCode`、`Content-Type: text/event-stream`、`Cache-Control: no-store, no-transform` 与 `X-Accel-Buffering: no`；`Response.Headers` 中的非保留头照常透传，不输出 Channel ID 响应头。每条内层帧对应一个 SSE 事件，事件行与事件分隔符支持 LF、CRLF 与 CR；`template` 事件负载为模板前缀、按 `Response.Encoding` 编码的帧与模板后缀，`raw_body` 的非 `raw` 编码事件负载为编码帧，其余响应载体统一使用 `base64url` 帧。模板中的 LF、CRLF 与 CR 换行拆分为多条 `data:` 行，事件以空行结束。控制面限制单个编码事件大小并拒绝非法事件负载、非 SSE 成功响应及定长缓冲响应。
  - 上行仅在已有请求在途时合批；`raw_body`、`template`、`form_field`、`multipart_field` 的合批上限为 800 KiB，`header`、`cookie`、`query` 的合批上限为 2048 字节，每个内层帧按帧长加 5 字节 NTLV Bytes 列表项开销计入该额度。超出当前批容量的后续帧按原顺序保留到下一次请求；单帧超过合批额度时独立成批。外层 NTLV 与信封开销不计入合批额度，最终请求仍受共享 4 KiB 非 Body 载体上限校验，单帧同时受外层 1 MiB 明文上限约束。

### 3. 站点三态 Hash 生命周期与接口映射

SQLite Schema 11 在 `sites` 表维护三个独立哈希字段（迁移前自动生成带时间戳的可读备份并在事务失败时回滚）：

| 字段 | 语义 | 更新时机 |
| --- | --- | --- |
| `traffic_profile_hash` | 站点当前在线连接使用的生效契约 | 显式创建/更新站点（`POST /api/sites`、`PATCH /api/sites/{id}`、MCP `update_site`） |
| `pending_hash` | 最近一次脚本生成或密钥轮换的目标契约 | 生成脚本或轮换密钥成功后写入；部署确认后清空 |
| `deployed_traffic_hash` | 用户显式确认已部署到目标站点的契约 | 仅由 `POST /api/sites/{id}/deployment/confirm` 或 MCP `confirm_deployment` 在入参匹配 `pending_hash` 或 `traffic_profile_hash` 时写入 |

契约漂移判定规则：仅当 `traffic_profile_hash != deployed_traffic_hash` 时判定为连接契约漂移；仅当 `pending_hash != ""` 时提示存在待部署脚本。相关对外入口：

| 入口 | 语义与审计动作 |
| --- | --- |
| `GET/POST/PATCH/DELETE /api/traffic-profiles*` | 模板库 CRUD 与校验；对已被站点引用的模板执行 `PATCH/DELETE` 返回 `409 traffic_profile_in_use`（`traffic_profile.create/update/delete`） |
| `PATCH /api/traffic-profiles/{id}/password` | 在尚无站点引用前修改或随机轮换内置/自定义 Profile 连接密码；已被站点引用时返回 `409 traffic_profile_in_use`（`traffic_profile.update_password`） |
| `POST /api/traffic-profiles/preview` / MCP `preview_traffic_profile` | 无副作用预览请求/响应报文、`ContractHash` 与载体容量上限 |
| `POST /api/sites/{id}/script` / MCP `download_script` | 按指定或站点 Profile 编译产物并更新 `pending_hash`，不修改在线生效快照（`site.generate_script` / `site.download_script`） |
| `POST /api/sites/{id}/deployment/confirm` / MCP `confirm_deployment` | 幂等确认目标站点已部署，写入 `deployed_traffic_hash` 并清空 `pending_hash`（`site.deployment.confirm`） |
| `PATCH /api/sites/{id}` / MCP `update_site` | 显式切换站点生效 `TrafficProfile`（`site.update`） |

前端流量模板编辑器内嵌 [`TrafficCustomizerPanel`](../../frontend/src/components/site-config/TrafficCustomizerPanel.tsx)（`tp-customizer`）自定义流量面板：请求位置可选 GET 参数或 Header，响应位置可选 Header 或 Body，对应改写 `RequestSpec.Carrier`/`ResponseSpec.Carrier`/门控规则与编码；请求/响应格式下拉按载体约束提供二进制 `raw`（仅 Body 可用）与明文 `base64`/`base64url`/`hex`（`t(base64url)=A–Z a–z 0–9 - _`，`hex=0–9 a–f`，`base64=…+ / =`），并直观显示随机参数开关、Query/Header/Cookie 数量、名称/值长度与字符集；[`TrafficProfileEditorFields`](../../frontend/src/components/site-config/TrafficProfileEditorFields.tsx) 通过 `updateStructured` 将修改写回结构化 `TrafficProfile`。

前端在独立载荷生成器（[`GeneratorView.tsx`](../../frontend/src/components/GeneratorView.tsx)）或站点创建流程中选择 `.NET` 与 `iis-asmx` 时，若当前模板不兼容 SOAP，则自动应用 `nnep-soap-v1` 并保存进入前的模板选择；离开 `iis-asmx` 且模板仍为自动应用值时恢复进入前选择，用户手动修改模板后保留手动结果。ASMX 模板下拉仅展示 SOAP 兼容模板。编辑已有站点时不自动切换或还原模板，切换部署 profile 后仍保留站点当前模板，生成阶段由后端执行 SOAP 约束校验。

## 约束与失败行为

1. **协议保留头与数量边界（`Validate`）**：`TrafficProfile` 允许保存任意自定义请求头、Cookie、Query 参数与门控规则，直接持久化至 SQLite，不设置敏感字段名黑名单。`ValidateCustomHeaders` 与 `ValidateCustomQueryParams` 限制站点自定义 Header 与 Query 参数各不超过 32 项（Query 单值上限 4 KiB），且禁止站点自定义 Header 覆写 `X-NNEP-*`、`Content-Type`、`Content-Length` 与 `Transfer-Encoding`。
2. **载体容量边界**：线级帧上限 `MaxWireFrameBytes = 5 MiB`；非 Body 载体（`header`、`cookie`、`query`）请求与响应统一上限 `MaxNonBodyCarrierBytes = 4 KiB`。超限时 `UnaryHTTPCarrier` 在发包前直接返回 `payload_exceeds_carrier_limit` 且不发出远端请求。4 KiB 载体适用于 `ping`、轻量状态查询、`plugin_list`、`plugin_unload` 与目标站点预装插件，不支持动态 `plugin_stage` 或大文件传输。
3. **压缩与预消费兼容**：`UnaryHTTPCarrier` 显式发送 `Accept-Encoding: identity`，并对远端强制返回的 gzip 响应执行透明解压与解压后体积上限保护。服务端生成代码处理各运行时请求体预消费路径（如 PHP-FPM `enable_post_data_reading=On` 下的 form/multipart 回退、Spring 拦截器/控制器的 `getParameter` 与反射读取已解析 Part/MultipartFile，且 Query 门控/载体始终解析 `getQueryString` 以避免误消费 Body）。
4. **Java 能力校验同步**：Java CLI 与 Go Runner 共享同一套 `TrafficProfile` 校验边界，详细生成流程与进程隔离见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)。
5. **.NET ASMX 的 SOAP 强制约束**：.NET `iis-asmx` 部署 profile 要求流量模板通过 `IsSOAPCompatible`。`builder.Engine.Build` 与 `hooks.ValidateProfileForDeployment` 在预览、脚本生成和密钥轮换前拒绝非 SOAP 兼容模板并返回 `invalid_input`（WebAPI 状态码 400），不回退到默认模板。`iis-aspx` 不要求 SOAP 模板。
6. **已引用模板只读锁定（`ErrTrafficProfileInUse`）**：只要 `sites.traffic_profile_id` 存在引用记录（含已归档站点），存储层（[`store.go`](../../internal/store/store.go) 的 `CountSitesByTrafficProfile` 与 `UpdateTrafficProfile` / `UpdateTrafficProfileCredentials` / `DeleteTrafficProfile` 事务检查）与服务层（[`traffic_profile_service.go`](../../internal/app/traffic_profile_service.go)）均拒绝修改配置、修改/轮换连接密码与删除操作，记录拒绝审计并返回 `409 traffic_profile_in_use`；前端在模板库、站点编辑弹窗与剪贴板导入弹窗同步锁定为只读（导入遇到同名已引用自定义模板时自动降级为重命名副本，或选择跳过）。既有错误优先级维持不变：模板不存在返回 `404 not_found`，内置模板修改配置/删除返回 `403 access_denied`，密码为空或含控制字符返回 `400 invalid_input`。

## 验证命令

```bash
# 协议模型、传输层、脚本生成器、存储迁移、WebAPI 与 MCP 单测及护栏
just check
CGO_ENABLED=0 go test -v ./internal/comm/... ./internal/builder/... ./internal/scriptgen/... ./internal/app/... ./internal/store/... ./internal/webapi/... ./internal/mcpserver/...

# 五语言互通与真实容器集成测试
just test-interop
just lab-up && just lab-seed && just test-integration
```

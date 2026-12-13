# HTTP 流量模板

`TrafficProfile` 定义 NNEP/1.0 帧在 HTTP 层的线级表示（方法、门控规则、请求/响应载体、编码、附加头与 Fallback 响应），由 Go 客户端传输层与五种运行时的生成适配器共同遵守，并通过 `traffic_profile_hash`、`pending_hash`、`deployed_traffic_hash` 三个哈希字段管理站点契约生命周期。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 模型、校验与编解码 | `TrafficProfile` 数据结构、规范化（`Normalized`）、线级契约哈希（`ContractHash`）、存储敏感项黑名单（`ValidateForStorage`）、`HTTPFrameCodec`、5 个内置预设（`BuiltinTrafficProfiles`）与报文预览（`PreviewHTTPExchange`） | [`traffic_profile.go`](../../internal/nnep/traffic_profile.go) |
| 客户端 HTTP 传输 | 合并站点加密 Header/Query、发包前 4 KiB 非 Body 载体拦截、gzip 解压与容量限制、响应 Cookie/Header/Body 提取 | [`http_transport.go`](../../internal/nnep/http_transport.go) |
| 多语言适配器生成 | 为 PHP、Node.js、Java JSP、.NET、Classic ASP 生成与 Go 一致的门控、编解码、载体与 Fallback 逻辑；Java 高级组件通过 CLI 注入 | [`traffic_emit.go`](../../internal/scriptgen/traffic_emit.go)、[`NoOneConnector.asp`](../../connectors/asp/NoOneConnector.asp)、[`Main.java`](../../javagen-cli/src/main/java/com/noone/javagen/Main.java) |
| 控制面服务与持久化 | 模板库 CRUD、Schema 8 站点三态 Hash 列与备份迁移、凭据隔离 | [`traffic_profile_service.go`](../../internal/app/traffic_profile_service.go)、[`app.go`](../../internal/app/app.go)、[`store.go`](../../internal/store/store.go)、[`secrets.go`](../../internal/secrets/secrets.go) |
| 外部接口 | WebAPI 模板库/预览/脚本生成/部署确认路由与 MCP 工具定义 | [`routes.go`](../../internal/webapi/routes.go)、[`tools.go`](../../internal/mcpserver/tools.go) |

## 主运行路径与状态流转

### 1. 数据模型与内置预设

`TrafficProfile` 包含 `Request`（`RequestSpec`）与 `Response`（`ResponseSpec`），`ContractHash` 仅对规范化后的线级契约计算摘要，忽略 `Name`、`Description` 等展示元数据。控制面内置 5 个不可变预设（`BuiltinTrafficProfiles`）：

| 预设 ID | 方法 | 请求载体 / 编码 | 响应载体 / 编码 |
| --- | --- | --- | --- |
| `nnep-http-raw-v1`（默认） | `POST` | `raw_body` / `raw` | `raw_body` / `raw` |
| `nnep-json-api-v1` | `POST` | `template`（JSON） / `base64url` | `template`（JSON） / `base64url` |
| `nnep-form-submit-v1` | `POST` | `form_field` / `base64url` | `template`（JSON） / `base64url` |
| `nnep-multipart-upload-v1` | `POST` | `multipart_field` / `raw` | `template`（JSON） / `base64url` |
| `nnep-get-header-v1` | `GET` | `header` / `base64url` | `header` / `base64url` |

### 2. 载体、编码、门控与响应契约

- **支持载体**：请求支持 `raw_body`、`template`、`form_field`、`multipart_field`、`header`、`cookie`、`query`；响应支持 `raw_body`、`template`、`header`、`cookie`。`GET` 请求禁止 Body 类载体（Java `raw_websocket` 适配器除外）；响应模板禁止使用动态时间/随机占位符（`{{timestamp}}`、`{{timestamp_ms}}`、`{{uuid}}`、`{{rand_hex:...}}`）。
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

### 3. 站点三态 Hash 生命周期与接口映射

SQLite Schema 8 在 `sites` 表维护三个独立哈希字段（迁移前自动生成带时间戳的可读备份并在事务失败时回滚）：

| 字段 | 语义 | 更新时机 |
| --- | --- | --- |
| `traffic_profile_hash` | 站点当前在线连接使用的生效契约 | 显式创建/更新站点（`POST /api/sites`、`PATCH /api/sites/{id}`、MCP `update_site`） |
| `pending_hash` | 最近一次脚本生成或密钥轮换的目标契约 | 生成脚本或轮换密钥成功后写入；部署确认后清空 |
| `deployed_traffic_hash` | 用户显式确认已部署到目标站点的契约 | 仅由 `POST /api/sites/{id}/deployment/confirm` 或 MCP `confirm_deployment` 在入参匹配 `pending_hash` 或 `traffic_profile_hash` 时写入 |

契约漂移判定规则：仅当 `traffic_profile_hash != deployed_traffic_hash` 时判定为连接契约漂移；仅当 `pending_hash != ""` 时提示存在待部署脚本。相关对外入口：

| 入口 | 语义与审计动作 |
| --- | --- |
| `GET/POST/PATCH/DELETE /api/traffic-profiles*` | 模板库 CRUD 与校验（`traffic_profile.create/update/delete`） |
| `POST /api/traffic-profiles/preview` / MCP `preview_traffic_profile` | 无副作用预览请求/响应报文、`ContractHash` 与载体容量上限 |
| `POST /api/sites/{id}/script` / MCP `download_script` | 按指定或站点 Profile 编译产物并更新 `pending_hash`，不修改在线生效快照（`site.generate_script` / `site.download_script`） |
| `POST /api/sites/{id}/deployment/confirm` / MCP `confirm_deployment` | 幂等确认目标站点已部署，写入 `deployed_traffic_hash` 并清空 `pending_hash`（`site.deployment.confirm`） |
| `PATCH /api/sites/{id}` / MCP `update_site` | 显式切换站点生效 `TrafficProfile`（`site.update`） |

## 约束与失败行为

1. **凭据隔离边界（`ValidateForStorage`）**：`TrafficProfile` 仅保存非敏感流量结构与静态门控值，持久化至 SQLite。`Request.Headers`、`Request.QueryParams`、`Request.Cookies` 与 `MatchRule` 的字段名均受 `isSensitiveTrafficName` 黑名单检查（拦截 `authorization`、`proxy-authorization`、`x-api-key`、`x-auth-token`、`cookie`、`set-cookie`、`session`、`sessionid`、`jsessionid`、`phpsessid`、`token`、`auth`、`csrf`、`secret`、`sid`、`jwt`、`asp.net_sessionid`、`connect.sid`），规则值包含 `{{secret` 或 `{{site_secret` 时拒绝存储。站点 PSK、敏感 Header 与敏感 Query 仅存 `internal/secrets` 加密存储，发包时在传输层合并，不进入 SQLite、数据库导出与审计日志。
2. **载体容量边界**：线级帧上限 `MaxWireFrameBytes = 5 MiB`；非 Body 载体（`header`、`cookie`、`query`）请求与响应统一上限 `MaxNonBodyCarrierBytes = 4 KiB`。超限时 `HTTPTransport` 在发包前直接返回 `payload_exceeds_carrier_limit` 且不发出远端请求。4 KiB 载体适用于 `ping`、轻量状态查询、`plugin_list`、`plugin_unload` 与目标站点预装插件，不支持动态 `plugin_stage` 或大文件传输。
3. **压缩与预消费兼容**：`HTTPTransport` 显式发送 `Accept-Encoding: identity`，并对远端强制返回的 gzip 响应执行透明解压与解压后体积上限保护。服务端生成代码处理各运行时请求体预消费路径（如 PHP-FPM `enable_post_data_reading=On` 下的 form/multipart 回退、Spring 拦截器/控制器的 `getParameter` 与反射读取已解析 Part/MultipartFile，且 Query 门控/载体始终解析 `getQueryString` 以避免误消费 Body）。
4. **Java 能力校验同步**：Java CLI 与 Go Runner 共享同一套 `TrafficProfile` 校验边界，详细生成流程与进程隔离见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)。

## 验证命令

```bash
# 协议模型、传输层、脚本生成器、存储迁移、WebAPI 与 MCP 单测及护栏
just check
CGO_ENABLED=0 go test -v ./internal/nnep/... ./internal/scriptgen/... ./internal/app/... ./internal/store/... ./internal/webapi/... ./internal/mcpserver/...

# 五语言互通与真实容器集成测试
just test-interop
just lab-up && just lab-seed && just test-integration
```

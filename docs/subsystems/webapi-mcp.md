# WebAPI 与 MCP 服务端

NoOne 对本机前端提供基于 Go 标准库 `net/http` 的回环 WebAPI，对外部 AI 客户端提供本机回环 Streamable HTTP MCP 服务端。两者共享 `internal/app` 控制面服务与活动审计日志，各自实施独立的鉴权、Origin 校验与授权边界。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| WebAPI 路由注册表 | 单一声明式路由清单（`RouteSpec`），集中定义路径、类别、鉴权级别（`RouteAuth`）与审计动作（`RouteAudit`） | [`routes.go`](../../internal/webapi/routes.go) |
| WebAPI 中间件与处理器 | 回环 Host/Origin 校验、会话令牌认证（`X-NoOne-Token` 或 Cookie）、开发态浏览器会话换票、结构化错误响应、独立生成器历史持久化路由（`GET/POST /api/generator/history`、`DELETE /api/generator/history/{entryId}`）、站点分享链接生成/解析/导入路由（`POST /api/sites/share-links*`）、站点工作台配置偏好读写（`GET/PUT /api/sites/{id}/preferences`）、异步文件传输路由、站点离线缓存与操作历史重放路由、SSE 日志流（`GET /api/sites/{id}/logs/tail`）与活动分页导出 | [`webapi.go`](../../internal/webapi/webapi.go)、[`site_share.go`](../../internal/webapi/site_share.go)、[`generator_history.go`](../../internal/webapi/generator_history.go)、[`site_preferences.go`](../../internal/webapi/site_preferences.go)、[`transfers.go`](../../internal/webapi/transfers.go)、[`site_cache.go`](../../internal/webapi/site_cache.go)、[`logs_tail.go`](../../internal/webapi/logs_tail.go)、[`activity.go`](../../internal/webapi/activity.go) |
| MCP 服务端生命周期 | 回环地址绑定（`127.0.0.1` / `localhost` / `::1`）、`Start`/`Stop`/`Status` 控制、Host/Origin 拦截与 Bearer API Key 校验 | [`mcpserver.go`](../../internal/mcpserver/mcpserver.go) |
| MCP 工具集与权限矩阵 | 37 个受控 MCP 工具注册、全插件站点级作用域（`diag:read`、`port:scan`、`proc:read`、`http:send`、`container:read`、`container:manage`、`file:read`、`file:write`、`cmd:exec`、`plugin:manage`、`priv:read`、`priv:manage`）与 `allowed_roots` 白名单鉴权、原样返回站点与端点数据 | [`tools.go`](../../internal/mcpserver/tools.go) |
| 控制面审计与权限存储 | 活动日志写入、站点归档态拦截、站点分享与导入编排、异步分片文件传输任务管理、MCP 密钥轮换与站点权限管理 | [`app.go`](../../internal/app/app.go)、[`site_share.go`](../../internal/app/site_share.go)、[`transfers.go`](../../internal/app/transfers.go)、[`activity_details.go`](../../internal/app/activity_details.go) |
| 应用端点会话 | 按站点注册和复用 NNEP/2.0 `EndpointSession`，向连接检测、诊断、文件、命令和插件操作提供统一会话；站点失效时撤销会话 | [`app.go`](../../internal/app/app.go)、[`manager.go`](../../internal/comm/session/manager.go) |

## 主运行路径与状态流转

### 1. WebAPI 鉴权与路由边界

- **路由注册机制**：`Server.Routes()` 是全部 HTTP 路由的唯一注册表，覆盖工作区、活动日志、桌面窗口/主题/保存（`POST /api/windows/site/{id}` 支持可选 `mode=cached` 以缓存模式直接打开站点窗口）、站点分组、流量模板与连接密码管理（含 `PATCH /api/traffic-profiles/{id}/password`）、站点与脚本生成（`POST /api/sites` 与 `POST /api/sites/test-draft` 直接基于所选 `traffic_profile_id` 的连接密码/PSK 运行，不再强制依赖 `draft_id`；`POST /api/scripts/file-to-memory` 文件马转无文件注入生成；`POST /api/sites/share-links`、`POST /api/sites/share-links/parse` 与 `POST /api/sites/share-links/import` 提供 `noone://site/v1/...` 自包含分享链接批量生成、混合文本解析冲突预检及可配置分组/代理/冲突合并策略的站点导入；`GET/POST /api/generator/history` 与 `DELETE /api/generator/history/{entryId}` 持久化读写独立生成器历史记录，历史追加请求体上限 `16 MiB`）、站点工作台配置偏好（`GET/PUT /api/sites/{id}/preferences`，其中 `connection` 分类连接偏好经 `store.ValidateSiteConnectionPreferences` 校验 URL 池、策略与上传拆分大小后原样持久化）、诊断快照、站点缓存摘要（`GET /api/sites/{id}/cache/summary`）、风险端口检测与分类预设及扫描历史读取（`GET /api/portscan/catalog`、`GET/POST /api/portscan/presets`、`PATCH/DELETE /api/portscan/presets/{id}`、`POST /api/portscan/presets/reset`、`POST /api/sites/{id}/portscan`、`GET /api/sites/{id}/portscan/history`）、进程与端口关联采集及快照历史（`POST /api/sites/{id}/procnet`、`GET /api/sites/{id}/procnet/history`、`DELETE /api/sites/{id}/procnet/history/{entryId}`）、HTTP 调试器（`POST /api/sites/{id}/http-repeater`、`GET/POST /api/sites/{id}/http-repeater/history`，请求体上限 `12 MiB`，历史追加上限 `16 MiB` 以持久化完整响应体，经 `handleHTTPRepeater` / `resolveHTTPRepeaterRequest` 收口默认 `GET`、`http://` 协议补全、超时与响应上限钳制及缺省 `insecure_tls=true` 后再传入内部显式校验层 `httprepeater.SendRequest`）、日志流、文件管理及目录/文件内容缓存与异步分片传输（`/api/sites/{id}/files/cache/*`、`/api/sites/{id}/files/transfers*`、`POST /api/sites/{id}/files/attributes`）、终端命令与持久化历史（`POST /api/sites/{id}/cmd/exec`、`GET /api/sites/{id}/cmd/history`）、Java 容器组件管理与历史（`POST /api/sites/{id}/java-container`、`POST /api/sites/{id}/java-container/remove`、`GET /api/sites/{id}/java-container/history`、`DELETE /api/sites/{id}/java-container/history/{entryId}`）、权限状态、提权/降权与偏好配置（`GET /api/sites/{id}/privilege`、`POST /api/sites/{id}/privilege/elevate`、`POST /api/sites/{id}/privilege/unelevate`、`PUT /api/sites/{id}/privilege/preferences`）、插件管理及状态快照/操作历史缓存（`/api/sites/{id}/plugins/cache`）、OPSEC 模式状态与开关（`GET/PUT /api/opsec`）与 MCP 管理共 119 条路由。
- **异步文件传输管理**：`POST /api/sites/{id}/files/transfers/upload`（上限 `512 MiB`）与 `POST /api/sites/{id}/files/transfers/download` 立即返回 `202 Accepted`，同步 `POST /api/sites/{id}/files/upload` 上限 `32 MiB`，超限请求统一返回 `413 payload_too_large`；下载响应头统一使用 RFC 5987 `filename*` 编码非 ASCII 文件名并兼容 Windows 远端路径基名。后台由 `internal/app/transfers.go` 按站点并发上限执行分片传输（入队与重试前校验非 Body `TrafficProfile` 载体编码上限、同路径 `workspace` 下载互斥串行、支持 `chunk_size` / `chunk_max_retries`（`0–10`，默认 `3`）/ `checksum_algorithm` / `verify_checksum` / `overwrite` 参数、单分片瞬时故障自动退避重试与 `retry_count` 统计、中途失败保留断点与 `resumable` / `resume_offset` 状态以便 `POST /api/sites/{id}/files/transfers/{taskId}/retry` 默认从失败分片续传或通过 `restart=true` 丢弃断点从头重传、取消/删除/清理/历史裁剪时同步回收本地 `.part` 与远端残留临时分片、站点归档自动取消与删除等待清理及产物导出/桌面原生保存 `FilePathSaver`）。
- **传输升降级与日志追踪路由**：`POST /api/sites/{id}/transport/upgrade` 接收可选 `preferred`，调用 `Service.UpgradeSiteTransport` 完成按需 Stage、协议协商并持久化 `preferred_stream_mode`；`POST /api/sites/{id}/transport/downgrade` 调用 `Service.DowngradeSiteTransport` 关闭 Mux、卸载目标端扩展并清空 `preferred_stream_mode`。两者均要求会话鉴权、站点未归档，返回站点、`active_transport` 与 `candidate_transports`，分别记录 `site.transport.upgrade`、`site.transport.downgrade` 审计。`GET /api/sites/{id}/logs/tail`（鉴权 `RouteAuthSession`、审计 `log.tail`）接收查询参数 `path`、`offset`、`limit`（默认 `16 KiB`、上限 `64 KiB`）与 `follow`，以 SSE 推送 `LogTailChunk` JSON；已手动升级持久流时优先调用 `OpenStream("log.tail")`，否则自动回退为每秒轮询声明式 `CallAPI("log.tail")`，原始日志分块直接原样透传。
- **三级鉴权模型（`RouteAuth`）**：
  - `RouteAuthPublic`：仅限 `GET /api/workspace`。
  - `RouteAuthDevOrigin`：仅限 `POST /api/dev/session`，且仅在启用 `-dev-url` 时开放，要求请求 `Origin` 匹配配置的回环开发地址并携带 `X-NoOne-Dev-Entry` 头。
  - `RouteAuthSession`：其余全部 API 路由，要求以恒定时间比对通过会话令牌（`X-NoOne-Token` 请求头或会话 Cookie）。
- **Host 与 Origin 护栏**：非回环 `Host` 返回 `403 forbidden_host`；非回环且非桌面端来源（macOS/Linux 为 `mygo://localhost`，Windows WebView2 为 `http://mygo.localhost`）的 `Origin` 返回 `403 forbidden_origin`；`OPTIONS` 预检仅面向上述桌面端来源放行。

- **OPSEC 模式与 NO OPSEC 告警**：工作区级 `OPSEC` 模式默认开启（`app_settings.opsec_enabled` 缺省视为 `1`，由 `store.GetOpsecEnabled` 提供 fail-safe 默认；`GET /api/opsec` 返回 `{enabled, policy_version, operations}`，`PUT /api/opsec` 接收 `{enabled: bool}` 并持久化）。`internal/opsec` 维护 NO OPSEC 操作目录（执行命令、远程写/上传/删除/创建目录/重命名/修改文件属性、文件传输重试、端口扫描、HTTP 重放、Java 容器遍历与组件移除、提权/降权、插件加载/卸载/执行）及 WebAPI 路由/MCP 工具映射。启用时，`Server.Handler()` 会对命中 NO OPSEC 路由的响应设置 `X-NoOne-OPSEC: no-opsec` 与 `X-NoOne-OPSEC-Operation: <operation-id>` 头（禁用后不再设置）；前端把该响应头转为全局明确告警并显示操作名称。MCP 工具描述对 NO OPSEC 工具加 `[NO OPSEC]` 前缀，Handler 通过请求上下文向 tool handler 注入 OPSEC 状态，成功结果附加 `opsec_warning` 与 `opsec_operation` 字段（仅 OPSEC 开启且工具被分类为 NO OPSEC 时）。`GET /api/opsec` 为只读豁免错误探针，`PUT /api/opsec` 的错误探针登记于 WebAPI 护栏测试。

### 2. 应用业务会话

`Service` 从站点上下文取得 PSK、`SiteBaseID`、代理、TLS、TLS/JA3 指纹配置（`tls_fingerprint`、`tls_ja3`）、自定义 Header/Query 和 `TrafficProfile`，通过 `session.Manager` 注册或复用端点会话，且不执行脱敏。WebAPI 站点视图（`siteView`）与 MCP `formatMCPSite` 均原样输出 `tls_fingerprint` 与 `tls_ja3`，`siteView` 额外输出计算后的 `effective_tls_fingerprint`、`effective_tls_ja3_hash`、`host_os`（优先提取最新诊断快照的 `host` 与 `container` 容器识别信息，尚无快照时回退已握手站点的 `capabilities.runtime.os`）与 `runtime_info`（优先提取最新诊断快照的 `runtime.language_version`/`container`/`sapi_or_host`，尚无快照时回退 `capabilities.runtime.version`/`container`）。站点 Endpoint URL 支持 `http://`、`https://`、`ws://`、`wss://`（禁止内嵌凭据和 Query 参数，Scheme 统一规范为小写），WebAPI 站点视图输出对应的 `protocol`（`none`/`http`/`https`/`ws`/`wss`）与 `tls_mode`（`none`/`http`/`https_*`/`ws`/`wss_*`）。连接检测和诊断使用握手及声明式 API，文件管理和命令执行使用插件调用，插件加载、列表与卸载使用同一实例缓存。常规 HTTP 站点默认保持 `unary_http`，仅经升降级路由或 MCP 工具调用 `UpgradeSiteTransport` / `DowngradeSiteTransport`；成功升级后持久化 `preferred_stream_mode`，后续在 `CheckConnection` / `ConnectSite` 建连时自动恢复流通道（拨号失败则退回 `unary_http` 保持在线），降级后清除该记忆。原生 WebSocket 站点（`ws://`/`wss://` 或 `host_track=java_raw_ws`）接入通道本身即为流式 WebSocket 协议，无需协议升降级，在 `CheckConnection` / `ConnectSite` / `TestDraftConnection` 建连阶段直接初始化 WebSocket 持久流并持久化最新端点能力。`fsmanager` 和 `cmdexec` 保留分块、校验、超时及取消语义，NTLV Map/List 只在旧诊断和测试边界转换为兼容表示。站点失效或删除会调用 `RevokeSite`，阻止旧会话继续请求。

`Service.ExecCommand` 在调用 `cmdexec` 前通过 `privilege.BindCommandSession` 显式绑定 `identity`（`original` / `elevated`，缺省 `original`），响应保留 `privilege` 元数据（含实际身份标签 `identity_label`）并写入 `cmd_exec_history.privilege_json`，供终端历史在刷新后按实际执行身份显示 `username@cwd` 前缀。`priv.core` 不经通用插件入口调用；提权、状态与降权仅通过 WebAPI 权限路由、MCP 权限工具与 `app.Service` 的专用内部调用路径完成。

### 3. Streamable HTTP MCP 服务端与工具集

- **启动与配置**：默认监听 `127.0.0.1:18765`（可通过 `-mcp-addr` 覆盖，`-mcp-auto-start` 默认为 `true`），亦可通过 WebAPI `POST /api/mcp/start` 与 `/api/mcp/stop` 启停。`Status()` 返回实际运行地址、`configured_addr` 与已注册工具元数据。
- **工具分类与作用域**：
  - 基础工作流（持有平台密钥生效）：
    - 站点接入（`site_onboarding`）：`list_sites`、`get_site`、`create_site`、`update_site`、`download_script`、`confirm_deployment`、`export_site_share_links`、`import_site_share_links`。
    - 流量模板（`traffic_profile`）：`list_traffic_profiles`、`preview_traffic_profile`。
    - 连接与历史快照（`diagnostics`）：`connect_site`、`check_connection`、`list_snapshots`、`get_snapshot`、`upgrade_site_transport`（可选 `preferred`）、`downgrade_site_transport`。
  - 站点级插件授权（全部远端插件默认拒绝，须按站点显式授予对应 scope）：
    - 系统诊断（`diag_sys_info`，需 `diag:read`）：`collect_snapshot`。
    - 风险端口检测（`port_scan`，需 `port:scan`）：`scan_risk_ports`。
    - 进程端口采集（`proc_net`，需 `proc:read`）：`inspect_process_ports`。
    - HTTP 调试器（`http_repeater`，需 `http:send`）：`send_http_request`（面向 5 语言 `net.http_repeater` 插件，在 MCP 边界收口默认 `GET`、`http://` 协议补全、超时/响应上限钳制与缺省 `insecure_tls=true` 后调用内部显式校验层）。
    - Java 容器组件管理（`java_container`，仅 Java 站点投影）：`list_java_components`（需 `container:read`，按中间件变体与框架附加层组合枚举 `filter`、`servlet`、`listener`、`valve`、`customizer`、`websocket`、`interceptor`、`controller`、`webflux_filter`、`webflux_handler_method`、`webflux_handler_function`、`netty_handler`、`agent` 13 类组件）、`remove_java_component`（需 `container:manage`，高风险作用域，自动路由至归属层插件执行运行时卸载，支持可选 `force` 参数覆盖当前活跃入口组件卸载保护）。
    - 文件只读（`file_read`，需 `file:read` 与 `allowed_roots`）：`file_list`、`file_read`、`file_download`。
    - 文件写入（`file_write`，需 `file:write` 与 `allowed_roots`）：`file_write`、`file_upload`（要求 `local_path` 与 `content_base64` 二选一且互斥，支持 `overwrite` 控制与 `2 MiB` 内联载荷上限，匹配 MCP HTTP `4 MiB` 请求体限制）、`file_delete`。
    - 命令执行（`cmd_exec`，需 `cmd:exec`）：`exec_command`（面向 4 语言 `cmd.exec` 插件，Classic ASP 隐藏；支持 `identity` 参数并在响应中返回 `privilege`）。
    - 权限运行时（`privilege`，仅 `dotnet` 站点）：`get_site_privilege_status`（`priv:read`）、`elevate_site`（`priv:manage`）、`unelevate_site`（`priv:manage`）。
    - 远端插件管理（`plugin_manage`，需 `plugin:manage`）：`list_plugins`、`load_plugin`、`exec_plugin`、`unload_plugin`；通用工具拒绝 `priv.core` 与 `java.container.*` 内部辅助槽位，`unload_plugin` 的通配符卸载跳过 `priv.core`，卸载 `java.container` 时级联卸载已缓存的 `java.container.*` 附加层。
    - 高级 Java 目标工具箱（`target_toolkit`，仅 Java 站点投影）：`run_target_toolkit`（需 `plugin:manage`，按 `plugin_id` 调用 `archive.pack`、`net.egress_probe`、`java.memory_dump`、`java.bytecode` 或 `java.shiro_key`，`args` 按插件协议传递字符串参数，可带 `timeout_ms`；控制面统一经 `Service.ExecBuiltinPlugin` 先加载后执行）。
- **工具调用前校验、动态裁剪与站点能力投影**：按序校验回环 Host/Origin、MCP API Key 启用状态、目标站点存在性、站点未归档、站点级作用域授权与文件 `allowed_roots` 路径边界（以及本地下载 `save_as` 边界）。`tools/list` 按站点能力动态裁剪工具集：空工作区返回全量注册表以支持初始 Schema 发现；存在活跃站点时默认按所有未归档站点的能力并集过滤，请求通过 `?site_id=<id>` 查询参数或 `X-NoOne-Site-ID` 请求头指定单站点作用域时按该站点能力精确过滤（Classic ASP 隐藏全部 `file_*` 与 `exec_command` 工具，非 `dotnet` 站点隐藏权限运行时工具，非驻留、无候选流或原生 WebSocket 站点隐藏 `upgrade_site_transport` 与 `downgrade_site_transport`，未知或已归档站点仅暴露基础平台工具）；`tools/call` 仍保留全量注册表以维持未知/归档站点一致拒绝护栏并由业务层执行运行时与流能力校验。`formatMCPSite` 通过 `projectedToolsForSite` 输出 `active_transport`、`candidate_transports`、`preferred_stream_mode`、`supported_tools`、`capabilities` 与 `runtime_context`（`os`/`arch`/`work_dir`/`path_sep`/`container`/`worker_model`/`reactive`）。
- **全量明文输出**：诊断摘要、`TailLogs`、`formatMCPSite` 及 MCP 工具（`get_snapshot`、`inspect_process_ports`、`scan_risk_ports`、`send_http_request`、文件工具等）均原样返回完整站点配置与端点输出，不执行正则脱敏、掩码替换或 Prompt 注入包裹。

### 4. 结构化错误与审计日志

- WebAPI 统一通过 `writeErr` / `writeErrCode` 输出包含稳定 `error_code` 的结构化错误响应；`staticHandler` 对缺失的静态资源路径（`/assets/*` 及常见静态文件扩展名）返回 `404` 而不回退为 SPA HTML，`handleOpenSiteWindow` 白名单覆盖全部前端 `SiteTab`（含 `portscan`、`procnet`、`http_repeater`、`container` 及兼容别名 `transfers`）。
- 全部标记为 `RouteAuditRecorded` 的 WebAPI 路由与全部受控 MCP 工具调用均记录活动日志（含操作者、动作、资源 ID、结果码与原始请求详情）。

## 约束与失败行为

1. **禁止第三方路由框架**：WebAPI 仅使用标准库 `net/http` `ServeMux`，由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestNoThirdPartyHTTPRouter` 强制约束。
2. **路由与审计护栏全覆盖**：[`webapi/guardrails_test.go`](../../internal/webapi/guardrails_test.go) 的 `TestRouteRegistryIntegrity`、`TestAllAPIRoutesRequireSessionTokenExceptWorkspace`、`TestAllAPIRoutesReturnStructuredErrorCodes` 与 `TestAllAuditedAPIRoutesRecordActivity` 强制新路由登记鉴权与审计声明。
3. **MCP 回环、停止生命周期、拒绝一致性、内置插件覆盖与明文透传**：`Server.Start` 拒绝绑定非回环地址；`Server.Stop` 进入停止中状态并在 `Shutdown` 超时/取消时强制 `Close` 且等待 `Serve` 退出完毕后再允许重启；未知站点与无权限站点返回一致拒绝结果，避免枚举泄漏；每个注册在 `internal/assets/variants.go` 的内置插件（含内部插件 `priv.core`）必须同时完成 `capability_registry` 登记、MCP 工具注册（含站点级作用域）与 `projectedToolsForSite` 运行时投影；通用插件入口拒绝 `priv.core` 并返回 `internal_plugin`；`formatMCPSite` 与工具返回体完整输出原始站点字段与端点载荷。上述约束由 [`mcpserver/guardrails_test.go`](../../internal/mcpserver/guardrails_test.go)（含 `TestBuiltinPluginsCoveredByMCPTools`）全量测试覆盖。

## 验证命令

```bash
# WebAPI 与 MCP 协议契约、鉴权与审计护栏测试
CGO_ENABLED=0 go test -v ./internal/webapi/... ./internal/mcpserver/...
just check
```

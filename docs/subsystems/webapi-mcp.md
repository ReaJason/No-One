# WebAPI 与 MCP 服务端

NoOne 对本机前端提供基于 Go 标准库 `net/http` 的回环 WebAPI，对外部 AI 客户端提供本机回环 Streamable HTTP MCP 服务端。两者共享 `internal/app` 控制面服务与活动审计日志，各自实施独立的鉴权、Origin 校验与授权边界。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| WebAPI 路由注册表 | 单一声明式路由清单（`RouteSpec`），集中定义路径、类别、鉴权级别（`RouteAuth`）与审计动作（`RouteAudit`） | [`routes.go`](../../internal/webapi/routes.go) |
| WebAPI 中间件与处理器 | 回环 Host/Origin 校验、会话令牌认证（`X-NoOne-Token` 或 Cookie）、开发态浏览器会话换票、结构化错误响应、异步文件传输路由与活动分页导出 | [`webapi.go`](../../internal/webapi/webapi.go)、[`transfers.go`](../../internal/webapi/transfers.go)、[`activity.go`](../../internal/webapi/activity.go) |
| MCP 服务端生命周期 | 回环地址绑定（`127.0.0.1` / `localhost` / `::1`）、`Start`/`Stop`/`Status` 控制、Host/Origin 拦截与 Bearer API Key 校验 | [`mcpserver.go`](../../internal/mcpserver/mcpserver.go) |
| MCP 工具集与权限矩阵 | 19 个受控 MCP 工具注册、按站点作用域（`site_onboarding`、`diagnostics`、`file_read`、`file_write`）与 `allowed_roots` 白名单鉴权、响应密钥脱敏 | [`tools.go`](../../internal/mcpserver/tools.go) |
| 控制面审计与权限存储 | 活动日志写入与敏感字段脱敏、站点归档态拦截、异步分片文件传输任务管理、MCP 密钥轮换与站点权限管理 | [`app.go`](../../internal/app/app.go)、[`transfers.go`](../../internal/app/transfers.go)、[`activity_details.go`](../../internal/app/activity_details.go) |

## 主运行路径与状态流转

### 1. WebAPI 鉴权与路由边界

- **路由注册机制**：`Server.Routes()` 是全部 HTTP 路由的唯一注册表，覆盖工作区、活动日志、桌面窗口/主题/保存、站点分组、流量模板、站点与脚本生成、诊断快照、文件管理与异步分片传输（`/api/sites/{id}/files/transfers*`）、终端命令、插件管理与 MCP 管理共 70 余条路由。
- **异步文件传输管理**：`POST /api/sites/{id}/files/transfers/upload`（上限 `512 MiB`）与 `POST /api/sites/{id}/files/transfers/download` 立即返回 `202 Accepted`，同步 `POST /api/sites/{id}/files/upload` 上限 `32 MiB`，超限请求统一返回 `413 payload_too_large`；下载响应头统一使用 RFC 5987 `filename*` 编码非 ASCII 文件名并兼容 Windows 远端路径基名。后台由 `internal/app/transfers.go` 按站点并发上限执行分片传输（入队与重试前校验非 Body `TrafficProfile` 载体编码上限、同路径 `workspace` 下载互斥串行、支持 `chunk_size` / `checksum_algorithm` / `verify_checksum` / `overwrite` 参数、取消与等待在途协程退出后的安全重试/删除、站点归档自动取消与删除等待清理、历史清理与产物导出/桌面原生保存 `FilePathSaver`）。
- **三级鉴权模型（`RouteAuth`）**：
  - `RouteAuthPublic`：仅限 `GET /api/workspace`。
  - `RouteAuthDevOrigin`：仅限 `POST /api/dev/session`，且仅在启用 `-dev-url` 时开放，要求请求 `Origin` 匹配配置的回环开发地址并携带 `X-NoOne-Dev-Entry` 头。
  - `RouteAuthSession`：其余全部 API 路由，要求以恒定时间比对通过会话令牌（`X-NoOne-Token` 请求头或会话 Cookie）。
- **Host 与 Origin 护栏**：非回环 `Host` 返回 `403 forbidden_host`；非回环且非 `mygo://localhost` 的 `Origin` 返回 `403 forbidden_origin`；`OPTIONS` 预检仅面向桌面端 `mygo://localhost` 放行。

### 2. Streamable HTTP MCP 服务端与工具集

- **启动与配置**：默认监听 `127.0.0.1:18765`（可通过 `-mcp-addr` 覆盖，`-mcp-auto-start` 默认为 `true`），亦可通过 WebAPI `POST /api/mcp/start` 与 `/api/mcp/stop` 启停。`Status()` 返回实际运行地址、`configured_addr` 与已注册工具元数据。
- **工具分类与作用域**：
  - 站点接入（`site_onboarding`）：`list_sites`、`get_site`、`create_site`、`update_site`、`download_script`、`confirm_deployment`。
  - 流量模板（`traffic_profile`）：`list_traffic_profiles`、`preview_traffic_profile`。
  - 诊断（`diagnostics`）：`connect_site`、`check_connection`、`collect_snapshot`、`list_snapshots`、`get_snapshot`。
  - 文件只读（`file_read`）：`file_list`、`file_read`、`file_download`。
  - 文件写入（`file_write`）：`file_write`、`file_upload`（要求 `local_path` 与 `content_base64` 二选一且互斥，支持 `overwrite` 控制与 `2 MiB` 内联载荷上限，匹配 MCP HTTP `4 MiB` 请求体限制）、`file_delete`。
- **工具调用前校验**：按序校验回环 Host/Origin、MCP API Key 启用状态、目标站点存在性、站点未归档、站点级作用域授权与文件 `allowed_roots` 路径边界（以及本地下载 `save_as` 边界）。

### 3. 结构化错误与审计日志

- WebAPI 统一通过 `writeErr` / `writeErrCode` 输出包含稳定 `error_code` 的结构化错误响应。
- 全部标记为 `RouteAuditRecorded` 的 WebAPI 路由与全部受控 MCP 工具调用均记录活动日志（含操作者、动作、资源 ID、结果码与脱敏详情，不包含原始凭据或敏感载荷）。

## 约束与失败行为

1. **禁止第三方路由框架**：WebAPI 仅使用标准库 `net/http` `ServeMux`，由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestNoThirdPartyHTTPRouter` 强制约束。
2. **路由与审计护栏全覆盖**：[`webapi/guardrails_test.go`](../../internal/webapi/guardrails_test.go) 的 `TestRouteRegistryIntegrity`、`TestAllAPIRoutesRequireSessionTokenExceptWorkspace`、`TestAllAPIRoutesReturnStructuredErrorCodes` 与 `TestAllAuditedAPIRoutesRecordActivity` 强制新路由登记鉴权与审计声明。
3. **MCP 回环、脱敏与拒绝一致性**：`Server.Start` 拒绝绑定非回环地址；未知站点与无权限站点返回一致拒绝结果，避免枚举泄漏；`enrichMCPSite` 与工具返回体禁止透出 PSK 与敏感凭据。上述约束由 [`mcpserver/guardrails_test.go`](../../internal/mcpserver/guardrails_test.go) 全量测试覆盖。

## 验证命令

```bash
# WebAPI 与 MCP 协议契约、鉴权与审计护栏测试
CGO_ENABLED=0 go test -v ./internal/webapi/... ./internal/mcpserver/...
just check
```

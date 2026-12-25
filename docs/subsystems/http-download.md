# HTTP 文件下载（`net.http_download`）

`net.http_download` 为内置扩展插件，版本 `1.0.0`，类别 `extension`，执行模式 `in_process_payload`，风险级别 `mutating`，单次动作默认超时 `30000 ms`。目标主机直接向指定 HTTP/HTTPS 服务发起连接并将响应正文写入目标磁盘，正文不通过 NNEP 回传控制器；后台下载总时长不受单次 RPC 超时限制。

插件源码位于 [`plugins/http_download/`](../../plugins/http_download/)，控制器协议与参数校验位于 [`internal/httpdownload/`](../../internal/httpdownload/)，任务调度位于 [`internal/app/http_download.go`](../../internal/app/http_download.go)，存储位于 [`internal/store/http_download_tasks.go`](../../internal/store/http_download_tasks.go)，WebAPI 位于 [`internal/webapi/http_download.go`](../../internal/webapi/http_download.go)，MCP 工具位于 [`internal/mcpserver/http_download_tools.go`](../../internal/mcpserver/http_download_tools.go)。

## 运行时与产物

项目维护 4 份源码和 5 个嵌入产物，各产物均低于连接器单产物 262144 字节限制且无外部依赖：

| 运行时 | VariantID | 源码 | 构建产物 | 传输实现 |
| --- | --- | --- | --- | --- |
| Java | `java5-universal` | [`HttpDownloadPlugin.java`](../../plugins/http_download/java/HttpDownloadPlugin.java) | `HttpDownloadPlugin.class` | Java 5 单顶层类，手工 HTTP/1.1 Socket/SSLSocket；JDK 8+ 通过反射启用 SNI 与 NIO 原子移动；逐任务创建 TLS 上下文，不修改进程全局配置 |
| .NET | `net35-universal` / `net8-universal` | [`HttpDownloadPlugin.cs`](../../plugins/http_download/dotnet/HttpDownloadPlugin.cs) | `HttpDownloadPlugin.dll` / `HttpDownloadPlugin_net8.dll` | 共用单源码双目标；net35 使用 `TcpClient`/`SslStream`，net8 使用 `SocketsHttpHandler`/`HttpClient`，原子替换按目标框架实现 |
| PHP | `php53-universal` | [`http_download.php`](../../plugins/http_download/php/http_download.php) | `http_download.php` | PHP 5.3 单文件闭包；检测 `disable_functions`，优先 cURL，缺失时回退 `stream_socket_client`；不调用子进程函数 |
| Node.js | `node16-universal` | [`http_download.js`](../../plugins/http_download/node/http_download.js) | `http_download.js` | 单 CommonJS 文件，仅使用连接器白名单内置模块，按流背压写盘 |

Classic ASP 不提供变体与占位产物，插件列表返回 `supported=false`，执行返回 `unsupported_runtime`。运行时不支持内存常驻或使用 `ephemeral` 连接器时，Java、.NET、Node.js 自动使用分片模式。

## 执行模式

- `background`：Java、.NET、Node.js 在连接器 `memoryResident=true` 且本地缓存类型不为 `none` 时启用。控制器以 `cache=true` 调用 `start`，目标插件立即返回 `running` 并在实例内维护任务表；单实例最多 8 个活动任务，保留最近 100 条终态摘要。控制器轮询 `status`，无进展时轮询间隔由 500 ms 逐步增至 5 s，收到新进度后恢复 500 ms。
- `chunked`：PHP 固定使用，同时作为不支持内存常驻或 `ephemeral` 连接器的降级模式。控制器按 `slice_bytes=4194304`（4 MiB）与 `slice_ms=15000`（15 s）循环调用 `start`；单次调用完成一个分片、关闭文件并返回 `next_offset`，下一分片携带续传参数继续。
- 生命周期：插件卸载、缓存淘汰、目标进程回收或连接器关闭时中止网络连接并保留 `.part`。控制器在轮询收到 `task_not_found`、连接终止或自身重启对账后，将活动任务置为 `failed`、`error_code=interrupted`、`can_retry=true`，保留的 `.part` 可用于续传重试。

## 插件动作与参数

插件动作包含 `probe`、`start`、`status`、`cancel`、`list`：

- `probe`：发送 `HEAD`；服务端返回 405 或 501 时回退一次 `GET` 并请求 `Range: bytes=0-0`，仅读取响应头。返回最终 URL、状态码、响应头、`content_length`、`accept_ranges`、`etag`、`last_modified`、`filename_hint` 与重定向链，不写目标磁盘。
- `start`：校验参数、路径与覆盖策略，启动后台任务或执行一个分片。
- `status`：查询目标进度与元数据；后台任务不存在或分片模式按 `.part` 存在性与字节数计算状态。
- `cancel`：中止传输并删除对应 `.part`，不修改既有目标文件。
- `list`：返回插件实例内的活动与终态摘要，不含响应头与正文。

`args_schema` 由控制面 [`plugin_args_schema.go`](../../internal/app/plugin_args_schema.go) 单点维护，共 17 个公开参数，前端 `PluginSchemaForm`、WebAPI 与 MCP 共用控制面校验：

| 参数 | 默认值 | 约束与含义 |
| --- | --- | --- |
| `action` | `start` | `start` / `probe` / `status` / `cancel` / `list` |
| `task_id` | 自动生成 | 可选；`[A-Za-z0-9_-]{1,64}`，用于显式调用 `status` / `cancel` 或复用任务 ID |
| `url` | 无 | `start` / `probe` 必填；绝对 `http://` 或 `https://` URL，最长 8192 字节，拒绝控制字符、空白与 URL userinfo |
| `dest_path` | 无 | `start` / `status` / `cancel` 必填；目标机绝对路径，最长 4096 字节，拒绝目录、结尾分隔符、控制字符与非法文件名 |
| `overwrite` | `0` | `1` 时仅替换常规文件；目标已存在且为 `0` 返回 `already_exists` |
| `create_parents` | `0` | `1` 时在 `allowed_roots` 范围内创建缺失父目录 |
| `headers` | 空 | 每行 `Name: Value`，最多 128 行、总长 64 KiB；拒绝 CR/LF 注入及 `Host`、`Range`、`If-Range`、`Accept-Encoding`、`Proxy-Authorization` 等保留头 |
| `follow_redirects` | `1` | 关闭时 3xx 返回 `http_status_error` 并在元数据保留 `Location` |
| `max_redirects` | `5` | 整数 `0..10`；跨源重定向剥离 `Authorization`、`Cookie`、`Proxy-Authorization` |
| `connect_timeout_ms` | `10000` | 整数 `500..30000` ms |
| `read_timeout_ms` | `30000` | 整数 `500..30000` ms |
| `verify_tls` | `1` | 逐任务 TLS 隔离；关闭校验时仍发送 SNI |
| `proxy_url` | 空 | 可选 `http://host:port`；HTTP 使用 absolute-form，HTTPS 使用 `CONNECT`；拒绝内嵌 userinfo |
| `proxy_username` / `proxy_password` | 空 | HTTP 代理 Basic 认证；`proxy_url` 非空时可见，明文存储与展示 |
| `max_bytes` | `0` | 整数 `0..2^53-1`；`0` 表示不限制；超限保留 `.part`，调大后可续传 |
| `expected_sha256` | 空 | 可选 64 位十六进制 SHA-256，完成后比对 |

控制器向插件注入的内部参数包含 `resume`、`restart`、`resume_etag`、`resume_last_modified`、`expected_total_bytes`、`slice_bytes`、`slice_ms`、`allowed_roots`，这些字段不进入公开表单。

## 传输、临时文件与校验

- HTTP/1.1 请求固定发送 `GET`、`Connection: close` 与 `Accept-Encoding: identity`，不维护 Cookie Jar、不自动解压；支持 `Content-Length`、`Transfer-Encoding: chunked` 与连接关闭定界。响应头限制为单行 16 KiB、累计 128 KiB。
- 代理连接支持 HTTP absolute-form 与 HTTPS `CONNECT`，代理 Basic 凭据来自 `proxy_username` / `proxy_password`。TLS 校验策略作用于单个任务。
- 临时文件位于目标文件同目录，文件名为 `.httpdl-<task_id>.part`。路径与父目录在执行写入前校验 `allowed_roots`、符号链接/重解析点逃逸、控制字符及 Windows 保留名。
- 取消任务删除 `.part`；删除单条终态记录或清理终态记录只删除 SQLite 记录，目标文件与 `.part` 均保留。
- 续传使用 `.part` 实际大小发送 `Range: bytes=<offset>-`，存在强 `ETag` 或 `Last-Modified` 时附带 `If-Range`。收到 206 时校验起始偏移、总长度与验证器一致性；服务端不支持续传、资源变更或验证器/总长冲突时返回 `resume_invalidated` 并保留 `.part`，需要显式 `restart=1` 从零下载。
- 达到 `max_bytes` 时返回 `max_bytes_exceeded` 并保留 `.part`，调大上限后可以续传。
- SHA-256 仅在完整 `.part` 写入后流式读取一次计算，避免分片和续传阶段重复读取历史字节。校验失败返回 `checksum_mismatch`，保留 `.part` 且不替换目标文件；校验通过后关闭并同步文件，再在同目录执行原子替换。

## 状态机、SQLite 与错误映射

任务状态包含 `queued`、`running`、`canceling`、`completed`、`failed`、`canceled`。`queued` 进入 `running` 或 `canceling`，活动任务进入 `completed`、`failed`、`canceled`；重试仅接受 `failed` 与 `canceled`。

控制器约束如下：

- 每站点并发上限为 2 个活动任务；同站点规范化目标路径被活动任务占用时返回 `task_in_progress`（HTTP 409）。
- 每站点保留最近 200 条终态记录；活动任务禁止删除；列表默认 200 条、最大 500 条。
- SQLite Schema 版本为 15。`site_http_download_tasks` 保存 `id`、`site_id`、`status`、`dest_path`、`created_at`、`updated_at` 与完整 `task_json`，外键随站点删除级联清理，索引为 `idx_site_http_download_tasks_site_status_created` 与 `idx_site_http_download_tasks_site_created`。
- 应用启动时对账 `queued`、`running`、`canceling` 记录，统一置为 `failed`、`error_code=interrupted`、`can_retry=true`，并保留原请求快照与 `.part`。
- 高频 `status` 轮询与中间分片不逐次写入插件执行历史；启动、探测、取消、重试、完成与失败写入活动记录，审计与 OPSEC 映射由 WebAPI 和 MCP 层控制。

WebAPI 将 `httpdownload.Error` 映射为结构化错误信封：

| HTTP 状态 | 错误码 |
| --- | --- |
| 400 | `invalid_argument`、`invalid_path` 及未显式列出的状态类错误；取消或重试遇到不允许的状态时返回 `invalid_argument` |
| 403 | `unsupported_runtime`、`unsupported_feature`、`permission_denied`、`path_outside_allowed_roots`、`allowed_roots_required` |
| 404 | `task_not_found`、`path_not_found` |
| 409 | `task_in_progress`、`already_exists`、`too_many_tasks` |
| 422 | `max_bytes_exceeded`、`checksum_mismatch`、`resume_invalidated`、`redirect_limit_exceeded` |
| 500 | `io_error` |
| 502 | `network_error`、`tls_failed`、`proxy_connect_failed`、`http_status_error` |
| 504 | `timeout` |

`error_message` 保存原始错误全文，不执行截断或脱敏。

## WebAPI、审计与 OPSEC

WebAPI 注册 8 条 `/api/sites/{id}/http-downloads*` 路由，全部使用 `RouteAuthSession` 并执行站点存在性、归档状态与运行时检查：

| 方法与路径 | 用途 | 审计与 OPSEC |
| --- | --- | --- |
| `POST /api/sites/{id}/http-downloads` | 创建并调度下载任务，返回 202 | 审计与 OPSEC 均为 `net.http_download` |
| `POST /api/sites/{id}/http-downloads/probe` | 同步探测 URL，不创建任务 | 审计与 OPSEC 均为 `net.http_download` |
| `POST /api/sites/{id}/http-downloads/{taskId}/cancel` | 取消活动任务并删除 `.part` | 审计与 OPSEC 均为 `net.http_download` |
| `POST /api/sites/{id}/http-downloads/{taskId}/retry` | 重试失败或取消任务，可传 `restart` 与 `max_bytes` | 审计与 OPSEC 均为 `net.http_download` |
| `GET /api/sites/{id}/http-downloads` | 分页、状态筛选与汇总计数 | `RouteAuditNone`，不映射为 NO OPSEC 操作 |
| `GET /api/sites/{id}/http-downloads/{taskId}` | 读取任务完整明文详情 | `RouteAuditNone`，不映射为 NO OPSEC 操作 |
| `DELETE /api/sites/{id}/http-downloads/{taskId}` | 删除单条终态记录 | `RouteAuditNone`，不映射为 NO OPSEC 操作 |
| `POST /api/sites/{id}/http-downloads/clear` | 清理终态记录 | `RouteAuditNone`，不映射为 NO OPSEC 操作 |

取消与重试会复核创建时持久化的 `allowed_roots`。不存在 `NO OPSEC` 标头的只读与清理路由不触发 OPSEC 策略门禁；创建、探测、取消与重试在 `internal/opsec/opsec.go` 中映射为 `net.http_download`。

## MCP 工具与权限边界

MCP 暴露 3 个工具，仅向 Java、PHP、.NET、Node.js 站点投影：

| 工具 | 参数 | 权限与路径边界 | OPSEC |
| --- | --- | --- | --- |
| `start_http_download` | `site_id` 与 `start` 公开参数 | `file:write`，通过控制面与 `allowed_roots` 校验并持久化根目录，重试、取消与返回路径复核同一根目录 | `net.http_download` |
| `probe_http_download` | `site_id` 与 `probe` 公开参数 | `plugin:manage` | `net.http_download` |
| `manage_http_download` | `site_id`、`action`（`list` / `get` / `cancel` / `retry`）及任务筛选/重试参数 | `list` / `get` 需要 `file:read` 并过滤越界任务；`cancel` / `retry` 需要 `file:write` 并复核 `allowed_roots` | 仅 `cancel` / `retry` 动态映射为 `net.http_download` |

低层 `exec_plugin` 调用 `net.http_download` 时同样执行内置插件 `allowed_roots` 边界检查。`run_target_toolkit` 白名单不包含 `net.http_download`。MCP 返回与工具错误保留请求参数、代理凭据、响应头、路径、校验结果与原始错误全文。

## 前端工作台与全可见策略

`PluginsView` 选中 `net.http_download` 时渲染 [`HttpDownloadPanel.tsx`](../../frontend/src/components/plugins/HttpDownloadPanel.tsx)。面板上部复用 `PluginSchemaForm` 渲染“开始下载”与“探测 URL”；下部提供状态汇总、状态筛选、任务列表、进度、已下载/总字节、速度与 ETA，总长度未知时不显示百分比。任务操作包含取消、续传重试、从零重试、删除、清理终态记录与在文件管理器中打开父目录；选中任务展示明文请求参数、响应头、重定向链、SHA-256 校验结果、错误原文与事件时间线。面板仅在存在活动任务时按 1 秒间隔轮询。

中英文文案、OPSEC 标签、审计元数据和 MCP 工具说明同步维护。URL、自定义请求头、代理用户名与密码、响应头、任务记录、活动审计与 MCP 响应均按仓库全可见政策明文存储、返回和展示；代理密码输入框使用普通文本输入框，不引入掩码、占位符替换或外部密钥库隔离。

## 验证入口

- 控制面与插件测试：`go test -count=1 ./internal/httpdownload ./internal/store ./internal/webapi ./internal/mcpserver ./tests/integration`；插件矩阵由 `TestHTTPDownloadPluginMatrix` 与 `TestHTTPDownloadPHPSourceAndNoCurlFallback` 覆盖。
- 四语言（五产物）互操作：`./scripts/run-interop.sh` 通过本地 HTTP 服务与 `tests/interop/http_download_interop_test.go` 验证 5 个产物；缺少运行时时由脚本报告或跳过对应环境。
- 端到端：`e2e/tests/http-download.spec.ts` 使用真实本地 NNEP 目标服务与制品 HTTP 服务，覆盖探测、重定向、明文请求/响应头、流式下载、SHA-256、失败后 Range 续传、取消、从零重启、状态筛选、删除、清理记录及文件保留。
- CI：[`.github/workflows/test.yml`](../../.github/workflows/test.yml) 的 `e2e-headless` 在 Chromium 与 WebKit 矩阵运行 `tests/http-download.spec.ts`；文档、路由审计、MCP 静态授权与全可见策略由 `internal/guardrails`、`internal/webapi` 与 `internal/mcpserver` 护栏测试覆盖。

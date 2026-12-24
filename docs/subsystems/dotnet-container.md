# .NET 容器组件管理

本参考记录 .NET 运行中容器组件的分层插件、扫描与移除契约、历史缓存、权限、OPSEC、MCP 和前端离线行为。

## 四层插件与宿主桥接

`plugins/dotnet_container/` 提供 `dotnet.container.probe`、`dotnet.container.aspnet_framework`、`dotnet.container.mvc` 与 `dotnet.container.aspnet_core` 四个内部层插件，各层在 [`internal/assets/variants.go`](../../internal/assets/variants.go) 中登记 `net35-universal` 与 `net8-universal` 两个变体。控制面先运行 probe 判定宿主类型，再按探测结果调用对应层并聚合四层快照。

`connectors/dotnet/` 为 ASP.NET Framework 与 ASP.NET Core 提供宿主上下文桥接。ASP.NET Core 宿主向当前连接器注册 `HttpContext`、`IServiceProvider`、`EndpointDataSource` 与模板管理包装层；活动连接器归属由运行中的连接器实例和 `SiteBaseID` 判定，不依赖生成源码中的静态特征字符串。

内部层插件由控制面专用流程加载。公共插件列表只显示 `dotnet.container` 能力名并隐藏四个内部层；通用插件加载、卸载、预置与执行入口拒绝整个 `dotnet.container` 插件族及内部层，操作必须通过专用 WebAPI、MCP 或工作台进入。

## 组件能力矩阵

| 宿主 | 组件类型 | 列举 | 运行期操作 | 定位字段 |
| --- | --- | --- | --- | --- |
| `iis_aspnet` | `http_module` | 支持 | 可变注册可移除，静态配置只读 | `name` |
| `iis_aspnet` | `http_handler` / `http_handler_factory` | 支持 | 可变注册可移除，静态配置只读 | `name`、`route_pattern` 或 `url_pattern` |
| `iis_aspnet` | `mvc_route` | 支持 | 从运行时路由集合移除 | `name` 或 `route_pattern` |
| `iis_aspnet` | `mvc_controller` / `mvc_action` | 支持 | 只读 | `class_name` |
| `iis_aspnet` | `mvc_filter` | 支持 | 从可变成员集合移除 | `class_name` |
| `iis_aspnet` | `virtual_path_provider` | 支持 | 从可变异步链摘除 | `class_name` |
| `aspnet_core` | `middleware` | 支持 | 模板包装层逻辑停用，固化管线只读 | `name` 或 `class_name` |
| `aspnet_core` | `endpoint` | 支持 | 可变数据源移除并触发变更令牌 | `route_pattern` 或 `name` |
| `aspnet_core` | `mvc_controller` / `mvc_action` | 支持 | 只读 | `class_name` |
| `aspnet_core` | `mvc_filter` | 支持 | 可变集合移除，固化集合只读 | `class_name` |
| `aspnet_core` | `startup_filter` | 支持 | 只读 | `class_name` |

组件条目包含 `id`、`type`、`application_path`、`scope`、`name`、`class_name`、`assembly_name`、`assembly_path`、`assembly_on_disk`、`declared`、`runtime_registered`、`is_dynamic`、`order`、`url_pattern`、`route_pattern`、`http_methods`、`removal_mode`、`active_endpoint`、`suspicious` 与 `anomaly_reasons`。异常分析覆盖 `no_assembly_on_disk`、`missing_code_source`、`dynamic_assembly`、`undeclared_runtime_module`、`undeclared_runtime_handler`、`undeclared_runtime_middleware`、`undeclared_runtime_endpoint`、`wildcard_route` 与 `active_connector_component`。

运行时操作只改变当前宿主进程内存中的注册、管线或数据源。删除和停用不会修改 `web.config`、`applicationHost.config`、项目文件或程序集文件，不回收应用程序池，也不重启进程。应用程序池回收或进程重启后，由配置文件和启动代码声明的组件恢复。接口返回的 `rollback_guide` 说明重新验证组件缺失与恢复注册的步骤。

`force=true` 只确认断开命中活动连接器的组件会话。只读组件、受保护组件、类型或定位校验、`application_path` 规范化和跨层所有权检查继续生效；`force` 不绕过这些约束。

## WebAPI、权限与 OPSEC

| 接口 | 说明 |
| --- | --- |
| `POST /api/sites/{id}/dotnet-container` | 扫描当前宿主并返回聚合快照，接受可选 `application_path` 与 `container_type` 过滤 |
| `POST /api/sites/{id}/dotnet-container/remove` | 移除或逻辑停用单个可变组件，成功返回重新聚合后的快照与 `removed=true` |
| `GET /api/sites/{id}/dotnet-container/history` | 查询站点历史，支持 `limit`、`include_response=all|latest|none` 与 `entry_id` |

接口仅接受 `runtime = dotnet` 的站点。`application_path` 不接受控制字符、反斜杠、查询串、片段或 `..` 路径段。快照包含 `container_type`、`server_info`、`contexts`、`components`、各类型统计、`suspicious_count` 与 `duration_ms`。

WebAPI 复用会话鉴权与 `container:read` / `container:manage` 站点作用域。列表与移除分别记录审计动作 `dotnet.container.list` 与 `dotnet.container.remove`；历史读取不写审计。OPSEC 定义同名操作，并覆盖对应 WebAPI 路由与 MCP 工具，禁用 OPSEC 时移除操作会在执行前被门控拒绝。

## MCP

`list_dotnet_components` 使用 `container:read`，接受 `site_id`、可选 `application_path` 与 `container_type`。`remove_dotnet_component` 使用 `container:manage`，接受组件类型、应用路径、作用域、可选定位字段与 `force`。

两个工具的类别均为 `dotnet_container`，只对 `.NET` 站点出现在工具投影中。调用时继续执行 `mcp_site_permissions`、站点存在性检查、参数校验与活动连接器保护；`force` 语义与 WebAPI 一致。

## 历史、缓存与离线回放

Schema 14 新增 `site_dotnet_container_history`，保存列表、移除与失败记录，包括行为、目标摘要、容器类型、`server_info`、各组件计数、耗时、错误与完整响应快照。单站点默认保留 50 条，最大查询 200 条。`GET .../history` 可按 `all`、`latest`、`none` 裁剪响应体，或按 `entry_id` 精确读取一条记录。

站点缓存摘要新增 `dotnet_container` 计数。在线扫描与移除后的重新聚合结果写入历史，前端切换到离线缓存模式后禁用扫描和删除，允许从历史下拉框回放最新或指定快照，并继续执行本地类型过滤、异常过滤、搜索与详情查看。历史响应与组件详情按全明文策略返回和显示。

## SQLite Schema 14 迁移

[`internal/store/store.go`](../../internal/store/store.go) 当前 `SchemaVersion = 14`。从 Schema 13 升级时按以下顺序执行：

1. 对数据库执行 `PRAGMA wal_checkpoint(TRUNCATE)`。
2. 用 `VACUUM INTO` 生成 `<db>.schema14.<unixnano>.bak`，文件权限设为 `0600`。
3. 通过只读连接执行 `PRAGMA integrity_check` 校验备份。
4. 执行 Schema 14 迁移，并重建 `generator_history` 以放开 `mode = 'dotnetgen'`。
5. 任一步失败时校验备份并以原子替换方式恢复原数据库，同时清理陈旧 WAL/SHM 文件。
6. 成功后仅保留最新一份 `schema*.bak` 迁移备份。

备份内容为升级前的 Schema 13 数据库。`generator_history` 通过 `generator_history_migration` 临时表复制全部列、删除旧表、重命名新表并重建索引，既有 `builtin` 与 `javagen` 历史行保持不变。

## 前端工作台与验证

`DotNetContainerView` 提供宿主与上下文信息、组件表格、类型过滤、仅异常过滤、搜索、详情侧栏、历史选择、扫描、`force` 确认、只读状态、回滚指引与离线缓存模式。站点导航只在 Java 与 .NET 运行时显示容器入口；.NET 页面加载 .NET 专用快照结构并复用 `container:read` / `container:manage` 权限模型。

后端测试覆盖规范化、四层聚合、异常分析、稳定排序与去重、SQLite Schema 14 备份迁移、WebAPI、MCP 投影、OPSEC、缓存摘要和真实 ASP.NET Core 宿主。Playwright E2E 使用从高级生成器工作台预览响应提取的真实源码构建 ASP.NET Core 8 宿主，加载真实 `net8-universal` 插件，验证扫描、过滤、搜索、详情、历史、活动连接器 `force`、Endpoint 摘除、Middleware 逻辑停用、只读保护和进程停止后的离线缓存回放。

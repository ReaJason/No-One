# 数据库管理（`db.manager`）

本参考记录数据库管理子系统跨运行时协议约束、驱动兼容边界、权限与存储策略以及靶场验证前提；历史设计方案见 [database-manager.md](../archive/database-manager.md)。

## 架构与协议边界

- **控制面集中方言、插件零方言耦合**：方言目录查询、标识符引用、参数占位符生成、连接串/JDBC URL 构造、SQL 词法拆分与只读分类统一实现于 [`internal/dbmanager/`](../../internal/dbmanager/)；五语言内置插件 `db.manager`（版本 `1.0.0`，6 个变体登记于 [`variants.go`](../../internal/assets/variants.go)）仅承担驱动加载、连接/会话管理、参数绑定执行、类型化结果编码与字节预算截断。
- **帧预算与非 Body 载体钳制**：单次结果 JSON 默认字节预算为 512 KiB（超过 512 字节且压缩更小时启用 Gzip 并置 `z="g"`，Classic ASP 保持明文）；SQL `NULL` 与字面量文本 `"NULL"` 分别编码为 JSON `null` 与字符串，二进制单元格编码为 `{"$bin", "size", "truncated"}`。未升级持久流且使用非 Body `TrafficProfile`（Header/Cookie/Query，单帧 4096 字节上限）时，控制面在发包前预检上行体积并钳制下行预算，超限直接返回 `payload_exceeds_carrier_limit`。
- **会话亲和与并发取消**：有状态运行时（Java、.NET、Node.js Wire）将 `sid` 与目标 Worker 的 `(EndpointID, BootInstanceID)` 绑定，多实例漂移立即返回 `worker_affinity_lost` 且禁止在活动事务或游标期间静默重建会话。HTTP/HTTPS 站点的数据库查询、变更、游标与 `cancel` 调用显式使用 `ForceUnary` 绕过持久流同步队列；原生 `ws://`/`wss://` 站点不具备独立取消通道，`capabilities.cancel` 置为 `false`。无状态运行时（PHP、Classic ASP、Node.js CLI）通过单次批量原子事务（`atomic=true`）替代跨请求交互事务。

## 五语言驱动与运行时兼容

- **Java（`java5-universal`）**：单顶层类 [`DbManagerPlugin.java`](../../plugins/db_manager/java/DbManagerPlugin.java) 遵守 Java 5 字节码主版本 49 约束。驱动按显式 `driver` → 目标 `libs` 中 `META-INF/services/java.sql.Driver` → 引擎候选类 → `DriverManager` 顺序解析；按规范化 JAR 路径与文件指纹复用 `URLClassLoader`，加载前跳过 `META-INF/versions/` 校验目标类文件主版本与 `java.class.version`，不兼容时返回 `driver_jvm_incompatible`。驱动 JAR 由目标机提供或经文件传输上传，不随插件嵌入。
- **Node.js（`node16-universal`）**：[`db_manager.js`](../../plugins/db_manager/node/db_manager.js) 零第三方依赖，内置 MySQL v10 与 PostgreSQL v3 Wire 协议（需要连接器放行内置 `tls` 模块），SQLite 依赖目标主机 `sqlite3` CLI（缺失返回 `cli_missing`），Oracle/DM/openGauss/GaussDB/Kingbase/SQL Server 仅在显式配置 CLI 路径时以原始脚本文本模式执行并关闭结构化行变更。
- **PHP（`php53-universal`）**：[`db_manager.php`](../../plugins/db_manager/php/db_manager.php) 按扩展优先级探测（`mysqli`/`pdo_mysql`、`pgsql`/`pdo_pgsql`、`oci8`/`pdo_oci`、`sqlsrv`/`pdo_sqlsrv`、`sqlite3`/`pdo_sqlite`、`pdo_odbc`/`odbc`），请求级连接无状态执行。
- **.NET（`net35-universal` / `net8-universal`）**：通过 `System.Data.Common` 反射加载目标机 ADO.NET Provider 或 ODBC；`net8-universal` 使用 `AssemblyLoadContext` 解析目标目录依赖。
- **Classic ASP（`asp-universal`）**：[`db_manager.asp.js`](../../plugins/db_manager/asp/db_manager.asp.js) 严格 ES3 语法，经 `ADODB.Connection`/`ADODB.Command` 访问目标 IIS 已注册的 OLE DB/ODBC Provider（需与应用程序池位数一致）。

## 存储、WebAPI 与 MCP 边界

- **SQLite Schema 14 与全明文策略**：[`database.go`](../../internal/store/database.go) 维护 `database_connections`、`database_saved_queries`、`database_query_history`（单站点默认保留 200 条、含 256 KiB 结果预览供离线 `cachedMode` 只读回放）与 `database_export_jobs` 四张表，外键级联随站点删除清理，连接删除时历史/收藏/导出记录经 `ON DELETE SET NULL` 保留快照与产物。当前 `store.SchemaVersion` 为 14，跨版本升级使用 `<db>.schema14.<unixnano>.bak` 备份、只读完整性校验、失败自动恢复与最新备份保留策略。所有凭据、连接串、SQL、结果与导出文件均明文存储与返回，密码表单使用 `type="text"`。
- **WebAPI 与导出任务**：[`database.go`](../../internal/webapi/database.go) 注册 31 条 `/api/sites/{id}/database/*` 路由，覆盖连接 CRUD、会话/目录/查询/执行/游标/取消/事务、原子批量行变更 `/mutate`（要求主键或唯一键，失败回滚并返回 `failed_index`）、驱动检查、历史/收藏与后台非阻塞导出（CSV/JSON/JSONL/SQL/DDL，产物写入工作区 `exports/database/<site_id>/<job_id>.<ext>`）。站点归档、吊销、轮换密钥、删除、卸载 `db.manager` 或关闭站点窗口时同步回收活动会话与导出任务。
- **MCP 作用域与只读保护**：新增站点级作用域 `db:read` 与高风险作用域 `db:write`，共 4 个工具（`db_list_connections`、`db_inspect`、`db_query`、`db_execute`，实现于 [`tools.go`](../../internal/mcpserver/tools.go)）。MCP 工具仅接受已保存的 `connection_id`，并在调用前以站点 `allowed_roots` 校验 SQLite 文件路径与驱动路径（越界返回 `path_outside_allowed_roots`）；`db_query` 同时施加静态 SQL 词法只读分类与连接/事务级只读模式，写语句或副作用函数返回 `read_only_violation`。

## 前端工作台与端到端验证

- **三栏多标签工作台与跨工具联动**：[`DatabaseView.tsx`](../../frontend/src/components/database/DatabaseView.tsx) 为视口锁定布局，包含顶部上下文栏（连接/库/模式切换、内联事务控制、`⌘P` 快速跳转、驱动诊断与导出浮层）、左侧对象/查询簿侧栏、主画布多标签页（表浏览预览/固定标签页、筛选胶囊、`Data`/`Structure`/`DDL` 视图、原位单元格编辑与 Staged Changes 审阅提交条、独立 SQL 控制台）与右侧非模态检视栏（行记录、JSON/Hex 负载、环境诊断）。文件管理器对 `.db`/`.sqlite`/`.sqlite3` 文件提供跨标签直达入口。
- **自动化验证**：无头浏览器 E2E 位于 [`database.spec.ts`](../../e2e/tests/database.spec.ts)，在 [`.github/workflows/test.yml`](../../.github/workflows/test.yml) 的 `e2e-headless`（Chromium 与 WebKit）中运行，依赖宿主机 `sqlite3` CLI；跨语言 ABI 互通与容器全量矩阵验证分别位于 `tests/interop/` 与 `tests/integration/`。

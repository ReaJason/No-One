# 插件参数、运行日志与文件归档约定

本页记录 `plugins` 工作台与控制面的跨层约定：声明式参数 schema、一次插件运行的可观测日志、`archive.pack` 文件归档边界，以及 `net.http_download` 的 schema 与专用工作台接入。

## 1. 声明式参数 schema

`GET /api/sites/{id}/plugins` 返回的 `builtins[].args_schema` 是可选的字段数组。有 schema 的内置插件由通用表单渲染；没有 schema 的旧插件保留专用表单，自定义插件保留 key/value 参数表单。

| 字段 | 含义 |
| --- | --- |
| `key` / `label` / `description` | 参数名与 i18n 文案 key |
| `type` | `string`、`textarea`、`select`、`number`、`boolean` |
| `required` / `default` / `placeholder` | 表单必填、默认值和占位符 |
| `options[]` | `select` 的 `value` 与可本地化 `label` |
| `minimum` / `maximum` / `step` / `integer` | `number` 范围、步长和整数约束 |
| `visible_when[]` | 依赖其他参数的条件显示规则 |

`visible_when` 的每一项包含 `key`、可选的 `equals` 与 `not_equals`；同一项内为“或”，多个项之间为“且”。前端只收集当前可见字段；控制面 `normalizePluginArgs` 同样按当前可见字段应用默认值并移除隐藏字段，再执行必填、选项、布尔、数字范围与密码 UTF-8 字节长度（<= 1024 字节）校验，同时保留 `allowed_roots` / `format` 等非 schema 扩展键，因此 MCP/直调 WebAPI 也不能绕过 schema。`pluginArgsSchemaFor` 当前为 `archive.pack` 与 `net.http_download` 提供服务：`archive.pack` 的 `action` 在 `compress / list / extract` 之间切换时显示对应字段；`net.http_download` 的 `action` 在 `start / probe / status / cancel / list` 之间切换时显示 URL、目标路径、覆盖、重定向、TLS、代理、限长与校验字段。

定义在 [`internal/app/plugin_args_schema.go`](../../internal/app/plugin_args_schema.go) 单点维护（`PluginArgDefinition` / `pluginArgsSchemaFor`），前端只读服务端描述，不在表单中重复类型规则。新增插件时只需为 `pluginArgsSchemaFor` 增加 schema；专用文件上传等交互仍可保留 bespoke 表单覆盖。`net.http_download` 在声明式表单之外提供专用下载工作台，覆盖任务列表、详情与操作区。

## 2. 插件运行日志与状态

`POST /api/sites/{id}/plugins/exec` 的成功响应增加 `run_id`、`status`、`started_at`、`finished_at` 与 `logs[]`。每个日志条目有单调 `seq`、UTC 时间 `at`、`phase`、`level`、英文原始 `message` 和可选 `data`。

阶段顺序：`prepare`（参数准备/校验）→ `artifact`（内置载荷就绪，含 variant/字节数）→ `dispatch`（向目标发送 `plugin_exec`，含 runtime、timeout、参数）→ `response`（目标响应：runtime/cache_hit/duration_ms/result）→ `complete` 或 `error`。目标错误/传输错误会把 `run_log` 放进 action history 的 request；成功时日志随 response 持久化。UI 在运行中展示 `Running + 已耗时` 的 live 状态条；完成后在结果卡下方显示时间线、可展开的步骤数据、`Run ID` 和状态徽章；历史详情展开后复用同一时间线。

日志不执行脱敏；参数、目标响应与结果均按 NoOne 全可见策略保存和返回。

## 3. 文件归档（archive.pack）

`file.archive` 请求支持 `paths[]` 多文件/多目录、`level 0..9`、`include_root`、`overwrite` 与 `password`（ZipCrypto，传统 PKZIP）。`archive.pack` 作为扩展插件同样可在插件工作台执行 `compress / list / extract`，并提供同样的 `password` 参数。密码为空保持明文 ZIP；密码错误的解压返回 `invalid_password`，未提供密码返回 `password_required`。

### 本地预检

- 前端 `analyzeArchivePlan` 在提交前即提示：输出等于源、输出位于源目录内、源路径重叠、重复源路径；输出等于源为阻断错误，其余为警告。`POST /files/archive` 在控制面也执行同样的路径级检查并返回 `warnings[]`，阻止输出等于源。
- 目标端 `archive.pack` 始终跳过符号链接、跳过归档输出与临时文件、按去重后的 entry name 收录，避免自包含/符号链接循环。真正的文件系统遍历以目标端 canonicalize 结果为准；前端/控制面只做尽量提前的轻量预检。

### 加密实现兼容性

四个运行时（Java / PHP / .NET / Node.js）均实现传统 PKZIP ZipCrypto 的加密与解密（12 字节加密头、同时兼容常规 CRC32 高字节与 Bit-3 Data Descriptor DOS Time 高字节校验、明文 UTF-8 密码且长度限制统一为 <= 1024 UTF-8 字节）；目录条目不加密。无密码执行 `list` 遇到加密符号链接时仅标记该条目为不安全，不阻断整个归档列举。Java 与 .NET 加密写入与解密均采用 32 KiB 流式读写（Java 保持单个 `.class` 兼容 Java 5 基线，无明文落盘），PHP 保持 PHP 5.3 语法基线并采用无 32 位溢出的分半整数运算，.NET 同时覆盖 net35 与 net8 变体。

## 4. 内部插件族隔离

`dotnet.container` 由 `dotnet.container.probe`、`dotnet.container.aspnet_framework`、`dotnet.container.mvc` 与 `dotnet.container.aspnet_core` 四个内部层插件组成，各层提供 `net35-universal` 与 `net8-universal` 变体。公共插件列表只展示 `dotnet.container` 能力名，内部层插件不会出现在 `plugins[]` 中。控制面会拒绝通过通用插件加载、卸载、预置或执行入口直接使用 `dotnet.container` 插件族及任一内部层，读写入口固定为站点的 `.NET 容器` WebAPI、MCP 工具与工作台视图。

该隔离保证容器探测与变更始终经过专用的四层聚合、权限、OPSEC、活动连接器保护与历史记录流程。详细契约见 [.NET 容器组件管理](dotnet-container.md)。

## 5. HTTP 文件下载（`net.http_download`）

`net.http_download` 使用声明式 schema 渲染 17 个公开参数，并通过控制器注入 `resume`、`restart`、`resume_etag`、`resume_last_modified`、`expected_total_bytes`、`slice_bytes`、`slice_ms` 与 `allowed_roots`。`PluginsView` 为该插件提供专用 `HttpDownloadPanel`，任务列表、进度、详情、探测结果与日志位于同一工作台；通用 `exec_plugin` 仍可执行 `probe`、`start`、`status`、`cancel`、`list` 动作。

后台与分片模式、`.part` 与 Range 续传、SHA-256 校验、SQLite 持久化、WebAPI/MCP/OPSEC 边界和验证入口见 [HTTP 文件下载（`net.http_download`）](http-download.md)。

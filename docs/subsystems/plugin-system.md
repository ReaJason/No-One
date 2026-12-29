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

定义在 [`internal/app/plugin_args_schema.go`](../../internal/app/plugin_args_schema.go) 单点维护（`PluginArgDefinition` / `pluginArgsSchemaFor`），前端只读服务端描述，不在表单中重复类型规则。新增插件时只需为 `pluginArgsSchemaFor` 增加 schema；专用文件上传等交互仍可保留 bespoke 表单覆盖。当前 `archive.pack`、`net.http_download`、`desktop.screenshot`、`java.shiro_key` 与 `java.memory_dump`（v1.1.0，`info / histogram / dump`）均由声明式 schema 驱动渲染；`net.http_download` 在声明式表单之外提供专用下载工作台，覆盖任务列表、详情与操作区。

### 1.1 前端扩展目录去重、缓存水位与 Java 脚本插件

- **去重目录归属与运行时过滤**：[`pluginCatalog.ts`](../../frontend/src/components/plugins/pluginCatalog.ts) 维护 `WORKBENCH_PLUGIN_OWNERS`，将已拥有专属工作台的 `java.bytecode`（归属 `java_exec`）、`java.memory_dump`（归属 `java_inspector`）与 `archive.pack`（归属 `files`）从 `PluginsView` 扩展/自定义目录中去重；同时 `getExtensionPlugins` 仅展示当前站点 `supported=true` 的官方扩展插件，不向操作界面渲染跨运行时或目标平台不支持的扩展卡片（后端 `GET /api/sites/{id}/plugins` 的 `builtins[]` 仍完整返回并填充 `unsupported_reason`，以兼容 API/MCP）；顶部展示连接器 16 槽 LRU 缓存水位条（接近上限时高亮提示）。
- **Java 脚本插件分组**：在 Java 站点的 `PluginsView` 左侧目录中新增本地工作区「脚本插件 (Scripted Plugins)」分组（存储于 `localStorage`，由 [`javaRecipes.ts`](../../frontend/src/lib/java/javaRecipes.ts) 管理持久化与 JSON 导入/导出）。操作者可在 `JavaExecView` 将任意 Java 片段及其自定义 `PluginArgDefinition[]` 保存为脚本插件，随后在 `PluginsView` 中统一通过 `PluginSchemaForm` 渲染参数并调用 `POST /api/sites/{id}/java-exec/snippet/run`（表单值传入 `params`）执行，明文回显返回值、`stdout`、`stderr` 与运行日志，并支持就地编辑与删除。

## 2. 插件运行日志与状态

`POST /api/sites/{id}/plugins/exec` 的成功响应增加 `run_id`、`status`、`started_at`、`finished_at` 与 `logs[]`。每个日志条目有单调 `seq`、UTC 时间 `at`、`phase`、`level`、英文原始 `message` 和可选 `data`。

阶段顺序：`prepare`（参数准备/校验）→ `artifact`（内置载荷就绪，含 variant/字节数）→ 可选 `carrier`（Non-Body 响应载体强制关闭内联时记录）→ `dispatch`（向目标发送 `plugin_exec`，含 runtime、timeout、参数）→ `response`（目标响应：runtime/cache_hit/duration_ms/result）→ `complete` 或 `error`。对于 `desktop.screenshot` 含内联图像的响应，`response` 日志保留除 `image_base64` 外的完整 `result` 标量元数据，完整明文 `image_base64` 保存在响应顶层 `result.image_base64`，避免单条历史记录双倍存储大体积图像。目标错误/传输错误会把 `run_log` 放进 action history 的 request；成功时日志随 response 持久化。UI 在运行中展示 `Running + 已耗时` 的 live 状态条；完成后在结果卡下方显示时间线、可展开的步骤数据、`Run ID` 和状态徽章；历史详情展开后复用同一时间线。

日志不执行脱敏；参数、目标响应与结果均按 NoOne 全可见策略保存和返回。

## 3. 文件归档（archive.pack）

`file.archive` 请求支持 `paths[]` 多文件/多目录、`level 0..9`、`include_root`、`overwrite` 与 `password`（ZipCrypto，传统 PKZIP）。`archive.pack` 作为扩展插件同样可在插件工作台执行 `compress / list / extract`，并提供同样的 `password` 参数。密码为空保持明文 ZIP；密码错误的解压返回 `invalid_password`，未提供密码返回 `password_required`。

### 本地预检

- 前端 `analyzeArchivePlan` 在提交前即提示：输出等于源、输出位于源目录内、源路径重叠、重复源路径；输出等于源为阻断错误，其余为警告。`POST /files/archive` 在控制面也执行同样的路径级检查并返回 `warnings[]`，阻止输出等于源。
- 目标端 `archive.pack` 始终跳过符号链接、跳过归档输出与临时文件、按去重后的 entry name 收录，避免自包含/符号链接循环。真正的文件系统遍历以目标端 canonicalize 结果为准；前端/控制面只做尽量提前的轻量预检。

### 加密实现兼容性

四个运行时（Java / PHP / .NET / Node.js）均实现传统 PKZIP ZipCrypto 的加密与解密（12 字节加密头、同时兼容常规 CRC32 高字节与 Bit-3 Data Descriptor DOS Time 高字节校验、明文 UTF-8 密码且长度限制统一为 <= 1024 UTF-8 字节）；目录条目不加密。无密码执行 `list` 遇到加密符号链接时仅标记该条目为不安全，不阻断整个归档列举。Java 与 .NET 加密写入与解密均采用 32 KiB 流式读写（Java 保持单个 `.class` 兼容 Java 5 基线，无明文落盘），PHP 保持 PHP 5.3 语法基线并采用无 32 位溢出的分半整数运算，.NET 同时覆盖 net35 与 net8 变体。

## 4. 内部插件族隔离

- **`dotnet.container`**：由 `dotnet.container.probe`、`dotnet.container.aspnet_framework`、`dotnet.container.mvc` 与 `dotnet.container.aspnet_core` 四个内部层插件组成，各层提供 `net35-universal` 与 `net8-universal` 变体。公共插件列表只展示 `dotnet.container` 能力名，内部层插件不会出现在 `plugins[]` 中。控制面会拒绝通过通用插件加载、卸载、预置或执行入口直接使用 `dotnet.container` 插件族及任一内部层，读写入口固定为站点的 `.NET 容器` WebAPI、MCP 工具与工作台视图。详细契约见 [.NET 容器组件管理](dotnet-container.md)。
- **`java.container` 分拆插件族**：按中间件与框架拆分为单类 Java 1.5（major `49`）内部插件并由 [`javacontainer.go`](../../internal/javacontainer/javacontainer.go) 统一路由（拒绝通用插件 API 直接装载或执行）。除基础 Servlet/Spring/WebFlux/Netty/Agent 探测层外，新增 4 个独立扩展容器插件：
  - [`TomcatExtContainerPlugin.java`](../../plugins/java_container/java/TomcatExtContainerPlugin.java)（变体 `java5-tomcat-ext`，内部 ID `java.container.tomcat_ext`，覆盖 Tomcat Upgrade 等扩展组件）；
  - [`JettyExtContainerPlugin.java`](../../plugins/java_container/java/JettyExtContainerPlugin.java)（变体 `java5-jetty-ext`，内部 ID `java.container.jetty_ext`，覆盖 Jetty Handler 等扩展组件）；
  - [`JavaRpcContainerPlugin.java`](../../plugins/java_container/java/JavaRpcContainerPlugin.java)（变体 `java5-rpc`，内部 ID `java.container.rpc`，覆盖 Dubbo Filter、Dubbo Exporter、Dubbo Service、Triple Service、gRPC Interceptor/Service）；
  - [`JavaSchedulerContainerPlugin.java`](../../plugins/java_container/java/JavaSchedulerContainerPlugin.java)（变体 `java5-scheduler`，内部 ID `java.container.scheduler`，覆盖 XXL-JOB Handler 与 Quartz Job）。
- **`priv.core` 内部提权运行时（含 Java Windows 变体）**：[`variants.go`](../../internal/assets/variants.go) 为 `priv.core` 提供三个 Windows 专属变体——Java 基线变体 `java5-windows`（[`PrivCorePlugin.java`](../../plugins/priv_core/java/PrivCorePlugin.java)，bytecode major `49`，单顶层类，经持久化 RTHP v2 协议拉起暂存的 `native_helper.exe` 的 `HLP_MODE_PRIV_BROKER` 模式 `6`）以及 .NET 变体 `net35-universal` 与 `net8-windows`。`priv.core` 同样受内部插件隔离保护，仅可通过 `/api/sites/{id}/privilege/*`、MCP `elevate_site`/`unelevate_site` 与站点提权面板访问。

该隔离保证容器探测、组件变更与提权代理始终经过专用的聚合、权限、OPSEC、活动连接器保护与历史记录流程。

## 5. HTTP 文件下载（`net.http_download`）

`net.http_download` 使用声明式 schema 渲染 17 个公开参数，并通过控制器注入 `resume`、`restart`、`resume_etag`、`resume_last_modified`、`expected_total_bytes`、`slice_bytes`、`slice_ms` 与 `allowed_roots`。`PluginsView` 为该插件提供专用 `HttpDownloadPanel`，任务列表、进度、详情、探测结果与日志位于同一工作台；通用 `exec_plugin` 仍可执行 `probe`、`start`、`status`、`cancel`、`list` 动作。

后台与分片模式、`.part` 与 Range 续传、SHA-256 校验、SQLite 持久化、WebAPI/MCP/OPSEC 边界和验证入口见 [HTTP 文件下载（`net.http_download`）](http-download.md)。

## 6. 桌面截图（desktop.screenshot）

`desktop.screenshot` 版本 `1.0.0`，分类 `extension`，默认超时 `60000ms`。插件通过 `probe` 上报目标图形会话与显示器拓扑，通过 `capture` 生成全分辨率 PNG、写入目标文件并按条件返回内联数据。WebAPI 通过通用 `POST /api/sites/{id}/plugins/exec` 执行，MCP 提供 `capture_desktop` 并保留 `exec_plugin` 入口。

### 运行时与变体

| 运行时 | 状态 | 变体 | 实现 | 运行条件 |
| --- | --- | --- | --- | --- |
| Java | 支持 | `java5-universal`（基线，bytecode major 49） | `plugins/desktop_screenshot/java/DesktopScreenshotPlugin.java`，产物 `dist/plugins/DesktopScreenshotPlugin.class` | JVM 含 `java.desktop` 与 `javax.imageio`，且存在可访问图形会话 |
| .NET | Windows 支持 | `net35-windows`（基线）、`net8-windows` | `plugins/desktop_screenshot/dotnet/DesktopScreenshotPlugin.cs`，产物 `DesktopScreenshotPlugin.dll`、`DesktopScreenshotPlugin_net8_win.dll` | Windows 交互桌面会话；两个变体均限定 `OSFamilies=["windows"]` |
| PHP | 不支持 | 无 | 无源码与产物 | 控制面返回 `unsupported_runtime`，MCP 不投影 `capture_desktop` |
| Node.js | 不支持 | 无 | 无源码与产物 | 控制面返回 `unsupported_runtime`，MCP 不投影 `capture_desktop` |
| Classic ASP | 不支持 | 无 | 无源码与产物 | 控制面返回 `unsupported_runtime`，MCP 不投影 `capture_desktop` |

`GET /api/sites/{id}/plugins` 对五个运行时均返回该插件描述符。Java 目标返回 `supported=true`；Windows .NET 目标返回 `supported=true` 与匹配变体；PHP、Node.js、Classic ASP 返回 `supported=false`、`size_bytes=0`、`unsupported_reason=unsupported_runtime`；非 Windows .NET 返回 `unsupported_reason=unsupported_platform`；.NET 目标无法从握手能力或诊断快照解析 OS 时返回 `unsupported_reason=target_os_unknown`。

通用插件加载（`POST /api/sites/{id}/plugins/load`）、通用插件执行、MCP `load_plugin` / `exec_plugin` 与 MCP `capture_desktop` 在发送目标请求前完成运行时与变体预检。不支持的运行时返回 `unsupported_runtime`；.NET 非 Windows 目标或 OS 未知目标返回 `unsupported_platform`。预检拒绝不向目标发送网络请求。

### 参数与声明式 schema

| 参数 | 类型 | 默认值 | 可见条件 | 约束与语义 |
| --- | --- | --- | --- | --- |
| `action` | `select` | `probe` | 始终 | `probe`、`capture`；必填 |
| `target` | `select` | `primary` | `action=capture` | `primary` 主屏、`all` 所有显示器外接矩形、`display` 按索引选择 |
| `display_index` | `number` | `0` | `action=capture` 且 `target=display` | 整数 `0..32`，取自 `probe.displays_json[].index`；捕获时按实时拓扑校验 |
| `output_path` | `string` | 空 | `action=capture` | 显式 PNG 目标路径；为空且未配置 `allowed_roots` 时写入运行时临时目录并返回 `temporary=1`；配置 `allowed_roots` 后必填 |
| `overwrite` | `boolean` | `0` | `action=capture` | `0` 遇到已存在文件返回 `already_exists`；`1` 仅替换校验通过的常规文件 |
| `inline` | `boolean` | WebAPI 与 `exec_plugin` 为 `1`；`capture_desktop` 为 `0` | `action=capture` | 原始 PNG 字节数不超过 `max_inline_bytes` 时返回 `image_base64` |
| `max_inline_bytes` | `number` | `262144` | `action=capture` 且 `inline=1` | 整数 `1024..524288`；按原始 PNG 文件字节数判定 |
| `allowed_roots` | `string` | 空 | 不渲染为表单字段 | 换行分隔的允许根列表，由控制面或 MCP 从站点授权注入；控制面与目标端双重校验 |

控制面 `normalizePluginArgs` 应用默认值、隐藏字段剔除、枚举、布尔、整数与范围校验。`action=probe` 时自动移除隐藏的捕获参数。`allowed_roots` 属于 schema 外扩展键，校验不通过时在任何目标请求之前拒绝执行。

### probe 与 capture 返回契约

`probe` 成功时返回 `ok=1`、`action=probe`、`runtime`、`language_version`、`os_name`、`os_arch`、`supported`、`available`、`reason_code`、`headless`、`desktop_module_present`、`session_state`、`display_count`、`displays_json`、`dpi_source`、`permission_hint`、`duration_ms`。.NET 另返回 `session_id`、`interactive_window_station`、`input_desktop_accessible`、`input_desktop_name`。环境不可用时仍返回 `ok=1`、`supported=0`、`available=0` 与结构化 `reason_code`，显示器列表为空。

`displays_json` 的每个元素包含 `index`、`id`、`primary`、`x`、`y`、`width`、`height`、`dpi`、`scale_factor`、`dpi_source`。`all` 目标使用所有显示器边界的外接矩形，支持副屏位于主屏左侧或上方产生的负坐标。

`capture` 成功时返回 `ok=1`、`action=capture`、`runtime`、`reason_code=""`、`target`、`display_index`、`path`、`temporary`、`width`、`height`、`dpi`、`scale_factor`、`dpi_source`、`mime_type=image/png`、`file_size`、`sha256`、`inline_included`、`inline_skipped_reason`、`max_inline_bytes`、`captured_at`、`duration_ms`。`display_index` 对 `primary` 与 `display` 返回实际索引，对 `all` 返回 `-1`。满足内联条件时附带 `image_base64`，否则省略该字段。

`inline_skipped_reason` 取值包括空字符串、`inline_disabled`、`image_exceeds_max_inline_bytes`、`non_body_response_carrier`。捕获文件始终先完整写入目标路径，内联判断只影响响应载荷。

捕获阶段失败时目标端返回 `ok=0`、`error_code`、`error_message`、`reason_code`、`duration_ms`。控制面预检失败返回 API 错误；参数、路径与协议错误码如下：

| 错误码 | 触发条件 |
| --- | --- |
| `unsupported_runtime` | PHP、Node.js、Classic ASP 目标 |
| `unsupported_platform` | .NET 非 Windows 目标或 OS 无法解析为 Windows |
| `capability_unavailable` | Java 缺少 `java.desktop`、headless、无图形环境或无显示器 |
| `unsupported_session` | .NET Session 0、非交互窗口站、输入桌面不可访问或处于锁屏/安全桌面 |
| `permission_denied` | 屏幕录制权限拒绝、写入无权限、符号链接/重解析点穿越、`allowed_roots` 路径拒绝 |
| `display_not_found` | 显示器索引越界、主屏缺失或捕获时拓扑发生变化 |
| `invalid_input` | 枚举、布尔、整数范围、文件名、控制字符、路径格式或覆盖目标类型非法 |
| `already_exists` | `overwrite=0` 且目标文件已存在 |
| `io_error` | 创建父目录、写 `.part`、刷新或原子重命名失败；失败时清理 `.part` |
| `capture_failed` | AWT 或 GDI 捕获 API 失败或抛出异常；保留原始异常文本 |

| 原因码 | 错误码 | 场景 |
| --- | --- | --- |
| `desktop_module_missing` | `capability_unavailable` | 裁剪 JRE 缺少 `java.desktop` 或 `javax.imageio` |
| `headless_jvm` | `capability_unavailable` | JVM 以 headless 模式运行或缺少可用显示设备 |
| `no_display` | `capability_unavailable` | Linux 会话缺少 `DISPLAY` 与 `WAYLAND_DISPLAY`，或 AWT 无可枚举显示器 |
| `no_graphics_environment` | `capability_unavailable` | AWT 图形环境初始化失败 |
| `session_0` | `unsupported_session` | Windows 进程位于 Session 0 |
| `non_interactive_window_station` | `unsupported_session` | 窗口站缺少 `WSF_VISIBLE` |
| `input_desktop_unavailable` | `unsupported_session` | `OpenInputDesktop` 失败或输入桌面名称不可读取 |
| `secure_desktop` | `unsupported_session` | 当前输入桌面属于 Winlogon、LogonUI、Screen 或 Secure 安全桌面 |
| `screen_capture_permission_denied` | `permission_denied` | 系统屏幕录制权限拒绝，包含 macOS TCC 拒绝 |
| `path_required_for_allowed_roots` | `permission_denied` | 配置 `allowed_roots` 时未提供 `output_path` |
| `path_outside_allowed_roots` | `permission_denied` | `output_path` 位于允许根之外 |

Java 通过反射延迟解析 `java.awt.*` 与 `javax.imageio.ImageIO`。缺少 `java.desktop` 的 `jlink` 裁剪 JRE 能完成插件类加载并返回 `desktop_module_missing`。macOS 的 `probe` 读取 `apple.awt.UIElement` 系统属性状态并在 `permission_hint` 中提示 Dock 图标、焦点变化与 Screen Recording TCC 权限影响；Linux Wayland 会话在 `permission_hint` 中提示 X11/XWayland 混成器隔离限制；捕获被 TCC 拒绝时返回 `permission_denied` 与 `screen_capture_permission_denied`。

.NET 通过 `ProcessIdToSessionId`、窗口站可见标志、`OpenInputDesktop` 与输入桌面名称识别 Session 0、非交互窗口站、不可访问输入桌面、锁屏与 UAC 安全桌面。`probe` 返回 `supported=0`、`available=0` 与对应原因码；`capture` 返回 `unsupported_session`。GDI 捕获使用 `BitBlt` 的 `SRCCOPY | CAPTUREBLT` 包含分层窗口，PNG 由纯托管流式编码写入，不依赖 `System.Drawing.Common` 或外部包。

### 路径安全与原子写入

配置 `allowed_roots` 后，控制面先检查 `output_path` 非空且位于允许根内，MCP 拒绝时写入完整拒绝审计。目标端再次解析绝对路径、规范化和校验允许根，控制面校验结果不替代目标端校验。

目标路径拒绝控制字符、非法文件名、目录路径、`.`、`..`、Windows 尾随点或空格、Windows 保留设备名。目标端检查输出路径的所有父级组件以及每个 `allowed_roots` 根，拒绝符号链接、Windows junction 与重解析点。创建父目录后再次检查路径解析结果与允许根边界。

PNG 先写入目标目录内的唯一 `.part` 文件，完成刷新后原子移动到最终路径。`overwrite=1` 仅允许替换常规文件，目录、符号链接、junction 与重解析点均拒绝。移动失败时删除 `.part`。`sha256` 对最终完整 PNG 文件计算，`image_base64` 解码后的字节与落盘文件一致。

### Non-Body 响应载体与历史懒加载

站点的 `traffic_profile.response.carrier` 为 Header 或 Cookie 时，控制面在分发前将 `capture` 的 `inline` 强制设为 `0`。捕获成功后结果统一改写为 `inline_included=0`、`inline_skipped_reason=non_body_response_carrier` 并移除 `image_base64`，目标文件路径与完整元数据继续返回。其他响应载体按请求中的内联参数执行。

`GET /api/sites/{id}/plugins/cache` 支持 `include_response=all|latest|none` 与 `entry_id`：

| 参数 | 行为 |
| --- | --- |
| 缺省或 `include_response=all` | 返回请求、日志与完整响应 |
| `include_response=none` | 返回元数据、请求、`has_response` 与结果状态摘要（`result_ok`、`result_status`、`result_error_code`、`result_error_message`），省略完整 `response`；前端列表首屏使用此模式 |
| `include_response=latest` | 返回条目列表，仅填充最新一条具有响应的条目，并跳过更新的无响应条目 |
| `entry_id=<id>` | 仅返回当前站点中该 ID 的单条记录与完整明文响应；ID 属于其他站点或不存在时返回未找到 |

前端 `PluginsView` 首次加载使用 `include_response=none`；展开历史条目时按 `entry_id` 请求完整响应，并复用结果卡回放内联 PNG 或按路径加载文件预览。请求日志、结果 `image_base64` 与完整路径按全可见策略存储、返回和展示。

### MCP、OPSEC 与前端交付

MCP 工具 `capture_desktop` 使用站点级 `plugin:manage` 授权与站点 `allowed_roots`，未新增 scope。工具参数不包含 `allowed_roots`，控制面从站点授权注入。`inline` 在 `capture_desktop` 中默认为 `false`，默认响应仅包含目标路径、尺寸、显示器、PNG 大小与 SHA-256 元数据；显式 `inline=true` 时结果包含完整 `image_base64`，并附带 `image/png` 类型的 MCP `ImageContent` 块。

`tools/list` 与 `get_site.supported_tools` 仅在存在 Java 或 .NET 站点时投影 `capture_desktop`；PHP、Node.js、Classic ASP 站点不投影该工具。工具投影按运行时判断，非 Windows .NET 站点在执行预检时返回 `unsupported_platform`。`capture_desktop` 不加入 `run_target_toolkit` 白名单。

WebAPI `plugins/exec`、MCP `exec_plugin` 与 MCP `capture_desktop` 统一映射到 OPSEC 操作 `OperationPluginExec`（`plugin.exec`）。OPSEC 说明覆盖图形会话探测、桌面像素捕获、PNG 落盘痕迹，以及 macOS 上可能出现的 Dock 图标、焦点变化与 TCC 权限提示。

结果卡将内联 `image_base64` 解码为 Blob 并创建临时对象 URL，卸载时释放。未内联结果通过文件下载接口加载预览。文件交付动作包含保存到本地桌面、下载到工作区、浏览器下载、打开所在目录、删除目标文件与明文复制。目标文件在用户触发删除前保留。中英文文案由 `frontend/src/lib/i18n/en.ts` 与 `zh.ts` 维护，并通过 `pnpm --dir frontend run check:i18n` 校验。

截图 PNG、Base64、路径、显示器与 DPI 元数据、错误原文、运行日志、请求响应与历史记录均按全可见策略以明文保存、显示、返回和复制，不执行脱敏、遮盖、占位符替换、剪贴板清理或外部秘密库隔离。

## 7. Linux 提权与逃逸审计（`linux.priv_audit`）

`linux.priv_audit` v1.0.0（变体 `java5-linux`，源文件 [`LinuxPrivAuditPlugin.java`](../../plugins/linux_priv_audit/java/LinuxPrivAuditPlugin.java)，Java 1.5 / bytecode major `49`，限定 `OSFamilies=["linux"]`）是面向 Linux Java 站点的纯 Java 只读提权与容器逃逸态势审计插件，检查 `/proc/self/status`、挂载表与 `mountinfo`、SUID/SGID 二进制、进程与文件 Capabilities、`/etc/sudoers`、可写路径、计划任务与 systemd 单元、容器套接字/cgroup、Kubernetes ServiceAccount/RBAC 以及云厂商 IMDS 端点。

- **控制面与持久化**：服务入口位于 [`linux_audit.go`](../../internal/app/linux_audit.go)，前置校验 Java 运行时与 Linux 平台（非 Java 返回 `unsupported_runtime`，非 Linux 返回 `unsupported_platform`），审计报告持久化至 SQLite `linux_priv_audit_history` 表；WebAPI 暴露 `POST /api/sites/{id}/linux-audit` 与 `GET /api/sites/{id}/linux-audit/history`。
- **MCP 与 OPSEC**：MCP 工具 `linux_priv_audit` 要求站点级 `priv:read` 授权，支持按项筛选与可选 K8s API / Cloud IMDS 探测参数；WebAPI 与 MCP 统一映射至 OPSEC 操作 `linux.priv_audit`（`NoOpsec: true`）。所有凭据、令牌、证书、sudoers 与 IMDS 响应按全可见策略以明文存储和返回。

## 8. 交互式 PTY 终端（`cmd.pty`）

交互式 PTY 终端（`cmd.pty`）基于 NNEP/4.0 多路复用流 [`StreamTargetPTY`](../../internal/comm/mux/protocol.go)（`0x02`）在目标端拉起持久化交互式 PTY/Shell 子进程并双向流式传输终端输入、输出与窗口尺寸变更帧，会话管理位于 [`terminal_pty.go`](../../internal/app/terminal_pty.go)：

- **WebAPI 与会话生命周期**：[`routes.go`](../../internal/webapi/routes.go) 暴露 `GET /api/sites/{id}/terminal/pty`（WebSocket 升级与双向终端 I/O，支持连接内联 `resize` 帧）、`POST /api/sites/{id}/terminal/pty/{ptyId}/resize` 与 `DELETE /api/sites/{id}/terminal/pty/{ptyId}`；站点删除（`DeleteSite`）时自动关闭该站点的全部活跃 PTY 会话。
- **审计与 OPSEC**：所有 PTY 建链、窗口调整与关闭均记录 `cmd.pty` 活动审计并受 OPSEC 操作 [`OperationCmdPTY`](../../internal/opsec/opsec.go)（`cmd.pty`，`NoOpsec: true`）门控。

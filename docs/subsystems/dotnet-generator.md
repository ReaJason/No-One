# .NET Advanced Generator

本参考记录 `.NET` 高级连接器模板、目标版本档位、打包器单产物契约与生成历史约束。生成引擎位于 [`internal/dotnetgen/`](../../internal/dotnetgen/)，由纯 Go 模板渲染，不启动 `dotnet` SDK、Roslyn 或其他外部编译子进程。

## 模式与模板目录

`dotnet_options.mode` 支持 `builtin` 与 `advanced`。`builtin` 保留原有四个单文件 profile，`advanced` 使用模板目录按打包格式生成单一自包含产物。目录接口 `GET /api/dotnetgen/catalog` 使用会话鉴权且不写审计日志，返回宿主、组件、目标版本、打包器清单、参数定义、单产物元数据与部署/回滚指引模板。

`iis_aspnet` 包含 6 个组件模板（默认打包器 `aspx`，支持 `aspx`、`ashx`、`cs`）：

| 组件 | 说明 | 目标版本 |
| --- | --- | --- |
| `http_module` | IIS 集成管道 `IHttpModule` 适配器 | `net35`（默认）、`net45` |
| `http_handler` | IIS `HttpHandler`，`async: true` 选择异步适配器 | `net35`（默认）、`net45` |
| `mvc_route` | ASP.NET MVC 路由注册适配器 | `net45` |
| `mvc_controller` | ASP.NET MVC 控制器与动作适配器 | `net45` |
| `mvc_filter` | ASP.NET MVC 动作过滤器适配器 | `net45` |
| `virtual_path_provider` | `VirtualPathProvider` 适配器 | `net35`（默认）、`net45` |

`aspnet_core` 包含 5 个组件模板（仅支持单文件源码打包器 `cs`）：

| 组件 | 说明 | 目标版本 |
| --- | --- | --- |
| `middleware` | 带运行期启停状态的 `RequestDelegate` 包装层 | `net8`（默认）、`net35` 回退 |
| `endpoint` | 基于可变 `EndpointDataSource` 的端点适配器 | `net8`（默认）、`net35` 回退 |
| `mvc_controller` | Attribute Routing 控制器适配器 | `net8`（默认）、`net35` 回退 |
| `mvc_filter` | 异步 MVC 动作过滤器适配器 | `net8`（默认）、`net35` 回退 |
| `startup_filter` | 安装生成中间件的 `IStartupFilter` | `net8`（默认）、`net35` 回退 |

ASP.NET Core 模板源码始终面向 ASP.NET Core 8+ 宿主 API。`net8` 档位使用 `net8_modern` 连接器资产、`net8-universal` 变体和首选密码套件 `0x01`。`net35` 档位使用 `net35_baseline` 连接器资产、`net35-universal` 变体和首选密码套件 `0x02`，目录、API 与 UI 均将其标为回退选项。

## 选项与请求入口

`dotnet_options` 支持以下字段：

| 字段 | 说明 |
| --- | --- |
| `mode` | `builtin` 或 `advanced` |
| `container` | `iis_aspnet` 或 `aspnet_core` |
| `component` | 模板组件 |
| `target_version` | 当前模板支持的目标版本 |
| `packer` | 输出打包格式：`aspx`（IIS 内存注入脚本，默认）、`ashx`（IIS 内存注入脚本）、`cs`（单文件自包含 C# 源码） |
| `async` | 仅 `http_handler` 生效，选择异步 Handler |
| `url_pattern` | 路径型组件的请求 URL 匹配路径 |
| `route_pattern` | `mvc_route`、`mvc_controller`、`endpoint` 的路由模式 |
| `http_methods` | 允许的 HTTP 方法数组；留空时自动继承当前 `TrafficProfile` 的请求方法 |
| `action_name` | `mvc_controller` 控制器动作方法名（默认 `Invoke`） |
| `namespace` | 生成 C# 命名空间；留空时自动采样非框架受保护前缀的随机命名空间 |
| `class_name` | 生成类型名；留空时自动采样带组件职责后缀的随机类名 |
| `assembly_name` | 可选程序集名覆盖（用于 `cs` 源码部署指引中的注册片段） |

高级模式接入 `POST /api/scripts/preview`、`POST /api/sites/{id}/script`、`POST /api/sites/{id}/rotate-key` 与 MCP `download_script`。顶层 `traffic_profile` 或 `traffic_profile_id` 统一驱动请求匹配、载体编解码、响应包装和 `connection_patch`。非法宿主、组件、版本、打包器或字段组合返回 `400` 结构化错误码，轮换、下载、MCP 和历史回放保持同一套校验。

## 单产物打包器契约

每次高级生成固定仅返回 **1 个** `artifacts` 项（与 Java 高级连接器一致），包含 `filename`、`content_type`、`encoding`、`content` 与 `sha256`：

1. `aspx`（`<ClassName>.aspx`，`iis_aspnet`）：单文件 ASP.NET WebForms 内存注入脚本，内嵌组件类型与 `NoOneAspNetHandler` 连接器运行时；上传并访问一次 HTTP URL 即可在当前 `AppDomain` 内存中幂等注册组件，随后可立即删除落盘文件。
2. `ashx`（`<ClassName>.ashx`，`iis_aspnet`）：单文件 ASP.NET Handler 内存注入脚本，与 `aspx` 具备相同的幂等内存安装与删文件驻留行为。
3. `cs`（`<ClassName>.cs`，`iis_aspnet` 与 `aspnet_core`）：去重合并顶层 `using`、宿主组件类型与内嵌连接器运行时（`NoOneAspNetHandler` 或 `NoOne.Management.NoOneManagementExtensions`）的自包含单文件 C# 源码。

结果顶层 `filename`、`content`、`sha256` 与唯一产物保持一致；部署步骤、可一键复制的宿主注册代码/XML 片段与回滚步骤统一通过 `deploy_guide` 与 `rollback_guide` 字段返回，不再拆分为附加的 `.csproj`、`registration.fragment.*`、`DEPLOYMENT.md` 或 `ROLLBACK.md` 文件。所有源码、选项、SHA-256 与指引按全明文策略返回和显示。

## 工作台、历史与 MCP

`GeneratorView` 与站点配置面板在 `.NET` 运行时下提供 `builtin` / `advanced` 切换。高级表单对齐 Java 高级连接器布局：主区域仅保留宿主、组件、目标版本与单一路径/路由输入，将随机类名开关、自定义命名空间/类名、控制器动作名与异步开关收纳至折叠「构建选项」面板，并在底部选择打包格式与触发三态生成按钮；生成后直接预览、复制和下载单个产物，并可通过配对入口进入创建站点流程。

`generator_history` 当前模式约束为 `builtin`、`javagen`、`dotnetgen`。Schema 13→14 迁移通过临时表复制全部旧行、删除旧表、重命名新表并重建索引完成，既有历史记录继续可读。高级历史保存完整 `dotnet_options` 与单产物脚本，可在工作台回放并重新配对；未携带 `packer` 的旧历史条目在工作台回放时默认回填 `cs`。

MCP `download_script` 接受完整 `dotnet_options`（含 `packer`），高级模式按单文件规则写入工作区并返回单产物元数据。默认目标文件取 `<site_id>/<ClassName>.<ext>`，调用方可用 `save_as` 指定相对文件名。

## 验证边界

生成逻辑由 [`internal/dotnetgen/`](../../internal/dotnetgen/) 单元测试覆盖 11 个模板、版本矩阵、打包器校验、随机类名、流量模板方法继承、单产物 SHA-256 及全模板三打包器（`cs` / `ashx` / `aspx`）真实 `dotnet build` 编译验证。WebAPI、历史、MCP 与工作台联动由 app、WebAPI、MCP 测试及 Playwright E2E 覆盖。真实宿主集成测试与 Playwright E2E 直接使用生成的单一 `.cs` 或 `.ashx` 产物构建 ASP.NET Core 8 与 Mono 宿主后运行，不使用 API mock 或假容器数据。

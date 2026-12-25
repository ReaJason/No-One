# .NET Advanced Generator

本参考记录 `.NET` 高级连接器模板、目标版本档位、六产物契约与生成历史约束。生成引擎位于 [`internal/dotnetgen/`](../../internal/dotnetgen/)，由纯 Go 模板渲染，不启动 `dotnet` SDK、Roslyn 或其他外部编译子进程。

## 模式与模板目录

`dotnet_options.mode` 支持 `builtin` 与 `advanced`。`builtin` 保留原有四个单文件 profile，`advanced` 使用模板目录生成宿主组件。目录接口 `GET /api/dotnetgen/catalog` 使用会话鉴权且不写审计日志，返回宿主、组件、目标版本、参数定义、六产物清单与部署/回滚指引模板。

`iis_aspnet` 包含 6 个组件模板：

| 组件 | 说明 | 目标版本 |
| --- | --- | --- |
| `http_module` | IIS 集成管道 `IHttpModule` 适配器 | `net35`（默认）、`net45` |
| `http_handler` | IIS `HttpHandler`，`async: true` 选择异步适配器 | `net35`（默认）、`net45` |
| `mvc_route` | ASP.NET MVC 路由注册适配器 | `net45` |
| `mvc_controller` | ASP.NET MVC 控制器与动作适配器 | `net45` |
| `mvc_filter` | ASP.NET MVC 动作过滤器适配器 | `net45` |
| `virtual_path_provider` | `VirtualPathProvider` 适配器 | `net35`（默认）、`net45` |

`aspnet_core` 包含 5 个组件模板：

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
| `async` | 仅 `http_handler` 生效，选择异步 Handler |
| `url_pattern` | 请求 URL 匹配路径 |
| `route_pattern` | MVC 路由或端点路由模式 |
| `http_methods` | 允许的 HTTP 方法数组 |
| `action_name` | `mvc_controller` 控制器动作方法名（默认 `Invoke`） |
| `namespace` | 生成 C# 命名空间 |
| `class_name` | 生成类型名 |
| `assembly_name` | 生成项目与程序集名 |

高级模式接入 `POST /api/scripts/preview`、`POST /api/sites/{id}/script`、`POST /api/sites/{id}/rotate-key` 与 MCP `download_script`。顶层 `traffic_profile` 或 `traffic_profile_id` 统一驱动请求匹配、载体编解码、响应包装和 `connection_patch`。非法宿主、组件、版本或字段组合返回 `400` 结构化错误码，轮换、下载、MCP 和历史回放保持同一套校验。

## 六产物契约

每次高级生成固定返回 6 个 `ARTIFACTS` 项，每项包含 `filename`、`content_type`、`encoding`、`content` 与 `sha256`：

1. `GeneratedComponent.cs`：宿主组件源码。
2. `ConnectorRuntime.cs`：内嵌连接器运行时源码。
3. `GeneratedComponent.csproj`：离线构建项目配置。
4. `registration.fragment.xml` 或 `registration.fragment.cs`：IIS Module/Handler 使用 XML 注册片段，其余模板使用 C# 注册片段。
5. `DEPLOYMENT.md`：离线构建、SHA-256 校验、注册合并与 NNEP/4.0 握手步骤。
6. `ROLLBACK.md`：移除注册片段、卸载或删除程序集并恢复原注册的步骤。

结果同时保留主产物 `filename`、`content`、`sha256`，以及 `deploy_guide`、`rollback_guide`、`connector_sha256`、`site_base_id_hex`、`traffic_profile_id`、`traffic_profile_hash`、`target_tier` 与 `preferred_cipher_suite`。所有源码、选项、SHA-256 与指引按全明文策略返回和显示。

## 工作台、历史与 MCP

`GeneratorView` 在 `.NET` 运行时下提供 `builtin` / `advanced` 切换。高级表单从目录接口加载宿主、组件、目标版本与参数，展示资产档位、回退提示、六产物元数据及部署/回滚模板；生成后支持逐产物查看、复制和下载，并可通过配对入口进入创建站点流程。

`generator_history` 当前模式约束为 `builtin`、`javagen`、`dotnetgen`。Schema 13→14 迁移通过临时表复制全部旧行、删除旧表、重命名新表并重建索引完成，既有历史记录继续可读。高级历史保存完整 `dotnet_options` 与脚本，可在工作台回放并重新配对；旧内置 profile 历史保持原行为。

MCP `download_script` 接受完整 `dotnet_options`，高级模式按同一文件命名规则写入工作区并返回多产物清单。默认目标文件取主产物 `GeneratedComponent.cs`，调用方可用 `save_as` 指定相对文件名。

## 验证边界

生成逻辑由 [`internal/dotnetgen/`](../../internal/dotnetgen/) 单元测试覆盖 11 个模板、版本矩阵、参数校验、六产物 SHA-256 与真实离线编译。WebAPI、历史、MCP 与工作台联动由 app、WebAPI、MCP 测试及 Playwright E2E 覆盖。真实宿主 E2E 从工作台预览结果提取 `GeneratedComponent.cs` 与 `ConnectorRuntime.cs`，构建 ASP.NET Core 8 宿主后运行，不使用 API mock 或假容器数据。

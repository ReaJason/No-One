# 桌面运行时与前端应用

NoOne 采用同一套 React 19 + TypeScript 前端与 Go 控制面，通过条件编译支持 macOS 原生 `WKWebView`（`mygo`）、跨平台浏览器托起（`nogui` / Linux / Windows）以及无头模式（`-headless`）三种运行形态。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 启动入口与模式分发 | CLI 参数解析（`-workspace`、`-dev-url`、`-http-addr`、`-mcp-addr`、`-static-dir`、`-secret-mode`、`-headless`）、会话令牌生成与预加载脚本注入 | [`main.go`](../../cmd/noone-desktop/main.go) |
| macOS 原生桌面壳 | `!nogui && darwin` 构建入口，集成 `mygo` 窗口管理、多站点独立窗口、系统主题同步与原生保存文件对话框 | [`desktop_mygo.go`](../../cmd/noone-desktop/desktop_mygo.go)、[`windows.go`](../../cmd/noone-desktop/windows.go) |
| 无原生 GUI 运行器 | `nogui || !darwin` 构建入口，启动回环控制面并按平台调起系统默认浏览器 | [`desktop_nogui.go`](../../cmd/noone-desktop/desktop_nogui.go) |
| 前端资源嵌入层 | 通过 `-tags embedui` 将 `frontend/dist` 嵌入单一发布二进制；未带 tag 时返回 `nil` 并由 `-static-dir` 或 `-dev-url` 提供静态资源 | [`uiassets.go`](../../internal/uiassets/uiassets.go)、[`uiassets_embed.go`](../../internal/uiassets/uiassets_embed.go) |
| 前端 API 唯一入口与核心壳 | 收口全部后端 HTTP 调用、会话令牌读取与注入（桌面 `window.__NOONE__` / `<meta>` / 开发态 `sessionStorage`）、主界面、双栏设置页与类型定义 | [`api.ts`](../../frontend/src/api.ts)、[`App.tsx`](../../frontend/src/App.tsx)、[`SettingsView.tsx`](../../frontend/src/components/SettingsView.tsx)、[`types.ts`](../../frontend/src/types.ts) |
| 前端错误分类与双语 i18n | 统一错误分类与提示映射、中英文文案字典（`EN_MESSAGES` / `ZH_MESSAGES`）与静态检查脚本 | [`errors.ts`](../../frontend/src/lib/errors.ts)、[`i18n.tsx`](../../frontend/src/lib/i18n.tsx)、[`check-i18n.mjs`](../../frontend/scripts/check-i18n.mjs) |
| 前端空状态与失败态组件 | 四尺寸空状态容器（`page` / `card` / `row` / `menu`）、双色图标、线框插图与结构化失败回退 | [`EmptyState.tsx`](../../frontend/src/components/empty/EmptyState.tsx)、[`FailedState.tsx`](../../frontend/src/components/empty/FailedState.tsx)、[`EmptyIcon.tsx`](../../frontend/src/components/empty/EmptyIcon.tsx)、[`EmptyWireframes.tsx`](../../frontend/src/components/empty/EmptyWireframes.tsx)、[`ErrorDetailsDisclosure.tsx`](../../frontend/src/components/ErrorDetailsDisclosure.tsx) |
| 前端 4px 空间体系与语义配对 | `:root` 4px 步进间距令牌（`--sp-1` 至 `--sp-8`）、`@theme inline` 绑定、单调嵌套层级与 `Field` 自动 `aria-describedby` 上下文 | [`styles.css`](../../frontend/src/styles.css)、[`field.tsx`](../../frontend/src/components/ui/field.tsx)、[`spatial_guardrails_test.go`](../../internal/guardrails/spatial_guardrails_test.go) |
| WKWebView 轻击恢复 | 处理 inverted up→down 与原生 click 丢失，对按钮、链接与 Tab 等激活元素补发一次 click | [`clickRecovery.ts`](../../frontend/src/lib/clickRecovery.ts)、[`main.tsx`](../../frontend/src/main.tsx) |

## 主运行路径与状态流转

### 1. 三种启动形态与静态资源来源

| 运行形态 | 构建/启动条件 | UI 承载方式 | 会话令牌传递 |
| --- | --- | --- | --- |
| macOS 原生桌面 | 默认 `darwin` 构建（`!nogui`） | `mygo` `WKWebView` 主窗口 + 按站点打开独立工作台窗口（`desktopWindowManager`） | 预加载脚本注入 `window.__NOONE__ = { apiBaseURL, token }` |
| 跨平台单文件发布 | `-tags nogui,embedui`（或非 macOS `-tags embedui`） | `uiassets.FS()` 内存提供静态资源，自动拉起系统默认浏览器 | 同源 HTML `<meta>` / Cookie 会话 |
| 无头与自动化调试 | `-headless -secret-mode file -workspace <tmp> [-static-dir frontend/dist]`（`just headless`） | 不打开窗口或浏览器，监听回环 HTTP 服务 | 由控制面输出或开发态换票（`POST /api/dev/session`）获取 |

### 2. 多窗口与桌面能力桥接

- `desktopWindowManager` 维护主窗口与各 `siteID` 工作台窗口的映射；打开同一站点时聚焦既有窗口避免重复创建，并在窗口开关时通过事件通知主窗口同步状态。
- `SetThemeSource` 将前端主题切换（`system` / `light` / `dark`）同步到 `mygo.Theme`，`SetZoomFactor`（`POST /api/text-size`）将离散界面缩放档位（`100%` / `110%` / `115%` / `120%` / `125%` / `150%`）同步到主窗口与全部站点窗口的原生 `WKWebView`（浏览器模式回退为根元素 CSS `zoom`）；主控制中心设置视图（[`SettingsView.tsx`](../../frontend/src/components/SettingsView.tsx)，入口位于侧边栏 Footer 与顶栏并支持 `⌘,` / `Ctrl+,`）采用左侧固定导航栏与右侧独立滚动内容区的双栏布局，集中承载外观（界面语言、三态主题与浅色/深色预览卡片、预设与任意自定义十六进制强调色及 WCAG AA 浅/深色自动对比度适配、界面/等宽字体、离散界面缩放档位、日志字号及 [`appearanceSettings.ts`](../../frontend/src/lib/appearanceSettings.ts) 持久化）、全局文件传输默认参数、进程命令行正则标记规则（[`ProcessTagRulesPane.tsx`](../../frontend/src/components/settings/ProcessTagRulesPane.tsx) 与 [`processTagRules.ts`](../../frontend/src/lib/processTagRules.ts)，含内置 HIDS/可疑/常见语言运行时规则、实时命令行测试器与跨窗口同步）、风险端口分类预设管理（[`RiskPortPresetsSettings.tsx`](../../frontend/src/components/settings/RiskPortPresetsSettings.tsx) 与 [`portScanPresets.ts`](../../frontend/src/lib/portScanPresets.ts)，持久化于工作区 SQLite `port_scan_presets` 表，支持新增/编辑/删除与恢复内置默认预设，并经 `BroadcastChannel` 实时同步至所有站点工作台 [`PortScanView.tsx`](../../frontend/src/components/PortScanView.tsx)）、工作区目录与数据库备份以及关于信息（版本号、运行形态与 GitHub 仓库入口），通过 `BroadcastChannel` 与 `localStorage` 将语言、主题、外观、进程标记与传输偏好同步到全部站点窗口；`SaveFile` 与 `SaveFileFromPath` 通过互斥锁串行化原生保存对话框，以 `tmp.Sync()` 与临时文件原子替换落盘并在跨卷改名失败时回退流式覆写（`writeFileAtomically` / `copyFileAtomically`）。
- 站点工作台窗口（[`SiteWorkspaceWindow.tsx`](../../frontend/src/components/SiteWorkspaceWindow.tsx)）通过 [`useSiteTransfers.ts`](../../frontend/src/hooks/useSiteTransfers.ts) 统一承载异步文件上传/下载任务链式轮询、跨窗口自动导出幂等去重与参数配置（[`transferSettings.ts`](../../frontend/src/lib/transferSettings.ts)），在 [`FileManagerView.tsx`](../../frontend/src/components/FileManagerView.tsx) 中保持非阻塞浏览、目录拖拽拦截与文件大小预检，通过 [`FileViewerPanel.tsx`](../../frontend/src/components/file-manager/FileViewerPanel.tsx) 与 [`viewerPagination.ts`](../../frontend/src/components/file-manager/viewerPagination.ts) 为大文件提供按字节/按行分段翻页查询（上一段、下一段、首段、尾段、段号/行号跳转与分段大小切换），并将传输管理（[`FileTransfersView.tsx`](../../frontend/src/components/FileTransfersView.tsx)）作为 [`FileManagerView.tsx`](../../frontend/src/components/FileManagerView.tsx) 内的二级子视图（经工具栏入口、活动传输横幅、通知跳转或 `?tab=files&view=transfers` / 兼容 `?tab=transfers` 进入，保持文件浏览挂载状态不丢失，并在侧边栏「文件管理」入口展示活动、失败或待导出计数角标）管理队列、上传覆盖冲突确认、分片大小、MD5/SHA-256 校验开关、取消、重试与本地导出；同时提供面向全部 5 种运行时的风险端口检测视图（[`PortScanView.tsx`](../../frontend/src/components/PortScanView.tsx)），支持目标 IP 快捷填充、常见高危端口目录预设、自定义端口/范围表达式、取消扫描与按风险级别排序的结果展示，以及进程与端口关联视图（[`ProcNetView.tsx`](../../frontend/src/components/ProcNetView.tsx)），点击进入侧边栏即自动采集，双面板独立展示进程列表与端口状态并支持按 PID 双向高亮滚动定位、行内一键复制完整命令行、选中进程完整命令行详情展开与自由划选、进程命令行正则醒目标记与按标记一键筛选以及各自独立刷新。
- WKWebView 轻击恢复由 [`clickRecovery.ts`](../../frontend/src/lib/clickRecovery.ts) 在 [`main.tsx`](../../frontend/src/main.tsx) 安装一次：监听 `pointerdown`/`mousedown`/`mouseup`/`click`，处理 120ms、8px 内的 inverted up→down，以及同元素按下抬起后在下一帧或下一任务仍未收到 click 的丢失，对 `button`、`a[href]`、`[role="tab"]` 等激活元素补发一次 click；侧栏导航（`data-sidebar-nav-item="true"`）与终端按钮（`data-local-click-recovery="true"`）保留各自的局部恢复并从全局路径排除。顶栏拖窗区的 no-drag 选择器与 mygo bridge 的可交互元素列表对齐，覆盖 `[role="tab"]`、`[tabindex]`、`textarea`、`summary`、`label` 等元素。

### 3. 前端请求与状态约定

- 前端所有后端通信必须经由 [`api.ts`](../../frontend/src/api.ts)，自动附带 `X-NoOne-Token` 并将后端 `error_code` 转换为结构化 `ApiError` / `AppError`。传输操作统一调用 `upgradeSiteTransport(siteId, preferred?)` 与 `downgradeSiteTransport(siteId)`，组件不得直接发起 HTTP 请求。
- **站点传输状态与操作**：`Site` 的 `active_transport`、`candidate_transports`、`preferred_stream_mode` 与 `EndpointCapabilities.capabilities.stream_staged` / `host_track` 驱动工作台状态栏。[`siteBadges.tsx`](../../frontend/src/components/sites/siteBadges.tsx) 对普通 HTTP 站点默认展示 HTTP，手动升级或原生 WebSocket 站点（`ws://`/`wss://` 或 `host_track=java_raw_ws`）展示 WebSocket、gRPC Stream 或 HTTP Duplex。非原生 WebSocket 站点在线、未归档、具备内存驻留与候选流能力时，[`SiteWorkspaceWindow.tsx`](../../frontend/src/components/SiteWorkspaceWindow.tsx) 显示 `site-upgrade-transport-btn`，流模式激活后显示 `site-downgrade-transport-btn`；原生 WebSocket 站点本身即基于流式协议建连，不需要协议升降级，界面隐藏升降级切换按钮。操作期间禁用按钮，成功后刷新站点、广播 `sites-changed` 并在后端记住流升级偏好（再次进入站点通过进站探活自动恢复流模式，降级后清除记忆），失败时保留当前传输状态并显示结构化错误。
- 所有用户可见文本通过 [`i18n.tsx`](../../frontend/src/lib/i18n.tsx) 的 `t()` 输出，严禁在 TSX 组件中硬编码面向用户的可见文案。
- 列表、详情面板、目录树与菜单的空状态、筛选无结果（附 `aria-live="polite"` 播报与清除操作）、能力锁定与加载失败统一通过 `EmptyState` 与 `FailedState` 渲染；首次加载阶段显示与目标内容同形的 `Skeleton`，加载失败后原位切换为 `FailedState` 并将原始错误详情收敛在 `ErrorDetailsDisclosure` 折叠区内，避免裸文本或空白区域。

## 约束与失败行为

1. **桌面依赖隔离**：`nogui` 及 Linux/Windows 构建严禁链接 `github.com/egoist/mygo` 与 `github.com/ebitengine/purego`，由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestNoGUIBinaryDecoupledFromMyGo` 验证；链接器死代码消除由 `TestNothingKeepsEveryMethod` 守护。
2. **回环地址强制约束**：`-dev-url` 与回环 HTTP 监听地址均经 `isLoopbackHost` 校验（[`cmd/noone-desktop/guardrails_test.go`](../../cmd/noone-desktop/guardrails_test.go)），拒绝非回环开发源地址。
3. **前端 API 收口**：除 `frontend/src/api.ts` 外，禁止任何 `.ts`/`.tsx` 文件直接调用 `fetch` 或 `new XMLHttpRequest`，由 `TestFrontendFetchCentralizedInAPITS` 强制拦截。
4. **双语文案一致性**：[`i18n_guardrails_test.go`](../../internal/guardrails/i18n_guardrails_test.go) 的 `TestI18nCatalogCompleteness` 与 `pnpm --dir frontend run check:i18n` 共同校验 `EN_MESSAGES` 与 `ZH_MESSAGES` 键集完全对称、无重复/空值、模板占位符一致且无硬编码可见文本。
5. **4px 空间体系与语义配对**：[`styles.css`](../../frontend/src/styles.css) 定义 `--sp-1`（4px）、`--sp-2`（8px）、`--sp-3`（12px）、`--sp-4`（16px）、`--sp-6`（24px）、`--sp-8`（32px）并映射到 Tailwind `@theme inline`；[`field.tsx`](../../frontend/src/components/ui/field.tsx) 强制组内 4px（`gap-1`）与组间 12px（`gap-3`）的 1:3 接近性比例，通过 `FieldContext` 与 `useFieldDescribedBy` 将 `FieldDescription`/`FieldError` 自动绑定至控件 `aria-describedby`；[`spatial_guardrails_test.go`](../../internal/guardrails/spatial_guardrails_test.go) 拦截非网格/非令牌间距、扁平卡片嵌套及 `Field` 组内间距覆盖。

## 验证命令

```bash
# 桌面入口单测、前端单测、oxfmt/oxlint 类型感知检查、i18n 检查、TypeScript 类型检查与生产构建
just check
CGO_ENABLED=0 go test -v ./cmd/noone-desktop/...

# 无头模式联调与 Playwright E2E（含 Chromium / WebKit 兼容）
just headless
just e2e-smoke
just e2e
```

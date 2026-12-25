# NoOne

NoOne（无名）是面向异构 Web 运行时（Java、PHP、.NET、Node.js、Classic ASP）的本地桌面管理平台，基于 Go 控制面 + 跨平台原生桌面视图（`mygo`：macOS `WKWebView` / Windows `WebView2` / Linux `WebKitGTK`）+ React 19 + SQLite + 本机回环 Streamable HTTP MCP 构建，通过极简认证引导加载器按需下发零依赖连接器核心与内置插件，在 NNEP/3.0 上提供系统诊断、文件管理与命令执行。

## 文档导航

- [子系统运维参考索引](docs/subsystems/README.md)：低频发布签名、共享靶场锁与 Windows IIS 提权实验台边界说明。
- [编码 Agent 工作约定](AGENTS.md)：零脱敏策略、关键边界指针与常用构建验证命令。

## 安装

从 [GitHub Releases](https://github.com/ReaJason/No-One/releases) 下载对应平台安装包。标准版内置最小化 JRE，`-no-jre` 变体使用本机 JDK 8+；已安装的 NoOne 支持应用内自更新。

- **macOS（Apple Silicon）**：`noone-<version>-arm64.dmg`（不含 JRE：`noone-<version>-arm64-no-jre.dmg`）
- **macOS（Intel）**：`noone-<version>-amd64.dmg`（不含 JRE：`noone-<version>-amd64-no-jre.dmg`）
- **Windows**：`noone-<version>-windows-amd64.zip`（不含 JRE：`noone-<version>-windows-amd64-no-jre.zip`，需 Edge WebView2）
- **Linux**：`noone-<version>-linux-amd64.tar.gz` / `noone-<version>-linux-arm64.tar.gz`（不含 JRE：`-no-jre.tar.gz`，需 GTK 4.14+ 与 WebKitGTK 6.0）

若 macOS 阻止首次启动，将 `NoOne.app` 拖入 `/Applications` 后执行 `xattr -cr /Applications/NoOne.app`。

## 常用命令

仓库根目录提供 [justfile](justfile) 封装常用开发、构建、测试与靶场命令（macOS 可通过 `brew install just` 安装）。直接运行 `just` 查看全部命令及说明：

```bash
# 查看所有可用命令
just

# 日常桌面开发（React HMR + Go 自动重建重启，等价于 go tool mygo dev）
just dev

# 使用 mygo 构建桌面应用（等价于 go tool mygo build）
just build

# 构建 macOS .app 与 DMG（注入 Contents/Resources/javagen/ 并做 codesign/DMG 校验）
just build-javagen
just build-jre --platform darwin-arm64
just build-macos --arch arm64

# 构建 Windows 原生桌面应用（WebView2，GUI 子系统，产出 build/windows-amd64/NoOne.exe）
just build-windows

# 5 平台交叉 jlink JRE（本地/CI 缓存）与 Linux 原生桌面应用归档（WebKitGTK，产出 build/releases/noone-*.tar.gz）
just build-jre --all --fetch-jmods
just build-linux

# 开发测试专用无头模式启动（自动构建前端与零 CGO 二进制，仅用于本地浏览器联调或自动化测试）
just headless

# 全套快速护栏检查（格式检查 + Go 单测与护栏 + 前端单测 + go vet + i18n 检查 + 前端类型检查与构建）
just check

# 重建连接器/插件产物并跑五语言互通测试（需 JDK 8 + .NET 8 SDK）
just build-assets
just test-interop

# 启动四语言 Docker 靶场并运行集成测试与 Playwright E2E
just lab-up
just lab-seed
just test-integration
just e2e
```

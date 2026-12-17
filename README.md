# NoOne

NoOne（无名）是面向异构 Web 运行时（Java、PHP、.NET、Node.js、Classic ASP）的本地桌面管理平台，基于 Go 控制面 + macOS 原生 `WKWebView`（`mygo`）+ React 19 + SQLite + 本机回环 Streamable HTTP MCP 构建，通过极简认证引导加载器按需下发零依赖连接器核心与内置插件，在 NNEP/2.0 上提供系统诊断、文件管理与命令执行。

## 文档导航

- [子系统设计参考索引](docs/subsystems/README.md)：当前生效的子系统职责、事实源、运行路径、状态流转与验证命令。
- [代码规范与工程护栏](docs/code-standards.md)：架构护栏测试清单、编码与安全边界、提交前验证门槛。
- [编码 Agent 工作约定](AGENTS.md)：改动前文档核对路径、产物重建与无头联调参数。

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

# 5 平台交叉 jlink JRE（本地/CI 缓存）与按平台离线压缩包（.zip / .tar.gz + SHA256SUMS.txt）
just build-jre --all --fetch-jmods
just build-release

# 无头模式启动（自动构建前端与零 CGO 二进制，适合浏览器联调或自动化测试）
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

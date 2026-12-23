# NoOne

NoOne（无名）是面向异构 Web 运行时（Java、PHP、.NET、Node.js、Classic ASP）的本地桌面管理平台，基于 Go 控制面 + macOS 原生 `WKWebView`（`mygo`）+ React 19 + SQLite + 本机回环 Streamable HTTP MCP 构建，通过极简认证引导加载器按需下发零依赖连接器核心与内置插件，在 NNEP/3.0 上提供系统诊断、文件管理与命令执行。

## 文档导航

- [子系统运维参考索引](docs/subsystems/README.md)：低频发布签名、共享靶场锁与 Windows IIS 提权实验台边界说明。
- [编码 Agent 工作约定](AGENTS.md)：零脱敏策略、关键边界指针与常用构建验证命令。

## 下载与安装（预发布 / 正式版）

每个发布版本按系统与硬件架构提供 5 组产物，每组同时提供**标准版**（推荐，内置最小化 `jlink` JRE，零外部依赖）与 **轻量版**（`-no-jre` 后缀，体积约减半，需本机 JDK 8+，启动时自动探测或可在「设置 -> 工作区」手动指定路径）：

| 系统与硬件架构 | 推荐下载（标准版，内置 JRE） | 轻量版（宿主机 JDK 8+） | 安装与启动方式 |
| --- | --- | --- | --- |
| macOS（Apple Silicon M1–M4，`arm64`） | `noone-<version>-arm64.dmg` | `noone-<version>-arm64-no-jre.dmg` | 双击挂载 DMG 并将 `NoOne.app` 拖入 `/Applications`（或使用下方 `install.sh`） |
| macOS（Intel x86_64，`amd64`） | `noone-<version>-amd64.dmg` | `noone-<version>-amd64-no-jre.dmg` | 双击挂载 DMG 并将 `NoOne.app` 拖入 `/Applications`（或使用下方 `install.sh`） |
| Windows 10/11（x64 桌面便携版） | `noone-<version>-windows-amd64.zip` | `noone-<version>-windows-amd64-no-jre.zip` | 解压到任意可写目录后双击 `NoOne.exe` 启动（依赖系统内置 Edge WebView2，亦支持 `-headless`） |
| Linux（x86_64 / `amd64`） | `noone-<version>-linux-amd64.tar.gz` | `noone-<version>-linux-amd64-no-jre.tar.gz` | 解压后运行 `./noone -headless`（或使用下方 `install.sh` 部署至 `~/.local/bin/noone`） |
| Linux（ARM64 / `aarch64`） | `noone-<version>-linux-arm64.tar.gz` | `noone-<version>-linux-arm64-no-jre.tar.gz` | 解压后运行 `./noone -headless`（或使用下方 `install.sh` 部署至 `~/.local/bin/noone`） |

macOS 与 Linux 可通过终端安装脚本自动识别架构、下载对应 `.dmg` / `.tar.gz` 并校验 `SHA256SUMS.txt`：

```bash
# 安装预发布标准版（macOS 默认从 .dmg 安装到 /Applications/NoOne.app，无浏览器隔离属性）
curl -fsSL https://raw.githubusercontent.com/ReaJason/No-One/master/scripts/install.sh | bash -s -- --prerelease

# 安装预发布轻量版（-no-jre，使用本机 JDK 8+）
curl -fsSL https://raw.githubusercontent.com/ReaJason/No-One/master/scripts/install.sh | bash -s -- --prerelease --no-jre
```

若当前版本在 macOS 上采用 ad-hoc 签名且通过浏览器手动下载了 `.dmg`，在将 `NoOne.app` 拖入 `/Applications` 后执行以下命令清除隔离属性：

```bash
xattr -cr /Applications/NoOne.app
```

应用内更新通道（`Stable` / `Preview`）、更新代理与自定义 Java 路径可在桌面端「设置」页面配置。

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

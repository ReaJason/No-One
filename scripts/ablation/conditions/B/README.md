# NoOne

NoOne（无名）是面向异构 Web 运行时（Java、PHP、.NET、Node.js、Classic ASP）的本地桌面管理平台，基于 Go 控制面 + 跨平台原生桌面视图（`mygo`：macOS `WKWebView` / Windows `WebView2` / Linux `WebKitGTK`）+ React 19 + SQLite + 本机回环 Streamable HTTP MCP 构建，通过极简认证引导加载器按需下发零依赖连接器核心与内置插件，在 NNEP/4.0 上提供系统诊断、文件管理与命令执行。

## 文档导航

- [子系统领域判断索引](docs/subsystems/README.md)：无法由类型定义或自动化护栏单独表达的低频运维与领域边界。
- [编码 Agent 工作约定](AGENTS.md)：全量明文策略、评审边界与核心构建触发命令。

## 安装

从 [GitHub Releases](https://github.com/ReaJason/No-One/releases) 下载对应平台安装包。标准版内置最小化 JRE，`-no-jre` 变体使用本机 JDK 8+；已安装的 NoOne 支持应用内自更新。

- **macOS（Apple Silicon）**：`noone-<version>-arm64.dmg`（不含 JRE：`noone-<version>-arm64-no-jre.dmg`）
- **macOS（Intel）**：`noone-<version>-amd64.dmg`（不含 JRE：`noone-<version>-amd64-no-jre.dmg`）
- **Windows**：`noone-<version>-windows-amd64.zip`（不含 JRE：`noone-<version>-windows-amd64-no-jre.zip`，需 Edge WebView2）
- **Linux**：`noone-<version>-linux-amd64.tar.gz` / `noone-<version>-linux-arm64.tar.gz`（不含 JRE：`-no-jre.tar.gz`，需 GTK 4.14+ 与 WebKitGTK 6.0）

若 macOS 阻止首次启动，将 `NoOne.app` 拖入 `/Applications` 后执行 `xattr -cr /Applications/NoOne.app`。

## 常用命令

仓库根目录提供 [justfile](justfile) 封装常用开发、构建、测试与靶场命令，运行 `just` 查看完整清单（日常开发 `just dev`、全套快速护栏 `just check`、重建嵌入式产物 `just build-assets`）。

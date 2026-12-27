# 打包分发与验证靶场

本文记录跨平台打包元数据、本地构建脚本、签名公证凭据、GitHub Actions 流水线、共享靶场锁互斥与远程 Windows IIS 提权实验台的运行边界。

## 打包元数据与素材

`mygo.json` 集中维护应用元数据与平台配置：

- 公共字段：`name`、`slug`、`identifier`、`version`、`copyright`、`publisher`、`license`、`icon`。当前 `icon` 指向仓库根目录的 `app_icon.png`（2048×2048 正方形 RGBA PNG）。
- 发布版本规范：整体发版采用 [CalVer](https://calver.org/) 的 `YYYY.MM.MICRO` 格式（4 位年份 `2026..9999`、无前导零月份 `1..12`、无前导零当月序号 `0..65535`，可选 `-alpha.N` / `-beta.N` / `-rc.N` 预发布后缀与 `+build` 元数据）。Git 发布标签保留 `v` 前缀（如 `v2026.12.0`、`v2026.12.0-rc.1`），`mygo.json`、构建参数、应用内版本号与产物文件名不带 `v` 前缀；含预发布后缀的版本进入 `preview` 通道，正式版本同时覆盖 `stable` 与 `preview` 通道。运行时版本比较与通道清单生成兼容仓库历史 `v0.1.x` 标签，保障已发布旧客户端无缝升级至 CalVer 版本。
- Windows：`windows.displayName`、`windows.installDirName`、`windows.certificate`、`windows.signCommand`、`windows.timestampUrl`、`windows.installerInclude`。
- Linux：`linux.comment`、`linux.categories`（默认启用 `mygo` 原生 WebKitGTK 桌面视图）、`linux.formats`（当前为空数组，不生成 deb/rpm/PKGBUILD）、`linux.maintainer`、`linux.depends`。
- macOS：`macos.minimumSystemVersion`、`macos.infoPlist`、`macos.icon`、`macos.entitlements`、`macos.helperEntitlements`、`macos.formats`、`macos.notarize`。

`packaging/windows/winres.json` 是 Windows PE 资源声明模板，由 `scripts/tools/packaging` 在构建前渲染：

- `RT_GROUP_ICON`：引用 9 个尺寸的 PNG（16、20、24、32、40、48、64、128、256）。
- `RT_MANIFEST`：身份、描述、最低系统版本、执行级别、DPI 感知、长路径支持、Common Controls v6。
- `RT_VERSION`：fixed 与 StringFileInfo 字段。
- 模板 token：`@NAME@`、`@DISPLAY_NAME@`、`@IDENTIFIER@`、`@VERSION@`、`@PUBLISHER@`、`@COPYRIGHT@`、`@LICENSE@`、`@EXE_NAME@`；未知字段与未知资源类型会被严格解码拒绝。

`scripts/tools/packaging` 为纯 Go 标准库命令行工具，离线运行：

| 子命令 | 输入 | 输出与校验 |
| --- | --- | --- |
| `icons` | `mygo.json`、square master PNG | 生成 9 个尺寸的 `icon-<size>.png` |
| `windows-syso` | 配置、`winres.json`、icons 目录、架构、版本、exe 文件名 | 生成含 `RT_ICON`、`RT_GROUP_ICON`、`RT_MANIFEST`、`RT_VERSION` 的 COFF `.syso` |
| `windows-verify` | Windows PE 文件 | 校验资源树、PNG 合法性/正方形/最大 256、group 引用与 `bytesInRes`、必需 7 尺寸、manifest XML、版本资源固定签名 |
| `linux-assets` | 配置、二进制文件名、输出目录 | 生成 `<bin>.desktop` 与 512×512 `<bin>.png` |
| `update-keygen` | 输出参数 | 生成离线 Ed25519 更新签名密钥对（Base64 私钥与公钥） |
| `update-validate-key` | `NOONE_UPDATE_SIGNING_KEY`、可选 `-expected-pub`（默认读取 `internal/update.DefaultPublicKey`） | 校验私钥可解码且派生公钥与内嵌公钥一致，缺失或不匹配时非零退出 |
| `update-sign` | `SHA256SUMS.txt`、`NOONE_UPDATE_SIGNING_KEY`、可选 `-expected-pub`（默认 `internal/update.DefaultPublicKey`） | 生成并自检分离签名 `SHA256SUMS.txt.sig` |
| `update-verify` | `SHA256SUMS.txt`、`.sig`、可选 `-pub`（默认 `internal/update.DefaultPublicKey`） | 校验 Ed25519 分离签名 |
| `version-pick` | 标准输入标签列表、`-channel`、`-allow-empty` | 按 CalVer `YYYY.MM.MICRO`（兼容历史 `0.x.y`）与预发布规则选出指定通道最高版本标签（保留 `semver-pick` 兼容别名） |
| `calver-validate` | `-version` 或位置参数版本列表 | 校验裸发布版本号是否符合 `YYYY.MM.MICRO[-PRERELEASE][+BUILD]` 规范 |
| `release-notes` | 版本、仓库、GitHub 生成说明与 git 提交列表 | 渲染变更置顶、精简 `Install` 清单置底的 GitHub Release 说明 |
| `channel-manifests` | GitHub Releases JSON、输出目录 | 生成 `stable`/`preview` 通道清单与剥离安装样板后的 `notes-*.json` |

## 构建脚本与产物

`scripts/lib/packaging.sh` 提供平台归一化、版本校验、ZIP 创建与条目校验、macOS bundle 校验、JRE/JavaGen 载荷校验、PE 校验调用等共享函数。三个构建脚本与发布工作流均调用 `validate_release_version`（与 `packaging calver-validate` 一致），严格校验不带 `v` 前缀的 CalVer `YYYY.MM.MICRO[-PRERELEASE][+BUILD]`（拒绝前导零月份/序号、`dirty` 与 `git describe` 伪版本）。

### Linux 桌面应用

`./scripts/build-linux.sh [options]` 通过 `go tool mygo build` 构建零 CGO 的 Linux 原生桌面应用（GTK 4.14+ 与 WebKitGTK 6.0）：

- 支持 `--arch amd64,arm64`，启用 javagen 时标准模式按目标架构注入匹配的 `javagen/` 与 `jre/`；`--without-jre` 生成 `-no-jre` 轻量归档（保留 `javagen-cli.jar`、`lib/` 与 `manifest.json`，排除 `jre/`，运行时自动发现宿主机 JDK 8+ 或读取工作区配置路径）；`--without-javagen` 生成 BuiltinProvider-only 包。
- 构建完成后剔除 `mygo build` 自带生成的 `install.sh` 与平铺归档，校验 ELF64 架构头与 `javagen/`，通过 `scripts/tools/packaging linux-assets` 生成 `noone.desktop` 与 512×512 `noone.png`，并封装为 `<out>/releases/noone-<version>-linux-<arch>[-no-jre].tar.gz`（内置根目录 `THIRD_PARTY_NOTICES`）。
- 传入 `--without-jre` 时产物隔离构建于 `<out>/no-jre/` 并输出 `-no-jre` 后缀归档。

### Windows 桌面应用

`./scripts/build-windows.sh [options]` 通过 `go tool mygo build` 构建 WebView2 GUI 应用：

- 资源生成与 PE 校验流程复用 `scripts/tools/packaging`；`--installer` 按需保留 mygo 的 NSIS 安装器（默认关闭，CI 发布不产出），安装器生成需要 Windows 或本机 `makensis`。
- `--zip` 将桌面应用目录打包为 `<out>/<slug>-<version>-windows-<arch>.zip`（`--without-jre` 时输出 `-no-jre.zip`），ZIP 内排除 setup 安装器并校验主程序与 javagen 必需条目。
- 产物路径：`<out>/windows-<arch>/<name>.exe`、`<out>/<slug>-<version>-windows-<arch>.zip`（启用 `--zip`）、`<out>/windows-<arch>/<slug>-setup-<version>-<arch>.exe`（按需启用 `--installer`）；传入 `--without-jre` 时产物隔离构建于 `<out>/no-jre/` 并输出 `-no-jre` 后缀归档。

### macOS 应用与 DMG

`./scripts/build-macos.sh [options]` 负责构建、校验、签名、公证、装订与打包：

- 调用 mygo 时固定传入 `-skip-notarize`，公证、装订由脚本统一执行；默认仅输出 `.dmg`（应用内自更新直接通过 `hdiutil` 挂载解包 `.dmg`），ZIP 归档仅在显式传入 `--zip` 时生成。
- 校验 `Info.plist` 版本/标识符/可执行文件、`AppIcon.icns`、javagen/JRE、`codesign --verify --deep --strict`、嵌套 JRE 的 `java`、`jspawnhelper`、`.dylib` 签名，以及本机 JVM 启动。
- DMG 经 `hdiutil verify` 与签名校验；公证时提交 DMG（`--skip-dmg` 时先用 `ditto` 生成临时 ZIP 再提交），调用 `notarytool submit --wait --timeout 30m`，状态非 `Accepted` 时输出 `notarytool log` 并失败；装订 DMG 与 `.app` 按 5 次重试，全部成功时执行 `spctl` 评估，装订失败时回退 `codesign --verify`。
- 产物路径：`<out>/darwin-<arch>/<name>.app`、`<out>/darwin-<arch>/<slug>-<version>-<arch>.dmg`（传入 `--zip` 时额外输出 `<slug>-<version>-darwin-<arch>.zip`）；传入 `--without-jre` 时产物隔离构建于 `<out>/no-jre/` 并输出 `-no-jre` 后缀的 DMG。
- 可用开关：`--sign <identity>`、`--skip-dmg`、`--zip`、`--skip-zip`、`--skip-notarize`、`--skip-build-command`、`--without-jre`、`--without-javagen`。

## 签名与公证凭据

所有证书、私钥、`.p12`、`.pfx`、`.p8` 与密码仅通过本机环境变量、系统钥匙串或 GitHub Actions Secrets 注入，不提交仓库；`.gitignore` 已忽略常见证书与私钥扩展名。

| 平台 | 凭据 | 注入方式 | 行为 |
| --- | --- | --- | --- |
| macOS 签名（本机） | Developer ID Application 证书与私钥 | 导入登录钥匙串，设置 `MACOS_SIGN_IDENTITY` 或 `--sign` | 未提供身份时默认 `-` ad-hoc 签名并跳过公证 |
| macOS 签名（CI） | `.p12`（证书与私钥）Base64、密码 | Secrets：`MAC_CERTIFICATE_P12`、`MAC_CERTIFICATE_PASSWORD` | 导入临时钥匙串并自动选择 `Developer ID Application` 身份；找不到身份则失败；任务结束删除临时钥匙串 |
| macOS 公证（API Key） | App Store Connect API Key | Secrets：`APPLE_API_KEY_P8`（PEM 或 Base64）、`APPLE_API_KEY_ID`、`APPLE_API_ISSUER`；本机也可用 `APPLE_API_KEY_PATH` | 三个变量齐全时启用 notarytool API Key 认证 |
| macOS 公证（Apple ID） | Apple ID 应用专用密码 | Secrets/环境变量：`APPLE_ID`、`APPLE_APP_SPECIFIC_PASSWORD`、`APPLE_TEAM_ID` | API Key 未配置时使用；三个变量齐全才启用 |
| Windows 签名（PFX） | `.pfx` 与密码 | 本机：`mygo.json` 的 `windows.certificate` + `MYGO_WINDOWS_CERTIFICATE_PASSWORD`；CI：Secrets `WINDOWS_CERTIFICATE_PFX`（Base64）与 `WINDOWS_CERTIFICATE_PASSWORD` | CI 将 PFX 解码到 `build/signing/windows-signing.pfx` 并在临时工作区写入 `windows.certificate`；mygo 签名 exe、安装器与卸载器，CI 随后校验 Authenticode 与时间戳 |
| Windows 签名（外部工具） | 硬件令牌、云签名或自建签名机 | `mygo.json` 的 `windows.signCommand`（`%1` 代表待签文件路径），可选 `windows.timestampUrl` | 与 `windows.certificate` 互斥；适用于 signtool、Azure Trusted Signing、jsign 等外部流程 |

缺失与不完整凭据的行为：

- macOS 签名任务未配置 `MAC_CERTIFICATE_P12` 时输出警告，使用 `--sign - --skip-notarize` 生成 ad-hoc 应用。
- 使用真实签名身份但未配置任何 Apple 公证凭据时，脚本输出警告，产出已签名未公证产物。
- API Key 或 Apple ID 组内变量不完整时，脚本直接报错退出；`APPLE_API_KEY_P8` 既非 PEM 也非合法 Base64 时同样报错。
- Windows 未配置 `WINDOWS_CERTIFICATE_PFX` 时输出警告，构建未签名的 exe 与安装器；配置了 PFX 且 `mygo.json` 同时存在 `windows.signCommand` 时准备步骤报错。
- Windows 本机使用 `windows.certificate` 时由 mygo 在 Windows 上调用 `signtool`，非 Windows 上调用 `osslsigncode`；默认时间戳服务为 `http://timestamp.digicert.com`。

当前不生成 macOS `.pkg`，因此不需要 Developer ID Installer 证书；启用 `macos.formats` 中的 pkg 后才需要该证书及对应 `macos.installerIdentity`。

## GitHub Actions 流水线

CI 测试与发布流水线分为四层，由 [`scripts/ci_classify_changes.py`](../../scripts/ci_classify_changes.py) 统一按变更路径与事件类型路由：

1. **日常提交与 PR 路径分级门禁（`.github/workflows/test.yml` 与 `.github/workflows/interop-lab.yml`）**：
   - `push` 与 `pull_request` 开启 `cancel-in-progress: true` 避免连续推送队列堆积；纯文档改动仅在 `test.yml` 运行 `docs-guardrails`（`internal/guardrails` 与 `scripts/tests`）。
   - 常规代码提交在 `test.yml` 中运行 Linux Go 单测、`-race`、`frontend & linux e2e build`（产物通过 `linux-e2e-bundle` 供 E2E 与跨平台构建复用，避免重复编译），随后并行执行 `5-platform nogui build & smoke` 与 Chromium Headless E2E；仅在命中桌面壳/打包、WebKit、截图或 `javagen-cli` 路径时按需挂载 `macos-15-intel`、`windows-latest`、WebKit、Linux Xorg 图形截图与 `javagen` 任务。
   - `interop-lab.yml` 排除纯前端改动，按变更域精确触发 `5-runtime interop`、`4-runtime lab`（排除已在 `interop` 执行过的 `TestShiroKeyRealDependencyIntegration`）、`database-integration` 与 `nginx-proxy-integration`；修改 `connectors/<lang>`、`plugins/<lang>` 或跨语言矩阵公共 helper 时自动触发对应语言的容器矩阵。
2. **每日夜间自动全量回归与 Fuzz（`schedule`）**：
   - `test.yml`（每日 03:00 UTC+8）自动开启全平台构建、双浏览器 E2E、Xorg 图形截图、`javagen` 以及 `fuzz`（全仓 9 个协议/路径边界 `Fuzz*` 目标各 15s）。
   - `interop-lab.yml`（每日 03:30 UTC+8）自动开启 5 语言互通、四语言靶场、双浏览器 Lab E2E、DB/Nginx 集成及全部 24 项四语言容器矩阵（Java 15 项含 `TestTomcatRawWebSocketRealContainerWSAndWSS`、Dubbo、gRPC、Spring Cloud Gateway、XXL-JOB 与 Quartz 版本矩阵，Node 2 项、.NET 2 项、PHP 5 项），并受 `TestAllContainerMatrixSuitesRegisteredInWorkflow` 静态护栏校验与 `justfile` 同步。
3. **跨平台打包与内置 JRE/JavaGen 实弹冒烟（`.github/workflows/package.yml`）**：
   - 输入：`version`、`include_javagen`、`retention_days`、`sign_artifacts`、`macos_runner`（默认 `macos-15-intel`，规避 `macOS arm64` 托管池容量限流）。
   - 可选 Secrets：macOS 签名/公证 Secrets 与 `WINDOWS_CERTIFICATE_PFX`、`WINDOWS_CERTIFICATE_PASSWORD`。
   - 任务：`javagen`（按需构建并上传 `javagen-payload`、`javagen-jres`）、`macos`（单台 `macos_runner` 执行 `build-macos.sh --arch arm64,amd64 --skip-zip`，一次性产出双架构 DMG 并逐文件上传）、`windows-desktop`（调用 `build-windows.sh --zip`，原生校验 PE 资源并解压最终 ZIP 冒烟）、`cross-platform`（调用 `build-linux.sh` 构建 `linux-amd64,linux-arm64` 原生桌面归档并解压 `.tar.gz` 冒烟）。
   - 三端打包冒烟在启用 `include_javagen` 时均以无头模式在隔离目录启动交付二进制，通过 `/api/javagen/status` 校验标准包 `bundled_jre == true`（`-no-jre` 包 `bundled_jre == false`），并通过 `POST /api/scripts/preview` 调用内嵌 `jlink` JRE 与 `javagen-cli.jar` 真实生成一份 Tomcat Filter Base64 载荷，阻断 JRE 模块裁剪遗漏或签名/权限异常。
   - 产物命名：每个交付文件独立上传为单个 artifact，artifact 名称与最终交付文件名完全一致（`noone-<version>-<arch>[-no-jre].dmg`、`noone-<version>-windows-amd64[-no-jre].zip`、`noone-<version>-linux-<arch>[-no-jre].tar.gz`，不附加嵌套子目录且设置 `compression-level: 0`）；`release.yml` 的 `publish` 阶段通过 `pattern: 'noone-*'` + `merge-multiple: true` 平铺汇聚到 `dist/`。签名步骤受 `sign_artifacts` 控制，`false` 时始终 ad-hoc/未签名。
4. **发布门禁与分发调用方**：
   - `.github/workflows/release.yml`：默认权限保持 `contents: read`（仅 `publish` 与 `update-channels` 按需授予 `contents: write`），采用分级并发锁且全部设置 `cancel-in-progress: false`——工作流级按目标版本 `release-<v版本>` 串行化同版本重复触发（允许不同版本的 dry-run 与正式构建并行打包）；`prepare` 预检 shell 语法与核心 Go 护栏测试，并在正式发布（`push` 标签或 `workflow_dispatch` 且 `publish=true`）时调用 `packaging update-validate-key` 校验 `NOONE_UPDATE_SIGNING_KEY` 与 `internal/update.DefaultPublicKey` 匹配（`publish=false` 演练跳过该密钥门禁），解析 tag/手动输入版本、目标提交 SHA、预发布标记与 javagen 模式；`verify-ci` 核查目标提交在 GitHub Actions 上的 `Test` 与 `Interop & Lab Verification` 状态（运行中则等待完成，存在失败则阻断发布，若该提交尚未触发过 `Test` 则内联补跑 Go、前端与 5 语言互通核心回归）；`package` 同步构建标准版与 `-no-jre` 轻量版，输出 `macos_signed`/`macos_notarized`/`windows_signed` 状态；`publish` 使用任务级全局并发组 `release-publish` 串行化 GitHub Release 变更，依赖 `prepare`、`verify-ci` 与 `package` 全部通过，汇聚全部单文件桌面产物，校验产物总数（10 个双变体包或 5 个无 javagen 包）、校验全部 `.tar.gz`/`.zip` 归档完整性与 `sha256sum -c SHA256SUMS.txt`，强制使用 `NOONE_UPDATE_SIGNING_KEY` 生成并经 `update-verify` 校验 `SHA256SUMS.txt.sig`（缺失或验签失败直接阻断），确认 `dist/SHA256SUMS.txt.sig` 非空后执行 `actions/attest-build-provenance`，使用 `version-pick -channel stable -allow-empty` 计算 `latest`，通过 `packaging release-notes` 生成精简 Release 说明，并通过草稿上传重试、资产总数及 `SHA256SUMS.txt`/`SHA256SUMS.txt.sig` 存在性断言后才取消草稿发布；随后下游 `update-channels` 任务（`needs: publish`，沿用发布守卫条件，权限 `contents: write`）通过 `uses: ./.github/workflows/channels.yml` 交由可复用通道工作流同步 `channels` 孤儿分支。
   - `.github/workflows/channels.yml`：支持 `release`（`published/edited/deleted/prereleased/released`）、`workflow_dispatch` 与 `workflow_call` 三种触发入口，并在 `channels` 任务上声明 `concurrency`（`group: update-channels`、`cancel-in-progress: false`），确保发版交接与手工/事件触发的通道同步共用同一串行队列；其调用的 `./scripts/update-channels.sh`（底层复用 `packaging channel-manifests`）在 `--dry-run` 时生成一次清单，在推送 `channels` 分支的 5 次冲突重试循环中每轮均会先清空旧清单、重新通过 `gh api --paginate --slurp` 拉取实时 GitHub Releases 并重新生成 `stable.json`、`preview.json`、`notes-stable.json` 与 `notes-preview.json`，避免重试时以陈旧清单覆盖远端。
   - `.github/workflows/build-artifacts.yml`：手动触发构建产物，版本默认读取 `mygo.json`，`sign_artifacts: false`，不传递 Secrets，产物保留 3 天，不发布 Release。

### 更新签名密钥初始化

应用内自更新与离线校验使用 Ed25519 对 `SHA256SUMS.txt` 进行分离签名（`SHA256SUMS.txt.sig`）：

1. 运行 `just update-keygen` 生成密钥对。
2. 将公钥写入 `internal/update/key.go` 的 `DefaultPublicKey` 变量并提交代码。
3. 将私钥配置为仓库 Secret `NOONE_UPDATE_SIGNING_KEY`。
4. macOS 当前采用 ad-hoc 签名时，自更新允许 `TeamIdentifier` 从空迁移至未来的 Apple Developer ID Team ID，并在后续拒绝降级或切换至其他 Team ID。

## 素材与凭据清单

| 项目 | 形式与位置 | 用途 | 当前状态与缺失时行为 |
| --- | --- | --- | --- |
| 应用图标母图 | 仓库根目录 `app_icon.png`（正方形 PNG） | 生成 macOS ICNS、Windows 9 尺寸图标、Linux 512 图标 | 已提供，可继续构建 |
| 公共与法律元数据 | `mygo.json`、`packaging/windows/winres.json` | 包标识、发布者、版权、许可证、Windows 版本信息、Linux 桌面项 | 已按当前仓库信息填充；发布前核对主体名称与许可证真实值 |
| macOS 签名证书 | Base64 `.p12` 与密码，Secrets `MAC_CERTIFICATE_P12`、`MAC_CERTIFICATE_PASSWORD` | Developer ID 签名与公证前置条件 | 未提供时回退 ad-hoc |
| macOS 公证凭据 | API Key `.p8` + Key ID + Issuer，或 Apple ID + 应用专用密码 + Team ID | Apple notarytool 公证与装订 | 未提供时产出已签名未公证产物；组内不完整时报错 |
| Windows 签名证书 | Base64 `.pfx` 与密码，Secrets `WINDOWS_CERTIFICATE_PFX`、`WINDOWS_CERTIFICATE_PASSWORD` | Authenticode 签名 exe、安装器与卸载器 | 未提供时产出未签名产物 |
| Windows 外部签名命令 | `windows.signCommand` 与可选 `windows.timestampUrl` | 硬件令牌/云签名/自建签名机 | 使用托管 runner 时保持未配置；使用外部签名时需自备签名工具与运行环境 |
| NSIS 安装器素材 | `windows.installerInclude` 指向的 `.nsh`，以及脚本引用的 EULA/位图文件 | 自定义安装页面、许可协议、回调宏 | 未提供时使用 mygo 默认安装器模板 |
| macOS DMG 与权限素材 | `macos.dmgTitle`、`macos.entitlements`、`macos.helperEntitlements`、`macos.icon` | 配置 DMG 卷名、entitlements、应用图标 | 默认无需额外文件；卷图标复用 `AppIcon.icns`，自定义 DMG 背景与布局需扩展 `scripts/build-macos.sh` |
| macOS 26 原生图标 | Icon Composer `.icon`（需 Xcode 26 `actool`）或预编译 `Assets.car` 或分尺寸 `.icns` | 配置 `macos.icon` 使用系统图标格式 | 可选；当前 PNG 生成的 ICNS 满足构建与校验 |
| Linux 扩展素材 | AppStream metainfo XML、MimeType/Actions/本地化桌面字段 | 发行版应用商店或桌面集成 | 当前生成固定桌面字段与 512 PNG；扩展字段需要修改 `scripts/tools/packaging/linux.go` 与配置 |
| Linux 打包元数据 | `linux.maintainer`（`Name <email>`）、`linux.depends`、系统包描述与主页 | 启用 `linux.formats` 中 deb/rpm/PKGBUILD 时的包元数据 | 当前 `linux.formats` 为空，仅输出 tar.gz |
| 应用内更新签名密钥 | `go tool mygo keygen` 生成的密钥对，私钥仅存 Secret/本机安全位置 | 启用 mygo `updates` 时签名更新包 | 当前未配置 `updates` |
| 校验文件分离签名密钥 | Secret `NOONE_UPDATE_SIGNING_KEY`（私钥）与 `internal/update/key.go` 中的 `DefaultPublicKey`（公钥） | 为 `SHA256SUMS.txt` 生成并离线校验必选分离签名 `SHA256SUMS.txt.sig` | 正式发布强制要求；`SHA256SUMS.txt.sig` 为必选发布资产，缺失或不匹配将在 `prepare` 与 `publish` 阶段直接失败退出（`workflow_dispatch` 且 `publish=false` 演练跳过） |
| 分发渠道凭据 | Homebrew tap、Scoop/winget 仓库 token 或 manifest 模板 | 自动更新第三方包索引 | 当前未集成；需要时再提供对应仓库与 token |

## 互斥与发布边界

- **发布分级并发锁与通道同步边界**：`release.yml` 通过工作流级 `release-<v版本>` 锁防止同版本重复触发互抢，同时放行不同版本的并行打包/dry-run；`publish` 任务通过全局 `release-publish` 锁串行化草稿创建、`--clobber` 上传与 `--latest` 切换；`update-channels` 下游任务通过 `workflow_call` 复用 `channels.yml`，与手工编辑/触发的 Release 同步共用任务级 `update-channels` 锁（全部 `cancel-in-progress: false`，绝不在上传中途终止发布任务）；`scripts/update-channels.sh` 在推送冲突重试时每轮重新拉取实时 Releases 并重建清单，杜绝陈旧覆盖。
- **共享靶场锁与独立矩阵互斥**：`lab/runtime/.test.lock`（[`with_lab_lock.py`](../../scripts/with_lab_lock.py)）仅串行化共享四语言靶场的启停、沙箱原地清空（`find ... -mindepth 1` 保护 Docker bind-mount inode）、`just test-integration`（`NOONE_CONTAINER_MATRIX=0`）与串行 Playwright 套件。独立 Testcontainers 矩阵必须设置 `NOONE_CONTAINER_MATRIX=1` 且不得携带 `NOONE_LAB_LOCK_HELD=1`；无头隔离工作区 E2E 通过 [`playwright.headless.config.ts`](../../e2e/playwright.headless.config.ts) 无锁并行运行。
- **平台与运行时匹配**：离线包仅允许打包与目标 OS/架构匹配的 `jlink` JRE；macOS 公证、签名回退与 Windows Authenticode 行为遵循上文凭据规则。

## 本地验证

- `bash -n scripts/*.sh scripts/lib/*.sh`
- `CGO_ENABLED=0 go vet ./scripts/tools/packaging`
- `CGO_ENABLED=0 go test -count=1 ./scripts/tools/packaging/... ./internal/update/...`
- `go run ./scripts/tools/packaging update-validate-key`（配置 `NOONE_UPDATE_SIGNING_KEY` 时本地校验私钥与内嵌 `DefaultPublicKey` 匹配）
- `just check`（包含 `gofmt`、Go 单测含打包工具、`go vet`、golangci-lint、前端检查与构建）
- 构建入口：`./scripts/build-linux.sh --help`、`./scripts/build-windows.sh --help`、`./scripts/build-macos.sh --help`。

## Windows IIS 提权实验台

- **凭据与隧道边界**：四台实验主机（Server 2012 R2 / 2016 / 2022 / 2025，每台 4 类独立应用池站点共 16 站点）的连接凭据仅来自 `local_win_env`（gitignored）或 `NOONE_WINDOWS_LAB_*` 环境变量，不写入实验清单。[`lab.py`](../../scripts/windows-lab/lab.py) 通过临时 askpass 与 SSH `-R` 回环反向转发下发文件，默认建立本地回环隧道（`--no-tunnel` 禁用）。
- **状态恢复与崩溃验收**：完整 16 站点矩阵运行前须确认 Print Spooler 与 AppXSvc 状态并在结束后恢复至测试前状态；运行时间窗口内须校验应用程序日志 Event ID 1000（`w3wp.exe` / `dotnet.exe`）与系统日志 Event ID 5009 / 5011（WAS Provider）为空。定向单站点调试通过 `NOONE_WINDOWS_LAB_REQUIRE_FULL_MATRIX=0` 跳过覆盖断言。

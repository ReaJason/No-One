# 打包分发与验证靶场

本子系统涵盖嵌入式产物构建、JavaGen 分发与离线 `jlink` JRE 生成、macOS `.app`/DMG 打包签名、五平台离线压缩包发布，以及四语言 Docker 靶场与跨语言/端到端测试编排。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 统一任务入口与桌面清单 | 封装开发、构建、检查、测试与靶场命令；定义应用版本与 `mygo` 打包元数据 | [`justfile`](../../justfile)、[`mygo.json`](../../mygo.json) |
| 嵌入式连接器与插件构建 | 编译 Java 1.5 `.class`、业务插件与内部权限运行时 `.dll`，校验 `priv.core` 128 KiB 与链 48 KiB 上限，同步脚本文本并生成覆盖 `dist/priv` 的 `sources.sha256` | [`build-assets.sh`](../../scripts/build-assets.sh) |
| JavaGen 分发与离线 JRE | 构建并校验 `javagen-cli.jar`、`lib/*.jar`、`manifest.json`、`sbom.json`、`licenses/`；按 5 平台交叉 `jlink` 生成精简 JRE | [`build-javagen.sh`](../../scripts/build-javagen.sh)、[`javagen_distribution.py`](../../scripts/javagen_distribution.py)、[`build-jre.sh`](../../scripts/build-jre.sh) |
| 桌面与五平台发包 | 构建注入 `Contents/Resources/javagen/` 的 macOS `.app` 与 DMG 并做 `codesign` 校验；构建注入同级 `javagen/` 的 Windows 原生桌面应用 `NoOne.exe`；构建 5 平台离线压缩包与 `SHA256SUMS.txt` | [`build-macos.sh`](../../scripts/build-macos.sh)、[`build-windows.sh`](../../scripts/build-windows.sh)、[`build-cross-platform.sh`](../../scripts/build-cross-platform.sh) |
| 四语言 Docker 靶场 | 编排 PHP 8.4 FPM、Tomcat 10.1（JDK 17）、Node.js 22、ASP.NET Core 8 与 Nginx 反向代理靶场，提供沙箱重置与回滚脚本；`lab_lock` 串行化共享靶场的测试与变更 | [`compose.yaml`](../../lab/compose.yaml)、[`deploy-lab.sh`](../../scripts/deploy-lab.sh)、[`seed-sandbox.sh`](../../scripts/seed-sandbox.sh)、[`rollback-lab.sh`](../../scripts/rollback-lab.sh)、[`with_lab_lock.py`](../../scripts/with_lab_lock.py) |
| 互通、集成与 E2E 套件 | 五语言协议/插件互通测试、四语言真实容器集成测试与 Playwright 浏览器 E2E 测试 | [`run-interop.sh`](../../scripts/run-interop.sh)、[`tests/interop`](../../tests/interop)、[`tests/integration`](../../tests/integration)、[`e2e/tests`](../../e2e/tests) |
| Windows IIS 提权运行时实验环境 | 在 Windows Server 2012 R2、2016、2022、2025 主机上安装 IIS、.NET Framework 3.5/4.x 与 ASP.NET Core 8 Hosting Bundle，创建独立端口和应用池站点，部署生成的 ASHX/ASP.NET Core 中间件并执行真实提权链集成测试 | [`scripts/windows-lab`](../../scripts/windows-lab)、[`windows_iis_host`](../../tests/integration/testdata/windows_iis_host)、[`windows_iis_privilege_integration_test.go`](../../tests/integration/windows_iis_privilege_integration_test.go) |
| GitHub Actions CI/CD | 跨平台快速护栏与无头 E2E、五语言互通与四语言 Docker 靶场验证、多平台手动构建 Artifact（3 天过期）、多平台打包与签名公证发布流水线及测试契约代码所有者保护 | [`test.yml`](../../.github/workflows/test.yml)、[`interop-lab.yml`](../../.github/workflows/interop-lab.yml)、[`build-artifacts.yml`](../../.github/workflows/build-artifacts.yml)、[`release.yml`](../../.github/workflows/release.yml)、[`CODEOWNERS`](../../.github/CODEOWNERS) |

## 主运行路径与状态流转

### 1. 发布构建流水线顺序

1. **嵌入式产物**：`just build-assets`（`./scripts/build-assets.sh`）更新 `internal/assets/dist/`（含 7 个业务内置插件、动态流扩展 `dist/mux/` 与内部权限资产 `dist/priv/`；宿主机缺少 `dotnet` CLI 时通过 `mcr.microsoft.com/dotnet/sdk:8.0-alpine` 容器完成全部业务与内部权限 DLL 编译）与 `sources.sha256`；脚本强制校验 `priv.core` 单产物不超过 128 KiB、每条 Windows 链不超过 48 KiB，并将 `.py`/`.sh` 源码与 `dist/priv` 产物纳入清单。
2. **JavaGen 分发目录**：`just build-javagen build/javagen`（`./scripts/build-javagen.sh`）编译 `javagen-cli.jar`、收集上游完整 `lib/*.jar`、写入逐 JAR 哈希与 `manifest.json` / `sbom.json` / `licenses/`。
3. **平台离线 JRE**：`just build-jre --platform <platform>` 或 `just build-jre --all --fetch-jmods` 生成各平台精简 JRE 至 `build/jre/<platform>/jre`。
4. **平台安装包**：
   - macOS 桌面包：`just build-macos --arch arm64`（或 `arm64,amd64`）调用 `mygo build`、注入 `NoOne.app/Contents/Resources/javagen/`、执行 `codesign` 与 DMG 校验；`mygo.json` 的 `macos.infoPlist` 声明 `NSLocalNetworkUsageDescription`，使桌面端获得本地网络访问权限以连接局域网内的目标站点。
   - Windows 原生桌面应用：`just build-windows`（默认 `amd64`，`--without-javagen` 构建仅内置模式）调用 `mygo build -platform windows/amd64`，产出 GUI 子系统、内嵌前端的 `build/windows-amd64/NoOne.exe`（WebView2 将 `mygo://localhost` 映射至 `http://mygo.localhost` 源），并将 `resources/windows-amd64/javagen/` 注入为同级 `javagen/` 目录；默认跳过 NSIS 安装包，传 `--installer` 启用。
   - 五平台离线压缩包：`just build-release` 产出 `windows/amd64`（`.zip`）与 `linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64`（`.tar.gz`）以及 `SHA256SUMS.txt`；每个压缩包解压为零 CGO 二进制（含 `-tags embedui` 前端资源）及同级 `javagen/` 目录（可使用 `--without-javagen` 显式构建仅内置模式包）。

### 2. 四语言 Docker 靶场拓扑与测试闭环

[`lab/compose.yaml`](../../lab/compose.yaml) 仅绑定 `127.0.0.1` 回环端口，包含 5 个服务：

| 服务 | 镜像 | 本机暴露端口 |
| --- | --- | --- |
| `php-fpm` | `php:8.4-fpm-alpine` | 经 `lab-nginx` 暴露（`28081` 等） |
| `tomcat10` | `tomcat:10.1-jdk17-temurin` | `127.0.0.1:38082`（可由环境变量覆盖）及经 `lab-nginx` 暴露 |
| `node22` | `node:22-alpine` | `127.0.0.1:28084` |
| `aspnet8` | `mcr.microsoft.com/dotnet/aspnet:8.0-alpine` | 经 `lab-nginx` 暴露 |
| `lab-nginx` | `nginx:stable-alpine` | `127.0.0.1:28081`、`28082`、`28442`、`28443`、`28085`、`28445`、`28089`、`28090` |

靶场各容器均挂载独立 `/sandbox`、只读 `/sandbox/readonly_dir` 以及越界哨兵文件 `/sandbox_outside_secret.txt`，并注入 `TEST_SECRET_CANARY` 环境变量用于验证诊断环境变量完整采集与路径白名单不越界。集成与 E2E 闭环顺序为：`just lab-up` → `just lab-seed` → `just test-integration` / `just e2e` → 结束时可用 `just lab-rollback` 与 `just lab-down` 清理。`just test-integration`、`just e2e`、`just lab-up`、`just lab-down` 及沙箱重置/回滚脚本通过 `scripts/with_lab_lock.py` 对同一靶场持有进程间排他锁；Playwright 在全局 setup 获取锁，保证 Chromium/WebKit 项目与 Go 常规靶场回归串行操作部署文件、容器和沙箱。`just test-integration` 显式设置 `NOONE_CONTAINER_MATRIX=0` 与 `-timeout 20m`，仅执行四语言共享靶场回归（`TestFullMVPLifecycle`）、本地 JavaGen/WebAPI/MCP/WS 集成测试及无 Docker 矩阵单元护栏，自动跳过全部独立 Testcontainers 容器矩阵。`TestFullMVPLifecycle/A03_BufferingProxyHTTPDuplex` 通过 `28090` 的请求缓冲代理执行 300 KiB 双向 echo，并断言实际载体降级为 HTTPDuplex。

独立 Testcontainers 容器矩阵与独立容器边界场景（Java 容器/Spring、Node.js、Next.js RSC CVE、.NET ASP.NET Core/Mono、PHP Apache/FPM/CLI/FrankenPHP 与运行时边界）均通过 `NOONE_CONTAINER_MATRIX=1` 显式启用，不触碰共享四语言靶场且不获取 `lab/runtime/.test.lock`，统一通过 `just test-matrix-java`、`just test-matrix-node`、`just test-matrix-nextjs-cve`、`just test-matrix-dotnet`、`just test-matrix-php` 以独立包级 `-timeout` 预算执行。其中独立 Testcontainers 用例 `TestNextJSRSCDeserializationCVE202555182FullPlugins` 使用 Docker Hub 镜像 `vulhub/nextjs:15.5.6` 启动 Next.js 15.5.6（React 19.1.0）服务，经 CVE-2025-55182 / CVE-2025-66478 RSC 反序列化入口加载生成的 CJS 连接器并挂载 HTTP 路由，随后按 Node.js 运行时矩阵同一套校验执行 `diag.sys_info`、6 个内置插件全量 action、WebSocket 流式上传/下载、活跃流态异步插件执行与插件生命周期验证。

### 3. GitHub Actions CI/CD 流水线

1. **核心护栏与跨平台测试（[`.github/workflows/test.yml`](../../.github/workflows/test.yml)）**：在推送主分支（`master`/`main`）与 PR 时自动执行：
   - Go 跨平台矩阵（`ubuntu-latest`、`ubuntu-latest` `-race`、`macos-latest`、`windows-latest`），覆盖全仓库 `gofmt`、`scripts/*.sh` 语法检查（`bash -n`）、`go vet ./...`、`tests/integration` 编译校验与无 Docker 矩阵分组/门禁/超时预算测试（`Test(Java|Spring|Node|PHP|DotNet)MatrixTargetGroupingAndIsolation`、`TestContainerMatrixGateAndTimeoutBudget`）、零 CGO 全量单测与架构护栏；其中 `ubuntu-latest` 安装 `mono-devel` 以启用真实 Mono `System.Web` 的 `.ashx` 集成测试，`windows-latest` 自动探测系统自带 .NET Framework 4.x `csc.exe` 运行同一套 `.ashx` 集成测试，并在 macOS 与 Windows 原生执行二进制无头启动冒烟；主分支推送按 `(OS, Arch, Part)` 滚动刷新并清理旧 Go 缓存。
   - 前端单测、i18n 校验、TypeScript 与 Vite 构建，随后执行五平台零 CGO `nogui,embedui` 交叉编译与 Linux 二进制无头冒烟启动。
   - `javagen-cli` Gradle 锁依赖测试、分发脚本单测与清单校验。
   - 无靶场 Playwright 浏览器 E2E：在 Linux 上通过 [`playwright.headless.config.ts`](../../e2e/playwright.headless.config.ts)（不获取 `lab_lock`、启用 `fullyParallel: true` 与多 worker 并行）以 Chromium 与 WebKit 双引擎运行全部 16 个隔离工作区用例，并在 `macos-latest` 上执行真实 Darwin WebKit 兼容性测试（`webkit-compat.spec.ts`）；全仓 `e2e/tests/**/*.spec.ts` 唯一归属 `e2e-headless` 或 `lab-e2e`、禁止 `waitForTimeout(`、无头配置无锁并行以及 `.github/CODEOWNERS` 保护由 [`e2e_guardrails_test.go`](../../internal/guardrails/e2e_guardrails_test.go) 自动校验。
2. **五语言互通与四语言 Docker 靶场（[`.github/workflows/interop-lab.yml`](../../.github/workflows/interop-lab.yml)）**：核心代码、连接器、插件、靶场或测试路径变更时自动触发（另含每周定时巡检与手动 `workflow_dispatch`）：
   - 五语言连接器/插件互通验证（在 `ubuntu-latest` 安装 `mono-devel` 后执行 `run-interop.sh --skip-build`，含 `MonoHarness` / `TestVerifyMonoInterop`）与干净重建护栏检查。
   - 四语言 Docker 靶场常规集成测试（`NOONE_REQUIRE_LAB=1`、`NOONE_CONTAINER_MATRIX=0`、`-timeout 20m`）及 Chromium 与 WebKit 双引擎靶场 Playwright E2E（`mvp.spec.ts`、`javagen.spec.ts`）。
   - 手动触发时可勾选 `run_java_matrix`（`NOONE_CONTAINER_MATRIX=1`、单套件 `-timeout 45m`）按容器并行执行 Tomcat / Jetty / GlassFish / WildFly / Resin / Geronimo / Open Liberty / Spring MVC / Spring WebFlux Testcontainers 矩阵，也可勾选 `run_node_matrix`（`-timeout 35m`）执行 Node.js 官方镜像版本矩阵（[`node_matrix_integration_test.go`](../../tests/integration/node_matrix_integration_test.go)），勾选 `run_dotnet_matrix`（单套件 `-timeout 60m`）执行 .NET 官方镜像版本矩阵（[`dotnet_aspnetcore_matrix_integration_test.go`](../../tests/integration/dotnet_aspnetcore_matrix_integration_test.go)、[`dotnet_mono_matrix_integration_test.go`](../../tests/integration/dotnet_mono_matrix_integration_test.go)），或勾选 `run_php_matrix`（单套件 `-timeout 45m`）按宿主 SAPI 并行执行 PHP 公开镜像矩阵（[`php_apache_matrix_integration_test.go`](../../tests/integration/php_apache_matrix_integration_test.go)、[`php_fpm_matrix_integration_test.go`](../../tests/integration/php_fpm_matrix_integration_test.go)、[`php_sapi_matrix_integration_test.go`](../../tests/integration/php_sapi_matrix_integration_test.go)）。Java 各矩阵按目标版本复用单个容器并串行校验其全部部署组件（通过组件级独立门控头、注册文件名、路由与类名隔离，避免重复启停容器），每个组件用例均同步调用 `java.container` 校验对应中间件拆分变体派发、活跃注入组件采集、内存异常指标标注与活跃入口自锁保护；Tomcat（`5.5`/JDK 6、`8`/JDK 8、`11.0`/JDK 21）、Jetty（`5.1.10`、`9.4.57`、`12.0-ee10`）、WildFly/Undertow（`30.0.1`）、GlassFish/Payara（`glassfish-5.1.0`、`payara-6.2024.12`）、Resin（`2.1.17`、`4.0.58`）、Open Liberty（`20.0.0.12`）、WebSphere（`9.0.5.17`）与 WebLogic（`12.2.1.4`）代表版本额外执行 7 个 Java 业务内置插件的全细项 action（含 `java.container` 对 `filter`、`listener`、`servlet`、`valve`、`customizer` 的动态注入发现与运行时卸载，以及 `java.container.*` 内部槽位隔离校验）与生命周期验证；Spring MVC 与 Spring WebFlux 矩阵在全部目标版本上验证多层组合采集（内嵌 Tomcat + Spring `interceptor`/`controller`，或 Spring WebFlux `webflux_filter`/`webflux_handler_method`/`webflux_handler_function` + Reactor Netty `netty_handler`）及动态组件运行时卸载。Spring 版本夹具通过一次性 Maven 构建容器执行单次 `mvn package`（跳过测试阶段并统一标准 Maven 构建插件版本）产出应用包，经 Docker 命名卷 `noone-spring-matrix-m2`（配合 Maven 3.9 `file-lock` 同步锁支持多目标并发共享依赖缓存）与 `noone-spring-matrix-artifacts`（按内容摘要复用已打包 JAR，免除逐目标构建镜像开销）传递至目标 JDK 运行时容器；支持 `NOONE_SPRING_MATRIX_MAVEN_REPO` 覆盖仓库地址（CI 显式使用 Google Maven Central 镜像与 `NOONE_SPRING_MATRIX_CONCURRENCY=3`），并在启动后校验实际应用包中的 Framework 和运行时 Jar。私有镜像仓库中的 WebLogic 与 Traditional WebSphere 矩阵使用 `NOONE_TESTCONTAINERS_ENV_FILE` 指向目标 Docker 环境单独执行，不在公共 Runner 默认触发。Node.js 矩阵直接使用 Docker Hub 官方 `library/node` 镜像覆盖 Node 16 / 18 / 20 / 22（Debian 与 Alpine）/ 24，按版本复用单个容器并在独立子进程中串行校验 `cjs`/`esm`、`middleware`/`install`/`http2_install`、业务请求体回放与业务 WebSocket 透传、JSON/Form/Header `TrafficProfile`、WebSocket/HTTPDuplex/HTTP2 gRPC 持久流升级与降级，并在代表版本（`16` → `node16-universal`、`20` 与 `22-alpine` → `node20-*`）上执行 6 个内置插件全量 action、WebSocket 流式上传/下载、活跃流态异步插件执行与插件生命周期验证。手动触发还可勾选 `run_nextjs_cve`（`-timeout 15m`）使用 Docker Hub 镜像 `vulhub/nextjs:15.5.6` 执行 Next.js RSC 反序列化 CVE 完整插件用例（[`node_nextjs_rsc_cve_integration_test.go`](../../tests/integration/node_nextjs_rsc_cve_integration_test.go)）。.NET 矩阵覆盖公开 ASP.NET Core 镜像（`mcr.microsoft.com/dotnet/sdk` 6.0 / 7.0 / 8.0 / 8.0-alpine / 9.0 / 10.0）与 Docker Hub 官方 Mono 镜像（`mono:5.20` / `6.10` / `6.12`），按版本复用单个容器校验 `aspnet-core` 与 `iis-ashx` 默认及自定义 `TrafficProfile`、WebSocket / HTTPDuplex 流传输升级与降级，并在代表版本（`net6.0` / `mono-6.12` → `net35-universal`，`net8.0` / `net8.0-alpine` / `net10.0` → `net8-*`）上执行 6 个内置插件全细项 action 与生命周期验证。PHP 矩阵使用 Docker Hub 公开镜像覆盖 Apache `apache2handler`（`vulhub/php:5.3-apache` 与 `php:5.5–8.5-apache`）、PHP-FPM + Nginx `fpm-fcgi`（`php:5.6/7.4/8.0/8.4/8.5-fpm-alpine` + `nginx:stable-alpine`）、内置 `cli-server`（`php:5.6/7.4/8.4/8.5-cli-alpine`）与 FrankenPHP（`dunglas/frankenphp:1-php8.2–8.5`），按版本复用容器验证 `standalone` 与 `prepend`（`.htaccess` / `.user.ini` / `auto_prepend_file`）部署模式，在代表版本（`5.3`/`7.4` → `php53-universal`、`8.0`/`8.4` → `php80-*`）上执行 6 个内置插件全细项 action 与生命周期验证，并通过 `TestPHPRuntimeEdgeScenarios` 覆盖全部内置 HTTP `TrafficProfile`、`disable_functions` 后端降级、`open_basedir` 下的 `OpStageInline` 无状态内联引导及 `webdevops/php-apache:8.3` 的 APCu 共享内存缓存生命周期。五个 PHP 套件共用 `NOONE_PHP_MATRIX_FILTER`（按目标版本、镜像名或边界场景路径子串匹配）：当筛选条件在至少一个 PHP 套件中命中时，其余零匹配套件自动跳过；当全部五个 PHP 套件均无匹配时失败。
3. **多平台手动构建 Artifact（[`.github/workflows/build-artifacts.yml`](../../.github/workflows/build-artifacts.yml)）**：仅通过 `workflow_dispatch` 手动触发（可选 `version` 默认读取 `mygo.json`，`include_javagen` 默认 `true`），不执行签名证书导入、Apple 公证、构建来源证明或 GitHub Release 发布；并行构建 macOS ad-hoc 签名 `.dmg`（`darwin/arm64`、`darwin/amd64`）、Windows 原生桌面包压缩包（`noone-<version>-windows-amd64-desktop.zip`）与五平台离线压缩包（含 `SHA256SUMS.txt`），对 macOS `arm64`、Windows 桌面端与 Linux `amd64` 执行无头启动冒烟校验，并将最终发布物上传至 GitHub Actions Artifact，保留期为 `3` 天（中间 `javagen-payload` 与 `javagen-jres` Artifact 保留 `1` 天）。
4. **跨平台打包与发布（[`.github/workflows/release.yml`](../../.github/workflows/release.yml)）**：推送 `v*` 标签或手动触发（默认 `publish=false` 执行干跑打包与冒烟验证）：
   - JavaGen 载荷默认随 `auto` 模式构建并注入 `javagen/` 与 5 平台 `jlink` JRE；`include_javagen=false` 时以 `--without-javagen` 构建仅含 BuiltinProvider 的离线包。
   - macOS 构建 `darwin/arm64` 与 `darwin/amd64` 的 `NoOne.app` 与 `.dmg`；未配置 `MAC_CERTIFICATE_P12` 时回退 ad-hoc 签名，配置签名与 Apple 公证凭据后执行 Developer ID 签名、`notarytool` 公证与带重试的 `stapler` 装订，并对 `arm64` 产物执行无头启动冒烟。
   - 构建五平台离线压缩包（`.zip`/`.tar.gz`）并对 Linux 与 Windows 压缩包执行真实解压启动冒烟校验，最后统一生成 `SHA256SUMS.txt`、签发构建来源证明（Build Provenance Attestation）并发布 GitHub Release（按版本号顺序计算 `Latest` 标记）。

### 4. Windows IIS 提权运行时实验环境

远程实验主机通过 `local_win_env` 或环境变量 `NOONE_WINDOWS_LAB_HOSTS`、`NOONE_WINDOWS_LAB_USER`、`NOONE_WINDOWS_LAB_PASSWORD` 提供连接信息。[`lab.py`](../../scripts/windows-lab/lab.py) 读取连接信息后生成临时 askpass 脚本调用系统 `ssh`（文件下发经 SSH `-R` 回环反向转发完成），连接信息不写入实验清单。`local_win_env` 已加入 `.gitignore`。`lab.py run` 默认建立 SSH 本地回环隧道并将临时清单写入系统临时目录，测试结束后关闭隧道；`--no-tunnel` 可禁用自动隧道。

实验矩阵由四台主机、十六个独立应用池站点组成：

| Windows 主机 | Build | IIS | .NET Framework | 站点数量 |
| --- | --- | --- | --- | --- |
| Server 2012 R2 | 9600 | 8.5 | 4.5.51641 | 4 |
| Server 2016 | 14393 | 10.0 | 4.6.01586 | 4 |
| Server 2022 | 20348 | 10.0 | 4.8.04161 | 4 |
| Server 2025 | 26100 | 10.0 | 4.8.09221 | 4 |

每台主机创建四类站点：8081 为 .NET Framework 4.0 ASHX，8082 为 NetFx3 可用时的 .NET Framework 2.0 ASHX，8083 为 ASP.NET Core 8 InProcess，8084 为 ASP.NET Core 8 OutOfProcess。四类站点使用独立应用池、物理目录与端口。

实验环境维持以下职责边界：

- `provision.ps1` 在每台主机上安装 IIS、可用的 .NET Framework 3.5 ASP.NET 特性以及 ASP.NET Core 8 Hosting Bundle，建立 8081–8092 端口的本地子网防火墙规则，将时区设为 UTC 并与控制机时钟同步（传入 `-UtcNow` 时校准并记录偏差），将 Print Spooler 设为自动启动并保持 Running，为实验根目录及 `w3wp.exe`、`dotnet.exe` 添加 Defender 排除项。缺少 Defender PowerShell cmdlet 的主机（例如 Build 9600）将该状态记录为 `Unavailable`。安装结果、IIS 版本、PowerShell 版本、NetFx3 状态、.NET Framework 版本、运行时列表、AspNetCoreModuleV2 状态、时区、时钟偏差、Spooler 状态与 Defender 排除状态写入 `build/windows-lab/provision-report.json`。矩阵在 Server 2022 与 Server 2025 主机上显式启动 `AppXSvc`，测试结束后恢复各主机测试前状态。
- `prepare` 本地发布 `NoOneIISPrivHost` 的 `win-x64` 框架依赖包，在每台主机创建独立应用池和物理目录并验证业务地址就绪。站点名、端口、业务地址、应用池、运行时与就绪状态写入 `build/windows-lab/manifest.json`。
- `deploy` 通过站点控制脚本执行应用池停写替换：`iis-ashx` 上传 `noone.ashx`，`aspnet-core` 上传本地编译的 `NoOneMiddleware.dll`。宿主启用 WebSocket 支持并从站点目录动态加载中间件，业务请求返回 `business_ok:true`。
- `control` 支持应用池回收与启停、Print Spooler 启停、`AppXSvc` 状态与启停以及崩溃事件查询，供能力失效、Spooler 与 AppX 服务自动启动、服务恢复与运行窗口事件检查使用。

当前 Windows 链注册范围与实机结果：

- `priv.chain.efs` 覆盖 Build 6002–19041，Server 2012 R2 与 Server 2016 实测可取得 SYSTEM 令牌，Build 20348 与 26100 返回 `windows_build_out_of_range`。
- `priv.chain.print` 覆盖 Build 9200–20348，Server 2012 R2、Server 2016 与 Server 2022 实测可取得 SYSTEM 令牌；Build 26100 在打印管道连接阶段失败，注册范围止于 20348。
- `priv.chain.appx` 不设置静态 Build 范围，在目标端读取 `AppXDeploymentServer.dll` 并扫描 RPC 接口与过程；`AppXSvc` 停止时通过 SCM 启动该已有服务并等待 `Running`，启动失败返回 `appx_service_unavailable`。Server 2022 与 Server 2025 实测可取得 SYSTEM 令牌，Server 2012 R2 与 Server 2016 不存在兼容过程并返回 `appx_unsupported_build`。其他 Windows 版本取决于目标 DLL 是否存在可识别的接口与匹配过程。
- 当前三条链均为 `standard`；`file_drop` 风险分类与 `allow_file_drop` 偏好字段继续保留给后续链，当前候选不触发 `file_drop_disabled`。
- Build 26100 的默认提权选择 AppX 并成功；显式指定 EFS 或 Print 时，静态 Build 范围仍将其过滤为不可用，返回 `none`、`all_chains_failed`，候选原因记录为 `windows_build_out_of_range`，且不发起对应链尝试。

`windows_iis_privilege_integration_test.go` 按清单逐站点部署生成脚本并执行以下验证：

- 诊断快照校验 Windows Build、运行时、IIS/ASP.NET Core 标记、应用池身份、`SeImpersonatePrivilege` 与临时目录可写状态，并核对诊断进程身份、`whoami` 结果与应用池身份一致。
- 候选链校验 EFS 与 Print 的静态范围、`windows_build_out_of_range` 等原因以及 AppX 的 `runtime_build_discovery=true` 与空静态 Build 字段；非法链 ID 与空链返回 `invalid_input`，状态保持 `none`。
- 默认提权与显式链提权校验 SYSTEM 命令执行、身份路由、`already_elevated` 与 `cmd.exec` 提权元数据；Build 20348 与 26100 要求显式 AppX 成功，Build 9600 与 14393 要求 `appx_unsupported_build` 且记录一条对应失败尝试，未知 Build 允许成功或结构化 AppX 失败，禁止传输错误；静态越界链显式调用返回 `none`、`all_chains_failed` 且无链尝试。
- 提权状态下验证高权命令超时（`timed_out=true`、`exit_code=124`）；`priv.core` 不出现在 `ListSitePlugins` 的缓存或内置列表中，`LoadSitePlugin`、`UnloadSitePlugin`、`ExecSitePlugin` 均返回 `internal_plugin`；执行 `UnloadSitePlugin("*")` 后活动能力仍可执行 `whoami` 并返回 `NT AUTHORITY\SYSTEM`。
- 各主机按 Build 选择并发验证链（Build 9600、14393、20348 使用 Print，Build 26100 使用 AppX），并发发起 16 路显式提权，确认一个请求建立能力、至少一个并发请求返回 `worker_busy`，其余请求返回 `worker_busy` 或 `already_elevated`。应用池回收后，存在成功链的站点转入 `expired` 并返回 `capability_expired`；无可用链的站点执行基线重连并验证原身份命令恢复。
- 每台主机停止 Print Spooler 后，Print 范围内的站点返回 `spooler_stopped`，越界站点返回 `all_chains_failed` 且候选原因为 `windows_build_out_of_range`，测试结束后将 Spooler 恢复为 Running。
- Server 2022 与 Server 2025 主机在矩阵开始前启动 `AppXSvc`；对每台主机选一个站点停止 `AppXSvc`，显式 AppX 提权通过链自动启动服务并取得成功，服务状态为 `Running`。测试结束后恢复服务初始状态。
- 完整矩阵覆盖 4 个 Build 与每台主机 4 类站点，共 16 个站点，要求每个 Build 覆盖四类站点且 Build 数量不少于 4。完整矩阵执行后在四台主机上查询本次运行时间窗口，检查应用程序日志 Event ID 1000（匹配 `w3wp.exe` 或 `dotnet.exe`）与系统日志 Event ID 5009/5011（WAS Provider），要求崩溃事件列表为空。定向 `--site` 运行时设置 `NOONE_WINDOWS_LAB_REQUIRE_FULL_MATRIX=0` 跳过矩阵覆盖断言。报告默认写入 `build/windows-lab/privilege-results.json`，`--results` 可指定输出路径。真实链结果按实际错误码记录，不通过 Mock 绕过。

## 约束与失败行为

1. **沙箱原地清理约束**：`scripts/seed-sandbox.sh` 必须使用 `find ... -mindepth 1` 原地清空挂载目录内容，禁止 `rm -rf` 删除顶层挂载目录本身，避免破坏 Docker bind-mount inode 导致容器内看到过期目录；该约束由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestSeedSandboxClearsInPlace` 检验。
2. **完整性与许可证清单校验**：`build-javagen.sh` 与 `javagen_distribution.py` 对上游 JAR 集合做逐文件 SHA-256、SBOM 与 Gradle 锁依赖核对，并将 `license_inventory` 与 `licenses/` 随产物发布。
3. **平台匹配强校验**：`build-macos.sh`、`build-windows.sh` 与 `build-cross-platform.sh` 仅允许打包与目标 OS/架构匹配的平台 JRE；`build-macos.sh` 要求在 macOS 宿主执行（依赖 `codesign` 与 `hdiutil`）。
4. **靶场隔离边界与锁范围**：靶场端口全部绑定 `127.0.0.1`，禁止暴露到公网或非回环网卡；E2E 与集成测试使用独立临时工作区。共享靶场锁文件位于 `lab/runtime/.test.lock`，由 `with_lab_lock.py` 的 `lab_lock` 管理，仅保护共享四语言靶场的启停、沙箱重置/回滚、`just test-integration` 与默认串行 `just e2e` / `just e2e-javagen`；无头隔离工作区套件通过 `e2e/playwright.headless.config.ts`（`just e2e-headless` / `just e2e-smoke`）无锁并行运行，仅在全局 setup 执行一次二进制存在性检查。外层运行器通过 `NOONE_LAB_LOCK_HELD=1` 标记子进程已持有锁，沙箱脚本据此避免递归申请；直接执行脚本仍会获取排他锁。
5. **独立容器矩阵门禁与超时预算**：所有独立 Testcontainers 容器矩阵及边界场景默认跳过，必须显式设置 `NOONE_CONTAINER_MATRIX=1`（或调用 `just test-matrix-*`）才会运行；启用后若检测到 `NOONE_LAB_LOCK_HELD=1` 直接失败，防止长耗时矩阵长时间阻塞共享靶场锁。启动容器前由 `requireContainerMatrixTimeoutBudget`（[`java_container_matrix_helpers_test.go`](../../tests/integration/java_container_matrix_helpers_test.go)）校验 `go test -timeout` 包级超时不得小于所选目标的单目标超时预算（例如 .NET 单目标 21–24 分钟、Spring 23–29 分钟、Node.js 20–22 分钟），避免沿用 Go 默认 10 分钟包级超时导致中途中断；显式启用后若 Docker 或 `build/javagen` 不可用按失败处理。

## 验证命令

```bash
# 快速护栏、模糊测试与 JavaGen 分发脚本单元测试
just check
just fuzz 3s
just test-javagen

# 独立 Java 容器与 Spring Testcontainers 矩阵（不持有共享靶场锁，默认 -timeout 120m，支持透传 -run/-timeout）
just test-matrix-java -run '^TestTomcatMatrixScriptToDiagnostics$' -timeout 45m

# 指定远程 Docker 主机上的 Java 容器与 Spring 版本矩阵
NOONE_CONTAINER_MATRIX=1 \
NOONE_TESTCONTAINERS_DOCKER_HOST=tcp://<docker-host>:2375 \
NOONE_REQUIRE_REMOTE_DOCKER=1 \
  go test -count=1 -v -timeout 120m ./tests/integration \
  -run '^(TestWebLogicMatrixScriptToDiagnostics|TestWebSphereMatrixScriptToDiagnostics|TestLibertyMatrixScriptToDiagnostics|TestResinMatrixScriptToDiagnostics|TestGeronimoMatrixScriptToDiagnostics|TestSpringMVCMatrix|TestSpringWebFluxMatrix)$'

# 定向执行单个 Spring 叶子组件（两层 -run 路径或 NOONE_SPRING_MATRIX_FILTER）
just test-matrix-java -timeout 45m \
  -run '^TestSpringWebFluxMatrix$/^spring-6\.1\.21-jdk17-boot-3\.1\.12-reactor-netty-1\.1\.19$/^spring_webflux_handler_function$'

# Docker Hub 官方镜像上的 Node.js 版本矩阵（支持 NOONE_NODE_MATRIX_FILTER / NOONE_NODE_MATRIX_CONCURRENCY，默认 -timeout 35m）
just test-matrix-node

# 公开镜像上的 .NET (ASP.NET Core 与 Mono ASHX) 版本矩阵（支持 NOONE_DOTNET_MATRIX_FILTER / NOONE_DOTNET_MATRIX_CONCURRENCY，默认 -timeout 90m）
just test-matrix-dotnet

# Docker Hub 公开镜像上的 PHP 版本、SAPI 与运行时边界矩阵（支持 NOONE_PHP_MATRIX_FILTER 与各套件并发环境变量，默认 -timeout 90m）
just test-matrix-php

# Next.js RSC 反序列化漏洞（CVE-2025-55182 / CVE-2025-66478）全量插件验证（默认 -timeout 15m）
just test-matrix-nextjs-cve

# 五语言互通测试
just test-interop

# 无锁并行运行全部 16 个无头隔离工作区 E2E（或核心冒烟）
just e2e-headless
just e2e-smoke

# 四语言共享靶场常规回归与 Playwright E2E（持有共享靶场锁，跳过独立容器矩阵，默认 -timeout 20m）
just lab-up
just lab-seed
just test-integration
just e2e
just lab-rollback
just lab-down

# Windows IIS 实验环境：安装、建站与真实提权链集成测试
just windows-lab-provision
just windows-lab-prepare
just windows-lab-test

# 定向重复验证单个站点并写入独立报告
python3 scripts/windows-lab/lab.py run --timeout 20m \
  --site <site-id> --results build/windows-lab/privilege-targeted.json

# 完整 16 站点矩阵（自动建立 SSH 回环隧道）
PYTHONUNBUFFERED=1 python3 scripts/windows-lab/lab.py run --timeout 45m

# 向指定实验站点部署生成产物并控制应用池或 Spooler
just windows-lab-deploy --target <site-id> --file <path>
just windows-lab-control --target <site-id> --action recycle
just windows-lab-control --host <host-ip> --action spooler-status
```

# 打包分发与验证靶场

本子系统涵盖嵌入式产物构建、JavaGen 分发与离线 `jlink` JRE 生成、macOS `.app`/DMG 打包签名、五平台离线压缩包发布，以及四语言 Docker 靶场与跨语言/端到端测试编排。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 统一任务入口与桌面清单 | 封装开发、构建、检查、测试与靶场命令；定义应用版本与 `mygo` 打包元数据 | [`justfile`](../../justfile)、[`mygo.json`](../../mygo.json) |
| 嵌入式连接器与插件构建 | 编译 Java 1.5 `.class` 与 .NET `.dll`，同步脚本文本并生成 `sources.sha256` | [`build-assets.sh`](../../scripts/build-assets.sh) |
| JavaGen 分发与离线 JRE | 构建并校验 `javagen-cli.jar`、`lib/*.jar`、`manifest.json`、`sbom.json`、`licenses/`；按 5 平台交叉 `jlink` 生成精简 JRE | [`build-javagen.sh`](../../scripts/build-javagen.sh)、[`javagen_distribution.py`](../../scripts/javagen_distribution.py)、[`build-jre.sh`](../../scripts/build-jre.sh) |
| macOS 与五平台发包 | 构建注入 `Contents/Resources/javagen/` 的 macOS `.app` 与 DMG 并做 `codesign` 校验；构建 5 平台离线压缩包与 `SHA256SUMS.txt` | [`build-macos.sh`](../../scripts/build-macos.sh)、[`build-cross-platform.sh`](../../scripts/build-cross-platform.sh) |
| 四语言 Docker 靶场 | 编排 PHP 8.4 FPM、Tomcat 10.1（JDK 17）、Node.js 22、ASP.NET Core 8 与 Nginx 反向代理靶场，提供沙箱重置与回滚脚本；`lab_lock` 串行化共享靶场的测试与变更 | [`compose.yaml`](../../lab/compose.yaml)、[`deploy-lab.sh`](../../scripts/deploy-lab.sh)、[`seed-sandbox.sh`](../../scripts/seed-sandbox.sh)、[`rollback-lab.sh`](../../scripts/rollback-lab.sh)、[`with_lab_lock.py`](../../scripts/with_lab_lock.py) |
| 互通、集成与 E2E 套件 | 五语言协议/插件互通测试、四语言真实容器集成测试与 Playwright 浏览器 E2E 测试 | [`run-interop.sh`](../../scripts/run-interop.sh)、[`tests/interop`](../../tests/interop)、[`tests/integration`](../../tests/integration)、[`e2e/tests`](../../e2e/tests) |
| GitHub Actions CI/CD | 跨平台快速护栏与无头 E2E、五语言互通与四语言 Docker 靶场验证、多平台打包与签名公证发布流水线 | [`test.yml`](../../.github/workflows/test.yml)、[`interop-lab.yml`](../../.github/workflows/interop-lab.yml)、[`release.yml`](../../.github/workflows/release.yml) |

## 主运行路径与状态流转

### 1. 发布构建流水线顺序

1. **嵌入式产物**：`just build-assets`（`./scripts/build-assets.sh`）更新 `internal/assets/dist/` 与 `sources.sha256`。
2. **JavaGen 分发目录**：`just build-javagen build/javagen`（`./scripts/build-javagen.sh`）编译 `javagen-cli.jar`、收集上游完整 `lib/*.jar`、写入逐 JAR 哈希与 `manifest.json` / `sbom.json` / `licenses/`。
3. **平台离线 JRE**：`just build-jre --platform <platform>` 或 `just build-jre --all --fetch-jmods` 生成各平台精简 JRE 至 `build/jre/<platform>/jre`。
4. **平台安装包**：
   - macOS 桌面包：`just build-macos --arch arm64`（或 `arm64,amd64`）调用 `mygo build`、注入 `NoOne.app/Contents/Resources/javagen/`、执行 `codesign` 与 DMG 校验。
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

靶场各容器均挂载独立 `/sandbox`、只读 `/sandbox/readonly_dir` 以及越界哨兵文件 `/sandbox_outside_secret.txt`，并注入 `TEST_SECRET_CANARY` 环境变量用于验证诊断脱敏与路径白名单不越界。集成与 E2E 闭环顺序为：`just lab-up` → `just lab-seed` → `just test-integration` / `just e2e` → 结束时可用 `just lab-rollback` 与 `just lab-down` 清理。`just test-integration`、`just e2e`、`just lab-up`、`just lab-down` 及沙箱重置/回滚脚本通过 `scripts/with_lab_lock.py` 对同一靶场持有进程间排他锁；Playwright 在全局 setup 获取锁，保证 Chromium/WebKit 项目与 Go 集成测试串行操作部署文件、容器和沙箱。`TestFullMVPLifecycle/A03_BufferingProxyHTTPDuplex` 通过 `28090` 的请求缓冲代理执行 300 KiB 双向 echo，并断言实际载体降级为 HTTPDuplex。

### 3. GitHub Actions CI/CD 流水线

1. **核心护栏与跨平台测试（[`.github/workflows/test.yml`](../../.github/workflows/test.yml)）**：在推送主分支（`master`/`main`）与 PR 时自动执行：
   - Go 跨平台矩阵（`ubuntu-latest`、`ubuntu-latest` `-race`、`macos-latest`、`windows-latest`），覆盖全仓库 `gofmt`、`scripts/*.sh` 语法检查（`bash -n`）、`go vet ./...`、`tests/integration` 编译校验、零 CGO 全量单测与架构护栏；其中 `ubuntu-latest` 安装 `mono-devel` 以启用真实 Mono `System.Web` 的 `.ashx` 集成测试，`windows-latest` 自动探测系统自带 .NET Framework 4.x `csc.exe` 运行同一套 `.ashx` 集成测试，并在 macOS 与 Windows 原生执行二进制无头启动冒烟；主分支推送按 `(OS, Arch, Part)` 滚动刷新并清理旧 Go 缓存。
   - 前端单测、i18n 校验、TypeScript 与 Vite 构建，随后执行五平台零 CGO `nogui,embedui` 交叉编译与 Linux 二进制无头冒烟启动。
   - `javagen-cli` Gradle 锁依赖测试、分发脚本单测与 `pending` 清单校验。
   - 无靶场 Playwright 浏览器 E2E：在 Linux 上以 Chromium 与 WebKit 双引擎运行全部隔离工作区用例，并在 `macos-latest` 上执行真实 Darwin WebKit 兼容性测试（`webkit-compat.spec.ts`）。
2. **五语言互通与四语言 Docker 靶场（[`.github/workflows/interop-lab.yml`](../../.github/workflows/interop-lab.yml)）**：核心代码、连接器、插件、靶场或测试路径变更时自动触发（另含每周定时巡检与手动 `workflow_dispatch`）：
   - 五语言连接器/插件互通验证（在 `ubuntu-latest` 安装 `mono-devel` 后执行 `run-interop.sh --skip-build`，含 `MonoHarness` / `TestVerifyMonoInterop`）与干净重建护栏检查。
   - 四语言 Docker 靶场集成测试（`NOONE_REQUIRE_LAB=1`）及 Chromium 与 WebKit 双引擎靶场 Playwright E2E（`mvp.spec.ts`、`javagen.spec.ts`）。
   - 手动触发时可勾选 `run_java_matrix` 按容器并行执行 Tomcat / Jetty / GlassFish / WildFly / Resin / Geronimo / Open Liberty / Spring MVC / Spring WebFlux Testcontainers 矩阵。Spring 版本夹具在测试镜像构建阶段从 Maven 仓库下载锁定版本的依赖，并校验实际应用包中的 Framework 和运行时 Jar。私有镜像仓库中的 WebLogic 与 Traditional WebSphere 矩阵使用 `NOONE_TESTCONTAINERS_ENV_FILE` 指向目标 Docker 环境单独执行，不在公共 Runner 默认触发。
3. **跨平台打包与发布（[`.github/workflows/release.yml`](../../.github/workflows/release.yml)）**：推送 `v*` 标签或手动触发（默认 `publish=false` 执行干跑打包与冒烟验证）：
   - 严格遵循 JavaGen 许可门禁：`auto` 模式下仅当提交了 `javagen-cli/legal/review.json` 且仓库变量 `NOONE_JAVAGEN_LICENSE_APPROVED=1` 时才构建 `approved` 载荷与 5 平台 `jlink` JRE；否则显式以 `--without-javagen` 构建并输出警告。
   - macOS 构建 `darwin/arm64` 与 `darwin/amd64` 的 `NoOne.app` 与 `.dmg`；未配置 `MAC_CERTIFICATE_P12` 时回退 ad-hoc 签名，配置签名与 Apple 公证凭据后执行 Developer ID 签名、`notarytool` 公证与带重试的 `stapler` 装订，并对 `arm64` 产物执行无头启动冒烟。
   - 构建五平台离线压缩包（`.zip`/`.tar.gz`）并对 Linux 与 Windows 压缩包执行真实解压启动冒烟校验，最后统一生成 `SHA256SUMS.txt`、签发构建来源证明（Build Provenance Attestation）并发布 GitHub Release（按版本号顺序计算 `Latest` 标记）。

## 约束与失败行为

1. **沙箱原地清理约束**：`scripts/seed-sandbox.sh` 必须使用 `find ... -mindepth 1` 原地清空挂载目录内容，禁止 `rm -rf` 删除顶层挂载目录本身，避免破坏 Docker bind-mount inode 导致容器内看到过期目录；该约束由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestSeedSandboxClearsInPlace` 检验。
2. **许可证与完整性发布门禁**：`build-javagen.sh` 与 `javagen_distribution.py` 对上游 JAR 集合做逐文件 SHA-256 与 SBOM 核对；`license_review.status` 为 `pending` 时阻断生产随包发布。
3. **平台匹配强校验**：`build-macos.sh` 与 `build-cross-platform.sh` 仅允许打包与目标 OS/架构匹配的平台 JRE；`build-macos.sh` 要求在 macOS 宿主执行（依赖 `codesign` 与 `hdiutil`）。
4. **靶场隔离边界**：靶场端口全部绑定 `127.0.0.1`，禁止暴露到公网或非回环网卡；E2E 与集成测试使用独立临时工作区与 `-secret-mode file`。共享靶场锁文件位于 `lab/runtime/.test.lock`，由 `with_lab_lock.py` 的 `lab_lock` 管理，锁等待不计入浏览器单用例超时。外层运行器通过 `NOONE_LAB_LOCK_HELD=1` 标记子进程已持有锁，沙箱脚本据此避免递归申请；直接执行脚本仍会获取排他锁。

## 验证命令

```bash
# 快速护栏与 JavaGen 分发脚本单元测试
just check
just test-javagen

# 指定远程 Docker 主机上的 Java 容器与 Spring 版本矩阵
NOONE_REQUIRE_LAB=1 \
NOONE_TESTCONTAINERS_DOCKER_HOST=tcp://<docker-host>:2375 \
NOONE_REQUIRE_REMOTE_DOCKER=1 \
  go test -count=1 -v ./tests/integration \
  -run '^(TestWebLogicMatrixScriptToDiagnostics|TestWebSphereMatrixScriptToDiagnostics|TestLibertyMatrixScriptToDiagnostics|TestResinMatrixScriptToDiagnostics|TestGeronimoMatrixScriptToDiagnostics|TestSpringMVCMatrix|TestSpringWebFluxMatrix)$'

# 五语言互通测试
just test-interop

# 四语言靶场、集成测试与 Playwright E2E
just lab-up
just lab-seed
just test-integration
just e2e
just lab-rollback
just lab-down
```

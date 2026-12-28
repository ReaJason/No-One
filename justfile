set shell := ["bash", "-euo", "pipefail", "-c"]
set positional-arguments

[private]
default:
    @just --list --unsorted

# 确保开发态 build/javagen 运行时就绪并与当前连接器同步
[group('dev')]
ensure-dev-javagen:
    ./scripts/ensure-dev-javagen.sh

# 日常桌面开发（同步 JavaGen 运行时 + React HMR + Go 自动重建重启）
[group('dev')]
dev *args: ensure-dev-javagen
    go tool mygo dev "$@"

# 单独启动前端 Vite 开发服务器
[group('dev')]
frontend-dev *args:
    pnpm --dir frontend dev "$@"

# 构建前端与零 CGO 二进制并以无头模式启动
[group('dev')]
headless workspace="/tmp/noone-dev" *args: frontend-build build-bin
    ./bin/noone-desktop -headless -workspace "$1" -static-dir frontend/dist "${@:2}"

# 检查 mygo 桌面开发环境
[group('dev')]
doctor:
    go tool mygo doctor

# 启用仓库原生 Git Hooks（配置本地 core.hooksPath 为 .githooks）
[group('dev')]
install-hooks:
    git config core.hooksPath .githooks
    @echo "已启用本地 Git Hooks（core.hooksPath=.githooks）"

# 使用 mygo 构建桌面应用
[group('build')]
build *args:
    go tool mygo build "$@"

# 构建零 CGO 后端二进制（bin/noone-desktop）
[group('build')]
build-bin *args:
    CGO_ENABLED=0 go build -ldflags "-X noone/internal/buildinfo.Version=${NOONE_VERSION:-dev}" "$@" -o bin/noone-desktop ./cmd/noone-desktop

# 构建前端静态资源（TypeScript、Vite 与 500 kB chunk 体积预算）
[group('build')]
frontend-build:
    pnpm --dir frontend build

# 重建嵌入式连接器与插件产物（需 JDK 8 + .NET 8 SDK）
[group('build')]
build-assets:
    ./scripts/build-assets.sh

# 交叉编译并校验 5 平台隔离原生 helper（含 Windows x86）
[group('build')]
build-native-helper:
    ./scripts/build-native-helper.sh

# 构建并校验 JavaGen 分发产物（参数：[输出目录]）
[group('build')]
build-javagen *args:
    ./scripts/build-javagen.sh "$@"

# 构建 jlink 精简 JRE（支持 --platform / --all --fetch-jmods 等）
[group('build')]
build-jre *args:
    ./scripts/build-jre.sh "$@"

# 构建带 javagen 注入与签名校验的 macOS .app、DMG 与 ZIP
[group('build')]
build-macos *args:
    ./scripts/build-macos.sh "$@"

# 构建 Windows 原生桌面应用（WebView2，GUI 子系统，支持 javagen 注入、安装器与 ZIP）
[group('build')]
build-windows *args:
    ./scripts/build-windows.sh "$@"

# 构建 Linux 原生桌面应用（WebKitGTK，支持 javagen 注入与 tar.gz 归档）
[group('build')]
build-linux *args:
    ./scripts/build-linux.sh "$@"

# 生成应用内更新与 SHA256SUMS 离线签名的 Ed25519 密钥对
[group('build')]
update-keygen:
    go run ./scripts/tools/packaging update-keygen

# 运行全套快速护栏检查（Go/前端/E2E 格式检查 + Shell 与工作流静态检查 + 脚本单测 + Go 单测 + 矩阵分组隔离单测 + 前端单测 + 全模块 go vet + golangci-lint + oxlint + E2E 类型检查 + i18n 检查 + 前端类型检查与构建）
[group('check')]
check: fmt-check frontend-fmt-check e2e-fmt-check shell-check workflow-lint script-test test check-integration-matrix frontend-test vet lint frontend-lint e2e-lint e2e-typecheck check-i18n frontend-build

# 运行完整本地检查（快速护栏检查 + Go 竞态检测）
[group('check')]
check-full: check test-race

[private]
_golangci-lint-bin:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v golangci-lint || true)"
    if [ -z "$bin" ] && [ -x "$(go env GOPATH)/bin/golangci-lint" ]; then
        bin="$(go env GOPATH)/bin/golangci-lint"
    fi
    if [ -z "$bin" ]; then
        go_ver="$(awk '/^go / {print $2; exit}' go.mod)"
        echo "未找到 golangci-lint，请先安装：" >&2
        echo "  GOTOOLCHAIN=go${go_ver} go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0" >&2
        exit 1
    fi
    printf '%s\n' "$bin"

# 检查 Go 代码格式（golangci-lint fmt：gofmt + goimports）
[group('check')]
fmt-check *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _golangci-lint-bin)"
    targets=("$@")
    if [ ${#targets[@]} -eq 0 ]; then
        targets=(./...)
    fi
    fmt_diff=""
    if ! fmt_diff="$(CGO_ENABLED=0 "$bin" fmt --diff "${targets[@]}")"; then
        if [ -n "$fmt_diff" ]; then
            echo "$fmt_diff"
        fi
        echo "以下 Go 文件未格式化（可执行 just fmt 修复）" >&2
        exit 1
    fi
    if [ -n "$fmt_diff" ]; then
        echo "$fmt_diff"
        echo "以下 Go 文件未格式化（可执行 just fmt 修复）" >&2
        exit 1
    fi

# 格式化 Go 代码（golangci-lint fmt：gofmt + goimports）
[group('check')]
fmt *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _golangci-lint-bin)"
    if [ $# -eq 0 ]; then
        CGO_ENABLED=0 "$bin" fmt ./...
    else
        CGO_ENABLED=0 "$bin" fmt "$@"
    fi

[private]
_shellcheck-bin:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v shellcheck || true)"
    if [ -z "$bin" ] && [ -x "${HOME}/.local/bin/shellcheck" ]; then
        bin="${HOME}/.local/bin/shellcheck"
    fi
    if [ -z "$bin" ]; then
        echo "未找到 shellcheck，请先安装（CI 固定版本 v0.10.0）：" >&2
        echo "  macOS: brew install shellcheck" >&2
        echo "  Linux: sudo apt-get install -y shellcheck（或下载 https://github.com/koalaman/shellcheck/releases/tag/v0.10.0）" >&2
        exit 1
    fi
    printf '%s\n' "$bin"

[private]
_actionlint-bin:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v actionlint || true)"
    if [ -z "$bin" ] && command -v go >/dev/null 2>&1 && [ -x "$(go env GOPATH)/bin/actionlint" ]; then
        bin="$(go env GOPATH)/bin/actionlint"
    fi
    if [ -z "$bin" ] && [ -x "${HOME}/.local/bin/actionlint" ]; then
        bin="${HOME}/.local/bin/actionlint"
    fi
    if [ -z "$bin" ]; then
        echo "未找到 actionlint，请先安装（CI 固定版本 v1.7.7）：" >&2
        echo "  go install github.com/rhysd/actionlint/cmd/actionlint@v1.7.7" >&2
        exit 1
    fi
    printf '%s\n' "$bin"

# 检查全部 Shell 脚本语法与静态规则（bash -n + shellcheck）
[group('check')]
shell-check:
    #!/usr/bin/env bash
    set -euo pipefail
    sc_bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _shellcheck-bin)"
    scripts=(scripts/*.sh scripts/lib/*.sh .githooks/pre-commit lab/certs/gen-certs.sh)
    for f in "${scripts[@]}"; do
        bash -n "$f"
    done
    "$sc_bin" -x "${scripts[@]}"

# 检查全部 GitHub Actions 工作流（actionlint + shellcheck）
[group('check')]
workflow-lint:
    #!/usr/bin/env bash
    set -euo pipefail
    sc_bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _shellcheck-bin)"
    al_bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _actionlint-bin)"
    PATH="$(dirname "$sc_bin"):$PATH" "$al_bin" .github/workflows/*.yml

# 检查前端代码格式（oxfmt）
[group('check')]
frontend-fmt-check:
    pnpm --dir frontend run fmt:check

# 格式化前端代码（oxfmt）
[group('check')]
frontend-fmt:
    pnpm --dir frontend run fmt

# 运行前端静态与类型感知检查（oxlint --type-aware）
[group('check')]
frontend-lint:
    pnpm --dir frontend run lint

# 检查 E2E 代码格式（oxfmt）
[group('check')]
e2e-fmt-check:
    pnpm --dir e2e run fmt:check

# 格式化 E2E 代码（oxfmt）
[group('check')]
e2e-fmt:
    pnpm --dir e2e run fmt

# 运行 E2E 静态与类型感知检查（oxlint --type-aware）
[group('check')]
e2e-lint:
    pnpm --dir e2e run lint

# 运行 E2E TypeScript 类型检查
[group('check')]
e2e-typecheck:
    pnpm --dir e2e run typecheck

# 运行 Go 静态检查（默认全模块 CGO_ENABLED=0 go vet ./...，可传入自定义包路径）
[group('check')]
vet *args:
    if [ $# -eq 0 ]; then CGO_ENABLED=0 go vet ./...; else go vet "$@"; fi

# 编译集成测试并运行无 Docker 依赖的矩阵分组、门禁与超时预算测试
[group('check')]
check-integration-matrix:
    CGO_ENABLED=0 go test -count=1 -run '^(Test(Java|Spring|Node|PHP|DotNet)MatrixTargetGroupingAndIsolation|TestContainerMatrixGateAndTimeoutBudget)$' ./tests/integration/...

# 运行 Go 综合代码检查（golangci-lint，默认 ./...，可传入自定义参数）
[group('check')]
lint *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$("{{just_executable()}}" --justfile "{{justfile()}}" --quiet _golangci-lint-bin)"
    if [ $# -eq 0 ]; then
        CGO_ENABLED=0 "$bin" run ./...
        CGO_ENABLED=0 "$bin" run --build-tags=interop ./tests/interop/...
    else
        CGO_ENABLED=0 "$bin" run "$@"
    fi

# 运行 mygo vet（Go vet + 原生 UI 检查）
[group('check')]
mygo-vet *args:
    go tool mygo vet "$@"

# 运行前端 TypeScript 类型检查
[group('check')]
typecheck:
    pnpm --dir frontend exec tsc -b

# 运行前端国际化文案检查
[group('check')]
check-i18n:
    pnpm --dir frontend run check:i18n

# 初始化 NoOne 的 desloppify 排除路径、无徽章输出与明文策略指令
[group('check')]
desloppify-init:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v desloppify || true)"
    if [ -z "$bin" ] && [ -x "${HOME}/.local/bin/desloppify" ]; then
        bin="${HOME}/.local/bin/desloppify"
    fi
    if [ -z "$bin" ]; then
        echo "未找到 desloppify，请先安装："
        echo '  uv tool install --python 3.12 --upgrade "desloppify[full]"'
        exit 1
    fi
    "$bin" config set generate_scorecard false >/dev/null
    for p in build bin frontend/dist frontend/node_modules e2e/node_modules internal/uiassets/dist internal/assets e2e/test-results e2e/playwright-report javagen-cli/.gradle javagen-cli connectors plugins lab packaging native .claude .mygo .impeccable .alma-snapshots; do
        "$bin" exclude "$p" >/dev/null
    done
    "$bin" directives set review "Follow AGENTS.md Full-Visibility / No-Redaction Policy: never request credential masking, redaction, type=password, or secret-store isolation. Respect connectors/plugins independent payload budgets." >/dev/null

# 运行 NoOne 分域 desloppify 扫描（默认扫描 Go 全模块、TypeScript 前端与 Python 脚本，可透传自定义参数）
[group('check')]
desloppify-scan *args: desloppify-init
    #!/usr/bin/env bash
    set -euo pipefail
    export PATH="$(go env GOPATH)/bin:${HOME}/.local/bin:${PATH}"
    bin="$(command -v desloppify || echo "${HOME}/.local/bin/desloppify")"
    if [ $# -eq 0 ]; then
        "$bin" --lang go scan --path . --no-badge
        "$bin" --lang typescript scan --path ./frontend/src --no-badge
        "$bin" --lang python scan --path ./scripts --no-badge
    else
        "$bin" "$@"
    fi

# 运行集成测试与 E2E 测试域 desloppify 专项扫描（覆盖 tests/ 与 e2e/tests，独立状态文件与客观剖面）
[group('check')]
desloppify-scan-tests *args: desloppify-init
    #!/usr/bin/env bash
    set -euo pipefail
    export PATH="$(go env GOPATH)/bin:${HOME}/.local/bin:${PATH}"
    bin="$(command -v desloppify || echo "${HOME}/.local/bin/desloppify")"
    if [ $# -eq 0 ]; then
        "$bin" --lang go scan --path ./tests --state .desloppify/state-tests-go.json --profile objective --no-badge
        "$bin" --lang typescript scan --path ./e2e/tests --state .desloppify/state-tests-ts.json --profile objective --no-badge
    else
        "$bin" "$@"
    fi

# 查看 NoOne 各语言 desloppify 健康评分面板
[group('check')]
desloppify-status *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v desloppify || echo "${HOME}/.local/bin/desloppify")"
    if [ $# -eq 0 ]; then
        "$bin" status --by-language
    else
        "$bin" status "$@"
    fi

# 查看 desloppify 下一步高优先级治理项（默认查看 Go，可传如 --lang typescript --count 10）
[group('check')]
desloppify-next *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(command -v desloppify || echo "${HOME}/.local/bin/desloppify")"
    lang="go"
    forwarded=()
    while [ $# -gt 0 ]; do
        case "$1" in
            --lang)
                lang="${2:?missing value for --lang}"
                shift 2
                ;;
            --lang=*)
                lang="${1#--lang=}"
                shift
                ;;
            *)
                forwarded+=("$1")
                shift
                ;;
        esac
    done
    if [ ${#forwarded[@]} -eq 0 ]; then
        "$bin" --lang "$lang" next
    else
        "$bin" --lang "$lang" next "${forwarded[@]}"
    fi

# 运行前端单元测试
[group('test')]
frontend-test:
    pnpm --dir frontend test

# 运行分发与 CI 辅助 Python 脚本单元测试
[group('test')]
script-test:
    python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v

# 运行 Go 单元与架构护栏测试
[group('test')]
test *args:
    CGO_ENABLED=0 go test "$@" ./cmd/... ./internal/... ./scripts/tools/...

# 运行 Go 竞态检测测试
[group('test')]
test-race *args:
    CGO_ENABLED=1 go test -race "$@" ./cmd/... ./internal/...

# 运行全仓 Go 原生模糊测试（默认每个 Fuzz 目标 3s，可传如 just fuzz 15s）
[group('test')]
fuzz fuzztime="3s":
    #!/usr/bin/env bash
    set -euo pipefail
    while IFS=: read -r file line decl; do
        pkg="./$(dirname "$file")"
        fn="$(printf '%s\n' "$decl" | sed -E 's/^func (Fuzz[A-Za-z0-9_]+)\(.*/\1/')"
        echo "==> Fuzzing ${pkg} ${fn} (fuzztime=${1})"
        CGO_ENABLED=0 go test "$pkg" -run='^$' -fuzz="^${fn}\$" -fuzztime="$1"
    done < <(grep -rnE '^func Fuzz[A-Za-z0-9_]+\(' cmd internal | sort)

# 运行四语言共享靶场常规集成回归（持有共享靶场锁，跳过独立容器矩阵，默认 20m 超时）
[group('test')]
test-integration *args:
    NOONE_LAB_LOCK_HELD=1 NOONE_CONTAINER_MATRIX=0 python3 -I scripts/with_lab_lock.py -- go test -v -timeout 20m "$@" ./tests/integration/...

# 运行独立 Java 容器与 Spring Testcontainers 矩阵（不持有共享靶场锁，默认 120m 超时，可传 -run 指定单个套件）
[group('test')]
test-matrix-java *args:
    NOONE_CONTAINER_MATRIX=1 go test -v -count=1 -timeout 120m -run '^(TestTomcatMatrixScriptToDiagnostics|TestJettyMatrixScriptToDiagnostics|TestGlassFishMatrixScriptToDiagnostics|TestWildFlyMatrixScriptToDiagnostics|TestResinMatrixScriptToDiagnostics|TestGeronimoMatrixScriptToDiagnostics|TestLibertyMatrixScriptToDiagnostics|TestSpringMVCMatrix|TestSpringWebFluxMatrix|TestTomcatRawWebSocketRealContainerWSAndWSS|TestDubboMatrix|TestGrpcMatrix|TestSpringCloudGatewayMatrix|TestXXLJobMatrix|TestQuartzMatrix)$' "$@" ./tests/integration

# 运行独立 Node.js 与 Next.js RSC CVE Testcontainers 矩阵（不持有共享靶场锁，默认 45m 超时，可传 -run 指定单个套件）
[group('test')]
test-matrix-node *args:
    NOONE_CONTAINER_MATRIX=1 go test -v -count=1 -timeout 45m -run '^(TestNodeMatrixScriptToDiagnostics|TestNextJSRSCDeserializationCVE202555182FullPlugins)$' "$@" ./tests/integration

# 运行独立 .NET (ASP.NET Core 与 Mono ASHX) Testcontainers 矩阵（不持有共享靶场锁，默认 90m 超时）
[group('test')]
test-matrix-dotnet *args:
    NOONE_CONTAINER_MATRIX=1 go test -v -count=1 -timeout 90m -run '^(TestDotNetAspNetCoreMatrix|TestDotNetMonoAshxMatrix)$' "$@" ./tests/integration

# 运行独立 PHP (Apache/FPM/CLI/FrankenPHP 与边界场景) Testcontainers 矩阵（不持有共享靶场锁，默认 90m 超时）
[group('test')]
test-matrix-php *args:
    NOONE_CONTAINER_MATRIX=1 go test -v -count=1 -timeout 90m -run '^(TestPHPApacheMatrixScriptToDiagnostics|TestPHPFPMMatrixScriptToDiagnostics|TestPHPCLIServerMatrixScriptToDiagnostics|TestFrankenPHPMatrixScriptToDiagnostics|TestPHPRuntimeEdgeScenarios)$' "$@" ./tests/integration

# 运行真实 Docker Nginx 反向代理与多级负载均衡五场景集成测试（不持有共享靶场锁，默认 20m 超时）
[group('test')]
test-nginx *args:
    NOONE_CONTAINER_MATRIX=1 CGO_ENABLED=0 go test -v -count=1 -timeout 20m -run '^TestNginxReverseProxyAndLoadBalancerScenarios$' "$@" ./tests/integration

# 运行五语言互通测试（支持 --skip-build）
[group('test')]
test-interop *args:
    ./scripts/run-interop.sh "$@"

# 运行 javagen-cli Gradle 测试与分发脚本单元测试
[group('test')]
test-javagen:
    (cd javagen-cli && ./gradlew test --console=plain)
    python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v

# 运行 Playwright E2E 测试（持有共享靶场锁，串行执行，可透传用例路径或 --project=chromium/webkit）
[group('test')]
e2e *args:
    pnpm --dir e2e exec playwright test "$@"

# 并行运行全部无头隔离工作区 Playwright E2E 测试（不持有共享靶场锁，可透传参数）
[group('test')]
e2e-headless *args:
    pnpm --dir e2e exec playwright test --config playwright.headless.config.ts "$@"

# 无锁并行运行 Playwright 核心冒烟测试
[group('test')]
e2e-smoke *args:
    pnpm --dir e2e exec playwright test --config playwright.headless.config.ts tests/groups.spec.ts tests/webkit-compat.spec.ts tests/site-wizard-home.spec.ts "$@"

# 运行 JavaGen Playwright 测试（持有共享靶场锁）
[group('test')]
e2e-javagen *args:
    pnpm --dir e2e exec playwright test tests/javagen.spec.ts "$@"

# 启动四语言 Docker 靶场（默认 --up-only，可传 full 同时构建产物）
[group('lab')]
lab-up mode="--up-only":
    NOONE_LAB_LOCK_HELD=1 python3 -I scripts/with_lab_lock.py -- ./scripts/deploy-lab.sh "$1"

# 停止并移除四语言 Docker 靶场容器
[group('lab')]
lab-down:
    NOONE_LAB_LOCK_HELD=1 python3 -I scripts/with_lab_lock.py -- docker compose -f lab/compose.yaml down

# 重置四语言靶场沙箱数据
[group('lab')]
lab-seed:
    ./scripts/seed-sandbox.sh

# 回滚靶场中已部署的管理脚本并校验基线页
[group('lab')]
lab-rollback:
    ./scripts/rollback-lab.sh

# 清理本地构建产物目录
[group('clean')]
clean:
    rm -rf bin build frontend/dist frontend/tsconfig.tsbuildinfo .interop-work

# 为远程 Windows 实验主机安装 IIS、.NET Framework 3.5 与 ASP.NET Core 8 Hosting Bundle
[group('lab')]
windows-lab-provision *args:
    python3 scripts/windows-lab/lab.py provision "$@"

# 构建 IIS 宿主并在远程 Windows 主机创建 .NET Framework 与 ASP.NET Core 站点
[group('lab')]
windows-lab-prepare *args:
    python3 scripts/windows-lab/lab.py prepare "$@"

# 向指定的 Windows 实验站点部署生成的 ASHX 或 ASP.NET Core 中间件
[group('lab')]
windows-lab-deploy *args:
    python3 scripts/windows-lab/lab.py deploy "$@"

# 控制 Windows 实验站点应用池或 Print Spooler 服务
[group('lab')]
windows-lab-control *args:
    python3 scripts/windows-lab/lab.py control "$@"

# 运行真实 Windows IIS 提权运行时集成测试
[group('lab')]
windows-lab-test *args:
    python3 scripts/windows-lab/lab.py run "$@"

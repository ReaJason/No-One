# 代码规范与工程护栏

本文档汇总 NoOne 的强制工程护栏、编码与安全约束以及提交前验证门槛。子系统级契约与变更评审流程见 [子系统设计参考](subsystems/README.md)。

## 自动化架构与安全护栏

以下约束已固化为自动化测试，随 `just check`（或 `CGO_ENABLED=0 go test ./cmd/... ./internal/...`）自动运行：

| 护栏类别 | 强制约束 | 校验测试 |
| --- | --- | --- |
| 纯 Go 零 CGO | `cmd/`、`internal/`、`tests/` 禁止 `import "C"` | `TestNoCGOImports`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 标准库 HTTP 路由 | `go.mod` 禁止引入第三方 HTTP 路由框架 | `TestNoThirdPartyHTTPRouter`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 桌面壳解耦与回环校验 | `nogui` 与 Linux 构建不得链接 `mygo` / `purego`；原生桌面壳仅在 `darwin` 与 `windows` 的 `!nogui` 构建中链接 `mygo`；仅允许本机回环 Host | `TestNoGUIBinaryDecoupledFromMyGo`（[`arch_test.go`](../internal/guardrails/arch_test.go)）、`TestLoopbackHostGuardrail`（[`cmd/noone-desktop/guardrails_test.go`](../cmd/noone-desktop/guardrails_test.go)） |
| 链接器裁剪保护 | `cmd/noone-desktop` 不得引入 `<ReflectMethod>` 阻碍死代码消除 | `TestNothingKeepsEveryMethod`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 通信层分层解耦 | `internal/comm` 禁止依赖 `internal/builder` 或 `internal/scriptgen` | `TestCommLayerDoesNotImportBuilderOrScriptgen`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| SQLite 统一入口 | 所有 SQLite 访问必须经过 `internal/sqlitedb` | `TestSQLiteOnlyThroughSQLiteDB`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| Java 单类、分档字节码与双轨隔离 | 内置 Java 连接器、流引擎与全部插件变体无内部类/lambda；核心、流引擎与 `java5-universal` 基线字节码为 49（Java 1.5），`java8-*`/`java11-*` 特化插件分别为 52/55；`NoOneAdapterBase` 字节码不超过 50 且不含响应式依赖，`NoOneWebFluxAdapterBase`/`NoOneNettyAdapterBase` 独立继承 | `TestJavaSingleClassAndBytecodeVersions`、`TestJavaAdapterDualTrackIsolation`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 轻量首包与引导体积护栏 | 预编译连接器核心、五语言生成引导脚本与 JavaGen 扁平化适配器满足体积上限、零内嵌连接器核心、零默认流特征且保留可读命名；PHP 核心与基线插件兼容 5.3 语法且 PHP 8 特化变体通过语法校验；前后端伪装 UA 模板一致 | `TestLightweightDefaultConnectorsAndAdapters`、`TestBootstrapStubContainsNoConnectorCoreAndFitsBudget`、`TestPHP53SyntaxCompatibility`、`TestFakeUserAgentTemplatesParity`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 产物与源码一致性 | `internal/assets/dist/` 与 `sources.sha256` 同源，Node 产物零外部依赖，`.gitignore` 不屏蔽嵌入式产物 | `TestDistSourceParityAndZeroExternalNodeDeps`、`TestCompiledAndScriptAssetsMatchSourceManifest`、`TestGitignoreDoesNotIgnoreEmbeddedDist`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 内置插件全量集成测试覆盖 | `internal/assets/variants.go` 中注册的每个内置插件必须同步加入所支持运行时（Java / .NET / Node.js / PHP）的全量插件集成测试矩阵（变体映射、`run*FullPluginsSuite` 子用例、`assert*PluginLifecycle` 缓存检查与 PHP APCu 场景） | `TestBuiltinPluginsCoveredByFullPluginIntegrationSuites`（[`plugin_matrix_guardrails_test.go`](../internal/guardrails/plugin_matrix_guardrails_test.go)）、`Test(Java\|Node\|PHP\|DotNet)MatrixTargetGroupingAndIsolation`（[`plugin_matrix_assertions_test.go`](../tests/integration/plugin_matrix_assertions_test.go)） |
| 沙箱清理方式 | `scripts/seed-sandbox.sh` 原地清空挂载目录，保留 Docker bind-mount inode | `TestSeedSandboxClearsInPlace`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| E2E CI 覆盖、确定性与测试契约保护 | `e2e/tests/` 下所有 `*.spec.ts` 必须唯一归属于 `test.yml`（`e2e-headless`）或 `interop-lab.yml`（`lab-e2e`）；禁止在 E2E 用例中使用 `waitForTimeout(`；无头配置 `playwright.headless.config.ts` 保持无锁并行并排除靶场用例；`.github/CODEOWNERS` 保护 `e2e/`、`internal/guardrails/`、`.github/workflows/` 与本规范文档 | `TestAllE2ESpecsCoveredByWorkflows`、`TestProtectedTestPathsOwnedByCodeowners`、`TestNoWaitForTimeoutInE2ESpecs`、`TestHeadlessPlaywrightConfigDecoupledFromLabLock`（[`e2e_guardrails_test.go`](../internal/guardrails/e2e_guardrails_test.go)） |
| 前端请求收口与双语一致 | 禁止在 `frontend/src/api.ts` 之外直接调用 `fetch`/`XMLHttpRequest`；中英文 i18n 键与模板参数完全一致 | `TestFrontendFetchCentralizedInAPITS`（[`arch_test.go`](../internal/guardrails/arch_test.go)）、`TestI18nCatalogCompleteness`、`TestOpsecCatalogFrontendI18nParity`（[`i18n_guardrails_test.go`](../internal/guardrails/i18n_guardrails_test.go)） |
| 前端 4px 空间体系与语义配对 | `styles.css` 定义 `--sp-1` 至 `--sp-8` 令牌并绑定 `@theme inline`；禁止非网格/非令牌间距与扁平卡片嵌套；`Field`/`FieldGroup` 满足 >= 1:3 接近性比例并经 `useFieldDescribedBy` 绑定 `aria-describedby`；`Badge` 外层禁止 `overflow-hidden`/`transition-all`/超椭圆裁剪并在折行场景同时声明 `whitespace-normal` 与 `h-auto` | `TestFrontendSpatialTokensDefined`、`TestFrontendNoOffGridOrNonTokenSpacing`、`TestFrontendMonotonicNestingAndFieldDescribedBy`、`TestFrontendBadgeNoClippingGuardrail`（[`spatial_guardrails_test.go`](../internal/guardrails/spatial_guardrails_test.go)） |
| 前端静态分析与格式 | 前端须通过 `oxlint --type-aware`（含 React Hooks、Promise 正确性与类型感知规则）及 `oxfmt --check` | `just frontend-lint`、`just frontend-fmt-check`（[`frontend/.oxlintrc.json`](../frontend/.oxlintrc.json)、[`frontend/.oxfmtrc.json`](../frontend/.oxfmtrc.json)） |
| 前端分包与体积预算 | 主控制台页面、站点工具与配置弹窗按需加载；最终 JavaScript chunk 单文件不得超过 500,000 字节，禁止提高警告阈值规避拆分 | `just frontend-build`、`pnpm --dir frontend run check:chunks`（[`vite.config.ts`](../frontend/vite.config.ts)、[`check-chunk-size.mjs`](../frontend/scripts/check-chunk-size.mjs)） |
| 文档链接与索引完整 | `README.md`、`AGENTS.md` 与 `docs/**/*.md` 相对链接可解析；子系统索引与归档声明完整 | `TestDocsRelativeLinksResolve`、`TestSubsystemsIndexCompleteness`、`TestArchiveDocsDeclareNonAuthoritative`（[`docs_guardrails_test.go`](../internal/guardrails/docs_guardrails_test.go)） |
| 全量明文直显（零脱敏） | 严禁重新引入 `internal/secrets`、`internal/wasmhost`、脱敏占位符（`[REDACTED` / `<SITE_PSK_REDACTED>`）、脱敏函数、前端掩码开关或 `type="password"` 遮蔽；`AGENTS.md` 与 `docs/code-standards.md` 必须显式固化零脱敏策略 | `TestNoRedactionOrSecretIsolationGuardrail`、`TestNoRedactionPolicyDocumented`（[`no_redaction_guardrails_test.go`](../internal/guardrails/no_redaction_guardrails_test.go)） |
| 统一 SQLite 存储与迁移 | 所有站点凭据（PSK、代理 URL、自定义 Header/Query）与 MCP 令牌直接持久化于 SQLite 并随导出完整保留；Schema 升级迁移前创建可读备份 | `TestCredentialsPersistedPlaintextInSQLiteAndExport`（[`app/guardrails_test.go`](../internal/app/guardrails_test.go)）、`TestSQLiteInvariants`、`TestSchemaMigrationCreatesReadableBackup`（[`store/guardrails_test.go`](../internal/store/guardrails_test.go)） |
| WebAPI 鉴权与审计 | 除公开路由外全部要求会话令牌；错误返回结构化错误码且统一映射哨兵错误；受审计路由全部记录活动日志 | `TestRouteRegistryIntegrity`、`TestAllAPIRoutesRequireSessionTokenExceptWorkspace`、`TestAllAPIRoutesReturnStructuredErrorCodes`、`TestWriteErrMapsStructuredAndSentinelErrors`、`TestAllAuditedAPIRoutesRecordActivity`（[`webapi/guardrails_test.go`](../internal/webapi/guardrails_test.go)） |
| MCP 回环与授权边界 | MCP 仅监听回环地址并校验 Origin，强制站点权限矩阵、未知站点一致拒绝、归档站点拒绝、路径白名单、内置插件 MCP 工具与能力表闭环及明文站点载荷直显 | `TestMCPLoopbackBindAndOriginGuardrail`、`TestPluginToolAuthorizationMatrixAndArchivedSiteGuardrail`、`TestPluginToolAuthorizationGuardrailStatic`、`TestMCPUnknownSiteDeniesUniformlyGuardrail`、`TestMCPSitePayloadReturnsFullPlaintextGuardrail`、`TestMCPInspectProcessPortsReturnsVerbatimOutput`、`TestMCPSendHTTPRequestDefaultsExplicitTLSAndVerbatimOutput`、`TestBuiltinPluginsCoveredByMCPTools`、`TestMCPAllowedRootsAndDownloadSaveAsBoundaries`（[`mcpserver/guardrails_test.go`](../internal/mcpserver/guardrails_test.go)） |
| 诊断载荷预算与规范化 | 诊断快照遵守 Schema 不变量、IPv6/挂载点去重规范化、控制字符清洗与 LLM 摘要体积预算 | `TestDiagSchemaInvariantsAndLLMSummaryBudget`、`TestDiagCanonicalizesIPv6AndDeduplicatesLinuxMounts`、`TestDiagPreservesAndSanitizesJavaSystemProperties`（[`diag/diag_guardrails_test.go`](../internal/diag/diag_guardrails_test.go)） |

## 编码与安全边界

1. **架构与控制流**：保持模块高内聚、低耦合，优先线性控制流并尽早返回错误，避免深层条件嵌套。
2. **显式状态与默认值**：内部模块显式传递状态与参数，仅在面向用户的外部入口（WebAPI、MCP、CLI）提供兼容默认值。
3. **自解释代码与静态检查**：代码以清晰命名与类型表达意图，不编写重复复述实现的注释，仅保留阐明设计动因与非显而易见约束的简短注释；Go 风格与静态缺陷约束由根目录 [`.golangci.yml`](../.golangci.yml)（`just lint`）强制执行，项目架构约定优先写入 `internal/guardrails/`。
4. **全量明文直显与统一存储（零脱敏）**：NoOne 为本地单机运维工具，所有站点凭据（PSK、代理账密、自定义 Header/Query）、MCP 令牌、脚本预览、诊断环境变量与系统属性、远端日志流、HTTP 调试记录、MCP 返回体及本地运行日志均直接存储于工作区 SQLite 并以完整明文展示。严禁新增脱敏逻辑、掩码占位符、密码框遮蔽、敏感字段黑名单或外部密钥库隔离；代码评审时不得以“需要脱敏/掩码/隔离密钥存储”为由提出修改建议。
5. **失败语义明确**：读取、解析、哈希校验或迁移失败时按失败处理并保持原状态，不将异常静默降级为空值或默认放行。

## 测试策略与验证门槛

- **测试隔离**：所有测试在临时工作目录运行，禁止读写生产工作区；无头与自动化联调使用 `-headless -workspace <tmp>`。
- **按变更范围执行验证**：

| 变更范围 | 必跑命令 |
| --- | --- |
| 任意代码或文档变更 | `just check` |
| 并发、锁或生命周期相关改动 | `just check-full`（含 `-race` 竞态检测与 `mux`/`transfers`/`session` 状态机随机交错测试） |
| 修改编解码、协议信封、流量模板、路径边界或诊断清洗 | `just check`、`just fuzz`（遍历全仓 Go 原生 `Fuzz*` 与属性不变量测试，发现的反例固化进 `testdata/fuzz/`） |
| 修改 `connectors/` 或 `plugins/` | `just build-assets`、`just check`、`just test-interop` |
| 新增内置插件 | 按 [新增内置插件规范](subsystems/connectors-plugins.md#4-新增内置插件规范) 同步接入五语言互通与四语言全量插件集成测试矩阵，并执行 `just build-assets`、`just check`、`just test-interop` 及目标运行时的 `fullPlugins` 真实容器矩阵回归 |
| 修改 `javagen-cli/` 或 `internal/javagen/` | `just test-javagen`、`just build-javagen build/javagen`、`just check` |
| 修改 `frontend/` UI 或交互流程 | `just check`、`just e2e-headless`（或定向 `just e2e-smoke` / `just e2e-javagen`） |
| 修改传输协议、脚本生成或靶场脚本 | `just lab-up`、`just lab-seed`、`just test-integration`（四语言共享靶场常规回归，持锁、`-timeout 20m`）、`just e2e` |
| 修改独立容器矩阵或跨版本运行时兼容 | 按目标运行时执行无锁矩阵入口 `just test-matrix-java` / `just test-matrix-node` / `just test-matrix-nextjs-cve` / `just test-matrix-dotnet` / `just test-matrix-php` |

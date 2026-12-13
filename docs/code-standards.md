# 代码规范与工程护栏

本文档汇总 NoOne 的强制工程护栏、编码与安全约束以及提交前验证门槛。子系统级契约与变更评审流程见 [子系统设计参考](subsystems/README.md)。

## 自动化架构与安全护栏

以下约束已固化为自动化测试，随 `just check`（或 `CGO_ENABLED=0 go test ./cmd/... ./internal/...`）自动运行：

| 护栏类别 | 强制约束 | 校验测试 |
| --- | --- | --- |
| 纯 Go 零 CGO | `cmd/`、`internal/`、`tests/` 禁止 `import "C"` | `TestNoCGOImports`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 标准库 HTTP 路由 | `go.mod` 禁止引入第三方 HTTP 路由框架 | `TestNoThirdPartyHTTPRouter`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 桌面壳解耦 | `nogui` 与非 macOS 构建不得链接 `mygo` / `purego` | `TestNoGUIBinaryDecoupledFromMyGo`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 链接器裁剪保护 | `cmd/noone-desktop` 不得引入 `<ReflectMethod>` 阻碍死代码消除 | `TestNothingKeepsEveryMethod`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| SQLite 统一入口 | 所有 SQLite 访问必须经过 `internal/sqlitedb` | `TestSQLiteOnlyThroughSQLiteDB`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| Java 单类与 1.5 字节码 | 内置 Java 连接器与插件无内部类/lambda，字节码主版本不超过 49（Java 1.5） | `TestJavaSingleClassAndBytecodeVersions`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 产物与源码一致性 | `internal/assets/dist/` 与 `sources.sha256` 同源，Node 产物零外部依赖，`.gitignore` 不屏蔽嵌入式产物 | `TestDistSourceParityAndZeroExternalNodeDeps`、`TestCompiledAndScriptAssetsMatchSourceManifest`、`TestGitignoreDoesNotIgnoreEmbeddedDist`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 沙箱清理方式 | `scripts/seed-sandbox.sh` 原地清空挂载目录，保留 Docker bind-mount inode | `TestSeedSandboxClearsInPlace`（[`arch_test.go`](../internal/guardrails/arch_test.go)） |
| 前端请求收口与双语一致 | 禁止在 `frontend/src/api.ts` 之外直接调用 `fetch`/`XMLHttpRequest`；中英文 i18n 键与模板参数完全一致 | `TestFrontendFetchCentralizedInAPITS`（[`arch_test.go`](../internal/guardrails/arch_test.go)）、`TestI18nCatalogCompleteness`（[`i18n_guardrails_test.go`](../internal/guardrails/i18n_guardrails_test.go)） |
| 文档链接与索引完整 | `README.md`、`AGENTS.md` 与 `docs/**/*.md` 相对链接可解析；子系统索引与归档声明完整 | `TestDocsRelativeLinksResolve`、`TestSubsystemsIndexCompleteness`、`TestArchiveDocsDeclareNonAuthoritative`（[`docs_guardrails_test.go`](../internal/guardrails/docs_guardrails_test.go)） |
| 凭据与数据库边界 | PSK、敏感 Header/Query/Cookie 严禁写入 SQLite 或导出文件；Schema 8 迁移前创建可读备份 | `TestCredentialsNeverPersistedInSQLiteOrExport`（[`app/guardrails_test.go`](../internal/app/guardrails_test.go)）、`TestSQLiteInvariants`、`TestSchema8MigrationCreatesReadableBackup`（[`store/guardrails_test.go`](../internal/store/guardrails_test.go)） |
| WebAPI 鉴权与审计 | 除公开路由外全部要求会话令牌；错误返回结构化错误码；受审计路由全部记录活动日志 | `TestRouteRegistryIntegrity`、`TestAllAPIRoutesRequireSessionTokenExceptWorkspace`、`TestAllAPIRoutesReturnStructuredErrorCodes`、`TestAllAuditedAPIRoutesRecordActivity`（[`webapi/guardrails_test.go`](../internal/webapi/guardrails_test.go)） |
| MCP 回环与授权边界 | MCP 仅监听回环地址并校验 Origin，强制站点权限矩阵、归档站点拒绝、路径白名单与密钥脱敏 | `TestMCPLoopbackBindAndOriginGuardrail`、`TestPluginToolAuthorizationMatrixAndArchivedSiteGuardrail`、`TestMCPSitePayloadRedactsSecretsGuardrail`、`TestMCPAllowedRootsAndDownloadSaveAsBoundaries`（[`mcpserver/guardrails_test.go`](../internal/mcpserver/guardrails_test.go)） |
| 诊断载荷预算 | 诊断快照遵守 Schema 不变量与 LLM 摘要体积预算 | `TestDiagSchemaInvariantsAndLLMSummaryBudget`（[`nnep/diag_guardrails_test.go`](../internal/nnep/diag_guardrails_test.go)） |

## 编码与安全边界

1. **架构与控制流**：保持模块高内聚、低耦合，优先线性控制流并尽早返回错误，避免深层条件嵌套。
2. **显式状态与默认值**：内部模块显式传递状态与参数，仅在面向用户的外部入口（WebAPI、MCP、CLI）提供兼容默认值。
3. **自解释代码**：代码以清晰命名与类型表达意图，不编写重复复述实现的注释，仅保留阐明设计动因与非显而易见约束的简短注释；能由静态测试强制的约定优先写入 `internal/guardrails/`。
4. **凭据隔离**：PSK、`Authorization`、敏感 Cookie、敏感 Header 与敏感 Query 参数仅通过 `internal/secrets` 加密存储，禁止写入 SQLite、数据库导出、预览文本、脚本文件名、URL、命令行参数或审计日志。
5. **失败语义明确**：读取、解析、哈希校验或迁移失败时按失败处理并保持原状态，不将异常静默降级为空值或默认放行。

## 测试策略与验证门槛

- **测试隔离**：所有测试在临时工作目录运行，禁止读写本机真实 Keychain 或生产工作区；无头与自动化联调使用 `-headless -secret-mode file -workspace <tmp>`。
- **按变更范围执行验证**：

| 变更范围 | 必跑命令 |
| --- | --- |
| 任意代码或文档变更 | `just check` |
| 并发、锁或生命周期相关改动 | `just check-full`（含 `-race` 竞态检测） |
| 修改 `connectors/` 或 `plugins/` | `just build-assets`、`just check`、`just test-interop` |
| 修改 `javagen-cli/` 或 `internal/javagen/` | `just test-javagen`、`just build-javagen build/javagen`、`just check` |
| 修改 `frontend/` UI 或交互流程 | `just check`、`just e2e`（或定向 `just e2e-smoke` / `just e2e-javagen`） |
| 修改传输协议、脚本生成或靶场脚本 | `just lab-up`、`just lab-seed`、`just test-integration`、`just e2e` |

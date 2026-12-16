# 本地存储与凭据隔离

NoOne 将非敏感状态数据（站点元数据、分组、流量模板库、诊断快照、MCP 权限与审计日志）存入本地工作区 SQLite 数据库，将全部敏感凭据（站点 32 字节 PSK、代理认证信息、敏感自定义 Header/Query、MCP 访问密钥）隔离在独立的 `internal/secrets` 凭据存储中。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| SQLite 唯一驱动入口 | 在 `init()` 中过滤畸形环境变量防止 `modernc.org/libc` 崩溃，封装唯一约束错误判定（`IsUniqueConstraint`） | [`sqlitedb.go`](../../internal/sqlitedb/sqlitedb.go) |
| 持久化存储与迁移 | SQLite Schema 建表、版本迁移与备份恢复、站点/能力注册表（`capability_registry`）/风险端口预设（`port_scan_presets`）/哈希链因果审计（`causal_audit_logs`）CRUD 及存储无关接口（`EndpointRegistry`、`StreamRouter`） | [`store.go`](../../internal/store/store.go)、[`nnep2_schema.go`](../../internal/store/nnep2_schema.go)、[`port_scan_presets.go`](../../internal/store/port_scan_presets.go) |
| 凭据存储后端 | 32 字节 PSK（`Store`）与通用短字符串凭据（`StringStore`）存储；提供 `KeychainStore` 与 `FileStore` 两种零 CGO 实现 | [`secrets.go`](../../internal/secrets/secrets.go) |
| 控制面隔离与导出边界 | 站点凭据读写、工作区文件锁（`flock_unix.go` / `flock_windows.go`）、数据库安全导出与审计脱敏 | [`app.go`](../../internal/app/app.go)、[`activity_details.go`](../../internal/app/activity_details.go)、[`flock_unix.go`](../../internal/app/flock_unix.go)、[`flock_windows.go`](../../internal/app/flock_windows.go) |

## 主运行路径与状态流转

### 1. SQLite 初始化与 Schema 迁移

1. **驱动初始化**：所有需要访问 SQLite 的代码必须通过 `noone/internal/sqlitedb` 导入驱动。`sqlitedb.init()` 调用 `WellFormedEnviron` 剔除缺少 `=` 的异常环境变量条目后再注入 `modernc.org/libc`（保留 Windows 盘符变量如 `=C:=C:\...`），防止桌面端被外部启动器或安全软件注入畸形环境时进程直接退出。
2. **Schema 8 + NNEP/2.0 扩展表结构**：当前 `store.SchemaVersion = 8`，核心表包括 `site_groups`、`sites`（含非空唯一索引 `idx_sites_site_base_id_hex` 约束并小写规范化的 `site_base_id_hex`、`mount_type`、`capabilities_json`、`preferred_stream_mode`、`env_tags_json`、受 `CHECK` 与插入/更新触发器双重约束的 `status` 四态：`active`/`revoked`/`maintenance`/`archived`）、`traffic_profiles`、`capability_registry`（`seedBuiltinCapabilities` 预置 6 条内置能力：`sys.env_probe`/`fs.stat_read`/`log.tail` 为 `declarative_api`，`diag.sys_info`/`fs.manager`/`cmd.exec` 为 `in_process_payload`）、`causal_audit_logs`（SHA-256 哈希链防篡改审计，创世哈希 `GenesisAuditHash` 为 64 个 `'0'`，经 `ComputeCausalAuditHash` / `AppendCausalAudit` 串行衔接）、`collection_runs`、`snapshots`、`mcp_config`、`mcp_site_permissions`、`port_scan_presets`（风险端口分类预设表，首次建表时通过 `seedDefaultPortScanPresets` 预置 5 组内置分类，支持新增/修改/删除及按内置项重置）、`activity_log`。`AppendActivity` 同步向 `causal_audit_logs` 串行写入链路哈希，并可通过 `VerifyCausalAuditChain` 逐条校验完整性；`EndpointRegistry`（由 `*Store` 实现，含 `SetSitePreferredStreamMode` 读写受校验的流升级偏好）与 `StreamRouter`（`MemoryStreamRouter`）解耦存储与流路由实现；`app.Service.RevokeSite`（内部服务层接口，尚未暴露独立 WebAPI/MCP 路由）通过 `SetSiteLifecycleStatus` 持久化置 `revoked`、立即清除站点会话缓存并记录 `site.revoke` 审计。
3. **带备份的事务迁移**：打开既有数据库且 `PRAGMA user_version < 8` 时，先生成带时间戳的备份文件（`<dbPath>.schema8.<ts>.bak`）并校验副本可读，随后在事务内执行列补齐、历史 `sites` 表重建（如补充 `asp` 运行时约束）与旧库 Query 参数元数据恢复；迁移失败时关闭连接并恢复备份，保持原数据库可用。

### 2. 凭据存储后端选择

`cmd/noone-desktop` 通过 `-secret-mode` 参数选择后端：

| 模式 | 实现 | 存储位置与机制 | 适用场景 |
| --- | --- | --- | --- |
| `keychain`（macOS 桌面默认） | `KeychainStore` | 调用 `/usr/bin/security -i` 通过 stdin 写入 macOS 登录钥匙串（服务名默认 `io.noone.desktop.psk`），不经过 `argv`，零 CGO | macOS 桌面正式使用 |
| `file` | `FileStore` | 写入工作区专用 keyring 目录（目录 `0700`、文件 `0600`），通过临时文件 + `chmod 0600` + 原子重命名落盘 | 无头模式、CI、自动化测试、非 macOS 平台 |

### 3. 凭据引用与生命周期

- `sites` 表仅保存 `credential_ref`、`credential_bound`、`proxy_has_auth`、`custom_header_names`、`custom_query_param_names` 等非敏感索引元数据，具体 PSK、代理密码、自定义 Header 值与自定义 Query 值通过对应引用键存入 `secrets.Store` / `secrets.StringStore`。
- 站点删除时同步清理对应凭据条目；密钥轮换时仅在新脚本生成并校验通过后切换主凭据，失败时按独立回滚上下文恢复旧密钥与绑定状态（详见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)）。

## 约束与失败行为

1. **禁止直接引入 SQLite 驱动**：除 `internal/sqlitedb` 外，仓库内禁止直接 import `modernc.org/sqlite`、`modernc.org/sqlite/lib` 或 `modernc.org/libc`，由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestSQLiteOnlyThroughSQLiteDB` 强制校验。
2. **SQLite 与导出零明文凭据**：PSK、敏感 Header、敏感 Query 参数、代理凭据和 MCP 密钥严禁落入 SQLite、数据库导出文件或活动日志；由 [`app/guardrails_test.go`](../../internal/app/guardrails_test.go) 的 `TestCredentialsNeverPersistedInSQLiteOrExport` 持续校验。
3. **无头与测试环境隔离**：所有单元测试与自动化联调使用 `-secret-mode file -workspace <tmp>`，禁止读写本机真实登录钥匙串或默认生产工作区。
4. **单实例工作区互斥**：工作区目录通过跨平台文件锁（`flock_unix.go` / `flock_windows.go`）防止多个控制面实例并发改写同一数据库与凭据目录。

## 验证命令

```bash
# SQLite 包装层、Schema 迁移备份与凭据边界护栏测试
CGO_ENABLED=0 go test -v ./internal/sqlitedb/... ./internal/store/... ./internal/secrets/... ./internal/app/...
just check
```

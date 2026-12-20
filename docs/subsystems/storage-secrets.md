# 本地存储与工作区状态

NoOne 将全部工作区状态数据与站点/MCP 凭据（站点元数据、分组、32 字节 PSK、完整代理 URL、自定义 Header/Query 键值对、流量模板库、诊断快照、MCP 明文令牌与权限、审计日志）统一持久化在本地工作区 SQLite 数据库（`<workspace>/noone.db`）中，不依赖操作系统钥匙串或外部密钥目录。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| SQLite 唯一驱动入口 | 在 `init()` 中过滤畸形环境变量防止 `modernc.org/libc` 崩溃，封装唯一约束错误判定（`IsUniqueConstraint`） | [`sqlitedb.go`](../../internal/sqlitedb/sqlitedb.go) |
| 持久化存储与迁移 | SQLite Schema 建表、版本迁移与备份恢复、站点（含 `psk_hex`/`proxy_url`/`tls_fingerprint`/`tls_ja3`/`custom_headers_json`/`custom_query_params_json`）/流量模板与连接密码（`traffic_profiles`）/独立生成器历史记录（`generator_history`）/能力注册表（`capability_registry`）/权限状态快照与站点偏好（`site_privileges`、`site_privilege_preferences`）/站点工作台工具偏好（`site_workspace_preferences`）/风险端口预设（`port_scan_presets`）/命令执行历史（`cmd_exec_history`，含 `privilege_json`）/HTTP 调试历史（`http_repeater_history`，含完整响应体与错误信息）/站点离线缓存与操作历史（`site_fs_dir_cache`、`site_fs_file_cache`、`site_file_transfers`、`site_port_scan_history`、`site_proc_net_history`、`site_java_container_history`、`site_plugin_snapshots`、`site_plugin_history`）/MCP 明文配置（`mcp_config.token`）/哈希链因果审计（`causal_audit_logs`）CRUD 及存储无关接口（`EndpointRegistry`、`StreamRouter`） | [`store.go`](../../internal/store/store.go)、[`nnep2_schema.go`](../../internal/store/nnep2_schema.go)、[`generator_history.go`](../../internal/store/generator_history.go)、[`site_privileges.go`](../../internal/store/site_privileges.go)、[`site_preferences.go`](../../internal/store/site_preferences.go)、[`port_scan_presets.go`](../../internal/store/port_scan_presets.go)、[`cmd_exec_history.go`](../../internal/store/cmd_exec_history.go)、[`http_repeater_history.go`](../../internal/store/http_repeater_history.go)、[`site_cache.go`](../../internal/store/site_cache.go) |
| 控制面存储与锁边界 | 站点与凭据读写、自包含站点分享链接编解码与导入（`noone://site/v1/...`）、工作区单实例文件锁（`flock_unix.go` / `flock_windows.go`）、数据库导出与活动日志写入 | [`app.go`](../../internal/app/app.go)、[`site_share.go`](../../internal/app/site_share.go)、[`activity_details.go`](../../internal/app/activity_details.go)、[`flock_unix.go`](../../internal/app/flock_unix.go)、[`flock_windows.go`](../../internal/app/flock_windows.go) |

## 主运行路径与状态流转

### 1. SQLite 初始化与 Schema 迁移

1. **驱动初始化**：所有需要访问 SQLite 的代码必须通过 `noone/internal/sqlitedb` 导入驱动。`sqlitedb.init()` 调用 `WellFormedEnviron` 剔除缺少 `=` 的异常环境变量条目后再注入 `modernc.org/libc`（保留 Windows 盘符变量如 `=C:=C:\...`），防止桌面端被外部启动器或安全软件注入畸形环境时进程直接退出。
2. **Schema 11 + NNEP/2.0 扩展表结构**：当前 `store.SchemaVersion = 11`，核心表包括 `site_groups`、`sites`（含 `psk_hex`、完整 `proxy_url`、`tls_fingerprint`、`tls_ja3`、`custom_headers_json`、`custom_query_params_json`、小写规范化且支持多站点共享同一 `TrafficProfile` 身份的 `site_base_id_hex` 索引 `idx_sites_site_base_id_hex`、`mount_type`、`capabilities_json`、`preferred_stream_mode`、`env_tags_json`、受 `CHECK` 与插入/更新触发器双重约束的 `status` 四态：`active`/`revoked`/`maintenance`/`archived`）、`traffic_profiles`（含 `password` 明文连接密码与确定性派生 `psk_hex` 列）、`generator_history`（独立生成器持久化历史记录表，保存运行时、生成模式 `builtin`/`javagen`、模板或 Packer 标识、绑定流量模板 ID/名称/契约哈希、主产物文件名/SHA-256/体积、JavaGen 高级参数 `java_options_json` 与完整明文脚本产物 `script_json`，相同 `(runtime, mode, profile_id, traffic_profile_id, sha256)` 重生成时自动去重刷新置顶并按默认 50 条上限裁剪，随数据库导出完整保留）、`capability_registry`（`seedBuiltinCapabilities` 预置 11 条能力记录：`sys.env_probe`/`fs.stat_read`/`log.tail` 为 `declarative_api`，`diag.sys_info`/`fs.manager`/`cmd.exec`/`priv.core`/`net.port_scan`/`sys.proc_net`/`net.http_repeater`/`java.container` 为 `in_process_payload`；`priv.core` 为仅 `.NET` 的内部关键插件）、`site_privileges`（按站点保存权限状态、身份、范围、技术、成功链 `chain_id`、执行器、`boot_instance_id`、`capability_id`、空闲过期时间与最近错误，随站点删除级联清理）、`site_privilege_preferences`（按站点保存命令身份偏好、`selected_chains_json`、`allow_file_drop` 与更新时间，供刷新、重新进入站点与服务重启后恢复，随站点删除级联清理）、`site_workspace_preferences`（按站点保存工作台各工具配置偏好 `preferences_json`：命令执行解释器/编码/超时/换行/工作目录、文件管理目录树开关/排序/分页/查看模式与分段大小、风险端口检测目标/预设/超时/并发、进程与端口布局/分栏/排序/筛选/对比开关、HTTP 调试器超时/重定向/TLS/历史面板/子页签、系统诊断详情页签，支持局部事务合并与校验，随站点删除级联清理并随数据库导出保留）、`causal_audit_logs`（SHA-256 哈希链防篡改审计，创世哈希 `GenesisAuditHash` 为 64 个 `'0'`，经 `ComputeCausalAuditHash` / `AppendCausalAudit` 串行衔接）、`collection_runs`、`snapshots`、`mcp_config`（含明文 `token` 与兼容 `token_hash`）、`mcp_site_permissions`、`port_scan_presets`（风险端口分类预设表，首次建表时通过 `seedDefaultPortScanPresets` 预置 5 组内置分类，支持新增/修改/删除及按内置项重置）、`http_repeater_history`（按站点关联 `ON DELETE CASCADE` 存储 HTTP 调试器明文请求草稿、响应元数据、完整响应体 `response_json` 与错误信息 `error_message`，事务追加并按站点上限裁剪，随数据库导出保留并随站点删除级联清理）、`cmd_exec_history`（按站点关联 `ON DELETE CASCADE` 存储命令执行输入、工作目录、编码、明文输出、错误信息与 `privilege_json` 身份元数据，事务追加并按单站点默认 200 条上限裁剪，按时间正序回放，随数据库导出保留并随站点删除级联清理）、站点离线缓存与操作历史表组（`site_fs_dir_cache` 按规范化路径缓存目录列表、`site_fs_file_cache` 按路径与分段参数缓存已读取或写入的文件内容分片、`site_file_transfers` 持久化异步传输任务并在进程重启时恢复历史状态、`site_port_scan_history` 持久化每次端口扫描参数与结果、`site_proc_net_history` 持久化每次进程端口快照并对单侧刷新合并最近完整快照、`site_java_container_history` 持久化 Java 容器组件检查与卸载快照、`site_plugin_snapshots` 与 `site_plugin_history` 持久化插件状态快照及每次加载/调用/卸载参数与输出，由 `GetSiteCacheSummary` 聚合统计，全部经 `ON DELETE CASCADE` 随站点删除级联清理并随数据库导出完整保留）、`activity_log`。`AppendActivity` 在同一 SQLite 事务内同步写入 `activity_log` 与 `causal_audit_logs` 链路哈希并传播错误，任一步失败整体回滚；`scanMCPSitePermission` 对损坏的 `scopes_json` / `allowed_roots_json` 返回错误以保持授权默认拒绝，仅保留成功解码后的显式空数组语义。可通过 `VerifyCausalAuditChain` 逐条校验完整性；`EndpointRegistry`（由 `*Store` 实现，含 `SetSitePreferredStreamMode` 读写受校验的流升级偏好）与 `StreamRouter`（`MemoryStreamRouter`）解耦存储与流路由实现；`app.Service.RevokeSite` 通过 `SetSiteLifecycleStatus` 持久化置 `revoked`、立即清除站点会话缓存并记录 `site.revoke` 审计。
3. **带备份的事务迁移与高版本拒开**：打开既有数据库前先以只读连接检查 `PRAGMA user_version`；若高于当前 `SchemaVersion`，直接返回 `ErrUnsupportedSchemaVersion` 且不修改原库或生成备份。当 `0 < user_version < SchemaVersion` 时，先生成带时间戳的备份文件（`<dbPath>.schema11.<ts>.bak`）并只读校验副本完整性，随后执行列补齐（包括 `psk_hex`、`tls_fingerprint`、`tls_ja3`、`custom_headers_json`、`custom_query_params_json`、`mcp_config.token`、`cmd_exec_history.privilege_json`、`site_privileges.chain_id`、`traffic_profiles.password`、`traffic_profiles.psk_hex` 及缺失凭据回填 `backfillTrafficProfileCredentials`；一对一绑定历史站点的自定义 Profile 自动采纳该站点既有 `sites.psk_hex`，非密码契约编辑仅同步未单站点轮换密钥的站点 `psk_hex`）、建表补齐（包括 `site_privileges`、`site_privilege_preferences`、`site_workspace_preferences`、`site_java_container_history` 与 `capability_registry`）与历史 `sites` 表重建（如补充 `asp` 运行时约束与放开共享 `site_base_id_hex` 非唯一索引）并推进 `user_version`；迁移失败时关闭连接，先校验备份与临时副本完整性再原子替换回原路径、清理陈旧 WAL/SHM 并保留备份文件，若恢复亦失败则合并返回迁移与恢复错误。分组新增与移动通过 `WithSiteGroupTx` 在单事务内完成重名、层级深度与环检测校验。

### 2. 站点凭据与导出生命周期

- `sites` 表直接保存站点 `psk_hex`、完整 `proxy_url`（含账密）、`custom_headers_json` 与 `custom_query_params_json`；`mcp_config` 直接保存当前明文 `token`。
- 数据库导出（`VACUUM INTO`）完整保留工作区数据库中的所有站点配置、凭据与历史记录，不做脱敏剥离；禁止直接覆盖当前活跃的 `noone.db`。
- 站点分享链接（`noone://site/v1/<base64url(zlib(json))>`）原样打包目标站点的 `psk_hex`、`site_base_id_hex`、完整内联 `traffic_profile`（含 `password`）、可选 `proxy_url`（含账密）、TLS/JA3 配置、自定义 Header/Query 与分组层级路径，排除本地历史缓存、瞬时提权状态与 `mcp_site_permissions`；接收方导入时若本地模板库无同 `(ContractHash, PSKHex)` 匹配项，则以站点独立内联 ID `{site_id}-traffic` 持久化至 `sites.traffic_profile_json`，隔离本地内置模板改密影响。
- 站点删除时级联清理 SQLite 记录、`site_privileges`、`site_privilege_preferences`、`site_workspace_preferences`、命令与文件历史及本地下载暂存文件；密钥轮换时仅在新脚本生成并校验通过后更新 `sites.psk_hex`，失败时通过独立回滚上下文恢复旧密钥与绑定状态（详见 [脚本生成与 JavaGen CLI](scriptgen-javagen.md)）。

## 约束与失败行为

1. **禁止直接引入 SQLite 驱动**：除 `internal/sqlitedb` 外，仓库内禁止直接 import `modernc.org/sqlite`、`modernc.org/sqlite/lib` 或 `modernc.org/libc`，由 [`arch_test.go`](../../internal/guardrails/arch_test.go) 的 `TestSQLiteOnlyThroughSQLiteDB` 强制校验。
2. **统一明文存储与零脱敏**：不引入外部密钥库隔离，所有站点凭据与 MCP 令牌直接持久化于 SQLite 并原样返回给前端与 MCP 接口；由 [`app/guardrails_test.go`](../../internal/app/guardrails_test.go) 的 `TestCredentialsPersistedPlaintextInSQLiteAndExport` 与 [`no_redaction_guardrails_test.go`](../../internal/guardrails/no_redaction_guardrails_test.go) 的 `TestNoRedactionOrSecretIsolationGuardrail` 持续校验。
3. **测试工作区隔离**：所有单元测试与自动化联调使用独立临时目录 `-workspace <tmp>`，禁止读写默认生产工作区。
4. **单实例工作区互斥**：工作区目录通过跨平台文件锁（`flock_unix.go` / `flock_windows.go`）防止多个控制面实例并发改写同一数据库。
5. **历史存储删除边界**：`site_port_scan_history` 与 `http_repeater_history` 仅支持追加、读取、保留上限裁剪和站点级联清理；`generator_history`、`site_proc_net_history` 与 `site_java_container_history` 支持单条删除（缺失记录返回 `ErrNotFound`）；上述历史均无批量清空存储方法。

## 验证命令

```bash
# SQLite 包装层、Schema 迁移备份与统一存储测试
CGO_ENABLED=0 go test -v ./internal/sqlitedb/... ./internal/store/... ./internal/app/...
just check
```

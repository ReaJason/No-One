# 本地存储与工作区状态

## 领域判断

- 工作区 SQLite 保持 `MaxOpenConnections=1` 与跨进程文件锁（`flock_unix.go`/`flock_windows.go`）串行化写入；所有凭据与 MCP 令牌直接明文存于 SQLite 并随 `VACUUM INTO` 导出保留（禁止覆盖活跃 `noone.db`）。
- 打开既有数据库前先以只读连接校验 `PRAGMA user_version`：高于当前 `SchemaVersion` 时返回 `ErrUnsupportedSchemaVersion` 且不修改原库；低版本升级前先生成只读校验过的备份，迁移失败时原子恢复原库并保留备份文件。
- `AppendActivity` 在同一事务内写入 `activity_log` 与 `causal_audit_logs` SHA-256 哈希链，任一步失败整体回滚。

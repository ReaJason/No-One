# 数据库管理（`db.manager`）

## 会话亲和与并发取消判断

- 有状态运行时（Java、.NET、Node.js Wire）将数据库会话 `sid` 严格绑定到目标 Worker 的 `(EndpointID, BootInstanceID)`；检测到多实例漂移时立即返回 `worker_affinity_lost`，严禁在活跃事务或游标期间静默重建会话。
- HTTP/HTTPS 站点的数据库查询、变更、游标与 `cancel` 请求显式走 `ForceUnary` 绕过持久流同步队列，保证取消命令不被长查询阻塞；原生 `ws://`/`wss://` 站点不具备独立取消通道，`capabilities.cancel` 固定为 `false`。
- 控制面集中维护所有 SQL 方言引用、占位符与词法只读分类，五语言目标插件不得耦合方言差异逻辑。

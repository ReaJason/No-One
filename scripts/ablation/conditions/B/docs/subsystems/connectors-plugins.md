# 连接器与内置插件

## 领域判断

- `diag.sys_info` 作为环境画像前置探针，固定下发各语言最低版本通用基线；其余业务插件由 `app.Service.resolveSiteTargetProfile` 按「活跃握手 `EndpointCapabilities` → 持久化 `site.Capabilities` → 最新诊断快照」融合画像后选择最小匹配变体，信息缺失或旧运行时回退 `*-universal`。
- `priv.core` 与 `java.container.*` 内部辅助槽位对通用插件入口（`ListSitePlugins`、加载、执行、具名卸载）返回 `internal_plugin`；通配符卸载 `*` 跳过 `priv.core`，卸载 `java.container` 时同步清理其辅助层缓存。
- 修改 `connectors/java/NoOneConnector.java` 并重建产物后，必须同步重建 `javagen-cli` 分发目录以保持 `connector_sha256` 一致。

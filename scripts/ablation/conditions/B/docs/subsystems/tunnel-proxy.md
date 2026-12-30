# NNEP/4.0 通信链与原生隧道代理

## 载体与跳板拓扑边界判断

- `dubbo://` 原生 Dubbo 载体仅承载单次 RPC，持久 TCP/UDP/PTY/反向端口流升级一律返回 `stream_unsupported`；`dubbo://` 站点、PHP 站点与 Classic ASP 站点不能作为上游跳板出口、本地回环隧道代理出口或反向隧道宿主。
- 本机回环隧道代理监听器仅允许绑定 `127.0.0.1` 或 `::1`；反向端口转发规则阻断回环转发至控制面活跃的 WebAPI 或 MCP 监听端口。
- 跨站多跳代理调用必须逐跳校验整条跳板链的 `mcp_site_permissions`。

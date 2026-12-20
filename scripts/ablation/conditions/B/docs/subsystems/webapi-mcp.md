# WebAPI 与 MCP 服务端

## 领域判断

- 内部包（如 `internal/httprepeater`）要求调用方显式传入完整校验参数；面向用户的兼容默认值（默认方法、补全协议、超时/响应上限、缺省 `insecure_tls=true`）仅在 WebAPI/MCP 外部边界收口。
- MCP 未知站点与无权限站点统一返回 `app.ErrAccessDenied`（避免枚举泄漏）；WebAPI 未知站点返回 `404 not_found`。
- MCP `tools/list` 按活跃站点能力动态裁剪工具视图（空工作区返回全量，指定 `?site_id` / `X-NoOne-Site-ID` 按单站投影）；`tools/call` 保留全量注册表以维持一致拒绝与能力校验。
- 归档站点对远端/变更操作直接拦截且不发起出站请求，只读元数据检查不得触发目标端访问。

# HTTP 流量模板

## 领域判断

- 站点维护三态契约哈希：`traffic_profile_hash`（当前在线生效契约）、`pending_hash`（最近生成脚本或轮换密钥待部署契约）、`deployed_traffic_hash`（操作员显式确认的已部署契约）。
- 契约漂移判定仅比较 `traffic_profile_hash != deployed_traffic_hash`；是否存在待部署脚本判定仅看 `pending_hash != ""`。生成未切换在线契约的新脚本仅置位 `pending_hash`，不构成在线契约漂移。
- `ContractHash` 仅摘要规范化 `{Request, Response}` 线级契约，排除 `Password`/`PSKHex` 与客户端 `TLSFingerprint`/`TLSJA3`，因此密码轮换与客户端指纹调整不触发契约漂移或要求重部署服务端脚本。

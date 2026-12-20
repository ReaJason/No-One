# 子系统领域判断索引

本目录仅记录代码类型与护栏测试无法直接表达的领域边界与运维前提。仅在变更影响对外契约或失败语义时同步更新对应条目。

- [connectors-plugins.md](connectors-plugins.md)：目标画像融合、内部槽位隔离与 JavaGen 摘要联动
- [desktop-frontend.md](desktop-frontend.md)：WKWebView 约束、离线回放、剪贴板真实反馈与跨窗口同步
- [nnep-protocol.md](nnep-protocol.md)：先鉴权后分发、落盘加密与显式流升级
- [packaging-lab.md](packaging-lab.md)：靶场锁互斥、macOS 签名公证与 Windows IIS 实验台
- [privilege-runtime.md](privilege-runtime.md)：显式提权无回退、纯令牌链边界与进程代次亲和
- [scriptgen-javagen.md](scriptgen-javagen.md)：短生命周期 CLI、上游依赖原样保留与轮换回滚
- [storage-secrets.md](storage-secrets.md)：单写连接与文件锁、备份迁移回滚与因果审计事务
- [traffic-profile.md](traffic-profile.md)：三态 Hash 生命周期与 `ContractHash` 排除范围
- [webapi-mcp.md](webapi-mcp.md)：边界默认值分离、MCP 抗枚举与动态工具投影

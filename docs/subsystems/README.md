# 子系统运维参考

本目录保留无法由单点类型定义或自动化护栏表达的低频运维与发布边界说明；历史文档精简与盲测评估记录见 [agent-docs-ablation-eval.md](../archive/agent-docs-ablation-eval.md)。

## 索引

| 范围 | 参考文档 |
| --- | --- |
| 打包签名、共享靶场锁与 Windows IIS 提权实验台 | [打包分发与验证靶场](packaging-lab.md) |
| 五语言 `db.manager` 协议、驱动兼容、存储/MCP 边界与工作台 | [数据库管理（`db.manager`）](database-manager.md) |
| 四语言（五产物）HTTP 下载插件、任务调度、续传校验、WebAPI/MCP/OPSEC 与工作台 | [HTTP 文件下载（`net.http_download`）](http-download.md) |
| NNEP/4.0 通信链、五语言分级连接器、多跳拓扑与本机回环隧道代理 | [NNEP/4.0 通信链与原生隧道代理](tunnel-proxy.md) |
| .NET Advanced Connector 模板、目标档位、单产物打包器契约与生成历史 | [.NET Advanced Generator](dotnet-generator.md) |
| .NET 容器四层插件、组件盘点/移除、OPSEC、MCP 与离线缓存 | [.NET 容器组件管理](dotnet-container.md) |
| .NET 代码执行工作台、微内核原语、Roslyn 包、五面板插件、OPSEC/MCP 与只追加历史 | [.NET 代码执行（`dotnet_exec`）](dotnet-code-exec.md) |
| 插件参数 schema、运行日志与文件归档 | [插件参数、运行日志与文件归档约定](plugin-system.md) |
| Java 代码执行工作台、ECJ 编译、内存字节码装载与只追加历史 | [Java 代码执行（`java_exec`）](java-code-exec.md) |
| Java 运行时检视拆分插件族、安全遍历、堆直方图/转储与 MCP 工具 | [Java 运行时检视（`java_inspector`）](java-inspector.md) |

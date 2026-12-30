# 子系统领域判断索引

本目录仅保留无法由单一类型定义、编译器或自动化护栏测试单独表达的领域判断与外部运维边界。

## 索引

| 范围 | 参考文档 |
| --- | --- |
| 外部签名公证凭据回退、共享靶场锁与 Windows IIS 实验台 | [打包分发与验证靶场](packaging-lab.md) |
| 有状态会话亲和性与并发取消边界 | [数据库管理（`db.manager`）](database-manager.md) |
| 内存管线移除语义与 `force` 确认边界 | [.NET 容器组件管理](dotnet-container.md) |
| `.part` 留存与续传语义 | [HTTP 文件下载（`net.http_download`）](http-download.md) |
| JVM 安全对象遍历与受保护线程边界 | [Java 运行时检视（`java_inspector`）](java-inspector.md) |
| Dubbo 单次载体路由限制 | [NNEP/4.0 通信链与原生隧道代理](tunnel-proxy.md) |

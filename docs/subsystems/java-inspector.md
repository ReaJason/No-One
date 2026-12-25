# Java 运行时检视（`java_inspector`）

本页记录 `java.inspector` 拆分插件族、`java.memory_dump` v1.1.0 增强、安全遍历边界、MCP 权限与只追加历史的跨层约定。

## 1. 插件族拆分与缓存策略

`java.inspector` 采用单一对外插件 ID 配合四个内部子层单文件 Java 1.5 插件，避免单个 `.class` 膨胀并隔离只读探测与重量级遍历：

| 层 / 插件 ID | 实现类 | 缓存策略 | 作用 |
| --- | --- | --- | --- |
| `java.inspector` (`java5-universal`) | `plugins/java_inspector/java/JavaInspectorProbePlugin.java` | `cache: false`（`ForceInline: true`） | 探测目标 JVM 版本与能力矩阵，不占用目标 16 槽 LRU 缓存 |
| `java.inspector.threads` (`java5-threads`) | `plugins/java_inspector/java/JavaInspectorThreadsPlugin.java` | LRU 缓存 | 线程列表、调用栈/锁持有、死锁检测与受保护中断（`Thread.interrupt()`） |
| `java.inspector.objects` (`java5-objects`) | `plugins/java_inspector/java/JavaInspectorObjectsPlugin.java` | LRU 缓存 | 安全根对象发现、防环引用图搜索与结构化路径详情检视 |
| `java.inspector.classes` (`java5-classes`) | `plugins/java_inspector/java/JavaInspectorClassesPlugin.java` | LRU 缓存 | 已加载类 / classpath / fat-JAR 类查找、元数据与原始 `.class` 字节码导出 |
| `java.inspector.classloaders` (`java5-classloaders`) | `plugins/java_inspector/java/JavaInspectorClassloadersPlugin.java` | LRU 缓存 | ClassLoader 层次树、URL、线程 TCCL 引用与容器 Context 引用 |
| `java.memory_dump` v1.1.0 (`java5-universal`) | `plugins/memory_dump/java/MemoryDumpPlugin.java` | LRU 缓存（`extension` 分类） | 复用既有扩展插件，新增 `pools_json`/`gc_json` 与 `histogram`（`gcClassHistogram`），保留 `dump` |

内部子层（`java.inspector.*`）在 `ListSitePlugins` 中隐藏，禁止通过 `LoadSitePlugin` / `UnloadSitePlugin` / `ExecSitePlugin` 直接操作；调用 `UnloadSitePlugin("java.inspector")` 仅级联卸载 `java.inspector.*`，保留 `java.memory_dump`。

## 2. 安全 JVM 边界与 JDK 9+ 封装降级

- **零目标业务方法调用**：对象图遍历与检视使用 `IdentityHashMap` 判重，仅对引导类加载器中的标准 `java.util.*` `Collection`/`Map` 执行迭代，自定义集合/Map 子类与普通对象统一走反射字段读取；绝不调用目标对象的 getter、`toString()`、`equals()` 或 `hashCode()`，也不以任意类静态字段为根（避免触发 `<clinit>`）。
- **线程保护名单**：`interrupt` 禁止作用于当前请求线程、NoOne 传输复用/辅助线程（`NoOne-Mux-*` / `noone-helper-*`）、容器线程池核心/守护管理线程（含 Tomcat/Jetty/Undertow）与 JVM 系统线程（含 `InnocuousThreadGroup`），返回 `409 protected_thread` 并记录 `deny` 审计；同名线程冲突返回 `409 ambiguous_thread`。
- **JDK 9+ 强封装**：不使用 `Unsafe` 或 `--add-opens`；不可反射访问的模块字段标记 `inaccessible`，`ClassLoader.classes` 不可读时 probe 返回 `classloader_classes_readable: false`。
- **全可见策略**：按 NoOne 约定，所有对象字段值、线程栈、类名、路径、字节码、历史记录与 MCP 响应均以明文原样保存与返回，不作脱敏或掩码。

## 3. WebAPI、MCP 与 OPSEC

- **WebAPI（10 条路由）**：`POST /api/sites/{id}/java-inspector/{probe,threads,threads/interrupt,objects,classes,classloaders,heap/info,heap/histogram,heap/dump}` 及 `GET /api/sites/{id}/java-inspector/history`（支持 `panel` / `action` / `entry_id` / `include_response` / `limit`）。`/threads`、`/objects`、`/classes` 同时兼容扁平 JSON 与 `{"action":"...","args":{...}}` 嵌套格式；堆直方图返回 `classes` 与 `elapsed_ms`。
- **MCP（9 个工具 / 2 个作用域）**：
  - `inspector:read`：`inspect_java_runtime`、`inspect_java_threads`、`search_java_objects`、`search_java_classes`、`inspect_java_classloaders`、`inspect_java_heap`
  - `inspector:manage`（高危）：`interrupt_java_thread`、`histogram_java_heap`、`dump_java_heap`（受 `allowed_roots` 约束）
- **OPSEC 操作**：`java.inspector.read`、`java.inspector.thread_interrupt`、`java.inspector.heap_histogram`、`java.inspector.heap_dump`；前后端英文告警文本逐字节一致。

## 4. 历史记录与前端工作台

- 每次执行追加写入 SQLite 表 `site_java_inspector_history`（按站点裁剪，默认保留 50 条），供 `offlineCachedMode` 离线回放与 `site-nav-java-inspector-cache-count` 计数；不与 `Plugins` 历史表双写。
- 工作台入口支持 `⌘J` / `Ctrl+J`，非 Java 站点隐藏侧边栏入口，直接访问 `?tab=java_inspector` 时展示不支持提示页。

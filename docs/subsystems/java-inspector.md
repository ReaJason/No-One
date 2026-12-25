# Java 运行时检视（`java_inspector`）

本页记录 `java.inspector` 拆分插件族、`java.memory_dump` v1.1.0 增强、安全遍历边界、MCP 权限与只追加历史的跨层约定。

## 1. 单槽宿主分层与缓存策略

`java.inspector` 与 `java.memory_dump` 收口复用常驻单槽宿主 `java.code_exec.host` 桥接路由，减少对目标连接器 16 槽 LRU 缓存的占用，并按职责隔离只读探测与重量级遍历：

| 层 / 插件 ID | 实现类 | 缓存策略 | 作用 |
| --- | --- | --- | --- |
| `java.inspector` (`java5-universal`) | `plugins/java_inspector/java/JavaInspectorProbePlugin.java` | `cache: false`（`ForceInline: true`） | 探测目标 JVM 版本与能力矩阵，不占用目标 16 槽 LRU 缓存 |
| `java.inspector.threads` (`java5-threads`) | `plugins/java_inspector/java/JavaInspectorThreadsPlugin.java` | 宿主分层 / LRU | 线程列表、调用栈/锁持有、死锁检测与受保护中断（`Thread.interrupt()`） |
| `java.inspector.objects` (`java5-objects`) | `plugins/java_inspector/java/JavaInspectorObjectsPlugin.java` | 宿主分层 / LRU | 安全根对象发现、防环引用图搜索与结构化路径详情检视 |
| `java.inspector.classes` (`java5-classes`) | `plugins/java_inspector/java/JavaInspectorClassesPlugin.java` | 宿主分层 / LRU | 已加载类 / classpath / fat-JAR 类查找、元数据、安全静态字段预览、分片 `.class` 字节码导出与控制面 CFR 在线反编译 |
| `java.inspector.classloaders` (`java5-classloaders`) | `plugins/java_inspector/java/JavaInspectorClassloadersPlugin.java` | 宿主分层 / LRU | ClassLoader 层次树、URL、线程 TCCL 引用与容器 Context 引用 |
| `java.memory_dump` v1.1.0 (`java5-universal`) | `plugins/memory_dump/java/MemoryDumpPlugin.java` | 宿主分层 / LRU | 堆池明细、`gcClassHistogram` 与 `dumpHeap`，在前端收口归属于 `java_inspector` 堆与内存视图 |

内部子层（`java.inspector.*`）在 `ListSitePlugins` 中隐藏，禁止通过 `LoadSitePlugin` / `UnloadSitePlugin` / `ExecSitePlugin` 直接操作；调用 `UnloadSitePlugin("java.inspector")` 仅级联卸载 `java.inspector.*`，保留 `java.memory_dump`。

## 2. 安全 JVM 边界与 JDK 9+ 封装降级

- **零目标业务方法调用**：对象图遍历与检视使用 `IdentityHashMap` 判重，仅对引导类加载器中的标准 `java.util.*` `Collection`/`Map` 执行迭代，自定义集合/Map 子类与普通对象统一走反射字段读取；绝不调用目标对象的 getter、`toString()`、`equals()` 或 `hashCode()`，也不以任意类静态字段为根（避免触发 `<clinit>`）。
- **线程保护名单**：`interrupt` 禁止作用于当前请求线程、NoOne 传输复用/辅助线程（`NoOne-Mux-*` / `noone-helper-*`）、容器线程池核心/守护管理线程（含 Tomcat/Jetty/Undertow）与 JVM 系统线程（含 `InnocuousThreadGroup`），返回 `409 protected_thread` 并记录 `deny` 审计；同名线程冲突返回 `409 ambiguous_thread`。
- **JDK 9+ 强封装**：不使用 `Unsafe` 或 `--add-opens`；不可反射访问的模块字段标记 `inaccessible`，`ClassLoader.classes` 不可读时 probe 返回 `classloader_classes_readable: false`。
- **全可见策略**：按 NoOne 约定，所有对象字段值、线程栈、类名、路径、字节码、历史记录与 MCP 响应均以明文原样保存与返回，不作脱敏或掩码。

## 3. WebAPI、CFR 在线反编译、MCP 与 OPSEC

- **WebAPI（10 条路由，不新增端点）**：`POST /api/sites/{id}/java-inspector/{probe,threads,threads/interrupt,objects,classes,classloaders,heap/info,heap/histogram,heap/dump}` 及 `GET /api/sites/{id}/java-inspector/history`（支持 `panel` / `action` / `entry_id` / `include_response` / `limit`）。
  - `/classes` 新增 `action="decompile"`（控制面分片拉取主类及关联直接内部类字节码后调用本地 CFR 反编译，返回 `decompiler`、`source_code`、`warnings`、`inner_classes`、`bytes_base64`），`action="info"` 新增安全只读 `static_fields[]` 静态字段明文值预览。
  - `/threads`、`/objects`、`/classes` 同时兼容扁平 JSON 与 `{"action":"...","args":{...}}` 嵌套格式；堆直方图返回 `classes` 与 `elapsed_ms`。
- **MCP（9 个工具 / 2 个作用域）**：
  - `inspector:read`：`inspect_java_runtime`、`inspect_java_threads`、`search_java_objects`、`search_java_classes`（支持 `action="decompile"`）、`inspect_java_classloaders`、`inspect_java_heap`
  - `inspector:manage`（高危）：`interrupt_java_thread`、`histogram_java_heap`、`dump_java_heap`（受 `allowed_roots` 约束）
- **OPSEC 操作**：`java.inspector.read`、`java.inspector.thread_interrupt`、`java.inspector.heap_histogram`、`java.inspector.heap_dump`；前后端英文告警文本逐字节一致。

## 4. 历史记录、四视图工作台与跨页联动

- 每次执行追加写入 SQLite 表 `site_java_inspector_history`（按站点裁剪，默认保留 50 条），供 `offlineCachedMode` 离线回放与 `site-nav-java-inspector-cache-count` 计数；不与 `Plugins` 历史表双写。
- 侧边栏仅按可见顺序为前 9 项分配数字快捷键 `⌘1..⌘9` / `Ctrl+1..Ctrl+9`（不绑定 `⌘ + 字母` 快捷键）；非 Java 站点隐藏侧边栏入口，直接访问 `?tab=java_inspector` 时展示不支持提示页。
- 外层壳层与 `JavaWorkbenchShell` 视觉对齐，采用单行四视图主导航（`类与加载器` / `内存对象` / `线程与锁` / `堆与内存`）加右侧可折叠「历史与运行日志」抽屉；目标 JVM 环境与自省能力矩阵（`module_access_restricted`、`classloader_classes_readable`、`thread_locals_readable`、`diagnostic_command`、`heap_dump`、`deadlock_detection`、`lock_details`、`thread_cpu_time`）收口至系统诊断（`diag.sys_info`）的完整采集并在系统诊断「能力与扩展」面板集中展示，`JavaInspectorView` 顶部栏不再重复发起环境探测或展示环境摘要浮层（后端 `POST /api/sites/{id}/java-inspector/probe` 与 MCP `inspect_java_runtime` 保持兼容）。类详情提供 `概览`、`反编译源码 (CFR)`（行号视图、警告条、一键复制、下载 `.java`/`.class`）、`静态字段`（明文值表、一键复制与跳转对象检索）与 `字节码` 四个标签页。
- **跨工作台联动**：
  - 接收 `JavaContainerView` 组件行的「反编译检视类」与「检视组件对象」跳转；
  - 向 `JavaExecView` 输出 ClassLoader 树节点的「以此加载器执行代码」（自动绑定 `parent: { kind: "loader", loader_id }`）以及类方法行/内存对象路径的「在代码执行中构造调用」。

# Java 运行时检视（`java_inspector`）

## 安全遍历与受保护线程判断

- 对象图遍历仅对引导类加载器中的标准 `java.util.*` `Collection`/`Map` 执行迭代，自定义子类与普通对象统一走反射字段读取；绝不调用目标对象的 `getter`、`toString()`、`equals()` 或 `hashCode()`，且不得以任意类静态字段为遍历根（避免触发目标类 `<clinit>`）。
- 线程中断（`interrupt`）拒绝作用于当前请求线程、NoOne 传输复用/辅助线程（`NoOne-Mux-*` / `noone-helper-*`）、容器线程池核心/守护管理线程与 JVM 系统线程（`InnocuousThreadGroup`），同名冲突直接返回 `409 ambiguous_thread`。
- 检视链路不依赖 JVM 启动参数 `--add-opens`；不可反射访问的模块字段标记 `inaccessible` 降级呈现。

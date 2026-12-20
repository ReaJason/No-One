# 桌面运行时与前端应用

## 领域判断

- WKWebView 共享合成层下，徽标外层禁止 `overflow-hidden`/`transition-all` 及超椭圆裁剪，折行徽标需同时声明 `whitespace-normal` 与 `h-auto`；入场动画使用 `backwards` 填充避免残留 `transform` 合成层。
- 全局轻击恢复与防误拖护栏处理 inverted up→down 与原生 click 丢失；界面壳默认禁选，仅输入控件、代码块与技术详情保留划选与拖拽。
- 站点工作台 `cachedMode` 仅允许离线只读重放本地 SQLite 历史快照，禁用所有远端变更与实时执行；剪贴板复制必须按实际写入结果弹出成功或失败 toast，禁止乐观报成功。
- 多窗口实时同步合并 `BroadcastChannel`、`localStorage` 去重镜像与桌面 `noone:sites-changed` 事件；空状态与筛选无结果统一通过 `EmptyState`（筛选无结果附 `aria-live="polite"` 播报与清除入口）与 `FailedState` 渲染。
- 用户可见文本全部经 `i18n.tsx` 的 `t()` 输出；筛选搜索应匹配操作 ID 与本地化后的 `t()` 文案而非原始英文后端字段。

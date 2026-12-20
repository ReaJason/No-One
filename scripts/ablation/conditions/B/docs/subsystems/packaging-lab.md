# 打包分发与验证靶场

## 领域判断与运维边界

- **靶场锁互斥**：`lab/runtime/.test.lock`（`with_lab_lock.py`）仅串行化共享四语言靶场的启停、沙箱重置/回滚、`just test-integration`（`NOONE_CONTAINER_MATRIX=0`）与串行 `just e2e` / `just e2e-javagen`。独立 Testcontainers 矩阵必须设置 `NOONE_CONTAINER_MATRIX=1` 且不得持有 `NOONE_LAB_LOCK_HELD=1`；无头 E2E 使用 `e2e/playwright.headless.config.ts` 无锁并行。
- **发布签名与公证**：macOS 未配置 `MAC_CERTIFICATE_P12` 时回退 ad-hoc 签名；配置凭据后执行 Developer ID 签名、`notarytool` 公证与 `stapler` 装订。平台压缩包仅允许打包匹配 OS/架构的 `jlink` JRE。
- **Windows IIS 提权实验台**：连接凭据仅来自 `local_win_env`（gitignored）或 `NOONE_WINDOWS_LAB_*` 环境变量，不写入实验清单；文件下发走 SSH `-R` 反向回环转发，默认建本地回环隧道（`--no-tunnel` 禁用）。完整 4 主机（Server 2012 R2/2016/2022/2025）16 站点矩阵测试前须维护 Spooler 与 `AppXSvc` 状态并在结束后恢复，同时校验时间窗口内 Application Event ID 1000（`w3wp.exe`/`dotnet.exe`）与 System Event ID 5009/5011（WAS）为空。

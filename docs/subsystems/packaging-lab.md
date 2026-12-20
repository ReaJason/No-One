# 打包分发与验证靶场

本参考仅记录低频发布、签名公证、共享靶场锁互斥与远程 Windows IIS 提权实验台的运行边界。

## 互斥与发布边界

- **共享靶场锁与独立矩阵互斥**：`lab/runtime/.test.lock`（[`with_lab_lock.py`](../../scripts/with_lab_lock.py)）仅串行化共享四语言靶场的启停、沙箱原地清空（`find ... -mindepth 1` 保护 Docker bind-mount inode）、`just test-integration`（`NOONE_CONTAINER_MATRIX=0`）与串行 Playwright 套件。独立 Testcontainers 矩阵必须设置 `NOONE_CONTAINER_MATRIX=1` 且不得携带 `NOONE_LAB_LOCK_HELD=1`；无头隔离工作区 E2E 通过 [`playwright.headless.config.ts`](../../e2e/playwright.headless.config.ts) 无锁并行运行。
- **发布签名与平台匹配**：macOS 在未配置 `MAC_CERTIFICATE_P12` 时回退 ad-hoc 签名；配置签名与 Apple 公证凭据后执行 Developer ID 签名、`notarytool` 公证与 `stapler` 装订。离线包仅允许打包与目标 OS/架构匹配的 `jlink` JRE。

## Windows IIS 提权实验台

- **凭据与隧道边界**：四台实验主机（Server 2012 R2 / 2016 / 2022 / 2025，每台 4 类独立应用池站点共 16 站点）的连接凭据仅来自 `local_win_env`（gitignored）或 `NOONE_WINDOWS_LAB_*` 环境变量，不写入实验清单。[`lab.py`](../../scripts/windows-lab/lab.py) 通过临时 askpass 与 SSH `-R` 回环反向转发下发文件，默认建立本地回环隧道（`--no-tunnel` 禁用）。
- **状态恢复与崩溃验收**：完整 16 站点矩阵运行前须确认 Print Spooler 与 `AppXSvc` 状态并在结束后恢复至测试前状态；运行时间窗口内须校验应用程序日志 Event ID 1000（`w3wp.exe` / `dotnet.exe`）与系统日志 Event ID 5009 / 5011（WAS Provider）为空。定向单站点调试通过 `NOONE_WINDOWS_LAB_REQUIRE_FULL_MATRIX=0` 跳过覆盖断言。

# 权限运行时

## 领域判断

- 仅允许显式触发提权；`original` 始终走原会话，`elevated` 在能力缺失或失效时返回 `elevation_required`/`capability_expired`/`token_stale`/`executor_lost`，严禁静默回退至原身份。
- Windows 令牌返回链仅负责取得 `SYSTEM` 主令牌并经随机 GUID 与限制性 DACL 命名管道返回，不执行命令、不创建持久化服务/计划任务/WMI 订阅或 COM 注册表项。
- 提权互斥锁与能力代次绑定 `(endpointHost, BootInstanceID)`；目标进程回收导致 `BootInstanceID` 变更时转为 `expired`。

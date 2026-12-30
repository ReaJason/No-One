# HTTP 文件下载（`net.http_download`）

## 临时文件留存与续传判断

- 下载临时文件固定与目标文件同目录，命名为 `.httpdl-<task_id>.part`；仅在显式 `cancel` 任务时删除 `.part`，避免影响既有目标文件。
- 遇到中断（`interrupted`）、超出 `max_bytes`（`max_bytes_exceeded`）、SHA-256 校验失败（`checksum_mismatch`）、服务端不支持或失效续传（`resume_invalidated`）以及用户删除/清理 SQLite 终态记录时，均保留磁盘上的 `.part` 与已完成目标文件，供后续调整参数后继续 Range 续传或显式 `restart=1` 重下。
- SHA-256 仅在完整 `.part` 落盘同步后流式计算一次，不在分片与续传中间重复读取历史字节。

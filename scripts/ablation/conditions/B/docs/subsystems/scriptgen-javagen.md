# 脚本生成与 JavaGen CLI

## 领域判断

- JavaGen 仅以短生命周期 `os/exec` 调用 `javagen-cli.jar`（无常驻 JVM、Sidecar 或在线 JRE 下载）；子进程受进程组终止保护，并清理 `MEMSHELL_PLUGINS_DIR`、设置 `memshell.plugins.dir=/nonexistent-noone-disabled` 禁止外部插件目录扫描。
- 上游 `lib/*.jar`（含 `class-obf`、Byte Buddy、ASM）按原始文件保留在独立 classpath，禁止精简 fat JAR、删改字节码或跳过 `manifest.json`/`sbom.json`/`licenses/` 校验。
- 密钥轮换先生成并校验新脚本再更新 `sites.psk_hex`；失败时使用独立回滚上下文恢复旧密钥与绑定状态。

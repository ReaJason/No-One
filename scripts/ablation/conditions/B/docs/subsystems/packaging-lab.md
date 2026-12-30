# 打包分发与验证靶场

## 外部签名公证凭据缺失行为

- 证书、私钥（`.p12`/`.pfx`/`.p8`）与密码仅通过环境变量、钥匙串或 GitHub Secrets 注入，不提交仓库。
- `MAC_CERTIFICATE_P12` 缺失时回退 `--sign - --skip-notarize`（ad-hoc）；存在真实签名身份但未配置任何 Apple 公证凭据时产出已签名未公证产物；API Key（`APPLE_API_KEY_P8`/`ID`/`ISSUER`）或 Apple ID 组内变量不完整时直接报错失败。
- `WINDOWS_CERTIFICATE_PFX` 缺失时构建未签名产物；同时配置 PFX 与 `mygo.json` `windows.signCommand` 时准备步骤报错。
- 正式发布强依赖 `NOONE_UPDATE_SIGNING_KEY` 生成并校验 `SHA256SUMS.txt.sig`（`workflow_dispatch` 且 `publish=false` 演练跳过）。

## 共享靶场锁与远程 Windows IIS 实验台

- `lab/runtime/.test.lock` 仅串行化四语言共享靶场启停、沙箱原地清空、`just test-integration`（`NOONE_CONTAINER_MATRIX=0`）与串行 Playwright 套件；独立 Testcontainers 矩阵必须设置 `NOONE_CONTAINER_MATRIX=1` 且不持有共享靶场锁。
- 远程 4 台 Windows Server（2012 R2 / 2016 / 2022 / 2025，16 站点）凭据仅来自 `local_win_env`（gitignored）或 `NOONE_WINDOWS_LAB_*` 环境变量；完整矩阵运行前后须恢复 Print Spooler 与 AppXSvc 服务状态，并确认运行窗口内 Application Event ID 1000 与 System Event ID 5009 / 5011 为空。

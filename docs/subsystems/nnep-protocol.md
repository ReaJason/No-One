# NNEP/1.0 协议与传输

NNEP/1.0（NoOne Native Execution Protocol）是控制面与异构 Web 运行时连接器之间的二进制认证加密通信协议，涵盖密钥派生、帧信封、KV 序列化、连接器引导协议（Bootstrap）以及插件生命周期与诊断调用。HTTP 载体与流量变形规则见 [HTTP 流量模板](traffic-profile.md)。

## 职责与事实源

| 组件 | 职责 | 源码与配置入口 |
| --- | --- | --- |
| 密钥派生与密码学原语 | 从 32 字节 PSK 派生 2 字节 `Magic`、32 字节 `EncKey`、32 字节 `MacKey`；纯 Go 实现 RFC 8439 ChaCha20 与截断 16 字节 HMAC-SHA256 | [`crypto.go`](../../internal/nnep/crypto.go) |
| 帧信封与重放窗口 | 15 字节帧头编解码（`Header`）、12 字节 Nonce 构造（4 字节大端 Unix 秒 + 8 字节 CSPRNG）、`PackFrame` / `UnpackFrame`、±300 秒时间戳窗口校验 | [`envelope.go`](../../internal/nnep/envelope.go) |
| KV 载荷编解码 | 请求与响应的二进制键值表序列化（`EncodeKV` / `DecodeKV`） | [`kv.go`](../../internal/nnep/kv.go) |
| Bootstrap 引导传输 | 连接器存在性探测（`QueryStubStatus`）、连接器部署/升级（`DeployConnector` / `EnsureConnector`）、请求封装（`BootstrapTransport`） | [`bootstrap.go`](../../internal/nnep/bootstrap.go) |
| 插件客户端与状态同步 | `PluginClient` 实现 `plugin_load`、`plugin_exec`、`plugin_list`、`plugin_unload`、本地已装载缓存状态增量（`PluginStateDelta`）与错误码映射 | [`plugin.go`](../../internal/nnep/plugin.go) |
| 诊断快照模型与测试向量 | 系统诊断快照 Schema 规范化、IPv6/挂载点去重、LLM 摘要预算及跨语言标准测试向量 | [`diag.go`](../../internal/nnep/diag.go)、[`vectors.go`](../../internal/nnep/vectors.go) |

## 主运行路径与状态流转

### 1. 密钥派生与帧结构

- **密钥派生（`DeriveKeys`）**：输入 32 字节 PSK，分别计算：
  - `Magic` = `SHA256("NNEP-TAG" || PSK)[0..1]`（2 字节）
  - `EncKey` = `HMAC-SHA256(PSK, "NNEP-ENC")`（32 字节）
  - `MacKey` = `HMAC-SHA256(PSK, "NNEP-MAC")`（32 字节）
- **帧布局（最小 31 字节：`MinFrameSize = 15 + 16`）**：
  - `Header`（15 字节）：`Magic`（2 字节） + `Ver/Flags`（1 字节，高 4 位协议版本 `ProtocolVer = 1`，低 4 位标志 `FlagResponse = 0x01`、`FlagBootstrap = 0x02`） + `Nonce`（12 字节，前 4 字节为大端 Unix 秒，后 8 字节为随机字节）。
  - `Ciphertext`：对 `EncodeKV` 明文使用 `ChaCha20XOR(EncKey, counter=1, Nonce, plain)` 加密。
  - `Tag`（16 字节）：`HMAC-SHA256(MacKey, Header || Ciphertext)[0..15]`，先验签后解密。

### 2. Bootstrap 引导流程

`BootstrapTransport` 包装底层 `FrameTransport`（通常为 `HTTPTransport`）：

1. 收到带 `FlagBootstrap` 标志的响应时识别为引导桩响应（`IsBootstrapResponse`）。
2. `EnsureConnector` 查询远端桩状态（`QueryStubStatus`），比对连接器 SHA-256，必要时下发或升级内置连接器字节码（上限 `MaxBootstrapConnectorBytes = 2 MiB`）。
3. 正常 NNEP 请求在 `RoundTripContext` 中透明透传或在需要时携带引导投递并执行（`deliverAndExec`）。

### 3. 插件操作与缓存模式

`PluginClient` 通过统一操作码调用远端连接器：

| 操作码 | 语义 |
| --- | --- |
| `plugin_load` | 校验 `plugin_id`、`plugin_ver` 与载荷 SHA-256 后加载到远端连接器缓存 |
| `plugin_exec` | 执行目标插件并携带 `args` KV 参数与 `timeout_ms`；未命中缓存时按需触发装载或内联携带载荷 |
| `plugin_list` | 查询远端当前已加载插件列表与缓存模式 |
| `plugin_unload` | 从远端卸载指定插件并同步清理本地状态记录 |

远端缓存模式区分为常驻内存（`process_mem`）与瞬态（`ephemeral`），`PluginClient.ExportDelta` 将会话内变更同步回控制面缓存。

## 约束与失败行为

1. **认证优先与防重放**：`UnpackFrame` 依次检查最小长度（`ErrTruncatedFrame`）、魔数（`ErrMagicMismatch`）、协议版本（`ErrVersionMismatch`）、引导标志（`ErrUnexpectedBootstrap`）、方向标志（`ErrDirection`）、时间戳偏移（超出 `MaxSkewSec = 300` 秒返回 `ErrTimestampSkew`），最后以恒定时间比对 HMAC 标签（`ErrAuthFailed`），校验不通过不解密明文。
2. **线级体积上限**：单帧上限 `MaxWireFrameBytes = 5 MiB`；非 Body HTTP 载体上限为 `4 KiB`（详见 [HTTP 流量模板](traffic-profile.md)）。
3. **跨语言密码学一致**：密码学原语与 KV 编码严格对照 `vectors.go` 固定测试向量，所有语言连接器必须通过同一套互通测试向量。
4. **诊断摘要预算**：`diag.go` 保证诊断快照字段规范化（IPv6 规范化、Linux 挂载点去重）并控制 LLM 摘要输出体积在预算上限内。

## 验证命令

```bash
# NNEP 协议单测与诊断护栏
CGO_ENABLED=0 go test -v ./internal/nnep/...
just check

# 五语言协议与插件互通测试
just test-interop
```

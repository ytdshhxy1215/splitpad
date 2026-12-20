# 第三批 · 流式文件、预览与密文载体

## 实际操作

在现有配对和指定的本地卷上先预览，再按需发送。以下使用卷 1；只有根卷时去掉 `-volume 1`。对方需要支持所选格式。输出路径必须全新，运行中不得修改输入、卷文件或本地配置。

```sh
./splitpad plan -home alice -volume 1 -in video.mp4
./splitpad plan -home alice -volume 1 -in video.mp4 -json
./splitpad seal -home alice -volume 1 -in video.mp4 -out video.spmsg
./splitpad open -home bob -volume 1 -in video.spmsg -out received.mp4
```

`plan` 读取输入大小，核验本地材料、身份和账本，显示套件、发送方角色、对方指纹、来源、OTP 实际消耗、信封大小、余额、长度档、完整性与签名算法。仅是快照，**不预留**。另一个进程可以在 `plan` 后消费余额；最终以 `seal` 的事务结果为准。JSON `schema=splitpad/plan/1`，余额不可用时 `can_reserve_now=false`、`remaining_if_sent=null`，原因是 `frozen` 或 `insufficient_capacity`。读取状态出错返回非零退出码，不输出伪造的余额。`-stream` 会改变套件和开销，要在 `plan`、`seal` 上一致选择。

| 项目 | SP01 · 兼容 | SP02 · 流式 |
| --- | --- | --- |
| 默认选择 | 0 至 8 MiB（含） | 大于 8 MiB；小文件可显式 `-stream` |
| 单封原始长度上界 | 8 MiB | 1 TiB（协议限制，未做 1 TiB 实测） |
| OTP 消耗 C | `ceil((n+68)/256)×256` | `ceil((n+72)/256)×256` |
| 认证加密 | XChaCha20-Poly1305 | Tink AES256-GCM-HKDF Streaming AEAD |
| 身份 | Ed25519 | Ed25519ph |
| 文件名、内容类型 | 不传递 | 不传递 |

**还需有足够的单向余量**。例如 1 GiB 卷只有 512 MiB/方向；内容、签名与长度填充共同占用该半区。不会把同一文件拆到多本卷、跳过 OTP 或因容量不足自动换算法。长度档、通信关系和发送时间未隐藏，两个模式均不承诺前向保密、后量子身份认证或硬件熵资格。SP02 只是实验格式，不是 Tink 官方互操作协议。

## SP02 字节规范

1. 公开头是 `SP02` 的四个 ASCII 字节和套件 `0x01`，五字节同时作为 AAD。后面是 Tink Go v2 的 AES-GCM-HKDF Streaming AEAD 字节流，无其他外套。`NewAESGCMHKDF(ikm, "SHA256", 32, 1048576, 0)`。`ikm = HKDF-SHA256(本卷相应方向的 32 字节对称秘密, salt=nil, info=ASCII("splitpad/SP02/1/stream"), L=32)`，与 SP01 的直接用钥分开；两者依然共同依赖这份长期方向秘密，不能视作相互独立的兜底。Tink 管理每封盐、分段密钥、nonce 和末段标签。
2. Tink 解出的字节是 `meta || OTP结果`。`meta` 延续 SP01 的 49 字节布局：`卷标识[16] || 发送角色[1] || 相对偏移[8] || C[8] || 消息ID[16]`，整数大端。禁止零长、超限、越界、跨方向和非规范分档。
3. OTP 覆盖 `n[8] || 内容[n] || 签名[64] || 全零填充`。`n` 为无符号大端。签名为标准 Ed25519ph（无 context），对 `ASCII("splitpad/SP02/1") || meta || 发送公钥 || 接收公钥 || n[8] || 内容` 做 SHA-512 预哈希，使用 Go 库的 `Hash: crypto.SHA512` 选项签名与核验，不等于对摘要使用普通 Ed25519。
4. 记 `B = 40 + 49 + C`，则总信封字节数为 `5 + B + 16 × ceil(B / (1048576 - 16))`。40 为 Tink 流头，16 为每段标签。发送端核对实写总量；接收端要求解密流与底层输入均完整结束，且总长度与元数据一致。未知版本、错误套件、截断、追加、多余填充均拒绝。

## 资源和交付顺序

- 发送：先检查输入、输出与材料，通过原有 `Reserve` 一次性持久预留整个 C。成功之后无回收。按 64 KiB 处理 OTP 和签名预哈希，Tink 使用 1 MiB 分段。分配后出现任何失败，丢弃暂存，报告已经消耗的长度。
- 接收：先校验首段和 `meta` 再读原卷；第一次将解密结果送到 `io.Discard`，完整校验末尾、签名、方向、长度和整封摘要后登记接收历史。随后对同一文件描述符再执行完整解密到同目录私有暂存，核对两次信封摘要一致后才将最终文件无覆盖发布。先登记后写出，因此 `duplicate=true` 不证明此前成功写盘。显式 `-history-only` 仍验证签名及认证，只跳过登记与重叠检测。
- SP01/02 共享相同每卷账本，不能通过切换算法重新分配区间。独立测试覆盖了跨格式已认证区间冲突后的持久停发。
- 流式不意味着零成本：内存不随输入线性增长，但仍扫描整卷一次；有效大信封解密做两遍，另需足够的私有输出空间。突然断电可能留下明文临时文件；不得在共享目录运行。不是边收边播接口。

## 编译期载体插件

```sh
./splitpad carriers
./splitpad pack   -codec base64 -in video.spmsg -out encoded.txt
./splitpad unpack -codec base64 -in encoded.txt -out restored.spmsg
./splitpad open -home bob -volume 1 -in restored.spmsg -out restored.mp4
```

`internal/carrier` 的静态注册表只接收读写流。`raw` 保持字节不变；`base64` 是严格标准 Base64（需标准填充，拒绝换行和其他空白，不是 URL 变体）。不会自动猜测或回退，转换不访问站点、账本、原始材料或密钥。只做信封前缀、固定套件、公开流头与长度形状检查。**不认证，不提供额外保密，不是隐写；最终必须执行 open。** 第三方代码不由输入动态加载，编译期接口也不是恶意本地代码的沙箱。

## 验证

`go test ./...` 使用临时合成数据，含多段、错卷、乱序/截断/拼接、读写异常、非标准载体、上限算术与独立格式样本。另可在有约 1.5 GiB 空闲临时空间时运行下列可选压力回环；`GOMEMLIMIT` 是 Go 运行时的**软限制**，不是内存实测值。请勿指向真实站点或材料。

```sh
SPLITPAD_LARGE_TEST=1 GOMEMLIMIT=48MiB go test -count=1 -run '^TestLargeFileRehearsal$' ./internal/station
```

[Google Tink 流式认证加密](https://developers.google.com/tink/encrypt-large-files-or-data-streams) · [Go Ed25519](https://pkg.go.dev/crypto/ed25519) · [RFC 8032](https://www.rfc-editor.org/rfc/rfc8032.html) · [Go HKDF](https://pkg.go.dev/crypto/hkdf)。标准库和已发布组件的安全属性不自动证明整个 SP02 组合安全。

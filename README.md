# Splitpad · 双人离线密码本工具箱

可以与朋友当面配对密码本，也可以只用对方的公钥加密文字或文件。Windows 桌面版支持经典 X25519、混合后量子 X25519 + ML-KEM-768、生成随机文件，以及用 PNG 携带密文。无需服务器，不要求双方同时在线。项目以 Go 实现，使用 [MIT](LICENSE) 许可证。

> **实验原型，不用于真实敏感通信。** SP01 和 SP02 是自定义组合，未经过独立密码学审查。支持外部导入和有审核前提的 Intel RDSEED 采集，不认证物理熵；没有前向保密、后量子签名、设备恢复或存储加密。示例中的临时数据不具备物理熵资格。

[Windows 桌面版](docs/DESKTOP.md) · [只读检查与故障演练](docs/REHEARSAL.md) · [大文件与消耗预览](docs/STREAMING.md) · [采样、履历与多卷操作](docs/MATERIALS.md) · [技术基线](docs/DESIGN.md) · [第一阶段施工与验收](docs/PHASE1.md) · [本地文件与故障处置](docs/OPERATIONS.md)

## 第一次用？先试着给自己发一条消息

双击 `splitpad-desktop.exe`，选择 **新手练习 → 开始练习**。用左下角的角色切换，在日常表单里分别为小林、小夏选材料、建本并核对指纹。小林加密、复制，小夏粘贴、解密。全程只要一台电脑，无需准备文件，也不会消耗日常密码本。

![Windows 新手练习](docs/images/desktop-welcome.png)

[跟着图解走一遍 →](docs/DESKTOP.md) 已经配对的用户直接选 **文字收发** 或 **文件收发**，打开以前保存的密码本文件夹即可。旧数据不需要转换。

## 命令行演示

需要 Go 1.26.5 或相容的新版本。首次构建会下载依赖；构建后的程序不访问网络。请在仓库根目录执行：

```sh
go run ./cmd/splitpad demo
```

演示只用隔离的临时目录、合成材料和两个临时身份，退出时清理；不接触日常站点或账本。Alice 发两次，Bob 先读第 2 条、再读第 1 条、重读第 2 条，最后 Alice 收到回复。应看到 `duplicate=true` 一次，以及 `A: used=512 / 32768 bytes` 和 `B: used=256 / 32768 bytes`。重复打开没有消耗发送余额。

## Windows 原生桌面版

```powershell
go build -mod=readonly -trimpath -ldflags="-H=windowsgui" -o bin/splitpad-desktop.exe ./cmd/splitpad-desktop
.\bin\splitpad-desktop.exe
```

左栏按 **日常收发、密钥管理、载体工具、入门** 分组。将鼠标停在 **?** 上查看对应说明。直接输入文字，用 `Splitpad:`（密码本）或 `SplitpadAge:`（公钥）密文交付。密码本收发与 CLI 共用账本，无网络服务。新增的公钥收发、普通随机文件和 PNG 操作从桌面版进入，不是新的 CLI 子命令。

- **无共同密码本**：收件人在「公私钥」生成密钥对，只交给朋友公钥。发件人选「文字收发 / 文件收发 → 公钥加密」，确认指纹。公钥加密本身不认证发送人。
- **多层文件**：密码本加密后可点「再加公钥层」，再点「藏入图片」。对方从「图片隐写 → 提取密文」开始，逐层确认。原图尽量以文件形式传输。
- **随机文件**：通用 `.random` 不是物理熵材料，导入会拒绝该后缀。物理采集沿用已有的硬件与审核门槛，不合格时不降级。

下文中的“站点”指一段双人配对的本地密码本文件夹，“卷 0”就是主密码本。**不要重新初始化旧材料。**

## 硬件诊断与分卷

```sh
go run ./cmd/splitpad entropy
go run ./cmd/splitpad benchmark -bytes 4194304
```

诊断不留存样本。报告虚拟化时拒绝留存；无受支持的 CPU 可继续导入外部卷。处理器支持、测速和操作员提供文件均不等于熵认证。详见 [物理采样门槛、私有履历和第二卷配对](docs/MATERIALS.md)。老站点默认卷 0，新增分卷在 `init/link/status/seal/open` 显式传 `-volume N`，不自动切换。`volumes -home DIR` 列目录，不表示已获发送权。

## 双站点文件命令

以下是联调顺序，**示例文件名不是仓库附件**。请在两个受保护的本地目录中使用全新的非敏感测试材料，不要在 Git 目录、云盘或网络共享目录内操作。双方各有同一份 `fresh.spad`；原始卷必须为偶数长度、至少 512 字节、两个半区不同。满足这些格式条件并不代表随机性合格。

1. 两端各自在仓库构建 CLI，再将可执行文件放到各自的本地工作目录。Windows 用 `go build -o splitpad.exe ./cmd/splitpad`，在 PowerShell 中将下列 `./splitpad` 写成 `.\splitpad.exe`。Linux / macOS 用 `go build -o splitpad ./cmd/splitpad`。
2. 各自只初始化一次。A 执行第一行、B 执行第二行。`-home` 必须是不存在的新目录。

```sh
./splitpad init -home alice -role A -pad fresh.spad
./splitpad init -home bob   -role B -pad fresh.spad
```

3. 当面核对双方屏幕输出的 `fingerprint`。通过**保密且可信**的物理渠道，将 `alice/exchange.spkey` 交给 B 并命名为 `from-alice.spkey`，B 对称操作。交换件含该方向的对称秘密，不是公开证书。不要交换 `identity.key`、整个站点目录或消费账本。以下占位符替换为对方屏幕上的完整 64 位十六进制指纹。

```sh
./splitpad link -home alice -peer from-bob.spkey   -fingerprint B_FINGERPRINT
./splitpad link -home bob   -peer from-alice.spkey -fingerprint A_FINGERPRINT
```

4. 两边都成功后，A 将已有的 `note.txt` 封装。只有 `note.spmsg` 可交给外部渠道。B 收到后运行 `open`；再次打开要选新的输出名。反方向互换站点名即可。

```sh
./splitpad status -home alice
./splitpad plan -home alice -in note.txt
./splitpad seal -home alice -in note.txt -out note.spmsg
./splitpad open -home bob -in note.spmsg -out received.txt
./splitpad open -home bob -in note.spmsg -out another-copy.txt
```

小文件（≤8 MiB）默认 SP01，消耗 `ceil((输入字节数 + 68) / 256) × 256`，信封另有 94 字节。较大文件自动使用 SP02，按 `输入字节数 + 72` 向上取整到 256 的倍数，一次预留。小文件也可在 `plan` 和 `seal` 两条命令中都加 `-stream`。`open` 自动识别两种格式。不会覆盖已有输出；重发请复制已生成的密文。余额不足、账本异常或已冻结都不允许自动降级。

## 只读检查

```sh
./splitpad check -home bob -json
./splitpad verify -home bob -in note.spmsg
```

`check` 核对站点、卷和账本，不尝试修复。`verify` 只认证入站文件，不交付明文或登记区间，不判断是否重放。真正接收用 `open`。见 [状态字段与故障演练](docs/REHEARSAL.md)。

## 载体与预览

`plan -json` 提供机器可读的消耗、余量、套件与限制快照。`pack`、`unpack` 只改变信封的运输形式，不触及站点和账本。例如：

```sh
./splitpad pack -codec base64 -in note.spmsg -out note.b64
./splitpad unpack -codec base64 -in note.b64 -out note-copy.spmsg
```

载体转换不等于验证，需运行 `open`。详见 [SP02 格式和大文件操作](docs/STREAMING.md)。

## 限制与开发检查

- A 和 B 各占一半，每个方向只有一个发送站点。消费分配先提交，失败不回收。局部账本不一致时拒绝继续；所有文件一起回滚无法由本机自行识别。**不要通过删除状态、改目录、复制站点或重新登记旧材料恢复发送。**
- 交换件、原始卷和站点文件以未加密形式存放，请使用账号独占的本地文件夹。临时文件与最终输出要求本地硬链接支持。诊断信息也可能敏感，请勿直接公开。
- 不支持多设备、时间片、MLS、群聊或聊天客户端。

```sh
go mod verify
go vet ./...
go test -count=1 ./...
# 仅在支持 race 的构建环境执行（例如装有 GCC 的 Linux）
go test -race -count=1 ./...
```

只提交合成测试用例和不含个人信息的报告，不提交真实材料、私钥、交换件、账本、信封或聊天记录。

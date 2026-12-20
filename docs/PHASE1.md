# 第一阶段施工与验收

## 批次边界

本阶段先交付一个双人、小文件、完全离线的纵向切片。第一批 `batch/01-offline` 完成后，可在本地用两个临时站点从头跑通。后续工作独立建批，不以本批测试代替。

| 批次 | 交付物 | 放行门槛 |
| --- | --- | --- |
| 01 | 导入随机材料、双端配对、原子分配、固定信封、文件 CLI、演示、独立测试 | 下列全部必测项；测试与工程审查同时通过后才能合并 |
| 02 | 真实物理熵适配、来源履历、健康状态和失败策略、分卷 | 在有证据的设备上做资格和吞吐验证；不合格时只允许导入/演示 |
| 03 | 有界流式大文件、应用插件接口、更多状态评估 | 截断/乱序/资源约束检查，发布兼容格式或显式升版 |
| 03b | 只读检查与历史核验、进程中止恢复及跨平台联调 | 配对和账本不被修改，未知余额不伪造，异常中止不重复分配 |
| 发布前 | 组合安全论证、独立密码学审查、故障模型验证、跨平台实机与数据恢复演练 | 不具备证据不得宣称可用于真实敏感通信 |

文档基线先入 main。后续每批在单独分支施工；内核、信封、CLI 分工，另设独立测试和只读工程审查。先冻结候选代码，再跑测试、审查最终变更、修复并复核。未通过不得合并。合并记录包括对象、命令、结果、未覆盖项；不提交任何真实密钥、交换件、测试输出或个人路径。GitHub 只发布通过关卡的版本，默认无发布二进制。

## 桌面工具箱：批次 05

[本批桌面流程](DESKTOP.md) 替换了 04b 的单独练习步骤。`Tutorial` 仅管理隔离工作区，两人仍由用户手动走完整日常流程。`RunAge` 负责经典与混合后量子公钥收发；`RunRandom` 分开普通随机文件和严格物理生成包；`RunPNG` 只接触已经完成的密文。旧 SP01、SP02、配对与账本格式不变。

放行条件：两种公钥与官方库双向互通，文字、文件、确认取消和发布失败检查；隐藏窗口走完手动练习、反向回复、逐层文件收发与图片提取；核对帮助文本、页面布局、练习目录边界和清理重试；普通随机数据与物理门槛分离；跨平台回归和复核。上述工作不构成密码学认证。

## 桌面体验改造：批次 04b（历史）

[桌面教程](DESKTOP.md) 取代 04a 的五页路径表单。默认打开独立本机练习，手动完成创建、配对、加密、传递、解密和反向回复。练习用独立临时身份、材料和消费记录，不复用日常身份。日常文字沿用 SP01，传输格式为 ASCII `Splitpad:` 后紧接一行规范标准 Base64；首尾空白可略，内嵌空白拒绝。正文为有效 UTF-8，最多 64 KiB，拒绝 NUL、空或纯空白。确认前不交付原文、不登记接收。最终接收必须走正常历史检查。输入与解密结果仅在文字功能中直接显示，文件收发仍不展示内容。

放行须验证真实隐藏控件导航与练习、练习隔离和重启清理、错密文恢复、预览取消、确认后原文锁定、未复制的结果保护、收件重复识别、错卷与账本丢失拒绝、配对资料和正常卷选择、文件收发/保存失败提示、兼容 CLI、Windows ARM64 构建和跨平台回归。桌面练习使用系统随机数只用于演示；没有解除物理材料的留存限制。此增量不是生产级安全认证。

## 独立应用层增量：批次 04a（历史）

[Windows 原生桌面工具](DESKTOP.md) 仅复用已实现的站点 API 和消费账本。验收要求是写入前确认、取消无副作用、拒绝目标歧义、只读核验不交付明文、CLI 与 GUI 的公钥指纹一致、Windows 原生控件隐藏运行测试以及跨平台 CLI 回归。不是硬件资格或正式发布门槛的替代品。

## 工程验收索引

| 范围 | 已完成的限定验证 | 未覆盖的边界 |
| --- | --- | --- |
| [02 材料与分卷](https://github.com/ytdshhxy1215/splitpad/pull/2) | 40 个顶层用例、指令可用性与 1 GiB 丢弃测速、留存拒绝、三平台 CI。设备重探测、履历发布、重复退役参数三个初审项已复核。 | 无合格裸机实测、无熵资格证明。 |
| [03 流式交付](https://github.com/ytdshhxy1215/splitpad/pull/3) | 56 个常规顶层用例，另单跑 128 MiB 文件回环、旧版与新版本的 SP01 双向兼容、三平台 CI。补了 Tink 流头长度拒绝测试。 | 1 TiB 只测边界算术；非密码学认证。 |
| [03b 只读验收](REHEARSAL.md) | 独立进程的三处提交中止、有限状态回归、Windows 与 WSL/Linux 的 SP01/02 双向文件联调。 | 未做真实断电、硬件失效、不同物理隔离主机试验。 |

## 批次 03 增量接口与验收

[SP02 文件流、计划和载体接口](STREAMING.md) 在旧信封之上新增明确的版本分支。验收含 SP01 双向兼容、跨格式使用同一高水位、独立 Tink/Ed25519ph 样本、末段和长度拒绝、无明文提前发布、计划与实际大小匹配、严格 Base64 载体以及可选 128 MiB 文件演练。上限 1 TiB 是协议界限而非实测值。旧版仅能解密 SP01；不能依赖扩展名选套件。

## 批次 02 增量接口及验证范围

[采样、材料履历、分卷与退役](MATERIALS.md) 是本批增量规范。以 `internal/entropy` 隔离指令和诊断，`station` 层负责留存门槛、分卷与不可逆资源操作。验收分成实现与设备两项：实现必须验证无回退、无部分发布、分卷隔离和历史兼容；设备资格需在有证据的实际裸机另验。当前环境报告虚拟化，所以只能验证诊断吞吐、拒绝留存与模拟路径，不能授予该机器生产资格。

## 批次 01 接口约定

Go 1.26，模块 `github.com/ytdshhxy1215/splitpad`。每个站点只绑定一个对方和一卷。材料按 `io.ReaderAt` 读取，原文件可以大于内存；当前单封最多 8 MiB，拒绝把未认证内容写入输出。`init` 导入外部材料并生成本站点身份和机密交换件，`link` 当面固定对方，`status` 查看发送容量与边界，`seal` / `open` 操作文件，`demo` 在临时目录内模拟双方。新输出只允许写到尚不存在的路径，出错不覆盖既有文件。没有在线服务或 telemetry。

### internal/ledger

```go
type Store struct { Path string; Binding [32]byte; Capacity uint64 }
func (s Store) Create() error
func (s Store) Used() (uint64,error)
func (s Store) Status() (used uint64,frozen bool,err error)
func (s Store) Reserve(n uint64) (offset uint64, err error)
func (s Store) Observe(offset,n uint64, envelopeHash [32]byte) (duplicate bool,err error)
// errors.Is: ErrOverlap（不同已认证信封区间重叠），ErrExhausted（容量不足），ErrFrozen（冲突后停发）
```

`Path` 是专用账本目录，父目录预先存在。只有 `Create` 可独占新建；不覆盖旧目录，不以空记录代替丢失的数据库。`Binding` 为本地私有配对绑定值，`Capacity` 为单向半区大小。事务后端 bbolt、跨进程互斥、同步提交、不启用 NoSync。独立持久化发送高水位副本，局部回滚/写入中断造成不一致时拒绝消费。`Reserve` 零长度拒绝；`Observe` 仅处理已通过全部验证的入站消息，使用相对半区位置、长度和整封 SHA-256，不向网络公开。相同区间+摘要重复返回 true，不同的重叠必须先同步保存首次冲突及冻结状态再返回 ErrOverlap。冻结后仍允许历史重读，禁止新分配。所有方法失败时结果不得交付使用。

### internal/wire

```go
type Endpoint struct {
    BookID [16]byte; Role byte; Capacity uint64
    Self ed25519.PrivateKey; Peer ed25519.PublicKey
    SendKey, ReceiveKey [32]byte
}
type Message struct { Offset, Length uint64; ID [16]byte; Data []byte }
const MaxContent = 8 << 20
// 另导出 MaxEnvelope 供上层限量读取。
func Cost(contentLen int) (uint64,error)
func (e Endpoint) Seal(pad io.ReaderAt, offset uint64, content []byte) ([]byte,error)
func (e Endpoint) Open(pad io.ReaderAt, envelope []byte) (Message,error)
```

角色 ASCII `A` 或 `B`，`Capacity` 为 H。`BookID` 取 A 提供的独立随机 ID。所有整数无符号大端，初版格式实验性且禁止静默兼容。公开头 `SP01`(4) || `0x01`(套件) || nonce(24)，整体作为 AAD；后接 XChaCha20-Poly1305 密文与 16 字节 tag。外层认证的内部元数据 `meta = BookID(16) || senderRole(1) || offset(8) || cost(8) || randomMessageID(16)`，紧接恰好 cost 字节 OTP 结果。OTP 输入 `uint32(len(data)) || data || Ed25519签名(64) || 零填充` 到 256 字节的最小整倍数。签名输入 `ASCII("splitpad/SP01/1") || meta || 发送方公钥(32) || 接收方公钥(32) || uint32(len(data)) || data`。随机 nonce 和 ID 来自 `crypto/rand`，固定开销 `29+49+16=94`。拒绝非规范长度/填充、方向/签名/材料错误和未知版本。只用标准库和 x/crypto 的成熟原语。

## 本批必测

- [x] 独占创建，重复创建/缺失/错误绑定拒绝；并发分配唯一、持久化、边界与溢出；分配后失败不回收。
- [x] 双向半区、空消息、填充分界、上限、错误密钥/材料/签名/信封拒绝；失败不交付内容。
- [x] 双端独立配对，错误角色或材料拒绝；重复登记保护；乱序和重复打开；不同有效信封的重叠报告；无账本不得继续发送。
- [x] `go test ./...`、`go vet ./...`、`go mod verify`、`gofmt`、CLI 冒烟验证、检查公开文件清单。实机不可用时区分交叉编译与实机运行，race 由支持的平台执行。
- [x] 测试与审查子智能体对同一最终代码无阻塞意见。当前安全范围是功能正确性和防误用工程，不等于正式密码学审计。

## 批次 01 本地验收记录

冻结的代码与测试提交：`42bf721c22903b073d325dc2447e9d4c0e5a1edd`。本记录为后补文档，无业务代码变动。独立测试与只读工程复核均由不同的子智能体完成；没有人类专家审计或安全认证。远程平台结果以本批合并记录和 Actions 为准。

| 项目 | 结果 |
| --- | --- |
| 独立功能测试 | PASS。Windows/amd64、Go 1.26.5，`go test -mod=readonly -count=1 ./...`，4 个包 25 个顶层用例。含 3 个独立进程并发、单侧状态还原、签名验证、乱序、重复读取、额度边界和 CLI。 |
| 静态与依赖检查 | `go vet ./...`、`go mod verify`、`go mod tidy -diff`、`gofmt -l cmd internal`、`git diff --check` 通过。 |
| 跨平台复核 | WSL Ubuntu/Linux amd64 的 `go test -race -count=1 ./...`、`go vet ./...`、演示通过。Darwin amd64、arm64 本地仅交叉构建。 |
| 只读工程复核 | 初审 BLOCK，二次 PASS。B01：已验证重叠必须持久冻结，保留历史，见 `TestOverlapFreezesAcrossReopen` 和 `TestConflictStopsPairedSite`。B02：先认证及确认方向与边界，再访问整卷，见 `TestAuthenticationBeforeMaterialAccess`。 |
| 交付物 | 运行 `go run ./cmd/splitpad demo` 验证双向、乱序、重复打开。公开树不含真实秘密、实际站点、信封、账本或二进制。 |

明确未验证：物理熵质量、真实断电及硬件持久性、整套状态防回滚、正式密码学安全性、超过单封上限的大文件。详见 [故障处置和实机边界](OPERATIONS.md)。

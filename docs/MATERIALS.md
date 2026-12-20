# 第二批 · 采样诊断、材料履历和分卷

本批不改 SP01 信封、SPK1 交换件或旧主卷账本格式。原有 `init/link/status/seal/open` 不指定 `-volume` 即为卷 0。一个站点仍绑定一位对方，支持多份独立分卷。**这不是多设备同步、秘密恢复或在线扩展 OTP。**

桌面版入口：**密钥管理 → 随机文件 → 物理生成包**。可查看设备报告并选择下面的两份审核文件，沿用同一资格门槛。旁边的“系统随机文件”走独立的 `crypto/rand` 路径，不是硬件采集的后备来源。`.random` 不得用作正式材料；即使改名也不能改变来源。

## 1. 什么可以在本机运行

```sh
./splitpad entropy
./splitpad benchmark -bytes 4194304
./splitpad benchmark -bytes 1073741824
```

- `entropy` 只查询 CPUID，不采样，输出 CPU 厂商、签名、RDSEED 与 hypervisor 标志。支持指令不等于设备资格通过。未报告虚拟化也不能证明是裸机。
- `benchmark` 只在支持 Intel RDSEED 的 Windows、Linux、macOS amd64 上诊断。每次读 64 KiB 或最后剩余量，所有输出直接丢弃，不写样本或材料摘要，不接触站点。范围 4096 字节至 1 GiB，按 8 字节对齐。吞吐与时间只覆盖采样路径，**不含卷写入、同步和后续导入**。无指令或平台未支持时拒绝。
- 采样只取 CF=1 的 RDSEEDQ 结果。每个 64 位字首次失败后最多重试 1024 次，重试前 PAUSE。遇持续不可用、相邻成功字完全相同、环境报告变化、取消、短读或 I/O 错误则终止。相邻字检查跨读取边界，不是原始噪声健康测试，更不能评估最小熵。禁止退回 RDRAND、CSPRNG、文件混合或自行扩展种子。
- 若 CPU 报告 hypervisor，允许丢弃测试，但**拒绝留存**。不建议为此关闭操作系统安全功能。其他平台仍能导入、配对和收发。

## 2. 有条件生成

`generate` 是供拥有硬件评估证据的操作者在受控实验环境使用的入口，不提供免审核选项。启动前必须由操作者核对厂商、型号、固件、物理运行环境、输出模式与评估报告的适用范围；不能把另一款 CPU 的证书套用到当前设备。软件只比较 CPUID 报告、操作员声明和文件摘要，**不验证评估方身份、真实性、报告内容、固件、物理噪声或全熵**。在没有可信评估的机器上不要创建审核声明，应继续使用导入或演示。

审核记录为 UTF-8 JSON（无 BOM，字段顺序固定，允许空白，最大 16 KiB）。以下是**不可运行的占位示意**，未提供任何合格设备名单或伪造评估：

```json
{
  "format": "splitpad/review/1",
  "cpuid_signature": "<8位小写十六进制CPUID签名>",
  "source": "intel-rdseed64",
  "bare_metal_confirmed": true,
  "assessment_sha256": "<对应独立评估文件的64位小写十六进制SHA-256>"
}
```

```sh
./splitpad generate -bytes 1073741824 -out fresh.spbundle -review approved.private.json -assessment assessment.private.pdf
```

要求目标目录尚不存在、父目录可信、评估文件为非空普通文件且不超过 64 MiB。生成量为 512 字节的正整数倍，最大 1 TiB；不会一次性申请整卷内存。每个采样块前和提交前检查环境报告。只有采样成功并同步数据、提交私有履历后，才用硬链接发布完整的 `content.private.spad`。有失败时不接受部分成品；异常中断可能留下私有临时文件或不完整目录，勿用作源。生成期间不要更改文件或挂载点。

整个 `.spbundle` 目录及其 `source.private.json` 都属秘密，经保密物理渠道交付，不能把履历贴进公开消息。履历存放模式、字节数、私有材料摘要、审核记录摘要、CPU 签名、创建时间、重试和重复哨兵状态，不存操作员报告正文。时间只用于记录，永不参与分配。`init -pad fresh.spbundle` 验证格式与复制结果的长度、摘要后才签发交换件；直接传内部文件拒绝。外部原始卷入口仍存在，标为 `external-unverified`。手工复制重命名、删掉全部状态或伪造本地记录不是本机文件系统可以防止的。

`volumes`、`status` 不打印摘要，记录与签名中的卷摘要不符会报不可用；履历没有独立签名，不作为替代物理核验的凭证。旧卷或履历缺失只能显示来源未验证。任何生成或导入均不自动获得信息论安全资格。

## 3. 双方添加独立新卷

先按 [README](../README.md) 完成卷 0 配对。下列命令分别在两端运行，使用从未被任何方向使用过的同一份新材料。卷号是本地选择器，建议双端协调使用同一号码，取十进制 `1..4294967295`，不得有前导零。不要拆分或重排旧卷充当新卷。

```sh
./splitpad init -home alice -volume 1 -role A -pad fresh.spbundle
./splitpad init -home bob   -volume 1 -role B -pad fresh.spbundle
```

每端沿用已绑定的 Ed25519 身份与角色，只签发新的交换件，不复制根私钥。核对屏幕显示的原指纹，面对面保密交换各自新卷的 `volumes/1/exchange.spkey`，不要误用旧件。每卷都有独立的随机 ID、双向对称密钥、分配账本、接收历史和冻结状态。配对始终校验双方身份与根卷一致，卷 0 的身份和配对记录需要保留。

```sh
./splitpad link -home alice -volume 1 -peer from-bob-1.spkey -fingerprint B_FINGERPRINT
./splitpad link -home bob   -volume 1 -peer from-alice-1.spkey -fingerprint A_FINGERPRINT
./splitpad volumes -home alice
./splitpad status -home alice -volume 1
./splitpad seal -home alice -volume 1 -in note.txt -out note.spmsg
./splitpad open -home bob   -volume 1 -in note.spmsg -out received.txt
```

`volumes` 仅列本地目录，不等同于发送许可；`status` 检查所选卷的配对、材料和账本。SP01 不公开卷号，接收端当前须明确选择卷，不试遍全部历史卷，不因不足自动换卷。选错卷会导致认证拒绝。根卷余额、退役与冲突状态不变更其他卷；若疑似身份秘密泄露，必须停用该身份下全部卷。

## 4. 不可逆退役

```sh
./splitpad retire -home alice -volume 1 -confirm-retire
```

仅在确定停止该方向时执行。必须显式给出站点、卷号和确认标志。一次性消费本地发送余量，重复操作消耗 0。并发操作可能先分配成功，若冲突则退役失败；检查状态再决定下一步。该操作不影响对方发送、历史解密或已提交的分配，不物理删除，不向对方宣称秘密已销毁。退役与自然耗尽在账本上均表现为 `remaining=0`。

## 5. 放行边界与参考

独立模拟测试覆盖 CF、取消、不可用与连续重复、虚拟化和设备变化拒绝、失败不发布、审核摘要和材料履历、分卷隔离、错卷、重复登记和退役。现场可用能力仅按当前设备实测，未完成外部硬件资质验证前不宣称通过生产资格。参见 [Intel DRNG 实现指南](https://cdrdv2-public.intel.com/864722/drng-software-implementation-guide.pdf)、[NIST SP 800-90B](https://csrc.nist.gov/pubs/sp/800/90/b/final) 及 [NIST 熵源验证条目示例](https://csrc.nist.gov/projects/cryptographic-module-validation-program/entropy-validations/certificate/179)。

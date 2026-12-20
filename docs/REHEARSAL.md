# 03b · 只读检查与故障验收

这两条命令用于确定“本站点现在是什么状态”和“这份入站文件是否能通过核验”。它们**都不会修复、创建或重置账本**。完整性检查和已收记录检查是不同的事情。

```sh
./splitpad check -home bob -volume 1 -json
./splitpad verify -home bob -volume 1 -in received.spmsg
```

## 状态报告

`check` 默认文本，加 `-json` 固定为 `splitpad/check/1`。配对、材料或账本检查失败或已冻结，仍会输出报告，命令以非零状态结束。命令行参数错误、配置根不可确定或输出失败不保证有完整报告。不要将错误输出并到 JSON。正常耗尽不是故障。`healthy` 仅描述配对、原卷、账本的一致性与是否冻结，不等价于满足熵或其他安全要求。

| 字段 | 解读 |
| --- | --- |
| `pair` | 本地身份、已配对交换件及追加卷根约束；不是在线核验另一台设备是否存在。 |
| `material` | 原始卷可读、长度正确且私有摘要一致；不能表明真随机。 |
| `ledger` | 数据库、见证和本地绑定一致；不能表明全套状态从未一起回滚。 |
| `source` / `source_warning` | `external-unverified` 包含旧卷和无履历卷；`recorded-unverified` 是存在匹配记录；`unavailable` 表示无法检查或记录不一致，单独报警。建议先线下核对。来源不参与本地容量判定。 |
| `used` / `remaining` / `frozen` | 账本未知时为 `null`，不能用 0 或 false 代替。未完成配对时容量也是 `null`。 |
| `send_ready` | 还可分配至少一个 256 字节的区间；并不承诺指定文件可发送。先用 `plan` 查询，最终以分配事务为准。 |

`verify` 只接受入站 SP01/SP02 信封。验证外层、方向、卷、材料、签名与完整内容，成功时只报告消息 ID 和限制提示。裸 Base64 需先 `unpack`。没有 `-out`，不接收/保存明文，不登记区间，不判断重放或历史重叠。其内部仍须解密，不能视作无需密钥的公证服务。SP02 只做向 `io.Discard` 的一次完整验证。丢失账本或冻结时同样可用。随后首次正常 `open` 仍应为 `duplicate=false`（如果从未登记）。

| 操作 | 需有效账本 | 检查重叠与登记 | 输出明文文件 |
| --- | --- | --- | --- |
| `check` | 检查其有无 | 不涉及消息 | 否 |
| `verify` | 否 | 否 | 否 |
| `open` | 是 | 是 | 是 |
| `open -history-only` | 否 | 否 | 是 |

## 故障模型

只在测试进程中安排受控退出，不在生产路径增加调试选项。每个场景都用全新的临时合成账本，子进程持有真实文件句柄和锁。测试 `TestLedgerCrashRecovery` 验证：

1. `before-commit`：写入事务中已暂存新位置，未提交时进程退出。重启读到旧的已提交位置，没有调用者拿到未提交区间。
2. `before-witness`：bbolt 已提交，高水位见证还没更新。子进程通过 `Tx.OnCommit` 在此边界退出。父进程单独核实两份状态确实不同，之后普通接口必须持续拒绝，不能自动恢复较低值。
3. `after-reserve`：已收到成功预留后、没有生成信封时进程退出。重启从下一个位置分配，上一段不会回收。

另有有限状态参考模型 `TestLedgerSendModel`，在小容量的所有高水位上比较成功/超额/放弃、重复、冲突、冻结以及重开结果。它是小模型回归而非任意并发轨迹的形式化证明。`TestInspect*` 对比操作前后临时目录内所有文件内容及目录集合，覆盖材料丢失、账本缺失/部分写入、发送区耗尽与冻结。

```sh
go test -count=1 -run 'TestLedgerCrashRecovery|TestLedgerSendModel' -v ./internal/ledger
go test -count=1 -run 'TestInspect|TestVerify|TestCLICheck|TestCLIVerify|TestCheckOutput' ./internal/station ./cmd/splitpad
```

覆盖的是**进程退出**，不是掉电、磁盘固件丢写、整机快照回滚或防止本地用户改写所有状态。若账本不可判定，不要借助 `verify` 结果推断发送游标，也不要通过导入旧材料恢复发送。见 [故障处置](OPERATIONS.md)。

## 现场联调记录

用两份独立临时配置目录和本地文件系统，分别运行 Windows/amd64 和 WSL Ubuntu/Linux amd64 原生二进制。用合成材料建立 A/B，双向传递小文本和大于 8 MiB 的二进制文件，先 `verify` 后 `open`。两种格式的首收均未误报重复，内容逐字节一致，双方账本检查通过。没有将任何站点或样本提交到 Git。不同操作系统进程在同一台主机上运行，不等同于两台独立可信设备的现场资格验证。

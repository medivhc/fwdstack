# 契约测试与数据路径边界审查记录

> 分支：`fs-parallel-contract`（基于 `p5-product-complete` `ce2d7f0`，合并
> `w15-tcp-perf` `6c770fe` 后为 `e657d06`）
> 日期：2026-12-12
> 范围：配置加载/聚合校验/CLI 契约；W-15 TCP 数据路径边界；审查中发现的问题与修复。

## 1. 结论

本轮补充了 3 组契约测试，共覆盖：

- 46 条非法配置用例，以及聚合校验、归一化幂等、路径包装、容量边界和并发加载；
- 18 条 CLI 退出码/输出通道用例，以及错误稳定性、打印回灌和并发调用；
- 5 条 TCP 数据路径边界用例，覆盖发送缓冲压缩、写满阻塞、段描述符回收、
  接收缓冲复用和同步 sink 重入。

审查中发现并修复了 3 个问题：

| ID | 严重度 | 问题 | 状态 |
|---|---|---|---|
| F1 | 高 | `Write` 在发送缓冲已满时先进入 `cond.Wait`，自身的出站队列可能尚未 flush，单写者会停滞到下一次 timer tick | 已修复 |
| F2 | 中 | 省略 `ifaces[].addrs` 与显式 `addrs: []` 归一化结果不同，`Write -> Parse` 不是不动点 | 已修复 |
| F3 | 中 | `Load` 仅依赖 `Stat` 大小检查，特殊文件/检查后增长的文件仍可能无界读取 | 已修复 |

其余发现均为需要记录的产品行为或后续风险，见第 5 节。

## 2. 审查方法

- 只通过公开入口验证：`config.Load`、`config.Parse`、`Config.Validate`、
  `config.Write`、`cmd/fwdstack.run`，以及 native 引擎的 `Write`/`Read`/`Inject`/
  `Tick`。
- 使用确定性假时钟和内存 sink，不依赖真实 TUN、网卡或 wall clock。
- 并发用例在 `-race` 下运行。
- 所有断言都指向操作者可见结果：退出码、stdout/stderr、错误文本、字节流、
  内存上界和统计计数。

## 3. 配置、校验与 CLI 契约

### 3.1 非法配置矩阵

`internal/config/contract_test.go` 中的
`TestContractInvalidConfigMatrix` 覆盖 46 条文档，包括：

- 结构错误：未知字段、多文档 YAML；
- 顶层与接口：日志级别、接口名长度/字符/重复、MTU 上下界、地址前缀、队列类型；
- 路由：目标前缀、网关地址、地址族、未知接口、负 metric；
- conntrack：条目数、GC 周期、established 超时；
- NAT：模式、端口顺序、IPv6 SNAT、DNAT 协议、重复 DNAT；
- ICMP：负速率、只有 burst 没有 rate；
- TCP：连接上限、拥塞算法、空闲/优雅关闭超时、listener 上限、burst/rate 关系；
- 队列：接口越界、未知/空/重复类型；
- 端口映射：空/重复 ID、方向、UDP 协议、bind 格式/端口 0/重复、target、
  负连接上限和负空闲超时。

每条用例同时断言错误文本包含具体字段或原因，并对语义错误断言类型为
`*config.ValidationError`。

### 3.2 聚合与错误一致性

- `TestContractAggregateValidation`：同一文档中的 6 个独立问题必须一次性返回，
  且每个问题占一行 `  - `。
- `TestContractValidationIsPureAndStable`：同一配置重复校验的错误文本完全一致，
  `Validate` 不修改配置，问题列表无重复。
- `TestContractLoadWrapsParseError`：`Load` 只在最外层添加一次
  `config <path>:`，其文本以 `Parse` 的错误结尾；失败时返回零值配置。
- `TestContractErrorMessageIsStable`（CLI）：同一坏文件在 `-check-config` 和默认
  模式下返回完全相同的聚合错误。

### 3.3 默认值、归一化与边界

- `TestContractDerivedDefaults` 固定以下行为：
  - 省略 `icmp.burst` 保留内置默认 100；
  - 显式 `burst: 0` 才从 `rate` 推导；
  - `tcp.conn_rate > 0` 且 `conn_burst = 0` 时推导为 `conn_rate`。
- `TestContractNormalizationIsIdempotent`：大小写、空白、派生默认值和空切片归一化
  后，`Parse -> Write -> Parse` 与 `Load` 均得到相同配置。
- `TestContractLoadBoundaries`：
  - 空文件、仅注释、单个 `---` 等价于全部默认值；
  - 空路径、缺失文件、目录分别返回明确错误；
  - 超过 4 MiB 的文件在读取后仍会被拒绝，`Parse` 对内存输入执行同一上限。

### 3.4 并发

`TestContractConcurrentLoadParseValidate` 使用 16 个 goroutine × 25 轮，共享：

- 同一个有效配置文件；
- 同一个无效配置文件；
- 同一个 `Config` 值。

每轮都验证有效配置深度相等、无效错误文本完全一致、并发 `Validate` 结果稳定。
`cmd/fwdstack` 的 `TestContractConcurrentInvocations` 进一步证明 `run` 的 flag
状态是调用局部的，并发 `-print-config`/`-check-config` 输出一致。

### 3.5 CLI 退出码矩阵

`cmd/fwdstack/cli_contract_test.go` 中的 18 条用例固定：

| 退出码 | 场景 |
|---:|---|
| 0 | `-h`、`--help`、`-version`、校验成功、打印成功 |
| 1 | 配置校验失败、文件缺失/目录/超限、有效配置但数据面未实现 |
| 2 | 无参数、未知参数、多余位置参数、缺少 `-config`、`-check-config` 与 `-print-config` 互斥 |

同时验证：成功时 stderr 为空，失败时 stdout 为空；`-print-config` 的输出可直接
作为新的 `-config` 输入并通过校验；版本输出只断言包含 `fwdstack`，不绑定具体
版本字符串。

## 4. TCP 数据路径边界

`internal/tcpterm/native/datapath_boundary_test.go` 覆盖 W-15 的零拷贝路径。

### 4.1 发送缓冲压缩（1100 轮，70.4 KiB）

`TestDataPathCompactionStreamBoundary` 每轮写入 64 B，只延迟投递最新一段，使
未确认队列始终非空且 `writeOff` 持续增长。结果：

- 至少触发一次 `compactWriteBufLocked`；
- 未确认段被重指向新缓冲后，接收端仍收到逐字节一致的 70.4 KiB 流；
- 每轮发送缓冲不超过 `compactWriteBufAt + 2*MSS`；
- 未确认段数不超过 2；
- 全部确认后 `writeBuf`、`writeOff`、`unacked` 均归零。

### 4.2 写满发送缓冲（SendBuffer=209 B，写入 12,803 B）

`TestDataPathSendBufferBlockingBoundary` 让 `Write` 必然多次写满并阻塞。结果：

- `sendBufferedLocked()` 始终不超过 `SendBuffer`；
- 每次 ACK 后写入恢复，最终返回完整长度；
- 载荷逐字节一致；
- 全部确认后发送缓冲计数为 0。

该用例暴露并验证了 F1 修复。

### 4.3 段描述符回收上界

`TestDataPathOutSegFreeListBound` 先用 220 个单段往返扩大 cwnd，再连续写入
128 个 MSS 的突发数据。结果：

- 第一次突发后 `freeSegs` 恰好填满 `maxFreeSegs`（64）；
- 容量不超过上限；
- 第二次突发复用这些描述符后，序列号和载荷仍然正确；
- 复用后 `freeSegs` 仍保持在上限。

### 4.4 接收缓冲复用阈值

`TestDataPathRecvBufferReuseBoundary` 分别排空 65,536 B 和 65,537 B 的接收缓冲：

- `size <= maxRecvReuse`：缓冲保留为长度 0，可复用；
- `size > maxRecvReuse`：缓冲被释放；
- `Read(nil)` 不消费数据，随后仍能完整读出原缓冲。

### 4.5 同步 sink 重入

`TestDataPathSynchronousSinkReentry` 把两个引擎的 sink 直接对接，使每次发送同步
进入对端 `Inject`，完成握手、写入、ACK 和读取。结果：

- 握手和 `Accept` 无需 timer tick；
- 写入的数据在 sink 链中完成投递和确认；
- 对端读出完全一致的载荷。

这验证了 `flushOut` 批量拷贝、解锁发送和可重入 sink 的约定。

## 5. 发现、修复与保留行为

### F1（已修复）：Write 写满时自锁

**现象**：`Write` 在 `space <= 0` 时直接 `cond.Wait`。若本次写入已经填满发送
缓冲，出站段可能仍在 `c.out` 中等待 `defer unlockAndFlush`；单写者没有独立
timer tick 时，ACK 永远不会产生，写入停滞。

**修复**：`internal/tcpterm/native/conn.go` 在等待前释放连接锁并调用
`flushOut()`，重新加锁后再检查空间；只有空间仍不足时才 `cond.Wait`。检查与
等待在同一把锁下完成，避免丢失唤醒。

**验证**：`TestDataPathSendBufferBlockingBoundary` 在 `TickInterval=1h` 的假时钟
下仍能完成写入。

### F2（已修复）：空嵌套切片破坏 Write/Parse 不动点

**现象**：未写 `ifaces[].addrs` 时得到 `nil`；`Write` 会输出 `addrs: []`，再次
`Parse` 得到空但非 nil 的切片，导致 `reflect.DeepEqual` 失败。`queues[].raw`
存在同类问题。

**修复**：`internal/config/load.go` 在归一化时把长度为 0 的 `addrs` 和 `raw`
还原为 `nil`。

**验证**：`TestContractNormalizationIsIdempotent` 同时检查
`Parse -> Write -> Parse` 和落地文件后的 `Load`。

### F3（已修复）：特殊文件无界读取

**现象**：`Load` 先用 `Stat` 检查大小，再 `ReadFile`。管道、procfs 条目或在
`Stat` 之后增长的文件可以绕过大小检查，在 `Parse` 看到长度前耗尽内存。

**修复**：`internal/config/load.go` 改为 `io.LimitReader(f, maxConfigBytes+1)`，
读取后再次检查长度；`Stat` 仅作为快速失败路径。

**验证**：库和 CLI 的超限用例均通过。

### 保留行为（本轮不改）

1. **显式 0 与省略不可区分**：`nat.port_min`、`nat.port_max`、`ifaces[].mtu`、
   `queues[].limit` 的 0 会被当作“未设置”并归一化为默认值。要严格拒绝显式 0，
   需要指针字段或自定义反序列化，属于后续格式演进。
2. **`icmp.burst` 的省略语义**：省略时保留默认 100；显式 `0` 才从 `rate` 推导。
   这容易误读，已在测试中固定，文档应明确。
3. **`null`/单文档 `---`**：等价于默认配置；多文档仍拒绝。
4. **路由引用外部接口**：配置中没有 `ifaces` 列表时，`routes[].iface` 不做存在性
   校验，允许由外部脚本管理接口。
5. **YAML 别名展开**：输入总大小有 4 MiB 上限，`yaml.v3` 自带别名限制；尚未增加
   模糊测试或别名爆炸专项测试。
6. **CLI 仍不启动数据面**：有效配置在默认模式下仍返回
   `data plane is not implemented`，这是当前产品边界，不是回归。

## 6. 验证结果

在隔离 worktree 中执行：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./...
go test -race ./internal/config/ ./cmd/fwdstack/ -count=1
go test -race ./internal/tcpterm/native/ \
  -run 'TestDataPath|TestContract|TestSendBufferCompaction|TestBufferReuse|TestPartialRead|TestRetransmitAfterAdditionalWrite|TestZeroWindow' \
  -count=1
```

结果：全部通过。`gofmt -l .` 无输出。

## 7. 剩余风险

- 配置层仍缺少 fuzz 测试；建议对 `Parse` 增加随机 YAML 输入，重点覆盖别名、
  深层嵌套和超大 duration。
- `Write` 的等待仍依赖 ACK/timer/Close 的 broadcast；本次修复消除了“自身队列
  未 flush”的自锁，但没有为 `cond.Wait` 增加 deadline 感知。带写超时的调用仍
  依赖现有的 deadline 唤醒路径。
- 数据路径测试使用内存 sink 和假时钟，不能替代真实 TUN 的 MTU、窗口缩放和
  系统调用压力测试。
- `internal/config` 的显式 0 语义若后续调整，需要同步更新本文第 5 节和
  `docs/CONFIG.md`。

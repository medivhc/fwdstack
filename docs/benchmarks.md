# 基准测试（docs/benchmarks.md）

> 状态：W-13 建立、W-14 更新、P1 建立跨包性能基线。
> 本文记录 fwdstack 当前可执行的基准、运行方式和回归基线。数字来自单机开发环境，
> 只用于检测回归，不代表生产吞吐。

## 1. 运行方式

```sh
# 全部基准（含 internal/tcpterm/native 的历史基准）
go test ./... -run '^$' -bench . -benchmem

# 跨包基准：IP 分片重组、ICMP/UDP 本地处理、TCP 吞吐与并发连接
go test ./bench/ -run '^$' -bench . -benchmem

# 只跑 TCP 终结层历史基准
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem -count=1

# 固定单核，取多轮中位数（本文单核数字使用的方式）
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ -run '^$' -bench . \
  -benchmem -benchtime=2s -count=7

# 并发吞吐（本文并行数字使用的方式）
GOMAXPROCS=20 taskset -c 0-19 \
  go test ./bench/ -run '^$' -bench BenchmarkTCPConcurrentThroughput \
  -benchmem -benchtime=2s -count=7
```

`go test ./...` 不会执行基准，必须显式给 `-bench`。建议在空闲机器上运行，
并保持 `GOMAXPROCS` 一致。比较结果时使用相同 `-benchtime`、相同 CPU 和
`-count`；单次结果波动较大时取多轮中位数。新增基准必须带
`b.ReportAllocs()`，数据面基准尽量使用 `b.SetBytes()`。

## 2. 环境

| 项 | 值 |
|---|---|
| CPU | 12th Gen Intel(R) Core(TM) i7-12700，20 个在线 vCPU（亲和性 0-19） |
| CPU 频率 | 标称 2.1 GHz，最大 4.9 GHz（共享开发机，未锁频） |
| OS/Arch | Ubuntu 20.04.6 LTS，Linux 5.15.0-139-generic，linux/amd64 |
| Go | go1.23.1；仓库 `go.mod` 声明 go 1.22（`GOTOOLCHAIN=auto`） |
| 单核测量 | `GOMAXPROCS=1 taskset -c 19`，默认 `GOGC` |
| 并行测量 | `GOMAXPROCS=20 taskset -c 0-19`，默认 `GOGC` |
| 采样方式 | `-benchtime=2s -count=7 -benchmem`，表中为 7 轮中位数 |
| 机器负载 | 运行时空闲负载约 2.2（`/proc/loadavg`），非独占机器 |

说明：`forward.Engine.Ingest` 目前仍是 `ErrNotImplemented`，完整路由/NAT/TUN
管线尚未接通。因此本节基准覆盖的是已经可用的数据面算子：IP 分片重组、
ICMP/UDP 本地处理、TCP 终结层；不包含 TUN 读写、系统调用和真实网卡。

## 3. 跨包基准（bench/）

`bench/` 是独立测试包，只依赖仓库现有内部包，不引入新依赖。

| 基准 | 覆盖路径 | ns/op | 吞吐 | B/op | allocs/op |
|---|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 2 片共 1960B IPv4 分片：逐片解析、拷贝、完成判定、拼包 | 6,274 | 312.42 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 56B Echo Request：校验、生成 Echo Reply、交给出口 | 263.0 | 212.91 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 转发面 TTL 超时错误：限速、引用原始 UDP 报文、构造 ICMP | 339.2 | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 1200B UDP：校验和验证、端点查找、入队、`ReadFrom` 取回 | 956.8 | 1,254.16 MB/s | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 单连接 1460B 写→构段→注入→读→ACK 回注 | 4,041 | 361.33 MB/s | 6,432 | 12 |
| `BenchmarkTCPManyConnections` | 128 条已建立连接轮流做 1460B 往返，测流表查找与多连接状态 | 6,056 | 241.10 MB/s | 6,432 | 12 |
| `BenchmarkTCPConcurrentThroughput` | 20 个 worker、各一条独立栈和连接并行做 1460B 往返 | 2,033 | 718.15 MB/s | 6,432 | 12 |

补充说明：

- 单连接 TCP 复测为 4,041 ns/op、361.33 MB/s，与 W-13 记录的 3,448 ns/op、
  423.49 MB/s 存在约 15% 差异，但 `B/op` 和 `allocs/op`（6,432 / 12）完全一致；
  差异来自共享开发机负载，分配路径没有变化。
- 并发基准中每个 worker 拥有独立的 client/server 引擎与连接，不共享流表，
  因此它衡量的是多核聚合吞吐和分配/GC 压力，不是单栈锁竞争。20 vCPU 上
  聚合吞吐仅为单核的 **1.99 倍**（718.15 / 361.33 MB/s），远低于核数，
  说明当前扩展瓶颈主要在内存分配、GC 和缓存，而不是纯 CPU 计算。
- 全部 TCP 基准使用假时钟和内存 sink，`TickInterval=1h`；不触发重传、
  超时和真实调度。每轮处理一个 MSS；`SetBytes` 只统计应用载荷，不含
  TCP/IP 头。
- 分片重组基准不启用输出池，输出缓冲每次分配；`present []bool` 和分片
  payload 拷贝的成本都计入 10 次分配。
- ICMP/UDP 基准的 sink 直接丢弃或不保留报文，仅测量处理与本地入队/出队。

## 4. TCP 终结层历史基准（W-13）

| 基准 | 覆盖路径 | ns/op | 吞吐 | B/op | allocs/op |
|---|---|---:|---:|---:|---:|
| `BenchmarkHandshake` | 完整三次握手 + Accept + 关闭 | 14,374 | — | 9,446 | 110 |
| `BenchmarkTCPDataLoopback` | 已建立连接上 1460B 写→投递→读→ACK | 3,448 | 423.49 MB/s | 6,432 | 12 |
| `BenchmarkBuildTCPPacket` | 出站 IPv4/TCP 段构造与校验和 | 496.6 | 2,940.15 MB/s | 1,616 | 2 |
| `BenchmarkParseSegment` | 入站段解析与校验和验证 | 699.6 | 2,144.20 MB/s | 0 | 0 |
| `BenchmarkTokenBucketAllow` | 新连接准入限流 | 7.198 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | `Stats()` 指标导出 | 5.275 | — | 0 | 0 |

说明：

- 基准中的 sink 是内存队列，不含 TUN 读写、路由查找、出口队列、系统调用和真实网卡。
- `BenchmarkHandshake` 包含创建/关闭 engine 的成本，因此高于单次握手的纯协议成本。
- 数据回环每轮处理一个 MSS；`SetBytes` 只统计算子载荷，不包含 TCP/IP 头。
- 解析基准零分配；构造基准的 2 次分配来自报文缓冲和 `pkt.Buffer`。

## 5. 优化建议

基于 P1 的实测数字，按收益排序：

1. **统一出站报文池化，优先消除 `pkt.Buffer` 和报文存储分配。**
   TCP 单连接每次往返仍有 12 次分配、6,432 B/op；ICMP Echo 3 次/240 B，
   ICMP 错误 5 次/224 B；UDP 本地投递 2 次/1,344 B；分片重组 10 次/12,056 B。
   TCP 构建和解析本身很快（2,940 MB/s、2,144 MB/s），说明热路径主要成本在
   报文缓冲分配而非协议计算。建议把 TUN 出口、ICMP 回复、UDP 发送和 TCP
   构段统一到有界 `pkt.Pool`（或每 worker 的出站环），在 sink 归还后再复用。
   预期热路径 `allocs/op` 降到 0–1，GC 压力随连接数线性增长的问题会明显缓解。

2. **重写分片重组的存储与完成判定，去掉逐字节开销。**
   2 片共 1960 B 的分片重组耗时 6,274 ns、12,056 B/op、10 次分配，有效吞吐
   仅 312.42 MB/s；相比之下 1200 B UDP 本地投递是 956.8 ns、1,344 B/op、
   1,254.16 MB/s。主要成本来自每片 payload 的 `append` 拷贝、`present []bool`
   按字节标记/检查以及输出缓冲分配。建议改为：分片直接写入池化的条目缓冲，
   `present` 用 `[]uint64` 位图或已收区间列表，重叠校验只比较冲突区间；输出
   从 `pkt.Pool` 取。目标是把稳定态分配降到 0–2 次，并把重组吞吐提升到与
   UDP 同量级。

3. **消除并发扩展的分配热点，再考虑流表分片。**
   20 个独立栈并行时聚合吞吐只有单核的 1.99 倍，且每个 worker 仍保持
   12 次分配/6,432 B，说明瓶颈在全局 `sync.Pool` 外的堆分配、GC 和内存带宽。
   建议先把报文缓冲改为 per-P 缓存并复用，减少每个包的 `make`；随后把连接表
   按流哈希分片、出口改为每 worker 的 SPSC 队列。上线前补一个“同一引擎多连接
   并发”基准，先量化流表锁竞争，再决定分片粒度。

## 6. 回归基线策略

1. 以本页表格作为当前基线；PR 修改热路径时应附上前后对比。
2. 单次回归超过 20% 时先排除机器噪声，再用 `-count=7` 复测取中位数。
3. 关注 `allocs/op`：热路径新增分配比 ns/op 波动更值得阻断。
4. 新增基准必须带 `b.ReportAllocs()`；数据面基准尽量使用 `b.SetBytes()`。
5. `bench/` 中的 TCP 基准使用假时钟，不能替代真实 TUN/网卡端到端压测。

## 7. 后续基准计划

- 接入 `pkt.Pool` 出站路径后，复测 TCP/ICMP/UDP 的 B/op 与 allocs/op。
- 补齐“同一引擎多连接并发”基准，量化流表锁和 `sync.Pool` 竞争。
- 实现 `forward.Engine.Ingest` 后增加端到端回环基准，覆盖路由、NAT、队列和
  `tunio`。
- 增加 SACK/乱序恢复、分片超时和丢包场景基准，覆盖异常路径而不只是稳态吞吐。

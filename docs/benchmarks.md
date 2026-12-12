# 基准测试（docs/benchmarks.md）

> 状态：W-13 建立、W-14 更新、P1 建立跨包性能基线、P2 扩展 TCP 场景对照、
> W-P2 增加自动回归门禁与 TUN e2e、W-15 数据面优化、P6 增加发布工程与三路径实网验收、
> P8 增加转发规则规模与并发梯度、P12 把时间门禁改为可缩放的相对预算、
> P13 补 Windows/Android 适配层契约测试（未新增基准数据，下文基线维持不变）。
> 本文记录 fwdstack 当前可执行的基准、运行方式和回归基线。数字来自单机开发环境，
> 只用于检测回归，不代表生产吞吐。
>
> 相关入口：[文档总索引](README.md)、[真实 TUN 验收](E2E.md) 与
> [参考基线](e2e-baseline.json)、[混沌演练](CHAOS.md)、
> [GA 发布检查清单](GA-CHECKLIST.md)。

## 1. 运行方式

```sh
# 全部基准（含 internal/tcpterm/native 的历史基准）
go test ./... -run '^$' -bench . -benchmem

# 跨包基准：IP 分片重组、ICMP/UDP 本地处理、TCP 吞吐与并发连接
go test ./bench/ -run '^$' -bench . -benchmem

# 只跑 TCP 终结层历史基准
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem -count=1

# P5 配置加载/校验基准（P6 门禁的一部分）
GOMAXPROCS=1 taskset -c 19 go test ./internal/config/ -run '^$' \
  -bench . -benchmem -benchtime=2s -count=7

# 固定单核，取多轮中位数（本文单核数字使用的方式）
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ -run '^$' -bench . \
  -benchmem -benchtime=2s -count=7

# 并发吞吐（本文并行数字使用的方式）
GOMAXPROCS=20 taskset -c 0-19 \
  go test ./bench/ -run '^$' -bench BenchmarkTCPConcurrentThroughput \
  -benchmem -benchtime=2s -count=7

# P8 转发规则规模 × 并发梯度（本文 §3.1 数字）
# 子基准内部按 workers 调整 GOMAXPROCS，外层 GOMAXPROCS 只限制最大 worker 数。
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench BenchmarkForwardIPv4Scaling -benchmem -benchtime=2s -count=7

# P8 固定单核对照（只跑 workers=1）
GOMAXPROCS=1 taskset -c 19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling/rules=.*/workers=1$' \
  -benchmem -benchtime=2s -count=7

# P2 TCP 建连/payload/缓冲区场景（串行）
GOMAXPROCS=1 taskset -c 19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkTCPConnect|BenchmarkTCPPayloadSizes|BenchmarkTCPBufferSizes|BenchmarkTCPStackComparison' \
  -benchmem -benchtime=2s -count=5

# P2 并行建连与并发扩展（并行）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkTCPConnect/WarmStackParallel|BenchmarkTCPConcurrentScaling' \
  -benchmem -benchtime=2s -count=7

# 确认 gVisor 对照状态（当前适配器为 stub）
go test ./bench/ -run '^$' -bench BenchmarkTCPStackComparison -benchtime=1x -v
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
| W-15 A/B 测量 | 同一工作树、`GOMAXPROCS=1 taskset -c 19`，`-benchtime=1000x -count=1` 交替 5 轮取中位数 |
| 采样方式 | P1 与 P2 并行/扩展为 `-benchtime=2s -count=7`；P2 串行场景为 `-benchtime=2s -count=5`，表中为中位数 |
| 机器负载 | 运行时空闲负载约 2.2（`/proc/loadavg`），非独占机器 |

说明：`forward.Engine.Ingest` 目前仍是 `ErrNotImplemented`，完整路由/NAT/TUN
管线尚未接通。因此本节基准覆盖的是已经可用的数据面算子：IP 分片重组、
ICMP/UDP 本地处理、TCP 终结层；不包含 TUN 读写、系统调用和真实网卡。
P2 的 TUN e2e（`scripts/e2e-tcp-proxy.sh`）验证真实 TCP 进程路径；P6 的
`scripts/e2e-product.sh` 进一步覆盖 ICMP echo、UDP echo 和 TCP 代理。两者都
不是吞吐基准，数字不计入本节。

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

### 3.1 转发吞吐：规则规模与并发梯度（P8）

`BenchmarkForwardIPv4Scaling` 覆盖当前已实现、可独立测量的 IPv4 转发决策段：
解析 1228B IPv4/UDP 包（20B IP + 8B UDP + 1200B payload）、TTL 减一、重算
IPv4 头校验和，再对只读路由快照做最长前缀查找。规则集分别包含 **1 / 16 /
128 / 1024** 条互不重叠的 `/24`，数据包目的地址固定命中最后一条规则，因此
每次查找都会扫描到规则集末尾，对应 `route.Lookup` 当前线性扫描的最坏位置。
NAT、conntrack、出口队列和 TUN 仍是 stub，不在计时范围内；绝对吞吐只用于
内部回归，不代表整机转发能力。

每轮 7 次、取中位数，`-benchtime=2s`；`workers=N` 子基准内部把
`GOMAXPROCS` 设为 N。下表 20 worker 的 `ns/op` 是所有 worker 的墙钟均值，
吞吐为聚合值。所有场景均为 **0 B/op、0 allocs/op**。

| 规则数 | 1 worker ns/op | 1 worker 吞吐 | 20 worker ns/op | 20 worker 聚合吞吐 | 20 worker 扩展比 |
|---:|---:|---:|---:|---:|---:|
| 1 | 50.3 | 24,429.75 MB/s | 5.7 | 213,688.81 MB/s | 8.75x |
| 16 | 118.4 | 10,370.47 MB/s | 15.3 | 80,416.92 MB/s | 7.75x |
| 128 | 589.9 | 2,081.65 MB/s | 67.6 | 18,167.59 MB/s | 8.73x |
| 1024 | 4,228 | 290.47 MB/s | 569.9 | 2,154.62 MB/s | 7.42x |

并发梯度（聚合吞吐，单位 MB/s）：

| 规则数 | 1 worker | 2 workers | 4 workers | 8 workers | 16 workers | 20 workers |
|---:|---:|---:|---:|---:|---:|---:|
| 1 | 24,429.75 | 50,271.82 | 99,664.86 | 189,924.45 | 235,943.44 | 213,688.81 |
| 16 | 10,370.47 | 20,401.46 | 40,273.92 | 71,068.06 | 78,590.45 | 80,416.92 |
| 128 | 2,081.65 | 4,272.18 | 8,344.44 | 15,332.31 | 16,184.62 | 18,167.59 |
| 1024 | 290.47 | 573.93 | 1,127.78 | 2,188.16 | 2,426.08 | 2,154.62 |

固定单核对照（`GOMAXPROCS=1 taskset -c 19`，只跑 `workers=1`）：

| 规则数 | ns/op | 吞吐 | B/op | allocs/op |
|---:|---:|---:|---:|---:|
| 1 | 86.3 | 14,233.48 MB/s | 0 | 0 |
| 16 | 220.1 | 5,580.09 MB/s | 0 | 0 |
| 128 | 1,141 | 1,075.91 MB/s | 0 | 0 |
| 1024 | 9,091 | 135.08 MB/s | 0 | 0 |

说明：

- 单 worker 从 1 条规则增到 1024 条规则，`ns/op` 增加 **84.1 倍**，吞吐从
  24,429.75 MB/s 降到 290.47 MB/s（**-98.8%**）。1024 条规则时，20 worker
  聚合吞吐（2,154.62 MB/s）只与 1 worker、128 条规则（2,081.65 MB/s）相当，
  说明规则扫描已经吞掉大部分并行收益。
- `internal/route` 的设计目标是“排序切片 + 二分查找”，但当前 `Lookup` 实际
  对快照做**线性扫描**，因此最坏位置随规则数线性增长。本基准把这一行为固化
  下来；下一步可改为前缀二分/基数树或每流路由缓存，再复用同一基准对比。
- 并发梯度在 16 worker 附近达到峰值，20 worker 略有回落；20 worker 扩展比
  只有 **7.4–8.7x**，远低于核数。原因是每个包都要重复扫描同一份随规则数增大
  的路由快照，受共享缓存和内存带宽限制；分配数始终为 0，瓶颈不在 GC。
- 固定单核对照与上面 1 worker 行不完全相同（例如 1024 规则为 9,091 ns 对
  4,228 ns）。两者分别固定 CPU 19 和允许在 0-19 间调度，共享机频率与核心
  选择不同；两组都呈现相同的随规则数线性增长趋势，回归比较时应保持同一
  亲和性和 `GOMAXPROCS`。

## 4. TCP 建连与吞吐场景（P2）

P2 把 TCP 终结层基准拆成建连、payload、缓冲区和并发扩展四组。所有 TCP 场景
仍使用假时钟和内存 sink，不经过 TUN、系统调用或真实网卡。

### 4.1 建连/关闭

| 场景 | 覆盖路径 | ns/op | 建连/秒 | B/op | allocs/op |
|---|---|---:|---:|---:|---:|
| `BenchmarkTCPConnect/ColdStack` | 每次迭代新建 engine 对，握手 + Accept + FIN 关闭 + engine 关闭 | 40,762 | 24,533 | 9,896 | 124 |
| `BenchmarkTCPConnect/WarmStack` | 复用 engine，单线程完成握手 + Accept + FIN 关闭 | 23,104 | 43,283 | 4,200 | 64 |
| `BenchmarkTCPConnect/WarmStackParallel` | 20 个 worker，各自复用 engine，并行握手 + 关闭 | 1,607 | 622,277 | 4,200 | 64 |

说明：

- `ColdStack` 包含建/关 engine、listener 和连接的全部成本，适合观察连接生命周期
  总开销；`WarmStack` 隔离掉 engine 初始化，反映每连接成本。
- `WarmStackParallel` 的 `ns/op` 是 20 个 worker 下的墙钟均值，建连/秒为聚合值；
  相对单线程 `WarmStack` 提升约 **14.4 倍**，说明握手路径本身可并行扩展。
- 每次关闭都走完整 FIN/ACK 并推进假时钟回收 TIME_WAIT，避免流表随迭代增长。
- 建连数字包含测试 harness 的 goroutine、channel、`time.After` 和 `Accept` context
  开销；它们不属于 TCP 栈本身，但在各场景中基本固定，仍适合做相对回归比较。
  绝对握手成本应参考第 5 节 `BenchmarkHandshake` 与后续去掉 harness 的细分基准。

### 4.2 吞吐：payload 大小

单连接、固定单核（`GOMAXPROCS=1 taskset -c 19`），每轮写一个 payload 并读回。
大于拥塞窗口的 payload 通过多次 deliver/read 轮次排空。

| payload | ns/op | 吞吐 | B/op | allocs/op |
|---:|---:|---:|---:|---:|
| 64 B | 1,970 | 32.49 MB/s | 592 | 12 |
| 256 B | 2,318 | 110.45 MB/s | 1,376 | 12 |
| 512 B | 2,688 | 190.47 MB/s | 2,400 | 12 |
| 1,024 B | 3,564 | 287.32 MB/s | 4,512 | 12 |
| 1,460 B (MSS) | 4,338 | 336.55 MB/s | 6,432 | 12 |
| 4,096 B | 11,691 | 350.36 MB/s | 19,384 | 32 |
| 8,192 B | 24,419 | 335.47 MB/s | 54,784 | 58 |
| 65,536 B | 188,772 | 347.17 MB/s | 497,021 | 354 |

说明：64 B 小包只有 32.49 MB/s，但 1,970 ns 已接近每段固定成本；4 KiB 以上
稳定在约 335–350 MB/s。分配随段数线性增长（每段约 6.4 KiB、12 次分配），
说明单连接吞吐主要被每段构包/缓冲分配限制，而不是 payload 拷贝本身。

### 4.3 吞吐：缓冲区大小

固定 8 KiB payload，只改变每连接 `SendBuffer`/`RecvBuffer`：

| 缓冲区 | ns/op | 吞吐 | B/op | allocs/op |
|---:|---:|---:|---:|---:|
| 16 KiB | 24,144 | 339.30 MB/s | 54,920 | 61 |
| 64 KiB | 24,859 | 329.54 MB/s | 54,920 | 61 |
| 256 KiB | 24,246 | 337.87 MB/s | 54,784 | 58 |
| 1 MiB | 24,378 | 336.04 MB/s | 54,784 | 58 |

16 KiB–1 MiB 范围内吞吐差异在噪声内（约 329–339 MB/s）。在当前无 RTT 的
回环基准里，接收/发送缓冲大小不是吞吐杠杆；每段分配和构包成本更值得优化。

### 4.4 并发扩展

每个 worker 拥有独立的 client/server engine 和一条连接。`workers=N` 子基准
把进程 `GOMAXPROCS` 临时设为 N；进程亲和性为 0-19，下表为 7 轮中位数。

| workers | ns/op | 聚合吞吐 | 相对 1 worker | B/op | allocs/op |
|---:|---:|---:|---:|---:|---:|
| 1 | 2,172 | 672.19 MB/s | 1.00x | 6,432 | 12 |
| 2 | 1,384 | 1,054.91 MB/s | 1.57x | 6,432 | 12 |
| 4 | 1,127 | 1,295.47 MB/s | 1.93x | 6,432 | 12 |
| 8 | 1,396 | 1,045.85 MB/s | 1.56x | 6,432 | 12 |
| 16 | 1,756 | 831.44 MB/s | 1.24x | 6,432 | 12 |
| 20 | 2,059 | 709.08 MB/s | 1.05x | 6,432 | 12 |

说明：扩展曲线在 4 个 worker 达到峰值（1,295 MB/s），之后回落；20 个 worker
只剩 1.05x。每个 worker 仍固定 12 次分配/6,432 B/op，说明瓶颈是堆分配、GC
和内存带宽，而不是 CPU 核数不足。另注意 1 worker 子基准的亲和性是 0-19，
与 4.2/4.3 固定 CPU 19 的单核数字不可直接比较。

### 4.5 与 gVisor 对照

`BenchmarkTCPStackComparison` 预留了 native 与 gVisor 的并排入口：

| stack | 状态 | ns/op | 吞吐 | B/op | allocs/op |
|---|---|---|---:|---:|---:|
| native | 已测量（1460B） | 4,475 | 326.26 MB/s | 6,432 | 12 |
| gVisor | **跳过** | — | — | — | — |

`internal/tcpterm/gvisor.New` 当前仍返回 `errs.ErrNotImplemented`，因此
`BenchmarkTCPStackComparison/gvisor` 输出 `SKIP`，没有可用的对照数字。要得到
真实 gVisor 数据，需先实现 adapter（引入并 pin `gvisor.dev/gvisor`、接通
netstack 的 Inject/Sink/listener/dialer），这超出本基准分支范围；本次不编造
gVisor 数字。adapter 落地后可直接复用同一入口补齐该行。

## 5. TCP 终结层历史基准（W-13）

W-15 使用固定单核（`GOMAXPROCS=1 taskset -c 19`）并保持默认 `GOGC` 复测，
以降低调度和 GC 抖动；下表的“W-13 基线”保留原始记录，绝对值受机器负载影响。

| 基准 | 覆盖路径 | W-13 基线 ns/op | W-15 当前 ns/op | 吞吐 | B/op | allocs/op |
|---|---|---:|---:|---:|---:|---:|
| `BenchmarkHandshake` | 完整三次握手 + Accept + 关闭 | 14,374 | 22,218 | — | 9,462 | 107 |
| `BenchmarkTCPDataLoopback` | 已建立连接上 1460B 写→投递→读→ACK | 3,448 | 3,138 | 465.22 MB/s | 1,763 | 6 |
| `BenchmarkBuildTCPPacket` | 出站 IPv4/TCP 段构造与校验和 | 496.6 | 938.6 | 1,555.57 MB/s | 1,616 | 2 |
| `BenchmarkParseSegment` | 入站段解析与校验和验证 | 699.6 | 759.8 | 2,131.83 MB/s | 0 | 0 |
| `BenchmarkTokenBucketAllow` | 新连接准入限流 | 7.198 | 6.783 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | `Stats()` 指标导出 | 5.275 | 5.213 | — | 0 | 0 |

`BenchmarkHandshake`、`BenchmarkBuildTCPPacket` 和 `BenchmarkParseSegment` 本轮没有
代码改动，W-15 当前值与 W-13 基线的差异来自运行环境负载；下节的同条件 A/B 才是
可比较的结论。

### 5.1 W-15 数据面优化前后对比

同一工作树、同一 CPU、`-benchtime=1000x -count=1` 交替运行 5 轮取中位数：

| 基准 | 优化前 ns/op | 优化后 ns/op | ns/op 变化 | B/op 变化 | allocs/op 变化 |
|---|---:|---:|---:|---:|---:|
| `BenchmarkHandshake` | 23,080 | 22,218 | -3.7% | 9,438 → 9,462 | 110 → 107 |
| `BenchmarkTCPDataLoopback` | 5,416 | 3,138 | **-42.1%** | **6,432 → 1,763 (-72.6%)** | **12 → 6 (-50%)** |
| `BenchmarkBuildTCPPacket` | 963.4 | 938.6 | -2.6% | 1,616 → 1,616 | 2 → 2 |
| `BenchmarkParseSegment` | 742.4 | 759.8 | +2.3% | 0 → 0 | 0 → 0 |

吞吐从 **269.55 MB/s 提升到 465.22 MB/s（+72.6%）**，`ns/op` 降低 **42.1%**。
构建和解析基准在误差范围内，说明优化只作用于 TCP 连接热路径。

优化内容：

- 发送段直接引用发送缓冲（`writeOff` 游标），移除每段 1460B 的
  `append` 拷贝；窗口全部确认时复用底层数组。
- 发送缓冲在已确认前缀超过 64 KiB 时压缩，只保留未确认窗口和待发数据，
  避免长连接持续流水时的无界内存增长。
- `outSeg` 通过有界空闲链表复用，`flushOut` 批量取出发送队列，
  减少段描述符分配和每包加锁次数。
- 接收缓冲在完全读空后保留容量复用（上限 64 KiB），避免每轮读写重新分配。

剩余分配瓶颈（`-memprofile`，数据回环）：`buildTCPPacket` 仍占 **97.3%** 的分配
字节和 **64.9%** 的分配对象，`packetQueue.send` 占 **32.5%** 的分配对象。每次
出站仍新建 `pkt.Buffer` 和报文存储；下一步应引入 `pkt.Pool` 或可复用的出站报文
环，而不是继续微调 TCP 状态机。

说明：

- 基准中的 sink 是内存队列，不含 TUN 读写、路由查找、出口队列、系统调用和真实网卡。
- `BenchmarkHandshake` 包含创建/关闭 engine 的成本，因此高于单次握手的纯协议成本。
- 数据回环每轮处理一个 MSS；`SetBytes` 只统计算子载荷，不包含 TCP/IP 头。
- 解析基准零分配；构造基准的 2 次分配来自报文缓冲和 `pkt.Buffer`。

## 6. 优化建议

基于 P1/P2 的实测数字，按收益排序：

1. **统一出站报文池化，并用 per-P 缓存削掉并发扩展的分配热点。**
   TCP 单连接每次往返仍有 12 次分配、6,432 B/op；ICMP Echo 3 次/240 B，
   ICMP 错误 5 次/224 B；UDP 本地投递 2 次/1,344 B；分片重组 10 次/12,056 B。
   TCP 构建和解析本身很快（2,940 MB/s、2,144 MB/s），说明热路径主要成本在
   报文缓冲分配而非协议计算。并发扩展峰值出现在 4 worker（1,295 MB/s），
   20 worker 回落到 709 MB/s（仅 1.05x），且每 worker 的分配数不变，进一步
   指向堆分配/GC/内存带宽。建议把 TUN 出口、ICMP 回复、UDP 发送和 TCP 构段
   统一到有界 `pkt.Pool`，并用 per-P 空闲缓存减少跨 P 争用；之后再按流哈希
   分片连接表、把出口改为每 worker 的 SPSC 队列。

2. **减少小包路径的每段固定成本，优先做同流写合并。**
   64 B payload 只有 32.49 MB/s，但 `ns/op` 已达 1,970 ns；256 B/512 B 也只有
   110/190 MB/s，而 4 KiB 以上稳定在约 335–350 MB/s。小包瓶颈是每段构包、
   校验和、入队和 12 次分配，而不是字节拷贝。建议在 portmap/应用写入侧做
   同流短写聚合，或在 `Write` 前排空已有待发数据、合并到不超过 MSS 的段，
   减少段数和每段固定开销；同时配合建议 1 把每段分配降下来。

3. **重写分片重组的存储与完成判定，去掉逐字节开销。**
   2 片共 1960 B 的分片重组耗时 6,274 ns、12,056 B/op、10 次分配，有效吞吐
   仅 312.42 MB/s；相比之下 1200 B UDP 本地投递是 956.8 ns、1,344 B/op、
   1,254.16 MB/s。主要成本来自每片 payload 的 `append` 拷贝、`present []bool`
   按字节标记/检查以及输出缓冲分配。建议改为：分片直接写入池化的条目缓冲，
   `present` 用 `[]uint64` 位图或已收区间列表，重叠校验只比较冲突区间；输出
   从 `pkt.Pool` 取。目标是把稳定态分配降到 0–2 次，并把重组吞吐提升到与
   UDP 同量级。

## 7. 回归基线策略

1. 以本页表格作为当前基线；PR 修改热路径时应附上前后对比。
2. 单次回归超过 20% 时先排除机器噪声，再用 `-count=7` 复测取中位数。
3. 关注 `allocs/op`：热路径新增分配比 ns/op 波动更值得阻断。
4. 新增基准必须带 `b.ReportAllocs()`；数据面基准尽量使用 `b.SetBytes()`。
5. `bench/` 中的 TCP 基准使用假时钟，不能替代真实 TUN/网卡端到端压测；
   真实 TUN 三路径验收见 [E2E.md](E2E.md)。

### 7.1 自动回归门禁

`bench/gate_test.go`、`internal/tcpterm/native/gate_test.go` 与
`internal/config/gate_test.go` 把 §3/§5 的 P1/W-13 基线以及 P5 配置基线
固化为可执行阈值，`go test` 会直接运行：

```sh
# 三个包的阈值测试一起跑
go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ \
  -run TestPerformanceGate -count=1 -v

# 普通全量测试同样会执行门禁；-short 可跳过
go test ./... -count=1
go test -short ./...
```

判定规则：

| 指标 | 预算 | 说明 |
|---|---|---|
| `allocs/op` | P1/W-13 基线 × 1.25（向上取整） | 确定性指标，主要阻断线 |
| `B/op` | P1/W-13 基线 × 1.5 | 分配字节明显增长即失败 |
| `ns/op` | P1/W-13 基线 × 4–10 × `FWDSTACK_PERF_SCALE` | 共享开发机噪声大；慢机可用缩放变量显式放宽，详见 §9 |

- `bench/` 与 `native` 门禁固定使用 P1/W-13 基线，`internal/config` 门禁使用
  P5 基线；都不随 P2 场景基准或主机噪声漂移。
- `FWDSTACK_PERF_SCALE` 默认 1.0，只放大 `ns/op` 预算；`B/op` 与 `allocs/op`
  保持确定性预算，不随机器缩放。
- 门禁默认把 `-benchtime` 缩短到 `300ms`；显式传入 `-benchtime=2s` 会覆盖，
  用于复测真实数字。
- `-short` 与 `-race` 下自动跳过门禁（`-race` 会放大耗时和分配，不能作为
  性能基线）。
- `TCPConcurrentThroughput` 的 ns/op 依赖 `GOMAXPROCS`，门禁只检查分配。
- 阈值不是性能目标，而是“明显劣化即失败”的护栏；优化后的数字仍应更新本页表格。

### 7.2 P5 配置基线

P5 引入 YAML 加载、默认值合并和聚合校验后，P6 增加
`internal/config/bench_test.go` 与 `internal/config/gate_test.go`。配置不在
报文热路径上，但启动解析失败和校验回退会影响部署体验，因此纳入门禁。

测量方式（单核、7 轮）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/config/ -run '^$' \
  -bench . -benchmem -benchtime=2s -count=7
```

| 基准 | 覆盖路径 | P5 基线 ns/op | 吞吐 | B/op | allocs/op |
|---|---|---:|---:|---:|---:|
| `BenchmarkParse` | 2 接口 + 路由 + NAT + TCP + 2 端口映射的完整 YAML 解析、默认值与校验 | 170,941 | 7.98 MB/s | 52,829 | 1,077 |
| `BenchmarkValidate` | 已解析配置的完整语义校验 | 3,509 | — | 576 | 31 |

门禁预算：

| 指标 | Parse | Validate |
|---|---|---|
| `ns/op` | 基线 × 3 | 基线 × 4 |
| `B/op` | 基线 × 1.5 | 基线 × 1.5 |
| `allocs/op` | 基线 × 1.25（向上取整） | 基线 × 1.25（向上取整） |

ns/op 预算比数据面更宽，因为配置解析只发生在启动/控制面，且共享开发机抖动
明显；`allocs/op` 和 `B/op` 是主要阻断线。

## 8. 后续基准计划

- 接入 `pkt.Pool` 出站路径后，复测 TCP/ICMP/UDP 的 B/op 与 allocs/op。
- 补齐“同一引擎多连接并发”基准，量化流表锁和 `sync.Pool` 竞争。
- 实现 `forward.Engine.Ingest` 后增加端到端回环基准，覆盖路由、NAT、队列和
  `tunio`。
- 增加 SACK/乱序恢复、分片超时和丢包场景基准，覆盖异常路径而不只是稳态吞吐。
- 实现 `internal/tcpterm/gvisor` adapter 后，补齐 `BenchmarkTCPStackComparison/gvisor`
  的真实数字（握手、1460B 吞吐、并发扩展）。
- 把 `route.Lookup` 从线性扫描改为前缀二分/基数树或每流缓存后，复用
  `BenchmarkForwardIPv4Scaling` 对比 1/16/128/1024 条规则与 1–20 worker 的收益。

## 9. 慢机预算校准（P12）

P12 之前三个 `TestPerformanceGate` 直接比较固定 ns/op 绝对预算。门禁在共享或较慢
的机器上会误报：例如 `TokenBucketAllow` 的参考基线是 7.198 ns/op、×10 = 71.98，
慢机实测 72 ns/op 就恰好越过边界，而分配数完全没有变化。

P12 起，ns/op 预算改为“参考基线 × 系数 × 本机缩放”的相对预算：

```text
effective_ns = baseNS × nsFactor × FWDSTACK_PERF_SCALE
```

- `FWDSTACK_PERF_SCALE` 默认 1.0；未设置时与历史门禁完全一致。
- 慢机按“本机实测 / 参考基线”的比例设置，例如 2.0 表示约 2 倍慢机；
  优化后更快的机器可设小于 1.0 主动收紧。
- 只缩放时间预算；`B/op` 与 `allocs/op` 是确定性指标，始终按参考基线
  × 1.5 / × 1.25 判定。
- 非法值（非数字、0、负数、NaN、Inf）直接失败并提示变量名，避免静默放水。
- `-short` 与 `-race` 仍自动跳过门禁。

### 9.1 本机实测（2026-12-12，P12）

环境与 §2 相同：i7-12700、20 vCPU、Linux amd64、go1.23.1。命令：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/tcpterm/native/ -run '^$' \
  -bench 'BenchmarkHandshake|BenchmarkTCPDataLoopback|BenchmarkBuildTCPPacket|BenchmarkParseSegment|BenchmarkTokenBucketAllow|BenchmarkStatsSnapshot' \
  -benchmem -benchtime=1s -count=3

GOMAXPROCS=1 taskset -c 19 go test ./internal/config/ -run '^$' \
  -bench 'BenchmarkParse|BenchmarkValidate' -benchmem -benchtime=1s -count=3

GOMAXPROCS=1 taskset -c 19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections' \
  -benchmem -benchtime=1s -count=3
```

表中取 3 轮中位数；“本机/基线”是实测 ns/op ÷ 门禁参考 ns/op。
默认 `FWDSTACK_PERF_SCALE=1.0` 时全部通过。

| 门禁用例 | 参考 ns/op | 本机实测 ns/op | 本机/基线 | 默认预算 ns/op | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| Handshake | 14,374 | 30,940 | 2.15× | 114,992（×8） | 9,304 | 107 |
| TCPDataLoopback | 3,448 | 3,522 | 1.02× | 17,240（×5） | 1,760 | 6 |
| BuildTCPPacket | 496.6 | 1,292 | 2.60× | 2,979.6（×6） | 1,616 | 2 |
| ParseSegment | 699.6 | 701.2 | 1.00× | 2,798.4（×4） | 0 | 0 |
| TokenBucketAllow | 7.198 | 3.654 | 0.51× | 71.98（×10） | 0 | 0 |
| StatsSnapshot | 5.275 | 4.854 | 0.92× | 52.75（×10） | 0 | 0 |
| Parse（config） | 170,941 | 339,060 | 1.98× | 512,823（×3） | 52,829 | 1,077 |
| Validate（config） | 3,509 | 6,874 | 1.96× | 14,036（×4） | 576 | 31 |
| IPv4Reassembly | 6,274 | 12,816 | 2.04× | 25,096（×4） | 12,056 | 10 |
| ICMPEchoIPv4 | 263.0 | 510.6 | 1.94× | 1,578（×6） | 240 | 3 |
| ICMPErrorIPv4 | 339.2 | 305.3 | 0.90× | 2,035.2（×6） | 224 | 5 |
| UDPLocalDeliverIPv4 | 956.8 | 959.7 | 1.00× | 3,827.2（×4） | 1,344 | 2 |
| TCPThroughput | 4,041 | 3,471 | 0.86× | 16,164（×4） | 1,760 | 6 |
| TCPManyConnections | 6,056 | 3,794 | 0.63× | 24,224（×4） | 1,761 | 6 |

读法：

- 本机在 Handshake、Config Parse/Validate、IPv4Reassembly 上比 P1/P5 基线慢约
  2 倍，但固定系数（×3–×8）仍有充足余量；这些正是慢机上最容易误报的用例。
- `TokenBucketAllow` 的参考基线偏乐观（7.198 ns/op，本机 3.654），×10 的默认预算
  在更慢的机器上会贴边；P12 让这类机器显式声明比例，而不是修改参考基线。
- 实测 `B/op` / `allocs/op` 与 §3/§5 表格不同，因为那里记录的是 P1/W-13 优化前的
  数字；门禁的分配预算同样基于参考基线，所以分配路径没有放松。
- 并发用例 `TCPConcurrentThroughput` 的 ns/op 依赖 `GOMAXPROCS`，门禁不使用计时
  预算，只检查分配。

### 9.2 在慢机上运行

```sh
# 例如本机约为参考机速度的 1/2.5
FWDSTACK_PERF_SCALE=2.5 go test ./... -count=1

# 只跑三个门禁包
FWDSTACK_PERF_SCALE=2.5 go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ \
  -run TestPerformanceGate -count=1 -v
```

计算本机比例的最简单方式：用 §9.1 的三条命令看自己机器的 ns/op，除以表中
“参考 ns/op”，取需要放大的最大值写入 `FWDSTACK_PERF_SCALE`。默认值 1.0 表示
“与记录基线相当”，因此本机无缩放也必须通过。

仓库 CI 的 `test` 步骤对共享 GitHub runner 设置 `FWDSTACK_PERF_SCALE=2`，只放宽时间
预算；`B/op` 与 `allocs/op` 仍按固定预算判定，数据面分配回归不会被掩盖。

## 10. 相关报告与入口

- [README.md](README.md)：文档总索引、快速开始与复跑约定。
- [E2E.md](E2E.md) + [e2e-baseline.json](e2e-baseline.json)：真实 TUN
  ICMP/UDP/TCP 三路径验收与仓库内参考基线。
- [CHAOS.md](CHAOS.md)：P7 确定性故障演练、降级路径和 staging 注入步骤。
- [GA-CHECKLIST.md](GA-CHECKLIST.md)：发布前必须复跑的门禁、证据命令与签收表。

## 11. 跨平台适配层契约测试（P13）

P13 为 W-40 合入的 Windows Wintun 与 Android VpnService 适配层补充契约测试。
本轮只固定平台适配语义，没有修改数据面热路径，也没有新增 `Benchmark*` 或
性能采样，因此 §3、§5、§9 的基准数字、§7 的自动门禁预算和
`docs/e2e-baseline.json` 的真实 TUN 基线全部**维持不变**，无需重跑或改写表格。

新增契约入口：

```sh
# Wintun 包边界、ring 容量、MTU/名称边界（全平台可执行）
go test ./internal/wintun -run TestContract -count=1 -v

# Android VpnService fd 重建、过短缓冲与大小包边界（linux/android）
go test ./internal/tunio/tundev -run TestContractAndroid -count=1 -v

# Windows 选项拒绝与 FromFD 显式不支持（Windows 原生执行）
go test ./internal/tunio -run TestContractWindows -count=1 -v

# 交叉编译检查（含 Android 测试二进制编译）
./scripts/cross-check.sh
```

这些用例覆盖：单包/整包边界与 65535 字节上限、Wintun ring 容量与
128 字节适配器名称边界、Android 换 fd 后 Device/名称/MTU/事件通道保持不变、
旧 fd 关闭、超长包返回 `io.ErrShortBuffer` 且不破坏后续读取，以及 Windows
在加载 `wintun.dll` 前拒绝 `MultiQueue`/`VnetHdr`/非法 MTU/过长名称。
它们不参与吞吐比较，也不放宽任何现有性能门禁。

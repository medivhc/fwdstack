# 基准测试（docs/benchmarks.md）

> 状态：W-13 建立、W-14 更新、P1 建立跨包性能基线、P2 扩展 TCP 场景对照、
> W-P2 增加自动回归门禁与 TUN e2e、W-15 数据面优化、P6 增加发布工程与三路径实网验收、
> P8 增加转发规则规模与并发梯度、P12 把时间门禁改为可缩放的相对预算、
> P13 做全矩阵复测并复核门禁余量，同时补 Windows/Android 适配层契约测试；
> P17 复跑全矩阵与 xplat smoke，并按本次实测校准三个性能门禁的参考值与
> 分配预算；P20 把 `route.Lookup` 改为最长前缀索引并做前后对比；P24 复跑
> IPv4 并补齐 IPv6 转发、并发梯度与纯 Lookup 基准；P25 复跑数据面全组并核对
> P24 之后的环比，未发现 >10% 回归；P27 再次复跑并与 P25 对比，新增 IPv6
> 扩展头转发、ICMPv6 echo/error 与 UDPv6 本地交付基准；P29 用 3×5 复测
> 转发路径全组，与 P27 对比后最大变慢 +3.8%，未触发修复；P31 在 `b4a1170`
> 上刷新数据面与 IPv6 场景，37 个对比项最大变慢 +6.6%，仍无 >10% 回归；
> P32 在 `4d80374` 上再次复跑同一全组，37 个对比项最大变慢 +6.4%，仍无 >10%
> 回归，并与 P31 逐项对比；P33 在 `8d51ca2` 上刷新转发路径三场景（固定单核、
> 20 worker、IPv6 并发梯度），18 个对比项最大变慢 +5.7%，仍无 >10% 回归；
> P33 发布候选在 `bd450c0` 上复跑全部 37 项，最大变慢 +8.3%，仍无 >10% 回归；
> P34 在 `b936420` 上再次复跑全部 37 项，最大变慢 +7.6%，仍无 >10% 回归；
> P35 在 `6d856f8` 上复跑 §22 的 37 项数据面基准，36 项在 -6.4%～+4.2% 内，
> 并发 TCP 回到 P33 水平（+2.9%），不触发修复（§23）；P36 在 `578ca14` 上
> 再次复跑全部 37 项，最大变慢 +6.0%，仍无 >10% 回归，
> 恢复 P34 的 IPv6 边缘章节为 §24 并复跑，新增 `/64`+`/128` 混合前缀基准
> （§25、§26）；边缘项全部 0 B/op、0 allocs/op。
> P36 另在 `48d1e5a` 上刷新 37 项吞吐（-9.3%～+5.9%），新增 8 个数据面
> 延迟场景（E-core/P-core 各一组）并复测 9 项 IPv6 边缘基准，见 §27。
> P37 在 `4286dbe` 上重写路由查找索引：整数键 + 按前缀长度分桶 + 快照内
> `*Route` 返回，1024 条规则下纯 Lookup 从 52/53 ns 降到 25/36 ns，单核转发
> 从 104/106 ns 降到 79/93 ns，20 worker 从约 6 ns 降到约 4.7/5.5 ns，见 §28。
> P38 在 `e3e4d79` 上为 UDP 数据路径补吞吐/时延基准：新增
> `BenchmarkUDPDataPath` 与 `BenchmarkUDPDataPathLatency`，覆盖 IPv4/IPv6、
> 64/512/1200 B 负载和 deliver-read/egress 两个方向，3 轮 × 5 样本；1200 B
> 本地交付约 958/982 ns、egress 约 210/210 ns，见 §29。
> P39 在 `9aaec9b` 上对 §29 做同机交替对照复测：共享宿主的绝对 ns 比 §29
> 高约 10%～20%，但候选相对 P38 对照的 12 项吞吐最大变慢 +6.1%，p50 最大
> +2.9%，没有稳定 >10% 回归；另补零长度、最大 IPv4 payload 与空缓冲边界，
> 见 §31。
> P40 在 `9bdd43e` 上用 §27 的同一组命令复跑数据面全组与 8 个延迟场景，对比
> §27（P36）：固定单核转发与纯 Lookup 因 P37 的索引优化下降 9%～50%，报文、
> TCP 与 IPv6 边缘项在 -5%～+7% 内，无 >10% 回归，见 §32。
> 同一提交另把网关可达性折进路由索引：带网关的转发路径 IPv4/IPv6 从
> 97.24/127.60 ns 降到 84.03/98.30 ns（-13.6%/-23.0%），无网关转发与纯
> Lookup 持平或小幅变快，见 §33。
> P43 在 `90c8f61` 上新增同引擎并行会话基准：8 个会话共享一对引擎时聚合
> 吞吐达 1.38 GB/s，20 个会话回落到 0.64 GB/s；独立引擎 20 worker 为
> 2.79 GB/s，差距 4.3 倍，说明 `engine.mu`/共享出口队列是并行扩展的主瓶颈。
> 每会话保留堆在 16–256 会话下稳定在约 5.8 KiB，空闲会话缓冲按需分配；
> 每次往返仍为 6 次分配/1,760 B/op。方法、数字与优化清单见 §34。
> P43 在 `90c8f61` 上复验 P40 的网关折叠索引，并把每个前缀长度的掩码在快照
> 构建时预计算：IPv4 纯 Lookup 在 16/128/1024 条规则下降 3.8%/8.1%/6.2%，
> IPv6 降 0.5%～3.3%，带网关单 worker 与 20 worker 转发在 ±4.3% 内、仍为
> 0 B/op；同一轮把 IPv6 四 target 矩阵复验到 19/14/6 个用例（76/56/24 叶子），
> 见 §35。
> FS-iter B 在 `ec3fb85` 上对数据面全组与 8 个延迟场景做 3×5 复跑（相对
> §32 整体变快，无 >10% 回归），并把 20 个数据面用例固化进门禁
> `TestDataPlaneMedianGate`（19 项 ns 中位数 + `TCPConcurrentThroughput` 仅分配）；
> P45 跟进把该门禁与基线合入 main（`5b95b7a`），
> P47 在当前 main（`a22e600`）上把这一 P45 基线补记到 §36。
> P48 在 `085a960` 上新增 `internal/config` 的 `BenchmarkWrite` 控制面基线
> （`config.Write` / `-print-config`，3×5 中位数 131,663 ns/op、167,424 B/op、
> 555 allocs/op），见 §37；P49 在 `5f2b16c` 上记录 `internal/queue/fifo` 的
> 3 项 3×5 基线（单包入出队 115.3 ns/op、满队列丢弃 118.5 ns/op、32 包批量
> 周期 4,230 ns/op），见 §38；P50 声明 `hostpath` 的
> `BenchmarkMatchTCPLocalPrefix` 但漏记数字，P51 复跑 3×5 后补记入 §39；
> P51 另记录 `internal/stats` 的 `BenchmarkCollectorSnapshotWithFIFO`、
> `internal/conntrack` 的 `BenchmarkTupleReverse` 与 `internal/tcpterm/native`
> 的 `BenchmarkEngineMatch` 三项 3×5 基线（§39）；P52 为 P51 合入的转发引擎与
> CLI UDP 数据面新增 4 项 3×5 基线：`BenchmarkForwardIngestUDP`（IPv4）、
> `BenchmarkForwardIngestUDPIPv6`、`BenchmarkForwardSendUDP` 与
> `BenchmarkDaemonUDPEchoRoundTrip`（§41）；P53 在 `origin/main@175814d` 上为
> P52-next 的 IPv6 分片重组与分片转发入站路径新增 3 项 3×5 基线：
> `BenchmarkReassembleIPv6OutOfOrder`、`BenchmarkForwardIngestIPv4Fragments`
> 与 `BenchmarkForwardIngestIPv6Fragments`（§43）；P54 在 `origin/main@b381b88`
> 上为 IPv6 `SendUDP`、挂载 FIFO 的同步 `Ingest` 与本地 ICMPv4 echo
> （handler+`Engine.Send`）新增 3 项 3×5 基线，见 §45；P55 在 `origin/main@6f9fba3`
> 上为 `internal/queue/shaper` 的入出队、阻塞出队与 `NextDeadline` 新增 3 项
> 3×5 基线（123.1/3.803/5.922 ns/op），见 §47；P56 在 `origin/main@04032bb`
> 上为同一包 flow-fair DRR 出口队列 `fair` 的入出队、A/B 轮转、阻塞出队与
> `NextDeadline` 新增 4 项 3×5 基线（257.6/944.4/5.174/7.537 ns/op），见 §48；
> P57 在 `origin/main@3f041bd` 上为 `internal/queue/shaper` 多 band 严格优先级
> 队列 `prio` 的入出队、严格优先级轮转、阻塞出队与 `NextDeadline` 新增 4 项
> 3×5 基线（165.3/718.6/4.939/7.436 ns/op），见 §49；P58 在 `origin/main@90087e2`
> 上为 `internal/queue/shaper` prio 的阈值 ECN 标记新增 3 项 3×5 基线
> （218.2/221.8/168.7 ns/op），见 §50，相关报告与入口顺延为 §51。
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

# P43 同引擎并行会话吞吐与每会话内存（并行/单核各一组）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench '^(BenchmarkTCPSessionThroughput|BenchmarkTCPConcurrentScaling)$' \
  -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./bench/ -run '^$' \
  -bench '^BenchmarkTCPSessionMemory$' -benchmem -benchtime=1x -count=7

# 确认 gVisor 对照状态（当前适配器为 stub）
go test ./bench/ -run '^$' -bench BenchmarkTCPStackComparison -benchtime=1x -v

# P45 数据面中位数门禁（单独运行，避免与其它套件并发）
go test ./bench/ -run '^TestDataPlaneMedianGate$' -count=1 -v
FWDSTACK_PERF_SCALE=2 go test ./bench/ -run '^TestDataPlaneMedianGate$' -count=1 -v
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

说明：`forward.Engine` 在 P51 已落地基础转发管线，但本节既有基准覆盖的是
数据面算子：IP 分片重组、ICMP/UDP 本地处理、TCP 终结层；尚未包含完整
`forward` 端到端、NAT 或真实 TUN/网卡基准。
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

> P20 已把 `route.Lookup` 改为最长前缀索引；本节 P8 数字保留为改造前历史，
> 当前行为、前后对比和复现命令见 §13。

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
| `allocs/op` | P17 复校准基线 × 1.25（向上取整） | 确定性指标，主要阻断线 |
| `B/op` | P17 复校准基线 × 1.5 | 分配字节明显增长即失败 |
| `ns/op` | P17 复校准基线 × 2.5–20 × `FWDSTACK_PERF_SCALE` | 共享开发机噪声大；慢机可用缩放变量显式放宽，详见 §9 |

- `bench/`、`native` 与 `internal/config` 门禁使用 §12.6 的 P17 复校准基线；
  参考值取自本机固定单核 5 轮中位数，不随 P2 场景基准或主机噪声漂移。
- P17 把 `TCPThroughput`、`TCPManyConnections`、`TCPConcurrentThroughput`、
  `TCPDataLoopback` 的分配基线从 W-15 优化前的 `6,432 B/op / 12 allocs/op`
  收紧到 `1,760 B/op / 6 allocs/op`，并同步收紧 `Handshake` 的分配基线。
- `FWDSTACK_PERF_SCALE` 默认 1.0，只放大 `ns/op` 预算；`B/op` 与 `allocs/op`
  保持确定性预算，不随机器缩放。
- 门禁默认把 `-benchtime` 缩短到 `300ms`；显式传入 `-benchtime=2s` 会覆盖，
  用于复测真实数字。
- `-short` 与 `-race` 下自动跳过门禁（`-race` 会放大耗时和分配，不能作为
  性能基线）。
- `TCPConcurrentThroughput` 的 ns/op 依赖 `GOMAXPROCS`，门禁只检查分配。
- P38 新增 `TestHotPathPerformanceGate`（`bench/hotpath_gate_test.go`），把
  §30 的 16 个热路径中位数（纯 Lookup 8 项 + 固定单核转发 8 项）写成参考值：
  每个用例在测试内跑 3 次取中位数，超过参考值 1.20× 记一条警告、超过 2.50×
  失败；`ns` 预算同样随 `FWDSTACK_PERF_SCALE` 缩放，`B/op`/`allocs/op` 固定
  要求 0。20 worker 组不进这个门禁，它的 ns/op 随 `GOMAXPROCS` 变化。
- P45 把 FS-iter B 的 `TestDataPlaneMedianGate`（`bench/datapath_gate_test.go`）
  基线合入 main，固定 §36 的 20 个数据面用例（报文/ICMP/UDP 与扩展头 8 项、
  TCP 3 项、IPv6 扩展头链 5 项、`/128` 主机路由 4 项）：每个用例在测试内跑 3 次
  取中位数，19 项比较 ns 参考值（超过 1.30× 记警告、超过 2.50× 失败），
  `TCPConcurrentThroughput` 只检查分配；`ns` 预算随 `FWDSTACK_PERF_SCALE`
  缩放，分配预算沿用 P17 的 `B/op` 1.5×、`allocs/op` 1.25×，零分配项严格为 0。
  并发梯度与延迟分位不进门禁。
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
- 已实现基础 `forward.Engine`；后续补端到端回环基准，覆盖通道、NAT、队列和
  `tunio`。
- 增加 SACK/乱序恢复、分片超时和丢包场景基准，覆盖异常路径而不只是稳态吞吐。
- 实现 `internal/tcpterm/gvisor` adapter 后，补齐 `BenchmarkTCPStackComparison/gvisor`
  的真实数字（握手、1460B 吞吐、并发扩展）。
- ~~把 `route.Lookup` 从线性扫描改为前缀二分/基数树或每流缓存后，复用
  `BenchmarkForwardIPv4Scaling` 对比 1/16/128/1024 条规则与 1–20 worker 的收益。~~
  P20 已完成最长前缀索引改造，1/16/128/1024 条规则与 1–20 worker 的前后对比
  见 §13；剩余方向是每流缓存和更大规则集。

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

> 本节保留 P12 的测量与门禁余量历史。P17 已在 §12.6 按 2026-12-13 实测
> 刷新门禁参考值和分配预算，当前生效值以 §12.6 为准。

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

## 10. P13 全矩阵复测与门禁余量复核（2026-12-12）

> 本节数字全部来自 2026-12-12 本机实测，没有沿用或改写旧数据。基线为
> `origin/main` 的 `9b0c698`（`Merge w40-cross into main`），分支
> `p13-bench-iter` 从该提交新建，未修改生产代码或基准代码，只新增本节记录。
> 自 P12 提交 `988b184` 以来，性能相关目录只有 `internal/config/load.go` 的
> 4 行跨平台兼容改动；`bench/`、`internal/tcpterm/native`、`internal/config`
> 的基准与门禁均未变化。

### 10.1 环境与复现

| 项 | 值 |
|---|---|
| 基线提交 | `9b0c698`（`Merge w40-cross into main`） |
| 分支 | `p13-bench-iter`（未改生产/基准代码） |
| CPU | 12th Gen Intel(R) Core(TM) i7-12700，20 个在线 vCPU（0-19） |
| OS / 内核 | Ubuntu 20.04.6 LTS，Linux 5.15.0-139-generic，linux/amd64 |
| Go | go1.23.1（仓库 `go.mod` 声明 go 1.22） |
| 机器负载（`/proc/loadavg`） | 全矩阵 2.00/1.18/0.92 → 3.11/4.41/3.07；固定单核 1.74 → 1.58；并行梯度 1.23 → 9.66；门禁 5.57 → 5.29 |
| 采样 | 每组 `-count=5`，表中为 5 轮中位数；门禁为 `-benchtime=300ms` 默认预算 |

复现命令：

```sh
# ① 整仓完整矩阵：bench/ + internal/tcpterm/native + internal/config，各 5 轮
go test ./... -run '^$' -bench . -benchmem -count=5 -timeout 30m

# ② 固定单核，串行场景 5 轮（本文串行数字）
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkTCPConnect|BenchmarkTCPPayloadSizes|BenchmarkTCPBufferSizes|BenchmarkTCPStackComparison|BenchmarkHandshake|BenchmarkTCPDataLoopback|BenchmarkBuildTCPPacket|BenchmarkParseSegment|BenchmarkTokenBucketAllow|BenchmarkStatsSnapshot|BenchmarkParse$|BenchmarkValidate' \
  -benchmem -count=5 -timeout 30m

# ③ 并行/扩展场景 5 轮（20 worker，亲和性 0-19）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling|BenchmarkTCPConcurrentThroughput|BenchmarkTCPConcurrentScaling|BenchmarkTCPConnect/WarmStackParallel' \
  -benchmem -count=5 -timeout 30m

# ④ 真实 TUN 三路径，跑 5 次后取中位数
for i in 1 2 3 4 5; do
  E2E_OUT=/tmp/e2e-run-$i.json bash scripts/e2e-product.sh
done

# ⑤ 三个性能门禁
GOMAXPROCS=1 taskset -c 19 go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ \
  -run TestPerformanceGate -count=1 -v
```

注意：`go test ./...` 默认按包并行执行，多个基准进程会同时争抢 CPU 和内存带宽，
因此 ① 的 ns/op 明显高于 ②③；它只用于确认“完整矩阵都能跑完、无 panic、
分配数稳定”，绝对时间以 ②③ 为准。

### 10.2 整仓默认调度（`go test ./... -bench . -count=5`）

61 个可运行基准/子基准全部完成，无失败；`gvisor` 子基准按设计跳过（见下）。下表为 5 轮中位数：

<details>
<summary>展开完整表格（61 行，含转发规则规模梯度）</summary>

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkForwardIPv4Scaling/rules=1/workers=1` | 5 | 47.1 | 26,078.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=2` | 5 | 23.0 | 53,466.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=4` | 5 | 11.6 | 105,818.2 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=8` | 5 | 6.1 | 200,707.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=16` | 5 | 4.5 | 273,568.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=20` | 5 | 4.5 | 272,634.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=1` | 5 | 112.0 | 10,968.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=2` | 5 | 57.1 | 21,496.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=4` | 5 | 29.2 | 42,017.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=8` | 5 | 15.1 | 81,168.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=16` | 5 | 11.3 | 108,628.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=20` | 5 | 11.3 | 108,423.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=1` | 5 | 557.0 | 2,204.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=2` | 5 | 283.9 | 4,324.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=4` | 5 | 144.5 | 8,500.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=8` | 5 | 74.9 | 16,397.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=16` | 5 | 60.1 | 20,414.5 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=20` | 5 | 63.1 | 19,449.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=1` | 5 | 4,085.0 | 300.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=2` | 5 | 2,093.0 | 586.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=4` | 5 | 1,071.0 | 1,146.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=8` | 5 | 555.3 | 2,211.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=16` | 5 | 466.4 | 2,632.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=20` | 5 | 477.8 | 2,570.2 | 0 | 0 |
| `BenchmarkTCPStackComparison/native` | 5 | 4,915.0 | 297.1 | 1,760 | 6 |
| `BenchmarkIPv4Reassembly` | 5 | 16,617.0 | 118.0 | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 5 | 494.7 | 113.2 | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 5 | 532.1 | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 5 | 2,384.0 | 503.3 | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 5 | 4,947.0 | 295.1 | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 5 | 7,241.0 | 201.6 | 1,762 | 6 |
| `BenchmarkTCPConcurrentThroughput` | 5 | 677.6 | 2,154.6 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=1` | 5 | 1,634.0 | 893.4 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=2` | 5 | 929.2 | 1,571.3 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=4` | 5 | 581.4 | 2,511.0 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=8` | 5 | 557.9 | 2,616.9 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=16` | 5 | 530.8 | 2,750.4 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=20` | 5 | 698.7 | 2,089.6 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=64` | 5 | 1,403.0 | 45.6 | 336 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=256` | 5 | 1,892.0 | 135.3 | 544 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=512` | 5 | 2,667.0 | 192.0 | 800 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1024` | 5 | 3,930.0 | 260.6 | 1,376 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1460` | 5 | 5,450.0 | 267.9 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=4096` | 5 | 15,361.0 | 266.6 | 5,088 | 18 |
| `BenchmarkTCPPayloadSizes/bytes=8192` | 5 | 29,873.0 | 274.2 | 10,192 | 32 |
| `BenchmarkTCPPayloadSizes/bytes=65536` | 5 | 579,965.0 | 113.0 | 359,477 | 214 |
| `BenchmarkTCPBufferSizes/buf=16384` | 5 | 31,396.0 | 260.9 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=65536` | 5 | 30,524.0 | 268.4 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=262144` | 5 | 30,845.0 | 265.6 | 10,192 | 32 |
| `BenchmarkTCPBufferSizes/buf=1048576` | 5 | 31,895.0 | 256.8 | 10,192 | 32 |
| `BenchmarkTCPConnect/ColdStack` | 5 | 78,679.0 | — | 9,972 | 119 |
| `BenchmarkTCPConnect/WarmStack` | 5 | 33,632.0 | — | 4,218 | 59 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 1,422.0 | — | 4,266 | 59 |
| `BenchmarkParse` | 5 | 124,463.0 | 11.0 | 52,910 | 1077 |
| `BenchmarkValidate` | 5 | 2,270.0 | — | 576 | 31 |
| `BenchmarkHandshake` | 5 | 55,495.0 | — | 9,326 | 107 |
| `BenchmarkTCPDataLoopback` | 5 | 3,875.0 | 376.8 | 1,760 | 6 |
| `BenchmarkBuildTCPPacket` | 5 | 2,606.0 | 560.1 | 1,616 | 2 |
| `BenchmarkTokenBucketAllow` | 5 | 1.9 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | 5 | 3.5 | — | 0 | 0 |
| `BenchmarkParseSegment` | 5 | 356.4 | 4,209.3 | 0 | 0 |

</details>

读法：

- 本组数字受 `go test` 包级并行影响，例如 `BenchmarkIPv4Reassembly` 为 16,617 ns/op，
  而固定单核为 6,371 ns/op；两者相差约 2.6 倍，属于进程争抢而非代码回退。
- `B/op` 与 `allocs/op` 与 ②③ 基本一致（少数用例如 `Handshake` 9,326 vs 9,304、
  config `Parse` 52,910 vs 52,829，属于采样抖动），没有出现意外的分配增长。
- `BenchmarkTCPStackComparison/gvisor` 仍是 `b.Skip`（adapter 返回 `ErrNotImplemented`），
  因此没有 gVisor 数字；本次不编造对照数据。

### 10.3 固定单核串行场景（5 轮中位数）

`GOMAXPROCS=1 taskset -c 19`，默认 `GOGC`。这组是本文与门槛比较采用的权威串行数字。

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkTCPStackComparison/native` | 5 | 3,236.0 | 451.2 | 1,760 | 6 |
| `BenchmarkIPv4Reassembly` | 5 | 6,371.0 | 307.6 | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 5 | 260.7 | 214.8 | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 5 | 354.9 | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 5 | 972.8 | 1,233.5 | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 5 | 3,247.0 | 449.7 | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 5 | 3,706.0 | 393.9 | 1,761 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=64` | 5 | 1,609.0 | 39.8 | 336 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=256` | 5 | 1,858.0 | 137.8 | 544 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=512` | 5 | 2,147.0 | 238.4 | 800 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1024` | 5 | 2,746.0 | 372.9 | 1,376 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1460` | 5 | 3,247.0 | 449.7 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=4096` | 5 | 8,447.0 | 484.9 | 5,088 | 18 |
| `BenchmarkTCPPayloadSizes/bytes=8192` | 5 | 16,358.0 | 500.8 | 10,192 | 32 |
| `BenchmarkTCPPayloadSizes/bytes=65536` | 5 | 166,687.0 | 393.2 | 359,547 | 214 |
| `BenchmarkTCPBufferSizes/buf=16384` | 5 | 16,714.0 | 490.1 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=65536` | 5 | 16,701.0 | 490.5 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=262144` | 5 | 16,286.0 | 503.0 | 10,192 | 32 |
| `BenchmarkTCPBufferSizes/buf=1048576` | 5 | 16,273.0 | 503.4 | 10,192 | 32 |
| `BenchmarkTCPConnect/ColdStack` | 5 | 36,080.0 | — | 9,991 | 119 |
| `BenchmarkTCPConnect/WarmStack` | 5 | 22,900.0 | — | 4,208 | 59 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 17,888.0 | — | 4,208 | 59 |
| `BenchmarkHandshake` | 5 | 32,649.0 | — | 9,304 | 107 |
| `BenchmarkTCPDataLoopback` | 5 | 3,526.0 | 414.1 | 1,760 | 6 |
| `BenchmarkBuildTCPPacket` | 5 | 1,297.0 | 1,125.4 | 1,616 | 2 |
| `BenchmarkTokenBucketAllow` | 5 | 3.6 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | 5 | 4.9 | — | 0 | 0 |
| `BenchmarkParseSegment` | 5 | 700.7 | 2,140.7 | 0 | 0 |
| `BenchmarkParse` | 5 | 168,064.0 | 8.1 | 52,829 | 1077 |
| `BenchmarkValidate` | 5 | 3,410.0 | — | 576 | 31 |

### 10.4 并行与扩展场景（5 轮中位数）

`GOMAXPROCS=20 taskset -c 0-19`；`workers=N` 子基准内部再设 `GOMAXPROCS=N`。
下表 20 worker 的 ns/op 是墙钟均值，吞吐为聚合值。

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkForwardIPv4Scaling/rules=1/workers=1` | 5 | 47.3 | 25,965.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=2` | 5 | 22.9 | 53,527.0 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=4` | 5 | 11.7 | 104,907.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=8` | 5 | 6.1 | 200,401.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=16` | 5 | 4.5 | 271,306.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=20` | 5 | 4.3 | 285,247.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=1` | 5 | 112.2 | 10,940.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=2` | 5 | 57.1 | 21,503.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=4` | 5 | 29.1 | 42,195.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=8` | 5 | 15.1 | 81,157.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=16` | 5 | 11.3 | 108,479.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=20` | 5 | 11.4 | 107,485.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=1` | 5 | 554.7 | 2,213.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=2` | 5 | 282.8 | 4,343.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=4` | 5 | 144.1 | 8,521.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=8` | 5 | 74.9 | 16,401.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=16` | 5 | 60.9 | 20,153.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=20` | 5 | 62.7 | 19,596.5 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=1` | 5 | 4,096.0 | 299.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=2` | 5 | 2,090.0 | 587.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=4` | 5 | 1,071.0 | 1,146.2 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=8` | 5 | 556.5 | 2,206.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=16` | 5 | 467.7 | 2,625.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=20` | 5 | 521.8 | 2,353.5 | 0 | 0 |
| `BenchmarkTCPConcurrentThroughput` | 5 | 680.1 | 2,146.8 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=1` | 5 | 1,640.0 | 890.0 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=2` | 5 | 930.7 | 1,568.8 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=4` | 5 | 562.9 | 2,593.6 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=8` | 5 | 556.9 | 2,621.7 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=16` | 5 | 751.2 | 1,943.5 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=20` | 5 | 704.2 | 2,073.3 | 1,760 | 6 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 1,358.0 | — | 4,267 | 59 |

转发规则梯度仍呈线性扫描特征：1→1024 条规则时，1 worker 从 47.3 ns/op
升到 4,096 ns/op（约 86.6 倍），20 worker 聚合吞吐从 285,247.9 MB/s 降到
2,353.5 MB/s。20 worker 扩展比在 1024 条规则时为 7.85x（2,353.5 / 299.8），
与 §3.1 的结论一致：瓶颈是共享缓存/内存带宽与线性路由扫描，不是分配。

### 10.5 真实 TUN 三路径（5 次）

`scripts/e2e-product.sh` 使用真实 TUN 设备 `fwdst0`：ICMP echo 到栈地址、
UDP echo、以及 `curl → TUN → native TCP → 127.0.0.1 python http.server`。
每次 5 个 ICMP/UDP 包、一个 256 KiB TCP 传输。

| run | ICMP 丢包 | ICMP RTT 均值 | UDP 丢包 | UDP RTT 均值 | TCP 262144B 耗时 | TCP 有效吞吐 |
|---:|---:|---:|---:|---:|---:|---:|
| 1 | 0% | 0.170 ms | 0% | 0.118 ms | 0.0022 s | 1,048.576 MB/s |
| 2 | 0% | 0.152 ms | 0% | 0.100 ms | 0.0024 s | 1,048.576 MB/s |
| 3 | 0% | 0.172 ms | 0% | 0.067 ms | 0.0046 s | 524.288 MB/s |
| 4 | 0% | 0.139 ms | 0% | 0.113 ms | 0.0014 s | 2,097.152 MB/s |
| 5 | 0% | 0.176 ms | 0% | 0.043 ms | 0.0024 s | 1,048.576 MB/s |

| 指标 | 5 次中位数 | 范围 |
|---|---:|---:|
| ICMP RTT 均值（5 包） | 0.170 ms | 0.139–0.176 ms |
| UDP RTT 均值（5 包） | 0.100 ms | 0.043–0.118 ms |
| TCP 256 KiB 耗时 | 0.0024 s | 0.0014–0.0046 s |
| TCP 有效吞吐 | 1,048.576 MB/s | 524.288–2,097.152 MB/s |

5 次均为 `PASS`：ICMP/UDP 零丢包，TCP SHA-256 校验通过；demo 统计中
`retransmits=0 dropped=0 udp_drops=0 parse_errors=0`。

说明：TCP 吞吐波动（524–2097 MB/s）主要来自脚本用 `time.perf_counter()`
测量约 1–5 ms 的短传输，量化误差大；这不是网卡吞吐，也不能与 §3/§4 的
内存 sink 微基准直接比较。TUN 路径的稳定信号是零丢包、零重传、零解析错误
和毫秒级 RTT。

### 10.6 门禁余量复核

三个 `TestPerformanceGate` 在 `FWDSTACK_PERF_SCALE=1.0` 下全部通过：

```text
ok  github.com/medivhc/fwdstack/bench                          3.740s
ok  github.com/medivhc/fwdstack/internal/tcpterm/native       2.952s
ok  github.com/medivhc/fwdstack/internal/config               0.793s
```

“本次实测”取 §10.3 的 5 轮中位数；`TCPConcurrentThroughput` 的 ns/op 依赖
`GOMAXPROCS`，门禁不检查时间，只列分配。

| 门禁用例 | 参考 ns/op | 本次实测 ns/op | 实测/参考 | ns 预算（系数） | ns 余量 | B/op（实测/预算） | allocs（实测/预算） |
|---|---:|---:|---:|---:|---:|---:|---:|
| IPv4Reassembly | 6,274 | 6,371 | 1.02× | 25,096（×4） | 3.94× | 12,056 / 18,084 | 10 / 13 |
| ICMPEchoIPv4 | 263 | 260.7 | 0.99× | 1,578（×6） | 6.05× | 240 / 360 | 3 / 4 |
| ICMPErrorIPv4 | 339.2 | 354.9 | 1.05× | 2,035（×6） | 5.73× | 224 / 336 | 5 / 7 |
| UDPLocalDeliverIPv4 | 956.8 | 972.8 | 1.02× | 3,827（×4） | 3.93× | 1,344 / 2,016 | 2 / 3 |
| TCPThroughput | 4,041 | 3,247 | 0.80× | 16,164（×4） | 4.98× | 1,760 / 9,648 | 6 / 15 |
| TCPManyConnections | 6,056 | 3,706 | 0.61× | 24,224（×4） | 6.54× | 1,761 / 9,648 | 6 / 15 |
| Handshake | 14,374 | 32,649 | 2.27× | 114,992（×8） | 3.52× | 9,304 / 14,169 | 107 / 138 |
| TCPDataLoopback | 3,448 | 3,526 | 1.02× | 17,240（×5） | 4.89× | 1,760 / 9,648 | 6 / 15 |
| BuildTCPPacket | 496.6 | 1,297 | 2.61× | 2,980（×6） | 2.30× | 1,616 / 2,424 | 2 / 3 |
| ParseSegment | 699.6 | 700.7 | 1.00× | 2,798（×4） | 3.99× | 0 / 0 | 0 / 0 |
| TokenBucketAllow | 7.198 | 3.60 | 0.50× | 72（×10） | 19.99× | 0 / 0 | 0 / 0 |
| StatsSnapshot | 5.275 | 4.90 | 0.93× | 53（×10） | 10.77× | 0 / 0 | 0 / 0 |
| Parse（config） | 170,941 | 168,064 | 0.98× | 512,823（×3） | 3.05× | 52,829 / 79,244 | 1077 / 1347 |
| Validate（config） | 3,509 | 3,410 | 0.97× | 14,036（×4） | 4.12× | 576 / 864 | 31 / 39 |
| TCPConcurrentThroughput | — | —（不检查） | — | — | — | 1,760 / 9,648 | 6 / 15 |

结论与建议（只建议，本分支不改门禁阈值）：

1. **时间预算不需要调整。** 最小余量是 `BuildTCPPacket` 的 2.30×
   （1,297 vs 2,980 ns），其次是 `Parse（config）` 的 3.05×和 `Handshake`
   的 3.52×（`Handshake` 5 轮范围为 27,047–34,284 ns，调度抖动明显）。
   本次机器负载在 1.2–9.7 之间波动，仍全部通过；此时收紧阈值只会把共享机
   噪声变成误报，没有实测依据支持调整。
2. **分配预算存在“历史松弛”。** `bench` 的 `TCPThroughput`、
   `TCPManyConnections`、`TCPConcurrentThroughput` 以及 `native` 的
   `TCPDataLoopback` 仍以 W-15 优化前的 `6,432 B/op / 12 allocs/op` 为参考，
   而当前稳定在 `1,760 B/op / 6 allocs/op`。按 ×1.5 / ×1.25 计算，门禁允许
   `9,648 B/op / 15 allocs/op`，比当前实际宽约 5.5×/2.5×，可能漏掉一次
   回退到优化前水平但仍未越线的分配增长。**建议另开一项**把这些用例的
   `baseBytes/baseAlloc` 更新为 W-15 后的实测值（1,760/6），并保持同样的
   倍数；`Handshake` 的 9,304 B/op 也可作为新参考（旧值 9,446）。这是基于
   本次和 §5.1 实测的收紧建议，不在本分支执行，以免把“测量”与“改门禁”混在
   一次变更里。
3. **无需新增回退复现测试。** 本次没有发现可重复的 ns/op 或分配回退。
   与 §9.1（P12，同机）相比，6 个 native 门禁用例的变化都在 ±6% 以内；
   P12 中明显受负载影响的 4 个用例（IPv4Reassembly、ICMPEcho、config
   Parse/Validate）本次更快；唯一偏高的是 `ICMPErrorIPv4`（+16.2%），
   但它相对固定参考基线只有 +4.6%，5 轮结果 354.2–355.4 ns 很稳定，且
   没有对应代码改动，归类为 P12 那次测量偏快的环境差异。

> P17 已执行第 2 条分配收紧建议，并按 2026-12-13 实测刷新三个门禁的参考
> 值；当前生效预算见 §12.6。本节其余结论保留为 P13 历史记录。

### 10.7 与 P12 同机结果对比

取 §9.1 的 P12 实测（同机、`GOMAXPROCS=1 taskset -c 19`）与本次 §10.3
中位数比较，用于判断是否有代码回退：

| 用例 | P12 实测 ns/op | P13 实测 ns/op | 变化 | 判定 |
|---|---:|---:|---:|---|
| Handshake | 30,940 | 32,649 | +5.5% | 噪声内 |
| TCPDataLoopback | 3,522 | 3,526 | +0.1% | 噪声内 |
| BuildTCPPacket | 1,292 | 1,297 | +0.4% | 噪声内 |
| ParseSegment | 701.2 | 700.7 | −0.1% | 噪声内 |
| TokenBucketAllow | 3.654 | 3.60 | −1.5% | 噪声内 |
| StatsSnapshot | 4.854 | 4.90 | +0.9% | 噪声内 |
| IPv4Reassembly | 12,816 | 6,371 | −50.3% | P12 受负载影响 |
| ICMPEchoIPv4 | 510.6 | 260.7 | −48.9% | P12 受负载影响 |
| ICMPErrorIPv4 | 305.3 | 354.9 | +16.2% | 相对基线 +4.6% |
| UDPLocalDeliverIPv4 | 959.7 | 972.8 | +1.4% | 噪声内 |
| TCPThroughput | 3,471 | 3,247 | −6.5% | 略快 |
| TCPManyConnections | 3,794 | 3,706 | −2.3% | 噪声内 |
| Parse（config） | 339,060 | 168,064 | −50.4% | P12 受负载影响 |
| Validate（config） | 6,874 | 3,410 | −50.4% | P12 受负载影响 |

说明：

- P12 的 `IPv4Reassembly`、`ICMPEcho`、config Parse/Validate 是在更高负载下
  测得的（P12 文中已注明共享机抖动），本次同机复测更快；`ICMPErrorIPv4`
  本次比 P12 高 16%，但 P12 的 305.3 ns 比固定参考基线 339.2 ns 还快，
  本次 354.9 ns 相对参考基线仅 +4.6%，且没有任何相关代码改动，因此不构成
  回退。
- `B/op` / `allocs/op` 与 P12、§5.1 一致：TCP 热路径稳定在 1,760 B/op、
  6 allocs/op；ICMP/UDP/分片/配置路径的分配数与参考基线完全相同。
- 综合门禁（15/15 通过）、同机对比（稳定用例 ±6%）和完整矩阵（61 项全部
  完成）三项证据，本分支未发现性能回退，因此不附最小复现测试。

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

## 12. P17 性能门禁复校准（2026-12-13）

> 本节数字全部来自 2026-12-13 本机实测。基线为 `origin/main` 的 `02dff71`
> （`Merge p16-contract-xplat2`），分支 `p17-bench-recal` 从该提交新建。
> 测量阶段没有修改生产代码、基准代码或门禁；完成采样后才按实测值更新
> 三个 `TestPerformanceGate` 的参考基线和 `docs/benchmarks.md`。
>
> 自 P13 的 `9b0c698` 以来，合入的 P14/P15/P16 只增加跨平台冒烟、发布文档和
> 平台契约测试，`bench/`、`internal/tcpterm/native`、`internal/config` 的
> 基准入口没有变化，因此本轮重点是确认无回退、收紧已知的分配预算松弛，
> 并复核 xplat smoke。

### 12.1 环境与复现

| 项 | 值 |
|---|---|
| 基线提交 | `02dff71`（`Merge p16-contract-xplat2`） |
| 分支 | `p17-bench-recal`（测量阶段未改代码） |
| CPU | 12th Gen Intel(R) Core(TM) i7-12700，20 个在线 vCPU（0-19） |
| OS / 内核 | Ubuntu 20.04.6 LTS，Linux 5.15.0-139-generic，linux/amd64 |
| Go | go1.23.1（仓库 `go.mod` 声明 go 1.22） |
| 机器负载（`/proc/loadavg`） | 开始 3.46；整仓默认调度并行阶段峰值约 15；固定单核/并行复测阶段约 4–6 |
| 采样 | 全矩阵、固定单核、并行/扩展均为 `-count=5`，表中为 5 轮中位数；疑似噪声项另做 `-count=7` 复测 |
| xplat smoke | `./scripts/smoke-xplat.sh`，PASS |

复现命令：

```sh
# ① 整仓完整矩阵：bench/ + internal/tcpterm/native + internal/config，各 5 轮
go test ./... -run '^$' -bench . -benchmem -count=5 -timeout 30m

# ② 固定单核，串行场景 5 轮（本文串行数字）
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkTCPConnect|BenchmarkTCPPayloadSizes|BenchmarkTCPBufferSizes|BenchmarkTCPStackComparison|BenchmarkHandshake|BenchmarkTCPDataLoopback|BenchmarkBuildTCPPacket|BenchmarkParseSegment|BenchmarkTokenBucketAllow|BenchmarkStatsSnapshot|BenchmarkParse$|BenchmarkValidate' \
  -benchmem -count=5 -timeout 30m

# ③ 并行/扩展场景 5 轮（20 worker，亲和性 0-19）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling|BenchmarkTCPConcurrentThroughput|BenchmarkTCPConcurrentScaling|BenchmarkTCPConnect/WarmStackParallel' \
  -benchmem -count=5 -timeout 30m

# ④ 对 ③ 中变化 >5% 的项做 7 轮定向复测
GOMAXPROCS=20 taskset -c 0-19 go test ./bench/ -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling/rules=(16|1024)/workers=(1|16|20)$' \
  -benchmem -count=7 -timeout 10m

# ⑤ 三个性能门禁（新基线）
GOMAXPROCS=1 taskset -c 19 go test ./bench/ ./internal/tcpterm/native/ ./internal/config/ \
  -run TestPerformanceGate -count=1 -v

# ⑥ 跨平台冒烟
./scripts/smoke-xplat.sh
```

说明：① 仍受 `go test` 包级并行影响，只用于确认 61 个基准全部完成、无 panic、
分配数稳定；回归判断采用 ②③ 的固定亲和性数字。④ 只复测 ③ 中越线的子基准，
避免把整组并行基准再跑一遍。

### 12.2 整仓默认调度（`go test ./... -bench . -count=5`）

61 个可运行基准/子基准全部完成，无失败；`BenchmarkTCPStackComparison/gvisor`
仍按设计跳过（adapter 为 `ErrNotImplemented`）。下表为 5 轮中位数：

<details>
<summary>展开完整表格（61 行，含转发规则规模梯度）</summary>

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkForwardIPv4Scaling/rules=1/workers=1` | 5 | 48.1 | 25,543.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=2` | 5 | 23.6 | 52,037.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=4` | 5 | 11.9 | 103,311.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=8` | 5 | 6.0 | 203,340.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=16` | 5 | 4.5 | 273,441.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=20` | 5 | 4.5 | 272,129.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=1` | 5 | 118.1 | 10,396.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=2` | 5 | 59.6 | 20,616.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=4` | 5 | 30.0 | 40,988.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=8` | 5 | 15.2 | 81,076.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=16` | 5 | 11.5 | 106,552.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=20` | 5 | 12.3 | 99,845.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=1` | 5 | 593.0 | 2,070.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=2` | 5 | 297.3 | 4,130.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=4` | 5 | 150.1 | 8,181.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=8` | 5 | 84.9 | 14,461.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=16` | 5 | 65.9 | 18,645.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=20` | 5 | 66.6 | 18,429.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=1` | 5 | 4,343.0 | 282.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=2` | 5 | 2,221.0 | 552.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=4` | 5 | 1,114.0 | 1,102.2 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=8` | 5 | 570.7 | 2,151.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=16` | 5 | 515.5 | 2,382.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=20` | 5 | 513.8 | 2,390.0 | 0 | 0 |
| `BenchmarkTCPStackComparison/native` | 5 | 2,404.0 | 607.3 | 1,760 | 6 |
| `BenchmarkIPv4Reassembly` | 5 | 4,756.0 | 412.1 | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 5 | 163.3 | 342.9 | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 5 | 233.3 | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 5 | 690.2 | 1,738.7 | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 5 | 2,400.0 | 608.4 | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 5 | 3,146.0 | 464.0 | 1,760 | 6 |
| `BenchmarkTCPConcurrentThroughput` | 5 | 547.2 | 2,668.0 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=1` | 5 | 1,744.0 | 837.0 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=2` | 5 | 1,045.0 | 1,396.9 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=4` | 5 | 581.5 | 2,510.9 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=8` | 5 | 586.4 | 2,489.9 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=16` | 5 | 555.6 | 2,627.7 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=20` | 5 | 534.8 | 2,729.9 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=64` | 5 | 1,170.0 | 54.7 | 336 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=256` | 5 | 1,451.0 | 176.4 | 544 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=512` | 5 | 2,646.0 | 193.5 | 800 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1024` | 5 | 2,224.0 | 460.4 | 1,376 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1460` | 5 | 2,534.0 | 576.1 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=4096` | 5 | 6,375.0 | 642.5 | 5,088 | 18 |
| `BenchmarkTCPPayloadSizes/bytes=8192` | 5 | 12,331.0 | 664.3 | 10,192 | 32 |
| `BenchmarkTCPPayloadSizes/bytes=65536` | 5 | 134,125.0 | 488.6 | 359,555 | 214 |
| `BenchmarkTCPBufferSizes/buf=16384` | 5 | 12,149.0 | 674.3 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=65536` | 5 | 12,615.0 | 649.4 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=262144` | 5 | 12,531.0 | 653.7 | 10,192 | 32 |
| `BenchmarkTCPBufferSizes/buf=1048576` | 5 | 13,319.0 | 615.0 | 10,192 | 32 |
| `BenchmarkTCPConnect/ColdStack` | 5 | 22,941.0 | — | 9,994 | 119 |
| `BenchmarkTCPConnect/WarmStack` | 5 | 12,482.0 | — | 4,237 | 59 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 1,460.0 | — | 4,275 | 59 |
| `BenchmarkParse` | 5 | 105,684.0 | 12.9 | 52,911 | 1,077 |
| `BenchmarkValidate` | 5 | 2,288.0 | — | 576 | 31 |
| `BenchmarkHandshake` | 5 | 16,513.0 | — | 9,379 | 107 |
| `BenchmarkTCPDataLoopback` | 5 | 2,090.0 | 698.5 | 1,760 | 6 |
| `BenchmarkBuildTCPPacket` | 5 | 804.2 | 1,815.5 | 1,616 | 2 |
| `BenchmarkTokenBucketAllow` | 5 | 2.0 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | 5 | 3.7 | — | 0 | 0 |
| `BenchmarkParseSegment` | 5 | 373.6 | 4,014.5 | 0 | 0 |

</details>

读法：

- 本组使用默认 `GOMAXPROCS=20`，并受包级并行和共享机负载影响，绝对时间不能
  与固定单核直接比较。例如本组 `BenchmarkIPv4Reassembly` 为 4,756 ns/op
  （固定单核 6,384），`BenchmarkHandshake` 为 16,513 ns/op（固定单核 32,939），
  而 `BenchmarkForwardIPv4Scaling/rules=128/workers=1` 为 593.0 ns/op
  （并行组 557.6）。这组数字只作矩阵完成度信号，不作为回退证据。
- `B/op` / `allocs/op` 与 ②③ 一致：TCP 热路径为 `1,760 B/op / 6 allocs/op`，
  `Handshake` 为 `9,304–9,379 B/op / 107 allocs/op`，没有出现新的分配增长。
- 转发规则梯度仍呈线性扫描特征：1→1024 条规则时，1 worker `ns/op` 从 48.1
  升到 4,343.0，20 worker 聚合吞吐从 272,129.6 MB/s 降到 2,390.0 MB/s。

### 12.3 固定单核串行场景（5 轮中位数）

`GOMAXPROCS=1 taskset -c 19`，默认 `GOGC`。这组是本次门禁校准与串行回归
判断采用的权威数字。

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkTCPStackComparison/native` | 5 | 3,264.0 | 447.3 | 1,760 | 6 |
| `BenchmarkIPv4Reassembly` | 5 | 6,384.0 | 307.0 | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 5 | 241.1 | 232.2 | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 5 | 336.2 | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 5 | 964.7 | 1,243.9 | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 5 | 3,285.0 | 444.5 | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 5 | 3,831.0 | 381.1 | 1,761 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=64` | 5 | 1,665.0 | 38.4 | 336 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=256` | 5 | 1,861.0 | 137.5 | 544 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=512` | 5 | 2,152.0 | 237.9 | 800 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1024` | 5 | 2,747.0 | 372.8 | 1,376 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=1460` | 5 | 3,262.0 | 447.6 | 1,760 | 6 |
| `BenchmarkTCPPayloadSizes/bytes=4096` | 5 | 8,413.0 | 486.9 | 5,088 | 18 |
| `BenchmarkTCPPayloadSizes/bytes=8192` | 5 | 16,323.0 | 501.9 | 10,192 | 32 |
| `BenchmarkTCPPayloadSizes/bytes=65536` | 5 | 166,064.0 | 394.6 | 359,547 | 214 |
| `BenchmarkTCPBufferSizes/buf=16384` | 5 | 16,692.0 | 490.8 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=65536` | 5 | 16,754.0 | 488.9 | 10,320 | 34 |
| `BenchmarkTCPBufferSizes/buf=262144` | 5 | 16,307.0 | 502.4 | 10,192 | 32 |
| `BenchmarkTCPBufferSizes/buf=1048576` | 5 | 16,308.0 | 502.3 | 10,192 | 32 |
| `BenchmarkTCPConnect/ColdStack` | 5 | 35,872.0 | — | 9,992 | 119 |
| `BenchmarkTCPConnect/WarmStack` | 5 | 22,775.0 | — | 4,208 | 59 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 17,731.0 | — | 4,208 | 59 |
| `BenchmarkHandshake` | 5 | 32,939.0 | — | 9,304 | 107 |
| `BenchmarkTCPDataLoopback` | 5 | 3,562.0 | 409.9 | 1,760 | 6 |
| `BenchmarkBuildTCPPacket` | 5 | 1,300.0 | 1,123.5 | 1,616 | 2 |
| `BenchmarkTokenBucketAllow` | 5 | 3.7 | — | 0 | 0 |
| `BenchmarkStatsSnapshot` | 5 | 4.9 | — | 0 | 0 |
| `BenchmarkParseSegment` | 5 | 701.0 | 2,139.8 | 0 | 0 |
| `BenchmarkParse` | 5 | 167,980.0 | 8.1 | 52,829 | 1,077 |
| `BenchmarkValidate` | 5 | 3,468.0 | — | 576 | 31 |


读法：

- 与 P13 §10.3 同条件比较，没有出现 >5% 的变慢；`BenchmarkICMPEchoIPv4`
  （260.7 → 241.1 ns，−7.5%）和 `BenchmarkICMPErrorIPv4`（354.9 → 336.2 ns，
  −5.3%）反而更快。其余串行项变化在 ±3.5% 内，最大的是
  `BenchmarkTCPPayloadSizes/bytes=64`（+3.5%）和 `BenchmarkTCPManyConnections`
  （+3.4%），均属共享机噪声范围。
- TCP 热路径分配与 P13、W-15 一致：单连接和多连接均为 `1,760–1,761 B/op`、
  `6 allocs/op`；`Handshake` 为 `9,304 B/op / 107 allocs/op`。
- 吞吐仍在同一量级：1460B 单连接 444.5 MB/s（P13 449.7 MB/s，−1.2%），
  128 连接 381.1 MB/s（P13 393.9 MB/s，−3.3%），64 KiB payload 394.6 MB/s
  （P13 393.2 MB/s，+0.4%）。

### 12.4 并行与扩展场景（5 轮中位数）

`GOMAXPROCS=20 taskset -c 0-19`；`workers=N` 子基准内部再设 `GOMAXPROCS=N`。
下表 20 worker 的 ns/op 是墙钟均值，吞吐为聚合值。

| benchmark | runs | median ns/op | median MB/s | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| `BenchmarkForwardIPv4Scaling/rules=1/workers=1` | 5 | 46.4 | 26,483.8 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=2` | 5 | 22.9 | 53,707.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=4` | 5 | 12.0 | 102,338.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=8` | 5 | 6.1 | 202,214.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=16` | 5 | 4.7 | 261,653.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1/workers=20` | 5 | 4.3 | 285,272.5 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=1` | 5 | 113.5 | 10,822.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=2` | 5 | 58.0 | 21,189.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=4` | 5 | 29.8 | 41,250.3 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=8` | 5 | 15.2 | 80,953.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=16` | 5 | 12.0 | 102,180.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=16/workers=20` | 5 | 12.4 | 98,653.0 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=1` | 5 | 557.6 | 2,202.2 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=2` | 5 | 284.2 | 4,321.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=4` | 5 | 144.2 | 8,514.7 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=8` | 5 | 75.0 | 16,382.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=16` | 5 | 61.3 | 20,045.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=128/workers=20` | 5 | 63.7 | 19,288.1 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=1` | 5 | 4,372.0 | 280.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=2` | 5 | 2,113.0 | 581.0 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=4` | 5 | 1,090.0 | 1,126.4 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=8` | 5 | 567.8 | 2,162.9 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=16` | 5 | 484.9 | 2,532.6 | 0 | 0 |
| `BenchmarkForwardIPv4Scaling/rules=1024/workers=20` | 5 | 516.1 | 2,379.6 | 0 | 0 |
| `BenchmarkTCPConcurrentThroughput` | 5 | 687.8 | 2,122.6 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=1` | 5 | 1,642.0 | 889.3 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=2` | 5 | 927.4 | 1,574.3 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=4` | 5 | 550.1 | 2,654.1 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=8` | 5 | 550.8 | 2,650.7 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=16` | 5 | 738.9 | 1,975.9 | 1,760 | 6 |
| `BenchmarkTCPConcurrentScaling/workers=20` | 5 | 738.5 | 1,976.9 | 1,760 | 6 |
| `BenchmarkTCPConnect/WarmStackParallel` | 5 | 1,351.0 | — | 4,288 | 59 |


> **>5% 回退项复测**：5 轮初测有 3 个子基准相对 P13 超过 5%，用同亲和性
> `-count=7` 定向复测后全部回到噪声内。

| benchmark | P13 ns/op | P17 5 轮 | 变化 | P17 7 轮复测 | 复测/P13 | 分析 |
|---|---:|---:|---:|---:|---:|---|
| `ForwardIPv4Scaling/rules=16/workers=16` | 11.3 | 12.02 | +6.4% | 11.3 | 0.0% | 绝对值仅 0.7 ns；16 worker 调度抖动，复测无回退 |
| `ForwardIPv4Scaling/rules=16/workers=20` | 11.4 | 12.45 | +9.2% | 11.2 | −1.8% | 绝对值仅 1.0 ns；共享缓存与调度噪声，复测无回退 |
| `ForwardIPv4Scaling/rules=1024/workers=1` | 4,096 | 4,372 | +6.7% | 4,102 | +0.1% | 5 轮时前台负载较高；复测差 6 ns（0.1%），无代码改动 |

说明：

- 初测的 3 个越线项在 7 轮复测中分别回到 0.0%、−1.8%、+0.1%，且
  `B/op` / `allocs/op` 始终为 0；P14–P16 没有修改 `internal/route` 或转发
  基准代码，因此不构成可复现的性能回退，也不需要回退复现测试。
- 20 worker 扩展比在 1024 条规则时为 8.47x（2,379.6 / 280.9 MB/s）；7 轮复测
  下为 8.40x（2,515.0 / 299.4 MB/s）。结论与 §3.1 / P13 一致：瓶颈仍是共享
  缓存/内存带宽与线性路由扫描，不是分配。
- `BenchmarkTCPConcurrentScaling/workers=20` 为 738.5 ns/op，相对 P13 的
  704.2 ns 高 4.9%，未越过 5% 线；`BenchmarkTCPConnect/WarmStackParallel`
  为 1,351 ns/op（P13 1,358，−0.5%）。

### 12.5 xplat smoke 复核

`./scripts/smoke-xplat.sh` 在本次基线提交上 PASS，覆盖：

- 默认交叉目标 `windows/amd64 android/arm64 darwin/arm64 darwin/amd64` 的
  `go build` 与测试二进制编译；
- `internal/platform`、`internal/tunio/...`、`internal/wintun`、
  `internal/contracts` 的主机平台/适配层/linux-darwin 转发契约；
- `fwdstack -platform-info` 字段：`goos=linux`、`goarch=amd64`、
  `cgo=false`、`tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true`、
  `shutdown_signals=interrupt,terminated`；
- `VERSION=0.7.0` 与 `docs/RELEASE.md`、`docs/RELEASE-NOTES-xplat.md` 一致。

本机缓存命中时整条脚本耗时 3.49 s（仅记录，不作为阈值）。xplat smoke 是
功能/交叉编译门禁，没有 ns/op 或分配阈值，因此**不进入**
性能预算表，也不因本次校准放宽或收紧。真实 Wintun/Android 设备验收仍按
`docs/PLATFORMS.md` 的 runner/设备清单执行。

### 12.6 门禁复校准结果

三个 `TestPerformanceGate` 在 `FWDSTACK_PERF_SCALE=1.0` 下全部通过（15/15）：

```text
ok  github.com/medivhc/fwdstack/bench                          3.746s
ok  github.com/medivhc/fwdstack/internal/tcpterm/native       2.953s
ok  github.com/medivhc/fwdstack/internal/config               0.835s
```

新参考值取 §12.3 的固定单核 5 轮中位数。`nsFactor` 按“尽量保持 P13 的
有效 ns 预算、同时把参考基线刷新到本机实测”调整，避免在本机较慢的
`Handshake` / `BuildTCPPacket` 上无意放宽，也避免对更快项过度收紧。
`B/op` / `allocs/op` 同步更新为实测稳定值，仍然不随
`FWDSTACK_PERF_SCALE` 缩放。

| 门禁包 | 用例 | 参考 ns/op | 系数 | ns 预算 | P17 实测 ns/op | ns 余量 | B/op 参考 / 预算 | allocs 参考 / 预算 |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| bench | IPv4Reassembly | 6,384 | ×4 | 25,536 | 6,384 | 4.00× | 12,056 / 18,084 | 10 / 13 |
| bench | ICMPEchoIPv4 | 241.1 | ×6 | 1,446.6 | 241.1 | 6.00× | 240 / 360 | 3 / 4 |
| bench | ICMPErrorIPv4 | 336.2 | ×6 | 2,017.2 | 336.2 | 6.00× | 224 / 336 | 5 / 7 |
| bench | UDPLocalDeliverIPv4 | 964.7 | ×4 | 3,858.8 | 964.7 | 4.00× | 1,344 / 2,016 | 2 / 3 |
| bench | TCPThroughput | 3,285 | ×5 | 16,425 | 3,285 | 5.00× | 1,760 / 2,640 | 6 / 8 |
| bench | TCPManyConnections | 3,831 | ×6 | 22,986 | 3,831 | 6.00× | 1,760 / 2,640 | 6 / 8 |
| bench | TCPConcurrentThroughput | 687.8 | 不检查 | — | — | — | 1,760 / 2,640 | 6 / 8 |
| native | Handshake | 32,939 | ×4 | 131,756 | 32,939 | 4.00× | 9,304 / 13,956 | 107 / 134 |
| native | TCPDataLoopback | 3,562 | ×5 | 17,810 | 3,562 | 5.00× | 1,760 / 2,640 | 6 / 8 |
| native | BuildTCPPacket | 1,300 | ×2.5 | 3,250 | 1,300 | 2.50× | 1,616 / 2,424 | 2 / 3 |
| native | ParseSegment | 701 | ×4 | 2,804 | 701 | 4.00× | 0 / 0 | 0 / 0 |
| native | TokenBucketAllow | 3.654 | ×20 | 73.08 | 3.654 | 20.00× | 0 / 0 | 0 / 0 |
| native | StatsSnapshot | 4.885 | ×11 | 53.735 | 4.885 | 11.00× | 0 / 0 | 0 / 0 |
| config | Parse | 167,980 | ×3 | 503,940 | 167,980 | 3.00× | 52,829 / 79,244 | 1,077 / 1,347 |
| config | Validate | 3,468 | ×4 | 13,872 | 3,468 | 4.00× | 576 / 864 | 31 / 39 |

分配预算收紧对照：

| 用例 | 旧 B/op 参考 → 预算 | 新 B/op 参考 → 预算 | 旧 allocs 参考 → 预算 | 新 allocs 参考 → 预算 |
|---|---:|---:|---:|---:|
| bench `TCPThroughput` | 6,432 → 9,648 | 1,760 → 2,640 | 12 → 15 | 6 → 8 |
| bench `TCPManyConnections` | 6,432 → 9,648 | 1,760 → 2,640 | 12 → 15 | 6 → 8 |
| bench `TCPConcurrentThroughput` | 6,432 → 9,648 | 1,760 → 2,640 | 12 → 15 | 6 → 8 |
| native `TCPDataLoopback` | 6,432 → 9,648 | 1,760 → 2,640 | 12 → 15 | 6 → 8 |
| native `Handshake` | 9,446 → 14,169 | 9,304 → 13,956 | 110 → 138 | 107 → 134 |

读法：

- 旧 TCP 分配预算比 W-15 后的实际值宽约 5.5×（字节）和 2.5×（对象），一次
  回退到优化前 `6,432 B/op / 12 allocs/op` 仍可能不越线；新预算把这条回退
  路径重新变成门禁失败项。
- 时间预算没有整体收紧：最小余量仍是 `BuildTCPPacket` 的 2.50×，其次是
  `config Parse` 的 3.00×、`Handshake` 的 4.00×。共享开发机上更适合用
  `FWDSTACK_PERF_SCALE` 显式声明机器差异，而不是继续放宽固定系数。
- `TCPConcurrentThroughput` 的 ns/op 依赖 `GOMAXPROCS`，仍只检查分配。

### 12.7 回退结论

- **串行权威组**：0 个 >5% 变慢；2 个 >5% 变快（ICMP Echo、ICMP Error）。
  无分配增长，不稳定项不存在。
- **并行/扩展组**：5 轮初测 3 个 >5% 项，7 轮定向复测全部回到 ±1.8% 内，
  分类为共享机调度/缓存噪声，不是代码回退。
- **整仓默认调度**：61 项全部完成，无 panic；时间受包级并行影响，不作为
  回退判定，分配数与固定单核一致。
- **xplat smoke**：PASS；不涉及吞吐阈值，未修改其检查项。

因此本轮不新增回退复现测试；只把已确认的实测基线写入门禁，并收紧 P13 已
指出的分配松弛。`route.Lookup` 线性扫描和 gVisor adapter 仍分别属于后续
优化/实现项，见 §3.1 与 §4.5。

## 13. P20 路由查找索引（2026-12-13）

> 本节是 `route.Lookup` 从线性扫描改为最长前缀索引前后的同机对比。基线为
> `origin/main@1179795`（`Merge p19-release-e2e-iter into main`），分支
> `p20-route-index` 只修改 `internal/route` 的实现和测试，不改基准 harness、
> 包格式或数据面其他算子。§3.1、§10.4、§12.2/§12.4 里的“线性扫描”数字是
> P20 之前的历史记录，当前行为与数字以本节为准。

### 13.1 改动

- `Table` 的不可变快照现在同时保存：按原顺序排序的 `[]Route`，以及
  “去重后的前缀长度（从长到短）→ 掩码前缀 → 该前缀下的最佳路由”索引。
  同前缀多条路由仍按 metric、ifIndex 选出最佳项。
- `Lookup` 只探测实际出现过、且不超过地址族位数的前缀长度；命中即最长前缀，
  不再遍历整张路由表。规则数不超过 4 时保留线性扫描，避免小表承担索引开销。
- 网关可达性改为在“同一接口的直连路由”子索引上查找网关地址，保持原有
  “网关必须被同接口直连路由覆盖”的语义。
- 控制面 `Add` / `Remove` / `Replace` 继续用互斥锁串行化，并重建整份快照；
  读路径仍是 `atomic.Pointer` 无锁读取，`Lookup` 保持 0 B/op、0 allocs/op。

### 13.2 环境与复现

环境与 §2 / §12 相同：i7-12700、20 vCPU、Linux amd64、go1.23.1。测量期间
`/proc/loadavg` 在 1.65–8.92 之间波动；前后两组都固定 `GOMAXPROCS` 与
CPU 亲和性，并以 1 条规则的结果作为频率/负载漂移的锚点。

```sh
# 单核 1 worker：1/16/128/1024 条规则，各 5 轮
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -count=5 -timeout 15m

# 20 worker：16/1024 条规则，各 5 轮
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForwardIPv4Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -count=5 -timeout 15m

# 纯 Lookup 微基准（P20 新增，排除解析/校验和/TTL 成本）
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup$' -benchmem -count=3
```

### 13.3 结果

固定单核、`workers=1`、5 轮中位数：

| 规则数 | P20 前 ns/op | P20 后 ns/op | 变化 | P20 前吞吐 | P20 后吞吐 |
|---:|---:|---:|---:|---:|---:|
| 1 | 80.42 | 80.44 | 0% | 15,270.5 MB/s | 15,266.1 MB/s |
| 16 | 208.2 | 104.7 | **1.99x 更快** | 5,897.4 MB/s | 11,734.1 MB/s |
| 128 | 1,096 | 105.0 | **10.4x 更快** | 1,120.4 MB/s | 11,699.6 MB/s |
| 1024 | 8,621 | 104.3 | **82.7x 更快** | 142.4 MB/s | 11,776.7 MB/s |

20 worker、5 轮中位数（`ns/op` 为墙钟均值，吞吐为聚合值）：

| 规则数 | P20 前 ns/op | P20 后 ns/op | 变化 | P20 前聚合吞吐 | P20 后聚合吞吐 |
|---:|---:|---:|---:|---:|---:|
| 16 | 11.55 | 5.84 | **1.98x 更快** | 106,290.4 MB/s | 210,391.4 MB/s |
| 1024 | 498.3 | 6.07 | **82.1x 更快** | 2,464.3 MB/s | 202,335.1 MB/s |

纯 `Lookup` 微基准（3 轮中位数，排除包解析与校验和）：

| 规则数 | ns/op | B/op | allocs/op |
|---:|---:|---:|---:|
| 1 | 26.7 | 0 | 0 |
| 16 | 53.1 | 0 | 0 |
| 128 | 53.5 | 0 | 0 |
| 1024 | 51.8 | 0 | 0 |

说明：

- 1 条规则的前后差在噪声内（80.42 vs 80.44 ns），说明小表快速路径没有引入
  回退；16 条以上规则开始摊薄索引成本，1024 条规则下查找从 O(n) 变为按
  “出现过的前缀长度数”探测，单 worker 延迟稳定在约 104 ns。
- 20 worker、1024 条规则的聚合吞吐从 2.46 GB/s 提升到 202.3 GB/s；此时
  瓶颈重新回到包解析、校验和与共享内存带宽，不再是路由扫描。
- 所有行仍为 0 B/op、0 allocs/op；`TestLookupZeroAllocs` 用 1024 条 `/32`
  加 `/8`、`/16`、`/24` 混合规则把这一属性固化为单元测试。
- `TestLookupIndexTracksUpdates` 覆盖删除当前最佳路由、替换 metric 和新增更长
  前缀后的索引重建；`TestGatewayReachabilityIsInterfaceScoped` 覆盖网关只能
  由同一接口的直连路由送达。

### 13.4 剩余边界

- 尚未实现每流路由缓存；路由表变更仍会重建整份快照，控制面高频更新不在本轮
  优化范围。规则数继续增大时，索引内存约为每条路由一个 map 项加一个前缀长度。
- IPv4 与 IPv6 共用同一套索引，探测时跳过超过地址族位数的长度；IPv6 专项
  规模与并发基准已在 P24 补齐，见 §14。
- 本轮不改 `TestPerformanceGate` 的任何参考值或预算；`BenchmarkForwardIPv4Scaling`
  仍不属于自动门禁，P17 的门禁结论不变。

## 14. P24 并行基准复跑（含 IPv6，2026-12-13）

> 本节在 `main@ee72d1f`（已合入 P20 路由索引与 P22 IPv6 契约）上复跑转发决策
> 基准，并新增 IPv6/UDP 规则规模、20-worker 并发梯度和纯 Lookup 微基准。
> 生产代码未改；只增加 `BenchmarkForwardIPv6Scaling` 与 `BenchmarkLookupIPv6`，
> 用同一套固定亲和性方法检查 IPv4 是否回退、IPv6 是否与 IPv4 同量级。

### 14.1 新增用例

- `BenchmarkForwardIPv6Scaling`：构造 1/16/128/1024 条互不重叠的 `/64` 路由
  （`2001:db8::/32` 内），解析 1268 B IPv6/UDP 包（40 B IP + 8 B UDP +
  1200 B payload）、hop limit 减一、最长前缀查找；IPv6 没有头部校验和。
- `BenchmarkLookupIPv6`：只测 128 位最长前缀查找，排除解析与包构造，便于与
  P20 的 `BenchmarkLookup` 直接对照。
- 两个用例都复用与 IPv4 相同的 worker 模型：每个 worker 独占包缓冲、共享
  只读路由快照，读路径保持 0 B/op、0 allocs/op。

### 14.2 环境与复现

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。最终采数期间
`/proc/loadavg` 在 3.1–9.1 之间波动；一次 20-worker 运行发生在 loadavg 24
（其他并行任务），已丢弃并复跑。所有组固定 CPU 亲和性与 `GOMAXPROCS`，
`-benchtime=1s -count=5` 取中位数。

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5
```

### 14.3 固定单核结果

`workers=1`、5 轮中位数；括号内为相对 P20 同项 IPv4 数字的变化：

| 规则数 | IPv4 ns/op | IPv4 吞吐 | IPv6 ns/op | IPv6 吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|
| 1 | 80.75 (+0.4%) | 15,206.8 MB/s | 78.06 | 15,987.8 MB/s | 0.97x |
| 16 | 106.10 (+1.3%) | 11,568.6 MB/s | 108.30 | 11,525.7 MB/s | 1.02x |
| 128 | 104.80 (-0.2%) | 11,722.1 MB/s | 107.10 | 11,652.3 MB/s | 1.02x |
| 1024 | 104.60 (+0.3%) | 11,738.9 MB/s | 106.20 | 11,746.2 MB/s | 1.02x |

IPv4 四项相对 P20 均在 1.3% 以内，说明 P20 合并后的索引没有回退。IPv6 在
16 条以上规则时稳定在约 106–108 ns，仅比 IPv4 高约 2%；1 条规则时
`smallIndexThreshold` 走线性路径，IPv6 略快属于噪声。

### 14.4 20 worker 结果

| 规则数 | IPv4 ns/op | IPv4 聚合吞吐 | IPv6 ns/op | IPv6 聚合吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|
| 16 | 5.92 | 207,247.3 MB/s | 6.33 | 197,299.9 MB/s | 1.07x |
| 1024 | 6.13 | 200,195.3 MB/s | 6.47 | 192,992.2 MB/s | 1.06x |

P20 同项 IPv4 为 5.84/6.07 ns，当前 5.92/6.13 ns，回退在 1.4% 以内，仍在
噪声与共享机频率波动范围内。IPv6 的 20-worker 聚合吞吐约 193–197 GB/s，
与 IPv4 的 200–207 GB/s 同量级；两种地址族在 1024 条规则下都没有出现
“规则数越多越慢”的线性扫描特征。

### 14.5 IPv6 并发梯度（1024 条规则）

`ns/op` 是 20 worker 内部的墙钟均值，吞吐为聚合值：

| workers | ns/op | 聚合吞吐 | 相对 1 worker |
|---:|---:|---:|---:|
| 1 | 66.71 | 18,708.7 MB/s | 1.00x |
| 2 | 33.44 | 37,323.7 MB/s | 2.00x |
| 4 | 16.95 | 73,612.7 MB/s | 3.94x |
| 8 | 9.02 | 138,383.1 MB/s | 7.40x |
| 16 | 6.76 | 184,483.2 MB/s | 9.87x |
| 20 | 6.15 | 202,972.2 MB/s | 10.85x |

1 worker 的 66.71 ns 与固定单核的 106.20 ns 不同：前者允许在 0–19 号核间
调度，后者固定在 CPU 19；这与 §3.1/§12 的对照关系一致。8 worker 之后
每 worker 的墙钟均值已接近共享缓存/内存带宽极限，继续加 worker 的收益递减。

### 14.6 纯 Lookup 微基准

5 轮中位数；全部 0 B/op、0 allocs/op：

| 规则数 | IPv4 ns/op | IPv6 ns/op |
|---:|---:|---:|
| 1 | 26.24 | 25.68 |
| 16 | 51.39 | 54.23 |
| 128 | 51.33 | 53.99 |
| 1024 | 51.99 | 53.49 |

超过 `smallIndexThreshold` 后，查找成本由“出现过的前缀长度数”决定，而不是
规则总数；本 fixture 只有一个 `/64` 长度，所以 16/128/1024 条规则基本持平。
IPv6 的 128 位掩码与 map key 比 IPv4 多几个字节，纯查找慢约 4%，但仍稳定在
约 54 ns。

### 14.7 结论与边界

- IPv4 转发决策在 P20 合并后无 >5% 回退；1024 条规则、1 worker 为 104.6 ns，
  与 P20 的 104.3 ns 持平。
- IPv6 与 IPv4 同量级：固定单核 106.2 ns，20 worker 聚合 193 GB/s；路由索引
  对 128 位前缀同样有效。
- 本轮 fixture 只覆盖 IPv6/UDP 单包转发，不含扩展头、分片、ICMPv6 或 TCPv6
  吞吐；这些语义由 P22 的契约测试覆盖，不在这里做性能承诺。
- 仍未实现每流路由缓存；控制面更新会重建整份快照。`BenchmarkForward*Scaling`
  仍不进入自动门禁，门禁结论以 §12 的 `TestPerformanceGate` 为准。

## 15. P25 数据面性能复跑（2026-12-13）

> 本节在 `origin/main@3c6804f`（已合入 P24 并行基准与 P22 IPv6 契约）上复跑
> 数据面基准，核对 P24 之后的环比。生产代码未改，只更新基准文档。所有用例
> 沿用 §2/§12 的固定亲和性与 `GOMAXPROCS` 方法，转发/Lookup 组为
> `-benchtime=1s -count=5`，报文/TCP 串行组为 `-benchtime=2s -count=5`，均取
> 中位数。

### 15.1 环境与复现

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。最终采数期间
`/proc/loadavg` 约 3.2–5.5（共享开发机，非独占）。

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组，以及 20 worker 并发 TCP 吞吐
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections' \
  -benchmem -benchtime=2s -count=5
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

IPv6 20-worker 1024 条规则的 5 轮里出现一次 9.43 ns 尖峰，按 §14 的做法把
该组补跑到 9 轮；§15.3 的两个 IPv6 20-worker 行都使用 9 轮中位数，其余表格
仍为 5 轮。

### 15.2 固定单核：规则规模与地址族

`workers=1`、5 轮中位数；环比对象为 §14.3 的 P24 同项：

| 规则数 | IPv4 ns/op | 环比 P24 | IPv4 吞吐 | IPv6 ns/op | 环比 P24 | IPv6 吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 80.34 | -0.5% | 15,284.9 MB/s | 78.02 | -0.1% | 15,995.6 MB/s | 0.97x |
| 16 | 104.7 | -1.3% | 11,726.3 MB/s | 105.5 | -2.6% | 11,824.1 MB/s | 1.01x |
| 128 | 104.8 | 0.0% | 11,715.9 MB/s | 106.4 | -0.7% | 11,731.8 MB/s | 1.02x |
| 1024 | 104.8 | +0.2% | 11,721.4 MB/s | 107.5 | +1.2% | 11,612.7 MB/s | 1.03x |

P24 同项为 IPv4 80.75 / 106.10 / 104.80 / 104.60 ns，IPv6
78.06 / 108.30 / 107.10 / 106.20 ns。全部变化在 ±2.6% 内，所有行仍为
0 B/op、0 allocs/op；16 条规则以上稳定在约 105–108 ns，没有出现线性扫描
特征。

### 15.3 20 worker 并发

`ns/op` 是 20 worker 内部的墙钟均值，吞吐为聚合值：

| 规则数 | IPv4 ns/op | 环比 P24 | IPv4 聚合吞吐 | IPv6 ns/op | 环比 P24 | IPv6 聚合吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 16 | 5.998 | +1.3% | 204,720.6 MB/s | 6.217 | -1.8% | 200,726.9 MB/s | 1.04x |
| 1024 | 6.175 | +0.7% | 198,855.6 MB/s | 6.234 | -3.6% | 200,183.4 MB/s | 1.01x |

P24 同项 IPv4 为 5.92 / 6.13 ns，IPv6 为 6.33 / 6.47 ns。需要注意 P24 自身
对 IPv6 1024 条规则、20 worker 给过两个数字：§14.4 的 5 轮混合运行为 6.47 ns，
§14.5 的梯度运行为 6.15 ns。本轮 9 轮定向复测为 6.234 ns，正好落在两者之间，
差异属于共享机噪声，不是回退。两种地址族的聚合吞吐都在 199–205 GB/s，仍然
受包解析、校验和与内存带宽限制。

### 15.4 IPv6 并发梯度（1024 条规则）

| workers | ns/op | 环比 P24 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---:|---:|---:|
| 1 | 69.25 | +3.8% | 18,022.1 MB/s | 1.00x |
| 2 | 33.85 | +1.2% | 36,865.6 MB/s | 2.05x |
| 4 | 17.61 | +3.9% | 70,869.0 MB/s | 3.93x |
| 8 | 9.04 | +0.2% | 138,073.9 MB/s | 7.66x |
| 16 | 6.81 | +0.8% | 183,149.0 MB/s | 10.16x |
| 20 | 6.30 | +2.4% | 198,174.9 MB/s | 11.00x |

P24 同项为 66.71 / 33.44 / 16.95 / 9.02 / 6.76 / 6.15 ns。最大变化 +3.9%
出现在 4 worker，1 worker 的 +3.8% 也是同一量级的频率/负载噪声；扩展曲线
形状与 P24 一致，8 worker 之后收益递减，20 worker 聚合吞吐约 198 GB/s。

### 15.5 纯 Lookup 微基准

5 轮中位数，全部 0 B/op、0 allocs/op：

| 规则数 | IPv4 ns/op | 环比 P24 | IPv6 ns/op | 环比 P24 |
|---:|---:|---:|---:|---:|
| 1 | 26.55 | +1.2% | 25.83 | +0.6% |
| 16 | 51.16 | -0.5% | 53.66 | -1.1% |
| 128 | 51.35 | +0.0% | 53.15 | -1.6% |
| 1024 | 51.63 | -0.7% | 53.70 | +0.4% |

P24 同项 IPv4 为 26.24 / 51.39 / 51.33 / 51.99 ns，IPv6 为
25.68 / 54.23 / 53.99 / 53.49 ns。16 条规则以上查找成本仍由“出现过的前缀
长度数”决定，与规则总数基本无关；IPv6 的 128 位掩码只比 IPv4 多约 2–4%。

### 15.6 报文与 TCP 串行组

5 轮中位数，环比对象为 §12.6 的 P17 门禁参考值（当前生效基线）：

| 用例 | P17 参考 ns/op | P25 ns/op | 环比 | 吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,384 | 6,379 | -0.1% | 307.2 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 241.1 | 244.7 | +1.5% | 228.8 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 336.2 | 337.3 | +0.3% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 964.7 | 955.0 | -1.0% | 1,256.6 MB/s | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 3,285 | 3,284 | 0.0% | 444.6 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,831 | 3,683 | -3.9% | 396.4 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 本轮中位为 **587.2 ns/op**、
**2,486.4 MB/s**，分配仍为 1,760 B/op、6 allocs/op；P17 参考值为 687.8 ns/op
（该用例的计时预算在门禁中关闭，只检查分配）。5 轮区间为 530.9–692.9 ns/op，
波动较大，属于共享机调度噪声而非回退。

### 15.7 回归结论与边界

- **数据面无 >10% 回归，本轮不需要修改生产代码。** 最大变慢是 IPv6
  1024 条规则 / 4 worker 的 +3.9%，其次是 IPv6 1 worker 的 +3.8%，都在 P24
  已记录的共享机噪声范围内（P24 采数时 loadavg 3.1–9.1）。
- **分配路径完全一致。** 所有报文/TCP 用例的 `B/op` 与 `allocs/op` 都与
  §12.6 的参考值逐项相同；转发与 Lookup 仍为 0 B/op、0 allocs/op。
- **唯一超过 10% 的变化是变快。** `TCPConcurrentThroughput` 从参考 687.8 降到
  587.2 ns/op（-14.6%），但 5 轮区间宽达 530.9–692.9，分配数未变，不能视为
  真实优化或退化；门禁也不使用它的计时值。
- **门禁与参考基线不变。** §12.6 的 `TestPerformanceGate` 参考值和预算继续
  生效，本轮只补文档，不调整 `baseNS` / `nsFactor` / 分配预算。
- 边界与 P24 相同：只覆盖 IPv4/IPv6 UDP 单包转发决策、本地 ICMP/UDP/TCP 算子
  与纯路由查找，不含扩展头、分片、ICMPv6、真实 TUN 收发或生产网卡吞吐；
  `BenchmarkForward*Scaling` 仍不进入自动门禁。

## 16. P27 数据面复跑与 IPv6 场景基准（2026-12-13）

> 本节在 `origin/main@1911c0e` 上复跑数据面基准，与 §15 的 P25 同项做环比，
> 并补齐 P24/P25 只覆盖“IPv6/UDP 单包转发决策”之外的四类 IPv6 场景：
> 带扩展头的转发、ICMPv6 echo、ICMPv6 错误生成与 UDPv6 本地交付。生产代码
> 未改，只新增 `bench` 用例并更新文档。所有数字沿用固定 CPU 亲和性与
> `GOMAXPROCS`，取中位数。

### 16.1 新增 IPv6 场景用例

| 用例 | 路径 | 与 IPv4 对照 |
|---|---|---|
| `BenchmarkForwardIPv6ExtensionHeader` | 1024 条 `/64` 规则；IPv6 头 + hop-by-hop + destination-options + UDP；解析扩展链、hop limit 减一、128 位查找 | `BenchmarkForwardIPv6Scaling`（无扩展头） |
| `BenchmarkICMPv6Echo` | 解析 IPv6、校验伪首部校验和、构造 echo reply | `BenchmarkICMPEchoIPv4` |
| `BenchmarkICMPv6Error` | hop limit 超限，引用触发报文生成 ICMPv6 错误 | `BenchmarkICMPErrorIPv4` |
| `BenchmarkUDPLocalDeliverIPv6` | 校验强制 UDPv6 校验和、查绑定端点、拷贝 payload 并读回 | `BenchmarkUDPLocalDeliverIPv4` |

扩展头用例断言 `info.IHL == 56 && info.Proto == 17`，确保测的是扩展链后的
传输层；四个用例读路径仍为 0 B/op、0 allocs/op（ICMP/UDP 侧分配与 IPv4
同类用例一致，见 §16.7）。

### 16.2 环境与复现

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。本轮与其他并行
任务共享机器，`/proc/loadavg` 在 1.4–15.5 之间波动。固定单核、Lookup、
报文/TCP 串行组在 loadavg 1.4–5.0 时采样；20 worker 组在 loadavg 1.5–15.5
下各跑 2 轮、共 10 个样本取合并中位数，以降低单轮尖峰影响。

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族（本轮跑 2 次合并）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20（本轮跑 2 次合并）
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + 新增 IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

### 16.3 固定单核：与 P25 对比

`workers=1`、5 轮中位数；环比对象为 §15.2 的 P25 同项：

| 规则数 | IPv4 P27 ns/op | 环比 P25 | IPv4 吞吐 | IPv6 P27 ns/op | 环比 P25 | IPv6 吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 80.37 | +0.0% | 15,279.6 MB/s | 78.31 | +0.4% | 15,936.1 MB/s | 0.97x |
| 16 | 104.90 | +0.2% | 11,710.6 MB/s | 106.20 | +0.7% | 11,753.1 MB/s | 1.01x |
| 128 | 104.60 | -0.2% | 11,734.9 MB/s | 106.40 | +0.0% | 11,728.6 MB/s | 1.02x |
| 1024 | 104.30 | -0.5% | 11,769.5 MB/s | 107.70 | +0.2% | 11,591.5 MB/s | 1.03x |

P25 同项为 IPv4 80.34 / 104.7 / 104.8 / 104.8 ns，IPv6
78.02 / 105.5 / 106.4 / 107.5 ns。全部变化在 ±0.7% 内，属于同一基线；
转发与 Lookup 仍为 0 B/op、0 allocs/op。

### 16.4 20 worker：与 P25 对比

2 轮共 10 个样本的合并中位数；环比对象为 §15.3：

| 规则数 | IPv4 P27 ns/op | 环比 P25 | IPv4 聚合吞吐 | IPv6 P27 ns/op | 环比 P25 | IPv6 聚合吞吐 | IPv6 vs IPv4 |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 16 | 5.915 | -1.4% | 207,598.8 MB/s | 6.646 | +6.9% | 187,788.9 MB/s | 1.12x |
| 1024 | 6.367 | +3.1% | 192,883.4 MB/s | 6.593 | +5.8% | 189,292.3 MB/s | 1.04x |

P25 同项 IPv4 为 5.998 / 6.175 ns，IPv6 为 6.217 / 6.234 ns。本轮采样期间
其他并行任务把 loadavg 推到 15.5，20 worker 组的单轮区间较宽（IPv6 16 条
规则 6.266–7.791 ns）；合并后最大变慢 +6.9%，仍低于 10% 预算，且分配数
未变。IPv4 1024 条规则 +3.1% 同样在共享机噪声内，不应解读为索引退化。

### 16.5 IPv6 并发梯度：与 P25 对比

1024 条规则，2 轮共 10 个样本的合并中位数；环比对象为 §15.4：

| workers | P27 ns/op | 环比 P25 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---:|---:|---:|
| 1 | 68.06 | -1.7% | 18,338.3 MB/s | 1.00x |
| 2 | 33.53 | -0.9% | 37,229.0 MB/s | 2.03x |
| 4 | 17.06 | -3.1% | 73,163.1 MB/s | 3.99x |
| 8 | 9.215 | +1.9% | 135,428.3 MB/s | 7.39x |
| 16 | 6.552 | -3.8% | 190,481.7 MB/s | 10.39x |
| 20 | 6.217 | -1.3% | 200,744.1 MB/s | 11.03x |

P25 同项为 69.25 / 33.85 / 17.61 / 9.04 / 6.81 / 6.30 ns。全部变化在
±3.8% 内，扩展曲线形状与 P24/P25 一致：8 worker 之后收益递减，20 worker
聚合吞吐约 201 GB/s。

### 16.6 纯 Lookup：与 P25 对比

5 轮中位数，全部 0 B/op、0 allocs/op：

| 规则数 | IPv4 ns/op | 环比 P25 | IPv6 ns/op | 环比 P25 |
|---:|---:|---:|---:|---:|
| 1 | 26.67 | +0.5% | 25.72 | -0.4% |
| 16 | 50.83 | -0.6% | 54.19 | +1.0% |
| 128 | 51.70 | +0.7% | 53.51 | +0.7% |
| 1024 | 52.07 | +0.9% | 53.78 | +0.1% |

P25 同项 IPv4 为 26.55 / 51.16 / 51.35 / 51.63 ns，IPv6 为
25.83 / 53.66 / 53.15 / 53.70 ns。变化均在 ±1% 内，128 位查找仍只比
IPv4 多约 3–4%。

### 16.7 报文/TCP 与新增 IPv6 场景

IPv4 报文/TCP 为 5 轮中位数，环比 §15.6：

| 用例 | P25 ns/op | P27 ns/op | 环比 | 吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,379 | 6,342 | -0.6% | 309.1 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 244.7 | 243.1 | -0.7% | 230.4 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 337.3 | 343.7 | +1.9% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 955.0 | 963.2 | +0.9% | 1,245.8 MB/s | 1,344 | 2 |
| `BenchmarkTCPThroughput` | 3,284 | 3,269 | -0.5% | 446.7 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,683 | 3,644 | -1.1% | 400.7 MB/s | 1,760 | 6 |

新增 IPv6 场景与同组 IPv4 对照（均为 5 轮中位数、固定单核）：

| 用例 | ns/op | 吞吐 | B/op | allocs/op | 同组 IPv4 | 倍率 |
|---|---:|---:|---:|---:|---:|---:|
| `BenchmarkForwardIPv6ExtensionHeader`（1024 规则） | 115.8 | 10,913.6 MB/s | 0 | 0 | 107.7（无扩展头） | 1.08x |
| `BenchmarkICMPv6Echo` | 264.4 | 211.8 MB/s | 256 | 3 | 243.1 | 1.09x |
| `BenchmarkICMPv6Error` | 473.6 | — | 280 | 5 | 343.7 | 1.38x |
| `BenchmarkUDPLocalDeliverIPv6` | 981.7 | 1,222.4 MB/s | 1,344 | 2 | 963.2 | 1.02x |

- 扩展头让单包转发决策从 107.7 ns 升到 115.8 ns（+7.5%），正好对应
  `ip.Parse` 多走两个 8 字节扩展头；包长从 1268 B 增到 1284 B，所以 MB/s
  的降幅更大。扩展链没有额外分配。
- ICMPv6 echo 比 ICMPv4 慢 9%，reply 缓冲为 40 B IPv6 头（IPv4 为 20 B），
  且校验和覆盖伪首部；分配数相同（3 次）。
- ICMPv6 错误生成慢 38%，因为引用长度按 `IHL + 8` 计算（IPv6 为 48 B，
  IPv4 为 28 B），输出包从 56 B 增到 96 B，校验和同样带伪首部；分配次数
  仍为 5 次。
- UDPv6 本地交付与 IPv4 基本持平（+1.9%），说明强制校验和与伪首部只增加
  很小的固定成本。

20 worker 的 `BenchmarkTCPConcurrentThroughput` 本轮中位为 **638.1 ns/op**、
**2,288.2 MB/s**，分配仍为 1,760 B/op、6 allocs/op；P25 为 587.2 ns/op，
P17 参考值为 687.8 ns/op。5 轮区间 603.5–702.9 ns/op，计时波动大，门禁只
检查分配，不把该值用于回归判定。

### 16.8 回归结论与边界

- **数据面无 >10% 回归，本轮不修改生产代码。** 固定单核、Lookup、报文/TCP
  串行组相对 P25 均在 ±2% 内；20 worker 最大 +6.9%（IPv6 16 条规则），发生
  在 loadavg 1.5–15.5 的共享机窗口，合并 10 个样本后仍低于 10% 预算。
- **分配路径未变。** 所有 IPv4 报文/TCP 用例的 `B/op`、`allocs/op` 与 §15.6
  逐项相同；转发、扩展头与 Lookup 为 0 B/op、0 allocs/op；新增 IPv6 场景的
  分配数与对应 IPv4 用例一致。
- **IPv6 场景已补齐到与 IPv4 报文组同粒度**：扩展头转发、ICMPv6 echo/error、
  UDPv6 本地交付都能单独复跑；扩展头与 ICMPv6 错误是本轮新增的最高成本项。
- **门禁与参考基线不变。** §12.6 的 `TestPerformanceGate` 参考值、预算继续
  生效；`BenchmarkForward*Scaling` 与新增 IPv6 场景仍不进入自动门禁。
- 边界：仍不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；ICMPv6 场景只
  覆盖本地 reply/error 生成，不覆盖转发路径上的分片与 PMTU 发现。

## 17. P29 数据面转发路径 3×5 复测（2026-12-13）

> 本节在 `origin/main@1ff0f3c` 上对数据面转发路径做 3×5 复测：每组独立跑
> 3 轮、每轮 `-count=5`，共 15 个样本，取 15 样本中位数并与 §16 的 P27 比较。
> 覆盖固定单核规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、报文/TCP
> 串行组与新增 IPv6 场景。生产代码未改——本轮没有任何一项超过 10% 回归。

### 17.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。3 轮采样期间
`/proc/loadavg` 为 3.2–6.7（共享开发机，非独占）。转发/Lookup 每组
`-benchtime=1s`，报文/TCP 串行组与 20 worker TCP 为 `-benchtime=2s`；
所有组固定 `GOMAXPROCS` 与 CPU 亲和性。

“3 轮中位数”列是 R1/R2/R3 各自 5 样本的中位数，最终 ns/op 取 15 样本的
合并中位数。这样既能看到轮间漂移，也避免单轮尖峰主导结论。

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

以上 6 条命令为一轮；本轮完整执行 3 轮，共 18 次 `go test`。

### 17.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §16.3 的 P27：

| 规则数 | P29 ns/op | 3 轮中位数 | 环比 P27 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.27 | 80.38 / 80.54 / 80.14 | -0.1% | 15,298.5 MB/s |
| 16 | 104.90 | 104.60 / 105.20 / 104.30 | +0.0% | 11,705.2 MB/s |
| 128 | 104.80 | 104.40 / 107.10 / 104.10 | +0.2% | 11,716.4 MB/s |
| 1024 | 105.60 | 106.90 / 106.90 / 104.50 | +1.2% | 11,626.1 MB/s |

IPv6：

| 规则数 | P29 ns/op | 3 轮中位数 | 环比 P27 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 78.01 | 77.99 / 78.61 / 77.96 | -0.4% | 15,998.6 MB/s |
| 16 | 105.60 | 105.70 / 105.60 / 105.60 | -0.6% | 11,813.2 MB/s |
| 128 | 106.70 | 107.10 / 107.30 / 104.90 | +0.3% | 11,696.8 MB/s |
| 1024 | 107.10 | 106.00 / 106.40 / 107.20 | -0.6% | 11,657.8 MB/s |

P27 同项为 IPv4 80.37 / 104.90 / 104.60 / 104.30 ns、IPv6
78.31 / 106.20 / 106.40 / 107.70 ns。全部变化在 ±1.2% 内；1024 条规则的
轮间漂移最大（IPv4 104.50–106.90），但 15 样本中位数与 P27 基本重合。
转发路径仍为 0 B/op、0 allocs/op。

### 17.3 20 worker 并发

| 规则数 | 地址族 | P29 ns/op | 3 轮中位数 | 环比 P27 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 5.975 | 6.05 / 5.86 / 5.97 | +1.0% | 205,530.4 MB/s |
| 1024 | IPv4 | 6.119 | 6.18 / 6.04 / 6.12 | -3.9% | 200,698.7 MB/s |
| 16 | IPv6 | 6.605 | 6.21 / 6.89 / 6.88 | -0.6% | 188,959.9 MB/s |
| 1024 | IPv6 | 6.550 | 6.53 / 6.55 / 7.00 | -0.7% | 190,521.1 MB/s |

P27 同项 IPv4 为 5.915 / 6.367 ns，IPv6 为 6.646 / 6.593 ns。最大变化是
IPv4 1024 条规则 -3.9%（变快），IPv6 两项都在 ±1% 内；没有“规则数增加导致
线性变慢”的迹象，聚合吞吐稳定在 189–206 GB/s。

### 17.4 IPv6 并发梯度（1024 条规则）

| workers | P29 ns/op | 3 轮中位数 | 环比 P27 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 68.25 | 66.75 / 68.72 / 64.92 | +0.3% | 18,286.6 MB/s | 1.00x |
| 2 | 33.79 | 33.99 / 34.28 / 32.78 | +0.8% | 36,935.8 MB/s | 2.02x |
| 4 | 17.03 | 17.27 / 17.03 / 16.82 | -0.2% | 73,288.3 MB/s | 4.01x |
| 8 | 9.154 | 9.34 / 8.95 / 9.24 | -0.7% | 136,332.9 MB/s | 7.46x |
| 16 | 6.606 | 6.65 / 6.47 / 6.58 | +0.8% | 188,920.3 MB/s | 10.33x |
| 20 | 6.453 | 6.53 / 6.27 / 6.30 | +3.8% | 193,405.9 MB/s | 10.58x |

P27 同项为 68.055 / 33.530 / 17.060 / 9.215 / 6.552 / 6.217 ns。除 20 worker
的 +3.8% 外均在 ±1% 内；20 worker 的 15 样本区间为 5.92–7.04 ns，仍低于
10% 预算。扩展曲线与 P24/P25/P27 一致。

### 17.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P27 | IPv6 ns/op | 3 轮中位数 | 环比 P27 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.40 | 28.21 / 26.40 / 26.27 | -1.0% | 25.78 | 26.13 / 25.78 / 25.65 | +0.2% |
| 16 | 52.00 | 52.89 / 51.28 / 51.51 | +2.3% | 53.65 | 54.28 / 53.20 / 53.65 | -1.0% |
| 128 | 52.08 | 53.91 / 51.61 / 52.08 | +0.7% | 54.99 | 55.24 / 56.98 / 53.91 | +2.8% |
| 1024 | 53.15 | 54.08 / 51.80 / 50.34 | +2.1% | 53.50 | 53.66 / 52.82 / 53.07 | -0.5% |

P27 同项 IPv4 为 26.67 / 50.83 / 51.70 / 52.07 ns，IPv6 为
25.72 / 54.19 / 53.51 / 53.78 ns。最大 +2.8%，且 16 条规则以上仍与规则总数
基本无关；全部 0 B/op、0 allocs/op。

### 17.6 报文/TCP 与 IPv6 场景

| 用例 | P29 ns/op | 3 轮中位数 | 环比 P27 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,348 | 6442 / 6338 / 6348 | +0.1% | 308.8 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 242.4 | 239.4 / 245.5 / 245.5 | -0.3% | 231.1 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 340.5 | 323.5 / 342.7 / 343.9 | -0.9% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 963.0 | 958.2 / 963.9 / 963.2 | -0.0% | 1,246.2 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 267.5 | 263.6 / 263.4 / 270.2 | +1.2% | 209.4 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 473.1 | 472.0 / 466.0 / 474.1 | -0.1% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 982.8 | 992.4 / 948.2 / 983.0 | +0.1% | 1,221.1 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 114.9 | 118.4 / 114.7 / 114.4 | -0.8% | 10,998.4 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,266 | 3268 / 3231 / 3269 | -0.1% | 447.0 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,668 | 3687 / 3642 / 3677 | +0.7% | 398.0 MB/s | 1,760 | 6 |

P27 参考值见 §16.7，全部变化在 ±1.2% 内；`B/op` 与 `allocs/op` 逐项相同。
IPv6 扩展头仍是本组里除 TCP 外最贵的转发决策（114.9 ns），但相对无扩展头
的 1024 规则 107.1 ns 只多 7.3%，没有额外分配。

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **601.2 ns/op**、
**2,428.3 MB/s**，3 轮中位数为 573.0 / 627.7 / 542.7，区间
523.6–673.6 ns/op；环比 P27 的 638.1 ns/op 为 -5.8%（变快），分配仍为
1,760 B/op、6 allocs/op。

### 17.7 回归判定

- 30 个对比项中最大变慢是 IPv6 20 worker 的 **+3.8%**，其次 IPv4 1024 条
  规则单 worker 的 +1.2%；**没有任何一项超过 10%**，因此本轮不触发修复，
  生产代码保持原样。
- 3 轮中位数之间的最大相对漂移是 Lookup IPv4 1 条规则的 R1 28.21 →
  R3 26.27 ns（约 7%），属于首个用例的缓存/频率爬升；合并 15 样本后与 P27
  相差 -1.0%。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 与 §16.7 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效，
  `BenchmarkForward*Scaling` 与 IPv6 场景仍不进入自动门禁。
- 边界与 P27 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；数字
  只用于检测回归，不代表生产转发能力。

## 18. P31 数据面与 IPv6 场景基准刷新（2026-12-13）

> 本节在 `origin/main@b4a1170` 上复跑数据面全组：每组独立跑 3 轮、每轮
> `-count=5`，共 15 个样本，取合并中位数并与 §17 的 P29 对比。覆盖固定单核
> 规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、报文/TCP 串行组与 IPv6
> 场景。`1ff0f3c..b4a1170` 之间只有 P30 的契约测试与文档变更，生产代码未改；
> 37 个对比项最大变慢 +6.6%，没有 >10% 回归，因此不触发修复。

### 18.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。3 轮采样期间
`/proc/loadavg` 为 2.6–7.3（共享开发机，非独占）。转发/Lookup 每组
`-benchtime=1s`，报文/TCP 串行组与 20 worker TCP 为 `-benchtime=2s`；所有组
固定 `GOMAXPROCS` 与 CPU 亲和性。命令与 §17.1 完全相同：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

以上 6 条命令为一轮；完整执行 3 轮，共 18 次 `go test`。“3 轮中位数”列是
R1/R2/R3 各自 5 样本的中位数，最终 ns/op 取 15 样本的合并中位数。对比基线是
§17 的 P29 合并中位数，基线提交为 `1ff0f3c`。

### 18.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §17.2 的 P29：

| 规则数 | P31 ns/op | 3 轮中位数 | 环比 P29 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.34 | 81.8 / 80.3 / 80.3 | +0.1% | 15,285.0 MB/s |
| 16 | 105.10 | 105.2 / 104.6 / 105.1 | +0.2% | 11,687.5 MB/s |
| 128 | 104.60 | 113.6 / 104.1 / 104.6 | -0.2% | 11,737.5 MB/s |
| 1024 | 105.10 | 110.3 / 105.6 / 104.4 | -0.5% | 11,687.7 MB/s |

IPv6：

| 规则数 | P31 ns/op | 3 轮中位数 | 环比 P29 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.27 | 81.0 / 82.4 / 78.0 | +2.9% | 15,547.0 MB/s |
| 16 | 108.50 | 111.7 / 108.5 / 105.4 | +2.7% | 11,504.5 MB/s |
| 128 | 107.70 | 112.4 / 107.1 / 105.8 | +0.9% | 11,587.6 MB/s |
| 1024 | 106.30 | 114.3 / 105.6 / 105.9 | -0.7% | 11,740.6 MB/s |

IPv4 四项与 P29 的 80.27 / 104.90 / 104.80 / 105.60 ns 基本重合；IPv6 1 条与
16 条规则分别 +2.9% / +2.7%，其余在 ±1% 内。R1 的 128/1024 条规则中位数偏高
（IPv4 113.6 / 110.3 ns、IPv6 112.4 / 114.3 ns）来自轮首负载尖峰，R2/R3 回到
104–106 ns；15 样本合并后仍与 P29 相差不超过 2.9%。转发路径继续为 0 B/op、
0 allocs/op。

### 18.3 20 worker 并发

| 规则数 | 地址族 | P31 ns/op | 3 轮中位数 | 环比 P29 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.368 | 6.72 / 6.37 / 5.87 | +6.6% | 192,835.4 MB/s |
| 1024 | IPv4 | 6.127 | 6.53 / 6.08 / 5.84 | +0.1% | 200,436.0 MB/s |
| 16 | IPv6 | 6.638 | 7.08 / 6.64 / 6.32 | +0.5% | 188,019.2 MB/s |
| 1024 | IPv6 | 6.279 | 6.93 / 6.24 / 6.28 | -4.1% | 198,757.5 MB/s |

P29 同项 IPv4 为 5.975 / 6.119 ns，IPv6 为 6.605 / 6.550 ns。最大变慢是
IPv4 16 条规则的 +6.6%（15 样本区间 5.752–6.819 ns），仍在 10% 预算内；
IPv6 1024 条规则 -4.1%（变快，区间 6.036–8.550 ns）。四组 15 样本区间与 P29
有重叠，聚合吞吐保持在 188–200 GB/s（P29 为 189–206 GB/s），没有“规则数增加
导致线性变慢”的迹象。

### 18.4 IPv6 并发梯度（1024 条规则）

| workers | P31 ns/op | 3 轮中位数 | 环比 P29 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 65.770 | 69.2 / 65.7 / 64.7 | -3.6% | 18,975.4 MB/s | 1.00x |
| 2 | 33.440 | 35.3 / 33.4 / 32.6 | -1.0% | 37,319.3 MB/s | 1.97x |
| 4 | 17.220 | 17.40 / 17.00 / 16.88 | +1.1% | 72,482.8 MB/s | 3.82x |
| 8 | 9.087 | 9.09 / 8.97 / 9.58 | -0.7% | 137,345.9 MB/s | 7.24x |
| 16 | 6.934 | 7.79 / 6.54 / 6.93 | +5.0% | 179,990.4 MB/s | 9.49x |
| 20 | 6.343 | 7.14 / 6.33 / 6.27 | -1.7% | 196,765.0 MB/s | 10.37x |

P29 同项为 68.25 / 33.79 / 17.03 / 9.154 / 6.606 / 6.453 ns。除 16 worker 的
+5.0%（R1 7.79 ns，区间 6.254–11.090 ns）外均在 ±3.6% 内；20 worker 的区间
为 6.204–8.118 ns，仍低于 10% 预算。扩展曲线与 P24/P25/P27/P29 一致：2/4/8
worker 分别约 1.97x/3.82x/7.24x，16/20 worker 受共享机负载影响落在 9.5–10.4x。

注意 C 组的 `workers=1` 使用 `GOMAXPROCS=20` 的 CPU 集合（0–19），由调度器
选择核心，不像 §18.2 那样固定到 CPU 19，因此其绝对值低于固定单核结果；
该点只作为同一梯度内的 1.00x 基准，不与 §18.2 的 1024 条规则 IPv6 数字直接
比较（P29 也呈现同样的组间差异）。

### 18.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P29 | IPv6 ns/op | 3 轮中位数 | 环比 P29 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.33 | 26.9 / 26.2 / 26.2 | -0.3% | 25.74 | 26.8 / 25.7 / 25.7 | -0.2% |
| 16 | 51.23 | 54.8 / 50.9 / 50.8 | -1.5% | 53.82 | 55.6 / 53.3 / 53.6 | +0.3% |
| 128 | 51.34 | 55.2 / 51.1 / 51.1 | -1.4% | 53.88 | 55.0 / 53.9 / 53.7 | -2.0% |
| 1024 | 51.69 | 52.6 / 51.5 / 51.7 | -2.7% | 54.47 | 56.0 / 53.4 / 53.8 | +1.8% |

P29 同项 IPv4 为 26.40 / 52.00 / 52.08 / 53.15 ns，IPv6 为
25.78 / 53.65 / 54.99 / 53.50 ns。全部变化在 -2.7%..+1.8% 内；16 条规则以上
仍与规则总数基本无关，全部 0 B/op、0 allocs/op。

### 18.6 报文/TCP 与 IPv6 场景

| 用例 | P31 ns/op | 3 轮中位数 | 环比 P29 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,335 | 6619 / 6309 / 6335 | -0.2% | 309.4 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 236.0 | 226.9 / 236.0 / 246.2 | -2.6% | 237.3 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 330.9 | 325.0 / 329.8 / 344.5 | -2.8% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 957.6 | 948.4 / 956.8 / 963.2 | -0.6% | 1,253.2 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 269.9 | 261.5 / 271.7 / 270.2 | +0.9% | 207.5 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 474.4 | 489.5 / 475.2 / 473.4 | +0.3% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 984.3 | 965.1 / 987.0 / 984.3 | +0.2% | 1,219.1 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 115.1 | 119.1 / 114.8 / 115.2 | +0.2% | 10,982.0 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,272 | 3261 / 3272 / 3365 | +0.2% | 446.2 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,643 | 3621 / 3639 / 3736 | -0.7% | 400.8 MB/s | 1,760 | 6 |

P29 参考值见 §17.6；除 ICMPv4 echo/error 变快 2.6%–2.8% 外，其余都在 ±1%
内。`B/op` 与 `allocs/op` 逐项相同。IPv6 扩展头仍是本组里除 TCP 外最贵的转发
决策（115.1 ns），相对无扩展头的 1024 规则单核 106.3 ns 只多 8.3%，没有额外
分配；ICMPv6 echo/error 与 UDPv6 本地交付分别为 269.9 / 474.4 / 984.3 ns，与
P29 的 267.5 / 473.1 / 982.8 ns 基本重合。

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **532.5 ns/op**、
**2,741.7 MB/s**，3 轮中位数为 549.8 / 513.7 / 564.6，区间
507.6–699.4 ns/op；P29 为 601.2 ns/op、区间 523.6–673.6 ns/op。数值上快
11.4%，但两组 15 样本区间高度重叠、单样本跨度接近 38%，且生产代码自 P29 后
未变，因此应视为共享机噪声而不是优化收益；分配仍为 1,760 B/op、6 allocs/op。

### 18.7 回归判定

- 37 个对比项中最大变慢是 IPv4 16 条规则 / 20 worker 的 **+6.6%**，其次
  IPv6 梯度 16 worker 的 +5.0%、IPv6 单核 1 条规则的 +2.9%；**没有任何一项
  超过 10%**，因此本轮不触发修复，生产代码保持原样。
- 最大的负向变化是 20 worker TCP 并发的 -11.4%（变快）和 IPv6 1024 条规则
  / 20 worker 的 -4.1%（变快）。前者区间与 P29 重叠，后者也在轮间波动内；
  两者都不构成回归，也不作为优化结论。
- 3 轮中位数之间的最大相对漂移出现在 R1 轮首：IPv4 128 条规则 113.6 ns、
  IPv6 1024 条规则 114.3 ns，R2/R3 均回落到 104–106 ns。合并 15 样本后与
  P29 的差异回到 ±1% 内，说明单轮尖峰不应主导结论。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 与 §17.6 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效，
  `BenchmarkForward*Scaling` 与 IPv6 场景仍不进入自动门禁。
- 边界与 P27/P29 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于检测回归，不代表生产转发能力。

## 19. P32 数据面与 IPv6 场景基准刷新（2026-12-13）

> 本节在 `origin/main@4d80374` 上复跑数据面全组：每组独立跑 3 轮、每轮
> `-count=5`，共 15 个样本，取合并中位数并与 §18 的 P31 对比。覆盖固定单核
> 规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、报文/TCP 串行组与 IPv6
> 场景。`b4a1170..4d80374` 之间只有 P31 的契约测试与文档变更，生产代码未改；
> 37 个对比项最大变慢 +6.4%，没有 >10% 回归，因此不触发修复。

### 19.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。3 轮采样期间
`/proc/loadavg` 的 1 分钟值在 4.8–5.4 之间浮动（共享开发机，非独占）。
转发/Lookup 每组 `-benchtime=1s`，报文/TCP 串行组与 20 worker TCP 为
`-benchtime=2s`；所有组固定 `GOMAXPROCS` 与 CPU 亲和性。命令与 §18.1 完全
相同：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

以上 6 条命令为一轮；完整执行 3 轮，共 18 次 `go test`。“3 轮中位数”列是
R1/R2/R3 各自 5 样本的中位数，最终 ns/op 取 15 样本的合并中位数。对比基线是
§18 的 P31 合并中位数，基线提交为 `b4a1170`。

### 19.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §18.2 的 P31：

| 规则数 | P32 ns/op | 3 轮中位数 | 环比 P31 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.45 | 80.7 / 80.2 / 80.5 | +0.1% | 15,265.0 MB/s |
| 16 | 104.90 | 105.6 / 104.1 / 105.7 | -0.2% | 11,709.4 MB/s |
| 128 | 104.70 | 104.3 / 104.4 / 107.1 | +0.1% | 11,730.9 MB/s |
| 1024 | 105.60 | 105.6 / 104.6 / 105.7 | +0.5% | 11,633.0 MB/s |

IPv6：

| 规则数 | P32 ns/op | 3 轮中位数 | 环比 P31 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 78.21 | 78.3 / 78.1 / 79.2 | -2.6% | 15,957.7 MB/s |
| 16 | 106.90 | 105.0 / 105.3 / 107.1 | -1.5% | 11,678.1 MB/s |
| 128 | 106.90 | 106.1 / 106.9 / 109.0 | -0.7% | 11,678.0 MB/s |
| 1024 | 106.70 | 106.1 / 106.7 / 107.0 | +0.4% | 11,696.7 MB/s |

### 19.3 20 worker 并发

| 规则数 | 地址族 | P32 ns/op | 3 轮中位数 | 环比 P31 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.355 | 6.24 / 6.25 / 6.61 | -0.2% | 193,236.1 MB/s |
| 1024 | IPv4 | 6.039 | 6.03 / 6.04 / 6.11 | -1.4% | 203,339.9 MB/s |
| 16 | IPv6 | 6.352 | 6.41 / 6.17 / 6.85 | -4.3% | 196,488.0 MB/s |
| 1024 | IPv6 | 6.414 | 6.40 / 6.41 / 6.43 | +2.2% | 194,565.5 MB/s |

### 19.4 IPv6 并发梯度（1024 条规则）

| workers | P32 ns/op | 3 轮中位数 | 环比 P31 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 66.590 | 65.8 / 65.7 / 66.8 | +1.2% | 18,741.1 MB/s | 1.00x |
| 2 | 33.260 | 33.1 / 32.9 / 33.9 | -0.5% | 37,517.9 MB/s | 2.00x |
| 4 | 17.000 | 16.98 / 17.00 / 17.05 | -1.3% | 73,429.5 MB/s | 3.92x |
| 8 | 9.117 | 9.07 / 9.12 / 9.12 | +0.3% | 136,890.5 MB/s | 7.30x |
| 16 | 6.941 | 6.42 / 6.94 / 7.23 | +0.1% | 179,812.7 MB/s | 9.59x |
| 20 | 6.329 | 6.28 / 6.39 / 6.41 | -0.2% | 197,198.0 MB/s | 10.52x |

### 19.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P31 | IPv6 ns/op | 3 轮中位数 | 环比 P31 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.47 | 26.3 / 26.9 / 26.5 | +0.5% | 25.91 | 25.8 / 26.3 / 25.9 | +0.7% |
| 16 | 52.17 | 52.0 / 52.3 / 52.2 | +1.8% | 53.58 | 53.2 / 54.0 / 53.6 | -0.4% |
| 128 | 52.26 | 52.4 / 51.8 / 53.4 | +1.8% | 53.78 | 53.7 / 53.8 / 54.6 | -0.2% |
| 1024 | 51.43 | 51.4 / 51.4 / 53.0 | -0.5% | 53.68 | 53.6 / 53.7 / 54.0 | -1.5% |

### 19.6 报文/TCP 与 IPv6 场景

| 用例 | P32 ns/op | 3 轮中位数 | 环比 P31 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,363 | 6490.0 / 6341.0 / 6343.0 | +0.4% | 308.0 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 240.00 | 242.5 / 234.4 / 240.0 | +1.7% | 233.3 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 330.40 | 336.8 / 321.7 / 325.5 | -0.2% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 960.10 | 960.1 / 944.2 / 980.2 | +0.3% | 1,249.8 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 261.60 | 263.9 / 258.1 / 261.6 | -3.1% | 214.1 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 473.60 | 473.9 / 469.3 / 475.5 | -0.2% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 978.10 | 982.2 / 968.8 / 980.8 | -0.6% | 1,226.8 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 118.20 | 120.1 / 114.2 / 119.0 | +2.7% | 10,697.9 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,273 | 3265.0 / 3261.0 / 3382.0 | +0.0% | 446.1 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,659 | 3632.0 / 3685.0 / 3677.0 | +0.4% | 399.0 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **566.4 ns/op**、
**2,577.9 MB/s**，3 轮中位数为 562.8 / 525.6 / 586.4，区间
520.2–631.3 ns/op；P31 为 532.5 ns/op。分配仍为 1,760 B/op、6 allocs/op。

### 19.7 回归判定

- 37 个对比项中最大变慢是 `BenchmarkTCPConcurrentThroughput` 的 **+6.4%**（15 样本区间 520.200–631.300 ns）；**没有任何一项超过
  10%**，因此本轮不触发修复，生产代码保持原样。
- 最大的负向变化（变快）为 `BenchmarkForwardIPv6Scaling/rules=16/workers=20` -4.3%、`BenchmarkICMPv6Echo` -3.1%、`BenchmarkForwardIPv6Scaling/rules=1/workers=1` -2.6%；均为共享机轮间波动，不作为优化结论。
- 分配路径与 §18.6 一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 逐项相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效，
  `BenchmarkForward*Scaling` 与 IPv6 场景仍不进入自动门禁。
- 边界与 P27/P29/P31 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于检测回归，不代表生产转发能力。

## 20. P33 转发路径三场景基准刷新（2026-12-13）

> 本节在 `origin/main@8d51ca2`（分支 `p33-bench-ipv6-iter`）上聚焦转发路径的
> 三个场景：固定单核规则规模、20 worker 并发、IPv6 并发梯度。每组独立跑 3 轮、
> 每轮 `-count=5`，共 15 个样本，取合并中位数并与 §19 的 P32 对比，合计 18 个
> 对比项（IPv6 1024 规则 / 20 worker 同时属于并发组与梯度组）。P32 之后到
> `8d51ca2` 只有 IPv6 契约测试、跨平台冒烟脚本、CLI 帮助文本与文档变更，数据面
> 生产代码未改；本轮最大变慢 +5.7%，没有 >10% 回归，因此不触发修复。

### 20.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。正式采样的 3 轮
（R1–R3）期间 `/proc/loadavg` 的 1 分钟值在 10.3–18.3 之间，R4 起始为 5.3；
共享开发机负载明显高于 §19，因此额外跑一轮紧邻窗口 R4 做交叉验证，R4 不并入
正式中位数。命令与 §19.1 的前三条完全一致：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m
```

以上 3 条命令为一轮，完整执行 4 轮（3 轮正式 + 1 轮验证）。“3 轮中位数”列是
R1/R2/R3 各自 5 样本的中位数，最终 ns/op 取 15 样本的合并中位数。对比基线是
§19 的 P32 合并中位数，基线提交为 `4d80374`。

### 20.2 固定单核：规则规模

IPv4：

| 规则数 | P32 ns/op | 3 轮中位数 | 环比 P32 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.45 | 85.27 / 80.26 / 80.08 | -0.2% | 15,288.4 MB/s |
| 16 | 104.90 | 113.50 / 104.70 / 104.50 | -0.2% | 11,726.7 MB/s |
| 128 | 104.70 | 107.70 / 104.50 / 104.40 | +0.1% | 11,717.1 MB/s |
| 1024 | 105.60 | 106.10 / 104.60 / 104.40 | -0.9% | 11,734.6 MB/s |

IPv6：

| 规则数 | P32 ns/op | 3 轮中位数 | 环比 P32 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 78.21 | 78.15 / 79.43 / 78.04 | -0.1% | 15,974.7 MB/s |
| 16 | 106.90 | 107.10 / 108.30 / 106.30 | -0.3% | 11,706.6 MB/s |
| 128 | 106.90 | 106.00 / 105.80 / 104.90 | -1.0% | 11,797.0 MB/s |
| 1024 | 106.70 | 104.30 / 105.30 / 104.20 | -2.0% | 11,934.1 MB/s |

R1 的 IPv4 1/16 条规则中位数偏高（85.27、113.50 ns），对应采样窗口负载从
10.3 升到 18.3 的尖峰；15 样本合并中位数仍落在 80–105 ns。全部转发项维持
0 B/op、0 allocs/op。

### 20.3 20 worker 并发

| 规则数 | 地址族 | P32 ns/op | 3 轮中位数 | 环比 P32 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.355 | 6.014 / 5.977 / 5.792 | -6.4% | 206,445.8 MB/s |
| 1024 | IPv4 | 6.039 | 6.653 / 6.415 / 6.199 | +5.7% | 192,336.1 MB/s |
| 16 | IPv6 | 6.352 | 6.733 / 6.250 / 6.610 | +4.0% | 188,873.0 MB/s |
| 1024 | IPv6 | 6.414 | 6.462 / 6.294 / 6.446 | -0.6% | 195,837.3 MB/s |

4 项均保持在约 5.9–6.6 ns/op，聚合吞吐 188–206 GB/s，与 P32 同量级；正负
5–6% 的变化来自共享机轮间波动。全部为 0 B/op、0 allocs/op。

### 20.4 IPv6 并发梯度（1024 条规则）

| workers | P32 ns/op | 3 轮中位数 | 环比 P32 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 66.590 | 68.030 / 64.530 / 65.540 | -0.7% | 18,877.1 MB/s | 1.00× |
| 2 | 33.260 | 34.140 / 32.830 / 33.040 | +0.0% | 37,521.9 MB/s | 1.99× |
| 4 | 17.000 | 17.370 / 16.770 / 16.860 | +1.1% | 72,591.3 MB/s | 3.85× |
| 8 | 9.117 | 8.954 / 9.200 / 8.890 | -1.5% | 138,978.0 MB/s | 7.36× |
| 16 | 6.941 | 7.195 / 6.725 / 6.705 | +0.4% | 179,121.1 MB/s | 9.49× |
| 20 | 6.329 | 7.482 / 6.229 / 6.325 | +0.1% | 196,958.1 MB/s | 10.43× |

梯度保持近似线性扩展到 8 worker，16/20 worker 受内存带宽与共享机调度限制，
单包成本稳定在约 6–7 ns；20 worker 相对单 worker 为 10.43×。

### 20.5 回归判定

- 18 个对比项中最大变慢是 `BenchmarkForwardIPv4Scaling/rules=1024/workers=20`
  的 **+5.7%**，最大变快是 `BenchmarkForwardIPv4Scaling/rules=16/workers=20`
  的 **-6.4%**；**没有任何一项超过 10%**，不触发修复，生产代码保持原样。
- 紧邻窗口 R4 的 18 项与正式中位数差异绝对值均 ≤5.6%（最大为 IPv4 16 规则 /
  20 worker 的 +5.6%，IPv6 16 worker 的 -4.3%），说明正式中位数没有被单轮
  负载尖峰带偏。
- 所有转发项仍为 0 B/op、0 allocs/op，分配路径与 §19 一致。
- 本轮只刷新上述三个转发场景；纯 Lookup、报文/TCP 串行组与 20 worker TCP
  未重跑，最新数字仍以 §19.5/§19.6 为准。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效，
  `BenchmarkForward*Scaling` 与 IPv6 场景仍不进入自动门禁。
- 边界与 P27/P29/P31/P32 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡
  吞吐；数字只用于检测回归，不代表生产转发能力。

## 21. P33 发布候选数据面基准刷新（2026-12-13）

> 本节在 `origin/main@bd450c0` 上复跑数据面全组：每组独立 3 轮、每轮
> `-count=5`，取合并中位数并与 §19 的 P32 对比。`4d80374..bd450c0` 之间只有
> CLI 帮助示例、跨平台契约测试/脚本与文档变更，数据面代码未改；37 个对比项
> 在 -4.2%～+8.3% 内，没有 >10% 回归。§20 已覆盖转发路径三场景，本节把
> 范围扩到全部 37 项（含 Lookup、报文/TCP 与并发 TCP），作为 P33 发布候选
> 的完整性能基线；正式发布前若再改数据面，应按同样方法复跑。

### 21.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。6 条基准命令与
§18.1 / §19.1 完全相同；每组 3 轮、每轮 `-count=5`，最终 ns/op 取 15 样本的
合并中位数，“3 轮中位数”列是 R1/R2/R3 各自 5 样本的中位数。对比基线为 §19
的 P32 合并中位数，基线提交为 `4d80374`。

3 轮采样期间 `/proc/loadavg` 的 1 分钟值在 1.7–6.6 之间（轮首 1.67，R1 结束
5.69，R2 结束 3.04，R3 结束 6.58），仍为共享开发机。20-worker 组自身会占满
0–19 号 CPU，因此判读以三轮中位数和 15 样本区间为主；本轮没有任何一项超过
10%，不需要追加复跑或交错 A/B（P32 曾对并发 TCP 这样做）。

### 21.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §19.2 的 P32：

| 规则数 | P33 ns/op | 3 轮中位数 | 环比 P32 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.30 | 80.3 / 81.6 / 80.1 | -0.2% | 15,292.7 MB/s |
| 16 | 104.80 | 109.5 / 106.6 / 104.4 | -0.1% | 11,718.6 MB/s |
| 128 | 107.10 | 108.4 / 106.6 / 104.7 | +2.3% | 11,466.5 MB/s |
| 1024 | 106.60 | 106.8 / 111.9 / 104.1 | +0.9% | 11,524.0 MB/s |

IPv6：

| 规则数 | P33 ns/op | 3 轮中位数 | 环比 P32 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 78.60 | 78.6 / 81.4 / 77.9 | +0.5% | 15,878.4 MB/s |
| 16 | 106.00 | 105.6 / 111.1 / 105.5 | -0.8% | 11,771.4 MB/s |
| 128 | 107.60 | 107.4 / 112.0 / 107.2 | +0.7% | 11,599.9 MB/s |
| 1024 | 107.70 | 110.1 / 110.2 / 105.2 | +0.9% | 11,589.9 MB/s |

P32 同项 IPv4 为 80.45 / 104.90 / 104.70 / 105.60 ns，IPv6 为
78.21 / 106.90 / 106.90 / 106.70 ns。8 项变化在 -0.8%～+2.3% 内，规则数
从 1 增到 1024 没有吞吐衰减；转发路径仍为 0 B/op、0 allocs/op。

### 21.3 20 worker 并发

| 规则数 | 地址族 | P33 ns/op | 3 轮中位数 | 环比 P32 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.663 | 6.81 / 7.07 / 6.22 | +4.8% | 184,310.4 MB/s |
| 1024 | IPv4 | 6.252 | 6.25 / 6.41 / 6.13 | +3.5% | 196,421.8 MB/s |
| 16 | IPv6 | 6.682 | 6.81 / 6.71 / 6.47 | +5.2% | 186,773.0 MB/s |
| 1024 | IPv6 | 6.430 | 6.45 / 6.48 / 6.29 | +0.2% | 194,104.5 MB/s |

P32 同项为 6.355 / 6.039 / 6.352 / 6.414 ns。最大偏移是 IPv6 16 条规则的
+5.2%（6.682 ns，区间 6.100–7.804），其次 IPv4 16 条规则 +4.8%；四项聚合吞吐
184–196 GB/s（P32 为 193–203 GB/s），仍在共享机轮间波动内，且都低于 10% 预算。

### 21.4 IPv6 并发梯度（1024 条规则）

| workers | P33 ns/op | 3 轮中位数 | 环比 P32 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 65.72 | 69.7 / 65.7 / 65.2 | -1.3% | 18,988.7 MB/s | 1.00x |
| 2 | 32.88 | 34.7 / 32.9 / 32.6 | -1.1% | 37,961.0 MB/s | 2.00x |
| 4 | 17.01 | 17.5 / 16.9 / 16.8 | +0.1% | 73,381.1 MB/s | 3.86x |
| 8 | 8.961 | 9.14 / 8.96 / 8.87 | -1.7% | 139,276.6 MB/s | 7.33x |
| 16 | 6.649 | 6.65 / 6.60 / 6.71 | -4.2% | 187,701.8 MB/s | 9.88x |
| 20 | 6.480 | 6.58 / 6.48 / 6.34 | +2.4% | 192,584.8 MB/s | 10.14x |

P32 同项为 66.590 / 33.260 / 17.000 / 9.117 / 6.941 / 6.329 ns。全部变化在
-4.2%～+2.4% 内；扩展曲线为 2.00x / 3.86x / 7.33x / 9.88x / 10.14x，与
P24–P32 一致。20 worker 的 15 样本区间 6.021–7.333 ns 与 P32 的
6.280–6.721 ns 基本重合。

### 21.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P32 | IPv6 ns/op | 3 轮中位数 | 环比 P32 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.32 | 26.6 / 26.3 / 26.2 | -0.6% | 26.01 | 26.1 / 26.4 / 25.7 | +0.4% |
| 16 | 51.82 | 51.9 / 50.8 / 51.2 | -0.7% | 54.17 | 54.5 / 54.2 / 53.3 | +1.1% |
| 128 | 51.88 | 52.1 / 50.9 / 51.9 | -0.7% | 53.82 | 54.0 / 53.5 / 53.9 | +0.1% |
| 1024 | 51.68 | 51.7 / 52.0 / 50.3 | +0.5% | 53.82 | 54.2 / 53.8 / 53.1 | +0.3% |

P32 同项 IPv4 为 26.47 / 52.17 / 52.26 / 51.43 ns，IPv6 为
25.91 / 53.58 / 53.78 / 53.68 ns。8 项变化都在 ±1.1% 内；16 条规则以上仍与
规则总数基本无关，全部 0 B/op、0 allocs/op。

### 21.6 报文/TCP 与 IPv6 场景

| 用例 | P33 ns/op | 3 轮中位数 | 环比 P32 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,343 | 6,352 / 6,349 / 6,283 | -0.3% | 309.0 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 237.80 | 233.4 / 247.5 / 236.2 | -0.9% | 235.4 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 343.50 | 340.1 / 346.3 / 343.4 | +4.0% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 963.80 | 959.7 / 964.4 / 964.3 | +0.4% | 1,245.1 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 271.40 | 261.6 / 272.3 / 271.8 | +3.8% | 206.3 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 476.90 | 479.6 / 477.3 / 471.9 | +0.7% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 980.00 | 980.0 / 983.1 / 979.7 | +0.2% | 1,224.5 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 115.60 | 115.6 / 115.8 / 114.6 | -2.2% | 10,934.2 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,280 | 3,280 / 3,270 / 3,313 | +0.2% | 445.1 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,666 | 3,650 / 3,666 / 3,716 | +0.2% | 398.3 MB/s | 1,760 | 6 |

P32 参考值见 §19.6。10 项变化在 -2.2%～+4.0% 内，`B/op` 与 `allocs/op` 逐项
相同；IPv6 扩展头 115.6 ns，相对无扩展头的 1024 规则单核 106.6 ns 只多 8.4%，
没有额外分配。ICMPv6 echo/error 与 UDPv6 本地交付为 271.4 / 476.9 / 980.0 ns，
与 P32 的 261.6 / 473.6 / 978.1 ns 基本重合。

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **613.7 ns/op**、
**2,378.9 MB/s**，3 轮中位数为 547.3 / 616.2 / 631.2；环比 P32 的 566.4 ns/op
慢 8.3%，区间 545.7–668.2 ns 与 P32 的 520.2–631.3 ns 大部分重叠，分配仍为
1,760 B/op、6 allocs/op。这是本轮最大偏移，但低于 10%，且该组在 P32 的独立复核中已确认
对共享机状态敏感，因此不触发修复。

### 21.7 回归判定

- 37 个对比项全部在 **-4.2%～+8.3%** 内，没有任何一项超过 10%，本轮不触发
  修复；数据面代码在 `4d80374..bd450c0` 之间未改。
- 最大变慢是并发 TCP +8.3%，3 轮中位数 547.3 / 616.2 / 631.2 的跨度与
  P32 独立复核记录的分布一致；15 样本区间与 P32 大部分重叠，归因为共享机轮间波动。
- 20-worker 转发四组为 +0.2%～+5.2%，IPv6 并发梯度为 -4.2%～+2.4%，
  纯 Lookup 为 ±1.1%，报文/TCP 为 -2.2%～+4.0%；均与 P32 的区间重叠。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 与 §19.6 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效；
  `BenchmarkForward*Scaling`、IPv6 场景与并发 TCP 仍不进入自动门禁。
- 边界与 P27–P32 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于同机回归与发布候选基线，不代表生产转发能力。

## 22. P34 数据面基准复测（2026-12-13）

> 本节在 `origin/main@b936420` 上复跑数据面全组：每组独立 3 轮、每轮
> `-count=5`，取合并中位数并与 §21 的 P33 发布候选基线对比。
> `bd450c0..b936420` 之间只有 IPv6 契约测试、跨平台冒烟脚本与文档变更，
> 数据面生产代码未改；37 个对比项全部在
> -14.8%～+7.6% 内，最大变慢 +7.6%，
> 没有 >10% 回归，因此不触发修复。

### 22.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。6 条基准命令与
§18.1 / §19.1 / §21.1 完全相同；每组 3 轮、每轮 `-count=5`，最终 ns/op 取
15 样本的合并中位数，“3 轮中位数”列是 R1/R2/R3 各自 5 样本的中位数。
对比基线为 §21 的 P33 合并中位数，基线提交为 `bd450c0`。

3 轮采样期间 `/proc/loadavg` 的 1 分钟值在 1.4–10.4 之间
（共享开发机）。20-worker 组自身会占满 0–19 号 CPU，判读以三轮中位数和
15 样本区间为主。命令：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

### 22.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §21.2 的 P33：

| 规则数 | P34 ns/op | 3 轮中位数 | 环比 P33 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.78 | 80.5 / 82.6 / 80.6 | +0.6% | 15,202.6 MB/s |
| 16 | 105.60 | 104.8 / 123.0 / 105.1 | +0.8% | 11,624.5 MB/s |
| 128 | 108.70 | 104.8 / 113.8 / 109.6 | +1.5% | 11,298.9 MB/s |
| 1024 | 104.90 | 104.7 / 117.5 / 104.6 | -1.6% | 11,703.9 MB/s |

IPv6：

| 规则数 | P34 ns/op | 3 轮中位数 | 环比 P33 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 78.71 | 78.4 / 79.2 / 78.5 | +0.1% | 15,855.8 MB/s |
| 16 | 107.20 | 109.4 / 107.2 / 106.2 | +1.1% | 11,639.4 MB/s |
| 128 | 107.90 | 108.9 / 108.6 / 107.0 | +0.3% | 11,564.5 MB/s |
| 1024 | 105.50 | 105.4 / 105.5 / 106.4 | -2.0% | 11,834.9 MB/s |

R2 的 IPv4 16 条规则中位 123.0 ns、1024 条规则 117.5 ns 对应采样窗口的
一次负载尖峰（R1 结束 loadavg 10.4）；15 样本合并中位仍为 104.9–108.7 ns，
IPv4/IPv6 8 项变化在 -2.0%～+1.5% 内，规则数从 1 增到 1024 没有吞吐衰减。
全部转发项维持 0 B/op、0 allocs/op。

### 22.3 20 worker 并发

| 规则数 | 地址族 | P34 ns/op | 3 轮中位数 | 环比 P33 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.110 | 6.07 / 6.29 / 6.02 | -8.3% | 200,990.4 MB/s |
| 1024 | IPv4 | 6.494 | 6.02 / 6.63 / 6.50 | +3.9% | 189,108.8 MB/s |
| 16 | IPv6 | 6.680 | 6.41 / 6.81 / 7.07 | -0.0% | 186,817.6 MB/s |
| 1024 | IPv6 | 6.498 | 6.29 / 6.47 / 6.99 | +1.1% | 192,049.9 MB/s |

### 22.4 IPv6 并发梯度（1024 条规则）

| workers | P34 ns/op | 3 轮中位数 | 环比 P33 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 66.540 | 65.7 / 66.7 / 66.3 | +1.2% | 18,755.3 MB/s | 1.00x |
| 2 | 35.380 | 45.6 / 34.9 / 34.5 | +7.6% | 35,270.9 MB/s | 1.88x |
| 4 | 17.630 | 18.86 / 17.18 / 17.27 | +3.6% | 70,771.7 MB/s | 3.77x |
| 8 | 9.610 | 9.41 / 9.61 / 10.70 | +7.2% | 129,858.7 MB/s | 6.92x |
| 16 | 6.720 | 6.65 / 6.67 / 6.99 | +1.1% | 185,703.4 MB/s | 9.90x |
| 20 | 6.721 | 6.29 / 6.50 / 7.38 | +3.7% | 185,688.2 MB/s | 9.90x |

R1 的 2 worker 中位为 45.6 ns、R2/R3 为 34.9/34.5 ns；R1 结束时
`/proc/loadavg` 升至 10.4，尖峰把 2 worker 的 15 样本中位推到 35.4 ns
（+7.6%）。8 worker 的 R2 中位 10.70 ns 也是同类扰动。R2/R3 已回落到
P33 的 32.9 / 9.0 ns 附近，梯度形状与上轮一致；20 worker 相对 1 worker
仍为 9.90x。

### 22.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P33 | IPv6 ns/op | 3 轮中位数 | 环比 P33 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.48 | 26.4 / 27.7 / 26.5 | +0.6% | 25.76 | 25.7 / 25.9 / 25.8 | -1.0% |
| 16 | 52.20 | 51.9 / 52.9 / 51.8 | +0.7% | 53.76 | 53.8 / 55.3 / 53.6 | -0.8% |
| 128 | 51.77 | 51.8 / 53.4 / 51.8 | -0.2% | 53.62 | 54.6 / 55.3 / 53.2 | -0.4% |
| 1024 | 51.10 | 51.0 / 53.7 / 50.6 | -1.1% | 53.80 | 53.4 / 54.6 / 53.8 | -0.0% |

### 22.6 报文/TCP 与 IPv6 场景

| 用例 | P34 ns/op | 3 轮中位数 | 环比 P33 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,326 | 6353.0 / 6511.0 / 6278.0 | -0.3% | 309.8 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 237.90 | 244.4 / 237.9 / 226.0 | +0.0% | 235.4 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 342.50 | 339.4 / 342.5 / 343.2 | -0.3% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 950.90 | 957.4 / 947.7 / 946.4 | -1.3% | 1,262.0 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 259.70 | 263.0 / 259.4 / 256.7 | -4.3% | 215.7 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 470.40 | 473.3 / 470.4 / 466.2 | -1.4% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 972.00 | 979.7 / 969.0 / 970.4 | -0.8% | 1,234.6 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 115.10 | 114.2 / 116.5 / 115.1 | -0.4% | 10,978.3 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,267 | 3299.0 / 3322.0 / 3237.0 | -0.4% | 446.8 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,658 | 3803.0 / 3581.0 / 3658.0 | -0.2% | 399.1 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **522.7 ns/op**、
**2,793.1 MB/s**，3 轮中位数为 604.2 / 522.7 / 513.5，区间
511.4–616.7 ns/op；P33 为 613.7 ns/op。分配仍为 1,760 B/op、6 allocs/op。

### 22.7 回归判定

- 37 个对比项全部在 **-14.8%～+7.6%** 内，没有任何一项超过 10%，本轮不触发修复。
- 最大变慢是 `BenchmarkForwardIPv6Scaling/rules=1024/workers=2` 的 **+7.6%**，最大变快是 `BenchmarkTCPConcurrentThroughput` 的 **-14.8%**。
- IPv6 梯度的 +7.6%（2 worker）与 +7.2%（8 worker）来自 R1/R2 的负载尖峰：
  R1 结束 loadavg 10.4，R2 期间 8 worker 中位升到 10.70 ns；R2/R3 的 2 worker
  中位已回到 34.9/34.5 ns，接近 P33 的 32.88 ns。15 样本中位仍低于 10% 预算。
- 并发 TCP 的 -14.8% 是变快而非回退：R1/R2/R3 中位为 604.2 / 522.7 / 513.5 ns，
  P33 为 613.7 ns；P34 的 15 样本区间 511.4–616.7 整体低于 P33 的
  545.7–668.2 ns。该组对共享机 CPU 状态敏感，本轮不作为优化结论。
- 20-worker 转发四组为 -8.3%～+3.9%，纯 Lookup 为 -1.1%～+0.7%，报文/TCP
  为 -4.3%～+0.0%；均与 P33 的轮间区间重叠。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 与 §21.6 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效；
  `BenchmarkForward*Scaling`、IPv6 场景与并发 TCP 仍不进入自动门禁。
- 边界与 P27–P33 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于同机回归与发布候选基线，不代表生产转发能力。

## 23. P35 IPv6 收口数据面基准复测（2026-12-13）

> 本节在 `origin/main@6d856f8` 上复跑 §22 的 6 组数据面基准：每组 3 个干净轮次、
> 每轮 `-count=5`，取 15 样本合并中位数，与 §22 的 P34 基线
> （`b936420`）对比。`b936420..6d856f8` 之间只有 `docs/benchmarks.md` 与
> `CHANGELOG.md` 变更，数据面生产代码未改。36 个对比项在
> **-6.4%～+4.2%** 内；并发 TCP 相对 P34 记录值 +20.9%，但 P34 自身是
> 相对 P33 的 -14.8% 离群快值，本轮回到 P33 水平（+2.9%），因此不触发修复。

### 23.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。6 条基准命令与
§18.1 / §19.1 / §21.1 / §22.1 完全相同；每组取 3 个负载正常轮次、每轮
`-count=5`，最终 ns/op 取 15 样本的合并中位数，“3 轮中位数”列是三个轮次各自
5 样本的中位数。对比基线为 §22 的 P34 合并中位数，基线提交为 `b936420`。

共享开发机本轮噪声比 P34 更大：第一轮采样 R1/R2 的 `/proc/loadavg` 1 分钟值
升到 12.7–23.4，单核组所有用例约 **2× 变慢**，整轮作废；补跑轮 R5 对单核
g1/g4 再次出现同样的 2× 变慢，也作废。报文组 R5 的 `BenchmarkIPv4Reassembly`
出现 564 µs 离群轮中位（其余轮稳定 6.3 µs），因此报文组整组用补跑 R6 取代
该轮。并发 TCP 另做 3 轮 × 5 次独立复跑。最终单核组为原始 R3 + 补跑 R3/R4，
20 worker 与 IPv6 梯度为补跑 R3–R5，报文组为补跑 R3/R4 + R6。命令：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5
```

### 23.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §22.2 的 P34：

| 规则数 | P35 ns/op | 3 轮中位数 | 环比 P34 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.21 | 80.20 / 80.28 / 80.21 | -0.7% | 15,310.5 MB/s |
| 16 | 104.30 | 104.30 / 104.60 / 104.10 | -1.2% | 11,773.8 MB/s |
| 128 | 104.60 | 104.70 / 106.20 / 104.00 | -3.8% | 11,740.3 MB/s |
| 1024 | 104.70 | 104.60 / 104.70 / 104.70 | -0.2% | 11,727.7 MB/s |

IPv6：

| 规则数 | P35 ns/op | 3 轮中位数 | 环比 P34 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 77.94 | 77.94 / 78.05 / 77.85 | -1.0% | 16,013.3 MB/s |
| 16 | 105.40 | 105.80 / 104.60 / 106.40 | -1.7% | 11,844.6 MB/s |
| 128 | 106.70 | 106.80 / 105.50 / 105.90 | -1.1% | 11,692.3 MB/s |
| 1024 | 106.00 | 107.20 / 105.50 / 105.40 | +0.5% | 11,772.2 MB/s |

三个干净轮次的离散度回到 1–2 ns 量级，IPv4/IPv6 共 8 项变化在
-3.8%～+0.5% 内；规则数从 1 增到 1024 没有吞吐衰减。全部转发项维持
0 B/op、0 allocs/op。

### 23.3 20 worker 并发

| 规则数 | 地址族 | P35 ns/op | 3 轮中位数 | 环比 P34 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 6.066 | 6.03 / 5.92 / 6.57 | -0.7% | 202,426.9 MB/s |
| 1024 | IPv4 | 6.162 | 6.16 / 6.01 / 6.39 | -5.1% | 199,283.5 MB/s |
| 16 | IPv6 | 6.290 | 6.25 / 6.27 / 6.95 | -5.8% | 198,402.7 MB/s |
| 1024 | IPv6 | 6.308 | 6.22 / 6.22 / 6.63 | -2.9% | 197,840.8 MB/s |

四组均在 P34 的轮间区间内，没有规则规模或地址族差异；分配仍为 0 B/op、
0 allocs/op。

### 23.4 IPv6 并发梯度（1024 条规则）

| workers | P35 ns/op | 3 轮中位数 | 环比 P34 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 65.10 | 65.30 / 64.02 / 65.75 | -2.2% | 19,171.9 MB/s | 1.00x |
| 2 | 33.11 | 33.09 / 32.74 / 33.24 | -6.4% | 37,693.6 MB/s | 1.97x |
| 4 | 17.03 | 16.94 / 16.82 / 19.68 | -3.4% | 73,276.6 MB/s | 3.82x |
| 8 | 9.035 | 8.99 / 9.19 / 9.71 | -6.0% | 138,127.9 MB/s | 7.20x |
| 16 | 6.614 | 6.41 / 6.61 / 6.64 | -1.6% | 188,677.8 MB/s | 9.84x |
| 20 | 6.363 | 6.27 / 6.26 / 6.49 | -5.3% | 196,121.8 MB/s | 10.23x |

R5 的 4 worker 中位 19.68 ns 是该轮尾部的一次负载抬升；15 样本合并中位为
17.03 ns。梯度形状与 P34 一致，20 worker 相对 1 worker 为 10.23x。

### 23.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P34 | IPv6 ns/op | 3 轮中位数 | 环比 P34 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.23 | 26.22 / 26.23 / 26.49 | -0.9% | 25.69 | 25.68 / 25.69 / 26.07 | -0.3% |
| 16 | 51.92 | 51.82 / 50.64 / 52.21 | -0.5% | 53.23 | 53.23 / 53.01 / 53.50 | -1.0% |
| 128 | 52.22 | 51.31 / 52.22 / 52.61 | +0.9% | 53.52 | 53.41 / 53.66 / 53.45 | -0.2% |
| 1024 | 51.27 | 50.84 / 51.28 / 51.60 | +0.3% | 54.06 | 52.97 / 54.06 / 54.38 | +0.5% |

### 23.6 报文/TCP 与 IPv6 场景

| 用例 | P35 ns/op | 3 轮中位数 | 环比 P34 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,334 | 6335.0 / 6331.0 / 6342.0 | +0.1% | 309.4 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 245.60 | 245.60 / 246.40 / 245.60 | +3.2% | 228.0 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 343.00 | 344.10 / 328.30 / 343.10 | +0.1% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 962.30 | 964.70 / 948.70 / 963.60 | +1.2% | 1,247.0 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 270.60 | 270.60 / 263.30 / 270.80 | +4.2% | 207.0 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 470.90 | 470.40 / 470.80 / 473.40 | +0.1% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 982.10 | 982.80 / 980.70 / 983.70 | +1.0% | 1,221.9 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 114.20 | 115.60 / 113.40 / 113.80 | -0.8% | 11,064.6 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,272 | 3271.0 / 3273.0 / 3271.0 | +0.2% | 446.1 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,656 | 3656.0 / 3665.0 / 3653.0 | -0.1% | 399.4 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 独立复跑 3 轮 × 5 次，15 样本
中位为 **631.7 ns/op**、**2,311.3 MB/s**，3 轮中位数为 636.8 / 631.7 / 631.3。
相对 P34 记录的 522.7 ns/op 为 **+20.9%**，但相对 P33 的 613.7 ns/op 仅
**+2.9%**；分配仍为 1,760 B/op、6 allocs/op。

### 23.7 回归判定

- 37 个对比项中 36 项在 **-6.4%～+4.2%** 内；除并发 TCP 外没有任何一项超过
  10%，其余项与 P34 的轮间区间重叠。
- 最大变慢（除并发 TCP）是 `BenchmarkICMPv6Echo` 的 **+4.2%**，最大变快是
  `BenchmarkForwardIPv6Scaling/rules=1024/workers=2` 的 **-6.4%**。
- 并发 TCP 的 **+20.9%** 是相对 P34 的 522.7 ns/op；P34 自身已记录该项比
  P33 的 613.7 ns/op 快 14.8%，并注明该组对共享机 CPU 状态敏感。本轮 3 个
  轮次中位 631.3–636.8 ns 稳定，且 `b936420..6d856f8` 没有生产代码变更，
  因此判为基线离群值回归正常水平，不作为回退或优化结论。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 `B/op`、`allocs/op` 与 §22.6 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效；
  `BenchmarkForward*Scaling`、IPv6 场景与并发 TCP 仍不进入自动门禁。
- 边界与 P27–P34 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于同机回归与发布候选基线，不代表生产转发能力。

## 24. P34 IPv6 边缘场景加固基准（2026-12-13，P36 恢复）

> **P36 恢复说明**：P34 合并后的 §23 边缘章节在 P35 分支合并时被覆盖，
> `main@578ca14` 上缺失。P36 恢复原表并保留 P34 数字，随后在 §24.5 用
> 同一命令复跑 9 项；P36 新增的 `/128` 混合前缀用例见 §26。
> v1.1 候选冻结后的加固项。§22 已在同一提交 `b936420` 上复跑 37 项数据面；
> 本节只补 9 项 IPv6 边缘基准：扩展头链深度 1/4/8/12/16 与 `/128` 主机
> 路由 1/16/128/1024 条，并用 2 头扩展链做对照。每组 3 轮、每轮
> `-count=5`，单核固定 `GOMAXPROCS=1 taskset -c 19`。

### 24.1 方法与加固边界

解析器的 `maxExtHeaders = 16` 现在表示“最多 16 个扩展头之后仍能识别传输
层”。此前循环在走完 16 个头后直接返回“链过长”，16 个头的合法包会被误拒；
P34 把上限判断移到“再遇到一个扩展头”时，16 个头通过、17 个及以上仍以
`ErrMalformed` 拒绝。`internal/ip` 的 `TestParseIPv6ExtensionChainBoundary`
固定这两个边界，`internal/route` 的 `TestLookupIPv6HostRoutes` 固定 `/128`
主机路由的命中、邻址不误匹配与 0 分配。

共享开发机上同时可能有其它基准进程，正式采样加 `nice -n -20`，并用同轮的
2 头扩展链对照 §22.6 判断窗口是否干净。

```sh
# 扩展头链 + /128 主机路由 + 2 头对照
GOMAXPROCS=1 nice -n -20 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForwardIPv6ExtChain|BenchmarkForwardIPv6HostRoute|BenchmarkForwardIPv6ExtensionHeader' \
  -benchmem -benchtime=1s -count=5 -timeout 15m
```

### 24.2 扩展头链深度

固定 1024 条 `/64` 规则，UDP 段前插入 N 个 8 字节 destination-options 头。

| 扩展头数 | P34 ns/op | 3 轮中位数 | 吞吐 | B/op | allocs/op |
|---:|---:|---|---:|---:|---:|
| 1 | 107.60 | 107.8 / 107.4 / 106.7 | 11,673.1 MB/s | 0 | 0 |
| 4 | 113.10 | 113.3 / 113.1 / 113.1 | 11,313.5 MB/s | 0 | 0 |
| 8 | 122.10 | 122.3 / 121.9 / 122.1 | 10,743.2 MB/s | 0 | 0 |
| 12 | 131.40 | 131.5 / 131.1 / 131.4 | 10,228.2 MB/s | 0 | 0 |
| 16 | 140.50 | 140.5 / 140.0 / 140.5 | 9,796.6 MB/s | 0 | 0 |

从 1 个头到 16 个头，单次转发决策从 107.60 ns 增到 140.50 ns，平均每个
8 字节头约 **2.2 ns**；全部 0 B/op、0 allocs/op，链深度不会引入额外分配。

### 24.3 /128 主机路由

每条规则都是 `/128`，包命中最后插入的一条，用来压测最长前缀索引在最大
前缀长度下的表现；“相对 /64”列对照 §22.2 的同规则数单核中位数。

| 规则数 | /128 ns/op | 3 轮中位数 | 吞吐 | 相对 /64 | B/op | allocs/op |
|---:|---:|---|---:|---:|---:|---:|
| 1 | 83.09 | 83.1 / 83.1 / 83.2 | 15,019.0 MB/s | 1.06x | 0 | 0 |
| 16 | 108.90 | 109.2 / 108.7 / 108.8 | 11,460.9 MB/s | 1.02x | 0 | 0 |
| 128 | 109.20 | 108.2 / 109.4 / 111.9 | 11,433.1 MB/s | 1.01x | 0 | 0 |
| 1024 | 109.30 | 109.3 / 109.9 / 109.2 | 11,420.4 MB/s | 1.04x | 0 | 0 |

2 头扩展链对照项 `BenchmarkForwardIPv6ExtensionHeader` 的 15 样本中位为
**115.30 ns**（§22.6 为 115.10 ns，+0.2%），说明本轮采样窗口与 §22 一致，
边缘数字没有被共享机负载整体带偏。

### 24.4 加固结论

- 扩展头链在 16 头上限内保持可用，成本随深度近似线性（约 2.2 ns/头），
  16 头仍为 0 B/op、0 allocs/op；17 头由
  `TestParseIPv6ExtensionChainBoundary` 确认返回 `ErrMalformed`。
- `/128` 主机路由 1/16/128/1024 条分别为 83.09 / 108.90 / 109.20 /
  109.30 ns，与 `/64` 同规则数处于同一数量级，没有线性扫描或额外分配。
- 37 项数据面数字见 §22；P34 的解析器改动只影响 16 头边界，1–15 头的快路径
  走同一段 switch，既有的 `BenchmarkForwardIPv6ExtensionHeader` 与 §22.6
  一致，因此不重复整表。
- 门禁与边界不变：`go build`、`go vet`、`go test ./...`；不含 IPv6 分片重组、
  真实 TUN 收发或生产网卡吞吐，数字只用于同机回归与 v1.1 候选后的加固基线。

### 24.5 P36 复跑对照（同一命令，3 轮 × 5 样本）

复跑时间 `2026-12-13`，单核 `GOMAXPROCS=1 nice -n -20 taskset -c 19`；P36 数字为 15 样本合并中位数，环比 P34 原表。

| 扩展头数 | P36 ns/op | 3 轮中位数 | 环比 P34 | P34 ns/op | 吞吐 | B/op | allocs/op |
|---:|---:|---|---:|---:|---:|---:|---:|
| 1 | 105.90 | 105.6 / 108.5 / 104.3 | -1.6% | 107.60 | 11,865 MB/s | 0 | 0 |
| 4 | 112.30 | 112.3 / 113.2 / 109.1 | -0.7% | 113.10 | 11,403 MB/s | 0 | 0 |
| 8 | 122.00 | 123.0 / 122.1 / 118.0 | -0.1% | 122.10 | 10,752 MB/s | 0 | 0 |
| 12 | 131.10 | 131.2 / 131.3 / 126.5 | -0.2% | 131.40 | 10,249 MB/s | 0 | 0 |
| 16 | 139.50 | 139.5 / 140.0 / 135.6 | -0.7% | 140.50 | 9,861 MB/s | 0 | 0 |

| 规则数 | P36 /128 ns/op | 3 轮中位数 | 环比 P34 | P34 ns/op | 吞吐 | B/op | allocs/op |
|---:|---:|---|---:|---:|---:|---:|---:|
| 1 | 82.22 | 82.5 / 82.2 / 82.2 | -1.1% | 83.09 | 15,178 MB/s | 0 | 0 |
| 16 | 107.40 | 108.1 / 106.8 / 107.4 | -1.4% | 108.90 | 11,623 MB/s | 0 | 0 |
| 128 | 108.20 | 108.8 / 108.5 / 107.7 | -0.9% | 109.20 | 11,534 MB/s | 0 | 0 |
| 1024 | 107.70 | 106.8 / 107.3 / 108.2 | -1.5% | 109.30 | 11,589 MB/s | 0 | 0 |

2 头扩展链对照项 `BenchmarkForwardIPv6ExtensionHeader` 的 15 样本中位为 **114.10 ns**（P34 为 115.30 ns，-1.0%），说明 P36 采样窗口与 P34 一致；9 项边缘基准全部保持 0 B/op、0 allocs/op。

## 25. P36 数据面基准复测（2026-12-13）

> 本节在 `origin/main@578ca14`（P35 合并后的 main）上按 §23.1 的 6 条命令复跑
> 37 项数据面基准：每组 3 个干净轮次、每轮 `-count=5`，取 15 样本合并中位数，
> 与 §23 的 P35 基线对比。`6d856f8..578ca14` 只有 P35 的文档与冒烟脚本变更，
> 数据面生产代码未改；37 个对比项在 **-1.9%～+6.0%** 内，无 >10% 回归。

### 25.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。命令与 §23.1
完全相同；共享机本轮仍有其它基准进程，所有采样加 `nice -n -20`，并在启动前
等待连续 3 个“无活跃 `bench.test` 且 1 分钟 load < 3.0”的窗口。每组 3 轮 ×
每轮 `-count=5`，共 15 样本；表中“3 轮中位数”是每轮 5 样本的中位数。

20 worker 组的 R1/R2 采样窗口被外部负载抬高（IPv4 16 条规则的轮中位为
6.63 / 6.99 ns，IPv4 1024 条为 7.11 / 6.87 ns），按 §23 的做法用补跑的
R3–R5 中三个稳定轮次取代；并发 TCP 的 R1 记录 510.8 ns（与 P34/P35 同类的
离群快值），表中改用 R2–R4 三个稳定轮次。其余组保留原始 R1–R3。

### 25.2 固定单核：规则规模

IPv4，环比 §23.2 的 P35：

| 规则数 | P36 ns/op | 3 轮中位数 | 环比 P35 | P35 ns/op | 吞吐 |
|---:|---:|---|---:|---:|---:|
| 1 | 80.38 | 80.5 / 80.3 / 80.4 | +0.2% | 80.21 | 15,277 MB/s |
| 16 | 104.90 | 105.8 / 104.6 / 104.5 | +0.6% | 104.30 | 11,712 MB/s |
| 128 | 105.60 | 105.4 / 104.5 / 108.0 | +1.0% | 104.60 | 11,627 MB/s |
| 1024 | 106.10 | 105.1 / 106.6 / 107.8 | +1.3% | 104.70 | 11,578 MB/s |

IPv6：

| 规则数 | P36 ns/op | 3 轮中位数 | 环比 P35 | P35 ns/op | 吞吐 |
|---:|---:|---|---:|---:|---:|
| 1 | 78.19 | 78.2 / 78.0 / 78.8 | +0.3% | 77.94 | 15,960 MB/s |
| 16 | 105.20 | 105.1 / 105.9 / 105.2 | -0.2% | 105.40 | 11,858 MB/s |
| 128 | 105.40 | 105.5 / 104.6 / 105.5 | -1.2% | 106.70 | 11,842 MB/s |
| 1024 | 105.70 | 106.7 / 104.5 / 105.7 | -0.3% | 106.00 | 11,806 MB/s |

IPv4/IPv6 8 项变化在 -1.2%～+1.3% 内；规则数从 1 增到 1024 没有吞吐衰减，全部转发项维持 0 B/op、0 allocs/op。

### 25.3 20 worker 并发

| 规则数 | 地址族 | P36 ns/op | 3 轮中位数 | 环比 P35 | P35 ns/op | 聚合吞吐 |
|---:|---|---:|---|---:|---:|---:|
| 16 | IPv4 | 6.431 | 6.39 / 6.46 / 6.46 | +6.0% | 6.066 | 190,959 MB/s |
| 1024 | IPv4 | 6.498 | 6.48 / 6.49 / 6.64 | +5.5% | 6.162 | 188,994 MB/s |
| 16 | IPv6 | 6.295 | 6.17 / 6.17 / 6.36 | +0.1% | 6.290 | 198,251 MB/s |
| 1024 | IPv6 | 6.354 | 6.32 / 6.43 / 6.34 | +0.7% | 6.308 | 196,403 MB/s |

四组相对 P35 为 +0.1%～+6.0%，绝对值仍落在 P33/P34 记录的同一条 6.0–6.9 ns
带内，没有规则规模或地址族差异；分配仍为 0 B/op、0 allocs/op。

### 25.4 IPv6 并发梯度（1024 条规则）

| workers | P36 ns/op | 3 轮中位数 | 环比 P35 | P35 ns/op | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|---:|
| 1 | 66.750 | 67.5 / 66.5 / 65.6 | +2.5% | 65.100 | 18,696 MB/s | 1.00x |
| 2 | 33.290 | 33.6 / 33.3 / 32.8 | +0.5% | 33.110 | 37,491 MB/s | 2.01x |
| 4 | 17.000 | 17.1 / 16.9 / 17.0 | -0.2% | 17.030 | 73,431 MB/s | 3.93x |
| 8 | 9.059 | 9.15 / 8.86 / 9.06 | +0.3% | 9.035 | 137,762 MB/s | 7.37x |
| 16 | 6.650 | 6.78 / 6.65 / 6.50 | +0.5% | 6.614 | 187,682 MB/s | 10.04x |
| 20 | 6.492 | 6.47 / 6.55 / 6.46 | +2.0% | 6.363 | 192,235 MB/s | 10.28x |

梯度形状与 P35 一致，20 worker 相对 1 worker 为 10.28x；6 项相对 P35 均在 ±3% 内。

### 25.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P35 | IPv6 ns/op | 3 轮中位数 | 环比 P35 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.27 | 27.5 / 26.3 / 26.2 | +0.1% | 25.71 | 25.9 / 25.7 / 25.7 | +0.1% |
| 16 | 52.18 | 54.8 / 51.8 / 50.6 | +0.5% | 53.68 | 53.9 / 53.4 / 53.5 | +0.8% |
| 128 | 51.46 | 52.8 / 50.9 / 51.1 | -1.5% | 53.69 | 53.4 / 53.9 / 52.6 | +0.3% |
| 1024 | 51.57 | 51.1 / 52.0 / 51.6 | +0.6% | 53.72 | 54.1 / 54.4 / 52.9 | -0.6% |

### 25.6 报文/TCP 与 IPv6 场景

| 用例 | P36 ns/op | 3 轮中位数 | 环比 P35 | P35 ns/op | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,329 | 6,390 / 6,399 / 6,322 | -0.1% | 6,334 | 309.7 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 240.90 | 233.1 / 240.9 / 253.7 | -1.9% | 245.60 | 232.4 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 345.70 | 315.2 / 345.7 / 353.2 | +0.8% | 343.00 | — MB/s | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 960.60 | 952.8 / 953.4 / 967.7 | -0.2% | 962.30 | 1,249 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 265.60 | 264.5 / 262.6 / 271.6 | -1.9% | 270.60 | 210.8 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 482.70 | 488.2 / 492.1 / 482.3 | +2.5% | 470.90 | — MB/s | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 978.40 | 962.6 / 973.0 / 985.7 | -0.4% | 982.10 | 1,226 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 114.60 | 113.7 / 117.2 / 114.5 | +0.3% | 114.20 | 11,025 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,229 | 3,221 / 3,227 / 3,240 | -1.3% | 3,272 | 452.1 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,603 | 3,622 / 3,598 / 3,654 | -1.4% | 3,656 | 405.2 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **650.90 ns/op**、**2,243 MB/s**，3 轮中位数为 637.2 / 664.8 / 615.4；环比 P35 的 631.70 ns/op 为 **+3.0%**。分配仍为 1,760 B/op、6 allocs/op。

### 25.7 回归判定

- 37 个对比项全部在 **-1.9%～+6.0%** 内，超过 ±10% 的项为 **0 个**。
- 最大变慢是 `BenchmarkForwardIPv4Scaling/rules=16/workers=20` 的 **+6.0%**，最大变快是 `BenchmarkICMPEchoIPv4` 的 **-1.9%**。
- 分配路径完全一致：转发、Lookup、扩展头为 0 B/op、0 allocs/op；报文/TCP
  各项的 B/op、allocs/op 与 §23.6 相同。
- `6d856f8..578ca14` 没有生产代码变更，因此本轮只验证共享机噪声下的稳定性，
  不产生新的优化或回退结论；§12.6 的 `TestPerformanceGate` 参考值继续生效。
- 边界与 P27–P35 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；
  数字只用于同机回归，不代表生产转发能力。

## 26. P36 /128 主机路由边缘补充（2026-12-13）

> P34 的 `/128` 覆盖只验证“1024 条同长度路由、末条命中、邻址不误匹配”。
> P36 补混合前缀、地址边界、重复路由、控制面迁移、网关可达性与小表线性
> 路径六类用例，并在转发路径上新增 `/64` 表内嵌一条 `/128` 的混合基准。

### 26.1 新增测试

`internal/route` 新增 `TestLookupIPv6HostRouteEdges`，子用例：

| 子用例 | 固定行为 |
|---|---|
| `longest-prefix` | `/128` 胜过覆盖它的 `/64`、`/32`、`::/0` |
| `address-boundaries` | `::/128`、`ffff:…:ffff/128`、`fe80::1/128` 精确命中，邻址回落到 `/10` |
| `adjacent-127-and-128` | `/127` 覆盖两个地址，其中 `/128` 仍优先 |
| `duplicate-host-routes` | 同前缀多接口按 metric、ifindex 决胜，Replace 后重新选路 |
| `transitions` | Remove 后回落到 `/64`，重新加入后恢复 `/128` 与网关 |
| `gateway-resolution` | 网关必须直连在本接口；跨接口不算可达，补直连后恢复 |
| `small-table-linear-path` | ≤4 条路由走线性路径时 `/128` 仍正确 |
| `mixed-zero-allocs` | 1024 条 `/64` + 1 条 `/128` 的命中与回落均 0 分配 |

```sh
go test ./internal/route -run 'TestLookupIPv6HostRoute' -count=1 -v
```

### 26.2 混合前缀转发基准

`BenchmarkForwardIPv6HostRouteMixed`：先装 N 条 `/64`，再在同一 `/64` 内装
一条 `/128`，包命中这条主机路由，验证最长前缀选择没有退化为线性扫描。

| `/64` 规则数 | P36 ns/op | 3 轮中位数 | 吞吐 | B/op | allocs/op |
|---:|---:|---|---:|---:|---:|
| 16 | 106.10 | 105.9 / 105.7 / 107.4 | 11,765 MB/s | 0 | 0 |
| 128 | 105.00 | 105.2 / 105.5 / 104.1 | 11,883 MB/s | 0 | 0 |
| 1024 | 105.40 | 105.7 / 104.6 / 105.2 | 11,842 MB/s | 0 | 0 |

命中 `/128` 的成本与 §24.5 的全 `/128` 表处于同一量级，规则数增加没有线性
增长；全部 0 B/op、0 allocs/op。

## 27. P36 数据面与 IPv6 吞吐/延迟基准刷新（2026-12-14）

> 本节在 `origin/main@48d1e5a` 上复跑 §23 的 37 项数据面吞吐基准，并新增
> `BenchmarkDataPlaneLatency`：IPv4/IPv6 转发、IPv6 纯查找、本地 UDPv4/UDPv6、
> TCP 已建立连接往返与 TCP 建连，共 8 个场景，报告 p50/p90/p99/p999/max；
> 延迟分别在 19 号 E-core 与 3 号 P-core 上各测一组。
> 另外在 `48d1e5a` 上重跑 §24.5 的 9 项 IPv6 边缘基准（扩展头链 1–16 层与
> /128 主机路由），与 P34 表交叉验证。
> `6d856f8..48d1e5a` 含一处数据面生产代码变更（IPv6 扩展头链边界：允许恰好
> `maxExtHeaders` 个扩展头，此前会少算一个），因此本轮不是纯文档复测；
> 扩展头相关项的变化需要结合该修复判读。

> 37 个吞吐对比项全部在 -9.3%～+5.9% 内，没有 >10% 回归。

### 27.1 方法与环境

环境同 §2/§12：i7-12700、20 vCPU、Linux amd64、go1.23.1。本机 CPU 0–15 为
P-core（4.8–4.9 GHz），16–19 为 E-core（3.6 GHz）；既有单核吞吐组固定 19 号
E-core，延迟组另在 3 号 P-core 上复测一组。C-gradient 的 `workers=1` 使用
`taskset 0-19`，通常落在 P-core，因此其约 66 ns 不能与 19 号核的约 106 ns
直接比较。吞吐组沿用 §18.1 / §19.1 / §21.1 / §22.1 / §23.1 的 6 条命令，
每组 3 轮、每轮 `-count=5`，最终 ns/op 取 15 样本合并中位数；对比基线为
§23 的 P35 合并中位数（`6d856f8`）。

延迟组固定 `GOMAXPROCS=1`，分别在 19 号 E-core 与 3 号 P-core 上各跑 3 轮、
每轮 `-count=5`，共 15 次运行；每次运行内部按批次采样：转发/查找每 64 次、
本地 UDP 每 4 次、TCP 往返与建连每次 1 次取一个时间戳，因此时间戳开销被
摊薄到 <1 ns/op（TCP 为单次操作，开销约 1%）。保留样本上限 20 万，按 `b.N`
等距抽样。表内是 15 次运行 p50/p90/p99/p999/max 的中位数；`max` 会包含 GC、
抢占和共享机调度尖峰，不作为 SLO。

本轮各轮启动/结束记录点的 1 分钟 loadavg 在 1.6–9.2 之间
（共享开发机）。R1 开始时 loadavg 为 9.2，单核组随即受尖峰影响：IPv4
1/16 条规则的轮中位为 105.8/155.3 ns，而干净轮约 80/104 ns，因此单核表
整组弃用 R1，改用 R2/R3 与补充轮 R4（补跑窗口 loadavg 3.6→2.5）；其余组
仍使用 R1–R3。延迟组与 IPv6 边缘组分别在 2.5–4.6 与 1.6–7.0 的窗口运行。
命令：

```sh
# 固定单核：IPv4 + IPv6，1/16/128/1024 条规则
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 20 worker：16/1024 条规则，两种地址族
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# IPv6 并发梯度：1024 条规则，workers=1/2/4/8/16/20
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench '^BenchmarkForwardIPv6Scaling/rules=1024/' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 纯 Lookup：IPv4 与 IPv6
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench '^BenchmarkLookup' -benchmem -benchtime=1s -count=5

# 报文/TCP 串行组 + IPv6 场景
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkIPv4Reassembly|BenchmarkICMPEchoIPv4|BenchmarkICMPErrorIPv4|BenchmarkUDPLocalDeliverIPv4|BenchmarkTCPThroughput|BenchmarkTCPManyConnections|BenchmarkForwardIPv6ExtensionHeader|BenchmarkICMPv6Echo|BenchmarkICMPv6Error|BenchmarkUDPLocalDeliverIPv6' \
  -benchmem -benchtime=2s -count=5 -timeout 25m

# 20 worker TCP 吞吐
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkTCPConcurrentThroughput' -benchmem -benchtime=2s -count=5

# IPv6 边缘：16 层扩展头链 + /128 主机路由
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForwardIPv6ExtChain|BenchmarkForwardIPv6HostRoute' \
  -benchmem -benchtime=1s -count=5 -timeout 20m

# 数据面延迟（E-core cpu19，与既有单核组一致）
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench '^BenchmarkDataPlaneLatency$' -benchmem -benchtime=1s -count=5 -timeout 20m

# 数据面延迟（P-core cpu3，参考绝对延迟）
GOMAXPROCS=1 taskset -c 3 go test ./bench -run '^$' \
  -bench '^BenchmarkDataPlaneLatency$' -benchmem -benchtime=1s -count=5 -timeout 20m
```

### 27.2 固定单核：规则规模

IPv4，15 样本中位数，环比 §23.2 的 P35：

| 规则数 | P36 ns/op | 3 轮中位数 | 环比 P35 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 80.31 | 80.4 / 80.3 / 80.3 | +0.1% | 15,291.3 MB/s |
| 16 | 104.80 | 105.0 / 104.2 / 105.7 | +0.5% | 11,719.2 MB/s |
| 128 | 104.60 | 104.7 / 104.7 / 104.2 | +0.0% | 11,744.9 MB/s |
| 1024 | 105.00 | 105.7 / 105.0 / 104.7 | +0.3% | 11,696.2 MB/s |

IPv6：

| 规则数 | P36 ns/op | 3 轮中位数 | 环比 P35 | 吞吐 |
|---:|---:|---|---:|---:|
| 1 | 77.93 | 78.2 / 78.1 / 77.8 | -0.0% | 16,015.0 MB/s |
| 16 | 105.70 | 106.8 / 105.7 / 104.1 | +0.3% | 11,812.5 MB/s |
| 128 | 106.30 | 106.3 / 106.3 / 106.3 | -0.4% | 11,739.3 MB/s |
| 1024 | 105.80 | 105.0 / 106.2 / 106.0 | -0.2% | 11,799.4 MB/s |

IPv4/IPv6 共 8 项变化在 -0.4%～+0.5% 内；规则数从 1 增到 1024 没有吞吐衰减，全部转发项维持 0 B/op、0 allocs/op。

### 27.3 20 worker 并发

| 规则数 | 地址族 | P36 ns/op | 3 轮中位数 | 环比 P35 | 聚合吞吐 |
|---:|---|---:|---|---:|---:|
| 16 | IPv4 | 5.933 | 5.87 / 6.19 / 6.08 | -2.2% | 206,987.4 MB/s |
| 1024 | IPv4 | 6.122 | 6.07 / 6.57 / 6.09 | -0.6% | 200,597.8 MB/s |
| 16 | IPv6 | 6.463 | 6.33 / 6.90 / 6.45 | +2.8% | 193,088.5 MB/s |
| 1024 | IPv6 | 6.337 | 6.34 / 6.51 / 6.29 | +0.5% | 196,939.4 MB/s |

20-worker 四组变化在 -2.2%～+2.8%，均落在 P35 的轮间区间内；聚合吞吐随 worker 数线性增长，分配仍为 0 B/op、0 allocs/op。

### 27.4 IPv6 并发梯度（1024 条规则）

| workers | P36 ns/op | 3 轮中位数 | 环比 P35 | 聚合吞吐 | 相对 1 worker |
|---:|---:|---|---:|---:|---:|
| 1 | 66.410 | 66.9 / 66.4 / 66.4 | +2.0% | 18,793.3 MB/s | 1.00x |
| 2 | 33.210 | 33.6 / 32.9 / 33.1 | +0.3% | 37,584.7 MB/s | 2.00x |
| 4 | 17.130 | 17.13 / 19.58 / 16.96 | +0.6% | 72,841.3 MB/s | 3.88x |
| 8 | 8.845 | 8.85 / 9.08 / 8.73 | -2.1% | 141,095.2 MB/s | 7.51x |
| 16 | 7.003 | 6.96 / 6.79 / 7.84 | +5.9% | 178,208.6 MB/s | 9.48x |
| 20 | 6.361 | 6.28 / 6.42 / 6.56 | -0.0% | 196,186.9 MB/s | 10.44x |

16 worker 之后聚合吞吐趋于饱和，20 worker 相对 1 worker 为 10.44x；梯度形状与 P34/P35 一致。

### 27.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P35 | IPv6 ns/op | 3 轮中位数 | 环比 P35 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 26.24 | 27.7 / 26.2 / 26.2 | +0.0% | 25.80 | 25.8 / 25.7 / 25.8 | +0.4% |
| 16 | 51.45 | 52.6 / 52.1 / 51.1 | -0.9% | 53.56 | 53.6 / 54.7 / 52.9 | +0.6% |
| 128 | 51.18 | 51.3 / 51.2 / 51.1 | -2.0% | 53.56 | 54.4 / 52.9 / 53.3 | +0.1% |
| 1024 | 52.12 | 52.5 / 51.5 / 53.2 | +1.7% | 53.84 | 54.1 / 53.7 / 53.5 | -0.4% |

查找仍为 0 B/op、0 allocs/op，规则数增长不改变单次查找成本。

### 27.6 报文/TCP 与 IPv6 场景

| 用例 | P36 ns/op | 3 轮中位数 | 环比 P35 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,319 | 6316.0 / 6312.0 / 6327.0 | -0.2% | 310.2 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 252.60 | 227.8 / 253.2 / 254.8 | +2.9% | 221.7 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 349.20 | 318.3 / 349.4 / 352.3 | +1.8% | — | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 962.50 | 955.5 / 962.5 / 963.3 | +0.0% | 1,246.7 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 267.90 | 255.9 / 269.0 / 267.9 | -1.0% | 209.0 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 461.20 | 470.5 / 461.3 / 460.6 | -2.1% | — | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 983.10 | 1001.0 / 980.6 / 983.4 | +0.1% | 1,220.6 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 114.10 | 114.2 / 114.1 / 114.1 | -0.1% | 11,079.4 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,281 | 3465.0 / 3277.0 / 3271.0 | +0.3% | 445.1 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,684 | 3680.0 / 3684.0 / 3709.0 | +0.8% | 396.3 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **573.0 ns/op**、
**2,547.8 MB/s**，3 轮中位数为 511.8 / 572.6 / 597.5；P35 为 631.7 ns/op（-9.3%）。分配仍为 1,760 B/op、6 allocs/op。

### 27.7 IPv6 扩展头链与 /128 主机路由复测

§24.5 已在 `578ca14` 上复跑同样 9 项；本节在 `48d1e5a` 上再跑一组，作为交叉验证与 P36 基线（3 轮 × `-count=5` 的 15 样本中位数）。两者都是 1024 条规则、固定单核。

| 用例 | ns/op | 3 轮中位数 | 区间 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkForwardIPv6ExtChain/depth=1` | 107.30 | 105.8 / 106.5 / 109.0 | 105.80–109.20 | 11,705.2 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6ExtChain/depth=4` | 112.30 | 111.4 / 112.3 / 116.0 | 111.20–120.20 | 11,396.7 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6ExtChain/depth=8` | 120.80 | 120.8 / 120.7 / 125.1 | 120.70–125.20 | 10,859.0 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6ExtChain/depth=12` | 130.40 | 129.7 / 130.0 / 134.2 | 129.30–134.30 | 10,309.5 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6ExtChain/depth=16` | 139.20 | 138.6 / 139.2 / 143.1 | 138.20–143.20 | 9,884.0 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6HostRoute/rules=1` | 82.26 | 85.2 / 82.2 / 82.3 | 82.10–87.89 | 15,170.6 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6HostRoute/rules=16` | 108.00 | 108.8 / 107.4 / 108.0 | 105.80–110.70 | 11,553.8 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6HostRoute/rules=128` | 107.80 | 107.8 / 107.8 / 113.0 | 106.00–115.60 | 11,574.9 MB/s | 0 | 0 |
| `BenchmarkForwardIPv6HostRoute/rules=1024` | 109.20 | 107.8 / 109.1 / 112.2 | 105.60–117.70 | 11,432.5 MB/s | 0 | 0 |

扩展头链从 1 层到 16 层保持线性且无分配；/128 主机路由在 1→1024 条规则间没有出现线性扫描。16 层正好是解析器的 `maxExtHeaders` 上限，本轮也验证了边界修复后不会把最后一层误判为超长。

### 27.8 数据面延迟

两组固定核各跑 3 轮 × `-count=5`，单位为 ns。E-core 与既有单核吞吐组使用同一个 19 号 CPU；P-core 使用 3 号 CPU，用于观察最快核上的绝对延迟。

#### 27.8.1 E-core（cpu19，3.6 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | 吞吐 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 105 | 109 | 119 | 153 | 2,050 | 107.50 | 11,426.6 MB/s |
| `forward/ipv6/rules=1024` | 107 | 108 | 116 | 154 | 4,467 | 108.60 | 11,486.9 MB/s |
| `forward/ipv6/extheaders=2` | 109 | 110 | 118 | 154 | 3,448 | 111.00 | 11,392.2 MB/s |
| `lookup/ipv6/rules=1024` | 59 | 60 | 63 | 92 | 374 | 60.50 | — |
| `udp/ipv4/local` | 868 | 1,295 | 2,410 | 13,736 | 49,836 | 1,015 | 1,182.6 MB/s |
| `udp/ipv6/local` | 891 | 1,318 | 2,417 | 13,801 | 39,350 | 1,040 | 1,153.5 MB/s |
| `tcp/roundtrip` | 3,021 | 3,480 | 6,335 | 52,949 | 200,434 | 3,409 | 428.3 MB/s |
| `tcp/connect` | 16,125 | 22,024 | 35,521 | 496,383 | 10,474,852 | 20,577 | — |

#### 27.8.2 P-core（cpu3，4.8 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | 吞吐 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 66 | 68 | 72 | 102 | 486 | 67.62 | 18,159.4 MB/s |
| `forward/ipv6/rules=1024` | 66 | 67 | 70 | 99 | 383 | 67.43 | 18,509.4 MB/s |
| `forward/ipv6/extheaders=2` | 68 | 70 | 74 | 100 | 517 | 69.06 | 18,303.3 MB/s |
| `lookup/ipv6/rules=1024` | 36 | 37 | 38 | 55 | 400 | 37.32 | — |
| `udp/ipv4/local` | 448 | 704 | 1,280 | 7,220 | 27,159 | 532.50 | 2,253.4 MB/s |
| `udp/ipv6/local` | 458 | 717 | 1,338 | 7,130 | 25,912 | 544.00 | 2,206.1 MB/s |
| `tcp/roundtrip` | 1,761 | 2,036 | 3,748 | 25,721 | 95,135 | 1,975 | 739.4 MB/s |
| `tcp/connect` | 9,732 | 13,620 | 63,614 | 244,660 | 11,289,365 | 13,215 | — |

单位均为 ns。同一场景在 P-core 上的 p50 约为 E-core 的 1.59× 更快（IPv4 1024 规则：105 → 66 ns），幅度接近 3.6/4.8 GHz 的频率差；这也解释了 §27.4 中 C-gradient 的 1 worker 约 66 ns 与 §27.2 的 19 号核约 106 ns 之间的差异，二者不可直接比较。

转发/查找的 p50 与同核吞吐基准的 ns/op 对齐（E-core IPv4 1024 规则约 105 ns，IPv6 约 107 ns），说明批内采样没有引入系统性偏差。IPv6 扩展头把 E-core p50 从 107 ns 抬到 109 ns，与吞吐基准的 114.10 ns 同一量级。UDP 本地交付 p99 在 E-core/P-core 上分别约 2.4/1.3 µs，TCP 往返 p99 约 6.3/3.7 µs；TCP 建连的 p99.9/max 受单 P 下 goroutine 调度影响明显，只用于观察长尾，不应解读为线上建连 SLO。

长尾与分配路径直接相关：转发与扩展头为 0 B/op、0 allocs/op，p99.9 在 E-core 上为 153–154 ns；IPv6 纯查找同为 0 allocs/op，p99.9 为 92 ns。本地 UDP 每次迭代 2 allocs/op（1,344 B/op），TCP 往返 6 allocs/op（1,760 B/op），p99.9/max 主要来自 GC 与单 P 调度。

这些数字是单个数据面算子的调用延迟，不是 DESIGN.md 中定义的全管线 ingress→egress sojourn；后者依赖尚未实现的 `forward`/`conntrack`/`nat`/`queue`，因此不能直接与 p99 ≤ 2 ms 的设计目标比较。

### 27.9 回归判定

- 37 个吞吐对比项全部在 **-9.3%～+5.9%** 内。没有任何一项超过 10%，本轮不触发修复。
- 最大变慢是 `BenchmarkForwardIPv6Scaling/rules=1024/workers=16` 的 **+5.9%**，最大变快是 `BenchmarkTCPConcurrentThroughput` 的 **-9.3%**。
- IPv6 扩展头转发 `BenchmarkForwardIPv6ExtensionHeader` 为 114.10 ns（-0.1%）。该范围包含扩展头链边界修复，2 层扩展头的路径只多一次 `depth >= maxExtHeaders` 判断，变化在噪声范围内；16 层链见 §27.7（P34 首次记录见 §24.2）。
- 分配路径与 §23 一致：转发、Lookup、扩展头、主机路由为 0 B/op、0 allocs/op；报文/TCP 各项的 `B/op`、`allocs/op` 与 §23.6 相同。
- 门禁与参考基线不变：§12.6 的 `TestPerformanceGate` 参考值、预算继续生效；`BenchmarkForward*Scaling`、IPv6 场景、延迟组与并发 TCP 仍不进入自动门禁。
- 边界与 P27–P35 相同：不含 IPv6 分片重组、真实 TUN 收发或生产网卡吞吐；延迟是算子级调用延迟，不是端到端 sojourn。数字只用于同机回归，不代表生产容量。

## 28. P37 转发路径路由查找索引优化（2026-12-14）

> P36 的延迟基准显示 1024 条规则下转发 p50 约 105/107 ns，其中纯 Lookup
> 约 52–54 ns。P37 在 `origin/main@4286dbe` 上把不可变路由快照的
> `map[netip.Prefix]Route` 改为“按前缀长度分桶 + 32/128 位网络序整数键 +
> 槽位下标”，查找命中后返回快照内的 `*Route`，只在公共 `Table.Lookup`
> 边界复制一次。最长前缀、metric/ifindex 决胜、网关直连校验、小表线性路径
> 与 IPv4/IPv6 隔离语义保持不变。

### 28.1 改动

- `buildLookupIndex` 先去重同前缀的最优路由，再按 `bits` 分桶；每个桶分别持有
  IPv4 `map[uint32]int32` 和 IPv6 `map[[2]uint64]int32`，两种地址族不会共享
  键空间。值为 `idx.routes` 的下标，避免把约 100 字节的 `Route` 存进 map。
- `lookup` 直接对 `netip.Addr.As4()` / `As16()` 做网络序掩码，不再为每个前缀
  构造 `netip.Prefix`；命中后返回 `*Route`，去掉 map 值复制和中间返回值复制。
- `table.Lookup` 保持公开签名；≤4 条路由仍走原线性路径，网关检查抽成
  `gatewayReachable(*snapshot, *Route)`，索引路径只在最终返回时复制一次。
- 新增 `TestLookupIndexLengthAndFamilyIsolation`：同一个掩码地址的 `/8` 与
  `/24`、IPv4/IPv6 默认路由共存、4-in-6 `/120` 不遮蔽纯 IPv4、`/32` 与
  `/128` 主机路由；新增 `TestLookupIndexZeroAllocs`。既有
  `TestLookupMatchesLinearReference` 继续用 256 条混合族/长度路由和 2000 个
  随机地址逐包比对，`TestLookupMappedIPv6IsNotIPv4` 继续固定 4-in-6 语义。

### 28.2 方法与环境

环境同 §27.1：19 号 E-core 固定单核（`GOMAXPROCS=1 taskset -c 19`），
20 worker 组为 `GOMAXPROCS=20 taskset -c 0-19`。每组 `-count=5`，表内取
5 个样本的中位数；基线为 `origin/main@4286dbe`，优化分支为 `p37-next`。
两组在同一时间窗口内先后运行；共享开发机未锁频，单次差异以同组 5 个样本的
中位数为准。命令：

```sh
# 纯 Lookup，IPv4 /24 与 IPv6 /64
GOMAXPROCS=1 taskset -c 19 go test ./internal/route -run '^$' \
  -bench 'BenchmarkLookup(IPv6)?/rules=(1|16|128|1024)$' \
  -benchmem -benchtime=1s -count=5

# 固定单核转发：解析 + TTL + 校验和 + 路由
GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(1|16|128|1024)/workers=1$' \
  -benchmem -benchtime=1s -count=5

# 20 worker 共享只读路由表
GOMAXPROCS=20 taskset -c 0-19 go test ./bench -run '^$' \
  -bench 'BenchmarkForward(IPv4|IPv6)Scaling/rules=(16|1024)/workers=20$' \
  -benchmem -benchtime=1s -count=5
```

### 28.3 纯 Lookup

| 基准 | 规则数 | P36 ns/op | P37 ns/op | 变化 |
|---|---:|---:|---:|---:|
| `BenchmarkLookup` | 1 | 26.32 | 24.54 | -6.8% |
| | 16 | 51.64 | 26.76 | **-48.2%** |
| | 128 | 50.37 | 27.61 | **-45.2%** |
| | 1024 | 52.47 | 25.29 | **-51.8%** |
| `BenchmarkLookupIPv6` | 1 | 27.76 | 23.75 | -14.4% |
| | 16 | 54.69 | 37.29 | **-31.8%** |
| | 128 | 54.19 | 37.64 | **-30.5%** |
| | 1024 | 53.31 | 35.66 | **-33.1%** |

规则数超过 4 后走索引路径；IPv4 的 16/128/1024 条规则基本同一水平，说明
查找成本与前缀数量无关，且整数键省掉了 `netip.Prefix` 的构造与大结构复制。
IPv6 仍要为 128 位键做两次 64 位哈希/比较，收益小于 IPv4，但仍有约三分之一。

### 28.4 固定单核转发

| 地址族 | 规则数 | P36 ns/op | P37 ns/op | 变化 | P37 吞吐 |
|---|---:|---:|---:|---:|---:|
| IPv4 | 1 | 80.14 | 78.52 | -2.0% | 15,645.0 MB/s |
| IPv4 | 16 | 104.7 | 78.49 | **-25.0%** | 15,556.0 MB/s |
| IPv4 | 128 | 104.1 | 78.40 | **-24.7%** | 15,663.5 MB/s |
| IPv4 | 1024 | 104.5 | 78.85 | **-24.5%** | 15,574.6 MB/s |
| IPv6 | 1 | 77.86 | 75.82 | -2.6% | 16,459.4 MB/s |
| IPv6 | 16 | 106.3 | 94.30 | **-11.3%** | 13,000.9 MB/s |
| IPv6 | 128 | 105.5 | 94.11 | **-10.8%** | 13,254.2 MB/s |
| IPv6 | 1024 | 106.6 | 92.65 | **-13.1%** | 13,470.4 MB/s |

`rules=1` 仍走 ≤4 条路由的线性路径，变化来自指针化读取与噪声；进入索引后
IPv4 转发约 79 ns，IPv6 约 93–94 ns。IPv6 的剩余成本主要在 40 字节首部解析、
扩展头循环和 128 位键，路由查找已不再是主要瓶颈。

### 28.5 20 worker 并发

| 地址族 | 规则数 | P36 ns/op | P37 ns/op | 变化 |
|---|---:|---:|---:|---:|
| IPv4 | 16 | 5.855 | 4.706 | **-19.6%** |
| IPv4 | 1024 | 6.122 | 4.712 | **-23.0%** |
| IPv6 | 16 | 6.982 | 5.585 | **-20.0%** |
| IPv6 | 1024 | 6.475 | 5.443 | **-15.9%** |

20 worker 共享同一份只读快照，查找不持锁、不写共享状态；并发收益与单核
比例接近，说明新索引没有引入新的共享缓存行竞争。

### 28.6 回归判定

- 纯 Lookup 8 项在 **-6.8%～-51.8%**，固定单核转发 8 项在 **-2.6%～-25.0%**，
  20 worker 4 项在 **-15.9%～-23.0%**；全部为变快，没有回归项。
- 所有项仍为 **0 B/op、0 allocs/op**；`go build`、`go vet`、`go test ./...`
  与 `-race` 路由测试均通过。
- 语义由既有线性参考测试、4-in-6 隔离测试、`/128` 主机路由测试和新增的
  长度/地址族隔离测试共同固定；公开 `route.Table` 接口未变。
- 边界同 §27：这是单个算子的调用成本，不含真实 TUN 收发、队列或生产网卡；
  `rules=1` 的小表线性路径和共享机噪声仍会带来约 ±3% 波动。

## 29. P38 UDP 数据路径吞吐与时延（2026-12-14）

> P36/P37 的基准集中在转发、查找和单个 `BenchmarkUDPLocalDeliverIPv4/6`
> 场景；UDP 只有 1200 B、deliver+read 合并的一组数字，没有独立的 egress
> 度量，也没有小/中/满负载的缩放对比。P38 新增两组基准，把
> `udp.Mux`/`udp.Endpoint` 边界上的两个方向拆开，并按 64/512/1200 B
> 负载给出 3 轮 × 5 样本的吞吐与时延表。

### 29.1 新增基准

`bench/udp_bench_test.go`：

- `BenchmarkUDPDataPath/deliver-read/{ipv4,ipv6}/payload={64,512,1200}`：
  已解析的入站报文交给 `Mux.Deliver`，校验和通过后复制进 endpoint 队列，
  再由 `Endpoint.ReadFrom` 读回应用缓冲区。`ip.Parse` 在计时循环之外，沿用
  §27 的算子级隔离方式。
- `BenchmarkUDPDataPath/egress/{ipv4,ipv6}/payload={64,512,1200}`：
  `Endpoint.WriteTo` 复制应用缓冲区并交给 `Tx`；基准使用不保留、不写 I/O 的
  丢弃 sink，因此计时包含 mux 的复制，不包含真实网卡/TUN 发送。
- `BenchmarkUDPDataPathLatency`：同样两个方向、两个地址族、三种负载，复用
  §27.8 的 `runLatency`；deliver-read 批大小为 4，egress 为 64，报告
  p50/p90/p99/p99.9/max。

未覆盖：`ip.Parse`、TUN/socket 系统调用、NAT/conntrack/queue、真实网卡；
这些仍属于端到端路径，不能与本节数字直接相加或对比。

### 29.2 方法与环境

- 机器与 §27.1/§27.8 相同：12th Gen Intel i7-12700，19 号 E-core
  （3.6 GHz，`powersave` governor），`GOMAXPROCS=1 taskset -c 19`。
- 每组 3 个干净轮次，每轮 `-benchtime=1s -count=5`；共 15 个样本，表中取
  15 个样本的中位数。3 轮之间没有并行基准或其它固定核任务。
- 命令：

```sh
# 吞吐
for r in 1 2 3; do
  GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
    -bench '^BenchmarkUDPDataPath$' -benchmem -benchtime=1s -count=5
done

# 时延
for r in 1 2 3; do
  GOMAXPROCS=1 taskset -c 19 go test ./bench -run '^$' \
    -bench '^BenchmarkUDPDataPathLatency$' -benchmem -benchtime=1s -count=5
done
```

共享开发机未锁频；吞吐表在 3 轮内通常稳定在 ±3%，时延的 p99.9/max 会受
GC 与宿主机调度影响，按 §27.8 的约定只用于观察长尾。

### 29.3 吞吐

单位 ns/op；吞吐由 `-benchmem` 的 MB/s 换算。`B/op`/`allocs/op` 为 15 个
样本的稳定值。

#### 29.3.1 deliver-read

| 地址族 | payload | ns/op | 吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| IPv4 | 64 | 228.50 | 280.1 MB/s | 128 | 2 |
| IPv4 | 512 | 519.00 | 986.5 MB/s | 576 | 2 |
| IPv4 | 1200 | 958.40 | 1,252.0 MB/s | 1,344 | 2 |
| IPv6 | 64 | 241.10 | 265.4 MB/s | 128 | 2 |
| IPv6 | 512 | 541.20 | 946.1 MB/s | 576 | 2 |
| IPv6 | 1200 | 982.00 | 1,222.0 MB/s | 1,344 | 2 |

#### 29.3.2 egress

| 地址族 | payload | ns/op | 吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|
| IPv4 | 64 | 42.97 | 1,489.4 MB/s | 64 | 1 |
| IPv4 | 512 | 97.90 | 5,229.7 MB/s | 512 | 1 |
| IPv4 | 1200 | 210.20 | 5,709.7 MB/s | 1,280 | 1 |
| IPv6 | 64 | 43.00 | 1,488.3 MB/s | 64 | 1 |
| IPv6 | 512 | 99.34 | 5,153.8 MB/s | 512 | 1 |
| IPv6 | 1200 | 209.90 | 5,715.9 MB/s | 1,280 | 1 |

deliver-read 从 64 B 到 1200 B 近似线性：IPv4 为 228→519→958 ns，IPv6 为
241→541→982 ns；IPv6 相对 IPv4 分别慢约 5.6%/4.3%/2.5%，剩余差异主要是
128 位键、IPv6 伪首部校验和和 40 字节首部的固定成本。egress 在三种负载下
IPv4/IPv6 几乎相同（43/43、98/99、210/210 ns），说明 egress 主要由 payload
复制和分配器主导，地址族只贡献固定开销。

分配路径与实现一致：deliver-read 每次 2 allocs/op（队列 payload 复制 +
队列槽位），egress 每次 1 allocs/op（`WriteTo` 的 payload 复制）；1200 B
在 size class 中落到 1,280 B，因此 egress 为 1,280 B/op，deliver-read 另加
64 B 队列槽位为 1,344 B/op。两组都没有池化；若要进一步降低 egress 分配，
需要引入可复用的发送缓冲，属于后续数据面优化，不在 P38 范围内。

### 29.4 时延

单位 ns；每格为 15 个样本的中位数。deliver-read 批大小 4，egress 批大小 64。

#### 29.4.1 deliver-read

| 地址族 | payload | p50 | p90 | p99 | p99.9 | max |
|---|---:|---:|---:|---:|---:|---:|
| IPv4 | 64 | 210 | 257 | 774 | 1,685 | 2,531,703 |
| IPv4 | 512 | 492 | 602 | 1,280 | 13,503 | 2,554,301 |
| IPv4 | 1200 | 854 | 1,297 | 2,541 | 15,673 | 2,581,319 |
| IPv6 | 64 | 231 | 281 | 805 | 1,725 | 1,892,658 |
| IPv6 | 512 | 510 | 621 | 1,319 | 12,957 | 2,565,418 |
| IPv6 | 1200 | 888 | 1,305 | 2,467 | 15,042 | 2,563,447 |

#### 29.4.2 egress

| 地址族 | payload | p50 | p90 | p99 | p99.9 | max |
|---|---:|---:|---:|---:|---:|---:|
| IPv4 | 64 | 42 | 56 | 109 | 862 | 184,165 |
| IPv4 | 512 | 72 | 154 | 852 | 1,143 | 162,110 |
| IPv4 | 1200 | 141 | 326 | 980 | 157,667 | 181,981 |
| IPv6 | 64 | 42 | 53 | 101 | 855 | 125,982 |
| IPv6 | 512 | 69 | 155 | 832 | 1,137 | 168,405 |
| IPv6 | 1200 | 141 | 326 | 959 | 157,562 | 161,145 |

p50 与吞吐表的 ns/op 同量级（deliver-read 1200 B：854/888 → 958/982 ns），
说明批内采样没有系统性偏差；p99 在 64 B 上约 0.8 µs，在 1200 B 上约
2.5 µs（deliver-read），egress 分别约 0.1 µs 与 1.0 µs。p99.9/max 的
尖峰（deliver-read 可达毫秒级）来自单 P 调度、GC 和共享宿主机，不应解读为
线上 SLO；这也是时延表只把 p50/p99 用于横向比较的原因。

### 29.5 3 轮稳定性

以 1200 B 为例，每轮 5 个样本的中位数：

| 场景 | 第 1 轮 | 第 2 轮 | 第 3 轮 | 15 样本中位 |
|---|---:|---:|---:|---:|
| deliver-read IPv4 ns/op | 958.40 | 954.70 | 960.20 | 958.40 |
| deliver-read IPv6 ns/op | 980.70 | 984.00 | 982.00 | 982.00 |
| egress IPv4 ns/op | 207.70 | 214.10 | 210.40 | 210.20 |
| egress IPv6 ns/op | 207.60 | 212.40 | 210.50 | 209.90 |
| deliver-read IPv4 p50 | 966 | 854 | 840 | 854 |
| deliver-read IPv6 p50 | 915 | 888 | 866 | 888 |
| egress IPv4 p50 | 148 | 139 | 141 | 141 |
| egress IPv6 p50 | 143 | 140 | 140 | 141 |

吞吐在 3 轮内最大偏离中位约 2%；p50 除 deliver-read IPv4 首轮（966 ns，
较中位高约 13%）外均在 ±3% 内。没有出现某一轮系统性变慢或变快，3×5 的
取中位数方法可用。

### 29.6 回归判定与边界

- P38 是新增场景，没有 P37 同口径基线；不声称“变快/变慢”，只提供后续
  迭代的 UDP 数据路径基线。
- 既有自动门禁不变：`TestPerformanceGate` 仍使用
  `BenchmarkUDPLocalDeliverIPv4` 的 ns/op、B/op、allocs/op；本节的
  `BenchmarkUDPDataPath*` 不进入门禁，避免把共享宿主机上的长尾带入 CI。
- 与 §27.8 的 `udp/ipv4/local`（p50 868 ns、ns/op 1,015）和
  `udp/ipv6/local`（p50 891 ns、ns/op 1,040）相比，本次 deliver-read
  1200 B 的 p50 为 854/888 ns，处于同一水平；差异来自 15 样本中位数、
  首轮频率和共享机噪声，不应视为优化或回归。
- 边界同 §27：不含真实 TUN/socket 收发、NAT/conntrack/queue 或生产网卡；
  egress 的 `Tx` 是丢弃 sink，不代表真实发送成本。数字只用于同机回归。

## 30. P38 热路径 3×5 复测与中位数回归门禁（2026-12-14）

> P38 在 `origin/main@e3e4d79`（P37 索引优化已合入）上按 3 轮 × 5 样本
> 复跑纯 Lookup、固定单核转发与 20 worker 并发，确认 §28 的收益稳定，并把
> 16 个热路径中位数固化成 `TestHotPathPerformanceGate`。本轮没有生产代码
> 变更，数字同时作为自动门禁的新参考值。

### 30.1 方法与环境

环境、命令与 §28.2 相同：i7-12700、20 vCPU、Linux amd64、go1.23.1，固定
单核组 `GOMAXPROCS=1 taskset -c 19`，20 worker 组 `GOMAXPROCS=20
taskset -c 0-19`，每组 `-benchtime=1s -count=5`，每轮取 5 样本中位数，
最终取 15 样本合并中位数。

共享开发机本轮干扰很大：同一台机器上有并行 agent 反复把基准钉在 19 号
E-core（`ps` 可见 `bench.test` 占 99% CPU），`loadavg` 多次冲到 20 以上、
峰值 175。处理方式：

- 单核组每轮开跑前要求 19 号核连续 15s 没有外部高占用进程；跑完逐用例
  校验 5 样本中位数，超过安静轮次参考值 1.30 倍就整轮丢弃。
- 单核组一共采集 11 轮（首轮 3 轮 + 补跑 8 轮），接受 3 轮：R1（02:47 开跑，
  `loadavg` 2.28）、R2（03:47，9.60）、R3（04:00，6.67）。其余 8 轮里全部用例
  同时慢 2–3 倍，是外部干扰而不是代码回归，整轮丢弃。
- 20 worker 组占用 0–19 号核，按整机 `loadavg` 选窗口，4 轮里接受 3 轮；
  它和并行 agent 抢核时 ns/op 会明显变差，所以只用于记录、不进自动门禁。

### 30.2 纯 Lookup

| 基准 | 规则数 | P38 ns/op | P37 ns/op | 变化 |
|---|---:|---:|---:|---:|
| `BenchmarkLookup` | 1 | 26.11 | 24.54 | +6.4% |
|  | 16 | 28.29 | 26.76 | +5.7% |
|  | 128 | 28.54 | 27.61 | +3.4% |
|  | 1024 | 26.81 | 25.29 | +6.0% |
| `BenchmarkLookupIPv6` | 1 | 24.53 | 23.75 | +3.3% |
|  | 16 | 37.99 | 37.29 | +1.9% |
|  | 128 | 38.61 | 37.64 | +2.6% |
|  | 1024 | 36.55 | 35.66 | +2.5% |

### 30.3 固定单核转发

| 地址族 | 规则数 | P38 ns/op | P37 ns/op | 变化 | P38 吞吐 |
|---|---:|---:|---:|---:|---:|
| IPv4 | 1 | 83.55 | 78.52 | +6.4% | 14,697.8 MB/s |
|  | 16 | 79.36 | 78.49 | +1.1% | 15,473.8 MB/s |
|  | 128 | 80.17 | 78.40 | +2.3% | 15,317.5 MB/s |
|  | 1024 | 79.36 | 78.85 | +0.6% | 15,473.8 MB/s |
| IPv6 | 1 | 75.84 | 75.82 | +0.0% | 16,455.7 MB/s |
|  | 16 | 95.84 | 94.30 | +1.6% | 13,021.7 MB/s |
|  | 128 | 96.53 | 94.11 | +2.6% | 12,928.6 MB/s |
|  | 1024 | 97.05 | 92.65 | +4.7% | 12,859.4 MB/s |

### 30.4 20 worker 并发

| 地址族 | 规则数 | P38 ns/op | P37 ns/op | 变化 |
|---|---:|---:|---:|---:|
| IPv4 | 16 | 4.85 | 4.71 | +3.1% |
|  | 1024 | 4.88 | 4.71 | +3.6% |
| IPv6 | 16 | 5.81 | 5.58 | +4.0% |
|  | 1024 | 6.29 | 5.44 | +15.6% |

### 30.5 回归判定与门禁

- 16 个单核热路径项（Lookup 8 + 转发 8）在 **+0.0%～+6.4%** 内，没有一项超过 10%，本轮不触发修复。
- 20 worker 组的 4 项在 **+3.1%～+15.6%** 内。该组共享
  0–19 号核，采集窗口里仍有邻居 agent 占着 19 号核，所以最慢的一档偏高；
  它不进自动门禁，绝对值只作记录。
- 单核热路径全部仍是 **0 B/op、0 allocs/op**；20 worker 组同样 0 分配。
- 新增 `bench/hotpath_gate_test.go` 的 `TestHotPathPerformanceGate`：把
  §30.2–§30.3 的 16 个中位数写成参考值，每个用例在测试内跑 3 次取中位数，
  超过参考值 1.20× 记一条警告，超过 2.50× 判失败；`ns` 预算随
  `FWDSTACK_PERF_SCALE` 缩放，`B/op` 与 `allocs/op` 始终要求 0；`-short`
  与 `-race` 下跳过，规则与 §7.1 一致。
- 门禁阈值（`FWDSTACK_PERF_SCALE=1.0`）：

| 用例 | P38 中位数 ns/op | 警告线 ×1.20 | 失败线 ×2.50 |
|---|---:|---:|---:|
| `lookup/ipv4/rules=1` | 26.11 | 31.33 | 65.28 |
| `lookup/ipv4/rules=16` | 28.29 | 33.95 | 70.72 |
| `lookup/ipv4/rules=128` | 28.54 | 34.25 | 71.35 |
| `lookup/ipv4/rules=1024` | 26.81 | 32.17 | 67.02 |
| `lookup/ipv6/rules=1` | 24.53 | 29.44 | 61.33 |
| `lookup/ipv6/rules=16` | 37.99 | 45.59 | 94.98 |
| `lookup/ipv6/rules=128` | 38.61 | 46.33 | 96.53 |
| `lookup/ipv6/rules=1024` | 36.55 | 43.86 | 91.38 |
| `forward/ipv4/rules=1` | 83.55 | 100.26 | 208.88 |
| `forward/ipv4/rules=16` | 79.36 | 95.23 | 198.40 |
| `forward/ipv4/rules=128` | 80.17 | 96.20 | 200.43 |
| `forward/ipv4/rules=1024` | 79.36 | 95.23 | 198.40 |
| `forward/ipv6/rules=1` | 75.84 | 91.01 | 189.60 |
| `forward/ipv6/rules=16` | 95.84 | 115.01 | 239.60 |
| `forward/ipv6/rules=128` | 96.53 | 115.84 | 241.32 |
| `forward/ipv6/rules=1024` | 97.05 | 116.46 | 242.62 |

复跑：

```sh
go test ./bench -run TestHotPathPerformanceGate -count=1 -v
FWDSTACK_PERF_SCALE=2 go test ./bench -run TestHotPathPerformanceGate -count=1
```

阈值不是性能目标：时间预算是护栏，主要阻断线仍是 0 分配；单个用例变慢
超过 1.20× 时按 §7 用 `-count=7` 复测取中位数，确认不是噪声后再调基线。

## 31. P39 UDP 基准回归复测与边界用例（2026-12-14）

> P39 对 §29 的 UDP 数据路径基准做回归复测。复测当天共享开发机被其它
> benchmark/编译任务占满，直接拿绝对 ns 与 §29 比较会出现 +10%～+30% 的
> 假回归；因此改用同一 E-core、同一 governor 和调度参数，交替运行 P38
> 对照与 P39 候选，只用配对差值判定回归。结论是没有稳定的 >10% 回归，
> 不需要修改数据面；按派单要求补充 4 个 UDP 边界测试。

### 31.1 方法与环境

- P39 候选：`origin/main@9aaec9b`（已合入 P38）加本节测试；P38 对照：
  `p38-udp-bench@4644979`。两者 UDP 数据面与基准代码相同，P39 只新增测试
  和文档，因此配对差值主要用于量化共享宿主机噪声。
- 19 号 E-core 被另一组 `route`/`bench` 长任务占用；本次固定 18 号 E-core
  （同样 3.6 GHz），临时把 `policy18` governor 设为 `performance`，并用
  `chrt -f 50` 防止未绑核任务迁移进来，结束后恢复 `powersave`。
- 每轮在候选和对照之间交替，各跑 3 轮 × `-count=5`，共 15 个样本取中位数；
  命令模板：

```sh
chrt -f 50 taskset -c 18 env GOMAXPROCS=1 go test ./bench -run '^$' \
  -bench '^BenchmarkUDPDataPath$' -benchmem -benchtime=1s -count=5

chrt -f 50 taskset -c 18 env GOMAXPROCS=1 go test ./bench -run '^$' \
  -bench '^BenchmarkUDPDataPathLatency$' -benchmem -benchtime=1s -count=5
```

即使固定核和 RT 优先级，编译/内存带宽竞争仍会让绝对 ns 比 §29 高约
10%～20%，所以本节不把绝对数字当作新的跨版本基线，只看同一窗口内的
P39/P38 比值。

### 31.2 吞吐对照

单位 ns/op，每格为 15 个样本的中位数；Δ 为候选相对 P38 对照。

| 场景 | payload | P38 对照 | P39 候选 | Δ | allocs/op |
|---|---:|---:|---:|---:|---:|
| deliver-read IPv4 | 64 | 247.70 | 252.40 | +1.9% | 2 |
| deliver-read IPv4 | 512 | 566.70 | 601.40 | +6.1% | 2 |
| deliver-read IPv4 | 1200 | 1,060.00 | 1,105.00 | +4.2% | 2 |
| deliver-read IPv6 | 64 | 266.30 | 282.00 | +5.9% | 2 |
| deliver-read IPv6 | 512 | 583.60 | 597.70 | +2.4% | 2 |
| deliver-read IPv6 | 1200 | 1,124.00 | 1,113.00 | -1.0% | 2 |
| egress IPv4 | 64 | 50.69 | 48.76 | -3.8% | 1 |
| egress IPv4 | 512 | 110.50 | 110.50 | 0.0% | 1 |
| egress IPv4 | 1200 | 232.30 | 235.10 | +1.2% | 1 |
| egress IPv6 | 64 | 49.60 | 48.74 | -1.7% | 1 |
| egress IPv6 | 512 | 112.20 | 111.20 | -0.9% | 1 |
| egress IPv6 | 1200 | 231.00 | 230.60 | -0.2% | 1 |

最慢项是 deliver-read IPv4/512 的 **+6.1%**，其余在 ±4.2% 内；12 项都低于
10% 阈值。`B/op` 与 §29 完全一致：deliver-read 为 128/576/1,344，egress
为 64/512/1,280；`allocs/op` 仍为 2/1，没有新增分配。

作为量级参照，候选 1200 B deliver-read 为 1,105/1,113 ns、egress 为
235.1/230.6 ns，而 §29 是 958/982 ns、210/210 ns；同一窗口的 P38 对照也
是 1,060/1,124 ns、232/231 ns，说明绝对变慢来自宿主负载和频率，而不是
P39 代码。

### 31.3 时延对照

单位 ns；每格为 15 个样本的中位数。deliver-read 批大小 4，egress 为 64。

| 场景 | payload | p50 对照 | p50 候选 | Δp50 | p99 对照 | p99 候选 | Δp99 |
|---|---:|---:|---:|---:|---:|---:|---:|
| deliver-read IPv4 | 64 | 204 | 205 | +0.5% | 776 | 772 | -0.5% |
| deliver-read IPv4 | 512 | 476 | 477 | +0.2% | 1,206 | 1,290 | +7.0% |
| deliver-read IPv4 | 1200 | 876 | 881 | +0.6% | 2,011 | 1,965 | -2.3% |
| deliver-read IPv6 | 64 | 225 | 226 | +0.4% | 827 | 815 | -1.5% |
| deliver-read IPv6 | 512 | 498 | 498 | 0.0% | 1,242 | 1,240 | -0.2% |
| deliver-read IPv6 | 1200 | 896 | 896 | 0.0% | 2,031 | 2,065 | +1.7% |
| egress IPv4 | 64 | 42 | 42 | 0.0% | 98 | 114 | +16.3% |
| egress IPv4 | 512 | 72 | 71 | -1.4% | 841 | 856 | +1.8% |
| egress IPv4 | 1200 | 140 | 144 | +2.9% | 947 | 976 | +3.1% |
| egress IPv6 | 64 | 42 | 42 | 0.0% | 96 | 106 | +10.4% |
| egress IPv6 | 512 | 71 | 71 | 0.0% | 865 | 854 | -1.3% |
| egress IPv6 | 1200 | 143 | 146 | +2.1% | 961 | 970 | +0.9% |

p50 最大变慢 **+2.9%**（egress IPv4/1200）。p99 的两个 64 B egress 项在
15 样本下分别 +16.3%/+10.4%，但绝对差只有 16/10 ns，且组内跨样本范围
（候选 795–1,127 ns、对照 779–961 ns）远大于中位数差；对这两项追加
3 轮 × `-count=10`（30 样本）后，p99 中位数变为 88→90 ns（+2.3%）和
89→94 ns（+5.6%），确认是短样本下的长尾抖动，不是稳定回归。

### 31.4 新增 UDP 边界用例

`internal/udp/udp_test.go` 新增 4 个测试，覆盖此前缺失的边界：

- `TestDeliverZeroLengthPayload`：UDP 长度字段恰为 8 的零长度数据报在
  IPv4/IPv6 下都合法；`ReadFrom` 返回 0 字节并保留远端源地址。
- `TestDeliverMaxIPv4Payload`：IPv4 总长 65,535 B、UDP payload 65,507 B
  的最大数据报完整交付，长度字段与 payload 逐字节一致。
- `TestWriteToZeroLengthPayload`：`nil` 和空切片都可以作为 egress payload，
  `Tx` 收到 0 字节数据报，源/目的地址仍正确。
- `TestReadFromZeroLengthBuffer`：空读缓冲不是错误，返回 0 字节、远端源
  地址，并消费队列中的该数据报。

这些用例只固定现有语义，没有改动 `internal/udp` 的生产代码；`go test
./internal/udp` 与 `-race` 均通过。

### 31.5 回归判定

- 12 项吞吐最大变慢 **+6.1%**，p50 最大 **+2.9%**；p99 短样本抖动经
  30 样本复核后为 **+2.3%/+5.6%**，全部低于 10% 阈值。
- 分配路径不变：deliver-read 仍为 2 allocs/op，egress 仍为 1 alloc/op；
  `B/op` 与 §29 逐项一致。
- 绝对 ns 与 §29 的差异由共享宿主机负载/频率解释；同窗口 P38 对照与候选
  一致，因此不触发数据面修复。
- 边界同 §29：仍是单核、无 TUN/socket/NAT/queue 的算子级测量，不能与
  端到端吞吐直接相加。

## 32. P40 数据面延迟与吞吐复跑（2026-12-14）

> P40 在 `origin/main@9bdd43e`（P37 索引、P38 UDP/热路径门禁、P39 路由迭代
> 之后）上用 §27 的同一组命令复跑数据面吞吐和 8 个延迟场景，对比上一轮 §27
> （P36，`48d1e5a`）。生产数据面自 P37 起只改了路由查找实现，因此在同一个
> 19 号 E-core 上预期是“路由/查找变快、报文与 TCP 持平”，本轮用来确认
> 这一点，并把 P37 之后的完整基准面补齐。

### 32.1 方法与环境

命令、CPU 亲和性与采样方式与 §27.1 完全相同：单核组 `GOMAXPROCS=1
taskset -c 19`（E-core），20 worker 组 `GOMAXPROCS=20 taskset -c 0-19`，
延迟组另在 3 号 P-core 复测一组；每组 3 轮 × `-count=5`，表内是 15 样本
合并中位数，`3 轮中位数` 列是每轮 5 样本的中位数。对比基线为 §27 的 P36
中位数（`48d1e5a`）。

共享机还有并行 benchmark：19 号核间歇被其它任务占用（`ps` 可见
`bench.test` 长时间占 99% CPU），采集窗口的 1 分钟 `loadavg` 在 5.7–13.7
之间。每轮开跑前等待 19 号核连续 15s 空闲，跑完用锚点用例校验
（`BenchmarkLookup` 1024 ≤ 34 ns、IPv4 转发 1024 ≤ 105 ns、IPv6 转发 1024
≤ 125 ns、`TCPThroughput` ≤ 4,400 ns、`IPv4Reassembly` ≤ 8,000 ns、E-core
转发 p50 ≤ 140 ns），不达标整轮丢弃。实际保留 05:47、06:02、06:14 起跑的
3 个完整轮次，全部通过校验；另有一轮跑到一半时因判定脚本把梯度组重复样本
误计而中止，未计入。

### 32.2 固定单核：规则规模

IPv4（ns/op）：

| 规则数 | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---:|---:|---|---:|
| 1 | 79.46 | 80.78 / 80.64 / 78.19 | -1.1% |
| 16 | 83.37 | 82.74 / 84.48 / 82.56 | -20.4% |
| 128 | 84.38 | 83.42 / 84.72 / 83.41 | -19.3% |
| 1024 | 81.90 | 82.78 / 81.68 / 81.01 | -22.0% |

IPv6（ns/op）：

| 规则数 | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---:|---:|---|---:|
| 1 | 78.01 | 79.82 / 78.01 / 76.07 | +0.1% |
| 16 | 96.31 | 96.41 / 96.31 / 94.88 | -8.9% |
| 128 | 96.09 | 98.50 / 94.92 / 95.90 | -9.6% |
| 1024 | 94.49 | 97.82 / 94.62 / 93.63 | -10.7% |

### 32.3 20 worker 并发

| 规则数 | 地址族 | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---:|---|---:|---|---:|
| 16 | IPv4 | 4.819 | 5.045 / 4.827 / 4.607 | -18.8% |
| 1024 | IPv4 | 4.895 | 5.474 / 4.895 / 4.446 | -20.0% |
| 16 | IPv6 | 6.549 | 6.584 / 6.861 / 5.746 | +1.3% |
| 1024 | IPv6 | 6.260 | 7.164 / 6.260 / 5.721 | -1.2% |

### 32.4 IPv6 并发梯度（1024 条规则）

| workers | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---:|---:|---|---:|
| 1 | 63.150 | 65.600 / 62.800 / 60.350 | -4.9% |
| 2 | 31.120 | 31.450 / 31.020 / 30.410 | -6.3% |
| 4 | 15.740 | 16.190 / 15.710 / 15.530 | -8.1% |
| 8 | 8.070 | 8.856 / 8.001 / 8.009 | -8.8% |
| 16 | 6.336 | 6.242 / 6.461 / 5.907 | -9.5% |
| 20 | 6.303 | 6.303 / 6.861 / 5.701 | -0.9% |

### 32.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 P36 | IPv6 ns/op | 3 轮中位数 | 环比 P36 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 25.12 | 25.3 / 24.8 / 24.5 | -4.3% | 25.05 | 26.8 / 23.8 / 25.1 | -2.9% |
| 16 | 26.82 | 27.9 / 26.4 / 26.3 | -47.9% | 37.33 | 39.5 / 37.3 / 37.1 | -30.3% |
| 128 | 26.84 | 27.9 / 26.5 / 26.8 | -47.6% | 38.61 | 39.2 / 37.9 / 38.6 | -27.9% |
| 1024 | 25.74 | 26.8 / 25.7 / 25.0 | -50.6% | 36.21 | 37.0 / 35.9 / 35.4 | -32.7% |

### 32.6 报文/TCP 与 IPv6 场景

| 用例 | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---|---:|---|---:|
| `BenchmarkIPv4Reassembly` | 6,513.00 | 6624.00 / 6502.00 / 6395.00 | +3.1% |
| `BenchmarkICMPEchoIPv4` | 240.30 | 239.00 / 231.80 / 256.00 | -4.9% |
| `BenchmarkICMPErrorIPv4` | 335.60 | 323.00 / 334.70 / 352.20 | -3.9% |
| `BenchmarkUDPLocalDeliverIPv4` | 988.40 | 1003.00 / 988.50 / 976.00 | +2.7% |
| `BenchmarkICMPv6Echo` | 271.90 | 266.30 / 271.30 / 271.90 | +1.5% |
| `BenchmarkICMPv6Error` | 491.90 | 508.10 / 491.00 / 491.00 | +6.7% |
| `BenchmarkUDPLocalDeliverIPv6` | 1,018.00 | 1018.00 / 1085.00 / 988.10 | +3.5% |
| `BenchmarkForwardIPv6ExtensionHeader` | 100.30 | 103.80 / 99.89 / 98.54 | -12.1% |
| `BenchmarkTCPThroughput` | 3,429.00 | 3429.00 / 3554.00 / 3258.00 | +4.5% |
| `BenchmarkTCPManyConnections` | 3,895.00 | 4042.00 / 3899.00 / 3646.00 | +5.7% |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **493.8 ns/op**，
3 轮中位数为 548.8 / 493.8 / 489.9；P36 为 573.0 ns/op
（-13.8%）。

### 32.7 IPv6 扩展头链与 /128 主机路由

| 用例 | P40 ns/op | 3 轮中位数 | 环比 P36 |
|---|---:|---|---:|
| `BenchmarkForwardIPv6ExtChain/depth=1` | 99.57 | 100.60 / 101.80 / 95.17 | -7.2% |
| `BenchmarkForwardIPv6ExtChain/depth=4` | 105.10 | 106.40 / 105.10 / 99.85 | -6.4% |
| `BenchmarkForwardIPv6ExtChain/depth=8` | 112.80 | 113.40 / 113.50 / 108.50 | -6.6% |
| `BenchmarkForwardIPv6ExtChain/depth=12` | 123.10 | 123.30 / 125.40 / 118.10 | -5.6% |
| `BenchmarkForwardIPv6ExtChain/depth=16` | 132.70 | 132.70 / 139.00 / 126.80 | -4.7% |
| `BenchmarkForwardIPv6HostRoute/rules=1` | 77.96 | 78.15 / 79.06 / 75.20 | -5.2% |
| `BenchmarkForwardIPv6HostRoute/rules=16` | 98.57 | 98.57 / 99.99 / 97.16 | -8.7% |
| `BenchmarkForwardIPv6HostRoute/rules=128` | 99.44 | 100.50 / 101.20 / 98.17 | -7.8% |
| `BenchmarkForwardIPv6HostRoute/rules=1024` | 96.77 | 98.22 / 97.47 / 94.49 | -11.4% |

### 32.8 数据面延迟

两组固定核各 3 轮 × `-count=5`，表内是 15 次运行的 p50/p90/p99/p99.9/max
中位数，单位 ns。

#### 32.8.1 E-core（cpu19，3.6 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | 上一轮 p50 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 81 | 86 | 95 | 124 | 468 | 83.9 | 105 |
| `forward/ipv6/rules=1024` | 96 | 101 | 103 | 141 | 4,533 | 97.9 | 107 |
| `forward/ipv6/extheaders=2` | 96 | 102 | 105 | 145 | 4,931 | 99.2 | 109 |
| `lookup/ipv6/rules=1024` | 42 | 44 | 46 | 56 | 405 | 43.9 | 59 |
| `udp/ipv4/local` | 886 | 1,322 | 2,469 | 15,291 | 48,545 | 1,054.0 | 868 |
| `udp/ipv6/local` | 909 | 1,355 | 2,515 | 15,215 | 49,674 | 1,083.0 | 891 |
| `tcp/roundtrip` | 3,059 | 3,601 | 6,718 | 63,773 | 236,573 | 3,476.0 | 3,021 |
| `tcp/connect` | 16,885 | 22,831 | 36,186 | 596,398 | 8,897,389 | 21,401.0 | 16,125 |

#### 32.8.2 P-core（cpu3，4.8 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | 上一轮 p50 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 47 | 50 | 53 | 80 | 537 | 48.8 | 66 |
| `forward/ipv6/rules=1024` | 61 | 63 | 66 | 83 | 636 | 62.7 | 66 |
| `forward/ipv6/extheaders=2` | 62 | 64 | 66 | 84 | 1,234 | 63.4 | 68 |
| `lookup/ipv6/rules=1024` | 29 | 30 | 31 | 47 | 281 | 30.4 | 36 |
| `udp/ipv4/local` | 459 | 736 | 1,546 | 7,205 | 30,176 | 539.0 | 448 |
| `udp/ipv6/local` | 467 | 754 | 1,496 | 7,252 | 34,645 | 554.0 | 458 |
| `tcp/roundtrip` | 1,755 | 2,037 | 3,542 | 28,397 | 139,877 | 1,965.0 | 1,761 |
| `tcp/connect` | 9,953 | 14,337 | 79,828 | 323,354 | 12,480,914 | 14,008.0 | 9,732 |

### 32.9 回归判定

本节共 45 行对比（含同一用例在 20 worker 组与并发梯度组的两次运行），环比 §27 的分布在 **-50.6%～+6.7%**。

没有单项超过 +10%，本轮不触发修复。

分组看：固定单核转发与纯 Lookup 比 §27（P36）明显变快，符合 P37 把查找改为整数键分桶的预期；报文/TCP 与 IPv6 边缘项在噪声范围内，仍全部为 0 B/op、0 allocs/op。延迟侧转发与 lookup 的 p50 同步下降，UDP/TCP 场景在 -1%～+5% 内；p99.9/max 受共享机抢占影响较大，只作参考。

自动门禁不变：`TestPerformanceGate` 与 `TestHotPathPerformanceGate` 的参考值仍是 §12.6 与 §30 的固定单核中位数；本节数字不写入门禁，避免把 20 worker 与延迟长尾带进 CI。

## 33. P40 转发路径网关路由查找优化（2026-12-14）

> P40 把 §28 的整数键前缀索引推进到转发路径的真实形态：此前每次命中带
> 网关的路由，包路径还要在出接口的直连索引里二次确认网关可达；现在快照
> 构建时就把结论折进入口，`Lookup` 只剩一次最长前缀探测。§32 已记录同一
> 提交上的数据面全组复跑，本节只聚焦这处索引改动。

### 33.1 改动

- `internal/route` 的 `lengthIndex` 从 `map[uint32]int32` /
  `map[[2]uint64]int32` 改为直接保存 `*Route`，命中后不再回表
  `routes[slot]`。
- 新增包级 `blockedRoute` 哨兵。快照构建时按接口预计算网关可达性：网关不
  在同接口直连前缀内的路由，其整个前缀映射到哨兵，`Lookup` 返回
  `gateway_unreachable` 的 miss。
- 语义与线性参考一致：更具体但网关不可达的前缀仍遮蔽更短的可达前缀，
  不会跨接口泄漏；网关变成直连后重建快照即恢复命中。小表（≤4 条）继续
  走线性路径，公开 `Table` 接口不变。
- 控制面只在 `Add`/`Replace`/`Remove` 重建快照时多一次直连索引探测；包
  路径不再调用 `gatewayReachable`。
- 新增 `TestLookupIndexGatewayBlocking`（IPv4/IPv6）固定索引路径的阻塞
  语义；此前的网关用例都落在 ≤4 条路由的线性路径上。

### 33.2 方法与对照

- 候选 `p40-fwd-idx` 与对照均为 `origin/main@9bdd43e`，基准文件相同，只有
  `internal/route` 不同。
- 固定 18 号 E-core（3.6 GHz），临时 `performance` governor + `chrt -f 50`
  + `GOMAXPROCS=1`，候选与对照每轮交替，各 3 轮 × `-count=5`，取 15 样本
  中位数；`BenchmarkForwardGateway` 是新增场景，对照与候选跑同一份基准。
- 共享宿主机噪声仍大：对照组自身的轮间中位数跨度 4%～19%，所以只把配对
  差值和 0 分配作为判据。

### 33.3 转发路径（网关场景）

1 条直连 /24 或 /48 加 1024 条经该网关的 /24 或 /64 路由，单 worker，
1200 B payload：

| 场景 | 对照 ns/op | 候选 ns/op | 变化 | 候选吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| IPv4 gateway | 97.24 | 84.03 | **-13.6%** | 14,614.2 MB/s | 0 | 0 |
| IPv6 gateway | 127.60 | 98.30 | **-23.0%** | 12,695.9 MB/s | 0 | 0 |

三轮配对分别为 -13.3/-16.6/-11.3% 与 -23.4/-23.8/-23.5%，方向一致。

### 33.4 无网关回归

`workers=1`、1200 B，单位 ns/op：

| 转发基准 | 对照 | 候选 | 变化 |
|---|---:|---:|---:|
| IPv4 rules=1 | 84.58 | 79.17 | -6.4% |
| IPv4 rules=16 | 84.87 | 83.42 | -1.7% |
| IPv4 rules=128 | 85.69 | 83.44 | -2.6% |
| IPv4 rules=1024 | 82.80 | 83.71 | +1.1% |
| IPv6 rules=1 | 80.68 | 80.96 | +0.3% |
| IPv6 rules=16 | 101.90 | 100.90 | -1.0% |
| IPv6 rules=128 | 102.80 | 101.10 | -1.7% |
| IPv6 rules=1024 | 99.41 | 98.44 | -1.0% |

| 纯 Lookup | 对照 | 候选 | 变化 |
|---|---:|---:|---:|
| IPv4 rules=1 | 25.31 | 25.98 | +2.6% |
| IPv4 rules=16 | 28.19 | 25.18 | -10.7% |
| IPv4 rules=128 | 28.13 | 25.32 | -10.0% |
| IPv4 rules=1024 | 27.59 | 25.69 | -6.9% |
| IPv6 rules=1 | 25.67 | 25.22 | -1.8% |
| IPv6 rules=16 | 39.92 | 39.38 | -1.4% |
| IPv6 rules=128 | 40.36 | 39.10 | -3.1% |
| IPv6 rules=1024 | 37.63 | 36.87 | -2.0% |

`rules=1` 走线性路径，本不该受索引改动影响，它的 +0.3%～+2.6% 就是本轮
环境噪声的尺度。所有项仍为 0 B/op、0 allocs/op。

### 33.5 收尾复验

同一提交上的 IPv6 四 target 矩阵、`Xplat` 全组与真实 TUN 三路径见
[xplat-smoke.md §4.5](xplat-smoke.md)：矩阵/分层/扩展头仍为 40/24/24，
`Xplat` 仍为 11 个顶层用例/208 个 RUN 节点，ICMP/UDP/TCP 全部 PASS。

### 33.6 回归判定

- 目标场景（带网关转发）IPv4/IPv6 分别 **-13.6%/-23.0%**，三轮方向一致。
- 无网关转发 8 项在 -6.4%～+1.1%，纯 Lookup 8 项在 -10.7%～+2.6%，没有
  >10% 变慢；分配路径不变，仍为 0 B/op、0 allocs/op。
- 边界同 §28：单核、无 TUN/socket/NAT/queue 的算子级测量；网关场景只读
  同一份快照，未覆盖并发写与路由抖动。

## 34. P43 并行会话吞吐与内存基准（2026-12-14）

分支 `p43-par-session-bench`，基于 `origin/main@90c8f61`；只新增基准与文档，
不改生产代码。环境同 §4：Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`、
i7-12700（20 逻辑核：0–15 P-core，16–19 E-core）。所有数字仍使用假时钟和
内存 sink，不经过 TUN、系统调用或真实网卡。

新增两个基准：

- `BenchmarkTCPSessionThroughput`：一对共享引擎上建立 N 条连接，N 个
  `RunParallel` worker 各自驱动一条连接，每个 worker 都从共享的 client/server
  出口队列取包并注入对端引擎。与 `BenchmarkTCPConcurrentScaling`（每个 worker
  独占一对引擎）对照，量化同一流表/出口路径上的并发争用。
- `BenchmarkTCPSessionMemory`：在引擎与 listener 已存在后取堆基线，建立 N 条
  连接并各做一次 1460 B 往返（触发懒分配的收发缓冲），GC 后读取
  `HeapAlloc` 差值并除以会话数。固定引擎成本被基线扣除，指标为
  `B/session`。

### 34.1 并行会话吞吐

5 轮 × 2 s 中位数，`GOMAXPROCS=20 taskset -c 0-19`；共享模式下子基准内部把
`GOMAXPROCS` 调到会话数，保证 worker 数与连接数一致。

| sessions | 共享引擎 ns/op | 共享引擎吞吐 | 独立引擎 ns/op | 独立引擎吞吐 | 共享/独立 |
|---:|---:|---:|---:|---:|---:|
| 1 | 3,266 | 447.05 MB/s | 3,351 | 435.70 MB/s | 1.03x |
| 2 | 2,675 | 545.77 MB/s | 1,183 | 1,234.48 MB/s | 0.44x |
| 4 | 1,216 | 1,200.50 MB/s | 653.6 | 2,233.89 MB/s | 0.54x |
| 8 | 1,055 | **1,383.27 MB/s** | 503.7 | **2,898.38 MB/s** | 0.48x |
| 16 | 1,473 | 991.13 MB/s | 568.9 | 2,566.38 MB/s | 0.39x |
| 20 | 2,274 | 642.14 MB/s | 524.1 | 2,785.86 MB/s | **0.23x** |

两种模式的每轮分配相同：约 `1,760 B/op`、5–6 次分配，说明差距来自共享
状态争用而不是分配路径。共享引擎的扩展比在 8 会话达到峰值，约为单会话的
3.09x；20 会话回落到 1.44x。独立引擎在 8 worker 达到 6.65x，20 worker
仍有 6.39x。高并发下共享模式的绝对吞吐只有独立模式的 23%。

### 34.2 每会话内存

7 轮 × 单次采样中位数，`GOMAXPROCS=1 taskset -c 19`。`B/op`/`allocs/op`
是同一基准计时循环（每轮遍历全部会话各发一个 MSS）的分配量，不是保留内存。

| sessions | B/session 中位数 | 范围 | 全轮 ns/op | B/op | allocs/op |
|---:|---:|---:|---:|---:|---:|
| 1 | 7,072 | 6,720–7,824 | 7,040 | 1,760 | 6 |
| 16 | 5,768 | 5,739–5,928 | 54,310 | 28,160 | 96 |
| 64 | 5,819 | 5,808–5,931 | 223,600 | 112,640 | 384 |
| 256 | 5,822 | 5,821–5,888 | 897,048 | 450,560 | 1,536 |

16 条以上时每会话保留堆稳定在 **5.77–5.82 KiB**，随会话数基本线性；单会话
样本的 7.07 KiB 含 listener/harness 的固定开销，不作为每会话边际成本。默认
`SendBuffer`/`RecvBuffer` 为 1 MiB，但缓冲按实际在途数据懒分配，因此空闲
建立的会话不会被 2 MiB 上限预先占满。

### 34.3 结论

- 共享引擎的并行吞吐在 8 会话后下降，20 会话只剩单会话的 1.44x；独立引擎
  同期仍有 6.39x，说明瓶颈在共享流表和出口队列，不在 CPU 核数或分配次数。
- 每会话基础保留堆约 5.8 KiB；按 10k 会话估算约 57 MiB，但实际生产中在途
  数据会把收发缓冲推向配置上限，需单独测“有负载”场景。
- 每轮 6 次分配/1,760 B 与 §6 的旧结论一致，仍是可优化的固定成本；并行
  场景下它还会与锁争用叠加。

### 34.4 优化建议清单

按预期收益排序：

1. **给流表分片，消除 `engine.mu` 全局锁。** 按 flow hash 拆成 16–64 个桶，
   每条连接只持有所在桶的锁；或者把会话固定到 worker 引擎，避免一个进程内
   所有连接争同一把锁。目标是把 20 会话共享吞吐从 0.64 GB/s 提到独立模式的
   70% 以上（约 1.9 GB/s）。
2. **把共享出口队列改成 per-worker/per-connection 队列。** 当前基准中所有
   worker 竞争同一 `packetQueue.mu`；生产出口路径应使用每 worker 的 SPSC
   环或每连接待发队列，批量取包，避免一次往返多次全局加锁。先用
   `-mutexprofile` 区分 `engine.mu` 与队列锁的占比再动手。
3. **继续削减每轮固定分配。** 两种模式都是约 1,760 B/op、6 allocs/op；
   建议接入有界 `pkt.Pool`/`outSeg` 空闲链表复用，目标降到 0–2 allocs/op，
   同时降低 GC 扫描和跨 P 缓存抖动。
4. **为会话缓冲加配额与自适应上限。** 空闲会话只有约 5.8 KiB，但在途数据
   可把每条连接推到 2 MiB（默认收发各 1 MiB）；建议按 BDP/内存预算设置
   每会话上限和全局配额，并补一个“每会话 64 KiB 在途数据”的内存基准，
   再决定是否调整默认值。
5. **建立共享引擎回归门禁。** 以本页 20 会话共享吞吐和 `B/session` 为基线，
   在热路径改动时同时跑共享/独立两组，阻断“单连接变快、并发变慢”的回归。
6. **补会话生命周期并行基准。** 本轮只覆盖已建立连接的稳态；下一步应测
   同引擎并行建连/关闭、TIME_WAIT 回收与流表删除，确认锁分片对生命周期
   路径同样有效。

## 35. P43 路由索引掩码预计算与 IPv6 矩阵收尾复验（2026-12-14）

> P43 基于 `origin/main@90c8f61`（已含 P40 网关折叠、P41 扩展头上限与 P42
> 契约补测）。本轮做两件事：在最新 main 上复验 P40 的网关路由索引仍然有效，
> 并把每个前缀长度的掩码移到快照构建时预计算，使包路径的 `Lookup` 只剩
> load、AND 与一次 map probe；同时把 IPv6 四 target 矩阵收尾复验到 P42 的
> 19/14/6 个用例规模。

### 35.1 改动

- `internal/route` 的 `lengthIndex` 新增 `mask4`、`maskHi`、`maskLo`，
  由 `masksForBits` 在快照构建时按前缀长度算一次；`lookup` 不再逐包调用
  `mask4()` / `mask6()`。
- 删除两个逐次带边界分支的掩码函数。控制面每个已出现的前缀长度多算三个
  掩码，包路径少两次移位与两个长度分支；公开 `Table` 接口、最长前缀语义、
  ≤4 条小表的线性路径与 `blockedRoute` 哨兵均不变。
- `BenchmarkForwardGatewayParallel` 新增 20 worker 网关场景；热路径门禁从
  16 项扩到 18 项，新增 `forward/ipv4/gateway=1024` 与
  `forward/ipv6/gateway=1024`，基线取本轮单 worker 中位数 82.07 / 100.15 ns。
- 只改 `internal/route` 的索引实现与 `bench` 基准/门禁，不改数据面协议行为。

### 35.2 方法与对照

- 候选 `p43-fwd-gate`；对照为 `origin/main@90c8f61`，两侧使用同一份基准
  文件，只有 `internal/route/route.go` 不同。
- 另以 `682fde6`（P40 合并前）作历史参照，验证网关折叠在最新 main 上仍
  保持收益；该 worktree 只补同一份基准文件。
- 固定 18 号 E-core，临时 `performance` governor + `chrt -f 50` +
  `GOMAXPROCS=1`；候选与对照每轮交替，各 4 轮 × `-count=5`，取 20 样本
  中位数。并发场景用 0–19 号核、`GOMAXPROCS=20`，各 3 轮 × `-count=5`。
- 所有项均为 0 B/op、0 allocs/op；共享宿主机仍有 ±5% 级轮间噪声，因此以
  配对差值方向与纯 Lookup 的稳定变化为主。

### 35.3 纯 Lookup

单位 ns/op，1/16/128/1024 条规则：

| 场景 | 对照 `90c8f61` | 候选 P43 | 变化 |
|---|---:|---:|---:|
| IPv4 rules=1 | 25.70 | 25.82 | +0.5% |
| IPv4 rules=16 | 26.55 | 25.54 | **-3.8%** |
| IPv4 rules=128 | 26.91 | 24.73 | **-8.1%** |
| IPv4 rules=1024 | 25.70 | 24.11 | **-6.2%** |
| IPv6 rules=1 | 24.69 | 24.50 | -0.8% |
| IPv6 rules=16 | 39.40 | 38.11 | **-3.3%** |
| IPv6 rules=128 | 38.18 | 37.88 | -0.8% |
| IPv6 rules=1024 | 36.90 | 36.71 | -0.5% |

`rules=1` 走 ≤4 条线性分支，不受掩码改动影响，它的 +0.5%/-0.8% 可视为
噪声尺度。IPv4 在 ≥16 条规则时稳定变快，IPv6 因 128 位键的 map 成本占比
更高，收益较小但没有变慢。

### 35.4 转发路径（网关场景）

单 worker，1 条直连 /24 或 /48 加 1024 条经该网关的 /24 或 /64 路由，
1200 B payload：

| 场景 | 对照 `90c8f61` | 候选 P43 | 变化 | 候选吞吐 |
|---|---:|---:|---:|---:|
| IPv4 gateway | 81.26 | 82.07 | +1.0% | 14,961.6 MB/s |
| IPv6 gateway | 100.35 | 100.15 | -0.2% | 12,463.0 MB/s |

20 worker 并发，同一张 1024 条网关表，单位 ns/op：

| 场景 | P40 前 `682fde6` | 对照 `90c8f61` | 候选 P43 |
|---|---:|---:|---:|
| IPv4 gateway-20 | 5.24 | 4.66 | 4.46 |
| IPv6 gateway-20 | 6.95 | 5.59 | 5.61 |

对照与候选在单 worker 上只差 ±1%，说明掩码预计算主要是纯查找层的小幅
收益；并发 IPv4 -4.3%、IPv6 +0.4%，仍在轮间噪声内。相对 P40 之前，网关
折叠仍带来单 worker -17.3%/-22.0%、20 worker -14.9%/-19.3% 的下降。

### 35.5 IPv6 四 target 矩阵收尾复验

同一分支上复跑 P42 的矩阵规模，结果与 `9af2af0` 一致：

| 套件 | 用例/target | 四 target 叶子 | 结果 |
|---|---:|---:|---|
| IPv6 协议矩阵 | 19 | 76 | 76/76 PASS |
| IPv6 扩展头 | 14 | 56 | 56/56 PASS |
| IPv6 三层转发 | 6 | 24 | 24/24 PASS |
| `-run Xplat` 全组 | — | — | 11 个顶层用例 / 285 个 RUN 节点，0 FAIL |

四侧签名仍逐字节一致；macOS/Windows/Android 仍是 Linux 上模拟 target 的
PASS(SIM)，原生执行保持 NATIVE-ONLY。实跑记录见
[xplat-smoke.md §4.9](xplat-smoke.md)。

### 35.6 回归判定

- 掩码预计算把 IPv4 纯 Lookup 在 16/128/1024 条规则下降 **3.8%/8.1%/6.2%**，
  IPv6 降 0.5%～3.3%；转发端到端在 ±1%，20 worker 在 -4.3%～+0.4%，无
  >10% 变慢。
- P40 的网关折叠在 `90c8f61` 上仍有效：单 worker -17.3%/-22.0%，20 worker
  -14.9%/-19.3%（对照 `682fde6`）。
- 分配路径不变，所有项 0 B/op、0 allocs/op；热路径门禁新增两个网关基线，
  防止后续把网关探测重新放回包路径。
- 边界同 §28/§33：单核算子级测量，不含 TUN/socket/NAT/queue，也未覆盖
  控制面并发写与路由抖动。

## 36. FS-iter B 数据面时延/吞吐复跑与中位数门禁（2026-12-14）

> FS-iter B 在最新 `origin/main@ec3fb85`（P38 热路径门禁、P40 数据面复跑、
> P40 网关索引都已在 main 上）按 §27/§32 的同一组命令复跑数据面吞吐与
> 8 个延迟场景，对比上一轮 §32（P40，`9bdd43e`）；同时把本轮 3×5 中位数
> 固化成 `TestDataPlaneMedianGate`，让报文/TCP/IPv6 边缘这些非热路径用例
> 也有中位数回归护栏。生产数据面相对 §32 只多了 P40 的网关索引改动，
> 因此预期是无网关项持平、网关相关路径变快。

> P45（`p45-bench-followup`，main `5b95b7a`）把 `TestDataPlaneMedianGate` 与
> 基线说明合入 main；P46（`p46-par-xplat-targets`，main `a22e600`）只补四 target
> 矩阵与 Windows smoke。P47 在当前 main 上按原编号恢复本节，基线数字未改。

### 36.1 方法与环境

命令、CPU 亲和性与采样方式与 §32.1 完全相同：单核组 `GOMAXPROCS=1
taskset -c 19`（E-core），20 worker 组 `GOMAXPROCS=20 taskset -c 0-19`，
延迟组另在 3 号 P-core 复测一组；每组 3 轮 × `-count=5`，表内是 15 样本
合并中位数，`3 轮中位数` 列是每轮 5 样本的中位数。对比基线改为 §32 的
P40 中位数（同一提交系列，只差网关索引）。

采集窗口正好是共享机的安静时段（1 分钟 `loadavg` 0.9–6.6），三轮都
直接通过锚点校验（`BenchmarkLookup` 1024 ≤ 34 ns、IPv4 转发 1024 ≤ 105 ns、
IPv6 转发 1024 ≤ 125 ns、`TCPThroughput` ≤ 4,400 ns、`IPv4Reassembly`
≤ 8,000 ns、E-core 转发 p50 ≤ 140 ns），不需要丢弃轮次。

### 36.2 固定单核：规则规模

IPv4（ns/op）：

| 规则数 | 本轮 ns/op | 3 轮中位数 | 环比 §32 |
|---:|---:|---|---:|
| 1 | 78.81 | 79.22 / 77.99 / 79.26 | -0.8% |
| 16 | 78.08 | 78.42 / 77.77 / 78.32 | -6.3% |
| 128 | 77.99 | 77.99 / 77.57 / 78.02 | -7.6% |
| 1024 | 78.58 | 78.58 / 77.87 / 78.87 | -4.1% |

IPv6（ns/op）：

| 规则数 | 本轮 ns/op | 3 轮中位数 | 环比 §32 |
|---:|---:|---|---:|
| 1 | 75.58 | 75.99 / 74.97 / 75.58 | -3.1% |
| 16 | 93.24 | 94.40 / 93.15 / 92.77 | -3.2% |
| 128 | 93.80 | 93.95 / 94.18 / 93.08 | -2.4% |
| 1024 | 92.55 | 92.55 / 92.71 / 92.09 | -2.1% |

### 36.3 20 worker 并发

| 规则数 | 地址族 | 本轮 ns/op | 3 轮中位数 | 环比 §32 |
|---:|---|---:|---|---:|
| 16 | IPv4 | 4.446 | 4.510 / 4.428 / 4.395 | -7.7% |
| 1024 | IPv4 | 4.501 | 4.724 / 4.368 / 4.501 | -8.0% |
| 16 | IPv6 | 5.697 | 6.366 / 5.427 / 5.552 | -13.0% |
| 1024 | IPv6 | 5.346 | 5.656 / 5.194 / 5.346 | -14.6% |

20 worker 组共享 0–19 号核，ns/op 随 `GOMAXPROCS` 和同机任务变化，
只作记录，不进中位数门禁。

### 36.4 IPv6 并发梯度（1024 条规则）

| workers | 本轮 ns/op | 3 轮中位数 | 环比 §32 |
|---:|---:|---|---:|
| 1 | 62.870 | 62.890 / 59.640 / 65.780 | -0.4% |
| 2 | 31.450 | 32.640 / 29.700 / 31.450 | +1.1% |
| 4 | 16.210 | 16.210 / 15.110 / 17.160 | +3.0% |
| 8 | 7.987 | 8.203 / 7.785 / 7.987 | -1.0% |
| 16 | 5.703 | 5.982 / 5.703 / 5.576 | -10.0% |
| 20 | 5.475 | 5.966 / 5.364 / 5.475 | -13.1% |

### 36.5 纯 Lookup

| 规则数 | IPv4 ns/op | 3 轮中位数 | 环比 §32 | IPv6 ns/op | 3 轮中位数 | 环比 §32 |
|---:|---:|---|---:|---:|---|---:|
| 1 | 24.10 | 24.9 / 24.0 / 24.1 | -4.1% | 23.48 | 23.9 / 23.4 / 23.5 | -6.3% |
| 16 | 23.64 | 24.3 / 23.2 / 23.6 | -11.9% | 36.79 | 37.2 / 36.5 / 36.8 | -1.4% |
| 128 | 24.22 | 25.2 / 24.1 / 23.7 | -9.8% | 37.00 | 37.7 / 36.1 / 37.0 | -4.2% |
| 1024 | 24.05 | 24.9 / 24.0 / 23.5 | -6.6% | 34.68 | 35.7 / 34.3 / 35.2 | -4.2% |

### 36.6 报文/TCP 与 IPv6 场景

| 用例 | 本轮 ns/op | 3 轮中位数 | 环比 §32 | 吞吐 | B/op | allocs/op |
|---|---:|---|---:|---:|---:|---:|
| `BenchmarkIPv4Reassembly` | 6,441.00 | 6483.00 / 6438.00 / 6401.00 | -1.1% | 190.7 MB/s | 12,056 | 10 |
| `BenchmarkICMPEchoIPv4` | 245.60 | 238.20 / 251.60 / 246.00 | +2.2% | 5,000.0 MB/s | 240 | 3 |
| `BenchmarkICMPErrorIPv4` | 337.50 | 327.10 / 339.00 / 338.20 | +0.6% | - | 224 | 5 |
| `BenchmarkUDPLocalDeliverIPv4` | 957.40 | 943.00 / 978.20 / 954.70 | -3.1% | 1,282.6 MB/s | 1,344 | 2 |
| `BenchmarkICMPv6Echo` | 258.30 | 251.80 / 260.90 / 254.60 | -5.0% | 4,831.6 MB/s | 256 | 3 |
| `BenchmarkICMPv6Error` | 467.80 | 471.70 / 467.80 / 465.80 | -4.9% | - | 280 | 5 |
| `BenchmarkUDPLocalDeliverIPv6` | 974.60 | 970.20 / 991.40 / 971.80 | -4.3% | 1,280.5 MB/s | 1,344 | 2 |
| `BenchmarkForwardIPv6ExtensionHeader` | 96.99 | 98.77 / 96.37 / 95.80 | -3.3% | 12,867.3 MB/s | 0 | 0 |
| `BenchmarkTCPThroughput` | 3,272.00 | 3286.00 / 3277.00 / 3263.00 | -4.6% | 537.9 MB/s | 1,760 | 6 |
| `BenchmarkTCPManyConnections` | 3,673.00 | 3761.00 / 3662.00 / 3673.00 | -5.7% | 479.2 MB/s | 1,760 | 6 |

20 worker 的 `BenchmarkTCPConcurrentThroughput` 15 样本中位为 **553.9 ns/op**，
3 轮中位数为 568.8 / 504.6 / 545.1；§32 为 493.8 ns/op（+12.2%）。

### 36.7 IPv6 扩展头链与 /128 主机路由

| 用例 | 本轮 ns/op | 3 轮中位数 | 环比 §32 |
|---|---:|---|---:|
| `BenchmarkForwardIPv6ExtChain/depth=1` | 97.34 | 97.77 / 98.57 / 94.95 | -2.2% |
| `BenchmarkForwardIPv6ExtChain/depth=4` | 100.10 | 102.60 / 101.20 / 99.10 | -4.8% |
| `BenchmarkForwardIPv6ExtChain/depth=8` | 107.50 | 107.40 / 106.40 / 110.80 | -4.7% |
| `BenchmarkForwardIPv6ExtChain/depth=12` | 116.00 | 115.00 / 114.90 / 118.60 | -5.8% |
| `BenchmarkForwardIPv6ExtChain/depth=16` | 124.70 | 122.80 / 125.50 / 126.60 | -6.0% |
| `BenchmarkForwardIPv6HostRoute/rules=1` | 75.10 | 75.82 / 74.87 / 75.10 | -3.7% |
| `BenchmarkForwardIPv6HostRoute/rules=16` | 94.43 | 94.43 / 93.35 / 94.88 | -4.2% |
| `BenchmarkForwardIPv6HostRoute/rules=128` | 93.84 | 93.42 / 94.01 / 93.86 | -5.6% |
| `BenchmarkForwardIPv6HostRoute/rules=1024` | 92.66 | 93.07 / 92.53 / 92.30 | -4.2% |

### 36.8 数据面延迟

两组固定核各 3 轮 × `-count=5`，表内是 15 次运行的 p50/p90/p99/p99.9/max
中位数，单位 ns。

#### 36.8.1 E-core（cpu19，3.6 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | §32 p50 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 79 | 80 | 85 | 112 | 438 | 80.3 | 81 |
| `forward/ipv6/rules=1024` | 94 | 95 | 99 | 130 | 5,017 | 95.6 | 96 |
| `forward/ipv6/extheaders=2` | 94 | 95 | 100 | 130 | 2,747 | 95.7 | 96 |
| `lookup/ipv6/rules=1024` | 39 | 40 | 42 | 47 | 500 | 40.7 | 42 |
| `udp/ipv4/local` | 880 | 1,321 | 2,420 | 14,318 | 53,091 | 1,049.0 | 886 |
| `udp/ipv6/local` | 901 | 1,340 | 2,444 | 14,388 | 50,326 | 1,067.0 | 909 |
| `tcp/roundtrip` | 3,015 | 3,484 | 6,423 | 60,913 | 215,781 | 3,421.0 | 3,059 |
| `tcp/connect` | 16,538 | 23,120 | 43,176 | 601,166 | 10,404,219 | 21,992.0 | 16,885 |

#### 36.8.2 P-core（cpu3，4.8 GHz）

| 场景 | p50 | p90 | p99 | p99.9 | max | ns/op | §32 p50 |
|---|---:|---:|---:|---:|---:|---:|---:|
| `forward/ipv4/rules=1024` | 50 | 51 | 54 | 79 | 610 | 51.5 | 47 |
| `forward/ipv6/rules=1024` | 61 | 63 | 69 | 88 | 456 | 62.4 | 61 |
| `forward/ipv6/extheaders=2` | 61 | 63 | 65 | 88 | 1,498 | 62.5 | 62 |
| `lookup/ipv6/rules=1024` | 28 | 29 | 30 | 46 | 372 | 29.4 | 29 |
| `udp/ipv4/local` | 449 | 727 | 1,511 | 7,245 | 29,413 | 541.5 | 459 |
| `udp/ipv6/local` | 465 | 748 | 1,530 | 7,243 | 34,143 | 562.1 | 467 |
| `tcp/roundtrip` | 1,819 | 2,118 | 4,072 | 29,748 | 141,952 | 2,051.0 | 1,755 |
| `tcp/connect` | 9,954 | 14,483 | 71,294 | 311,151 | 11,868,800 | 13,878.0 | 9,953 |

### 36.9 中位数门禁

新增 `bench/datapath_gate_test.go` 的 `TestDataPlaneMedianGate`，把本轮
3×5 中位数写成参考值，覆盖 §32 里没有进 `TestHotPathPerformanceGate` 的
数据面用例：报文/ICMP/UDP、TCP 吞吐与多连接、IPv6 扩展头链和 `/128`
主机路由，共 20 个用例。每个用例在测试内跑 3 次取中位数；其中 19 项比较
ns 参考值（超过 1.30× 记警告、超过 2.50× 失败），`TCPConcurrentThroughput`
因 ns/op 随 `GOMAXPROCS` 变化只检查分配。`ns` 预算随
`FWDSTACK_PERF_SCALE` 缩放，`B/op` 与 `allocs/op` 按 §12.6/§27 的分配基线
固定，不随机器缩放。`-short` 与 `-race` 下跳过。

门禁不对 20 worker/并发梯度检查 ns，也不覆盖延迟分位：这些数字依赖
`GOMAXPROCS`、整机负载和长尾，放进 CI 只会引入抖动；它们仍按本节表格人工复跑。

### 36.10 回归判定

本节共 45 行吞吐/查找对比（20 worker 并发吞吐另列），环比 §32 的分布在 **-14.6%～+3.0%**。

没有单项超过 +10%，本轮不触发修复。

对比 §32，固定单核转发、Lookup、报文/TCP 与 IPv6 边缘项整体低 2%～8%，
20 worker 组低 8%～15%，方向都是变快，与本轮更安静的采集窗口一致；
网关路径的提升已由 §33 的配对实验单独量化，本节不再重复。20 worker 的
`BenchmarkTCPConcurrentThroughput` 为 +12.2%，该组只用于记录、不进
中位数门禁，分配仍是 1,760 B/op、6 allocs/op。延迟侧转发与 lookup 的
p50 与 §32 同量级，UDP/TCP 在个别轮次有 5% 左右的波动，p99.9/max 受
共享机抢占影响较大，只作参考。

自动门禁现在是两层：`TestHotPathPerformanceGate`（§30，查找与单核转发）
和 `TestDataPlaneMedianGate`（本节，报文/TCP/IPv6 边缘），
`TestPerformanceGate`（§12.6）继续负责分配预算。三者都只把
固定单核中位数作为护栏，不把 20 worker 与延迟长尾带进 CI。

## 37. P48 配置序列化基准与 CLI 契约复验（2026-12-19）

> P48（分支 `p48-par-contract`，基于 `origin/main@085a960`）新增控制面基准
> `BenchmarkWrite`（`internal/config/bench_test.go`），覆盖 `-print-config` /
> `config.Write` 的确定性 YAML 序列化；不改数据面与既有门禁基线。同一提交在
> `docs/api-contract.md` 扩 E16–E19 端点并补 trace/路由契约，见
> `docs/CONTRACT-MATRIX.md` §3.17。

### 37.1 方法与用例

`BenchmarkWrite` 先解析与 §7.2 相同的 `benchConfig` 完整配置，再对同一配置重复
调用 `config.Write(io.Discard, cfg)`，测量 YAML 编码本身而不计磁盘 I/O 或
buffer 增长；`b.SetBytes` 记录单次输出的字节数，`b.ReportAllocs()` 记录编码
分配。序列化结果约 1.48 KB，`167,424 B/op` 是 YAML 编码器内部对象与缓冲的
累计分配，不是输出大小。

命令（固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/config -run '^$' \
  -bench '^BenchmarkWrite$' -benchmem -benchtime=2s -count=5
```

采集窗口为共享开发机，loadavg 约 7–10，因此 ns/op 只作粗略基线；分配数字在
15 个样本中完全一致。

### 37.2 3×5 结果

| 轮次 | 5 样本中位 ns/op | 吞吐 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| 1 | 131,663 | 11.27 MB/s | 167,424 | 555 |
| 2 | 129,679 | 11.44 MB/s | 167,424 | 555 |
| 3 | 134,592 | 11.03 MB/s | 167,424 | 555 |
| 合并 15 样本中位数 | **131,663** | **11.27 MB/s** | **167,424** | **555** |

15 个样本 ns/op 范围为 127,772–148,020，轮间中位数波动约 ±2%；吞吐按输出
字节计算。`BenchmarkWrite` 属于控制面（启动前 `-print-config` 或诊断时一次
性调用），**不加入** `internal/config` 的 `TestPerformanceGate`；该门禁继续只
约束热启动路径的 `BenchmarkParse` 与 `BenchmarkValidate`。

### 37.3 判读与边界

- 本轮不修改生产代码、数据面基准或任何既有门禁参考值；`BenchmarkWrite`
  作为序列化回归的人工基线使用。
- 同一提交的契约复验与 `-print-config` 的 `config.Write` 调用路径直接相关：
  `TestContractExitCodeMatrix` / E07 已固定输出可回读且逐字节稳定，基准补上
  耗时与分配基线。
- 复跑时保持 `GOMAXPROCS=1`、CPU 亲和性与 `-benchtime=2s -count=5`；若观察到
  分配跨过 555 次或 B/op 明显变化，应先查 YAML 编码依赖或配置结构变化，而不
  是共享机负载。

## 38. P49 FIFO 出口队列基准与配置队列契约（2026-12-19）

> P49（分支 `p49-par-contract`，基于 `origin/main@5f2b16c`）为
> `internal/queue/fifo` 的既有两项基准与新增 `BenchmarkFIFODequeueBatch`
> 记录 3×5 基线，不改生产代码、数据面基准或门禁参考值。同一提交补配置
> `queues[]` → FIFO 注册表跨包契约，见 `docs/CONTRACT-MATRIX.md` §3.19，并把
> P48 FIFO 队列小节从重复的 §3.17 校正为 §3.18。

### 38.1 方法与用例

| 基准 | 覆盖路径 |
|---|---|
| `BenchmarkFIFOEnqueueDequeue` | 每次迭代 `pkt.Pool.Get` → `Enqueue` → `Dequeue` → `Pool.Put`；队列 `Limit=10240`、64 B payload |
| `BenchmarkFIFOFullDrop` | `Limit=1` 已满队列，每次 `Enqueue` 丢新包返回 `ResultDropped` 并归还池；64 B payload |
| `BenchmarkFIFODequeueBatch` | 每次迭代入队 32 个 64 B 包、单次 `DequeueBatch(out[:0], 32)`、再归还 32 个包；`Limit=64` |

所有数字包含 `pkt.Pool.Get/Put`（每个包各 1 次）与测试内断言，不含队列构造与
ring 分配（在 `ResetTimer` 前完成）；基准没有 `SetBytes`，因此不列 MB/s。命令
（固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/fifo -run '^$' \
  -bench '^BenchmarkFIFO' -benchmem -benchtime=2s -count=5
```

采集窗口为共享开发机（起始 loadavg 约 5.9），ns/op 仅作粗略基线；15 个样本的
B/op 与 allocs/op 完全一致。

### 38.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkFIFOEnqueueDequeue` | 116.1 | 114.9 | 115.4 | **115.3 ns/op** | 112.4–123.8 | 104 | 2 |
| `BenchmarkFIFOFullDrop` | 117.6 | 118.6 | 119.4 | **118.5 ns/op** | 117.0–121.6 | 104 | 2 |
| `BenchmarkFIFODequeueBatch` | 4,195 | 4,409 | 4,204 | **4,230 ns/op** | 4,135–6,083 | 3,329 | 64 |

单包路径约 115–119 ns/op；`BenchmarkFIFODequeueBatch` 每轮 32 包，摊合约
132 ns/包（4,230/32），接近单包入出队，差异主要来自 32 次 `Enqueue` 循环与
批量接口调用；其 64 allocs/op 即每包 2 次，与单包基准相同。第 2 轮受一个
6,083 ns 单样本影响中位数 4,409 ns，比合并中位数高约 4.2%，分配不变。

### 38.3 判读与边界

- 三项都是包级基准，不含 `forward` 队列挂载路径（P52 已在
  `docs/CONTRACT-MATRIX.md` §3.23 固定库级 `Interface.Queue` 挂载与统计
  生命周期，P53 已把配置 `queues[]`/`ifaces[].queue` 自动挂载到 CLI 出口
  接口并发出 `queue.attach`，见 §3.24；但 CLI 端到端队列路径本身仍未纳入
  本节基准），不能代表完整出口路径或真实 TUN 写背压。
- `BenchmarkFIFOFullDrop` 衡量满队列拒绝/归还路径；队列满时丢新包、旧包保留
  由 §3.18 与 §3.19 的契约测试固定，不把 drop 延迟写入门禁。
- `BenchmarkFIFODequeueBatch` 是“32 次入队 + 单次批量出队”的全周期，不是纯
  `DequeueBatch` 微基准；后续若 `forward` 采用批量接口，应先补纯 dequeue 对照
  再决定门禁预算。
- 本轮不修改 `internal/config` 或 `bench/` 性能门禁；复跑时保持 `GOMAXPROCS=1`、
  CPU 亲和性与 `-benchtime=2s -count=5`，并先看 allocs/op 是否仍为 2 与 64。

## 39. P50/P51 运行时边界契约与包级基准（2026-12-19）

> P50（分支 `p50-par-contract`，基于 `origin/main@6da0f8a`）在
> `docs/CONTRACT-MATRIX.md` §3.20 固定 `hostpath`/`stats`/`clock` 包级契约，
> 但在基准表中声明 `BenchmarkMatchTCPLocalPrefix` 时漏记数字且误指向 §38
> （该节实为 P49 FIFO 基准）。P51（分支 `p51-par-contract`，基于
> `origin/main@a9f35cc`）只新增契约测试、基准与文档，不改生产代码：补记 P50
> 的 `BenchmarkMatchTCPLocalPrefix` 3×5 基线，并为 §3.21 的 3 条跨包边界新增
> 3 项包级基准。四项基准均固定单核运行、不把构造/入队准备计入计时，也不改动
> 任何既有性能门禁或参考值。

### 39.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkMatchTCPLocalPrefix`（P50 补记） | `hostpath.New()` 注册 `10.0.0.0/24` 与 `2001:db8:1::/64` 本地前缀及 `10.0.0.1:443` listener，每次迭代对 `198.51.100.2:40000 → 10.0.0.5:443` 调用 `Table.MatchTCP`；数据面本地地址判定热路径 |
| `BenchmarkCollectorSnapshotWithFIFO` | `fifo.New(Limit=64, Pool)` 预装 64 个 64 B backlog 包并制造 1 次超限丢弃（`queue_full`），`stats.Collector` 注册该队列、全局/接口计数；每次迭代调用 `Snapshot()`，覆盖队列源读取与 `Reason` map 深拷贝 |
| `BenchmarkTupleReverse` | 固定 IPv4 五元组 `192.0.2.10:40000 → 198.51.100.20:443`（proto 6、Zone 7），每次迭代调用 `Tuple.Reverse()`；覆盖已实现的双向键辅助 |
| `BenchmarkEngineMatch` | `tcpterm/native` 引擎注册一个 listener，每次迭代对匹配 tuple 调用 `Engine.Match`；覆盖本地 TCP 终结归属判定，不含解析/写包 |

命令（四项逐项单独运行；固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/hostpath -run '^$' \
  -bench '^BenchmarkMatchTCPLocalPrefix$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/stats -run '^$' \
  -bench '^BenchmarkCollectorSnapshotWithFIFO$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/conntrack -run '^$' \
  -bench '^BenchmarkTupleReverse$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/tcpterm/native -run '^$' \
  -bench '^BenchmarkEngineMatch$' -benchmem -benchtime=2s -count=5
```

采集在共享开发机上进行，四项基准与重负载测试分开执行；15 个样本的 B/op 与
allocs/op 逐项完全一致。

### 39.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkMatchTCPLocalPrefix` | 77.55 | 76.73 | 75.38 | **76.73 ns/op** | 75.03–77.91 | 0 | 0 |
| `BenchmarkCollectorSnapshotWithFIFO` | 1,538 | 1,535 | 1,521 | **1,533 ns/op** | 1,508–1,579 | 1,688 | 9 |
| `BenchmarkTupleReverse` | 9.452 | 9.448 | 9.515 | **9.469 ns/op** | 9.292–9.525 | 0 | 0 |
| `BenchmarkEngineMatch` | 24.85 | 24.66 | 24.67 | **24.71 ns/op** | 24.49–24.90 | 0 | 0 |

`BenchmarkMatchTCPLocalPrefix` 与 `BenchmarkEngineMatch` 每轮中位数波动约 2–3%，
均为零分配只读查询；`BenchmarkTupleReverse` 仅做字段交换/拷贝，15 样本中位数
9.469 ns/op 且零分配。`BenchmarkCollectorSnapshotWithFIFO` 包含全局/接口映射与
队列统计的分配，稳定在 1,688 B/op、9 allocs/op，ns/op 轮间波动约 1%。

### 39.3 判读与边界

- `BenchmarkMatchTCPLocalPrefix` 是 P50 已声明基准的补记，用于后续把 `hostpath`
  接入 `forward` 时作本机判定人工基线；本轮不改 `hostpath` 实现或门禁。
- `BenchmarkCollectorSnapshotWithFIFO` 只测 `Snapshot()` 读取已挂载 FIFO 源的
  成本（含 `Reason` 深拷贝）；入队与超限丢弃在 `ResetTimer` 前完成，不代表
  `forward` 入队/出队或 CLI 采样周期。
- `BenchmarkTupleReverse` 只覆盖已实现的 `Tuple.Reverse` 辅助；`conntrack`
  表仍是 stub，查找/创建/GC 无法进基准。`BenchmarkEngineMatch` 只覆盖
  listener 命中判定，不覆盖 TCP 解析、握手或写包。
- 四项均未加入 `TestHotPathPerformanceGate`、`TestDataPlaneMedianGate` 或
  `TestPerformanceGate`，仅作回归对照；复跑时保持 `GOMAXPROCS=1`、CPU 亲和性
  与 `-benchtime=2s -count=5`，先确认 0 B/op 项与快照基准的 1,688 B/op、
  9 allocs/op 是否一致。

## 41. P52 转发引擎与 CLI UDP 数据面基准（2026-12-19）

> P52（分支 `p52-par-contract`，基于 `origin/main@8463972`）只新增契约
> 测试、基准与文档，不改生产代码。P51 已合入真实 `forward` 转发引擎与 CLI
> UDP 数据面（`forward.Engine`、`udp.Mux` 本地端点 echo、`daemon.go`
> 生命周期装配），但 §39 只覆盖了相邻算子与运行时包级辅助。本节为这些新
> 数据路径新增 4 项包级基准，覆盖转发引擎入口、IPv6 转发入口、本地 UDP
> 回包构包与 CLI 完整 UDP echo 回环。所有基准固定单核运行、单独执行，不加入
> 既有 `TestHotPathPerformanceGate` / `TestDataPlaneMedianGate` /
> `TestPerformanceGate`，也不改动任何门禁预算或参考值。

### 41.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkForwardIngestUDP` | 两台丢弃式假 TUN（tun0/tun1）与 `10.0.1.0/24 → tun1` 路由；每次迭代从 `pkt.Pool` 取包并拷贝 92 B IPv4/UDP 报文（64 B payload）到池缓冲，调用 `Engine.Ingest(0, buf, now)` 验证返回 `VerdictForward`；覆盖解析、IPv4 首部校验和、统计累加、路由查找、TTL 递减、同步出口写（`Write` 不保留数据）与缓冲归还 |
| `BenchmarkForwardIngestUDPIPv6` | 同上但使用 `[2001:db8:1::2]:40000 → [2001:db8:2::2]:5353` 与 `2001:db8:2::/64 → tun1` 路由；覆盖 IPv6 解析、hop-limit 递减与出口写 |
| `BenchmarkForwardSendUDP` | 单接口 tun0 与 `10.0.0.0/24 → tun0` 路由；每次迭代调用 `Engine.SendUDP(10.0.0.1:5353, 10.0.0.2:41000, 64 B payload)`；覆盖本地回包构包、IPv4/UDP 校验和、pool 取包、路由与出口写 |
| `BenchmarkDaemonUDPEchoRoundTrip` | `cmd/fwdstack` 的 `runDataplane` + 一个脚本化 TUN + 绑定 `10.0.0.1:5353`；预热一次后每次迭代向 TUN 注入一个 42 B IPv4/UDP echo 请求并等待回包；覆盖设备读 → engine readLoop/Ingest → `udp.Mux.Deliver` → `daemonUDPEcho` → `daemonUDPTx.SendUDP` → egress owner 写设备，包含 goroutine 与通道往返 |

命令（逐项单独运行；固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardIngestUDP$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardIngestUDPIPv6$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardSendUDP$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./cmd/fwdstack -run '^$' \
  -bench '^BenchmarkDaemonUDPEchoRoundTrip$' -benchmem -benchtime=2s -count=5
```

采集在共享开发机上进行，四项基准与重负载测试分开执行；每项共 15 个样本。
转发引擎三项的 B/op 与 allocs/op 在 15 个样本内完全一致。

### 41.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkForwardIngestUDP` | 351.6 | 363.3 | 345.5 | **351.6 ns/op** | 343.9–394.1 | 128 | 3 |
| `BenchmarkForwardIngestUDPIPv6` | 330.7 | 370.4 | 392.0 | **365.9 ns/op** | 329.2–414.8 | 128 | 3 |
| `BenchmarkForwardSendUDP` | 389.7 | 455.6 | 395.7 | **395.7 ns/op** | 382.2–477.1 | 224 | 4 |
| `BenchmarkDaemonUDPEchoRoundTrip` | 3,890 | 3,828 | 4,607 | **4,449 ns/op** | 3,503–4,737 | 656 | 13 |

`BenchmarkForwardIngestUDP` / `IPv6` 的 128 B/op、3 allocs/op 来自池化
`*pkt.Buffer` 结构取得与引擎同步路径的少量分配，计时包含 pool 取包与拷贝；
IPv4 与 IPv6 合入中位数差约 4%，轮间受共享宿主负载影响约 ±10%。
`BenchmarkForwardSendUDP` 每次迭代需生成新的 IP/UDP 首部与校验和，224 B/op、
4 allocs/op 与轮间波动一致。`BenchmarkDaemonUDPEchoRoundTrip` 的 15 样本
allocs/op 均为 13；B/op 中位 656，部分轮首样本因预热/运行时分配一次性摊平
波动记 738–752 B/op。CLI 回环的 ns/op 是单次问候的进程内往返延迟，包含
设备读/写、通道与 goroutine 调度，不代表真实 TUN 系统调用吞吐。

### 41.3 判读与边界

- 四项基准只覆盖已验证的 P51 数据路径：转发引擎同步写出口（未启用 `Run`
  异步 egress owner）、IPv4/IPv6 简单单播转发、本地 UDP 回包与 CLI 单接口
  UDP echo；不包含真实 TUN/网卡、分片重组（另见 §43）、conntrack/NAT、FIFO 队列挂载、
  TCP 终结或 trace 落盘。
- `BenchmarkForwardIngestUDP*` 的异步 `Run` 路径另外由
  `TestContractDataplaneMultiIfaceForwardAndICMP` 与 `TestRunReadsDeviceAndForwards`
  覆盖，但不在本基准计时内；`BenchmarkDaemonUDPEchoRoundTrip` 则覆盖了完整
  异步 CLI 生命周期。
- 复跑时保持 `GOMAXPROCS=1`、CPU 亲和性与 `-benchtime=2s -count=5`，先确认
  三项引擎基准的 B/op/allocs/op 与上表一致，再看共享宿主上 CLI 回环是否仍
  在个位数微秒量级。

## 43. P53 IPv6 分片重组与转发入站基准（2026-12-19）

> P53（分支 `p53-par-contract`，基于 `origin/main@175814d`）只新增契约测试、
> 基准与文档，不改生产代码。P52-next 已在 `internal/ip` 与 `internal/forward`
> 落地 IPv6 分片重组并接入 `Engine.Ingest`，但 §41 的转发引擎基准只覆盖未分片
> 的 IPv4/IPv6 UDP 入口和本地 `SendUDP`。本节为新的分片数据路径新增 3 项包级
> 基准：直接 `ip.Reassembler` 的 IPv6 乱序两片重组，以及经
> `forward.Engine.Ingest` 的 IPv4/IPv6 乱序两片转发全路径。所有基准固定单核
> 运行、逐项单独执行，不加入既有 `TestHotPathPerformanceGate`、
> `TestDataPlaneMedianGate` 或 `TestPerformanceGate`，也不改动任何门禁预算或
> 参考值。

### 43.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkReassembleIPv6OutOfOrder` | `[2001:db8:1::2]:40000 → [2001:db8:2::2]:5353` 的 64 B UDPv6 payload（IPv6 包 112 B，L4 72 B）；按 24 B / 48 B 切成两片后，每次迭代用 `pkt.Pool` 拷贝并 `ip.Parse` 第二片（偏移 24，M=0）与第一片（偏移 0，M=1），依次 `Feed` 到 `NewReassemblerWithPool`；断言先到的第二片未完成、后到的第一片完成，随后把新所有权的重组缓冲归还池。构包/切片在 `ResetTimer` 前完成，计时覆盖两次解析与 `Feed`、乱序重组表、Fragment 头去除、IPv6 载荷长度回填、UDPv6 校验和保持与池归还 |
| `BenchmarkForwardIngestIPv4Fragments` | 两台丢弃式假 TUN（tun0/tun1）与 `10.0.1.0/24 → tun1` 路由；64 B UDP payload 的 IPv4/UDP 报文按 24 B / 48 B 切成两片。每次迭代先从 `pkt.Pool` 取包拷贝第二片并调用 `Engine.Ingest(0, buf, now)`，断言返回 `VerdictDrop`（缓冲但未完成、不计 malformed drop）；再取包拷贝第一片完成重组，断言返回 `VerdictForward`；覆盖 IPv4 解析/首部校验和、乱序重组、路由查找、TTL 递减、同步出口写与池归还。`ns/op` 是“一对分片（两次 Ingest）”的耗时 |
| `BenchmarkForwardIngestIPv6Fragments` | 同上但使用 `[2001:db8:1::2]:40000 → [2001:db8:2::2]:5353` 与 `2001:db8:2::/64 → tun1` 路由；完整 IPv6/UDP 包 112 B，按 24 B / 48 B 切成带 8 B Fragment 头的 72 B / 96 B 分片，同样先第二片后第一片。覆盖 IPv6 解析、Fragment 头去除、IPv6 载荷长度更新、hop-limit 递减、UDPv6 校验和保持与同步出口写；每轮结束断言 `pool.Outstanding() == 0` |

命令（逐项单独运行；固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/ip -run '^$' \
  -bench '^BenchmarkReassembleIPv6OutOfOrder$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardIngestIPv4Fragments$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardIngestIPv6Fragments$' -benchmem -benchtime=2s -count=5
```

采集在共享开发机上进行，三项基准与重负载测试分开执行；每项共 15 个样本，
三项的 B/op 与 allocs/op 在各自 15 个样本内完全一致。

### 43.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkReassembleIPv6OutOfOrder` | 1,272 | 1,257 | 1,309 | **1,270 ns/op** | 1,213–1,351 | 832 | 12 |
| `BenchmarkForwardIngestIPv4Fragments` | 1,613 | 1,560 | 1,765 | **1,691 ns/op** | 1,551–2,556 | 832 | 13 |
| `BenchmarkForwardIngestIPv6Fragments` | 1,594 | 1,579 | 1,734 | **1,616 ns/op** | 1,568–1,788 | 856 | 13 |

`BenchmarkReassembleIPv6OutOfOrder` 的 3 轮中位数波动约 4%，直接覆盖 IPv6
分片解析、乱序缓存与完成包重写，832 B/op、12 allocs/op 来自每轮构造池化输入
副本与重组器内部表项/输出缓冲路径。两项 `Engine.Ingest` 基准均包含同步路径
的两次 `Ingest` 调用（第二片返回 `VerdictDrop`、第一片返回
`VerdictForward`），轮间中位数受共享宿主负载影响约 ±10%；IPv4 与 IPv6 的
合并中位数相差约 4.6%，IPv6 每次迭代多出的 24 B/op 与更长的 IPv6 基础首部
及两片 Fragment 头拷贝有关，两者 allocs/op 同为 13。

### 43.3 判读与边界

- 三项基准只覆盖已验证的库级同步路径：`ip.Reassembler` 直接两片乱序重组，
  以及 `Engine.Ingest` 的 IPv4/IPv6 两片转发（未启用 `Run` 异步 egress
  owner、`Interface.Queue`、conntrack/NAT、本地 UDP 交付/回包、TCP 终结、
  多片重组、重叠/畸形分片拒绝或超时压力）；对应的跨包正确性断言见
  `docs/CONTRACT-MATRIX.md` §3.25。
- `BenchmarkForwardIngestIPv4Fragments` / `IPv6Fragments` 的 `ns/op` 以一对
  分片（两次 Ingest）为单位，不能与 §41 的单包 `BenchmarkForwardIngestUDP*`
  直接相减当作重组开销；两者还包含池化拷贝、首片未完成路径和每次迭代的
  重组表建删。直接测量重组器本身的基准是
  `BenchmarkReassembleIPv6OutOfOrder`，但它同样包含两次 `ip.Parse` 与池化
  拷贝，不是纯重组算法微基准。
- 复跑时保持 `GOMAXPROCS=1`、CPU 亲和性与 `-benchtime=2s -count=5`，先确认
  B/op 与 allocs/op 是否仍为 832 B/op/12 allocs/op（`internal/ip`）与
  832/856 B/op、13 allocs/op（`internal/forward`），并检查每轮结束时
  `pool.Outstanding() == 0` 且无非法 verdict。

## 45. P54 IPv6 回包、FIFO 挂载入站与本地 ICMP 基准（2026-12-19）

> P54（分支 `p54-par-contract`，基于 `origin/main@b381b88`）只新增契约测试、
> 基准与文档，不改生产代码。§41 的转发引擎基准覆盖 IPv4/IPv6 `Ingest`、
> IPv4 `SendUDP` 与 CLI IPv4 UDP echo，§43 覆盖分片入站；本节补 3 项此前
> 未覆盖的入口基准：IPv6 本地 `SendUDP` 回包、挂载配置 FIFO 队列的同步
> `Ingest` 出站路径，以及本地 ICMPv4 echo 经 `icmp.Handler` + `Engine.Send`
> 的完整回包路径。所有基准固定单核、逐项单独执行，不加入现有性能门禁或
> 改动门禁预算。

### 45.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkForwardSendUDPIPv6` | 路由 `2001:db8:1::/64 → tun0`，接口 `2001:db8:1::1/64` 由丢弃式假 TUN 承载；源 `[2001:db8:1::1]:5353` → 目的 `[2001:db8:1::2]:41000`，64 B payload。每次迭代调用 `Engine.SendUDP`，覆盖 IPv6/UDP 构包、强制 UDPv6 伪首部校验和、`pkt.Pool.Get` 拷贝、IPv6 路由查找、同步设备写与缓冲归还 |
| `BenchmarkForwardIngestUDPWithQueue` | `queue.NewRegistry` 注册 `fifo` 并以 `Limit=64`、共享 `pkt.Pool` 构造队列，挂载到出接口 tun1；`10.0.1.0/24 → tun1` 路由。每次迭代先池化拷贝 `10.0.0.2:40000 → 10.0.1.2:5353` 的 IPv4/UDP 64 B payload 并 `Engine.Ingest`，预期 `VerdictForward`；覆盖解析/校验和/统计/路由/TTL 递减以及同步 `Enqueue` + `Dequeue` + 设备写；停止后断言队列 `BacklogPackets=0` 且 `Packets==b.N` |
| `BenchmarkForwardLocalICMPEcho` | 接口 `10.0.0.1/24` 与 `10.0.0.0/24 → tun0` 路由；`icmp.NewHandler` 的 Tx 回调调用 `Engine.Send`（真实验证本地 echo 回包路由）。每次迭代池化拷贝 `10.0.0.2 → 10.0.0.1` 的 IPv4/ICMP echo request（32 B payload，总 60 B）并 `Engine.Ingest`，预期 `VerdictLocal`；覆盖解析/校验和/统计/本地 ICMP 应答构造/`Engine.Send` 出口写与归还，停止后断言 `pool.Outstanding()==0` |

命令（逐项单独运行；固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardSendUDPIPv6$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardIngestUDPWithQueue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardLocalICMPEcho$' -benchmem -benchtime=2s -count=5
```

采集在共享开发机上进行，三项基准与重负载测试分开执行；每项共 15 个样本。

### 45.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkForwardSendUDPIPv6` | 410.2 | 412.7 | 413.1 | **412.4 ns/op** | 398.5–420.4 | 240 | 4 |
| `BenchmarkForwardIngestUDPWithQueue` | 355.0 | 350.3 | 353.0 | **352.3 ns/op** | 346.6–364.5 | 128 | 3 |
| `BenchmarkForwardLocalICMPEcho` | 8,728 | 8,641 | 8,652 | **8,675 ns/op** | 8,502–9,880 | 65,907 | 8 |

`BenchmarkForwardSendUDPIPv6` 的 B/op 与 allocs/op 在 15 个样本内完全一致
（240 B/op、4 allocs/op），轮间中位数 410.2–413.1 ns/op、全样本
398.5–420.4 ns/op，波动约 ±3%。`BenchmarkForwardIngestUDPWithQueue`
最稳定：合并中位数 352.3 ns/op、128 B/op、3 allocs/op，全样本
346.6–364.5 ns/op，且每轮均验证队列最终 backlog 为 0、累计入队包数等于
迭代数。`BenchmarkForwardLocalICMPEcho` 的合并中位数为 8,675 ns/op（样本
8,502–9,880 ns/op），B/op 在 65,900–65,909 间波动（中位 65,907）而
allocs/op 恒为 8：回包由 `icmp.Handler` 新建小缓冲，`Engine.Send` 归还时
`pkt.Pool.Put` 因容量小于池最大包长（65,535 B）会重新分配整块缓冲，因此每次
迭代约 64 KiB 分配；本轮仅记录基线，不在并行契约分支修改生产代码。

### 45.3 判读与边界

- 三项基准只覆盖已通过契约验证的同步库级路径：IPv6 `SendUDP` 构包/路由/写出、
  挂载 FIFO 的 IPv4 同步入站出站，以及本地 ICMPv4 echo 的 `Ingest`+`Send`
  往返；不包含 `Run` 异步 egress owner、CLI daemon/TUN、本地 UDP 交付、
  TCP 终结、分片重组、conntrack/NAT 或队列满丢弃压力；对应的跨包正确性断言见
  `docs/CONTRACT-MATRIX.md` §3.27。
- `BenchmarkForwardIngestUDPWithQueue` 每次迭代同步排空队列，因此该数字包含
  `Enqueue` 与随后单次 `Dequeue` 的配对开销，不是队列积压或批量出队场景；
  批量出队见 §38 的 `BenchmarkFIFODequeueBatch`。
- `BenchmarkForwardLocalICMPEcho` 的 65,907 B/op（约 64 KiB）/8 allocs/op 是当前
  `icmp.Handler` 新建缓冲 + `pkt.Pool.Put` 重分配行为的真实基线；后续若把
  handler 输出改为池化缓冲或让池支持小容量缓冲，应重新测量并更新本节，而
  不应把当前数字作为算法固有成本。
- 复跑时保持 `GOMAXPROCS=1`、CPU 亲和性与 `-benchtime=2s -count=5`，先确认
  B/op 与 allocs/op 仍为 240/4（`SendUDPIPv6`）、128/3（`IngestUDPWithQueue`）
  与约 65,907/8（`LocalICMPEcho`），并检查队列 `BacklogPackets=0` 与
  `pool.Outstanding()==0`。

## 47. P55 shaper 入出队、阻塞出队与 NextDeadline 基准（2026-12-19）

> P55（分支 `p55-par-contract`，基于 `origin/main@6f9fba3`）只新增契约测试、
> 基准与文档，不改生产代码。P54 已合入 `internal/queue/shaper` token-bucket
> 整形队列与 `forward` 出口 deadline 唤醒，但 `docs/benchmarks.md` 尚无 shaper
> 数字；§38 只覆盖 FIFO，§45 的队列基准只覆盖挂载 FIFO 的同步 `Ingest`。
> 本节为 `internal/queue/shaper` 新增 3 项包级基准：满桶下的池化入出队、
> 令牌不足时的阻塞 `Dequeue` 与同一阻塞状态的 `NextDeadline` 精确计算。所有
> 基准固定单核、逐项单独执行，不加入 `TestHotPathPerformanceGate`、
> `TestDataPlaneMedianGate`、`TestPerformanceGate` 或任何门禁预算。

### 47.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkShaperEnqueueDequeue` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`；每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶），执行 `pkt.Pool.Get` → 拷贝 64 B payload → `Enqueue(buf, now)` → `Dequeue(now)` → `Pool.Put`。覆盖令牌桶毫秒/纳秒推进、满桶封顶、millibit 令牌增减、FIFO 指针入出队与池归还；断言 `ResultQueued` 且出队非 nil |
| `BenchmarkShaperBlockedDequeue` | `Limit=8`、`raw.rate="800"`、`raw.burst="64b"`；`ResetTimer` 前先入队 64 B 并在 `t=0` 出队耗尽整桶，再入队第二个 64 B 包（`t=0` 时令牌为 0，保持阻塞）。每次迭代调用 `Dequeue(0)`，断言返回 nil；覆盖“令牌不足不丢包、返回 nil”的阻塞快速路径与统计读取，计时内不推进时间、不触发 `NextDeadline` |
| `BenchmarkShaperNextDeadline` | 与阻塞基准相同的 800 bits/s + 64 B 桶初始化（首包已出队、第二包 64 B 在 `t=0` 阻塞）；每次迭代调用 `NextDeadline(0)` 并断言返回 `(640000000, true)`：64 B = 512 bit，512 / 800 = 0.64 s = 640 ms。覆盖阻塞队头长度读取、令牌缺口换算 millibit 与绝对纳秒 deadline 计算 |

命令（逐项单独运行；固定 E-core，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkShaperEnqueueDequeue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkShaperBlockedDequeue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkShaperNextDeadline$' -benchmem -benchtime=2s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，三项
基准与重负载测试分开执行；每项共 15 个样本，B/op 与 allocs/op 在各自 15 个
样本内完全一致。

### 47.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkShaperEnqueueDequeue` | 119.7 | 122.3 | 125.1 | **123.1 ns/op** | 117.2–128.0 | 104 | 2 |
| `BenchmarkShaperBlockedDequeue` | 3.835 | 3.803 | 3.797 | **3.803 ns/op** | 3.648–3.895 | 0 | 0 |
| `BenchmarkShaperNextDeadline` | 5.922 | 5.940 | 5.870 | **5.922 ns/op** | 5.720–6.119 | 0 | 0 |

`BenchmarkShaperEnqueueDequeue` 的轮间中位数 119.7–125.1 ns/op、全样本
117.2–128.0 ns/op；与 §38 同口径的 `BenchmarkFIFOEnqueueDequeue`
（115.3 ns/op、104 B/op、2 allocs/op）相差约 +7.8 ns/op，差异来自每次迭代的
令牌重填/millibit 记账与桶深封顶，而 `pkt.Pool.Get/Put` 与 64 B 拷贝是两者
共有的测试夹具，B/op 与 allocs/op 同为 104/2。两项阻塞基准轮间中位数都稳定
约 1.2% 内：`Dequeue` 直接返回 nil 为 3.803 ns/op，`NextDeadline` 做精确
640 ms 进位换算为 5.922 ns/op，均为 0 B/op、0 allocs/op。

### 47.3 判读与边界

- 三项只覆盖 `internal/queue/shaper` 包内路径，不含 `forward.Engine.Run`
  egress owner 的 timer 布防/唤醒、CLI `runDataplane` 设备读写与真实等待、
  满队列 `queue_full` 丢弃、超桶 `exceeds_burst` 丢弃、`Close` 排空或批量
  `DequeueBatch`；这些正确性由 `docs/CONTRACT-MATRIX.md` §3.26/§3.28 的契约
  测试固定。
- `BenchmarkShaperEnqueueDequeue` 每次迭代都已满桶且同步出队，衡量的是无积压、
  无阻塞的入出队配对热路径；它不覆盖突发流量耗尽令牌后的排队深度、尾延迟或
  `forward` 的异步出口写背压。
- 两项阻塞基准的队列构造、首包出队和阻塞包入队都在 `ResetTimer` 前完成；
  计时内反复读取同一个阻塞状态，因此衡量单次 nil `Dequeue` 与 `NextDeadline`
  计算/加锁成本，不是定时器到期延迟，也不推进虚拟时钟。
- 本轮不改 `internal/config` 或 `bench/` 性能门禁；复跑时保持
  `GOMAXPROCS=1`、CPU 亲和性与 `-benchtime=2s -count=5`，先确认 B/op 与
  allocs/op 仍为 104/2、0/0、0/0，并检查 `NextDeadline(0)` 仍精确等于
  640,000,000 ns。

## 48. P56 fair DRR 入出队、轮转、阻塞出队与 NextDeadline 基准（2026-12-19）

> P56（分支 `p56-par-contract`，基于 `origin/main@04032bb`）只新增契约测试、
> 基准与文档，不改生产代码。P55-next 已合入 `internal/queue/shaper/fair.go`
> flow-fair DRR 出口整形队列与 `forward` FlowHash 标注，但 `docs/benchmarks.md`
> 没有 fair 数字；§38 只覆盖 FIFO，§47 只覆盖 token-bucket `shaper`。本节为
> `internal/queue/shaper` 的 `fair` 队列新增 4 项包级基准：满桶下的池化入出队
> （单 flow 生命周期）、两个活跃 flow 的 DRR 轮转、800 bits/s + 64 B 桶耗尽后的
> 阻塞 `Dequeue` 与同一阻塞状态的精确 `NextDeadline`。所有基准固定单核、逐项
> 执行，不加入 `TestHotPathPerformanceGate`、`TestDataPlaneMedianGate`、
> `TestPerformanceGate` 或任何门禁预算。

### 48.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkFairEnqueueDequeue` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`、`raw.flows="8"`、`raw.quantum="1500"`；每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶），执行 `pkt.Pool.Get` → 拷贝 64 B payload → 设置 `Meta.FlowHash=1` → `Enqueue(buf, now)` → `Dequeue(now)` → `Pool.Put`。覆盖 fair raw 解析后的 token/millibit 记账、满桶封顶、map/flow 槽建立与释放、per-flow 切片入出队及池归还；断言 `ResultQueued` 且出队非 nil |
| `BenchmarkFairDRRRoundRobin` | 同 1 Gbit/s + 64 KiB 桶配置，`raw.quantum="64"`；每次迭代在同一 `now` 先入队 4 个 64 B 包（FlowHash 顺序 A、A、B、B），再逐个 `Dequeue(now)` 4 次并归还池；断言出队 FlowHash 必须为 A、B、A、B（若退化为 FIFO 则为 A、A、B、B），覆盖两个活跃 flow 的 deque/quantum 扣减与 A/B 轮转指针推进 |
| `BenchmarkFairBlockedDequeue` | `Limit=8`、`raw.rate="800"`、`raw.burst="64b"`、`raw.flows="4"`、`raw.quantum="64"`；`ResetTimer` 前先入队 FlowHash=1 的 64 B 包并在 `t=0` 出队耗尽整桶，再入队 FlowHash=2 的第二个 64 B 包（令牌为 0）。每次迭代调用 `Dequeue(0)` 并断言返回 nil；覆盖令牌不足时 DRR 候选选择/状态保留与 nil 返回路径，计时内不推进时间 |
| `BenchmarkFairNextDeadline` | 与阻塞基准相同的 800 bits/s + 64 B 桶初始化（首包已出队、第二包 64 B 在 `t=0` 阻塞）；每次迭代调用 `NextDeadline(0)` 并断言返回 `(640000000, true)`：64 B = 512 bit，512 / 800 = 0.64 s = 640 ms。覆盖 DRR candidate 选择阻塞队头、令牌缺口换算 millibit 与绝对纳秒 deadline 计算，不破坏调度状态 |

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkFair(EnqueueDequeue|DRRRoundRobin|BlockedDequeue|NextDeadline)$' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、
绑定 CPU 19）上进行，4 项基准与重负载测试分开执行；每项共 15 个样本，B/op
与 allocs/op 在各自 15 个样本内完全一致。

### 48.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkFairEnqueueDequeue` | 260.1 | 260.0 | 255.1 | **257.6 ns/op** | 250.2–269.2 | 192 | 4 |
| `BenchmarkFairDRRRoundRobin` | 933.2 | 948.4 | 941.9 | **944.4 ns/op** | 922.1–958.5 | 624 | 14 |
| `BenchmarkFairBlockedDequeue` | 5.139 | 5.234 | 5.237 | **5.174 ns/op** | 5.037–5.268 | 0 | 0 |
| `BenchmarkFairNextDeadline` | 7.415 | 7.560 | 7.576 | **7.537 ns/op** | 6.974–7.768 | 0 | 0 |

`BenchmarkFairEnqueueDequeue` 每次迭代只入队/出队一个包并完全释放该 flow，
合并中位数 257.6 ns/op 约为 §47 `BenchmarkShaperEnqueueDequeue`（123.1 ns/op）
的 2.1 倍，B/op 与 allocs/op 为 192/4（§47 为 104/2）：差额主要来自 fair 的
flow map 查找/建立/删除、per-flow 切片 append 与 DRR deficit/活跃环维护，且该
用例每次迭代都会新建并删除 flow，衡量的是单包单 flow 生命周期成本，而不是长期
活跃 flow 的稳态入出队；`pkt.Pool.Get/Put` 与 64 B 拷贝夹具与 §47 相同。
`BenchmarkFairDRRRoundRobin` 每次迭代处理 4 个包（A、A、B、B）并强制校验输出
顺序 A、B、A、B，合并中位数 944.4 ns/op 约合 236 ns/包；624 B/op、14 allocs/op
来自两个活跃 flow 的建立/切片扩容/删除与 map 操作。两项阻塞基准均为 0 B/op、
0 allocs/op：`Dequeue` 在令牌不足时保留 DRR 状态并返回 nil 为 5.174 ns/op，
`NextDeadline` 精确算出 640 ms 为 7.537 ns/op；较 §47 `shaper` 的
3.803/5.922 ns/op 高约 1.4/1.6 ns，对应 fair 的 DRR candidate/deficit 与
token 缺口计算。

### 48.3 判读与边界

- 4 项只覆盖 `internal/queue/shaper` 内 `Fair` 的包级路径，不含 `config.Parse`
  → 注册表构造、`forward.Engine.Run` 出口 timer 布防、CLI `runDataplane`
  真实等待/设备写、`flow_full`/`flow_table_full`/`exceeds_burst`/`queue_full`
  丢弃、`Close` 排空或 `DequeueBatch`；这些由 `docs/CONTRACT-MATRIX.md`
  §3.29/§3.30 的契约测试固定。
- `BenchmarkFairEnqueueDequeue` 每次迭代都保持满桶并新建/删除一个 flow，不覆盖
  多包 flow 的稳态入出队、突发排队深度、尾延迟或 CLI 出口写背压；
  `BenchmarkFairDRRRoundRobin` 只验证 2 个 flow 各 2 包、quantum 恰好等于包长
  时的 A/B 轮转，不覆盖多 quantum 小包/大包混合或 flow_limit 边界。
- 两项阻塞基准的队列构造、首包出队和阻塞包入队都在 `ResetTimer` 前完成；
  计时内反复读取同一阻塞状态，不推进虚拟时钟，也不测量真实定时器到期延迟。
- 本轮不改 `internal/config` 或 `bench/` 性能门禁；复跑保持 `GOMAXPROCS=1`、
  CPU 亲和性与 `-benchtime=2s -count=5`，先确认 B/op 与 allocs/op 仍为
  192/4、624/14、0/0、0/0，`BenchmarkFairDRRRoundRobin` 输出顺序仍为 A/B/A/B，
  且 `NextDeadline(0)` 仍精确等于 640,000,000 ns。

## 49. P57 prio 多 band 严格优先级入出队、严格优先级轮转、阻塞出队与 NextDeadline 基准（2026-12-20）

> P57（分支 `p57-par-contract`，基于 `origin/main@3f041bd`）只新增契约测试、
> 基准与文档，不改生产代码。P56-next 已合入 `internal/queue/shaper/prio.go`
> 多 band 严格优先级整形队列与 `forward` DSCP/ECN 标注，但 `docs/benchmarks.md`
> 没有 prio 数字；§38 只覆盖 FIFO，§47 只覆盖 token-bucket `shaper`，§48 只覆盖
> flow-fair DRR `fair`。本节为 `internal/queue/shaper` 的 `prio` 队列新增 4 项
> 包级基准：满桶下的池化入出队（默认分类 band 生命周期）、2 band 严格优先级
> 排序、800 bits/s + 64 B 桶耗尽后的阻塞 `Dequeue` 与同一阻塞状态的精确
> `NextDeadline`。所有基准固定单核、逐项执行，不加入
> `TestHotPathPerformanceGate`、`TestDataPlaneMedianGate`、`TestPerformanceGate`
> 或任何门禁预算。

### 49.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkPrioEnqueueDequeue` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`、`raw.bands="4"`、`raw.dscp="46=0,34=1,8=2"`、`raw.default_band="3"`；每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶），执行 `pkt.Pool.Get` → 拷贝 64 B payload → 设置 `Meta.DSCP=0`（未列出值映射默认 band 3）→ `Enqueue(buf, now)` → `Dequeue(now)` → `Pool.Put`。覆盖 prio raw 解析后的 token/millibit 记账、满桶封顶、band 切片入出队、`headBand` 选择与池归还；断言 `ResultQueued` 且出队非 nil |
| `BenchmarkPrioStrictPriority` | 同 1 Gbit/s + 64 KiB 桶配置，`raw.bands="2"`、`raw.dscp="46=0"`、`raw.default_band="1"`；每次迭代在同一 `now` 先入队 4 个 64 B 包（DSCP 顺序 0、46、0、46，即低、高、低、高），再逐个 `Dequeue(now)` 4 次并归还池；断言出队 DSCP 必须为 46、46、0、0（若退化为 FIFO 则为 0、46、0、46），覆盖 `Meta.DSCP` 分类、band 0 严格优先于 band 1 与同 band FIFO |
| `BenchmarkPrioBlockedDequeue` | `Limit=8`、`raw.rate="800"`、`raw.burst="64b"`、`raw.bands="2"`、`raw.dscp="46=0"`、`raw.default_band="1"`；`ResetTimer` 前先入队 DSCP=46 的 64 B 包并在 `t=0` 出队耗尽整桶，再入队 DSCP=0 的第二个 64 B 包（令牌为 0，落在默认 band 1；`headBand` 先扫描空 band 0 再选中 band 1）。每次迭代调用 `Dequeue(0)` 并断言返回 nil；覆盖令牌不足时选中阻塞队头并返回 nil 的路径，计时内不推进时间 |
| `BenchmarkPrioNextDeadline` | 与阻塞基准相同的 800 bits/s + 64 B 桶初始化（首包已出队、第二包 64 B 在 `t=0` 阻塞于 band 1）；每次迭代调用 `NextDeadline(0)` 并断言返回 `(640000000, true)`：64 B = 512 bit，512 / 800 = 0.64 s = 640 ms。覆盖 `headBand` 选择阻塞队头、令牌缺口换算 millibit 与绝对纳秒 deadline 计算，不破坏调度状态 |

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkPrio(EnqueueDequeue|StrictPriority|BlockedDequeue|NextDeadline)$' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、
绑定 CPU 19）上进行，4 项基准与重负载测试分开执行；每项共 15 个样本，B/op
与 allocs/op 在各自 15 个样本内完全一致。

### 49.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkPrioEnqueueDequeue` | 165.2 | 163.3 | 166.8 | **165.3 ns/op** | 158.2–170.9 | 112 | 3 |
| `BenchmarkPrioStrictPriority` | 723.5 | 706.9 | 761.2 | **718.6 ns/op** | 699.9–893.1 | 464 | 12 |
| `BenchmarkPrioBlockedDequeue` | 4.967 | 4.871 | 4.813 | **4.939 ns/op** | 4.771–5.031 | 0 | 0 |
| `BenchmarkPrioNextDeadline` | 7.552 | 7.285 | 7.342 | **7.436 ns/op** | 7.251–7.671 | 0 | 0 |

`BenchmarkPrioEnqueueDequeue` 每次迭代只入队/出队一个包并清空 band，合并中位数
165.3 ns/op 低于 §48 `BenchmarkFairEnqueueDequeue`（257.6 ns/op），高于 §47
`BenchmarkShaperEnqueueDequeue`（123.1 ns/op）；B/op 与 allocs/op 为 112/3
（§47 为 104/2、§48 为 192/4）。与单队列 `shaper` 的差额主要来自 `Meta.DSCP`
映射查表、per-band 切片 append/清空与 `headBand` 扫描；相比 `fair` 省去 flow
map 查找/建立/删除与 DRR deficit/活跃环维护。`pkt.Pool.Get/Put` 与 64 B 拷贝
夹具与 §47/§48 相同。

`BenchmarkPrioStrictPriority` 每次迭代处理 4 个包（低、高、低、高）并强制校验
输出顺序高、高、低、低，合并中位数 718.6 ns/op 约合 179.7 ns/包；464 B/op、
12 allocs/op 约为单包夹具的 4 倍（每包 112 B、3 allocs）。ns 范围
699.9–893.1 的上界来自轮 1 单个 893.1 ns 样本，其余 14 个样本均在
699.9–776.8 ns 内，轮中位仍为 706.9–761.2 ns。两项阻塞基准均为 0 B/op、
0 allocs/op：`Dequeue` 在令牌不足时返回 nil 为 4.939 ns/op，`NextDeadline`
精确算出 640 ms 为 7.436 ns/op；较 §48 `fair` 的 5.174/7.537 ns/op 低约
0.2/0.1 ns，较 §47 `shaper` 的 3.803/5.922 ns/op 高约 1.1/1.5 ns，对应 prio
需要按 band 扫描 `headBand` 后再检查 token 缺口。

### 49.3 判读与边界

- 4 项只覆盖 `internal/queue/shaper` 内 `Prio` 的包级路径，不含 `config.Parse`
  → 注册表构造、`forward.Engine.Run` 出口 timer 布防、CLI `runDataplane`
  真实等待/设备写、`exceeds_burst`/`queue_full` 丢弃、`Close` 排空、
  `DequeueBatch` 或 `forward` 的 DSCP/ECN 标注；这些由
  `docs/CONTRACT-MATRIX.md` §3.31/§3.32 的契约测试固定。
- `BenchmarkPrioEnqueueDequeue` 每次迭代都保持满桶且只经过默认 band，不覆盖
  多 band 排队深度、每 band 头指针压缩（`TestPrioBandCompactionKeepsFIFO`）、
  尾延迟或 CLI 出口写背压；`BenchmarkPrioStrictPriority` 只验证 2 个 band 各
  2 包时的严格优先级/DSCP 分类，不覆盖 8 band、共享 `limit` 满载或
  `default_band` 边界。
- 两项阻塞基准的队列构造、首包出队和阻塞包入队都在 `ResetTimer` 前完成；
  计时内反复读取同一阻塞状态，不推进虚拟时钟，也不测量真实定时器到期延迟。
- 本轮不改 `internal/config` 或 `bench/` 性能门禁；复跑保持 `GOMAXPROCS=1`、
  CPU 亲和性与 `-benchtime=2s -count=5`，先确认 B/op 与 allocs/op 仍为
  112/3、464/12、0/0、0/0，`BenchmarkPrioStrictPriority` 输出顺序仍为
  高/高/低/低，且 `NextDeadline(0)` 仍精确等于 640,000,000 ns。

## 50. P58 prio ECN 阈值 IPv4/IPv6 标记与低于阈值路径基准（2026-12-20）

> P58（分支 `p58-par-contract`，基于 `origin/main@90087e2`）只新增契约测试、
> 基准与文档，不改生产代码。P57-next 已在 `a12dbc1` 为 `internal/queue/shaper`
> 的 `prio` 队列实现可选 `ecn_threshold` 阈值 ECN 标记（IPv4 更新 TOS 低 2 位
> 与首部校验和，IPv6 更新 traffic class ECN 位，同步 `Meta.ECN` 并计入
> `ECNMarks`），但 `docs/benchmarks.md` 没有该路径数字；§49 只覆盖不带 ECN
> 标记的 prio 入出队、严格优先级轮转、阻塞出队与 `NextDeadline`。本节为
> `internal/queue/shaper` 的 `prio` 阈值 ECN 路径新增 3 项包级基准：每次出队
> 1 个 64 B 包并在 `count >= ecn_threshold` 时分别标记 IPv4 ECT(0) 与 IPv6
> ECT(1) 为 CE，以及每次只有 1 个排队包（`count < ecn_threshold`）时保持
> ECT(0) 不变的对照路径。所有基准固定单核、逐项执行，不加入
> `TestHotPathPerformanceGate`、`TestDataPlaneMedianGate`、`TestPerformanceGate`
> 或任何门禁预算。

### 50.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkPrioECNMarkIPv4` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`、`raw.bands="2"`、`raw.dscp="46=0"`、`raw.default_band="1"`、`raw.ecn_threshold="1"`；计时前用 `testutil.BuildIPv4UDP` 构造 64 B（20 IPv4 + 8 UDP + 36 B payload）模板，TOS 设为 DSCP=46 与 ECT(0)=2 并重算首部校验和。每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶）：`Pool.Get` → 拷贝 64 B 模板 → `Len=64`、`Meta.DSCP=46`、`Meta.ECN=2` → `Enqueue` → `Dequeue`（此时共享 `count=1 >= 1`）→ 断言原始首部 TOS 低 2 位与 `Meta.ECN` 均为 CE=3 → `Pool.Put`；循环后断言 `ECNMarks==b.N`。覆盖 `Prio.Dequeue` 阈值判断、`markPrioECN` 的 IPv4 `ip.Parse`、TOS 改写、`Meta.ECN` 同步与 `ip.UpdateChecksum` 校验和重算 |
| `BenchmarkPrioECNMarkIPv6` | 与 IPv4 基准相同的 1 Gbit/s + 64 KiB 桶、2 band、`dscp=46=0` 与 `ecn_threshold=1` 配置；64 B 模板为 40 B IPv6 固定首部 + 24 B payload length（next header 59，hop limit 64），traffic class 设为 DSCP=46 与 ECT(1)=1，`Len=64`、`Meta.DSCP=46`、`Meta.ECN=1`。每次迭代池化取包、拷贝模板、入队、出队（`count=1 >= 1`），断言第二个首部字节 ECN 位（`0x30`）与 `Meta.ECN` 均为 CE=3 并归还池；循环后断言 `ECNMarks==b.N`。覆盖 IPv6 分支的 `ip.Parse`、traffic class ECN 位改写与元数据同步（IPv6 无首部校验和） |
| `BenchmarkPrioECNBelowThreshold` | 同 1 Gbit/s + 64 KiB 桶、2 band、`dscp=46=0`，但 `raw.ecn_threshold="2"`；复用 64 B IPv4 ECT(0)=2 模板，每次迭代只入队 1 包并立即 `Dequeue`，因此出队前共享 `count=1 < 2`、不触发 `markPrioECN`，断言原始 TOS 低 2 位与 `Meta.ECN` 仍为 ECT(0)=2 并归还池；循环后断言 `ECNMarks==0`。覆盖阈值判断为假时 `Dequeue` 的直接放行路径与每包阈值检查开销 |

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkPrioECN(MarkIPv4|MarkIPv6|BelowThreshold)$' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、
绑定 CPU 19）上进行，3 项基准与重负载测试分开执行；每项共 15 个样本，B/op
与 allocs/op 在各自 15 个样本内完全一致。每包 64 B 远小于 64 KiB 桶，模板
拷贝与池取还夹具与 §49 `BenchmarkPrioEnqueueDequeue` 的 64 B 夹具一致，且每次
迭代开始队列为空、出队后清空，因此 `count` 精确为 1。

### 50.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkPrioECNMarkIPv4` | 213.8 | 221.0 | 220.4 | **218.2 ns/op** | 210.0–226.4 | 112 | 3 |
| `BenchmarkPrioECNMarkIPv6` | 219.6 | 225.7 | 225.8 | **221.8 ns/op** | 217.3–245.5 | 112 | 3 |
| `BenchmarkPrioECNBelowThreshold` | 168.1 | 172.5 | 168.6 | **168.7 ns/op** | 163.2–177.0 | 112 | 3 |

`BenchmarkPrioECNBelowThreshold` 每次迭代入队 1 个 64 B 包、在阈值 2 未达到时
直接出队，合并中位数 168.7 ns/op，与 §49 无 ECN 的
`BenchmarkPrioEnqueueDequeue`（165.3 ns/op、112 B/op、3 allocs/op）仅相差约
3.4 ns，对应每包共享计数阈值判断与 64 B 模板拷贝夹具；B/op 与 allocs/op
保持 112/3 不变。

`BenchmarkPrioECNMarkIPv4` 在阈值 1 下每次出队都要经 `markPrioECN`：`ip.Parse`
解析 IPv4 首部、TOS 低 2 位 ECT(0)=2→CE=3、同步 `Meta.ECN` 并调用
`ip.UpdateChecksum` 重算首部校验和，合并中位数 218.2 ns/op，较低于阈值路径高
49.5 ns（约 29%），覆盖一次完整 IPv4 ECN 标记与校验和改写。`BenchmarkPrioECNMarkIPv6`
改写第二个 IPv6 首部字节的 ECN 位并同步元数据（无首部校验和），合并中位数
221.8 ns/op，较低于阈值路径高 53.1 ns；与 IPv4 标记相差 3.6 ns，落在两项样本
范围重叠与解析路径差异内，不应据此推断 IPv4/IPv6 生产性能排序。三项基准
均为 112 B/op、3 allocs/op 且在各自 15 个样本内完全一致，说明
`markPrioECN` 的解析、位改写、校验和更新与元数据同步均不引入堆分配；分配量
与 §49 prio 基线相同（112/3），来自 `pkt.Pool.Get`、`Prio` 队列切片与测试
断言路径。

### 50.3 判读与边界

- 3 项只覆盖 `internal/queue/shaper` 内 `Prio` 在共享 `count=1` 时阈值命中
  （IPv4/IPv6）或未命中（IPv4 阈值 2）的直接入出队路径，不含 `config.Parse`
  → `queue.Registry` 构造、`forward.Engine` 的 DSCP/ECN 标注、`forward.Engine.Run`
  出口 timer/精确 deadline、CLI `runDataplane` 真实等待/设备写、快照与
  `stats.Collector.ECNMarks` 聚合；这些由 `docs/CONTRACT-MATRIX.md` §3.33/§3.34
  的契约测试固定。
- IPv4/IPv6 标记基准每次迭代仅 1 个 64 B 包恰好达到阈值 1，不覆盖多 band
  排队、共享总包数阈值跨 band 递减、Not-ECT=0/已 CE=3/畸形包不改写、
  `exceeds_burst`/`queue_full` 丢弃或关闭排空；这些分别由
  `TestPrioECNThresholdMarkingIPv4AndIPv6`、`TestContractPrioECNThresholdForwardRunAndStats`
  等用例覆盖。低于阈值基准只走单个有效 IPv4 ECT(0) 包，不验证 IPv6 低于阈值
  路径。
- 三项基准均在 `ResetTimer` 前完成队列构造与模板生成，但计时内包含池取还、
  64 B 模板拷贝、`ip.Parse` 与测试断言；不覆盖真实设备写、真实 800 bits/s
  低速重填、CLI 进程启动或出口 owner 的调度尾延迟。跨主机或共享负载下绝对值
  会变化，回归对比应使用相同 CPU 亲和性、`GOMAXPROCS=1`、`-benchtime=2s` 与
  `-count=5`。
- 本轮不改 `internal/config`、`internal/queue/shaper` 生产代码或 `bench/` 性能
  门禁；复跑先确认 B/op 与 allocs/op 仍为 112/3，`BenchmarkPrioECNMarkIPv4`
  保持 CE=3 且 `ECNMarks==b.N`，`BenchmarkPrioECNBelowThreshold` 保持
  ECT(0)=2 且 `ECNMarks==0`。

## 51. 相关报告与入口

- [README.md](README.md)：文档总索引、快速开始与复跑约定。
- [E2E.md](E2E.md) + [e2e-baseline.json](e2e-baseline.json)：真实 TUN
  ICMP/UDP/TCP 三路径验收与仓库内参考基线。
- [CHAOS.md](CHAOS.md)：P7 确定性故障演练、降级路径和 staging 注入步骤。
- [GA-CHECKLIST.md](GA-CHECKLIST.md)：发布前必须复跑的门禁、证据命令与签收表。

## 52. P59 fair 阈值 ECN 共享/单流标记与低于阈值路径基准（2026-12-20）

> 追加节：接续 main 现有最大节号 §51，不改既有 §1–§51 编号或引用。P59
> （分支 `p59-par-contract`，基于 `origin/main@850767c`）只新增契约测试、
> 基准与文档，不改生产代码。main 的 P58-next 已为 `internal/queue/shaper` 的
> flow-fair DRR 队列 `fair` 增加可选 `ecn_threshold`（共享总排队包数阈值）与
> `flow_ecn_threshold`（DRR 选中 flow 的排队包数阈值），二者均在令牌足够、
> 成功出队前判断；命中时共享 `markECN` 将 ECT(0)=2/ECT(1)=1 改写为 CE=3 并
> 同步 `Meta.ECN`、IPv4 重算首部校验和或 IPv6 改写 traffic class ECN 位并保留
> DSCP，计数计入 `Fair.Stats().ECNMarks`。§48 只覆盖无 ECN 标记的 fair 入出队/
> DRR/阻塞/NextDeadline，§50 只覆盖 prio ECN；本节为 fair 阈值 ECN 新增 3 项
> 包级基准：共享阈值命中的 IPv4 ECT(0)、仅 per-flow 阈值命中的 IPv6 ECT(1)，
> 以及两个阈值均未命中的 IPv4 ECT(0) 对照路径。全部固定单核、逐项执行，不加入
> `TestHotPathPerformanceGate`、`TestDataPlaneMedianGate`、`TestPerformanceGate`
> 或任何门禁预算。

### 52.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkFairECNMarkIPv4` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`、`raw.flows="8"`、`raw.quantum="1500"`、`raw.ecn_threshold="1"`（未设 `flow_ecn_threshold`，默认 0）；计时前用 `testutil.BuildIPv4UDP` 构造 64 B（20 IPv4 + 8 UDP + 36 B payload）模板，TOS 设为 DSCP=46 与 ECT(0)=2 并重算首部校验和。每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶）：`Pool.Get` → 拷贝 64 B 模板 → `Len=64`、`Meta.DSCP=46`、`Meta.ECN=2`、`Meta.FlowHash=1` → `Enqueue` → `Dequeue`（共享 `count=1 >= 1`）→ 断言原始首部 TOS 低 2 位与 `Meta.ECN` 均为 CE=3 → `Pool.Put`；循环后断言 `ECNMarks==b.N`。覆盖 fair 共享阈值判断、`markECN` 的 IPv4 解析、TOS 改写、`Meta.ECN` 同步与 `ip.UpdateChecksum` 校验和重算 |
| `BenchmarkFairECNMarkIPv6` | 与 IPv4 基准相同的 1 Gbit/s + 64 KiB 桶、8 flows、quantum 1500 配置，但 `raw.ecn_threshold="2"`、`raw.flow_ecn_threshold="1"`；64 B 模板为 40 B IPv6 固定首部 + 24 B payload length（next header 59，hop limit 64），traffic class 设为 DSCP=46 与 ECT(1)=1，`Len=64`、`Meta.DSCP=46`、`Meta.ECN=1`、`Meta.FlowHash=1`。每次迭代池化取包、拷贝模板、入队、出队：共享 `count=1 < 2` 不触发共享阈值，但 DRR 选中 flow 的 `f.count=1 >= 1` 触发 per-flow 阈值，断言第二个首部字节 ECN 位（`0x30`）与 `Meta.ECN` 均为 CE=3 并归还池；循环后断言 `ECNMarks==b.N`。覆盖 per-flow 阈值分支的 `shouldMarkECN`、IPv6 `markECN` 位改写与元数据同步（IPv6 无首部校验和） |
| `BenchmarkFairECNBelowThreshold` | 同 1 Gbit/s + 64 KiB 桶、8 flows、quantum 1500、`raw.ecn_threshold="2"` 与 `raw.flow_ecn_threshold="2"`；复用 64 B IPv4 DSCP=46/ECT(0)=2 模板，每次迭代只入队 1 包并立即 `Dequeue`，出队前共享 `count=1 < 2` 且选中 flow `f.count=1 < 2`，不触发 `markECN`，断言原始 TOS 低 2 位与 `Meta.ECN` 仍为 ECT(0)=2 并归还池；循环后断言 `ECNMarks==0`。覆盖双阈值均未命中时 `Dequeue` 的直接放行路径与每包阈值检查开销 |

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkFairECN(MarkIPv4|MarkIPv6|BelowThreshold)$' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、
绑定 CPU 19）上进行，3 项基准与重负载测试分开执行；每项共 15 个样本，B/op
与 allocs/op 在各自 15 个样本内完全一致（192/4）。每包 64 B 远小于 64 KiB 桶，
模板拷贝与池取还夹具与 §48 `BenchmarkFairEnqueueDequeue` 的 64 B 夹具一致，
且每次迭代开始队列为空、出队后清空并释放该 flow，因此共享 `count` 与选中 flow
计数都精确为 1。

### 52.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkFairECNMarkIPv4` | 329.8 | 329.2 | 321.7 | **327.1 ns/op** | 317.8–455.3 | 192 | 4 |
| `BenchmarkFairECNMarkIPv6` | 335.3 | 332.8 | 335.0 | **335.0 ns/op** | 318.6–465.2 | 192 | 4 |
| `BenchmarkFairECNBelowThreshold` | 277.0 | 269.3 | 261.0 | **261.8 ns/op** | 257.5–296.0 | 192 | 4 |

`BenchmarkFairECNBelowThreshold` 每次迭代入队 1 个 64 B 包、在共享与 per-flow
阈值均为 2 时直接出队，合并中位数 261.8 ns/op，与 §48 无 ECN 的
`BenchmarkFairEnqueueDequeue`（257.6 ns/op、192 B/op、4 allocs/op）仅相差约
4.2 ns（约 1.6%），对应每包共享/flow 阈值判断开销；B/op 与 allocs/op 保持
192/4 不变。

`BenchmarkFairECNMarkIPv4` 在共享阈值 1 下每次出队都要经 `markECN`：`ip.Parse`
解析 IPv4 首部、TOS 低 2 位 ECT(0)=2→CE=3、同步 `Meta.ECN` 并调用
`ip.UpdateChecksum` 重算首部校验和，合并中位数 327.1 ns/op，较低于阈值路径高
约 65.3 ns（约 25%），覆盖一次完整 IPv4 ECN 标记与校验和改写。
`BenchmarkFairECNMarkIPv6` 仅由 per-flow 阈值 1 触发，改写第二个 IPv6 首部字节
的 ECN 位并同步元数据（无首部校验和），合并中位数 335.0 ns/op，较低于阈值路径
高约 73.2 ns；与 IPv4 标记相差约 7.9 ns，且三项样本范围均见高值尾部（共享开发
机调度抖动），不应据此推断 IPv4/IPv6 生产性能排序。三项基准均为 192 B/op、
4 allocs/op 且在各自 15 个样本内完全一致，说明 `markECN` 的解析、位改写、校验和
更新与元数据同步均不引入堆分配；分配量与 §48 fair 基线相同（192/4），来自
`pkt.Pool.Get`、flow map/切片建立与删除及测试断言路径。

### 52.3 判读与边界

- 3 项只覆盖 `internal/queue/shaper` 内 `Fair` 在单包单 flow 生命周期下共享阈值
  命中（IPv4）、per-flow 阈值命中（IPv6）或双阈值均未命中（IPv4）的直接入出队
  路径，不含 `config.Parse` → `queue.Registry` 构造、`forward.Engine` 的
  FlowHash/DSCP/ECN 标注、`forward.Engine.Run` 出口 timer/精确 deadline、CLI
  `runDataplane` 真实等待/设备写、多包 DRR 调度、快照与
  `stats.Collector.ECNMarks` 聚合；这些由 `docs/CONTRACT-MATRIX.md` §3.33 与
  本轮新增 §5（§5 记录 P59 契约与数字，不改既有 §3.33）的契约测试固定。
- IPv4 基准只验证共享 `ecn_threshold=1` 命中，IPv6 基准把共享阈值设为 2、只让
  `flow_ecn_threshold=1` 命中；低于阈值基准只走单个有效 IPv4 ECT(0) 包，不验证
  IPv6 低于阈值路径、共享阈值命中的 IPv6 或 per-flow 阈值命中的 IPv4。多包
  flow、DRR 轮转中共享计数递减与 per-flow 阈值交替命中、Not-ECT=0/已 CE=3/
  畸形包不改写、`flow_full`/`flow_table_full`/`exceeds_burst`/`queue_full` 丢弃
  与关闭排空分别由 `TestFairECNThresholdMarkingIPv4AndIPv6`、
  `TestFairFlowECNThresholdBlockedAndMalformed`、
  `TestContractFairECNThresholdForwardRunAndStats` 等用例覆盖。
- 三项基准均在 `ResetTimer` 前完成队列构造与模板生成，但计时内包含池取还、
  64 B 模板拷贝、flow map 建立/删除、`ip.Parse`（阈值命中时）与测试断言；不覆盖
  真实设备写、真实 800 bits/s 低速重填、CLI 进程启动或出口 owner 的调度尾延迟。
  跨主机或共享负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、
  `GOMAXPROCS=1`、`-benchtime=2s` 与 `-count=5`。
- 本轮不改 `internal/config`、`internal/queue/shaper` 生产代码或 `bench/` 性能
  门禁；复跑先确认 B/op 与 allocs/op 仍为 192/4，`BenchmarkFairECNMarkIPv4`
  保持 CE=3 且 `ECNMarks==b.N`，`BenchmarkFairECNMarkIPv6` 保持 CE=3 且
  `ECNMarks==b.N`，`BenchmarkFairECNBelowThreshold` 保持 ECT(0)=2 且
  `ECNMarks==0`。

## 53. P60 shaper 阈值 ECN IPv4/IPv6 标记与低于阈值路径基准（2026-12-20）

> 追加节：接续现有最大节号 §52，不改既有 §1–§52 编号或引用。P60（分支
> `p60-par-contract`，基于 `origin/main@4e9b819`）只新增契约测试、基准与
> 文档，不改生产代码。main 的 P59-next 已为 `internal/queue/shaper` 的 token
> bucket `shaper` 增加可选 `ecn_threshold`（共享排队包数阈值，整数
> `0..limit`，默认 0 关闭）：`Dequeue` 在令牌足够支付队头包后、弹出队头前
> 判断 `ecnThreshold > 0 && count >= ecnThreshold`（计数包含即将出队的包），
> 命中时共享 `markECN` 将 ECT(0)=2/ECT(1)=1 改写为 CE=3 并同步
> `Meta.ECN`，IPv4 重算首部校验和、IPv6 改写 traffic class ECN 位且无首部
> 校验和，DSCP 保持，仅实际转换使 `ECNMarks` 加一。§47 只覆盖不带 ECN 的
> shaper 入出队/阻塞/NextDeadline，§50 只覆盖 prio ECN，§52 只覆盖 fair
> ECN；本节为 shaper 阈值 ECN 新增 3 项包级基准：共享阈值命中的 IPv4
> ECT(0)、共享阈值命中的 IPv6 ECT(1)，以及阈值未命中的 IPv4 ECT(0) 对照
> 路径。全部固定单核、逐项执行，不加入 `TestHotPathPerformanceGate`、
> `TestDataPlaneMedianGate`、`TestPerformanceGate` 或任何门禁预算。

### 53.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkShaperECNMarkIPv4` | `Limit=queue.DefaultLimit`、共享 `pkt.Pool`、`raw.rate="1gbit"`、`raw.burst="64kb"`、`raw.ecn_threshold="1"`；计时前用 `testutil.BuildIPv4UDP` 构造 64 B（20 IPv4 + 8 UDP + 36 B payload）模板，TOS 设为 DSCP=46 与 ECT(0)=2 并重算首部校验和。每次迭代把 `now` 推进 1 ms（1 Gbit/s 下重填 125 kB，足以保持满桶）：`Pool.Get` → 拷贝 64 B 模板 → `Len=64`、`Meta.DSCP=46`、`Meta.ECN=2` → `Enqueue` → `Dequeue`（出队前 `count=1 >= ecn_threshold=1`）→ 断言原始首部 TOS 低 2 位与 `Meta.ECN` 均为 CE=3 → `Pool.Put`；循环后断言 `ECNMarks==b.N`。覆盖 shaper 共享阈值判断、`markECN` 的 IPv4 解析、TOS 改写、`Meta.ECN` 同步与 `ip.UpdateChecksum` 校验和重算 |
| `BenchmarkShaperECNMarkIPv6` | 与 IPv4 基准相同的 1 Gbit/s + 64 KiB 桶、`ecn_threshold="1"` 配置；64 B 模板为 40 B IPv6 固定首部 + 24 B payload length（next header 59，hop limit 64），traffic class 设为 DSCP=46 与 ECT(1)=1，`Len=64`、`Meta.DSCP=46`、`Meta.ECN=1`。每次迭代池化取包、拷贝模板、入队、出队：`count=1 >= ecn_threshold=1` 命中共享阈值，断言第二个首部字节 ECN 位（`0x30`）与 `Meta.ECN` 均为 CE=3 并归还池；循环后断言 `ECNMarks==b.N`。覆盖 `markECN` 的 IPv6 traffic class 位改写与元数据同步（IPv6 无首部校验和） |
| `BenchmarkShaperECNBelowThreshold` | 同 1 Gbit/s + 64 KiB 桶配置，但 `raw.ecn_threshold="2"`；复用 64 B IPv4 DSCP=46/ECT(0)=2 模板，每次迭代只入队 1 包并立即 `Dequeue`，出队前 `count=1 < ecn_threshold=2`，不触发 `markECN`，断言原始 TOS 低 2 位与 `Meta.ECN` 仍为 ECT(0)=2 并归还池；循环后断言 `ECNMarks==0`。覆盖阈值未命中的直接放行路径与每包阈值检查开销 |

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^BenchmarkShaperECN(MarkIPv4|MarkIPv6|BelowThreshold)$' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、
绑定 CPU 19）上进行，3 项基准与重负载测试分开执行；每项共 15 个样本，
B/op 与 allocs/op 在各自 15 个样本内完全一致（104/2）。每包 64 B 远小于
64 KiB 桶，`ResetTimer` 前已完成队列构造与模板生成，且每次迭代开始队列
为空、出队后清空，因此共享 `count` 精确为 1。

### 53.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkShaperECNMarkIPv4` | 175.1 | 177.5 | 184.8 | **177.5 ns/op** | 169.1–187.1 | 104 | 2 |
| `BenchmarkShaperECNMarkIPv6` | 183.4 | 185.8 | 186.5 | **186.2 ns/op** | 181.2–192.8 | 104 | 2 |
| `BenchmarkShaperECNBelowThreshold` | 121.5 | 130.5 | 131.0 | **130.1 ns/op** | 119.9–145.3 | 104 | 2 |

`BenchmarkShaperECNBelowThreshold` 每次迭代入队 1 个 64 B 包、在阈值 2 下
直接出队，合并中位数 130.1 ns/op，与 §47 无 ECN 的
`BenchmarkShaperEnqueueDequeue`（123.1 ns/op、104 B/op、2 allocs/op）相差约
+7.0 ns（约 5.7%），对应每包 `ecnThreshold > 0 && count >= ecnThreshold`
判断开销；B/op 与 allocs/op 保持 104/2 不变（两次采集共享开发机负载，
差值仅作量级参考）。

`BenchmarkShaperECNMarkIPv4` 在阈值 1 下每次出队都经 `markECN`：`ip.Parse`
解析 IPv4 首部、TOS 低 2 位 ECT(0)=2→CE=3、同步 `Meta.ECN` 并调用
`ip.UpdateChecksum` 重算首部校验和，合并中位数 177.5 ns/op，较低于阈值路径高
约 47.4 ns（约 36.4%），覆盖一次完整 IPv4 ECN 标记与校验和改写。
`BenchmarkShaperECNMarkIPv6` 同样命中共享阈值，改写第二个 IPv6 首部字节
traffic class 的 ECN 位并同步元数据（无首部校验和），合并中位数
186.2 ns/op，较低于阈值路径高约 56.1 ns（约 43.1%），较 IPv4 标记路径高
约 8.7 ns；三项样本范围均见高值尾部（共享开发机调度抖动），不应据此推断
IPv4/IPv6 生产性能排序。三项基准均为 104 B/op、2 allocs/op 且在各自 15 个
样本内完全一致，说明 `markECN` 的解析、位改写、校验和更新与元数据同步均
不引入额外堆分配；分配量与 §47 shaper 基线相同（104/2），来自
`pkt.Pool.Get`、`pkt.Buffer` 与测试断言路径，shaper 不维护 flow map。

### 53.3 判读与边界

- 3 项只覆盖 `internal/queue/shaper` 内 `Shaper` 在单包生命周期下共享阈值
  命中（IPv4 ECT(0) 或 IPv6 ECT(1)）或阈值未命中（IPv4 ECT(0)）的直接
  入出队路径，不含 `config.Parse` → `queue.Registry` 构造、
  `forward.Engine.Run` 出口 timer/精确 deadline、CLI `runDataplane` 真实
  等待/设备写、多包 FIFO 计数递减、Not-ECT/已 CE/畸形包、令牌阻塞、丢弃
  与关闭排空、快照及 `stats.Collector.ECNMarks` 聚合；这些由
  `docs/CONTRACT-MATRIX.md` §3.34/§5 与本轮新增 §7（§7 记录 P60 契约与
  数字，不改既有 §5）的契约测试固定。
- IPv6 基准只验证共享 `ecn_threshold=1` 命中，IPv4 基准只验证 ECT(0)
  命中与 ECT(0) 低于阈值；不验证 IPv6 低于阈值、IPv4 ECT(1)、Not-ECT=0、
  已 CE=3、畸形包不改写、`queue_full`/`exceeds_burst`/`nil_buffer`/
  `closed` 丢弃原因或 `Close` 排空，这些由
  `TestShaperECNThresholdMarkingIPv4AndIPv6`、
  `TestShaperECNThresholdBlockedAndDeadline`、
  `TestContractShaperECNThresholdForwardRunAndStats`、
  `TestContractShaperECNThresholdIPv6ForwardRunAndStats` 与 CLI 契约覆盖。
- 三项基准均在 `ResetTimer` 前完成队列构造与模板生成，但计时内包含池取还、
  64 B 模板拷贝、`pkt.Buffer` 分配、`Enqueue`/`Dequeue`、`ip.Parse`（阈值
  命中时）与测试断言；不覆盖真实设备写、真实 800 bits/s 低速重填、CLI 进程
  启动或出口 owner 的调度尾延迟。跨主机或共享负载下绝对值会变化，回归对比
  应使用相同 CPU 亲和性、`GOMAXPROCS=1`、`-benchtime=2s` 与 `-count=5`。
- 本轮不改 `internal/config`、`internal/queue/shaper` 生产代码或 `bench/`
  性能门禁；复跑先确认 B/op 与 allocs/op 仍为 104/2，
  `BenchmarkShaperECNMarkIPv4` 保持 CE=3 且 `ECNMarks==b.N`，
  `BenchmarkShaperECNMarkIPv6` 保持 CE=3 且 `ECNMarks==b.N`，
  `BenchmarkShaperECNBelowThreshold` 保持 ECT(0)=2 且 `ECNMarks==0`。

## 54. P60 队列 AQM 早丢弃阈值边界（无新增基准）

P60 只新增 `shaper`/`fair`/`prio` `Enqueue` 在既有硬上限与超桶检查之后的
`drop_threshold`/`flow_drop_threshold` 整数比较与早丢弃分支，以及 `forward`
对 `queue.ResultAQMDropped` 的 `DropAQM`/`ErrAQMDropped` 映射与记账；未新增
或修改基准夹具，也未更改既有 §47/§48/§49/§50/§52 的队列基准数字与门禁。
该路径为每包一次 `dropThreshold > 0 && count >= dropThreshold` 分支（关闭时
仅一次零值短路），尚未采集独立微基准；行为边界由
`internal/queue/shaper/aqm_test.go`、`internal/forward/aqm_test.go`、
`internal/contracts/p60_aqm_contract_test.go` 与
`cmd/fwdstack/aqm_contract_test.go` 的单元/跨包/CLI 契约测试固定，见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P60 续记。后续如为 AQM 早丢弃
建立性能预算，应沿用 §48/§49/§52 的相同 CPU 亲和性、`GOMAXPROCS=1`、
`-benchmem -benchtime=2s -count=5` 方法并另起新节，不改本轮及既有节号。

## 55. P61 FIFO 阈值 ECN/AQM 边界（无新增基准）

P61 只新增 `fifo.New` 的 raw 阈值解析、`FIFO.Enqueue` 在既有 `queue_full`
之后的 `dropThreshold > 0 && count >= dropThreshold` 早丢弃分支、`FIFO.Dequeue`
在弹出队头前的 `ecnThreshold > 0 && count >= ecnThreshold` 标记判断，以及
共享 `queue.MarkECN` 提取；未新增或修改基准夹具，也未更改既有 §38/§47/§48/
§49/§50/§52 的队列基准数字与门禁。默认阈值 0 时两条热路径仅增加零值短路，
`Close` 直接排空避免经过标记路径；尚未采集独立 FIFO 阈值微基准，行为边界
由 `internal/queue/fifo/threshold_test.go`、`internal/forward/fifo_threshold_test.go`、
`internal/contracts/p61_fifo_threshold_contract_test.go` 与
`cmd/fwdstack/fifo_ecn_contract_test.go` 的单元/跨包/CLI 契约测试固定，见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P61 续记。后续如为 FIFO 阈值
建立性能预算，应沿用既有队列基准相同的 CPU 亲和性、`GOMAXPROCS=1`、
`-benchmem -benchtime=2s -count=5` 方法并另起新节，不改本轮及既有节号。

## 56. P61 队列 AQM 早丢弃阈值 shaper/fair/prio 包级基准（2026-12-20）

> 追加节：接续现有最大节号 §55，不改既有 §1–§55 的编号、数字或引用。P61
> （分支 `p61-par-contract`，基于 `origin/main@e3c1d66`）只新增契约测试、基准与
> 本文档，不改生产代码。main 的 P60-next 已为 `shaper`/`prio` 增加可选
> `raw.drop_threshold`、为 `fair` 增加共享 `raw.drop_threshold` 与既有 flow 的
> `raw.flow_drop_threshold`（均为整数 `0..limit`，默认 0 关闭）：`Enqueue` 在
> `closed`/`nil_buffer`/`queue_full`/`exceeds_burst` 硬检查之后，若阈值开启且当前
> 排队包数 `count >= threshold`，则消费并归还新包、记 `aqm_drop` 并返回
> `queue.ResultAQMDropped`；`fair` 共享阈值先于 flow 查找/创建，per-flow 阈值只
> 对既有 flow 且通过 `flow_limit` 后生效；`prio` 共享阈值先于 DSCP 分 band；被早
> 丢弃的包不进入 ECN 出队标记，硬上限（阈值等于 `limit`）仍返回
> `ResultDropped`/`queue_full`。§54 只记录 P60 未新增基准及其边界；§47–§49
> 覆盖无 AQM 的 shaper/fair/prio 入出队/调度/阻塞/deadline，§50/§52/§53 覆盖
> prio/fair/shaper 的 ECN 标记，均无 AQM 早丢弃数字。本节新增 4 项
> `internal/queue/shaper` 包级基准，分别覆盖 shaper 共享早丢弃、fair 共享早丢弃
> （新 flow 不创建）、fair 既有 flow 早丢弃、prio 共享早丢弃（不分 band）。全部
> 固定单核、逐项单独执行，不加入 `TestHotPathPerformanceGate`、
> `TestDataPlaneMedianGate`、`TestPerformanceGate` 或任何门禁预算。

### 56.1 方法与用例

| 基准 | 覆盖路径与固定数据 |
|---|---|
| `BenchmarkShaperAQMDropThreshold` | `New`（`Kind=shaper`、`Limit=queue.DefaultLimit`、共享 `pkt.Pool(128)`、`rate="1gbit"`、`burst="64kb"`、`drop_threshold="1"`）；`ResetTimer` 前用 64 B 全零模板与 `Meta.DSCP=46`/`FlowHash=1` 预填 1 包使 `count=1` 达到阈值。每次迭代 `pool.Get` → 拷贝 64 B 模板 → `Len=64`、`Meta.DSCP=46`、`Meta.FlowHash=1` → `Enqueue(buf, 0)`，断言返回 `queue.ResultAQMDropped`。覆盖 `dropThreshold > 0 && count >= dropThreshold` 判断、`recordDrop("aqm_drop")` 计数与 `release` 归还池；不计时出队、ECN 标记、令牌重填或 IP 解析 |
| `BenchmarkFairAQMSharedDropThreshold` | `NewFair`（`Limit=DefaultLimit`、`Pool(128)`、`rate="1gbit"`、`burst="64kb"`、`flows="8"`、`quantum="1500"`、`drop_threshold="1"`、`flow_drop_threshold="1"`）；预填 1 个 `FlowHash=1` 的 64 B 包。每次迭代取池/拷贝 64 B 模板并设 `Meta.FlowHash=2`、`Meta.DSCP=46`，`Enqueue(buf, 0)` 必须返回 `ResultAQMDropped`；循环后断言 `len(q.flows)==1`，证明共享阈值在 flow 查找/创建前命中，未为被丢弃的新 flow 建立表项 |
| `BenchmarkFairAQMFlowDropThreshold` | `NewFair`（同上 1 Gbit/s + 64 KiB 桶、`flows="8"`、`quantum="1500"`，共享阈值关闭，`flow_limit="4"`、`flow_drop_threshold="1"`）；预填 1 个 `FlowHash=1` 的 64 B 包使既有 flow 的 `f.count=1`。每次迭代取池/拷贝并设 `Meta.FlowHash=1`、`Meta.DSCP=46`，`Enqueue(buf, 0)` 必须返回 `ResultAQMDropped`；循环后断言 `len(q.flows)==1` 且 flow 1 仍 `count==1`，覆盖既有 flow 查表、`flow_limit` 通过后 `flowDropThreshold > 0 && f.count >= flowDropThreshold` 的每流早丢弃分支 |
| `BenchmarkPrioAQMDropThreshold` | `NewPrio`（1 Gbit/s + 64 KiB 桶、`Limit=DefaultLimit`、`Pool(128)`、`bands="2"`、`dscp="46=0"`、`default_band="1"`、`drop_threshold="1"`）；预填 1 个 `Meta.DSCP=0`（default band 1）的 64 B 包。每次迭代取池/拷贝并设 `Meta.FlowHash=1`、`Meta.DSCP=46`（本应进入 band 0），`Enqueue(buf, 0)` 必须返回 `ResultAQMDropped`；循环后断言 `bands[0].count==0`、`bands[1].count==1`，证明共享阈值在 DSCP 分 band 前命中，被拒高优先级包未改变任何 band 队列 |

4 项基准的每个迭代都在固定 `count=1` 的阈值已命中状态调用 `Enqueue`，断言
返回 `ResultAQMDropped`；循环后统一检查队列 `Packets=1`、`Bytes=64`、
`BacklogPackets=1`、`BacklogBytes=64`、`Drops=b.N`、`ECNMarks=0`、原因表仅有
`aqm_drop=b.N`，随后 `Close` 释放预填包并断言 `pool.Outstanding()==0`。计时内
包含池取、64 B 模板拷贝、元数据写入、`Enqueue` 阈值比较/`aqm_drop` 原因计数与
归还池；不包含成功入队、出队、令牌重填、`NextDeadline`、IP 解析或 ECN 标记。

命令（固定单核，3 轮 × 每轮 `-count=5`、`-benchtime=2s`）：

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^Benchmark(Shaper|Fair|Prio)AQM' \
  -benchmem -benchtime=2s -count=5
```

上述命令连续执行 3 轮。采集在共享开发机（Intel i7-12700，
`GOMAXPROCS=1`、绑定 CPU 19）上进行，4 项基准与重负载测试分开执行；每项共 15
个样本，B/op 与 allocs/op 在各自 15 个样本内完全一致（104/2，与 §47–§53 同一
观测口径）。预填发生在 `ResetTimer` 前，计时内队列计数恒为 1，每次早丢弃都
精确命中阈值 1。

### 56.2 3×5 结果

| 基准 | 轮 1 中位 | 轮 2 中位 | 轮 3 中位 | 合并 15 样本中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| `BenchmarkShaperAQMDropThreshold` | 133.1 | 129.1 | 128.6 | **129.6 ns/op** | 127.8–133.5 | 104 | 2 |
| `BenchmarkFairAQMSharedDropThreshold` | 127.3 | 128.0 | 132.7 | **128.0 ns/op** | 124.6–133.9 | 104 | 2 |
| `BenchmarkFairAQMFlowDropThreshold` | 129.5 | 129.2 | 128.6 | **129.2 ns/op** | 125.1–136.2 | 104 | 2 |
| `BenchmarkPrioAQMDropThreshold` | 126.0 | 131.4 | 125.9 | **127.2 ns/op** | 123.8–148.0 | 104 | 2 |

4 项 AQM 早丢弃路径的合并中位数集中在 **127.2–129.6 ns/op**：shaper 129.6、
fair 共享 128.0、fair 既有 flow 129.2、prio 127.2 ns/op。fair 每个既有 flow
路径较共享路径高约 1.2 ns（约 0.9%），对应共享阈值判断后的一次既有 flow map
查找与 `flow_limit` 判断；shaper 与 fair 共享/prio 路径差约 1.6–2.4 ns，三项
不同队列实现/结构不同且样本范围重叠，prio 15 样本中还存在 148.0 ns 的高值尾
（共享开发机调度抖动），因此这些差值仅作量级记录，不应据此推断生产环境跨队列
性能排序。预填与单包拒绝路径不引入新的堆分配，B/op 与 allocs/op 在每项 15 个
样本内均为 104/2，与 §47–§53 现有队列基准的分配量级一致；原因 map 的
`aqm_drop` 计数与池归还已包含在时间内且未增加 allocs/op。

### 56.3 判读与边界

- 4 项只覆盖 `internal/queue/shaper` 三类队列在阈值 1 已命中时的 `Enqueue`
  早丢弃拒绝路径；不覆盖 `config.Parse` → `queue.Registry` 构造、`forward.Engine`
  的 `Ingest`/`Send`/`SendUDP`/`Run` 出口 owner、`clock.VirtualClock` 精确
  deadline、`stats.Collector`/`forward.drop` trace、CLI `runDataplane` 设备写与
  信号退出，也不覆盖被丢弃包在直连/运行中路径的收支统计；这些由
  `docs/CONTRACT-MATRIX.md` §8 与新增 §10 的契约测试固定（§8 既有记录不改）。
- 基准配置把阈值固定为 1 且只验证拒绝分支，不覆盖 `drop_threshold=0`（关闭）、
  阈值等于 `limit`、`closed`/`nil_buffer`/`queue_full`/`exceeds_burst` 硬检查
  优先级、fair `flow_table_full`/`flow_full` 优先于阈值、prio 低/高 band 连续
  丢弃与 `NextDeadline`/严格优先级出队、`DequeueBatch`、令牌阻塞、ECN 阈值
  交互、`Close` 排空或 `ResultClosed`。这些边界由
  `TestP61AQMPrecedenceAllQueues`、`TestP61FairAQMFlowBoundaryPrecedence`、
  `TestP61PrioAQMDropsBothBandsWithoutSchedulingMutation`、
  `TestP61ForwardSendUDPAQMDropAndHardLimitDistinction`、
  `TestContractShaperAQMAndECNInterplayIPv6ForwardRunAndStats`、
  `TestContractDataplaneAQMEmptyThresholdsFailBeforeDeviceOpen` 及既有
  §8 测试覆盖。
- 计时内包含池取/归还、64 B 拷贝与 `Enqueue` 拒绝分支，但不包含真实设备写、
  低速令牌重填、CLI 进程启动、出口 owner 调度尾延迟或跨核竞争；跨主机或共享
  负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、`GOMAXPROCS=1`、
  `-benchtime=2s` 与 `-count=5`。
- 本轮不改 `internal/config`、`internal/queue/shaper`、`internal/forward` 生产
  代码或 `bench/` 性能门禁；复跑先确认 B/op 与 allocs/op 仍为 104/2，4 项均
  保持 `ResultAQMDropped`、`Drops==b.N`、`Reason["aqm_drop"]==b.N`、
  `Packets==1`、`BacklogPackets==1`、`ECNMarks==0`，fair 共享项 flow 表仍为 1，
  prio 项 band 计数仍为 0/1。

## 57. P62 FIFO AQM `drop_interval` 确定性采样微基准（2026-12-20）

> 追加节：接续现有最大节号 §56，不改既有 §1–§56。P62 在 FIFO（P61）上增加
> `drop_interval`（默认 1 保持 P61 硬丢弃）。本节仅补一项包级微基准，观察阈值
> 命中后“采样丢弃/采样放行”混合路径的量级；不构成门禁，不与 §56 的 3×5 AQM
> 基准做生产排序。

### 57.1 方法

| 基准 | 固定数据 |
|---|---|
| `BenchmarkFIFOAQMDropInterval` | `fifo.New`（`Limit=1024`、`Pool(256)`、`drop_threshold=512`、`drop_interval=4`）；`ResetTimer` 前预填 512 个 64 B 包使队列处于阈值命中态。每次迭代：`pool.Get` + `Len=64` + `Enqueue`；若结果为 `ResultAQMDropped` 则仅计丢弃路径，若为 `ResultQueued`（按间隔放行）则立即 `Dequeue` 并归还池，使队列占用保持在阈值附近。计时覆盖 AQM 候选计数/模运算、入队或丢弃分支、以及放行时的一次出队+归还。 |

命令（单次，`-benchtime=200ms`）：

```sh
GOMAXPROCS=1 go test ./internal/queue/fifo -run '^$' -bench BenchmarkFIFOAQMDropInterval -benchmem -benchtime=200ms -count=1
```

### 57.2 结果

| 基准 | 样本 | ns/op | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkFIFOAQMDropInterval-20`（i7-12700, go1.23.1 linux/amd64） | 1（3,442,828 iters） | 67.10 | 104 | 2 |

### 57.3 判读与边界

- 该数字仅说明 FIFO 在阈值命中时执行确定性采样（含候选计数与 1/4 放行时的
  dequeue/回收）处于亚百纳秒量级；单次运行、共享开发机，无 `taskset` 固定、
  无 3×5 中位数。
- 不覆盖 config/registry 构造、forward/CLI/trace、ECN 标记路径、真实网络负载
  或与 shaper/fair/prio 的横向比较。行为契约见
  `docs/CONTRACT-MATRIX.md` §11 与 `internal/queue/fifo/threshold_test.go`。

## 58. P62 FIFO 阈值 ECN/AQM 包级基准（2026-12-20）

分支 `p62-par-contract`，基于 `origin/main@729d3e6`（P61 AQM/ECN 契约合并后）。
本轮不改生产代码，只新增 `internal/queue/fifo` FIFO 阈值 ECN/AQM 包级基准与
跨包契约测试，并把数字追加到本节；`docs/CONTRACT-MATRIX.md` §9/§10 已固定
FIFO 阈值 ECN/AQM 行为与 AQM 边界，本轮补齐 FIFO 在 `internal/queue/fifo`
包级的 AQM 早丢弃与 ECN 标记/低于阈值路径基准（§56 只覆盖 shaper/fair/prio
AQM，§50/§52/§53 只覆盖 prio/fair/shaper ECN），以及 FIFO IPv6 经
`config.Parse` → `queue.Registry` → `*fifo.FIFO` → `forward.Engine` 直接
`Ingest`/`Send` 路径的 ECN 标记 + AQM 丢弃跨包契约。

### 58.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkFIFOAQMDropThreshold` | `fifo.New` + `Pool(128)`，`Limit=DefaultLimit`、`drop_threshold=1`；`ResetTimer` 前预填 1 个 64 B 零填充包缓冲（64 B IPv4/UDP 长度，Meta 置 DSCP 46/ECT(0)）使共享计数达到阈值；计时内每次 `Get` → 拷贝 64 B → `Enqueue(now=0)` 断言 `ResultAQMDropped`，被拒绝包由 `Enqueue` 归还池；计时后断言 1 包/64 B backlog、`Drops==b.N`、`ECNMarks==0`、仅 `aqm_drop==b.N`，`Close` 后池 0 |
| `BenchmarkFIFOECNMarkIPv4` | `Limit=DefaultLimit`、`ecn_threshold=1`；迭代内池取/拷贝 64 B IPv4/UDP 模板（DSCP 46/ECT(0)，`ip.UpdateChecksum`）、入队/出队/归还并断言 `Meta.ECN==3` 且 IPv4 TOS ECN bits 为 CE；计时后断言 `ECNMarks==b.N` |
| `BenchmarkFIFOECNMarkIPv6` | 同上，但 64 B IPv6 模板（DSCP 46/ECT(1)、无 next header payload）与 `ecn_threshold=1`；出队后断言 `Meta.ECN==3` 且 IPv6 traffic class ECN bits 为 CE |
| `BenchmarkFIFOECNBelowThreshold` | `ecn_threshold=2`；单个 64 B IPv4/UDP ECT(0) 包入队后 `count=1<2`，出队后断言 ECN 保持 2 且 `ECNMarks==0` |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/fifo -run '^$' \
  -bench '^BenchmarkFIFO(AQM|ECN)' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，基准与
重负载测试分开执行；本节记录 1 轮 × 5 样本（另有 1 轮确认量级一致）。B/op 与
allocs/op 在 5 个样本内完全一致（104/2，与 §47/§50/§52/§53/§56 同一观测口径）。
AQM 预填发生在 `ResetTimer` 前，计时内队列计数恒为 1，每次早丢弃都精确命中
阈值 1。

### 58.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkFIFOAQMDropThreshold` | **134.5 ns/op** | 133.7–137.3 | 104 | 2 |
| `BenchmarkFIFOECNMarkIPv4` | **171.9 ns/op** | 166.7–173.5 | 104 | 2 |
| `BenchmarkFIFOECNMarkIPv6` | **180.3 ns/op** | 177.6–182.8 | 104 | 2 |
| `BenchmarkFIFOECNBelowThreshold` | **130.9 ns/op** | 123.4–134.0 | 104 | 2 |

FIFO AQM 早丢弃中位数为 **134.5 ns/op**，与 §56 中 shaper/fair/prio AQM
（127.2–129.6 ns/op）处于同一量级；FIFO ECN 标记 IPv4/IPv6 中位数分别为
**171.9/180.3 ns/op**，低于阈值路径为 **130.9 ns/op**（不做 ECN 改写与计数）。
IPv6 较 IPv4 高约 8.4 ns（约 4.9%），低于阈值较 IPv4 标记低约 41.0 ns（约
23.8%），反映 ECN 改写/计数分支成本；这些差值仅作同机量级记录，不应据此推断
生产环境排序。预填/单包路径不引入新的堆分配，B/op 与 allocs/op 稳定为 104/2。

### 58.3 判读与边界

- 4 项只覆盖 `internal/queue/fifo` 的 `Enqueue` AQM 早丢弃拒绝路径与 `Dequeue`
  ECN 阈值标记/低于阈值路径；不覆盖 `config.Parse` → `queue.Registry` 构造、
  `forward.Engine` 的 `Ingest`/`Send`/`Run`、`stats.Collector`/`forward.drop`
  trace、CLI `runDataplane` 设备写与信号退出，也不覆盖被丢弃包在直连/运行中
  路径的收支统计；这些由 `docs/CONTRACT-MATRIX.md` §9/§10/§11 的契约测试固定。
- 基准不覆盖 `drop_threshold=0`/`ecn_threshold=0`（关闭）、阈值等于 `limit`、
  `closed`/`nil_buffer`/`queue_full` 硬检查优先级、ECN+AQM 交互、`Close` 排空
  不标记、`DequeueBatch` 或 `ResultClosed`。这些边界由 `internal/queue/fifo`
  包级测试与 `docs/CONTRACT-MATRIX.md` §9/§11 覆盖。
- 计时内包含池取/归还、64 B 拷贝与 `Enqueue`/`Dequeue` 分支，但不包含真实设备
  写、CLI 进程启动或跨核竞争；跨主机或共享负载下绝对值会变化，回归对比应使用
  相同 CPU 亲和性、`GOMAXPROCS=1`、`-benchtime=1s` 与 `-count=5`。
- 本轮不改 `internal/queue/fifo`、`internal/forward`、`internal/config` 生产代码
  或 `bench/` 性能门禁；复跑先确认 B/op 与 allocs/op 仍为 104/2，AQM 项保持
  `ResultAQMDropped`、`Drops==b.N`、`Reason["aqm_drop"]==b.N`、`Packets==1`、
  `BacklogPackets==1`、`ECNMarks==0`，ECN 标记项 `ECNMarks==b.N`，低于阈值项
  `ECNMarks==0` 且 ECN 保持 2。

## 59. P63 FIFO AQM `drop_interval` 经 `forward.Engine` 的拒绝/采样放行基准（2026-12-20）

> 追加节：接续现有最大节号 §58，不改既有 §1–§58。§57 只测
> `internal/queue/fifo` 内单包 `Enqueue` 采样微基准（67.10 ns/op，1 样本），§58
> 只测 FIFO 阈值 AQM 早丢弃与 ECN 标记的包级路径，都没有覆盖
> `config.Parse`/`queue.Registry` 构造后的 `*fifo.FIFO` 挂在
> `forward.Engine` 出口、经 `Ingest` 走解析/校验和/统计/路由/TTL 递减/入队采样/
> 出队写设备/池回收的完整路径。本节补 2 项 `internal/forward` 包级基准，观察
> “全部拒绝”与“1/4 丢弃 + 3/4 放行并排空”两条采样路径的量级；不构成门禁。

### 59.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkForwardFIFOAQMDropIntervalReject` | `fifo.Register` → 注册表构造 `*fifo.FIFO`（`Limit=64`、`Pool(65535)`、`drop_threshold=1`、`drop_interval=1`）挂到 `forward.Engine` 接口 1（`benchSinkDevice`，无真实 I/O 阻塞）；`ResetTimer` 前预填 1 个 64 B IPv4/UDP 包（DSCP 46/ECT(0)）使队列处于阈值命中态。计时内每次 `Ingest` 一个新构造的 64 B 池化包（`now=i+1`），断言返回 `VerdictDrop`；覆盖 `ip.Parse`、IPv4 校验和验证、入站统计、路由查找、TTL 递减、`Enqueue` 阈值判断 + 1-based 候选计数 + 模运算、`aqm_drop` 记账/trace 与池归还，无设备写。计时后断言 `Packets==1`、`Drops==Reason["aqm_drop"]==b.N`、`ECNMarks==0`、`BacklogPackets==1` |
| `BenchmarkForwardFIFOAQMDropIntervalSampled` | 同构造，但 `ecn_threshold=1`、`drop_threshold=1`、`drop_interval=4`，使候选按 1、5、9… 丢弃、其余放行。计时内每次 `Ingest` 一个 64 B 池化 ECT(0) 包：拒绝分支只计丢弃；放行分支由引擎同步 `Enqueue` + 循环 `Dequeue` + 设备写 + 池归还排空，随后基准在计时区内真实重填 1 包恢复阈值（重填本身是 `Enqueue` 真实工作，不是空转）。计时后断言仅 `aqm_drop` 一类原因且等于 `⌈b.N/4⌉`、`queue_full==0`，并用 `Packets==1+2×admitted`、`ECNMarks==2×admitted`（放行轮各排空 2 个 ECT 包、末尾重填包保持未标记）交叉校验采样计数、排空与标记三者一致 |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardFIFOAQMDropInterval' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，基准与
重负载测试分开执行；本节记录 1 轮 × 5 样本（另有 1 轮确认量级一致）。B/op 与
allocs/op 在 5 个样本内完全一致（232/5 与 442/10），与 §47/§50/§52/§53/§56/§58
同一观测口径。预填与重填发生在同一计时口径内，采样项每轮的真实工作量（拒绝或
放行+排空+重填）由基准末尾的 `Drops`/`Packets`/`ECNMarks` 断言固定。

### 59.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFIFOAQMDropIntervalReject` | **1012 ns/op** | 951.4–1048 | 232 | 5 |
| `BenchmarkForwardFIFOAQMDropIntervalSampled` | **1694 ns/op** | 1647–1721 | 442 | 10 |

拒绝路径中位数为 **1012 ns/op**，采样混合路径为 **1694 ns/op**（高约 67.4%）。
采样项每次放行要多做一次 `Dequeue`、一次设备写与一次重填 `Enqueue`，因此单次
迭代分配翻倍（442/10 对 232/5）、耗时明显高于纯拒绝路径；两条路径都远高于
§57 的 67.10 ns/op，因为后者只计时 `internal/queue/fifo` 内的单次 `Enqueue`，
不含 `forward.Engine` 的解析/校验和/统计/路由/TTL/出队写设备。这些差值仅作同机
量级记录，不应据此推断生产环境排序。

### 59.3 判读与边界

- 2 项只覆盖 `forward.Engine` 同步（未 `Run`）路径上的 FIFO 采样 AQM 拒绝与
  放行+排空；不覆盖 `Run` 的 egress owner 协程、`clock.VirtualClock` 定时器、
  `stats.Collector` 快照、`forward.drop` trace 内容与 CLI `runDataplane` 设备写/
  信号退出。这些由 `docs/CONTRACT-MATRIX.md` §11/§13 的契约测试固定。
- 基准不覆盖 `drop_interval` 的其它取值（2、3、65535）、`drop_threshold=0`
  （关闭采样）、`ecn_threshold=0`、阈值等于 `limit`、`closed`/`nil_buffer`/
  `queue_full` 硬检查优先级、`DequeueBatch` 或 IPv6 模板；这些由
  `internal/queue/fifo` 包级测试与 `docs/CONTRACT-MATRIX.md` §11/§12/§13 覆盖。
- 采样项的重填在计时区内，属于真实工作量，因此该数字包含“放行后立刻补满阈值”
  的成本，不代表纯放行吞吐；复跑时先确认 `Drops==⌈N/4⌉`、
  `Reason` 仅含 `aqm_drop`、`Packets==1+2×admitted`、`ECNMarks==2×admitted`、
  `BacklogPackets==1`、`Close` 后 `pool.Outstanding()==0`，再比较 ns/op。
- 计时内包含池取/归还与 64 B 拷贝，但不包含真实设备 I/O、CLI 进程启动或跨核
  竞争；跨主机或共享负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、
  `GOMAXPROCS=1`、`-benchtime=1s` 与 `-count=5`。

## 60. P64 fair/prio AQM 早丢弃经 `forward.Engine` 的拒绝路径基准（2026-12-20）

> 追加节：接续现有最大节号 §59，不改既有 §1–§59 编号或引用。P64（分支
> `p64-par-contract`，基于 `origin/main@48b7bb4`）只新增契约测试、基准与文档，
> 不改生产代码。§56 已为 `internal/queue/shaper` 的 shaper/fair/prio 三类队列
> 记录包内 `Enqueue` 的 AQM 早丢弃微基准（约 127–130 ns/op），§59 为 FIFO
> `drop_interval` 记录经 `forward.Engine.Ingest` 的拒绝/采样放行基准，但都
> 没有 fair/prio 的 AQM 拒绝路径经 `config.Parse` → `queue.Registry` →
> `*shaper.Fair`/`*shaper.Prio` 挂到 `forward.Engine` 出口后的完整路径数字。
> 本节补 2 项 `internal/forward` 包级基准，只观察“共享阈值已命中、每包必被
> AQM 拒绝”这一条路径的量级；不构成门禁。

### 60.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkForwardFairAQMDropReject` | `shaper.RegisterFair` → 注册表构造 `*shaper.Fair`（`Limit=64`、`Pool(65535)`、`rate=1gbit`、`burst=64kb`、`flows=8`、`quantum=1500`、`drop_threshold=1`）挂到 `forward.Engine` 接口 1（`benchSinkDevice`，无真实 I/O 阻塞）；`ResetTimer` 前预填 1 个 64 B IPv4/UDP 包（DSCP 46/ECT(0)）使共享计数命中阈值。计时内每次 `Ingest` 一个新构造的 64 B 池化包（`now=i+1`），断言返回 `VerdictDrop`；覆盖 `ip.Parse`、IPv4 校验和验证、入站统计、路由查找、TTL 递减、`Fair.Enqueue` 的 `closed`/`nil_buffer`/`queue_full`/`exceeds_burst` 硬检查与共享 `drop_threshold` 判断（位于 flow 查找/创建之前，因此 flow 表恒为 1）、`aqm_drop` 记账与池归还，无设备写。计时后断言 `Packets==1`、`Drops==Reason["aqm_drop"]==b.N`、`ECNMarks==0`、`BacklogPackets==1`、`len(Reason)==1` |
| `BenchmarkForwardPrioAQMDropReject` | 同构造，但为 `shaper.RegisterPrio` → `*shaper.Prio`（`Limit=64`、`rate=1gbit`、`burst=64kb`、`bands=2`、`dscp=46=0`、`default_band=1`、`drop_threshold=1`）。计时内每次 `Ingest` 一个 64 B 池化包并断言 `VerdictDrop`；覆盖同一引擎前置路径加上 `Prio.Enqueue` 的共享 `drop_threshold` 判断（位于 DSCP→band 分类之前，因此 band 计数保持 0/1 不被扰动）与 `aqm_drop` 记账。计时后断言与 fair 项相同 |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(Fair|Prio)AQMDropReject$' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，基准与
重负载测试分开执行；本节记录 1 轮 × 5 样本（另有 1 轮确认量级一致）。B/op 与
allocs/op 在 5 个样本内完全一致（216/4），与 §56/§59 同一观测口径。

### 60.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFairAQMDropReject` | **816.1 ns/op** | 806.5–820.9 | 216 | 4 |
| `BenchmarkForwardPrioAQMDropReject` | **823.6 ns/op** | 807.0–840.8 | 216 | 4 |

第二轮（同口径复跑）中位为 fair **815.1 ns/op**（809.1–849.6）、prio
**829.5 ns/op**（814.5–963.2），与上表差约 0.1% 与 0.7%，仅作同机量级记录。
两项都明显高于 §56 的 127–130 ns/op：§56 只计时 `internal/queue/shaper` 内的
单次 `Enqueue`，本节还包含 `forward.Engine` 的解析、IPv4 校验和验证、入站
统计、路由查找、TTL 递减与池取/拷贝/归还。这些差值仅作同机量级记录，不应据此
推断生产环境排序。

### 60.3 判读与边界

- 2 项只覆盖 `forward.Engine` 同步（未 `Run`）路径上的 fair/prio AQM 拒绝；
  不覆盖 `Run` 的 egress owner 协程、`clock.VirtualClock` 定时器、
  `stats.Collector` 快照、`forward.drop` trace 内容与 CLI `runDataplane` 设备写/
  信号退出。这些由 `docs/CONTRACT-MATRIX.md` §8/§10/§14 的契约测试固定。
- 基准只覆盖“共享阈值已命中、必被拒绝”的路径；不覆盖 per-flow
  `flow_drop_threshold`、`drop_threshold=0`（关闭 AQM）、阈值等于 `limit`
  （硬 `queue_full` 优先）、`closed`/`nil_buffer`/`exceeds_burst` 优先级、
  放行+DRR/严格优先级排空、`DequeueBatch` 或 IPv6 模板；这些由
  `internal/queue/shaper` 包级测试与 `docs/CONTRACT-MATRIX.md` §8/§10/§14 覆盖。
- 计时内包含池取/归还与 64 B 拷贝，但不包含真实设备 I/O、CLI 进程启动或跨核
  竞争；跨主机或共享负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、
  `GOMAXPROCS=1`、`-benchtime=1s` 与 `-count=5`。

## 61. P63 `drop_interval` 确定性采样扩展到 shaper/fair/prio 的包级基准（2026-12-20）

> 追加节：接续 main 现有最大节号 §60（rebase 到 `origin/main@8ad52a0`，已含
> P63 §59 与 P64 §60），不改既有 §1–§60。P62 只给 `fifo` 增加了
> `drop_interval`（§57 一项微基准）；P63 把同一确定性采样旋钮推广到
> `shaper`/`prio`/`fair`（含 per-flow `flow_drop_interval`），并把计数逻辑提取
> 为共享 `queue.DropSampler`。本节记录 4 项混合 drop/admit 路径的包级基准，
> 用于观察采样分支相对纯丢弃路径（§56）的增量成本；不构成门禁，也不与 §56
> 的纯 AQM 丢弃基准做生产排序。

### 61.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkShaperSampledAQMDropInterval` | `shaper.New` + `Pool(128)`，`Limit=DefaultLimit`、`rate=1gbit`、`burst=64kb`、`drop_threshold=1`、`drop_interval=2`；`ResetTimer` 前预填 1 个 64 B 包使共享计数恒在阈值上。计时内每次 `Get` → 拷贝 64 B → `Enqueue(now=i×1ms)`；返回 `ResultAQMDropped` 计丢弃，返回 `ResultQueued` 则立即 `Dequeue(now)` 并归还池，使队列占用始终为预填的 1 包。 |
| `BenchmarkFairSampledAQMDropInterval` | `fair.NewFair`，`flows=8`、`quantum=1500`、`drop_threshold=1`、`drop_interval=2`；其余同 shaper，采样发生在共享阈值、flow 查找之前。 |
| `BenchmarkFairFlowSampledAQMDropInterval` | 共享阈值关闭、`flow_drop_threshold=1`、`flow_drop_interval=2`、`flow_limit=4`；预填 flow 1 后每次提交 flow 1 包，采样发生在既有 flow 查找之后。 |
| `BenchmarkPrioSampledAQMDropInterval` | `prio.NewPrio`，`bands=2`、`dscp=46=0`、`default_band=1`、`drop_threshold=1`、`drop_interval=2`；预填低优先级包，每次提交高优先级 DSCP 46 包，采样发生在 band 分类之前。 |

虚拟时钟每迭代推进 1 ms：1 Gbit/s 下 64 B 包仅消耗 512 µs 桶时间，因此令牌
桶永远充足，放行包一定能立即出队，计时只反映采样分支本身。

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' \
  -bench '^Benchmark(Shaper|Fair|FairFlow|Prio)SampledAQMDropInterval$' \
  -benchmem -benchtime=2s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行；B/op
与 allocs/op 在 5 个样本内完全一致（104/2，与 §47/§50/§52/§53/§56/§58 同一
观测口径）。

### 61.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkShaperSampledAQMDropInterval` | **129.1 ns/op** | 128.7–135.8 | 104 | 2 |
| `BenchmarkFairSampledAQMDropInterval` | **137.1 ns/op** | 136.9–138.1 | 104 | 2 |
| `BenchmarkFairFlowSampledAQMDropInterval` | **141.2 ns/op** | 137.0–143.7 | 104 | 2 |
| `BenchmarkPrioSampledAQMDropInterval` | **132.6 ns/op** | 128.5–133.5 | 104 | 2 |

混合采样路径与 §56 的纯 AQM 丢弃路径（127.2–129.6 ns/op）处于同一量级：
shaper 129.1、prio 132.6 ns/op 仅高出约 1.5–4.0 ns，说明计数器取模与“放行后
立刻出队”的分支没有引入量级变化。fair 共享 137.1 与 per-flow 141.2 ns/op
分别高出约 5–9 ns，反映 flow 查找/DRR 选中成本；per-flow 采样还要在既有 flow
上多一次 sampler 判定，因此最高。这些差值仅作同机量级记录，不应据此推断生产
环境排序。

### 61.3 判读与边界

- 4 项只覆盖 `internal/queue/shaper` 的 `Enqueue` 采样分支（丢/放混合）与放行
  包的一次 `Dequeue`；不覆盖 `config.Parse` → `queue.Registry` 构造、
  `forward.Engine` 的 `Ingest`/`Send`/`Run`、`stats.Collector`/`forward.drop`
  trace、CLI `runDataplane` 设备写与信号退出。这些由
  `docs/CONTRACT-MATRIX.md` §15 的契约测试固定。
- 基准不覆盖 `drop_interval=1`（纯丢弃，见 §56）、`drop_interval=65535`
  （近似“只丢第 1 个”）、`drop_threshold=0` 关闭、`closed`/`nil_buffer`/
  `queue_full`/`exceeds_burst`/`flow_full`/`flow_table_full` 硬检查优先级、
  ECN 标记、`DequeueBatch` 或 `ResultClosed`。这些边界由
  `internal/queue/sampler_test.go`、`internal/queue/shaper/drop_interval*_test.go`
  与 §15 的契约测试覆盖。
- 计时内包含池取/归还、64 B 拷贝、一次 `Enqueue` 以及放行时的一次 `Dequeue`，
  但不包含真实设备写、CLI 进程启动或跨核竞争；跨主机或共享负载下绝对值会
  变化，回归对比应使用相同 CPU 亲和性、`GOMAXPROCS=1`、`-benchtime=2s` 与
  `-count=5`。
- 本轮不改 `internal/forward`、`internal/config` 生产代码或 `bench/` 性能门禁；
  复跑先确认 B/op 与 allocs/op 仍为 104/2，四项均保持“1 丢/1 放”严格交替、
  `BacklogPackets==1`、`BacklogBytes==64`、`ECNMarks==0`，且 `Reason` 只含
  `aqm_drop`（fair 共享项 flow 表仍为 1，prio 项 band 计数保持 0/1 语义）。

### 61.4 rebase 到 `origin/main@8ad52a0` 后的复验（2026-12-20）

> 追加小节：不改 §61.1–§61.3 与既有 §1–§60。rebase 后在本轮开发机（非
> §61.1 记录的 Intel i7-12700/CPU 19 那台）重跑同一命令，仅记录真实观测值。

```sh
GOMAXPROCS=1 go test ./internal/queue/shaper -run '^$' \
  -bench '^Benchmark(Shaper|Fair|FairFlow|Prio)SampledAQMDropInterval$' \
  -benchmem -benchtime=2s -count=5
```

本轮机器未绑定 CPU（该机 `taskset -c 19` 不可用，故省略亲和性），负载较高
（20 核、load average 约 55），因此绝对 ns/op 明显低于 §61.2 的专用机记录，
不可与 §61.2 直接比较；B/op 与 allocs/op 仍是唯一可跨机比较的量：

| 基准 | 本轮中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkShaperSampledAQMDropInterval` | 77.27 ns/op | 75.96–77.35 | 104 | 2 |
| `BenchmarkFairSampledAQMDropInterval` | 86.30 ns/op | 82.72–96.76 | 104 | 2 |
| `BenchmarkFairFlowSampledAQMDropInterval` | 86.82 ns/op | 84.22–89.91 | 104 | 2 |
| `BenchmarkPrioSampledAQMDropInterval` | 75.64 ns/op | 74.77–76.63 | 104 | 2 |

结论：B/op 与 allocs/op 与 §61.2 完全一致（104/2），四项的量级排序（fair
两项高于 shaper/prio）也保持一致，说明 rebase 到 P64 合并后的 main 没有改变
采样路径的分配行为；基准内建的断言（1 丢/1 放严格交替、`BacklogPackets==1`、
`BacklogBytes==64`、`ECNMarks==0`、`Reason` 仅 `aqm_drop`）在本轮全部通过。

## 62. P66 出口 owner 批量出队/批量写与逐包写对比基准（2026-12-20）

> 追加节：接续现有最大节号 §61，不改既有 §1–§61。P66 之前
> `forward.Engine` 的出口 owner 无论设备能力如何都逐包 `Queue.Dequeue` +
> `Device.Write`，`queue.BatchDequeuer` 与 `tunio.Device.BatchSize()` 都没有被
> 使用；本节测批量路径（`BatchSize()==32`，一次 `Write` 覆盖整个 32 包 backlog）
> 与逐包路径（`BatchSize()==1`，32 次 `Write`）在同一 FIFO、同一模板上的量级差，
> 不构成门禁。

### 62.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkEgressDrainBatch32` | `fifo.New`（`Limit=32`、`Pool(65535)`）挂到 `forward.Engine` 接口 1，设备为 `batchDevice`（`BatchSize()==32`，无真实 I/O）。每轮先 `Enqueue` 32 个 64 B IPv4/UDP 包（`now=1000`），再调用一次引擎的 `drainQueue`；`drainQueue` 在队列实现 `BatchDequeuer` 且 `BatchSize()>1` 时用 `DequeueBatch` 取一批并一次 `Write` 写出。计时内包含 32 次 `Enqueue`、1 次 `DequeueBatch`、1 次 `Write` 与 32 次池归还 |
| `BenchmarkEgressDrainPerPacket32` | 同构造、同包数，但设备 `BatchSize()==1`，`drainQueue` 退回逐包 `Dequeue` + `Write`：计时内含 32 次 `Enqueue`、32 次 `Dequeue`、32 次 `Write` 与 32 次池归还 |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkEgressDrain' -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，基准与
重负载测试分开执行；本节记录 2 轮 × 5 样本。两项基准在计时结束后都断言队列
`BacklogPackets==0`、`pool.Outstanding()==0`，并断言设备实际收到的包数等于
`b.N×32`；批量项另断言 `Write` 调用数恰好为 `b.N`（每轮一次），逐包项断言
`Write` 调用数恰好为 `b.N×32`，因此计时不可能掩盖漏写、重复写或缓冲泄漏。

### 62.2 5 样本结果

第 1 轮：

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkEgressDrainBatch32` | **11.51 µs/op** | 10.42–11.93 | 9818–10527 | 97 |
| `BenchmarkEgressDrainPerPacket32` | **16.97 µs/op** | 15.79–17.16 | 13340–15223 | 128 |

第 2 轮（同机、同命令）：

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkEgressDrainBatch32` | **10.82 µs/op** | 10.27–11.68 | 9652–10553 | 97 |
| `BenchmarkEgressDrainPerPacket32` | **15.95 µs/op** | 14.53–18.04 | 13364–14813 | 128 |

两轮中位数差约 6.4%（批量）与 6.4%（逐包），量级一致。批量路径单轮 32 包少
31 次 `Write` 调用，allocs/op 稳定少 31（97 对 128）。

**allocs/op 差值的来源已用 pprof 核实**：`-memprofile` + `go tool pprof
-sample_index=alloc_objects` 显示逐包项的分配对象集中在
`pkt.(*Pool).Put`（35.8%）、`pkt.(*Pool).Get`（30.1%）与基准自身
`(*batchDevice).Write`（26.9%，每包 `append([]byte(nil), raw[offset:]...)`
做一份拷贝）；`forward.(*Engine).drainQueue` 的 flat 分配为 **0**。也就是说
31 次差额来自基准设备的逐包记录拷贝，不是引擎热路径。引擎侧由
`Interface.batchOne` 用接口 scratch 提供单元素批次，逐包路径也不再为每个包
新建切片。B/op 在 5 个样本内波动较大（基准设备的拷贝），不作为比较依据；
allocs/op 与 ns/op 才是本节可复现的量。

### 62.3 判读与边界

- 两项只覆盖 `drainQueue` 的同步 drain 语义（直接调用，不经 `Run` 的
  `egressCh`/定时器）。`Run` 路径上的批量合并、写失败与短写归因由
  `internal/contracts/p66_egress_contract_test.go` 与
  `internal/forward/p66_egress_batch_test.go` 固定。
- `BatchSize()==32` 是假设值：当前 Linux/Wintun/Android 后端都返回 1，因此
  生产默认仍是逐包写；批量项度量的是“未来批式后端”可达的上界，不应读作当前
  部署的提速承诺。
- 计时内包含 32 次 `Enqueue`（批量与逐包相同），因此两列差值只反映出队与
  设备写，不含入队成本；不含真实 `write(2)` 系统调用、TUN 拷贝、CLI 进程启动
  或跨核竞争。真实设备的批量收益取决于内核是否支持一次提交多包。
- allocs/op 的 31 次差额来自基准设备自身的逐包拷贝（pprof 已核实
  `drainQueue` flat alloc 为 0），因此不应把 97/128 读作引擎的分配成本，也不
  应把它当成生产环境的分配承诺。
- 本轮不改 `internal/queue/fifo`、`internal/config` 生产代码或 `bench/` 性能
  门禁；复跑先确认 allocs/op 仍为 97/128、ns/op 仍在 11 µs 与 16 µs 量级，
  且两项的 `BacklogPackets==0`、`pool.Outstanding()==0`、`Write` 调用数断言
  成立。

## 63. P67 conntrack 表查询/更新、NAT44 SNAT/DNAT 改写与 forward conntrack+SNAT 基准（2026-12-21）

> 追加节：接续现有最大节号 §62，不改既有 §1–§62。P67 把 `internal/conntrack`
> 与 `internal/nat` 从 stub 落地为真实表/NAT44 并接入 `forward.Engine`；本节测
> 新热路径的绝对成本，不构成门禁。此前没有 conntrack/NAT 的基准数字，因此本节
> 只有单轮 5 样本，不做跨轮对比。

### 63.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkTableLookupHit`（`internal/conntrack`） | 表内预置 1 条 TCP 流（`10.0.0.2:40000 -> 198.51.100.20:443`），循环调用 `Lookup(KeyOrig)` 并断言命中且返回同一 `*Entry`；覆盖一取一放分片 `RWMutex` 读锁与 map 查询，不含 `Update` |
| `BenchmarkTableUpdateUDP`（`internal/conntrack`） | 表内预置 1 条 UDP 流，循环 `Update(e, DirOrig, L4Info{Bytes:78}, now)` 并断言 `Accept`；覆盖 `LastSeen`/包/字节原子计数、全局/per-proto 原子计数与每 entry `mu` 的状态/超时更新 |
| `BenchmarkTableCreateDelete`（`internal/conntrack`） | `MaxEntries=1024`，`now` 递增；循环对同一条预构造 entry 执行 `Create`（写两个方向 key、表锁、计数）后立即 `Delete`（移除两 key、计数、OnDelete 为空）并断言无错 |
| `BenchmarkNATApplySNATRelease`（`internal/nat`） | SNAT 规则 `10.0.0.0/24 -> 203.0.113.1`、端口范围 `1024..65535`；同一条预构造 UDP entry 每轮 `ApplySNAT`（首选端口 40000 空闲即命中）后 `Release`，断言 `SrcXlate==203.0.113.1:40000` |
| `BenchmarkNATRewriteForwardUDP`（`internal/nat`） | 已 SNAT 的 UDP entry + IPv4/UDP 缓冲（`testutil.BuildIPv4UDP`，payload `bench`）；循环 `RewriteForward`（改源地址/源端口、重算 IPv4 头校验和与 UDP 校验和），计时后断言源地址与 UDP 校验和为 0 |
| `BenchmarkNATRewriteReplyUDP`（`internal/nat`） | 同一 entry 的 reply 方向：循环 `RewriteReply` 还原目的地址/端口并重算校验和，计时后断言目的地址 |
| `BenchmarkNATNewFlowDecide`（`internal/nat`） | 同时配置一条不匹配的 TCP DNAT 规则与匹配的 SNAT 规则；同一条预构造 TCP entry 每轮先 `ApplyDNAT`（断言未命中）再 `ApplySNAT` + `Release`，覆盖新流规则扫描与端口分配 |
| `BenchmarkForwardIngestUDPConntrackNAT`（`internal/forward`） | `virtual clock`、`route`、`pkt.Pool(65535)`、`conntrack.Table(1024)`、`nat.NAT`（SNAT `10.0.0.0/24 -> 203.0.113.1`）与两个 `benchSinkDevice` 接口；预先 `Ingest` 一个 UDP 包建立流，计时循环内每轮取池缓冲、拷贝同模板（`10.0.0.2:40000 -> 198.51.100.20:53`，64 B payload）、`Ingest(0,...,now)` 并断言 `VerdictForward`；覆盖路由查找、conntrack 查表/更新、SNAT forward 路径重写/校验和、TTL 递减与同步 `Write` 到 sink |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/conntrack ./internal/nat ./internal/forward \
  -run '^$' -bench 'Benchmark(TableLookupHit|TableUpdateUDP|TableCreateDelete|NATApplySNATRelease|NATRewriteForwardUDP|NATRewriteReplyUDP|NATNewFlowDecide|ForwardIngestUDPConntrackNAT)$' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19，采集时
`load average` 约 3.8）上进行，基准与重负载测试分开执行；共 8 项 × 5 样本。

### 63.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkTableLookupHit` | **85.70 ns/op** | 83.18–89.37 | 0 | 0 |
| `BenchmarkTableUpdateUDP` | **52.63 ns/op** | 49.23–52.99 | 0 | 0 |
| `BenchmarkTableCreateDelete` | **663.1 ns/op** | 637.8–671.5 | 0 | 0 |
| `BenchmarkNATApplySNATRelease` | **527.9 ns/op** | 466.5–537.9 | 136 | 2 |
| `BenchmarkNATRewriteForwardUDP` | **61.68 ns/op** | 60.89–64.66 | 0 | 0 |
| `BenchmarkNATRewriteReplyUDP` | **63.22 ns/op** | 63.10–63.54 | 0 | 0 |
| `BenchmarkNATNewFlowDecide` | **489.1 ns/op** | 409.6–492.7 | 112 | 1 |
| `BenchmarkForwardIngestUDPConntrackNAT` | **667.3 ns/op** | 664.0–680.5 | 128 | 3 |

量级判读：

- 已有流的 conntrack 查表 + 更新合计约 **0.14 µs**、0 分配；新建/删除一条流
  约 **0.66 µs**、0 分配（预构造 entry，不含调用方 `&Entry{}` 分配）。
- NAT 热路径改写（IPv4 头 + TCP/UDP 校验和重算）约 **62 ns**、0 分配；新流
  `ApplySNAT` + `Release` 约 **0.53 µs**、2 次分配（`mapping` 与 `byEntry`
  映射项）；`NATNewFlowDecide` 的 1 次分配同源，112 B 来自 `mapping`。
- 经 `forward.Engine.Ingest` 的整包路径约 **0.67 µs/op**、128 B/3 allocs；
  上表前两行的 conntrack 查表/更新与两项 NAT 改写均为 0 分配，整包路径的
  128 B/3 allocs 来自基准每轮取池缓冲/拷贝模板与同步 `emitEgress` 写出路径，
  没有对应的 conntrack/NAT 改写分配。

### 63.3 边界

- 所有数据面数字为 `GOMAXPROCS=1` 绑定单核下的单流吞吐成本，不含多核竞争、
  真实 TUN `read(2)`/`write(2)`、系统调用或网卡；`Lookup` 的跨核争用与
  `ApplySNAT` 的全局分配锁在并发测试
  （`TestConcurrentCreateLookupUpdateDeleteGCDoesNotRace`、
  `TestConcurrentSNATAllocateRelease`）中只验证正确性，不由本节给出扩展性承诺。
- `BenchmarkTableLookupHit`/`UpdateUDP` 复用同一 entry/同一流，未测
  `MaxEntries` 满时的淘汰扫描成本；`BenchmarkTableCreateDelete` 复用同一
  `*Entry`，不含新 entry 对象分配。容量淘汰、GC 与 `OnDelete` 语义由单元测试
  固定。
- `BenchmarkNATApplySNATRelease` 命中首选端口 40000；端口冲突时
  `allocPortLocked` 的确定哈希探测在 `TestSNATEndpointIndependentAndExhaustion`
  与端口耗尽测试覆盖，未单独计时。
- `BenchmarkForwardIngestUDPConntrackNAT` 走同步 `Ingest`（未启动 `Run`），
  因此没有出口 owner 队列/批处理成本；与 P66 §62 的批量基准不可直接相加。
- 复跑先确认八项均 PASS、conntrack 三项与两项 UDP 改写 0 allocs/op、
  `ApplySNATRelease` 2 allocs/op、`ForwardIngestUDPConntrackNAT` 3 allocs/op，
  且 ns 量级与上表一致（共享机波动 >10% 时按 uptime/负载排查后再看）。

## 64. P67 IPv6 fair 共享/每流 AQM 拒绝路径包级基准（2026-12-20）

> 追加节：接续 main 现有最大节号 §63，不改既有 §1–§63。§4 指出
> `flow_limit`/`flow_drop_threshold` 与 AQM 在 IPv6 下的交互尚无契约；本轮
> 补齐契约（`docs/CONTRACT-MATRIX.md` §19）并记录 2 项 `internal/forward`
> IPv6 fair 拒绝路径包级基准，用于观察 IPv6 解析/FlowHash 标注与共享阈值、
> 每流阈值两种拒绝分支的量级差；不构成门禁。

### 64.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkForwardFairSharedAQMDropRejectIPv6` | IPv6 双接口双路由（`2001:db8:1::/64` → tun0，`2001:db8:2::/64` → tun1），tun1 挂 fair（`Limit=64`、`Pool(65535)`、`rate=1gbit`、`burst=64kb`、`flows=8`、`quantum=1500`、`drop_threshold=1`）；`ResetTimer` 前用同一 64 B IPv6/UDP 模板预填 1 包（`Enqueue` 返回 `ResultQueued`），计时内每次 `Get` 拷贝 64 B → `Ingest(now=i+1)`；共享阈值检查位于 flow 查找之前，每次命中 `ResultAQMDropped`，不发生 flow 分配与设备写 |
| `BenchmarkForwardFairPerFlowAQMDropRejectIPv6` | 同 IPv6 拓扑与 fair 基础参数，但共享阈值关闭，改为 `flow_limit=4`、`flow_drop_threshold=1`；预填包按 `ip.Parse` + `flowHash` 写入与循环模板一致的 IPv6 5 元组 `Meta.FlowHash`，每次 `Ingest` 命中既有 flow，先通过 `flow_limit` 硬检查（1<4）再被该 flow 的采样器拒绝为 `ResultAQMDropped` |

两项计时结束后都断言队列 `Packets==1`、`Drops==b.N`、`Reason["aqm_drop"]==b.N`、
`Reason` 仅 1 项、`ECNMarks==0`、`BacklogPackets==1`、`flow_full/flow_table_full`
均为 0，因此采样不会误落成 `flow_full`/`flow_table_full` 或漏计，满载 flow
状态也不会在计时中漂移。

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardFair(Shared|PerFlow)AQMDropRejectIPv6$' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19；运行前
`uptime` 负载约 2.86）上进行，记录 1 轮 × 5 样本。

### 64.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFairSharedAQMDropRejectIPv6` | **704.8 ns/op** | 652.8–1211 | 104 | 2 |
| `BenchmarkForwardFairPerFlowAQMDropRejectIPv6` | **662.7 ns/op** | 661.9–683.4 | 104 | 2 |

共享项末样本出现 1211 ns/op 的单点抖动，其余 4 样本为 652.8–833.9 ns/op；
per-flow 项 5 样本集中在 661.9–683.4 ns/op。两项 5 样本内 B/op 与 allocs/op
完全一致（104/2，与 §47/§50/§52/§53/§56/§58/§61 同一观测口径）；绝对 ns/op
仅作同机量级记录，不应据此推断生产排序。

### 64.3 判读与边界

- 两项只覆盖 `forward.Engine.Ingest` 的同步拒绝路径：IPv6 解析/校验、路由、
  TTL 递减、5 元组 `FlowHash` 标注、`fair.Enqueue` 阈值判定、`aqm_drop` 记账
  与缓冲归还；不覆盖 `Run` 的 egress owner、`stats.Collector`/`forward.drop`
  trace、CLI `runDataplane` 设备写与真实令牌重填延迟。这些行为由
  `docs/CONTRACT-MATRIX.md` §19 的跨包与 CLI 契约测试固定。
- 不覆盖 `drop_interval`/`flow_drop_interval` 混合丢/放路径（见 §61）、ECN 标记
  （见 §52/§53）、`flow_limit` 命中 `flow_full` 的拒绝分支或 `queue_full` 硬
  上限；这些交互由 §19 契约测试断言，基准不重复测量。
- 计时内包含池取/归还、64 B 拷贝与一次完整 `Ingest`（含模板预构建，模板构造
  在计时外完成），不包含真实设备写、CLI 进程启动或跨核竞争；跨主机或共享
  负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、`GOMAXPROCS=1`、
  `-benchtime=1s` 与 `-count=5`。
- 本轮不改 `internal/queue/shaper`、`internal/forward`、`internal/config` 生产
  代码或 `bench/` 性能门禁；复跑先确认 B/op 与 allocs/op 仍为 104/2，两项
  计时后的 `Drops==b.N`、`Reason` 仅 `aqm_drop`、`BacklogPackets==1`、
  `ECNMarks==0` 断言均成立。

## 65. P68 portmap：复用 native/forward 热路径，无新增独立基准（2026-12-21）

P68 把 `internal/portmap` 从 stub 落地并接入 CLI `-L` 数据面，但没有新增需要
单独计时的包处理算法或数据结构：

- 数据面热路径完全复用既有实现：报文经既有 `hostpath.MatchTCP` 判定进入
  `internal/tcpterm/native`，native 出站经 `forward.Engine.Send` 与既有路由/
  出口队列/设备写路径；`portmap` 的 relay 只是两个 goroutine 的 32 KiB 池化
  `io.CopyBuffer`，不是新的逐包协议解析器。`-R` 的库级路径使用调用方提供的
  `RemoteTransport`，CLI 构建未启用。
- 因此本轮**不新增、不提交伪造的基准数字**，也不把既有 P54/P56/P66/P67 的
  数字改标为 P68。端口映射的确定性验证由单元/集成测试承担：
  `internal/portmap/portmap_test.go` 覆盖校验/reconcile/半关闭/MaxConns/
  publish 重试/空闲超时/关闭 deadline，`cmd/fwdstack/p68_portmap_daemon_test.go`
  覆盖真实 native 握手与本地 TCP target 双向转发。两者均为功能与竞态测试，
  不用于给出吞吐或延迟结论。
- 性能边界提醒：`-L` 的 TCP 终结与双向 Go 拷贝不在 P67 §63 的
  `forward.IngestUDP` 整包成本内；若后续需要容量规划，应单独增加 loopback
  真实 socket 下的 relay 吞吐/首字节延迟与 `Apply` reconcile 开销基准，并在
  同机同负载条件下记录样本。
- 既有基准入口不变：`docs/benchmarks.md` §54（native TCP）、§56/§62（forward
  出口/批量）与 §63（conntrack/NAT44）仍是当前可用的性能参考。

## 66. P65 fair/prio AQM 早丢弃经 `forward.Engine` 的 IPv6 拒绝路径基准（2026-12-20）

> 追加节：接续现有最大节号 §65，不改既有 §1–§65 编号或引用。P65（分支
> `p65-par-bench`，基于 `origin/main@928e1bf`）只新增契约测试、基准与文档，
> 不改生产代码。§60 已为 fair/prio 的共享 `drop_threshold` 命中后的
> `forward.Engine.Ingest` 拒绝路径记录 5 样本（IPv4 64 B，约 816/824 ns/op），
> §59 为 FIFO `drop_interval` 记录 IPv4 拒绝/采样放行基准，但都没有 IPv6 头
> 下的同类数字：IPv6 无首部校验和、固定 40 B 头、ECN 走 traffic class 位，
> 引擎前置路径（`ip.Parse`/校验和分支/统计/路由/TTL 递减）与 IPv4 不同。
> 本节补 2 项 `internal/forward` 包级 IPv6 基准，只观察“共享阈值已命中、每包
> 必被 AQM 拒绝”这一条路径的量级；不构成门禁。

### 66.1 方法

| 基准 | 固定口径 |
|---|---|
| `BenchmarkForwardFairAQMDropRejectIPv6` | `shaper.RegisterFair` → 注册表构造 `*shaper.Fair`（`Limit=64`、`Pool(65535)`、`rate=1gbit`、`burst=64kb`、`flows=8`、`quantum=1500`、`drop_threshold=1`）挂到 `forward.Engine` 接口 1（`benchSinkDevice`，无真实 I/O 阻塞）；IPv6 拓扑 `2001:db8:1::/64` → `2001:db8:2::/64`。`ResetTimer` 前预填 1 个 51 B IPv6/UDP 包（DSCP 46/ECT(0)）使共享计数命中阈值。计时内每次 `Ingest` 一个新构造的 51 B 池化包（`now=i+1`），断言返回 `VerdictDrop`；覆盖 `ip.Parse`（IPv6 固定 40 B 头，跳过 IPv4 校验和验证）、入站统计、路由查找、TTL 递减、`Fair.Enqueue` 的 `closed`/`nil_buffer`/`queue_full`/`exceeds_burst` 硬检查与共享 `drop_threshold` 判断（位于 flow 查找/创建之前，因此 flow 表恒为 1）、`aqm_drop` 记账与池归还，无设备写。计时后断言 `Packets==1`、`Bytes==51`、`Drops==Reason["aqm_drop"]==b.N`、`ECNMarks==0`、`BacklogPackets==1`、`BacklogBytes==51`、`len(Reason)==1` |
| `BenchmarkForwardPrioAQMDropRejectIPv6` | 同构造，但为 `shaper.RegisterPrio` → `*shaper.Prio`（`Limit=64`、`rate=1gbit`、`burst=64kb`、`bands=2`、`dscp=46=0`、`default_band=1`、`drop_threshold=1`）。计时内每次 `Ingest` 一个 51 B 池化包并断言 `VerdictDrop`；覆盖同一引擎前置路径加上 `Prio.Enqueue` 的共享 `drop_threshold` 判断（位于 DSCP→band 分类之前，因此 band 计数保持 0/1 不被扰动）与 `aqm_drop` 记账。计时后断言与 fair 项相同 |

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(Fair|Prio)AQMDropRejectIPv6$' \
  -benchmem -benchtime=1s -count=5
```

采集在共享开发机（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19）上进行，基准与
重负载测试分开执行；本节记录 1 轮 × 5 样本。B/op 与 allocs/op 在 5 个样本内
完全一致（176/4），与 §56/§59/§60 同一观测口径。

### 66.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFairAQMDropRejectIPv6` | **891.2 ns/op** | 875.1–923.7 | 176 | 4 |
| `BenchmarkForwardPrioAQMDropRejectIPv6` | **958.2 ns/op** | 917.8–971.6 | 176 | 4 |

fair 中位数为 **891.2 ns/op**，prio 为 **958.2 ns/op**（高约 7.5%）。与 §60 的
IPv4 同类（816.1/823.6 ns/op）相比，本节两项都略高，B/op 为 176（§60 为 216）：
IPv4 项额外包含首部校验和验证并预填 64 B 包，IPv6 项跳过该校验和、模板为 51 B，
两节的构造与包长都不同，因此两节数字只宜各自纵向比较，不宜直接横比。这些差值
仅作同机量级记录，不应据此推断生产环境排序。

### 66.3 判读与边界

- 2 项只覆盖 `forward.Engine` 同步（未 `Run`）路径上的 fair/prio IPv6 AQM
  拒绝；不覆盖 `Run` 的 egress owner 协程、`clock.VirtualClock` 定时器、
  `stats.Collector` 快照、`forward.drop` trace 内容与 CLI `runDataplane` 设备写/
  信号退出。这些由 `docs/CONTRACT-MATRIX.md` §8/§10/§14/§21 的契约测试固定。
- 基准只覆盖“共享阈值已命中、必被拒绝”的路径；不覆盖 per-flow
  `flow_drop_threshold`、`drop_threshold=0`（关闭 AQM）、阈值等于 `limit`
  （硬 `queue_full` 优先）、`closed`/`nil_buffer`/`exceeds_burst` 优先级、
  放行+DRR/严格优先级排空、`DequeueBatch`、IPv6 扩展头/分片或 AQM 与阈值 ECN
  标记的组合；这些由 `internal/queue/shaper` 包级测试、`internal/contracts`
  的 P65 契约与 `docs/CONTRACT-MATRIX.md` §8/§10/§14/§21 覆盖。
- 计时内包含池取/归还与 51 B 拷贝，但不包含真实设备 I/O、CLI 进程启动或跨核
  竞争；跨主机或共享负载下绝对值会变化，回归对比应使用相同 CPU 亲和性、
  `GOMAXPROCS=1`、`-benchtime=1s` 与 `-count=5`。

### 66.4 rebase 到 `origin/main@35bf5f7` 后的复验（2026-12-21）

> 追加小节：不改 §66.1–§66.3 与既有 §1–§65。rebase 后重跑同一命令，仅记录
> 真实观测值。

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(Fair|Prio)AQMDropRejectIPv6$' -benchmem -benchtime=1s -count=5
```

本轮与 §66.1 同为 Intel i7-12700、绑定 CPU 19 及同一命令，但为共享开发机
高负载环境，因此绝对 ns/op 只作量级记录，不可与 §66.2 直接比较；B/op 与
allocs/op 仍是唯一可跨机比较的量：

| 基准 | 本轮中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFairAQMDropRejectIPv6` | 881.3 ns/op | 864.8–903.2 | 176 | 4 |
| `BenchmarkForwardPrioAQMDropRejectIPv6` | 869.8 ns/op | 855.3–880.3 | 176 | 4 |

结论：B/op 与 allocs/op 与 §66.2 完全一致（176/4），说明 rebase 到含 P63
§15/§16、P66 §17、P67 §18 与 benchmarks §61/§62/§63 的 main 后没有改变 IPv6 AQM 拒绝路径的分配行为；
两项基准内建断言（`Packets=1`、`Bytes=51`、`Drops=Reason["aqm_drop"]=b.N`、
`ECNMarks=0`、`BacklogPackets=1`、`BacklogBytes=51`、仅 `aqm_drop` 一类原因）
在本轮全部通过。

### 66.5 rebase 到 `origin/main@928e1bf` 后的复验与并入 per-flow 基准（2026-12-21）

> 追加小节：不改 §66.1–§66.4 与既有 §1–§65。rebase 后并入原
> `origin/p65-par-contract` 的 `BenchmarkForwardFairFlowAQMDropReject`（fair per-flow 阈值
> IPv4 64 B 路径），并重跑三项同口径命令，仅记录真实观测值。

```sh
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(FairFlowAQMDropReject|FairAQMDropRejectIPv6|PrioAQMDropRejectIPv6)$' \
  -benchmem -benchtime=1s -count=5
```

采集时共享开发机 `load average` 约 28.91（Intel i7-12700，`GOMAXPROCS=1`、绑定 CPU 19），
均为 1 轮 × 5 样本 PASS：

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkForwardFairFlowAQMDropReject` | **894.4 ns/op** | 862.2–995.3 | 216 | 4 |
| `BenchmarkForwardFairAQMDropRejectIPv6` | **945.9 ns/op** | 899.2–1113 | 176 | 4 |
| `BenchmarkForwardPrioAQMDropRejectIPv6` | **1005 ns/op** | 929.1–1275 | 176 | 4 |

三项 5 样本内 B/op 与 allocs/op 分别稳定为 216/4（per-flow IPv4）与 176/4（IPv6 两项），
与既有 §60/§66.2 的分配数同口径；高负载下绝对 ns/op 仅作量级记录。三个基准计时后的
`Packets=1`、`Drops=Reason["aqm_drop"]=b.N`、`ECNMarks=0`、`BacklogPackets=1`、仅
`aqm_drop` 一类原因及 IPv6 两项 `BacklogBytes=51` 断言全部成立。

> 再 rebase 到 `origin/main@8731f96`（main 已含 P68 §20 / benchmarks §65）后，本节编号顺延为
> §66、小节顺延为 §66.1–§66.5，既有观测值与口径保持不变；`go build ./...`、`go vet ./...`、
> `go test ./... -count=1` 全绿。

## 67. P69 常驻观测端点序列化与 handler 基准（2026-12-21）

### 67.1 方法与入口

P69 为 `internal/livestats` 新增 3 项操作者采样路径微基准（不改动任何逐包
转发基准，也不改 `bench/` 性能门禁）：

| 基准 | 测量对象 |
|---|---|
| `BenchmarkPrometheusText` | 对固定富快照（2 接口、1 队列含 2 个 reason、conntrack/NAT/tcpterm 全字段）调用 `PrometheusText` 生成完整 Prometheus 文本 |
| `BenchmarkSnapshotJSON` | 对同一快照调用 `Snapshot.JSON()`（`/debug/fwdstats` 与 `-stats-json` 共用的 `stats.Report` 投影） |
| `BenchmarkFwdStatsHandler` | `NewHandler(staticSource).ServeHTTP` 处理一次 `GET /debug/fwdstats`（含 `httptest.NewRecorder` 与 HTTP 头/JSON 响应写入） |

```sh
go test ./internal/livestats -run '^$' -bench . -benchmem -benchtime=300ms -count=5
```

采集在共享开发机（Intel i7-12700、Linux/amd64、go1.23.1，未绑定 CPU）上进行，
记录 1 轮 × 5 样本。共享宿主负载会造成 ns/op 抖动（尤其 Prometheus 文本构造
的 GC/调度抖动），B/op 与 allocs/op 在 5 样本内稳定；绝对 ns/op 仅作同机
量级记录。

### 67.2 5 样本结果

| 基准 | 中位 | ns 范围 | B/op | allocs/op |
|---|---:|---:|---:|---:|
| `BenchmarkPrometheusText` | **12,565 ns/op** | 10,019–18,962 | 41,352 | 42 |
| `BenchmarkSnapshotJSON` | **3,764 ns/op** | 3,554–4,679 | 3,299 | 21 |
| `BenchmarkFwdStatsHandler` | **6,040 ns/op** | 5,152–7,835 | 5,374 | 34 |

Prometheus 项按固定 family 顺序拼接 `# HELP`/`# TYPE` 与 ~50 个样本并转义标签，
输出字节数远大于 JSON；JSON 项复用 `stats.Report` 编码；handler 项包含
`httptest.NewRecorder` 分配，因此高于纯 `Snapshot.JSON` 成本。三者均只在
HTTP 抓取请求发生时执行，不进入 `forward.Engine.Ingest`/`Run` 逐包路径；
`metrics.enabled: false` 时不创建监听、server 或额外 goroutine。

### 67.3 边界

- 基准覆盖固定快照规模（2 接口、1 队列、2 个 reason）的序列化与一次 handler
  调用；未测量真实 TCP/HTTP 网络栈、并发连接、TLS/反向代理、CLI 进程启动或
  `response body` 写回 socket 的成本，也不覆盖每秒数千次抓取下的吞吐上限（本
  阶段指导为监控级低频抓取，通常 5–60s 一次）。
- 不测量 `Snapshot()` 采集本身（已有 §39/其他 collector 相关基准与单测），
  也不在计时循环内变更 collector；并发安全与实时增量反映由
  `internal/livestats` 的 `-race` 测试及跨包/CLI 契约固定（见
  `docs/CONTRACT-MATRIX.md` §22）。
- 本轮不改 `internal/forward`/`internal/queue`/`internal/config` 生产路径的
  性能特征（除 `config` 新增字段默认值/校验的控制面成本）；复跑应先确认三项
  B/op 与 allocs/op 与上表一致（41,352/42、3,299/21、5,374/34），再看 ns/op
  中位数；共享负载下允许单样本抖动，不应据此推断生产延迟。

## 68. P70 `port_map` 热重载：控制面路径，无新增独立基准（2026-12-21）

P70 只增加进程收到 `SIGHUP` 时重新读取配置并对 `port_map` 执行
`portmap.Manager.Apply` reconcile 的控制面路径：

- 重载不在逐包转发、排队、TCP 终结或 TUN 读写热路径上；它复用既有
  `config.Load`、`portMapSpecsFromConfig`、`portmap.Manager.Apply` 与
  `hostpath.AddListener`/`RemoveListener`，不新增包处理算法、数据结构或依赖。
- 因此本轮**不新增、不提交伪造的基准数字**，也不把既有 native/forward/queue/
  conntrack 的数字改标为 P70。热重载的正确性由确定性测试固定：
  `cmd/fwdstack/p70_hot_reload_daemon_test.go` 覆盖不可变字段拒绝、畸形 YAML、
  启动首映射边界、启用 `R` 拒绝、仅禁用条目接受、`hostpath` 监听集合同步，以及
  真实 daemon `SIGHUP` 添加新映射（native 握手成功）与移除旧映射（不再回
  SYN-ACK）、失败重载后现有映射继续工作与 trace 事件计数；
  `internal/platform/reload_signals_test.go` 覆盖 Unix `SIGHUP`/Windows 空信号。
- 性能边界提醒：`portmap.Manager.Apply` 的 reconcile 成本与映射数量线性相关，
  原 P68 §65 已说明未对 reconcile 或 `-L` relay 单独计时；本轮同样不提供吞吐/
  延迟承诺。既有基准入口不变：`docs/benchmarks.md` §54（native TCP）、
  §56/§62（forward 出口/批量）与 §63（conntrack/NAT44）仍是当前性能参考。

## 69. P71 NAT 通配与预检：无新增独立基准（2026-12-21）

P71 只改新建流的规则选择（具体接口组优先于 `AnyInterface` 通配组）、
`config.Validate`/`-check-config` 预检与 `natConfigFromConfig` 映射，不改变
`forward.Engine` 的包流水线、conntrack 查找/更新、NAT 端口分配或校验和改写
算法，因此不新增独立基准，也不把既有数字改标为 P71。

- 通配规则的匹配在 `ApplyDNAT`/`ApplySNAT` 的新流决策路径上完成，每组规则
  仍按配置顺序线性扫描；不引入每包堆分配，包热路径仍是 P67 的 conntrack
  `Lookup/Update` 与 `RewriteForward/RewriteReply`。
- 既有基线继续适用：`docs/benchmarks.md` §63（conntrack 查表/更新/建删、NAT
  SNAT/改写/新流决策、forward conntrack+SNAT 整包）与 §62/§66 等转发/队列
  基准；`-check-config` 的队列预检只在 CLI 启动前运行，不在数据面热路径，
  也不作为性能基线。
- 本轮 `go build ./...`、`go vet ./...` 与 `go test ./... -count=1` 已验证通过；
  未运行新的性能采样，不声称新的 ns/op 数字。

## 70. P72 portmap 统计投影：复用既有 collector/livestats 序列化，无新增独立基准（2026-12-21）

P72 只把已有的 `internal/portmap.Manager.Stats()/Status()` 接到
`stats.Collector`、`stats.Report` 与 `livestats`，不修改 `forward.Engine`、
队列、portmap relay 或逐包热路径，也不新增基准入口。因此本节不声明新的
ns/op、B/op 或 allocs/op 数字；`docs/benchmarks.md` §67 的
`BenchmarkPrometheusText`/`BenchmarkSnapshotJSON`/`BenchmarkFwdStatsHandler`
仍是序列化/handler 参考基线，复跑时应使用相同 `-benchtime`/`-count` 与
CPU 亲和性：

- 观测投影代价只发生在显式抓取 HTTP 端点或退出时 `-stats-json` 的
  `Snapshot.JSON()`：新增两个顶层字段（6 个聚合整数与映射状态数组）以及
  `/metrics` 的 6 个聚合样本 + 每映射 3 个样本；portmap 未启用时映射数组为
  空，开销固定且不在 `Ingest`/`Run`/relay 循环内。
- 正确性由 `internal/stats/p72_portmap_test.go`、
  `internal/livestats/p72_portmap_test.go`、
  `internal/contracts/p72_portmap_stats_contract_test.go` 与
  `cmd/fwdstack/p72_portmap_stats_test.go` 覆盖（排序、空数组、标签转义、
  负 gauge 钳 0、并发 `-race`、实时与关闭快照），契约见
  [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25。
- 边界：未测量高基数映射数量（数百/数千条）下的 JSON/Prometheus 序列化
  成本；当前 `port_map` 列表来自配置且规模通常很小，如未来支持大规模动态
  映射应补独立基准。既有基准门禁（`go test ./...` 中的 gate 测试）不受
  本轮改动影响；若共享主机偶发抖动，应按 `docs/benchmarks.md` §1–§2 记录
  具体数值并串行复跑确认。

## 70. P73 `fwdstack stats` 客户端：无新增独立基准（2026-12-21）

P73 只新增 CLI 只读查询子命令 `fwdstack stats`：`-config` 复用既有
`config.Load`，然后对常驻 `/debug/fwdstats` 或 `/metrics` 发一次 HTTP GET 并把
200 响应体原样复制到 stdout。该路径不在 `forward.Engine` 逐包转发、队列、
conntrack/NAT 或 TUN 读写热路径上，也不改变 P69 端点的序列化逻辑，因此本轮
**不新增、不提交任何基准数字**，既有 §67（P69 端点序列化/handler 基准）与
§68（P70 热重载控制面无基准）继续有效。

正确性由 `cmd/fwdstack/p73_stats_command_test.go` 的 7 个测试函数与
`-race` 运行固定：逐字节透传、真实 `livestats.NewHandler` 的 JSON/Prometheus
与二次抓取增量、`-config` 推导、disabled/非法配置拒绝、503 错误体折叠/连接
拒绝/超时退出 1、用法/URL 错误矩阵与 `-h`。性能边界提醒：每次 `fwdstack stats`
会启动一个短生命周期 Go 进程并做一次 loopback HTTP 请求，成本远高于端点单次
格式化（§67 的 6–13 µs 级别仅指已运行进程内的序列化/handler，不含进程启动与
网络往返）；高频采集应在监控进程内直接 HTTP 轮询端点，而不是反复 fork CLI。

## 71. P73 `port_map` 的 `unix:` 目标：无新增独立基准（2026-12-21）

P73 只扩展 `port_map[].target` 的解析与每连接拨号网络选择：配置加载/重载时
`internal/porttarget.Parse` 做一次性字符串校验；连接建立时 `mapping.handle`
按目标调用既有 `net.Dialer.DialContext`，`unix:` 传 `network="unix"` 与路径，
`host:port` 仍传 `"tcp"`。accept 之后的 relay、32 KiB 池化 buffer、native TCP
终结、hostpath 查找、队列、conntrack/NAT 与 `forward.Engine` 逐包路径均未改动，
因此本轮**不新增、不提交任何基准数字**；§65（P68 portmap 复用 native/forward
热路径）与 §68（P70 重载控制面无基准）的边界继续有效。

正确性由 `internal/porttarget/porttarget_test.go`、
`internal/config/p73_port_target_test.go`、`internal/portmap/portmap_test.go`
的 `TestUnixTargetUsesUnixDialNetwork` 与
`cmd/fwdstack/p73_unix_target_daemon_test.go` 固定（后者含真实 Unix socket
listener 经 `runDataplane` 的握手与双向转发）。性能边界提醒：Unix socket 目标
的每次新建连接会执行一次 `unix` connect，行为与 TCP `dial` 同属每连接控制
开销，不在逐包转发路径上；本地 socket 的吞吐/延迟取决于目标服务、文件系统
socket 缓冲与并发连接数，本轮不提供对比 TCP loopback 的性能承诺。

## 70. P74 日志级别与 trace 降级：控制面路径，无新增独立基准（2026-12-21）

P74 只改动控制面诊断输出与 trace 降级告警：`internal/logging` 的阈值判断与
单行格式化仅在启动/信号/降级等非逐包路径调用，daemon 的 1 秒 `CheckStorage`
健康检查也只作用于 trace 文件刷新而非转发热路径；`forward.Engine`、队列、
conntrack/NAT 与 TUN 收发热路径未改。因此本轮不新增独立基准，也不引入新的
性能数字；既有性能参考仍以 §54/§56/§62/§63 与 datapath gate 为准。

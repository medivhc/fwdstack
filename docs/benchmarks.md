# 基准测试（docs/benchmarks.md）

> 状态：W-13 建立、W-14 更新。
> 本文记录 fwdstack 当前可执行的基准、运行方式和回归基线。数字来自单机开发环境，
> 只用于检测回归，不代表生产吞吐。

## 1. 运行方式

```sh
# 全部基准
go test ./... -run '^$' -bench . -benchmem

# 只跑 TCP 终结层
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem -count=1

# 指定迭代次数，便于快速对比
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchtime=1000x -benchmem
```

建议在空闲机器上运行，并保持 `GOMAXPROCS` 一致。比较结果时使用相同
`-benchtime`、相同 CPU 和 `-count`；单次结果波动较大时取多轮中位数。

## 2. 环境

| 项 | 值 |
|---|---|
| CPU | 12th Gen Intel(R) Core(TM) i7-12700 |
| OS/Arch | linux/amd64 |
| Go | 按仓库 `go.mod`（`GOTOOLCHAIN=auto`） |
| 基准时间 | `-benchtime=1000x` |
| 内存统计 | `-benchmem` |

## 3. TCP 终结层基准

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

## 4. 连接管理开销

W-14 新增的空闲超时、限流和指标导出都不在每包热路径上：

- 空闲检查只在协议定时器 `Tick` 中每连接做一次时间比较。
- 限流只在新的入站 SYN 上执行；正常数据段不经过令牌桶。
- `Stats()` 只读取原子计数器，单次约 5ns，可被监控循环高频抓取。
- 未配置 `Config.Trace` 时不会构造 trace 字段，重传/关闭等事件路径无额外分配。

## 5. 回归基线策略

1. 以本页表格作为当前基线；PR 修改热路径时应附上前后对比。
2. 单次回归超过 20% 时先排除机器噪声，再用 `-count=5` 复测。
3. 关注 `allocs/op`：热路径新增分配比 ns/op 波动更值得阻断。
4. 新增基准必须带 `b.ReportAllocs()`；数据面基准尽量使用 `b.SetBytes()`。

## 6. 后续基准计划

- 增加 `pkt.Pool` 出站路径，对比分配/拷贝下降。
- 增加多连接并发手写与吞吐基准，验证每连接锁的扩展性。
- 接入 TUN 后增加端到端回环基准，覆盖路由、队列和 `tunio`。
- 增加 SACK/乱序恢复基准，量化丢包场景下的恢复轮次和有效吞吐。

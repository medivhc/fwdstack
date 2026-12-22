# 常见问题与故障排查（FAQ）

> 本文对应当前 P8（0.7.0）。如果现象与“未实现”有关，先看第 1 节；如果是
> TUN、TCP、发布或性能问题，按对应小节排查。文档总索引见
> [README.md](README.md)。

## 1. 状态与运行

### Q1：运行 `go run ./cmd/fwdstack` 会发生什么？

分两种情况：

- 不带参数：打印 usage 并以退出码 2 结束，因为 daemon 需要 `-config`；
- 带 `-config <file>` 但不给 `-check-config`/`-print-config`：先严格校验配置，
  然后启动数据面生命周期：按 `trace`/`trace_path` 初始化 tracer、安装 `routes`、
  打开 `ifaces`、装配 `forward.Engine`（读循环、路由出口、UDP mux 与 ICMP），
  等待 `SIGINT`/`SIGTERM`；收到信号后逆序关闭接口、停止引擎并刷新 trace。
  启动行固定包含 `forwarding=udp`。
- 加 `-run-for <duration>`：执行同样的生命周期，到期后自动停止，适合冒烟与
  trace 验证，且不声明接口时不需要 root/TUN。

配置本身是有效的。当前可以按 `routes` 转发 IPv4/IPv6 包并处理本地 UDP/ICMP，
并按配置自动挂载 FIFO、整形 `shaper`、flow-fair DRR `fair` 或多 band 严格优先级 `prio` 出口队列；`conntrack`/`nat`/`port_map` 仍未接入 daemon。

部署前建议运行：

```sh
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
go run ./cmd/fwdstack -version
```

`-version` 输出 `fwdstack <version> (commit <sha>, built <time>)`；源码构建
显示 `0.7.0-dev (commit none, built unknown)`，发布归档显示实际注入值。

### Q2：`go test ./...` 通过，是否说明整个转发栈可用？

不是。测试覆盖的是已经实现的包（IP、路由、ICMP、UDP、TUN、native TCP、
`forward`、配置加载/校验等）。`forward.Engine` 已实现基础 IPv4/IPv6 转发、
接口读循环、出口通道、本地 UDP/ICMP 分发与统计快照，并接入
`hostpath`/`stats`/`clock`；`conntrack`、`nat`、`portmap`、`queue/tuncake`
和 gVisor adapter 仍是 stub，有些方法会返回 `fwdstack: not implemented`，有些
会直接 `panic`。`internal/queue/fifo`（含注册表）已实现，并由 CLI 按
`queues[]`（权威）或 `ifaces[].queue`（回退）自动构造并挂载到
`forward.Interface.Queue`；`internal/queue/shaper` 提供 token-bucket 限速
整形 `shaper`、按 5 元组 FlowHash 分流的 flow-fair DRR 整形 `fair` 与按 DSCP
分 band 的严格优先级整形 `prio`（`fair` P58 起可选 `ecn_threshold`/
`flow_ecn_threshold`，`prio` P57 起可选 `ecn_threshold` 阈值 ECN 标记）；
`tuncake` 运行时仍未实现。

### Q3：哪些能力现在可以真正使用？

- Linux TUN 收发：`internal/tunio`
- IP 解析/校验、IPv4/IPv6 分片重组、路由、ICMP、UDP 本地复用器
- native TCP 终结：握手、数据、重传、SACK、FIN/RST、限流、空闲超时
- YAML/JSON 配置加载、默认值合并、聚合校验和 `-check-config`/`-print-config`
- 数据面生命周期：tracekit 初始化、路由安装、TUN 打开/关闭、信号驱动的优雅退出
- 基础转发引擎：IPv4/IPv6 解析与分片重组、路由查找、TTL 递减、每接口出口通道与
  可选出队队列、本地 UDP endpoint 投递/回包、ICMP 处理、全部接口并发读循环
- 出口队列：`internal/queue` 类型注册表、`internal/queue/fifo` 有界 FIFO、
  `internal/queue/shaper` token-bucket 整形 `shaper`、flow-fair DRR `fair` 与
  多 band 严格优先级 `prio`（CLI 按 `queues[]`/`ifaces[].queue` 自动挂到
  `forward.Interface.Queue`，默认 limit 10240，trace 记录 `queue.attach`；
  `shaper`/`fair`/`prio` 用 raw `rate`/`burst`，`fair` 另支持
  `flows`/`quantum`/`flow_limit` 并按 `FlowHash` 分流，`prio` 支持
  `bands`/`dscp`/`default_band` 并按 DSCP 分 band 严格优先级调度；`fair` 的
  `ecn_threshold`/`flow_ecn_threshold` 与 `prio` 的 `ecn_threshold` 在共享
  排队包数或选中 flow 包数达阈值时将 ECT(0)/ECT(1) 标为 CE 并更新
  IPv4 校验和/`ECNMarks`，均由 `NextDeadline` 驱动出口 owner 定时唤醒；
  `tuncake` 仍为 stub）
- 本机地址/监听/已终结 TCP 匹配：`internal/hostpath`（已接入 `forward`）
- 运行计数快照：`internal/stats`（`forward.Snapshot` 聚合接口/全局与子系统计数）；
  可注入单调时钟/定时器：`internal/clock`（均可在库级直接使用）
- 版本/commit/构建时间元数据、tar.gz 发布归档和 SHA-256 校验
- 真实 TUN 三路径验收：ICMP echo、UDP echo、TCP 代理
- 转发决策基准（规则规模 × 并发梯度）与 `go test` 内置的性能回归门禁
- trace、基准与混沌演练

详见 [README](../README.md) 的能力表和
[TCP-FORWARDING.md](TCP-FORWARDING.md)。

### Q4：能否用配置文件启动？

配置可以加载、校验、回显，也可以启动数据面生命周期：

```sh
fwdstack -config /etc/fwdstack/config.yaml -check-config
fwdstack -config /etc/fwdstack/config.yaml -print-config
fwdstack -config /etc/fwdstack/config.yaml -run-for 5s
```

直接运行（不带 `-check-config`/`-print-config`）会初始化 trace、安装路由、
打开 TUN、装配 `forward.Engine`（按路由转发 IPv4/IPv6 包，本地 UDP/ICMP 走
mux/handler）并等待信号；启动行标记 `forwarding=udp` 与 `queues=N`（成功
挂载的出口队列数）。当前仍不包含 conntrack/NAT44/portmap；`queues[]` 与
`ifaces[].queue` 会自动挂载为 FIFO、`shaper`、`fair` 或 `prio` 出口队列
（`shaper`/`fair`/`prio` 需在 `raw` 中配置 `rate`，可选 `burst`，默认 64 KiB；
`fair` 还可配置 `flows`/`quantum`/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`
（0..limit，>0 时按共享总包数或选中 flow 包数阈值标记 ECN），`prio` 还可配置
`bands`/`dscp`/`default_band`/`ecn_threshold`（0..limit，>0 时按共享排队包数
阈值标记 ECN）；参数非法会失败），但 `tuncake` 运行时不可用，
会在打开设备前以 `stage=queue` 失败。本地 UDP endpoint 的绑定目前通过库级
`daemonOptions.BindUDP`/`udp.Mux.Bind` 提供。
配置格式、字段和验证规则见 [CONFIG.md](CONFIG.md)。

### Q5：`forward.Engine` 现在会做什么？

它已从 stub 落地为可用的数据面总装：`Ingest` 完成 IP 解析/校验和/分片重组、
本地 UDP/ICMP 分发、策略检查、可选 conntrack/NAT 调用、TTL 递减、路由查找与
出口投递；`Run` 为每个已注册接口驱动读循环和出口 owner；`Send`/`SendUDP`
把本地生成的包送进同一路由/出口路径；`AddInterface`/`RemoveInterface`
维护接口并同步 `hostpath` 与 `stats`；`Snapshot` 返回统计快照；`Close`
停止读循环、排空出口缓冲并关闭队列。

边界：`conntrack`/`nat` 表仍是 stub，CLI 也尚未注入；Egress 写错误/队列满会
记入 drop 统计，接口队列可由 CLI 配置自动挂载，也可由库级调用方显式传入
`Interface.Queue`。

### Q6：gVisor 对照在哪里？

`internal/tcpterm/gvisor.New` 仍返回 `errs.ErrNotImplemented`。
`BenchmarkTCPStackComparison/gvisor` 会以 `SKIP` 结束，不会产生数字。
当前可用实现是 `internal/tcpterm/native`。

## 2. 构建与测试

### Q7：最低 Go 版本是多少？

`go.mod` 声明 `go 1.22`。CI/开发机建议使用 1.22 或更新版本。`tunio` 支持
Linux TUN、Windows Wintun 和 Android VpnService fd；其它平台可编译，但
`tunio.Open`/`FromFD` 会返回明确错误。平台差异见
[PLATFORMS.md](PLATFORMS.md)。

### Q8：构建时找不到 `medivhc/tracekit`？

仓库通过 `replace` 把 `medivhc/tracekit` 映射到
`github.com/medivhc/tracekit v0.1.0`。配置加载使用 `gopkg.in/yaml.v3 v3.0.1`
（阶段 5 为 YAML 配置体验引入的唯一新依赖）。确保能访问 Go module proxy 或
已有模块缓存；离线环境请预先 `go mod download`。

### Q9：提交前要跑什么？

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./...
./scripts/release.sh
```

数据面改动还应附基准前后对比，方法见 [benchmarks.md](benchmarks.md)。
发布前还应运行真实 TUN 验收：

```sh
sudo ./scripts/e2e-product.sh
```

断言和基线说明见 [E2E.md](E2E.md)，打包与校验见 [RELEASE.md](RELEASE.md)。

## 3. TUN 与权限

### Q10：`open /dev/net/tun: no such file or directory`

内核没有 TUN 设备或容器没有映射设备：

```sh
sudo modprobe tun
ls -l /dev/net/tun
```

容器运行时需要 `--device /dev/net/tun` 和 `NET_ADMIN`。

### Q11：`TUNSETIFF: operation not permitted`

进程没有 root 或 `CAP_NET_ADMIN`。二选一：

- 以 root 运行；
- 给进程授予 `CAP_NET_ADMIN`（以及需要时的 `CAP_NET_RAW`）。

只设置 `CAP_NET_ADMIN` 而 `/dev/net/tun` 不可访问仍会失败。

### Q12：`tunio: multi-queue TUN is not supported in the MVP`

当前 `tunio.Config.MultiQueue` 必须为 `false`。MVP 的 `BatchSize()` 固定为 1，
没有多队列实现。

### Q13：`tunio: short virtio-net header` / `operation not supported`

启用 `VnetHdr: true` 但内核或设备不支持 `IFF_VNET_HDR`。可以：

- 改用 `VnetHdr: false`；
- 或确认内核版本和 TUN 设备支持该特性。

`tunio.Read` 会自动剥掉 virtio-net header，上层应始终按完整 IP 包处理。

### Q14：TUN 起来了，但地址/路由不通？

`tunio.Open` 只创建/接管设备和设置 MTU，不配置地址、路由或
`net.ipv4.ip_forward`。需要外部完成：

```sh
sudo ip addr add 10.0.0.1/24 dev tun0
sudo ip link set tun0 up
sudo ip route add 10.0.0.0/24 dev tun0
```

如果需要转发，还要确认内核转发开关和防火墙策略。

## 4. native TCP 终结

### Q15：握手一直超时，`Dial` 返回 `tcp: timeout`

按顺序检查：

1. **sink 是否设置**：`SetSink` 必须在 `Dial`/`Inject` 前调用；未设置时出站包
   会得到 `ErrNoSink`，握手无法推进。sink 返回错误也会阻止后续握手，检查
   `HandshakeErr` 和 listener/连接状态。
2. **SYN 是否真的写出**：sink 应把 `b.Bytes()` 写成完整 IP 包；返回错误会阻止
   后续握手。
3. **SYN-ACK 是否注入**：对端回复的包必须通过 `eng.Inject` 送回；只写不读会
   一直重传直到超时。
4. **地址/端口是否匹配**：`Dial` 的 `local`/`remote` 必须和对端看到的一致；
   listener 是精确地址匹配，不做通配绑定。
5. **包是否被丢弃**：检查 `Stats()` 的 `InjectDrops`、`Dropped`、
   `RateLimited`、`HandshakeErr`。

### Q16：`Accept` 一直阻塞

`Accept` 依赖入站 SYN 被 `Inject` 到引擎，并完成三次握手。常见原因：

- TUN 读循环没有把 TCP 包交给 `Inject`；
- 包的目的地址和 `Listen` 的地址不完全一致；
- 入站包分片、校验和错误或不是 TCP；
- backlog 已满且没有及时 `Accept`；
- 被 `ConnRate`/`MaxConnsPerListener`/`MaxConns` 拒绝（看 `Stats()`）。

### Q17：`tcp: no packet sink`（`ErrNoSink`）

在 `Dial`/`Inject` 之前调用：

```go
eng.SetSink(func(b *pkt.Buffer) error { ... })
```

并确保 sink 返回的错误被处理；持续返回错误会让握手/数据传输失败。

### Q18：`tcp: no matching connection`（`ErrNoConn`）

入站包不属于任何已建立连接或 listener。可能是：

- 普通转发流量被误注入 native 引擎；
- listener 尚未注册或地址不匹配；
- 连接已关闭/TIME_WAIT 回收；
- 四元组方向反了（`Inject` 按入站方向 `peer -> local` 查找）。

可以用 `eng.Match(tuple)` 先判断四元组是否归引擎处理，再决定是否 `Inject`。

### Q19：`tcp: fragmented packet`（`ErrFragment`）

native 引擎要求完整、未分片的 IP 包。IPv4 与 IPv6 分片都先交给
`internal/ip` 的 `Reassembler`，完成后再 `Inject`。P52 起 IPv6 重组会去除
Fragment 头、保留不可分片扩展头链并更新载荷长度；`forward.Engine` 已在入站
路径自动调用重组器，但直接调用 native 引擎的嵌入式调用方仍需自行重组。

### Q20：`tcp: bad checksum` / `tcp: malformed segment`

- IPv4 头或 TCP 校验和错误：检查构包代码是否在改地址/端口后重算校验和。
- 截断包、IHL/长度非法：先经过 `ip.Parse` 校验，不要把 TUN 读到的半包或
  以太网帧直接注入。
- `Inject` 只接受 IP 包，不处理 Ethernet/ARP。

### Q21：连接很快被关闭，`Read` 返回 `ErrReset`/`ErrTimeout`/`ErrIdleTimeout`

可能原因：

- 对端发了 RST；
- `IdleTimeout` 到期（默认 10 分钟），引擎会发 RST 并返回 `ErrIdleTimeout`；
- 重传超过 `MaxRetransmits`（默认 8）；
- `Engine.Close` 的 `ShutdownGrace` 到期后强制 RST；
- 限流或连接上限拒绝新连接。

检查 `Stats()` 的 `IdleTimeouts`、`Resets`、`Retransmits`、`RateLimited`。

### Q22：内存占用比预期高

`RecvBuffer`/`SendBuffer` 默认各 1 MiB，`MaxConns` 默认 1024。缓存按实际读写
增长，但上界约为：

```
MaxConns × (RecvBuffer + SendBuffer)
```

小内存设备应同时降低缓冲和连接上限，例如：

```go
cfg.RecvBuffer = 128 << 10
cfg.SendBuffer = 128 << 10
cfg.MaxConns = 512
cfg.MaxConnsPerListener = 128
```

### Q23：为什么限制 `ConnRate` 后客户端收到 RST？

`ConnRate`/`ConnBurst` 的令牌桶只作用于新的入站 SYN。超限时引擎会回 RST、
递增 `RateLimited` 和 `Dropped`，并返回 `ErrRateLimited`。这是预期的保护行为；
需要更多余量时调大速率/突发，或让上层做排队。

### Q24：`tcp: address already in use`（`ErrAddrInUse`）

同一 `Listen` 地址重复注册，或本地主动连接的 tuple 冲突。listener 是精确匹配，
不支持 `SO_REUSEPORT`；先关闭旧 listener 或换端口。

## 5. 转发、NAT 与端口映射

### Q25：`-L/-R` 配置了但没有监听/转发

当前 `portmap.NewManager(...).Apply` 返回 `ErrNotImplemented`，
`Status` 会 panic；`conntrack` 与 `nat` 仍是 stub。`forward.Engine` 已实现
基础路由转发并接入 `hostpath`/UDP mux/ICMP，但没有 NAT/端口映射时不能提供
地址共享或 `-L/-R` 语义。配置示例只描述字段形状和预期语义，不能直接运行。
参见 [TCP-FORWARDING.md](TCP-FORWARDING.md)。

### Q26：TCP 转发包为什么不能直接注入 native 引擎？

native 是**本地终结**平面，不是转发平面。普通转发 TCP 不应进入 TCP 状态机：
`forward.Engine` 对未命中本机 TCP listener/连接的包按路由递减 TTL 后转发
（有 conntrack/NAT 时再改写五元组；这两个子系统仍是 stub）。只有目的地址属于
本机 listener 或本地 `Dial` 的流量才应进入 native。

### Q27：支持 NAT66 / IPv6 共享地址吗？

不支持。转发面当前设计是 IPv4 NAT44；IPv6 只做透传与分片重组，不做
NAT66/NAT64。IPv6-only 网络不能依赖 fwdstack 做地址共享。
P52 已支持 IPv6 分片重组（`internal/ip` 与 `forward.Engine`），但 native TCP
终结本身只处理已重组的 IPv6 连接，不提供 IPv6 NAT。

## 6. 性能与基准

### Q28：基准数字能代表生产吞吐吗？

不能。`bench/` 和 `internal/tcpterm/native` 的基准使用假时钟和内存 sink，
不包含 TUN 系统调用、路由、队列和真实网卡。它们用于相对回归，不是容量承诺。
方法和当前数字见 [benchmarks.md](benchmarks.md)。

真实 TUN 三路径验收使用 `scripts/e2e-product.sh`，只确认 ICMP/UDP/TCP 路径
可用和内容正确，也不代表生产吞吐；见 [E2E.md](E2E.md)。

### Q29：为什么并发扩展没有随核数线性增长？

P2 基准中 4 worker 达到峰值，更多 worker 反而回落；每个 worker 仍保持固定
分配数，瓶颈更像堆分配/GC/内存带宽，而不是 CPU 核数。P8 的转发决策基准曾
显示规则从 1 增到 1024 时单 worker 吞吐下降 98.8%，20 worker 扩展比只有
7.4–8.7x，原因是 `route.Lookup` 线性扫描；P20 改为最长前缀索引后，1024 条
规则的单 worker 延迟从 8.6 µs 降到约 104 ns，20 worker 聚合吞吐恢复到约
202 GB/s 量级。剩余瓶颈见 [benchmarks.md](benchmarks.md) 第 3.1、12、13 节。

### Q30：怎么复现文档里的数字？

使用相同的 CPU 亲和性、`GOMAXPROCS`、`-benchtime` 和 `-count`：

```sh
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ -run '^$' -bench BenchmarkTCPThroughput \
  -benchmem -benchtime=2s -count=7
```

共享开发机负载会显著影响结果；比较时取多轮中位数。

## 7. Trace 与日志

### Q31：trace 文件在哪里？

`config.Config.TracePath`（配置文件中的 `trace_path`）默认为
`./out/trace.ndjson`；空字符串也使用该默认值，`-` 表示只保留内存 ring。
tracekit 使用不可变分段文件，不做原地追加。详见
[TRACE.md](TRACE.md)。

### Q32：为什么没有 trace 输出？

- 没有注入 `*trace.Tracer`，或 `config.Trace` 没有打开；
- 路径不可写；
- 只触发了未接入 trace 的 stub 路径（例如 `forward`/NAT）；
- 进程还没到异步刷盘周期就退出了，确保调用 `tr.Close()`。

## 8. 其它

### Q33：支持 Windows/Android/macOS 吗？

Windows（Wintun）和 Android（VpnService fd）已支持数据面收发；Linux 仍是
主要开发和发布平台。Windows 需要外部 `wintun.dll`，Android 只能嵌入应用并
传入 `VpnService` fd；完整说明见 [PLATFORMS.md](PLATFORMS.md)。macOS 不在
当前范围内，可编译但没有 TUN 后端。

### Q34：发现文档与实现不一致怎么办？

以源码为准，并在 issue/PR 中指出具体文件和行号。本文档只描述当前 P8
可验证的行为；规划中的 CLI/配置格式会明确标注“未实现”。

## 9. P59 补充

### Q35：`shaper` 支持 ECN 阈值标记吗？

P59 起支持。`kind: shaper` 的 `raw` 可设置可选 `ecn_threshold`（整数
`0..limit`，默认 0 关闭）；令牌足够且成功出队前，若队列包数（含即将出队的包）
达到阈值，ECT(0)=2/ECT(1)=1 会被标为 CE=3，同步 `Meta.ECN`，IPv4 重算首部
校验和、IPv6 改写 traffic class ECN 位，DSCP 保持；实际转换计入 `ECNMarks`。
Not-ECT/已 CE/畸形包、令牌不足返回 nil 的路径及阈值 0 都不标记；`shaper`
仍不做 AQM 丢弃，也不改变 FIFO、`NextDeadline`、丢弃原因与 `Close` 排空。
非法阈值（负数、非整数、超 `limit`）会在打开设备前以 `stage=queue` 启动失败。
详见 [CONFIG.md](CONFIG.md) §8 与 [DESIGN.md](DESIGN.md) 附录 C。

## 10. P60 补充

### Q36：`shaper`/`fair`/`prio` 支持 AQM 早丢弃吗？

P60 起支持按排队包数阈值的尾丢弃：`kind: shaper` 与 `kind: prio` 的 `raw`
可设置 `drop_threshold`，`kind: fair` 可设置共享 `drop_threshold` 与既有 flow
的 `flow_drop_threshold`，均为整数 `0..limit`、默认 0 关闭。`Enqueue` 在关闭/
空包/硬上限/超桶检查之后，若当前排队包数达到阈值，则消费并归还新包、记录
`aqm_drop` 并返回 `queue.ResultAQMDropped`；硬上限与阈值等于 `limit` 时仍保留
原来的 `queue_full`/`flow_full`/`flow_table_full`/`exceeds_burst` 丢弃原因。
`fair` 共享阈值先于 flow 创建、per-flow 阈值只作用于既有 flow 且在
`flow_limit` 之后；`prio` 对高低优先级同样执行共享阈值。`forward` 将其映射为
`DropAQM`（`forward.drop` 的 `reason="aqm"`）与 `ErrAQMDropped`，直连
`Ingest` 仍返回 `VerdictDrop`；FIFO/DRR/严格优先级、`NextDeadline`、ECN 阈值
标记和关闭排空不变。非法阈值在打开设备前以 `stage=queue` 失败退出 1。详见
[CONFIG.md](CONFIG.md) §9 与 [DESIGN.md](DESIGN.md) 附录 D。

## 11. P61 补充

### Q37：`fifo` 支持阈值 ECN 标记和 AQM 早丢弃吗？

P61 起支持。`kind: fifo` 的 `raw` 可设置可选 `ecn_threshold` 与
`drop_threshold`，均为整数 `0..limit`、默认 0 关闭；未知/重复/空键与非法值
在构造时返回 `queue.ErrInvalidConfig`，CLI 打开设备前校验并以
`stage=queue` 退出 1。`Dequeue` 成功时若当前排队包数（含将出队包）达到
`ecn_threshold`，将 ECT(0)/ECT(1) 标为 CE、同步 `Meta.ECN` 并重算 IPv4
校验和或改写 IPv6 traffic class ECN 位（DSCP 保持），实际转换计入
`ECNMarks`；Not-ECT/已 CE/畸形包不改写。`Enqueue` 在关闭/空包/满队列硬检查
之后，若当前排队包数达到 `drop_threshold`，则消费并归还新包、记 `aqm_drop`
并返回 `queue.ResultAQMDropped`；阈值等于 `limit` 时仍保留
`queue_full`/`ResultDropped`。默认阈值 0、FIFO 顺序、`NextDeadline` 与批量
出队不变，`Close` 直接排空归还池且不触发 ECN 标记。`forward` 复用既有
`DropAQM`/`ErrAQMDropped` 与 `forward.drop(reason="aqm")` 记账。详见
[CONFIG.md](CONFIG.md) §10 与 [DESIGN.md](DESIGN.md) 附录 E。

## 12. P63 补充

### Q38：`shaper`/`prio`/`fair` 也支持 AQM 采样间隔吗？

P63 起支持。三类整形队列的 `raw` 都可设置 `drop_interval`（整数
`1..65535`，默认 1）；`fair` 另有 per-flow 的 `flow_drop_interval`，作用于
每个既有 flow 的 `flow_drop_threshold`，每个 flow 独立计数。当对应阈值命中
时，按候选计数做确定性采样：第 1、1+N、1+2N... 个候选丢弃
（`ResultAQMDropped`/`aqm_drop`），其余入队，放行包后续仍可按
`ecn_threshold` 在出队时标 CE。`drop_interval=1`/`flow_drop_interval=1`
与 P60 硬丢弃完全一致，因此默认配置无行为变化。

采样只影响“是否丢弃这个候选”，不改变 FIFO/DRR/严格优先级调度、令牌桶、
`NextDeadline` 与 `Close` 排空回收；硬检查（`queue_full`、`exceeds_burst`、
`flow_full`、`flow_table_full`）仍先于采样。两个字段都走严格 raw 校验，
非法值（`0`、负数、`>65535`、非整数、空值、未知/重复/空键）在构造时返回
`queue.ErrInvalidConfig`，CLI 打开设备前以 `stage=queue` 退出 1，不写
`iface.open`/`queue.attach`。`fifo` 的 `drop_interval` 语义不变（内部改为
委托共享 `queue.DropSampler`）。详见 [CONFIG.md](CONFIG.md) §12 与
[DESIGN.md](DESIGN.md) 附录 G。

## 13. P66 补充：批量出队、写失败与运行时统计

**为什么 `-stats-json` 只在停止时输出一次？**
它不是常驻指标端点。`fwdstack` 目前仍是一个按 `-run-for` 或信号退出的进程，
所以 P66 只提供“生命周期结束时的一行快照”，便于脚本在进程退出前抓到计数。
常驻 HTTP/`/debug/fwdstats` 仍未实现，需要单独设计。

**快照里的 `ifaces`/`queues` 为什么是对象而不是数组？**
接口索引不保证连续，数组会强迫消费方补空位。P66 固定用十进制字符串键
（`"0"`、`"12"`），没有条目时是 `{}`。这也避免了直接 `json.Marshal` 一个
`map[int]` 得到的非标准形状。

**`write_error` 和 `queue_full` 有什么区别？**
`queue_full` 表示队列真的满了（`ResultDropped`）；`write_error` 表示设备
`Write` 报错或只写入了批次的一部分。P66 之前 `Run` 里的写失败被 `_ =` 丢弃、
完全不计数，同步 `Send` 还把它误记成 `queue_full`，运维会把链路故障当成拥塞。
现在两者分开，且短写只给“设备未接受”的包记 drop。

**批量写会不会把多个包拼进一次 Wintun send？**
不会。`drainQueue` 只在 `Device.BatchSize() > 1` 时才批量；Linux/Wintun/Android
当前都返回 1，因此仍是一包一次 `Write`。`TestEgressBatchSizeOneWritesPerPacket`
就是防止这条边界被改坏的正向对照。

**批量上限为什么是 32？**
`maxEgressBatch` 同时限制 scratch 内存和单个批次的排队延迟；`egressBatch` 取
`min(Device.BatchSize(), 32)`。更大的批只会让慢链路的首包等待更久。

**为什么 `collectEgress` 是必要的？**
生产者逐包投递到 `egressCh`。如果出口 owner 每次只等一个包就入队/出队，那么
`Run` 路径永远只形成单包批——批量能力形同虚设。`collectEgress` 用非阻塞
接收把已经排队的包合并，空闲链路不会被延迟。

## 14. P67 补充：conntrack、NAT44 与新增丢弃原因

**现在能直接用 `nat:` 配置做 SNAT/DNAT 了吗？**
能。启动数据面时 CLI 总是按 `conntrack:` 构造真实表；`nat.enabled: true` 时
再构造 NAT44 并注入 `forward.Engine`。`snat[]` 按“出接口 + 源前缀”匹配，
`to` 留空用出接口首个 IPv4 地址；`dnat[]` 按“入接口 + proto + dest”匹配，
`enabled: true` 才生效。`port_map`（`-L/-R`）仍未接入。

**为什么刚发的第一条 UDP 流没被转换？**
检查 `nat.enabled` 是否为 `true`、`snat[].iface` 是否等于路由选中的出接口、
`snat[].source` 是否包含内部源地址、`port_min..port_max` 是否还有空闲端口。
端口耗尽时该包会被记 `nat_exhausted` 并计入 `nat.PortExhausted`。若 `to`
留空，出接口在 `ifaces[].addrs` 中必须有 IPv4 地址，否则同样 `nat_exhausted`。

**NAT 端口什么时候释放？**
conntrack 表项的 `OnDelete` 挂的是 `nat.Release`：`GC` 超时、容量淘汰、
显式删除与进程停止时的 `ct.Close()` 都会释放端口。UDP/ICMP 默认 30s 无包过期；
TCP 按状态 10s–120s、assured established 用 `established_timeout`（默认 120h）。
可用 `-stats-json` 观察 `conntrack.entries`/`gc_deleted`/`nat.snat_allocs`/
`port_exhausted`。

**`ct_invalid` 和 `malformed` 有什么区别？**
`ct_invalid` 是 TCP 状态机拒绝（如 `tcp_loose: false` 时无 SYN 的纯 ACK、
SYN+FIN、SYN+RST 或空 flags），在分配端口/建表前就丢弃；`malformed` 是后续
NAT 重写或报文结构错误。两者都不会留下半成品表项或占用的端口。

**`tcp_loose: false` 会丢正常流量吗？**
只丢弃没有经过 SYN 握手的“中途进入”TCP 包。正常三次握手（SYN → SYN-ACK →
ACK）可通过并进入 established。中间盒丢包/非对称路由场景需要允许中途包时，
把 `tcp_loose: true`（默认）即可。

**`hairpin: true` 做什么？**
允许内部客户端从非发布接口访问 `dnat[]` 的发布地址（例如内网主机访问公网
IP）；回程仍由 `snat[]` 决定源地址，reply 会还原为发布地址与端口。关闭时
DNAT 规则的 `iface` 必须等于入接口。

**ICMP ping 经过 SNAT 后 ID 为什么变了？**
NAT44 把 echo request 的 identifier 当作“端口”从 `port_min..port_max` 分配，
从而让同一外部地址后的多台内部主机拥有不同映射；reply 会还原为原始 ID，
ICMP 校验和同步重算。ICMPv4 校验和没有零值特例；IPv4 UDP 的零校验和保持为 0。

## 15. P68 补充：port_map（-L/-R）与排障

**现在可以在 CLI 里直接用 `port_map:` 了吗？**
`direction: L` 且 `enabled: true` 的条目已接入真实数据面：fwdstack 在本地
TCP 终止栈监听 `bind`，接受连接后按 10s 超时 dial `target`，并在两侧之间
双向转发。`direction: R` 的库级路径需要 `RemoteTransport`；当前 CLI 构建没有
nexus 传输，所以启用的 `R` 会在打开任何设备前以 `stage=portmap` 失败。保持
`enabled: false` 的 `R` 条目可以留在配置里，不影响启动（`examples/fwdstack.yaml`
即如此）。

**启用 `-R` 时为什么直接退出 1、连 TUN 都不打开？**
因为远端监听与鉴权必须经过 nexus 的 `RemoteTransport`，本仓库尚未提供该
适配器；CLI 在 `OpenDevice` 之前调用 `portMapSpecsFromConfig` 并检查启用
方向，失败时 stderr 提示 `remote (-R) mappings require a nexus RemoteTransport`，
trace 中启动错误阶段为 `stage=portmap`，不会产生 `iface.open`。禁用该条目后
可正常启动；后续接入 nexus 时应由远端适配器承担认证/ACL。

**`-L` 连不上或数据没转发，先查什么？**
1. `-check-config` 是否通过、`bind` 是否是本机/VPN 地址且端口非 0、条目是否
   `enabled: true`；配置非法在打开设备前 `stage=portmap` 退出 1。
2. 到 `bind` 的报文是否实际进入 fwdstack 所在接口并命中 `hostpath` 监听地址
   （`bind` 需精确匹配目的地址+端口；TCP 校验和错误或分片未重组会在进入
   TCP 栈前被丢弃）；路由是否需要指向该接口。
3. 本机能否按 target `host:port` 连接到目标：`dial` 有 10s 超时，失败会计入
   portmap `Errors` 并写 `Status.LastError`；`-stats-json` 的 `tcpterm` 段可看
   原生栈的握手、注入/出站、`dropped`、`handshake_err`、`rate_limited` 等。
4. 连接是否超过 `max_conns`：超限连接会被关闭并计入 `rejected`，不会 dial
   目标；`0` 表示不设映射级上限（仍受 `tcp.max_conns` 等栈限制）。
5. 空闲超过 `idle_timeout`（默认 5 分钟；配置 `0` 也取默认值）会关闭两侧并
   计入错误；`tcp.idle_timeout` 是 TCP 栈自身的另一层超时。

**一个方向关闭会不会把另一方向也立即断掉？**
不会。relay 在读到一侧 EOF 时只对该侧执行 `CloseWrite` 并关闭反向读，
另一方向仍可继续发送数据，直到对端也关闭；只有错误、RST 或空闲超时才同时
关闭两侧。连接建立后若目标主动关闭，客户端仍可读到目标剩余数据。

**`-stats-json` 里为什么没有 portmap 的 accepts/dials/rejected 字段？**
P68 没有改动 §16 固定的 JSON 投影：`tcpterm` 段现在会反映 `-L` 使用的原生
TCP 栈计数，但 `portmap.Manager.Status()`/`Stats()`（每映射 `Listening`/
`Active`/`LastError` 与 `Accepts`/`Dialed`/`Active`/`Bytes`/`Errors`/`Rejected`）
目前只在 Go 库级可用，未加入 `-stats-json`，也没有新增命令行 status 子命令
或 HTTP 指标端点。

**在库级调用 `Apply` 更新映射会中断已有连接吗？**
只改 `target`/参数且 `direction`+`bind` 不变时会先发布新 spec 再原地更新，
已有 listener/连接保持；改 `bind` 或方向时先建新 listener 再停旧的。发布最多
尝试 3 次（间隔 10ms），最终失败关闭新 listener 并把错误写入 `Status.LastError`，
保留旧状态。`Close(ctx)` 会等活跃连接在截止时间前排空，超时强制关闭并计入错误；
`Close` 后不能再 `Apply`（返回 `portmap.ErrClosed`）。

## 16. P69 补充：运行中如何查看计数器（`metrics:` 常驻端点）

**怎么在数据面不停止时看实时计数？**
在配置顶层启用 `metrics:`（默认关闭，只监听回环并只读）：

```yaml
metrics:
  enabled: true
  listen: 127.0.0.1:9100
```

启动后 stdout 的 `data plane started` 行会多出 `metrics=<实际地址>`（未启用时
该行与之前完全一致）。运行中执行：

```sh
curl -s http://127.0.0.1:9100/debug/fwdstats   # 一行稳定 JSON（同 -stats-json）
curl -s http://127.0.0.1:9100/metrics           # Prometheus 文本格式
```

两个端点都是 `GET`/`HEAD`，每次请求读取同一个 `stats.Collector` 的新快照；
停止时监听先关闭，之后连接会被拒绝。

**`/debug/fwdstats` 和 `-stats-json` 有什么区别？**
数据内容完全相同，都是 `internal/stats` 的 `Report`（`uptime_ms`、`global`、
`ifaces`、`queues`、`conntrack`、`nat`、`tcpterm`）。区别在时机：`-stats-json`
只在进程停止前向 stdout 输出一次；常驻端点可在运行期间反复采样，但只有
`metrics.enabled: true` 时才存在，且不替代 `-stats-json`。

**`/metrics` 里的延迟和 `/debug/fwdstats` 单位一样吗？**
不一样：JSON 的 `delay_p50_ms`/`delay_p99_ms` 与 `uptime_ms` 是毫秒；
Prometheus 的 `fwdstack_queue_delay_p{50,99}_seconds` 与
`fwdstack_uptime_seconds` 是秒（6 位小数）。接口/队列标签是十进制 id
（`iface="0"`），队列丢弃原因拆成
`fwdstack_queue_drops_by_reason_total{iface="0",reason="queue_full"}`。

**启用后启动失败提示 `listen metrics ...` 是怎么回事？**
监听地址格式在 `-check-config` 阶段校验（端口 `1..65535`、host 不得含空白/
NUL）；格式合法但运行期端口占用或无权限时，守护进程会在打开任何 TUN 设备前
以退出码 1、`stage=metrics` 失败，不留下半启动状态。换一个空闲端口，或确认
`metrics.listen` 是否与其它服务冲突。

**可以把 `metrics.listen` 设成 `0.0.0.0:9100` 吗？**
可以（`host:port` 合法即可），但端点没有认证/TLS 且只读不写；默认值
`127.0.0.1:9100` 仅本机可访问。跨主机抓取请限制管理网防火墙或经反向代理，
不要把未受保护的管理端点暴露到公网。

**访问其他方法/路径会怎样？**
`POST`/`PUT` 等对两个已知路径返回 `405` 并带 `Allow: GET, HEAD`；未知路径
（包括 `/metrics/extra`）返回 `404`。抓取不会写 trace（只新增数据面启动/
停止相关的 `metrics.start`/`metrics.stop` 生命周期事件），也不会改变转发或
队列计数。

**它现在能替代 `fwdstack stats` 子命令吗？**
本阶段没有新增 `fwdstack stats` 子命令；运行中观测由上述 HTTP 端点提供。
`log_level` 落地与磁盘满/背压降级策略仍属于未回填缺口。

## 17. P70 补充：`port_map` 热重载（SIGHUP）与排障

**如何不重启进程更新 `-L` 端口映射？**
编辑 `-config` 指向的同一份 YAML，只修改 `port_map:`，先可用
`fwdstack -config <file> -check-config` 校验，然后向运行中的进程发送 `SIGHUP`
（例如 `kill -HUP "$(pidof fwdstack)"`，systemd 可配 `ExecReload=/bin/kill -HUP $MAINPID`）。
成功时 stdout 会出现 `fwdstack: configuration reloaded (port_map=N)`，trace 写
`config.reload`；已有同 `bind` 映射只改 target/参数时已有连接继续，新增/删除/
禁用/换 bind 按声明式 reconcile 生效，旧 bind 不再回 SYN-ACK。

**哪些配置能热重载，哪些必须重启？**
只有 `port_map:`。接口、路由、`conntrack`、`nat`、`tcp`、`queues`、`icmp`、
`log_level`、`trace`/`trace_path` 中任何字段改动都会让本次重载失败并保留当前
运行配置；改这些请安排重启。Windows 没有 `SIGHUP`，同样需要重启。重载不会
改变 `-stats-json` 字段集合，也不新增 CLI flag。

**重载失败会打断现有映射或让进程退出吗？**
不会。文件语法/校验错误、未知字段、非法 `port_map`、启用 `direction: R`，或
尝试修改不可变字段时，进程保持运行：stderr 输出 `fwdstack: config reload: ...`，
trace 写 `config.reload.error(path=..., error=...)`，当前已经监听的映射与活跃连接
保持；修复文件后再次 `SIGHUP` 即可。`Apply` 部分失败时会按管理器实际状态同步
`hostpath`，并把错误打印出来。

**为什么启动时没有启用 `-L` 映射，热重载新增第一个 `-L` 会失败？**
native TCP 栈、共享 `hostpath.Table` 与 `portmap.Manager` 只在启动时存在启用的
`L` 映射才构造并一次性注入 `forward.Engine`，运行中无法凭空接入新的协议栈依赖。
此时重载返回 `local port mappings were not enabled at startup; restart to add the
first -L mapping`，请重启一次；启动时已有至少一个启用的 `L` 后，之后就可以在线
增删/禁用/重绑全部 `L` 映射（包括先全部禁用再重新启用）。`R` 映射仍因缺少
nexus `RemoteTransport` 被拒绝。

**热重载会打印什么、怎么用 trace 验证？**
正常启动行与停止行不变；成功重载只在 stdout 追加一行
`fwdstack: configuration reloaded (port_map=N)`（`N` 含禁用条目），trace 写
`config.reload(path=..., port_map=N)`；失败只写 stderr 与 trace
`config.reload.error(path=..., error=...)`，不写 `config.reload`，也不产生
`dataplane.stop`。`SIGHUP` 不写 `dataplane.signal`；只有真正关机信号才走停止
路径。重载期间不新增/删除 trace 文件，不涉及数据面热路径，因此没有新增逐包
基准（`docs/benchmarks.md` §68）。

## 18. P71 补充：NAT 省略 iface 与 `-check-config` 预检排障

**NAT 规则省略 `iface` 后到底匹配哪个接口？**
P71 起匹配**任意接口**（内部映射为 `nat.AnyInterface = -1`）；此前会被 Go
map 的空键查找静默绑定到接口索引 0。若同时写了具体接口规则和省略 `iface` 的
通配规则，具体接口规则优先，其他接口才回退通配规则。显式写出的接口名若不在
`ifaces` 中，会在启动/构建 NAT 时直接报 `nat.snat[i].iface: unknown interface`
或 `nat.dnat[i].iface: unknown interface`，不再猜测索引。

**`-check-config` 现在为什么拒绝我的配置，而以前能通过？**
P71 给 `-check-config` 增加了与运行时一致的预检：
- 启用 `direction: R` 需要 nexus `RemoteTransport`，本 CLI 构建没有，故预检
  失败；不需要的 `R` 条目保留 `enabled: false` 即可。
- `queues[]`/`ifaces[].queue` 会用真实 `fifo`/`shaper`/`fair`/`prio` 工厂
  解析 `raw`：拼错键名、阈值越界、`shaper`/`fair`/`prio` 缺 `rate` 等会一次
  性列出；`kind: tuncake` 仍是 stub，会在预检报 `unknown kind: "tuncake"`。
- `nat.dnat[].dest`/`to` 端口为 0、DNAT `dest`/`to` 或显式 SNAT `to` 写成
  `0.0.0.0`、`port_map[]` 的 `10.0.0.1:8080` 与
  `[::ffff:10.0.0.1]:8080` 等价重复，都会在 `config.Validate` 阶段被拒绝。
预检失败时 stderr 形如 `fwdstack: runtime preflight failed:` 加多条
`  - ...`，退出码 1；库级 `config.Parse` 仍不拒绝启用 `R`/`tuncake`，供嵌入
方自行注入传输/工厂。

**改了 `nat.snat[].iface` 后需要重启吗？**
进程启动时由 `natConfigFromConfig` 构建规则后不再重新加载；要生效需重启
（配置热重载属于后续工作）。“省略 `iface` 通配”也不是动态匹配所有名称，
而是匹配所有运行时接口索引。

## 19. P72 补充：portmap 统计与状态怎么看

**端口映射的接受/拨号/字节/错误计数在哪里？**
`-stats-json`、运行中的 `GET /debug/fwdstats` 与 `GET /metrics` 都包含
`portmap`：JSON 的 `portmap` 对象为 `accepts`/`dialed`/`active`/`bytes`/
`errors`/`rejected`；Prometheus 对应
`fwdstack_portmap_{accepts,dialed,bytes,errors,rejected}_total` 与
`fwdstack_portmap_active`（gauge）。portmap 未启用或未创建 manager 时这些
值全为 0。

**如何确认某个映射在监听、当前有几条连接、最近错误是什么？**
看 `/debug/fwdstats` 或 `-stats-json` 的 `portmap_mappings` 数组：按 `id`
升序，元素包含 `id`、`direction`（`L`/`R`）、`proto`、`bind`、`target`、
`enabled`、`listening`、`active`、`last_error`。没有映射时数组编码为 `[]`。
`/metrics` 提供逐映射 `fwdstack_portmap_mapping_listening{id,direction,proto,bind}`
与 `fwdstack_portmap_mapping_active{...}`，以及带 `target`/`enabled` 标签的
`fwdstack_portmap_mapping_info`；`last_error` 文本只在 JSON 中，避免错误信息
进入 Prometheus 标签。

**为什么禁用的映射也出现在 `portmap_mappings` 里？**
禁用条目以 `enabled=false`、`listening=false` 保留在状态数组中，便于确认配置
已被加载以及为何没有监听；只有启用 `L` 映射才会真正创建 listener。仅含禁用
映射（包括禁用 `R`）的配置仍可启动。

**为什么进程停止后的 `-stats-json` 里映射还在但 `listening` 是 `false`？**
停止阶段先关闭 portmap manager，再输出退出快照；已累计的计数与映射条目保留，
监听状态归零是预期行为。运行中抓取 `/debug/fwdstats`/`/metrics` 看到的才是
实时 `listening`。

**`/metrics` 中 `last_error` 为什么查不到？**
它只作为字符串出现在 JSON 投影，Prometheus 只提供
`fwdstack_portmap_errors_total` 计数；需要定位具体错误时抓取
`/debug/fwdstats` 查看对应映射的 `last_error`。

## 19. P73 补充：用 `fwdstack stats` 抓取运行中端点

**怎么从命令行查询运行中 daemon 的计数器？**
先确认 daemon 配置 `metrics.enabled: true`（默认关闭）。随后：

```sh
fwdstack stats -config /etc/fwdstack/fwdstack.yaml           # 稳定 JSON，同 -stats-json
fwdstack stats -config /etc/fwdstack/fwdstack.yaml -prometheus  # Prometheus 文本
fwdstack stats -url http://127.0.0.1:9100                    # 不依赖配置文件
fwdstack stats -url http://127.0.0.1:9100 -timeout 2s        # 调整超时
```

成功时响应体逐字节写到 stdout（不重新格式化），stderr 为空，退出 0。默认抓
`/debug/fwdstats`；`-prometheus` 抓 `/metrics`。`-config` 从 `metrics.listen`
推导地址，若 `metrics.enabled: false` 会直接报错退出 1。`-url` 接受
`http://`/`https://` 基地址，可带尾斜杠或精确端点路径，不能带 userinfo/query/
fragment。

**它和 `-stats-json`、curl 有什么区别？**
`-stats-json` 只在进程停止前输出一次；`fwdstack stats` 查询的是运行中 daemon
的常驻 HTTP 端点，每次调用取实时快照，可用于脚本/监控冒烟。它本质上是一次
只读 GET，等价于对同一地址的 curl，但会复用配置校验、地址推导和错误退出码。
命令不写 trace、不启动或停止进程、不改变任何计数器。

**`fwdstack stats` 的退出码与错误怎么看？**
用法/参数/URL 错误（缺少或同时给出 `-url`/`-config`、超时非正、未知 flag、
非法 URL/路径）退出 2，stderr 前缀 `fwdstack stats: ...`；配置加载失败、
配置禁用 metrics、连接失败/超时、非 200 响应或读体失败退出 1，stdout 为空；
非 200 时 stderr 类似 `fwdstack: stats request http://...: HTTP 503: ...`
（错误体最多 512 字节，换行折成空格）。成功只有 200 才输出 body。

## 20. P73 补充：`port_map` target 可以用 Unix socket 吗？

**可以怎么配置？**
`port_map[].target` 除 `host:port` 外支持 `unix:/absolute/path`（前缀大小写
不敏感）：

```yaml
port_map:
  - id: app-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:/run/fwdstack/app.sock
    enabled: true
```

配置经 `fwdstack -config <file> -check-config` 检查；每个映射连接被接受后按
`unix` network 拨号到该路径，随后按既有 relay/空闲超时/`max_conns` 规则转发。

**路径有什么限制？**
先 trim 首尾空白；`unix:` 后必须非空、以 `/` 开头，不得含 NUL 或控制字符，
UTF-8/字节长度最多 107 字节（Linux `sun_path` 含结尾 NUL 共 108 字节）。不支持
相对路径、`@`/NUL 抽象命名空间；路径内部空格允许。违反时配置/`-check-config`
以 `port_map[i].target: ...` 报错并在打开设备前退出 1。`host:port` 规则不变：
host 非空、无空白/控制字符且 ≤253 字节，端口 1..65535。

**启动时会检查 socket 是否存在吗？**
不会。`-check-config`/启动只校验配置形状，不 `stat`/不连接 socket。目标服务
尚未起来、路径不在容器 mount namespace 内或 daemon 用户无权限时，daemon 仍可
启动；连接到达后拨号失败（10s 超时）会关闭入站连接并计入 portmap
`Errors`/`LastError`，不写 trace，不影响其他映射。部署时请保证路径可见与权限
正确。

**热重载支持吗？**
支持。`SIGHUP` 重载复用 `config.Load` + `portMapSpecsFromConfig` +
`portmap.Manager.Apply`，因此 `unix:` target 的新增/禁用/删除及同 direction+bind
的 target 原地更新与 TCP target 一致；仍只有 `port_map` 可热重载，且启动时没有
任何启用 `L` 映射时不能重载添加首个本地映射。`direction: R`、nexus 服务名与
UDP 映射仍未支持。

## 19. P74 补充：`log_level` 如何生效与 trace 降级告警排障

**我把 `log_level` 改成 `debug`/`warn`/`error` 后应该看到什么变化？**
`log_level` 现在控制 CLI 写入 stderr 的诊断 logger：`debug` 追加启动摘要、路由/
队列/接口/portmap 数量、metrics 地址、信号与停止原因等 `fwdstack: debug: ...`
记录；默认 `info` 正常启动/停止时 stderr 仍为空（只输出 warn/error 诊断）；
`warn` 过滤 info；`error` 只保留 error 诊断。stdout 的 `data plane started/stopped`
与配置校验/启动失败等既有 `fwdstack: ...` 错误行不受过滤，格式和退出码不变。
`log_level` 仍不能通过 SIGHUP 热重载，修改后需重启。

**启动后 stderr 出现 `fwdstack: warn: trace persistence degraded` 或启动行有 `trace_degraded=true` 是什么？**
说明 `trace: true` 但 `trace_path` 不可写（目录权限、父路径是文件、磁盘满等），
进程已降级为内存 ring 继续转发并正常退出 0，但证据不会落盘。`trace_degraded=true`
只在降级时追加在启动行 `trace=<path>` 后；`trace_path: "-"` 是主动内存模式，
不会出现该告警或标记。修复路径权限/磁盘后重启即可恢复落盘；`log_level: error`
只会抑制 stderr 告警行，不会隐藏启动行标记或 `trace.degraded` 事件。

**运行中 trace 目录消失或磁盘满了会怎样？**
trace 启用且持久化健康时 daemon 每秒执行一次存储健康检查；写失败会发出
`trace.degraded` 事件、在 stderr 输出一次降级告警（若级别允许），随后停止检查
并继续用内存 ring 记录，转发不中断。关机仍以退出码 0 完成，不会再报
`close trace` 存储错误；要重新落盘请重启进程。

**降级告警能关掉吗？**
可以临时用 `log_level: error` 抑制 warn 级诊断；但不建议长期关闭，因为此时
`trace_path` 不可写的问题只能从启动行 `trace_degraded=true` 或 trace 事件中
发现。

# Trace / 事件埋点

fwdstack 使用 [`medivhc/tracekit`](https://github.com/medivhc/tracekit) 记录可选的
结构化事件。热路径只写进程内 ring，后台 goroutine 负责把事件异步刷成 NDJSON；
未注入 `*trace.Tracer` 时所有埋点都是空操作，参数也不会被格式化。

## 接入

```go
tr, err := trace.New(trace.Config{Path: "./out/trace.ndjson"})
if err != nil {
    return err
}
defer tr.Close()

routes := route.NewWithTrace(tr)
icmpH := icmp.NewHandler(icmp.Config{Trace: tr}, tx)
udpMux := udp.NewMux(udp.Config{Trace: tr}, tx)
```

`trace.Config.Path`：

- 空：默认 `./out/trace.ndjson`
- `-`：仅内存 ring，不落盘
- 目录：该目录下写分段文件
- `*.ndjson` 文件：写其父目录（tracekit 使用不可变分段
  `tracekit-<start>-<seq>.ndjson`，不做原地追加）

配置文件中对应 `config.Config.Trace`（开关）与 `config.Config.TracePath`
（默认 `./out/trace.ndjson`）。

磁盘满降级：

- `trace.New` 先通过 `ProbeStorage` 创建/同步/删除探针文件；失败时不阻止启动，
  自动退回内存 ring，并发出 `trace.degraded`；
- 运行期健康循环调用 `Tracer.CheckStorage()`，写失败后停止 NDJSON writer；
- `Tracer.Degraded()`、`StorageError()`、`Stats().Persist` 可用于告警和健康检查。
  细节与告警接入见 [CHAOS.md](CHAOS.md) 第 6 节。

## 已接入的事件类别

| 类别 | 事件 |
| --- | --- |
| 会话/生命周期 | `trace.start`、`trace.stop`、`dataplane.start`、`dataplane.stop`、`dataplane.signal`、`iface.open`、`iface.close`、`queue.attach`、`udp.mux.open`、`udp.mux.close`、`udp.endpoint.bind`、`udp.endpoint.close`、`tcp.listen`、`tcp.listener.close`、`tcp.conn.open`、`tcp.conn.close`、`tcp.shutdown.begin`、`tcp.shutdown.done` |
| 错误 | `dataplane.start.error`、`iface.close.error`、`udp.deliver.error`、`udp.write.error`、`icmp.handle.error`、`icmp.tx_error`、`route.invalid` |
| 降级 | `trace.degraded`（持久化不可用，切换到内存 ring） |
| 状态转换 | `route.add`、`route.remove`、`route.replace`、`icmp.error`、`icmp.error_suppressed`、`icmp.rate_limited`、`tcp.conn.idle_timeout`、`tcp.conn.recover`、`tcp.conn.retransmit`、`tcp.conn.reset_sent`、`tcp.shutdown.force` |
| 准入/背压 | `tcp.conn.rate_limited`、`tcp.conn.listener_full`、`tcp.conn.limit_reached` |
| 外部 I/O | `udp.deliver`、`udp.write`、`icmp.echo` |

所有事件都挂在进程根 span 或其后代 span 上。tracekit 的线格式中：

- `trace`：trace id（同一进程/请求链共享）
- `span`：当前事件所属 span id
- `parent`：父 span id

## CLI 数据面生命周期

`trace: true` 时，`fwdstack -config <file>`（不带 `-check-config`/`-print-config`）
按 `trace_path` 初始化 tracer，并发出以下事件：

| 阶段 | 事件 | 关键字段 |
| --- | --- | --- |
| tracer 建立 | `trace.start` | `path`、`dir`、`persist` |
| 生命周期开始 | `dataplane.start` | `pid`、`ifaces`、`routes`、`trace_path`、`forwarding=udp` |
| 路由安装 | `route.add` | `dst`、`ifindex`、`metric` |
| 接口打开 | `iface.open` | `iface`、`ifindex`、`mtu`、`addrs`、`forward` |
| 出口队列挂载 | `queue.attach` | `iface`、`ifindex`、`kind`、`limit`（`queues[]` 优先，缺省回退 `ifaces[].queue`；每个成功挂载接口一条） |
| 收到关闭信号 | `dataplane.signal` | `signal` |
| 引擎启动/运行 | `udp.mux.open`、`udp.endpoint.bind`、`udp.deliver`、`udp.write`、`udp.mux.close` | UDP 本地复用器生命周期与真实报文投递/回包 |
| 启动失败 | `dataplane.start.error` | `stage`、`error` |
| 引擎异常返回 | `dataplane.engine.error` | `error` |
| 接口关闭 | `iface.close` / `iface.close.error` | `iface`、`ifindex`、`error` |
| 生命周期结束 | `dataplane.stop` | `reason`、`uptime_ms`、`ifaces`、`routes` |
| tracer 关闭 | `trace.stop` | 无 |

启动阶段会先构造配置的 FIFO/`shaper`/`fair`/`prio` 出口队列再打开设备；运行时未知的
queue kind（如 `tuncake`）或非法 `shaper`/`fair`/`prio` 参数（含 `fair` 的
`ecn_threshold`/`flow_ecn_threshold` 与 `prio` 的 `ecn_threshold`）以
`dataplane.start.error stage=queue` 失败，不产生 `iface.open`/`queue.attach`。
启动行包含 `queues=N`。

`-run-for <duration>` 只用于诊断/冒烟：到期后以
`dataplane.stop reason=run_for_elapsed` 退出，不需要外部信号。正常 daemon
模式等待 `platform.ShutdownSignals()`（Unix/Android 为 `interrupt`、
`terminated`），收到信号后先关闭接口以解除读循环阻塞，再关闭
`forward.Engine`/UDP mux，记录 `dataplane.stop`，最后 `trace.stop` 刷盘。

启动时始终创建 UDP mux，因此即使配置没有接口，运行一次有界生命周期后
`tracekit query --dir <dir> --event 'udp.*'` 也至少能查到
`udp.mux.open`/`udp.mux.close`。`cmd/fwdstack` 的
`TestRunDataplaneUDPBusinessPathPersistsTrace` 进一步用脚本化 TUN 注入真实
IPv4/UDP echo 请求，断言回包校验和/五元组正确且 NDJSON 中同时存在
`udp.endpoint.bind`、`udp.deliver`、`udp.write`、`udp.endpoint.close`。

## 查询

优先用 tracekit 自带的查询子命令；它理解 NDJSON 分段、trace/span 关系和
glob 事件名：

```sh
# 本次 CLI 生命周期的全部事件（按事件名过滤）
go run medivhc/tracekit/cmd/tracekit query --dir out --event 'dataplane.*'

# 某个 trace id 的完整链路（id 来自上一条输出）
go run medivhc/tracekit/cmd/tracekit query --dir out --trace 0x0123456789abcdef

# 按事件统计，用于确认启动/停止是否成对
go run medivhc/tracekit/cmd/tracekit stats --dir out --by event --top 20

# 实时跟随
go run medivhc/tracekit/cmd/tracekit tail --dir out --event 'span.*'
```

没有 tracekit CLI 时也可以直接用 `jq`：

```sh
jq 'select(.event == "udp.deliver")' out/*.ndjson
jq 'select(.event | startswith("dataplane."))' out/*.ndjson
```

端到端验证脚本（无需 root/TUN，配置中不声明接口）：

```sh
./scripts/trace-query-smoke.sh
```

脚本会启动一个有界 CLI 生命周期，先用 `tracekit query --event 'dataplane.*'`
断言 `dataplane.start`、`dataplane.stop` 存在、停止原因为 `run_for_elapsed`，
且所有生命周期事件共享同一个 trace id；再用
`tracekit query --dir <dir> --event 'udp.*'` 断言 `udp.mux.open` 与
`udp.mux.close` 落盘。

## 契约测试

不依赖真实 TUN 的 CLI trace 边界：

```sh
go test ./cmd/fwdstack -run '^TestContractDataplaneTrace' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneRouteFieldMapping$' -count=1 -v
```

- `TestContractDataplaneTraceMemoryOnly`：`trace_path: "-"` 走内存 ring，
  不阻塞启动、不写 NDJSON，退出码 0 且 stdout 保留 start/stop 行。
- `TestContractDataplaneTraceDegradedFallback`：trace 探针失败（例如父路径是
  普通文件）时降级到内存 ring 继续启动，退出码 0、stderr 为空且不新增文件；
  降级事件 `trace.degraded` 的底层语义由 `internal/trace` 的
  `TestDiskFullFallsBackToMemoryOnly` 固定。
- `TestContractDataplaneRouteFieldMapping`：CLI 路由的 `iface` 名称映射为
  `route.add` 的 `ifindex`，并保留 `metric` 与可选 `gateway` 字段。

完整矩阵记录见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.17。

## P59 补充：`shaper` 的 `ecn_threshold` 启动边界

P59 起 CLI 启动校验 `kind: shaper` 的可选 raw `ecn_threshold`（整数
`0..limit`）。非法值（负数、非整数或超 `limit`）会在打开设备前以
`dataplane.start.error(stage=queue)`、`dataplane.stop` 与 `trace.stop` 落盘并
退出 1，不产生 `iface.open` 或 `queue.attach`；合法挂载仍写
`queue.attach(kind=shaper)`。详细字段与数据面语义见
[CONFIG.md](CONFIG.md) §8 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾
P59 续记。

## P60 补充：AQM 早丢弃的 trace 与启动边界

P60 起 CLI 启动校验 `shaper`/`prio` 的 `drop_threshold` 与 `fair` 的
`drop_threshold`/`flow_drop_threshold`（整数 `0..limit`）；非法值在打开设备前
以 `dataplane.start.error(stage=queue)`、`dataplane.stop`、`trace.stop` 落盘并
退出 1，不产生 `iface.open`/`queue.attach`。合法挂载仍写既有
`queue.attach(kind=...,limit=...)`，启动行 `queues=N` 不变。队列返回
`ResultAQMDropped` 时 `forward` 记录一次 `forward.drop`，字段为
`reason="aqm"`、`ifindex` 与 `bytes`；`Run`/egress owner 路径的 `ifindex` 为
出口 owner 的接口 ID，直连 `Ingest` 为入接口，`Send` 为目标接口。硬丢弃仍为
`reason="queue_full"`/`flow_full` 等既有队列原因对应路径。详见
[CONFIG.md](CONFIG.md) §9 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾
P60 续记。

## P61 补充：`fifo` 阈值路径的 trace 与启动边界

P61 起 CLI 启动校验 `kind: fifo` 的可选 raw `ecn_threshold` 与
`drop_threshold`（整数 `0..limit`）；未知/重复/空键与非法值在打开设备前以
`dataplane.start.error(stage=queue)`、`dataplane.stop`、`trace.stop` 落盘并
退出 1，不产生 `iface.open`/`queue.attach`。合法挂载仍写既有
`queue.attach(kind=fifo,limit=...)` 与启动行 `queues=N`。FIFO 不产生
`NextDeadline` 定时事件；ECN 阈值在成功出队标记时透出 `forward` 队列快照的
`ECNMarks`（无独立 trace 事件）。AQM 早丢弃经既有 `forward` 映射记录一条
`forward.drop`，字段为 `reason="aqm"`、`ifindex` 与 `bytes`，队列
`Drops`/`Reason["aqm_drop"]` 与 forward 全局/接口 `Drops` 各计一次；默认
阈值 0 不改变既有 FIFO trace 路径。详见 [CONFIG.md](CONFIG.md) §10 与
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P61 续记。

## P63 补充：整形队列采样路径的 trace 与启动边界

P63 起 CLI 启动校验 `kind: shaper`/`prio`/`fair` 的可选 raw
`drop_interval` 与 `fair` 的 `flow_drop_interval`（整数 `1..65535`）；未知/
重复/空键与非法值在打开设备前以 `dataplane.start.error(stage=queue)`、
`dataplane.stop`、`trace.stop` 落盘并退出 1，不产生 `iface.open`/
`queue.attach`。合法挂载仍写既有 `queue.attach(kind=…,limit=…)` 与启动行
`queues=N`。采样本身不新增 trace 事件：被丢弃候选经既有 `forward` 映射记录
一条 `forward.drop`（`reason="aqm"`、`ifindex`、`bytes`），放行候选的出队
ECN 标记只透出队列快照的 `ECNMarks`。采样不改变 `NextDeadline` 定时事件
语义，因此 shaper/fair/prio 的既有 deadline trace 路径不变。详见
[CONFIG.md](CONFIG.md) §12 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §15。

## P66 补充：出口批量路径与 `-stats-json` 的 trace 边界

P66 不改任何既有 trace 事件名或字段。出口 owner 的批量合并（`collectEgress`）
与批量写（`writeBatch`）都不新增事件：成功的批量写在设备侧不可见，仍只透出
`forward` 的包/字节计数。

变化只在 `forward.drop` 的 `reason` 取值：

- 设备 `Write` 报错或短写现在记 `reason="write_error"`（`forward.DropWriteError`），
  每个设备未接受的包各一条，字段仍为 `ifindex` 与 `bytes`。
- P66 之前 `Run` 内的写失败被 `_ =` 丢弃、不产生任何事件；同步 `Send` 路径
  则错误地记成 `reason="queue_full"`。现在两条路径一致使用 `write_error`。
- 队列真正满时仍是 `reason="queue_full"`；两者不得合并统计。

`-stats-json` 不写 trace：快照直接写到 stdout 的 JSON 行，位于
`dataplane.stop` 之前。启用该标志不改变 `dataplane.start`/`iface.open`/
`queue.attach`/`dataplane.stop`/`trace.stop` 的顺序或字段。

## P67 补充：conntrack/NAT 路径的 `forward.drop` 原因

P67 不新增 trace 事件名，也不改既有事件字段。conntrack 与 NAT44 接入后，
`forward.drop` 的 `reason` 取值新增两种（仍为 `ifindex` 与 `bytes` 两个字段）：

- `ct_invalid`（`forward.DropCTInvalid`）：TCP 状态机拒绝的新流/包。新流在
  任何 NAT 端口分配或表插入之前被拒；已有流的非法包也不会被改写或转发。
- `nat_exhausted`（`forward.DropNATExhausted`）：SNAT 无可用地址/端口（含
  `to` 留空且出接口没有 IPv4 地址、端口范围耗尽、ICMP echo identifier 耗尽）。
  失败的新流不会插入 conntrack，也不会占用端口。

既有 `ttl`、`no_route`、`malformed`、`ct_limit` 继续复用，顺序为：新流
`ct_invalid` → `ttl` → `no_route` → `nat_exhausted`/`malformed`/`ct_limit`；
已有流先 `ct_invalid` 再做 NAT 重写（失败 `malformed`/`nat_exhausted`）。

`forward.drop` 不记录 conntrack/NAT 的逐流明细：`nat.rewrites`/`snat_allocs`/
`port_exhausted` 与 conntrack 的 `inserts`/`evictions`/`gc_deleted`/`lookup_hit`/
`lookup_miss`/`invalid`/`create_failed` 只通过 `-stats-json` 的
`conntrack`/`nat` 段暴露（字段名不变，见 `docs/api-contract.md` §16/§17）。
conntrack GC 本身不写 trace 事件。

## P68 补充：portmap `-L` 的原生 TCP trace 与启动边界

P68 不新增或改名任何 trace 事件，也不改变既有字段。启用
`direction: L` 的 `port_map` 后，CLI 按 `tcp.*` 配置构造 native TCP 栈并把
同一个 tracer 注入（`native.Config.Trace`），因此 `trace: true` 时会看到
既有 `tcp.*` 事件（例如 `tcp.listen`、`tcp.conn.open`、
`tcp.conn.idle_timeout`、`tcp.conn.limit_reached`、`tcp.conn.rate_limited`、
`tcp.conn.retransmit`、`tcp.conn.recover`、`tcp.conn.close`、`tcp.listener.close`、
`tcp.shutdown.begin`/`done`/`force`）；未启用 `L` 映射时不构造该栈，因此不会
出现这些事件。portmap 自身的 accept/dial/byte 统计不写 trace。

启动失败边界：`port_map` 条目形状非法或启用 `direction: R`（本构建无 nexus
`RemoteTransport`）时，在打开任何设备前以退出码 1 失败，trace 写
`dataplane.start.error(stage=portmap,error=…)`、`dataplane.stop(reason=startup_error)`
并正常 `trace.stop`；不会出现 `iface.open`、`tcp.listen` 或 `dataplane.start`
之后的启动行。监听失败（端口占用）或发布失败发生在设备打开后，同样以
`stage=portmap` 失败，但已打开的设备/队列会经停止路径关闭，随后
`dataplane.stop(reason=startup_error)`。

`-stats-json` 行为不变：仍在 `dataplane.stop` 之前输出一行 JSON，其中
`tcpterm` 段来自 native 栈真实计数；portmap 自身的 `Status`/`Stats` 不在该
JSON 中。已知 `-L` 流的 TCP 报文经既有 `hostpath` → `tcpterm.Inject` 路径，
致命注入错误/丢包沿用既有 `forward.drop` 与 native 统计，不新增事件名。

## P69 补充：常驻观测端点的生命周期 trace 边界

P69 不新增 `forward.drop` 原因，也不改变任何既有 trace 事件名或字段。启用
`metrics.enabled: true` 时新增 3 个生命周期事件，均由 daemon 根 span 发出：

- `metrics.start`（info）：在 `dataplane.start` 之后、`route.add`/`iface.open`
  之前发出，字段 `addr`（实际绑定地址，如 `127.0.0.1:9100`）与
  `endpoints`（固定 `/metrics,/debug/fwdstats`）。
- `metrics.stop`（info）：在停止阶段最先发出（早于 `iface.close`/引擎与队列
  关闭/`dataplane.stop`），字段 `addr` 与启动时一致。
- `metrics.serve.error`（error）：仅当 `http.Server.Serve` 返回
  `ErrServerClosed`/`net.ErrClosed` 之外的错误时发出，字段 `error`；正常关闭
  不产生该事件。

顺序：

- 成功启动并收到信号：`dataplane.start` → `metrics.start` → `route.add`/
  `iface.open`/`queue.attach` → `dataplane.signal` → `metrics.stop` →
  `iface.close` → `dataplane.stop` → `trace.stop`。
- 指标绑定失败：`dataplane.start` → `dataplane.start.error(stage="metrics")` →
  `dataplane.stop(reason="startup_error")` → `trace.stop`；没有
  `metrics.start`/`metrics.stop`/`iface.open`，stderr 为
  `fwdstack: listen metrics <addr>: ...`。
- `metrics.enabled: false`（默认）时上述事件都不出现，trace 与 P68 一致。

HTTP 抓取本身不写 trace：`GET/HEAD /debug/fwdstats` 与 `/metrics` 只读取
`stats.Collector` 快照，不产生每请求事件、不改变 `forward.drop` 计数。JSON
响应与 `-stats-json` 同形（`docs/api-contract.md` §16/§19）；Prometheus 文本
由同一快照投影，延迟/运行时长单位为秒。`-stats-json` 仍在 `dataplane.stop`
之前向 stdout 输出一行，二者可同时使用。

## P70 补充：`port_map` 热重载的 trace 与信号边界

P70 在既有 root trace 上新增两个事件名，不改变任何既有事件名/字段：

| 事件 | 级别 | 字段 | 触发条件 |
|---|---|---|---|
| `config.reload` | info | `path`、`port_map`（当前配置 `port_map` 条目总数，含禁用项） | 收到 `SIGHUP` 且配置文件解析/校验成功、不可变配置节未变、`portmap.Manager.Apply` 成功（无管理器时仅禁用条目/无本地映射变更也算成功） |
| `config.reload.error` | error | `path`、`error` | 收到 `SIGHUP` 但读取/解析/校验失败、修改了不可变配置节、`port_map` 形状非法、启用 `direction: R`、启动时无管理器却新增首个 `L` 映射或 `Apply` 失败 |

- 生产启动时仅当 `daemonOptions.ConfigPath` 非空才在信号通知里加入
  `platform.ReloadSignals()`（Unix/Android 为 `SIGHUP`，Windows 无）；关闭信号仍
  写 `dataplane.signal(signal=...)` 并进入 `dataplane.stop`。重载信号不写
  `dataplane.signal`、不停止进程、不产生新的 `dataplane.start`/`dataplane.stop`。
- 成功重载后 stdout 追加 `fwdstack: configuration reloaded (port_map=N)`，失败
  在 stderr 打印 `fwdstack: config reload: ...`；两者都不改变 `-stats-json` 的
  输出位置与字段，也不新增 trace 文件/span。
- `portmap.Manager.Apply` 内部的 listener 错误仍只记录到 `Status.LastError` 与
  返回错误（由 `config.reload.error.error` 携带汇总文本），不新增 portmap 事件；
  native 栈的既有 `tcp.*` 事件继续按既定规则产生。重载失败的现有映射不关闭，
  修好文件再次 `SIGHUP` 会再产生一次 `config.reload` 或 `config.reload.error`。

## P71 补充：NAT 通配匹配与 `-check-config` 预检的 trace 边界

P71 不新增、不改名任何 trace 事件，也不增加字段。数据面中 `nat.AnyInterface`
只改变新建流在 `ApplyDNAT`/`ApplySNAT` 时的规则选择，`forward.drop` 仍沿用
既有 `ct_invalid`/`ttl`/`no_route`/`nat_exhausted`/`malformed`/`ct_limit`
等原因，SNAT/DNAT 分配与改写仍只通过 `-stats-json` 的 `nat` 段观测。

`-check-config` 的 `preflightConfig` 在 `runDataplane` 之前运行，不创建 Tracer，
因此预检失败不会产生 `dataplane.start`/`dataplane.start.error` 或 trace 文件；
它只在 stdout 为空、stderr 输出 `fwdstack: runtime preflight failed:` 列表并
退出 1。默认启动路径（未带 `-check-config`）仍按既有阶段在 trace 中写
`dataplane.start.error(stage=queue|portmap|nat, error=...)` 与
`dataplane.stop(reason=startup_error)`，行为与 P67/P68 相同。NAT 省略 `iface`
生效后不再出现“规则只在接口 0 命中而其他接口无 NAT 改写”的隐性差异，但 trace
事件本身不记录规则接口匹配明细。

## P72 补充：portmap 观测投影的 trace 边界

P72 不新增、重命名或删除任何 trace 事件名或字段。`port_map` 的 Apply/关闭
沿用既有 `dataplane.start`/`startup_error`/`dataplane.stop` 与 P68 的
portmap 边界，不产生逐映射事件；启用 `metrics` 时的 `metrics.start`/
`metrics.stop`/`metrics.serve.error` 与 P69 一致。

HTTP 抓取 `GET/HEAD /debug/fwdstats` 或 `/metrics` 只读取 `stats.Collector`
快照，不写 trace；退出时 `-stats-json` 仍由 `writeStatsJSON` 在
`dataplane.stop` 之前输出。新增的 `portmap`/`portmap_mappings` 字段只改变
快照内容，不改变上述事件顺序。启用本地端口映射时，native TCP/forward 路径
的既有 trace 与 `forward.drop` 原因仍按 P67/P68 记录；portmap 的
`last_error` 文本仅出现在 stats JSON 中，不会作为 trace 字段重复记录。

## P73 补充：`fwdstack stats` 查询不写 trace 的边界

`fwdstack stats` 是独立的一次性 HTTP 客户端，不初始化 tracekit、不写任何
trace 事件、也不加载/修改 `trace`/`trace_path` 配置：调用成功或失败的输出只走
stdout/stderr 与退出码（0/1/2）。它不会连接数据面内部对象，也不改变 daemon
已有 trace 文件、`dataplane.start`/`dataplane.stop` 或 P69 端点的生命周期事件；
`-config` 只做严格加载/校验以读取 `metrics.listen`，被查询 daemon 的 trace
不受影响。若需要追踪 daemon 侧的事件，仍使用 `trace: true` 与 `tracekit query`；
`fwdstack stats` 自身不产生新事件类别。

## P73 补充：`port_map` 的 `unix:` 目标与 trace 边界

P73 不新增、不改名任何 trace 事件或字段。`portmap` 自身仍不写 accept/dial/
byte 事件：目标为 `unix:/path` 时，连接到达后的拨号失败与 TCP 目标一样只计入
进程内 `Stats.Errors` 与 `Status.LastError`，不产生 `forward.drop` 或新的
portmap 事件；成功拨号后的 relay 仍按 P68/P70 既有边界工作，启用 `direction: L`
且 `trace: true` 时由注入 native TCP 栈的 tracer 产生既有 `tcp.*` 事件。
`unix:` 形状非法在打开设备前被拒绝，trace 与既有 `port_map` 形状错误一致：
`dataplane.start.error(stage=portmap, ...)`、`dataplane.stop(reason=startup_error)`
与 `trace.stop`；`SIGHUP` 重载时非法 target 仍写 `config.reload.error(path,error)`
并保留运行中映射。启动时 socket 文件不存在/无权限属于运行期拨号错误，不写
trace、不阻止启动，也不改变 `-stats-json` 或端点输出契约。

## P74 补充：trace 持久化降级告警与周期健康检查的 trace 边界

P74 不新增、不改名任何 trace 事件，也不改变 `trace.start`/`trace.degraded`/
`trace.stop` 的字段语义；变化只在操作者可见的 stderr/启动行与运行期健康检查：

- 启动探针失败时仍由 `trace.New` 在内存 ring 写 `trace.degraded(reason=
  storage_unavailable, path, error)`，CLI 额外通过 `log_level` 阈值向 stderr 输出
  一行 `fwdstack: warn: trace persistence degraded: <error>; events are kept in
  memory`，并在启动行的 `trace=<path>` 后追加 `trace_degraded=true`（位于
  `metrics=`/`forwarding=` 之前）。`trace_path: "-"` 是显式内存模式，不是降级，
  不输出该告警也不追加标记。
- `trace: true` 且启动时持久化健康时，daemon 等待循环每 1 秒调用一次
  `Tracer.CheckStorage()`。运行期写失败（目录消失/磁盘满等）沿用
  `trace.degraded(reason=storage_write_error, error)` 事件，`OnStorageError` 回调
  只输出一次 stderr 告警并停止后续健康 ticker；事件继续保留在内存 ring。
- 运行期降级后的 `Tracer.Close()` 不再调用 tracekit 的第二次 Close，干净关机
  退出码保持 0 且不追加 `close trace:` 错误；`trace.stop` 仍写入内存 ring。
  若需要落盘证据，应修复权限/磁盘后重启进程。
- `log_level: error` 会抑制降级告警 stderr 行，但启动行 `trace_degraded=true`
  与 `trace.degraded` 事件仍保留；`metrics.serve.error` 与
  `dataplane.engine.error` 事件不变，同时分别写 logger error/warn 诊断。

# 配置参考与 CLI

> 状态：配置加载、默认值、校验和 `cmd/fwdstack` 数据面生命周期已实现。
> CLI 会初始化 trace、安装路由、按配置自动挂载 FIFO/`shaper`/`fair`/`prio` 出口队列、打开配置的
> TUN、装配 `forward.Engine`（IPv4/IPv6 基础转发、UDP mux、ICMP）并等待关闭
> 信号；`conntrack`/`nat`/`port_map` 仍未接通，`tuncake` 运行时仍为 stub。
> P31 起，CLI 与配置库的端点级契约（退出码、输出流向、端点 ID）见
> [api-contract.md](api-contract.md)；P48 增补 E16–E19 后当前为 29 个端点。

## 1. 能做什么

| 能力 | 命令/API | 状态 |
|---|---|---|
| 从 YAML/JSON 加载配置 | `config.Load(path)`、`config.Parse(data)` | 可用 |
| 合并默认值并归一化枚举值 | 自动发生在加载阶段 | 可用 |
| 一次性报告全部校验错误 | `Config.Validate()`、`-check-config` | 可用 |
| 回显最终生效配置 | `-print-config`、`config.Write` | 可用 |
| 查看版本/commit/构建时间 | `-version` | 可用 |
| 启动数据面（trace/路由/TUN/基础转发/UDP mux/ICMP） | `fwdstack -config <file>` | 可用（NAT/端口映射未接入） |
| 有界诊断运行 | `fwdstack -config <file> -run-for 5s` | 可用（到期自动关闭） |

配置文件最多 4 MiB；超过上限直接拒绝。

## 2. CLI

当前 CLI 是**单命令 + 模式 flag**，没有子命令。源码用
`go run ./cmd/fwdstack ...`，安装后把前缀换成 `./fwdstack`。每个模式：

```sh
# 帮助（usage 与示例输出到 stderr，退出码 0）
go run ./cmd/fwdstack -h
go run ./cmd/fwdstack --help

# 版本（一行到 stdout，退出码 0）
go run ./cmd/fwdstack -version

# 平台、TUN 后端与目录（key=value 到 stdout，退出码 0）
go run ./cmd/fwdstack -platform-info

# 校验配置；成功输出 configuration OK，退出码 0
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config

# 打印应用默认值后的有效配置，可直接保存为新模板，退出码 0
go run ./cmd/fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml

# 默认启动：初始化 trace、安装路由、打开接口，等待 SIGINT/SIGTERM
go run ./cmd/fwdstack -config examples/fwdstack.yaml

# 有界诊断运行：5 秒后自动优雅关闭，适合冒烟与 trace 验证
go run ./cmd/fwdstack -config examples/fwdstack.yaml -run-for 5s
```

`-config` 在启动、`-check-config` 和 `-print-config` 模式下必填。
`-run-for` 只与启动模式组合，不能和 `-check-config`/`-print-config` 同用。
未声明 `ifaces` 时不需要 root 或 `/dev/net/tun`，可用来验证 trace 与生命周期。

数据面已装配 `forward.Engine`：tracekit 初始化、路由表安装、按配置自动构造并
挂载 FIFO/`shaper`/`fair`/`prio` 出口队列（`queues[]` 优先于 `ifaces[].queue`）、TUN 读写循环、
UDP mux/ICMP、按路由转发 IPv4/IPv6 包、出口投递与统计快照，以及信号驱动的
优雅关闭。启动行标记 `forwarding=udp` 与 `queues=N`；每个挂载成功的队列写
`queue.attach` trace 事件。未实现的运行时队列 kind（如 `tuncake`）在打开设备前
以 `stage=queue` 失败并退出 1。conntrack/NAT44/portmap 尚未接通；本地 UDP
endpoint 需通过库级 `udp.Mux.Bind`/`daemonOptions.BindUDP` 绑定。

编译后同样适用：

```sh
go build -o fwdstack ./cmd/fwdstack
./fwdstack -config /etc/fwdstack/config.yaml -check-config
./fwdstack -version
```

`-h` 的 usage 末尾带有上述常用示例；`-version` 输出
`fwdstack <version> (commit <sha>, built <time>)`。源码构建的默认值是
`0.7.0-dev (commit none, built unknown)`；发布归档由 `scripts/release.sh` 注入
真实值，见 [RELEASE.md](RELEASE.md)。从 tar.gz 安装后可直接使用 `bin/fwdstack`，
不需要 Go 工具链。

退出码：

| 退出码 | 含义 |
|---:|---|
| 0 | 校验成功、打印成功、`-version`/`-h`，或数据面启动后又正常停止 |
| 1 | 文件不可读、解析失败、校验失败、trace 初始化失败、路由/接口打开失败或关闭失败 |
| 2 | 用法错误：缺少 `-config`、未知参数、互斥参数、负数 `-run-for` |

`-check-config` 与 `-print-config` 互斥。二者都要求提供 `-config`。
不给参数运行会打印 usage 并返回 2。提供配置但不给检查/打印参数时，CLI 会：
校验配置 → 按 `trace`/`trace_path` 初始化 tracer → 安装 `routes` → 打开
`ifaces` → 等待关闭信号（或 `-run-for` 到期）→ 逆序关闭接口并刷新 trace。
启动失败时退出码为 1，且 trace 中保留 `dataplane.start.error` 与
`dataplane.stop reason=startup_error`。每个调用形态的端点 ID、退出码和
stdout/stderr 归属见 [api-contract.md](api-contract.md) §2。

## 3. 格式与合并规则

- 使用 YAML；由于 YAML 1.2 是 JSON 的超集，JSON 文档也可以加载。
- **未知字段会被拒绝**，避免拼写错误被静默忽略。
- **多文档 YAML（`---` 分隔）会被拒绝**。
- 先以 `config.Default()` 为底，再覆盖文件中出现的字段；省略字段保留默认值。
- 枚举值大小写不敏感，加载后归一化：`log_level`、`nat.mode`、`tcp.congestion`、
  `dnat.proto`、`port_map.proto`、`port_map.direction`、`ifaces[].queue`、
  `queues[].kind`。
- `time.Duration` 字段使用 Go 时间字符串：`500ms`、`2s`、`5m`、`120h`。
- 空文件、只有注释的文件、`null` 或单个 `---` 文档等价于全部使用默认值；多文档
  仍会被拒绝。
- 对“0 表示使用默认值”的字段（`ifaces[].mtu`、`queues[].limit`、
  `nat.port_min`、`nat.port_max`），显式写 0 与省略等价，不能用来表达“禁用”。
- `icmp.burst` 省略时保留默认 100；显式写 `0` 才从 `icmp.rate` 推导。

## 4. 顶层结构

```yaml
log_level: info
trace: true
trace_path: ./out/trace.ndjson

ifaces: []
routes: []
conntrack: {}
nat: {}
icmp: {}
tcp: {}
queues: []
port_map: []
```

### 4.1 `ifaces[]`

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `name` | string | 必填 | Linux 接口名，1..15 字节，不能含 `/`、`:` 或空白；唯一 |
| `mtu` | int | 1500 | 0 表示默认；非 0 时必须在 576..65535 |
| `addrs` | []string | 空 | CIDR 前缀，如 `10.0.0.1/24`、`fd00::1/64` |
| `forward` | bool | false | 是否允许在该接口转发 |
| `queue` | string | 空 | 空表示直写；可选 `fifo`、`shaper`、`fair`、`prio`、`tuncake`（CLI 将其作为无 `queues[]` 条目时的回退，默认 limit 10240；该快捷方式不能携带 `raw`，因此 `shaper`/`fair`/`prio` 回退会因缺 `rate` 启动失败，需用 `queues[]` 配置整形参数；`tuncake` 运行时失败） |

### 4.2 `routes[]`

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `dst` | string | 必填 | CIDR 前缀 |
| `gateway` | string | 空 | 直连路由留空；否则必须是地址，且与 `dst` 同地址族 |
| `iface` | string | 必填 | 已配置接口名；配置了接口时必须存在 |
| `metric` | int | 0 | 必须 >= 0 |

### 4.3 `conntrack`

| 字段 | 默认 | 校验 |
|---|---:|---|
| `max_entries` | 65536 | > 0 |
| `buckets` | 0 | >= 0 |
| `gc_interval` | `1s` | > 0 |
| `tcp_loose` | true | bool |
| `tcp_liberal` | false | bool |
| `established_timeout` | `120h` | > 0 |

### 4.4 `nat`

| 字段 | 默认 | 校验 |
|---|---|---|
| `enabled` | false | bool |
| `mode` | `endpoint-dependent` | `endpoint-dependent` 或 `endpoint-independent` |
| `port_min` / `port_max` | 1024 / 65535 | 1..65535，且 min <= max |
| `hairpin` | false | bool |
| `snat[]` | 空 | 见下 |
| `dnat[]` | 空 | 见下 |

`snat[]`：

| 字段 | 说明 |
|---|---|
| `iface` | 可选出接口名；配置接口时必须存在 |
| `source` | 必填 IPv4 前缀 |
| `to` | 可选 IPv4 地址；留空表示使用出接口地址 |

`dnat[]`：

| 字段 | 说明 |
|---|---|
| `iface` | 可选出接口名；配置接口时必须存在 |
| `proto` | `tcp` 或 `udp`，默认 `tcp` |
| `dest` | 必填外部 `IPv4:port` |
| `to` | 必填内部 `IPv4:port` |
| `enabled` | 是否启用 |

NAT44 只接受 IPv4；IPv6 规则会被校验拒绝。相同 `iface + proto + dest` 的 DNAT
规则不能重复。

### 4.5 `icmp`

| 字段 | 默认 | 校验 |
|---|---:|---|
| `rate` | 100 | >= 0 |
| `burst` | 100 | >= 0；> 0 时要求 `rate > 0` |

### 4.6 `tcp`

| 字段 | 默认 | 校验 |
|---|---:|---|
| `max_conns` | 1024 | > 0 |
| `recv_buffer` | 1 MiB | >= 0 |
| `send_buffer` | 1 MiB | >= 0 |
| `congestion` | `cubic` | `cubic` 或 `reno` |
| `idle_timeout` | `10m` | > 0 |
| `shutdown_grace` | `5s` | > 0 |
| `max_conns_per_listener` | 0 | >= 0；> 0 时不得超过 `max_conns` |
| `conn_rate` | 0 | >= 0；0 表示关闭限流 |
| `conn_burst` | 0 | >= 0；`conn_rate > 0` 且 `conn_burst == 0` 时自动等于 `conn_rate` |

### 4.7 `queues[]`

| 字段 | 说明 |
|---|---|
| `iface` | 接口索引，从 0 开始；配置了接口时必须在范围内；每个接口最多一个队列 |
| `kind` | 必填，`fifo`、`shaper`、`fair`、`prio` 或 `tuncake` |
| `limit` | 包数上限；0 表示默认 10240；负数非法 |
| `raw` | 队列实现私有参数，键不能为空 |

`shaper` 是带 token bucket 的有界 FIFO 整形队列，`raw` 参数：

| 参数 | 必填 | 说明 |
|---|---|---|
| `rate` | 是 | 整形速率，单位为 bits/s；正整数，可带 `bit/s`、`bits/s`、`bps`、`kbit`/`kbps`、`mbit`/`mbps`、`gbit`/`gbps` 或 `k`/`m`/`g` 后缀（k/m/g 为十进制 10^3/10^6/10^9）；上限 1 Tbit/s |
| `burst` | 否 | token bucket 深度（字节），默认 65536（64 KiB）；正整数，可带 `b`、`kb`/`kib`、`mb`/`mib`、`gb`/`gib`（二进制 1024 进位）；上限 1 GiB；单包大于桶深时在入队时以 `exceeds_burst` 丢弃 |

`fair` 是 flow-fair DRR 整形队列：按 `pkt.Buffer.Meta.FlowHash`（`forward`
从 IPv4/IPv6 5 元组或 ICMP type/code/id 计算并标注）分流到 per-flow FIFO，
用 deficit round robin 在各 flow 间轮转，并共享同一个 token bucket 限制总速率。
除上面的 `rate`、`burst` 外，`raw` 还接受：

| 参数 | 必填 | 说明 |
|---|---|---|
| `flows` | 否 | 同时活跃的最大 flow 数，整数 1..4096，默认 256；活跃 flow 排空后释放槽位 |
| `quantum` | 否 | DRR 每轮给每个 flow 的字节配额，整数 1..65535，默认 1500 |
| `flow_limit` | 否 | 单个 flow 的排队包数上限，整数 0..`limit`，默认 0（只受队列总 `limit` 限制） |
| `ecn_threshold` | 否 | 共享总排队包数阈值，整数 0..`limit`，默认 0（关闭）；>0 时成功出队前若全部 flow 总排队包数 ≥ 阈值，ECT(0)=2/ECT(1)=1 报文标为 CE=3，同步 `Meta.ECN`、重算 IPv4 首部校验和并改写 IPv6 traffic class ECN 位，DSCP 保持 |
| `flow_ecn_threshold` | 否 | DRR 选中 flow 的排队包数阈值，整数 0..`limit`，默认 0（关闭）；>0 时成功出队前若选中 flow 排队包数 ≥ 阈值，同样执行 ECT→CE 标记；与 `ecn_threshold` 任一满足即标记，计数包含即将出队的包 |

`fair` 的 `rate` 必填；`Dequeue` 只在共享桶足够支付 DRR 选中的队头报文时返回包，
否则返回 nil 并由 `NextDeadline` 给出精确重填时间。丢弃原因：`queue_full`
（总包数满）、`exceeds_burst`（单包大于桶深）、`flow_full`（单 flow 超限）、
`flow_table_full`（活跃 flow 已满）、`nil_buffer` 与 `closed`。可选
`ecn_threshold`/`flow_ecn_threshold` 仅在成功出队前判断（令牌不足返回 nil 时不
标记也不计数）：Not-ECT/已 CE/畸形包保持原样，每次实际 ECT→CE 转换计入
`Stats().ECNMarks`；两个阈值均为 0 时行为与 P55 一致，`fair` 仍不做 AQM 丢弃。

`prio` 是多 band 严格优先级整形队列：`forward` 在 `Ingest` 重组后与 `Send` 从 IP
首部标注 `Meta.DSCP`（0..63）与 `Meta.ECN`，队列按 DSCP 选择 band，band 0 优先级
最高，同 band 内保持 FIFO；所有 band 共享同一个 token bucket 限制总速率，只有
最高优先级非空 band 的队头报文能出队，低优先级不能绕过令牌不足的高优先级队头。
除 `rate`、`burst` 外，`raw` 还接受：

| 参数 | 必填 | 说明 |
|---|---|---|
| `bands` | 否 | band 数量，整数 1..8，默认 4；band 0 最高，`bands-1` 最低 |
| `dscp` | 否 | 逗号分隔的 `dscp=band` 映射，如 `"46=0,34=1,8=2"`；DSCP 0..63，band 0..`bands-1`，重复 DSCP 非法 |
| `default_band` | 否 | 未映射 DSCP 的默认 band，0..`bands-1`，默认 `bands-1`（最低优先级） |
| `ecn_threshold` | 否 | 共享排队包数阈值，整数 0..`limit`，默认 0（关闭）；>0 时 `Dequeue` 成功取包前若所有 band 的总排队包数 ≥ 阈值，ECT(0)=2/ECT(1)=1 报文标为 CE=3，同步 `Meta.ECN` 并重算 IPv4 首部校验和，IPv6 改写 traffic class ECN 位；Not-ECT/已 CE/畸形包不改写 |

`prio` 的 `rate` 必填，桶深与 `shaper` 相同；`Dequeue` 仅在共享桶足够支付选中
band 队头时返回包，否则返回 nil 并由 `NextDeadline` 给出精确重填时间。丢弃原因：
`queue_full`、`exceeds_burst`、`nil_buffer` 与 `closed`。可选 `ecn_threshold`
按全部 band 共享的总排队包数做阈值 ECN 标记：仅在成功出队前判断，命中时把
ECT(0)/ECT(1) 改为 CE；未达阈值、Not-ECT、已 CE 或畸形包保持原样，每次实际
标记计入 `Stats().ECNMarks`。`prio` 仍不做 AQM 丢弃。

示例：

```yaml
queues:
  - iface: 0
    kind: shaper
    limit: 2048
    raw:
      rate: 10mbit
      burst: 64kb
  - iface: 1
    kind: fair
    limit: 4096
    raw:
      rate: 10mbit
      burst: 128kb
      flows: 256
      quantum: 1500
      flow_limit: 64
      ecn_threshold: 4
      flow_ecn_threshold: 2
  - iface: 2
    kind: prio
    limit: 4096
    raw:
      rate: 10mbit
      burst: 128kb
      bands: 3
      dscp: "46=0,34=1"
      default_band: 2
      ecn_threshold: 4
```

> 注意：CLI 启动时会按 `queues[]` 自动构造 FIFO/`shaper`/`fair`/`prio` 队列并挂载到对应接口的
> `forward.Interface.Queue`；若某接口已有 `queues[]` 条目，则以 `queues[]`
> 为准，否则回退到 `ifaces[].queue`。`limit` 省略或为 0 时采用默认 10240，
> 显式值是该接口的硬上限；挂载成功写 `queue.attach`（`iface`、`ifindex`、
> `kind`、`limit`）并计入启动行 `queues=N`。`shaper`/`fair`/`prio` 的
> `rate`/`burst` 与 `fair`/`prio` 的调度/分类/ECN 参数由运行时工厂解析校验
> （配置层只检查 `raw` 键非空），参数缺失或非法会在打开设备前以
> `stage=queue` 失败并退出 1。`tuncake` 目前只是配置层可识别的名字，运行时
> 注册表注册 `fifo`、`shaper`、`fair` 与 `prio`，`internal/queue/tuncake`
> 适配器仍是 stub；配置校验通过后，含 `tuncake` 的配置同样会在打开设备前以
> `stage=queue` 失败并退出 1，不会静默回退 FIFO。

### 4.8 `port_map[]`

| 字段 | 说明 |
|---|---|
| `id` | 必填，唯一 |
| `direction` | `L` 或 `R`，大小写不敏感 |
| `proto` | 目前只支持 `tcp`；省略时为 `tcp` |
| `bind` | 必填 `地址:端口`，端口不能为 0；相同方向 + bind 不能重复 |
| `target` | 必填 `host:port`；host 可为 IP 或主机名，端口 1..65535 |
| `idle_timeout` | >= 0；0 表示继承 TCP 默认 |
| `max_conns` | >= 0 |
| `enabled` | 是否启用 |

## 5. 校验错误示例

```sh
$ fwdstack -config bad.yaml -check-config
fwdstack: config bad.yaml: invalid configuration:
  - log_level: unsupported level "verbose" (want debug, info, warn or error)
  - tcp.max_conns: must be > 0
```

所有问题会一次列出，不会“修一个报一个”。字段路径使用配置文件中的键名，便于定位。

## 6. 在 Go 中调用

```go
cfg, err := config.Load("/etc/fwdstack/config.yaml")
if err != nil {
    return err
}

// 或者从内存解析（测试、控制面下发）。
cfg, err = config.Parse(data)

// 打印/下发有效配置；输出可再次被 Parse。
if err := config.Write(os.Stdout, cfg); err != nil {
    return err
}
```

`config.Load` 返回的配置已经完成默认值合并、枚举归一化和校验；调用方不需要再次
调用 `Validate`（但重复调用是安全的）。

## 7. 当前限制

- 基础转发已接通：`fwdstack -config ...` 会启动生命周期（trace、路由、TUN、
  UDP mux/ICMP、按路由转发 IPv4/IPv6、信号关闭），并按配置自动挂载 FIFO、
  `shaper`、`fair` 或 `prio` 出口队列；`conntrack`/`nat`/`port_map` 仍未接入。
- 不支持配置热加载、环境变量展开、`include` 或多文件合并。
- 不管理凭据；配置文件不应包含密钥。
- `port_map` 尚未由 CLI 自动接入转发运行时：`internal/queue` 的 FIFO、
  `shaper`、`fair`、`prio` 与注册表已实现（见 `CONTRACT-MATRIX.md` §3.18、
  §3.26、§3.29、§3.31）；配置
  `queues[]` → FIFO → `stats.Collector` 快照与 `port_map` → `portmap.Spec` 的
  跨包边界已由 P51 固定（§3.21），P51-next 落地 `forward` 真实转发引擎
  （§3.22），P52 固定库级 `Interface.Queue` → FIFO → 统计生命周期与配置/路由
  → 转发/本地 UDP/ICMP、CLI 双接口转发契约（§3.23），P53 固定配置/路由 →
  `forward` 的 IPv4/IPv6 乱序分片转发/本地 UDP 交付与回包、IPv4 重叠冲突拒绝
  及 `hostpath`+native 本地 TCP 终结跨包契约（§3.25），P54 固定配置 →
  `shaper` 令牌桶整形、`forward` 出口 owner 按 `NextDeadline` 定时唤醒与 CLI
  整形队列挂载（§3.26），并补本机 TCP 完整流、未分片 IPv6 本地/错误边界与
  CLI IPv6 数据面契约（§3.27），P55 固定 `shaper` 经 `forward.Engine.Run`
  精确 deadline/超桶丢弃/关闭排空与 CLI 真实整形转发延迟（§3.28），并固定
  `fair` flow-fair DRR 队列、FlowHash 标注与 CLI 挂载（§3.29），P56 固定
  `fair` 经 `forward.Engine.Run` 虚拟时钟 DRR/丢弃/关闭排空与 CLI 真实 DRR
  转发数据面契约及 4 项 fair 基准（§3.30，基准见 `docs/benchmarks.md` §48），
  P56 并行落地 `prio` 多 band 严格优先级队列并固定配置/注册表/标注/CLI 挂载
  （§3.31），P57 恢复 `prio` 历史小节并固定 `prio` 经 `forward.Engine.Run` 虚拟
  时钟严格优先级/deadline/丢弃/关闭排空与 CLI 真实严格优先级转发契约及 4 项
  prio 基准（§3.31/§3.32，基准见 `docs/benchmarks.md` §49）；P58 为 `fair` 增加
  可选总阈值 `ecn_threshold`/单流阈值 `flow_ecn_threshold` 的阈值 ECN 标记
  测试与文档（§3.33）；`conntrack`/`nat`/`port_map`/gVisor/tuncake 的运行路径
  仍为 stub。
- YAML 解析使用 `gopkg.in/yaml.v3`，是仓库为配置体验引入的唯一新依赖。

配置契约由 `internal/config/contract_test.go` 和
`cmd/fwdstack/cli_contract_test.go` 固定；本轮审查发现的边界问题与修复记录见
[CONTRACT-REVIEW.md](CONTRACT-REVIEW.md)。

## 8. P59 补充：`shaper` 的 `ecn_threshold`

P59 起 `kind: shaper` 的 `raw` 新增可选参数：

| 字段 | 必填 | 说明 |
|---|---|---|
| `ecn_threshold` | 否 | 排队包数阈值，整数 `0..limit`，默认 0（关闭）；`>0` 时 `Dequeue` 在令牌足够支付队头包后、弹出前若队列当前包数 `>= ecn_threshold`（含即将出队的包），将 ECT(0)=2/ECT(1)=1 报文标为 CE=3，同步 `Meta.ECN`，IPv4 重算首部校验和、IPv6 改写 traffic class ECN 位，DSCP 保持；Not-ECT/已 CE/畸形包不改写，实际转换计入 `ECNMarks` |

建议在 `raw` 中与其他 shaper 参数一起配置，例如：

```yaml
queues:
  - iface: 1
    kind: shaper
    limit: 8
    raw:
      rate: 800
      burst: 35b
      ecn_threshold: 2
```

校验与边界：`ecn_threshold` 负数、非整数或超过 `limit` 会在打开设备前以
`stage=queue` 失败退出 1；令牌不足返回 nil 时不标记也不计数；阈值 0 关闭时
行为与旧版一致。`shaper` 仍不做 AQM 丢弃，FIFO 顺序、token bucket
`NextDeadline`、丢弃原因与 `Close` 排空回收保持不变。详见
[DESIGN.md](DESIGN.md) 附录 C 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)
末尾 P59 续记。

## 9. P60 补充：三类队列的 AQM 早丢弃阈值

P60 起 `kind: shaper`、`kind: fair`、`kind: prio` 的 `raw` 新增可选早丢弃阈值：

| 队列 | 字段 | 必填 | 说明 |
|---|---|---|---|
| `shaper` | `drop_threshold` | 否 | 共享排队包数阈值，整数 `0..limit`，默认 0（关闭）；`Enqueue` 在 `queue_full`/`exceeds_burst` 硬检查后，若当前队列包数 `>=` 阈值，则消费并归还新包、记 `aqm_drop` 并返回 `queue.ResultAQMDropped` |
| `fair` | `drop_threshold` | 否 | 共享总排队包数阈值，整数 `0..limit`，默认 0；在硬检查后、flow 查找/创建前判断，命中时整包丢弃并记 `aqm_drop` |
| `fair` | `flow_drop_threshold` | 否 | 既有 flow 的排队包数阈值，整数 `0..limit`，默认 0；共享阈值未命中且 flow 已存在、通过 `flow_limit` 硬上限后判断该 flow 当前包数 `>=` 阈值时丢弃并记 `aqm_drop`；新 flow 不触发 per-flow 阈值 |
| `prio` | `drop_threshold` | 否 | 共享排队包数阈值，整数 `0..limit`，默认 0；在硬检查后、按 DSCP 分 band 前判断，对高/低优先级包同样生效 |

示例：

```yaml
queues:
  - iface: 1
    kind: shaper
    limit: 8
    raw:
      rate: 800
      burst: 35b
      drop_threshold: 2
  - iface: 2
    kind: fair
    limit: 6
    raw:
      rate: "800"
      burst: "35b"
      flows: 2
      quantum: 31
      flow_limit: 4
      drop_threshold: 3
      flow_drop_threshold: 2
  - iface: 3
    kind: prio
    limit: 4
    raw:
      rate: "800"
      burst: "35b"
      bands: 2
      dscp: "46=0"
      default_band: 1
      drop_threshold: 2
```

语义与校验：阈值为整数 `0..limit`，默认 0 保持旧行为；阈值等于 `limit` 时
硬检查（`queue_full`）先执行，仍返回 `ResultDropped`/`queue_full`，`fair` 的
`flow_full`/`flow_table_full` 与 `exceeds_burst` 也仍为 `ResultDropped` 与既有
原因；只有 AQM 命中返回 `ResultAQMDropped` 且原因键为 `aqm_drop`，计入队列
`Drops` 与 backlog/原因快照，不影响 accepted 的 `Packets`/`Bytes`。
`shaper` 的 AQM 检查位于 `exceeds_burst` 之后，ECN 阈值标记仍只在成功出队时
发生，被 AQM 丢弃的包不会标记；`fair` 共享检查先于 flow 创建，per-flow 检查
仅在既有 flow 且通过 `flow_limit` 后执行；`prio` 维持严格优先级，不改变
band 选择/出队顺序；所有队列的 `NextDeadline`、FIFO/DRR、`Close` 排空回收
不变。非法值（负数、非整数、空值或超 `limit`）在 CLI 打开设备前以
`stage=queue` 退出 1，不产生 `iface.open`/`queue.attach`，仍刷新 `trace.stop`。

`forward` 侧：`ResultAQMDropped` 经 `recordQueueDrop` 映射为 `DropAQM`，
`forward.drop` trace 写 `reason="aqm"`，`Ingest` 返回 `VerdictDrop`；直连
`emitEgress`/`Send`/`SendUDP` 返回新增哨兵 `ErrAQMDropped`，硬丢弃仍返回
`ErrEgressFull`。`Run` 的 egress owner 在入队返回非 `ResultQueued` 时记录一次
forward 全局/接口 drop（`ifindex` 为 owner 的接口 ID；直连 `Ingest` 为入接口、
`Send` 为目标接口），关闭排空拒绝同样记录；队列 `Drops`/`Reason["aqm_drop"]`
由队列层计一次，forward 全局/接口 `Drops` 由转发层计一次，不双计。详见
[DESIGN.md](DESIGN.md) 附录 D 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)
末尾 P60 续记。

## 10. P61 补充：`fifo` 阈值 ECN 标记与 AQM 早丢弃

P61 起默认 `kind: fifo` 出口队列的 `raw` 支持可选阈值字段：

| 字段 | 必填 | 说明 |
|---|---|---|
| `ecn_threshold` | 否 | 排队包数阈值，整数 `0..limit`，默认 0（关闭）；成功出队时若当前队列包数（含即将出队的包）`>=` 阈值，将 ECT(0)/ECT(1) 标为 CE 并同步 `Meta.ECN`、重算 IPv4 首部校验和或改写 IPv6 traffic class ECN 位（DSCP 保持），实际转换计入 `ECNMarks`；Not-ECT/已 CE/畸形包不改写 |
| `drop_threshold` | 否 | 早丢弃阈值，整数 `0..limit`，默认 0（关闭）；`Enqueue` 在关闭/空包/`queue_full` 硬检查之后，若当前排队包数 `>=` 阈值，则消费并归还新包、记 `aqm_drop` 并返回 `queue.ResultAQMDropped`；阈值等于 `limit` 时满队列仍为 `ResultDropped`/`queue_full` |

示例：

```yaml
queues:
  - iface: 1
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: 2
      drop_threshold: 3
```

语义与校验：`New` 严格解析 raw 键（规范化后仅接受 `ecn_threshold` 与
`drop_threshold`），未知键、重复键、空键、非整数、空值、负数或超过 `limit`
均返回 `queue.ErrInvalidConfig`，CLI 在打开设备前以 `stage=queue` 退出 1，
不产生 `iface.open`/`queue.attach`，仍刷新 `trace.stop`。默认阈值 0 保持原
FIFO 立即转发、满队列丢新与关闭回收行为；`Dequeue` 在成功出队、弹出队头前
执行 ECN 阈值判断，令牌/定时器不存在故 `NextDeadline` 仍为无定时器；
`Enqueue` 的硬上限检查先于 AQM 阈值，`Close` 直接释放排队包而不经过出队
标记路径，因此关闭不会增加 `ECNMarks`。`forward` 复用 P60 的
`ResultAQMDropped` → `DropAQM`（`forward.drop` 的 `reason="aqm"`）与
`ErrAQMDropped` 映射，队列 `Drops`/`aqm_drop` 与 forward 全局/接口 `Drops`
各计一次；`Ingest` 返回 `VerdictDrop`，直连 `Send` 返回 `ErrAQMDropped`。
详见 [DESIGN.md](DESIGN.md) 附录 E 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)
末尾 P61 续记。

## 11. P62 补充：`fifo` AQM `drop_interval`

P62 在 P61 的 `fifo` 阈值基础上增加可选 AQM 采样间隔：

| 字段 | 必填 | 说明 |
|---|---|---|
| `drop_interval` | 否 | AQM 丢弃间隔，整数 `1..65535`，默认 1。仅当 `drop_threshold > 0` 且入队前队列包数 `>= drop_threshold` 时生效：按候选包计数对每第 1、1+N、1+2N... 个候选执行 P61 的 `aqm_drop`（`ResultAQMDropped`，消费并归还新包）；其余候选包照常入队，因此可与 `ecn_threshold` 配合在队列压力下“部分丢弃、部分入队后 ECN 标记”。`drop_interval=1` 完全保持 P61 行为。 |

示例：

```yaml
queues:
  - iface: 1
    kind: fifo
    limit: 8
    raw:
      ecn_threshold: 2
      drop_threshold: 2
      drop_interval: 2
```

语义与校验：`drop_interval` 与 `ecn_threshold`/`drop_threshold` 一样走严格 raw
解析（未知键、重复键、空键、非整数、空值、`<1` 或 `>65535` 均返回
`queue.ErrInvalidConfig`）；CLI 在打开设备前以 `stage=queue` 退出 1，不产生
`iface.open`/`queue.attach`。硬上限 `queue_full` 仍先于 AQM 候选判断；AQM 候选
计数只在 `drop_threshold` 命中时递增；被 AQM 丢弃的包不入队也不参与 ECN 标记，
被 AQM 放行的包后续可在 `Dequeue` 按 `ecn_threshold` 标记 CE。

## 12. P63 补充：`shaper`/`prio`/`fair` 的 AQM 采样间隔

P63 把 P62 的 FIFO 采样旋钮推广到三类整形队列，并新增 fair 的 per-flow 间隔：

| 队列 | 字段 | 必填 | 说明 |
|---|---|---|---|
| `shaper` | `drop_interval` | 否 | 整数 `1..65535`，默认 1。`drop_threshold` 命中后按候选计数采样：第 1、1+N、1+2N... 个候选丢弃（`aqm_drop`），其余入队。`1` 等于 P60 硬丢弃。 |
| `prio` | `drop_interval` | 否 | 同上，共享 sampler 跨 band 统一计数，不影响严格优先级出队顺序。 |
| `fair` | `drop_interval` | 否 | 同上，作用于共享 `drop_threshold`，采样先于 flow 查找/创建。 |
| `fair` | `flow_drop_interval` | 否 | 整数 `1..65535`，默认 1。作用于每个既有 flow 的 `flow_drop_threshold`，每个 flow 独立计数；新 flow 首包不受 per-flow 阈值影响。 |

示例：

```yaml
queues:
  - iface: 1
    kind: fair
    limit: 8
    raw:
      rate: 8mbit
      burst: 64kb
      flows: 8
      drop_threshold: 4
      drop_interval: 3
      flow_drop_threshold: 2
      flow_drop_interval: 2
```

语义与校验：两个字段都走严格 raw 解析（未知键、重复键、空键、非整数、空值、
`<1` 或 `>65535` 均返回 `queue.ErrInvalidConfig`）；CLI 在打开设备前以
`stage=queue` 退出 1，不产生 `iface.open`/`queue.attach`。硬检查
（`closed`/`nil_buffer`/`queue_full`/`exceeds_burst`/`flow_full`/
`flow_table_full`）仍先于采样；采样计数只在对应阈值命中时递增；被采样丢弃的
包不入队也不参与 ECN 标记，放行的包后续可在 `Dequeue` 按 `ecn_threshold` 标记
CE。`fifo` 的 `drop_interval`（§11）语义不变，内部已改为委托共享
`queue.DropSampler`。

## 13. P66 补充：`-stats-json` 运行时统计快照

`fwdstack` 新增布尔标志 `-stats-json`（默认 `false`），只在启动数据面时有效：

```sh
fwdstack -config examples/fwdstack.yaml -run-for 5s -stats-json
```

语义与校验：

- 与 `-check-config`/`-print-config` 组合时在读取配置前即退出 2，stderr 为
  `fwdstack: -stats-json is only valid when starting the data plane`，与
  `-run-for` 的模式边界一致，不被静默忽略。
- 启用后在 `dataplane.stop` 之前向 stdout 写一行紧凑 JSON 并以 `\n` 结尾，
  因此 stdout 恰好为“启动行、JSON 行、停止行”三行；诊断仍只写 stderr。
- JSON 形状与键名见 [api-contract.md](api-contract.md) §16 的 `stats.Report`：
  `uptime_ms`、`global`、`ifaces`、`queues`、`conntrack`、`nat`、`tcpterm`。
  `ifaces`/`queues` 以十进制字符串索引为键，没有条目时是 `{}` 而非 `null`。
- 快照来自数据面真实持有的 `stats.Collector`：CLI 现在在组装引擎前创建它并
  注入 `forward.Dependencies.Stats`，所以计数与 `forward.drop` 记账同源，不是
  另行推断的副本。
- 该标志不改变任何转发、队列或 trace 行为；不启用时 stdout 完全不变（不含
  `"uptime_ms"`）。它不是常驻指标端点：进程仍按 `-run-for`/信号退出，快照
  只输出一次。

## 14. P67 补充：`conntrack`/`nat` 配置已接入数据面

> 追加节：接续 §13，不改既有 §1–§13。§1/§7 等记录的“`conntrack`/`nat`
> 未接入”是 P67 之前的状态；P67 起这两节的配置在启动数据面时真实生效，字段名、
> 默认值与校验规则（§4.3/§4.4）不变。`port_map` 仍未接入。

启用方式与生命周期：

- 启动数据面时 CLI 总是按 `conntrack:` 创建一张真实 `conntrack.Table`：
  `max_entries`、`buckets`、`gc_interval`、`tcp_loose`、`tcp_liberal`、
  `established_timeout` 都传入运行时；`Engine.Run` 按 `gc_interval` 周期
  调用 `GC`，进程停止时 `Close` 清空表项。
- 仅当 `nat.enabled: true` 时创建 `nat.NAT` 并注入 `forward.Engine`；此时把
  `nat.Release` 注册为 conntrack 的 `OnDelete`，GC、容量淘汰、删除与关闭都会
  释放 SNAT 端口并归零统计。`nat.enabled: false`（默认）时即使写了规则也不会
  分配端口或改写报文，行为与 P66 之前一致。
- `nat.mode`：`endpoint-dependent`（默认）按内部源/端口 + 外部目的/端口区分
  SNAT 映射；`endpoint-independent` 复用同一内部映射到不同外部目的。
- `nat.port_min`/`port_max`：TCP/UDP 与 ICMPv4 echo 的 SNAT 端口/identifier
  都从该范围分配；先试内部首选端口，冲突时按内部 tuple 的确定哈希探测，范围
  耗尽时丢包 `nat_exhausted` 并计入 `nat.PortExhausted`/`SNATFailures`。
- `nat.snat[]`：命中“出接口 + 源前缀”的第一条规则；`to` 留空时用该出接口
  在 `ifaces[].addrs` 中的首个 IPv4 地址（没有则 `nat_exhausted`）。
- `nat.dnat[]`：仅对 `enabled: true` 且协议匹配的入站包生效，`iface` 必须等于
  入接口；`hairpin: true` 时允许内部客户端从其它接口访问已发布地址（仍由
  `snat[]` 决定回程源地址）。`proto` 省略时按 `tcp`（配置归一化后入库）。
  DNAT 在路由查找前决定目的地址，因此路由表需指向内部目标所在接口/网段。
- `nat` 只处理 IPv4；IPv6 报文继续按原地址透传与分片重组，不做 NAT66。

数据面顺序与丢弃原因：

1. 新流先校验 TCP 状态机（`tcp_loose: false` 时无 SYN 的 ACK/SYN-ACK 直接
   丢弃，不建表、不分配端口，原因 `ct_invalid`）；TTL<=1 记 `ttl`，同样不建表
   不分配。
2. 已有流按两个方向 key 命中后更新状态/计数并重写 NAT；新流按“DNAT → 路由
   查找 → SNAT → 建表”顺序处理。SNAT 失败原因 `nat_exhausted`；表满淘汰最旧
   表项，无法淘汰时原因 `ct_limit`；重写失败原因 `malformed`。
3. 成功转发的包由 `forward.drop` 既有记账统计；`-stats-json` 的
   `conntrack`/`nat` 段现在反映真实表与分配器（不再是结构性零值）。
4. 非法 NAT 配置（如 `nat.mode: magic`、非法 `snat[].source`/`to`、
   `dnat[].proto`/`dest`/`to`）在打开任何 TUN 设备前以退出码 1、`stage=nat`
   失败，不写 `iface.open`。

示例见 `examples/fwdstack.yaml` 的 `conntrack:`/`nat:` 节；验证配置仍只需
`fwdstack -config examples/fwdstack.yaml -check-config`。运行时可再加
`-stats-json` 观察 `conntrack`/`nat` 计数。

## 15. P68 补充：`port_map`（-L/-R）已接入数据面

> 追加节：接续 §14，不改既有 §1–§14。§1/§7/§14 中“`port_map` 仍未接通”
> 描述的是 P67 及之前的状态；P68 起 `internal/portmap` 不再是 stub，CLI
> 数据面会把启用且方向为 `L` 的映射接入转发路径，方向 `R` 在库级通过
> 可选 `RemoteTransport` 可用，但 CLI 构建没有 nexus 传输，启用时会在打开
> 设备前明确失败。

字段与校验规则（§4.8）不变：`id` 非空且唯一；`direction` 为 `L`/`R`；
`proto` 仅支持 `tcp`（留空归一化为 `tcp`）；`bind` 为 `addr:port` 且端口
非 0；同一 `direction` + `bind` 不重复；`target` 为 `host:port` 且端口
`1..65535`；`idle_timeout`/`max_conns` 非负。`enabled: false` 的条目也会被
CLI 校验配置形状，但不会监听、不会发布，也不要求 `R` 的传输依赖。

启动顺序与失败边界：

- `portMapSpecsFromConfig` 在打开任何 TUN 设备前校验全部条目并转换为
  `portmap.Spec`；非法条目以退出码 1、`stage=portmap` 失败，stderr 带字段名，
  不产生 `iface.open`。
- 存在启用的 `direction: R` 时同样在打开设备前以 `stage=portmap` 失败：
  `portmap: remote (-R) mappings require a nexus RemoteTransport, which is not
  available in this build`。只含禁用 `R` 的配置可正常启动。
- 存在启用的 `L` 时，CLI 按 `tcp.*` 构造原生 `tcpterm/native` 栈
  （`max_conns`、`recv_buffer`、`send_buffer`、`idle_timeout`、
  `shutdown_grace`、`max_conns_per_listener`、`conn_rate`、`conn_burst` 及
  `Trace`），并创建共享 `hostpath.Table`；两者通过 `forward.Dependencies`
  注入引擎。原生栈 sink 指向 `engine.Send`，每个启用的 `L` 映射在 `Apply`
  后把 `bind` 注册到 `hostpath`，使目的为该 listener 的 TCP 报文经
  `Inject` 进入 TCP 终结栈。
- 映射在 `forward.Engine.Run` 之前完成 `Apply`。监听失败（例如端口占用）或
  `Publish` 失败同样以 `stage=portmap` 失败；`stop` 路径会关闭设备，再依次
  关闭 portmap manager、转发引擎与原生 TCP 栈，最后关闭 conntrack。

运行时语义：

- 每个连接的 `accept → dial → 双向 relay` 使用真实 host 网络 dial target
  （10s 超时）；relay 使用 32 KiB 池化 buffer，传播 TCP 半关闭（FIN）并支持
  对端继续读/写另一方向。`idle_timeout: 0` 使用默认 **5 分钟** 空闲超时；
  空闲超时触发后关闭两侧并计入 portmap `Errors`。
- `max_conns > 0` 按映射并发计数；超限连接被立即关闭并计入 `Rejected`，
  不发起 target dial。
- 库级 `Manager.Apply` 声明式 reconcile：同 `direction` + `bind` 的
  target/参数更新原地生效（不打断已有连接）；`bind` 改变时先建立新
  listener 再关闭旧 listener；禁用/删除会停止监听并 `Unpublish`。发布最多
  尝试 3 次（重试间隔 10ms，遵守调用方 context），失败后 listener 回滚并
  写入 `Status.LastError`。
- `Close(ctx)` 停止 accept、关闭 listener 并 `Unpublish`，在 `ctx` 截止前
  等待活跃连接排空；超时强制关闭并计一次错误、返回 context 错误；重复
  `Close` 返回 `nil`，`Close` 后 `Apply` 返回 `portmap.ErrClosed`。
- 观测：库级 `Manager.Status()`/`Manager.Stats()` 提供
  `Accepts`/`Dialed`/`Active`/`Bytes`/`Errors`/`Rejected` 与每个映射的
  `Listening`/`Active`/`LastError`；CLI `-stats-json` 的 `tcpterm` 段来自
  原生 TCP 栈（握手、注入/出站、丢包、重传、限流、空闲关闭等），portmap
  自身计数目前不在该 JSON 中。启用 trace 时原生栈会写既有 `tcp.*` 事件。

示例：`examples/fwdstack.yaml` 的 `local-web`（`L`，`enabled: true`）现在会
真实监听并经 native TCP 栈转发到 `10.0.0.2:80`；`reverse-ssh` 保持
`enabled: false`，因此示例配置可直接在无 nexus 的 CLI 构建中启动。最小映射：

```yaml
port_map:
  - id: local-web
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 5m
    max_conns: 128
    enabled: true
```

与既有 NAT44 的边界：本地 TCP 终结判定先于 conntrack/NAT，命中的映射流不会
进入 conntrack 表；`-R` 的 nexus 认证/ACL 仍由远端传输实现，本仓库没有该
适配器。详见 [DESIGN.md](DESIGN.md) 附录 J 与
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §20。

## 16. P69 补充：常驻指标端点 `metrics:`

> 追加节：接续 §15，不改既有 §1–§15。§7/§13 记录的“没有常驻指标端点、
> `-stats-json` 只在退出时输出一次”是 P69 之前的状态；P69 起启用 `metrics:`
> 可在数据面运行期间通过 HTTP 实时采样。`-stats-json` 的语义、输出位置与
> JSON 形状完全不变（§13）。

`examples/fwdstack.yaml` 已加入默认关闭的顶层节：

```yaml
metrics:
  enabled: false
  listen: 127.0.0.1:9100
```

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `metrics.enabled` | bool | `false` | 为 `true` 时数据面启动期间绑定 `metrics.listen` 并提供只读 HTTP 端点；为 `false` 时不监听端口、不新增 goroutine，启动/停止行与 P68 逐字节一致 |
| `metrics.listen` | string | `127.0.0.1:9100` | `host:port` 监听地址；加载时去除首尾空白，省略或空串落为默认值。默认仅回环，避免把计数器暴露到公网；需要跨主机抓取时显式写网卡地址并配合防火墙 |

校验与失败边界：

- `metrics.listen` 在加载/`-check-config` 阶段按 `host:port` 校验：端口必须是
  `1..65535` 的十进制整数，host 不含空白且不超过 253 字节，地址含 NUL 会被
  拒绝；错误信息以 `metrics.listen:` 开头，例如
  `metrics.listen: invalid port "0" (want 1..65535)`。
- 配置启用但端口已在运行期被占用/无权限绑定时，守护进程在安装路由和打开任何
  TUN 设备**之前**以退出码 1 失败：stderr 为
  `fwdstack: listen metrics <addr>: ...`，trace 记
  `dataplane.start.error(stage="metrics")`、`dataplane.stop(reason="startup_error")`，
  不产生 `iface.open`/`metrics.start`/`metrics.stop`。
- 成功绑定时启动行在 `trace=` 与 `forwarding=` 之间追加
  `metrics=<实际监听地址>`（`metrics.enabled: false` 时没有该字段）；trace 写
  `metrics.start(addr=..., endpoints="/metrics,/debug/fwdstats")`，停止时先关闭
  监听并写 `metrics.stop(addr=...)`。正常关闭不产生 `metrics.serve.error`。

HTTP 端点（仅 `GET` 与 `HEAD`）：

| 方法与路径 | 响应 | Content-Type | 固定契约 |
|---|---|---|---|
| `GET /debug/fwdstats` | 一行紧凑 JSON + `\n` | `application/json` | 与 `-stats-json` 的 `stats.Report` 同形（键名/类型/空对象 `{}`/reason 为 `null` 或对象均相同）；每次请求对同一 `stats.Collector` 取新快照，可反复轮询；`HEAD` 返回相同头与 `Content-Length` 但无 body |
| `GET /metrics` | Prometheus 文本（0.0.4）+ `\n` | `text/plain; version=0.0.4; charset=utf-8` | 所有样本来自同一快照；固定 metric 顺序：全局 → 接口（按数字 id 升序）→ 队列（按 id 升序，reason 按字典序）→ conntrack → NAT → tcpterm；每个 family 都有配对的 `# HELP`/`# TYPE` |
| 其他方法访问上述路径 | `405 method not allowed` | `text/plain` | 响应带 `Allow: GET, HEAD` |
| 任意未知路径（含 `/metrics/extra`） | `404 page not found` | `text/plain` | 不做前缀/目录匹配 |

两个端点都带 `Cache-Control: no-store` 与 `X-Content-Type-Options: nosniff`，
不设置 CORS、认证或 TLS；需要远程访问时请放在受信任管理网或反向代理后。
端点没有写操作，抓取不会修改计数器、队列、conntrack/NAT 或 trace。

`/metrics` 的指标族（前缀 `fwdstack_`，标签值按 Prometheus 规则转义）：

- 全局/运行时长：`fwdstack_uptime_seconds`（gauge，秒）、
  `fwdstack_packets_total`、`fwdstack_bytes_total`、`fwdstack_drops_total`、
  `fwdstack_ecn_marks_total`（counter）。
- 每接口（`{iface="<十进制 id>"}`）：`fwdstack_iface_packets_total`、
  `fwdstack_iface_bytes_total`、`fwdstack_iface_drops_total`、
  `fwdstack_iface_ecn_marks_total`。
- 每队列（`{iface="<id>"}`）：`fwdstack_queue_packets_total`、
  `fwdstack_queue_bytes_total`、`fwdstack_queue_drops_total`、
  `fwdstack_queue_ecn_marks_total`、`fwdstack_queue_backlog_packets`、
  `fwdstack_queue_backlog_bytes`（gauge，负值钳 0）、
  `fwdstack_queue_delay_p50_seconds`/`fwdstack_queue_delay_p99_seconds`
  （gauge，**秒**）、`fwdstack_queue_drops_by_reason_total{iface="<id>",reason="<key>"}`
  （counter，仅对非空 `reason` 表输出样本）。
- conntrack：`fwdstack_conntrack_entries`/`fwdstack_conntrack_max_entries`（gauge）、
  `fwdstack_conntrack_inserts_total`、`fwdstack_conntrack_evictions_total`、
  `fwdstack_conntrack_gc_deleted_total`、`fwdstack_conntrack_lookup_hit_total`、
  `fwdstack_conntrack_lookup_miss_total`、`fwdstack_conntrack_invalid_total`、
  `fwdstack_conntrack_create_failed_total`。
- NAT44：`fwdstack_nat_snat_allocs_total`、`fwdstack_nat_snat_failures_total`、
  `fwdstack_nat_dnat_allocs_total`、`fwdstack_nat_dnat_failures_total`、
  `fwdstack_nat_port_exhausted_total`、`fwdstack_nat_rewrites_total`。
- TCP 终结：`fwdstack_tcpterm_conns`（gauge）以及
  `fwdstack_tcpterm_{accepted,dialed,injected,inject_drops,outbound,handshake_err,retransmits,recovered,dropped,rate_limited,idle_timeouts,resets,graceful_closed}_total`。

注意 `/debug/fwdstats` 是稳定 JSON 契约（延迟单位毫秒），`/metrics` 的延迟与
运行时长单位是秒并按 6 位小数输出；两者数值同源但类型/单位不可混用。空快照
仍输出完整 `HELP`/`TYPE` 与全局零值 gauge（接口/队列/原因样本数为 0）。
本阶段没有新增 `fwdstack stats` 子命令，也没有改变 `-stats-json` 的退出时
单次输出；运行中请直接抓取上述 HTTP 端点。

## 17. P70 补充：`port_map` 的 SIGHUP 运行时重载

> 追加节：接续 §16，不改既有 §1–§16。P70 不新增配置字段，也不改变
> `port_map` 条目格式/默认值；只是让 CLI 在收到重载信号时重新读取 `-config`
> 指向的同一文件，并对其中的 `port_map` 做声明式 reconcile。

- 触发方式：Unix/Android 为 `SIGHUP`（Windows 无重载信号，只能重启）。只有
  通过 CLI `-config FILE` 启动且 `daemonOptions.ConfigPath` 非空的进程处理
  该信号；库级直接调用 `runDataplane` 且未提供配置路径时，`SIGHUP` 不是
  重载请求。
- 重载流程：收到 `SIGHUP` 后重新调用 `config.Load(path)`（严格解析、未知字段/
  多文档/校验失败均拒绝），再比较除 `port_map` 外的全部字段；若接口、路由、
  `conntrack`、`nat`、`tcp`、`queues`、`icmp`、`log_level`、`trace`/`trace_path`
  等任一不可变字段发生变化，拒绝重载并保留当前配置。校验通过后用既有
  `portMapSpecsFromConfig` 形状校验并调用 `portmap.Manager.Apply`：
  新增/删除/禁用映射、同 `direction`+`bind` 的 target/参数原地更新（不重建
  listener）、换 bind 先建新后关旧；`hostpath.Table` 只增删实际在监听的本地
  (`L`) bind，远程/未监听条目不注册。
- 成功反馈：stdout 追加一行
  `fwdstack: configuration reloaded (port_map=N)`（N 为当前配置 `port_map` 条目
  总数，含禁用项）；trace 写 `config.reload(path=..., port_map=N)`，不产生新的
  `dataplane.start`/`dataplane.stop` 或启动行。既有 `port_map` 映射在重载期间
  已有连接不中断。
- 失败反馈：配置解析/校验失败、修改不可变字段、非法 `port_map`、启用
  `direction: R`（本构建仍无 nexus `RemoteTransport`）或 `Apply` 失败时，stderr
  输出 `fwdstack: config reload: ...`，trace 写
  `config.reload.error(path=..., error=...)`，进程继续运行且不退出；不再接受
  该次文件中的变更（`Apply` 部分失败时以管理器实际状态同步 hostpath，错误
  保留原配置的 `port_map` 记录）。
- 启动边界：`portmap.Manager` 仅在启动时存在启用的 `L` 映射才会创建。若启动
  时没有任何启用的 `L` 映射，重载无法添加“第一个”本地映射（native TCP 栈与
  `hostpath.Table` 已一次性注入 `forward.Engine`），此类重载会以
  `config reload: local port mappings were not enabled at startup; restart to add
  the first -L mapping` 失败；启动时已有至少一个启用的 `L` 后，可在运行中新增/
  删除/禁用/重绑其他 `L` 映射，也可先全部禁用再重新启用。
- 限制不变：只允许 `port_map` 热更新；`direction: R` 仍需未来 nexus 适配器，
  `portmap.Status`/`Stats` 仍未进入 `-stats-json` 或指标端点；不新增配置字段、
  CLI flag 或依赖。重载先 `fwdstack -config <file> -check-config` 是推荐的运维前
  置检查。

## 18. P71 补充：NAT 省略 `iface` 通配与 `-check-config` 运行前预检

> 追加节：不改写 §4.4/§4.7/§4.8 与 §1–§17 的历史描述，本节记录 P71 的
> 实际语义和预检边界。

### 18.1 NAT 的 `iface` 省略语义

- `nat.snat[].iface` / `nat.dnat[].iface` 留空表示**任意接口**（`nat.AnyInterface`），
  不再落到接口索引 0。显式写出的接口名仍须在 `ifaces` 中存在；否则启动前
  `natConfigFromConfig` 返回带字段路径的错误。
- 同时存在具体接口规则与通配规则时，具体接口规则优先，组内按声明顺序匹配。
  SNAT 按出接口匹配，DNAT 按入接口匹配；`hairpin: true` 对具体接口 DNAT 规则
  的既有语义不变。
- 新增校验：DNAT `dest`/`to` 端口必须为 `1..65535`；DNAT `dest`/`to` 与显式
  SNAT `to` 不得为 `0.0.0.0`；SNAT `to` 留空继续表示使用出接口 IPv4 地址。

### 18.2 `-check-config` 现在执行运行前预检

`-check-config` 在 `config.Load` 的字段校验之后调用 `preflightConfig`，不打开
设备也不产生监听，复用运行时同一套逻辑报告所有问题（退出码 1，stderr 以
`fwdstack: runtime preflight failed:` 开头）：

- `port_map[]` 形状与重复检测（v4-mapped 地址先 `Unmap`，因此
  `10.0.0.1:8080` 与 `[::ffff:10.0.0.1]:8080` 视为重复）；启用
  `direction: R` 在本 CLI 构建因无 nexus `RemoteTransport` 被拒绝，禁用 `R`
  不报错。
- `queues[]` 与 `ifaces[].queue` 回退使用真实注册的 `fifo`/`shaper`/`fair`/
  `prio` 工厂构造校验，未知 `raw` 键、越界阈值、`shaper`/`fair`/`prio` 缺
  `rate` 等均提前失败，并一次聚合多个队列错误。
- `kind: tuncake` 在配置层仍是已知名字，但本构建运行时未注册该工厂，
  `-check-config` 会明确以 `unknown kind: "tuncake"` 拒绝；默认启动路径仍在
  打开设备前以 `stage=queue` 失败。

示例：

```sh
fwdstack -config bad-portmap.yaml -check-config
# fwdstack: runtime preflight failed:
#   - port_map[0] (reverse): enabled direction R requires a nexus RemoteTransport, which is not available in this build
```

库级 `config.Parse`/`Validate` 仍不拒绝启用 `R` 或 `tuncake`（供嵌入方注入
`RemoteTransport`/工厂），队列 `raw` 语义仍由工厂负责；`-print-config` 与默认
启动路径的输出/阶段边界不变。`port_map[].idle_timeout: 0` 仍采用 portmap
固定默认 5 分钟，不继承 `tcp.idle_timeout`（与 §4.8 旧描述不一致，见
P70 验收记录，后续单独收口）。

## 19. P72 补充：`port_map` 统计与映射状态进入观测面

> 追加节：不改写 §1–§18 的历史描述；`port_map` 字段、校验与 CLI 边界仍以
> §4.8/§15 为准，本节记录 P72 新增的只读观测投影。

### 19.1 `-stats-json` 与 `/debug/fwdstats`

`stats.Report` 新增两个顶层键，既有键与类型不变：

```json
"portmap": {
  "accepts": 0, "dialed": 0, "active": 0,
  "bytes": 0, "errors": 0, "rejected": 0
},
"portmap_mappings": [
  {
    "id": "web", "direction": "L", "proto": "tcp",
    "bind": "10.0.0.1:8080", "target": "10.0.0.2:80",
    "enabled": true, "listening": true, "active": 0, "last_error": ""
  }
]
```

- `portmap` 来自 manager 的聚合计数器：`accepts`（接受入站连接）、`dialed`
  （向 target 发起出站连接）、`active`（当前活跃连接数）、`bytes`（双向
  relay 字节）、`errors`（dial/relay/accept 等错误）、`rejected`
  （`max_conns` 或关闭后拒绝）。
- `portmap_mappings` 来自 `Status()`：按 `id` 升序，**始终是数组**（没有映射
  时编码为 `[]`，不是 `null`）；`direction` 是 `L`/`R`，`proto` 是归一化后
  的小写协议名，`bind` 是 `host:port`，`target` 保持配置字符串；`listening`
  与 `active` 反映请求时刻的运行状态，`last_error` 是该映射最近一次失败
  文本（成功后清空）。`idle_timeout`/`max_conns` 等静态配置参数不进入该投影。
- 未启用 `port_map` 时 `portmap` 为零值、`portmap_mappings` 为 `[]`；仅有
  `enabled: false` 条目的配置仍会创建 manager 并在数组中显示非监听状态。
- 停止阶段先关闭 portmap manager，再输出 `-stats-json`；因此退出时映射仍
  保留在 `portmap_mappings` 中，但 `listening` 已为 `false`，累计计数保留。
  运行中通过 `/debug/fwdstats` 抓取时看到的是实时 `listening` 值。

### 19.2 `/metrics` 新增指标族

在既有 tcpterm family 之后追加（`/metrics` 的 family 顺序因此为 全局→接口→
队列→conntrack→NAT→tcpterm→portmap）：

- 聚合：`fwdstack_portmap_accepts_total`、`fwdstack_portmap_dialed_total`、
  `fwdstack_portmap_bytes_total`、`fwdstack_portmap_errors_total`、
  `fwdstack_portmap_rejected_total`（counter）与
  `fwdstack_portmap_active`（gauge，负值钳 0）。
- 逐映射（按 `id` 升序；标签值按 Prometheus 规则转义）：
  `fwdstack_portmap_mapping_listening{id,direction,proto,bind}`（gauge，1/0）、
  `fwdstack_portmap_mapping_active{id,direction,proto,bind}`（gauge，负值钳 0）
  与 `fwdstack_portmap_mapping_info{id,direction,proto,bind,target,enabled}`
  （info gauge，恒为 1）。
- `last_error` 只出现在 JSON 投影，不进入 Prometheus 标签；错误计数通过
  `fwdstack_portmap_errors_total` 告警，具体文本用 `/debug/fwdstats` 查看。
- 这些指标只在抓取时从同一快照读取，不写 trace、不改变端口映射状态，也不进入
  `forward.Engine.Ingest`/relay 逐包路径。

## 19. P73 补充：`fwdstack stats` 只读查询子命令

> 追加节：接续 §16–§18。P73 不新增配置字段、不改变 `metrics:` 语义与默认值，
> 只是给运行中的常驻观测端点提供 CLI 客户端。

```sh
fwdstack stats -url <base-url> [-prometheus] [-timeout <duration>]
fwdstack stats -config <file> [-prometheus] [-timeout <duration>]
```

- 目标选择：`-url` 与 `-config` 必须且只能提供一个，否则退出 2 并在 stderr
  输出 `fwdstack stats: ...`。`-url` 必须是 `http`/`https` 绝对 URL，含 host，
  不允许 userinfo、query 或 fragment；路径必须是空、`/` 或与所选端点一致的路径
  （尾部 `/` 可接受），否则退出 2。`-prometheus` 选择 `/metrics`，省略时选择
  `/debug/fwdstats`。
- 配置推导：`-config <file>` 使用 `config.Load`（严格解析、未知字段/多文档/
  校验错误均退出 1）；`metrics.enabled` 为 false 时以退出码 1 失败并在 stderr
  提示 `metrics endpoint is disabled (set metrics.enabled: true)`。启用时从
  `metrics.listen` 构造 `http://host:port`：空 host、`0.0.0.0` 映射为
  `127.0.0.1`，`::` 映射为 `::1`，IPv6 使用方括号形式。
- 请求与输出：发送一次 `GET`，`Accept` 为 `application/json`（JSON 模式）或
  `text/plain; version=0.0.4; charset=utf-8`（Prometheus 模式），`-timeout`
  默认 `5s` 且必须 `> 0`（否则退出 2）。只有 HTTP 200 才把响应体逐字节复制到
  stdout 并退出 0；响应体是否带换行由服务端决定（端点本身输出一行并带 `\n`）。
- 错误模型：连接失败/超时/读取失败、配置加载失败、disabled 配置以及任意非
  200 响应退出 1，stdout 为空；非 200 的 stderr 为
  `fwdstack: stats request <target>: HTTP <code>: <body>`（body 最多 512 字节，
  换行折成空格），连接失败为 `fwdstack: stats request <target>: <err>`。
- 边界：命令只是客户端，不启动/停止进程、不写 trace、不修改任何计数器或配置
  文件；不加认证/TLS，不新增依赖，不进入数据面热路径。既有 `-config` 模式、
  `-check-config`/`-print-config`、`-stats-json` 与普通异常位置参数的退出码
  行为不变（只有首个参数精确为 `stats` 才进入子命令）。

## 20. P73 补充：`port_map[].target` 的 `unix:` 目标

> 追加节：接续 §15–§19，不改既有配置字段、默认值或 §1–§19 的历史结论。
> 本轮只扩展既有 `port_map[].target` 的可接受形状。

`target` 现在接受 `host:port` 或 `unix:/absolute/path`：

```yaml
port_map:
  - id: local-unix-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:/run/fwdstack/app.sock
    idle_timeout: 5m
    max_conns: 128
    enabled: true
```

解析与校验规则（由 `internal/porttarget` 统一实现，`config.Load`、
`-check-config`、`portMapSpecsFromConfig` 与 `SIGHUP` 重载一致）：

- 先去除 `target` 首尾空白；空值报 `must not be empty`。
- `unix:` 前缀大小写不敏感（`unix:`、`UNIX:` 均可），配置归一化只 trim，
  不改变前缀大小写。前缀后的路径必须非空、以 `/` 开头（相对路径拒绝），
  不得包含 NUL 或任何 Unicode 控制字符，UTF-8/字节长度最多 107 字节
  （Linux `sun_path` 含结尾 NUL 共 108 字节）。`@name`/NUL 抽象命名空间
  不受支持；路径内部空格允许，首尾空格会被 trim。
  `unix:` 后的路径按字面传给 `unix` dial，若写成额外斜杠（如
  `unix:///run/...`）则由操作系统按普通绝对路径解析。
- 错误前缀仍为 `port_map[i].target`，例如
  `port_map[0].target: unix socket path "relative.sock" must be absolute (start with /)`、
  `port_map[0].target: unix socket path must not be empty`、
  `port_map[0].target: unix socket path is 108 bytes (max 107)`；多个条目错误
  仍按既有 `ValidationError` 聚合列出。
- `host:port` 仍被接受，host 非空、不含空白/控制字符且 ≤253 字节，端口十进制
  整数且在 1..65535；统一后的错误文本形如 `port "0" must be 1..65535`、
  `host must not be empty`、`host "bad host" contains whitespace`。
- 校验只检查形状，不检查 socket 文件是否存在、权限或是否正在监听；这些在
  每个映射连接拨号时（10s 超时，network `unix`）才暴露。
- `direction: R` 的形状校验同样接受 unix target；CLI 启用 `R` 仍因无 nexus
  `RemoteTransport` 在打开设备前失败，库级注入 `RemoteTransport` 时拨号路径
  同样使用 `unix` network。`enabled: false` 条目只校验形状、不拨号。

## 19. P74 补充：`log_level` 运行时诊断与 trace 降级提示

> 追加节：不改写 §2/§4 与 §1–§18 的字段/默认值/校验描述。P74 起
> `log_level` 不再只是校验/回显字段，而是 CLI 诊断 logger 的实际阈值；配置
> 结构、默认值 `info`、大小写不敏感与 `warning -> warn` 归一化保持不变。

阈值与输出：

| `log_level` | 通过 logger 的诊断级别 | 默认运行时的 stderr |
|---|---|---|
| `debug` | debug/info/warn/error | 启动各阶段 debug 记录 + 告警/错误 |
| `info`（默认） | info/warn/error | 正常启动/停止为空；仅告警/错误 |
| `warn` | warn/error | 同 info（CLI 当前不写 info 诊断） |
| `error` | error | 仅 error 诊断；warn 被抑制 |

- 诊断行格式固定为 `fwdstack: <level>: <message>`（CR/LF 转义为 `\n`），
  写入 stderr；`log_level: debug` 可看到 `dataplane: starting ...`、
  `dataplane: routes installed count=N`、`queues ready`、`interfaces attached`、
  `portmap: applied mappings=N`、`metrics: listening addr=...`、
  `dataplane: signal=...`、`dataplane: stopping reason=...` 等控制面记录。
- stdout 的 `data plane started/stopped`、`configuration reloaded` 与既有致命
  错误 `fwdstack: ...` 不经过 logger 过滤，格式与退出码契约不变；默认 `info`
  下正常运行的 stderr 仍为空。
- trace 持久化降级（启动探针失败或运行期 1 秒健康检查发现写失败）输出
  `fwdstack: warn: trace persistence degraded: <error>; events are kept in memory`；
  启动行在 `trace=<path>` 后追加 `trace_degraded=true`（正常/内存模式 `"-"`
  不追加）。`log_level: error` 只抑制 stderr 告警，不隐藏启动行标记。
- 仍然只允许 `port_map` 热重载；修改 `log_level` 需要重启进程（SIGHUP 会以
  “only port_map may be changed at runtime” 拒绝）。示例：

```yaml
log_level: debug   # 排障时打开；生产默认 info
```

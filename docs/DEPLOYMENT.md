# 部署与运行指南

> 状态：与当前 P8（0.7.0）对齐；P40 补 IPv6 三平台状态与部署边界（§2.1），
> P44 补 CLI 数据面生命周期（trace/路由/TUN/信号关闭），P46 把 IPv4 协议
> 矩阵、三层与转发契约扩到 linux/darwin/android/windows 四 target，P51 把
> `forward.Engine` 基础 IPv4/IPv6 转发、接口读循环、UDP mux/ICMP 与
> `hostpath`/`stats`/`clock` 接入 CLI 数据面；P52 补齐 IPv6 分片重组并接入
> `forward.Engine` 入站路径，P53 把配置 `queues[]`/`ifaces[].queue` 自动挂载
> 为 FIFO 出口队列（§3.24），P54 增加 token-bucket 整形 `shaper` 队列并让
> 出口 owner 按 `NextDeadline` 定时唤醒（§3.26）；P55 固定 `shaper` 经
> `forward.Engine.Run` 虚拟时钟 deadline/超桶丢弃/关闭排空与 CLI 真实整形
> 转发延迟契约（§3.28），并固定 flow-fair DRR 出口整形队列 `fair`、`FlowHash`
> 标注与 CLI 挂载（§3.29）；P56 补齐 `fair` 配置 → 注册表 →
> `forward.Engine.Run` 虚拟时钟 DRR/deadline/丢弃/关闭排空与 CLI 真实 DRR
> 转发契约（§3.30），并新增 4 项 fair 基准（`benchmarks.md` §48）；P56 并行
> 落地多 band 严格优先级整形队列 `prio` 与 DSCP/ECN 标注/CLI 挂载（§3.31）；
> P57 补齐 `prio` 配置 → 注册表 → `forward.Engine.Run` 虚拟时钟严格优先级/
> deadline/丢弃/关闭排空与 CLI 真实严格优先级转发契约（§3.32），并新增 4 项
> prio 基准（`benchmarks.md` §49）；P58 为 `fair` 增加可选 `ecn_threshold`/
> `flow_ecn_threshold` 阈值 ECN 标记、跨包/CLI 校验与文档（§3.33）。
> fwdstack 目前是**库形态 + 配置检查工具 + 基础转发数据面 +
> 发布归档**；配置加载、校验、版本元数据、tar.gz 打包、真实 TUN 三路径验收、
> 性能门禁和混沌演练已落地，conntrack/NAT44/端口映射等完整网关能力尚未落地。本文区分“现在
> 可以做的验证/嵌入/发布”和“转发管线完成后的目标部署形态”，避免把规划当成
> 已实现能力。文档总索引见 [README.md](README.md)。

## 1. 当前可运行形态

| 形态 | 是否可用 | 说明 |
|---|---|---|
| `go build ./...` / `go test ./...` | 可用 | 推荐的自检方式 |
| `fwdstack -config <file> -check-config` | 可用 | 严格解析 YAML、合并默认值、一次性报告全部校验错误 |
| `fwdstack -config <file> -print-config` | 可用 | 打印应用默认值后的有效配置 |
| `fwdstack -version` | 可用 | 输出版本、commit 和构建时间 |
| `fwdstack -config <file> [-run-for 5s]` | 可用（基础转发） | 初始化 trace、安装路由、自动挂载配置的 FIFO/`shaper`/`fair`/`prio` 出口队列、打开 TUN、装配 `forward.Engine`（IPv4/IPv6 路由转发、UDP mux、ICMP、统计），等待信号或到期后优雅关闭 |
| `scripts/release.sh` | 可用 | 构建 Linux tar.gz、SHA-256、解包 smoke test |
| `fwdstack-demo` + 真实 TUN | 可用 | ICMP echo、UDP echo、TCP 代理三路径验收 |
| 嵌入式 TCP 终结（`internal/tcpterm/native`） | 可用 | 需要调用方完成 TUN 收发和 `Inject` |
| 完整 IP 转发 / NAT / 端口映射 | 部分 | `forward.Engine` 已实现基础 IPv4/IPv6 路由转发与本地 UDP/ICMP；`conntrack`、`nat`、`portmap` 仍是 stub |
| 配置文件启动基础转发 daemon | 是（基础） | 生命周期 + 路由转发 + 配置 FIFO/`shaper`/`fair`/`prio` 出口队列自动挂载已接通；NAT44/portmap 尚未接入 |

因此，当前“部署”主要是：

1. 在 Linux 上准备 TUN 和 Go 工具链；
2. 运行构建、测试、基准和发布打包；
3. 用 `-check-config` 在部署前校验配置，用 `-print-config` 生成有效配置；
4. 用 `fwdstack-demo` 和 `scripts/e2e-product.sh` 做真实 TUN 三路径验收；
5. 如果要在应用里使用 TCP 终结，按
   [TCP-FORWARDING.md](TCP-FORWARDING.md) 嵌入 `native` 引擎；
6. 需要完整 NAT/端口映射能力时，等待 `conntrack`/`nat`/`portmap` 落地后再按第 6 节扩展部署；当前按第 6 节只能运行基础路由转发。

配置格式与校验规则见 [CONFIG.md](CONFIG.md)，发布流程见
[RELEASE.md](RELEASE.md)，端到端验收见 [E2E.md](E2E.md)。

## 2. 环境要求

| 项 | 要求 |
|---|---|
| OS | Linux / Windows（Wintun）/ Android（VpnService fd）；平台矩阵见 [PLATFORMS.md](PLATFORMS.md) |
| 架构 | Linux amd64/arm64、Windows amd64、Android arm64；Go 支持的其它架构可构建但无 TUN 后端 |
| Go | 1.22+（`go.mod` 声明 `go 1.22`） |
| TUN | 存在 `/dev/net/tun`，内核启用 `CONFIG_TUN` |
| 权限 | 打开/配置 TUN 需要 root 或 `CAP_NET_ADMIN` |
| 网络工具 | 建议安装 `iproute2`（`ip` 命令）用于配置地址和路由 |

检查命令：

```sh
uname -a
go version
ls -l /dev/net/tun
id
```

如果 `/dev/net/tun` 不存在：

```sh
sudo modprobe tun
ls -l /dev/net/tun
```

容器中运行时，需要把 `/dev/net/tun` 映射进去，并显式授予 `NET_ADMIN`；
只加 `--cap-add NET_ADMIN` 但设备不存在仍然无法打开。

### 2.1 IPv6 平台状态与部署边界

IPv6 数据面的契约状态与“目标 OS 原生执行”是两件事，部署前按平台区分
（逐用例矩阵与复验见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.9–§3.15；
P46 起 IPv4 侧同样覆盖 linux/darwin/android/windows 四 target，Windows/Android
仍是在 Linux 上模拟执行的 PASS(SIM)，真实 Wintun / VpnService 需目标设备验收）：

| 平台 | IPv6 协议矩阵（19 用例） | 原生执行 | 部署含义 |
|---|---|---|---|
| Linux | **PASS** 19/19 | **PASS** | 可在本机部署 IPv6 透传；TUN 后端与数据面算子在本机原生执行 |
| Windows | **PASS(SIM)** 19/19 | **NATIVE-ONLY** | 需要同架构 `wintun.dll` 与管理员权限；上线前按 [xplat-smoke.md](xplat-smoke.md) §3.4 完成 WIN-06 真机验收 |
| Android | **PASS(SIM)** 19/19 | **NATIVE-ONLY** | 只能以库形式嵌入：把 `VpnService.establish()` 的 fd 交给 `tunio.FromVpnService`，网络重建用 `ReplaceFD`；需真机验收 fd 生命周期 |
| macOS | **PASS(SIM)** 19/19 | **NATIVE-ONLY** | 仓库未实现 darwin TUN/NetworkExtension；当前只验证构建与纯 Go 数据面契约，不能部署原生 TUN |

复验命令（Linux 本机；19 用例 × 4 target = 76 条叶子）：

```sh
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
./scripts/smoke-xplat.sh
```

部署边界：

- `PASS(SIM)` 表示在 Linux 上用模拟 target 验证纯 Go 数据面、校验和与
  buffer/headroom 语义，不等同于目标 OS 原生收发。
- IPv6 当前只做透传与分片重组，不做 NAT66/NAT64；P52 的 IPv6 分片重组
  已接入 `forward.Engine`，真实网卡吞吐与 NAT/conntrack 仍不在矩阵范围内。
- Linux 以外平台的上线判定必须包含目标机原生验收，不能只引用交叉编译结果。

## 3. 构建与自检

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

gofmt -l .
go build ./...
go vet ./...
go test ./...

# 部署前校验配置（不需要 TUN/root）
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config

# 查看版本元数据；源码构建显示 0.7.0-dev (commit none, built unknown)
go run ./cmd/fwdstack -version
```

构建发布归档并做解包验证：

```sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
```

发布流程、元数据字段和安装步骤见 [RELEASE.md](RELEASE.md)。

真实 TUN 三路径验收（需要 root）：

```sh
sudo ./scripts/e2e-product.sh
```

覆盖 ICMP echo、UDP echo 和 TCP 代理；断言与基线格式见 [E2E.md](E2E.md)。

只验证 TCP 终结层：

```sh
go test ./internal/tcpterm/native/ -count=1
go test -race ./internal/tcpterm/native/ -count=1
```

运行基准（不会由 `go test ./...` 自动触发）：

```sh
go test ./bench/ -run '^$' -bench . -benchmem
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem
```

方法与基线数字见 [benchmarks.md](benchmarks.md)。

## 4. 准备 TUN（当前可手工验证）

让 `tunio.Open` 创建并接管 TUN：

```go
dev, err := tunio.Open(tunio.Config{
	Name:    "tun0",
	MTU:     1500,
	VnetHdr: true, // 需要内核支持；tunio 会处理 virtio-net header
})
if err != nil {
	return err
}
defer dev.Close()
```

也可以先手工创建接口，再由程序接管：

```sh
sudo ip tuntap add dev tun0 mode tun
sudo ip addr add 10.0.0.1/24 dev tun0
sudo ip link set tun0 up
ip addr show tun0
```

注意：

- `tunio.Open` 只负责 TUN 设备和 MTU；地址、路由和转发开关需要外部配置。
- Windows 使用 `tunio.Open`（Wintun），需要同架构 `wintun.dll`；Android 不能
  直接 `Open`，必须把 `VpnService.establish()` 返回的 fd 交给
  `tunio.FromVpnService`。安装、结构体字段和平台差异见
  [PLATFORMS.md](PLATFORMS.md)。
- `tunio.FromFD` 用于接管已有 TUN fd（Linux 测试与 Android VpnService）；
  Android 网络重建时用 `tunio.VpnDevice.ReplaceFD` 换 fd，不要重建整个栈。
- 当前 `BatchSize()` 固定返回 1，MVP 没有多队列 TUN。
- Linux 上 `VnetHdr: true` 时，`tunio.Read` 会剥掉 virtio-net header，`Write`
  会补回；上层始终看到完整 IP 包。Windows/Android 后端是 packet-oriented，
  `VnetHdr: true` 会返回明确错误。

手工验证 TUN 收发的最小 Go 程序只需调用 `Open`、`Read`、`Write` 和
`Close`；完整接口定义见 `internal/tunio/tunio.go`。

## 5. 嵌入式运行：TCP 终结

当前唯一已经实现的数据面服务是 native TCP 终结。调用方需要：

1. 打开 TUN（或其它能提供完整 IP 包的链路）；
2. `native.New` 创建引擎；
3. `SetSink` 把引擎出站包写到链路；
4. 把入站 TCP 包封装成 `pkt.Buffer` 后调用 `Inject`；
5. 用 `Listen`/`Accept`（被动）或 `Dial`（主动）使用连接。

包所有权和 `Inject`/`SetSink` 的细节见
[TCP-FORWARDING.md](TCP-FORWARDING.md) 与
[TCP-TERM.md](TCP-TERM.md)。注意：

- `Inject` 只接受完整、未分片的 IP/TCP 包；分片必须先经
  `internal/ip` 重组。
- 非本机 TCP 流不应注入 native 引擎；完整转发路径尚未实现。
- `SetSink` 必须在任何 `Inject`/`Dial` 之前设置，否则出站包会得到
  `ErrNoSink`。

## 6. 目标 daemon 部署形态（NAT/端口映射尚未接入）

> 本节描述完整网关形态。当前二进制已经能加载并校验配置、初始化 trace、
> 安装路由、自动挂载配置的 FIFO/`shaper`/`fair`/`prio` 出口队列、打开 TUN、装配 `forward.Engine`
> 按路由转发 IPv4/IPv6 包、处理本地 UDP/ICMP 并优雅关闭，但尚未接入
> conntrack/NAT44/portmap；不要把本节 unit 当作完整 NAT 网关或用于生产流量。

### 6.1 拓扑

```
        应用/容器/手机内应用
                 │ 默认路由或策略路由
                 ▼
          ┌──────────────┐
          │  TUN (tun0)  │
          └──────┬───────┘
                 │ read/write 完整 IP 包
                 ▼
        ┌──────────────────────┐
        │ fwdstack             │
        │  ip → conntrack      │
        │     → NAT44 → route  │
        │     → egress queue   │
        └──────────┬───────────┘
                   │
                   ▼
             TUN/物理网络/nexus 隧道
```

### 6.2 启动顺序（目标）

1. 读取并校验配置；未知队列类型、非法 NAT 地址、端口范围错误应直接失败。
2. 创建/接管所有 TUN，设置 MTU。
3. 配置接口地址、路由和转发开关（可由 daemon 或外部脚本完成）。
4. 启动 conntrack GC、forward worker、出口队列和 trace 刷盘。
5. 应用 `-L/-R` 端口映射，并把需要发布的映射注册到 nexus。
6. 收到 `SIGINT`/`SIGTERM` 后停止接入、等待优雅关闭，超时后强制 RST。

### 6.3 systemd 草案（CLI 落地后）

```ini
[Unit]
Description=fwdstack user-space forwarding stack
After=network-pre.target
Wants=network-pre.target

[Service]
Type=simple
WorkingDirectory=/var/lib/fwdstack
StateDirectory=fwdstack
ExecStart=/usr/local/bin/fwdstack --config /etc/fwdstack/config.yaml
Restart=on-failure
RestartSec=2s
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

`--config` 与 YAML 文件现在可以被 CLI 校验并启动基础转发数据面，但该 unit
仍不提供 NAT44/端口映射；完整网关能力需要等待 `conntrack`/`nat`/`portmap`
落地。部署前可先执行：

```sh
fwdstack -config /etc/fwdstack/config.yaml -check-config
```

`StateDirectory` 为 trace 等运行数据提供可写目录；配置模型见
[CONFIG.md](CONFIG.md) 和 [TCP-FORWARDING.md](TCP-FORWARDING.md)。

## 7. 可观测性

### 7.1 trace

当前 trace 已接入 IP/路由/ICMP/UDP/native TCP 等已实现路径：

```go
tr, err := trace.New(trace.Config{Path: "./out/trace.ndjson"})
if err != nil {
	return err
}
defer tr.Close()
```

`config.Config` 对应字段为 `Trace bool` 和 `TracePath string`；默认
`./out/trace.ndjson`，`-` 表示只保留内存 ring。磁盘满或目录不可写时，
`trace.New` 会降级为内存 ring 并发出 `trace.degraded`，不会阻止进程启动；
运行期可用 `Tracer.CheckStorage` 主动探测并接入告警。查询示例：

```sh
jq 'select(.event | startswith("tcp."))' out/*.ndjson
```

事件清单见 [TRACE.md](TRACE.md)。

### 7.2 native TCP 指标

`eng.Stats()` 返回连接数、握手、注入/出站、重传、恢复、限流、空闲超时、RST
和优雅关闭计数。字段含义与运维建议见 [TCP-TERM.md](TCP-TERM.md) 第 8 节。

### 7.3 基准

```sh
GOMAXPROCS=1 taskset -c 19 \
  go test ./bench/ -run '^$' -bench BenchmarkTCPThroughput \
  -benchmem -benchtime=2s -count=7
```

基准使用假时钟和内存 sink，不覆盖真实 TUN/系统调用/网卡，不能作为生产容量
承诺。完整方法见 [benchmarks.md](benchmarks.md)。真实 TUN 路径用
`scripts/e2e-product.sh` 验证，见 [E2E.md](E2E.md)。

## 8. 已知阻塞与上线检查

上线前至少确认：

- [x] `cmd/fwdstack` 能严格解析并校验配置，支持 `-check-config`/`-print-config`。
- [x] `fwdstack -version` 输出可注入的版本、commit 和构建时间。
- [x] `scripts/release.sh` 能生成 tar.gz、SHA-256 并解包运行 smoke test。
- [x] 有真实 TUN 端到端测试，覆盖 ICMP echo、UDP echo 和 TCP 代理。
- [x] 节点断连、网络抖动、磁盘满的确定性混沌演练可在 CI 运行。
- [x] trace 路径可写；启动探针或运行期写失败时降级为内存 ring 并告警。
- [x] `cmd/fwdstack` 能启动数据面生命周期、处理信号并优雅关闭（trace/路由/TUN）。
- [x] `forward.Engine.Ingest/Run`、接口读循环、出口通道、本地 UDP/ICMP 与 `hostpath`/`stats`/`clock` 已接入。
- [x] CLI 按 `queues[]`/`ifaces[].queue` 自动挂载 FIFO/`shaper`/`fair`/`prio` 出口队列（启动前校验运行时 kind 与整形/DRR/严格优先级/`ecn_threshold`/`flow_ecn_threshold` 参数、关闭/失败回收、`queue.attach` trace）。
- [ ] conntrack、NAT44、portmap 运行时实现。
- [x] IPv4/IPv6 分片重组与 IPv4 校验和回归测试已覆盖。
- [ ] 出口 MTU/ICMP 错误路径与真实网卡承载经过压测。
- [ ] 连接数/内存上限、限流、空闲超时和优雅关闭经过压测。
- [x] 明确 IPv6 仅透传与分片重组、不做 NAT66/NAT64 的产品限制。

故障现象与排查步骤见 [FAQ.md](FAQ.md)。混沌演练、降级动作和 staging 故障注入
步骤见 [CHAOS.md](CHAOS.md)，发布签收见 [GA-CHECKLIST.md](GA-CHECKLIST.md)。

## 9. P59 补充：`shaper` 阈值 ECN 参数

P59 起部署配置中的 `kind: shaper` 队列可在 `raw` 中追加可选
`ecn_threshold`（整数 `0..limit`，默认 0 关闭），用于在共享令牌足够且成功
出队前按队列包数阈值把 ECT(0)/ECT(1) 标为 CE 并计入 `ECNMarks`；FIFO 顺序、
token bucket 限速、`NextDeadline`、丢弃原因与关闭回收不变，`shaper` 仍不做
AQM 丢弃。启动前会校验该参数：负数、非整数或超过 `limit` 时在打开 TUN 设备前
以退出码 1、`stage=queue` 失败，不写 `iface.open`/`queue.attach` 并刷新
`trace.stop`。配置示例与字段说明见 [CONFIG.md](CONFIG.md) §8，契约测试见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P59 续记。

## 10. P60 补充：三类队列 AQM 早丢弃参数

P60 起部署配置中的 `kind: shaper`/`kind: prio` 队列可在 `raw` 中追加可选
`drop_threshold`，`kind: fair` 可追加共享 `drop_threshold` 与既有 flow 的
`flow_drop_threshold`，均为整数 `0..limit`，默认 0 关闭。达到阈值时新包以
`queue.ResultAQMDropped` 被消费回收并记 `aqm_drop`，`forward` 对应记录一次
全局/接口 drop 与 `forward.drop(reason="aqm")`；硬上限/超桶与阈值等于 `limit`
的旧丢弃原因、FIFO/DRR/严格优先级、`NextDeadline`、ECN 标记和关闭排空不变。
CLI 启动前校验这些参数，非法值（负数、非整数、空值或超 `limit`）在打开 TUN
设备前以退出码 1、`stage=queue` 失败，不写 `iface.open`/`queue.attach`，并
刷新 `trace.stop`。配置示例与字段说明见 [CONFIG.md](CONFIG.md) §9，契约测试
见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P60 续记。

## 11. P61 补充：`fifo` 阈值 ECN/AQM 参数

P61 起部署配置中的 `kind: fifo` 队列可在 `raw` 中追加可选
`ecn_threshold` 与 `drop_threshold`（整数 `0..limit`，默认 0 关闭）。成功
出队且排队包数达标时按 `ecn_threshold` 把 ECT(0)/ECT(1) 标为 CE 并计入
`ECNMarks`；`Enqueue` 在硬上限检查后按 `drop_threshold` 提前丢弃新包并返回
`queue.ResultAQMDropped`，`forward` 对应记录一次全局/接口 drop 与
`forward.drop(reason="aqm")`。默认 0 保持 FIFO 立即转发、满队列丢新与关闭
回收语义，`Close` 排空不标记；阈值等于 `limit` 仍保留 `queue_full`。启动前
校验 raw 字段：未知/重复/空键、负数、非整数、空值或超 `limit` 在打开 TUN
设备前以退出码 1、`stage=queue` 失败，不写 `iface.open`/`queue.attach` 并
刷新 `trace.stop`。配置示例与字段说明见 [CONFIG.md](CONFIG.md) §10，契约
测试见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P61 续记。

## 12. P63 补充：整形队列 AQM 采样间隔

P63 起部署配置中的 `kind: shaper`/`prio`/`fair` 队列可在 `raw` 中追加可选
`drop_interval`（整数 `1..65535`，默认 1），`fair` 还可追加 per-flow 的
`flow_drop_interval`（同样范围与默认值）。对应阈值命中后按候选计数做确定性
采样：每第 1、1+N、1+2N... 个候选被丢弃并记 `aqm_drop`，其余入队并可在出队
时按 `ecn_threshold` 标 CE。默认 1 保持 P60 的“命中即丢”行为，因此不配置
该字段时运维行为与升级前一致。

启动前校验 raw 字段：未知/重复/空键、`0`、负数、`>65535`、非整数或空值在
打开 TUN 设备前以退出码 1、`stage=queue` 失败，不写 `iface.open`/
`queue.attach` 并刷新 `trace.stop`。合法挂载仍写既有
`queue.attach(kind=…,limit=…)` 与启动行 `queues=N`。采样不影响令牌桶、DRR/
严格优先级调度与 `NextDeadline` 定时事件，因此既有时延预算不变。配置示例与
字段说明见 [CONFIG.md](CONFIG.md) §12，契约测试见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §15。

## 13. P66 部署补充：`-stats-json` 与写失败告警

P66 起可在启动数据面时追加 `-stats-json`，在进程停止前向 stdout 输出一行
运行时统计快照：

```sh
fwdstack -config /etc/fwdstack/fwdstack.yaml -run-for 300s -stats-json \
  >/var/log/fwdstack/run.out 2>/var/log/fwdstack/run.err
```

- stdout 变为三行：启动行、一行 JSON、停止行；诊断仍只在 stderr。日志采集器
  若按行解析，需要把第二行按 JSON 处理（键名见
  [api-contract.md](api-contract.md) §16）。
- 该标志与 `-check-config`/`-print-config` 互斥，组合时退出 2 且不读配置；
  发布脚本做配置校验时应去掉它。
- 快照里的 `global.drops` 现在能区分 `queue_full`（拥塞）与
  `write_error`（设备写失败或短写）。若 `write_error` 持续增长，应优先检查
  TUN 后端、MTU 与链路状态，而不是调大队列。
- `queues.<id>.reason` 在从未丢弃时为 `null`；把它当对象遍历前需判空。
- 批量写只在 `BatchSize()>1` 的后端生效；当前 Linux/Wintun/Android 均为 1，
  因此升级本身不改变每包一次 `Write` 的部署行为，也不会改变时延预算。

## 14. P67 部署补充：启用 conntrack/NAT44 与容量/排障

> 追加节：接续 §13，不改既有 §1–§13。§6 描述的“NAT/端口映射尚未接入”是
> 之前的状态；P67 起 `conntrack:`/`nat:` 配置会真实生效，`port_map` 仍未接入。

启用 SNAT/DNAT 的最小配置片段（完整示例见 `examples/fwdstack.yaml`）：

```yaml
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    addrs: [203.0.113.1/24]
    forward: true
routes:
  - {dst: 10.0.0.0/24, iface: tun0}
  - {dst: 0.0.0.0/0, iface: tun1}
conntrack:
  max_entries: 65536
  gc_interval: 1s
  tcp_loose: true
  established_timeout: 120h
nat:
  enabled: true
  mode: endpoint-dependent
  port_min: 1024
  port_max: 65535
  snat:
    - {iface: tun1, source: 10.0.0.0/24, to: 203.0.113.1}
  dnat:
    - {iface: tun1, proto: tcp, dest: 203.0.113.1:8080, to: 10.0.0.2:80, enabled: true}
```

部署检查：

- 启动前先 `fwdstack -config <file> -check-config`；NAT 配置非法（mode/source/
  to/proto/dest）时守护进程在打开任何 TUN 前以退出码 1、`stage=nat` 失败，
  不会留下半开的设备或端口映射。
- 端口范围按并发映射数规划：每个 TCP/UDP 新流与每个 ICMPv4 echo 流占用
  `port_min..port_max` 的一个端口；范围耗尽时新流被丢并记 `nat_exhausted`，
  观察 `-stats-json` 的 `nat.port_exhausted`/`snat_failures`。端口释放依赖
  conntrack 表项的 GC/淘汰/关闭；UDP 默认 30s 空闲过期，TCP established 默认
  120h（`established_timeout`），不要为了省端口把它设得过短。
- 内存按 `conntrack.max_entries` 规划；表满会淘汰最旧表项（`evictions` 增长），
  被淘汰表项的 NAT 端口同步释放。`buckets` 为分片数（向上取 2 的幂，上限
  4096），高并发场景建议按 CPU/连接量调整。
- 新流第一包 TTL<=1 或无路由时不会建表/占端口（`ttl`/`no_route`）。开启
  `-stats-json` 可在停止时核对 `conntrack.inserts`、`lookup_hit`、`entries`
  （正常停止后为 0）、`nat.snat_allocs`、`rewrites`。
- DNAT 在路由查找前生效，所以被发布到内部的 `to` 地址必须能由路由表命中
  （通常指向内网接口或直连网段）。内网主机访问发布地址需要 `nat.hairpin: true`，
  且仍需有匹配的 `snat[]` 规则决定回程源。
- NAT 只处理 IPv4；IPv6 继续透传/分片重组，不做 NAT66。`port_map`（`-L/-R`）
  仍未接入，不要用它承载生产映射。

## 15. P68 部署补充：启用 `-L` 端口映射与 `-R` 边界

> 追加节：接续 §14，不改既有 §1–§14。§14 末尾“`port_map`（`-L/-R`）仍未
> 接入”描述的是 P67 状态；P68 起启用的 `direction: L` 会真实监听并经原生
> TCP 栈转发，启用的 `direction: R` 在无 nexus 传输的 CLI 构建中会在打开
> 设备前失败。

最小本地映射片段（完整示例见 `examples/fwdstack.yaml`）：

```yaml
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
tcp:
  max_conns: 1024
  recv_buffer: 1MiB
  send_buffer: 1MiB
  idle_timeout: 10m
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

部署检查：

- 先运行 `fwdstack -config <file> -check-config`。`port_map` 条目的 `id`
  唯一非空、`direction` 为 `L`/`R`、`proto` 仅 `tcp`、`bind` 非 0 且同方向不
  重复、`target` 为 `host:port` 且端口 `1..65535`、`idle_timeout`/`max_conns`
  非负；配置形状非法时在打开任何 TUN 前退出 1、`stage=portmap` 且不写
  `iface.open`（直接调用库入口绕过校验时也会在 `portMapSpecsFromConfig`
  再检查一次）。
- 当前 CLI 没有 nexus `RemoteTransport`。启用任何 `direction: R` 条目会在
  打开设备前以退出码 1、`stage=portmap` 失败，stderr 提示需要
  `RemoteTransport`；不需要的 `R` 条目保留 `enabled: false` 即不影响启动
  （`examples/fwdstack.yaml` 的 `reverse-ssh` 即禁用）。
- 监听失败（端口已被占用）或 `Publish` 失败同样以 `stage=portmap` 退出
  1；此时已打开的设备、引擎与 TCP 栈会由停止路径关闭，不会留下半开监听。
  `-L` 的监听地址是 `bind` 精确的本地 TCP 地址，`hostpath` 按该地址匹配
  入站 TCP；请只绑定 VPN 地址或回环地址，确需 `0.0.0.0` 时自行用主机防火墙
  限制来源并配置 `max_conns`/`tcp.max_conns`/`tcp.conn_rate` 等上限。
- 内存规划同时考虑原生 TCP 栈（约 `tcp.max_conns × (recv_buffer+send_buffer)`
  的上界，按实际读写增长）与每个映射的 `port_map[].max_conns`；超限连接立即
  关闭并计入 `rejected`，不会 dial `target`。target 连接超时 10s；空闲超过
  `idle_timeout`（缺省/0 为 5 分钟）会关闭两侧。TCP 栈自身的 `tcp.idle_timeout`
  是另一层超时。
- 本地终结优先于 conntrack/NAT：目的为 `bind` 的 TCP 报文进入 native TCP
  栈，不会创建 conntrack 表项或占用 NAT 端口；普通转发流仍按 P67 的
  conntrack/NAT 管线运行。
- `stop` 顺序为关闭设备 → `portMgr.Close`（最多 5s 排空，超时强制关闭活跃
  连接）→ `engine.Close` → `tcpStack.Close` → `ct.Close`。有长连接时停止可能
  接近该排空上限；生产环境应结合 `idle_timeout` 与信号管理规划。
- 观测：`-stats-json` 的 `tcpterm` 段来自真实原生栈（握手、注入/出站、
  `dropped`、`handshake_err`、`rate_limited`、重传/恢复、空闲超时等）；
  `port_map` 自身的 `Status`/`Stats` 目前只在 Go API，不在 JSON 中。启用
  `trace: true` 可看到既有 `tcp.*` 事件（`tcp.listen`、`tcp.conn.open` 等）。

仍未支持：CLI `-R` 与 nexus ACL、`unix:` target/UDP 映射、配置热重载与运行中
映射状态端点。不要用当前构建承载未鉴权的公网 `-R` 映射。

## 16. P69 部署补充：启用常驻运行时观测端点

默认配置不监听任何端口。需要在运行中采样计数器时，在配置顶层加入：

```yaml
metrics:
  enabled: true
  listen: 127.0.0.1:9100
```

部署检查与运维要点：

- 默认 `127.0.0.1:9100` 只对本机可见；`metrics.listen` 接受 `host:port`
  （端口 `1..65535`）。端点没有认证/TLS 且为只读（仅 `GET`/`HEAD`），如需
  远程抓取请只绑管理网地址或经反向代理，并限制防火墙，不要直接暴露公网。
- 启动前先 `fwdstack -config <file> -check-config`；非法 `metrics.listen`
  （缺端口、端口 0/越界、host 含空白或 NUL）会聚合报告为
  `metrics.listen: ...`。运行期端口被占用时进程在打开 TUN 前以退出码 1、
  `stage=metrics` 失败，stderr 为 `fwdstack: listen metrics <addr>: ...`，
  trace 有 `dataplane.start.error(stage="metrics")`。
- 启用后启动行含 `metrics=<实际地址>`（位于 `trace=` 与 `forwarding=` 之间），
  trace 写 `metrics.start`/`metrics.stop`；关闭（默认）时启动/停止行与之前完全
  一致，不创建监听和 HTTP goroutine。
- 监控抓取示例（Prometheus）：

```yaml
scrape_configs:
  - job_name: fwdstack
    static_configs:
      - targets: ["127.0.0.1:9100"]
```

  裸 curl 冒烟：

```sh
fwdstack -config /etc/fwdstack/fwdstack.yaml -run-for 30s
curl -fsS http://127.0.0.1:9100/debug/fwdstats
curl -fsS http://127.0.0.1:9100/metrics | grep '^fwdstack_'
```

  `/debug/fwdstats` 与 `-stats-json` 同形（延迟/运行时长毫秒）；
  `/metrics` 为 Prometheus 0.0.4 文本（延迟/运行时长秒）。抓取仅读取快照，
  不会修改转发、队列或 trace。
- 优雅停止时监听在设备关闭前先关闭，停止后请求会被拒绝；`-run-for` 到期、
  SIGINT/SIGTERM 与启动失败路径都遵循同一清理顺序。`metrics.enabled: false`
  时不占用任何端口。
- 与既有观测手段并用：`-stats-json` 仍是退出时向 stdout 输出一行 JSON，适合
  一次性诊断/脚本；常驻端点用于运行中采样。本阶段不提供 `fwdstack stats`
  子命令，`log_level` 落地与磁盘满/背压降级仍待后续轮次。

## 17. P70 部署补充：用 `SIGHUP` 在线更新 `-L` 端口映射

P70 起 CLI 支持在进程运行中重载 `port_map:`，无需重启 fwdstack。启动时仍使用
`fwdstack -config /etc/fwdstack/fwdstack.yaml`；在同一路径修改文件后发送
`SIGHUP`（Unix/Android 有效，Windows 无重载信号）：

```sh
fwdstack -config /etc/fwdstack/fwdstack.yaml -check-config
kill -HUP "$(pidof fwdstack)"
# stdout 应出现：fwdstack: configuration reloaded (port_map=N)
```

systemd 单元可追加：

```ini
ExecReload=/bin/kill -HUP $MAINPID
```

操作要点与边界：

- 只能修改 `port_map:`；接口、路由、`conntrack`、`nat`、`tcp`、`queues`、
  `icmp`、`log_level`、`trace` 等任何字段变化都会被拒绝并保留当前配置，需
  重启。建议每次发送 `SIGHUP` 前先跑 `-check-config`。
- 重载失败不会退出进程或关闭现有映射：stderr 输出
  `fwdstack: config reload: ...`，trace 写 `config.reload.error`；修复配置后
  再发一次 `SIGHUP` 即可。成功时 stdout 追加
  `fwdstack: configuration reloaded (port_map=N)`，trace 写 `config.reload`。
- 启动时至少需要一个启用的 `direction: L` 映射，才会构造 native TCP 栈与
  `portmap.Manager`；若启动时没有启用的 `L`，运行中添加“第一个”本地映射会以
  `restart to add the first -L mapping` 失败，需要重启。启动时已有启用的 `L`
  后，可在线新增/删除/禁用/重绑其他 `L` 映射；改 target 或参数但保持
  `direction`+`bind` 不变时已有连接不中断。
- 启用 `direction: R` 仍因本构建无 nexus `RemoteTransport` 被拒绝（与启动边界
  一致）；`-stats-json` 字段、启动/停止行（除成功重载的追加行外）与退出码契约
  不变，`portmap` 自身 `Status`/`Stats` 仍未进入 JSON 或指标端点。
- 观测与验收：用 `trace: true` 时可查 `config.reload(path, port_map)` 与
  `config.reload.error(path, error)`，前者成功、后者失败；重载/失败都不写
  `dataplane.stop`，SIGTERM/SIGINT 仍按既有顺序关闭设备、映射、引擎与栈。

## 18. P71 部署补充：NAT 任意接口规则与 `-check-config` 门禁

> 追加节：不改写 §1–§17。P71 修复 P69/P70 验收的 P1：省略可选 NAT `iface`
> 静默只匹配接口索引 0。

- **NAT 接口规则**：`nat.snat[].iface` / `nat.dnat[].iface` 省略表示所有
  接口（`nat.AnyInterface`）。多出口/多入口拓扑若只想让 NAT 作用在 `wan`，
  请显式写 `iface: wan`；省略时会在所有接口生效。具体接口规则优先于通配
  规则（组内按声明顺序）。显式写出的接口名必须存在于 `ifaces`，否则启动前
  报字段路径错误。
- **预检门禁**：`fwdstack -config <file> -check-config` 现在在字段校验后做
  运行前预检：启用 `direction: R`（本构建无 nexus `RemoteTransport`）、
  `queues[]`/`ifaces[].queue` 的 `raw` 语义错误（未知键、越界阈值、缺 `rate`）、
  `kind: tuncake`（本构建未注册）、NAT 0 端口/未指定地址、v4-mapped 等价重复
  `port_map` bind 都会退出 1，stderr 以 `fwdstack: runtime preflight failed:`
  列出全部问题且 stdout 为空。CI/部署脚本可以继续把退出码 0 作为本 CLI 构建
  可装配队列与端口映射的前置条件。
- **不受影响**：禁用 `R`/禁用 `port_map` 条目、普通 `L` 映射、`-stats-json`
  投影、默认启动路径的阶段错误（`stage=queue`/`stage=portmap`/`stage=nat`）与
  数据面 trace 事件名不变；`port_map[].idle_timeout: 0` 仍取固定 5 分钟，不
  继承 `tcp.idle_timeout`。NAT 规则仍只在启动时构建，修改后需重启。

## 19. P72 部署补充：用 portmap 观测字段排障

P72 把 `port_map` 的运行时状态接入 P69 的观测面，部署脚本无需额外端点：

- 运行中抓取 `GET /debug/fwdstats`，检查 `portmap_mappings[]`：`enabled=true`
  的 `L` 映射应出现 `listening=true`；若 `last_error` 非空，常见原因是对端
  不可达、dial 失败、`max_conns` 拒绝或发布/监听失败。`portmap.active` 与
  每映射 `active` 反映当前活跃连接数；`accepts`/`dialed`/`bytes`/`errors`/
  `rejected` 累计计数适合做容量和错误率趋势。
- Prometheus 抓取无需改动路径与认证边界，只需在 dashboard/alert 中使用新增
  family：`fwdstack_portmap_errors_total`（错误增长）、
  `fwdstack_portmap_rejected_total`（`max_conns` 或停止期间拒绝）、
  `fwdstack_portmap_mapping_listening{id,direction,proto,bind}`（预期监听的
  映射是否掉线）以及 `fwdstack_portmap_active` / `bytes_total`。
- 启动前后观察点：启动成功后应看到启用映射 `listening=1`；进程退出后的
  `-stats-json` 中映射仍保留但 `listening=false`（停止阶段先关闭 manager），
  累计计数保留，可据此区分“启动失败未监听”和“正常停止”。
- 启动/停止日志行、`-stats-json` 既有字段、trace 事件和 `-check-config`
  行为均未改变；`metrics:` 仍无认证/TLS，远程抓取继续放在管理网或反向代理后。

## 19. P73 部署补充：用 `fwdstack stats` 查询常驻统计端点

daemon 启用 `metrics.enabled: true` 后，除用 curl 直接访问 `/debug/fwdstats`
与 `/metrics` 外，同一台主机上的运维脚本可以直接用随包命令查询：

```sh
fwdstack stats -config /etc/fwdstack/fwdstack.yaml            # 实时 JSON
fwdstack stats -config /etc/fwdstack/fwdstack.yaml -prometheus # Prometheus 文本
fwdstack stats -url http://127.0.0.1:9100 -timeout 2s
```

- `-config` 必须指向运行中的同一份配置（通过 `config.Load` 校验）；若
  `metrics.enabled` 为 false 会以退出 1 明确失败，不会静默连接失败。地址从
  `metrics.listen` 推导：空 host/`0.0.0.0` 访问 `127.0.0.1`，`::` 访问
  `::1`；若监听在非回环/自定义管理地址，请直接用 `-url` 指定可达地址。
- `-url` 与 `-config` 二选一；`-url` 可指向 `http://` 或 `https://`（例如经
  反向代理加 TLS 时），路径必须为空、`/` 或选定的端点路径；`-prometheus`
  切换 `/metrics`。默认超时 5s，可用 `-timeout` 调整。
- 成功仅当 HTTP 200：响应体逐字节输出到 stdout，可直接 `| jq` 或送入监控；
  退出码 0。配置/连接/超时/非 200/读失败退出 1，stdout 为空，错误在 stderr；
  用法错误退出 2。命令不写 trace、不修改 daemon 状态或计数器。
- 安全边界不变：常驻端点本身仍未内置认证/TLS，默认只绑回环；跨主机或经代理
  访问时由部署方限制管理网/反向代理，`fwdstack stats -url` 只是普通 HTTP
  客户端，不会绕过这些限制。`log_level` 落地与磁盘背压策略仍需后续轮次。

## 20. P73 部署补充：将 `port_map` target 指向 Unix socket

当本机服务只暴露 Unix domain socket（或希望避免经 TCP loopback 暴露端口）时，
可把映射的 `target` 写成 `unix:/absolute/path`：

```yaml
port_map:
  - id: local-app-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:/run/fwdstack/app.sock
    idle_timeout: 5m
    max_conns: 128
    enabled: true
```

部署注意：

- 路径必须绝对、非空、无 NUL/控制字符且不超过 107 字节；相对路径与 `@` 抽象
  socket 不被接受。`fwdstack -config <file> -check-config` 与启动预检只验证
  形状，不会检查 socket 文件是否存在或可连接；请在启动顺序上确保目标服务先
  创建 socket，或用 systemd `After=`/`Requires=` 管理依赖。
- 在容器/沙箱/独立 mount namespace 中部署时，socket 路径必须在 daemon 的同一
  文件系统命名空间内可见（同一挂载点或共享 hostPath/volume），且运行 daemon
  的用户对 socket 文件有连接权限（通常取决于目录 traverse 权限与 socket 的
  owner/group/mode）。只对映射目标 socket 目录授予必要权限，不要放宽整个
  `/run` 或 `/var/run`。
- 目标服务重启后若创建新 socket（inode 变化），新连接会自动按路径重新拨号，
  无需重启 fwdstack；若目标服务更换监听路径，可先编辑配置并
  `-check-config`，再对运行中 daemon 发 `SIGHUP`（仅 `port_map` 可热更新），
  或用 `fwdstack -config <file>` 重启。启动时没有任何启用的 `L` 映射时，重载
  仍不能新增首个本地映射。
- 故障表现：每次入站连接拨号超时为 10s；socket 不存在、权限不足或目标拒绝
  连接时关闭入站连接并计入 portmap `Errors`/`LastError`（Go API），不阻止
  daemon 其他映射/转发继续运行，也不写 trace。监控时请结合目标服务日志与
  `max_conns`/`idle_timeout` 检查；portmap 自身状态进入 JSON/指标端点仍由
  后续统计集成负责。
- 既有边界不变：`direction: R` 仍需 nexus `RemoteTransport`（本构建 CLI 启用
  会在打开设备前失败），nexus 服务名与 UDP 映射仍未支持；不要用当前构建承载
  未鉴权的公网 `-R` 映射。

## 19. P74 部署补充：`log_level` 诊断阈值与 trace 持久化降级告警

> 追加节：不改写 §1–§18 的部署步骤与配置结构。P74 起部署时可按排障需要调整
> 既有 `log_level`，并留意 trace 降级告警。

- `log_level: info`（默认）保持正常启动/停止时 stderr 为空；排查启动/重载/
  队列/端口映射问题时临时改 `log_level: debug` 可看到 `fwdstack: debug: ...`
  阶段记录（启动摘要、路由/队列/接口/portmap 数量、metrics 监听地址、信号、
  停止原因）。生产若接入告警采集可用 `warn` 或 `error` 降低 stderr 噪声，
  但 `error` 会抑制 trace 降级告警（启动行 `trace_degraded=true` 仍保留）。
- `trace: true` 且 `trace_path` 不可写时进程会降级为内存 ring 继续转发：stderr
  出现 `fwdstack: warn: trace persistence degraded: <error>; events are kept in
  memory`，启动行在 `trace=<path>` 后追加 `trace_degraded=true`；退出码仍为 0。
  systemd/容器日志采集应保留 stderr，并告警该关键字或标记，及时修复目录权限/
  磁盘空间。`trace_path: "-"` 是显式内存模式，不告警也不标记。
- 运行中 trace 目录消失/磁盘满时，daemon 每秒健康检查会在首次失败时告警一次并
  停止检查，转发不中断、关机仍退出 0；修复后需重启恢复落盘。`log_level` 与
  `trace`/`trace_path` 仍不可 SIGHUP 热重载（仅 `port_map` 可重载），修改需重启。
- 不新增配置字段或 CLI flag，也不改变既有 stdout 启动/停止行（健康时）与
  `-stats-json` 输出位置。

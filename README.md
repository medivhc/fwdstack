# fwdstack

fwdstack 是一个面向 Linux TUN、Windows Wintun 与 Android VpnService 的 Go 用户态
L3/L4 网络栈。它把 IP 解析/校验、IPv4/IPv6 分片重组、路由、ICMP/UDP 本地处理、TCP
终结，以及规划中的 conntrack/NAT44/端口映射拆成可独立测试的内部包，目标是
在单个进程内完成手机 VPN、边缘网关或容器网络的数据面。

> **当前状态（2026-12-19，阶段 8，0.7.0）**
>
> IP、路由、ICMP、UDP、TUN 和 native TCP 终结等数据面算子已经有实现和测试；
> 配置加载、默认值、聚合校验和 CLI 配置检查已经可用；P6 补齐了版本元数据、
> tar.gz 发布归档、SHA-256 校验和真实 TUN 三路径验收；P7 增加节点断连、
> 网络抖动、磁盘满的确定性混沌演练、降级决策、告警接入点和 GA 发布检查清单；
> P8 增加 1/16/128/1024 条规则与 1–20 worker 的转发决策基准，把
> `route.Lookup` 的规模衰减固化为可回归指标；P20 将 `route.Lookup` 改为
> 不可变快照上的最长前缀索引，1024 条规则下单 worker 从 8.6 µs 降到约
> 104 ns；W-40/P15 增加 Windows Wintun、Android VpnService fd、跨平台冒烟和
> 三平台安装文档；P37 把路由索引改成 32/128 位网络序整数键并按前缀长度分桶，
> 1024 条规则下纯 Lookup 降到 25/36 ns（IPv4/IPv6）；P38 补齐 UDP
> deliver-read/egress 的 IPv4/IPv6 吞吐与时延基准；P39 以同机配对复测确认
> 无稳定 >10% 回归，并补零长度、最大 IPv4 payload 与空缓冲边界测试；P40
> 把网关可达性预计算进路由索引，带网关转发 IPv4/IPv6 分别快 13.6%/23.0%；
> P46 把 IPv4 协议矩阵、三层与 UDP/TCP 转发契约扩到
> linux/darwin/android/windows 四 target，并补 Windows 产物身份与契约编译
> 冒烟；P48 落地有界 FIFO 出口队列与类型注册表（满队列丢新、关闭排空并
> 归还缓冲池），为后续转发总装提供可插拔队列实现；P49 补配置 `queues[]` →
> FIFO 注册表跨包契约与 FIFO 队列 3 项基准，并把 P48 并行合并重复的 FIFO
> 小节编号校正为 §3.18；P49 另落地 `hostpath`/`stats`/`clock` 运行时基础组件
> 并补包级契约（§3.20）；P51 固定配置 → `conntrack`/`nat`、配置 → TCP
> 终结/portmap 适配器与 `forward` 总装/FIFO/`stats` 快照 3 条跨包契约，补记
> P50 `hostpath` 基准并新增 3 项包级基准（§3.21 与 `benchmarks.md` §39）；
> P51 落地 `forward.Engine` 与 CLI UDP 数据面；P52 实现 IPv6 分片重组并接入
> `forward.Engine` 的本地/转发路径（§3.23），去除 Fragment 头、保持不可分片
> 扩展头链并重算载荷长度，同时覆盖乱序、重叠、资源上限与超时；P53 为 P52
> 的 IPv6 分片重组补配置/路由 → `forward` 的 IPv6 乱序分片转发与本地 UDP、
> IPv4 分片转发/重叠拒绝及 `hostpath`+native 本地 TCP 终结跨包契约（§3.25），
> 并新增 IPv6 分片重组与 IPv4/IPv6 两片转发 3 项基准（`benchmarks.md` §43）；
> P54 新增 token-bucket 出口整形队列 `shaper` 与出口 deadline 定时唤醒
> （§3.26），并补齐本机 TCP 完整流、未分片 IPv6 本地/错误边界与 CLI IPv6
> 数据面契约（§3.27），新增 IPv6 `SendUDP`、挂载 FIFO 入站与本地 ICMP echo
> 3 项基准（`benchmarks.md` §45）；P55 补齐 `shaper` 经 `forward.Engine.Run`
> 虚拟时钟 deadline/超桶丢弃/关闭排空与 CLI `runDataplane` 真实整形转发延迟
> 契约（§3.28）及 shaper 入出队、阻塞出队与 `NextDeadline` 3 项基准
> （`benchmarks.md` §47）；P55 并行落地 flow-fair DRR 出口整形队列 `fair`、
> 5 元组 `FlowHash` 标注与 CLI 挂载（§3.29）；P56 补齐 `fair` 配置 →
> 注册表 → `forward.Engine.Run` 虚拟时钟 DRR/deadline/丢弃/关闭排空与 CLI
> `runDataplane` 真实 DRR 转发契约（§3.30），并新增 4 项 fair 包级基准
> （`benchmarks.md` §48）；P56 并行落地多 band 严格优先级整形队列 `prio`、
> DSCP/ECN 标注与 CLI 挂载（§3.31）；P57 恢复被 P56-par 合并覆盖的 `prio`
> 历史小节，并补齐 `prio` 配置 → 注册表 → `forward.Engine.Run` 虚拟时钟严格
> 优先级/deadline/丢弃/关闭排空与 CLI `runDataplane` 真实严格优先级转发契约
> （§3.32），新增 4 项 prio 包级基准（`benchmarks.md` §49，相关报告与入口现见
> §50）；P58 为 flow-fair DRR 队列 `fair` 增加可选共享总阈值 `ecn_threshold` 与
> 单流阈值 `flow_ecn_threshold` 的阈值 ECN 标记（§3.33）。`conntrack`/
> `nat`/`portmap` 的运行路径仍是 stub（§3.21 已固定显式
> `ErrNotImplemented` 与配置映射边界）。
> **当前版本已经可以运行基础 IPv4/IPv6 转发 daemon，但还不是完整 NAT 网关；
> 可以在启动前严格校验部署配置、对 ICMP/UDP/TCP 做端到端验收、复跑性能门禁，
> 并验证主要故障的降级路径。**

本文按一条**部署旅程**组织：先确认能不能用，再逐步走到部署、验证和排障。可以
顺序读，也可以直接跳到当前需要的阶段。

| 阶段 | 你会得到 | 章节 |
|---|---|---|
| 概览 | 产品定位、当前能力与明确不支持的场景 | [§1](#1-概览) |
| 前置条件 | 工具链、平台、权限与环境变量 | [§2](#2-前置条件) |
| 快速开始 | 10 分钟内完成构建、配置校验、平台确认和冒烟 | [§3](#3-快速开始) |
| 配置 | 配置文件、默认值、校验、路由与目录约定 | [§4](#4-配置) |
| 启动/部署 | 当前可执行形态、三平台安装、嵌入式接入、目标 daemon | [§5](#5-启动部署) |
| 验证 | 单测、性能门禁、数据面场景、跨平台、真实 TUN、混沌、发布 | [§6](#6-验证) |
| 运维/故障排查 | 排障顺序、症状表、可观测性、已知限制 | [§7](#7-运维故障排查) |
| 参考 | CLI 速查、文档索引、仓库结构、参与开发 | [§8](#8-参考) |

> 仓库没有 Makefile；可执行入口就是 `go` 命令和 `scripts/*.sh`，与
> [AGENTS.md](AGENTS.md) 的约定一致（`go build ./... && go vet ./...` 必须过，
> 测试用 `go test`）。

## 1. 概览

### 1.1 定位

- **形态**：用户态 L3/L4 网络栈库 + 单命令 CLI（`cmd/fwdstack`），不是内核模块，
  也不依赖 cgo。
- **后端**：Linux TUN（`/dev/net/tun`，支持 `IFF_VNET_HDR`）、Windows Wintun
  （packet ring，需要 `wintun.dll`）、Android `VpnService` fd（由宿主 App 建立）。
- **设计取向**：每个算子（IP、路由、ICMP、UDP、TCP 终结、trace）都是可独立
  测试的内部包，跨平台行为用同一套契约矩阵固定。

### 1.2 当前能力

| 能力 | 状态 | 入口 |
|---|---|---|
| 平台 TUN 打开、单包读写、`IFF_VNET_HDR`、已有 fd 接管 | 可用 | `internal/tunio`（Linux TUN、Windows Wintun、Android VpnService fd） |
| 包缓冲与固定上限缓冲池 | 可用 | `internal/pkt` |
| IPv4/IPv6 解析、IPv4 校验和、IPv4/IPv6 分片重组 | 可用（P52 补齐 IPv6） | `internal/ip` |
| 最长前缀路由表（不可变快照 + 长度分桶索引） | 可用 | `internal/route` |
| ICMPv4/ICMPv6 本地应答、错误生成、限速 | 可用 | `internal/icmp` |
| UDP 本地 endpoint 复用器 | 可用 | `internal/udp` |
| native TCP 终结（握手、重传、SACK、窗口、FIN/RST） | 可用 | `internal/tcpterm/native` |
| 结构化 trace（NDJSON） | 可用 | `internal/trace` |
| 配置默认值、YAML 加载、聚合校验、有效配置回显 | 可用 | `internal/config` |
| CLI 配置检查与打印 | 可用 | `cmd/fwdstack` |
| 版本/commit/构建时间元数据 | 可用 | `internal/version`、`cmd/fwdstack -version` |
| tar.gz 发布归档与 SHA-256 | 可用 | `scripts/release.sh` |
| 真实 TUN 三路径验收（ICMP/UDP/TCP） | 可用 | `cmd/fwdstack-demo`、`scripts/e2e-product.sh` |
| 转发决策基准（规则规模 × 并发梯度） | 可用（P8） | `bench/forward_bench_test.go`、[docs/benchmarks.md §3.1](docs/benchmarks.md) |
| 性能回归门禁（ns/op、B/op、allocs/op） | 可用 | `bench/gate_test.go`、`internal/config/gate_test.go` |
| 故障降级决策与告警接入点 | 可用 | `internal/resilience`、`internal/alert` |
| 确定性混沌演练（断连/抖动/磁盘满） | 可用 | `internal/chaos`、`scripts/chaos-drill.sh` |
| trace 磁盘满降级为内存 ring | 可用 | `internal/trace` |
| 数据面生命周期（trace/路由/TUN/信号关闭） | 可用 | `cmd/fwdstack`、`scripts/trace-query-smoke.sh` |
| 基础转发引擎（接口读循环、IPv4/IPv6 转发、UDP mux/ICMP、统计） | 可用（P51；P52 接入 IPv6 分片重组） | `internal/forward`、`cmd/fwdstack` |
| conntrack 表、TCP 状态跟踪 | 未实现 | `internal/conntrack`（接口/类型已定义，方法返回 `errs.ErrNotImplemented`） |
| NAT44（SNAT/DNAT） | 未实现 | `internal/nat` |
| `-L/-R` 端口映射 | 未实现 | `internal/portmap` |
| FIFO 出口队列与类型注册表 | 可用（P48；P53 起 CLI 按 `queues[]`/`ifaces[].queue` 自动挂载） | `internal/queue`、`internal/queue/fifo` |
| 出口整形队列（token bucket） | 可用（P54；`kind: shaper` + raw `rate`/`burst`，CLI 自动挂载并由 `NextDeadline` 定时发包） | `internal/queue/shaper` |
| 流公平 DRR 整形队列 | 可用（P55；`kind: fair` + raw `rate`/`burst`/`flows`/`quantum`/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`，按 5 元组 `FlowHash` 分流并与 `shaper` 共享 token bucket，P58 起可选总阈值或单流阈值 ECN 标记 ECT(0)/ECT(1)→CE 并更新 IPv4 校验和与 `ECNMarks`，CLI 自动挂载） | `internal/queue/shaper` |
| 多 band 严格优先级整形队列 | 可用（P56；`kind: prio` + raw `rate`/`burst`/`bands`/`dscp`/`default_band`/`ecn_threshold`，按 DSCP 映射 band，band 0 最高、同 band FIFO、共享 token bucket，可选阈值 ECN 标记 ECT(0)/ECT(1)→CE 并更新 IPv4 校验和与 `ECNMarks`，CLI 自动挂载） | `internal/queue/shaper` |
| 本机地址/监听/已终结 TCP 匹配 | 可用（P49/P51；已接入 `forward`） | `internal/hostpath` |
| 运行计数快照聚合 | 可用（P49/P51；已接入 `forward`，无指标端点） | `internal/stats` |
| 可注入单调时钟与定时器 | 可用（P49/P51；已接入 `forward`） | `internal/clock` |
| tun-cake 队列适配器 | 未实现 | `internal/queue/tuncake` |
| gVisor TCP adapter | 未实现 | `internal/tcpterm/gvisor` |
| 基础转发 daemon（IPv4/IPv6 路由转发 + UDP mux/ICMP + FIFO/shaper/fair/prio 出口队列） | 可用（P51；P52 分片重组、P53 队列挂载、P54 整形队列与 deadline 调度、P55 flow-fair DRR 调度、P56 DSCP 严格优先级调度、P57 prio/阈值 ECN 标记、P58 fair 阈值 ECN 标记；NAT/端口映射未接入） | `cmd/fwdstack`、`internal/forward` |

“可用”表示有实现和测试，不表示已经达到生产强度；完整状态与已知限制见
[docs/FAQ.md](docs/FAQ.md) 和 [docs/TCP-TERM.md](docs/TCP-TERM.md)。

### 1.3 现在不适合的场景

- 需要 conntrack/NAT44/端口映射/`-L/-R` 的真实转发行为（当前仅基础 IPv4/IPv6
  路由转发，不处理有状态 NAT/映射）。
- 需要完整网关容量承诺或 AQM/tun-cake 整形（FIFO、token-bucket `shaper`、flow-fair DRR `fair` 与多 band 严格优先级 `prio` 出口队列已可由 CLI 自动挂载，`tuncake` 仍是 stub；`shaper` 不含 AQM/ECN 标记，`fair` 仅在设置 `ecn_threshold`/`flow_ecn_threshold` 时做阈值 ECN CE 标记，`prio` 仅在设置 `ecn_threshold` 时做阈值 ECN CE 标记，二者仍不做 AQM 丢弃）。
- 需要 IPv6 转发面 NAT66/NAT64（IPv6 分片重组已由 P52 支持）。
- 需要多节点/集群能力：没有 daemon、节点间控制面、集群编排或高可用选主，
  当前验证范围是单进程内的数据面算子、跨平台契约和部署前配置。
- 需要生产容量承诺：真实 TUN 验收和基准只证明路径与内容正确性。

## 2. 前置条件

### 2.1 工具链

- Go **1.22+**（`go.mod` 声明 1.22；跨平台与门禁复跑使用 1.23.x）。
- 纯 Go 构建，不要求 cgo；发布冒烟显式使用 `CGO_ENABLED=0`。
- 可选工具：`git`、`ip`/`ping`/`curl`/`python3`（真实 TUN 验收）、
  `sha256sum`（校验发布归档）、`tar`。

### 2.2 平台与权限

| 平台 | 推荐方式 | 产物 | 权限 |
|---|---|---|---|
| Linux | 解包官方 `tar.gz`，或从源码构建 | `fwdstack-<version>-linux-amd64.tar.gz` / `linux-arm64` | TUN 需要 root 或 `CAP_NET_ADMIN`；配置校验不需要 |
| Windows | 从源码构建 `fwdstack.exe`，与同架构 `wintun.dll` 放在一起 | 源码/CI 产物；暂无 MSI/ZIP | 创建 Wintun 适配器通常需要 Administrator；配置校验不需要 |
| Android | 在 App 内嵌 Go 库，通过 `VpnService` fd 接入 | 源码/CI 编译验证；暂无 AAR | 不需要 root，由系统 `VpnService` 授权控制 |

安装细节、升级与卸载见 [docs/INSTALL.md](docs/INSTALL.md)，平台差异与限制见
[docs/PLATFORMS.md](docs/PLATFORMS.md)。

### 2.3 环境变量

| 变量 | 作用 |
|---|---|
| `FWDSTACK_CONFIG_DIR` | 覆盖 `-platform-info` 报告的配置目录（默认 XDG/平台默认） |
| `FWDSTACK_STATE_DIR` | 覆盖状态目录 |
| `FWDSTACK_WINTUN_DLL` | Windows 下指定 `wintun.dll` 路径（默认与 `fwdstack.exe` 同目录） |
| `FWDSTACK_PERF_SCALE` | 只在共享/较慢机器上放大性能门禁的 ns/op 预算；分配预算不缩放 |
| `SMOKE_TARGETS` / `TARGETS` | `smoke-xplat.sh` / `cross-check.sh` 的交叉编译目标列表 |
| `RELEASE_E2E_SKIP_TUN`、`RELEASE_E2E_SKIP_BUILD`、`RELEASE_E2E_SKIP_SMOKE` | `release-e2e.sh` 跳阶段（跳过 TUN 时报告标记为 skipped） |

打开/配置 TUN 通常需要 root 或 `CAP_NET_ADMIN`；仅做配置校验、跑单测、跑
`smoke-xplat.sh` 不需要。

## 3. 快速开始

除 `sudo` 步骤外都不需要 root/TUN。下面这些命令在 2026-12-14
（`main@91fc152`）上按顺序完整复跑通过；P10 文档巡检也曾在 2026-12-12
（commit `194c431`）走过同一路径。

### 3.1 获取并构建

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack
go build -o fwdstack ./cmd/fwdstack
./fwdstack -version
```

源码构建默认输出 `fwdstack 0.7.0-dev (commit none, built unknown)`；发布归档由
`scripts/release.sh` 注入真实版本、commit 和构建时间，见
[docs/RELEASE.md](docs/RELEASE.md)。

### 3.2 跑构建、vet 与全量测试

```sh
go build ./...
go vet ./...
go test ./...
```

`go test ./...` 会执行 `bench/gate_test.go` 与 `internal/config/gate_test.go`
的性能门禁；`-short` 和 `-race` 会自动跳过门禁。
共享机器上 ns/op 预算可能被负载顶穿，此时按提示用
`FWDSTACK_PERF_SCALE=2 go test ./...` 放宽时间预算（分配预算不变），不要靠
删除门禁“修绿”。

### 3.3 校验配置并确认后端

```sh
$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
fwdstack: configuration OK (examples/fwdstack.yaml)

$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
```

`-print-config` 输出应用默认值后的完整配置，可直接作为新部署的模板；格式、
默认值和校验规则见 [docs/CONFIG.md](docs/CONFIG.md)。

确认当前平台后端（下面是在 Linux 上 `CGO_ENABLED=0` 时的输出，目录随环境变化）：

```sh
$ CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info
goos=linux
goarch=amd64
cgo=false
tun_backend=Linux TUN (/dev/net/tun)
vnet_hdr=true
privileges=creating/configuring TUN requires root or CAP_NET_ADMIN
config_dir=/home/me/.config/fwdstack
state_dir=/home/me/.local/state/fwdstack
shutdown_signals=interrupt,terminated
```

`-platform-info` 会打印 `goos`、`goarch`、`cgo`、`tun_backend`、
`vnet_hdr`、`privileges`、`config_dir`、`state_dir` 和 `shutdown_signals`。
目录不符合预期时，用 `FWDSTACK_CONFIG_DIR` / `FWDSTACK_STATE_DIR` 覆盖。

### 3.4 跑跨平台冒烟

```sh
./scripts/smoke-xplat.sh
```

这一步不需要 root、TUN、Windows 或 macOS：它交叉编译
`windows/amd64`、`android/arm64`、`darwin/arm64`、`darwin/amd64`，编译非宿主
测试二进制，在 linux/darwin/android/windows 四套模拟 target 上执行 IPv4/IPv6
协议矩阵、三层与扩展头断言，校验 darwin/Android/Windows 产物身份、Windows
平台与 Wintun 契约测试编译，以及宿主二进制身份与配置校验路径。用例清单与
逐项状态见 [docs/xplat-smoke.md](docs/xplat-smoke.md)。

### 3.5 打发布归档并校验

```sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
```

归档只支持 `linux/amd64` 与 `linux/arm64`；脚本会把 CLI、demo 二进制、文档和
示例配置打进 `dist/fwdstack-<version>-linux-<arch>.tar.gz` 并附 `.sha256`。

### 3.6 跑确定性混沌演练

```sh
./scripts/chaos-drill.sh
```

不需要 root/TUN/网络命名空间：用假时钟、内存链路和注入的 ENOSPC 探针覆盖
节点断连、网络抖动和磁盘满。staging 的 `tc netem`、TUN down 和受限 tmpfs
步骤见 [docs/CHAOS.md](docs/CHAOS.md)。

### 3.7 一条命令跑完发布门禁

发布前可以把构建、冒烟、真实 TUN 三路径和报告一次做完：

```sh
sudo ./scripts/release-e2e.sh
# 没有 root/TUN 的机器：
RELEASE_E2E_SKIP_TUN=1 ./scripts/release-e2e.sh
```

阶段、环境变量和最近一次实跑记录见 [docs/release-e2e.md](docs/release-e2e.md)。

> 提供配置但不给 `-check-config`/`-print-config` 时，CLI 会校验配置并启动
> 数据面（trace、路由、TUN、基础转发、UDP mux/ICMP、信号关闭）；当前不包含
> conntrack/NAT44/端口映射；配置的 `queues[]` 或 `ifaces[].queue` 会自动挂载
> 为有界 FIFO、整形 `shaper`、流公平 DRR `fair` 或多 band 严格优先级 `prio`
> 出口队列（`queues[]` 优先；`shaper` 用 raw `rate`/`burst` 限速，`fair` 另支持
> `flows`/`quantum`/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`，`prio`
> 另支持 `bands`/`dscp`/`default_band`/`ecn_threshold`；ECN 阈值默认 0 关闭，
> >0 时 `fair` 按共享总包数或选中 flow 包数、`prio` 按共享总包数达阈值将
> ECT(0)/ECT(1) 标 CE；`tuncake` 运行时仍不可用，会在打开设备前以
> `stage=queue` 失败）。

## 4. 配置

### 4.1 文件与加载

部署配置是单文件 YAML/JSON，加载时补默认值并做**聚合校验**（一次列出全部
问题，退出码 1）。示例文件在 [examples/fwdstack.yaml](examples/fwdstack.yaml)，
字段、默认值和校验规则见 [docs/CONFIG.md](docs/CONFIG.md)。

```yaml
log_level: info
trace: true
trace_path: ./out/trace.ndjson

ifaces:
  - name: tun0
    mtu: 1500
    addrs:
      - 10.0.0.1/24
    forward: true
    queue: fifo

routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 0.0.0.0/0
    gateway: 203.0.113.254
    iface: tun1
    metric: 100

tcp:
  max_conns: 1024
  congestion: cubic
```

顶层结构：`log_level`、`trace`/`trace_path`、`ifaces[]`、`routes[]`、
`conntrack`、`nat`、`icmp`、`tcp`、`queues[]`、`port_map[]`。其中
`conntrack`/`nat`/`port_map` 目前只被解析和校验，运行时尚未接通；
`queues[]` 与 `ifaces[].queue` 的 FIFO/`shaper`/`fair`/`prio` 队列已由 CLI 在启动时自动构造并挂载到
`forward.Interface.Queue`（`queues[]` 对该接口权威，缺省时回退到
`ifaces[].queue`，默认 limit 10240；`shaper` 需要 raw `rate`，可选 `burst`，
默认 64 KiB；`fair` 同样需要 `rate`，可选 `burst`/`flows`（默认 256）/
`quantum`（默认 1500 字节）/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`
（ECN 阈值默认 0，0..limit；>0 时按共享总排队包数或 DRR 选中 flow 的排队包数
达阈值将 ECT(0)/ECT(1) 标 CE 并更新 IPv4 校验和/`ECNMarks`），按 5 元组
FlowHash 做 DRR 公平调度；`prio` 同样需要 `rate`，可选 `burst`/`bands`
（默认 4，1..8）/`dscp` 映射/`default_band`/`ecn_threshold`（默认 0，0..limit；
>0 时共享排队包数达阈值将 ECT(0)/ECT(1) 标 CE 并更新 IPv4 校验和/`ECNMarks`），
按 DSCP 分 band 做严格优先级调度；参数非法会在打开设备前以
`stage=queue` 失败；`tuncake` 仍只是配置层可识别名称，运行时会失败）。

### 4.2 默认值与有效配置回显

```sh
$ fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
$ head -n 5 effective.yaml
ifaces:
  - name: tun0
    mtu: 1500
    addrs:
      - 10.0.0.1/24
```

校验失败时退出码为 1，stderr 以 `fwdstack: invalid configuration:` 开头并一次
列出全部问题：

```sh
$ fwdstack -config bad.yaml -check-config
fwdstack: config bad.yaml: invalid configuration:
  - log_level: unsupported level "verbose" (want debug, info, warn or error)
  - tcp.max_conns: must be > 0
```

### 4.3 路由

路由表是不可变快照上的最长前缀索引：按出现过的前缀长度从长到短探测，更新时
重建索引，读路径无锁、零分配。P20 让 1024 条规则下单 worker 从 8.6 µs 降到
约 104 ns；P37 再把键改成 32/128 位网络序整数并按长度分桶，纯 Lookup 降到
25/36 ns（IPv4/IPv6）。对比方法见 [docs/benchmarks.md §13](docs/benchmarks.md)
与 [§28](docs/benchmarks.md)；P38 用 3×5 复测这组数字，并把它固化成
[§30](docs/benchmarks.md) 的 `TestHotPathPerformanceGate`。

### 4.4 目录与信号

配置目录与状态目录按平台默认（XDG 或 Windows `%AppData%`/`%LocalAppData%`），
可直接用 `FWDSTACK_CONFIG_DIR` / `FWDSTACK_STATE_DIR` 覆盖。Unix/Android 的优雅
关闭信号是 `interrupt` + `terminated`，Windows 只有 `interrupt`；差异见
[docs/PLATFORMS.md](docs/PLATFORMS.md)。

## 5. 启动/部署

### 5.1 当前可执行形态

当前 CLI 是**单命令 + 模式 flag**，没有子命令；每个模式都可以直接用
`go run ./cmd/fwdstack ...`（源码）或 `./fwdstack ...`（已构建）运行。完整表格
与逐条输出见 [§8.1](#81-cli-速查与示例) 和
[docs/api-contract.md](docs/api-contract.md)。

| 模式 | 命令 | 退出码 | 输出 |
|---|---|---:|---|
| 帮助 | `fwdstack -h` / `fwdstack --help` | 0 | usage 到 stderr |
| 版本 | `fwdstack -version` | 0 | 一行版本到 stdout |
| 平台信息 | `fwdstack -platform-info` | 0 | `key=value` 到 stdout |
| 校验配置 | `fwdstack -config <file> -check-config` | 0/1 | 成功一行到 stdout，错误到 stderr |
| 打印有效配置 | `fwdstack -config <file> -print-config` | 0/1 | YAML 到 stdout |
| 启动数据面生命周期 | `fwdstack -config <file>` | 0/1 | 启动/停止行到 stdout；等待信号 |
| 有界诊断运行 | `fwdstack -config <file> -run-for 5s` | 0/1 | 启动后到期自动停止 |
| 用法错误 | 缺 `-config`、未知参数、`-check-config` 与 `-print-config` 同用 | 2 | usage/错误到 stderr |

### 5.2 数据面生命周期与基础转发

```sh
$ fwdstack -config examples/fwdstack.yaml -run-for 1s
fwdstack: data plane started (pid=1234, ifaces=2, routes=2, trace=./out/trace.ndjson, forwarding=udp)
fwdstack: data plane stopped (run_for_elapsed)
$ echo $?
0
```

不带 `-run-for` 时等待 `SIGINT`/`SIGTERM`，收到后先关闭接口以解除读循环阻塞，
再停止 `forward.Engine`/UDP mux、排空出口缓冲并写 `dataplane.stop`，最后
`trace.stop` 刷盘。启动阶段会按 `trace`/`trace_path` 初始化 tracer、安装
`routes`、构造配置的 FIFO/`shaper`/`fair`/`prio` 出口队列、打开 `ifaces`、装配 `forward.Engine`
（每个接口的读循环/出口通道、本地 UDP mux、ICMP handler）并挂载队列；任何
一步失败都会写 `dataplane.start.error` 并以退出码 1 结束。未实现的运行时队列
kind（如 `tuncake`）会在打开设备前以 `stage=queue` 失败，已构造的队列在启动
失败与关闭路径中回收缓冲。打开真实 TUN 需要 `/dev/net/tun` 与 root/`CAP_NET_ADMIN`；
只想验证生命周期与 trace 时，用不含 `ifaces` 的配置。

数据包按 `routes` 做 IPv4/IPv6 基础转发（递减 TTL、校验和、入口策略），本地
目的 UDP/ICMP 可走 mux/handler；`forward.Snapshot()` 聚合全局/接口和子系统
计数。`conntrack`/NAT44/portmap 仍未接入；配置的 FIFO/`shaper`/`fair`/`prio` 出口队列会自动挂载，
每个成功挂载的接口写 `queue.attach` trace 事件。启动行固定标记
`forwarding=udp` 与 `queues=N`（成功挂载的出口队列数）。trace 查询见 [docs/TRACE.md](docs/TRACE.md)，可用
`./scripts/trace-query-smoke.sh` 复验（无需 root/TUN；同时查询 `dataplane.*`
与 `udp.*`）。

### 5.3 三平台安装

**Linux（源码）**：

```sh
go build -o fwdstack ./cmd/fwdstack
./fwdstack -version
sudo ./fwdstack -config /etc/fwdstack/fwdstack.yaml -check-config
```

**Linux（官方 tar.gz）**：解包后直接运行 `./fwdstack -version`，用
`sha256sum -c` 校验归档；TUN 需要 root 或 `CAP_NET_ADMIN`。完整步骤见
[docs/INSTALL.md](docs/INSTALL.md) §2。

**Windows**：构建 `fwdstack.exe`，把同架构 `wintun.dll` 放在同一目录（或用
`FWDSTACK_WINTUN_DLL` 指定），以管理员 PowerShell 运行
`fwdstack.exe -platform-info` 确认 `tun_backend=Wintun (wintun.dll)`、
`vnet_hdr=false`。暂无 MSI/ZIP 安装包，见 [docs/INSTALL.md](docs/INSTALL.md) §4。

**Android**：fwdstack 不自己创建 TUN，宿主 App 用 `VpnService.establish()`
拿到 fd 后交给 `tunio.FromVpnService`；网络重建时用 `ReplaceFD` 换 fd 而保留
设备身份。不需要 root，暂无 AAR 产物，见 [docs/INSTALL.md](docs/INSTALL.md) §5
与 [docs/PLATFORMS.md](docs/PLATFORMS.md)。

### 5.4 嵌入式运行：native TCP 终结

native TCP 引擎已经可以独立完成 listener、三次握手、数据收发和 FIN 关闭。
下面的片段展示 API 形态；真实程序还需要把 `SetSink` 接到 TUN/链路写出，并把
入站 TCP 包通过 `Inject` 送入引擎。

```go
cfg := native.DefaultConfig()
cfg.MaxConns = 4096
cfg.ConnRate = 500
cfg.ConnBurst = 1000

eng, err := native.New(cfg)
if err != nil {
	return err
}
defer eng.Close(context.Background())

eng.SetSink(func(b *pkt.Buffer) error {
	// 把 b.Bytes() 作为完整 IP 包写到 TUN 或其它链路。
	// sink 负责最终投递；native 不会回收 b。
	return writeLink(b.Bytes())
})

ln, err := eng.Listen(netip.MustParseAddrPort("10.0.0.1:8080"))
if err != nil {
	return err
}
defer ln.Close()

for {
	c, err := ln.Accept(context.Background())
	if err != nil {
		return err
	}
	go func(c tcpterm.Conn) {
		defer c.Close()
		_, _ = io.Copy(c, c) // echo
	}(c)
}
```

完整说明、`-L/-R` 配置模型和包所有权约定见
[docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md)。

### 5.5 目标 daemon 形态（NAT/端口映射尚未接入）

目标部署形态、环境准备、权限、systemd 草案和当前可执行的验证步骤见
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。跨平台安装与升级见
[docs/INSTALL.md](docs/INSTALL.md)，平台差异见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。
IPv4/IPv6 四 target 契约状态（Linux 原生 PASS，macOS/Windows/Android 在 Linux
上作为模拟 target 执行，原生设备路径为 NATIVE-ONLY）与部署边界见
[DEPLOYMENT.md §2.1](docs/DEPLOYMENT.md#21-ipv6-平台状态与部署边界)。

## 6. 验证

### 6.1 单测、契约与性能门禁

```sh
gofmt -l .              # 应无输出
go build ./...
go vet ./...
go test ./...            # 含性能门禁
go test -short ./...     # 跳过性能门禁
go test -race ./internal/contracts ./internal/icmp ./internal/ip ./internal/udp ./internal/route
```

性能门禁的分配预算（B/op、allocs/op）是确定性信号；ns/op 预算在共享机器上
可用 `FWDSTACK_PERF_SCALE` 放大（CI 同款做法），放大后仍失败才是回归。

### 6.2 本地数据面算子

不需要 TUN，直接用包级测试覆盖 ICMP 应答、UDP 本地交付与 TCP 握手/流：

```sh
go test ./internal/icmp ./internal/udp ./internal/tcpterm/native -count=1
go test ./internal/contracts -run 'TestXplat' -count=1
```

跨平台转发语义、IPv4/IPv6 分层和协议对照矩阵见
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md)；TCP 状态机与指标见
[docs/TCP-TERM.md](docs/TCP-TERM.md)。当前 `internal/contracts` 的 xplat
套件是 11 个顶层用例、351 个 RUN 节点，Linux/darwin/Android/Windows 四套
target 的 IPv4/IPv6 签名一致（macOS/Windows/Android 的原生执行边界见
[docs/xplat-smoke.md](docs/xplat-smoke.md)）。

### 6.3 真实 TUN 三路径验收

需要 root 和 `/dev/net/tun`。脚本会建立 TUN、跑通 ICMP echo、UDP echo 和
TCP 代理，并写入 `out/e2e-baseline.json`：

```sh
sudo ./scripts/e2e-product.sh
```

断言、失败排查和基线字段见 [docs/E2E.md](docs/E2E.md)。2026-12-14 在
`main@91fc152` 上复跑：ICMP 5/5 无丢包、UDP 5/5、TCP 256 KiB 响应 SHA-256
一致，`parse_errors=0`。这一步验证的是“真实 TUN 上的三条路径”，不等于生产
容量承诺。

### 6.4 跨平台冒烟与契约矩阵

```sh
./scripts/smoke-xplat.sh                     # 四 target 交叉编译 + 模拟矩阵 + 宿主身份
./scripts/cross-check.sh                     # 只做交叉编译与测试二进制编译
go test ./internal/contracts -run Xplat -count=1 -v
```

逐用例状态、Linux 本机实跑记录和 macOS/Windows/Android 的补跑约定见
[docs/xplat-smoke.md](docs/xplat-smoke.md)；分层设计见
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md)。

### 6.5 混沌演练

```sh
./scripts/chaos-drill.sh
```

确定性覆盖节点断连、网络抖动和磁盘满，并验证降级动作、告警去重和 trace
内存回退。staging 的真实故障注入见 [docs/CHAOS.md](docs/CHAOS.md)。

### 6.6 发布归档与一键 E2E

```sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
sudo ./scripts/release-e2e.sh
```

### 6.7 验证报告与基线

| 报告 / 产物 | 内容 |
|---|---|
| [docs/benchmarks.md](docs/benchmarks.md) | P1/P2/P5/P8/P17/P20/P24/P25/P27/P29/P31/P32/P33/P34/P35/P36/P37/P38/P39/P40/P43 基准方法、当前数字与自动回归门禁；P8 覆盖 1/16/128/1024 条规则与 1–20 worker 并发梯度，P17 记录门禁复校准与 xplat smoke，P20 记录路由索引前后对比，P24 补 IPv6 转发/并发/纯查找数字，P25 复跑数据面全组并确认无 >10% 回归，P27 与 P25 对比并补 IPv6 扩展头/ICMPv6/UDPv6 场景，P29 以 3×5 复测转发路径并与 P27 对比，P31 在 b4a1170 上刷新全组与 IPv6 场景，P32 在 4d80374 上再次复跑全组并核对 P31 之后的环比，P33 在 8d51ca2 上刷新转发路径三场景（固定单核/20 worker/IPv6 梯度），并在 bd450c0 上复跑全组作为发布候选基线，P34 复跑 37 项并补 IPv6 扩展头链深度与 /128 主机路由边缘基准，P35 在 6d856f8 上复跑 37 项，P36 在 578ca14 上再次复跑 37 项、恢复 §24 边缘基准并新增 /64+/128 混合前缀用例，P37 把路由查找改为整数键分桶并给出 Lookup/转发/20 worker 前后对比（§28），P38 补 UDP deliver-read/egress 的 IPv4/IPv6 吞吐与时延 3×5 表（§29），P39 对 §29 做同机配对复测并补零长度/最大 payload/空缓冲边界（§31），P40 用 §27 的同一组命令复跑数据面全组与 8 个延迟场景，转发/Lookup 因 P37 索引下降 9%～50%、无 >10% 回归（§32），另把网关可达性折进路由索引，带网关转发 -13.6%/-23.0%（§33）；P43 新增同引擎并行会话吞吐与每会话保留内存基准，20 会话共享吞吐 0.64 GB/s、独立引擎 2.79 GB/s，基础内存约 5.8 KiB/会话（§34）；P43 另复验该索引并把前缀掩码移到快照构建时，IPv4 纯 Lookup 降 3.8%～8.1%、网关转发 ±1%、20 worker -4.3%～+0.4%（§35）；P45 数据面中位数门禁基线在 §36 补记（`TestDataPlaneMedianGate` 20 项）；P48 新增 `internal/config` 的 `BenchmarkWrite` 控制面基线（3×5 中位数 131,663 ns/op、167,424 B/op、555 allocs/op，§37）；P49 新增 `internal/queue/fifo` 3 项 3×5 基线（单包入出队 115.3 ns/op、满队列丢弃 118.5 ns/op、32 包批量周期 4,230 ns/op，§38）；P50 声明而漏记的 hostpath `BenchmarkMatchTCPLocalPrefix`（76.73 ns/op、0 alloc）与 P51 新增的 `BenchmarkCollectorSnapshotWithFIFO`（1,533 ns/op、1,688 B/op、9 allocs/op）、`BenchmarkTupleReverse`（9.469 ns/op、0 alloc）、`BenchmarkEngineMatch`（24.71 ns/op、0 alloc）见 §39；P52 新增转发引擎 IPv4/IPv6 入口（351.6/365.9 ns/op、128 B/op、3 allocs/op）、`SendUDP`（395.7 ns/op、224 B/op、4 allocs/op）与 CLI UDP echo 回环（4,449 ns/op、656 B/op、13 allocs/op）见 §41；P53 新增直接 IPv6 两片重组（1,270 ns/op、832 B/op、12 allocs/op）与 IPv4/IPv6 两片转发入站（1,691/1,616 ns/op、832/856 B/op、13 allocs/op）3 项基准见 §43；P54 新增 IPv6 `SendUDP`（412.4 ns/op、240 B/op、4 allocs/op）、挂载 FIFO 入站（352.3 ns/op、128 B/op、3 allocs/op）与本地 ICMP echo（8,675 ns/op、约 65,907 B/op、8 allocs/op）3 项基准见 §45；P55 新增 `internal/queue/shaper` 入出队（123.1 ns/op、104 B/op、2 allocs/op）、阻塞出队（3.803 ns/op、0 B/op、0 allocs/op）与 `NextDeadline`（5.922 ns/op、0 B/op、0 allocs/op）3 项基准见 §47；P56 新增 `fair` 入出队（257.6 ns/op、192 B/op、4 allocs/op）、A/B DRR 轮转（944.4 ns/op、624 B/op、14 allocs/op）、阻塞出队（5.174 ns/op、0 alloc）与 `NextDeadline`（7.537 ns/op、0 alloc）4 项基准见 §48；P57 新增 `prio` 入出队（165.3 ns/op、112 B/op、3 allocs/op）、严格优先级轮转（718.6 ns/op、464 B/op、12 allocs/op）、阻塞出队（4.939 ns/op、0 alloc）与 `NextDeadline`（7.436 ns/op、0 alloc）4 项基准见 §49，相关报告与入口现见 §50） |
| [docs/E2E.md](docs/E2E.md) + [docs/e2e-baseline.json](docs/e2e-baseline.json) | 真实 TUN ICMP/UDP/TCP 三路径验收方法，以及仓库内提交的参考基线 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟用例清单、本机实跑结果与原生补跑约定；P32 增加 IPv6 三平台对照矩阵、Android 产物身份与 VpnService 编译冒烟，P33 扩到四 target 并补 Packet Too Big/坏长度用例，P35 收紧逐 target 计数，P36 复验 40/24/24 条叶子并记录证据路径，P38 补 UDP 长度/填充边界用例，P39/P40 复验 11 个顶层用例/208 个 RUN 节点，P40 另记录真实 TUN 三路径通过，FS-iter(A) 把协议矩阵扩到 13 用例/52 叶子、扩展头扩到 12 用例/48 叶子并精确校验（247 个 RUN 节点），P42 再补协议边界与扩展头分片时序到 19/14 用例（76/56 叶子，285 个 RUN 节点），P43 在四 target 上复验同一规模并确认路由索引改动不影响契约，P46 把 IPv4 矩阵/三层/转发契约扩到 linux/darwin/android/windows 四 target（28/24 叶子、351 个 RUN 节点）并新增 Windows 产物身份与契约编译冒烟 |
| [docs/CHAOS.md](docs/CHAOS.md) + `scripts/chaos-drill.sh` | P7 确定性断连/抖动/磁盘满演练、降级决策与告警接入点 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单、证据命令与签收表 |
| [docs/release-e2e.md](docs/release-e2e.md) + `scripts/release-e2e.sh` | 发布前一键 E2E（构建→冒烟→示例拓扑→报告）的阶段、报告字段与实跑记录 |
| [docs/api-contract.md](docs/api-contract.md) | P31 核心 API 端点表（P48 扩至 19 个 CLI + 10 个库级 = 29 个端点）、退出码、输出流向与兼容性变更流程 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |

本地复跑入口：`go test ./...`（含性能门禁）、`./scripts/chaos-drill.sh`、
`sudo ./scripts/e2e-product.sh`（写入 `out/e2e-baseline.json`，不覆盖提交的
`docs/e2e-baseline.json`），或发布前一次性运行 `sudo ./scripts/release-e2e.sh`。
完整分类索引见 [docs/README.md](docs/README.md)。

## 7. 运维/故障排查

### 7.1 排障两步

排障先做两件事：确认平台后端，确认配置能过校验。多数“跑不起来”都能在这两
步定位。

```sh
./fwdstack -platform-info
./fwdstack -config <file> -check-config
```

`-platform-info` 的 `tun_backend` / `vnet_hdr` / `privileges` 能直接区分
Linux TUN、Windows Wintun 和 Android VpnService fd，以及当前是否具备打开 TUN
的权限。配置错误会一次性列出全部问题，退出码为 1。

### 7.2 常见症状

| 症状 | 先检查 | 详细说明 |
|---|---|---|
| `open /dev/net/tun: no such file or directory` | `tun` 模块、`/dev/net/tun` 是否存在 | [FAQ Q10](docs/FAQ.md) |
| `TUNSETIFF: operation not permitted` | 是否 root 或有 `CAP_NET_ADMIN` | [FAQ Q11](docs/FAQ.md) |
| Windows `open wintun adapter: ...` | `wintun.dll` 是否同架构、是否管理员 | [PLATFORMS §4](docs/PLATFORMS.md) |
| Android `FromVpnService` 失败 | fd 是否来自 `establish()`、是否已 `detachFd()` | [PLATFORMS §5](docs/PLATFORMS.md) |
| 配置校验失败 | 字段名、枚举值、数值范围 | [CONFIG.md](docs/CONFIG.md)、[FAQ](docs/FAQ.md) |
| `data plane started` 后立即 `data plane stopped (startup_error)` | stderr 中的 `stage`、`dataplane.start.error` 与 TUN 权限 | [TRACE.md](docs/TRACE.md)、[FAQ Q1](docs/FAQ.md) |
| TCP 握手超时、`ErrNoSink`、`ErrNoConn` | 入站注入、sink 和连接元组 | [FAQ §4](docs/FAQ.md)、[TCP-TERM.md](docs/TCP-TERM.md) |
| `-L/-R` 配了却没监听 | 端口映射仍是 stub | [FAQ Q25](docs/FAQ.md) |
| 没有 trace 输出 | trace 路径、写权限、磁盘满降级 | [TRACE.md](docs/TRACE.md)、[RELIABILITY.md](docs/RELIABILITY.md) |
| 基准数字和生产对不上 | 基准使用假时钟和内存 sink | [benchmarks.md](docs/benchmarks.md)、[FAQ Q28](docs/FAQ.md) |
| 共享机器上性能门禁偶发失败 | 负载顶穿 ns/op 预算 | 用 `FWDSTACK_PERF_SCALE=2` 复跑；分配预算才是回归信号 |

报告问题前建议附上：`fwdstack -version`、`fwdstack -platform-info`、
`-check-config` 的完整输出、触发命令和 stderr。完整问答见
[docs/FAQ.md](docs/FAQ.md)；文档与实现不一致时按 [FAQ Q34](docs/FAQ.md) 记录。

### 7.3 可观测性

- **统计快照**：`internal/stats.Collector` 聚合全局/接口计数与
  conntrack/NAT/queue/tcpterm 快照；`forward.Engine` 已接入计数与队列源，
  但还没有 HTTP 指标端点。
- **trace**：NDJSON 事件，路径由 `trace_path` 指定；磁盘满时降级为内存 ring，
  见 [docs/TRACE.md](docs/TRACE.md)。
- **告警**：`internal/alert` 提供模型、fanout 和去重；`internal/resilience`
  把故障信号映射为降级动作与告警接入点，见 [docs/CHAOS.md](docs/CHAOS.md)。
- **可靠性契约**：断连、超时、坏包、重试的断言见
  [docs/RELIABILITY.md](docs/RELIABILITY.md)。
- **信号**：Unix/Android 处理 `interrupt`、`terminated`；Windows 只有
  `interrupt`。

### 7.4 已知限制与当前边界

- 基础转发已接通：`cmd/fwdstack` 能加载/校验配置、初始化 trace、安装路由、
  打开 TUN、按路由转发 IPv4/IPv6 包、处理本地 UDP/ICMP、处理信号并优雅关闭；
  但还不是完整 NAT 网关。
- 配置只支持单文件 YAML/JSON；没有热加载、环境变量展开或 `include`。
- 有状态转发路径（conntrack → NAT → route → queue）尚未完整接通：
  `internal/forward` 已实现包管线并预留 conntrack/NAT 挂载点，但
  `internal/conntrack`、`internal/nat`、`internal/portmap` 仍是 stub（方法返回
  `errs.ErrNotImplemented`，部分方法直接 panic）；`internal/hostpath`、
  `internal/stats`、`internal/clock` 已接入 `forward`。`internal/queue` 与
  `internal/queue/fifo` 已实现有界 FIFO/注册表，`internal/queue/shaper` 实现
  token-bucket 限速整形（P54）、flow-fair DRR 整形（P55；P58 起支持可选
  `ecn_threshold`/`flow_ecn_threshold` 阈值 ECN 标记）与多 band 严格优先级整形
  （P56；P57 起支持可选 `ecn_threshold` 阈值 ECN 标记），CLI 按 `queues[]`
  （权威）与 `ifaces[].queue`（回退）自动构造并挂载到
  `forward.Interface.Queue`；`internal/queue/tuncake` 仍为 stub，配置
  `tuncake` 会在打开设备前失败。
- `route.Lookup` 已改为不可变快照上的最长前缀索引，并按前缀长度分桶；尚未实现
  每流路由缓存，规则变更仍会重建整份快照。
- `-L/-R` 端口映射、nexus 发布和 tun-cake 队列只有接口，没有运行时实现。
- 转发面 IPv6 不做 NAT66/NAT64，只做透传与 IPv6 分片重组（P52 在 `forward`
  入站路径去除 Fragment 头并保留不可分片扩展头链）。native TCP 可以处理 IPv6
  连接，但不改变转发面的上述限制。
- gVisor adapter 仍是 stub；native TCP 是当前唯一可用的终结实现。
- `internal/tunio` 提供 Linux TUN、Windows Wintun 和 Android VpnService fd 三种
  后端；Windows 需要外部 `wintun.dll`，Android 只能通过 `FromVpnService` 接入，
  详见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。
- `bench/` 基准使用假时钟和内存 sink，不能替代真实 TUN/网卡端到端压测；
  真实 TUN 三路径验收不等于生产容量承诺，见 [docs/E2E.md](docs/E2E.md)。
- P7 混沌演练是确定性库级演练，不模拟内核/网卡/云网络故障；真实 `tc netem`、
  TUN down 和受限 tmpfs 演练只在 staging 执行，见 [docs/CHAOS.md](docs/CHAOS.md)。
- 降级控制器已实现，但尚未接入 `forward` 的接口生命周期和出口队列；接入点
  与后续工作见 [docs/CHAOS.md](docs/CHAOS.md)。

## 8. 参考

### 8.1 CLI 速查与示例

当前 CLI 是**单命令 + 模式 flag**，没有子命令。每个模式都可直接用
`go run ./cmd/fwdstack ...`（源码）或 `./fwdstack ...`（已构建）运行。

帮助：

```sh
$ fwdstack -h
usage: fwdstack -config <file> [-check-config|-print-config]
       fwdstack -config <file> [-run-for <duration>]
       fwdstack -version
       fwdstack -platform-info

fwdstack loads and validates YAML configuration. Without a mode flag it
starts the data-plane lifecycle: it initialises tracekit, installs routes,
opens configured interfaces, assembles the forwarding engine (IPv4/IPv6
route forwarding, UDP mux and ICMP) and waits for a shutdown signal.

flags:
  -check-config
    	validate the configuration and exit
  -config string
    	YAML configuration file
  -platform-info
    	print platform, TUN backend and directory information and exit
  -print-config
    	print the effective configuration and exit
  -run-for duration
    	run the data-plane lifecycle for this duration, then stop (0 waits for a shutdown signal)
  -version
    	print version and exit

examples:
  fwdstack -config examples/fwdstack.yaml -check-config
  fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
  fwdstack -config examples/fwdstack.yaml -run-for 5s
  fwdstack -version
  fwdstack -platform-info
```

版本：

```sh
$ fwdstack -version
fwdstack 0.7.0-dev (commit none, built unknown)
```

平台信息：见 [§3.3](#33-校验配置并确认后端)。

校验配置、打印有效配置、默认启动与配置错误示例：见
[§4.2](#42-默认值与有效配置回显) 与 [§5.2](#52-默认启动行为当前预期失败)。

用法错误（退出码 2）：

```sh
$ fwdstack -check-config
fwdstack: -config is required with -check-config or -print-config
$ fwdstack -config a.yaml -check-config -print-config
fwdstack: -check-config and -print-config are mutually exclusive
$ fwdstack -nope
flag provided but not defined: -nope
```

完整的端点级契约（19 个 CLI 端点、退出码、stdout/stderr 归属）见
[docs/api-contract.md](docs/api-contract.md)，配置字段见
[docs/CONFIG.md](docs/CONFIG.md)。

### 8.2 文档索引

| 文档 | 内容 |
|---|---|
| [docs/README.md](docs/README.md) | 文档总索引：入门、运维、设计、验证报告与项目记录 |
| [docs/INSTALL.md](docs/INSTALL.md) | Linux tar.gz/源码、Windows Wintun、Android VpnService fd 安装与升级 |
| [docs/CONFIG.md](docs/CONFIG.md) | 配置格式、默认值、校验规则、CLI 与 Go API |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 契约：19 个 CLI 端点与 10 个库级端点的退出码、输出流向、配置严格性与兼容规则 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |
| [docs/PRODUCT-GAPS.md](docs/PRODUCT-GAPS.md) | 阶段 5 产品完成度盘点与本阶段选择 |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | 部署/运行指南、TUN 与权限、目标启动顺序 |
| [docs/PLATFORMS.md](docs/PLATFORMS.md) | Linux/Windows/Android TUN 后端、安装、路径/权限/信号差异与 CI 矩阵 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟清单与实跑记录 |
| [docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md) | TCP 终结、`-L/-R`、TCP 参数配置示例 |
| [docs/FAQ.md](docs/FAQ.md) | 常见问题与故障排查 |
| [docs/TCP-TERM.md](docs/TCP-TERM.md) | native TCP 状态机、指标、追踪与基准 |
| [docs/TRACE.md](docs/TRACE.md) | tracekit 事件与 NDJSON 查询 |
| [docs/RELIABILITY.md](docs/RELIABILITY.md) | 断连、超时、坏包、重试的可靠性契约与测试 |
| [docs/benchmarks.md](docs/benchmarks.md) | 基准方法、当前数字、P17 门禁复校准与回归基线 |
| [docs/E2E.md](docs/E2E.md) | 真实 TUN 三路径验收、断言与基线 |
| [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) | 跨包输入/输出/错误语义矩阵与跨平台契约 |
| [docs/RELEASE.md](docs/RELEASE.md) | 版本元数据、tar.gz 打包、校验和与安装；P33 增补功能边界与平台支持矩阵，P34 补候选后的 IPv6 边缘加固范围 |
| [docs/RELEASE-NOTES-xplat.md](docs/RELEASE-NOTES-xplat.md) | P15 跨平台发布说明、产物边界与验证矩阵 |
| [docs/release-e2e.md](docs/release-e2e.md) | 发布前一键 E2E 的阶段、报告字段与实跑记录 |
| [docs/CHAOS.md](docs/CHAOS.md) | 混沌演练、降级策略、告警接入点与 staging 故障注入 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单与签收表 |
| [docs/DESIGN.md](docs/DESIGN.md) | 总体设计与决策记录 |
| [docs/coordinator/00-overview.md](docs/coordinator/00-overview.md) | 阶段划分、门槛与协调者决策记录 |

### 8.3 仓库结构

```
cmd/fwdstack/              配置检查 + 数据面生命周期与基础转发 CLI
cmd/fwdstack-demo/         真实 TUN 三路径验收用的 demo 程序
examples/                  可直接校验的示例配置
internal/tunio/            平台 TUN 适配（Linux TUN / Windows Wintun / Android VpnService fd）
internal/tunio/tundev/     fd 型后端共享封装（Android fd 接管、超长包拒绝）
internal/wintun/           Windows Wintun packet-ring 封装（不依赖 cgo）
internal/platform/         平台身份、目录、权限提示与关机信号
internal/pkt/              包缓冲与池
internal/ip/               IP 解析、校验和、分片重组
internal/route/            路由表（不可变快照 + 长度分桶索引）
internal/icmp/             ICMP 本地处理
internal/udp/              UDP 本地复用器
internal/tcpterm/          TCP 终结抽象
internal/tcpterm/native/   自研 TCP 终结层
internal/tcpterm/gvisor/   gVisor adapter（stub）
internal/contracts/        跨包与跨平台契约测试
internal/conntrack/        连接跟踪（stub）
internal/nat/              NAT44（stub）
internal/portmap/          -L/-R 端口映射（stub）
internal/forward/          转发总装（P51：读循环/路由转发/出口/本地 UDP/ICMP/统计）
internal/hostpath/         本机地址与本地终结跟踪（P49，已接入 forward）
internal/queue/            出口队列接口与注册表（FIFO 在 fifo/；shaper/fair/prio 整形在 shaper/；tuncake/ 仍为 stub）
internal/stats/            运行计数聚合（P49，已接入 forward；无指标端点）
internal/trace/            tracekit 封装与磁盘满降级
internal/alert/            告警模型、fanout、去重与 trace 接入点
internal/resilience/       故障信号到降级动作/告警的策略层
internal/chaos/            确定性故障注入链路与演练
internal/clock/            可注入时钟（SystemClock/VirtualClock）
internal/errs/             共享哨兵错误
internal/version/          版本、commit、构建时间元数据
bench/                     跨包基准与性能门禁
scripts/                   发布打包、跨平台冒烟、真实 TUN 验收与混沌演练
docs/                      设计与使用文档
```

### 8.4 参与开发

- 设计基线见 [docs/DESIGN.md](docs/DESIGN.md)。
- 提交前至少运行 `go build ./... && go vet ./... && go test ./...`（无 root 时
  真实验收步骤可跳过，但要在 PR 中说明）。
- 数据面改动请附基准前后对比，具体方法见
  [docs/benchmarks.md](docs/benchmarks.md)。
- 提交信息带工作项前缀（如 `W-xx`/`Pxx`），只推自己的分支，不直接改 `main`。

## P59 更新：`shaper` 阈值 ECN 标记（2026-12-20）

> 本节为追加补充，覆盖前文“`shaper` 不含 ECN 标记”的旧描述。P59 起
> `kind: shaper` 的 `raw` 新增可选 `ecn_threshold`（整数 `0..limit`，默认 0
> 关闭）：`Dequeue` 在令牌足够支付队头包后，若队列当前包数（含即将出队的包）
> 达到阈值，将 ECT(0)/ECT(1) 标为 CE 并同步 `Meta.ECN`、重算 IPv4 首部校验和
> 或改写 IPv6 traffic class ECN 位（DSCP 保持），实际转换计入 `ECNMarks` 与
> 队列快照；Not-ECT/已 CE/畸形包、令牌不足阻塞路径与阈值 0 均不标记。
> `prio`/`fair` 的既有阈值 ECN 能力不变，`shaper` 仍不做 AQM 丢弃、FIFO 顺序
> 与 `NextDeadline`/丢弃原因/`Close` 语义不变；CLI 启动前校验该参数并在非法时
> 以 `stage=queue` 失败。详见 [docs/CONFIG.md](docs/CONFIG.md) §8、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 C 与
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) 末尾 P59 续记。

## P60 更新：`shaper`/`fair`/`prio` 的 AQM 早丢弃阈值

> 本节为追加补充，覆盖前文“`shaper`/`fair`/`prio` 不做 AQM 丢弃”的旧描述。
> P60 起三类整形/调度队列新增可选 raw 早丢弃阈值：`shaper`、`prio` 支持
> `drop_threshold`，`fair` 支持共享 `drop_threshold` 与既有 flow 的
> `flow_drop_threshold`，均为整数 `0..limit`、默认 0 关闭。`Enqueue` 在关闭/
> 空包/硬上限（`queue_full`）/超桶（`exceeds_burst`）检查之后，若当前排队包数
> `>=` 阈值，则消费并归还新包、记 `aqm_drop` 原因并返回新的
> `queue.ResultAQMDropped`；阈值等于 `limit` 时保留原 `queue_full` 硬丢弃，
> `fair` 的共享检查先于 flow 创建、既有 flow 的 per-flow 检查在 `flow_limit`
> 硬上限之后，`prio` 对高低优先级同样执行共享阈值。
>
> `forward` 把 `ResultAQMDropped` 映射为 `DropAQM`（trace `forward.drop`
> 的 `reason="aqm"`），直连 `emitEgress`/`Send`/`SendUDP` 返回
> `ErrAQMDropped`（硬丢弃仍为 `ErrEgressFull`），`Ingest` 仍返回
> `VerdictDrop`；`Run`/egress owner 的入队拒绝与关闭排空拒绝也统一记录一次
> forward 全局/接口 drop，队列 `Drops`/`Reason["aqm_drop"]` 单独计一次，不改变
> 队列与 forward 的既有记账边界。CLI 在打开设备前校验非法阈值并以
> `stage=queue` 退出 1。详见 [docs/CONFIG.md](docs/CONFIG.md) §9、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 D 与
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) 末尾 P60 续记。

## P61 更新：`fifo` 阈值 ECN 标记与 AQM 早丢弃（2026-12-20）

> 本节为追加补充，覆盖前文“FIFO 仍不做 AQM 丢弃/不含 ECN 标记”的旧描述。
> P61 起 `kind: fifo` 的 `raw` 新增可选 `ecn_threshold` 与 `drop_threshold`
> （均为整数 `0..limit`，默认 0 关闭），未知/重复/空 raw 键和非法阈值在构造
> 时以 `queue.ErrInvalidConfig` 拒绝。`Dequeue` 成功出队前若排队包数（含将
> 出队包）达到 `ecn_threshold`，通过共享 `queue.MarkECN` 把 ECT(0)/ECT(1)
> 标为 CE、同步 `Meta.ECN` 并重算 IPv4 校验和或改写 IPv6 traffic class ECN
> 位，DSCP 保持，实际转换计入 `ECNMarks`；Not-ECT/已 CE/畸形包不标记。
> `Enqueue` 在关闭/空包/满队列硬检查之后，若当前包数达到 `drop_threshold`，
> 则消费并归还新包、记 `aqm_drop` 并返回 `queue.ResultAQMDropped`；阈值等于
> `limit` 时保留 `queue_full`/`ResultDropped`。默认阈值 0 保持原 FIFO 立即
> 转发、丢弃与关闭回收语义；`Close` 排空不经过出队标记路径。`forward` 复用
> `DropAQM`/`ErrAQMDropped` 与 `forward.drop(reason="aqm")`，CLI 启动前校验
> 非法值并以 `stage=queue` 退出 1。详见 [docs/CONFIG.md](docs/CONFIG.md) §10、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 E 与
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) 末尾 P61 续记。

## P62 更新：`fifo` AQM `drop_interval` 确定性采样（2026-12-20）

> P62 沿 P61 FIFO AQM 继续：`kind: fifo` 的 `raw` 新增可选 `drop_interval`
>（整数 `1..65535`，默认 1）。当 `drop_threshold` 命中时，按 AQM 候选计数做
> 确定性采样：第 1、1+N、1+2N... 个候选按 P61 语义丢弃（`ResultAQMDropped`/
> `aqm_drop`），其余候选入队，后续可被 `ecn_threshold` 在出队时标记 CE。
> `drop_interval=1` 保持 P61 硬丢弃行为。非法值在构造时返回
> `queue.ErrInvalidConfig`，CLI 打开设备前 `stage=queue` 退出 1。详见
> [docs/CONFIG.md](docs/CONFIG.md) §11、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §11 与
> [docs/benchmarks.md](docs/benchmarks.md) §57。

## P63 更新：`drop_interval` 采样扩展到 shaper/prio/fair（2026-12-20）

> P63 把 P62 的 FIFO 确定性 AQM 采样推广到三类整形队列：`kind: shaper`、
> `kind: prio`、`kind: fair` 的 `raw` 均可追加可选 `drop_interval`
>（整数 `1..65535`，默认 1），`fair` 另有 per-flow 的 `flow_drop_interval`。
> 对应阈值命中时按候选计数采样：第 1、1+N、1+2N... 个候选丢弃
>（`ResultAQMDropped`/`aqm_drop`），其余入队并仍可按 `ecn_threshold` 在出队
> 时标 CE；默认 1 与 P60 硬丢弃完全一致。计数逻辑已提取为共享
> `queue.DropSampler`，`fifo` 改为委托同一实现且默认行为不变。采样不改变
> FIFO/DRR/严格优先级调度、令牌桶、`NextDeadline` 与 `Close` 排空回收，硬
> 检查仍先于采样；非法值在构造时返回 `queue.ErrInvalidConfig`，CLI 打开设备
> 前 `stage=queue` 退出 1。详见 [docs/CONFIG.md](docs/CONFIG.md) §12、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 G、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §15 与
> [docs/benchmarks.md](docs/benchmarks.md) §61。

## P66 更新：出口批量路径、写失败归因与 `-stats-json`（2026-12-20）

> P66 补两处此前只有文档承诺、代码未落地的能力。其一，`forward.Engine` 的
> 出口 owner 原先无条件逐包 `Dequeue` + `Write`，`queue.BatchDequeuer` 与
> `tunio.Device.BatchSize()` 都没被使用；现在当队列实现 `BatchDequeuer` 且
> 设备 `BatchSize()>1` 时，一次 `DequeueBatch` 的结果由一次 `Write` 写出，
> `collectEgress` 把 `egressCh` 中已排队的包非阻塞合并成批，`[][]byte` 视图
> 复用引擎 scratch。`BatchSize()==1` 的后端（Linux/Wintun/Android 当前全部
> 如此）仍逐包写，行为与时延预算不变。
>
> 其二，`Run` 内设备写失败或短写原先被 `_ =` 丢弃、完全不计，同步 `Send`
> 路径还把它误记成 `queue_full`；现在新增 `forward.DropWriteError`
>（`write_error`），只对设备未接受的包计数。CLI 侧 `runDataplane` 现在创建
> 唯一 `stats.Collector` 并注入 `forward.Dependencies.Stats`（此前从未注入，
> `Snapshot()` 恒为零），并新增 `-stats-json`：停止前向 stdout 输出一行稳定
> JSON 快照（`internal/stats/report.go`）。详见
> [docs/CONFIG.md](docs/CONFIG.md) §13、[docs/api-contract.md](docs/api-contract.md) §16、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 H、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §17 与
> [docs/benchmarks.md](docs/benchmarks.md) §62。

## P67 更新：conntrack 与 NAT44 落地并接入数据面（2026-12-21）

> P67 把此前仍为 stub 的 `internal/conntrack` 与 `internal/nat` 实现为真实
> 表/NAT44 并接入 `forward.Engine` 与 CLI。`conntrack:` 在数据面启动时总是
> 生效（分片双向 key 表、TCP 状态机、按协议/状态超时 GC、容量淘汰最旧表项、
> `OnDelete` 回调）；仅 `nat.enabled: true` 时构造 NAT44（SNAT/DNAT、
> endpoint-dependent/independent、端口范围分配与耗尽计数、`to` 留空用出接口
> IPv4 地址、hairpin DNAT、ICMPv4 echo identifier 重映射、TCP/UDP/ICMP 校验和
> 重算）。`forward.Engine` 按方向更新/改写已有流；新流先校验 TCP 状态机再按
> “DNAT → 路由 → SNAT → 建表”处理，TTL/无路由/失败路径不残留表项或端口；
> `Run` 按 `gc_interval` 跑 GC；新增 `forward.DropCTInvalid`（`ct_invalid`）与
> `forward.DropNATExhausted`（`nat_exhausted`）丢弃原因。CLI 非法 NAT 配置在
> 打开设备前以 `stage=nat` 退出 1，停止时 `ct.Close()` 释放全部 NAT 端口；
> `-stats-json` 的 `conntrack`/`nat` 计数不再是结构性零值。`port_map`、
> `tun-cake`、gVisor adapter 仍为 stub，IPv6 不做 NAT66。详见
> [docs/CONFIG.md](docs/CONFIG.md) §14、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 I、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §18 与
> [docs/benchmarks.md](docs/benchmarks.md) §63。

## P68 更新：portmap `-L/-R` 落地并接入 CLI `-L` 数据面（2026-12-21）

> P68 把此前仍为 stub 的 `internal/portmap` 实现为真实端口映射管理器：
> 声明式 `Apply`/`Status`/`Stats`/幂等 `Close`，校验与重复检测、publish
> 最多尝试 3 次/失败回滚与 `LastError`、同 bind 原地更新、`MaxConns` 拒绝、
> 10s dial 超时、默认 5m 空闲超时、32 KiB 池化双向 relay 与 TCP 半关闭传播，
> 以及与 `net.Listener` 适配的 `-R` `RemoteTransport` 路径。CLI 在打开设备前
> 校验 `port_map:` 形状；启用的 `direction: L` 真实接入 native TCP 栈与共享
> `hostpath.Table`（native sink 指向 `engine.Send`，listener 注册到
> hostpath），启用 `direction: R` 因本构建无 nexus `RemoteTransport` 以退出
> 码 1、`stage=portmap` 失败，禁用 `R` 不阻止启动；`-stats-json` 的
> `tcpterm` 段反映真实原生栈计数。新增 `internal/portmap/portmap_test.go`
> （11 项）与 `cmd/fwdstack/p68_portmap_daemon_test.go`（6 项，含真实本地
> TCP target 双向转发），并更新契约测试中的 portmap 断言；gVisor 与
> `tun-cake` 仍为 stub，portmap 自身统计未加入 `-stats-json`，CLI `-R` 需
> 未来 nexus 适配器。详见 [docs/CONFIG.md](docs/CONFIG.md) §15、
> [docs/api-contract.md](docs/api-contract.md) §18、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 J、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §20 与
> [docs/benchmarks.md](docs/benchmarks.md) §65。

## P69 更新：常驻运行时观测端点（2026-12-21）

P69 新增可选的常驻运行时观测端点，让运维能在数据面运行期间实时采样计数器，
而不是只在进程退出时拿到 `-stats-json` 的一行快照。配置顶层新增：

```yaml
metrics:
  enabled: false          # 默认关闭；关闭时启动/停止行与之前完全一致
  listen: 127.0.0.1:9100  # 默认仅回环
```

`enabled: true` 时 `runDataplane` 在安装路由和打开 TUN 设备前绑定监听，启动行
会多出 `metrics=<实际地址>`，并只读提供两个端点：

- `GET /debug/fwdstats`：一行紧凑 JSON，与 `-stats-json` 的 `stats.Report`
  同形（`uptime_ms`/`global`/`ifaces`/`queues`/`conntrack`/`nat`/`tcpterm`），
  每次请求取实时快照；
- `GET /metrics`：Prometheus 文本（0.0.4）格式，包含全局/接口/队列/
  conntrack/NAT/tcpterm 计数与 gauge，延迟/运行时长单位为秒。

仅支持 `GET`/`HEAD`（其他方法 405 + `Allow: GET, HEAD`，未知路径 404）；
两个端点都带 `Cache-Control: no-store`。监听地址在校验阶段按 `host:port`
检查，运行期绑定失败以退出码 1、`stage=metrics` 在打开设备前失败；停止时先关闭
监听。端点不写 trace、不进入逐包热路径、没有认证/TLS，默认只绑回环。新增
`internal/livestats` 包、2 项配置测试、8 项 `internal/livestats` 包级测试、
1 项跨包契约与 3 项 CLI 数据面测试，以及 3 项微基准。详见
[docs/CONFIG.md](docs/CONFIG.md) §16、
[docs/api-contract.md](docs/api-contract.md) §19、
[docs/DESIGN.md](docs/DESIGN.md) 附录 K、
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §22 与
[docs/benchmarks.md](docs/benchmarks.md) §67。

## P70 更新：`port_map` SIGHUP 热重载（2026-12-21）

> P70 让 CLI 在不重启进程的情况下更新端口映射。Unix/Android 收到 `SIGHUP`
> 时重新 `config.Load` `-config` 同一文件；只允许 `port_map` 变化（其余配置节
> 任何差异都拒绝并保留当前配置），新条目先经既有 `portMapSpecsFromConfig`
> 形状校验，再用 `portmap.Manager.Apply` 做声明式 reconcile（新增/删除/禁用/
> 换 bind，同 bind 改 target/参数原地更新不断已有连接），并同步
> `hostpath.Table` 中实际监听的本地 bind。成功时 stdout 追加
> `fwdstack: configuration reloaded (port_map=N)`、trace 写 `config.reload`；
> 失败时 stderr 输出 `fwdstack: config reload: ...`、trace 写
> `config.reload.error`，进程与现有映射继续运行。`platform.ReloadSignals()` 在
> Unix/Android 返回 `SIGHUP`、Windows 为空。启动时没有启用的 `direction: L`
> 映射则无法运行中添加首个本地映射（需重启）；启用的 `direction: R` 仍需未来
> nexus `RemoteTransport`，`portmap` 的 `Status`/`Stats` 仍未进入 `-stats-json`
> 或指标端点；`gVisor` 与 `tun-cake` 仍为 stub。新增
> `cmd/fwdstack/p70_hot_reload_daemon_test.go` 与
> `internal/platform/reload_signals_test.go`，无新增配置字段/flag/依赖/独立
> 基准（`docs/benchmarks.md` §68）。详见
> [docs/CONFIG.md](docs/CONFIG.md) §17、
> [docs/api-contract.md](docs/api-contract.md) §20、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 L、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §23 与
> [docs/benchmarks.md](docs/benchmarks.md) §68。

## P71 更新：NAT 任意接口通配与 CLI 运行前预检（2026-12-21）

> P71 修复省略可选 NAT `iface` 被静默绑定到接口索引 0 的 P1 问题：
> `nat.snat[].iface` / `nat.dnat[].iface` 留空现在表示任意接口
> （`nat.AnyInterface = -1`），具体接口规则优先于通配规则，显式但未知的接口
> 名会在启动前报错。`config.Validate` 新增拒绝 DNAT 0 端口、DNAT/SNAT 的
> `0.0.0.0` 地址以及 `port_map` v4-mapped 等价重复 `bind`；`-check-config`
> 新增运行前预检 `preflightConfig`，复用真实 `fifo`/`shaper`/`fair`/`prio`
> 工厂校验队列 `raw`（多错聚合），并拒绝本 CLI 构建不可用的启用
> `direction: R`（无 nexus `RemoteTransport`）与 `tuncake`（stub）。库级
> `config.Validate` 仍不拒绝 `R`/`tuncake`，默认启动路径的阶段/trace 边界与
> `-stats-json` 投影不变。新增 `internal/nat/wildcard_test.go`、
> `internal/config/p71_validate_test.go` 与
> `cmd/fwdstack/p71_preflight_test.go`（含双接口真实 SNAT 转发/回包），未新增
> 独立基准。详见 [docs/CONFIG.md](docs/CONFIG.md) §18、
> [docs/api-contract.md](docs/api-contract.md) §21、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 M、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §24 与
> [docs/benchmarks.md](docs/benchmarks.md) §69。

## P72 更新：portmap 运行时统计与映射状态接入观测面（2026-12-21）

P68 的 `port_map` `Manager` 已经维护 `Stats()`（accepts/dialed/active/bytes/
errors/rejected）与 `Status()`（每个映射的 spec、listening、active、
last_error），但此前没有进入观测面。P72 把它们接入同一个 `stats.Collector`，
因此 `-stats-json`、常驻 `GET /debug/fwdstats` 与 `GET /metrics` 现在都能回答
“端口映射有没有在监听、当前有多少连接、relay 了多少字节、拒了多少连接”：

```json
{
  "portmap": {"accepts": 0, "dialed": 0, "active": 0, "bytes": 0, "errors": 0, "rejected": 0},
  "portmap_mappings": [
    {"id": "ssh", "direction": "R", "proto": "tcp", "bind": "0.0.0.0:9000",
     "target": "127.0.0.1:22", "enabled": false, "listening": false, "active": 0, "last_error": ""},
    {"id": "web", "direction": "L", "proto": "tcp", "bind": "10.0.0.1:8080",
     "target": "10.0.0.2:80", "enabled": true, "listening": true, "active": 0, "last_error": ""}
  ]
}
```

- `portmap_mappings` 始终是数组（无映射时为 `[]`），按 `id` 升序；方向用配置
  字母 `L`/`R`；`idle_timeout`/`max_conns` 等配置细节不在该投影中。
- `/metrics` 在既有 tcpterm family 之后追加
  `fwdstack_portmap_{accepts,dialed,bytes,errors,rejected}_total`、
  `fwdstack_portmap_active`（gauge）以及逐映射
  `fwdstack_portmap_mapping_{listening,active,info}`；标签为
  `id/direction/proto/bind`（info 另含 `target/enabled`），按 `id` 升序、
  标签值转义、负 gauge 钳 0；`last_error` 只在 JSON 中，避免把错误文本放进
  Prometheus 标签。
- CLI `runDataplane` 在 `port_map` 成功 Apply 后注册 manager；仅有禁用条目时
  也会保留 manager 以展示非监听状态。运行中抓取显示真实监听状态；停止阶段
  先关闭 manager 再输出 `-stats-json`，因此退出时映射仍保留但
  `listening=false`。启动/停止行、trace 事件、现有 JSON/Prometheus 字段与
  热路径均不变。

## P73 更新：`fwdstack stats` 只读查询子命令（2026-12-21）

> P73 为 CLI 增加 `fwdstack stats` 子命令，把 P69 的常驻观测端点变成可直接
> 调用的命令行查询能力，无需另写 curl/脚本解析地址。它不改变 `-config` 启动
> 数据面、`-stats-json` 退出快照或任何转发热路径。

用法：

```sh
# 默认请求 /debug/fwdstats（与 -stats-json 同形的稳定 JSON）
fwdstack stats -url http://127.0.0.1:9100
# 从同一份 -config 的 metrics.listen 推导地址（要求 metrics.enabled: true）
fwdstack stats -config /etc/fwdstack/fwdstack.yaml
# 抓取 Prometheus 文本（/metrics）
fwdstack stats -url http://127.0.0.1:9100 -prometheus
# 自定义超时（默认 5s，必须 > 0）
fwdstack stats -config /etc/fwdstack/fwdstack.yaml -timeout 2s
```

- `-url` 与 `-config` 必须二选一；`-url` 接受 `http://`/`https://` 基地址
  （可带尾部 `/` 或已写目标端点路径），拒绝缺少 host、userinfo、query/fragment
  以及与所选端点不匹配的路径。
- `-config` 走既有 `config.Load` 严格解析/校验，并从 `metrics.listen` 推导
  URL；未启用 `metrics.enabled: true` 时明确失败退出 1。通配监听
  （空 host、`0.0.0.0`、`::`）自动转成同地址族的回环地址。
- 成功（HTTP 200）时响应体逐字节写到 stdout，stderr 为空；网络错误、非 200
  （错误体最多读 512 字节并把换行折成空格）或读体失败退出 1 且 stdout 为空；
  用法/参数/URL 错误退出 2。查询本身不写 trace、不改变计数器或数据面状态。
- 边界不变：端点仍无认证/TLS，默认仅绑回环；`portmap` 统计进入 JSON/指标由
  P72 并行线负责，`tuncake`/gVisor、`log_level` 与磁盘背压策略仍待后续轮次。

详见 [docs/CONFIG.md](docs/CONFIG.md) §19、
[docs/api-contract.md](docs/api-contract.md) §22、
[docs/DESIGN.md](docs/DESIGN.md) 附录 N、
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §25 与
[docs/benchmarks.md](docs/benchmarks.md) §70。

## P73 更新：`port_map[].target` 支持 `unix:` 目标（2026-12-21）

> P73 让端口映射的出站 target 可以是本机 Unix domain socket，复用既有
> `port_map` 的 listener、native TCP 终结、relay、`max_conns`、空闲超时与
> 热重载路径，不改变逐包转发热路径或既有 `host:port` 行为。

`target` 现在接受两种形状：`host:port`（保持原行为）和
`unix:/absolute/path`（前缀大小写不敏感）：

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

- 路径校验：trim 首尾空白后，`unix:` 后必须是非空、以 `/` 开头的绝对路径，
  不得含 NUL 或控制字符，长度不超过 107 字节（Linux `sun_path` 上限）；不支持
  相对路径和 `@` 抽象命名空间。路径内部空格允许，但首尾空白会被去除。
- 配置与启动：`config.Load`、`-check-config`、`portMapSpecsFromConfig` 与
  `SIGHUP` 重载都检查同一规则，非法 target 以退出码 1 返回
  `port_map[i].target: ...`（聚合校验仍列出全部问题），且在打开 TUN 设备前
  失败。验证只检查形状，**不会**在启动时探测 socket 是否存在或可连；连接到达
  后按 `net.Dialer` 的 10s 超时拨号 `unix` socket，失败计入 portmap
  `Errors`/`LastError` 并关闭入站连接，不影响 daemon 继续运行。
- 边界不变：`direction: R` 仍需要 nexus `RemoteTransport`，本构建经 CLI 启用
  仍会在启动前失败；nexus 服务名、UDP 映射、`portmap.Status`/`Stats` 进入
  `-stats-json`/指标端点仍由后续轮次处理。新增 `internal/porttarget` 共享解析
  包，无新配置字段、flag、依赖或 trace 事件；未新增独立基准
  （`docs/benchmarks.md` §71）。

详见 [docs/CONFIG.md](docs/CONFIG.md) §20、
[docs/api-contract.md](docs/api-contract.md) §23、
[docs/DESIGN.md](docs/DESIGN.md) 附录 O、
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §26 与
[docs/benchmarks.md](docs/benchmarks.md) §71。

## P74 更新：`log_level` 运行时诊断与 trace 降级可见性（2026-12-21）

> P74 让 `log_level` 不再只是校验/回显字段：新增 stdlib-only
> `internal/logging`，CLI 按 `debug`/`info`/`warn`/`error`（`warning` 归一化为
> `warn`）阈值向 stderr 输出 `fwdstack: <level>: <message>` 诊断，`debug` 可见
> 启动摘要/路由/队列/接口/portmap/metrics/信号/停止等阶段记录，默认 `info`
> 正常生命周期 stderr 仍为空；stdout 生命周期行与致命错误格式/退出码不变。
> trace 持久化降级（启动探针失败或运行期每秒 `CheckStorage()` 失败）输出一次
> `fwdstack: warn: trace persistence degraded: ...`，启动行仅在降级时追加
> `trace_degraded=true`；运行期降级后的 `Close()` 不再返回存储错误，干净关机
> 退出 0。`log_level` 仍不可热重载。新增 `internal/logging`、跨包契约与 CLI
> 日志/降级测试，未新增配置字段/flag/依赖/独立基准。详见
> [docs/CONFIG.md](docs/CONFIG.md) §19、
> [docs/api-contract.md](docs/api-contract.md) §22、
> [docs/DESIGN.md](docs/DESIGN.md) 附录 N、
> [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) §25 与
> [docs/benchmarks.md](docs/benchmarks.md) §70。

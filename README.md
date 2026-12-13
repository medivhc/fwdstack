# fwdstack

fwdstack 是一个面向 Linux TUN、Windows Wintun 与 Android VpnService 的 Go 用户态
L3/L4 网络栈。它把 IP
解析/校验、IPv4 分片重组、路由、ICMP/UDP 本地处理、TCP 终结，以及规划中的
conntrack/NAT44/端口映射拆成可独立测试的内部包，目标是在单个进程内完成手机
VPN、边缘网关或容器网络的数据面。

> **当前状态（2026-12-14，0.7.0，P38 之后）**
>
> IP、路由、ICMP、UDP、TUN 和 native TCP 终结等数据面算子已经有实现和测试；
> 配置加载、默认值、聚合校验和 CLI 配置检查已经可用；P6 补齐了版本元数据、
> tar.gz 发布归档、SHA-256 校验和真实 TUN 三路径验收；P7 增加节点断连、
> 网络抖动、磁盘满的确定性混沌演练、降级决策和告警接入点；P8/P17/P20/P37
> 持续收紧转发决策基准，`route.Lookup` 已改为不可变快照上的整数键分桶最长
> 前缀索引（1024 条规则下单 worker 纯查找约 25/36 ns，IPv4/IPv6）；P36 在
> linux/darwin/android/windows 四个 target 上复验 40/24/24 条跨平台叶子；
> P38 补 UDP 吞吐/时延基准与 UDP 长度、payload 所有权契约。
> 但 `forward.Engine`、`conntrack`、`nat`、`hostpath`、`portmap`、`queue`
> 仍是 stub。**当前版本还不能作为完整的转发守护进程运行，但已经可以在启动前
> 严格校验部署配置、对 ICMP/UDP/TCP 做端到端验收、复跑性能门禁，并验证主要
> 故障的降级路径。**

本文按一条真实部署旅程组织：

1. **概览与能力**：先确认哪些能力可用、哪些仍是 stub。
2. **前置条件**：Go、平台、权限和验证工具。
3. **获取与构建**：发布归档或源码构建，并确认产物身份。
4. **配置**：单文件 YAML/JSON，校验、打印有效配置。
5. **启动**：当前可用的运行模式、真实 TUN demo 与嵌入式 TCP。
6. **验证与冒烟**：提交前自检、跨平台冒烟与基线报告。
7. **常见问题**：从 `-platform-info` 和常见症状快速定位。
8. **升级与卸载**：三平台的文件替换与清理。
9. **参考链接**：文档索引、仓库结构与参与方式。

不想按顺序读可以直接跳 [CLI 速查](#51-当前可用的启动模式) 或
[现在能用什么](#11-现在能用什么)。

## 1. 概览与能力

### 1.1 现在能用什么

| 能力 | 状态 | 入口 |
|---|---|---|
| 平台 TUN 打开、单包读写、`IFF_VNET_HDR`、已有 fd 接管 | 可用 | `internal/tunio`（Linux TUN、Windows Wintun、Android VpnService fd） |
| 包缓冲与固定上限缓冲池 | 可用 | `internal/pkt` |
| IPv4/IPv6 解析、IPv4 校验和、IPv4 分片重组 | 可用 | `internal/ip` |
| 最长前缀路由表 | 可用 | `internal/route` |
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
| conntrack 表、TCP 状态跟踪 | 未实现 | `internal/conntrack` |
| NAT44（SNAT/DNAT） | 未实现 | `internal/nat` |
| `-L/-R` 端口映射 | 未实现 | `internal/portmap` |
| 完整转发管线、接口 worker、出口队列 | 未实现 | `internal/forward` |
| FIFO/tun-cake 队列 | 未实现 | `internal/queue` |
| gVisor TCP adapter | 未实现 | `internal/tcpterm/gvisor` |
| 转发 daemon / 完整启动流程 | 未实现 | `cmd/fwdstack` |

“可用”表示有实现和测试，不表示已经达到生产强度。完整状态与已知限制见
[docs/FAQ.md](docs/FAQ.md) 和 [docs/TCP-TERM.md](docs/TCP-TERM.md)。

### 1.2 已知限制

- 还没有可运行的 daemon；`cmd/fwdstack` 只能加载、校验和打印配置，随后会
  明确报告数据面尚未实现。
- 配置只支持单文件 YAML/JSON；没有热加载、环境变量展开或 `include`。
- 完整转发快路径（conntrack → NAT → route → queue）尚未接通。
- `route.Lookup` 已改为不可变快照上的最长前缀索引：按出现过的前缀长度从长到短
  探测，更新时重建索引，读路径保持无锁、零分配。P20 基准显示 1024 条规则下单
  worker 从 8.6 µs 降到约 104 ns，20 worker 从 498 ns 降到约 6.1 ns；P37 再把
  键改为 32/128 位网络序整数并按长度分桶，1024 条规则下纯 Lookup 降到
  25/36 ns（IPv4/IPv6），单核转发降到 79/93 ns，20 worker 降到约 4.7/5.5 ns。
  尚未实现每流路由缓存，规则变更仍会重建整份快照。对比方法见
  [docs/benchmarks.md §13](docs/benchmarks.md) 与
  [§28](docs/benchmarks.md)。
- `-L/-R` 端口映射、nexus 发布和 tun-cake 队列只有接口，没有运行时实现。
- 转发面 IPv6 只计划做透传；MVP 不做 NAT66/NAT64，也没有 IPv6 分片重组。
  native TCP 可以处理 IPv6 连接，但不改变转发面的上述限制。
- gVisor adapter 仍是 stub；native TCP 是当前唯一可用的终结实现。
- `internal/tunio` 提供 Linux TUN、Windows Wintun 和 Android VpnService fd 三种
  后端；Windows 需要外部 `wintun.dll`，Android 只能通过 `FromVpnService` 接入，
  详见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。
- `bench/` 基准使用假时钟和内存 sink，不能替代真实 TUN/网卡端到端压测；
  真实 TUN 三路径验收不等于生产容量承诺，见 [docs/E2E.md](docs/E2E.md)。
- P7 混沌演练是确定性库级演练，不模拟内核/网卡/云网络故障；真实 `tc netem`、
  TUN down 和受限 tmpfs 演练只在 staging 执行，见 [docs/CHAOS.md](docs/CHAOS.md)。
- 降级控制器已实现，但完整转发总装前尚未接入 `forward` 的接口生命周期和出口
  队列；接入点与后续工作见 [docs/CHAOS.md](docs/CHAOS.md)。

## 2. 前置条件

要求 Go 1.22+。TUN 相关代码支持 Linux、Windows（Wintun）和 Android
（VpnService fd）；打开/配置 TUN 通常需要 root 或 `CAP_NET_ADMIN`，仅做配置
校验不需要。完整安装步骤见 [docs/INSTALL.md](docs/INSTALL.md)，平台差异与
限制见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。

| 平台 | 推荐方式 | 产物 | 权限 |
|---|---|---|---|
| Linux | 解包官方 `tar.gz`，或从源码构建 | `fwdstack-<version>-linux-amd64.tar.gz` / `linux-arm64` | TUN 需要 root 或 `CAP_NET_ADMIN`；配置校验不需要 |
| Windows | 从源码构建 `fwdstack.exe`，与同架构 `wintun.dll` 放在一起 | 源码/CI 产物；暂无 MSI/ZIP | 创建 Wintun 适配器通常需要 Administrator；配置校验不需要 |
| Android | 在 App 内嵌 Go 库，通过 `VpnService` fd 接入 | 源码/CI 编译验证；暂无 AAR | 不需要 root，由系统 `VpnService` 授权控制 |

构建和验证工具：

- `git`、Go 1.22+；建议 `CGO_ENABLED=0` 构建，发布产物和冒烟都要求
  `cgo=false`。
- `bash`、`tar`、`sha256sum`：发布归档与校验和。
- `ip`、`ping`：真实 TUN 三路径验收（Linux，root）。
- 真实 TUN 还要求 `/dev/net/tun` 存在、内核启用 `CONFIG_TUN`，且
  `fwdst0`、`198.18.0.0/24`、端口 18080/18081/19000 未被占用。

最小环境检查：

```sh
go version
uname -a
ls -l /dev/net/tun   # 只在准备跑真实 TUN 时需要
id
```

如果 `/dev/net/tun` 不存在：

```sh
sudo modprobe tun
ls -l /dev/net/tun
```

容器中运行时需要把 `/dev/net/tun` 映射进去并显式授予 `NET_ADMIN`；只加
`--cap-add NET_ADMIN` 但设备不存在仍然无法打开 TUN。

## 3. 获取与构建

### 3.1 发布归档（Linux）

从发布页或 `./scripts/release.sh` 的产物取得两个文件：

```text
fwdstack-0.7.0-linux-amd64.tar.gz
fwdstack-0.7.0-linux-amd64.tar.gz.sha256
```

```sh
VERSION=0.7.0
sha256sum -c "fwdstack-${VERSION}-linux-amd64.tar.gz.sha256"
tar -xzf "fwdstack-${VERSION}-linux-amd64.tar.gz"
cd "fwdstack-${VERSION}-linux-amd64"
```

归档包含 `bin/fwdstack`、`bin/fwdstack-demo`、`docs/`、`examples/`、`scripts/`
和 `RELEASE-METADATA.txt`。安装到系统路径：

```sh
sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo
```

版本元数据、打包字段和解包验收见 [docs/RELEASE.md](docs/RELEASE.md)。

### 3.2 从源码构建

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

CGO_ENABLED=0 go build -trimpath -o bin/fwdstack ./cmd/fwdstack
CGO_ENABLED=0 go build -trimpath -o bin/fwdstack-demo ./cmd/fwdstack-demo
```

也可以直接构建到当前目录：

```sh
CGO_ENABLED=0 go build -o fwdstack ./cmd/fwdstack
./fwdstack -version
```

源码构建默认输出版本 `0.7.0-dev (commit none, built unknown)`；发布归档由
`scripts/release.sh` 注入真实版本、commit 和构建时间。

### 3.3 交叉编译 Windows / Android

```sh
# Windows amd64（需要与 exe 同架构的 wintun.dll 才能创建适配器）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  go build -trimpath -o dist/fwdstack.exe ./cmd/fwdstack

# Android arm64（在 App 内嵌 Go 代码，通过 VpnService fd 接入）
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./...
```

Windows 的 DLL 放置方式、Android 的 `VpnService.establish()` / `detachFd()`
接入方式见 [docs/INSTALL.md](docs/INSTALL.md) 与
[docs/PLATFORMS.md](docs/PLATFORMS.md)。

### 3.4 构建后自检

```sh
CGO_ENABLED=0 go run ./cmd/fwdstack -version
CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info
```

`-version` 输出一行版本；`-platform-info` 会打印 `goos`、`goarch`、`cgo`、
`tun_backend`、`vnet_hdr`、`privileges`、`config_dir`、`state_dir` 和
`shutdown_signals`。Linux 预期形如（目录随环境变化）：

```text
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

`cgo=false` 是发布冒烟的硬要求；如果显示 `cgo=true`，说明构建时没有设置
`CGO_ENABLED=0`。目录不符合预期时，用 `FWDSTACK_CONFIG_DIR` /
`FWDSTACK_STATE_DIR` 覆盖。

## 4. 配置

### 4.1 配置文件

部署配置是单文件 YAML/JSON，加载时补默认值并做聚合校验。路由使用不可变快照
上的最长前缀索引。字段、默认值、`ifaces`/`routes`/`conntrack`/`nat`/`tcp`
示例见 [docs/CONFIG.md](docs/CONFIG.md)，示例文件在
[examples/fwdstack.yaml](examples/fwdstack.yaml)。

当前支持的主要配置段：

- `ifaces[]`：接口名、MTU、地址、队列；
- `routes[]`：最长前缀路由、网关、metric；
- `icmp`、`tcp`：本地应答限速与 native TCP 参数；
- `conntrack`、`nat`、`queues[]`、`port_map[]`：契约已定义，运行时仍是 stub。

### 4.2 校验与打印有效配置

```sh
$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
fwdstack: configuration OK (examples/fwdstack.yaml)

$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
```

`-print-config` 输出应用默认值后的完整配置，可直接作为新部署的模板。

校验失败时退出码为 1，stderr 以 `fwdstack: invalid configuration:` 开头并一次
列出全部问题：

```sh
$ fwdstack -config bad.yaml -check-config
fwdstack: config bad.yaml: invalid configuration:
  - log_level: unsupported level "verbose" (want debug, info, warn or error)
  - tcp.max_conns: must be > 0
```

### 4.3 配置与状态目录

默认目录由平台决定（Linux 为 `~/.config/fwdstack` 与
`~/.local/state/fwdstack`；Windows 为 `%AppData%\fwdstack` 与
`%LocalAppData%\state\fwdstack`）。可用环境变量覆盖：

```sh
export FWDSTACK_CONFIG_DIR=/etc/fwdstack
export FWDSTACK_STATE_DIR=/var/lib/fwdstack
```

配置格式严格：未知字段、错误枚举和不合法范围都会在一次校验中全部报告。

## 5. 启动

### 5.1 当前可用的启动模式

当前 CLI 是**单命令 + 模式 flag**，没有子命令。每个模式都可直接用
`CGO_ENABLED=0 go run ./cmd/fwdstack ...`（源码）或 `./fwdstack ...`
（已构建）运行。

| 模式 | 命令 | 退出码 | 输出 |
|---|---|---:|---|
| 帮助 | `fwdstack -h` / `fwdstack --help` | 0 | usage 到 stderr |
| 版本 | `fwdstack -version` | 0 | 一行版本到 stdout |
| 平台信息 | `fwdstack -platform-info` | 0 | `key=value` 到 stdout |
| 校验配置 | `fwdstack -config <file> -check-config` | 0/1 | 成功一行到 stdout，错误到 stderr |
| 打印有效配置 | `fwdstack -config <file> -print-config` | 0/1 | YAML 到 stdout |
| 默认启动 | `fwdstack -config <file>` | 1 | 校验后报告数据面未实现 |
| 用法错误 | 缺 `-config`、未知参数、`-check-config` 与 `-print-config` 同用 | 2 | usage/错误到 stderr |

### 5.2 默认启动的预期行为

加载并校验配置后，当前二进制会明确报告数据面尚未实现：

```sh
$ fwdstack -config examples/fwdstack.yaml
fwdstack: data plane is not implemented in this build; use -check-config or -print-config
$ echo $?
1
```

这不是故障，而是当前版本的边界。需要真实数据面时，使用 §6 的测试、验收脚本，
或把 `internal/*` 包嵌入自己的程序（见 §5.4）。

### 5.3 真实 TUN 三路径 demo

需要 root 和 `/dev/net/tun`。脚本会建立 TUN、跑通 ICMP echo、UDP echo 和
TCP 代理，并写入 `out/e2e-baseline.json`：

```sh
sudo ./scripts/e2e-product.sh
```

断言、失败排查和基线字段见 [docs/E2E.md](docs/E2E.md)。这一步验证的是“真实
TUN 上的三条路径”，不等于生产容量承诺。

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

### 5.5 daemon 尚未实现

完整 daemon 的拓扑、启动顺序、systemd 草案和上线检查见
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。在 `forward.Engine` 总装完成前，
不要把 `cmd/fwdstack` 当作生产转发服务。

## 6. 验证与冒烟

### 6.1 提交前最小自检

以下命令都不需要 root/TUN：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./...
./scripts/smoke-xplat.sh
./scripts/chaos-drill.sh
```

发布前再跑归档与真实 TUN 验收：

```sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
sudo ./scripts/e2e-product.sh
```

也可以一条命令完成构建、冒烟、真实 TUN 三路径和报告：

```sh
sudo ./scripts/release-e2e.sh
```

阶段、环境变量和最近一次实跑记录见 [docs/release-e2e.md](docs/release-e2e.md)。

### 6.2 验证脚本一览

| 入口 | 覆盖内容 | 需要 root/TUN |
|---|---|---|
| `go test ./...` | 单元、契约、性能门禁 | 否 |
| `./scripts/smoke-xplat.sh` | 四目标交叉编译、平台身份、darwin/android 产物隔离、IPv4/IPv6/扩展头契约、宿主二进制与配置校验 | 否 |
| `./scripts/cross-check.sh` | 只做非宿主目标构建与测试二进制编译 | 否 |
| `./scripts/chaos-drill.sh` | 确定性断连/抖动/磁盘满演练、降级与告警 | 否 |
| `./scripts/release.sh` | 构建 Linux tar.gz、SHA-256、解包后二进制与示例配置验收 | 否 |
| `./scripts/e2e-product.sh` | 真实 TUN ICMP/UDP/TCP 三路径 | 是 |
| `./scripts/release-e2e.sh` | 发布前一键 E2E（构建→冒烟→示例拓扑→报告） | 是 |

`go test ./...` 中的性能门禁使用 Linux 校准的 ns/op 预算；共享 CI runner 通过
`FWDSTACK_PERF_SCALE=2` 放宽时间预算，B/op 和 allocs/op 仍保持精确。

### 6.3 跨平台冒烟与验证状态

最新复核：**2026-12-14，`origin/main@91fc152`（P39 文档迭代期间）**。Linux
本机执行 `./scripts/smoke-xplat.sh` 通过，关键结果：

```text
smoke-xplat: darwin profile matrix OK (ICMP/UDP/TCP >= 2 each)
smoke-xplat: IPv6 profile matrix OK (10 cases x 4 targets = 40 leaves)
smoke-xplat: darwin/arm64 binary identity OK
smoke-xplat: darwin/amd64 binary identity OK
smoke-xplat: android/arm64 binary identity OK
smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 extension header assertions OK (>= 2 each on linux+darwin+android+windows)
smoke-xplat: VERSION=0.7.0
smoke-xplat: backend identity OK (linux/amd64, cgo=false)
smoke-xplat: host binary and config validation OK (fwdstack 0.7.0-dev (commit none, built unknown))
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

本次复核的 IPv6 矩阵为 40/40 叶子、IPv6 分层 24/24、扩展头 24/24；Linux 为
原生 PASS；macOS/Windows/Android 为 Linux 上的模拟 target PASS，原生执行仍为
**NATIVE-ONLY**。真实 TUN（LX-07–LX-10）本次未复跑，沿用此前 root 环境的
实跑记录。逐用例状态、环境、命令和未原生验证原因见
[docs/xplat-smoke.md](docs/xplat-smoke.md)。

### 6.4 验证报告与基线

| 报告 / 产物 | 内容 |
|---|---|
| [docs/benchmarks.md](docs/benchmarks.md) | P1/P2/P5/P8/P17/P20/P24/P25/P27/P29/P31/P32/P33/P34/P35/P36/P37/P38 基准方法、当前数字与自动回归门禁；P8 覆盖 1/16/128/1024 条规则与 1–20 worker 并发梯度，P37 给出整数键分桶的路由 Lookup/转发前后对比（§28），P38 补 UDP deliver-read/egress 的 IPv4/IPv6 吞吐与时延 3×5 表（§29） |
| [docs/E2E.md](docs/E2E.md) + [docs/e2e-baseline.json](docs/e2e-baseline.json) | 真实 TUN ICMP/UDP/TCP 三路径验收方法，以及仓库内提交的参考基线 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟用例清单、本机实跑结果与原生补跑约定；P36 复验 40/24/24 条叶子，P39 在 `main@91fc152` 上复核四目标矩阵与产物身份 |
| [docs/CHAOS.md](docs/CHAOS.md) + `scripts/chaos-drill.sh` | P7 确定性断连/抖动/磁盘满演练、降级决策与告警接入点 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单、证据命令与签收表 |
| [docs/release-e2e.md](docs/release-e2e.md) + `scripts/release-e2e.sh` | 发布前一键 E2E（构建→冒烟→示例拓扑→报告）的阶段、报告字段与实跑记录 |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 端点表（15 个 CLI + 10 个库级）、退出码、输出流向与兼容性变更流程 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |

本地复跑入口：`go test ./...`（含性能门禁）、`./scripts/chaos-drill.sh`、
`sudo ./scripts/e2e-product.sh`（写入 `out/e2e-baseline.json`，不覆盖提交的
`docs/e2e-baseline.json`），或发布前一次性运行 `sudo ./scripts/release-e2e.sh`。
完整分类索引见 [docs/README.md](docs/README.md)。

### 6.5 性能基准

基准不会由 `go test ./...` 自动触发：

```sh
go test ./bench/ -run '^$' -bench . -benchmem
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem
```

方法与当前数字见 [docs/benchmarks.md](docs/benchmarks.md)；基准使用假时钟和
内存 sink，不能替代真实 TUN/网卡压测。

## 7. 常见问题

排障先做两件事：确认平台后端，确认配置能过校验。多数“跑不起来”都能在这两
步定位。

```sh
CGO_ENABLED=0 ./fwdstack -platform-info
./fwdstack -config <file> -check-config
```

`-platform-info` 的 `tun_backend` / `vnet_hdr` / `privileges` 能直接区分
Linux TUN、Windows Wintun 和 Android VpnService fd，以及当前是否具备打开 TUN
的权限。配置错误会一次性列出全部问题，退出码为 1。

常见症状与入口：

| 症状 | 先检查 | 详细说明 |
|---|---|---|
| `open /dev/net/tun: no such file or directory` | `tun` 模块、`/dev/net/tun` 是否存在 | [FAQ Q10](docs/FAQ.md) |
| `TUNSETIFF: operation not permitted` | 是否 root 或有 `CAP_NET_ADMIN` | [FAQ Q11](docs/FAQ.md) |
| Windows `open wintun adapter: ...` | `wintun.dll` 是否同架构、是否管理员 | [PLATFORMS §4](docs/PLATFORMS.md) |
| Android `FromVpnService` 失败 | fd 是否来自 `establish()`、是否已 `detachFd()` | [PLATFORMS §5](docs/PLATFORMS.md) |
| 配置校验失败 | 字段名、枚举值、数值范围 | [CONFIG.md](docs/CONFIG.md)、[FAQ](docs/FAQ.md) |
| `data plane is not implemented` | 这是当前版本的预期输出，不是故障 | [FAQ Q1](docs/FAQ.md) |
| TCP 握手超时、`ErrNoSink`、`ErrNoConn` | 入站注入、sink 和连接元组 | [FAQ §4](docs/FAQ.md)、[TCP-TERM.md](docs/TCP-TERM.md) |
| `-L/-R` 配了却没监听 | 端口映射仍是 stub | [FAQ Q25](docs/FAQ.md) |
| 没有 trace 输出 | trace 路径、写权限、磁盘满降级 | [TRACE.md](docs/TRACE.md)、[RELIABILITY.md](docs/RELIABILITY.md) |
| 基准数字和生产对不上 | 基准使用假时钟和内存 sink | [benchmarks.md](docs/benchmarks.md)、[FAQ Q28](docs/FAQ.md) |

报告问题前建议附上：`fwdstack -version`、`fwdstack -platform-info`、
`-check-config` 的完整输出、触发命令和 stderr。完整问答见
[docs/FAQ.md](docs/FAQ.md)；文档与实现不一致时按 [FAQ Q34](docs/FAQ.md) 记录。

## 8. 升级与卸载

### 8.1 Linux

归档安装直接覆盖二进制；升级前先确认当前版本：

```sh
fwdstack -version
sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo
```

卸载：

```sh
sudo rm -f /usr/local/bin/fwdstack /usr/local/bin/fwdstack-demo
rm -rf ~/.config/fwdstack ~/.local/state/fwdstack   # 确认不再需要配置/状态后
```

### 8.2 Windows

停止进程后替换 `fwdstack.exe` 和同架构 `wintun.dll` 即可升级；回滚就是恢复
上一份文件。卸载时删除安装目录以及 `%AppData%\fwdstack`、
`%LocalAppData%\state\fwdstack`。当前没有 MSI/ZIP 安装包或服务安装器。

### 8.3 Android

在 App 内关闭 VPN、释放 fd，再移除嵌入的 Go 库；不需要 root 清理。升级时
注意 `VpnService.establish()` 与 `protect()` 的配对，以及网络重建后
`ReplaceFD` 的 fd 所有权。完整步骤见 [docs/INSTALL.md §7](docs/INSTALL.md)。

## 9. 参考链接

### 9.1 文档索引

| 文档 | 内容 |
|---|---|
| [docs/README.md](docs/README.md) | 文档总索引：入门、运维、设计、验证报告与项目记录 |
| [docs/INSTALL.md](docs/INSTALL.md) | Linux tar.gz/源码、Windows Wintun、Android VpnService fd 安装、升级与卸载 |
| [docs/CONFIG.md](docs/CONFIG.md) | 配置格式、默认值、校验规则、CLI 与 Go API |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 契约：15 个 CLI 端点与 10 个库级端点的退出码、输出流向、配置严格性与兼容性变更流程 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |
| [docs/PRODUCT-GAPS.md](docs/PRODUCT-GAPS.md) | 阶段 5 产品完成度盘点与本阶段选择 |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | 部署/运行指南、TUN 与权限、目标启动顺序 |
| [docs/PLATFORMS.md](docs/PLATFORMS.md) | Linux/Windows/Android TUN 后端、安装、路径/权限/信号差异与 CI 矩阵 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟清单、实跑记录与原生补跑约定 |
| [docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md) | TCP 终结、`-L/-R`、TCP 参数配置示例 |
| [docs/FAQ.md](docs/FAQ.md) | 常见问题与故障排查 |
| [docs/TCP-TERM.md](docs/TCP-TERM.md) | native TCP 状态机、指标、追踪与基准 |
| [docs/TRACE.md](docs/TRACE.md) | tracekit 事件与 NDJSON 查询 |
| [docs/RELIABILITY.md](docs/RELIABILITY.md) | 断连、超时、坏包、重试的可靠性契约与测试 |
| [docs/benchmarks.md](docs/benchmarks.md) | 基准方法、当前数字、门禁复校准与回归基线 |
| [docs/E2E.md](docs/E2E.md) | 真实 TUN 三路径验收、断言与基线 |
| [docs/RELEASE.md](docs/RELEASE.md) | 版本元数据、tar.gz 打包、校验和与安装 |
| [docs/RELEASE-NOTES-xplat.md](docs/RELEASE-NOTES-xplat.md) | P15 跨平台发布说明、产物边界与验证矩阵 |
| [docs/CHAOS.md](docs/CHAOS.md) | 混沌演练、降级策略、告警接入点与 staging 故障注入 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单与签收表 |
| [docs/DESIGN.md](docs/DESIGN.md) | 总体设计与决策记录 |
| [docs/coordinator/00-overview.md](docs/coordinator/00-overview.md) | 阶段划分、门槛与协调者决策记录 |

### 9.2 仓库结构

```text
cmd/fwdstack/              配置检查 CLI（daemon 尚未总装）
cmd/fwdstack-demo/         真实 TUN 三路径验收 demo
examples/                  可直接校验的示例配置
internal/tunio/            平台 TUN 适配（Linux TUN / Windows Wintun / Android VpnService fd）
internal/pkt/              包缓冲与池
internal/ip/               IP 解析、校验和、分片重组
internal/route/            路由表
internal/icmp/             ICMP 本地处理
internal/udp/              UDP 本地复用器
internal/tcpterm/          TCP 终结抽象
internal/tcpterm/native/   自研 TCP 终结层
internal/tcpterm/gvisor/   gVisor adapter（stub）
internal/conntrack/        连接跟踪（stub）
internal/nat/              NAT44（stub）
internal/portmap/          -L/-R 端口映射（stub）
internal/forward/          转发总装（stub）
internal/queue/            出口队列接口（stub）
internal/trace/            tracekit 封装与磁盘满降级
internal/alert/            告警模型、fanout、去重与 trace 接入点
internal/resilience/       故障信号到降级动作/告警的策略层
internal/chaos/            确定性故障注入链路与演练
internal/version/          版本、commit、构建时间元数据
bench/                     跨包基准
scripts/                   发布打包、真实 TUN 验收、跨平台冒烟与混沌演练
docs/                      设计与使用文档
```

### 9.3 参与开发

- 设计基线见 [docs/DESIGN.md](docs/DESIGN.md)。
- 提交前至少运行 `go build ./... && go vet ./... && go test ./...`。
- 数据面改动请附基准前后对比，具体方法见
  [docs/benchmarks.md](docs/benchmarks.md)。

# fwdstack

fwdstack 是一个面向 Linux TUN、Windows Wintun 与 Android VpnService 的 Go 用户态
L3/L4 网络栈。它把 IP
解析/校验、IPv4 分片重组、路由、ICMP/UDP 本地处理、TCP 终结，以及规划中的
conntrack/NAT44/端口映射拆成可独立测试的内部包，目标是在单个进程内完成手机
VPN、边缘网关或容器网络的数据面。

> **当前状态（2026-12-13，阶段 8，0.7.0）**
>
> IP、路由、ICMP、UDP、TUN 和 native TCP 终结等数据面算子已经有实现和测试；
> 配置加载、默认值、聚合校验和 CLI 配置检查已经可用；P6 补齐了版本元数据、
> tar.gz 发布归档、SHA-256 校验和真实 TUN 三路径验收；P7 增加节点断连、
> 网络抖动、磁盘满的确定性混沌演练、降级决策、告警接入点和 GA 发布检查清单；
> P8 增加 1/16/128/1024 条规则与 1–20 worker 的转发决策基准，把
> `route.Lookup` 的规模衰减固化为可回归指标；P20 将 `route.Lookup` 改为
> 不可变快照上的最长前缀索引，1024 条规则下单 worker 从 8.6 µs 降到约
> 104 ns；W-40/P15 增加 Windows Wintun、Android VpnService fd、跨平台冒烟和
> 三平台安装文档。
> 但 `forward.Engine`、`conntrack`、`nat`、`hostpath`、`portmap`、`queue` 仍是
> stub。**当前版本还不能作为完整的转发守护进程运行，但已经可以在启动前严格
> 校验部署配置、对 ICMP/UDP/TCP 做端到端验收、复跑性能门禁，并验证主要故障
> 的降级路径。**

本文按一条真实用户旅程组织：

1. **安装**：选平台、拿产物、确认能运行。
2. **首次连接与自检**：构建、校验配置、确认平台后端、跑冒烟。
3. **核心转发场景**：本地 ICMP/UDP/TCP、真实 TUN 三路径、TCP 终结嵌入、故障演练。
4. **排障**：从 `-platform-info` 和常见症状快速定位问题。

不想按顺序读可以直接跳 [CLI 速查与示例](#cli-速查与示例) 或
[现在能用什么](#现在能用什么)。

## 1. 安装

要求 Go 1.22+。TUN 相关代码支持 Linux、Windows（Wintun）和 Android
（VpnService fd）；打开/配置 TUN 通常需要 root 或 `CAP_NET_ADMIN`，仅做配置
校验不需要。完整步骤、升级与卸载见 [docs/INSTALL.md](docs/INSTALL.md)，平台
差异与限制见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。

| 平台 | 推荐方式 | 产物 | 权限 |
|---|---|---|---|
| Linux | 解包官方 `tar.gz`，或从源码构建 | `fwdstack-<version>-linux-amd64.tar.gz` / `linux-arm64` | TUN 需要 root 或 `CAP_NET_ADMIN`；配置校验不需要 |
| Windows | 从源码构建 `fwdstack.exe`，与同架构 `wintun.dll` 放在一起 | 源码/CI 产物；暂无 MSI/ZIP | 创建 Wintun 适配器通常需要 Administrator；配置校验不需要 |
| Android | 在 App 内嵌 Go 库，通过 `VpnService` fd 接入 | 源码/CI 编译验证；暂无 AAR | 不需要 root，由系统 `VpnService` 授权控制 |

Linux 从源码构建并安装到当前目录：

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack
go build -o fwdstack ./cmd/fwdstack
./fwdstack -version
```

安装后先用两个只读命令确认后端：

```sh
./fwdstack -version
./fwdstack -platform-info
```

`-platform-info` 会打印 `goos`、`goarch`、`cgo`、`tun_backend`、
`vnet_hdr`、`privileges`、`config_dir`、`state_dir` 和 `shutdown_signals`。
目录不符合预期时，用 `FWDSTACK_CONFIG_DIR` / `FWDSTACK_STATE_DIR` 覆盖。

## 2. 首次连接与自检

首次“连接”指把本地工具链、配置和平台后端接通。下面除 `sudo` 步骤外都不需要
root/TUN；P10 文档巡检已在 2026-12-12（commit `194c431`）按顺序完整走通这些
命令。

先构建并跑全量测试：

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

go build ./...
go vet ./...
go test ./...
```

再校验示例配置，确认真实配置能被加载、补默认值并通过聚合校验：

```sh
$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
fwdstack: configuration OK (examples/fwdstack.yaml)

$ go run ./cmd/fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
```

`-print-config` 输出应用默认值后的完整配置，可直接作为新部署的模板；格式、
默认值和校验规则见 [docs/CONFIG.md](docs/CONFIG.md)。

确认当前平台后端（输出形如，目录随环境变化）：

```sh
$ go run ./cmd/fwdstack -platform-info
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

最后跑跨平台冒烟和发布归档校验：

```sh
./scripts/smoke-xplat.sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
```

以上五步（构建/测试、配置校验、跨平台冒烟、发布归档、混沌演练）是每次提交前
的最小自检。发布前还可以直接跑一条命令，把构建、冒烟、真实 TUN 三路径和报告
一次做完：

```sh
sudo ./scripts/release-e2e.sh
```

阶段、环境变量和最近一次实跑记录见 [docs/release-e2e.md](docs/release-e2e.md)。

> 提供配置但不给 `-check-config`/`-print-config` 时，CLI 会校验后报告转发
> 数据面尚未实现；当前请把 fwdstack 当作库来使用，或运行测试/基准/验收脚本。

## 3. 核心转发场景

当前版本能验证的场景都围绕“把包送进数据面算子并观察结果”。下面按从易到难
排列：本地包处理 → 真实 TUN 三路径 → 把 TCP 终结嵌入程序 → 故障演练。

### 3.1 本地 ICMP/UDP/TCP

不需要 TUN，直接用包级测试覆盖 ICMP 应答、UDP 本地交付与 TCP 握手/流：

```sh
go test ./internal/icmp ./internal/udp ./internal/tcpterm/native -count=1
go test ./internal/contracts -run 'TestXplat' -count=1
```

跨平台转发语义、IPv4/IPv6 分层和协议对照矩阵见
[docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md)；TCP 状态机与指标见
[docs/TCP-TERM.md](docs/TCP-TERM.md)。

### 3.2 真实 TUN 三路径验收

需要 root 和 `/dev/net/tun`。脚本会建立 TUN、跑通 ICMP echo、UDP echo 和
TCP 代理，并写入 `out/e2e-baseline.json`：

```sh
sudo ./scripts/e2e-product.sh
```

断言、失败排查和基线字段见 [docs/E2E.md](docs/E2E.md)。这一步验证的是“真实
TUN 上的三条路径”，不等于生产容量承诺。

### 3.3 把 native TCP 终结嵌入你的程序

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

### 3.4 配置与路由

部署配置是单文件 YAML/JSON，加载时补默认值并做聚合校验。路由使用不可变快照
上的最长前缀索引。字段、默认值、`ifaces`/`routes`/`conntrack`/`nat`/`tcp`
示例见 [docs/CONFIG.md](docs/CONFIG.md)，示例文件在
[examples/fwdstack.yaml](examples/fwdstack.yaml)。

### 3.5 故障演练与降级

不需要 root/TUN。脚本确定性覆盖节点断连、网络抖动和磁盘满，并验证降级动作、
告警去重和 trace 内存回退：

```sh
./scripts/chaos-drill.sh
```

staging 的 `tc netem`、TUN down 和受限 tmpfs 步骤见
[docs/CHAOS.md](docs/CHAOS.md)。

## 4. 排障

排障先做两件事：确认平台后端，确认配置能过校验。多数“跑不起来”都能在这两
步定位。

```sh
./fwdstack -platform-info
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

## CLI 速查与示例

当前 CLI 是**单命令 + 模式 flag**，没有子命令。每个模式都可直接用
`go run ./cmd/fwdstack ...`（源码）或 `./fwdstack ...`（已构建）运行。

| 模式 | 命令 | 退出码 | 输出 |
|---|---|---:|---|
| 帮助 | `fwdstack -h` / `fwdstack --help` | 0 | usage 到 stderr |
| 版本 | `fwdstack -version` | 0 | 一行版本到 stdout |
| 平台信息 | `fwdstack -platform-info` | 0 | `key=value` 到 stdout |
| 校验配置 | `fwdstack -config <file> -check-config` | 0/1 | 成功一行到 stdout，错误到 stderr |
| 打印有效配置 | `fwdstack -config <file> -print-config` | 0/1 | YAML 到 stdout |
| 默认启动 | `fwdstack -config <file>` | 1 | 校验后报告数据面未实现 |
| 用法错误 | 缺 `-config`、未知参数、`-check-config` 与 `-print-config` 同用 | 2 | usage/错误到 stderr |

帮助：

```sh
$ fwdstack -h
usage: fwdstack -config <file> [-check-config|-print-config]
       fwdstack -version
       fwdstack -platform-info
...
examples:
  fwdstack -config examples/fwdstack.yaml -check-config
  fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
  fwdstack -version
  fwdstack -platform-info
```

版本：

```sh
$ fwdstack -version
fwdstack 0.7.0-dev (commit none, built unknown)
```

源码构建默认是 `0.7.0-dev (commit none, built unknown)`；发布归档由
`scripts/release.sh` 注入真实版本、commit 和构建时间，见
[docs/RELEASE.md](docs/RELEASE.md)。

平台信息：

```sh
$ fwdstack -platform-info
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

校验配置：

```sh
$ fwdstack -config examples/fwdstack.yaml -check-config
fwdstack: configuration OK (examples/fwdstack.yaml)
```

校验失败时退出码为 1，stderr 以 `fwdstack: invalid configuration:` 开头并一次
列出全部问题：

```sh
$ fwdstack -config bad.yaml -check-config
fwdstack: config bad.yaml: invalid configuration:
  - log_level: unsupported level "verbose" (want debug, info, warn or error)
  - tcp.max_conns: must be > 0
```

打印有效配置：

```sh
$ fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml
$ head -n 5 effective.yaml
ifaces:
  - name: tun0
    mtu: 1500
    addrs:
      - 10.0.0.1/24
```

默认启动（当前版本预期失败）：

```sh
$ fwdstack -config examples/fwdstack.yaml
fwdstack: data plane is not implemented in this build; use -check-config or -print-config
$ echo $?
1
```

用法错误：

```sh
$ fwdstack -check-config
fwdstack: -config is required with -check-config or -print-config
$ fwdstack -config a.yaml -check-config -print-config
fwdstack: -check-config and -print-config are mutually exclusive
$ fwdstack -nope
flag provided but not defined: -nope
```

完整的端点级契约（15 个 CLI 端点、退出码、stdout/stderr 归属）见
[docs/api-contract.md](docs/api-contract.md)，配置字段见
[docs/CONFIG.md](docs/CONFIG.md)。

## 现在能用什么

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

## 部署

目标部署形态、环境准备、权限、systemd 草案和当前可执行的验证步骤见
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。跨平台安装与升级见
[docs/INSTALL.md](docs/INSTALL.md)，平台差异见
[docs/PLATFORMS.md](docs/PLATFORMS.md)。

## 验证报告与基线

| 报告 / 产物 | 内容 |
|---|---|
| [docs/benchmarks.md](docs/benchmarks.md) | P1/P2/P5/P8/P17/P20/P24/P25/P27/P29/P31/P32/P33/P34/P35/P36/P37/P38 基准方法、当前数字与自动回归门禁；P8 覆盖 1/16/128/1024 条规则与 1–20 worker 并发梯度，P17 记录门禁复校准与 xplat smoke，P20 记录路由索引前后对比，P24 补 IPv6 转发/并发/纯查找数字，P25 复跑数据面全组并确认无 >10% 回归，P27 与 P25 对比并补 IPv6 扩展头/ICMPv6/UDPv6 场景，P29 以 3×5 复测转发路径并与 P27 对比，P31 在 b4a1170 上刷新全组与 IPv6 场景，P32 在 4d80374 上再次复跑全组并核对 P31 之后的环比，P33 在 8d51ca2 上刷新转发路径三场景（固定单核/20 worker/IPv6 梯度），并在 bd450c0 上复跑全组作为发布候选基线，P34 复跑 37 项并补 IPv6 扩展头链深度与 /128 主机路由边缘基准，P35 在 6d856f8 上复跑 37 项，P36 在 578ca14 上再次复跑 37 项、恢复 §24 边缘基准并新增 /64+/128 混合前缀用例，P37 把路由查找改为整数键分桶并给出 Lookup/转发/20 worker 前后对比（§28），P38 补 UDP deliver-read/egress 的 IPv4/IPv6 吞吐与时延 3×5 表（§29） |
| [docs/E2E.md](docs/E2E.md) + [docs/e2e-baseline.json](docs/e2e-baseline.json) | 真实 TUN ICMP/UDP/TCP 三路径验收方法，以及仓库内提交的参考基线 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟用例清单、本机实跑结果与原生补跑约定；P32 增加 IPv6 三平台对照矩阵、Android 产物身份与 VpnService 编译冒烟，P33 扩到四 target 并补 Packet Too Big/坏长度用例，P35 收紧逐 target 计数，P36 复验 40/24/24 条叶子并记录证据路径 |
| [docs/CHAOS.md](docs/CHAOS.md) + `scripts/chaos-drill.sh` | P7 确定性断连/抖动/磁盘满演练、降级决策与告警接入点 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单、证据命令与签收表 |
| [docs/release-e2e.md](docs/release-e2e.md) + `scripts/release-e2e.sh` | 发布前一键 E2E（构建→冒烟→示例拓扑→报告）的阶段、报告字段与实跑记录 |
| [docs/api-contract.md](docs/api-contract.md) | P31 核心 API 端点表（15 个 CLI + 10 个库级）、退出码、输出流向与兼容性变更流程 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |

本地复跑入口：`go test ./...`（含性能门禁）、`./scripts/chaos-drill.sh`、
`sudo ./scripts/e2e-product.sh`（写入 `out/e2e-baseline.json`，不覆盖提交的
`docs/e2e-baseline.json`），或发布前一次性运行 `sudo ./scripts/release-e2e.sh`。
完整分类索引见 [docs/README.md](docs/README.md)。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/README.md](docs/README.md) | 文档总索引：入门、运维、设计、验证报告与项目记录 |
| [docs/INSTALL.md](docs/INSTALL.md) | Linux tar.gz/源码、Windows Wintun、Android VpnService fd 安装与升级 |
| [docs/CONFIG.md](docs/CONFIG.md) | 配置格式、默认值、校验规则、CLI 与 Go API |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 契约：15 个 CLI 端点与 10 个库级端点的退出码、输出流向、配置严格性与兼容规则 |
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
| [docs/RELEASE.md](docs/RELEASE.md) | 版本元数据、tar.gz 打包、校验和与安装；P33 增补功能边界与平台支持矩阵，P34 补候选后的 IPv6 边缘加固范围 |
| [docs/RELEASE-NOTES-xplat.md](docs/RELEASE-NOTES-xplat.md) | P15 跨平台发布说明、产物边界与验证矩阵 |
| [docs/CHAOS.md](docs/CHAOS.md) | 混沌演练、降级策略、告警接入点与 staging 故障注入 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单与签收表 |
| [docs/DESIGN.md](docs/DESIGN.md) | 总体设计与决策记录 |
| [docs/coordinator/00-overview.md](docs/coordinator/00-overview.md) | 阶段划分、门槛与协调者决策记录 |

## 仓库结构

```
cmd/fwdstack/              配置检查 CLI（daemon 尚未总装）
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
scripts/                   发布打包、真实 TUN 验收与混沌演练
docs/                      设计与使用文档
```

## 已知限制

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

## 参与开发

- 设计基线见 [docs/DESIGN.md](docs/DESIGN.md)。
- 提交前至少运行 `go build ./... && go vet ./... && go test ./...`。
- 数据面改动请附基准前后对比，具体方法见
  [docs/benchmarks.md](docs/benchmarks.md)。

# fwdstack

fwdstack 是一个面向 Linux TUN、Windows Wintun 与 Android VpnService 的 Go
用户态 L3/L4 网络栈。它把 IP 解析/校验、IPv4 分片重组、路由、ICMP/UDP 本地
处理、TCP 终结，以及规划中的 conntrack/NAT44/端口映射拆成可独立测试的内部包，
目标是在单个进程内完成手机 VPN、边缘网关或容器网络的数据面。

> **当前状态（2026-12-14，0.7.0，基线 `main@91fc152`）**
>
> IP、路由、ICMP、UDP、TUN 和 native TCP 终结等数据面算子已经有实现和测试；
> 配置加载、默认值、聚合校验、CLI 配置检查和平台后端确认可用；P6/P7 的版本
> 元数据、发布归档、真实 TUN 三路径验收、确定性混沌演练和 GA 检查清单仍有效；
> P8 的转发决策基准、P20/P37 的路由查找索引优化和 P38 的 UDP 数据路径基准
> 提供了可回归的性能基线。
>
> 但 `forward.Engine`、`conntrack`、`nat`、`hostpath`、`portmap`、`queue`、
> `stats` 仍是接口或 stub。**当前版本还不能作为完整的转发守护进程运行**；
> 可做的是严格校验部署配置、确认平台 TUN 后端、对 ICMP/UDP/TCP 做端到端验收、
> 复跑性能门禁，以及验证主要故障的降级路径。

本文按部署旅程组织：

1. **快速开始**：最短路径确认工具链和配置能跑通。
2. **安装与依赖**：选平台、拿产物、确认运行前提。
3. **最小可用配置**：写一份能通过校验的配置。
4. **启动与验证**：理解当前启动行为，跑本机自检和真实 TUN 验收。
5. **生产部署**：明确哪些能上线、哪些还不能，以及上线前门禁。
6. **运维与观测**：trace、统计、降级、混沌演练和基准。
7. **故障排查**：从平台信息和常见症状定位问题。
8. **参考**：CLI、当前能力、验证报告、文档索引、仓库结构和已知限制。

## 1. 快速开始

要求 Go 1.22+，不需要 cgo。以下命令在仓库根目录执行：

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

go build ./...
go test ./...
CGO_ENABLED=0 go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info
```

> 共享主机或虚拟机上，`go test ./...` 的 ns/op 性能门禁可能受宿主负载影响；
> CI 使用 `FWDSTACK_PERF_SCALE=2 go test ./...` 放宽时间预算，只想跑功能测试
> 时可用 `go test -short ./...`。B/op 和 allocs/op 始终精确检查。

配置校验成功时会看到：

```text
fwdstack: configuration OK (examples/fwdstack.yaml)
```

平台信息会打印 `goos`、`goarch`、`cgo`、`tun_backend`、`vnet_hdr`、
`privileges`、`config_dir`、`state_dir`、`shutdown_signals`。Linux 本机示例：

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

> 直接运行 `fwdstack -config <file>` 会先校验配置，随后以退出码 1 报告
> `data plane is not implemented in this build`。这是当前版本的预期行为，不是
> 安装故障；原因和完整验证路径见 [启动与验证](#4-启动与验证)。

下一步：按平台阅读 [安装与依赖](#2-安装与依赖)，或直接看
[docs/INSTALL.md](docs/INSTALL.md) 和 [docs/CONFIG.md](docs/CONFIG.md)。

## 2. 安装与依赖

### 2.1 运行前提

- Go 1.22+（`go.mod` 声明 `go 1.22`）。
- 全部实现可用 `CGO_ENABLED=0` 构建；Windows 通过 syscall 动态加载 Wintun，
  Android 使用 VpnService fd，不需要 cgo。
- 打开/配置 TUN 通常需要 root 或 `CAP_NET_ADMIN`；只做配置校验和单元测试
  不需要。
- Linux 需要 `/dev/net/tun` 与内核 `CONFIG_TUN`；容器内还要映射该设备并授予
  `NET_ADMIN`。

### 2.2 平台与产物

| 平台 | 推荐方式 | 产物 | 权限/限制 |
|---|---|---|---|
| Linux | 解包官方 `tar.gz`，或从源码构建 | `fwdstack-<version>-linux-amd64.tar.gz` / `linux-arm64` | TUN 需要 root 或 `CAP_NET_ADMIN`；配置校验不需要 |
| Windows | 从源码构建 `fwdstack.exe`，与同架构 `wintun.dll` 放在一起 | 源码/CI 产物；暂无 MSI/ZIP | 创建 Wintun 适配器通常需要 Administrator；配置校验不需要 |
| Android | 在 App 内嵌 Go 库，通过 `VpnService` fd 接入 | 源码/CI 编译验证；暂无 AAR | 不需要 root，由系统 `VpnService` 授权控制 |
| macOS | 可交叉编译，仅用于契约/构建验证 | 源码/CI 产物 | 树内没有 TUN 后端；`tunio.Open` 返回明确的不支持错误 |

完整安装、升级与卸载步骤见 [docs/INSTALL.md](docs/INSTALL.md)；平台差异、
Wintun DLL 和 VpnService fd 细节见 [docs/PLATFORMS.md](docs/PLATFORMS.md)；
发布归档与版本元数据见 [docs/RELEASE.md](docs/RELEASE.md)。

### 2.3 Linux 从源码构建

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

CGO_ENABLED=0 go build -trimpath -o bin/fwdstack ./cmd/fwdstack
CGO_ENABLED=0 go build -trimpath -o bin/fwdstack-demo ./cmd/fwdstack-demo

./bin/fwdstack -version
./bin/fwdstack -platform-info
```

源码构建的版本输出是：

```text
fwdstack 0.7.0-dev (commit none, built unknown)
```

发布归档由 `scripts/release.sh` 注入真实版本、commit 和构建时间。

### 2.4 Linux 官方 tar.gz

```sh
VERSION=0.7.0
sha256sum -c "fwdstack-${VERSION}-linux-amd64.tar.gz.sha256"
tar -xzf "fwdstack-${VERSION}-linux-amd64.tar.gz"
cd "fwdstack-${VERSION}-linux-amd64"

sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo

fwdstack -version
fwdstack -platform-info
fwdstack -config examples/fwdstack.yaml -check-config
```

### 2.5 目录与环境变量

`-platform-info` 打印的目录不符合预期时，用环境变量覆盖：

```sh
export FWDSTACK_CONFIG_DIR=/etc/fwdstack
export FWDSTACK_STATE_DIR=/var/lib/fwdstack
```

Windows 可用 `FWDSTACK_WINTUN_DLL` 指定 `wintun.dll` 路径；Android 由宿主
应用通过 `tunio.FromVpnService` 传入 fd。详见
[docs/PLATFORMS.md](docs/PLATFORMS.md)。

## 3. 最小可用配置

部署配置是单文件 YAML，也接受 JSON（YAML 1.2 的超集）。加载时会补默认值、
归一化枚举并做聚合校验；未知字段、多文档 YAML 和非法值会被拒绝。下面是一份
能通过校验的最小 Linux 配置：

```yaml
log_level: info

ifaces:
  - name: tun0
    addrs:
      - 10.0.0.1/24

routes:
  - dst: 10.0.0.0/24
    iface: tun0
```

校验并生成应用默认值后的有效配置：

```sh
CGO_ENABLED=0 go run ./cmd/fwdstack -config fwdstack.yaml -check-config
CGO_ENABLED=0 go run ./cmd/fwdstack -config fwdstack.yaml -print-config > effective.yaml
```

预期输出：

```text
fwdstack: configuration OK (fwdstack.yaml)
```

`effective.yaml` 会补上 `mtu: 1500`、conntrack/TCP 默认值、空 NAT 规则等，
可直接作为新部署模板。字段、默认值、校验规则和完整 `ifaces`/`routes`/
`conntrack`/`nat`/`tcp`/`queues`/`port_map` 示例见
[docs/CONFIG.md](docs/CONFIG.md)，完整示例文件在
[examples/fwdstack.yaml](examples/fwdstack.yaml)。

> 配置里可以写 `queue: fifo`、NAT 规则和 `port_map`，校验会通过，但对应运行时
> 仍是 stub：队列、NAT 和 `-L/-R` 端口映射尚未接通。不要用“配置校验成功”
> 推断“数据面可用”。

## 4. 启动与验证

### 4.1 当前启动行为

当前 CLI 是**单命令 + 模式 flag**，没有子命令，也没有可启动的 daemon。带
`-config` 的默认启动路径只做配置校验，然后明确退出：

```sh
$ CGO_ENABLED=0 go run ./cmd/fwdstack -config examples/fwdstack.yaml
fwdstack: data plane is not implemented in this build; use -check-config or -print-config
$ echo $?
1
```

要验证当前版本，请使用 `-check-config`、`-print-config`、`-platform-info`、
测试、冒烟脚本和 demo 验收，而不是启动一个转发服务。

### 4.2 本机自检（不需要 root/TUN）

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1

# 配置与平台后端
CGO_ENABLED=0 go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info

# 确定性混沌演练
./scripts/chaos-drill.sh

# 跨平台交叉编译 + 契约矩阵 + 宿主产物/配置校验
./scripts/smoke-xplat.sh

# 发布归档、SHA-256 与解包 smoke
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
```

`smoke-xplat.sh` 的结尾应类似：

```text
smoke-xplat: IPv6 profile matrix OK (10 cases x 4 targets = 40 leaves)
smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 extension header assertions OK (>= 2 each on linux+darwin+android+windows)
smoke-xplat: backend identity OK (linux/amd64, cgo=false)
smoke-xplat: host binary and config validation OK (fwdstack 0.7.0-dev (commit none, built unknown))
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

以上构建、测试、冒烟、发布和混沌命令已在 Linux/amd64、Go 1.23.1、
`CGO_ENABLED=0` 环境复核（P39，2026-12-14）。完整用例清单和逐平台状态见
[docs/xplat-smoke.md](docs/xplat-smoke.md)。

### 4.3 真实 TUN 三路径验收（需要 root）

需要 Linux、root、`/dev/net/tun`，并保证 `fwdst0`、`198.18.0.0/24` 和端口
18080/18081/19000 未被占用：

```sh
sudo ./scripts/e2e-product.sh
```

脚本会创建一个 TUN，跑通 ICMP echo、UDP echo 和 TCP 代理，并把结果写到
`out/e2e-baseline.json`（不会覆盖仓库内提交的
[docs/e2e-baseline.json](docs/e2e-baseline.json)）。断言、失败排查和基线字段
见 [docs/E2E.md](docs/E2E.md)。这一步验证的是“真实 TUN 上的三条路径”，不等于
生产容量承诺。

发布前还可以用一条命令串起构建、冒烟、真实 TUN 和报告：

```sh
sudo ./scripts/release-e2e.sh
```

阶段、环境变量和报告字段见 [docs/release-e2e.md](docs/release-e2e.md)。

### 4.4 嵌入式使用 native TCP 终结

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

包所有权、`-L/-R` 配置模型和更多示例见
[docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md)。

## 5. 生产部署

**当前版本不能作为生产转发守护进程部署。** `forward.Engine` 尚未总装，
conntrack/NAT/portmap/queue/stats 也未落地；`-config` 不会启动数据面。把
fwdstack 当转发器上线会得到“配置校验通过，但没有流量被处理”。

多节点/集群能力同样未实现：没有 daemon、节点间控制面、集群编排或高可用选主。
当前验证范围是单进程内的数据面算子、跨平台契约和部署前配置，不能按多节点
转发集群规划上线。

当前可用于生产相邻工作的部分：

| 能力 | 状态 | 用法 |
|---|---|---|
| 部署前配置校验 | 可用 | `fwdstack -config <file> -check-config` |
| 有效配置模板 | 可用 | `fwdstack -config <file> -print-config` |
| 平台/后端/权限确认 | 可用 | `fwdstack -platform-info` |
| Linux 发布归档 | 可用 | `./scripts/release.sh` + SHA-256 校验 |
| 真实 TUN 三路径验收 | 可用 | `sudo ./scripts/e2e-product.sh` |
| 嵌入式 native TCP 终结 | 可用 | 由调用方完成 TUN 收发和 `Inject` |
| 完整 daemon / 转发管线 | 未实现 | 见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) §6 的目标形态 |

上线前至少执行：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
./scripts/smoke-xplat.sh
./scripts/chaos-drill.sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
sudo ./scripts/e2e-product.sh
```

目标部署形态（拓扑、启动顺序、systemd 草案）见
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)，但其中的 daemon 与 systemd 仍是设计
草案，不能按文档启动。GA 发布检查清单、证据命令和签收表见
[docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md)；功能边界和平台矩阵见
[docs/RELEASE.md](docs/RELEASE.md)。

## 6. 运维与观测

### 6.1 版本与平台信息

```sh
fwdstack -version
fwdstack -platform-info
```

`-platform-info` 的 `tun_backend` / `vnet_hdr` / `privileges` 能直接区分
Linux TUN、Windows Wintun、Android VpnService fd 和“仅构建”平台，以及当前
是否具备打开 TUN 的权限。

### 6.2 trace

配置中开启 trace：

```yaml
trace: true
trace_path: ./out/trace.ndjson
```

trace 使用 NDJSON 分段文件，事件已接入 IP/路由/ICMP/UDP/native TCP 等已实现
路径。`trace_path: "-"` 只保留内存 ring；目录不可写或磁盘满时自动降级为内存
ring 并发出 `trace.degraded`，不会阻止进程启动。查询示例：

```sh
jq 'select(.event == "udp.deliver")' out/*.ndjson
```

事件清单、字段和降级行为见 [docs/TRACE.md](docs/TRACE.md)；可靠性契约见
[docs/RELIABILITY.md](docs/RELIABILITY.md)。

### 6.3 库级统计、降级与告警

`internal/resilience`、`internal/alert` 和 `internal/trace` 已提供故障信号到
降级动作/告警的策略层、告警去重和 trace 接入点；`internal/stats` 仍是 stub。
这些能力目前面向嵌入式调用方，尚未接到 `forward` 的接口生命周期和出口队列。

确定性演练可在普通开发机运行：

```sh
./scripts/chaos-drill.sh
```

它覆盖节点断连、网络抖动、磁盘满、降级决策、告警去重和 trace 内存回退。
真实 `tc netem`、TUN down 和受限 tmpfs 演练只在 staging 执行，见
[docs/CHAOS.md](docs/CHAOS.md)。

### 6.4 基准与回归门禁

```sh
go test ./bench/ -run '^$' -bench . -benchmem
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem
```

`go test ./...` 会执行 `bench/gate_test.go`、`internal/config/gate_test.go`
等性能门禁；`-short` 跳过门禁，`-race` 下也自动跳过。基准使用假时钟和内存
sink，只用于同机回归，不代表真实 TUN/网卡吞吐。方法和当前数字见
[docs/benchmarks.md](docs/benchmarks.md)。

## 7. 故障排查

排障先做两件事：确认平台后端，确认配置能过校验。多数“跑不起来”都能在这两
步定位。

```sh
fwdstack -platform-info
fwdstack -config <file> -check-config
```

配置错误会一次性列出全部问题，退出码为 1。常见症状与入口：

| 症状 | 先检查 | 详细说明 |
|---|---|---|
| `open /dev/net/tun: no such file or directory` | `tun` 模块、`/dev/net/tun` 是否存在 | [FAQ Q10](docs/FAQ.md) |
| `TUNSETIFF: operation not permitted` | 是否 root 或有 `CAP_NET_ADMIN` | [FAQ Q11](docs/FAQ.md) |
| Windows `open wintun adapter: ...` | `wintun.dll` 是否同架构、是否管理员 | [PLATFORMS §3](docs/PLATFORMS.md) |
| Android `FromVpnService` 失败 | fd 是否来自 `establish()`、是否已 `detachFd()` | [PLATFORMS §4](docs/PLATFORMS.md) |
| 配置校验失败 | 字段名、枚举值、数值范围 | [CONFIG.md](docs/CONFIG.md)、[FAQ](docs/FAQ.md) |
| `data plane is not implemented` | 这是当前版本的预期输出，不是故障 | [FAQ Q1](docs/FAQ.md) |
| TCP 握手超时、`ErrNoSink`、`ErrNoConn` | 入站注入、sink 和连接元组 | [FAQ §4](docs/FAQ.md)、[TCP-TERM.md](docs/TCP-TERM.md) |
| `-L/-R` 配了却没监听 | 端口映射仍是 stub | [FAQ Q25](docs/FAQ.md) |
| 没有 trace 输出 | trace 路径、写权限、磁盘满降级 | [TRACE.md](docs/TRACE.md)、[RELIABILITY.md](docs/RELIABILITY.md) |
| 基准数字和生产对不上 | 基准使用假时钟和内存 sink | [benchmarks.md](docs/benchmarks.md)、[FAQ Q28](docs/FAQ.md) |

报告问题前建议附上：`fwdstack -version`、`fwdstack -platform-info`、
`-check-config` 的完整输出、触发命令和 stderr。完整问答见
[docs/FAQ.md](docs/FAQ.md)；文档与实现不一致时按 [FAQ Q34](docs/FAQ.md) 记录。

## 8. 参考

### 8.1 CLI 速查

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

平台信息：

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

### 8.2 当前能力矩阵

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
| CLI 配置检查、打印与平台信息 | 可用 | `cmd/fwdstack` |
| 版本/commit/构建时间元数据 | 可用 | `internal/version`、`cmd/fwdstack -version` |
| tar.gz 发布归档与 SHA-256 | 可用 | `scripts/release.sh` |
| 真实 TUN 三路径验收（ICMP/UDP/TCP） | 可用 | `cmd/fwdstack-demo`、`scripts/e2e-product.sh` |
| 转发决策基准（规则规模 × 并发梯度） | 可用 | `bench/forward_bench_test.go`、[docs/benchmarks.md](docs/benchmarks.md) |
| 性能回归门禁（ns/op、B/op、allocs/op） | 可用 | `bench/gate_test.go`、`internal/config/gate_test.go` |
| 故障降级决策与告警接入点 | 可用（库级） | `internal/resilience`、`internal/alert` |
| 确定性混沌演练（断连/抖动/磁盘满） | 可用 | `internal/chaos`、`scripts/chaos-drill.sh` |
| trace 磁盘满降级为内存 ring | 可用 | `internal/trace` |
| conntrack 表、TCP 状态跟踪 | 未实现 | `internal/conntrack` |
| NAT44（SNAT/DNAT） | 未实现 | `internal/nat` |
| `-L/-R` 端口映射 | 未实现 | `internal/portmap` |
| 本机地址与终结流索引 | 未实现 | `internal/hostpath` |
| 完整转发管线、接口 worker、出口队列 | 未实现 | `internal/forward` |
| FIFO/tun-cake 队列 | 未实现 | `internal/queue` |
| 运行时统计聚合 | 未实现 | `internal/stats` |
| gVisor TCP adapter | 未实现 | `internal/tcpterm/gvisor` |
| 转发 daemon / 完整启动流程 | 未实现 | `cmd/fwdstack` |

“可用”表示有实现和测试，不表示已经达到生产强度。完整状态与已知限制见
[docs/FAQ.md](docs/FAQ.md) 和 [docs/TCP-TERM.md](docs/TCP-TERM.md)。

### 8.3 验证报告与基线

| 报告 / 产物 | 内容 |
|---|---|
| [docs/benchmarks.md](docs/benchmarks.md) | 基准方法、P1–P38 当前数字与自动回归门禁；P37 在 §28 给出路由索引前后对比，P38 在 §29 给出 UDP deliver-read/egress 的 IPv4/IPv6 吞吐与时延表 |
| [docs/E2E.md](docs/E2E.md) + [docs/e2e-baseline.json](docs/e2e-baseline.json) | 真实 TUN ICMP/UDP/TCP 三路径验收方法，以及仓库内提交的参考基线 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟用例、实跑结果、四 target 矩阵计数与原生补跑约定 |
| [docs/CHAOS.md](docs/CHAOS.md) + `scripts/chaos-drill.sh` | 确定性断连/抖动/磁盘满演练、降级决策与告警接入点 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单、证据命令与签收表 |
| [docs/release-e2e.md](docs/release-e2e.md) + `scripts/release-e2e.sh` | 发布前一键 E2E（构建→冒烟→示例拓扑→报告）的阶段、报告字段与实跑记录 |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 端点表（15 个 CLI + 10 个库级）、退出码、输出流向与兼容性变更流程 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |

本地复跑入口：`go test ./...`（含性能门禁）、`./scripts/chaos-drill.sh`、
`sudo ./scripts/e2e-product.sh`（写入 `out/e2e-baseline.json`，不覆盖提交的
`docs/e2e-baseline.json`），或发布前一次性运行 `sudo ./scripts/release-e2e.sh`。
完整分类索引见 [docs/README.md](docs/README.md)。

### 8.4 文档索引

| 文档 | 内容 |
|---|---|
| [docs/README.md](docs/README.md) | 文档总索引：入门、运维、设计、验证报告与项目记录 |
| [docs/INSTALL.md](docs/INSTALL.md) | Linux tar.gz/源码、Windows Wintun、Android VpnService fd 安装与升级 |
| [docs/CONFIG.md](docs/CONFIG.md) | 配置格式、默认值、校验规则、CLI 与 Go API |
| [docs/api-contract.md](docs/api-contract.md) | 核心 API 契约：15 个 CLI 端点与 10 个库级端点的退出码、输出流向、配置严格性与兼容规则 |
| [docs/CONTRACT-REVIEW.md](docs/CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |
| [docs/PRODUCT-GAPS.md](docs/PRODUCT-GAPS.md) | 阶段 5 产品完成度盘点与本阶段选择（历史记录） |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | 部署/运行指南、TUN 与权限、目标启动顺序与 systemd 草案 |
| [docs/PLATFORMS.md](docs/PLATFORMS.md) | Linux/Windows/Android/macOS TUN 后端、安装、路径/权限/信号差异与 CI 矩阵 |
| [docs/xplat-smoke.md](docs/xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟清单与实跑记录 |
| [docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md) | TCP 终结、`-L/-R`、TCP 参数配置示例 |
| [docs/FAQ.md](docs/FAQ.md) | 常见问题与故障排查 |
| [docs/TCP-TERM.md](docs/TCP-TERM.md) | native TCP 状态机、指标、追踪与基准 |
| [docs/TRACE.md](docs/TRACE.md) | tracekit 事件与 NDJSON 查询 |
| [docs/RELIABILITY.md](docs/RELIABILITY.md) | 断连、超时、坏包、重试的可靠性契约与测试 |
| [docs/benchmarks.md](docs/benchmarks.md) | 基准方法、当前数字、门禁复校准与回归基线 |
| [docs/E2E.md](docs/E2E.md) | 真实 TUN 三路径验收、断言与基线 |
| [docs/RELEASE.md](docs/RELEASE.md) | 版本元数据、tar.gz 打包、校验和与安装；功能边界与平台支持矩阵 |
| [docs/RELEASE-NOTES-xplat.md](docs/RELEASE-NOTES-xplat.md) | 跨平台发布说明、产物边界与验证矩阵 |
| [docs/CHAOS.md](docs/CHAOS.md) | 混沌演练、降级策略、告警接入点与 staging 故障注入 |
| [docs/GA-CHECKLIST.md](docs/GA-CHECKLIST.md) | GA 发布检查清单与签收表 |
| [docs/CONTRACT-MATRIX.md](docs/CONTRACT-MATRIX.md) | 已实现模块之间的跨包输入/输出/错误语义矩阵 |
| [docs/DESIGN.md](docs/DESIGN.md) | 总体设计与决策记录 |
| [docs/coordinator/00-overview.md](docs/coordinator/00-overview.md) | 阶段划分、门槛与协调者决策记录 |

### 8.5 仓库结构

```text
cmd/fwdstack/              配置检查 CLI（daemon 尚未总装）
cmd/fwdstack-demo/         ICMP/UDP/TCP 真实 TUN 验收栈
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
internal/hostpath/         本机地址与终结流索引（stub）
internal/portmap/          -L/-R 端口映射（stub）
internal/forward/          转发总装（stub）
internal/queue/            出口队列接口与 fifo/tun-cake 适配（stub）
internal/stats/            运行时统计聚合（stub）
internal/trace/            tracekit 封装与磁盘满降级
internal/alert/            告警模型、fanout、去重与 trace 接入点
internal/resilience/       故障信号到降级动作/告警的策略层
internal/chaos/            确定性故障注入链路与演练
internal/version/          版本、commit、构建时间元数据
bench/                     跨包基准
scripts/                   发布打包、真实 TUN 验收与混沌演练
docs/                      设计与使用文档
```

### 8.6 已知限制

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
  macOS 没有树内 TUN 后端，详见 [docs/PLATFORMS.md](docs/PLATFORMS.md)。
- `bench/` 基准使用假时钟和内存 sink，不能替代真实 TUN/网卡端到端压测；
  真实 TUN 三路径验收不等于生产容量承诺，见 [docs/E2E.md](docs/E2E.md)。
- P7 混沌演练是确定性库级演练，不模拟内核/网卡/云网络故障；真实 `tc netem`、
  TUN down 和受限 tmpfs 演练只在 staging 执行，见 [docs/CHAOS.md](docs/CHAOS.md)。
- 降级控制器已实现，但完整转发总装前尚未接入 `forward` 的接口生命周期和出口
  队列；接入点与后续工作见 [docs/CHAOS.md](docs/CHAOS.md)。

### 8.7 参与开发

- 设计基线见 [docs/DESIGN.md](docs/DESIGN.md)。
- 提交前至少运行 `go build ./... && go vet ./... && go test ./...`。
- 数据面改动请附基准前后对比，具体方法见
  [docs/benchmarks.md](docs/benchmarks.md)。

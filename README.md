# fwdstack

fwdstack 是一个面向 Linux TUN 的 Go 用户态 L3/L4 网络栈。它把 IP
解析/校验、IPv4 分片重组、路由、ICMP/UDP 本地处理、TCP 终结，以及规划中的
conntrack/NAT44/端口映射拆成可独立测试的内部包，目标是在单个进程内完成手机
VPN、边缘网关或容器网络的数据面。

> **当前状态（2026-12-12）**
>
> 阶段 1 仍在进行中。IP、路由、ICMP、UDP、TUN 和 native TCP 终结等数据面算子
> 已经有实现和测试；但 `cmd/fwdstack`、`config.Load/Validate`、
> `forward.Engine`、`conntrack`、`nat`、`hostpath`、`portmap`、`queue` 仍是
> stub。**当前版本还不能作为完整的转发守护进程运行。**

## 现在能用什么

| 能力 | 状态 | 入口 |
|---|---|---|
| Linux TUN 打开、单包读写、`IFF_VNET_HDR`、已有 fd 接管 | 可用 | `internal/tunio` |
| 包缓冲与固定上限缓冲池 | 可用 | `internal/pkt` |
| IPv4/IPv6 解析、IPv4 校验和、IPv4 分片重组 | 可用 | `internal/ip` |
| 最长前缀路由表 | 可用 | `internal/route` |
| ICMPv4/ICMPv6 本地应答、错误生成、限速 | 可用 | `internal/icmp` |
| UDP 本地 endpoint 复用器 | 可用 | `internal/udp` |
| native TCP 终结（握手、重传、SACK、窗口、FIN/RST） | 可用 | `internal/tcpterm/native` |
| 结构化 trace（NDJSON） | 可用 | `internal/trace` |
| 配置默认值 | 可用 | `internal/config.Default` |
| conntrack 表、TCP 状态跟踪 | 未实现 | `internal/conntrack` |
| NAT44（SNAT/DNAT） | 未实现 | `internal/nat` |
| `-L/-R` 端口映射 | 未实现 | `internal/portmap` |
| 完整转发管线、接口 worker、出口队列 | 未实现 | `internal/forward` |
| FIFO/tun-cake 队列 | 未实现 | `internal/queue` |
| gVisor TCP adapter | 未实现 | `internal/tcpterm/gvisor` |
| 命令行与配置文件加载 | 未实现 | `cmd/fwdstack`、`internal/config` |

“可用”表示有实现和测试，不表示已经达到生产强度。完整状态与已知限制见
[docs/FAQ.md](docs/FAQ.md) 和 [docs/TCP-TERM.md](docs/TCP-TERM.md)。

## 快速开始

要求 Go 1.22+；TUN 相关代码只支持 Linux。

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

go build ./...
go vet ./...
go test ./...
```

运行命令行会得到预期中的未实现错误：

```sh
$ go run ./cmd/fwdstack
fwdstack: not implemented
```

这不是安装问题。CLI、配置加载和转发总装尚未落地；当前请把 fwdstack 当作
库来使用或运行测试/基准。

## 最小嵌入示例：native TCP 终结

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

## 部署

目标部署形态、环境准备、权限、systemd 草案和当前可执行的验证步骤见
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | 部署/运行指南、TUN 与权限、目标启动顺序 |
| [docs/TCP-FORWARDING.md](docs/TCP-FORWARDING.md) | TCP 终结、`-L/-R`、TCP 参数配置示例 |
| [docs/FAQ.md](docs/FAQ.md) | 常见问题与故障排查 |
| [docs/TCP-TERM.md](docs/TCP-TERM.md) | native TCP 状态机、指标、追踪与基准 |
| [docs/TRACE.md](docs/TRACE.md) | tracekit 事件与 NDJSON 查询 |
| [docs/RELIABILITY.md](docs/RELIABILITY.md) | 断连、超时、坏包、重试的可靠性契约与测试 |
| [docs/benchmarks.md](docs/benchmarks.md) | 基准方法、当前数字与回归基线 |
| [docs/DESIGN.md](docs/DESIGN.md) | 总体设计与决策记录 |

## 仓库结构

```
cmd/fwdstack/              命令行入口（当前为 stub）
internal/tunio/            Linux TUN 适配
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
internal/trace/            tracekit 封装
bench/                     跨包基准
docs/                      设计与使用文档
```

## 已知限制

- 还没有可运行的 daemon；`cmd/fwdstack` 和 `config.Load` 会返回
  `fwdstack: not implemented`。
- 完整转发快路径（conntrack → NAT → route → queue）尚未接通。
- `-L/-R` 端口映射、nexus 发布和 tun-cake 队列只有接口，没有运行时实现。
- 转发面 IPv6 只计划做透传；MVP 不做 NAT66/NAT64，也没有 IPv6 分片重组。
  native TCP 可以处理 IPv6 连接，但不改变转发面的上述限制。
- gVisor adapter 仍是 stub；native TCP 是当前唯一可用的终结实现。
- `internal/tunio` 只支持 Linux；非 Linux 平台会返回明确错误。
- 基准使用假时钟和内存 sink，不能替代真实 TUN/网卡端到端压测。

## 参与开发

- 设计基线见 [docs/DESIGN.md](docs/DESIGN.md)。
- 提交前至少运行 `go build ./... && go vet ./... && go test ./...`。
- 数据面改动请附基准前后对比，具体方法见
  [docs/benchmarks.md](docs/benchmarks.md)。

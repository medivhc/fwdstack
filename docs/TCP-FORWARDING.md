# TCP 转发与端口映射配置

> 状态：与当前 P8（0.7.0）对齐。native TCP 终结已经可用；**完整 TCP 转发快
> 路径和 `-L/-R` 端口映射仍是 stub**。本文先说明两类 TCP 流量，再给出与当前
> `internal/config` 类型一致的配置示例、已经可用的 native 引擎用法，以及规划中的
> CLI 形态。不要把标注“未实现”的示例当成可直接启动的配置。

## 1. 两类 TCP 流量

| 类型 | 路径 | 当前状态 |
|---|---|---|
| 转发 TCP | TUN → IP → conntrack → NAT44 → route → TUN | 部分可用：`forward.Engine` 基础路由转发已实现；conntrack/NAT44 仍为 stub |
| 本地终结 TCP | TUN → IP → native TCP → 应用 listener/dialer | native 引擎可用，但需要调用方接入 TUN |

native 引擎只处理目的地址属于本机 listener、或本地 `Dial` 发起的 TCP 流。它不负责
把普通转发流量送到另一个 TUN；普通转发由 `forward.Engine` 按路由转发（有状态
NAT 仍待 conntrack/NAT44 落地）。

## 2. 配置模型（当前 Go 类型）

### 2.1 TCP 终结参数：`config.TCPConfig`

| 字段 | 类型 | `config.Default()` | 说明 |
|---|---|---:|---|
| `MaxConns` | `int` | 1024 | 全局连接上限，含握手中和 TIME_WAIT |
| `RecvBuffer` | `int` | 1 MiB | 每连接接收缓存上限 |
| `SendBuffer` | `int` | 1 MiB | 每连接发送缓存上限 |
| `Congestion` | `string` | `"cubic"` | 规划中的拥塞控制选择；native 当前固定慢启动+线性避免 |
| `IdleTimeout` | `time.Duration` | 10m | 无入站流量且无应用读写后的空闲关闭 |
| `ShutdownGrace` | `time.Duration` | 5s | `Close` 等待优雅 FIN 的上限 |
| `MaxConnsPerListener` | `int` | 0 | 单 listener 上限；0 表示只受 `MaxConns` 限制 |
| `ConnRate` | `int` | 0 | 每秒新入站连接上限；0 关闭限流 |
| `ConnBurst` | `int` | 0 | 令牌桶突发；0 且 `ConnRate>0` 时等于 `ConnRate` |

### 2.2 端口映射：`config.PortMapConfig`

| 字段 | 类型 | 说明 |
|---|---|---|
| `ID` | `string` | 映射标识，用于状态和发布 |
| `Direction` | `string` | `"L"` 本地转发或 `"R"` 反向转发 |
| `Proto` | `string` | 当前语义为 `"tcp"` |
| `Bind` | `string` | `-L` 的本地监听地址，或 `-R` 的远端发布地址 |
| `Target` | `string` | 连接最终到达的 `host:port` |
| `IdleTimeout` | `time.Duration` | 映射级空闲超时 |
| `MaxConns` | `int` | 映射级连接上限 |
| `Enabled` | `bool` | 是否启用 |

`config.Load` 和 `config.Validate` 已实现：这些字段可以从 YAML 配置文件加载、
合并默认值并校验。配置格式与字段名见 [CONFIG.md](CONFIG.md)。注意，配置有效
不代表端口映射运行时会生效——`portmap.Manager.Apply` 仍是 stub。

## 3. 示例：本地转发 `-L`

语义：客户端连接 `Bind`，fwdstack 作为主动方连接 `Target`。典型用途是把本机
或 TUN 内可达的服务暴露到本地地址。

```go
cfg := config.Default()
cfg.TCP.MaxConns = 4096
cfg.TCP.MaxConnsPerListener = 1024
cfg.TCP.ConnRate = 500
cfg.TCP.ConnBurst = 1000
cfg.TCP.IdleTimeout = 5 * time.Minute

cfg.PortMap = []config.PortMapConfig{
	{
		ID:          "web",
		Direction:   "L",
		Proto:       "tcp",
		Bind:        "127.0.0.1:8080",
		Target:      "10.0.0.2:80",
		IdleTimeout: 5 * time.Minute,
		MaxConns:    256,
		Enabled:     true,
	},
}
```

运行时类型是 `portmap.Spec`：

```go
spec := portmap.Spec{
	ID:          "web",
	Direction:   portmap.LocalForward,
	Proto:       "tcp",
	Bind:        netip.MustParseAddrPort("127.0.0.1:8080"),
	Target:      "10.0.0.2:80",
	IdleTimeout: 5 * time.Minute,
	MaxConns:    256,
	Enabled:     true,
}
```

`portmap.NewManager(...).Apply(ctx, []portmap.Spec{spec})` 当前返回
`ErrNotImplemented`；示例只记录字段形状和预期语义。

## 4. 示例：反向转发 `-R`

语义：fwdstack 通过 nexus/远端 transport 发布 `Bind`，远端客户端连接后，
fwdstack 在本地连接 `Target`。典型用途是把手机/内网服务发布到 nexus 网络。

```go
cfg.PortMap = append(cfg.PortMap, config.PortMapConfig{
	ID:          "ssh",
	Direction:   "R",
	Proto:       "tcp",
	Bind:        "0.0.0.0:9000", // nexus 侧发布地址
	Target:      "127.0.0.1:22", // fwdstack 本地目标
	IdleTimeout: 10 * time.Minute,
	MaxConns:    64,
	Enabled:     true,
})
```

注意：

- `-R` 依赖 `portmap.RemoteTransport` 和 `Publisher` 的实现；当前只有接口。
- `Bind` 的实际含义由远端 transport 决定；上例中的 `0.0.0.0:9000` 是发布描述，
  不是本机直接 `listen` 的地址。
- 发布失败、远端 listener 关闭和连接重试都还没有运行时实现。

## 5. CLI 现状

`cmd/fwdstack` 目前只实现配置体验：

```sh
# 校验配置（port_map 的 id/direction/proto/bind/target 都会检查）
fwdstack -config /etc/fwdstack/config.yaml -check-config

# 打印合并默认值后的有效配置
fwdstack -config /etc/fwdstack/config.yaml -print-config
```

与常见 SSH 端口转发相近的 `-L`/`-R` 快捷参数**尚未实现**；等价配置请写入
`port_map` 段。数据面启动、端口映射和热加载仍依赖后续工作包：

```yaml
port_map:
  - id: web                          # -L 127.0.0.1:8080 -> 10.0.0.2:80
    direction: L
    proto: tcp
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
    enabled: true
  - id: ssh                          # -R 0.0.0.0:9000 -> 127.0.0.1:22
    direction: R
    proto: tcp
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: true
```

完整字段与校验规则见 [CONFIG.md](CONFIG.md)。

## 6. 已经可用：native TCP 引擎

如果现在就要使用 TCP 终结，可以直接嵌入 `internal/tcpterm/native`。它实现了
`tcpterm.Stack`，不依赖 `forward`。

### 6.1 配置引擎

```go
ncfg := native.DefaultConfig()
ncfg.MaxConns = 4096
ncfg.MaxConnsPerListener = 1024
ncfg.ConnRate = 500
ncfg.ConnBurst = 1000
ncfg.RecvBuffer = 256 << 10
ncfg.SendBuffer = 256 << 10
ncfg.IdleTimeout = 5 * time.Minute
ncfg.ShutdownGrace = 5 * time.Second

eng, err := native.New(ncfg)
if err != nil {
	return err
}
defer eng.Close(context.Background())
```

`native.Config` 还提供 `MSS`、`Backlog`、`WindowScale`、`InitialRTO`、
`MinRTO`/`MaxRTO`、`MaxRetransmits`、`TimeWait`、`TickInterval`、`MaxCwnd`，
以及测试用的 `Now`/`ISN` 注入点。完整默认值见
[TCP-TERM.md](TCP-TERM.md) 第 7 节。

### 6.2 接收出站包

```go
eng.SetSink(func(b *pkt.Buffer) error {
	// b.Bytes() 是一个完整 IP 包。写到 TUN/链路，并处理写错误。
	// native 不会回收 b；sink 返回后由 sink 的接收方负责生命周期。
	return link.WritePacket(b.Bytes())
})
```

如果没有设置 sink，任何需要发出 SYN/ACK、数据或 FIN 的操作都会得到
`native.ErrNoSink`。

### 6.3 监听与接受连接

```go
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

### 6.4 注入入站包

```go
func inject(eng *native.Engine, raw []byte) error {
	b := &pkt.Buffer{B: raw, Len: len(raw)}
	err := eng.Inject(b) // Inject 只读，不保留 b
	// 未知流转发流量会返回 ErrNoConn/ErrNotTCP；按调用方策略忽略或计数。
	return err
}
```

要求：

- `raw` 必须是完整、未分片的 IP 包；IPv4 分片先经 `internal/ip` 重组。
- `Inject` 会校验 IPv4 头校验和与 TCP 校验和；错误分别返回
  `ErrChecksum` / `ErrMalformed`。
- 只把本机 listener/本地连接相关的 TCP 包注入；普通转发流量不属于 native 引擎。
  可以用 `eng.Match(tuple)` 判断某个四元组是否由当前引擎处理。
- 入站 SYN 受到 `ConnRate`、`ConnBurst`、`MaxConns`、`MaxConnsPerListener` 和
  `Backlog` 约束；拒绝路径会返回对应错误并计入 `Stats()`。

## 7. 推荐参数与容量估算

| 场景 | 建议 |
|---|---|
| 小内存设备 | 降低 `RecvBuffer`/`SendBuffer`（例如 64–256 KiB），并设置 `MaxConns` 上限 |
| 大量短连接 | 关注 `ConnRate`/`ConnBurst`、`Backlog` 和 TIME_WAIT 回收（`TimeWait`） |
| 单 listener 隔离 | 设置 `MaxConnsPerListener`，避免一个映射吃满全局连接 |
| 移动/不稳定网络 | 适当放宽 `InitialRTO`/`MaxRTO`，但保留 `MaxRetransmits` 上限 |
| 快速排障 | 开启 trace，观察 `tcp.conn.*`、`tcp.shutdown.*` 和限流事件 |

内存上界近似为：

```
MaxConns × (RecvBuffer + SendBuffer) + 固定结构/报文开销
```

缓存按实际读写增长，不会在握手时一次性分配满；但默认 1024 连接 × 2 MiB 仍然是
一个需要按设备内存调整的上界。

## 8. 校验与观测

- 配置校验入口从 P5 起已经可用，不是“手工检查”：
  `fwdstack -config <file> -check-config` 会严格解析 YAML/JSON、合并默认值并
  一次性报告全部错误；`config.Load`/`Config.Validate()` 提供同样的 Go API。
  字段、范围和退出码见 [CONFIG.md](CONFIG.md)。
- `port_map` 的 `id`/`direction`/`proto`/`bind`/`target` 会被校验，但通过校验
  不代表运行时已经实现；`portmap.Manager.Apply` 仍是 stub。
- `eng.Stats()` 提供连接数、握手、注入/出站、重传、恢复、限流、空闲超时、RST
  和优雅关闭计数。
- trace 事件与字段见 [TRACE.md](TRACE.md)；native TCP 专属事件见
  [TCP-TERM.md](TCP-TERM.md) 第 8 节。
- 真实 TUN 的 TCP 路径由 `scripts/e2e-product.sh` 验证，见 [E2E.md](E2E.md)。
- 常见错误和处理见 [FAQ.md](FAQ.md)。

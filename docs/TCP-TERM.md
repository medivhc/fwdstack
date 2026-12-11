# TCP 终结层（internal/tcpterm/native）

> 状态：W-13 交付。本文描述自研 TCP 终结层的状态机、序号/确认、重传与丢包恢复、
> 配置、测试和基准。它与 `docs/DESIGN.md` §6/D2 的 gVisor 裁决不同：按协调者
> 要求，阶段 1 的 TCP 终结改为自研实现，`tcpterm.Stack` 抽象保持不变，gVisor
> adapter 仍保留在 `internal/tcpterm/gvisor`。

## 1. 范围

`internal/tcpterm/native` 实现 `tcpterm.Stack`，为 `-L/-R` 端口映射和本地 TCP
终结提供 listener、dialer 和数据通道。它不依赖 gVisor，也不依赖 `forward` 包。

当前工作区中 `forward`、`hostpath`、`portmap`、`cmd` 仍是后续工作包的 stub，因此
本包是**接口完整、可独立测试**的 TCP 终结层，尚未接入完整 TUN 数据面。

## 2. 文件布局

| 文件 | 职责 |
|---|---|
| `engine.go` | `tcpterm.Stack` 实现：listener/connection 表、Inject、Dial、Match、Stats、Close、协议定时器 |
| `conn.go` | 单连接状态机、发送/接收序号、窗口、重传、SACK scoreboard、读写阻塞 |
| `packet.go` | TCP 报文解析/构造、选项、校验和、IPv4/IPv6 封装 |
| `listener.go` | Accept 队列和 listener 生命周期 |
| `config.go` | 配置与默认值归一化 |
| `state.go` | 连接状态与名称 |
| `errors.go` | 稳定错误值 |
| `native_test.go` | 状态迁移、握手、数据、重传、SACK、IPv6、异常路径测试 |
| `bench_test.go` | 握手、数据回环、构造/解析基准 |

## 3. 接口与所有权

```go
type Stack interface {
    Listen(addr netip.AddrPort) (Listener, error)
    Dial(ctx context.Context, local, remote netip.AddrPort) (Conn, error)
    Match(t Tuple) bool
    Inject(b *pkt.Buffer) error
    SetSink(sink func(*pkt.Buffer) error)
    Stats() Stats
    Close(ctx context.Context) error
}
```

- `SetSink` 必须在 `Inject` 前调用；sink 负责出站包的最终投递和归还。
- `Inject` 只读取 `pkt.Buffer`，返回后调用方可以立即 `Put`。
- `Dial` 阻塞到握手完成、收到 RST 或握手超时；`ctx` 取消会中止连接。
- `Close` 幂等；停止定时器、关闭 listener，并向仍有状态的连接发送 RST。
- 连接读写遵循 `net.Conn` 语义：`CloseWrite` 半关闭，对端 FIN 后 `Read` 返回
  `io.EOF`，RST/超时返回 `ErrReset`/`ErrTimeout`。

## 4. 状态机

| 状态 | 进入条件 | 主要出口 |
|---|---|---|
| LISTEN | `Listen` | 收到 SYN → SYN_RCVD |
| SYN_SENT | `Dial` 发出 SYN | 收到 SYN-ACK → ESTABLISHED；RST/超时 → CLOSED |
| SYN_RCVD | LISTEN 收到 SYN 并发 SYN-ACK | 收到第三 ACK → ESTABLISHED |
| ESTABLISHED | 握手完成 | 本端 FIN → FIN_WAIT_1；对端 FIN → CLOSE_WAIT |
| FIN_WAIT_1 | 本端发送 FIN | FIN 被确认且对端未 FIN → FIN_WAIT_2；对端 FIN 先到 → CLOSING |
| FIN_WAIT_2 | 本端 FIN 已确认 | 对端 FIN → TIME_WAIT |
| CLOSE_WAIT | 对端 FIN 已收到 | 本端 FIN → LAST_ACK |
| CLOSING | 双方同时 FIN | 本端 FIN 被确认 → TIME_WAIT |
| LAST_ACK | CLOSE_WAIT 下发送 FIN | FIN 被确认 → CLOSED |
| TIME_WAIT | 主动关闭完成 | 2MSL 到期 → CLOSED |
| CLOSED | 终止 | — |

LISTEN 是 listener 的属性，不建立 `conn` 对象；其余状态由 `conn.state` 表示。
状态名通过 `State.String()` 输出，测试覆盖所有迁移。

## 5. 序号、确认与窗口

- 每个连接独立生成 ISN；默认使用 `crypto/rand`，测试可注入 `Config.ISN`。
- SYN 和 FIN 各消耗一个序号；数据按字节消耗。
- 序号比较使用 32 位环绕安全的 `seqLT/seqLEQ/seqAfter`。
- 接收窗口按 `RecvBuffer - buffered - outOfOrder` 计算，窗口缩放通过 SYN 选项协商。
- 发送侧受 `min(peer window, cwnd)` 限制；窗口为 0 时启用 persist 定时器并发送
  1 字节零窗口探测。
- 乱序数据按序号区间缓存并合并；缺口补齐后自动上送并推进 `rcvNxt`。

## 6. 重传与丢包恢复

- **RTO 估算**：RFC 6298 风格的 SRTT/RTTVAR，初值、上下界可配置。
- **超时重传**：指数退避；Go-Back-N 重发所有未被 SACK 覆盖的未确认段；达到
  `MaxRetransmits` 后中止并返回 `ErrTimeout`。
- **快速重传**：收到 3 个重复 ACK 时重传缺口段。
- **SACK**：SYN/SYN-ACK 协商 `SACK-permitted`；接收端对乱序区间生成 SACK 选项
  （最多 3 个块），发送端维护合并后的 SACK scoreboard。快速重传和超时重传只发送
  未被 SACK 覆盖的段，避免无谓的 Go-Back-N 重发。
- **重复/旧数据**：已确认或重复数据只回 ACK，不重复上送。
- **窗口更新**：应用读取释放空间后，窗口增长达到 MSS（或从 0 打开）时主动发 ACK。

SACK 实现是基础版：不支持 DSACK、时间戳、RACK/PRR，也不对 SACK reneging 做
额外推断；scoreboard 全覆盖时回退到最老段重传。

## 7. 配置默认值

| 字段 | 默认 | 说明 |
|---|---:|---|
| `MaxConns` | 1024 | 连接上限（含握手中和 TIME_WAIT） |
| `RecvBuffer` | 1 MiB | 每连接接收缓冲 |
| `SendBuffer` | 1 MiB | 每连接发送缓冲 |
| `MSS` | 1460 | IPv6 自动收敛到 1440 |
| `Backlog` | 128 | listener Accept 队列 |
| `WindowScale` | 7 | SYN 中通告的窗口缩放（0 表示关闭） |
| `InitialRTO` | 1s | 初始 RTO |
| `MinRTO` / `MaxRTO` | 200ms / 60s | RTO 上下界 |
| `MaxRetransmits` | 8 | 超时中止阈值 |
| `TimeWait` | 60s | 2MSL |
| `TickInterval` | 50ms | 协议定时器周期 |
| `MaxCwnd` | 4 MiB | cwnd 上限 |

`Now` 和 `ISN` 可注入，便于确定性测试。

## 8. 测试

```sh
go test ./internal/tcpterm/native/ -count=1
go test -race ./internal/tcpterm/native/ -count=1
```

覆盖内容：

- 三次握手、listener Accept、双向数据、IPv6
- 所有连接状态迁移与 TIME_WAIT 回收
- SYN 重传/超时、数据超时重传、三次重复 ACK 快速重传
- SACK 生成与只重传缺口
- 乱序重组、重复段去重
- RST 拒绝握手、连接数超限发 RST
- 坏校验和、非 TCP、未知流、非法 Listen/Dial 参数

## 9. 基准

```sh
go test ./internal/tcpterm/native/ -run '^$' -bench . -benchmem
```

参考结果（i7-12700，`-benchtime=50x`，仅用于回归对比）：

```
BenchmarkHandshake-20        17590 ns/op    8925 B/op   105 allocs/op
BenchmarkTCPDataLoopback-20   3838 ns/op  380.36 MB/s  6478 B/op    12 allocs/op
BenchmarkBuildTCPPacket-20     580 ns/op  2517 MB/s    1616 B/op     2 allocs/op
BenchmarkParseSegment-20       462 ns/op  3248 MB/s       0 B/op     0 allocs/op
```

基准中的 sink 是内存队列，不包含 TUN 系统调用、路由、队列和真实网卡开销。

## 10. 已知限制与后续工作

- 尚未接入 `forward`/`hostpath`/`portmap` 的完整数据面。
- 不支持 TCP 时间戳、PAWS、ECN、TFO、keepalive、PMTU 发现和 pacing。
- SACK 为基础实现，无 DSACK/RACK/PRR；拥塞控制为慢启动 + 线性避免。
- 每连接一把互斥锁，未做 per-CPU shard；高并发下需基准验证。
- `TIME_WAIT` 固定按配置值回收，未实现端口重用策略。
- 出站包当前每次分配；后续可接入 `pkt.Pool` 降低分配和拷贝。

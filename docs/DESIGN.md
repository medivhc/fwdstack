# fwdstack 总体设计（W-01）

> 状态：设计评审稿，待协调者验收。
> 日期：2026-12-11。
> 对应 issue：medivhc/fwdstack#1（W-01 设计评审）。
> 本文是阶段 0 的设计基线；W-02 骨架、W-10..W-15 实现以本文的接口与不变量为准。
> 若实现中发现本文与 Linux/gVisor 的真实语义冲突，以源码语义为准，并在进度中提出修订。

---

## 0. 结论摘要

1. **总体形态**：单进程、多接口、TUN 收发的用户态 L3/L4 转发栈。数据面分成两条平面：
   - **转发快路径**：IP 解析/校验/分片重组 → conntrack → NAT44 → 路由 → 出口队列 → TUN。
     这条路径不创建 per-flow goroutine，不把每个包交给通用 socket 栈。
   - **本地终结慢路径**：目的地址属于本机的 ICMP/UDP/TCP。TCP 终结使用嵌入的
     gVisor netstack，但**只接管被明确判定为“本地 TCP 终结”的四元组**，不参与转发快路径。
2. **TCP 路线裁决（D2）**：**MVP 嵌入 gVisor netstack 作为 TCP 终结引擎，不自研 TCP 状态机。**
   但“嵌入”被限定为“TCP termination plane”，不是把整个转发数据面交给 gVisor。
   `internal/tcpterm` 定义抽象接口，gVisor 只是第一个实现；自研 TCP 不在阶段 1 的范围内，
   在 G1 之后用明确指标重新评估。详见 §6。
3. **模块划分**：`pkt / tunio / ip / route / conntrack / nat / icmp / udp / tcpterm /
   portmap / queue / forward / hostpath / stats / config / clock`。依赖方向单向，
   `forward` 是唯一把模块串起来的总装层；详见 §3。
4. **连接跟踪**：采用 Linux netfilter conntrack 的原始/回复双向 tuple 语义；
   每个 entry 在哈希表中登记两个方向 key；TCP 使用 `SYN_SENT..TIME_WAIT` 状态机
   与窗口跟踪；超时值默认对齐 Linux（TCP established 5 天），但可配置；
   表按 shard 分片，热路径只读锁 + 原子计数，GC 独立 goroutine。详见 §4。
5. **NAT44**：SNAT/DNAT 都落在 conntrack entry 上；端口分配优先保留原端口，
   冲突时在配置范围内探测；校验和增量更新；IPv4 分片在 conntrack 前重组。
   MVP 不做 ALG/expectation，不做 NAT66；IPv6 按 D3 透传。详见 §5。
6. **端口映射**：`-L` 在 fwdstack 本地地址上监听，`-R` 通过 nexus/远端 listener
   建立反向通道；两者都通过 `portmap.Manager` 的声明式 spec 管理，并通过
   `Publisher` 发布到 nexus 网络。详见 §7。
7. **队列插件**：出口队列是一个“拉模型”接口（`Enqueue / Dequeue / NextDeadline`），
   与 tun-cake 的 `Engine` 形态一致；tun-cake 作为 `queue.Discipline` 的一个实现挂载。
   但 tun-cake 当前是 `internal/...`，W-15 前必须导出一个公共 facade（见 §8.5），
   否则只能做进程内桥接或复制算法，不能作为真正插件。
8. **性能基线**：以“单核 50k pps、64B IPv4 UDP、1000 流、60s、非 AQM 丢弃为 0”
   为 G1 硬门槛；同时给出微基准、pcap 回放、TUN e2e、TCP 终结、队列开销、
   长稳六层测试方案与通过标准。详见 §9。
9. **D1-D3 复核**：D1 维持（Go + wireguard/tun，补充 Android fd 与批量/GSO 约束）；
   D2 修订为“嵌入但仅 TCP 终结”；D3 维持（MVP 仅 IPv4 NAT、IPv6 透传），
   但补充 IPv6 转发/ICMPv6 的正确性要求与 IPv6-only 场景限制。详见 §10。

---

## 1. 范围、部署模型与假设

### 1.1 范围

MVP（阶段 1，W-10..W-15）：

- Linux TUN（`IFF_TUN | IFF_NO_PI`，可选 `IFF_VNET_HDR`），多接口（至少 2 个 TUN）。
- IPv4/IPv6 解析与校验；IPv4/IPv6 分片重组；IPv6 基本扩展头与转发。
- 路由表（最长前缀匹配、metric、直连/网关、MTU）。
- IPv4 conntrack + NAT44（SNAT、DNAT、端口分配、超时回收）。
- ICMPv4 本地应答/错误生成/错误转发；ICMPv6 最小集合。
- UDP 转发与本地终结（最小 socket 复用器）。
- TCP 终结：为 `-L/-R` 端口映射提供 TCP listener/dialer；嵌入 gVisor netstack。
- 端口映射 `-L/-R` 与 nexus 发布接口。
- 可插拔出口队列；FIFO 默认实现；tun-cake 挂载点。
- 统计、trace 钩子、确定性测试工具、性能基线。

非目标（阶段 1 明确不做）：

- 自研完整 TCP 状态机（D2）。
- NAT66/NAT64/DNS64；IPv6 只做透传。
- ALG（FTP/SIP/H.323）、conntrack expectation、SIP/RTP 端口预测。
- 内核 netfilter/iptables/nftables 兼容层；不追求 `iptables` 规则语义完整兼容。
- 用户态 IPsec/WireGuard 加密本身；fwdstack 只处理 TUN 内层 IP 包。
- Windows/macOS 数据面；iOS 仅保留接口评估。
- 多核 lock-free 数据面；MVP 先做单 worker/接口，多队列作为优化项。
- GSO/TSO 的完整软件实现；由 `wireguard/tun` 在 `IFF_VNET_HDR` 下拆分/聚合。

### 1.2 部署模型

目标部署是 nexus 手机 VPN 的数据面：手机上的 VPN 应用创建 TUN（Android 为
`VpnService` 返回的 fd），fwdstack 从 TUN 读包、做转发/NAT/端口映射，再把包写回
TUN 或另一个接口。

典型拓扑：

```
             手机内应用
                 │  (默认路由指向 TUN)
                 ▼
        ┌─────────────────┐
        │  TUN (tun0)     │
        └────────┬────────┘
                 │ read/write
                 ▼
   ┌──────────────────────────────┐
   │ fwdstack                     │
   │  ip → conntrack → nat → route│
   │      → egress queue → tun1   │
   └────────┬─────────────────────┘
            │
            ▼
      nexus 隧道/物理网络
```

服务器/路由器形态同理：多个 TUN 或 TUN + raw/UDP 链路，fwdstack 在它们之间转发。
MVP 至少支持两个逻辑接口：一个“内网侧”和一个“外网侧”。

### 1.3 关键假设

1. **TUN 读到的是完整 IP 包**（`IFF_NO_PI`），没有以太网头。若启用 `IFF_VNET_HDR`，
   `wireguard/tun` 会在 `Read` 内处理 virtio net header，并把 GSO 大包拆成多个
   segment；fwdstack 看到的是单个 IP 包。fwdstack 不自行解析 virtio header。
2. **TUN 的对端是内核路由/应用**，不是二层网络。因此没有 ARP/ND 解析；路由的
   gateway 必须是直连或由上层提供，MVP 不做邻居发现。
3. **时间是单调时钟**。所有超时、队列 deadline 使用 `int64` 纳秒的 monotonic
   timestamp；测试注入 `VirtualClock`，不读墙钟、不 `Sleep`。
4. **包缓冲区单所有者**。一个 `pkt.Buffer` 在任一时刻只属于一个阶段；入队成功后
   所有权归队列，写出/丢弃后归还 pool。需要复制时显式 `Clone`，不做共享引用计数。
5. **热路径零分配**。解析、conntrack 查找、NAT 改写、队列入队不得产生每包堆分配；
   允许在冷路径（新建 entry、端口分配失败、日志）分配。
6. **失败开放/失败关闭由策略决定**：conntrack 表满、NAT 端口耗尽、队列满时默认
   “丢弃新包并计数”，不允许阻塞 TUN 读循环；是否发送 ICMP 错误由配置决定。
7. **MVP 单进程、单 worker/接口**。多队列、per-CPU shard、无锁队列是阶段 2 优化，
   接口预留 `FlowHash` 与 `QueueID`，但不在 G1 承诺。

### 1.4 与 tun-cake 的边界

tun-cake 是“TUN 层用户态 CAKE qdisc”，它的 `Engine` 是单 goroutine、非并发安全的
`Enqueue/Dequeue/NextDeadline` 状态机。fwdstack 的队列接口按同样形态设计，但：

- fwdstack 负责 TUN 读写、IP 解析、conntrack/NAT、路由；
- tun-cake 只负责出口方向的分类、AQM、DRR、整形；
- 反向（网络→TUN）可再挂一个独立 queue 实例，状态互不共享；
- 两个仓库之间通过 `queue.Discipline` 适配，不共享内部包（见 §8.5）。

---

## 2. 总体架构

### 2.1 两条平面

```
                         ┌────────────────────────────────────────────┐
                         │              forward.Engine                │
                         │                                            │
 TUN read ──► pkt.Buffer ──► ip.Parse/Validate ──► [IPv4 defrag]      │
                         │            │                               │
                         │            ├──► hostpath.Match? ──► local   │
                         │            │       │                       │
                         │            │       ├─ ICMP local            │
                         │            │       ├─ UDP mux               │
                         │            │       └─ tcpterm (gVisor)      │
                         │            │                               │
                         │            └──► conntrack.Lookup/Create     │
                         │                     │                       │
                         │                     ├─► nat.Translate       │
                         │                     └─► route.Lookup        │
                         │                              │              │
                         │                              ▼              │
                         │                       egress queue          │
                         │                     (FIFO / tun-cake)       │
                         └──────────────────────────────┬─────────────┘
                                                        │
                                                        ▼
                                               TUN write / link write
```

**快路径**不经过 gVisor，也不经过 Go `net` socket。它只做：
解析 → 连接跟踪 → 地址/端口改写 → 路由 → 队列 → 写出。

**慢路径**只在目的地址属于本机时进入：

- ICMP echo/错误：`internal/icmp` 直接构造回复；
- UDP 本地服务：`internal/udp` 的最小 mux；
- TCP 本地终结：`internal/tcpterm`，由 gVisor netstack 处理。

### 2.2 包流水线顺序（必须固定）

对每个入站 IP 包：

1. **链路读取**：`tunio.Device.Read` 批量读；记录 `IngressTS`、`IfIndex`。
2. **基本校验**：版本、首部长度、总长度、IPv4 首部校验和；截断包丢弃。
3. **IPv4/IPv6 分片重组**：分片进入有界重组表；完整后去除 IPv4 分片字段
   或 IPv6 Fragment 头并继续后续本地/转发判定（P52）。重组失败/超时/超限
   丢弃并按原因计数；IPv6 不做 NAT（D3）。
4. **本地 TCP 判定**：`hostpath.MatchTCP(tuple)`。命中则交给 `tcpterm`，
   **不再进入 conntrack/NAT**（理由见 §6.4）。这是唯一的“先于 conntrack”分支。
5. **conntrack 查找/创建**：按原始方向 tuple 查找；未命中时按协议创建 entry
   （TCP SYN、UDP、ICMP、其他协议按策略）。无效包按 `INVALID` 处理。
6. **NAT 决策与改写**：为新 entry 分配 SNAT/DNAT 映射；已有 entry 直接复用。
7. **本地/转发判定**：目的地址属于本机 → 本地 ICMP/UDP；否则转发。
8. **路由**：最长前缀匹配；TTL/hop limit 递减；检查出口 MTU。
9. **出口队列**：按 `FlowHash` 入队；队列满则丢弃新包并计数。
10. **写出**：队列 `Dequeue` → `tunio.Device.Write` 批量写；失败计数/重试策略。

> 顺序的理由：IPv4 分片必须先重组才能可靠地做 L4 NAT；TCP 本地终结必须先于
> conntrack，避免“gVisor 已经终结、conntrack 又在跟踪同一 TCP”造成双状态机；
> 转发流量先 conntrack 再路由，保证回复方向能命中同一 entry。

### 2.3 并发模型

MVP：

- **每接口一个 RX goroutine**：循环 `Read`，把 `*pkt.Buffer` 放入有界 channel；
  channel 满时丢弃新包（`ingress_drops`），绝不阻塞 TUN。
- **每接口一个 pipeline worker**：从 RX channel 取包，串行执行 §2.2 的 2..8；
  同一接口的包保持顺序。跨接口的顺序不承诺。
- **每接口一个 egress owner goroutine**：它是出口队列的**唯一 owner**。所有
  需要出站的包（pipeline worker、tcpterm sink、本地 UDP/ICMP 回复）都通过
  有界 `egressCh` 交给它；它串行调用 `queue.Enqueue`，并负责 `Dequeue`/
  `NextDeadline`/批量写设备。这样 `queue.Discipline` 可以保持非并发安全，
  也避免多个生产者直接竞争队列。
- **conntrack GC**：独立 goroutine，默认 1s 一次；不持有 pipeline 锁。
- **tcpterm injector**：独立 goroutine + 有界 channel，避免 gVisor 注入阻塞快路径。
- **tcpterm outbound**：gVisor channel reader 把包投递到对应接口的 `egressCh`；
  不直接调用 `queue.Enqueue`，不持有队列所有权。

阶段 2 可扩展为多 RX/TX 队列：按 `FlowHash % N` 绑定 worker 与 queue，保证同流
有序；conntrack shard 按 tuple hash 分片，减少锁竞争。MVP 的接口不暴露
“单 goroutine”假设，`queue.Discipline` 明确声明非并发安全，由 owner 串行调用。

### 2.4 包所有权与生命周期

```
pool.Get
  → read into buffer
  → pipeline (single owner)
     ├─ drop: pool.Put
     ├─ local: handler owns; handler must Put when done
     ├─ egressCh send: egress owner owns; it calls queue.Enqueue,
     │                queue puts on drop/dequeue-write
     └─ tcpterm.Inject: tcpterm copies into gVisor PacketBuffer, then Put
```

规则：

1. `pkt.Buffer` **没有引用计数**；禁止两个 goroutine 同时持有同一个 buffer。
2. 需要异步/跨 goroutine 时，必须 `Clone()` 复制；或使用有界 channel 转移所有权。
3. `queue.Enqueue` **无论返回 queued 还是 dropped，都消费 buffer**；调用方不得再访问。
4. `tcpterm.Inject` 只读 buffer，复制到 gVisor 后由调用方 `Put`；接口注释必须写清。
5. pool 按 size class 管理（例如 256/512/1024/2048/4096/65536），避免每个包 `make`。
6. 所有 buffer 在 `Close` 时 drain 并归还 pool；统计 `outstanding` 检测泄漏。

---

## 3. 模块划分与 Go 接口草案

### 3.1 目录划分

```
cmd/fwdstack/              main、flag/config 加载、信号处理、daemon
internal/config/           Config、默认值、校验、热更新
internal/clock/            Clock/Timer；SystemClock；VirtualClock
internal/pkt/              Buffer、Pool、Meta、Batch、侵入式链表节点
internal/tunio/            wireguard/tun 适配；Device 接口；批量读写
internal/ip/               IPv4/IPv6 解析、校验和、分片重组、TTL/MTU
internal/route/            路由表、最长前缀匹配
internal/hostpath/         本机地址集合、TCP 终结匹配
internal/conntrack/        tuple、entry、hash table、TCP 状态机、GC
internal/nat/              NAT44、端口分配、校验和改写
internal/icmp/             ICMPv4/ICMPv6、错误生成、限速
internal/udp/              UDP 本地 mux（最小 socket 语义）
internal/tcpterm/          TCP 终结抽象接口
internal/tcpterm/gvisor/   gVisor netstack 适配实现
internal/portmap/          -L/-R、listener/dialer、nexus Publisher
internal/queue/            Queue 接口、FIFO、注册表
internal/queue/tuncake/    tun-cake 适配器（W-15）
internal/forward/          总装：pipeline、接口管理、worker/runner
internal/stats/            原子计数器、快照
internal/trace/            可选事件记录（测试/诊断）
internal/testutil/         packet builder、pcap replay、fake clock/device
```

### 3.2 依赖方向

`A → B` 表示 A 依赖 B；禁止反向依赖。

```
pkt        → stdlib
clock      → stdlib
config     → stdlib
stats      → clock, conntrack, nat, queue, tcpterm
ip         → pkt
route      → pkt
hostpath   → pkt
conntrack  → pkt, clock
nat        → pkt, ip, conntrack, clock
icmp       → pkt, ip
udp        → pkt, ip
tcpterm    → pkt
queue      → pkt, clock
portmap    → tcpterm, config
forward    → pkt, ip, route, hostpath, conntrack, nat, icmp, udp,
             tcpterm, queue, stats, config, clock, tunio
tunio      → pkt
cmd        → forward, config, tunio, queue, tcpterm
```

关键约束：

- `conntrack` 不 import `nat`；NAT 的翻译信息用 `conntrack.NATInfo` 纯数据结构表达。
- `queue` 不 import `forward`；`forward` 拥有 queue，并调用其拉模型接口。
- `tcpterm` 不 import `forward`；gVisor 适配器通过 `Sink` 回调把出站包送回。
- `portmap` 只依赖 `tcpterm` 和 `config`，不直接依赖 gVisor。

### 3.3 `internal/pkt`

```go
package pkt

type Direction uint8

const (
    DirIngress Direction = iota
    DirEgress
)

type Origin uint8

const (
    OriginForwarded Origin = iota
    OriginLocal
    OriginTerminated
)

type Meta struct {
    IfIndex   int
    FlowHash  uint32 // conntrack/五元组哈希；队列用它保序/分流
    Mark      uint32 // 策略标记（可为 fwmark）
    DSCP      uint8
    ECN       uint8
    Direction Direction
    Origin    Origin
    IngressTS int64 // monotonic ns
}

type Buffer struct {
    B    []byte // backing storage；包体是 B[Off : Off+Len]
    Off  int
    Len  int
    Meta Meta

    next *Buffer // 侵入式队列节点，仅 queue/flowset 使用
}

func (b *Buffer) Bytes() []byte { return b.B[b.Off : b.Off+b.Len] }
func (b *Buffer) WriteArea() []byte { return b.B[b.Off:] }
func (b *Buffer) Cap() int      { return cap(b.B) - b.Off }
func (b *Buffer) Reset()        { b.Off, b.Len = 0, 0; b.Meta = Meta{}; b.next = nil }

type Pool struct {
    // 内部按 size class 维护自由链表/sync.Pool
}

func NewPool(maxPacket int) *Pool
func (p *Pool) Get() *Buffer
func (p *Pool) Put(*Buffer)
func (p *Pool) Outstanding() int64

// Clone 复制包体与 Meta，用于必须跨 goroutine 的场景；调用方负责 Put。
func (b *Buffer) Clone(pool *Pool) *Buffer
```

设计要点：

- `Off` 预留头部空间，便于未来封装（UDP/IPsec）而不搬移包体；MVP 通常 `Off=0`。
- `next` 只给队列/flowset 使用；外部模块不得依赖，避免把调度结构泄漏到解析层。
- `Meta.FlowHash` 在 conntrack 查找后填入；队列按它做流亲和。未命中时为 0。
- 不在 `pkt` 里放 IPv4/IPv6 头结构；头解析在 `internal/ip`，避免包模型膨胀。

### 3.4 `internal/tunio`

```go
package tunio

type Event int

const (
    EventUp Event = 1 << iota
    EventDown
    EventMTUUpdate
)

type Device interface {
    // Read 读取一批包；len(sizes) >= len(bufs)。offset 为每个 buf 的起始偏移。
    Read(bufs [][]byte, sizes []int, offset int) (n int, err error)
    // Write 写入一批包；bufs[i][offset:] 是一个完整 IP 包。
    Write(bufs [][]byte, offset int) (n int, err error)
    MTU() (int, error)
    Name() (string, error)
    Events() <-chan Event
    BatchSize() int
    Close() error
}

type Config struct {
    Name       string
    MTU        int
    MultiQueue bool // MVP false
    VnetHdr    bool // 是否请求 IFF_VNET_HDR；默认 true（若内核支持）
}

func Open(cfg Config) (Device, error)
func FromFD(fd int, name string) (Device, error) // Android VpnService / 测试
```

实现说明：

- 适配 `golang.zx2c4.com/wireguard/tun`；不把其具体类型泄漏到 `forward`。
- Linux 下 `wireguard/tun` 在没有 `IFF_VNET_HDR` 时 `BatchSize()==1`，
  `Read` 一次只返回一个包；启用 vnet hdr 后 `Read` 可因 GSO 拆出多个 segment，
  `Write` 可批量/GRO。性能方案必须区分这两种模式（§9）。
- Android 用 `CreateUnmonitoredTUNFromFD` 的等价能力；iOS/macOS 只保留接口，
  阶段 2 评估。
- `Events()` 用于 MTU 变化和 up/down；MTU 变化必须刷新路由缓存和队列的 MTU 时间。

### 3.5 `internal/ip`

```go
package ip

type Version uint8

const (
    V4 Version = 4
    V6 Version = 6
)

type Info struct {
    Version  Version
    Src      netip.Addr
    Dst      netip.Addr
    Proto    uint8 // 传输层协议号；IPv6 扩展头解析后得到
    TTL      uint8
    DSCP     uint8
    ECN      uint8
    IHL      int // IPv4 首部长度；IPv6 固定 40 + 已解析扩展头
    L4Off    int
    L4Len    int
    FragOff  int
    MoreFrag bool
    FragID   uint32
    IsFrag   bool
}

func Parse(b []byte) (Info, error)
func ValidateChecksum(b []byte, info Info) bool
func SetTTL(b []byte, info *Info, ttl uint8)
func UpdateChecksum(b []byte, info Info) // IPv4 首部

// Reassembler 处理 IPv4 与 IPv6 分片；非分片包原样透传。
type Reassembler interface {
    // Feed 返回完整包（可能是新 buffer）与 complete；未完成时返回 nil,false。
    // 无论是否 complete，输入 b 的所有权都归 Reassembler；complete=true 时
    // 返回的 out 是一个新的、完整所有权的 buffer。
    Feed(info Info, b *pkt.Buffer, now int64) (out *pkt.Buffer, complete bool, err error)
    GC(now int64) int
    Stats() FragStats
}
```

语义：

- IPv4：校验 version/IHL/total length；首部校验和必须验证。分片偏移以 8 字节为单位；
  首片包含 L4 头；重组完成后再交给 conntrack。
- IPv6：解析固定头 + 常见扩展头（Hop-by-Hop、Routing、Fragment、Destination Options）；
  P52 起分片按 RFC 8200 重组：保留不可分片扩展头链，去除 8 字节 Fragment 头，
  把前一个 Next Header 指向 Fragment 头的 Next Header，并更新 IPv6 载荷长度；
  载荷为空的原子分片也可还原为未分片包。IPv6 仍不做 NAT（D3）。
- 截断/畸形包返回 `ErrMalformed`，由 pipeline 计数并丢弃，不 panic。
- 分片重组表有界：默认 1024 个 key / 4 MiB，30s 超时；超限丢弃最旧/新包并计数。
- `Info` 是值类型，不分配；`Parse` 不修改包体。
- L4 校验和：本地交付的 UDP/TCP/ICMP 必须验证；纯转发默认不验证（性能），
  但 NAT 改写后必须重算。配置可开启 `strict_l4_checksum`。

### 3.6 `internal/route`

```go
package route

type Route struct {
    Dst     netip.Prefix
    Gateway netip.Addr // 无效表示直连
    IfIndex int
    Src     netip.Addr // 源地址提示；无效表示由接口选择
    MTU     int        // 0 表示用接口 MTU
    Metric  int
}

type Table interface {
    Lookup(dst netip.Addr) (Route, bool)
    Add(r Route) error
    Remove(dst netip.Prefix, ifIndex int) bool
    Replace(r Route) error
    Routes() []Route
}

func New() Table
```

- 最长前缀优先；同前缀按 metric、ifIndex 稳定排序。
- 读路径使用不可变快照：控制面更新时重建排序路由表和“前缀长度 → 掩码前缀 →
  最佳路由”的索引；`Lookup` 按存在的前缀长度从长到短探测，命中即最长前缀。
  规则数不超过 4 时保留线性扫描，避免小表付出索引开销。阶段 2 仍可换 trie 或
  每流缓存。
- `Lookup` 返回 `Route` 值，不分配；`Dst` 已 mask。P20 基准见
  [benchmarks.md §13](benchmarks.md)。
- 没有路由 → 丢弃并计数；可按策略生成 ICMP unreachable（默认关闭，避免放大）。
- 网关不在直连子网 → 视为不可达；MVP 不做递归解析。
- 路由变更由 config/control plane 调用；与数据面读用 `atomic.Pointer` 快照或
  `RWMutex`，读路径无锁优先。

### 3.7 `internal/forward`

```go
package forward

type Verdict uint8

const (
    // Verdict 只描述 Ingest 返回时 buffer 的归属，不描述队列内部状态。
    VerdictDrop       Verdict = iota // buffer 已归还 pool
    VerdictLocal                     // 交给本地 ICMP/UDP handler；handler 负责 Put
    VerdictForward                   // 已交给目标接口的 egressCh/直写路径
    VerdictTerminated                // 已交给 tcpterm；tcpterm 已复制，Ingest 已 Put
)

type DropReason uint8

const (
    DropMalformed DropReason = iota
    DropChecksum
    DropNoRoute
    DropTTL
    DropFragTimeout
    DropCTInvalid
    DropCTLimit
    DropNATExhausted
    DropQueueFull
    DropAQM
    DropHostpathFull
    DropTCPTermFull
    DropPolicy
)

type Interface struct {
    ID      int
    Name    string
    Device  tunio.Device
    MTU     int
    Addrs   []netip.Prefix
    Queue   queue.Discipline // 出口队列；nil 表示直写
    Forward bool             // 是否允许转发

    // egressCh 由 forward 创建；所有出站生产者投递到这里，
    // 只有 egressLoop 消费并调用 Queue。容量默认 1024。
    egressCh chan *pkt.Buffer
}

type Engine struct {
    // routes, conntrack, nat, icmp, udp, tcpterm, hostpath, stats, config
}

func New(cfg config.Config, deps Dependencies) (*Engine, error)
func (e *Engine) Run(ctx context.Context) error
func (e *Engine) Ingest(ifIndex int, b *pkt.Buffer, now int64) Verdict
func (e *Engine) AddInterface(iface Interface) error
func (e *Engine) RemoveInterface(id int) error
func (e *Engine) Snapshot() stats.Snapshot
func (e *Engine) Close(ctx context.Context) error
```

`Ingest` 是数据面唯一入口；`Run` 负责启动每接口 reader、pipeline worker 与
egress owner。`Ingest` 在 `VerdictForward` 时只负责把 buffer 交给目标接口的
`egressCh`（非阻塞，满则丢弃并返回 `VerdictDrop`），**不**直接调用 `queue.Enqueue`；
因此它可以从任意单个 goroutine 调用，但同一接口的 pipeline 仍由 worker 串行化。
测试可以直接调用 `Ingest` 做确定性断言，不启动 goroutine；需要断言队列输出时，
显式运行 egress owner 或直接调用队列。

### 3.8 `internal/icmp`

```go
package icmp

type ErrorKind uint8

const (
    ErrDestUnreach ErrorKind = iota
    ErrTimeExceeded
    ErrFragNeeded
    ErrParamProblem
)

type Handler interface {
    // Handle 处理目的地址为本机的 ICMP；返回 handled=false 表示不归它管。
    Handle(b *pkt.Buffer, info ip.Info, now int64) (handled bool, err error)
    // SendError 以 orig 为引用包，生成 ICMP 错误并交给出口路径。
    SendError(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error
}

type Limiter struct {
    // token bucket；默认 100 包/秒，burst 100；按目的地址/类型限速
}

func NewHandler(cfg Config, tx Tx) Handler
```

- IPv4：echo reply、dest unreachable、time exceeded、frag needed；错误包必须引用
  原始 IP 头 + 至少 8 字节，且总长不超过 576 字节（RFC 792）。
- IPv6：echo reply、packet too big、dest unreachable、time exceeded（RFC 4443）；
  MVP 只做最小集合，不做 ND/RA。
- 错误生成必须限速，防止被用作放大器；`SendError` 失败只计数，不回递归。
- 收到的 ICMP 错误（目的不是本机）由 conntrack 的 `RELATED` 逻辑处理（§4.6）。

### 3.9 `internal/udp`

```go
package udp

type Endpoint interface {
    ReadFrom(p []byte) (n int, addr netip.AddrPort, err error)
    WriteTo(p []byte, addr netip.AddrPort) (int, error)
    LocalAddr() netip.AddrPort
    Close() error
}

type Tx interface {
    // Send 把本地 endpoint 生成的 UDP 包交给 forward 的出口路径。
    // 实现负责分配/复用 pkt.Buffer，并设置 src/dst；调用后所有权归 forward。
    Send(payload []byte, src, dst netip.AddrPort) error
}

type Mux interface {
    Bind(addr netip.AddrPort) (Endpoint, error)
    // Deliver 把目的为本机的 UDP 包交给匹配的 endpoint；
    // 返回 false 表示没有监听者，由调用方决定是否发 ICMP port unreachable。
    Deliver(b *pkt.Buffer, info ip.Info) (handled bool, err error)
    Close() error
}

func NewMux(cfg Config, tx Tx) Mux
```

- MVP 只需要一个最小 mux：按 `(local addr, port)` 精确匹配；不做 `SO_REUSEPORT`
  负载均衡、不做通配绑定冲突的完整 Linux 语义。
- UDP 转发不经过 mux：conntrack/NAT 后直接路由。
- 本地 UDP 校验和必须验证；回复时计算校验和。UDP 校验和为 0 表示未计算，
  发送时计算为 0 要写成 `0xFFFF`。
- 后续 DNS/DoH 等本地服务可以复用该接口。

### 3.10 `internal/clock`

```go
package clock

// Timestamp 是 monotonic 纳秒；既表示绝对时刻，也表示时长。
type Timestamp = int64

type Timer interface {
    C() <-chan struct{}
    Stop() bool
    Reset(deadline Timestamp) bool
}

type Clock interface {
    Now() Timestamp
    WaitUntil(ctx context.Context, deadline Timestamp) error
    NewTimer(deadline Timestamp) Timer
}

// SystemClock 用 time.Timer/timerfd；VirtualClock 只用于测试，支持精确推进。
type VirtualClock struct{ /* ... */ }
func (c *VirtualClock) Advance(d time.Duration)
```

### 3.11 `internal/stats` 与 `internal/config`

```go
package stats

type Counters struct {
    Packets, Bytes, Drops, ECNMarks uint64
    // 按 DropReason 的数组；原子递增
}

type Snapshot struct {
    Global   Counters
    Ifaces   map[int]IfaceSnapshot
    CT       conntrack.Stats
    NAT      nat.Stats
    Queues   map[int]queue.Stats
    TCPTerm  tcpterm.Stats
    Uptime   time.Duration
}

type Collector struct{ /* ... */ }
func (c *Collector) Snapshot() Snapshot
```

```go
package config

type Config struct {
    Ifaces    []IfaceConfig
    Routes    []RouteConfig
    Conntrack ConntrackConfig
    NAT       NATConfig
    ICMP      ICMPConfig
    TCP       TCPConfig
    Queues    []QueueConfig
    PortMap   []PortMapConfig
    LogLevel  string
    Trace     bool
}

type IfaceConfig struct {
    Name    string
    MTU     int
    Addrs   []string // "192.0.2.1/24"
    Forward bool
    Queue   string // queue kind；空表示直写
}

type RouteConfig struct {
    Dst     string // "0.0.0.0/0"
    Gateway string
    Iface   string
    Metric  int
}

type ConntrackConfig struct {
    MaxEntries         int
    Buckets            int
    GCInterval         time.Duration
    TCPLoose           bool
    TCPLiberal         bool
    EstablishedTimeout time.Duration
}

type NATConfig struct {
    Enabled  bool
    Mode     string // "endpoint-dependent" | "endpoint-independent"
    PortMin  uint16
    PortMax  uint16
    Hairpin  bool
    SNAT     []SNATConfig
    DNAT     []DNATConfig
}

type SNATConfig struct {
    Iface  string
    Source string
    To     string
}

type DNATConfig struct {
    Iface  string
    Proto  string
    Dest   string // 外部监听地址
    To     string // 内部目标
    Enable bool
}

type ICMPConfig struct {
    Rate  int
    Burst int
}

type TCPConfig struct {
    MaxConns   int
    RecvBuffer int
    SendBuffer int
    Congestion string // "cubic" | "reno"
}

type QueueConfig struct {
    Iface int
    Kind  string
    Limit int
    Raw   map[string]string
}

type PortMapConfig struct {
    ID          string
    Direction   string // "L" | "R"
    Proto       string
    Bind        string
    Target      string
    IdleTimeout time.Duration
    MaxConns    int
    Enabled     bool
}

func Default() Config
func (c Config) Validate() error
func Load(path string) (Config, error)
```

配置校验必须在启动时失败（unknown queue kind、NAT 地址不在接口、端口范围非法、
conntrack max 太小等），不允许带病运行。

---

## 4. 连接跟踪（conntrack）

### 4.1 语义基线

以 Linux netfilter conntrack 为语义基线，而不是自己发明一套：

- 每条连接有两个方向的 tuple：**original** 与 **reply**；reply 是 original 的
  地址/端口反转。
- 表中每个 entry 登记两个方向的 key，因此一次哈希查找即可命中正向或反向包。
  Linux 文档也明确：entry 在表中出现两次，`nf_conntrack_max` 的“平均链长 2”
  就是这个原因。
- 对外状态：`NEW / ESTABLISHED / RELATED / INVALID`；TCP 内部还有
  `SYN_SENT / SYN_RECV / ESTABLISHED / FIN_WAIT / CLOSE_WAIT / LAST_ACK /
  TIME_WAIT / CLOSE`。
- 超时默认对齐 Linux；`nf_conntrack_tcp_loose` 的“接管已建立连接”语义作为
  可配置项；`nf_conntrack_tcp_be_liberal` 作为可配置项。
- 支持 zone（默认 0），用于隔离重叠地址空间（多 TUN/多租户）。
- MVP 不做 helper/expectation/ALG；`RELATED` 只用于 ICMP 错误（以及未来
  expectation 的接口预留）。

### 4.2 数据结构

```go
package conntrack

type Zone uint16

type Tuple struct {
    Src, Dst     netip.Addr
    SPort, DPort uint16
    Proto        uint8
    Zone         Zone
}

func (t Tuple) Reverse() Tuple
func (t Tuple) IsZero() bool

type Direction uint8

const (
    DirOrig Direction = iota
    DirReply
)

type State uint8

const (
    StateNew State = iota
    StateEstablished
    StateRelated
    StateInvalid
)

type TCPState uint8

const (
    TCPNone TCPState = iota
    TCPSynSent
    TCPSynRecv
    TCPEstablished
    TCPFinWait
    TCPCloseWait
    TCPLastAck
    TCPTimeWait
    TCPClose
)

type Status uint32

const (
    StatusSeenReply Status = 1 << iota
    StatusAssured
    StatusConfirmed
    StatusSrcNAT
    StatusDstNAT
    StatusDying
    StatusLocal
)

type NATInfo struct {
    // 正向（original 方向）改写：Src 与 Dst 至少一个有效。
    SrcXlate netip.AddrPort
    DstXlate netip.AddrPort
    SrcSet   bool
    DstSet   bool
}

type Entry struct {
    Orig  Tuple // 原始方向（NAT 前）
    Reply Tuple // Orig.Reverse()，NAT 前
    // 查找 key：KeyOrig 为 NAT 前正向；KeyReply 为 NAT 后反向。
    KeyOrig  Tuple
    KeyReply Tuple

    Proto   uint8
    Zone    Zone
    State   State
    TCP     TCPState
    Status  Status
    NAT     NATInfo
    Timeout time.Duration
    LastSeen int64 // atomic，monotonic ns

    Packets [2]uint64 // atomic
    Bytes   [2]uint64 // atomic

    TCPTracker TCPTracker

    refs int32 // atomic；GC 与 in-flight 查找的协调
    // shard 链表节点、LRU 节点等由实现持有
}
```

**为什么把 `KeyOrig/KeyReply` 单独存**：NAT 之后，反向包的查找 key 不再是
`Reply`，而是 `Reply` 经过 DNAT/SNAT 变换后的值。显式存两个 key 可以避免每次
查找都重算 NAT 变换，也便于测试断言。

### 4.3 表结构与查找

```go
type Table interface {
    Lookup(t Tuple) (*Entry, bool)
    // Create 在 NAT 决策之后调用；entry 的 KeyOrig/KeyReply 必须已填好。
    Create(e *Entry, now int64) error
    Update(e *Entry, dir Direction, p L4Info, now int64) Verdict
    Delete(e *Entry)
    GC(now int64) int
    Stats() Stats
    Close()
}

type L4Info struct {
    TCPFlags uint8 // SYN/FIN/RST/ACK...
    Seq, Ack uint32
    Window   uint16
    ICMPType uint8
    ICMPCode uint8
    ICMPID   uint16
}

type Verdict uint8

const (
    Accept Verdict = iota
    DropInvalid
    DropLimit
)
```

实现建议：

- **分片**：`2^N` 个 shard（默认 256），每个 shard 一个 `sync.RWMutex` +
  `map[Tuple]*Entry` + LRU 链表。`shard = hash(t) & (N-1)`。
- **哈希**：标准库 `hash/maphash`，seed 每进程随机；测试注入固定 seed。
  哈希输入是规范序列化：`zone | proto | addrlen | src | dst | sport | dport`。
  不使用 `netip.Addr` 的 `String()`，避免分配。
- **热路径**：`Lookup` 取 RLock，命中原子的 `LastSeen/Packets/Bytes` 更新；
  只有状态迁移、NAT 分配、删除才取写锁。这样转发包不需要每包独占锁。
- **插入**：新建 entry 时同时写 `KeyOrig` 与 `KeyReply` 两个 map key；计数按
  entry 计一次（不是 key 数）。`Create` 必须检测两个 key 的冲突：同一 entry
  重复插入是幂等的；不同 entry 冲突时丢弃新流并计数（或由 NAT 层换端口重试），
  不得覆盖已有 entry。
- **容量**：`MaxEntries` 默认 65536；达到上限时从当前 shard 的 LRU 尾部淘汰。
  若尾部 entry `refs>0`（in-flight），标记 `StatusDying` 并尝试下一个；
  淘汰计数单独统计，不静默。
- **GC**：默认 1s 扫描所有 shard；`now - LastSeen > Timeout` 则删除。删除时
  从两个 key 移除；`refs>0` 时先 `StatusDying`，最后一个 `Release` 做 finalize
  （释放 NAT 端口、归还对象）。默认不池化 entry，交给 Go GC；如后续需要，
  再引入 entry pool。
- **测试**：所有时间由 `now int64` 参数传入，不读 `time.Now()`；表可以注入
  `Hasher`；确定性测试覆盖 tuple 反转、双向命中、NAT key、超时边界、容量淘汰。

### 4.4 超时

默认值对齐 Linux（`nf_conntrack_*`）：

| 协议/状态 | 默认超时 | 说明 |
|---|---:|---|
| TCP SYN_SENT | 120s | 发起方只发了 SYN |
| TCP SYN_RECV | 60s | 收到 SYN+ACK |
| TCP ESTABLISHED | 432000s（5 天） | Linux 默认；移动 VPN 可调小 |
| TCP FIN_WAIT | 120s | |
| TCP CLOSE_WAIT | 60s | |
| TCP LAST_ACK | 30s | |
| TCP TIME_WAIT | 120s | |
| TCP CLOSE | 10s | |
| TCP unacknowledged | 300s | 有未确认数据 |
| TCP max_retrans | 300s | 达到最大重传后 |
| UDP | 30s | |
| UDP stream | 120s | MVP 可选，默认关闭 |
| ICMP | 30s | |
| 其他协议 | 600s | generic |

- `ASSURED`：双向都见过流量后置位，超时按 established 计；未 assured 的
  entry 更短命（实现可按状态表使用对应值）。
- `nf_conntrack_tcp_loose`：默认 `true`。非 SYN 的 ACK/数据如果找不到 entry，
  可以“接管”为 ESTABLISHED；设为 false 则丢弃。移动 VPN 断线重连场景建议 true。
- `nf_conntrack_tcp_be_liberal`：默认 `false`。开启时只有窗口外 RST 标记 INVALID；
  关闭时窗口外 RST/其他异常更严格。MVP 先实现基本窗口检查，liberal 作为开关。
- 超时不是“精确定时器”，而是 GC 扫描；因此实际回收时间 = timeout + [0, GC interval]。
  对 NAT 端口释放可接受；对测试用 VirtualClock 精确推进。

### 4.5 TCP 状态机与窗口跟踪

```go
type TCPTracker struct {
    State     TCPState
    TD_End    uint32 // 本方向已确认的右沿
    TD_MaxEnd uint32 // 对端通告的最大右沿
    TD_MaxWin uint32 // 对端通告的最大窗口
    TD_Scale  uint8  // 窗口缩放因子
    Retrans   uint8
    LastDir   Direction
}

func (t *TCPTracker) Update(dir Direction, p L4Info, now int64, cfg TCPConfig) (TCPState, Verdict)
```

规则（对齐 Linux `tcp_conntracks` 的核心语义）：

1. 首包 SYN（无 ACK）→ `SYN_SENT`；首包 SYN+ACK（loose）→ `SYN_RECV`；
   首包 ACK（loose）→ `ESTABLISHED`。
2. `SYN_SENT` 收到 SYN+ACK → `SYN_RECV`；收到 ACK → `ESTABLISHED`。
3. `SYN_RECV` 收到 ACK → `ESTABLISHED`；收到 RST → `CLOSE`。
4. `ESTABLISHED` 收到 FIN → `FIN_WAIT`（发起方）或 `CLOSE_WAIT`（被动方）；
   后续 ACK/FIN 按方向推进到 `LAST_ACK`/`TIME_WAIT`/`CLOSE`。
5. 任何状态收到 RST → `CLOSE`；但窗口外 RST 在非 liberal 模式下可判 INVALID。
6. 非法 flag 组合（如 SYN+FIN）→ INVALID（可配置宽松）。
7. 窗口跟踪：用 seq/ack 与 `TD_End/TD_MaxEnd/TD_MaxWin` 判断包是否在窗口内；
   处理窗口缩放（SYN 中协商，之后按 scale 解释）。MVP 先做“基本窗口 + 序列号
   合理性检查”，完整 SACK/重传窗口跟踪在 W-12 的第二个提交补齐；接口不变。
8. `Retrans` 计数：同一方向连续重传超过 `max_retrans` 后使用更短超时；
   MVP 可只计数不改变状态，避免误杀。
9. 状态迁移必须幂等：重复包、乱序包不应把 ESTABLISHED 退回 SYN_SENT。

> 注意：conntrack 的 TCP 状态机只用于“这条流是否还活着/是否合法”，
> 不负责重传、拥塞控制、窗口管理。真正的 TCP 语义由端点和（本地终结时的）
> gVisor 负责。不要把 conntrack 当成 TCP 实现。

### 4.6 ICMP 错误与 RELATED

- 收到 ICMP 错误（dest unreachable/time exceeded/param problem）时：
  1. 解析外层 IP + ICMP 头；
  2. 取出内嵌的原始 IP 头 + 至少 8 字节 L4 头，构造内层 tuple；
  3. 在 conntrack 表中按**反向**查找（错误包是对原流的回复方向）；
  4. 命中则标记 `RELATED`，把错误转发给原始发送方；转发前按 entry 的 NAT
     反向改写内层 IP/L4 头（以及外层目的地址）；
  5. 未命中则按策略丢弃/本地处理，计数 `icmp_unmatched`。
- ICMP 错误只应发给原始流的发送方；不要转发给无关主机，避免反射/放大。
- 限速：同一 entry 的 ICMP 错误转发限速（例如 10pps），防止错误风暴。
- `RELATED` 不创建新 entry；它是原 entry 的派生事件。未来 expectation 可以
  复用 `RELATED` 状态，但 MVP 不实现 ALG。

### 4.7 Zone

- `Tuple.Zone` 默认 0；配置可以按接口/租户分配 zone。
- 哈希包含 zone；不同 zone 的同五元组互不影响。
- NAT 端口分配默认全局（按 `proto + 外部 IP`）以避免跨 zone 冲突；若不同 zone
  使用不同外部 IP，可按 `(zone, proto, extIP)` 分区。
- 测试必须覆盖：同五元组不同 zone 两条 entry、NAT 端口不冲突、GC 分别回收。

### 4.8 统计与可观测

```go
type Stats struct {
    Entries      int64
    MaxEntries   int64
    Inserts      uint64
    Evictions    uint64
    GCDeleted    uint64
    LookupHit    uint64
    LookupMiss   uint64
    Invalid      uint64
    CreateFailed uint64
    PerProto     [256]ProtoStats
}
```

- 所有计数器 `atomic.Uint64`；快照时读取，不在热路径加锁。
- trace 事件（可选）：`ct_lookup`, `ct_create`, `ct_update`, `ct_delete`,
  `ct_evict`, `nat_alloc`, `nat_release`；生产默认 Noop。
- 诊断命令：`fwdstack ct list`（未来）只读快照，不阻塞数据面。

---

## 5. NAT44

### 5.1 语义

MVP 支持：

- **SNAT**：内网 → 外网，改写源 IP/端口；用于共享出口地址。
- **DNAT**：外网 → 内网/本机服务，改写目的 IP/端口；用于端口映射/发布。
- **SNAT + DNAT（hairpin）**：内网访问发布地址时同时做 DNAT 和 SNAT；
  作为可选功能，默认关闭，避免路由/回环复杂性。
- **不做**：NAT66、NAT64、ALG、FTP/SIP 期望连接、动态端口预测。

NAT 只处理 IPv4；IPv6 按 D3 透传（不创建 NAT 映射，但可以创建 conntrack entry
用于统计/状态，取决于配置）。

### 5.2 映射与端口分配

```go
package nat

type MappingMode uint8

const (
    // 每个 (proto, 内部 src, 内部 port, 外部 dst) 一个映射；
    // 最接近 Linux 的按目的地址分配，冲突最少。
    MappingEndpointDependent MappingMode = iota
    // 每个 (proto, 内部 src, 内部 port) 一个映射，跨目的地址复用；
    // 更接近 full-cone，但端口冲突和安全性需要额外策略。
    MappingEndpointIndependent
)

type SNATRule struct {
    OutIf   int
    Source  netip.Prefix
    To      netip.Addr // 外部源地址；无效表示使用出口接口主地址
    PortMin uint16
    PortMax uint16
}

type DNATRule struct {
    InIf    int
    Proto   uint8
    Dest    netip.AddrPort // 外部监听地址
    To      netip.AddrPort // 内部目标
    Enabled bool
}

type Config struct {
    Enabled     bool
    Mode        MappingMode
    SNAT        []SNATRule
    DNAT        []DNATRule
    PortMin     uint16 // 默认 1024
    PortMax     uint16 // 默认 65535
    Hairpin     bool
}

type Stats struct {
    SNATAllocs, SNATFailures uint64
    DNATAllocs, DNATFailures uint64
    PortExhausted            uint64
    Rewrites                 uint64
}
```

端口分配算法（SNAT）：

1. 首选原端口 `p`（若在 `[PortMin, PortMax]` 且 `(proto, extIP, p)` 未被占用）。
2. 否则从 `hash(internal tuple) % range` 开始线性/二次探测，最多扫描整个范围；
   避免顺序分配导致的预测性。
3. 找到一个空闲端口后，写入 entry 的 `NAT.SrcXlate`，并登记 port allocator。
4. 同一内部 `(srcIP, srcPort)` 在 endpoint-independent 模式下优先复用已有映射；
   endpoint-dependent 模式下每个外部目的地可以独立映射。
5. 端口耗尽：丢弃包，`PortExhausted++`；可选发送 ICMP administratively prohibited
   （默认不发送，避免放大）。
6. entry finalize 时释放端口；`refs>0` 的延迟 finalize 必须先于端口复用。
7. 端口分配器必须并发安全：多个 pipeline worker 可能同时为新流分配端口。
   推荐按 `(proto, extIP)` 分片，每个 shard 用 bitmap/区间树 + 锁；先“预留”，
   再插入 conntrack；插入失败/规则回滚时必须释放预留，避免端口泄漏。
8. `PortExhausted` 是容量问题，不是正常丢包；监控必须能区分。

DNAT 不需要端口分配（目标端口由规则指定），但要检查目标地址/端口是否合法；
DNAT 到本机地址的流量在 MVP 中**不进入** `tcpterm`（见 §6.4），只用于转发到
其它主机或本机 UDP/ICMP 服务。

### 5.3 报文改写与校验和

```go
func RewriteForward(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error
func RewriteReply(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error
```

规则：

- 正向：
  - SNAT：改 `src IP`、`src port`（TCP/UDP）或 ICMP echo id；
  - DNAT：改 `dst IP`、`dst port`；
  - 先改 IP，再改 L4；最后更新 IPv4 首部校验和与 L4 校验和。
- 反向：
  - 用 `KeyReply` 命中后，按 `NAT` 的反向映射改回；
  - SNAT 的反向是改 `dst`；DNAT 的反向是改 `src`。
- 校验和：
  - IPv4 首部：RFC 1624 增量更新；或整头重算（首部小，重算也可）。
  - TCP/UDP：伪首部包含源/目的 IP，地址/端口变化都要增量更新；如果原校验和
    是 0（UDP 未计算），保持 0 或按配置计算；UDP 计算结果为 0 时写 `0xFFFF`。
  - ICMP：改 echo id 时更新 ICMP 校验和；ICMP 错误的内层 IP/L4 也要改，
    外层 ICMP 校验和重算。
- 不要依赖网卡 checksum offload；TUN 路径上默认没有 offload。若未来接入
  支持 offload 的链路，必须显式标记 `ChecksumPartial`，不能在已部分计算的和上
  再做增量。
- NAT 改写后 `FlowHash` 可以保持不变（同一 entry），队列仍按原流保序；
  也可以按新 tuple 重算，MVP 保持不变。

### 5.4 分片、MTU 与 hairpin

- **入站 IPv4/IPv6 分片**：在 conntrack 与本地 L4 判定之前重组；否则非首片没有
  L4 头，无法做 NAT/端口匹配。重组失败/超时/超限丢包并计数。
- **出站分片**：NAT 改写后如果 `len > egress MTU`：
  - DF=0：按 IPv4 分片；每个分片复制 L4 校验和（L4 校验和覆盖整个数据报，
    分片共享同一个值），重新计算每个 IP 首部校验和；
  - DF=1：丢弃并生成 ICMP frag needed（IPv4）或 packet too big（IPv6），
    携带出口 MTU。
- **IPv6**：D3 透传；不做 NAT，但 P52 起在入站路径重组分片，重组完成后再做
  本地判定或转发。转发时只递减 hop limit、查路由、按 MTU 生成 ICMPv6 packet
  too big。未完成的分片在有界表中等待，超时/超限计数丢弃。
- **Hairpin**：内网客户端访问外部发布地址时，DNAT 到内部目标后再 SNAT 到
  网关地址；回复路径要能命中同一 entry。MVP 默认关闭；开启时需要额外路由/
  回环测试，避免把包送回 TUN 形成环。
- **ICMP 错误**：NAT 后收到 ICMP 错误，内层原始包可能已被 NAT 改写；按 entry
  的 NAT 信息反向还原后再转发（§4.6）。

### 5.5 NAT66 边界

D3 决定 MVP 不做 NAT66。设计上保留：

- `conntrack.Tuple` 对 IPv4/IPv6 通用；
- `nat.Config` 的规则带地址族，未来可加 `NAT66Rule`；
- `ip.Info` 已包含 Version，NAT 层按版本分派；
- 但 G1 验收不包含 NAT66；IPv6-only 网络在 MVP 中只能透传，不能共享地址。
  这是明确的产品限制，必须在 README/部署文档中写明（§10 D3）。

---

## 6. TCP 路线裁决（D2）

### 6.1 需求拆解

“用户态 TCP”在 fwdstack 里其实有两种完全不同的需求：

1. **转发 TCP**：包从 TUN 进来，目的地址不是本机，只需要按五元组做 conntrack、
   NAT、路由、转发。**不需要 TCP 状态机**，更不需要拥塞控制。内核转发路径就是
   这样工作的：TCP 端点在没有本地 socket 时不会参与转发。
2. **本地终结 TCP**：目的地址/端口属于 fwdstack（`-L` listener，或本机服务），
   需要完成三次握手、收发数据、FIN/RST、窗口、重传、拥塞控制、keepalive。
   这才是“完整 TCP 状态机”的需求来源。

因此，D2 的“自研 vs 嵌入”只应针对第 2 种需求裁决；把整个转发数据面塞进
gVisor 是过度设计，也会破坏 §2 的快路径和队列控制。

### 6.2 选项对比

| 维度 | A. 自研 TCP | B. 嵌入 gVisor netstack | C. 移植 lwIP / cgo |
|---|---|---|---|
| 成熟度 | 从零开始，风险最高 | 生产级，SACK/RACK/CUBIC/Reno、窗口缩放、keepalive、PMTU 等 | lwIP 成熟，但 C/单线程/pbuf 模型 |
| 到 MVP 的时间 | 数月到数年，且难以覆盖边界条件 | 天到周级集成 | 需要 cgo、构建/内存/回调桥接，周期长 |
| 与 Go 生态 | 原生 | 原生 Go，Apache-2.0 | cgo + C，调试/构建复杂 |
| 依赖/API 稳定性 | 完全自控 | 模块大、API 不承诺 semver；需 pin commit + vendor | lwIP 稳定但 C API/内存模型不同 |
| 性能 | 可做到最轻，但需要大量调优 | 有 buffer/refcount/goroutine 开销；只用于本地终结可接受 | 单线程/零拷贝可调，但与 Go 并发模型冲突 |
| 安全/边界 | 自己承担全部 CVE/模糊测试 | 上游测试/生产验证充分 | lwIP 有长期验证，但移植层需自证 |
| 可维护性 | 长期负担 | 升级需适配 API；但可隔离 | 双语言维护负担 |
| 许可证 | 自有 | Apache-2.0 | BSD |

gVisor 的公开文档明确说明：netstack 可独立复用，但 **API 不保证稳定，也不以
Go module 版本方式发布**。这决定了集成必须 pin 具体 commit、vendor，并把
gVisor 类型限制在 `internal/tcpterm/gvisor` 内，不能泄漏到其它模块。

### 6.3 裁决

**D2 结论：MVP 采用 B，但限定为“TCP 终结平面”，不自研 TCP。**

具体表述：

1. `forward` 的转发快路径**不经过 gVisor**；TCP 转发仍然只做 conntrack/NAT/路由。
2. 只有 `hostpath.MatchTCP(tuple)` 命中的包才注入 gVisor netstack。
3. gVisor 负责：三次握手、序列号/窗口、重传/RTO、SACK/RACK、Reno/CUBIC、
   延迟 ACK、keepalive、TIME_WAIT、接收缓冲调节等端点语义。
4. fwdstack 负责：TUN I/O、包分类、本地地址/端口集合、把 gVisor 出站包接回
   出口 pipeline、连接数/内存上限、统计。
5. `internal/tcpterm` 是抽象接口；gVisor 只是 `gvisor` 实现。未来若自研或换
   lwIP，`forward` 不改。
6. **自研 TCP 不在阶段 1**。G1 之后重新评估的条件见 §6.6；不是永久否决。

为什么不是“把整个 gVisor stack 当 fwdstack”：

- gVisor 自带 iptables/NAT/路由/端口管理，和本文的 conntrack/NAT/portmap 重复；
- 其转发路径的 buffer/refcount/goroutine 成本会拖累 50k pps 目标；
- 队列插件需要细粒度控制出口包，gVisor 的 qdisc 接口不足以承载 tun-cake；
- 我们只需要 TCP 端点，不需要它的 socket 层、sentry、sandbox 等大部分代码。

### 6.4 gVisor 集成设计

```
forward pipeline
  │
  ├─ hostpath.MatchTCP(tuple)?
  │      │ yes
  │      ▼
  │   tcpterm.Inject(b)  ──copy──►  channel.Endpoint (inbound)
  │                                   │
  │                                   ▼
  │                             gVisor tcpip.Stack
  │                             (ipv4 + tcp only)
  │                                   │
  │                                   ▼
  │                             gonet.TCPListener/Conn
  │                                   │
  │                             portmap proxy ──► host net / target
  │                                   │
  │                             channel.Endpoint (outbound)
  │                                   │
  │      ┌────────────────────────────┘
  │      ▼
  └─► tcpterm.Sink(b) ──► forward egress (route/queue/TUN)
```

关键点：

- **只启用 IPv4 + TCP**（IPv6 本地 TCP 在 D3 阶段 2 再评估）。gVisor stack 的
  NIC 使用 `channel.New(...)`；`CreateNICWithOptions`，`AddProtocolAddress` 添加
  本机地址；`SetRouteTable` 指向该 NIC。不启用 forwarding。
- **入站注入**：把 `pkt.Buffer` 的 IP 包复制到 `stack.PacketBuffer`（保留
  headroom），调用 `channel.Endpoint.InjectInbound(header.IPv4ProtocolNumber, pkt)`。
  复制是必要的：gVisor 有自己的引用计数/所有权；不能把 fwdstack 的 buffer
  直接交出去。复制成本只发生在本地 TCP，不影响转发基线。
- **出站回收**：从 `channel.Endpoint.Read()` 取 `*stack.PacketBuffer`，复制/转换
  为 `pkt.Buffer`，设置 `Meta.Origin=OriginTerminated`，交给 `tcpterm.Sink`。
  Sink 再走路由/队列/TUN。注意 gVisor 出站包已经带好 IP/TCP 头与校验和；
  fwdstack 不再改，除非未来做 NAT。
- **本地地址/端口匹配**：
  - listener：`hostpath` 登记 `(localIP, port)`；SYN 命中即注入；
  - 已建立连接：gVisor accept 后把四元组登记到并发 map；后续包命中；
  - 关闭/超时：从 map 删除；TIME_WAIT 仍由 gVisor 管理，map 保留到 gVisor
    完成或超时，避免误转发。
  - `MatchTCP` 必须是无锁/低锁的读路径；用 `sync.Map` 或 sharded RWMutex。
- **背压**：注入走有界队列（默认 1024 包）+ 单 injector goroutine；队列满丢弃
  并计数 `tcpterm_ingress_drop`。不能阻塞转发 worker。
- **连接上限**：`MaxConns`、每连接 recv/send buffer（gVisor
  `TCPReceiveBufferSizeRangeOption` / `TCPSendBufferSizeRangeOption`）可配；
  默认 1MB/1MB，上限 4MB（与 gVisor 默认一致）。移动端可调小到 256KB。
- **gVisor 参数**：默认开启 SACK、RACK；拥塞控制 CUBIC（可配 Reno）；
  延迟 ACK 开启；keepalive 默认 2h/75s/9 次，可配。SYN cookies 作为可选。
- **生命周期**：`Stack.Close` 先停止注入、关闭 listeners、等待连接 drain，
  再关闭 channel endpoint。`gonet` 的 `net.Conn` 关闭要传播到 gVisor endpoint。
- **依赖隔离**：`gvisor.dev/gvisor` 用具体 commit 的 pseudo-version pin；
  `go mod vendor`；所有 gVisor import 只在 `internal/tcpterm/gvisor`。禁止
  其它包 import `gvisor.dev/gvisor/...`，用 CI 的 `go list` 检查。

### 6.5 `internal/tcpterm` 接口

```go
package tcpterm

type Tuple struct {
    Src, Dst netip.AddrPort
    Proto    uint8
}

type Conn interface {
    Read(p []byte) (int, error)
    Write(p []byte) (int, error)
    Close() error
    CloseRead() error
    CloseWrite() error
    LocalAddr() netip.AddrPort
    RemoteAddr() netip.AddrPort
    SetDeadline(t time.Time) error
}

type Listener interface {
    Accept(ctx context.Context) (Conn, error)
    Close() error
    Addr() netip.AddrPort
}

type Stats struct {
    Conns        int64
    Accepted     uint64
    Dialed       uint64
    Injected     uint64
    InjectDrops  uint64
    Outbound     uint64
    HandshakeErr uint64
}

type Stack interface {
    // Listen 在本机地址上监听 TCP；用于 -L。
    Listen(addr netip.AddrPort) (Listener, error)
    // Dial 从本机地址发起 TCP；用于 -R/代理出站。
    Dial(ctx context.Context, local, remote netip.AddrPort) (Conn, error)
    // Match 判断一个 TCP 包是否属于终结平面。
    Match(t Tuple) bool
    // Inject 注入入站包；函数返回后调用方可以 Put buffer。
    Inject(b *pkt.Buffer) error
    // SetSink 设置 gVisor 出站包的接收器；必须在 Run 前调用。
    SetSink(sink func(*pkt.Buffer) error)
    Stats() Stats
    Close(ctx context.Context) error
}
```

- `Match` 语义：listener SYN、已建立四元组、TIME_WAIT 四元组都返回 true；
  其余返回 false。实现必须保证并发安全。
- `Inject` 只接受 IPv4 TCP 包；非 TCP/非 IPv4 返回错误并计数，不 panic。
- `Sink` 返回错误时，gVisor 出站包被丢弃并计数；不能反向阻塞 gVisor 的
  channel reader 太久。
- 测试实现 `tcpterm/fake`：用内存 pipe 模拟 listener/dialer，用于 portmap 和
  forward 的确定性测试，不依赖 gVisor。

### 6.6 风险与退出条件

风险：

1. **依赖体积/构建时间**：gVisor 仓库大，vendor 后二进制/构建时间上升。
   缓解：只 import 必要包；CI 缓存；把 gVisor 代码隔离在一个包。
2. **API 漂移**：pin commit；升级走独立 PR + 回归；不跟随 master。
3. **性能**：本地 TCP 终结的吞吐/延迟不如内核；明确它不在 50k pps 转发基线内，
   单独设 TCP 指标（§9）。
4. **语义重复**：gVisor 自己的 TCP 状态与 conntrack 的 TCP 状态可能不一致；
   因为本地 TCP 跳过 conntrack，只有统计/本地 UDP/ICMP 走 conntrack，避免双状态机。
5. **NAT 与本地终结的交互**：MVP 明确“DNAT 到本机地址不进入 tcpterm”；
   如果未来要支持，需要设计反向 NAT 与 gVisor 出站包的关联，不能临时打补丁。
6. **Android 构建**：gVisor 的部分包可能依赖 Linux 特性；需要在 Android
   `GOOS=android` 下验证；若不可用，W-13 需要重新裁决（这是 D2 的实质风险）。

退出条件（G1 后重新评估自研）：

- 本地 TCP 终结的连接数/吞吐成为瓶颈，且 profiling 证明 gVisor 占主导；
- 二进制/内存/启动时间超出移动端预算；
- gVisor 在目标 Android 内核/架构上不可用；
- 需要 gVisor 不支持的定制（例如与 tun-cake 更深的零拷贝/ pacing 集成）。
满足任一条且有明确收益时，启动自研/替代评估；否则继续用 gVisor。

---

## 7. 端口映射 `-L/-R`

### 7.1 语义

- `-L [bind:]port:target`：**本地监听**。fwdstack 在本地地址（通常是 VPN 分配给
  本机的地址）上监听 TCP；收到连接后，向 `target` 发起出站连接并双向转发。
  用于“把本机可达的服务发布到 VPN 对端”。
- `-R [bind:]port:target`：**远端监听**。fwdstack 通过 nexus/远端控制通道请求
  在远端监听；远端接受连接后，通过通道把字节流送回 fwdstack，fwdstack 再连接
  本地 `target`。用于“把远端服务映射到本地/让远端访问本地”。
- `target` 可以是 `host:port`、`unix:` 或 nexus 内部服务名；MVP 先支持
  `host:port`。
- 协议 MVP 只做 TCP；UDP 端口映射阶段 2。
- 连接生命周期：accept → dial（带超时）→ 双向 copy（半关闭传播）→ 空闲超时
  → 关闭。任何一侧关闭都要传播 FIN；RST 直接关闭两侧。

### 7.2 接口

```go
package portmap

type Direction uint8

const (
    LocalForward  Direction = iota // -L
    RemoteForward                  // -R
)

type Spec struct {
    ID          string
    Direction   Direction
    Proto       string // "tcp"
    Bind        netip.AddrPort
    Target      string
    IdleTimeout time.Duration
    MaxConns    int
    Enabled     bool
}

type Status struct {
    Spec      Spec
    Listening bool
    Active    int
    LastError string
}

type Manager interface {
    Apply(ctx context.Context, specs []Spec) error // 声明式 reconcile
    Status() []Status
    Close(ctx context.Context) error
}

type Dialer interface {
    DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

type Publisher interface {
    Publish(ctx context.Context, spec Spec) error
    Unpublish(ctx context.Context, spec Spec) error
}
```

实现选择：

- `-L`：`tcpterm.Stack.Listen(bind)` 得到 `tcpterm.Listener`；accept 后用
  `Dialer` 连接 target；双向 copy 使用 `io.Copy` + 半关闭，buffer 用 `sync.Pool`。
- `-R`：需要 `RemoteListener` 抽象。MVP 可以定义一个
  `RemoteTransport` 接口，由 nexus 适配器实现：
  ```go
  type RemoteTransport interface {
      // Listen 请求远端在 addr 上监听；返回的 Listener 产出远端连接。
      Listen(ctx context.Context, spec Spec) (net.Listener, error)
      // Dial 通过远端通道连接 target；用于 -R 的另一种方向。
      Dial(ctx context.Context, spec Spec) (net.Conn, error)
  }
  ```
  具体是“远端监听 + 反向字节流”还是“本地监听 + 远端 dial”由 nexus 协议决定；
  `portmap.Manager` 不关心，只要求 `RemoteTransport` 提供 `net.Listener`/`net.Conn`。
- `Publisher` 负责把 spec 发布到 nexus 网络（服务发现/ACL/健康检查）；发布失败
  要重试并暴露 `Status.LastError`，不能静默。

### 7.3 生命周期与 reconcile

- `Apply` 是声明式的：对比 desired specs 与 active listeners，创建/删除/更新；
  更新 bind/target 时先建新 listener 再关旧，避免中断（若端口冲突则报错）。
- 每个 listener 有 `MaxConns` 信号量；超过时 accept 后立即关闭或拒绝，计数。
- 连接空闲超时默认 5 分钟；握手超时 10s；dial 超时 10s；可配。
- 半关闭：一侧 `CloseWrite` 后，另一侧继续读到 EOF；两侧都关闭才释放。
- 统计：accepts、dials、active、bytes、errors、rejected。
- 关闭：停止 accept、关闭 listener、等待活跃连接 drain（带 deadline），
  超时强制关闭并计数。

### 7.4 安全

- 默认只绑定 VPN 本地地址，不绑定 `0.0.0.0`；除非显式配置。
- `-R` 必须经过 nexus 的认证/ACL；fwdstack 不自行实现公网监听鉴权。
- 限制 `MaxConns`、每连接 buffer、总内存；防止端口映射成为 DoS 入口。
- 日志不打印 payload；只记录五元组、字节数、错误类别。
- 发布到 nexus 的 spec 要脱敏（不包含本地文件路径/凭据）。

---

## 8. 队列插件接口（tun-cake 挂载点）

### 8.1 挂载点

队列位于“路由完成之后、链路写出之前”：

```
route.Lookup(dst) → egress iface
                       │
                       ▼
                 queue.Discipline.Enqueue(b, now)
                       │
                 (FIFO / tun-cake / ...)
                       │
                 queue.Dequeue(now) / NextDeadline(now)
                       │
                       ▼
                 tunio.Device.Write(bufs, off)
```

每个出口接口一个队列实例；入口方向可以再挂一个独立实例（ingress shaping），
但 MVP 只要求出口。队列不感知 IP/NAT，只使用 `pkt.Meta`：
`FlowHash`、`DSCP`、`ECN`、`IngressTS`、`IfIndex`。

### 8.2 接口

```go
package queue

type Result uint8

const (
    ResultQueued Result = iota
    ResultDropped
    ResultClosed
)

type Stats struct {
    Packets, Bytes, Drops, ECNMarks uint64
    BacklogPackets, BacklogBytes    int
    DelayP50, DelayP99              time.Duration
    Reason                          map[string]uint64
}

// Discipline 非并发安全：Enqueue/Dequeue/NextDeadline 必须由同一个 owner 串行调用。
type Discipline interface {
    // Enqueue 总是消费 b：入队成功、丢弃、关闭都由实现负责归还 pool。
    Enqueue(b *pkt.Buffer, now int64) Result
    // Dequeue 返回 nil 表示当前没有可发送的包（空队列或未到 deadline）。
    Dequeue(now int64) *pkt.Buffer
    // NextDeadline 返回下一个需要唤醒的绝对 monotonic ns；ok=false 表示无需定时器。
    NextDeadline(now int64) (deadline int64, ok bool)
    Stats() Stats
    Close() error
}

// BatchDequeuer 是可选优化；forward 会在类型断言成功后使用，减少接口调用。
type BatchDequeuer interface {
    DequeueBatch(dst []*pkt.Buffer, max int, now int64) int
}

type Config struct {
    Kind  string // "fifo" | "shaper" | "fair" | "prio" | "tuncake" | ...
    Limit int    // 包数硬上限；0 表示默认 10240
    // Kind 专属参数放 Raw；由具体 Factory 解析并校验。
    Raw map[string]string
    // Pool 回收满队列/已关闭丢弃或 Close 排空的 buffer；nil 表示只 Reset 交给 GC。
    Pool *pkt.Pool
}

type Factory interface {
    Kind() string
    New(cfg Config) (Discipline, error)
}

type Registry interface {
    Register(Factory) error
    New(cfg Config) (Discipline, error)
}
```

语义：

- `Enqueue` 不阻塞；满时丢新包并返回 `ResultDropped`，同时归还 buffer。
- `Dequeue` 一次一个；`BatchDequeuer` 可一次多个，但必须保持流顺序。
- `NextDeadline` 的返回值用于 runner 设置 timer；没有定时需求时返回 `ok=false`。
- `Close` 要 drain 或丢弃所有包，并归还 pool；关闭后 `Enqueue` 返回
  `ResultClosed` 并消费包。
- `Stats` 只读快照；内部计数器用原子或 owner 串行更新。
- `FlowHash` 相同 → 同一队列/同一流顺序；多队列时 `queueID = FlowHash % N`。

### 8.3 forward 侧 runner

```go
// egressLoop 是出口队列的唯一 owner。除它以外，任何 goroutine 都不得调用
// iface.Queue 的方法；生产者只往 iface.egressCh 投递。
func (e *Engine) egressLoop(ctx context.Context, iface *Interface) error {
    var batch [32]*pkt.Buffer
    timer := e.clock.NewTimer(e.clock.Now())
    defer timer.Stop()

    for {
        now := e.clock.Now()

        // 1) 尽量排空队列；每批最多 32 个，避免长时间不处理 egressCh。
        for len(batch) < cap(batch) {
            b := iface.Queue.Dequeue(now)
            if b == nil {
                break
            }
            batch = append(batch, b)
        }
        if len(batch) > 0 {
            if err := iface.writeBatch(batch); err != nil {
                e.stats.TXError(iface.ID, err)
            }
            for _, b := range batch {
                e.pool.Put(b)
            }
            batch = batch[:0]
            continue
        }

        // 2) 没有可发包：等待“新包到达”或“队列 deadline”。
        deadline, ok := iface.Queue.NextDeadline(now)
        var timerC <-chan struct{}
        if ok {
            timer.Reset(deadline)
            timerC = timer.C()
        }

        select {
        case b, open := <-iface.egressCh:
            if !open {
                return nil
            }
            // Enqueue 总是消费 b；返回 Dropped/Closed 时队列已归还 pool。
            _ = iface.Queue.Enqueue(b, e.clock.Now())
        case <-timerC:
            // 到期后回到循环顶部 dequeue。
        case <-ctx.Done():
            return ctx.Err()
        }
    }
}
```

- `egressCh` 有界（默认 1024）；生产者用非阻塞 send，满时丢弃并计数
  `egress_enqueue_drops`。不能阻塞 pipeline worker 或 gVisor reader。
- writer 批量写，减少 syscall；批量大小由 `Device.BatchSize()` 与队列配置决定。
- 写失败：默认丢弃该批并计数；`EAGAIN`/`ENOBUFS` 可按策略重试有限次。
  不允许在 writer 中无限阻塞，否则队列会积压。
- 队列为空时用 `NextDeadline` 定时唤醒；不要忙轮询。`timer.Reset` 的语义由
  `clock.Timer` 保证；VirtualClock 下可精确推进。
- 确定性测试可以直接在单 goroutine 中调用 `Enqueue/Dequeue/NextDeadline`，
  或启动 `egressLoop` 并用 fake device 断言输出；两种方式不能混用同一队列。

### 8.4 FIFO 默认实现

MVP 自带一个简单 FIFO（P48 已实现，`internal/queue/fifo`）：

- 定长环形数组 + `head/count`；`Limit` 包数（0 表示默认 10240）；
  `Backlog` 字节数增量维护。
- `Enqueue` O(1)，`Dequeue` O(1)，`NextDeadline` 返回 false；
  `DequeueBatch` 按顺序写入 `dst[:n]`（受 `cap(dst)` 限制）。
- 满队列丢新包并返回 `ResultDropped`；`Close` 排空并归还全部 buffer 后幂等；
  关闭后 `Enqueue` 返回 `ResultClosed` 并消费包。丢弃/关闭回收通过
  `Config.Pool` 完成，nil 时只 `Reset`。
- 统计 accepted packets/bytes、drops、backlog；`Reason` 记录
  `queue_full`/`closed`/`nil_buffer`；`FlowHash` 不参与（单队列保序）。
- 注册表 `queue.Registry` 拒绝 nil/空 kind、重复注册；kind 大小写不敏感并
  去除首尾空白。`fifo.Register(r)` 注册默认 FIFO，`shaper.Register(r)` 注册
  token-bucket 整形队列，`shaper.RegisterFair(r)` 注册 flow-fair DRR 队列，
  `shaper.RegisterPrio(r)` 注册多 band 严格优先级整形队列；`tuncake` 仍待
  公共 facade。
- 用途：确定性测试、无 AQM 的性能基线（§9 的“非 AQM 丢弃为 0”）；CLI 总装
  已按 `queues[]`/`ifaces[].queue` 自动构造 FIFO/`shaper`/`fair`/`prio` 并经
  `forward.Interface.Queue` 挂载（P53/P54/P55/P56），启动失败与关闭时回收缓冲并写
  `queue.attach`。

### 8.4.1 整形队列 `shaper`（P54）

`internal/queue/shaper` 在同样的有界 FIFO 上挂一个字节 token bucket：

- `raw.rate` 为 bits/s（必填，支持 `bps`/`kbit`/`mbit`/`gbit` 等十进制
  后缀），`raw.burst` 为桶深字节数（可选，默认 65536，支持二进制 `kb`/`mb`）。
- 入队满时仍丢新包并记 `queue_full`；单包大于桶深时以 `exceeds_burst` 丢弃；
  token 不足时不丢包，`Dequeue` 返回 nil，`NextDeadline` 给出凑够队头报文
  所需 token 的绝对时间。
- token 以 millibit 整数计量并跨调用保留余数，避免高频轮询造成精度漂移；
  初始桶为满，允许一次 burst；`Close` 无视 token 排空全部缓冲并归还池。
- `forward` 的 egress owner 在无包可出时读取 `NextDeadline`，用注入的
  `clock.Timer` 在到期时唤醒并重新尝试出队，因此整形在 `Run` 路径真实生效；
  库级同步 `Ingest` 调用仍按调用方提供的 `now` 精确驱动。

### 8.4.2 流公平 DRR 整形队列 `fair`（P55）

`fair` 与 `shaper` 共用同一 `internal/queue/shaper` 包和 token-bucket 算术，
但把单一 FIFO 换成按 `pkt.Buffer.Meta.FlowHash` 分流的 per-flow FIFO：

- `forward.Ingest`（重组完成后）与 `Engine.Send` 在入队前用无分配的 FNV-1a
  对源/目的 IP、协议号及 L4 端口（TCP/UDP）或 type/code/id（ICMP/ICMPv6）
  计算 `FlowHash`，结果 0 映射为 1；未标注包的 hash 0 归入同一默认 flow。
- 活跃 flow 组成环形链表；调度按 DRR：每轮给队头 flow 增加 `quantum` 字节
  deficit，deficit 足够支付队头报文时才允许出队，flow 排空后释放槽位。
  默认 `flows=256`（1..4096）、`quantum=1500` 字节（1..65535），可选
  `flow_limit`（0..`limit`，默认仅受总 limit 限制）。
- 共享 token bucket 仍以 millibit 整数计量并在 `Dequeue` 前按 `now` 重填；
  token 不足时不丢包、不改变 DRR 游标，`NextDeadline` 返回凑够当前选中队头
  所需的绝对时间，由 `forward` egress owner 的 `clock.Timer` 唤醒。
- 丢弃分类：`queue_full`、`exceeds_burst`、`flow_full`、`flow_table_full`、
  `nil_buffer`、`closed`；`Close` 无视 token 与 deficit 排空全部 flow 并归还池；
  `DequeueBatch` 按 DRR 顺序取出当前可发送的报文。`Fair` 在 P58 增加可选
  `ecn_threshold`/`flow_ecn_threshold` 阈值 ECN 标记（见 §8.4.5），不做 AQM 丢弃。
- CLI 注册 `fifo`/`shaper`/`fair`；`fair` 配置错误（缺 rate、非法
  flows/quantum/flow_limit/ecn_threshold/flow_ecn_threshold 等）在打开设备前以
  `stage=queue` 失败。

### 8.4.3 多 band 严格优先级整形队列 `prio`（P56）

`prio` 在同一 `internal/queue/shaper` 包内增加按流量类别分 band 的调度策略，
与 `shaper`/`fair` 共用令牌桶的 millibit 整数算术：

- `forward.Engine.Ingest`（IPv4/IPv6 重组完成后）与 `Engine.Send` 在入队前从
  解析后的 IP 首部标注 `Meta.DSCP`（0..63）与 `Meta.ECN`；IP 首部 TOS/TC 字节
  仍是线格式的权威来源，队列只读取元数据。
- `Prio` 用固定 `[64]int` 表把 DSCP 映射到 band，未映射值使用 `default_band`；
  `bands` 默认 4、范围 1..8，band 0 最高，`default_band` 默认 `bands-1`。
  每个 band 是有界 FIFO 切片（头指针 + 按需压缩），所有 band 共享总
  `limit`、`backlogBytes` 与一个 token bucket。
- `Enqueue` 在总包数满、单包超桶深、nil 或关闭时分别记
  `queue_full`/`exceeds_burst`/`nil_buffer`/`closed` 并回收缓冲；`Dequeue`
  只尝试最高优先级非空 band 的队头，共享 token 不足时返回 nil，低优先级 band
  不得绕过，`NextDeadline` 精确给出凑够该队头所需的绝对纳秒时间。
- `DequeueBatch` 按严格优先级/FIFO 顺序取出当前可发送的报文；`Close`
  无视 token 排空所有 band 并归还池，且幂等。`Prio` 在 P57 增加可选
  `ecn_threshold` 阈值 ECN 标记（见 §8.4.4），不做 AQM 丢弃，也不使用
  `FlowHash`（那是 `fair` 的调度键）。
- CLI 注册 `shaper.RegisterPrio`；`prio` 的缺 rate、坏 rate、越界
  bands/default_band、非法/重复 dscp 映射等参数错误在打开设备前以
  `stage=queue` 失败，不会创建 `iface.open`/`queue.attach`。

### 8.4.4 prio 阈值 ECN 标记（P57）

`prio` 增加可选 raw 参数 `ecn_threshold`（整数 0..`limit`，默认 0 关闭）：

- `Prio.Dequeue` 在共享 token bucket 足够、即将成功返回队头报文之前检查
  所有 band 共享的总排队包数 `count >= ecn_threshold`；仅此时尝试 ECN 标记。
  阈值不按 band、flow 或字节计算，启用时对所有 band 生效，严格优先级、令牌桶
  与 `NextDeadline` 调度保持不变。
- `markECN`（`internal/queue/shaper/ecn.go`，P57 起由 `prio` 使用，P58 起由
  `fair` 共用）用 `ip.Parse` 解析包：IPv4 将
  TOS 低 2 位从 ECT(0)=2 或 ECT(1)=1 改为 CE=3，同步 `Buffer.Meta.ECN=3`，
  再用 `ip.UpdateChecksum(raw, info)` 重算 IPv4 首部校验和（DSCP 位保持）；
  IPv6 改写第二个首部字节的 ECN 位（traffic class 低 2 位）并同步元数据，
  无首部校验和。
- Not-ECT(0)、已 CE(3)、非 IP/畸形/空包不改写也不报错；仅成功出队才计数，
  每次实际 ECT→CE 转换使 `Prio.Stats().ECNMarks`（及队列快照）加一；默认
  `ecn_threshold=0` 时行为与 P56 完全一致。
- `NewPrio` 校验 `ecn_threshold` 为 0..`limit` 的整数（未知/重复 raw 键仍拒绝）；
  CLI 注册/挂载与非法值在打开设备前 `stage=queue` 失败的边界沿用 P56。
- 该能力是“阈值 ECN 标记”，不是基于队列时延/概率的 AQM 丢弃；`prio` 仍不做
  AQM 丢包，`shaper` 仍不含 ECN 标记（`fair` 自 P58 起支持阈值 ECN 标记，见
  §8.4.5）。

### 8.4.5 fair 阈值 ECN 标记（P58）

`fair` 增加可选 raw 参数 `ecn_threshold`（共享总排队包数阈值）与
`flow_ecn_threshold`（DRR 选中 flow 的排队包数阈值），均为整数 0..`limit`，
默认 0 关闭：

- `Fair.Dequeue` 在共享 token bucket 足够、即将成功返回 DRR 选中 flow 的队头
  报文之前判断：`ecn_threshold > 0 && count >= ecn_threshold` 或
  `flow_ecn_threshold > 0 && f.count >= flow_ecn_threshold`（计数均包含即将出队
  的包）任一成立时尝试 ECN 标记。阈值不改变 DRR 游标、per-flow FIFO、共享桶
  或 `NextDeadline` 调度。
- 标记复用 `markECN`（`internal/queue/shaper/ecn.go`）：IPv4 将 TOS 低 2 位从
  ECT(0)=2/ECT(1)=1 改为 CE=3，同步 `Meta.ECN=3` 并重算 IPv4 首部校验和
  （DSCP 保持）；IPv6 改写 traffic class ECN 位并同步元数据，无首部校验和。
- 仅实际成功出队才尝试并计数；令牌不足返回 nil 时既不标记也不计数。
  Not-ECT(0)、已 CE(3)、非 IP/畸形/空包不改写且不计入；每次实际 ECT→CE 转换
  使 `Fair.Stats().ECNMarks`（及 `forward` 队列快照）加一。两个阈值均为 0（默认）
  时行为与 P55 完全一致。
- `NewFair` 校验两个阈值为 0..`limit` 的整数（未知/重复 raw 键仍拒绝）；CLI
  注册/挂载与非法阈值在打开设备前 `stage=queue` 失败的边界沿用 P55。
- 该能力是“共享总阈值或单流阈值”的 ECN 标记，不是 AQM/概率丢弃；`fair` 仍不做
  AQM 丢包，`shaper` 仍不含 ECN 标记。

### 8.5 tun-cake 适配

tun-cake 的 `Engine` 接口（其 DESIGN §10）：

```go
func New(cfg config.Config, clk clock.Clock, observer trace.Observer) (*Engine, error)
func (e *Engine) Enqueue(b *pkt.Buffer, now clock.Timestamp) (EnqueueResult, error)
func (e *Engine) Dequeue(now clock.Timestamp) (*pkt.Buffer, error)
func (e *Engine) NextDeadline(now clock.Timestamp) (clock.Timestamp, bool)
func (e *Engine) Drain() []*pkt.Buffer
func (e *Engine) Reconfigure(cfg config.Config) error
```

适配层 `internal/queue/tuncake`：

```go
type Adapter struct {
    eng  *tuncake.Engine
    pool *pkt.Pool
    // 统计/时钟转换
}

func (a *Adapter) Enqueue(b *pkt.Buffer, now int64) queue.Result
func (a *Adapter) Dequeue(now int64) *pkt.Buffer
func (a *Adapter) NextDeadline(now int64) (int64, bool)
func (a *Adapter) Stats() queue.Stats
func (a *Adapter) Close() error
```

边界处理：

- **buffer 转换**：tun-cake 使用自己的 `internal/pkt.Buffer`；fwdstack 不能 import
  它的 internal 包。适配器必须在边界复制包体 + 元数据，或者由 tun-cake 导出
  一个公共的 `pkt` 视图接口。MVP 推荐“复制 + pool 复用”：每包一次 memcpy，
  1500B × 50k pps ≈ 75MB/s，可接受；避免两套 pool 交叉释放。
- **时钟转换**：tun-cake 的 `clock.Timestamp` 是 int64 ns；fwdstack 的 `now` 也是
  int64 ns；直接转换。`VirtualClock` 必须双方共享同一时间轴；W-15 的确定性
  测试用 fwdstack 的 VirtualClock 驱动适配器。
- **解析复用**：tun-cake 的 classifier 会再次解析 IP/五元组。适配器可以把
  fwdstack 已解析的 `ip.Info` 填入 tun-cake 的 `Info`（若其公共 API 暴露），
  避免二次解析；若不能，接受一次重复解析（只在队列开启时）。
- **reconfigure**：`Apply` 新配置时，先构造新 Engine，再在队列 owner 边界替换，
  不丢包；旧 Engine `Drain` 后归还。
- **关闭**：先停止 enqueue，`Drain`，再归还所有 buffer；确保没有 buffer 泄漏。

**关键前置条件（必须由协调者确认）**：

tun-cake 当前所有包都是 `internal/...`（`internal/pkt`、`internal/engine`、
`internal/config`、`internal/clock`），外部模块无法 import。因此“tun-cake 作为
fwdstack 的插件”在 Go 的 internal 规则下**目前不可直接实现**。W-15 前必须二选一：

1. **推荐**：tun-cake 导出一个公共 facade，例如 `pkg/queue` 或 `pkg/tuncake`：
   ```go
   package tuncake
   type Config struct { /* 公开字段，不依赖 internal/config */ }
   type Meta struct { FlowHash uint32; DSCP, ECN uint8; ... }
   type Engine interface {
       Enqueue(data []byte, meta Meta, now int64) (Verdict, error)
       Dequeue(now int64) (data []byte, meta Meta, ok bool)
       NextDeadline(now int64) (int64, bool)
       Stats() Stats
       Close() error
   }
   func New(cfg Config) (Engine, error)
   ```
   fwdstack 适配器只依赖这个公共包；两边不共享 internal 类型。
2. **备选**：如果 tun-cake 不改，W-15 只能在 fwdstack 内复制/重实现其算法，
   或把 tun-cake 作为独立进程/独立 TUN 级联。这两种都不是“可插拔队列”的理想
   形态，且会增加维护成本。

这是 W-01 发现的跨仓库接口风险；建议在 W-15 开始前由协调者裁决。本文的
`queue.Discipline` 接口不依赖 tun-cake 的具体形态，因此即使 tun-cake 暂不导出，
fwdstack 仍可先实现 FIFO 并完成 G1 性能基线。

### 8.6 队列与 AQM 的语义边界

- 队列只负责“排队/调度/丢弃/ECN 标记”；不修改 IP 地址/端口，不做 conntrack。
- AQM 丢弃/标记必须通过统一的 `Result`/`Stats` 暴露，forward 不重复计丢包。
- 队列可以在 `Dequeue` 时修改 ECN 位；修改后必须更新 IPv4 首部校验和
  （tun-cake 已实现）。fwdstack 不重复做。
- 队列的 `IngressTS` 来自 fwdstack；如果队列自己重新打时间戳，必须使用同一
  monotonic 时钟，且统计口径一致。
- 出口队列满时丢新包，不回压 TUN；这是有意的“模拟 qdisc 上限”。入口方向
  是否回压由 ingress queue 配置决定，MVP 同样丢新包。

---

## 9. 性能基线测试方案

### 9.1 目标与口径

G1 硬门槛（来自 README/总览）：

> 单核 50k pps 小包不丢（非 AQM 丢弃）。

本文把它细化为可执行口径：

- **包长**：64B IPv4 UDP（含 IP 头；TUN 看到的包长 64B）。另测 128B/512B/1500B。
- **流数**：1、100、1000、10000 个五元组；每个流双向。
- **持续时间**：60s 预热 10s + 测量 60s；至少 3 次取中位数。
- **单核**：`taskset -c N`，`GOMAXPROCS=1`；关闭无关后台；固定 CPU 频率
  （若环境允许）。
- **丢包**：非 AQM 丢弃 = 0（malformed/checksum/no_route/ct/nat/queue 满都不允许）；
  AQM 丢弃按配置，基线 FIFO 下应为 0。
- **CPU**：数据面 worker 的 CPU 利用率 ≤ 80%（留 20% 给系统/中断）。
- **延迟**：p99 sojourn（ingress→egress）≤ 2ms；p999 ≤ 5ms；基线队列 FIFO。
  延迟用单调时间戳在 ingress/egress 记录，不用墙钟。
- **内存**：稳态 RSS ≤ 128MB（1000 流、无 TCP 终结）；conntrack 64k entry
  时 ≤ 256MB；无持续增长。
- **TCP 终结**（不计入 50k pps 转发门槛）：100/1000 并发，握手成功率 ≥ 99.9%，
  吞吐/延迟单独报告；不达门槛不阻塞 G1 转发，但必须记录。

### 9.2 测试拓扑

**T1 微基准（无 syscall）**

```
benchmark → ip.Parse → conntrack.Lookup/Update → nat.Rewrite → route.Lookup → queue.Enqueue/Dequeue
```

- 用 `go test -bench` + `-benchmem`；目标 hot path `allocs/op == 0`。
- 输入用预生成的 packet fixture，避免测试自身分配。
- 覆盖命中/未命中、NAT/非 NAT、IPv4/IPv6、分片/非分片。

**T2 pcap 回放（无 TUN）**

```
pcap → replay reader → forward.Ingest → fake egress sink
```

- 用 `testutil.Replay` 按 pps 节流（或尽快跑，统计 CPU/包）。
- 可确定性复现；用于 CI 回归和 profile。

**T3 TUN e2e（真实 syscall）**

```
netns A (generator) ── veth ── netns F (fwdstack, tun0/tun1) ── veth ── netns B (receiver)
```

- fwdstack 在 netns F 中运行，拥有两个 TUN；A 发 UDP 到 B 的地址，F 转发/NAT。
- 生成器用 `sockperf`/`iperf3`/自研 `fwdbench`；接收端统计 pps/丢包/延迟。
- 先测“无 NAT 转发”，再测“SNAT44”，再测“DNAT/portmap”。
- 用 `tc qdisc` 在 veth 上不挂任何整形，避免污染 fwdstack 队列时延；
  若要测 tun-cake，才挂 fwdstack 队列。

**T4 队列/AQM**

- FIFO vs tun-cake（besteffort，rate=unlimited / 100Mbit / 10Mbit）。
- 输入 10k/50k pps，测量队列开销、backlog、drop/ECN、p99 sojourn。
- 断言：50k pps 下 tun-cake 的 pps 下降 ≤ 5%（相对 FIFO）；无 buffer 泄漏。

**T5 TCP 终结**

- gVisor terminator + `-L` 代理：客户端在 netns A，目标在 host/B。
- 100/1000 并发长连接；`iperf3` 吞吐、`wrk`/`h2load` 请求率；握手速率；
  连接建立 p99；keepalive/timeout 行为。
- 单独测 gVisor 注入/出站路径的 CPU；不与转发基线混算。

**T6 长稳**

- 24h，10k 流，混合 TCP/UDP/ICMP；周期性增删路由/NAT/portmap。
- 检查 RSS、goroutine 数、conntrack entry 数、fd 数、GC pause、错误计数。
- 任何持续增长/泄漏视为失败。

### 9.3 场景矩阵

| ID | 场景 | 包长 | 流数 | 协议 | NAT | 队列 | 目标 |
|---|---|---:|---:|---|---|---|---|
| P1 | 纯转发 | 64B | 1 | UDP | 无 | FIFO | 50k pps, 0 丢 |
| P2 | 纯转发 | 64B | 1000 | UDP | 无 | FIFO | 50k pps, 0 丢 |
| P3 | SNAT44 | 64B | 1000 | UDP | SNAT | FIFO | 50k pps, 0 丢 |
| P4 | SNAT44 | 1500B | 1000 | UDP | SNAT | FIFO | ≥ 500 Mbps |
| P5 | TCP 转发 | 64B | 1000 | TCP SYN/ACK | 无 | FIFO | 50k pps |
| P6 | ICMP 错误 | 64B | 100 | ICMP | 无 | FIFO | 10k pps, 限速正确 |
| P7 | tun-cake | 64B | 1000 | UDP | SNAT | tun-cake | 50k pps -5% |
| P8 | 大包 | 1500B | 100 | UDP | SNAT | FIFO | ≥ 1 Gbps（stretch） |
| P9 | TCP 终结 | 1500B | 100/1000 | TCP | 无 | FIFO | 单独报告 |
| P10 | 长稳 | 混合 | 10k | 混合 | SNAT | FIFO | 24h 无泄漏 |

### 9.4 工具与方法

- `go test -bench` + `benchstat`；每次提交跑微基准，nightly 跑 e2e。
- `pprof`（CPU/heap/block/mutex）、`perf stat`（cycles/instructions/cache-misses）、
  `perf record` 火焰图。
- `tcpreplay`/`fwdbench replay` 做 pcap 回放；`sockperf`/`iperf3` 做 e2e；
  `nstat`/`ss` 辅助观察。
- 时间戳：ingress 在 `tunio.Read` 后立即取 `clock.Now()`；egress 在
  `Write` 前取；sojourn = egress - ingress。不要用 pcap 墙钟做延迟断言。
- 统计：fwdstack 暴露 `/debug/fwdstats`（HTTP/Unix socket）或 `fwdstack stats`
  命令；测试脚本读取 JSON。
- 可重复性：固定 CPU、关闭 turbo（如可）、`GOMAXPROCS=1`、`GOGC=100`；
  记录内核版本、Go 版本、CPU 型号、TUN 模式（vnet hdr 开/关）。
- 每个场景至少 3 次，报告 median + p99；异常值要保留原始数据。

### 9.5 通过标准

G1（必须全部满足）：

1. P1/P2/P3 达到 50k pps，非 AQM 丢包 = 0，持续 60s。
2. P1/P2/P3 的 p99 sojourn ≤ 2ms，p999 ≤ 5ms。
3. 数据面 worker CPU ≤ 80%（单核）。
4. P4 ≥ 500 Mbps；P8 ≥ 1 Gbps 为 stretch，不作为 G1 阻塞项。
5. P7 tun-cake 相对 FIFO 的 pps 下降 ≤ 5%，无泄漏/崩溃。
6. P10 24h 无 RSS/goroutine/fd 持续增长；conntrack 过期/回收正确。
7. `go test -race ./...` 通过（数据面单 owner 也要通过 race 检测）。
8. 所有 drop 都有原因计数；没有“静默丢包”。

TCP 终结（W-13 验收，不阻塞 G1 转发）：

1. 100 并发长连接 10 分钟无错误；1000 并发握手成功率 ≥ 99.9%。
2. `-L` 代理吞吐 ≥ 100 Mbps（单流，loopback/TUN 环境）；p99 建连 ≤ 100ms。
3. 连接关闭/半关闭/空闲超时行为符合 §7.1；无 fd/goroutine 泄漏。

### 9.6 回归

- PR CI：单元测试、`go vet`、`-race`（短）、微基准 smoke（不设硬阈值）。
- Nightly：P1-P5 + P7，结果写 JSON 基线；相对基线回退 > 10% 失败并附
  pprof/火焰图。
- 发布前：P10 长稳 + 目标 Android 设备 smoke（TUN fd、NAT、portmap）。
- 性能回归不允许用“环境抖动”解释；必须附至少 3 次测量和 CPU 频率记录。

---

## 10. D1-D3 复核

### D1：Go；TUN 用 wireguard/tun —— **维持，补充约束**

结论：维持。

理由：

- Go 的 GC 在“零每包分配 + 对象池 + 单 owner”的前提下可以满足 50k pps；
  目标不是线速 10Gbps，而是移动 VPN 的小包转发。
- `wireguard/tun` 是 MIT、成熟、支持 Linux/Android fd、批量写/GSO；隐藏在其
  自有 `tunio.Device` 后，未来可替换。
- 纯 Go 避免 cgo 的构建/调试/内存安全负担；gVisor 也是 Go，技术栈一致。

补充约束/修正：

1. **Android 语义**：D1 的“Linux TUN”应解释为 Linux + Android `VpnService` fd；
   使用 `wireguard/tun` 的 `CreateUnmonitoredTUNFromFD` 等价能力。若产品必须
   支持 iOS，需在阶段 2 评估 `tun_darwin`/NetworkExtension，不在 MVP 承诺。
2. **批量/GSO**：没有 `IFF_VNET_HDR` 时 `BatchSize()==1`，`Read` 一次一个包；
   50k pps 意味着 50k read syscall/s。必须实测；若成为瓶颈，启用 vnet hdr
   （`wireguard/tun` 自动拆 GSO）并优化写批量。不能假设 TUN 读天然批量。
3. **Go 版本**：README 写 Go 1.22+；实现时以 CI 最低版本为准，使用
   `atomic.Uint64`、`netip`、`hash/maphash` 等稳定 API。不要依赖实验特性。
4. **GC 调优**：热路径 `allocs/op=0` 是硬要求；若 p99 GC 抖动 > 500µs，
   在部署层调 `GOGC`/`GOMEMLIMIT`，而不是改算法语义。

### D2：TCP 栈自研 vs gvisor-netstack 嵌入 —— **修订为“嵌入但仅 TCP 终结”**

结论：MVP 嵌入 gVisor；不自研。原预判“MVP 嵌入 gvisor，后续自研替换”方向正确，
但需要加两个限定：

1. **范围限定**：gVisor 只接管本地 TCP 终结，不接管转发快路径。
2. **抽象限定**：`tcpterm.Stack` 是接口；gVisor 是可替换实现；自研评估有明确
   退出条件（§6.6），不是永久路线。

理由见 §6.2/§6.3。关键风险是 Android 构建与依赖体积；W-13 必须先做
`GOOS=android` 的 build/benchmark spike，再全面集成。

### D3：MVP 只做 IPv4 NAT；IPv6 透传 —— **维持，补充边界**

结论：维持。

补充：

1. **IPv6 透传不是“什么都不做”**：仍要正确解析扩展头、递减 hop limit、查路由、
   按 MTU 生成 ICMPv6 packet too big；否则 IPv6 流量会静默失败。
2. **conntrack 对 IPv6 可选**：MVP 可以只对 IPv4 建 entry；但 `Tuple`/`Table`
   必须地址族无关，阶段 2 打开 IPv6 跟踪不需要重写。
3. **IPv6-only 场景限制**：如果 nexus 网络是 IPv6-only，MVP 的 NAT44 无法提供
   地址共享；只能透传。必须在产品文档中写明，不能假装支持。
4. **NAT66 不在 MVP**；阶段 2 评估 NAT66/NPTv6，接口预留（§5.5）。
5. **IPv6 分片**：P52 已在 `internal/ip` 与 `forward.Engine` 实现有界重组，
   本地 UDP/ICMP 与转发路径都在完整包上继续；原型阶段曾计划透传不重组，现已
   按实际实现更新。IPv6 仍不做 NAT66/NAT64。

---

## 11. 风险与未决问题

| # | 风险/问题 | 影响 | 缓解/决策点 |
|---|---|---|---|
| R1 | tun-cake 是 `internal`，外部无法 import | W-15 插件无法直接挂载 | W-15 前导出公共 facade（§8.5）；否则 FIFO 先行，插件延后 |
| R2 | gVisor 在 Android/目标架构的构建/运行 | D2 的实质风险 | W-13 先做 `GOOS=android` spike；失败则重新裁决 |
| R3 | 50k pps 受 TUN syscall 限制 | G1 不达标 | 启用 vnet hdr/写批量；profile；必要时多队列/多核（G1 单核口径不变） |
| R4 | conntrack 5 天 established 占用内存 | 移动端内存压力 | 默认值可配；按产品场景调小；MaxEntries/LRU |
| R5 | NAT 端口耗尽/可预测性 | 连接失败/安全 | 随机探测、端口范围、监控 `PortExhausted`；未来 full-cone 模式 |
| R6 | DNAT 到本机与 tcpterm 的交互 | 设计复杂/回包错误 | MVP 明确不支持；portmap 直接 bind 本地地址；未来单独设计 |
| R7 | 多队列/乱序 | TCP 性能/正确性 | MVP 单队列；多队列按 FlowHash 保序；队列接口已带 FlowHash |
| R8 | IPv6-only 网络 | 产品不可用 | D3 明确限制；阶段 2 NAT66/NPTv6 |
| R9 | gVisor API 漂移 | 升级成本 | pin commit + vendor + 隔离 import；CI 检查 |
| R10 | ICMP 错误放大 | 安全 | 限速、仅转发匹配 entry 的错误、默认不生成 unreachable |
| R11 | 分片重组内存 DoS | 内存耗尽 | 有界表、超时、按源限速、最大分片数 |
| R12 | 端口映射鉴权 | 安全 | 只绑 VPN 地址；-R 走 nexus ACL；MaxConns/限速 |

未决问题（需要协调者/后续工作包裁决）：

1. tun-cake 公共 facade 的 API 形态（§8.5）——W-15 前必须定。
2. Android 上 gVisor 的可用性——W-13 spike。
3. 端口映射 `-R` 的 nexus 协议（远端 listener vs 反向 dial）——W-14 与 nexus
   团队对齐。
4. 是否需要 IPv6 conntrack/NAT66 进入阶段 2——产品网络形态决定。
5. 是否允许 DNAT 到本机 TCP（需要反向 NAT 关联）——MVP 明确不支持。

---

## 12. 实施计划（与总览 W-10..W-15 对齐）

| 工作包 | 交付 | 依赖 | 验收 |
|---|---|---|---|
| W-02 骨架 | 目录/模块、`pkt`、`clock`、`config`、FIFO queue、fake TUN、CI | 本文 | `go build ./... && go vet ./...`；单元测试 |
| W-10 帧收发与 IP | `tunio`、`ip`、`route`、分片重组、批量读写 | W-02 | IPv4/IPv6 解析、校验、转发；pcap 回放 |
| W-11 ICMP + UDP | `icmp`、`udp`、本地终结、错误生成/限速 | W-10 | echo、unreachable、UDP 转发/本地；确定性测试 |
| W-12 conntrack + NAT44 | `conntrack`、`nat`、超时/GC、端口分配、校验和 | W-10/11 | 双向 entry、TCP 状态、NAT 回包、分片、超时 |
| W-13 用户态 TCP | `tcpterm` + gVisor adapter、listener/dialer | W-12 | 握手/数据/关闭/keepalive；100/1000 并发 |
| W-14 端口映射 | `portmap` -L/-R、nexus Publisher | W-13 | 声明式 reconcile、半关闭、鉴权、统计 |
| W-15 队列 + 性能 | tun-cake 适配、P1-P10 基线、nightly | W-10..14 | G1 50k pps、队列开销 ≤5%、长稳 |

建议顺序：W-10 先做“无 NAT 纯转发”打通 TUN/路由；W-11 补本地协议；
W-12 再接 conntrack/NAT；W-13 TCP 终结独立 spike；W-14 端口映射；
W-15 先 FIFO 基线，再挂 tun-cake。每步都保持 `go build ./...` 与确定性测试绿。

---

## 13. 验收清单（W-01）

- [x] 模块划分（ip/tcp/udp/icmp/conntrack/nat/portmap/queue）与 Go 接口草案。
- [x] TCP 路线裁决（自研 vs gVisor 嵌入），给出明确结论、范围限定与退出条件。
- [x] NAT 连接跟踪表设计（tuple、key、hash、分片、超时、GC、容量、TCP 状态）。
- [x] 队列插件接口（tun-cake 挂载点、所有权、批处理、适配与前置条件）。
- [x] 性能基线测试方案（目标口径、拓扑、矩阵、工具、通过标准、回归）。
- [x] 复核 D1-D3，明确“维持/修订”及补充约束。
- [x] 风险/未决问题、实施计划、跨仓库依赖（tun-cake public facade）已列出。
- [ ] 协调者验收；W-02 按本文接口落地。

---

## 14. 参考

- gVisor netstack 架构与独立复用说明：
  <https://gvisor.dev/docs/architecture_guide/networking/>
- gVisor `tcpip.Stack` / `NetworkProtocol` / `TransportProtocol` /
  `LinkEndpoint` / `QueueingDiscipline` 源码：
  <https://github.com/google/gvisor/tree/master/pkg/tcpip>
- gVisor TCP 协议选项（SACK/RACK/CUBIC/Reno、buffer、keepalive）：
  `pkg/tcpip/transport/tcp/protocol.go`
- gVisor `gonet`（`net.Listener`/`net.Conn` 适配）：
  `pkg/tcpip/adapters/gonet/gonet.go`
- gVisor channel link endpoint：
  `pkg/tcpip/link/channel/channel.go`
- gVisor FIFO qdisc（`QueueingDiscipline` 参考实现）：
  `pkg/tcpip/link/qdisc/fifo/fifo.go`
- lwIP 官方文档与源码（raw API、pbuf、tcp_pcb、单线程模型）：
  <https://www.nongnu.org/lwip/2_1_x/index.html>
  <https://github.com/lwip-tcpip/lwip>
- Linux netfilter conntrack sysctl/超时语义：
  <https://docs.kernel.org/networking/nf_conntrack-sysctl.html>
- conntrack-tools 手册（conntrack 状态、expectation、NAT 语义）：
  <https://conntrack-tools.netfilter.org/manual.html>
- `wireguard/tun` Device 接口（批量读写/GSO、Linux/Android fd）：
  <https://github.com/WireGuard/wireguard-go/tree/master/tun>
- tun-cake 设计（Engine 接口、单 goroutine、Cobalt/DRR/shaper）：
  `/home/appen/repos/tun-cake/docs/DESIGN.md`（同组织仓库）
- RFC 791（IPv4）、RFC 792（ICMP）、RFC 793/9293（TCP）、RFC 768（UDP）、
  RFC 1624（增量校验和）、RFC 4443（ICMPv6）、RFC 8200（IPv6）。

---

## 附录 A：关键不变量（实现时必须断言/测试）

1. 任一入站包最多创建一个 conntrack entry；正向/反向包命中同一 entry。
2. `Entry.KeyReply == NAT(Entry.Reply)`；`Entry.KeyOrig == Entry.Orig`（NAT 前）。
3. 同一 `(proto, extIP, port)` 在任一时刻最多被一个 active NAT 映射占用。
4. 队列成功入队后，buffer 所有权归队列；任何路径不得双重 `Put`。
5. `Entry.LastSeen`、`Packets/Bytes` 的更新不要求写锁；状态迁移必须写锁。
6. 分片包在 conntrack/NAT 前必须完整；NAT 后分片共享同一 L4 校验和。
7. `NextDeadline` 返回后，`Dequeue(now)` 在 deadline 之前不得返回“本应等待”的包
   （shaper 语义）；空队列返回 nil。
8. TCP 终结四元组不会被转发快路径再次处理；`MatchTCP` 与 `Inject` 之间不能有
   窗口导致包被两边同时接受。
9. 任何丢弃都必须有 `DropReason` 计数；不允许静默丢包。
10. 关闭时所有 goroutine 退出、所有 buffer 归还 pool、所有 NAT 端口释放。

## 附录 B：默认配置建议（MVP）

| 项 | 默认 | 说明 |
|---|---|---|
| `conntrack.max_entries` | 65536 | 移动端可降到 16384 |
| `conntrack.gc_interval` | 1s | |
| `conntrack.tcp_loose` | true | 断线重连接管 |
| `conntrack.tcp_liberal` | false | |
| `conntrack.tcp_established_timeout` | 432000s | 可调小 |
| `nat.port_min/max` | 1024/65535 | |
| `nat.mode` | endpoint-dependent | 冲突少；full-cone 后续 |
| `queue.kind` | fifo | tun-cake 可选 |
| `queue.limit` | 10240 | 与 CAKE/fq_codel 默认一致 |
| `icmp.rate` | 100/s, burst 100 | 防放大 |
| `tcpterm.max_conns` | 1024 | 移动端可调 |
| `tcpterm.recv/send_buffer` | 1MB/1MB | 上限 4MB |
| `frag.max_entries` | 1024 | |
| `frag.timeout` | 30s | |
| `ingress_queue` | 1024 包 | 满则丢新包 |
| `worker_count` | 1/接口 | 多队列阶段 2 |

---

*本文为 W-01 设计评审稿。实现中出现与本文不一致的行为，必须在 PR/进度中说明，
并由协调者决定是修订设计还是修订实现。*

---

## 附录 C：P59 shaper 阈值 ECN 标记补充（2026-12-20）

`internal/queue/shaper` 的 token-bucket FIFO 整形队列 `shaper` 在 P59 增加可选
raw 参数 `ecn_threshold`（整数 `0..limit`，默认 0 关闭）。它与 P57 `prio`、
P58 `fair` 复用共享 `markECN`（`internal/queue/shaper/ecn.go`），但调度语义保持
最简单的 FIFO：

- `New` 校验 `ecn_threshold` 为 `0..limit` 的整数，未知/重复/空 raw 键、缺
  非法 `rate`/`burst` 仍返回 `ErrInvalidConfig`；CLI 启动时在打开设备前以
  `stage=queue` 失败退出 1，不写 `iface.open`/`queue.attach`。
- `Dequeue` 先按原逻辑重填共享令牌；令牌不足仍返回 nil 且不标记、不计数。
  令牌足够后、弹出队头前判断 `ecn_threshold > 0 && s.count >= ecn_threshold`
  （`s.count` 包含即将出队的包）。命中时仅对 ECT(0)=2/ECT(1)=1 报文调用
  `markECN` 改写为 CE=3：IPv4 更新 TOS 低 2 位、`Meta.ECN` 并重算首部校验和，
  IPv6 更新 traffic class ECN 位与 `Meta.ECN`，DSCP 保持；Not-ECT、已 CE 与
  畸形包保持原样。实际转换计入 `Shaper.Stats().ECNMarks` 并透出到
  `forward` 队列快照与 `stats.Collector`。
- 默认 `ecn_threshold=0` 时行为与 P54/P55 完全一致；FIFO 顺序、`NextDeadline`
  精确 deadline、超桶/满队列/nil/关闭丢弃原因与 `Close` 排空回收不变。
  `shaper` 仍不做 AQM 丢弃，也未引入多队列或 tun-cake 语义。

---

## 附录 D：P60 三类队列 AQM 早丢弃阈值补充（2026-12-20）

P60 在既有 `shaper`/`fair`/`prio` 整形与调度队列上增加统一的阈值早丢弃
（AQM）边界，不新增依赖也不引入多队列/tun-cake 语义：

- `queue.Result` 新增 `ResultAQMDropped`，与 `ResultDropped` 一样表示包已被
  消费并归还池，仅区分丢弃原因来自配置阈值而非硬上限。
- `shaper`、`prio` 新增 raw `drop_threshold`，`fair` 新增共享
  `drop_threshold` 与既有 flow 的 `flow_drop_threshold`，均为整数 `0..limit`，
  默认 0 关闭。`Enqueue` 顺序固定为：`closed` → `nil_buffer` → `queue_full` →
  `exceeds_burst` →（`fair` 共享阈值）→（`fair` flow 表上限/创建 →
  `flow_limit` → 既有 flow 的 per-flow 阈值，或 `prio`/`shaper` 阈值）→
  入队。因此硬上限与阈值等于 `limit` 的情况仍保留既有 `ResultDropped` 与
  `queue_full`/`flow_full`/`flow_table_full`/`exceeds_burst` 原因；阈值命中
  记 `aqm_drop`、`Drops` 加一，不增加 accepted 的 `Packets`/`Bytes`/backlog。
- 队列 AQM 只做尾丢弃，不改变 FIFO/DRR/严格优先级、token bucket 重填与
  `NextDeadline` 精确 deadline，也不改变成功出队时的 ECN 阈值标记逻辑；被
  AQM 丢弃的新包不会进入标记路径。`Close` 仍排空所有已接收包并归还池。
- `forward` 的 `DropReason` 已有 `DropAQM`（字符串 `"aqm"`），P60 将
  `ResultAQMDropped` 映射到它并新增 `ErrAQMDropped`：直连 `emitEgress`/`Send`
  返回该哨兵（`ErrEgressFull` 仅对应硬丢弃/通道满），`Ingest` 仍返回
  `VerdictDrop`；`Run`/egress owner 在 `Enqueue` 返回非 `ResultQueued` 时和
  取消排空拒绝时调用统一 `recordQueueDrop` 记录一次全局/接口 drop，trace
  `forward.drop` 携带 `reason="aqm"`、`ifindex`、`bytes`。队列 `Drops` 与
  forward 全局/接口 `Drops` 仍按层各记一次，避免重复计数（§8.6）。
- 边界：`fair` 共享阈值在 flow 查找/创建前判断，新 flow 不经过 per-flow 阈值；
  per-flow 阈值仅在 flow 已存在且通过 `flow_limit` 硬上限后生效；`prio` 的
  共享阈值先于 band 分类，对最高优先级包同样提前丢弃；`shaper` 阈值检查位于
  超桶硬丢弃之后。非法阈值在 CLI 打开设备前以 `stage=queue` 失败退出 1。

---

## 附录 E：P61 FIFO 阈值 ECN 标记与 AQM 早丢弃补充（2026-12-20）

P61 把 P59/P60 的阈值 ECN 与 AQM 早丢弃边界扩展到默认有界 FIFO 队列，并
保持无整形/无定时器的轻量语义：

- 共享 ECN 改写：原 `internal/queue/shaper/ecn.go` 的 `markECN` 实现提取为
  `internal/queue.MarkECN`（`internal/queue/ecn.go`），`shaper` 的 `markECN`
  仅委托该函数；`fifo` 直接调用共享实现。仍只把 ECT(0)=2/ECT(1)=1 改为
  CE=3，同步 `Meta.ECN`，IPv4 更新 TOS 低 2 位并重算首部校验和，IPv6 更新
  traffic class ECN 位，DSCP 保持；Not-ECT、已 CE 与畸形包不改写并返回
  false。仅实际转换计入 `ECNMarks`。
- `internal/queue/fifo` 的 `New` 接受可选 raw `ecn_threshold` 与
  `drop_threshold`（整数 `0..limit`，默认 0 关闭）；未知/重复/空键与非法
  阈值返回 `queue.ErrInvalidConfig`，默认配置与既有 FIFO 参数行为不变。
- `FIFO.Enqueue` 顺序固定为 `closed` → `nil_buffer` → `queue_full` →
  `dropThreshold > 0 && count >= dropThreshold` → 入队。AQM 命中消费并归还
  新包、记 `aqm_drop` 并返回 `queue.ResultAQMDropped`；阈值等于 `limit` 时
  先命中 `queue_full`，仍返回 `ResultDropped`/`queue_full`。accepted 的
  `Packets`/`Bytes`/backlog 不受丢弃影响。
- `FIFO.Dequeue` 在 `count > 0` 后、弹出队头前判断
  `ecnThreshold > 0 && count >= ecnThreshold`（`count` 含将出队包），命中时
  对 ECT 包标记。`Close` 直接逐项归还缓冲，不经过 `Dequeue`，因此排空丢弃
  不标记、不增加 `ECNMarks`，并保持幂等与池回收。`NextDeadline` 仍返回
  `(0, false)`，FIFO 顺序、批量出队与默认 0 阈值行为不变。
- `forward` 不需要新增映射：既有 `recordQueueDrop` 将 `ResultAQMDropped`
  映射为 `DropAQM`（trace `forward.drop` 的 `reason="aqm"`），`Ingest` 返回
  `VerdictDrop`，直连 `Send` 返回 `ErrAQMDropped`（非 `ErrEgressFull`）；
  队列与 forward 仍按层各计一次 drop。CLI 合法挂载记录既有
  `queue.attach(kind=fifo,limit=...)`，非法阈值在打开设备前以 `stage=queue`
  失败退出 1。

## 附录 F：P62 FIFO AQM `drop_interval` 确定性采样补充（2026-12-20）

P62 在 P61 FIFO 阈值 AQM 上增加 `drop_interval`（默认 1）。语义：仅当
`drop_threshold` 命中时，每个 AQM 候选包递增计数器；计数命中采样点时执行
P61 的 `aqm_drop`（消费并归还新包，返回 `ResultAQMDropped`），否则放行入队。
放行包不改变 FIFO 顺序，且后续 `Dequeue` 仍可按 `ecn_threshold` 执行 ECT→CE
标记。该设计无随机源、无新依赖，不改变 `queue.Discipline`/forward/CLI 契约；
`drop_interval=1` 与 P61 完全等价。

## 附录 G：P63 `drop_interval` 采样扩展到 shaper/prio/fair（2026-12-20）

P63 在 P62 FIFO 采样基础上，把确定性 AQM 采样推广到三类整形队列，并把计数
逻辑提取为 `internal/queue` 的共享实现，避免四份重复代码：

```go
// internal/queue/sampler.go
const DefaultDropInterval = 1
const MaxDropInterval = 65535

type DropSampler struct {
    interval   uint64
    candidates uint64
}

func NewDropSampler(interval int) DropSampler  // <1 钳到 1
func (s *DropSampler) Drop() bool              // candidates++; 返回 1, 1+N, ...
```

语义：

1. 调用方只在自身早丢弃阈值已命中时调用 `Drop()`，因此计数只统计真正的 AQM
   候选，不受低于阈值、硬上限、`closed`/`nil_buffer`、`exceeds_burst`、
   `flow_full`/`flow_table_full` 等路径影响。
2. `Drop()` 无随机源，纯计数器 + 取模，同一包序列必然得到同一丢/放模式；这也
   是它能在跨包契约测试里精确断言的原因。
3. `interval<=1` 时恒返回 true，等价 P60/P61/P62 的硬丢弃；零值 `DropSampler`
   因此也可安全用于“未配置即全丢”的默认路径。

各队列接入点：

| 队列 | 字段 | 计数作用域 | 位置 |
|---|---|---|---|
| `fifo` | `drop_interval` | 队列 | `Enqueue` 的 `drop_threshold` 判定（P62 语义不变，改为委托） |
| `shaper` | `drop_interval` | 队列 | `Enqueue` 的 `drop_threshold` 判定，在 `exceeds_burst` 之后 |
| `prio` | `drop_interval` | 队列（跨 band） | `Enqueue` 的 `drop_threshold` 判定，在 band 分类之前 |
| `fair` | `drop_interval` | 队列（共享） | `Enqueue` 的共享 `drop_threshold` 判定，在 flow 查找/创建之前 |
| `fair` | `flow_drop_interval` | 每 flow | 既有 flow 的 `flow_drop_threshold` 判定，在 `flow_limit` 之后；flow 被删除时其 sampler 一并释放 |

不变式：采样只决定“这个候选是否被丢弃”，不改变 FIFO/DRR/严格优先级调度、
令牌桶、`NextDeadline`、`Close` 排空回收，也不改变 `ResultAQMDropped` →
`forward.DropAQM`/`ErrAQMDropped` 的既有映射。`drop_interval=1` 与 P60/P62
逐字节等价，因此默认配置无行为变化。

## 附录 H：P66 出口 owner 批量出队/写与运行时统计快照（2026-12-20）

P66 补两处此前只在文档里承诺、代码里没有落地的能力：`tunio.Device` 是批式
接口且带 `BatchSize()`、`queue.BatchDequeuer` 也已存在，但 `forward.Engine`
的出口 owner 始终逐包 `Dequeue` + `Write`；CLI 组装引擎时也从不创建
`stats.Collector`，导致 `Engine.Snapshot()` 恒为零。

出口 owner 的新结构：

```go
// internal/forward/forward.go
const maxEgressBatch = 32

type Interface struct {
    // ...
    egressBatch   int             // min(Device.BatchSize(), maxEgressBatch)，至少 1
    egressBuf     []*pkt.Buffer   // 一批出队结果
    egressIO      [][]byte        // 交给 Device.Write 的视图，复用不分配
    egressPending []*pkt.Buffer   // 合并 egressCh 已排队包用的 scratch
}
```

数据流：

1. 生产者（`emitEgress`、`Send`、`SendUDP`）仍逐包投递到 `egressCh`。
2. 出口 owner 收到第一个包后用 `collectEgress` 非阻塞地把 `egressCh` 里已经
   排队的包一并取走，上限为 `egressBatch`。没有这一步，`Run` 路径永远不会
   形成多包批——每次循环只等到一个包。
3. 有队列时把这些包逐个 `Enqueue`，然后 `drainQueue`：若队列实现
   `queue.BatchDequeuer` 且 `egressBatch > 1`，用 `DequeueBatch` 取整批并一次
   `Write`；否则退回逐包 `Dequeue` + `Write`。
4. `writeBatch` 用引擎持有的 `egressIO` 组装 `[][]byte`，写出后归还全部缓冲。

写失败归因：

- 新增 `forward.DropWriteError`（`String()` 为 `write_error`）。
- `Write` 返回错误或短写时，只有设备未接受的包逐个记 `DropWriteError`，因此
  `写入成功数 + write_error == 出队数` 恒成立。
- 同步 `Send` 路径原先把写失败记成 `queue_full`，现在同样记 `write_error`，
  避免“链路坏了”被读成“队列满了”。

为什么默认仍是逐包写：Linux/Wintun/Android 后端当前都返回
`BatchSize()==1`，`drainQueue` 因此走逐包分支；批量路径是为将来支持一次提交
多包的后端准备的，并由 `TestEgressBatchSizeOneWritesPerPacket` 这个正向对照
固定“不能分帧的后端不得合并”。

统计快照：

- `internal/stats/report.go` 新增 `Report`/`Snapshot.Report()`/`Snapshot.JSON()`，
  把内部聚合形状（`map[int]`、256 项 `conntrack.PerProto`、`time.Duration`）
  投影成稳定 JSON：十进制字符串键、浮点毫秒、丢弃原因对象、无 `PerProto`。
- CLI 在组装引擎前创建唯一 `stats.Collector` 并注入
  `forward.Dependencies.Stats`；`daemonOptions.OnStats` 让测试同步拿到同一实例，
  `-stats-json` 在 `dataplane.stop` 前输出一行快照。

## 附录 I：P67 conntrack/NAT44 实现与 forward 接入（2026-12-21）

> 追加附录：不改写正文 §4/§5 与附录 A–H 的历史规划/不变量，本附录记录 P67
> 落地后的真实结构、锁顺序与边界。

### I.1 conntrack 表

- 数据结构：`table.shards` 为向上取 2 的幂（上限 4096）的分片数组，每片
  `RWMutex + map[Tuple]*Entry`；`byPtr map[*Entry]struct{}` 与 `mu` 串行化
  `Create`/`Delete`/`GC`/淘汰/`Close`。`Lookup` 只取目标分片读锁，不取全局锁。
- 包热路径：`Update` 不取表锁，先原子更新 `LastSeen`、`Packets[dir]`、
  `Bytes[dir]`、`seenDirs` 与全局/per-proto 原子计数，再取每 entry 的 `mu`
  推进 TCP 状态/超时；统计查询全为原子读。`refs`/`StatusDying` 用于容量淘汰时
  跳过正在使用或待回收的表项。
- key：`Orig`/`Reply` 是 NAT 前双向 tuple；`KeyOrig`/`KeyReply` 是查表 key，
  NAT 决定后由 `nat.updateKeys` 重算（DNAT 改 forward 目的、SNAT 改 forward
  源，`KeyReply = forward.Reverse()`）。`Create` 同时写入两个 key（同分片时
  一起加锁，删除时避免半删除可见），对同一 `*Entry` 幂等、冲突返回
  `ErrExists`。
- 回收：`OnDelete` 在释放 `mu` 后调用（`Create` 的淘汰回调同样），避免回调
  `nat.Release` 时与表锁形成锁序反转；`Delete`/`GC`/淘汰/`Close` 均保证每条
  entry 最多回调一次。`GC` 在 `mu` 下逐条取 `e.mu` 读取 `Timeout`/`State`/
  `TCP`（避免与 `Update` 的数据竞争），`now-last > timeout` 严格大于才过期。
- TCP 状态机：`TCPTracker.Update` 覆盖 SYN_SENT/SYN_RECV/ESTABLISHED/
  FIN_WAIT/CLOSE_WAIT/LAST_ACK/TIME_WAIT/CLOSE；非法 flag 组合与非 loose 的
  乱序握手返回 `DropInvalid` 并计入 `Invalid`。`StatusAssured` 在双向都观察
  到包时置位，established 超时取 `EstablishedTimeout`（默认 120h）。

### I.2 NAT44

- 规则匹配：`ApplyDNAT(e, inIf)` 遍历 `DNAT` 中 `Enabled` 且 `Proto`/`Dest`
  匹配的规则；普通规则要求 `InIf == inIf`，`Hairpin` 时忽略入接口。命中后
  写 `DstXlate`/`StatusDstNAT` 并更新 key；目标非法计入 `DNATFailures`。
- 映射与端口：`mappings` 以 `(zone,proto,src,sport[,dst,dport])` 为 key
  共享映射并带引用计数（endpoint-independent 忽略外层目的）；`byPort` 按
  `(proto, external addr, port)` 记录占用；`byEntry` 记录 entry→mapping 供
  `Release` 幂等释放。分配端口先试内部首选端口，否则从内部 tuple 的 FNV-1a
  哈希在 `[min,max]` 内线性探测；耗尽计 `PortExhausted`/`SNATFailures` 并返回
  `ErrExhausted`。`To` 为空时用 `InterfaceAddrs[outIf]`。
- 改写：`RewriteForward` 先 DNAT 目的再 SNAT 源；`RewriteReply` 用 `Orig`
  还原（`src`/`dst` 与端口）。TCP/UDP 端口只在 L4 可解析时改写；ICMPv4 echo
  request 的 identifier 在 SNAT 时改为分配的 `SrcXlate.Port()`，reply 时还原为
  `Orig.SPort`。每次改写后重算 IPv4 头校验和与 TCP/UDP/ICMP 校验和；IPv4
  UDP 零校验和保持 0。`(*NAT)` 方法在真实改写 IPv4 翻译时递增 `Rewrites`。
- ICMP echo tuple：`forward.transportTuple` 把 request identifier 放
  `Tuple.SPort`、reply identifier 放 `Tuple.DPort`，因此同一 NAT 地址后不同
  内部主机的 echo 流拥有不同 `KeyOrig`/`KeyReply` 与端口分配；非 echo ICMP
  与未知协议只按地址/协议跟踪。

### I.3 forward.Engine 管线与配置接入

- 入口顺序：`transportTuple` → `Conntrack.Lookup`（已有流）或构造新
  `Entry`；已有流 `Update` 失败记 `ct_invalid`，随后按方向 `RewriteReply`/
  `RewriteForward`（失败记 `malformed`/`nat_exhausted`）；新流先 `Update`
  校验（无效包不建表、不分配），TTL<=1 记 `ttl`。
- 新流决策：`ApplyDNAT` 在路由查找前决定 `routeDst`；路由命中后取目标接口，
  `ApplySNAT(target.ID)`，再 `RewriteForward`，最后 `Create`；任一步失败都
  归还缓冲，`Create` 失败释放 NAT 映射（`ct_limit`），无路由/无目标记
  `no_route`；成功建表后递减 TTL 交给既有出口 owner。
- GC：`Run` 在 `Dependencies.Conntrack != nil` 时以 `cfg.Conntrack.GCInterval`
  （<=0 取 1s）和注入时钟启动 `conntrackGC`，每个周期 `GC(clk.Now())`，
  `context` 取消退出并加入引擎 `WaitGroup`。
- CLI：`runDataplane` 总是按 `conntrack:` 构造表；`nat.enabled` 时调用
  `natConfigFromConfig`（映射 mode/端口范围/hairpin/规则/接口 IPv4 地址，并对
  非法字段返回带字段名的错误）构造 `nat.NAT` 并设置 `OnDelete = nat.Release`，
  然后把二者注入 `forward.New`；停止路径在 `engine.Close` 之后 `ct.Close()`
  释放全部 NAT 端口。非法 NAT 配置在任何 `OpenDevice` 之前以 `stage=nat`
  退出 1。
- 未改动边界：`port_map`、`internal/queue/tuncake`、`internal/tcpterm/gvisor`
  与 `TCPTracker` 字段仍按原 stub/显式边界保留；本地 TCP 终结仍优先于
  conntrack，二者不跟踪同一条流；IPv6 只透传/分片重组，不做 NAT66。

## 附录 J：P68 portmap `-L/-R` 实现与 CLI 接入（2026-12-21）

> 追加附录：§7 给出 `portmap` 的接口草案，P68 将其中的 `Manager` 从 stub
> 落地为真实实现，并把启用 `-L` 接入 `cmd/fwdstack` 数据面。既有 §1–§7
> 与附录 A–I 的设计/历史边界不改写。

### J.1 Spec、Manager 与声明式 reconcile

- `internal/portmap/portmap.go` 实现 `Manager`：`Apply`、`Status`、`Stats`、
  `Close`。`NewManager(cfg, st, d, pub, rt ...RemoteTransport)` 保留原四参
  调用兼容，第五参为可选 `RemoteTransport`（`-R` 用）；`d == nil` 时使用
  `net.Dialer`。缺失 `st`（`L`）或 `rt`（`R`）返回 `ErrMissingDependency`，
  并在状态中保留 `LastError` 便于排障。
- `Apply` 先归一化/校验全部声明：`id` 非空且唯一；`direction` 为
  `LocalForward`/`RemoteForward`；`proto` 留空或 `tcp`；`bind` 为有效
  `AddrPort` 且端口非 0（IPv4-mapped 地址 unmapped 归一化）；同
  `direction`/`bind` 不重复（含禁用条目）；`target` 为 `host:port` 且端口
  `1..65535`；`IdleTimeout`/`MaxConns` 非负。校验失败返回 `ErrInvalidSpec`
  的 `errors.Join`，不触碰已有监听。
- reconcile 保留禁用条目的状态行但不监听；同方向同 bind 的参数变化原地
  `Publish` 新 spec 后更新状态（不重建 listener、不断已有连接）；bind 或方向
  变化先 `startMapping` 新 listener，成功后再停旧 listener；删除/禁用先
  `Unpublish` 再关闭 listener 并停止 accept。`Publish` 遵守调用方 `ctx`，
  最多尝试 3 次（间隔 10ms）；若最终失败则关闭刚创建的 listener 并记录
  `Status.LastError`，不会留下无发布记录的半成品监听。`Close` 后 `Apply`
  返回 `ErrClosed`，`Close` 幂等。

### J.2 listener 适配、半关闭与 relay

- `-L` 使用 `tcpterm.Stack.Listen(bind)` 的 `tcpterm.Listener`；`-R` 使用
  `RemoteTransport.Listen` 的 `net.Listener`。内部以 `acceptListener`/
  `halfConn` 统一两者：`net.Conn` 通过 `netConnAdapter` 优先调用底层
  `CloseWrite`/`CloseRead`，不支持半关闭时 `CloseWrite` 回退为整连接关闭。
- 每个 accept 到的连接先检查 `MaxConns`（按映射活跃连接计数，超限关闭并
  计入 `Rejected`，不发起 dial），随后在 10s dial 超时内调用 `Dialer` 连接
  target。relay 使用两个 goroutine + 32 KiB `sync.Pool` buffer 双向
  `io.CopyBuffer`；正常 EOF 时只 `CloseWrite` 对端并 `CloseRead` 本端，允许
  另一方向继续；任一侧错误/超时则关闭两侧并回收两个 goroutine。空闲计时用
  包装后的 `SetDeadline`（默认 5 分钟，可按映射 `IdleTimeout` 覆盖）随读写
  活动刷新；超时关闭两侧并计入 `Errors`。成功转发的双向字节合计计入
  `Bytes`，dial 成功计入 `Dialed`，每次 accept 计入 `Accepts`。
- `Close(ctx)` 关闭所有 listener/cancel accept，`Unpublish` 活跃映射，并在
  调用方 deadline 前等待连接排空；超时强制 `Close` 两侧并增加错误计数、
  返回 context 错误。accept 遇到非 timeout 致命错误时清除 `Listening` 并写
  `LastError`，不会继续显示“正在监听”。`Status()` 按 id 排序并同时提供
  `Spec`、`Listening`、`Active`、`LastError`。

### J.3 CLI 接线与生命周期

- `cmd/fwdstack/daemon.go` 的 `portMapSpecsFromConfig` 在打开设备之前完成
  port_map 形状校验与规范化。存在启用的 `R` 映射时，因其依赖 nexus
  `RemoteTransport` 而本构建未提供，`runDataplane` 在打开任何设备前以
  `stage=portmap` 退出 1；禁用条目不影响启动。
- 存在启用的 `L` 映射时，CLI 以 `tcp.*` 字段构造 `tcpterm/native` 配置
  （`MaxConns`/`RecvBuffer`/`SendBuffer`/`IdleTimeout`/`ShutdownGrace`/
  `MaxConnsPerListener`/`ConnRate`/`ConnBurst`/`Trace`）并 `native.New`；
  同时创建共享 `hostpath.Table`。二者填入 `forward.Dependencies.HostPath`/
  `TCPTerm`，native `SetSink` 指向 `enginePtr.Send`，使 native 栈产生的
  出站包复用既有路由/出口队列/设备写路径；`forward.New` 还把 TCPTerm 注册
  到 stats collector。
- 引擎建立后调用 `portMgr.Apply(ctx, specs)`，再把启用的 `L` listener 地址
  注册到 `hostpath.AddListener`，随后才启动 `engine.Run`。数据面停止时按
  “关闭设备 → `portMgr.Close(5s)` → `engine.Close` → `tcpStack.Close` →
  `ct.Close`”顺序释放；启动任一阶段失败都经同一 `stop` 路径清理。
- `forward.Engine` 的入口顺序不变：IPv4 校验 → 分片重组 → `hostpath.MatchTCP`
  命中则 `TCPTerm.Inject` 并返回 `VerdictTerminated` → 否则才进入本地 UDP/
  ICMP/conntrack/NAT/路由。因此 `-L` 映射流不会在 conntrack/NAT 中留下重复
  状态；conntrack/NAT 配置与 P67 行为不变。

### J.4 测试与边界

- 单元测试 `internal/portmap/portmap_test.go` 用可控 `fakeStack`/
  `fakeListener`/`fakeDialer`/`fakePublisher`/`fakeRemote` 与内存双工 pipe
  固定 spec 校验/重复、缺失依赖、半关闭、MaxConns、dial 失败与 `LastError`、
  publish 重试/失败回滚、原地更新/禁用/重绑、远程 transport、空闲超时、关闭
  deadline 强制关闭与 canceled publish 回滚；`-race` 通过。
- CLI 测试 `cmd/fwdstack/p68_portmap_daemon_test.go` 固定：真实 native 栈
  握手、真实本地 TCP target 经 `-L` 双向转发字节、失败的 `-R` 在
  `OpenDevice` 前以 `stage=portmap` 失败、配置映射与非法输入、禁用 `-R`
  可启动。
- 契约测试 `internal/contracts/runtime_adapters_contract_test.go` 的
  `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` 已把 portmap
  断言更新为真实 `Apply`/`Status`/`Stats`/`Close`/`ErrClosed`；gVisor 仍为
  显式 stub。`internal/config`、`internal/tcpterm`、`internal/forward` 的既有
  配置字段/接口与队列实现未改。
- 仍未落地：nexus `RemoteTransport` 适配器与 CLI `-R` 认证/ACL、动态配置
  重载入口、`port_map` 自身统计加入 `-stats-json`、`unix:`/UDP target、
  gVisor adapter 与 `tuncake` 队列。

## 附录 K：P69 常驻运行时观测端点（2026-12-21）

### K.1 `internal/livestats` 只读 HTTP 投影

- 包只依赖标准库 `net/http` 与仓库内 `internal/stats`/`internal/queue`；不进入
  数据面热路径，不需要新第三方依赖。`NewHandler(Source)` 接受只要求
  `Snapshot() stats.Snapshot` 的 `Source`（daemon 传共享的 `*stats.Collector`）。
- 路由显式只注册两个精确路径：`/debug/fwdstats` 与 `/metrics`。仅接受
  `GET`/`HEAD`；其他方法返回 `405` 并带 `Allow: GET, HEAD`；`HEAD` 与 `GET`
  计算同一响应但 `Content-Length` 一致且不写 body；未知路径（包括 `/metrics/extra`）
  交给 `ServeMux` 返回 `404`；`nil` source 返回 `503`（防御性边界）。
- 两个响应统一设置 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`
  与 `Content-Length`，因此抓取结果不会被中间缓存。
- `/debug/fwdstats` 直接调用 `Snapshot().JSON()`，与 `-stats-json` 复用同一
  `stats.Report` 投影，键名、空对象、reason `null`/对象、毫秒单位完全一致，
  避免维护第二套 JSON schema。
- `/metrics` 的 `PrometheusText` 是纯函数：按固定顺序输出
  `uptime_seconds` → 全局 counters → 接口（数字 id 升序）→ 队列（id 升序，
  reason 字典序）→ conntrack → NAT → tcpterm；每个 family 先写配对的
  `# HELP`/`# TYPE`。标签值按 Prometheus 规则转义 `\\`、`"`、换行。延迟与
  uptime 从 `time.Duration` 投影为秒（固定 6 位小数），JSON 仍保持毫秒；
  队列 backlog/entries 等负值防御性钳为 0。空快照仍输出完整 family 元数据与
  全局零值 gauge。
- 每次请求只做一次 `Snapshot()` 与一次格式化；格式化复杂度与接口/队列数量
  线性相关，不持有 collector 锁做编码（`Snapshot` 自身已复制 maps 与 reason）。
  handler 无共享可变状态，可被多个 HTTP 连接并发调用。

### K.2 配置与 daemon 生命周期接入

- `config.Config` 新增顶层 `Metrics MetricsConfig`（`enabled bool`、`listen
  string`）。`Default()` 给出 `enabled=false`、`listen=DefaultMetricsListen
  ("127.0.0.1:9100")`；`normalized()` 去除 `listen` 首尾空白并把空串落为
  默认值；`Validate()` 用 `validateListenAddr` 检查 `host:port`（端口
  1..65535、host 无空白/≤253 字节、地址禁 NUL），与其它配置错误一起聚合为
  `ValidationError`。`Write`/`Parse` 对该字段保持固定点。
- `runDataplane` 在创建 `stats.Collector` 并定义 `fail` 闭包之后、安装路由与
  打开设备之前启动端点：`metrics.enabled` 为真时用 `net.Listen("tcp", listen)`
  （测试可通过 `daemonOptions.ListenMetrics` 替换）绑定；失败调用
  `fail("metrics", ...)`，于是退出码 1、不产生 `iface.open`、trace 记
  `dataplane.start.error(stage="metrics")`；成功则通过 `OnMetricsAddr` 通知
  调用方实际地址，构造带 `ReadHeaderTimeout=5s`/`IdleTimeout=30s` 的
  `http.Server`，emit `metrics.start(addr,endpoints)` 并启动 Serve goroutine。
- 仅当端点启用时启动行才在 `trace=` 与 `forwarding=` 之间追加
  `metrics=<实际地址>`；禁用时保留原有格式，避免破坏既有日志解析器。停止路径
  `stop()` 首先 `Close` HTTP server 与 listener、等待 Serve goroutine 并 emit
  `metrics.stop(addr)`，然后按既有顺序关闭设备、引擎、conntrack、队列与 UDP
  mux；Serve 正常返回的 `http.ErrServerClosed`/`net.ErrClosed` 被忽略，只有
  意外错误记 `metrics.serve.error(error)`。因此启动失败后的清理也会关闭已绑定
  的监听，且不会向客户端暴露半关闭的 collector。
- 仍不引入认证/TLS/写接口，默认只绑回环；不新增 `fwdstack stats` 子命令，
  `-stats-json` 保留退出前单次 stdout 输出，`forward` 数据面无条件分支。

### K.3 指标命名与语义映射

Prometheus 名统一加 `fwdstack_` 前缀，counter 以 `_total` 结尾，gauge 不带
后缀：全局/接口/队列四类计数与 `stats.Counters` 的
`Packets/Bytes/Drops/ECNMarks` 一一对应；队列 backlog 与 p50/p99 延迟来自
`queue.Stats`（延迟转秒）；conntrack/NAT/tcpterm 的每个 `Report` 字段各对应
一个同名语义指标（如 `Entries` → `fwdstack_conntrack_entries` gauge，
`MaxEntries` → `fwdstack_conntrack_max_entries` gauge）；队列 `Reason` 表投影为
`fwdstack_queue_drops_by_reason_total` 并加 `reason` 标签。接口/队列标签只
携带十进制 id，不包含名称，避免 daemon 层与 stats 层耦合。

### K.4 测试与基准边界

- 包级测试固定 JSON/Report 等价、Prometheus family 顺序与内容、标签转义与
  reason 排序、空快照、负值钳 0、GET/HEAD/405/404/503、并发抓取 `-race`。
- 配置测试固定默认值/空白归一化/校验矩阵/写读固定点；跨包契约测试固定
  `config.Parse` → 实时 collector → 两个端点的一致性与二次抓取反映增量。
- CLI 测试固定启用时的真实 HTTP 抓取、启动行 `metrics=<addr>`、非方法/未知
  路径、SIGTERM 后监听关闭与 trace `metrics.start`/`metrics.stop`；默认关闭时
  不调用监听且起始行不变；绑定失败时 `stage=metrics`、`OpenDevice` 未调用且
  无 `metrics.start/stop`。
- 3 项微基准（`BenchmarkPrometheusText`、`BenchmarkSnapshotJSON`、
  `BenchmarkFwdStatsHandler`）只覆盖操作者触发的快照序列化/handler 成本，
  不进入逐包转发基准；数据见 `docs/benchmarks.md` §67。

## 附录 L：P70 `port_map` SIGHUP 运行时重载（2026-12-21）

> 追加附录：不改正文 §7/§8 与附录 A–K 的历史设计/边界。P68 的
> `portmap.Manager.Apply` 已支持声明式 reconcile，但 CLI 只在启动时调用一次；
> P70 把“再次调用”接到运行时配置重载上，让端口映射可以随配置变更在线收敛。

### L.1 信号与重载入口

- `internal/platform` 新增 `ReloadSignals()`：Unix/Android 返回 `SIGHUP`，Windows
  返回空切片；`ShutdownSignals()` 与 `platform-info` 输出不变。
- `cmd/fwdstack/main.go` 把 `-config` 路径经 `daemonOptions.ConfigPath` 传入
  `runDataplane`。生产启动时信号通道监听 `ShutdownSignals + ReloadSignals`；
  测试仍可注入 `daemonOptions.Signals`。事件循环对关闭信号/`ctx`/`-run-for`/
  `engine.Run` 返回保持原有停止原因；仅当 `ConfigPath` 非空且信号匹配
  `ReloadSignals` 时进入重载分支并继续等待。
- 重载失败不退出进程：stderr 输出 `fwdstack: config reload: ...`，trace 写
  `config.reload.error(path, error)`；成功写 `config.reload(path, port_map)` 并向
  stdout 追加 `fwdstack: configuration reloaded (port_map=N)`。正常启动/停止行、
  `-stats-json` 输出与退出码路径不变。

### L.2 校验、reconcile 与 hostpath 同步

- `reloadDataplaneConfig` 每次重新 `config.Load(path)`，因此未知字段、多文档、
  默认值归一化与聚合校验与启动完全一致；随后把当前配置与新配置的 `PortMap`
  置空后 `reflect.DeepEqual`，任一不可变字段变化即拒绝重载。本重载只允许
  `port_map:` 变化，接口/路由/conntrack/NAT/TCP/队列/ICMP/log/trace 均需重启。
- 通过不可变检查后调用既有 `portMapSpecsFromConfig`，非法形状（空/重复 id、
  重复 bind、非法 bind/端口/方向/协议/target、负 idle/max）在 `Apply` 前失败，
  不触碰现有 listener；启用的 `direction: R` 仍因本构建无 nexus
  `RemoteTransport` 被拒绝。
- 启动时仅当存在启用的 `L` 映射才构造 native TCP 栈、共享 `hostpath.Table` 与
  `portmap.Manager` 并注入 `forward.Engine`。该一次性的依赖注入决定了重载
  边界：已有管理器时可增删/禁用/重绑/原地更新任意 `L` 映射并复用
  `Manager.Apply` 的 reconcile；无管理器时不能把首个启用的 `L` 映射凭空接入
  引擎（重载明确报错，需重启），仅禁用条目或无本地映射的配置变更可被接受为
  配置副本更新。
- `syncHostListeners` 以 `Manager.Status()` 中 `Listening && Direction == L` 的
  `Spec.Bind` 为期望集合，对旧活跃集合先 `RemoveListener` 消失项、再
  `AddListener` 新出现的项并维护活跃集合；因此换 port/换地址的本地映射不会在
  `hostpath` 留下旧监听，远程条目与未监听/禁用条目不会被注册。`Apply` 失败时
  也按管理器实际状态同步，避免 `hostpath` 与 listener 漂移。
- `Manager.Apply` 的既有语义直接继承：同 `direction`+`bind` 的 target/参数更新
  原地 `Publish` 后生效、不重建 listener/不断已有连接；换 bind/方向先启动新
  listener 成功后再停旧；删除/禁用 `Unpublish` 后关闭 listener 与连接；失败
  保留 `Status.LastError`。热重载不改变 `forward` 数据面热路径、队列、
  conntrack/NAT 或本地 TCP 终结顺序。

### L.3 测试与边界

- `cmd/fwdstack/p70_hot_reload_daemon_test.go` 固定不可变字段拒绝、畸形 YAML、
  首 `-L` 启动边界、启用 `R` 拒绝、仅禁用条目接受；`syncHostListeners` 只注册
  监听的本地 bind 且换绑时删旧加新；真实 daemon 经 `SIGHUP` 添加新映射并移除
  旧映射（旧映射不再回 SYN-ACK、新映射完成真实 native 握手）、不可变字段重载
  失败后当前映射继续工作、trace 恰有 1 次 `config.reload` 与 1 次
  `config.reload.error`、SIGTERM 正常退出。
- `internal/platform/reload_signals_test.go` 固定 Unix `SIGHUP` / Windows 空信号
  的平台契约。未新增配置字段、CLI flag、第三方依赖或独立基准（`docs/benchmarks.md`
  §68）；`port_map` 的 `Status`/`Stats` 进入统计 JSON/指标端点、`-R` 的 nexus
  适配器、`tun-cake`/gVisor 与 IPv6 NAT66 仍不在本轮范围内。

## 附录 M：P71 NAT 任意接口通配与 CLI 运行前预检（2026-12-21）

> 追加附录：不改写正文 §4/§5 与附录 A–L 的历史语义，本附录记录 P71 对
> 省略 `nat.*[].iface` 语义、配置校验边界和 `-check-config` 预检的落地结果。

### M.1 NAT 任意接口通配

- `internal/nat.AnyInterface = -1` 是 SNAT/DNAT 规则的通配接口哨兵。
  `SNATRule.OutIf`/`DNATRule.InIf` 取该值时匹配任意接口；具体接口规则优先于
  通配规则（两组内部各自保持配置声明顺序），因此显式接口覆盖不会因通配规则
  写在前面而失效。Hairpin DNAT 对具体接口规则的既有“忽略入接口”语义保持不变，
  通配规则在任意入接口上均可命中。
- `cmd/fwdstack/daemon.go` 的 `natConfigFromConfig` 把配置中留空的
  `snat[].iface`/`dnat[].iface` 映射为 `nat.AnyInterface`，不再经过 Go map
  空键查找落到索引 0；显式写出但找不到的接口名返回带字段路径的错误
  （`nat.snat[i].iface: unknown interface ...` / `nat.dnat[i].iface: ...`）。
- NAT 包级测试 `internal/nat/wildcard_test.go` 固定：通配 SNAT 在多个出接口
  分配同一外部地址、通配 DNAT 在多个入接口命中、具体接口规则优先于通配规则；
  `cmd/fwdstack/p71_preflight_test.go` 固定配置映射与双接口真实转发/回包。

### M.2 配置校验与 CLI 运行前预检

- `config.Validate` 收紧 NAT 地址/端口：DNAT `dest`/`to` 端口不得为 0，
  DNAT `dest`/`to` 与显式 SNAT `to` 不得是未指定地址 `0.0.0.0`；SNAT `to`
  留空仍表示使用出接口 IPv4 地址。省略 NAT `iface` 仍合法，表示任意接口。
- `port_map[]` 重复 `bind` 校验先做 `netip.AddrPort.Addr().Unmap()` 再比较，
  与 `portMapSpecsFromConfig` 运行时规范化一致；`10.0.0.1:8080` 与
  `[::ffff:10.0.0.1]:8080` 在预检阶段即报重复。
- `cmd/fwdstack/preflight.go` 的 `preflightConfig` 仅由 `-check-config` 调用：
  不打开设备、不修改配置，复用 `portMapSpecsFromConfig` 与真实队列工厂校验
  `queues[].raw`/`ifaces[].queue` 语义（`fifo`/`shaper`/`fair`/`prio`），并
  检查本 CLI 构建无法运行的启用 `direction: R` 与 `tuncake` 队列；所有独立
  问题一次性聚合为 `runtime preflight failed:` 多行错误并退出 1。
- 库级 `config.Validate` 不拒绝启用 `R` 或 `tuncake`（保留嵌入方注入
  `RemoteTransport`/工厂的能力）；默认启动路径仍按既有 `stage=queue`/
  `stage=portmap` 边界失败，trace 事件与事件名不变。未被 P71 改动的边界：
  nexus `RemoteTransport` 适配器与 CLI `-R`、portmap 统计进入 `-stats-json`、
  `idle_timeout`/入口文档历史表述/Trace 降级告警等 P69/P70 验收其余条目。

### M.3 测试与边界

- 新增 `internal/config/p71_validate_test.go` 固定 NAT 0 端口/未指定地址与
  v4-mapped 重复 bind；`cmd/fwdstack/p71_preflight_test.go` 固定通配映射、
  真实双接口 SNAT 转发/回包，以及 `-check-config` 对启用 `R`、队列 `raw`
  语义（多错聚合）、`shaper` 缺 `rate`、`ifaces[].queue` 回退、`tuncake`、
  DNAT 0 端口和 v4-mapped 重复 bind 的退出码与错误内容。
- 同步 `internal/contracts/runtime_adapters_contract_test.go` 的
  `natConfigFromConfig` 测试助手把空 `iface` 映射为 `nat.AnyInterface`。
- 本轮未新增独立基准（`docs/benchmarks.md` §69）；热路径只在新建流匹配规则时
  选择具体/通配两组，未新增每包分配或依赖。

## 附录 N：P72 portmap 统计与状态观测投影（2026-12-21）

### N.1 数据源与 collector

`internal/portmap.Manager` 已提供 `Stats() Stats` 与 `Status() []Status`，
但 P69 的 collector 只挂了 conntrack/NAT/tcpterm。P72 在不改变 portmap 数据面
实现的前提下新增只读适配：

- `stats.PortmapSource` 定义为 `Stats() portmap.Stats` 与
  `Status() []portmap.Status` 的组合接口；`Manager` 直接满足。
- `Collector.SetPortmap(src)` 注册/清除数据源（用既有反射 nil 判断处理 typed
  nil）；`Snapshot()` 在锁外读取 `Stats()`/`Status()`，并拷贝状态 slice，避免
  调用方修改快照影响数据源。
- `Snapshot` 新增 `Portmap portmap.Stats` 与 `PortmapMappings []portmap.Status`。

### N.2 JSON 与 Prometheus 投影

- `stats.Report` 新增顶层 `portmap`（6 个聚合字段）与 `portmap_mappings`
  （按 `id` 排序的稳定元素结构；方向转 `L`/`R`，状态值拷贝）。无源或无映射
  时 `portmap_mappings` 投影为空数组 `[]`；既有 `uptime_ms`/`global`/
  `ifaces`/`queues`/`conntrack`/`nat`/`tcpterm` 字段不变。
- `livestats.PrometheusText` 在 tcpterm family 后追加 portmap 聚合
  counter/gauge 与逐映射 `listening`/`active`/`info`；逐映射样本按 `id`
  升序，标签值复用 `escapeLabelValue`，负的 `active` 钳 0。`last_error` 只
  保留在 JSON 中，避免错误文本造成标签基数与泄漏问题。
- 两个端点仍从同一 `stats.Snapshot` 投影；抓取不写 trace、不改变 portmap
  状态，也不进入逐包路径。

### N.3 CLI 接线、生命周期与边界

- `runDataplane` 在 `portMgr.Apply(ctx, portSpecs)` 成功后调用
  `collector.SetPortmap(portMgr)`。仅有禁用条目（含禁用 `R`）时也创建
  manager，以便状态数组显示非监听映射；启用 `R` 仍在打开设备前失败，启用
  `L` 的 native 栈/hostpath 接线不变。
- 停止顺序保持先关闭端口映射 manager，再输出 `-stats-json`：退出快照中映射
  仍保留，但 `listening=false`；运行中 `/debug/fwdstats`/`/metrics` 抓取则
  反映实时 `listening`。启动/停止行、`stage=` 失败边界与 trace 事件不变。
- 边界：`port_map` 仍只支持 `tcp`，`R` 仍需 nexus `RemoteTransport`（本构建
  无适配器）；`fwdstack stats` 子命令、`log_level` 落地、`tuncake`/gVisor
  adapter、NAT66/端口块持久化/ALG 仍未实现；本轮不新增依赖或独立基准。

## 附录 N：P73 `fwdstack stats` 只读查询子命令（2026-12-21）

> 追加附录：不改正文 §1–§7 与附录 A–M 的历史边界。P69 已让 `runDataplane`
> 在 `metrics.enabled: true` 时提供只读 `/debug/fwdstats` 与 `/metrics`，但
> 进程内没有对应的查询入口；P73 补一个薄客户端命令，不触碰转发/队列/conntrack/
> NAT/tcpterm 数据面，也不新增配置字段或依赖。

### N.1 入口与参数解析

- `cmd/fwdstack/main.go` 在常规 flag 解析前检查首个参数：精确等于 `stats` 时
  调用 `runStats(args[1:], stdout, stderr)`；其余参数流完全沿用原单命令模式
  （`-config`、`-check-config`、`-print-config`、`-stats-json`、`-run-for` 等）。
- `cmd/fwdstack/stats.go` 用独立 `flag.FlagSet("fwdstack stats")` 提供
  `-url`、`-config`、`-timeout`（默认 `5s`，必须 `> 0`）、`-prometheus`；
  `-h` 返回 0 并输出子命令用法，其他解析错误/reject 均返回 2。
- `-url` 与 `-config` 必须二选一。`statsTargetURL` 校验 http/https、host、
  无 userinfo/query/fragment、路径为空或精确匹配所选端点（允许尾部 `/`），并
  组合 `/debug/fwdstats` 或 `/metrics`；`metricsBaseURL` 把 `metrics.listen`
  的 `host:port` 转为 HTTP 基地址，空 host/`0.0.0.0` 用 `127.0.0.1`、`::` 用
  `::1`，端口必须 1..65535。

### N.2 HTTP 行为与错误边界

- `-config` 走既有 `config.Load`，因此未知字段、多文档、聚合校验错误与
  默认值归一化行为和启动完全一致；`metrics.enabled` 为 false 时拒绝查询并
  退出 1，避免操作者误以为端点已启用。启用时只读取 `metrics.listen`，不打开
  设备、不创建引擎或监听。
- 请求是单次 `GET`，带 `Accept: application/json` 或
  `text/plain; version=0.0.4; charset=utf-8`，由 `http.Client{Timeout}` 约束
  总时长。仅 HTTP 200 才把响应体 `io.Copy` 到 stdout 并退出 0；非 200 读取
  最多 512 字节错误体（换行折成空格）写到 stderr 后退出 1；传输/读错误同样
  退出 1 且 stdout 保持为空。响应体按服务端原样输出，不重新编码 JSON 或重排
  Prometheus 文本，因此与 `-stats-json` / `livestats` 的字节契约保持一致。
- 只读保证：命令不写 trace 事件、不修改 collector/队列/连接表、不改变运行中
  daemon；它只能访问配置或 `-url` 指定的端点，不开放额外数据接口，也不绕过
  HTTP 端点的无认证/无 TLS 边界。`metrics.enabled: false` 的 daemon 没有监听，
  显式 `-url` 查询会像任何 HTTP 客户端一样连接失败退出 1。

### N.3 测试与基准边界

- `cmd/fwdstack/p73_stats_command_test.go` 固定：三种可接受 base URL 形态下
  逐字节透传、GET/路径/Accept 断言；真实 `livestats.NewHandler` 上 JSON 与
  `-prometheus` 输出以及二次抓取反映 collector 增量；`-config` 推导与 disabled/
  非法配置拒绝；503 错误体折叠、连接拒绝与 `-timeout` 超时退出 1；参数/URL
  用法错误与 `-h`；`metricsBaseURL`/`statsTargetURL` 的白盒边界。
- 本命令只做一次控制面 HTTP 调用，不进入 `forward.Engine` 逐包路径，不改变
  队列/包缓冲/连接跟踪/NAT 性能特征，因此不新增独立基准（
  `docs/benchmarks.md` §70）。`port_map` 统计进入 JSON/指标由并行线 P72 负责，
  `tun-cake`/gVisor、`log_level` 与磁盘背压仍不在本轮范围。

## 附录 O：P73 `port_map` 的 `unix:` 目标支持（2026-12-21）

> 追加附录：不改正文 §1–§7 及附录 A–N 的历史边界。§7.1 把 `target` 列为
> `host:port`、`unix:` 或 nexus 内部服务名，MVP 先支持 `host:port`；P73 落地
> 其中的 `unix:/absolute/path` 文件系统 socket 目标，nexus 服务名与 UDP 映射
> 仍未支持，`-R` 仍要求可选 nexus `RemoteTransport`。

### O.1 共享解析与校验

- 新增 `internal/porttarget`：`Parse(raw)` 先去首尾空白，返回
  `Target{Raw, Network, Address}` 或错误。`unix:` 前缀按大小写不敏感识别；
  余下路径必须非空、以 `/` 开头、不含 NUL 或 Unicode 控制字符且长度
  `<= 107` 字节（Linux `sockaddr_un.sun_path` 108 字节含结尾 NUL）；相对路径
  与 `@`/NUL 抽象命名空间被拒绝。内部空格是合法文件名字符。`Raw` 保留 trim
  后原文（不把 `UNIX:` 改写成小写），`Network="unix"`、`Address=path`。
- 非 `unix:` 分支保持 `host:port`：`net.SplitHostPort` 解析，host 非空、不含
  空白/控制字符、长度 ≤253 字节，端口十进制整数且 1..65535；返回
  `Network="tcp"`、`Address=target`。错误文本统一由 `porttarget` 产生。
- 三个调用方共用该解析：`internal/config` 的 `validateTarget` 纳入聚合
  `ValidationError`（字段前缀 `port_map[i].target`）；`internal/portmap` 的
  `normalizeSpec` 将 trim 后的 `Raw` 写入 `Spec.Target` 并返回
  `ErrInvalidSpec` 包装错误；`cmd/fwdstack` 的 `portMapSpecsFromConfig`
  保留 `port_map[i].target %q: ...` 错误格式供启动前/重载前失败。`SIGHUP`
  重载经 `config.Load` 与 `portMapSpecsFromConfig` 自动共享同一规则。

### O.2 拨号与运行语义

- `mapping.handle` 在 accept 后从当前 `Spec.Target` 解析出
  `Network`/`Address`，调用注入的 `Dialer.DialContext(ctx, target.Network,
  target.Address)`（默认 `net.Dialer`，10s 超时）；`unix:` 目标因此走
  `unix` 拨号到文件系统路径，`host:port` 仍走 `tcp`。解析失败属于防御路径，
  计入 `Errors`/`LastError` 并关闭入站连接。
- 配置/启动校验只做形状检查，不 `stat`/不连接 socket；目标 socket 缺失、
  权限不足或拒绝连接只在线上连接到达并拨号时失败，表现为该映射的 `Errors`
  增长与 `Status.LastError` 非空，不影响 daemon 其他映射或转发路径。拨号成功
  后沿用既有双向 relay、半关闭传播、空闲超时（默认 5 分钟）、`max_conns`
  拒绝、字节计数与 `Close` 排空逻辑。
- 方向上 `-L` 在进程内监听 `bind` 后向 target 拨号；库级 `-R` 在注入
  `RemoteTransport` 时同样复用该拨号路径。CLI 构建仍无 nexus
  `RemoteTransport`，任何启用的 `R` 条目仍在打开设备前失败；禁用条目只校验
  target 形状。

### O.3 测试与基准边界

- 新增 `internal/porttarget/porttarget_test.go`：TCP 目标解析、Unix 路径解析
  （含大写前缀与 trim）、空/缺端口/空 host/空白 host/端口越界/空 Unix 路径/
  相对路径/NUL/控制字符/超长路径拒绝。
- 扩展 `internal/config/p73_port_target_test.go`：YAML 加载 unix target 的
  trim/round-trip 幂等，以及聚合校验同时报告空路径、相对路径、NUL、控制字符、
  超长路径和 host 空白等错误；`internal/portmap/portmap_test.go` 扩展
  spec 归一化断言并新增 `TestUnixTargetUsesUnixDialNetwork` 固定 fake dialer
  收到 network `unix` 与 socket 路径且经内存双工 relay。
- `cmd/fwdstack/p73_unix_target_daemon_test.go`：`portMapSpecsFromConfig`
  映射/拒绝、真实 `-check-config` 成功/失败退出码，以及真实 Unix socket
  listener 经 `runDataplane` 的 native TCP 握手、双向 `hello`/`world`、校验和/
  端口断言与 SIGTERM 干净退出。
- 无新增独立基准（`docs/benchmarks.md` §70）：逐包转发、队列、conntrack/NAT、
  native TCP 栈与 relay 热路径未变，变化只在每映射连接的拨号网络选择与控制面
  配置解析；既有 §65（portmap 复用 native/forward）与 §68（重载控制面无基准）
  边界仍适用，不起新基准数字。

### O.4 仍未覆盖

- nexus 内部服务名 target、抽象 Unix socket、UDP 映射、CLI `direction: R`
  运行路径与运行时 portmap 统计投影（由并行线处理）不在本轮范围。
- 非 Linux 平台的 Unix socket 路径上限可能更小，解析器采用 Linux 107 字节
  上限，实际 `dial` 失败仍按普通拨号错误处理。

## 附录 N：P74 `log_level` 诊断日志管线与 trace 降级可见性（2026-12-21）

> 追加附录：不改写正文 §3.11/§7 与附录 A–M 的历史设计/边界。P74 让长期只被
> 校验/回显的 `log_level` 真正控制 CLI 诊断输出过滤，并把 P69 验收记录的
> “trace 持久化降级对操作者静默”改为显式告警与启动行标记。

### N.1 `internal/logging` 级别与格式

- 新增 stdlib-only 的 `internal/logging`：`Level` 为 `LevelDebug`/`LevelInfo`/
  `LevelWarn`/`LevelError`（数值越小越详细），`ParseLevel` 接受配置归一化后的
  `debug`/`info`/`warn`/`error` 以及 `warning` 别名，空串或未知输入回退 `info`
  （直接构造 `config.Config` 绕过 `Validate` 时仍安全）。
- `Logger` 持有单个 writer 与阈值，`Enabled(level)` 按 `level >= threshold`
  判断；`Logf`/`Debugf`/`Infof`/`Warnf`/`Errorf` 输出稳定单行
  `fwdstack: <level>: <message>\n`，消息内 CR/LF 转义为 `\n` 保证一条记录一行。
  `New(nil, ...)` 与 nil `*Logger` 均为安全空操作，`Discard()` 丢弃全部记录；
  写入由 mutex 串行化，可被 HTTP serve goroutine 等并发调用。
- `log_level` 现在由 `runDataplane` 在创建 Tracer 之前解析为 logger 阈值。默认
  `info` 下 CLI 只通过该 logger 输出 warn/error 诊断（正常运行 stderr 仍为空），
  `debug` 额外输出调试记录，`warn` 过滤 info，`error` 仅保留 error 诊断；
  stdout 上的启动/停止/重载行与既有致命错误 `fwdstack: ...` 不经该 logger
  过滤，格式与退出码不变。

### N.2 daemon 诊断与 trace 降级可见性

- `runDataplane` 在以下控制面节点写 debug 记录（仅 `log_level: debug` 可见）：
  启动摘要（log_level/trace/trace_path/metrics/ifaces/routes）、路由安装数量、
  队列就绪数量、接口挂载数量、portmap 应用数量、metrics 监听地址、收到信号、
  停止原因。这些记录不进入逐包热路径，也不改变任何既有 trace 事件。
- `trace.New` 的 `OnStorageError` 回调接入 logger：启动探针失败或运行期降级时
  输出一次 `fwdstack: warn: trace persistence degraded: <error>; events are kept
  in memory`。降级发生在启动时，启动行在 `trace=<path>` 与 `metrics=`/`forwarding=`
  之间追加 `trace_degraded=true`；健康或正常内存模式（`trace_path: "-"`）启动行
  保持字节不变。`log_level: error` 会抑制 stderr 告警，但启动行标记仍保留。
- trace 启用且启动时持久化健康时，daemon 在等待循环中以 1 秒周期调用
  `Tracer.CheckStorage()`（`daemonOptions.TraceHealthInterval` 仅供测试注入，
  负值禁用）。运行期写失败沿用 `trace.degraded(reason=storage_write_error)` 事件，
  回调只告警一次并停止健康 ticker；`Tracer.Close` 在运行期已降级时跳过对
  tracekit 的第二次 Close（`degradeStorage` 已关闭 writer），因此干净关机不再
  因降级返回 storage error，内存 ring 保留事件。
- metrics Serve 意外错误与引擎异常返回除既有 trace 事件外，分别经 logger 以
  error/warn 记录（`fwdstack: error: metrics serve error: ...`、
  `fwdstack: warn: forward engine stopped unexpectedly: ...`）。

### N.3 测试与边界

- `internal/logging/logging_test.go` 固定级别解析/别名/阈值过滤、单行转义、
  nil/Discard 安全与并发写入。
- `internal/contracts/p74_logging_contract_test.go` 固定 `config.Parse` 的
  `log_level` 归一化到 `logging.ParseLevel` 阈值映射及输出前缀/换行转义。
- `cmd/fwdstack/p74_logging_test.go` 固定 debug 诊断记录、默认 info 的 stderr
  为空、`warning` 别名归一化后告警可见、`error` 抑制降级告警但保留
  `trace_degraded=true`、运行期删除 trace 目录后 1 次降级告警且 SIGTERM 退出 0；
  `runtime_contract_test.go` 的降级契约更新为断言单行 warn 与启动行标记。
- `internal/trace/tracekit_test.go` 的 `TestCheckStorageFallsBackOnRuntimeWriteFailure`
  追加断言运行期降级后的 `Close()` 返回 nil 且内存 ring 保留。
- 本轮未新增配置字段、CLI flag、第三方依赖或独立基准（`docs/benchmarks.md`
  §70）；`tuncake`/gVisor、nexus `RemoteTransport`、port_map 统计投影与
  `idle_timeout` 继承语义仍不在本轮范围。

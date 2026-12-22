# 跨模块契约矩阵

> 历史分支：`p11-contract-tests`（基于 `main` `2f353d3`）；P13 增补
> Windows/Android 适配层契约；P14 增补 Android fd 默认值与兼容路径；
> P16 增补 linux/darwin TCP/UDP 转发一致性用例与 0 长度/超大包/并发同源端口
> 边界；P18 增补 ICMP/UDP/TCP 三层 xplat 冒烟断言，并要求每层至少 2 条；
> P21 增补 ICMP/UDP/TCP 跨平台对照矩阵，每协议 ≥2 个 linux/darwin 归一化签名
> 对照用例，并要求两侧签名逐字节一致；P22 增补 IPv6 三层 xplat 契约，覆盖
> ICMPv6/UDPv6/TCPv6 的伪首部校验和与镜像五元组；P30 增补 IPv6 跨平台对照
> 矩阵，把 §3.3 的签名比对扩展到 ICMPv6/UDPv6/TCPv6；P31 增补核心 API 契约，
> 固定当时的 15 个 CLI 端点与 10 个库级端点的退出码、输出流向与配置严格性
> （P48 扩至 19 个 CLI，见 §3.17）；P32 把
> IPv6 对照矩阵扩到 linux/darwin/android 三套 target，并补 UDPv6 零校验和与
> TCPv6 坏校验和拒绝用例；P33 把 IPv6 三条套件的 target 扩到
> linux/darwin/android/windows 四套，补 ICMPv6 packet-too-big 与 UDPv6 坏长度
> 拒绝用例；P35 收口 IPv6 协议矩阵，逐用例标注 Linux/macOS/Windows 验证状态、
> 未原生验证原因，并要求每个 target 的 10 个用例精确齐全；P36 在
> `main@578ca14` 上原样复验三平台矩阵与 40/24/24 条叶子，记录命令、环境与
> 日志路径（§3.10）；P38 在 `e3e4d79` 上补 UDP 长度/填充边界，新增
> `ip-padding-ignored` 对照用例，并补 payload 所有权与 v4-mapped 地址归一化
> 断言（§3.3、§1）；P40 在 `main@9bdd43e` 上复验同一 IPv6 矩阵（40/24/24），
> 并把三平台状态与部署边界落到 `DEPLOYMENT.md` §2.1（§3.11）；P41 在
> `682fde6` 上把扩展头链上限（16 层接受、17 层拒绝）加入四 target 契约，
> 扩展头叶子由 24 增至 28（§3.12）；FS-iter(A) 在 `ec3fb85` 上把扩展头套件
> 扩到 12 个用例/target（AH 长度、混合链、fragment-after-ext、no-next-header、
> 截断 AH），协议矩阵每协议新增一条“扩展头承载”端到端用例，矩阵/扩展头叶子
> 达到 52/48，三层保持 24（§3.13）；P42 在 `9af2af0` 上新增 6 条协议边界与
> 2 条扩展头分片时序用例，协议矩阵 19 个用例/target（76 叶子）、扩展头 14 个
> （56 叶子），三层保持 24（§3.14）；P46 把共享 `xplatTargets` 扩到
> linux/darwin/android/windows 四 target，IPv4 协议矩阵 7 用例/target
> （28 叶子）、IPv4 三层 24 叶子、UDP/TCP 转发与并发契约均在四侧执行并保持
> 签名一致（§3.15）；P47 补齐 CLI 数据面生命周期失败/关闭边界契约，固定
> 路由失败先于开设备、部分启动逆序清理、关闭失败仍退出 1 并刷新 trace 与上下文
> 取消清理（§3.16）；P48 把进程级 API 端点扩到 E16–E19（共 29 个端点），并补
> trace 内存/降级回退与路由字段映射契约（§3.17）；P48 另落地有界 FIFO 出口
> 队列与类型注册表，固定缓冲消费、满队列丢新、关闭排空、批量出队和 kind
> 解析契约（§3.18）；P49 补配置 `queues[]` → FIFO 注册表跨包契约与 FIFO 批量
> 基准，并校正 P48 并行合并产生的重复小节编号（§3.19）；P49 另落地
> `hostpath` 本地地址/监听/已终结 TCP 匹配、`stats` 运行时快照聚合与 `clock`
> 单调等待/定时器契约（§3.20）；P51 固定配置 → `conntrack`/`nat`、配置 →
> TCP 终结/portmap 适配器与 `forward` 总装依赖 → FIFO → `stats` 快照 3 条跨包
> 边界，并补 4 项包级基准（§3.21）；P51 同步落地 `forward.Engine` 总装与 CLI
> UDP 数据面（§3.22）；P52 实现 IPv6 分片重组并接入 `forward.Engine` 入站路径
> （§3.23）；P53 固定配置/路由 → `forward.Engine` 的 IPv6 乱序分片转发与本地
> UDP 交付/回包、IPv4 乱序分片转发与重叠冲突拒绝，以及 `hostpath` +
> `tcpterm/native` 经 `forward.Engine` 的本地 TCP 终结边界，并补 3 项 IPv6
> 分片重组/转发基准（§3.25）；P54 新增 token-bucket 出口整形队列 `shaper`
> （§3.26）：配置 `raw.rate`/`burst` 经注册表构造确定性字节令牌桶，
> `Dequeue` 在令牌不足时返回 nil 并由 `NextDeadline` 给出精确重填时刻，
> `forward.Engine.egressLoop` 按该 deadline 布防注入时钟的 timer，CLI 注册
> `shaper` 并固定挂载/非法参数启动失败边界；P54 另补全本机 TCP 握手→数据→
> 回包→FIN 完整流、未分片 IPv6 本地 ICMPv6/UDPv6 与 `Engine.Send`/`SendUDP`
> 错误边界，以及 CLI IPv6 数据面转发/回声契约，并刷新 3 项包级基准（§3.27）；
> P55 补齐 `shaper` 在 `forward.Engine.Run` 精确 deadline 唤醒/超桶丢弃/关闭
> 排空与 CLI `runDataplane` 真实整形转发延迟契约，并新增 3 项 shaper 包级
> 基准（§3.28，基准数字见 `docs/benchmarks.md` §47）；P55 并行新增 flow-fair
> DRR 出口整形队列 `fair`、IPv4/IPv6 5 元组 `FlowHash` 标注与 CLI 注册挂载
> 契约（§3.29，原文在 `2446d56`，后被 P55-par 合并覆盖，P56 恢复）；P56 补齐
> `fair` 从配置 → 注册表 → `forward.Engine.Run` 虚拟时钟 DRR/deadline/丢弃/
> 关闭排空与 CLI `runDataplane` 真实 DRR 转发契约，并新增 4 项 fair 包级基准
> （§3.30，基准数字见 `docs/benchmarks.md` §48）；P56 并行新增多 band 严格
> 优先级整形队列 `prio`、DSCP/ECN 标注与 CLI 注册/挂载/失败契约（§3.31，
> 原文在 `ff48d67`，后被 P56-par 合并覆盖，P57 恢复）；P57 补齐 `prio` 从
> 配置 → 注册表 → `forward.Engine.Run` 虚拟时钟严格优先级/deadline/丢弃/
> 关闭排空与 CLI `runDataplane` 真实严格优先级转发契约，并新增 4 项 prio
> 包级基准（§3.32，基准数字见 `docs/benchmarks.md` §49，相关报告与入口见 §50）；
> P58 在 P57 的 `prio` 阈值 ECN 基础上，为 flow-fair DRR 队列 `fair` 增加可选的
> 共享总排队包数阈值 `ecn_threshold` 与 DRR 选中 flow 阈值 `flow_ecn_threshold`，
> 成功出队前按阈值把 ECT(0)/ECT(1) 标为 CE 并更新 IPv4 校验和/`ECNMarks`，补齐
> 包级、`forward` 集成、CLI 非法参数与配置→注册表契约（§3.33）。
> 日期：2026-12-20
> 范围：`internal/` 中已经实现的数据面算子之间的输入、输出与错误语义。
> `conntrack`、`nat`、`portmap`、`queue/tuncake` 和 gVisor adapter 仍是 stub
> （P51 已在 §3.21 固定其配置映射与显式 `ErrNotImplemented` 边界）；
> `queue` 类型注册表、`queue/fifo` 与 `queue/shaper`（`shaper`/`fair`/`prio`）已实现并在
> §3.18/§3.26/§3.29/§3.31 固定契约，P53 起由 CLI 按配置自动挂载出口队列（§3.24），
> P54/P55/P56/P57/P58 依次补齐 `shaper`/`fair`/`prio` 的挂载、跨包与 CLI 数据面
> 契约（§3.26–§3.33）；
> `hostpath`/`stats`/`clock` 已实现并在 §3.20 固定契约，P51 起已接入 `forward`
> 数据面循环和 CLI 生命周期。
> 编号说明：P54 两条并行分支曾分别占用 §3.25，合并冲突使 `shaper` 小节丢失
> 且 P53 分片重组小节重复为 §3.24；P55 已恢复 `shaper` 小节并把 P53 分片
> 重组、P54 `shaper`、P54-par、P55 shaper 顺延为 §3.25–§3.28；P55-next 的
> `fair` 小节随后被 P55-par 合并（`04032bb`）覆盖（其矩阵行仍在），P56 依据
> `2446d56` 原文恢复为 §3.29，并把本轮补测与文档校正编号为 §3.30；P56-next
> 的 `prio` 小节随后被 P56-par 合并（`3f041bd`）覆盖（其矩阵行仍在），P57 依据
> `ff48d67` 原文恢复为 §3.31，并把本轮补测与文档校正编号为 §3.32；P58 新增
> `fair` 阈值 ECN 小节编号为 §3.33。

## 1. 边界矩阵

| 边界 | 生产方 | 消费方 | 固定契约 | 测试 |
|---|---|---|---|---|
| IP → ICMP | `ip.Parse` | `icmp.Handler.Handle` | 协议号必须与 IP 版本匹配；分片必须先重组；错误包被消费并返回 sentinel，绝不 panic、不回包 | `TestContractICMPRejectsProtocolFamilyMismatch`、`TestContractICMPFragmentWaitsForReassembly` |
| IP → UDP | `ip.Parse` | `udp.Mux.Deliver` | `Info.L4Off/L4Len` 是唯一的传输层视图；扩展头之后仍能按目的地址和端口精确匹配；校验和语义与 IP 版本一致；UDP 长度字段是数据报边界，IP 尾部填充既不交付也不参与校验和 | `TestContractIPv6ExtensionHeadersReachUDPMux`、`TestXplatProtocolMatrix/UDP/ip-padding-ignored`，以及 `internal/udp` 既有用例 |
| ICMP 跨平台转发 | `ip.Parse` | `icmp.Handler.Handle` | linux（10 B virtio-net headroom）与 darwin/android/windows（无 headroom）下，一个 echo request 必须生成恰好 1 个 echo reply；reply 的类型/代码、ICMP 校验和、IPv4 五元组、id/seq 与 payload 全部固定 | `TestXplatLayeredForwardingContract/ICMP` |
| UDP 跨平台转发 | `udp.Mux` | 本机 endpoint / egress `Tx` | linux（10 B virtio-net headroom）与 darwin/android/windows（无 headroom，Android VpnService fd / Windows Wintun 整包）必须给出同样的交付、源地址和边界行为；0 长度、最大 IPv4 数据报、超长长度字段、短读缓冲截断、并发同源端口均固定 | `TestXplatUDPForwardingContract`、`TestXplatUDPOversizedPackets`、`TestXplatUDPConcurrentSameSourcePort`、`TestXplatUDPConcurrentBindSameSourcePort`、`TestXplatLayeredForwardingContract/UDP` |
| UDP payload 所有权与地址归一化 | `udp.Mux` / `udp.Endpoint` | 调用方 / `udp.Tx` | `Deliver` 与 `WriteTo` 必须复制调用方缓冲区，调用方可在返回后立即复用；v4-mapped IPv6 的 bind、源地址与 egress 目标归一化为 IPv4，且与纯 IPv4 绑定冲突 | `TestContractUDPMuxPayloadOwnership`、`TestDeliverCopiesPayload`、`TestWriteToCopiesPayload`、`TestBindUnmapsIPv4Mapped` |
| TCP 跨平台转发 | `tcpterm/native` | 对端 `tcpterm/native` | 四个目标下相同流语义：0 长度写不产生段、恰好 MSS / MSS+1 分段一致、远大于 MSS 的流可完整传输；并发同源端口的多条流互不串扰，重复五元组被拒绝 | `TestXplatTCPForwardingContract`、`TestXplatTCPConcurrentSameSourcePort`、`TestXplatLayeredForwardingContract/TCP` |
| 跨平台三层冒烟 | `xplatTargets` | ICMP → UDP → TCP 数据面 | linux/darwin/android/windows 每 target 覆盖 ICMP、UDP、TCP 各 2 条独立叶子断言（共 24 叶子）；`smoke-xplat.sh` 解析 `-v` 输出，任一 target 任一层通过数少于 2 即失败 | `TestXplatLayeredForwardingContract`、`scripts/smoke-xplat.sh` |
| 跨平台协议对照 | `xplatTargets` | ICMP → UDP → TCP 数据面 | 每个协议 ≥2 个对照用例（ICMP 2 + UDP 3 + TCP 2 = 7 用例）；每个用例在 linux/darwin/android/windows 下各跑一次并生成归一化签名，四侧签名必须完全一致（28 叶子） | `TestXplatProtocolMatrix` |
| IPv6 跨平台转发 | `xplatIPv6Targets` | ICMPv6 / UDPv6 / TCPv6 数据面 | linux（10 B headroom）与 darwin/android/windows（无 headroom）下，ICMPv6 echo reply、UDPv6 本地交付/egress 归属、TCPv6 握手/流回环各至少 2 条断言；IPv6 伪首部校验和必须有效 | `TestXplatIPv6LayeredForwardingContract`、`scripts/smoke-xplat.sh` |
| IPv6 跨平台协议对照 | `xplatIPv6Targets` | ICMPv6 → UDPv6 → TCPv6 数据面 | ICMPv6/UDPv6/TCPv6 共 10 个对照用例；每个用例在 linux/darwin/android/windows 下各跑一次并生成归一化签名，四侧签名必须完全一致 | `TestXplatIPv6ProtocolMatrix` |
| IPv6 校验和边界 | `udp.Mux` / `tcpterm/native` | IPv6 传输层校验和 | IPv6 禁止 UDP 零校验和（与 IPv4 不同）；UDPv6 零校验和与 TCPv6 坏校验和都必须返回 sentinel、不产生 egress/reply，且在四个 target 下签名一致 | `TestXplatIPv6ProtocolMatrix/UDPv6/zero-checksum-rejected`、`TestXplatIPv6ProtocolMatrix/TCPv6/bad-checksum-rejected` |
| IPv6 结构与 ICMPv6 错误边界 | `udp.Mux` / `icmp.Handler` | IPv6 长度字段与 Packet Too Big | UDP 长度字段大于 IPv6 载荷时返回 `udp.ErrMalformed` 且无 egress；ICMPv6 Packet Too Big 的 MTU 钳制到 1280、错误元组镜像并引用原包，四 target 签名一致 | `TestXplatIPv6ProtocolMatrix/UDPv6/bad-length-rejected`、`TestXplatIPv6ProtocolMatrix/ICMPv6/packet-too-big` |
| IPv4 重组 → UDP | `ip.Reassembler` | `udp.Mux.Deliver` | 乱序分片完成后得到非分片、校验和有效的完整包；调用 `Deliver` 不转移 buffer 所有权 | `TestContractIPv4ReassemblyFeedsUDPMux` |
| IPv4 重组 → TCP | `ip.Reassembler` | `tcpterm/native.Inject` | 重组后的 SYN 必须能被 native 引擎接受；SYN-ACK 是校验和有效的 IPv4/TCP 包，五元组与监听地址一致 | `TestContractReassembledTCPHandshakeReachesNativeEngine` |
| IPv6 重组 → 转发/本地路径 | `ip.Reassembler` | `forward.Engine` | 乱序 IPv6 分片重组后去除 Fragment 头、恢复载荷长度、保留不可分片扩展头链并保持 L4 校验和；原子分片还原为未分片包；非分片包透传；重叠冲突、非 8 字节对齐、超限与超时按契约拒绝/计数；配置/路由 → `Engine.Ingest` 的未完成分片只缓冲且返回 `VerdictDrop`、无 egress、无 malformed drop，完成后按路由转发（hop limit-1、UDPv6 校验和/payload 保持）或交付本机 UDP endpoint 并经 `Engine.SendUDP` 回包 | `TestReassembleIPv6OutOfOrder`、`TestReassembleIPv6WithUnfragmentableExtension`、`TestReassembleIPv6WithFragmentableExtension`、`TestReassembleIPv6AtomicFragmentAndPassThrough`、`TestReassemblerIPv6RejectsMalformedAndOverlap`、`TestIngestReassemblesIPv6FragmentsAndForwards`、`TestContractIPv6FragmentIngressForwardAndLocalDelivery` |
| IPv4 重组 → 转发与畸形拒绝 | `ip.Reassembler` | `forward.Engine` | 三片乱序 IPv4 分片未完成时只缓冲不计 drop，补齐后转发（TTL-1、IPv4 首部/UDP 校验和有效、payload 保持）并累计全局/接口包字节；冲突重叠片返回 `VerdictDrop` 且只记 1 次 malformed drop、无新 egress；后续有效包仍可转发 | `TestContractIPv4FragmentForwardAndMalformedDrop` |
| buffer 池 → 重组器 | `pkt.Pool` | `ip.Reassembler` | 输入分片由重组器消费并归还；完成包是新所有权的池对象，调用方使用后归还；`Outstanding()` 可检测泄漏 | `TestContractIPv4ReassemblyFeedsUDPMux`、`TestContractICMPFragmentWaitsForReassembly` |
| 链路 → TCP | `tunio.Device` | `tcpterm/native` | 对端消失时 `Read` 返回 `io.EOF`，`Write` 返回错误；非法批次返回 `errBadBuffer` | 既有 `internal/tunio` 契约测试 |
| 配置 → 路由 | `config.Parse` | `route.Table` | 校验通过的每条路由都必须可安装；最长前缀、直连路由、网关可达性语义一致；地址族不匹配两层都拒绝 | `TestContractConfigRoutesFeedRouteTable`、`TestContractConfigGatewayReachabilityIsRuntime`、`TestContractConfigAndRouteAgreeOnFamilyMismatch` |
| 出口队列 → 出口 owner/writer | `queue.Registry` / `fifo.FIFO` | `forward`（可经 `Interface.Queue` 挂载）、库级调用方 | FIFO 保序、满队列丢新并归还池；`Close` 排空归还全部缓冲且幂等；关闭后 `Enqueue` 返回 `ResultClosed` 并消费包；`DequeueBatch` 保持顺序；注册表规范化 kind 并拒绝 nil/空/重复/未知 kind | `TestRegistryRegisterAndNew`、`TestRegistryRejectsInvalidRegistrations`、`TestRegistryNewErrors`、`TestFIFOOrderAndStats`、`TestFIFOFullDropsNewestAndRecycles`、`TestFIFOCloseDrainsAndRejects`、`TestFIFODequeueBatch`、`TestFIFORegisterFactory` |
| CLI 配置 → 出口队列 → 接口挂载 | `config.Parse` `queues[]`/`ifaces[].queue` | `cmd/fwdstack` `runDataplane` → `forward.Interface.Queue` | 启动时按 `queues[]`（对该接口权威）与 `ifaces[].queue`（无 `queues[]` 条目时回退）为每个接口至多构造一个配置队列（`fifo`/`shaper`/`fair`/`prio`）；默认 limit 10240、显式 limit 成为硬上限并共享 `pkt.Pool`；`shaper`/`fair`/`prio` 的非法/缺失 `raw.rate` 与调度/ECN 阈值参数在打开设备前失败；成功挂载写 `queue.attach(iface,ifindex,kind,limit)` 且启动行含 `queues=N`；配置有效但运行时未知的 kind（如 `tuncake`）在打开设备前以 `exit 1`/`stage=queue` 失败并刷新 `trace.stop`；关闭与部分启动失败回收全部队列缓冲 | `TestRunDataplaneMountsConfiguredQueues`、`TestRunDataplaneQueueFailureBeforeDeviceOpen`、`TestRunDataplaneUDPBusinessPathPersistsTrace`、`TestRunDataplaneMountsShaperQueue`、`TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen`、`TestRunDataplaneMountsFairQueue`、`TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen`、`TestRunDataplaneMountsPrioQueue`、`TestRunDataplanePrioInvalidRawFailsBeforeDeviceOpen` |
| 配置 → prio 严格优先级整形与阈值 ECN 标记 | `config.Parse` `queues[]` / `queue.Config.Raw` | `queue.Registry` / `shaper.Prio` / `forward.Engine` | `prio` 的 `raw.rate` 必填、`burst` 可选，`bands` 1..8、`dscp` 0..63→band、`default_band` 0..`bands-1`，新增可选 `ecn_threshold` 为整数 0..`limit`（默认 0 关闭），未知/重复键与非法值返回 `ErrInvalidConfig`；阈值按所有 band 共享总包数在成功出队前判断，命中时 `markECN` 将 ECT(0)/ECT(1) 改写为 CE=3：IPv4 更新 TOS 低 2 位、`Meta.ECN` 并重算首部校验和，IPv6 更新 traffic class ECN 位与 `Meta.ECN`，DSCP 保持；Not-ECT/已 CE/畸形包不改写，实际转换计入 `ECNMarks`；`forward.Ingest`/`Send` 经挂载 `prio` 的转发包保持 TTL 与有效校验和，优先队列/共享桶/deadline 与关闭排空行为不变 | `TestNewPrioConfigValidation`、`TestPrioECNThresholdMarkingIPv4AndIPv6`、`TestForwardPrioQueueMarksECTOnCongestion`、`TestContractConfigQueuesFeedPrioRegistry` |
| 配置 → 出口队列 | `config.Parse` `queues[]` | `queue.Registry` / `fifo` | 配置接受的 FIFO 条目可经 `fifo.Register` 构造 `*fifo.FIFO` 与 `BatchDequeuer`；`iface` 保持配置的 0-based 索引；kind 归一化、默认 limit 10240 与负 limit 拒绝在两层一致；显式 limit 是运行时硬上限；配置接受 `tuncake` 名称但仅注册 fifo 的注册表返回 `ErrUnknownKind`，`tuncake.New` 返回 `ErrNotImplemented` | `TestContractConfigQueuesFeedFIFORegistry`、`TestContractConfigAndQueueAgreeOnBoundaries` |
| 配置 → fair 流公平整形队列 | `config.Parse` `queues[]` / `queue.Config.Raw` | `queue.Registry` / `shaper.Fair`、`forward.Engine` FlowHash | `fair` 是配置层可接受 kind；`raw.rate` 必填（同 `shaper` 速率语法），`raw.burst` 可选默认 65536，`raw.flows` 为 1..4096（默认 256）、`raw.quantum` 为 1..65535（默认 1500）、`raw.flow_limit` 为 0..`limit`（默认 0，仅受总 limit），可选 `raw.ecn_threshold`/`raw.flow_ecn_threshold` 为整数 0..`limit`（默认 0 关闭），未知/重复键与非法值返回 `ErrInvalidConfig`；注册表构造 `*shaper.Fair` 与 `BatchDequeuer`；`forward.Ingest`/`Send` 以无分配 FNV-1a 按 IPv4/IPv6 5 元组（TCP/UDP 端口、ICMP/ICMPv6 type/code/id）标注非零 `FlowHash`；per-flow FIFO 按 DRR quantum 轮转并共享 token bucket，满队列/超桶/flow 超限/flow 表满分别记 `queue_full`/`exceeds_burst`/`flow_full`/`flow_table_full`；令牌不足时 `Dequeue` 返回 nil 且保留 DRR 状态、`NextDeadline` 给出精确重填时间，`Close` 排空全部 flow 并归还池；P58 阈值 ECN 标记仅在成功出队前发生且不改变 DRR/桶/丢弃行为（见下一条） | `TestContractConfigQueuesFeedFairRegistry`、`TestFairDRRRoundRobinAndBatch`、`TestFairDropsOversizedFullAndNil`、`TestFairFlowLimitAndFlowTableDrops`、`TestFlowHashStablePerFiveTuple`、`TestIngestAnnotatesFlowHashForFairQueue`、`TestRunEgressLoopHonorsFairDeadline`、`TestContractFairForwardRunDRRDeadlineDropsAndClose`、`TestContractDataplaneFairDRRRoundRobin` |
| 配置 → fair 阈值 ECN 标记 | `config.Parse` `queue.Config.Raw` / `shaper.Fair` | `shaper.Fair` / `forward.Engine` / `stats.Collector` | `ecn_threshold`（共享总排队包数阈值）与 `flow_ecn_threshold`（DRR 选中 flow 的排队包数阈值）均为整数 0..`limit`（默认 0 关闭）；`Dequeue` 在共享令牌足够、即将返回选中 flow 队头前判断总包数 ≥ `ecn_threshold` 或选中 flow 包数 ≥ `flow_ecn_threshold`（任一阈值 > 0 且计数含将出队包），命中时经共享 `markECN` 将 ECT(0)=2/ECT(1)=1 改为 CE=3：IPv4 更新 TOS 低 2 位、`Meta.ECN` 并重算首部校验和（DSCP 保持），IPv6 更新 traffic class ECN 位与 `Meta.ECN`；Not-ECT/已 CE/畸形包不改写；仅实际转换使 `Fair.Stats().ECNMarks` 与转发队列快照 `ECNMarks` 加一；令牌不足返回 nil 或默认阈值 0 时既不标记也不计数；不改变 DRR 顺序、共享桶、`NextDeadline`、丢弃原因或 `Close` 排空 | `TestNewFairConfigValidation`、`TestFairECNThresholdMarkingIPv4AndIPv6`、`TestFairFlowECNThresholdBlockedAndMalformed`、`TestForwardFairQueueMarksECTOnCongestion` |
| CLI 配置 → fair 队列挂载与真实 DRR 转发 | `config.Parse` `queues[]` | `cmd/fwdstack` `runDataplane` → `forward.Interface.Queue` | CLI 注册 `fair` 工厂，解析 `rate`/`burst`/`flows`/`quantum`/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`，挂载后写 `queue.attach(iface,ifindex,kind=fair,limit=...)` 并计入 `queues=N`；非法 `fair` 参数（缺 rate、坏 rate、flows=0、阈值负值/超 limit/非整数等）在打开设备前以 `exit 1`/`stage=queue` 失败、无 `iface.open`/`queue.attach` 且刷新 `trace.stop`；真实 800 bits/s/35 B 桶下 tun0 首包立即从 tun1 写出，随后 FlowHash A 两包与 B 一包按 DRR 以 A2/B1/A3 顺序转发（非 FIFO A2/A3/B1），首延迟包至少等待 180 ms（理论 270 ms），TTL=63、IPv4/UDP 校验和与 payload 保持、tun0 无写，SIGTERM 退出 0 且 stderr 空、设备关闭 | `TestRunDataplaneMountsFairQueue`、`TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen`、`TestContractDataplaneFairDRRRoundRobin` |
| 配置 → prio 多 band 严格优先级整形队列 | `config.Parse` `queues[]` / `queue.Config.Raw` | `queue.Registry` / `shaper.Prio`、`forward.Engine` DSCP/ECN | `prio` 是配置层可接受 kind；`raw.rate` 必填（同 `shaper` 速率语法），`raw.burst` 可选默认 65536，`raw.bands` 为 1..8（默认 4）、`raw.dscp` 为逗号分隔 `dscp=band`（DSCP 0..63、band 0..`bands-1`、重复 DSCP 非法）、`raw.default_band` 为 0..`bands-1`（默认 `bands-1`），未知/重复键与非法值返回 `ErrInvalidConfig`；注册表构造 `*shaper.Prio` 与 `BatchDequeuer`；`forward.Ingest`（重组后）/`Send` 从 IP 首部标注 `Meta.DSCP`/`Meta.ECN`；band 0 严格优先于低 band、同 band FIFO、所有 band 共享总 limit 与同一个 token bucket，令牌不足时低 band 不得绕过且 `NextDeadline` 给出精确重填时间；丢弃记 `queue_full`/`exceeds_burst`/`nil_buffer`/`closed`，`Close` 排空全部 band 并归还池；配置/注册表构造的队列经 `forward.Engine.Run` 在虚拟时钟下按精确 deadline 唤醒并按严格优先级写出 | `TestContractConfigQueuesFeedPrioRegistry`、`TestNewPrioConfigValidation`、`TestPrioStrictPriorityAndBatch`、`TestPrioSharedBucketDeadline`、`TestPrioDropsFullOversizedNilAndClosed`、`TestPrioCloseDrainsAllBands`、`TestPrioBandCompactionKeepsFIFO`、`TestIngestAndSendAnnotateTrafficClassForPrioQueue`、`TestContractPrioForwardRunStrictPriorityDeadlineDropsAndClose` |
| CLI 配置 → prio 队列挂载与真实严格优先级转发 | `config.Parse` `queues[]` | `cmd/fwdstack` `runDataplane` → `forward.Interface.Queue` | CLI 注册 `prio` 工厂，解析 `rate`/`burst`/`bands`/`dscp`/`default_band`，挂载后写 `queue.attach(iface,ifindex,kind=prio,limit=...)` 并计入 `queues=N`；缺失/非法 rate、越界 bands 或非法 dscp 在打开设备前以 `exit 1`/`stage=queue` 失败、无 `iface.open`/`queue.attach` 且刷新 `trace.stop`；真实 800 bits/s/35 B 桶下 tun0 首包立即从 tun1 写出，随后低/高/高入队按严格优先级以 高/高/低 顺序转发（非 FIFO 低/高/高），首延迟包至少等待 180 ms（理论 270 ms），TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持、tun0 无写，SIGTERM 退出 0 且 stderr 空、设备关闭 | `TestRunDataplaneMountsPrioQueue`、`TestRunDataplanePrioInvalidRawFailsBeforeDeviceOpen`、`TestContractDataplanePrioStrictPriorityForward` |
| 配置 → shaper 整形队列 | `config.Parse` `queues[]` / `queue.Config.Raw` | `queue.Registry` / `shaper` | `shaper` 是配置层可接受 kind；`raw.rate` 必填且解析为 bits/s（十进制后缀，上限 1 Tbit/s），`raw.burst` 可选并解析为字节（默认 65536，二进制后缀，上限 1 GiB），未知/重复键与非法值返回 `ErrInvalidConfig`；注册表构造 `*shaper.Shaper` 与 `BatchDequeuer`；满队列丢新记 `queue_full`，超桶深丢包记 `exceeds_burst`；令牌不足时 `Dequeue` 返回 nil 且 `NextDeadline` 给出精确重填时间，`Close` 排空并归还池 | `TestContractConfigQueuesFeedShaperRegistry`、`TestShaperRateLimitAndDeadline`、`TestShaperDropsOversizedFullAndNil` |
| 配置 → shaper → `forward.Engine.Run` 出口定时唤醒 | `config.Parse` `queues[]` / `queue.Registry` | `forward.Engine.Run` 出口 owner / `stats.Collector` | 双接口双路由 + `clock.VirtualClock`；`rate=800`/`burst=35b` 下首个 31 B UDP 包同步立即写出，第二包在同时间戳入队并保持 backlog，直到 egress owner 按 `NextDeadline` 布防的虚拟定时器到达精确 270 ms 才写出；269,999,999 ns 不写、270,000,000 ns 写出，TTL=63 且 IPv4/UDP 校验和与 payload 保持；36 B 超桶包消耗并记 `exceeds_burst`，快照聚合包/字节/drop/backlog/Reason；取消 `Run` + `Close` 后关闭 blocked 队列，最终 3 包/93 B/1 drop/0 backlog 且 `pool.Outstanding()==0` | `TestContractShaperForwardRunDeadlineDropsAndClose`、`TestRunEgressLoopHonorsShaperDeadline` |
| CLI 配置 → shaper → 真实整形转发数据面 | `config.Parse` `queues[]` | `cmd/fwdstack` `runDataplane` → `forward.Engine` 出口 owner | `queues[]` 在 tun1 挂载 `kind=shaper`、`limit=8`、`rate=800`/`burst=35b`，trace 记 `queue.attach(iface=tun1,ifindex=1,kind=shaper,limit=8)` 且启动行含 `queues=1`；tun0 注入首个 31 B IPv4/UDP 立刻从 tun1 写出，第二包被真实 800 bits/s 令牌桶延迟至少 180 ms（理论 270 ms，留调度余量）后写出；两包 TTL=63、IPv4/UDP 校验和与 payload 保持，tun0 无写；SIGTERM 正常退出 0、stderr 空且两设备关闭 | `TestContractDataplaneShaperDelaysSecondForwardedUDP`、`TestRunDataplaneMountsShaperQueue`、`TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen` |
| 配置 → conntrack/NAT（stub 边界） | `config.Parse` | `conntrack.New` / `nat.New` | 归一化后的 `NAT.Mode`/DNAT proto 映射到 `nat.Config` 的映射模式与协议号；conntrack 超时/桶/开关与 SNAT/DNAT 规则、接口索引、地址与端口逐字段映射；`Tuple.Reverse` 交换源目的地址与端口并保留协议/Zone，`Tuple.IsZero` 区分零值；NAT `Stats` 为零快照；`Table.Create` 与 `nat.RewriteForward`/`RewriteReply` 返回 `ErrNotImplemented`，其余 `Table`/`TCPTracker` 未实现方法 panic `ErrNotImplemented` | `TestContractConfigConntrackNATStayExplicitStubs` |
| 配置 → TCP 终结/portmap（stub 边界） | `config.Parse` / `config.Default().TCP` | `tcpterm/native.New` / `gvisor.New` / `portmap.NewManager` | `config.Default().TCP` 与 `native.DefaultConfig` 共享 maxConns/recv/send/idle/shutdown 默认值；归一化 congestion 映射到 `gvisor.Config`；配置派生的 native 引擎可构造、空 `Stats` 为零、未注册 tuple `Match=false` 且可关闭；`gvisor.New` 返回 `ErrNotImplemented`；`port_map` 的 L/R 方向、proto、bind 与可选字段映射为 `portmap.Spec`；`portmap.Manager.Apply`/`Close` 返回 `ErrNotImplemented`，`Status` panic | `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` |
| forward 总装依赖 + 配置 queues → FIFO → 快照 | `config.Parse` / `forward.New` | `queue.Registry` / `stats.Collector` | 配置 `queues[]` 的显式 limit 与 `config.DefaultQueueLimit` 经 FIFO 注册表构造队列；超过 limit 丢新包并记 `queue_full`；`Collector.Snapshot` 聚合 accepted/bytes/drops/backlog 且 `Reason` 深拷贝，出队后 backlog 同步下降；`forward.New` 接受 clock/pool/NAT/routes/hostpath/icmp/udp/tcpterm/queues/stats 依赖并返回真实引擎；`Run`/`AddInterface`/`RemoveInterface`/`Close` 可用（无效接口返回 `ErrInvalidInterface`），`Ingest(nil)` 返回 `VerdictDrop`，`Snapshot` 返回队列快照 | `TestContractForwardAssemblyAndQueueStatsBoundary` |
| 本机地址/TCP 终结判定 | `hostpath.New` | `forward`/调用方 | 目的地址命中本地前缀、精确 listener 或已登记连接（双向）时 `MatchTCP` 为真；v4-mapped 地址归一化为 IPv4；重叠前缀可独立移除；非 TCP/无效端口/无效前缀不命中且不 panic；并发读写安全 | `TestLocalPrefixMatchesTCP`、`TestMappedAddressesNormalize`、`TestListenerAndConnectionMatching`、`TestConcurrentAccess` |
| hostpath + native → forward 本地 TCP 终结 | `hostpath.Table` / `tcpterm/native.Engine` | `forward.Engine` / native sink | 目的地址非本机的 TCP SYN 经路由转发（TTL-1、IPv4/TCP 校验和有效、SYN 保持），不触发 native sink；命中本机前缀的 SYN 在路由前被拦截并返回 `VerdictTerminated`，native sink 产出恰好 1 个校验和有效、ack=seq+1 的 SYN-ACK；坏 TCP 校验和的本地 SYN 由 native 拒绝并转为 1 次 forward drop、无设备写、无新 sink 包；完整本地流经 `forward.Engine` 完成握手、双向数据（服务端回包经 sink 重新进入 `Engine.Send` 路由写出）与客户端 FIN→服务端 EOF→服务端 FIN，全部包校验和有效、零 forward drop、池缓冲平衡 | `TestContractLocalTCPTerminationGateAndErrors`、`TestContractLocalTCPFullFlowThroughForward` |
| IPv6 本地处理与本地包错误边界 | `icmp.Handler` / `udp.Mux` / `forward.Engine.Send` / `SendUDP` | `forward.Engine` / 运维调用方 | 配置的 IPv6 接口对本地 ICMPv6 echo 回 type=129 且伪首部校验和有效、对本地 UDPv6 交付并回包、对未分片 UDPv6 转发 hop limit-1；`SendUDP` 拒绝地址族混用、零端口、超长 payload 与无路由（`ErrNoRoute`），`Send` 拒绝截断/畸形包并归还池缓冲，错误后 `pool.Outstanding()==0` | `TestContractIPv6LocalHandlersAndSendBoundaries` |
| CLI IPv6 数据面 → 本机/转发 | `config.Parse` | `cmd/fwdstack` `runDataplane` → `forward.Engine` | 配置解析 IPv6 接口地址与路由后，CLI 数据面同时支持本地 UDPv6 echo（`Engine.SendUDP`）、本地 ICMPv6 echo 回包（type=129）与 tun0→tun1 的 UDPv6 转发（hop limit-1、校验和/payload 保持、入口不写回），关闭时逆序关设备且 stderr 为空 | `TestContractDataplaneIPv6ForwardAndLocalEcho` |
| 子系统计数 → 快照 | `stats.Collector` / 子系统 `Stats()` | CLI/daemon/`forward` | 零值与并发安全；Global/Iface 计数累加；queue/conntrack/NAT/tcpterm 聚合最新快照；`Ifaces`/`Queues` 与 `Reason` 深拷贝不泄漏内部状态；typed nil 清除来源；uptime 单调且负向时钟钳制为 0 | `TestCollectorZeroValue`、`TestCollectorCountersSourcesAndCopies`、`TestCollectorFIFOIntegration`、`TestCollectorConcurrent` |
| 定时器/等待 → 时钟 | `clock.SystemClock` / `clock.VirtualClock` | `forward`/测试 | 过去截止时间立即返回；`WaitUntil` 在截止或 ctx 取消时返回；`SystemClock` 基于单调时长且不受墙钟影响；`VirtualClock.Advance` 仅前进正值并按截止时间/登记顺序触发定时器；`Stop`/`Reset` 幂等且重置丢弃旧截止；零值可用且并发安全 | `TestSystemClockWaitUntilDeadlineAndPast`、`TestSystemClockTimerLifecycle`、`TestVirtualClockAdvanceAndTimers`、`TestVirtualClockResetAndStop`、`TestVirtualClockWaitUntil`、`TestVirtualClockConcurrentAdvanceAndTimers` |
| 故障 → 告警 → trace | `resilience.Controller` | `alert.Deduper` → `alert.TracePublisher` → `trace.Tracer` | 一次状态迁移只产生一个事件；raised 是 error 级、cleared 是 info 级；去重窗口不得吞掉恢复告警 | `TestContractFaultRecoveryReachesTrace`、`TestContractAlertDeduperKeepsTransitionsDistinct` |
| CLI / 配置库 → 调用方 | `cmd/fwdstack`、`config.Load/Parse/Write`、`platform.Current` | 运维脚本、systemd、仓库内调用方 | 29 个端点（E01–E19、L01–L10）的退出码、stdout/stderr 归属与稳定子串固定；`-run-for` 范围与模式组合、`-print-config` 缺参均为退出码 2；配置严格拒绝未知字段/多文档/超 4 MiB；`-print-config` 可回读 | `TestCoreAPIEndpointContract`、`TestCoreAPIConfigLibraryContract`、`TestCoreAPIPlatformContract` |
| CLI 数据面生命周期 → 运维/冒烟 | `cmd/fwdstack` `runDataplane` | 运维脚本、systemd、release smoke | 路由错误在打开设备前退出 1 并记录 `stage=route`；第 N 个接口打开失败时按逆序关闭已打开接口；关闭失败仍继续关闭全部接口、stderr 报错并退出 1，但保留 stop 行与 `trace.stop`；上下文取消以 `context_done` 退出并关闭设备 | `TestContractDataplaneRouteFailureBeforeDeviceOpen`、`TestContractDataplaneMultiInterfaceReverseCloseOrder`、`TestContractDataplanePartialStartupFailureClosesOpenedInReverse`、`TestContractDataplaneCloseFailureStillStopsAndExitsOne`、`TestContractDataplaneContextCancellationClosesDevice` |
| CLI trace 配置 → 运维/排障 | `config.Trace/TracePath` → `trace.New` / `tracekit query` | 运维脚本、release smoke、tracekit query | `trace_path: "-"` 时内存模式不写任何文件、退出 0 且 stdout 报 `trace=-`；trace 探针失败时降级继续启动（退出 0、stderr 空、不留文件）；`trace: true` 时 `route.add` 记录 `iface` 名称解析后的 `ifindex`、`metric` 与可选 `gateway` | `TestContractDataplaneTraceMemoryOnly`、`TestContractDataplaneTraceDegradedFallback`、`TestContractDataplaneRouteFieldMapping` |
| 故障 → 告警 | `resilience.Controller` | `alert.Publisher` | 每个故障迁移只发一次告警和 hook；恢复发送 Info；重复 raise 幂等 | 既有 `internal/resilience`、`internal/alert` 用例 |
| trace 落盘失败 → 告警 | `trace.Tracer` | `resilience.Controller` + `alert` | 探针或运行时写失败降级为内存 ring，并在降级时调用一次 `OnStorageError` | 既有 `internal/trace`、`internal/chaos` 用例 |
| 配置 → CLI | `config.Load/Parse` | `cmd/fwdstack` | 聚合校验错误稳定；退出码 0/1/2 固定；`-print-config` 回灌可再次通过校验 | 既有 `internal/config/contract_test.go`、`cmd/fwdstack/cli_contract_test.go` |
| Wintun 包 → tunio | `wintun.Adapter` | `tundev.PacketDevice` | 每次读写恰好一个完整 IP 包；包长上限 65535 B；ring 容量、MTU 和适配器名称在加载 DLL 前校验 | `TestContractWintunPacketAndRingBoundaries` |
| Windows 配置 → Wintun | `tunio.Open` | `wintun.Open` | `MultiQueue`/`VnetHdr`/负 MTU/低于 Wintun 下限的 MTU/过长名称返回错误；`FromFD` 明确不支持 | `TestContractWindowsRejectsUnsupportedOptionsBeforeDLLLoad`、`TestContractWindowsFromFDIsExplicitlyUnsupported` |
| VpnService fd → Device | Android `VpnService.establish` | `tunio.VpnDevice` / `tundev.PacketDevice` | 校验失败不接管 fd；`ReplaceFD` 保持 Device、名称、MTU 和事件通道并关闭旧 fd；空名称/零 MTU 回退到 `vpnfd<fd>`/1500；兼容 `FromFD` 走同一 `VpnDevice`；非法 `ReplaceFD` 不接管当前 fd；超长包返回 `io.ErrShortBuffer` 且不破坏后续读取 | `TestContractAndroidValidationDoesNotConsumeFD`、`TestContractAndroidFromVpnServiceReplaceKeepsDevice`、`TestContractAndroidFromFDFallbackUsesVpnDevice`、`TestContractAndroidVpnFDReplaceThroughSharedWrapper`、`TestContractAndroidVpnFDDefaultsAndRejectedReplaceKeepCurrent`、`TestContractAndroidVpnFDOversizedPacketIsRejectedWithoutLosingSync` |

## 2. 本轮发现与修复

| ID | 严重度 | 问题 | 修复 |
|---|---|---|---|
| C1 | 高 | IPv6 包携带协议号 1（ICMPv4）或 IPv4 包携带协议号 58（ICMPv6）时，`icmp.Handler` 按协议号选择回复构造器，随后对错误地址族调用 `netip.Addr.As4/As16`，数据面直接 panic。 | `Handle` 先校验 IP 版本与 ICMP 协议号匹配；不匹配返回 `ErrMalformed`。`SendError` 也拒绝地址族与 `Info.Version` 不一致的调用方输入。 |
| C2 | 中 | `icmp.Handler` 不检查 `Info.IsFrag`。第一个 IPv4 分片会以 `ErrChecksum` 被“已处理”并吞掉，转发层失去重组机会。 | `Handle` 对分片返回 `(false, nil)`，与 `udp.Mux.Deliver` 一致；重组完成后才应答。 |
| C3 | 中 | `alert.Deduper` 只用 `Fingerprint` 做键，而 `resilience` 的 raised/cleared 共享同一 fingerprint。30s 窗口内的恢复告警被静默丢弃，值班侧只看到永久 critical，与 `CHAOS.md` 的恢复契约冲突。 | 去重键改为 `(Fingerprint, Name)`：同一事件去抖，状态迁移照常送达。`internal/alert` 与跨包测试都加了回归断言。 |

## 3. 运行方式

```sh
# 只跑跨模块契约
go test ./internal/contracts -count=1

# P16 linux/darwin TCP/UDP 转发一致性用例（含 0 长度/超大包/并发同源端口）
go test ./internal/contracts -run Xplat -count=1
go test -race ./internal/contracts -run Xplat -count=1
# darwin 原生执行由 macos-latest CI job 覆盖；本地交叉只编译测试二进制：
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go test -exec=true -count=1 ./internal/contracts

# P18 ICMP/UDP/TCP 三层 xplat 冒烟（每层至少 2 条断言）
go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v
./scripts/smoke-xplat.sh   # 内部执行同一用例并检查每层通过数 >= 2

# P21 ICMP/UDP/TCP 跨平台对照矩阵（每协议 >= 2 用例，linux/darwin 签名一致）
go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v

# P22 IPv6 三层 xplat 冒烟（ICMPv6/UDPv6/TCPv6 每层至少 2 条断言）
go test ./internal/contracts -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v
./scripts/smoke-xplat.sh   # 同时检查 IPv4 与 IPv6 每层通过数 >= 2

# P30/P32/P33 IPv6 跨平台对照矩阵（10 用例 × 四 target = 40 叶子）
go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
./scripts/smoke-xplat.sh   # 检查四 target 每协议 >= 2 叶子及四个边界用例

# 核心 API 契约（19 个 CLI + 10 个库级端点，逐 ID 输出 PASS）
go test ./cmd/fwdstack -run '^TestCoreAPI' -count=1 -v
go test ./cmd/fwdstack -run '^TestCoreAPIEndpointsAreConcurrencySafe$' -race -count=1

# P13 跨平台适配层契约
go test ./internal/wintun -run TestContract -count=1
go test ./internal/tunio/tundev -run TestContractAndroid -count=1
go test ./internal/tunio -run TestContractWindows -count=1 # Windows 原生执行
./scripts/cross-check.sh

# 提交前完整验证
gofmt -l .
go build ./...
go vet ./...
go test ./...
go test -race ./internal/contracts ./internal/icmp ./internal/ip ./internal/udp -count=1
```

### 3.1 P16 跨平台用例的组织方式

`internal/contracts/xplat_forward_test.go` 把“平台差异”收敛成显式的
`xplatTarget`：linux 带 10 B virtio-net headroom，darwin/android/windows 无
headroom（P46 起四 target；Android VpnService fd 与 Windows Wintun 都是整包
语义）。每个用例在四套 target 下各跑一遍，断言相同的交付、分段和错误语义，
因此数据面若意外依赖宿主机 GOOS 或 buffer 偏移会被立即发现。用例不打开真实
TUN，也不要求 root；linux 在主 CI 原生执行，darwin 由 `macos-latest`、windows
由 `windows-latest` runner 原生执行，Android 由 Linux CI 编译测试二进制并在
宿主上以模拟 target 执行。`scripts/cross-check.sh` 在 Linux 上编译
windows/amd64、android/arm64、darwin/arm64 与 darwin/amd64 测试二进制，
防止 build tag 漂移。

### 3.2 P18 三层 xplat 冒烟断言

`TestXplatLayeredForwardingContract` 在 §3.1 的四个 target 下各跑一遍，并把
每层拆成两个独立叶子用例（共 `4 target × 3 layer × 2 = 24` 条）：

| 层 | 叶子断言 | 固定的外部行为 |
|---|---|---|
| ICMP | `echo-reply-emitted` | echo request 恰好产生 1 个 reply，处理器返回 handled/nil |
| ICMP | `echo-reply-fields` | reply 为 echo reply，ICMP/IP 校验和有效，五元组反转，id/seq/payload 保持 |
| UDP | `local-delivery` | `ReadFrom` 返回完整 payload、正确源地址和绑定的本地端口 |
| UDP | `egress-attribution` | `WriteTo` 返回完整长度，egress 记录 payload 与绑定源地址、目标地址 |
| TCP | `handshake` | Dial/Accept 都完成，两端 tuple 正确，`Dialed`/`Accepted` 各 1 且无握手错误 |
| TCP | `stream-roundtrip` | MSS 分段的流完整回环，每段长度在 `(0, MSS]`，总字节数一致 |

`scripts/smoke-xplat.sh` 用 `go test -v` 运行该用例，并解析
`--- PASS: TestXplatLayeredForwardingContract/<target>/<layer>/...`。任一
`linux|darwin|android|windows` 目标下任一层的通过叶子少于 2 条，脚本立即
失败；因此“三层各至少 2 条断言”是发布冒烟的硬条件，而不是文档约定。

### 3.3 P21 ICMP/UDP/TCP 对照矩阵

`TestXplatProtocolMatrix` 把每个协议拆成至少两个独立对照用例（P38 起 UDP
为三个）。用例本身不比较 `reflect.DeepEqual` 的对象，而是返回一个归一化字符串
签名（五元组、类型/代码、id/seq、payload、分段大小、错误 sentinel 等），再断言
linux/darwin/android/windows 四侧签名逐字节一致（`linux == darwin == android ==
windows`）。这样失败信息直接给出差异目标，也不会因为未归一化的内部字段产生
假阳性。

```sh
# 只跑协议对照矩阵（39 个子测试：1 顶层 + 3 协议 + 7 用例 + 28 target 叶子）
go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v
```

| 协议 | 对照用例 | 固定的外部行为 | 归一化签名（示意） |
|---|---|---|---|
| ICMP | `echo-reply` | echo request 恰好产生 1 个 reply；类型/代码、ICMP 校验和、五元组、id/seq、payload 全部固定 | `replies=1 type=0 code=0 src=… dst=… id=0x7a7a seq=9 payload="xplat-icmp"` |
| ICMP | `fragment-reassembly` | 乱序两片重组后交给 handler，恰好回 1 个 reply；重组结果非分片、校验和有效、池对象无泄漏 | `fragments=2 replies=1 type=0 code=0 src=… dst=… id=0x4444 seq=4 payload="0123456789abcdef"` |
| UDP | `datagram-roundtrip` | `ReadFrom` 返回完整 payload、远端源地址和绑定本地地址；`WriteTo` 后 egress 恰好 1 个数据报且五元组正确 | `payload="xplat-matrix-udp" src=198.51.100.10:12345 local=192.0.2.1:5353 egress=1` |
| UDP | `malformed-length-rejected` | UDP 长度字段大于实际 IPv4 负载时，`Deliver` 返回 `handled=true, ErrMalformed`，且不产生任何 egress 包 | `handled=true err=udp: ip: malformed packet egress=0` |
| UDP | `ip-padding-ignored` | IPv4 总长度包含 UDP 数据报之后的填充字节时，只交付 UDP 长度字段声明的 payload；填充不参与校验和，也不进入 egress | `payload="udp-length-is-authoritative" ip-l4=41 padding=6 delivered=27` |
| TCP | `handshake-tuple` | Dial/Accept 完成且两端 tuple 互为镜像；`Dialed`/`Accepted` 各 1，握手错误为 0 | `client=10.0.2.1:40000->10.0.2.2:8080 server=… dialed=1 accepted=1 handshake_err=0` |
| TCP | `mss-segmentation` | MSS=64 下 197 B 流被切成 `[5 64 64 64]`，每段落在 `(0, MSS]`，总字节数守恒 | `segments=[5 64 64 64] bytes=197` |

四个 target 分别是 linux（10 B virtio-net headroom）与 darwin/android/windows
（无 headroom；后两者分别代表 Android VpnService fd 与 Windows Wintun 的整包
语义）。矩阵覆盖“有/无头空间”这一唯一进入数据面的平台差异；若某天数据面开始
依赖宿主机 GOOS、`unix` syscall 或 buffer 偏移，四侧签名会立刻分叉。与 §3.2
的冒烟断言互补：§3.2 保证每层存在 ≥2 条独立断言，本矩阵保证同一条断言在四个
平台目标上得到逐字节相同的结果，`smoke-xplat.sh` 还要求每个 target 精确出现
ICMP 2 + UDP 3 + TCP 2 = 7 条叶子（共 28 条）。

### 3.4 P22 IPv6 三层 xplat 契约

`TestXplatIPv6LayeredForwardingContract` 复用 §3.2 的 target 与 IPv4 TCP
辅助栈，把相同的“有/无 headroom”差异套到 IPv6 上；P32 起同时覆盖 android
（VpnService 整包 fd，无 headroom），P33 起覆盖 windows（Wintun 整包，
无 headroom）。IPv6 的传输层校验和带
伪首部，UDP 校验和为 0 非法（编码为 `0xffff`），ICMPv6 echo 的类型是 128/129
而不是 8/0；这些都不能靠 IPv4 用例覆盖。

| 层 | 叶子断言 | 固定的外部行为 |
|---|---|---|
| ICMPv6 | `echo-reply-emitted` | 一个 type=128 的 echo request 恰好产生 1 个 reply |
| ICMPv6 | `echo-reply-fields` | reply 为 type=129/code=0，五元组镜像、伪首部校验和有效、id/seq 与 payload 固定 |
| UDPv6 | `local-delivery` | 完整 payload、远端源地址与绑定本地地址一致 |
| UDPv6 | `egress-attribution` | `WriteTo` 后恰好 1 个数据报，payload 与五元组正确 |
| TCPv6 | `handshake` | Dial/Accept 完成，两端 IPv6 tuple 互为镜像，握手错误为 0 |
| TCPv6 | `stream-roundtrip` | MSS=64 下 197 B 流分段落在 `(0, MSS]`，总字节数守恒且内容一致 |

四个 target × 3 层 × 2 条 = 24 条叶子。`scripts/smoke-xplat.sh` 与 IPv4 层一样
解析 `-v` 输出，任一 target 任一层的通过数少于 2 即失败。

### 3.5 P30/P32/P33 IPv6 跨平台对照矩阵

§3.3 只覆盖 IPv4。IPv6 的传输层校验和带伪首部、UDP 校验和 0 非法、ICMPv6
echo 使用 128/129，因此需要同一套“每协议 ≥2 用例、四平台签名逐字节一致”的
对照矩阵。`TestXplatIPv6ProtocolMatrix` 复用 §3.2 的 target 与 §3.4 的 IPv6
辅助栈，把归一化签名比较扩展到 ICMPv6/UDPv6/TCPv6；P32 又加入独立的 android
target 与两个校验和边界用例；P33 再加入 windows target、ICMPv6 Packet Too Big
与 UDPv6 坏长度拒绝。

```sh
# 只跑 IPv6 协议对照矩阵（54 个子测试：1 顶层 + 3 协议 + 10 用例 + 40 target 叶子）
go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
```

| 协议 | 对照用例 | 固定的外部行为 | 归一化签名（示意） |
|---|---|---|---|
| ICMPv6 | `echo-reply` | type=128 echo request 恰好产生 1 个 type=129 reply；五元组镜像、伪首部校验和有效、id/seq 与 payload 固定 | `replies=1 type=129 code=0 src=2001:db8::1 dst=2001:db8::10 id=0x6a6a seq=7 payload="xplat-icmp6"` |
| ICMPv6 | `checksum-rejected` | 损坏 ICMPv6 校验和后 `Handle` 返回 `handled=true, ErrChecksum`，且不产生 reply | `handled=true err=icmp: bad checksum replies=0` |
| ICMPv6 | `packet-too-big` | 对 IPv6/UDP 原包生成 type=2/code=0 的 Packet Too Big；MTU 下限钳制到 1280，元组镜像，引用字节与原始 IPv6 头 + 8 B 一致 | `replies=1 type=2 code=0 mtu=1280 quoted=48 src=2001:db8::1 dst=2001:db8::10` |
| UDPv6 | `datagram-roundtrip` | `ReadFrom` 返回完整 payload、远端源地址与绑定本地地址；`WriteTo` 后 egress 恰好 1 个数据报且 IPv6 五元组正确 | `payload="xplat-matrix-udp6" src=[2001:db8::10]:12345 local=[2001:db8::1]:5353 egress=1` |
| UDPv6 | `bad-checksum-rejected` | 损坏 UDPv6 校验和后 `Deliver` 返回 `handled=true, ErrChecksum`，且不产生 egress 包 | `handled=true err=udp: bad checksum egress=0` |
| UDPv6 | `zero-checksum-rejected` | 校验和字段为 0 时按 IPv6 规则拒绝（IPv4 的“未计算”语义不适用），不产生 egress 包 | `handled=true err=udp: bad checksum egress=0` |
| UDPv6 | `bad-length-rejected` | UDP 长度字段大于 IPv6 载荷时，`Deliver` 返回 `handled=true, ErrMalformed`，且不产生 egress 包 | `handled=true err=udp: ip: malformed packet egress=0` |
| TCPv6 | `handshake-tuple` | Dial/Accept 完成且两端 IPv6 tuple 互为镜像；`Dialed`/`Accepted` 各 1，握手错误为 0 | `client=[2001:db8::1]:40000->[2001:db8::2]:8080 server=… dialed=1 accepted=1 handshake_err=0` |
| TCPv6 | `mss-segmentation` | MSS=64 下 197 B 流被切成 `[5 64 64 64]`，每段落在 `(0, MSS]`，总字节数守恒 | `segments=[5 64 64 64] bytes=197` |
| TCPv6 | `bad-checksum-rejected` | 损坏 TCP 校验和的 SYN 被 native engine 以 `tcp: bad checksum` 拒绝，不建立连接 | `err=tcp: bad checksum` |

与 §3.3 一样，矩阵覆盖 linux（10 B virtio-net headroom）与 darwin（无
headroom）这一平台差异；P32 增加 android（无 headroom，VpnService 整包语义），
P33 增加 windows（无 headroom，Wintun 整包语义），四侧签名一旦分叉即说明
宿主机 GOOS、syscall 或 buffer 偏移泄漏进了 IPv6 数据面。
`scripts/smoke-xplat.sh` 会额外运行该用例并解析
linux/darwin/android/windows 叶子：每个 target 必须精确出现 ICMPv6 3 条、
UDPv6 4 条、TCPv6 3 条（共 40 条叶子），任一 target 缺用例或四个边界用例缺失
即失败。逐用例的平台验证状态见 §3.9。

### 3.6 P31 核心 API 端点契约

数据面各层之间的契约之外，调用方直接依赖的是进程边界与配置库。P31 把这部分
单独收敛为 25 个端点（15 个 CLI + 10 个库级）；P48 增至 29 个（19 个 CLI，
见 §3.17）。完整端点表、退出码与兼容规则见 [api-contract.md](api-contract.md)。

- 进程级端点 E01–E19（E16–E19 为 P48 增补，见 §3.17）由
  `cmd/fwdstack/api_contract_test.go` 覆盖：退出码
  0/1/2、stdout 只放成功载荷、stderr 只放诊断与 usage、稳定错误子串。
- 库级端点 L01–L10 固定 `config.Default/Parse/Load/Write`、`platform.Current`
  与 `version.Full`；配置严格性、默认值和 4 MiB 上限与 CLI 完全一致。
- `TestCoreAPIEndpointsAreConcurrencySafe` 并发混合 8 个端点并与串行基线逐字节
  对比，证明 `run()` 不共享 flag 状态。
- 端点 ID 是契约名：新增端点分配下一个 ID 并同步文档与测试；删除端点、改变
  流向或退出码属于破坏性变更。

### 3.7 P32 IPv6 三平台矩阵扩展

P30 的 §3.5 最初只比较 linux/darwin。P32 把 `TestXplatIPv6ProtocolMatrix` 的 target 扩为
`xplatIPv6Targets`：linux（10 B virtio-net headroom）、darwin（无
headroom）、android（VpnService 整包 fd，无 headroom）。Android 与 darwin 的
buffer 形态相同，但保留独立 target 名，避免 Android-only 的 fd/校验和回归被
macOS 签名折叠。同一 target 列表也用于 §3.4 的 IPv6 三层契约与 P30 的扩展头
契约，因此三条 IPv6 套件都从 2 target 变为 3 target。

新增两个用例，固定 IPv4/IPv6 校验和语义的关键差异：

| 用例 | 输入 | 期望 |
|---|---|---|
| `UDPv6/zero-checksum-rejected` | IPv6/UDP 校验和字段为 0 | `Deliver` 返回 `handled=true, udp.ErrChecksum`，不产生 egress |
| `TCPv6/bad-checksum-rejected` | IPv6/TCP SYN 的校验和字段被破坏 | `native.Engine.Inject` 返回 `native.ErrChecksum`，不建立连接 |

矩阵规模从 6 用例 × 2 target 变为 8 用例 × 3 target：24 条 target 叶子，
36 个 RUN 节点。`scripts/smoke-xplat.sh` 逐 target/协议检查至少 2 条叶子，并
显式要求两个校验和边界用例在 linux/darwin/android 下都存在；新增
android/arm64 产物身份检查（含 `Android VpnService fd`、不含 Linux TUN/Wintun
标记）与 VpnService 契约编译检查。

### 3.8 P33 IPv6 四目标矩阵与结构边界

P33 把 `xplatIPv6Targets` 从三套 target 扩为四套：linux（10 B virtio-net
headroom）、darwin（无 headroom）、android（VpnService 整包）、windows（Wintun
整包）。android 与 windows 的 buffer 形态都和 darwin 相同，但保留独立 target
名，避免单平台 fd/适配层回归被 macOS 签名折叠。同一列表用于 §3.4 的分层契约、
P30 的扩展头契约与 §3.5 的协议矩阵，因此三条 IPv6 套件同时变为四 target。

新增两个用例，覆盖此前只在 `internal/udp` 或 `internal/icmp` 单包测试里出现的
结构边界：

| 用例 | 输入 | 期望 |
|---|---|---|
| `ICMPv6/packet-too-big` | 900 B MTU 触发的 IPv6/UDP 原包 | type=2/code=0，MTU 钳制为 1280，元组镜像，引用原始 IPv6 头 + 8 B，校验和有效 |
| `UDPv6/bad-length-rejected` | UDP 长度字段大于 IPv6 载荷 | `Deliver` 返回 `handled=true, udp.ErrMalformed`，不产生 egress |

矩阵规模从 8 用例 × 3 target 变为 10 用例 × 4 target：40 条 target 叶子、
54 个 RUN 节点；分层与扩展头各 24 条叶子（P41 把扩展头扩到 28 条，见
§3.12）。`scripts/smoke-xplat.sh` 逐
target/协议检查至少 2 条叶子，并显式要求
`ICMPv6/packet-too-big`、`UDPv6/zero-checksum-rejected`、
`UDPv6/bad-length-rejected`、`TCPv6/bad-checksum-rejected` 在四套 target 下
都存在。

### 3.9 P35 IPv6 矩阵收口：三平台状态

§3.5 的 10 个用例由同一份表驱动，但“四 target 全绿”不等同于四个操作系统都
原生执行过。P35 把状态逐用例写清，并把 `scripts/smoke-xplat.sh` 的检查从
“每协议 ≥2 条”收紧为每个 target 的精确用例数：

| 协议 | 用例 | 每个 target 期望 |
|---|---|---:|
| ICMPv6 | `echo-reply`、`checksum-rejected`、`packet-too-big` | 3 |
| UDPv6 | `datagram-roundtrip`、`bad-checksum-rejected`、`zero-checksum-rejected`、`bad-length-rejected` | 4 |
| TCPv6 | `handshake-tuple`、`mss-segmentation`、`bad-checksum-rejected` | 3 |

```sh
# 10 用例 × 4 target = 40 条叶子；缺任何一条即失败
go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
```

状态标记：

- **PASS**：本机 Linux 原生执行并通过；
- **PASS(SIM)**：由 Linux 上的模拟 target 执行，验证纯 Go 数据面、校验和与
  buffer/headroom 语义一致；不代表目标 OS 原生执行；
- **NATIVE-ONLY**：必须在目标 OS 原生执行，本轮未执行（原因见下）。

| 协议 / 用例 | Linux（本机） | macOS | Windows |
|---|---|---|---|
| ICMPv6 / `echo-reply` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| ICMPv6 / `checksum-rejected` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| ICMPv6 / `packet-too-big` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| UDPv6 / `datagram-roundtrip` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| UDPv6 / `bad-checksum-rejected` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| UDPv6 / `zero-checksum-rejected` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| UDPv6 / `bad-length-rejected` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| TCPv6 / `handshake-tuple` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| TCPv6 / `mss-segmentation` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |
| TCPv6 / `bad-checksum-rejected` | **PASS** | **PASS(SIM)** | **PASS(SIM)** |

平台级结论：

| 平台 | 矩阵签名 | 原生执行 | 说明 |
|---|---|---|---|
| Linux | **PASS** 10/10 | **PASS** | 本机原生执行，40/40 target 叶子 PASS |
| macOS | **PASS(SIM)** 10/10 | **NATIVE-ONLY** | 本轮无 macOS 运行器；仓库未实现 darwin TUN/NetworkExtension，只能验证纯 Go 数据面 |
| Windows | **PASS(SIM)** 10/10 | **NATIVE-ONLY** | 本轮无 Windows 运行器与 `wintun.dll`，未验证真实 Wintun 适配器/权限/ring I/O |
| Android（附加 target） | **PASS(SIM)** 10/10 | **NATIVE-ONLY** | 本轮无设备/模拟器；CI 仅编译，`VpnService.establish()` 与 fd 生命周期需设备验收 |

未验证项与原因：

1. **macOS 原生执行**：没有 macOS 机器/runner 参与本轮；`tunio.Open` 在 darwin
   返回明确的不支持错误，真实 TUN 收发属于后续 NetworkExtension 工作。因此
   macOS 只证明与 linux 的签名一致，不证明原生网卡路径。
2. **Windows 原生执行**：没有 Windows runner 与同架构 `wintun.dll`；Wintun
   适配器创建、管理员权限、DLL 加载和 ring I/O 仍需按
   [xplat-smoke.md](xplat-smoke.md) 的 WIN-06 手工清单在 Windows 上验收。
3. **Android 真机**：没有设备/模拟器；`VpnService.establish()`、网络切换与
   共享 fd 生命周期未在本轮执行，CI 只验证交叉编译和 linux/android 共享契约。
4. **矩阵边界**：只覆盖单包 ICMPv6/UDPv6/TCPv6 与固定 MTU/长度边界，不含
   IPv6 分片重组、真实网卡吞吐、NAT/conntrack（仍为 stub）或生产流量。

### 3.10 P36 IPv6 三平台矩阵复验（2026-12-13）

P36 在 `origin/main@578ca14` 上原样复跑 §3.9 的矩阵，不改生产代码，只记录
可复现证据。环境：Linux 5.15 / amd64 / go1.23.1 / 20 vCPU，`CGO_ENABLED=0`，
采集时间 `2026-12-13T23:43:47+08:00`。

```sh
# 10 用例 × 4 target = 40 条叶子
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
# 三层与扩展头叶子计数
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
# 交叉编译 + 模拟 target + 宿主身份/产物/配置校验
./scripts/smoke-xplat.sh
```

复验结果：

| 套件 | linux | darwin | android | windows | 叶子合计 |
|---|---|---|---|---|---|
| IPv6 协议矩阵 | 10/10 | 10/10 | 10/10 | 10/10 | **40/40 PASS** |
| IPv6 三层转发 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 扩展头 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |

`smoke-xplat.sh` 同步完成 windows/amd64、android/arm64、darwin/arm64、
darwin/amd64 的交叉编译与测试二进制编译，并输出
`smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)`。

平台结论与 §3.9 一致：Linux 为原生 **PASS**；macOS 与 Windows 仍是 Linux 上
模拟 target 的 **PASS(SIM)**，原生执行保持 **NATIVE-ONLY**；Android 作为附加
target 为 **PASS(SIM)**，真机 `VpnService` 路径仍未执行。本轮没有新增未验证
平台或放宽断言。原始日志保存在被 git 忽略的
`out/p36-matrix/{env.txt,ipv6-protocol-matrix.log,ipv6-layered.log,ipv6-ext.log,smoke-xplat.log,summary.txt}`，
需要复核时按上述命令重跑即可得到相同叶子计数。

### 3.11 P40 IPv6 三平台矩阵复验（2026-12-14）

P40 在 `origin/main@9bdd43e` 上原样复跑 §3.9/§3.10 的 IPv6 矩阵，并把平台
状态落到部署文档 §2.1；不改生产代码。环境：Linux 5.15 / amd64 / go1.23.1 /
20 vCPU，`CGO_ENABLED=0`，采集时间 `2026-12-14T05:47:00+08:00`。

```sh
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
./scripts/smoke-xplat.sh
```

复验结果（叶子计数均为 `--- PASS`，0 FAIL）：

| 套件 | linux | darwin | android | windows | 叶子合计 |
|---|---|---|---|---|---|
| IPv6 协议矩阵 | 10/10 | 10/10 | 10/10 | 10/10 | **40/40 PASS** |
| IPv6 三层转发 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 扩展头 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |

`smoke-xplat.sh` 退出码 0，输出
`IPv6 profile matrix OK (10 cases x 4 targets = 40 leaves)` 与
`OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)`；
四目标交叉编译以及宿主身份/配置校验均通过。

平台状态与 §3.9 一致：Linux 原生 **PASS**；macOS、Windows 与附加的 Android
target 是 Linux 上的模拟执行 **PASS(SIM)**，原生执行仍为 **NATIVE-ONLY**。
本轮没有新增平台证据，也没有放宽断言。部署侧对应边界（Linux 可部署 IPv6
透传、Windows 需 Wintun 真机验收、Android 需设备验收 VpnService fd、macOS
无 TUN 后端）写在 [DEPLOYMENT.md](DEPLOYMENT.md) §2.1。

原始日志保存在被 git 忽略的
`out/p40-matrix/{env.txt,ipv6-protocol-matrix.log,ipv6-layered.log,ipv6-ext.log,smoke-xplat.log}`，
按上述命令可复现相同叶子计数。

### 3.12 P41 IPv6 扩展头链上限契约（2026-12-14）

P41 在 `origin/main@682fde6` 上把 `internal/ip` 已有的 16 层扩展头链上限
（`maxExtHeaders`，单测见 `TestParseIPv6ExtensionChainBoundary`）提升为四
target 契约：`TestXplatIPv6ExtensionHeaderContract` 新增
`extension-chain-limit`，固定第 16 个扩展头仍能解析出 UDP、第 17 个返回
`ip.ErrMalformed`，避免 linux（10 B headroom）、darwin、android、windows
（无 headroom）在长度/偏移处理上分叉。仅新增契约测试，不改生产代码。

| 套件 | 用例/target | linux | darwin | android | windows | 叶子合计 |
|---|---:|---|---|---|---|---|
| IPv6 扩展头 | 7 | 7/7 | 7/7 | 7/7 | 7/7 | **28/28 PASS** |

协议矩阵与三层转发不变（40/40、24/24）。`smoke-xplat.sh` 的扩展头检查仍是
每 target ≥2 条，但会执行整条套件，因此包含新用例。复验命令：

```sh
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
./scripts/smoke-xplat.sh
```

### 3.13 FS-iter(A) IPv6 扩展头与协议矩阵扩充（2026-12-14）

分支 `fs-next-contract`，基于 `origin/main@ec3fb85`；只新增/重组契约测试与
冒烟脚本计数，不改生产代码。linux/darwin/android/windows 四套 target 均在
Linux 主机上以对应 headroom 与平台入口执行（darwin/android/windows 为
PASS(SIM)，原生执行仍为 NATIVE-ONLY）。

扩展头套件（`TestXplatIPv6ExtensionHeaderContract`）从 7 个用例/target 扩到
12：

| 新增叶子 | 覆盖点 |
|---|---|
| `ah-header-lengths` | AH 的 `(len+2)*4` 长度编码与 12/24 B 头 |
| `mixed-chain-order` | hop-by-hop + routing + dest-options + AH 的长度累加 |
| `fragment-after-dest-options` | fragment 头跟在目的选项头之后的第一片 |
| `no-next-header` | 扩展链以 59 结束，`L4Len=0` |
| `truncated-ah-rejected` | 1 B AH 残片与声明长度越界均返回 `ip.ErrMalformed` |

协议矩阵（`TestXplatIPv6ProtocolMatrix`）从 10 个用例/target 扩到 13，每个
协议各加一条扩展头端到端用例：`ICMPv6/echo-behind-ext-chain`、
`UDPv6/datagram-behind-ext-chain`、`TCPv6/handshake-behind-ext-chain`。
这些用例沿用原有四侧签名比对，扩展头只改变 `L4Off`，不改变校验和与
payload；TCP 用例在三次握手注入时统一加 8 B 目的选项头。

| 套件 | 用例/target | linux | darwin | android | windows | 叶子合计 |
|---|---:|---|---|---|---|---|
| IPv6 协议矩阵 | 13 | 13/13 | 13/13 | 13/13 | 13/13 | **52/52 PASS** |
| IPv6 三层转发 | 6 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 扩展头 | 12 | 12/12 | 12/12 | 12/12 | 12/12 | **48/48 PASS** |

`smoke-xplat.sh` 同步收紧：协议矩阵继续要求每 target 精确 4/5/4 条
（ICMPv6/UDPv6/TCPv6），扩展头从“≥2”改为精确 12 条，并逐条校验 5 个新增
扩展头叶子。整组 `-run Xplat` 为 11 个顶层用例、247 个 RUN 节点、0 FAIL。

复验命令：

```sh
CGO_ENABLED=0 go test ./internal/contracts -run Xplat -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
./scripts/smoke-xplat.sh
```

### 3.14 P42 IPv6 协议与扩展头交叉补测（2026-12-14）

分支 `p42-contract-iter`，基于 `origin/main@9af2af0`；只新增契约测试、冒烟
计数与文档，不改生产代码。linux/darwin/android/windows 四套 target 继续在
Linux 主机上以对应 headroom 执行（darwin/android/windows 为 PASS(SIM)）。

新增 8 个用例（每个用例 × 4 target）：

| 套件 / 用例 | 覆盖点 |
|---|---|
| `ICMPv6/echo-reply-consumed` | 入站 type 129 被本地消费，不生成新 reply |
| `ICMPv6/short-echo-rejected` | 4 B ICMPv6 短包 `handled=true` + `ErrMalformed`，不回复 |
| `UDPv6/zero-length-datagram` | UDP 长度字段=8 的空载荷可交付，`ReadFrom` 返回 0 字节与远端地址，空载荷 egress 仍生成 1 个数据报 |
| `UDPv6/length-below-header-rejected` | UDP 长度 7（小于 8 B 头）返回 `ErrMalformed`，无 egress |
| `TCPv6/data-offset-rejected` | data offset=4（小于最小 5）返回 `native.ErrMalformed` |
| `TCPv6/fragment-direct-inject-rejected` | 首片 TCP 直接 `Inject` 返回 `native.ErrFragment`，必须先重组 |
| `fragment-before-dest-options` | fragment 头在前、目的选项在后的首片，仍能定位 UDP 与校验和 |
| `non-first-fragment-opaque-payload` | 非首片在 fragment 头后停止遍历，后续字节保持不透明 |

| 套件 | 用例/target | linux | darwin | android | windows | 叶子合计 |
|---|---:|---|---|---|---|---|
| IPv6 协议矩阵 | 19 | 19/19 | 19/19 | 19/19 | 19/19 | **76/76 PASS** |
| IPv6 三层转发 | 6 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 扩展头 | 14 | 14/14 | 14/14 | 14/14 | 14/14 | **56/56 PASS** |

`smoke-xplat.sh` 同步收紧：协议矩阵要求每 target 精确 ICMPv6 6 + UDPv6 7 +
TCPv6 6，共 19 条；扩展头从 12 条改为精确 14 条，并逐条校验新增的两个分片
时序叶子。

复验命令：

```sh
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
./scripts/smoke-xplat.sh
```

### 3.15 P46 Windows/Android 矩阵补齐（2026-12-19）

分支 `p46-par-xplat-targets`，基于 `origin/main@5b95b7a`；只改跨平台
契约测试、`scripts/smoke-xplat.sh` 与文档，不改生产代码。共享 `xplatTargets`
从 linux/darwin 扩到 linux/darwin/android/windows：Android 使用 VpnService fd
的整包语义，Windows 使用 Wintun 整包语义，均无 virtio-net headroom；
`xplatIPv6Targets` 复用同一组四 target，避免 IPv4/IPv6 的 target 列表漂移。
四侧签名由统一的 `xplatCompareSignatures` 校验，日志输出
`linux == darwin == android == windows`。

| 套件 | 用例/target | linux | darwin | android | windows | 叶子合计 |
|---|---:|---|---|---|---|---|
| IPv4 协议矩阵 | 7 | 7/7 | 7/7 | 7/7 | 7/7 | **28/28 PASS** |
| IPv4 三层转发 | 6 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 协议矩阵 | 19 | 19/19 | 19/19 | 19/19 | 19/19 | **76/76 PASS** |
| IPv6 三层转发 | 6 | 6/6 | 6/6 | 6/6 | 6/6 | **24/24 PASS** |
| IPv6 扩展头 | 14 | 14/14 | 14/14 | 14/14 | 14/14 | **56/56 PASS** |

共享四 target 同时覆盖 `TestXplatUDPForwardingContract`、
`TestXplatUDPOversizedPackets`、`TestXplatUDPConcurrentSameSourcePort`、
`TestXplatUDPConcurrentBindSameSourcePort`、`TestXplatTCPForwardingContract`
与 `TestXplatTCPConcurrentSameSourcePort`。`CGO_ENABLED=0 go test
./internal/contracts -run Xplat -count=1 -v` 为 11 个顶层用例、351 个 RUN
节点、0 FAIL（P42/P43 基线为 285 个节点；新增节点来自 IPv4 套件扩到四 target
后的叶子与中间节点）。

`smoke-xplat.sh` 同步变更：

- IPv4 协议矩阵段改为模拟四 target 执行，逐 target 精确校验 ICMP 2 + UDP 3 +
  TCP 2 = 7 条叶子，总计 28 条，输出
  `smoke-xplat: IPv4 profile matrix OK (7 cases x 4 targets = 28 leaves)`；
- IPv4 三层断言段检查 linux/darwin/android/windows 每层至少 2 条；
- 新增 windows/amd64 产物身份段：`go version -m` 报告 `GOOS=windows
  GOARCH=amd64`，二进制包含 `Wintun (wintun.dll)` 且不含
  `Linux TUN (/dev/net/tun)` / `Android VpnService fd` 标记；
- 新增 Windows 契约测试编译段：交叉编译
  `TestPlatformSmokeWindows`（`./internal/platform`）与
  `TestContractWindows`（`./internal/tunio`）测试二进制，原生执行仍留给
  `windows-latest` 或 Windows 设备。

复验命令：

```sh
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run Xplat -count=1 -v
./scripts/smoke-xplat.sh
```

平台结论不变：Linux 原生 PASS；macOS、Windows、Android 仍是 Linux 上模拟
target 的 PASS(SIM) 加各自交叉编译/产物身份检查，原生 Windows Wintun 与
Android VpnService 真机路径保持 NATIVE-ONLY。

### 3.16 P47 CLI 数据面生命周期契约刷新（2026-12-19）

分支 `p47-par-contract`，基于 `origin/main@a22e600`；只新增
`cmd/fwdstack/dataplane_contract_test.go` 与文档，不改生产代码。P44 的
`daemon_test.go` 已覆盖 trace happy path、启动错误与有界运行，本节补上
CLI 数据面生命周期的失败与关闭边界，使退出码、stdout/stderr 与 trace 事件
在异常路径同样固定：

| 契约测试 | 固定的外部行为 |
|---|---|
| `TestContractDataplaneRouteFailureBeforeDeviceOpen` | 路由 dst/gateway 解析失败：退出码 1；stderr 带 `fwdstack: ` 前缀与 `route 0` 索引；`OpenDevice` 调用数为 0；stdout 只有 `data plane stopped (startup_error)`；trace 记录 `stage=route`、`reason=startup_error` 并刷新 `trace.stop` |
| `TestContractDataplaneMultiInterfaceReverseCloseOrder` | 三接口正常启动后收到信号：按 `tun2,tun1,tun0` 逆序关闭，各关闭一次；起点行 `ifaces=3, routes=0`；`dataplane.signal` 与 stop 行 reason 为 `signal:terminated` |
| `TestContractDataplanePartialStartupFailureClosesOpenedInReverse` | 第三接口打开失败：route 已安装，仅前两个接口打开并按 `tun1,tun0` 关闭；不打印 start 行；stderr 指名失败接口与原因；trace `dataplane.start.error` 的 `stage=iface` |
| `TestContractDataplaneCloseFailureStillStopsAndExitsOne` | `tun0` 关闭失败：仍关闭其余接口；退出码 1；stderr 含 `close interface: close failed`；stdout 保留 stopped 行；trace 记录 `iface.close.error`、`dataplane.stop` 与 `trace.stop` |
| `TestContractDataplaneContextCancellationClosesDevice` | 上下文已取消：退出码 0，stop reason 为 `context_done`，设备被关闭；trace 关闭时不写文件，stderr 为空 |

复验命令：

```sh
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1 -race
```

五条顶层契约测试（路由失败含 2 个表驱动子用例）全部 PASS；既有
`TestRunDataplaneLifecycleTrace`、`TestRunDataplaneStartupErrorTrace`、
`TestRunDataplaneBoundedRun`、`TestRunDataplaneTraceDisabled` 继续通过。与
`docs/api-contract.md` §10 的端点表互补：本节固定的是 E08 数据面启动之后的
失败/清理边界。

### 3.17 P48 CLI 模式端点与 trace/路由运行时契约（2026-12-19）

分支 `p48-par-contract`，基于 `origin/main@085a960`；只新增契约测试、基准与
文档，不改生产代码。按 `docs/api-contract.md` §8 的流程补 4 个进程级端点
（E16–E19），并把 trace 内存模式、落盘降级与 CLI 路由字段映射固定为可执行
契约：

| 端点/契约测试 | 固定行为 |
|---|---|
| E16 `-config <missing> -run-for=-1s` | 退出码 2；stdout 空；stderr 恰好一行 `fwdstack: -run-for must be >= 0`，先于读取配置文件判定 |
| E17 `-config <missing> -run-for=1s -check-config` | 退出码 2；stderr 恰好一行 `fwdstack: -run-for is only valid when starting the data plane`，不执行检查 |
| E18 `-config <missing> -run-for=1s -print-config` | 与 E17 同一错误，不读取配置、不打印配置 |
| E19 `-print-config` 无 `-config` | 退出码 2；stderr 恰好一行 `fwdstack: -config is required with -check-config or -print-config` |
| `TestContractDataplaneTraceMemoryOnly` | `trace: true` + `trace_path: "-"`：退出码 0；stdout 含 `trace=-`、`run_for_elapsed`；stderr 空；工作目录不产生任何文件 |
| `TestContractDataplaneTraceDegradedFallback` | 配置的 trace 父路径是普通文件：探针失败后退回内存 ring，退出码 0；stdout 保留 started/stopped 行；stderr 空；阻塞文件内容不变且目录不新增文件 |
| `TestContractDataplaneRouteFieldMapping` | 两条配置路由映射到 `iface: tun1`：`route.add` 的 `ifindex=1`；`metric` 保留 7/100；仅带网关的路由记录 `gateway=203.0.113.1` |

复验命令：

```sh
go test ./cmd/fwdstack -run '^TestCoreAPIEndpointContract$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1 -race
```

19 个进程级端点（E01–E19，含 E16–E19 新增行）逐 ID PASS；P47/P48 生命周期与
trace/路由契约全部 PASS，`-race` 通过。`TracePath: "-"` 不写文件的根因回归已在
`internal/trace` 的 `TestMemoryOnlyCloseWritesNoSegments` 固定，本节只固定 CLI
到该行为的端到端出口。基准侧同步新增 `BenchmarkWrite`，见
`docs/benchmarks.md` §37；`queue`/`tuncake` 契约见 §3.18，其余 stub 不在本节范围内。

### 3.18 P48 FIFO 出口队列与注册表（2026-12-19）

分支 `p48-queue-fifo`，基于 `origin/main@085a960`；把 `internal/queue` 与
`internal/queue/fifo` 从 stub 落地。`queue.Config` 新增可选 `Pool` 字段，
丢弃/关闭时用它回收缓冲；`forward`、`tuncake` 与 CLI 队列挂载不在本轮范围。

| 契约测试 | 固定的外部行为 |
|---|---|
| `TestRegistryRegisterAndNew` / `TestRegistryRejectsInvalidRegistrations` | kind 忽略大小写与首尾空白；nil/空 kind 返回 `ErrInvalidFactory`，重复注册返回 `ErrDuplicateKind`，`New` 把归一化 kind 传给 factory |
| `TestRegistryNewErrors` / `TestRegistryPropagatesFactoryError` | 空/未知 kind 返回 `ErrUnknownKind`，factory 构造错误原样传播；并发 `New`/重复 `Register` 在 `-race` 下稳定 |
| `TestNewDefaultAndInvalidLimit` | `Limit=0` 采用默认 10240；负数返回 `ErrInvalidConfig` |
| `TestFIFOOrderAndStats` | 入队/出队严格 FIFO；`Stats` 固定 accepted packets/bytes、backlog 与 `NextDeadline=false`；空队列返回 nil |
| `TestFIFOFullDropsNewestAndRecycles` | 满队列丢新包返回 `ResultDropped`、原因 `queue_full`，旧包保留且顺序不变；被拒 buffer 归还池；`Reason` 快照不与内部共享 map |
| `TestFIFOEnqueueNil` / `TestFIFOCloseWithoutPoolResetsBuffers` | nil 包安全拒绝并记 `nil_buffer`；没有池时丢弃/关闭仍 `Reset` 缓冲 |
| `TestFIFOCloseDrainsAndRejects` | `Close` 排空并回收全部缓冲、幂等；关闭后 `Dequeue` 返回 nil，`Enqueue` 返回 `ResultClosed` 并消费包，原因 `closed` |
| `TestFIFODequeueBatch` | `DequeueBatch` 最多搬运 `min(max, backlog, cap(dst))` 个并写入 `dst[:n]`，顺序与 `Dequeue` 一致 |
| `TestFIFORegisterFactory` | `Register(nil)` 被拒绝，重复 `fifo.Register` 返回 `ErrDuplicateKind`；经注册表构造的实例实现 `Discipline` 与 `BatchDequeuer`，负数 limit 返回 `ErrInvalidConfig` |

复验命令：

```sh
go test ./internal/queue/... -count=1 -v
go test ./internal/queue/... -count=1 -race
go test ./internal/queue/fifo -run '^$' -bench . -benchmem -benchtime=100ms
```

包级用例全部 PASS；`tuncake` 适配器仍返回 `errs.ErrNotImplemented`，待
tun-cake 导出公共 facade 后按 §8.5 接入。

### 3.19 P49 配置队列契约、FIFO 基准与编号校正（2026-12-19）

分支 `p49-par-contract`，基于 `origin/main@5f2b16c`；只新增契约测试、基准与
文档，不改生产代码。P48 两条并行分支合并后本文出现两个 §3.17，且 FIFO 的
§1 矩阵行、顶部历史条目与 CHANGELOG 条目在合并时丢失；本轮把 FIFO 队列小节
改为 §3.18（API 契约保持 §3.17），恢复矩阵行与历史/变更记录，并同步
CONFIG/索引引用。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestContractConfigQueuesFeedFIFORegistry` | `config.Parse` 接受两条 `queues[]`：显式 `limit: 2` 与省略 limit（采用 `config.DefaultQueueLimit`/`queue.DefaultLimit`，两者均为 10240）；`iface` 0/1 保持 0-based；`" FIFO "`/`FIFO` 归一化为 `fifo`；经 `fifo.Register` 构造的实例为 `*fifo.FIFO` 且实现 `BatchDequeuer`；limit=2 时第 3 包返回 `ResultDropped`/`queue_full`，前两包保序且池回收无泄漏 |
| `TestContractConfigAndQueueAgreeOnBoundaries` | 默认 limit 两常量一致；负 limit 两层均拒绝；合法 kind 归一化一致；未知 kind 两层均拒绝；配置接受 `tuncake` 名称但 fifo-only 注册表返回 `queue.ErrUnknownKind`，`tuncake.New` 返回 `errs.ErrNotImplemented`（不静默回退 FIFO） |
| `BenchmarkFIFODequeueBatch` | 新增 32 包/批次的批量入队 + 单次 `DequeueBatch` + 池归还基准；与既有 `BenchmarkFIFOEnqueueDequeue`、`BenchmarkFIFOFullDrop` 的 3×5 基线记录在 `docs/benchmarks.md` §38（相关报告与入口现见 §50） |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractConfig' -count=1 -v
go test ./internal/contracts -run '^TestContractConfig' -count=1 -race
go test ./internal/queue/... -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/fifo -run '^$' \
  -bench '^BenchmarkFIFO' -benchmem -benchtime=2s -count=5
```

新增 2 条顶层跨包契约（含 4 个子测试）全部 PASS，`-race` 通过；`queue`/`fifo`
既有测试通过；三项 FIFO 基准 3×5 分配完全一致（单包 2 allocs/op、批量周期
64 allocs/op），数字见 `docs/benchmarks.md` §38。`forward` 队列挂载与
`queue/tuncake` 适配器仍不在本轮范围。

### 3.20 P50 运行时基础契约校正与编号同步（2026-12-19）

分支 `p50-par-contract`，基于 `origin/main@6da0f8a`；只新增契约/基准/文档，
不改生产代码。本轮把 P49 并行合并后的运行时基础组件 (`hostpath`/`stats`/
`clock`) 从 §3.18 迁入独立的 §3.20，恢复 FIFO 队列小节为 §3.18，并把
P49 队列契约保持在 §3.19，修正 CONFIG/README/docs/README 与 CONTRACT-MATRIX
顶部历史条目中对运行时组件与 stub 边界的描述。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestLocalPrefixMatchesTCP` / `TestMappedAddressesNormalize` / `TestListenerAndConnectionMatching` / `TestConcurrentAccess` | `hostpath.New()` 本地前缀、精确 listener 与已终结 TCP 连接（双向）匹配；v4-mapped 归一化；重叠前缀可独立移除；非法输入不 panic；并发安全 |
| `TestCollectorZeroValue` / `TestCollectorCountersSourcesAndCopies` / `TestCollectorFIFOIntegration` / `TestCollectorConcurrent` | `stats.Collector` 零值/并发安全；Global/Iface 计数累加；queue/conntrack/NAT/tcpterm 聚合最新快照；`Ifaces`/`Queues` 与 `Reason` 深拷贝；typed nil 清除来源；uptime 单调且负向时钟钳制为 0 |
| `TestSystemClockWaitUntilDeadlineAndPast` / `TestSystemClockTimerLifecycle` / `TestVirtualClockAdvanceAndTimers` / `TestVirtualClockResetAndStop` / `TestVirtualClockWaitUntil` / `TestVirtualClockConcurrentAdvanceAndTimers` | `SystemClock` 基于单调时长；`VirtualClock` 支持推进/多定时器/重置/停止/零值/并发；`Stop`/`Reset` 幂等 |
| `BenchmarkMatchTCPLocalPrefix` | `hostpath` 本机匹配热路径包级基准，P50 实际漏记数字，P51 在 `docs/benchmarks.md` §39 补记 3×5 基线（相关报告与入口现见 §50） |

复验命令：

```sh
go test ./internal/hostpath ./internal/stats ./internal/clock -count=1 -race
go test ./internal/queue/... -count=1 -race
go test ./internal/contracts -run '^TestContractConfig' -count=1 -race
```

`hostpath`/`stats`/`clock` 的新增用例全部 PASS，`-race` 通过；`queue`/`fifo`
既有测试通过；本节只校正编号与契约描述，不改生产代码或性能门禁。

### 3.21 P51 并行边界契约与包级基准（2026-12-19）

分支 `p51-par-contract`，基于 `origin/main@a9f35cc`；只新增契约测试、基准与
文档，不改生产代码。本轮从「未覆盖边界」固定 3 条跨包边界：配置到
`conntrack`/`nat` 两个数据面 stub、配置到 TCP 终结/端口映射适配器
（`tcpterm/native`/`gvisor`/`portmap`），以及 `forward.New` 总装依赖与配置
`queues[]` → FIFO 注册表 → `stats.Collector` 快照。同步删除 P50 并行合并遗留
的重复 §3.20，并把 P50 漏记的 `BenchmarkMatchTCPLocalPrefix` 与本轮 3 项
基准一起记入 `docs/benchmarks.md` §39（相关报告与入口现见 §50）。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestContractConfigConntrackNATStayExplicitStubs` | `config.Parse` 归一化 NAT mode/DNAT proto 后逐字段映射 `conntrack.Config` 与 `nat.Config`（SNAT/DNAT 的接口索引、地址端口与启用位）；`Tuple.Reverse` 交换源目的地址与端口并保留协议/Zone，`IsZero` 区分零值；NAT `Stats` 返回零快照；`Table.Create` 与 `nat.RewriteForward`/`RewriteReply` 返回 `ErrNotImplemented`，`Lookup`/`Update`/`Delete`/`GC`/`Stats`/`Close` 与 `TCPTracker.Update` panic `ErrNotImplemented` |
| `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` | `config.Default().TCP` 的 maxConns/recv/send/idle/shutdown 默认值与 `native.DefaultConfig` 一致；归一化 congestion 映射到 `gvisor.Config`；配置派生的 native 引擎可构造、空 `Stats` 为零、未注册 tuple `Match=false` 并可关闭；`gvisor.New` 返回 `ErrNotImplemented`；`port_map` 的 L/R 方向、proto、bind 与可选字段映射为 `portmap.Spec`；`portmap.Manager.Apply`/`Close` 返回 `ErrNotImplemented`，`Status` panic |
| `TestContractForwardAssemblyAndQueueStatsBoundary` | 配置 `queues[]` 的显式 limit 2 与省略后的 `config.DefaultQueueLimit` 经 `fifo.Register`/注册表构造队列；超过 limit 的第 3 包返回 `ResultDropped` 并记 `queue_full`；`stats.Collector.Snapshot` 聚合 accepted/bytes/drops/backlog，`Reason` 深拷贝不泄漏内部 map，出队后 backlog 同步下降；`forward.New` 接受 clock/pool/conntrack/NAT/routes/hostpath/icmp/udp/tcpterm/queues/stats 依赖；`Run`/`AddInterface`/`RemoveInterface`/`Close` 返回 `ErrNotImplemented`，`Ingest`/`Snapshot` panic `ErrNotImplemented` |
| `BenchmarkCollectorSnapshotWithFIFO` / `BenchmarkTupleReverse` / `BenchmarkEngineMatch` | 新增 3 项包级基准（3×5 合并中位数分别为 1,533 ns/op、1,688 B/op、9 allocs/op；9.469 ns/op、0 alloc；24.71 ns/op、0 alloc），覆盖 FIFO 队列源快照、实现的双向 tuple 辅助与已注册 listener 的 `Match`；方法与边界见 `docs/benchmarks.md` §39 |
| `BenchmarkMatchTCPLocalPrefix`（P50 补记） | P50 声明但漏记数字的 `hostpath` 本机匹配包级基准，P51 复跑 3×5 合并中位数 76.73 ns/op、0 B/op、0 allocs/op，见 `docs/benchmarks.md` §39 |

> 注：本节中关于 `forward` 未实现入口返回/panic `ErrNotImplemented` 与 NAT
> `Stats` 的描述针对 P51-next 合入前的 stub 状态；P51-next 合入后 `forward`
> 已真实实现，相关生命周期断言已按 §3.22/§3.23 更新，
> `TestContractForwardAssemblyAndQueueStatsBoundary` 现固定真实入口行为。

复验命令：

```sh
go test ./internal/contracts -run '^TestContract(ConfigConntrackNATStayExplicitStubs|ConfigTCPAndPortMapAdaptersStayExplicitStubs|ForwardAssemblyAndQueueStatsBoundary)$' -count=1 -v
go test ./internal/contracts -run '^TestContract' -count=1 -race
GOMAXPROCS=1 taskset -c 19 go test ./internal/stats -run '^$' -bench '^BenchmarkCollectorSnapshotWithFIFO$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/conntrack -run '^$' -bench '^BenchmarkTupleReverse$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/tcpterm/native -run '^$' -bench '^BenchmarkEngineMatch$' -benchmem -benchtime=2s -count=5
```

3 条新增顶层契约测试 PASS，`-race` 通过；基准各 3 轮 × 5 样本的 B/op 与
allocs/op 完全一致，数字与判读见 `docs/benchmarks.md` §39。`forward` 数据面
总装、`conntrack`/`nat`/`portmap`/gVisor/tuncake 的实际运行路径仍不在本轮
范围，但配置映射与显式 `ErrNotImplemented` 边界已固定，不再是没有契约的
未覆盖边界。

### 3.22 P51 转发引擎总装与 CLI UDP 数据面（2026-12-19）

分支 `p51-next`，基于 `origin/main@a9f35cc`；实现真实数据面能力并修复
issue #5 的业务路径验证缺口：

| 变更 | 固定行为 |
|---|---|
| `internal/forward` | `Engine.New/AddInterface/RemoveInterface/Run/Ingest/Send/SendUDP/Snapshot/Close` 从 stub 落地：每接口并发读循环与 egress owner、IPv4/IPv6 解析/校验和/分片重组、本地 UDP/ICMP 分发、策略检查、TTL 递减、路由查找、可选 conntrack/NAT/队列挂载、`hostpath`/`stats`/`clock` 接入；drop 按原因计数并写 trace |
| `internal/forward/forward_test.go` | 真实报文路径：UDP 转发后 TTL/首部校验和/UDP 端口/payload 正确、入口不写回、全局/接口统计累加；本地 UDP 交付经 mux 后由 `SendUDP` 生成校验和有效的回包；坏包/坏校验和/TTL=1/无路由分别 drop 且不写设备；`Run` 通过假设备读入并转发；接口校验/关闭后拒绝 |
| `cmd/fwdstack/daemon.go` | CLI 生命周期装配 `forward.Engine` + `udp.Mux` + ICMP handler，注册接口并启动读循环；关闭时先关设备解除读循环阻塞，再停引擎/mux 并排空；`dataplane.start` 固定 `forwarding=udp` |
| `cmd/fwdstack/udp_dataplane_test.go` | 脚本化 TUN 注入真实 IPv4/UDP echo 请求：回包 five-tuple/TTL/校验和/payload 正确；`tracekit.Query(Dir, Event="udp.*")` 命中 `udp.mux.open/bind/deliver/write/endpoint.close/mux.close`；同一 NDJSON 中 `dataplane.start/stop` 与 `trace.stop` 成对且共享 root trace |
| `scripts/trace-query-smoke.sh` | 无需 root/TUN 的有界 CLI 冒烟额外执行 `tracekit query --dir <dir> --event 'udp.*'`，断言 `udp.mux.open/close` 落盘 |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
go test -race ./internal/forward ./cmd/fwdstack -count=1
go test ./bench/ -run '^TestDataPlaneMedianGate$' -count=1 -v
./scripts/trace-query-smoke.sh
```

结果：`gofmt`/`build`/`vet` 通过；`go test ./... -count=1` 全包 PASS；
`-race` 通过；`TestDataPlaneMedianGate` 独立运行 PASS；
`trace-query-smoke.sh` 同时命中 `dataplane.*` 与 `udp.*`。`conntrack`/`nat`/
`portmap`/`queue/tuncake`/gVisor adapter 当时仍为 stub，CLI 尚未从
`queues[]` 自动构造队列，IPv6 分片重组仍未实现（后两项已分别由 P52/P53
补齐）。

### 3.23 P52 IPv6 分片重组（2026-12-19）

分支 `p52-next`，基于 `origin/main@8463972`；在 P51 转发引擎基础上补齐
转发面精确性缺口：`internal/ip` 的重组器从仅 IPv4 扩展为 IPv4/IPv6 共用，
`forward.Engine.Ingest` 对 IPv6 分片先重组再进入本地 UDP/ICMP 或路由转发。

| 变更 | 固定行为 |
|---|---|
| `internal/ip` | `Info` 记录 IPv6 Fragment 头位置、前驱 Next Header 位置和 Fragment Next Header；`Reassembler.Feed` 接受 IPv6 分片，按 version/src/dst/id/FragNext 建键，保留首片元数据与不可分片扩展头链，去除 Fragment 头、回填前驱 Next Header、更新 IPv6 载荷长度；非分片包按原 buffer 透传；错误/重叠/超限/超时计数与 IPv4 共用有界表（默认 1024 key / 4 MiB / 30s） |
| `internal/forward` | `Ingest` 对 IPv4/IPv6 分片统一调用重组器；未完成分片只缓冲、不计 malformed drop；完成后重新解析并继续本地/转发路径；TTL/hop limit 递减、路由查找、出口校验和与 payload 保持正确 |
| `internal/ip/ip_test.go` | 新增乱序 IPv6 重组、不可分片扩展头在 Fragment 头之前、可分片扩展头在首片内部、原子分片还原与普通 IPv6 透传、非 8 字节对齐与重叠冲突拒绝，并校验重组后 UDPv6 校验和、载荷长度和 `FragStats` |
| `internal/forward/forward_test.go` | 新增脚本化双接口 IPv6 分片转发：第二片先到只缓冲、无 egress 与 drop；首片补齐后转发到出接口，hop limit 递减、Fragment 头已去除、UDPv6 校验和与 payload 正确 |
| `internal/contracts/runtime_adapters_contract_test.go` | 同步 P51-par 的总装契约到真实 `forward.Engine`：移除未实现 stub 断言，保留配置 `queues[]` → FIFO → `stats.Collector` 快照与深拷贝契约，并断言 `Run`/`AddInterface`/`RemoveInterface`/`Ingest`/`Snapshot`/`Close` 的真实边界 |
| 文档 | README、FAQ、DESIGN、RELEASE、DEPLOYMENT、CHANGELOG 与本节同步移除“IPv6 分片透传不重组”的过期表述，保留“IPv6 不做 NAT66/NAT64”的产品限制 |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
go test -race ./internal/ip ./internal/forward ./internal/contracts -count=1
go test ./bench/ -run '^TestDataPlaneMedianGate$' -count=1 -v
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与
`go test ./... -count=1` 全包 PASS；`-race ./internal/ip ./internal/forward
./internal/contracts` PASS；独立运行 `TestDataPlaneMedianGate` 20 项子用例全部
PASS。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub；
CLI 队列挂载已由 P53 补齐（§3.24）。

### 3.24 P53 CLI 配置队列自动挂载（2026-12-19）

分支 `p53-next`，基于 `origin/main@175814d`；把已实现的 FIFO 出口队列接入
CLI 数据面。启动时先构造配置队列再打开设备：`queues[]` 条目对对应接口权威，
没有 `queues[]` 条目的接口回退到 `ifaces[].queue` 简写；默认 limit 10240，
显式 limit 为该接口硬上限，队列与 `forward.Engine` 共享 `pkt.Pool`。构造或
挂载失败时关闭已构造队列并回收缓冲；关闭路径同样幂等回收。

| 变更 | 固定行为 |
|---|---|
| `cmd/fwdstack/daemon.go` | 注册 `fifo` 工厂，按 `queues[]`/`ifaces[].queue` 构造队列并挂载到 `forward.Interface.Queue`；每个成功挂载的接口写 `queue.attach`（`iface`、`ifindex`、`kind`、`limit`）；启动行新增 `queues=N`；配置有效但运行时未知的 kind（如 `tuncake`）在打开设备前以 `stage=queue` 失败并退出 1，仍写 `dataplane.start.error`/`dataplane.stop`/`trace.stop` |
| `cmd/fwdstack/queue_wiring_test.go` | 固定 `queues[]` 显式 limit 优先于 `ifaces[].queue` 回退、默认 limit 10240、两条 `queue.attach` 字段与 `queues=2` 启动行；固定 `tuncake` 在 `OpenDevice` 被调用前失败（`stage=queue`、无 `iface.open`/`queue.attach`、trace 仍落盘关闭） |
| `cmd/fwdstack/udp_dataplane_test.go` | 业务路径用例增加配置 FIFO 挂载：真实 IPv4/UDP echo 回包经挂载队列的 egress 写出，NDJSON 同时含 `queue.attach` 与 `udp.*` 事件 |
| 文档 | README、FAQ、CONFIG、DESIGN、DEPLOYMENT、RELEASE、TRACE、CONTRACT-MATRIX、benchmarks、api-contract、xplat-smoke、examples 与 CHANGELOG 同步移除“CLI 尚未自动挂载 queues[]”的过期表述，保留 `conntrack`/`nat`/`portmap`/`tuncake` 仍为 stub 的边界 |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1 -p 1
go test -race ./internal/forward ./cmd/fwdstack ./internal/contracts -count=1
go test ./bench/ -run '^TestDataPlaneMedianGate$' -count=1 -v
./scripts/trace-query-smoke.sh
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与
`go test ./... -count=1 -p 1` 全包 PASS（串行包避免共享机上的 bench 与
`TestPerformanceGate` 并发干扰；直接并发跑完整包时 `internal/config` 的
Parse 门禁曾受 bench 抢占瞬时超时，单独与 `-p 1` 复跑均通过）；`-race
./internal/forward ./cmd/fwdstack ./internal/contracts` PASS；独立运行
`TestDataPlaneMedianGate` 20 项子用例全部 PASS，`trace-query-smoke.sh` 通过。
`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

### 3.25 P53 分片重组与本地终结跨包契约及基准（2026-12-19）

分支 `p53-par-contract`，基于 `origin/main@175814d`；只新增契约测试、基准与
文档，不改生产代码。本轮在 P52-next 的 IPv6 分片重组、P51 的 `forward` 数据面
与 `hostpath`/`tcpterm/native` 之上固定 3 条跨包边界：配置/路由 →
`forward.Engine.Ingest` 的 IPv6 乱序分片转发与本地 UDP 交付/回包、IPv4 乱序
分片转发与重叠冲突畸形拒绝，以及 `hostpath` + `tcpterm/native` 经
`forward.Engine.Ingest` 的本地 TCP 终结；并为 IPv6 分片重组及 IPv4/IPv6 两片
转发入站路径新增 3 项包级基准，记录在 `docs/benchmarks.md` §43（相关报告与
入口顺延，现见 §50）。同步更新顶部历史、§1 矩阵、§4 未覆盖边界与
README/docs/README/CONFIG/CHANGELOG 的引用。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestContractIPv6FragmentIngressForwardAndLocalDelivery` | 配置双 IPv6 接口 tun0（`2001:db8:1::1/64`）/tun1（`2001:db8:2::1/64`）、双路由、真实 `forward.New` 与 `udp.Mux`；乱序两片 UDPv6 先到第二片：`Ingest` 返回 `VerdictDrop`、无 egress、`Global.Drops=0`、`Packets=1`；首片补齐后返回 `VerdictForward`，只在 tun1 写出 1 包，重组结果 `IsFrag=false`、`Proto=UDP`、`IHL=40`、hop limit 64→63、载荷长度/五元组/UDPv6 校验和/payload 全部保持；绑定 `[2001:db8:1::1]:5353` 的本地 endpoint 收到另一组乱序分片完成后的完整 payload 与源地址，`WriteTo` 回包经 `Engine.SendUDP` 从 tun1 写出（共 2 包，源端口/目的端口反转、TTL=64、UDPv6 校验和与 payload 有效）；最终全局与 iface0 计数为 4 包、总字节等于四片长度、`Drops=0` |
| `TestContractIPv4FragmentForwardAndMalformedDrop` | 配置双 IPv4 接口 tun0/tun1 与路由；64 B UDP payload 的 IPv4/UDP 报文切成 3 片并按 3-1-2 顺序注入，前两次 `Ingest` 返回 `VerdictDrop` 且不记 drop，末片补齐返回 `VerdictForward`，tun1 恰好写出 1 个非分片、TTL=63、IPv4 首部/UDP 校验和有效且 payload 保持的包，全局/iface0 累计 3 包与三片字节；随后注入与首片冲突的重叠片，返回 `VerdictDrop` 并只记 1 次 malformed drop、无新 egress，统计为 5 包/1 drop；再注入后续有效 UDP 包仍转发成功（tun1 共 2 包，全局 6 包/1 drop） |
| `TestContractLocalTCPTerminationGateAndErrors` | 配置 tun0/tun1、路由 `10.0.2.0/24 → tun1`、本地 `hostpath` 与 `tcpterm/native` 引擎（注册 `10.0.0.1:8080` listener 并用 sink 观察出站）；目的地址非本机的 TCP SYN 返回 `VerdictForward`，tun1 写出 1 个 TTL=63、IPv4/TCP 校验和有效且 SYN 保持的包，native 0 注入/0 出站；命中本地前缀的 SYN 在路由前被拦截，返回 `VerdictTerminated`、库级设备无写，native sink 恰好产出 1 个校验和有效、端口反转、SYN|ACK 且 `ack=seq+1` 的 SYN-ACK（`Injected=1`/`Outbound=1`/`InjectDrops=0`）；TCP 校验和损坏的本地 SYN 被 native 拒绝并返回 `VerdictDrop`，无新设备写/sink 包，forward 记 1 次 drop，最终 forward 全局与 iface0 为 3 包/1 drop，native 为 `Injected=1`/`InjectDrops=1`/`Outbound=1` |
| `BenchmarkReassembleIPv6OutOfOrder` / `BenchmarkForwardIngestIPv4Fragments` / `BenchmarkForwardIngestIPv6Fragments` | 新增 3 项包级基准（各 3 轮 × 5 样本）：直接 `ip.Reassembler` 的 IPv6 乱序两片重组合并中位数 1,270 ns/op、832 B/op、12 allocs/op；经 `forward.Engine.Ingest` 的 IPv4 两片转发 1,691 ns/op、832 B/op、13 allocs/op；IPv6 两片转发 1,616 ns/op、856 B/op、13 allocs/op；三基准每轮均校验 verdict 与池零泄漏，方法与边界见 `docs/benchmarks.md` §43 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContract(IPv6FragmentIngressForwardAndLocalDelivery|IPv4FragmentForwardAndMalformedDrop|LocalTCPTerminationGateAndErrors)$' -count=1 -v
go test ./internal/contracts -run '^TestContract' -count=1 -race
gofmt -l .
go build ./...
go vet ./...
go test ./bench -count=1
go test ./internal/config -count=1
go test ./... -count=1
go test -race ./internal/contracts ./internal/forward ./internal/ip -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/ip -run '^$' -bench '^BenchmarkReassembleIPv6OutOfOrder$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' -bench '^BenchmarkForwardIngestIPv4Fragments$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' -bench '^BenchmarkForwardIngestIPv6Fragments$' -benchmem -benchtime=2s -count=5
```

结果：3 条新增顶层跨包契约测试 PASS；`gofmt -l .` 无输出，`go build ./...` 与
`go vet ./...` 通过；`go test ./bench -count=1` 与
`go test ./internal/config -count=1` 单独运行 PASS；`go test ./... -count=1`
全包 PASS；`-race ./internal/contracts ./internal/forward ./internal/ip` PASS；
`internal/ip`、`internal/forward` 新增基准均 PASS，B/op 与 allocs/op 在 15 个
样本内一致。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为
stub，CLI 队列自动挂载已在 P53 完成（§3.24），这些边界仍留在 §4。

### 3.26 P54 token-bucket 出口整形队列（2026-12-19）

> 本节原在 P54 并行分支中编号为 §3.25，合并冲突时被 P54-par 的同号小节
> 覆盖而丢失；P55 依据 `e13fad8` 原文恢复并顺延为 §3.26。P55 后续补齐的
> `forward.Engine.Run` 虚拟时钟 deadline 与 CLI 实际整形数据面契约见 §3.28。

分支 `p54-next`，基于 `origin/main@b381b88`；在 P48 FIFO/注册表与 P53 CLI
自动挂载之上新增 `internal/queue/shaper`。`shaper` 是带确定性字节令牌桶的
有界 FIFO：`raw.rate` 必填（bits/s，支持 `bit/s`/`bps`/`kbit`/`mbit`/`gbit`
等十进制后缀与 `k`/`m`/`g`，上限 1 Tbit/s），`raw.burst` 可选（字节，默认
65536，支持 `b`/`kb`/`kib`/`mb`/`mib`/`gb`/`gib`，上限 1 GiB）。满队列丢新并
记 `queue_full`，单包大于桶深记 `exceeds_burst`，`nil` 包记 `nil_buffer`；
令牌不足时不丢包，`Dequeue` 返回 nil，`NextDeadline` 用整数 millibit 数学给出
凑够队头报文所需令牌的绝对纳秒时刻。令牌初始为满桶，余数跨调用保留，
`Close` 无视令牌排空全部缓冲并归还池。CLI 注册 `shaper` 工厂；配置校验接受
`fifo`/`shaper`/`tuncake`（`tuncake` 运行时仍失败）。`forward.Engine.egressLoop`
在无包可出时按 `NextDeadline` 布防注入的 `clock.Timer`，到期唤醒重新出队，
保留取消时无视 deadline 的排空行为；库级同步 `Ingest` 仍由调用方 `now` 精确
驱动。

| 契约测试 | 固定行为 |
|---|---|
| `TestShaperRateLimitAndDeadline` / `TestShaperTokenRefillCapsAtBurst` | 800 bits/s + 30 B 桶：首包 29 B 立即通过，第二包需等 280 ms，`NextDeadline(0)=280000000` 且 279,999,999 ns 仍阻塞、280,000,000 ns 精确放行；空闲重填只到桶深（20 B），再发 1 B 包在 60 s 时刻仍需 1 ms |
| `TestShaperDropsOversizedFullAndNil` | `limit=1` + 20 B 桶：21 B 包记 `exceeds_burst`，nil 记 `nil_buffer`，第二包记 `queue_full`，统计 `Packets/Bytes/Drops` 与深拷贝 `Reason` 精确 |
| `TestShaperCloseDrainsBlockedPackets` | 被令牌阻塞的包在 `Close` 时无视令牌排空并归还池，重复 `Close` 幂等，关闭后 `Enqueue` 返回 `ResultClosed` 并消费缓冲 |
| `TestShaperDequeueBatch` / `TestShaperRegisterFactory` | 批量出队受令牌上限约束且保序；`Register(nil)`/重复注册报错，注册表构造 `*Shaper` 与 `BatchDequeuer`，非法 raw 返回 `ErrInvalidConfig` |
| `TestContractConfigQueuesFeedShaperRegistry` | 配置接受 `" Shaper "` 归一化并保留 `raw.rate`/`raw.burst`；配置→注册表构造真实整形队列；非法 raw 在工厂返回 `ErrInvalidConfig`；800 bits/s + 30 B 桶经 `NextDeadline` 在 280 ms 精确放行第二包，统计与池平衡 |
| `TestRunEgressLoopHonorsShaperDeadline` | `forward.Engine.Run` 的 egress owner 在首包同步写出后，第二包保持入队，直到 virtual clock 推进 270 ms 命中 `NextDeadline` 才写出；快照统计 2 包/62 B/0 drop/0 backlog |
| `TestRunDataplaneMountsShaperQueue` / `TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen` | CLI 按 `queues[]` 注册并挂载 `kind=shaper`、`limit=12`、`raw.rate=8mbit`/`burst=64kb`，写 `queue.attach`；缺失/非法 `rate` 在打开设备前以 `dataplane.start.error stage=queue` 失败且不产生 `iface.open`/`queue.attach` |

复验命令：

```sh
go test ./internal/queue/shaper -count=1
go test ./internal/contracts -run '^TestContractConfigQueuesFeedShaperRegistry$' -count=1 -v
go test ./internal/forward -run '^TestRunEgressLoopHonorsShaperDeadline$' -count=1 -v
go test ./cmd/fwdstack -run '^TestRunDataplane(MountsShaperQueue|ShaperInvalidRawFailsBeforeDeviceOpen)$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1 -p 1
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与
`go test ./... -count=1 -p 1` 全包 PASS；`-race ./internal/queue/shaper
./internal/forward ./cmd/fwdstack ./internal/contracts` PASS。`conntrack`/`nat`/
`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

### 3.27 P54 本机 TCP 完整流、IPv6 本地/错误边界与 CLI IPv6 契约及基准（2026-12-19）

分支 `p54-par-contract`，基于 `origin/main@b381b88`；只新增契约测试、基准与
文档，不改生产代码。本轮补齐 §4 中已有实现但缺少可执行契约的边界：本机
TCP 终结的完整握手/双向数据/FIN 流程、未分片 IPv6 的本地 ICMPv6/UDPv6 与
`Engine.Send`/`SendUDP` 错误/所有权边界，以及 CLI 配置 IPv6 后的本机与转发
数据面；同时校正 §4 关于 CLI `queues[]` 尚未自动挂载的过期表述。新增 3 项
`internal/forward` 包级基准并记录在 `docs/benchmarks.md` §45（相关报告与入口
顺延，现见 §50）。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestContractLocalTCPFullFlowThroughForward` | 配置双 IPv4 接口/路由、`hostpath` 与 `tcpterm/native` 监听 `10.0.0.1:8080`，native sink 将出站包经池拷贝重新送入 `Engine.Send`；本地 SYN→`VerdictTerminated` 并产出 SYN-ACK（校验和/端口/ack=seq+1 有效），最终 ACK 完成 `Accept`，客户端数据经 `Ingest` 由服务端 `ReadFull` 精确读出，服务端 `Write` 回包经 sink+`Engine.Send` 落 tun0（ack 正确、校验和有效），客户端 FIN 使服务端读到 `io.EOF`，服务端 `Close` 后 native 发出校验和有效的 FIN；全程 tun1 无写、forward 统计 4 入站/0 drop、native `Injected=4`/`Accepted=1`/`InjectDrops=0`、池零泄漏 |
| `TestContractIPv6LocalHandlersAndSendBoundaries` | 配置 IPv6 双接口/路由后：本地 ICMPv6 echo 返回 type=129、伪首部校验和/id/seq/payload 固定且 hop limit=64；本地 UDPv6 经 `udp.Mux` 交付并 `WriteTo` 回包；未分片 UDPv6 转发 hop limit→63、校验和与 payload 保持；`Engine.SendUDP` 混用地址族/零端口/超长 payload/无路由分别报错（零端口 `udp.ErrInvalidAddr`、无路由 `forward.ErrNoRoute`），`Engine.Send` 拒绝截断 IPv4 头与 nil 包，所有错误后 `pool.Outstanding()==0` |
| `TestContractDataplaneIPv6ForwardAndLocalEcho` | `config.Parse` IPv6 接口/路由 → CLI `runDataplane`：本地 UDPv6 echo 回包（`Engine.SendUDP`）、tun0→tun1 UDPv6 转发（hop limit=63、校验和/payload 保持、tun0 无写）与本地 ICMPv6 echo 回包（type=129、校验和/id/seq/payload 有效）；信号停止退出 0、stderr 空、两台设备均关闭 |
| `BenchmarkForwardSendUDPIPv6` / `BenchmarkForwardIngestUDPWithQueue` / `BenchmarkForwardLocalICMPEcho` | 新增 3 项包级基准（各 3 轮 × 5 样本）：IPv6 `SendUDP` 本地回包路径合并中位数 412.4 ns/op、240 B/op、4 allocs/op；挂载 FIFO 的 IPv4/UDP `Ingest` 同步入出队+写设备路径 352.3 ns/op、128 B/op、3 allocs/op；本地 ICMPv4 echo 经 handler+`Engine.Send` 路径 8,675 ns/op、约 65,907 B/op、8 allocs/op（`pkt.Pool.Put` 将 handler 新建的小缓冲按池最大 65,535 B 重分配，记为后续优化基线）；方法与边界见 `docs/benchmarks.md` §45 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContract(LocalTCPFullFlowThroughForward|IPv6LocalHandlersAndSendBoundaries)$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneIPv6ForwardAndLocalEcho$' -count=1 -v
go test ./internal/contracts -run '^TestContract' -count=1 -race
go test ./cmd/fwdstack -run '^TestContract' -count=1 -race
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' -bench '^BenchmarkForwardSendUDPIPv6$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' -bench '^BenchmarkForwardIngestUDPWithQueue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' -bench '^BenchmarkForwardLocalICMPEcho$' -benchmem -benchtime=2s -count=5
```

结果：3 条新增顶层契约测试 PASS；`gofmt -l .` 无输出，`go build ./...` 与
`go vet ./...` 通过；`-race ./internal/contracts ./cmd/fwdstack` PASS；
`go test ./bench -count=1` 与 `go test ./internal/config -count=1` 单独运行
PASS；`go test ./... -count=1 -p 1` 全包 PASS（首次串行全包时 `bench` 的
`TestDataPlaneMedianGate` 受共享宿主机瞬时负载影响，`ICMPv6Echo` 与
`UDPLocalDeliverIPv6` 两项超预算；独立复跑 20 项子用例全 PASS，随后重跑全包
PASS，未改动门禁或生产代码）；新增 3 项基准 3×5 PASS，B/op 与 allocs/op
稳定（本地 ICMP 基准 B/op 在 65,900–65,909 间波动，allocs/op 恒为 8），
数字与判读见 `docs/benchmarks.md` §45。

### 3.28 P55 shaper 跨包契约补齐、CLI 整形数据面与包级基准（2026-12-19）

分支 `p55-par-contract`，基于 `origin/main@6f9fba3`；只新增契约测试、基准与
文档，不改生产代码。P54 已落地 `internal/queue/shaper`、配置→注册表契约、
CLI 挂载测试与 `forward` 出口 timer 包级测试，但缺少一条把“配置 → 注册表 →
真实 `forward.Engine.Run` 出口 owner + `stats.Collector`”串起来并用虚拟时钟
断言精确 deadline/超桶丢弃/关闭排空的跨包契约，也没有覆盖 CLI `runDataplane`
在真实 egress timer 下确实延迟第二包的端到端数据面契约。本轮补齐这两条边界，
为 shaper 的入出队、阻塞出队与 `NextDeadline` 新增 3 项包级基准，并修复 P54
并行合并遗留的重复 §3.24、丢失的 shaper 小节与 §4 过期表述。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractShaperForwardRunDeadlineDropsAndClose` | `config.Parse` 双接口/双路由与 `queues[1]`（`shaper`、`limit=8`、`rate=800`、`burst=35b`）→ `queue.Registry` 构造真实 `shaper` 并挂到 tun1；虚拟时钟 1,000 ns 下首个 31 B IPv4/UDP 同步立即写出，第二包入队后 `Run` 出口 owner 布防 `NextDeadline` 定时器，269,999,999 ns 不写、270,000,000 ns 精确写出；两包 TTL=63、IPv4/UDP 校验和与 payload 保持；36 B 超桶包消耗并记 `exceeds_burst`，快照为 2 包/62 B/1 drop/0 backlog 且 `Reason` 精确；再入队一个阻塞包后取消 `Run` + `Close`，快照为 3 包/93 B/1 drop/0 backlog、设备仅 2 次写且 `pool.Outstanding()==0` |
| `TestContractDataplaneShaperDelaysSecondForwardedUDP` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=shaper`、`limit=8`、`rate=800`/`burst=35b`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=shaper,limit=8)`、启动行含 `queues=1`；tun0 注入首个 31 B IPv4/UDP 立即从 tun1 写出，第二包经真实 egress timer 延迟 ≥180 ms（理论 270 ms，容差为调度留余量）后写出；两包 TTL=63、IPv4/UDP 校验和与 payload 保持，tun0 无写；SIGTERM 退出 0、stderr 空、两设备关闭且 stdout 含 `data plane stopped (signal:terminated)` |
| `BenchmarkShaperEnqueueDequeue` / `BenchmarkShaperBlockedDequeue` / `BenchmarkShaperNextDeadline` | 新增 3 项 `internal/queue/shaper` 包级基准（各 3 轮 × 5 样本）：1 Gbit/s + 64 KiB 桶下池化取包/拷贝/入队/出队/归还合并中位数 **123.1 ns/op、104 B/op、2 allocs/op**；800 bits/s + 64 B 桶满桶首包后，第二包 64 B 被阻塞的 `Dequeue(0)` 返回 nil 为 **3.803 ns/op、0 B/op、0 allocs/op**；同一阻塞队列 `NextDeadline(0)` 精确返回 640,000,000 ns 为 **5.922 ns/op、0 B/op、0 allocs/op**；方法与边界见 `docs/benchmarks.md` §47 |
| 文档与编号校正 | 恢复被 P54 合并冲突覆盖的 `shaper` 小节并顺延为 §3.26，把重复的 P53 分片重组 §3.24 顺延为 §3.25、P54-par §3.25 顺延为 §3.27、本轮新增为 §3.28；§4 移除“CLI 尚未自动挂载 queues[]”等过期表述并补 shaper 已固定边界；`docs/benchmarks.md` 新增 §47 并把“相关报告与入口”顺延为 §50；同步 README、docs/README、CONFIG、DEPLOYMENT 与 CHANGELOG 引用 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractShaperForwardRunDeadlineDropsAndClose$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneShaperDelaysSecondForwardedUDP$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test ./bench -run '^TestDataPlaneMedianGate$' -count=1
go test ./internal/config -count=1
go test ./... -count=1 -p 1
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkShaperEnqueueDequeue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkShaperBlockedDequeue$' -benchmem -benchtime=2s -count=5
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkShaperNextDeadline$' -benchmem -benchtime=2s -count=5
```

结果：2 条新增顶层契约测试 PASS（CLI 用例约 0.29 s，真实整形延迟符合预期）；
`gofmt -l .` 无输出，`go build ./...` 与 `go vet ./...` 通过；`-race
./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward`
PASS；`go test ./bench -run '^TestDataPlaneMedianGate$' -count=1`（55.6 s）与
`go test ./internal/config -count=1` PASS；`go test ./... -count=1 -p 1` 全包
PASS。3 项新基准 3×5 PASS，B/op 与 allocs/op 在 15 个样本内分别稳定为
104/2、0/0、0/0，数字与判读见 `docs/benchmarks.md` §47。`conntrack`/`nat`/
`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

### 3.29 P55 flow-fair DRR 出口整形队列 `fair` 与 FlowHash 标注（2026-12-19）

分支 `p55-next`，基于 `origin/main@6f9fba3`（原文为 §3.26；P55-par 合并
`04032bb` 覆盖后由 P56 依据 `2446d56` 恢复并顺延为 §3.29，P56 补测见 §3.30）。在 P54 token-bucket `shaper` 之上
新增 `internal/queue/shaper/fair.go`：按 `pkt.Buffer.Meta.FlowHash` 分流到
per-flow FIFO，以 deficit round robin 在活跃 flow 间轮转并共享同一个字节 token
bucket；`forward.Engine.Ingest`（重组后）与 `Engine.Send` 用无分配 FNV-1a 对
IPv4/IPv6 5 元组（TCP/UDP 端口、ICMP/ICMPv6 type/code/id）标注非零 `FlowHash`。
配置层接受 `fair` kind，CLI 注册 `shaper.RegisterFair` 并自动挂载 `fair`；
`shaper` 原行为与 `tuncake` stub 失败边界不变。

| 契约测试/基准 | 固定行为 |
|---|---|
| `TestNewFairConfigValidation`、`TestFairRegistry` | `raw.rate` 必填，`burst` 默认 65536 字节，`flows` 默认 256（1..4096）、`quantum` 默认 1500（1..65535）、`flow_limit` 默认 0（0..`limit`）；未知/重复/空 key、负数 limit、非法值与 nil registry 返回 `ErrInvalidConfig`/`ErrInvalidFactory`/`ErrDuplicateKind`；注册表规范化 kind 构造 `*shaper.Fair` 与 `BatchDequeuer` |
| `TestFairDRRRoundRobinAndBatch`、`TestFairDRRServesSmallFlowBeforeLargeHead` | 两个活跃 flow 在 quantum=2 下按 A/B 轮转直到 B 排空再由 A 按到达序排空；5 字节队头无法被单个 quantum 覆盖时先服务另一 flow 的 2 字节报文；`DequeueBatch` 受 `max` 与 `cap(dst)` 限制并保持 DRR 顺序；统计/池平衡正确 |
| `TestFairSharedRateLimitAndDeadline`、`TestFairDropsOversizedFullAndNil`、`TestFairFlowLimitAndFlowTableDrops` | 800 bits/s、30 字节桶下首包 29 字节发送，次包需 280 ms，`NextDeadline` 精确等于 `280000000`；`exceeds_burst`/`nil_buffer`/`queue_full`/`flow_full`/`flow_table_full` 各自丢弃并回收缓冲（无泄漏） |
| `TestFairCloseDrainsAndRejects` | `Close` 无视 token 排空全部 flow 并归还池且幂等；关闭后入队返回 `ResultClosed` 并消费/回收包，`Dequeue`/`NextDeadline`/`DequeueBatch` 均为空 |
| `TestFlowHashStablePerFiveTuple`、`TestIngestAnnotatesFlowHashForFairQueue` | 同一 IPv6/IPv4 5 元组不同 payload 的 `FlowHash` 相同且非零，源/目的端口变化产生不同 hash；`forward.Engine.Ingest` 入队前标注该 hash，`fair` 队列实际收到 3 个包与 2 个不同 flow hash |
| `TestRunEgressLoopHonorsFairDeadline` | 虚时钟下 `forward.Engine.Run` 的 egress owner 用 `NextDeadline` 定时 270 ms 唤醒 `fair` 出队，延迟包内容/端口正确，快照含 2 包/62 字节/0 drop |
| `TestContractConfigQueuesFeedFairRegistry` | `config.Parse` 接受 `" Fair "` 并归一化为 `fair`，raw 参数透传到注册表构造 `*shaper.Fair`；非法 raw 返回 `ErrInvalidConfig`；配置驱动的 DRR 顺序、共享桶 deadline、关闭回收均成立 |
| `TestRunDataplaneMountsFairQueue`、`TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen` | CLI 启动注册并挂载 `fair`，写 `queue.attach(kind=fair, limit=12)` 与 `queues=1`；缺 rate/坏 rate/flows=0 在打开设备前以 `exit 1`/`stage=queue` 失败，无 `iface.open`/`queue.attach` 且刷新 `trace.stop` |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./internal/queue/shaper ./internal/config ./internal/forward ./internal/contracts ./cmd/fwdstack -count=1 -race
go test ./... -count=1 -p 1
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
git diff --check
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check`
通过；目标 5 包 `-race` 全 PASS；`go test ./... -count=1 -p 1` 全包 PASS（`bench`
103.487s）；示例配置 `-check-config` 输出 `fwdstack: configuration OK`。


### 3.30 P56 fair 跨包/CLI 契约补齐、4 项包级基准与编号修复（2026-12-19）

分支 `p56-par-contract`，基于 `origin/main@04032bb`；只新增契约测试、基准与
文档，不改生产代码。P55-next 已在 `2446d56` 实现 flow-fair DRR 出口整形队列
`fair`（包级测试、`forward` FlowHash 标注与 CLI 挂载测试均存在），但后续
P55-par 合并覆盖了 `fair` 历史小节且 `docs/benchmarks.md` 无 fair 基准；缺少
把 `config.Parse` → `queue.Registry` 构造 `*shaper.Fair` → `forward.Engine.Run`
+ `clock.VirtualClock` + `stats.Collector` 串起来的跨包契约，以及 CLI
`runDataplane` 真实 timer 下 DRR 轮转（而非 FIFO）的数据面契约。本轮恢复
`fair` 历史小节为 §3.29，新增 §3.30 与 2 条顶层契约、4 项 fair 包级基准，
并同步编号（`docs/benchmarks.md` 相关报告与入口顺延为 §50）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFairForwardRunDRRDeadlineDropsAndClose` | `config.Parse` 双接口/双路由与 `queues[1]`（`fair`、`limit=6`、`raw.rate=800`、`burst=35b`、`flows=2`、`quantum=31`、`flow_limit=2`）→ `shaper.RegisterFair` 注册表构造 `*shaper.Fair` 且实现 `BatchDequeuer` → `forward.New`/`AddInterface`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；FlowHash 由 `Ingest` 按 5 元组标注，首包 A01 同步立即写出；随后入队 B01/A02/B02/A03（flow A/B 各 2 包）保持 backlog；在 Run 前 A04 记 `flow_full`、C01 记 `flow_table_full`、36 B 包记 `exceeds_burst`（均返回 `VerdictDrop` 并归还池）；快照为 5 包/155 B/3 drop/backlog 4 包/124 B 且各 Reason=1；Run 后出口 owner 布防虚拟 deadline，B01 在 270 ms 精确写出，A02/B02/A03 各在 +310 ms 写出（每个 deadline 前 1 ns 不写、到达写 1 包），DRR 顺序 B/A 交替；写出包 TTL=63、IPv4/UDP 校验和与 payload/端口保持；再入队阻塞 D01、取消 Run 并 `Close`，最终 6 包/186 B/3 drop/0 backlog、设备 5 次写、`pool.Outstanding()==0` |
| `TestContractDataplaneFairDRRRoundRobin` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=fair`、`limit=8`、`rate=800`/`burst=35b`/`flows=4`/`quantum=31`/`flow_limit=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=fair,limit=8)` 且启动行含 `queues=1`；tun0 注入首个 31 B IPv4/UDP 立即从 tun1 写出，随后同 flow A 的 A02/A03 与 flow B 的 B01 入队，首个延迟包经真实 egress timer 至少等 180 ms（理论 270 ms）后写出，输出顺序为 A2/B1/A3（DRR 交替而非 FIFO A2/A3/B1）；4 包均 31 B、TTL=63、IPv4/UDP 校验和与 payload/端口保持，tun0 无写；SIGTERM 退出 0、stderr 空、stdout 含 `data plane stopped (signal:terminated)` 且两设备关闭 |
| `BenchmarkFairEnqueueDequeue` / `BenchmarkFairDRRRoundRobin` / `BenchmarkFairBlockedDequeue` / `BenchmarkFairNextDeadline` | 新增 4 项 `internal/queue/shaper` fair 包级基准（各 3 轮 × 5 样本）：1 Gbit/s + 64 KiB 桶下单包单 flow 池化入出队合并中位数 **257.6 ns/op、192 B/op、4 allocs/op**；同桶 quantum=64 B 下 A/A/B/B 入队强制 A/B/A/B 出队 **944.4 ns/op、624 B/op、14 allocs/op**；800 bits/s + 64 B 桶耗尽后阻塞 `Dequeue(0)` 返回 nil 为 **5.174 ns/op、0 B/op、0 allocs/op**；同状态 `NextDeadline(0)` 精确 640,000,000 ns 为 **7.537 ns/op、0 B/op、0 allocs/op**；方法与边界见 `docs/benchmarks.md` §48 |
| 文档与编号修复 | 从 `2446d56` 恢复 P55 `fair` 历史小节并顺延为 §3.29，本轮新增 §3.30；同步顶部历史、§1 fair 契约/CLI 行与 §4 边界；`docs/benchmarks.md` 新增 §48 并把“相关报告与入口”顺延为 §50；修复 README、docs/README、CONFIG、DEPLOYMENT、CHANGELOG 中 fair 章节引用与旧 §48 引用，避免把 fair 误指向 §3.26（`shaper`） |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractFairForwardRunDRRDeadlineDropsAndClose$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneFairDRRRoundRobin$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkFair(EnqueueDequeue|DRRRoundRobin|BlockedDequeue|NextDeadline)$' -benchmem -benchtime=2s -count=5
go test ./... -count=1 -p 1
git diff --check
```

结果：2 条新增顶层契约测试 PASS（contracts 0.03 s；CLI 0.92 s，真实 DRR 延迟
符合预期）；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与
`git diff --check` 通过；目标 4 包 `-race` PASS；4 项 fair 基准 3×5 PASS，B/op
与 allocs/op 在 15 个样本内分别稳定为 192/4、624/14、0/0、0/0，数字与判读见
`docs/benchmarks.md` §48；`go test ./... -count=1 -p 1` 全包 PASS。
`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

### 3.31 P56 多 band 严格优先级整形队列 `prio` 与 DSCP/ECN 标注（2026-12-19）

分支 `p56-next`，基于 `origin/main@04032bb`（原文为 §3.29；P56-par 合并
`3f041bd` 覆盖后由 P57 依据 `ff48d67` 恢复并顺延为 §3.31，P57 补测见 §3.32）。
在 P55 `fair` 之上新增
`internal/queue/shaper/prio.go`：按 `pkt.Buffer.Meta.DSCP` 将报文映射到
1..8 个 band（默认 4），band 0 最高、同 band FIFO、所有 band 共享总 limit
与同一个 millibit 字节 token bucket；`forward.Engine.Ingest`（IPv4/IPv6 重组
完成后）与 `Engine.Send` 从解析后的 IP 首部标注 `Meta.DSCP` 与 `Meta.ECN`。
配置层接受 `prio` kind，CLI 注册 `shaper.RegisterPrio` 并自动挂载；`prio`
参数错误在打开设备前以 `stage=queue` 失败。`tuncake` 仍是 stub，`prio`
不含 AQM/ECN 标记。

| 契约测试 | 固定行为 |
|---|---|
| `TestNewPrioConfigValidation`、`TestPrioRegistry` | `raw.rate` 必填且同 `shaper` 语法，`burst` 默认 65536 字节，`bands` 默认 4（1..8），`dscp` 支持 `"46=0,34=1,8 = 2"` 与重复/越界拒绝，`default_band` 默认 `bands-1`；未知/重复/空 key、负 limit 与非法值返回 `ErrInvalidConfig`；注册表规范化 kind 构造 `*shaper.Prio` 与 `BatchDequeuer` |
| `TestPrioStrictPriorityAndBatch`、`TestPrioBandCompactionKeepsFIFO` | band 0 按 FIFO 先于 band 1，再先于默认最低 band；`DequeueBatch` 受 `max` 与 `cap(dst)` 限制并保持严格优先级/FIFO 顺序；单 band 140 包出队触发头指针压缩后仍精确保序且统计正确 |
| `TestPrioSharedBucketDeadline`、`TestPrioDropsFullOversizedNilAndClosed` | 800 bits/s、30 字节桶下最高优先级 29 字节包立即出队，低优先级 29 字节包不得绕过空桶，`NextDeadline(0)=280000000`，279,999,999 ns 仍 nil、280,000,000 ns 精确放行；21 B 超桶包记 `exceeds_burst`、nil 记 `nil_buffer`、满队列记 `queue_full` 并回收池 |
| `TestPrioCloseDrainsAllBands` | `Close` 无视令牌排空所有 band 并归还池且幂等，关闭后 `Enqueue` 返回 `ResultClosed` 并消费缓冲，`Dequeue`/`NextDeadline`/`DequeueBatch` 为空 |
| `TestContractConfigQueuesFeedPrioRegistry` | `config.Parse` 接受 `" Prio "` 并归一化为 `prio`，raw 参数经注册表构造 `*shaper.Prio`；配置驱动 band 0→1→default 的严格优先级批量顺序、共享桶 deadline 与关闭回收全部成立；非法 raw 返回 `ErrInvalidConfig` |
| `TestIngestAndSendAnnotateTrafficClassForPrioQueue` | `Ingest` 与 `Send` 分别把 IPv4/TOS 中的 DSCP=46/ECN=1 与 DSCP=34/ECN=2 标注到入队 buffer 元数据，出站 line-format 首部保持对应 DSCP/ECN，2 包全部写出且池无泄漏 |
| `TestRunDataplaneMountsPrioQueue`、`TestRunDataplanePrioInvalidRawFailsBeforeDeviceOpen` | CLI 启动注册并挂载 `prio`，写 `queue.attach(kind=prio, limit=12)` 与 `queues=1`；缺 rate、坏 rate、bands=0、dscp 越界在打开设备前以 `exit 1`/`stage=queue` 失败，无 `iface.open`/`queue.attach` 且刷新 `trace.stop` |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./internal/queue/shaper ./internal/config ./internal/forward ./internal/contracts ./cmd/fwdstack -count=1 -race
go test ./... -count=1 -p 1
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
git diff --check
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check`
通过；目标 5 包 `-race` 全 PASS；`go test ./... -count=1 -p 1`
全包 PASS；示例配置 `-check-config` 输出 `fwdstack: configuration OK`。

### 3.32 P57 prio 跨包/CLI 契约补齐、4 项包级基准与编号修复（2026-12-20）

分支 `p57-par-contract`，基于 `origin/main@3f041bd`；只新增契约测试、基准与
文档，不改生产代码。P56-next 已在 `ff48d67` 实现多 band 严格优先级整形队列
`prio`（包级测试、`forward` DSCP/ECN 标注与 CLI 挂载测试均存在），但后续
P56-par 合并覆盖了 `prio` 历史小节且 `docs/benchmarks.md` 无 prio 基准；缺少
把 `config.Parse` → `queue.Registry` 构造 `*shaper.Prio` → `forward.Engine.Run`
+ `clock.VirtualClock` + `stats.Collector` 串起来的跨包契约，以及 CLI
`runDataplane` 真实 timer 下严格优先级（而非 FIFO）的数据面契约。本轮恢复
`prio` 历史小节为 §3.31，新增 §3.32 与 2 条顶层契约、4 项 prio 包级基准，
并同步编号（`docs/benchmarks.md` 新增 §49，相关报告与入口顺延为 §50）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractPrioForwardRunStrictPriorityDeadlineDropsAndClose` | `config.Parse` 双接口/双路由与 `queues[1]`（`prio`、`limit=4`、`raw.rate=800`、`burst=35b`、`bands=2`、`dscp=46=0`、`default_band=1`）→ `shaper.RegisterPrio` 注册表构造 `*shaper.Prio` 且实现 `BatchDequeuer` → `forward.New`/`AddInterface`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；`Ingest` 从 IPv4 TOS 标注 DSCP/ECN，首包 DSCP 46（h01）同步立即写出；36 B 包记 `exceeds_burst`（返回 `VerdictDrop` 并归还池）；随后按 低/高/低/高 入队 l01/h02/l02/h03 占满 limit=4，再入队 l05 记 `queue_full`；快照为 5 包/155 B/2 drop/backlog 4 包/124 B 且各 Reason=1；Run 后出口 owner 布防虚拟 deadline，高优先级 H02 在 270 ms 精确写出，H03/L01/L02 各在 +310 ms 写出（每个 deadline 前 1 ns 不写、到达写 1 包），输出顺序 H02/H03/L01/L02（严格优先级而非 FIFO）；写出包 TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持；再入队阻塞 D01、取消 Run 并 `Close`，最终 6 包/186 B/2 drop/0 backlog、设备 5 次写、`pool.Outstanding()==0` |
| `TestContractDataplanePrioStrictPriorityForward` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=prio`、`limit=8`、`rate=800`/`burst=35b`/`bands=2`/`dscp=46=0`/`default_band=1`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=prio,limit=8)` 且启动行含 `queues=1`；tun0 注入首个 31 B IPv4/UDP 低优先级包立即从 tun1 写出，随后 低/高/高 三包入队，首个延迟包经真实 egress timer 至少等 180 ms（理论 270 ms）后写出，三包输出顺序为 高/高/低（严格优先级而非 FIFO 低/高/高）；4 包均 31 B、TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持，tun0 无写；SIGTERM 退出 0、stderr 空、stdout 含 `data plane stopped (signal:terminated)` 且两设备关闭 |
| `BenchmarkPrioEnqueueDequeue` / `BenchmarkPrioStrictPriority` / `BenchmarkPrioBlockedDequeue` / `BenchmarkPrioNextDeadline` | 新增 4 项 `internal/queue/shaper` prio 包级基准（各 3 轮 × 5 样本）：1 Gbit/s + 64 KiB 桶、4 band 默认分类下单包池化入出队合并中位数 **165.3 ns/op、112 B/op、3 allocs/op**；同桶 2 band 下 低/高/低/高 入队强制 高/高/低/低 出队 **718.6 ns/op、464 B/op、12 allocs/op**；800 bits/s + 64 B 桶耗尽后阻塞 `Dequeue(0)` 返回 nil 为 **4.939 ns/op、0 B/op、0 allocs/op**；同状态 `NextDeadline(0)` 精确 640,000,000 ns 为 **7.436 ns/op、0 B/op、0 allocs/op**；方法与边界见 `docs/benchmarks.md` §49 |
| 文档与编号修复 | 从 `ff48d67` 恢复 P56 `prio` 历史小节并顺延为 §3.31，本轮新增 §3.32；同步顶部历史、§1 prio 契约/CLI 行与 §4 边界；`docs/benchmarks.md` 新增 §49 并把“相关报告与入口”顺延为 §50；同步 README、docs/README、CONFIG、DEPLOYMENT 与 CHANGELOG 引用 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractPrioForwardRunStrictPriorityDeadlineDropsAndClose$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplanePrioStrictPriorityForward$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkPrio(EnqueueDequeue|StrictPriority|BlockedDequeue|NextDeadline)$' -benchmem -benchtime=2s -count=5
go test ./... -count=1 -p 1
git diff --check
```

结果：2 条新增顶层契约测试 PASS（contracts 0.03 s；CLI 1.55 s，真实延迟符合预期）；
`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check`
通过；目标 4 包 `-race` PASS；4 项 prio 基准 3×5 PASS，B/op 与 allocs/op 在
15 个样本内分别稳定为 112/3、464/12、0/0、0/0，数字与判读见
`docs/benchmarks.md` §49；`go test ./... -count=1 -p 1` 全包 PASS。
`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

### 3.33 P58 fair 阈值 ECN 标记（2026-12-20）

分支 `p58-next`，基于 `origin/main@90087e2`。在 P57 `prio` 阈值 ECN 标记
（§3.32）与 P55 flow-fair DRR 整形队列 `fair`（§3.29）基础上，把共享
`markECN`（原 `markPrioECN`，`internal/queue/shaper/ecn.go`）扩展到 `fair`：
`Fair` 新增可选 raw 参数 `ecn_threshold`（共享总排队包数阈值）与
`flow_ecn_threshold`（DRR 选中 flow 的排队包数阈值），均为整数 0..`limit`，
默认 0 关闭；`Dequeue` 在共享令牌足够后、弹出选中 flow 队头前判断
`ecn_threshold > 0 && count >= ecn_threshold` 或
`flow_ecn_threshold > 0 && f.count >= flow_ecn_threshold`（计数包含即将出队的
包），任一成立且报文为 ECT(0)=2/ECT(1)=1 时改写为 CE=3，同步 `Meta.ECN`、
重算 IPv4 首部校验和或改写 IPv6 traffic class ECN 位并保留 DSCP；实际转换
计入 `Fair.Stats().ECNMarks` 并透出到 `forward` 队列快照。令牌不足返回 nil、
Not-ECT、已 CE 与畸形包均不标记不计数；两个阈值均为 0 时默认行为、DRR
顺序、共享桶、`NextDeadline`、丢弃原因与 `Close` 排空回收保持不变；`fair`
仍不做 AQM 丢弃，`shaper` 仍不含 ECN 标记。`NewFair` 校验两个阈值为
0..`limit` 整数，CLI 与 `fair` 注册表同步拒绝非法值（打开设备前
`stage=queue`）。

| 契约测试 | 固定行为 |
|---|---|
| `TestNewFairConfigValidation` | 默认 `ecnThreshold`/`flowECNThreshold` 均为 0；接受合法 raw 值并解析到 `Fair`；两参数负数、超 `limit` 与非整数均返回 `ErrInvalidConfig`；未知/重复/空 raw 键仍拒绝 |
| `TestFairECNThresholdMarkingIPv4AndIPv6` | 共享阈值 3 下，两个 flow 合计 3 包，仅首包在成功出队时由 ECT(0) 标为 CE 并保持 DSCP 10、更新 `Meta.ECN=3` 与 IPv4 校验和，剩余两包低于阈值保持原 ECN；`ECNMarks=1`；两阈值均为 0 时同形包不变且 `ECNMarks=0` |
| `TestFairFlowECNThresholdBlockedAndMalformed` | 单流阈值 2 只按选中 flow 包数判断：共享队列 3 包时仅 flow 1 首包被标记，第二包与单包 flow 2 保持；令牌不足的 `Dequeue(0)` 返回 nil 且不标记不计数，`NextDeadline(0)=280000000`，在精确 280,000,000 ns 成功出队时才标记 ECT(0)→CE；IPv6 ECT(1) 保持 DSCP 46 并标 CE；单字节畸形包原样出队不改写 `Meta.ECN`、不计入 `ECNMarks` |
| `TestForwardFairQueueMarksECTOnCongestion` | `forward.Engine` 挂载 `NewFair`（`flow_ecn_threshold=1`，共享阈值 8 不触发）：`Ingest` 与 `Send` 三包经真实转发路径出队，IPv4 ECT(0)→CE、ECT(1)→CE 且 DSCP 分别保持 46/34，IPv4 首部校验和有效，Not-ECT 保持 0；`fair.Stats()` 为 3 包/0 drop/0 backlog/`ECNMarks=2`，`Snapshot().Queues[1].ECNMarks=2`，池无泄漏 |
| CLI 配置 → fair 队列挂载 | `TestRunDataplaneMountsFairQueue` 在 fair mount 配置中加入 `ecn_threshold`/`flow_ecn_threshold` 合法 raw 值；`TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen` 覆盖两阈值负值与非整数（并在超 `limit` 场景）在打开设备前以 `exit 1`/`stage=queue` 失败且无 `iface.open`/`queue.attach` |
| `TestContractConfigQueuesFeedFairRegistry` | `config.Parse` fair raw 保留 `ecn_threshold=4`/`flow_ecn_threshold=2` 并透传到注册表构造 `*shaper.Fair`；`flow_ecn_threshold` 超 `limit` 的注册表构造返回 `ErrInvalidConfig` |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./internal/queue/shaper ./internal/config ./internal/forward ./internal/contracts ./cmd/fwdstack -count=1 -race
go test ./... -count=1 -p 1
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
git diff --check
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check`
通过；目标 5 包 `-race` 全 PASS；`go test ./... -count=1 -p 1` 全包 PASS；
示例配置 `-check-config` 输出 `fwdstack: configuration OK`。

## 4. 未覆盖边界

- P51 已落地 `forward.Engine` 的解析/重组/本地/转发/路由总顺序与 CLI UDP 数据面（§3.22），P52 补上 IPv6 分片重组入站路径（§3.23），P53 固定配置/路由 → `Ingest` 的 IPv4/IPv6 乱序分片转发、本地 UDP 交付/回包、IPv4 重叠冲突拒绝与 `hostpath`+native 本地 TCP 终结实路径（§3.25），P54 固定 token-bucket `shaper` 与出口 deadline 调度（§3.26）、补全库级本机 TCP 完整流/未分片 IPv6 本地/错误边界/CLI IPv6 数据面（§3.27），P55 补齐 `shaper` 在 `forward.Engine.Run` 精确 deadline 唤醒/超桶丢弃/关闭排空与 CLI 真实整形转发契约（§3.28），并行补齐 `fair` 流公平 DRR 队列/FlowHash/CLI 挂载（§3.29），P56 固定 `fair` 经 `forward.Engine.Run` 虚拟时钟 DRR/deadline/flow 与桶上限丢弃/关闭排空及 CLI 真实 DRR 转发契约（§3.30），P57 恢复并固定 `prio` 经 `forward.Engine.Run` 虚拟时钟严格优先级/deadline/丢弃/关闭排空及 CLI 真实严格优先级转发契约（§3.31/§3.32）；但 `forward` 的 conntrack/NAT 运行路径仍由 stub 占位，完整的“有状态 NAT + 出口队列 + NAT 后校验和改写”尚无端到端契约。
- `conntrack`/`nat` 是 stub：§3.21 已固定配置归一化到 typed 规则的映射、`Tuple.Reverse`/`IsZero`、NAT 零 `Stats` 与未实现入口的显式失败，但 NAT 校验和改写、连接表查找/更新/GC 与端口耗尽仍没有可执行契约。
- `queue/tuncake` 仍是 stub：FIFO、`shaper`、`fair`、`prio` 与注册表已可用并有 §3.18/§3.26/§3.29/§3.31/§3.33 包级契约、§3.19 配置→队列跨包契约与 §3.21 配置 `queues[]` → FIFO → `stats.Collector` 快照契约；CLI 自 P53 起自动创建并挂载 `fifo`/`shaper`/`fair`/`prio`（§3.24、§3.29、§3.31、§3.33），P54 另补挂载 FIFO 的转发基准（`BenchmarkForwardIngestUDPWithQueue`），P55 固定 `shaper` 经 `Run` 与 CLI 数据面的真实整形延迟并补 3 项 shaper 基准（§3.28），P56 固定 `fair` 经 `Run` 与 CLI 的真实 DRR 转发并补 4 项 fair 基准（§3.30），P57 固定 `prio` 经 `Run` 与 CLI 的真实严格优先级转发并补 4 项 prio 基准（§3.31/§3.32），P58 为 `fair`/`prio` 增加阈值 ECN CE 标记（§3.33/§3.32）；`prio`/`fair` 仍不做 AQM 丢弃，`shaper` 不含 ECN 标记，均不含多队列或 tun-cake 语义，tuncake 待公共 facade 且仍返回 `ErrNotImplemented`。
- `portmap`、`queue/tuncake` 与 gVisor adapter 仍是 stub：§3.21 已固定配置 `port_map` → `portmap.Spec`、`tcpterm/native` 配置构造与空匹配，以及 gVisor/portmap 未实现入口的显式失败；`hostpath`、`stats`、`clock` 已有包级实现和契约（§3.20），P51 起已接入 `forward` 数据面循环，P53 固定 `hostpath`+native 经 `forward` 的本地 TCP 拦截/转发/坏校验和拒绝边界（§3.25），P54 固定库级完整本地 TCP 流（§3.27）与 `shaper` 整形/egress deadline 调度（§3.26），P55 补齐 `shaper` 跨包与 CLI 实路径（§3.28）并固定 `fair` 流公平 DRR 队列/CLI 挂载（§3.29），P56 补齐 `fair` 跨包与 CLI DRR 实路径（§3.30），P57 恢复并补齐 `prio` 跨包与 CLI 严格优先级实路径（§3.31/§3.32），P58 补齐 `fair` 阈值 ECN 标记的包级/`forward`/CLI 参数校验边界（§3.33）；但 CLI 数据面仍只装配 `forwarding=udp`（未接 TCP 终结），portmap 运行路径也未接入。
- Wintun 契约在 Linux 上验证配置/包边界，P46 起 `smoke-xplat.sh` 还会校验 windows/amd64 产物身份并编译 Windows 平台/Wintun 契约测试二进制；真实 DLL、适配器创建和权限仍由 Windows runner 验收。Android 真机上的 `VpnService.establish()` 网络切换同样由设备/模拟器验收，共享 fd 生命周期契约已在 linux/android 构建中执行。
- darwin 本轮只固定 TCP/UDP 数据面语义，未实现 `tun_darwin`/NetworkExtension，因此没有真实 macOS TUN 收发契约；macOS CI 运行 `go test -short`，网络扩展/权限仍属后续工作。
- P64 续记（§14）已把 `fair`/`prio` 的阈值 ECN 从 IPv4 扩到 IPv6 经
  `config.Parse` → `queue.Registry` → `forward.Engine.Run` 的跨包路径与 CLI
  `runDataplane` 数据面，并把 `queue.BatchDequeuer` 与阈值 ECN、token 桶阻塞、
  DRR 轮转、严格优先级组合固定为契约；同时固定 CLI 对“跨 kind raw 参数”在
  打开设备前的 `stage=queue` 拒绝。仍未覆盖：`DequeueBatch` 经
  `forward.Engine.Run` egress owner 的批量出队路径（引擎当前逐包 `Dequeue`）、
  `drop_interval` 与 `fair`/`prio`/`shaper` 的组合（该旋钮仅 `fifo` 支持）、
  AQM 与 `flow_limit`/`flow_drop_threshold` 在 IPv6 下的交互，以及上面列出的
  conntrack/NAT/portmap/tuncake/gVisor stub 边界。

## 5. P59 续记：shaper 阈值 ECN 标记（§3.34，2026-12-20）

分支 `p59-next`，基于 `origin/main@850767c`（P58 `fair` 阈值 ECN 契约合并后）。
本轮在 P57 `prio`、P58 `fair` 阈值 ECN 标记基础上，把共享 `markECN`
（`internal/queue/shaper/ecn.go`）接入最基础的 token-bucket 整形队列
`shaper`：`Shaper` 新增可选 raw 参数 `ecn_threshold`，为整数 `0..limit`，
默认 0 关闭；`Dequeue` 在共享令牌足够支付队头包后、弹出队头前判断
`s.ecnThreshold > 0 && s.count >= s.ecnThreshold`（计数包含即将出队的包），
命中且报文为 ECT(0)=2/ECT(1)=1 时改写为 CE=3，同步 `Meta.ECN` 并重算 IPv4
首部校验和或改写 IPv6 traffic class ECN 位，DSCP 保持。仅实际转换使
`Shaper.Stats().ECNMarks` 与转发队列快照 `ECNMarks` 加一；令牌不足返回 nil、
默认阈值 0、Not-ECT、已 CE 与畸形包均不标记不计数；FIFO 顺序、token bucket
精确 `NextDeadline`、丢弃原因（`queue_full`/`exceeds_burst`/`nil_buffer`/
`closed`）与 `Close` 排空回收保持不变，`shaper` 仍不做 AQM 丢弃。`New` 校验
`ecn_threshold` 为 `0..limit` 整数，CLI 与注册表在打开设备前以
`stage=queue` 拒绝非法值。

| 契约测试 | 固定行为 |
|---|---|
| `TestNewShaperECNThresholdValidation` | 默认阈值 0、合法值 4 与上界 `limit=8` 解析到 `Shaper.ecnThreshold`；负数、超 `limit`、非整数与空值均返回 `ErrInvalidConfig`；`shaper.Register` 构造 `*Shaper` 并透传/拒绝阈值 |
| `TestShaperECNThresholdMarkingIPv4AndIPv6` | 阈值 3 下 3 包 FIFO：首包出队时 `count=3` 由 ECT(0) 标为 CE 并保持 DSCP 10、更新 `Meta.ECN=3` 与 IPv4 校验和，后两包低于阈值保持原 ECN；`ECNMarks=1`；阈值 0 同形包不变且 0 marks；阈值 1 下 Not-ECT/已 CE 保持不变，ECT(0)/ECT(1) 标 CE 计 2 marks；IPv6 ECT(1) 保持 DSCP 46 标 CE，单字节畸形包原样出队不改 `Meta.ECN`、不计数 |
| `TestShaperECNThresholdBlockedAndDeadline` | 800 bits/s、30 B 桶、阈值 1、29 B 报文：首包 Not-ECT 立即出队不改写；第二包令牌不足 `Dequeue(0)` 返回 nil 且不标记不计数，`NextDeadline(0)=280000000`，279,999,999 ns 仍 nil，280,000,000 ns 成功出队时才把 ECT(0) 标为 CE；`ECNMarks=1` |
| `TestForwardShaperQueueMarksECTOnCongestion` | `forward.Engine` 挂载 `shaper.New`（`ecn_threshold=1`）：`Ingest` 与 `Send` 三包经真实转发路径出队，IPv4 ECT(0)→CE、ECT(1)→CE 且 DSCP 保持 46/34，IPv4 首部校验和有效，Not-ECT 保持 0；`shaper.Stats()` 为 3 包/0 drop/0 backlog/`ECNMarks=2`，`Snapshot().Queues[1].ECNMarks=2`，池无泄漏 |
| `TestContractShaperECNThresholdForwardRunAndStats` | `config.Parse` 解析 `queues[1]` `kind=shaper`/`limit=4`/`rate=800`/`burst=35b`/`ecn_threshold=2` → `shaper.Register` 注册表构造 `*shaper.Shaper` 且实现 `BatchDequeuer` → `forward.New`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；首包 ECT(0) 在 `count=1 < 2` 时立即写出不变；4 个 FIFO 排队包（a01 ECT(0) DSCP 10、b01 Not-ECT、c01 ECT(1) DSCP 34、d01 ECT(1) DSCP 34）在虚拟 deadline 270 ms 后首包写出、其后每 310 ms 一包（每个 deadline 前 1 ns 不写、到达写 1 包），仅 a01（count 4）与 c01（count 2）标 CE，b01/d01 保持；写出 TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持；`shaper`/collector/engine 快照均为 5 包/155 B/0 drop/2 ECN marks，取消并 `Close` 后 backlog 0、`pool.Outstanding()==0` |
| `TestContractDataplaneShaperECNThresholdMarking` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=shaper`/`limit=8`/`rate=800`/`burst=35b`/`ecn_threshold=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=shaper,limit=8)` 且 stdout 含 `queues=1`；tun0 注入首包 31 B ECT(0) 立即由 tun1 写出不变，随后四包 FIFO 入队，首个延迟包经真实 egress timer 至少等 180 ms（理论 270 ms）后写出，输出顺序 i01/a01/b01/c01/d01，a01 与 c01 在阈值内标 CE、b01 与 d01 不标；5 包均 31 B、TTL=63、IPv4/UDP 校验和与 payload/端口保持，tun0 无写；SIGTERM 退出 0、stderr 空、两设备关闭 |
| CLI 配置 → shaper 队列挂载 | `TestRunDataplaneMountsShaperQueue` 在 shaper raw 中加入 `ecn_threshold: 4` 并验证挂载成功；`TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen` 覆盖 `ecn_threshold` 负值、非整数与超 `limit`，均在打开设备前以 `exit 1`/`stage=queue` 失败且无 `iface.open`/`queue.attach` |

## 6. P59 fair 阈值 ECN 跨包/CLI 契约补齐与 3 项包级基准（2026-12-20）

> 追加节：不改既有 §1–§4 与既有 §3.x 编号。分支 `p59-par-contract`，基于
> `origin/main@850767c`；只新增契约测试、包级基准与文档，不改生产代码。
> main 已合入 P58-next 的 `fair` 阈值 ECN 标记（`ecn_threshold` 共享总包数阈值
> 与 `flow_ecn_threshold` DRR 选中 flow 阈值，§3.33），并已有包级校验/标记、
> `forward` 集成、CLI 非法参数与配置→注册表用例，但仍缺少把
> `config.Parse` → `queue.Registry` 构造 `*shaper.Fair` → `forward.Engine.Run`
> + `clock.VirtualClock` + `stats.Collector` 串起来的双阈值跨包契约，以及 CLI
> `runDataplane` 真实 timer 下按阈值标记 CE 的数据面契约；`docs/benchmarks.md`
> 也没有 `fair` 阈值 ECN 路径数字（§48 只覆盖不带 ECN 标记的 fair 入出队/DRR/
> 阻塞/deadline，§50 只覆盖 prio ECN）。本轮补齐上述缺口，并把 3 项 fair ECN
> 基准追加为 `docs/benchmarks.md` §52（接续 main 现有最大 §51，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFairECNThresholdForwardRunAndStats` | `config.Parse` 双接口/双路由与 `queues[1]`（`fair`、`limit=5`、`rate=800`、`burst=35b`、`flows=2`、`quantum=31`、`ecn_threshold=5`、`flow_ecn_threshold=2`）→ `shaper.RegisterFair` 注册表构造 `*shaper.Fair` 且实现 `BatchDequeuer` → `forward.New`/`AddInterface`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；空队列即时首包 flow C（srcPort 40000）DSCP 46/ECT(0) 双阈值均未达（count=1、flow=1）保持 ECN 2 立即写出；随后 flow A（srcPort 40001）入 3 包、flow B（srcPort 40002）入 2 包（共 5 包占满 limit，A1 ECT(0)/A2 ECT(1)/A3 Not-ECT，B1 ECT(1)/B2 ECT(0)），DRR quantum=31 依次在 270 ms 与连续 310 ms 精确 deadline 写出 A1→B1→A2→B2→A3（各 deadline 前 1 ns 不写）：A1 在 (total=5,flow=3) 同时命中两阈值 ECT(0)→CE，B1 在 (4,2) 与 A2 在 (3,2) 仅由 per-flow 阈值命中 ECT(1)→CE，B2 在 (2,1) ECT(0) 保持 2、A3 在 (1,1) Not-ECT 保持 0；6 包均 31 B、TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持；`Fair.Stats`、`collector.Snapshot().Queues[1]` 与 `eng.Snapshot().Queues[1]` 均报 6 包/186 B/0 drop/3 `ECNMarks`/0 backlog（Run 前 0 marks/5 backlog/155 B），取消 + `Close` 后池零泄漏 |
| `TestContractDataplaneFairECNThresholdMarking` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=fair`、`limit=6`、`rate=800`/`burst=35b`/`flows=2`/`quantum=31`/`ecn_threshold=5`/`flow_ecn_threshold=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=fair,limit=6)` 且启动行含 `queues=1`；tun0 首包 flow C（srcPort 40000）DSCP 46/ECT(0) 低于双阈值立即从 tun1 写出且 ECN 保持 2，随后 flow A 三包/flow B 两包按 DRR 以 A1/B1/A2/B2/A3（非 FIFO A1/A2/A3/B1/B2）写出：A1 ECT(0)→CE、B1 与 A2 ECT(1)→CE（共享计数低于 5 后仅 per-flow 阈值 2 命中）、B2 ECT(0) 保持 2、A3 Not-ECT 保持 0；首延迟包经真实 timer 至少等 180 ms（理论 270 ms），6 包均 31 B、TTL=63、DSCP/ECN、IPv4/UDP 校验和与 payload/端口保持，tun0 无写；SIGTERM 退出 0、stderr 空、stdout 含 `data plane stopped (signal:terminated)` 且两设备关闭 |
| `BenchmarkFairECNMarkIPv4` / `BenchmarkFairECNMarkIPv6` / `BenchmarkFairECNBelowThreshold` | 新增 3 项 `internal/queue/shaper` fair ECN 包级基准（各 3 轮 × 5 样本）：1 Gbit/s + 64 KiB 桶、8 flows、quantum 1500，迭代 `now` 步进 1 ms，池化取包/拷贝 64 B 模板/入队/出队/归还并断言 `FlowHash=1`；`ecn_threshold=1` 下 IPv4 DSCP 46/ECT(0) 每次命中共享阈值标 CE，合并中位数 **327.1 ns/op**（192 B/op、4 allocs/op）；`ecn_threshold=2`、`flow_ecn_threshold=1` 下单包 shared count=1<2 但 flow count=1≥1，IPv6 DSCP 46/ECT(1) 经 flow 阈值标 CE，中位数 **335.0 ns/op**（192/4）；`ecn_threshold=2`、`flow_ecn_threshold=2` 下单 IPv4 ECT(0) 包 shared/flow 均 1<2 保持 2 且 `ECNMarks==0`，中位数 **261.8 ns/op**（192/4）；方法与边界见 `docs/benchmarks.md` §52 |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./internal/queue/shaper ./internal/forward ./internal/contracts ./cmd/fwdstack -count=1 -race
go test ./... -count=1 -p 1
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
git diff --check
```

结果：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check`
通过；目标 4 包 `-race` 全 PASS；`go test ./... -count=1 -p 1` 全包 PASS；
示例配置 `-check-config` 输出 `fwdstack: configuration OK`。
复验命令：

```sh
go test ./internal/contracts -run '^TestContractFairECNThresholdForwardRunAndStats$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneFairECNThresholdMarking$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkFairECN(MarkIPv4|MarkIPv6|BelowThreshold)$' -benchmem -benchtime=2s -count=5
go test ./... -count=1 -p 1
git diff --check
```

结果：2 条新增顶层契约测试 PASS（contracts 0.04 s；CLI 1.53 s，真实延迟符合预期）；
`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check` 通过；
目标 4 包 `-race` PASS；3 项 fair ECN 基准 3×5 PASS，B/op 与 allocs/op 在 15 个
样本内稳定为 192/4，合并中位数与范围见 `docs/benchmarks.md` §52；`go test ./... -count=1 -p 1`
全包 PASS。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

## 7. P60 续记：shaper IPv6 阈值 ECN 跨包/CLI 契约补齐与 3 项包级基准（2026-12-20）

> 追加节：不改既有 §1–§6 与既有 §3.x 编号；§4 关于 `shaper` 不含 ECN 标记的
> 旧描述已被 §5 的 P59 shaper 阈值 ECN 记录取代。分支 `p60-par-contract`，
> 基于 `origin/main@4e9b819`；只新增契约测试、包级基准与文档，不改生产代码。
> main 的 P59-next 已落地 `shaper` 共享队列阈值 `ecn_threshold`（§3.34/§5），
> 并已有包级 IPv4/IPv6 标记/阻塞 deadline 用例、IPv4 跨包 `Run` + collector
> 契约和 IPv4 CLI 真实 timer 契约；但 §5 尚未覆盖 IPv6 经
> `config.Parse` → `queue.Registry` → `*shaper.Shaper` → `forward.Engine.Run`
> + `clock.VirtualClock` + `stats.Collector` 的端到端阈值标记，也没有 IPv6 CLI
> `runDataplane` 真实 timer 下按阈值标 CE 的数据面契约。同时
> `docs/benchmarks.md` 尚无 shaper 阈值 ECN 数字（§47 只覆盖不带 ECN 的
> shaper，§50/§52 只覆盖 prio/fair ECN）。本轮补齐上述缺口，并把 3 项 shaper
> ECN 基准追加为 `docs/benchmarks.md` §53（接续现有最大 §52，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractShaperECNThresholdIPv6ForwardRunAndStats` | `config.Parse` 双 IPv6 接口/双路由与 `queues[1]`（`kind=shaper`、`limit=4`、`raw.rate=800`、`burst=53b`、`ecn_threshold=2`）→ `shaper.Register` 注册表构造 `*shaper.Shaper` 且实现 `BatchDequeuer` → `forward.New`/`AddInterface`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；49 B IPv6/UDP 包（40 IPv6 + 8 UDP + 1 payload）：空队列即时首包 i01（srcPort 40000）DSCP 46/ECT(0) 在 `count=1 < 2` 保持 ECN 2 立即写出；随后 4 个 FIFO 排队包 a01（40001，DSCP 10/ECT(0)）、b01（40002，DSCP 0/Not-ECT）、c01（40003，DSCP 34/ECT(1)）、d01（40004，DSCP 34/ECT(1)）占满 limit=4；53 B 桶首包后余 4 B，首个 49 B 排队包需 45 B=360 bit → 450 ms，其后每包需 49 B=392 bit → 490 ms，各精确虚拟 deadline 前 1 ns 不写、到达写 1 包，FIFO 依次写出 a01→b01→c01→d01；仅 a01（count=4）与 c01（count=2）命中阈值将 ECT 改写为 CE，b01 保持 Not-ECT 0、d01 在 count=1 保持 ECT(1) 1；5 包均 49 B、TTL=63、IPv6 源/目的地址、DSCP/ECN、IPv6 traffic class ECN 位（第二首部字节 bits 5:4）、UDP 源/目的端口、UDP 校验和与 payload 保持；`Shaper.Stats`、`collector.Snapshot().Queues[1]` 与 `eng.Snapshot().Queues[1]` 均报 5 包/245 B/0 drop/2 `ECNMarks`/0 backlog（Run 前 0 marks/4 backlog/196 B）；取消 + `Close` 后 final backlog 0 且 `pool.Outstanding()==0` |
| `TestContractDataplaneShaperECNThresholdIPv6Marking` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=shaper`、`limit=8`、`rate=800`/`burst=53b`/`ecn_threshold=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=shaper,limit=8)` 且 stdout 含 `queues=1`；tun0 注入首包 i01（49 B IPv6/UDP，DSCP 46/ECT(0)）由 tun1 立即写出且 ECN 保持 2；随后 a01（DSCP 10/ECT(0)）、b01（DSCP 0/Not-ECT）、c01（DSCP 34/ECT(1)）、d01（DSCP 34/ECT(1)）四包 FIFO 入队，首个延迟包经真实 egress timer 至少等 300 ms（理论 450 ms，留调度余量）后写出，输出顺序 i01→a01→b01→c01→d01：a01 与 c01 标 CE，b01 保持 0，d01 低于阈值保持 1；5 包均 49 B、TTL=63、IPv6 地址、DSCP/ECN、traffic class ECN 位、UDP 校验和/端口/payload 保持，tun0 无写；SIGTERM 退出 0、stderr 空、stdout 含 `data plane stopped (signal:terminated)` 且两设备关闭 |
| `BenchmarkShaperECNMarkIPv4` / `BenchmarkShaperECNMarkIPv6` / `BenchmarkShaperECNBelowThreshold` | 新增 3 项 `internal/queue/shaper` shaper 阈值 ECN 包级基准（各 3 轮 × 5 样本，`GOMAXPROCS=1 taskset -c 19 -benchtime=2s -count=5`）：1 Gbit/s + 64 KiB 桶、`Limit=DefaultLimit`，迭代 `now` 步进 1 ms，池化取包/拷贝 64 B 模板/入队/出队/归还；`ecn_threshold=1` 下 IPv4 DSCP 46/ECT(0) 每次命中共享阈值标 CE，合并中位数 **177.5 ns/op**（169.1–187.1，104 B/op、2 allocs/op）；`ecn_threshold=1` 下 IPv6 DSCP 46/ECT(1) 命中共享阈值并由 `markECN` 改写 traffic class 位为 CE，中位数 **186.2 ns/op**（181.2–192.8，104/2）；`ecn_threshold=2` 下单 IPv4 ECT(0) 包 `count=1<2` 保持 2 且 `ECNMarks==0`，中位数 **130.1 ns/op**（119.9–145.3，104/2）；方法与边界见 `docs/benchmarks.md` §53 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractShaperECNThresholdIPv6ForwardRunAndStats$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneShaperECNThresholdIPv6Marking$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^BenchmarkShaperECN(MarkIPv4|MarkIPv6|BelowThreshold)$' -benchmem -benchtime=2s -count=5
go test ./... -count=1 -p 1
git diff --check
```

结果：2 条新增顶层契约测试 PASS（contracts 0.03 s；CLI 2.21 s，真实延迟符合预期）；
`gofmt -l .` 无输出，`go build ./...`、`go vet ./...` 与 `git diff --check` 通过；
目标 4 包 `-race` PASS；3 项 shaper ECN 基准 3×5 PASS，B/op 与 allocs/op 在 15 个
样本内稳定为 104/2，合并中位数与范围见 `docs/benchmarks.md` §53；`go test ./... -count=1 -p 1`
全包 PASS。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

## 8. P60 续记：shaper/fair/prio 的 AQM 早丢弃阈值（2026-12-20）

分支 `p60-next`，基于 `origin/main@4e9b819`。本轮在既有 `shaper`/`fair`/`prio`
整形与调度队列上增加统一的阈值尾丢弃（AQM）边界，不新增依赖：

- `internal/queue/queue.go` 新增 `ResultAQMDropped`；`shaper`/`prio` 的
  `raw.drop_threshold` 与 `fair` 的 `raw.drop_threshold`/`flow_drop_threshold`
  为整数 `0..limit`，默认 0 关闭。`Enqueue` 在 `closed`/`nil_buffer`/
  `queue_full`/`exceeds_burst` 硬检查之后，若开启且当前排队包数 `>=` 阈值，
  则消费并归还新包、记 `aqm_drop`、返回 `ResultAQMDropped`；阈值等于 `limit`
  及硬上限仍保留原 `ResultDropped` 与既有原因；accepted 的 `Packets`/`Bytes`/
  backlog 不变。`fair` 共享阈值在 flow 查找/创建前判断，per-flow 阈值仅对既有
  flow 且在 `flow_limit` 检查后生效；`prio` 共享阈值先于 band 分类、对高低
  优先级同等生效；`shaper` 的 AQM 位于超桶检查之后，ECN 标记仍只在成功出队时
  发生，被丢弃包不标记。FIFO/DRR/严格优先级、`NextDeadline`、ECN 阈值标记与
  `Close` 排空回收不变。
- `internal/forward` 新增 `ErrAQMDropped` 与统一 `recordQueueDrop`：
  `ResultAQMDropped` 映射 `DropAQM`（字符串 `"aqm"`），`Ingest` 返回
  `VerdictDrop`，直连 `emitEgress`/`Send`/`SendUDP` 返回 `ErrAQMDropped`
  （硬丢弃仍为 `ErrEgressFull`）；`Run` 的 egress owner 在入队非 `ResultQueued`
  及取消排空拒绝时记录一次 forward 全局/接口 drop，trace `forward.drop` 写
  `reason="aqm"`、`ifindex`、`bytes`；队列 `Drops`/`Reason["aqm_drop"]` 与
  forward 全局/接口 `Drops` 各计一次，不双计。
- CLI 启动校验新增参数，非法值（负数、非整数、空值、超 `limit`）在打开设备前
  以 `stage=queue` 退出 1，不产生 `iface.open`/`queue.attach`，并刷新
  `trace.stop`；合法挂载仍写 `queue.attach(kind=shaper|fair|prio,limit=N)` 与
  `queues=N`。`examples/fwdstack.yaml` 追加注释示例，不改既有配置语义。

| 契约测试 | 固定行为 |
|---|---|
| `TestNewShaperAQMDropThresholdValidation` | 默认阈值 0、合法值 4 与上界 `limit` 解析到 `Shaper.dropThreshold`；负数、超 `limit`、非整数与空值返回 `ErrInvalidConfig`；`shaper.Register` 构造 `*Shaper` 并透传/拒绝阈值 |
| `TestShaperAQMDropThresholdEarlyDropAndHardLimit` | limit=4/threshold=2 下前两包入队、第三包返回 `ResultAQMDropped` 并记 1 次 `aqm_drop`/2 包 4 B backlog，归还出队包后池零泄漏；threshold=limit=2 与 threshold=0 时满队列仍返回 `ResultDropped` 且只记 `queue_full` |
| `TestShaperAQMAndECNThresholdInterplay` | `ecn_threshold=2` 与 `drop_threshold=2` 并存时，两个包入队后第三包 AQM 丢弃不标记；前两包成功出队按既有 ECN 阈值标记（ECT(0)→CE、ECT(1) 保持），`Packets=2/Drops=1/ECNMarks=1/aqm_drop=1` |
| `TestNewFairAQMDropThresholdValidation` | `fair` 默认两阈值 0；合法 `drop_threshold=5`/`flow_drop_threshold=3` 生效；两字段负数、超 limit、非整数均返回 `ErrInvalidConfig` |
| `TestFairAQMSharedAndPerFlowThresholds` | 共享阈值 2 下前两包（flow 11/22）入队、第三包（flow 11）命中共享阈值丢弃并记 `aqm_drop`；`flow_drop_threshold=1` 时既有 flow 11 第二包丢弃，新 flow 22 仍可入队，出队保持 DRR/FIFO 且池平衡 |
| `TestNewPrioAQMDropThresholdValidation` | `prio` 默认阈值 0、合法 5 与上界之外拒绝；负数、超 limit、非整数、空值返回 `ErrInvalidConfig` |
| `TestPrioAQMDropThresholdKeepsStrictPriority` | `drop_threshold=2` 下低/高包入队后第三包（高优先级）命中共享阈值返回 `ResultAQMDropped`；出队仍先高后低、统计 2 包/1 drop/`aqm_drop=1`、池零泄漏 |
| `TestForwardShaperAQMDropDirectPathAndSend` | `forward.Engine` 挂载 shaper（`drop_threshold=2`）并经 `Ingest`/`Send` 各触发一次 AQM：`Ingest` 返回 `VerdictDrop`，`Send` 返回 `ErrAQMDropped` 且非 `ErrEgressFull`，设备无写；队列 2 包/62 B/2 drops/`aqm_drop=2`、全局 drop=2、入接口/目标接口各 1；trace `forward.drop` 两条均 `reason="aqm"`/`bytes=31`，关闭后池 0 |
| `TestRunEgressLoopAQMDropRecordsForwardDropAndKeepsDeadline` | 虚拟时钟 `Run` 出口 owner 入队时命中 shaper AQM：队列结果 `ResultAQMDropped`，不写设备，全局/出口接口各记录 1 drop 且 trace `forward.drop(reason="aqm")`；已队列包仍按精确 270 ms/310 ms deadline 写出且 payload 顺序正确，取消 + `Close` 后 3 包/93 B/1 drop/`aqm_drop=1`/0 backlog、池 0 |
| `TestContractShaperAQMDropThresholdForwardRunAndStats` | `config.Parse` shaper `limit=4`/`rate=800`/`burst=35b`/`drop_threshold=2` → `shaper.Register` 注册表 → `forward.New`/`Ingest`/`Run` + `clock.VirtualClock` + `stats.Collector`：首包立即写出，随后两包排队到 count=2，第四包 AQM drop 记 `aqm_drop` 与 forward drop；`shaper`/collector/engine 三层快照在 Run 前 3 包/93 B/1 drop/2 backlog，精确 270/310 ms drain 后 0 backlog，关闭后仍 `aqm_drop=1` 且池 0 |
| `TestContractFairAQMDropThresholdForwardRunAndStats` | `config.Parse` fair `limit=6`/`rate=800`/`burst=35b`/`flows=2`/`quantum=31`/`flow_limit=4`/`drop_threshold=3`/`flow_drop_threshold=2` → `shaper.RegisterFair` 注册表 → `forward.Run`：flow A 第三包命中 per-flow 阈值、flow B 第二包命中共享阈值，均不记 `flow_full`/`flow_table_full`；DRR 在精确 270/310/310 ms 写出 A1/A2/B1/A3，队列/collector/engine 快照 4 包/124 B/2 drop/`aqm_drop=2`，关闭后 backlog 0、池 0 |
| `TestContractPrioAQMDropThresholdForwardRunAndStats` | `config.Parse` prio `limit=4`/`rate=800`/`burst=35b`/`bands=2`/`dscp=46=0`/`default_band=1`/`drop_threshold=2` → `shaper.RegisterPrio` 注册表 → `forward.Run`：低/高包入队后高/低两包均命中共享阈值丢弃；精确 270/310 ms 按严格优先级写出 H01/H02/L01，队列/collector/engine 快照 3 包/93 B/2 drop/`aqm_drop=2`，关闭后 backlog 0、池 0 |
| `TestContractDataplaneShaperAQMDropThreshold` | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`：tun1 挂载 shaper `limit=4`/`rate=800`/`burst=35b`/`drop_threshold=2`；tun0 注入 p01 立即写出，p02/p03 排队、p04 触发 AQM；真实 timer 首延迟包 >=180 ms，tun1 依次写出 p01/p02/p03（TTL=63、校验和/payload/端口保持），p04 不写；trace `queue.attach(kind=shaper,limit=4)` 与 1 条 `forward.drop(reason=aqm,ifindex=1,bytes=31)`，tun0 无写，SIGTERM 退出 0、stderr 空、两设备关闭 |
| `TestContractDataplaneFairAQMDropThreshold` | CLI fair `limit=6`/`rate=800`/`burst=35b`/`flows=2`/`quantum=31`/`flow_limit=4`/`drop_threshold=3`/`flow_drop_threshold=2`：flow A a04 命中 per-flow、flow B b02 命中共享阈值，均被丢弃；tun1 按 DRR 写出 a01/a02/b01/a03（真实首延迟 >=180 ms），trace 2 条 `forward.drop(reason=aqm,ifindex=1,bytes=31)` 与 `queue.attach(kind=fair,limit=6)`，退出 0、设备关闭 |
| `TestContractDataplanePrioAQMDropThreshold` | CLI prio `limit=4`/`rate=800`/`burst=35b`/`bands=2`/`dscp=46=0`/`default_band=1`/`drop_threshold=2`：h03/l02 两包命中共享阈值丢弃，tun1 按严格优先级写出 h01/h02/l01（DSCP 46/46/0，真实首延迟 >=180 ms），trace 2 条 `forward.drop(reason=aqm,ifindex=1,bytes=31)` 与 `queue.attach(kind=prio,limit=4)`，退出 0、设备关闭 |
| CLI 配置 → 队列挂载与非法 raw | `TestRunDataplaneMountsShaperQueue`/`TestRunDataplaneMountsFairQueue`/`TestRunDataplaneMountsPrioQueue` 的合法 raw 分别加入 `drop_threshold`（fair 另加 `flow_drop_threshold`）并验证挂载成功；`TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen`、`TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen`、`TestRunDataplanePrioInvalidRawFailsBeforeDeviceOpen` 覆盖两字段负数、非整数与超 limit，均在打开设备前以退出 1/`stage=queue` 失败且无 `iface.open`/`queue.attach`、刷 `trace.stop` |
| 文档与边界 | `docs/benchmarks.md` §54 记录本轮无新增基准；docs/CONFIG §9、docs/DESIGN 附录 D、docs/FAQ Q36、docs/DEPLOYMENT §10、docs/RELEASE §10、docs/TRACE P60、docs/api-contract §13、README/docs/README 只追加 P60 小节，`examples/fwdstack.yaml` 只追加注释示例；本文件既有编号与旧 P59 续记保留不变，旧节“仍不做 AQM 丢弃”由本节 P60 边界覆盖 |

---

## 9. P61 续记：`fifo` 阈值 ECN 标记与 AQM 早丢弃（2026-12-20）

分支 `p61-next`，基于 `origin/main@e3c1d66`。本轮为默认有界 FIFO 队列补齐
与 P59/P60 对齐的可选阈值边界，不新增依赖：

- `internal/queue/ecn.go` 新增共享 `MarkECN`，`internal/queue/shaper/ecn.go`
  的 `markECN` 委托同一实现；IPv4/IPv6 ECT(0)/ECT(1)→CE 改写、DSCP 保持、
  `Meta.ECN` 同步、IPv4 校验和重算与 Not-ECT/已 CE/畸形包不改写语义不变。
- `internal/queue/fifo/fifo.go` 的 `New` 接受可选 raw `ecn_threshold` 与
  `drop_threshold`（整数 `0..limit`，默认 0 关闭），未知/重复/空键及非法值
  返回 `queue.ErrInvalidConfig`。`Enqueue` 在 `closed`/`nil_buffer`/
  `queue_full` 之后按 `count >= drop_threshold` 早丢弃，返回
  `ResultAQMDropped` 并记 `aqm_drop`；阈值等于 `limit` 仍保留
  `ResultDropped`/`queue_full`。`Dequeue` 成功时按含出队包的 `count >=
  ecn_threshold` 标记并计入 `ECNMarks`；`Close` 直接排空归还池，不经过出队
  标记路径；默认 0、FIFO 顺序、`NextDeadline`、`DequeueBatch` 与池回收不变。
- `forward` 复用既有 `ResultAQMDropped` → `DropAQM`（`forward.drop` 的
  `reason="aqm"`）与 `ErrAQMDropped` 映射，不双计队列/forward drop；CLI
  合法挂载仍写 `queue.attach(kind=fifo,limit=...)` 与 `queues=N`，非法值在
  打开设备前以 `stage=queue` 退出 1，不产生 `iface.open`/`queue.attach`，
  仍刷新 `trace.stop`。

| 契约测试 | 固定行为 |
|---|---|
| `TestNewFIFOThresholdValidation` | 默认阈值 0/0、合法 `2/4` 与上界 `limit` 解析；负数、超 limit、非整数、空值、未知键、空键、规范化重复键均返回 `ErrInvalidConfig`；`fifo.Register` 注册表透传阈值为 `*FIFO` 并拒绝超限值 |
| `TestFIFOECNThresholdMarkingIPv4AndIPv6` | `ecn_threshold=3` 下三包入队后首包在 count=3 被标 CE、随后两包在 count=2/1 保持 ECT；`ecn_threshold=1` 覆盖 IPv4 ECT(0)/ECT(1) 改写并重算校验和、Not-ECT/已 CE 不改写、IPv6 traffic class ECN 位与 `Meta.ECN` 更新且仅实际转换计数；默认阈值 0 不标记 |
| `TestFIFOAQMDropThresholdEarlyDropAndHardLimit` | limit=4/drop_threshold=2 时前两包入队、第三包 `ResultAQMDropped`/`aqm_drop=1`/2 B backlog，出队顺序不变且关闭后池 0；阈值等于 limit 与默认 0 时满队列仍为 `ResultDropped`/`queue_full` |
| `TestFIFOECNAndAQMInterplay` | `ecn_threshold=2` 与 `drop_threshold=2` 并存：第三包被 AQM 丢弃不进标记；出队两包分别按 count=2/1 标记 ECT(0)→CE 与保持 ECT(1)，`Packets=2/Drops=1/ECNMarks=1/aqm_drop=1`，池 0 |
| `TestFIFOCloseDrainsWithoutECNMarking` | `ecn_threshold=1` 有一包排队时 `Close` 直接排空归还池，`ECNMarks=0` 且 backlog 0/1 包 accepted，证明关闭排空不经过出队标记 |
| `TestForwardFIFOAQMAndECNDirectPathAndSend` | `forward.Engine` 挂载 FIFO（`ecn_threshold=2`/`drop_threshold=3`）：预填+`Ingest` 写出两包，预填 head 标 CE、转发包保持 ECT 且 TTL=64/63、校验和/端口/payload 正确；队列/collector/engine 快照 2 包/62 B/1 mark/0 backlog；填至阈值后 `Ingest` 返回 `VerdictDrop`、`Send` 返回 `ErrAQMDropped`（非 `ErrEgressFull`）且无写；三层快照 5 包/155 B/2 drops/3 backlog/`aqm_drop=2`，trace 两条 `forward.drop(reason=aqm,bytes=31)` 按 ifindex 0/1 各 1，关闭池 0 |
| `TestContractFIFOThresholdForwardRunAndStats` | `config.Parse` fifo `limit=4`/`ecn_threshold=2`/`drop_threshold=3` → `fifo.Register` 注册表构造 `*fifo.FIFO` 且实现 `BatchDequeuer`、超限 raw 拒绝 → `forward.New`/`Ingest`/`Send` + `stats.Collector` + trace：预填后两包立即按 FIFO 写出并仅标首包 CE，三层快照 2 包/62 B/1 mark；预填至 3 后 `Ingest`/`Send` 两次 AQM drop 各记队列 `aqm_drop` 与 forward 全局/接口一次，队列/collector/engine 5 包/155 B/2 drops/3 backlog/`aqm_drop=2`，trace 两条 `reason=aqm` 按 ifindex 0/1 各 1，关闭池 0 |
| `TestContractDataplaneFIFOECNThreshold` | CLI `runDataplane` + 双 `scriptedDevice`：tun1 挂载 fifo `limit=4`/`ecn_threshold=1`/`drop_threshold=1`；tun0 依次注入 ECT(0) dscp46、ECT(1) dscp10、Not-ECT 三包均立即写出（空队列永不触发 AQM），前两包 CE、第三包保持 0，DSCP/校验和/端口/payload 保持；trace `queue.attach(kind=fifo,limit=4)`、无 `forward.drop`、tun0 无写，SIGTERM 退出 0、stderr 空、两设备关闭 |
| CLI 配置 → 队列挂载与非法 raw | `TestRunDataplaneMountsConfiguredQueues` 的合法 FIFO raw 加入 `ecn_threshold: 2`/`drop_threshold: 1` 并验证挂载；`TestRunDataplaneFIFOInvalidRawFailsBeforeDeviceOpen` 覆盖两字段负数、非整数、空值、超 limit 与未知 raw 键，均在打开设备前以退出 1/`stage=queue` 失败且无 `iface.open`/`queue.attach`、刷 `trace.stop` |
| 文档与边界 | `docs/benchmarks.md` §55 记录本轮无新增基准；docs/CONFIG §10、docs/DESIGN 附录 E、docs/FAQ Q37、docs/DEPLOYMENT §11、docs/RELEASE §11、docs/TRACE P61、docs/api-contract §14、README/docs/README 只追加 P61 小节，`examples/fwdstack.yaml` 只追加注释示例；本文件既有编号与旧 P59/P60 续记保留不变 |

## 10. P61 续记：AQM 硬边界/flow 优先级/SendUDP/空值 CLI 契约与 4 项 AQM 基准（2026-12-20）

> 追加节：不改既有 §1–§9 与既有 §3.x 编号；§8 的 P60 AQM 记录保留不变。分支
> `p61-par-contract`，基于 `origin/main@e3c1d66`；只新增契约测试、基准与文档，
> 不改生产代码。§8 已列出 P60 的 AQM 包级/跨包/CLI 用例，但核对实现与声明后
> 仍有以下未覆盖项：`closed`/`nil_buffer`/`exceeds_burst`/`queue_full`/关闭阈值
> 与 AQM 的优先级未在 fair/prio 上固定；`fair` 共享阈值“先于 flow 查找/创建并
> 优先于 `flow_table_full`”与 per-flow 阈值“仅在既有 flow 且通过 `flow_limit`
> 后”未被测试直接约束；`prio` 共享阈值对低/高 band 同样生效且不改变 band
> 状态/调度未被单元测试固定；§8 文字声称 `SendUDP` 返回 `ErrAQMDropped` 且硬
> 丢弃仍为 `ErrEgressFull`，但既有 forward 测试只覆盖 `Ingest`/`Send`；
> `shaper` 的 AQM 与 ECN 阈值交互只有包级单元测试，缺少 IPv6 下经
> `config.Parse` → `queue.Registry` → `*shaper.Shaper` → `forward.Engine.Run` +
> `clock.VirtualClock` + `stats.Collector` 的端到端契约；CLI 非法 raw 用例只含
> 负数/非整数/超 `limit`，未覆盖 §8 声明的“空值”且未覆盖 `fair` 的两个字段；
> `docs/benchmarks.md` §54 尚无 AQM 早丢弃基准数字。本轮补齐这些缺口，并把 4 项
> AQM 基准追加为 `docs/benchmarks.md` §56（接续现有最大 §55，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestP61AQMPrecedenceAllQueues` | `internal/queue/shaper` 对 shaper/fair/prio 三类队列逐项验证：`closed` 先于 AQM 返回 `ResultClosed`/`closed=1` 且 `aqm_drop=0`；`nil` buffer 返回 `ResultDropped`/`nil_buffer=1`；49 B 包超 35 B 桶返回 `ResultDropped`/`exceeds_burst=1` 且不增队列；`drop_threshold=limit=2` 满队列返回 `ResultDropped`/`queue_full=1`；`drop_threshold=0` 关闭时满队列仍 `queue_full=1`；均只有唯一原因、packets/backlog 不变，`Close` 后池零泄漏 |
| `TestP61FairAQMFlowBoundaryPrecedence` | `fair` `flows=1`/`drop_threshold=1`/`flow_drop_threshold=1`：flow 1 入队后，flow 2 新 flow 命中共享阈值返回 `ResultAQMDropped` 而非 `flow_table_full`，`len(flows)==1`（不创建被拒 flow 表项），仅 `aqm_drop=1`；随后 `flows=2`/`flow_limit=1`/`flow_drop_threshold=1`/共享阈值 0：既有 flow 1 第二包先命中 `flow_limit` 返回 `ResultDropped`/`flow_full=1` 而非 `aqm_drop`，新 flow 2 不受 per-flow 阈值影响可入队，`len(flows)==2`，出队归还池零泄漏 |
| `TestP61PrioAQMDropsBothBandsWithoutSchedulingMutation` | `prio` `bands=2`/`dscp=46=0`/`default_band=1`/`drop_threshold=2`：低/高各 1 包入队后，下一低包与下一高包均返回 `ResultAQMDropped`；两 band 计数保持 `1/1` 不变，满令牌下 `NextDeadline(0)==(0,false)`，统计 2 包/62 B/2 drop/`aqm_drop=2`，出队仍严格先高后低，`Close` 后池 0 |
| `TestP61ForwardSendUDPAQMDropAndHardLimitDistinction` | `forward.Engine` 两条路由各挂 shaper 并预填 1 个 35 B UDPv4 包：AQM 队列 `limit=4`/`drop_threshold=1` 下 `SendUDP`（payload 3 B → 31 B）返回 `ErrAQMDropped` 且非 `ErrEgressFull`，目标设备无写，队列 1 包/35 B/1 drop/1 backlog/`aqm_drop=1`，全局+目标接口各 1 drop，trace `forward.drop(reason=aqm,ifindex=1,bytes=31)`；硬上限队列 `limit=1`/无 AQM 下 `SendUDP` 返回 `ErrEgressFull` 且非 `ErrAQMDropped`，无写，`queue_full=1`/`aqm_drop=0`，trace `forward.drop(reason=queue_full,ifindex=2,bytes=31)` 且累计恰好两条 forward drop；`Close` 后池 0 |
| `TestContractShaperAQMAndECNInterplayIPv6ForwardRunAndStats` | `config.Parse` IPv6 双接口/路由 + `queues[1]` shaper `limit=3`/`rate=800`/`burst=53b`/`ecn_threshold=2`/`drop_threshold=2` → `shaper.Register` 注册表 → `forward.New`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；49 B IPv6/UDP：即时 p0（DSCP46/ECT(0)）低于阈值保持 2 写出；p1（DSCP10/ECT(0)）与 p2（DSCP34/ECT(1)）入队至 count=2；p3（DSCP46/ECT(1)）命中 AQM 返回 `VerdictDrop`/`ResultAQMDropped`，不写且不标 ECN；Run 前队列 3 包/147 B/1 drop/0 mark/backlog 2/98 B/`aqm_drop=1`、全局 4 包/1 drop；精确 450 ms（1 ns 前不写）与 490 ms 后仅写出 p0/p1/p2，其中 p1 在 count=2 时 ECT(0)→CE、p2 在 count=1 时 ECT(1) 保持；三包均 49 B/TTL=63/IPv6 地址/DSCP+ECN/traffic class ECN 位/UDP 校验和/端口/payload 保持，p3 从不写出；队列/collector/engine 快照 3 包/147 B/1 drop/1 `ECNMarks`/0 backlog/`aqm_drop=1`，取消+`Close` 后池 0 |
| `TestContractDataplaneAQMEmptyThresholdsFailBeforeDeviceOpen` | CLI 四例：`shaper`、`fair`、`prio` 的 `raw.drop_threshold: ""` 以及 `fair` 的 `raw.flow_drop_threshold: ""`；`config.Parse` 接受 YAML 后 `runDataplane` 在 `stage=queue` 以退出码 1 失败，`OpenDevice` 调用 0 次、无 `iface.open`/`queue.attach`，`dataplane.start.error`/`dataplane.stop`/`trace.stop` 各 1，stderr 含对应 kind 与字段名 |
| `BenchmarkShaperAQMDropThreshold` / `BenchmarkFairAQMSharedDropThreshold` / `BenchmarkFairAQMFlowDropThreshold` / `BenchmarkPrioAQMDropThreshold` | 新增 4 项 `internal/queue/shaper` AQM 早丢弃包级基准（3 轮 × 每轮 `-count=5`、`GOMAXPROCS=1 taskset -c 19 ... -benchtime=2s`）：1 Gbit/s + 64 KiB 桶、`Limit=DefaultLimit`、`Pool(128)`，预填 1 个 64 B 包后逐迭代池取/拷贝/`Enqueue` 断言 `ResultAQMDropped`，均 `Packets=1`/`BacklogPackets=1`/`Drops=b.N`/`ECNMarks=0`/仅 `aqm_drop=b.N`；shaper 合并中位 **129.6 ns/op**（127.8–133.5）、fair 共享 **128.0 ns/op**（124.6–133.9，flow 表仍 1）、fair 既有 flow **129.2 ns/op**（125.1–136.2）、prio **127.2 ns/op**（123.8–148.0，band 计数仍 0/1）；每项 15 样本 B/op、allocs/op 均稳定 104/2；方法与边界见 `docs/benchmarks.md` §56 |

复验命令：

```sh
go test ./internal/queue/shaper -run '^TestP61' -count=1 -v
go test ./internal/forward -run '^TestP61' -count=1 -v
go test ./internal/contracts -run '^TestContractShaperAQMAndECNInterplayIPv6ForwardRunAndStats$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneAQMEmptyThresholdsFailBeforeDeviceOpen$' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^Benchmark(Shaper|Fair|Prio)AQM' -benchmem -benchtime=2s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/shaper ./internal/forward -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增包级/forward/跨包契约测试与 CLI 空值契约测试全部 PASS；4 项 AQM
基准 3×5 PASS，合并中位数与范围见 `docs/benchmarks.md` §56，B/op 与 allocs/op
在各自 15 个样本内均为 104/2；`gofmt -l .` 无输出，`go build ./...`、
`go vet ./...`、目标 4 包 `-race`、`go test ./... -count=1 -p 1` 与
`git diff --check` 全绿。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor
adapter 仍为 stub。

## 11. P62 续记：FIFO AQM `drop_interval` 确定性采样（2026-12-20）

> 追加节：不改既有 §1–§10 与既有 §3.x 编号；§10 的 P61 记录保留不变。分支
> `p62-next`，基于 `origin/main@729d3e6`（已含 P61 §10/§56）。P61 为 `fifo`
> 增加了硬阈值 `drop_threshold`（命中即 `ResultAQMDropped`/`aqm_drop`）与
> `ecn_threshold`。P62 仅沿该 FIFO AQM 线补一个确定性采样旋钮，不改变 shaper/
> fair/prio 与现有 P61 默认行为。

| 契约测试/文档 | 固定行为 |
|---|---|
| `TestNewFIFOThresholdValidation`（`internal/queue/fifo/threshold_test.go`） | `drop_interval` 默认 1；显式 `drop_interval=3` + `drop_threshold=2` 可被接受；非法值（`0`、`-1`、`65536`、非整数、空串）返回 `ErrInvalidConfig`；既有 `ecn_threshold`/`drop_threshold`/未知键/重复键/空键校验不回归 |
| `TestFIFODropIntervalDeterministicAQM` | `limit=4, drop_threshold=2, drop_interval=2, ecn_threshold=1`：前两包低于阈值入队；后续阈值命中候选按计数 1-based 采样，奇数候选丢弃（`ResultAQMDropped`/`aqm_drop`）、偶数候选入队；硬满队列仍返回 `ResultDropped`/`queue_full`（优先于 AQM）；被放行的候选参与 FIFO 顺序与出队 ECN 标记（ECT→CE，`ECNMarks` 只计实际转换）；`Drops/Reason/Backlog/ECNMarks` 与池回收一致 |
| `TestFIFODropIntervalDefaultPreservesP61` | `drop_interval` 未配置时（默认 1）在 `drop_threshold` 命中后每个候选都丢弃，与 P61 行为一致 |
| 代码/文档边界 | 仅 `internal/queue/fifo` 实现与其测试/文档变更；不改 `queue.Result`/`queue.Discipline` 接口、不改 forward/CLI/trace 语义（`ResultAQMDropped` → `DropAQM`/`ErrAQMDropped` 映射沿用 P60/P61）；`drop_interval` 无随机源，计数器为每个 AQM 候选递增的确定性状态 |

## 12. P62 续记：FIFO IPv6 阈值 ECN/AQM 跨包契约与包级基准（2026-12-20）

> 追加节：不改既有 §1–§11 与既有 §3.x 编号。分支 `p62-par-contract`，基于
> `origin/main@729d3e6`；只新增契约测试、包级基准与文档，不改生产代码。
> §9 已固定 FIFO 阈值 ECN/AQM 的包级/IPv4 跨包/CLI 契约，§10 补齐了
> shaper/fair/prio AQM 边界与 shaper IPv6 AQM+ECN 交互；但 FIFO 仍缺少 IPv6
> 经 `config.Parse` → `queue.Registry` → `*fifo.FIFO` → `forward.Engine`
> 直接 `Ingest`/`Send` 路径的 ECN 标记 + AQM 早丢弃跨包契约，也缺少
> `internal/queue/fifo` 包级 AQM/ECN 基准（§56 只覆盖 shaper/fair/prio AQM，
> §50/§52/§53 只覆盖 prio/fair/shaper ECN）。本轮补齐上述缺口，并把 4 项
> FIFO 基准追加为 `docs/benchmarks.md` §58（接续 main 现有最大 §57，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFIFOThresholdIPv6ForwardAndStats` | `config.Parse` IPv6 双接口/双路由与 `queues[1]`（`kind=fifo`、`limit=4`、`ecn_threshold=2`、`drop_threshold=3`）→ `fifo.Register` 注册表构造 `*fifo.FIFO` 且实现 `BatchDequeuer`、超限 `drop_threshold=5` 拒绝 `ErrInvalidConfig` → `forward.New`/`Ingest`/`Send` + `stats.Collector` + trace：预填 51 B IPv6/UDP ECT(0)（DSCP 10）后 `Ingest` 一包 ECT(1)（DSCP 46）立即 FIFO 写出，仅队头在 `count=2` 时由 ECT(0) 标 CE、第二包保持 ECT(1)；两包均 51 B、TTL=64/63、IPv6 源/目的地址、DSCP、traffic class ECN 位、UDP 校验和/端口/payload 保持；`fifo`/collector/engine 快照均报 2 包/102 B/0 drop/1 `ECNMarks`/0 backlog；再预填 3 包至 `drop_threshold=3` 后 `Ingest` 返回 `VerdictDrop`、`Send` 返回 `ErrAQMDropped`（非 `ErrEgressFull`）且无设备写；全局/接口 0/1 各记 1 drop，队列/collector/engine 快照 5 包/255 B/2 drops/1 mark/3 backlog/153 B/仅 `aqm_drop=2`，trace 两条 `forward.drop(reason=aqm,ifindex=0|1,bytes=51)` 各 1；`Close` 后池零泄漏 |
| `BenchmarkFIFOAQMDropThreshold` / `BenchmarkFIFOECNMarkIPv4` / `BenchmarkFIFOECNMarkIPv6` / `BenchmarkFIFOECNBelowThreshold` | 新增 4 项 `internal/queue/fifo` 包级基准（1 轮 × 5 样本，`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`，另 1 轮确认量级一致）：`Limit=DefaultLimit`、`Pool(128)`、64 B 模板；AQM 项 `drop_threshold=1` 预填 1 包后每次 `Enqueue` 断言 `ResultAQMDropped`，中位数 **134.5 ns/op**（133.7–137.3，104 B/op、2 allocs/op）；IPv4 ECN 项 `ecn_threshold=1`、DSCP 46/ECT(0) 每次出队标 CE，中位数 **171.9 ns/op**（166.7–173.5，104/2）；IPv6 ECN 项 `ecn_threshold=1`、DSCP 46/ECT(1) 每次出队标 CE，中位数 **180.3 ns/op**（177.6–182.8，104/2）；低于阈值项 `ecn_threshold=2`、单包 ECT(0) 保持 2 且 `ECNMarks==0`，中位数 **130.9 ns/op**（123.4–134.0，104/2）；方法与边界见 `docs/benchmarks.md` §58 |

复验命令：

```sh
go test ./internal/queue/fifo -run 'TestNewFIFOThresholdValidation|TestFIFODropInterval' -count=1 -v
go build ./...
go vet ./...
go test ./... -count=1 -p 1
```

分支 `p62-par-contract` 复验命令与结果：

```sh
go test ./internal/contracts -run '^TestContractFIFOThreshold' -count=1 -v
go test ./internal/queue/fifo -run '^$' -bench '^BenchmarkFIFO(AQM|ECN)' -benchmem -benchtime=1s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/queue/fifo ./internal/forward -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 FIFO IPv6 跨包契约测试 PASS；4 项 FIFO 基准 1 轮 × 5 样本 PASS（另 1
轮确认量级一致），B/op 与 allocs/op 在 5 个样本内稳定为 104/2，合并中位数与
范围见 `docs/benchmarks.md` §58；`gofmt -l .` 无输出，`go build ./...`、
`go vet ./...`、目标 4 包 `-race`、`go test ./... -count=1 -p 1` 与
`git diff --check` 全绿。`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor
adapter 仍为 stub。

## 13. P63 续记：FIFO AQM `drop_interval` 跨包/CLI 契约与 forward 包级基准（2026-12-20）

> 追加节：不改既有 §1–§12 与既有 §3.x 编号。分支 `p63-par-contract`，基于
> `origin/main@37126bd`（已含 P62 §11/§12 与 benchmarks §57/§58）；只新增契约
> 测试、`internal/forward` 包级基准与文档，不改生产代码。§11 已固定 FIFO
> `drop_interval` 的包级语义（默认 1、计数 1-based 采样、非法值拒绝），§12 固定了
> FIFO 阈值 ECN/AQM 的 IPv6 跨包与 CLI 边界；但 `drop_interval` 仍缺少
> `config.Parse` → `queue.Registry` → `*fifo.FIFO` → `forward.Engine`
> `Ingest`/`Send` 的采样放行/拒绝跨包契约，也缺少 CLI 挂载与非法 raw 的设备前
> 拒绝边界，`docs/benchmarks.md` 也没有经过 `forward.Engine` 的采样 AQM 路径数字
> （§57 只有 `internal/queue/fifo` 单包微基准，§58 只有 FIFO 阈值 AQM/ECN 包级
> 基准）。本轮补齐上述缺口，并把 2 项 forward 基准追加为 `docs/benchmarks.md`
> §59（接续 main 现有最大 §58，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFIFODropIntervalForwardAndStats`（`internal/contracts/p63_fifo_drop_interval_contract_test.go`） | `config.Parse` 双接口/双路由与 `queues[1]`（`kind=fifo`、`limit=4`、`ecn_threshold=1`、`drop_threshold=2`、`drop_interval=2`）→ `fifo.Register` 注册表构造 `*fifo.FIFO` 且实现 `BatchDequeuer`，`drop_interval` 取 `0`/`-1`/`65536`/`x`/空串/空白串均返回 `ErrInvalidConfig` → `forward.New`/`AddInterface` + `stats.Collector` + trace。预填 2 包至 `drop_threshold=2` 后：第 1 个候选（计数 1，奇数）由 `Send` 拒绝并返回 `ErrAQMDropped`（非 `ErrEgressFull`）且无设备写；第 2 个候选（计数 2，偶数）经 `Ingest` 放行并连带预填包按 FIFO 出队，`ecn_threshold=1` 使 3 包 ECT 全部标 CE（TTL 64/64/63、DSCP 10/10/46 保持）；三处快照均为 3 包/93 B/1 drop/3 marks/`aqm_drop=1`。再预填 2 包后第 3 个候选（计数 3，奇数）由 `Ingest` 拒绝返回 `VerdictDrop`（归因入接口 0），第 4 个候选（计数 4，偶数）由 `Send` 放行并连带 2 包出队；最终 6 包/186 B/2 drops/6 marks/0 backlog/仅 `aqm_drop=2`，全局 drop 2、接口 0/1 各 1，trace 两条 `forward.drop(reason=aqm,bytes=31)` 各 1，`Close` 后池零泄漏 |
| `TestContractDataplaneFIFODropIntervalMount`（`cmd/fwdstack/p63_fifo_drop_interval_contract_test.go`） | `config.Parse`（trace 落盘）→ CLI `runDataplane` + 双 `scriptedDevice`；tun1 挂载 `kind=fifo`/`limit=4`/`ecn_threshold=1`/`drop_threshold=1`/`drop_interval=3`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=fifo,limit=4)` 且 stdout 含 `queues=1`；FIFO 无整形，入队即出队，因此采样 AQM 在该数据面不会被触发：4 包按入站顺序 i01–i04 全部写出，前 3 包 ECT(0)/ECT(1)/ECT(0) 由 `ecn_threshold=1` 标 CE（DSCP 46/10/34 保持）、Not-ECT 保持 0，4 包均 31 B、TTL=63、IPv4/UDP 校验和与 payload/端口保持；`forward.drop` 计数 0、tun0 无写；SIGTERM 退出 0、stderr 空、两设备关闭 |
| `TestContractDataplaneFIFODropIntervalInvalidRawFailsBeforeDeviceOpen` | 同文件：`drop_interval` 取 `0`/`-1`/`65536`/`half`/空串时 `config.Parse` 接受文档但 `runDataplane` 在打开设备前以 `exit 1`/`stage=queue` 失败，stderr 同时含 `fifo` 与 `drop_interval`，`OpenDevice` 调用 0 次、`iface.open`/`queue.attach` 均 0，`trace.stop` 仍落盘 |
| `BenchmarkForwardFIFOAQMDropIntervalReject` / `BenchmarkForwardFIFOAQMDropIntervalSampled`（`internal/forward/p63_aqm_interval_bench_test.go`） | 新增 2 项 `internal/forward` 包级基准（`Limit=64`、`Pool(65535)`、64 B IPv4/UDP 模板；1 轮 × 5 样本，`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`，另 1 轮确认量级一致）：`drop_threshold=1`+`drop_interval=1` 预填 1 包后每次 `Ingest` 断言 `VerdictDrop`，中位数 **1012 ns/op**（951.4–1048，232 B/op、5 allocs/op）；`ecn_threshold=1`+`drop_threshold=1`+`drop_interval=4` 下放行即被引擎排空、每轮放行后真实重填 1 包恢复阈值，断言 `aqm_drop==⌈N/4⌉` 且 `Packets==1+2×admitted`、`ECNMarks==2×admitted`，中位数 **1694 ns/op**（1647–1721，442 B/op、10 allocs/op）；方法与边界见 `docs/benchmarks.md` §59 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContractFIFODropInterval' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneFIFODropInterval' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardFIFOAQMDropInterval' -benchmem -benchtime=1s -count=5
```

分支 `p63-par-contract` 复验命令与结果：

```sh
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/forward ./internal/queue/fifo -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 FIFO `drop_interval` 跨包契约与 2 项 CLI 边界测试 PASS；2 项 forward
基准 1 轮 × 5 样本 PASS（另 1 轮确认量级一致：采样项两轮中位数 1694→1616 ns/op
差约 4.6%，拒绝项 1012→958.2 ns/op 差约 5.3%，仅作同机量级记录），B/op 与 allocs/op 在 5 个样本内稳定为 232/5 与
442/10；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、目标 4 包 `-race`、
`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿。本轮不改
`internal/queue/fifo`、`internal/forward`、`internal/config` 生产代码；`conntrack`/
`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

## 14. P64 续记：fair/prio IPv6 阈值 ECN 跨包/CLI 契约、`DequeueBatch` 阈值契约与 forward AQM 拒绝基准（2026-12-20）

> 追加节：不改既有 §1–§13 与既有 §3.x 编号；§13 的 P63 记录保留不变。分支
> `p64-par-contract`，基于 `origin/main@48b7bb4`（已含 P63 §13 与 benchmarks
> §59）；只新增契约测试、`internal/forward` 包级基准与文档，不改生产代码。
> 核对既有覆盖后仍有以下缺口：§12/§13 已把 FIFO 阈值 ECN/AQM 固定到 IPv6 与
> `drop_interval`，§10 只给 shaper 做了 IPv6 AQM+ECN 端到端，`fair`/`prio` 的
> 阈值 ECN 仅在 IPv4 下经 `forward.Engine.Run` 验证（§52/§50 是包级 IPv6 基准，
> §3.30/§3.32 的跨包契约是 IPv4）；`queue.BatchDequeuer` 只被固定为“保序 +
> 受 `max`/`cap(dst)` 限制”，没有任何契约把 `DequeueBatch` 与阈值 ECN、token
> 桶阻塞、DRR 轮转、严格优先级组合起来；CLI 非法 raw 用例只覆盖同一 kind 内的
> 非法值/空值，未固定“跨 kind 参数必须被拒绝”；`docs/benchmarks.md` 也没有
> fair/prio 的 AQM 拒绝路径经 `forward.Engine` 的数字（§56 只测
> `internal/queue/shaper` 包内 `Enqueue`，§59 只测 FIFO）。本轮补齐上述缺口，
> 并把 2 项 forward 基准追加为 `docs/benchmarks.md` §60（接续 main 现有最大
> §59，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFairECNThresholdIPv6ForwardRunAndStats`（`internal/contracts/p64_fair_prio_ecn_ipv6_contract_test.go`） | `config.Parse` IPv6 双接口/双路由 + `queues[1]`（`kind=fair`、`limit=5`、`rate=800`、`burst=53b`、`flows=2`、`quantum=51`、`ecn_threshold=4`、`flow_ecn_threshold=2`）→ `shaper.RegisterFair` 注册表构造 `*shaper.Fair` 且实现 `BatchDequeuer` → `forward.New`/`Ingest`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`；51 B IPv6/UDP 下即时 p0（DSCP46/ECT(0)）在 count 1 低于两阈值保持 ECT(0)，随后 flow A 3 包/flow B 2 包按 DRR 在精确 490/510/510/510/510 ms 写出 A1/B1/A2/B2/A3，其中 A1(5,3) 与 B1(4,2) 由共享阈值标 CE、A2(3,2) 仅由 per-flow 阈值标 CE、B2(2,1) ECT(0) 与 A3(1,1) Not-ECT 保持；每包 51 B、hop limit 63、IPv6 地址/DSCP/ECN 位/UDP 伪首部校验和/payload 均保持；`fair`/collector/engine 三层快照运行前 6 包/306 B/0 drop/0 mark/5 backlog，运行后 6 包/306 B/0 drop/3 marks/0 backlog，取消+`Close` 后池零泄漏 |
| `TestContractPrioECNThresholdIPv6ForwardRunAndStats` | `config.Parse` IPv6 + `queues[1]`（`kind=prio`、`limit=4`、`rate=800`、`burst=53b`、`bands=2`、`dscp=46=0`、`default_band=1`、`ecn_threshold=2`）→ `shaper.RegisterPrio` → `forward.Run`：即时 band0 p0 在 count 1 保持 ECT(0)；到达序 h01/l01/h02/l02 在精确 490/510/510/510 ms 按严格优先级写成 h01/h02/l01/l02，h01(count 4) 标 CE、h02 为 Not-ECT 不变、l01(count 2) 标 CE、l02(count 1) 保持 ECT(1)；三层快照 5 包/255 B/0 drop/2 marks/0 backlog，取消+`Close` 后池 0 |
| `TestContractDataplaneFairECNThresholdIPv6Marking`（`cmd/fwdstack/p64_ecn_ipv6_contract_test.go`） | CLI `runDataplane` + 双 `scriptedDevice`：tun1 挂载 `kind=fair`/`limit=5`/`rate=800`/`burst=53b`/`flows=2`/`quantum=51`/`ecn_threshold=4`/`flow_ecn_threshold=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=fair,limit=5)` 且 stdout 含 `queues=1`；6 包 i01/a01/b01/a02/b02/a03 全部按 DRR 写出且首延迟 >=300 ms（真实 800 bit/s 重填），ECN 依次 2/3/3/3/2/0、DSCP 46/10/46/34/46/0 保持，hop limit 63、IPv6 地址、UDP 伪首部校验和与 payload 保持；tun0 无写、无多余写；SIGTERM 退出 0、stderr 空、两设备关闭 |
| `TestContractDataplanePrioECNThresholdIPv6Marking` | 同文件：tun1 挂载 `kind=prio`/`limit=4`/`bands=2`/`dscp=46=0`/`default_band=1`/`ecn_threshold=2`；5 包 i01/h01/l01/h02/l02 按严格优先级写成 i01/h01/h02/l01/l02，ECN 2/3/0/3/1、DSCP 46/46/46/10/34 保持，首延迟 >=300 ms，`queue.attach(kind=prio,limit=4)`，退出 0、设备关闭 |
| `TestContractFIFODequeueBatchThresholdECN`（`internal/contracts/p64_batch_dequeue_contract_test.go`） | `fifo.Register` 注册表构造 `limit=6`/`ecn_threshold=2` 的 `*fifo.FIFO`：`DequeueBatch(dst cap=2, max=3)` 返回 2（受 `cap(dst)` 限制）且两包在 count 3/2 时 ECT(0)/ECT(1) 均标 CE、`ECNMarks=2`；剩余 1 包在 count 1 出队保持 Not-ECT，最终 2 marks/0 backlog/0 drop，池 0 |
| `TestContractShaperDequeueBatchTokenBound` | `shaper.Register` 构造 `limit=6`/`rate=800`/`burst=35b`/`ecn_threshold=2`：`DequeueBatch(max=3, now=0)` 仅返回 1（35 B 桶只够 1 个 31 B 包）且该包在 count 3 标 CE；`NextDeadline(0)` 精确为 270 ms，1 ns 前批量返回 0、到点返回 1；第三包在 580 ms 返回 1 但 count 1 低于阈值保持 ECT(0)；最终 3 包/93 B/2 marks/0 backlog，池 0 |
| `TestContractFairDequeueBatchKeepsDRRAndFlowECN` | `shaper.RegisterFair` 构造 `limit=6`/`flows=2`/`quantum=31`/`ecn_threshold=3`/`flow_ecn_threshold=2`：单次 `DequeueBatch(max=5)` 按 DRR 返回 a01/b01/a02/b02/a03，ECN 依次 3/3/3/2/0（前两包共享阈值、第三包仅 per-flow、后两包低于两阈值），5 包/155 B/3 marks/0 backlog，池 0 |
| `TestContractPrioDequeueBatchKeepsStrictPriority` | `shaper.RegisterPrio` 构造 `limit=4`/`bands=2`/`dscp=46=0`/`default_band=1`/`ecn_threshold=2`：到达序 h01/l01/h02/l02 的单次 `DequeueBatch(max=4)` 按严格优先级返回 h01/h02/l01/l02，ECN 依次 3/0/3/1（h02 为 Not-ECT），4 包/124 B/2 marks/0 backlog，池 0 |
| `TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen`（`cmd/fwdstack/p64_cross_kind_raw_contract_test.go`） | CLI 九例跨 kind raw：`shaper`/`fair`/`prio` 传 `drop_interval`、`fifo`/`shaper`/`prio` 传 `flow_drop_threshold`、`fifo`/`shaper`/`prio` 传 `flow_ecn_threshold`；`config.Parse` 接受文档但 `runDataplane` 在打开设备前以 `exit 1`/`stage=queue` 失败，`OpenDevice` 调用 0 次、`iface.open`/`queue.attach` 均 0，stderr 与 `dataplane.start.error` 同时含 kind 与具体 raw 键，`trace.stop` 仍落盘 |
| `TestContractDataplaneAcceptedRawPerKind` | 同文件的正向对照：`fifo`（`ecn_threshold`/`drop_threshold`/`drop_interval`）、`shaper`（`rate`/`burst`/`ecn_threshold`/`drop_threshold`）、`fair`（含 `flow_limit`/`flow_ecn_threshold`/`flow_drop_threshold` 全量）、`prio`（`bands`/`dscp`/`default_band`/两阈值）各自完整 raw 均在 `limit=4` 下挂载成功，`queue.attach` 1 次且 kind/limit 正确、`iface.open` 1 次、无 `dataplane.start.error`，证明上一条不是“一律拒绝”导致的假绿 |
| `BenchmarkForwardFairAQMDropReject` / `BenchmarkForwardPrioAQMDropReject`（`internal/forward/p64_aqm_kind_bench_test.go`） | 新增 2 项 `internal/forward` 包级基准（`Limit=64`、`Pool(65535)`、64 B IPv4/UDP 模板；1 轮 × 5 样本，`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`，另 1 轮确认量级一致）：fair 共享阈值 `drop_threshold=1` 预填 1 包后每次 `Ingest` 断言 `VerdictDrop`，中位 **816.1 ns/op**（806.5–820.9，216 B/op、4 allocs/op）；prio `bands=2`/`dscp=46=0`/`default_band=1` 同口径，中位 **823.6 ns/op**（807.0–840.8，216 B/op、4 allocs/op）；两项计时后均断言 `Packets=1`、`Drops=Reason["aqm_drop"]=b.N`、`ECNMarks=0`、`BacklogPackets=1`、仅 `aqm_drop` 一类原因；方法与边界见 `docs/benchmarks.md` §60 |

复验命令：

```sh
go test ./internal/contracts -run '^TestContract(Fair|Prio)ECNThresholdIPv6|^TestContract(FIFO|Shaper|Fair|Prio)DequeueBatch' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplane(Fair|Prio)ECNThresholdIPv6Marking|^TestContractDataplane(CrossKindRawParamsFailBeforeDeviceOpen|AcceptedRawPerKind)' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(Fair|Prio)AQMDropReject$' -benchmem -benchtime=1s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/contracts ./cmd/fwdstack ./internal/forward ./internal/queue/fifo ./internal/queue/shaper -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 2 项跨包契约（fair/prio IPv6 阈值 ECN）、4 项 `DequeueBatch` 组合
契约、2 项 CLI IPv6 数据面契约与 2 项 CLI 跨 kind raw 契约（含 9 个子例与 4 个
正向子例）全部 PASS；2 项
forward AQM 基准 1 轮 × 5 样本 PASS（另 1 轮确认量级一致：fair 中位
816.1→815.1 ns/op、prio 823.6→829.5 ns/op，差约 0.1%/0.7%，仅作同机量级
记录），B/op 与 allocs/op 在 5 个样本内稳定为 216/4；`gofmt -l .` 无输出，
`go build ./...`、`go vet ./...`、目标 5 包 `-race`、`go test ./... -count=1 -p 1`
与 `git diff --check` 全绿。本轮不改 `internal/queue/fifo`、`internal/queue/shaper`、
`internal/forward`、`internal/config` 生产代码；`conntrack`/`nat`/`portmap`/
`queue/tuncake`/gVisor adapter 仍为 stub。

## 15. P63 续记：`drop_interval` 确定性采样扩展到 shaper/prio/fair（2026-12-20）

> 追加节：不改既有 §1–§14 与既有 §3.x 编号；§11/§12 的 P62 与 §13/§14 的
> P63/P64 记录保留不变。分支 `p63-next`，rebase 到 `origin/main@8ad52a0`。P62 只给 `fifo` 增加了
> `drop_interval`；P63 把同一确定性采样旋钮推广到 `shaper`/`prio`/`fair`，
> 并把计数逻辑提取为共享 `queue.DropSampler`，`fifo` 改为委托同一实现（默认
> 行为与 P62 完全一致）。不新增依赖，不改 `queue.Result`/`queue.Discipline`
> 接口，不改 forward/CLI/trace 语义。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `queue.DropSampler`（`internal/queue/sampler.go`） | 新增 `DefaultDropInterval=1`、`MaxDropInterval=65535`、`NewDropSampler(interval)`、`Interval()`、`Candidates()`、`Drop()`；`Drop()` 只递增候选计数并返回 `interval<=1 || candidates%interval==1`，无随机源，`<1` 被钳到 1，零值等价于“总是丢弃” |
| `TestDropSamplerDeterministicPattern` / `TestDropSamplerIntervalOneDropsEveryCandidate` / `TestDropSamplerZeroValueIsUsable` / `TestDropSamplerMaxInterval`（`internal/queue/sampler_test.go`） | interval 3 的 9 次调用严格按 丢/放/放 循环且 `Candidates()` 同步；interval `0/-7/1` 全部钳到 1 且每次都丢；零值 sampler 可用且每次都丢；interval 65535 在 4×65535 次调用中恰好丢 4 次 |
| `TestNewShaperDropIntervalValidation` / `TestShaperDropIntervalDeterministicAQM` / `TestShaperDropIntervalDefaultPreservesP60`（`internal/queue/shaper/drop_interval_test.go`） | `shaper` 接受 `drop_interval` `1..65535`（默认 1、上界 65535），非法值（`0`/`-1`/`65536`/非整数/空串）返回 `ErrInvalidConfig`，注册表透传到 `*Shaper`；`limit=4/drop_threshold=2/drop_interval=2/ecn_threshold=1` 下候选 1/3/5 丢弃、2/4 入队，第 5 个包命中硬上限 `queue_full`，`Packets=4/Drops=3/aqm_drop=2/queue_full=1`，出队按 FIFO 且四个 ECT 包均标 CE，池零泄漏；未配置时每个候选都丢弃，与 P60 一致 |
| `TestNewPrioDropIntervalValidation` / `TestPrioDropIntervalSamplesAcrossBands`（`internal/queue/shaper/drop_interval_prio_fair_test.go`） | `prio` 的 `drop_interval` 走同一解析与注册表路径；共享 sampler 跨 band 计数：低/高各 1 包入队后候选 1（低）丢、2（高）入队、3（低）丢、4（高）入队填满 limit，第 5 包 `queue_full`，统计 `Packets=4/Drops=3/aqm_drop=2/queue_full=1`，出队仍严格高 band 优先 |
| `TestFairDropIntervalSharedAndPerFlow` / `TestNewFairDropIntervalValidation` | `fair` 同时接受 `drop_interval` 与 `flow_drop_interval`（均 `1..65535`、默认 1，非法值返回 `ErrInvalidConfig`）；共享 sampler 在两个 flow 间统一计数（候选 1 丢、2 入队，flow 表仍 2）；per-flow sampler 每个 flow 独立计数，新 flow 首包永不受 per-flow 阈值影响，flow 1/flow 2 各自按 1 丢/1 放交替，`Packets=4/Drops=2/aqm_drop=2`，DRR 出队顺序确定且池零泄漏 |
| `TestContractShaperDropIntervalForwardRunAndStats`（`internal/contracts/p63_drop_interval_contract_test.go`） | `config.Parse` shaper `limit=4`/`rate=800`/`burst=35b`/`drop_threshold=2`/`drop_interval=2` → `shaper.Register` 注册表（并拒绝 `0`/`-1`/`65536`/非整数/空串）→ `forward.New`/`Ingest` + `clock.VirtualClock` + `stats.Collector` + trace：首包立即写出，随后 8 包中候选 1/3 丢、2/4 入队、第 5 个 admitted 包触发 `queue_full`；Run 前三层快照 5 包/155 B/3 drops/4 backlog/`aqm_drop=2`/`queue_full=1`，trace `forward.drop` 恰好 aqm=2 + queue_full=1；精确 270/310/310/310 ms 依次写出 p02/p03/p05/p07（p04/p06 从不写出），三层快照 5 包/155 B/3 drops/0 backlog，关闭池 0 |
| `TestContractFairFlowDropIntervalForwardAndStats` | `config.Parse` fair `limit=8`/`rate=800`/`burst=35b`/`flows=4`/`flow_drop_threshold=1`/`flow_drop_interval=2` → `shaper.RegisterFair`（并拒绝非法 interval）→ `forward.New`/`Ingest`：首包耗尽初始令牌立即写出，flow A/B 各自 candidate 1 丢、candidate 2 入队、candidate 3 丢；队列/collector/engine 快照 5 包/155 B/3 drops/4 backlog/仅 `aqm_drop=3`，forward 全局与入接口各 3 drop，`Close` 后池 0 |
| `TestContractDataplaneShaperDropInterval` / `TestContractDataplanePrioDropInterval`（`cmd/fwdstack/drop_interval_contract_test.go`） | CLI `runDataplane` + 双 `scriptedDevice`：shaper 与 prio 各挂 `drop_interval=2`；shaper 首包立即写出，p04/p06 被采样丢弃、p05/p07 入队并在真实令牌重填后按 FIFO 写出（首延迟 >=180 ms）；prio 共享 sampler 跨 band 采样，h03/l03 丢弃、h02/l02 入队并按严格优先级 h02→l01→l02 写出；两者 trace 均恰好 2 条 `forward.drop(reason=aqm,ifindex=1,bytes=31)` 与 `queue.attach(kind=…,limit=4)`，SIGTERM 退出 0、stderr 空、设备关闭 |
| `TestRunDataplaneDropIntervalInvalidRawFailsBeforeDeviceOpen` / `TestRunDataplaneMountsDropIntervalQueues` | CLI 非法 interval 覆盖 fifo/shaper/prio 的 `drop_interval` 与 fair 的 `flow_drop_interval`（`0`/负数/`65536`/非整数/空值），均在 `OpenDevice` 之前以退出 1/`stage=queue` 失败且无 `iface.open`/`queue.attach`、仍刷 `trace.stop`；合法 interval 的 fifo/shaper/prio/fair 均成功挂载并各写 1 条 `queue.attach(kind=…,limit=8)` |
| `BenchmarkShaperSampledAQMDropInterval` / `BenchmarkFairSampledAQMDropInterval` / `BenchmarkFairFlowSampledAQMDropInterval` / `BenchmarkPrioSampledAQMDropInterval`（`internal/queue/shaper/drop_interval_bench_test.go`） | 4 项 `drop_interval=2` 混合路径包级基准（`GOMAXPROCS=1 taskset -c 19 -benchtime=2s -count=5`）：1 Gbit/s + 64 KiB 桶、`Limit=DefaultLimit`、`Pool(128)`、64 B 模板；预填 1 包后每次 `Enqueue` 为候选，丢弃计 `aqm_drop`，放行则立即 `Dequeue` 归还池，虚拟时钟每迭代 +1 ms 保证令牌不阻塞；shaper 中位 **129.1 ns/op**（128.7–135.8）、fair 共享 **137.1 ns/op**（136.9–138.1）、fair per-flow **141.2 ns/op**（137.0–143.7）、prio **132.6 ns/op**（128.5–133.5），全部 104 B/op、2 allocs/op，且断言 1 丢/1 放严格交替、backlog 恒为 1、仅 `aqm_drop`；方法与边界见 `docs/benchmarks.md` §61 |
| 文档与边界 | `docs/CONFIG.md` §12、`docs/DESIGN.md` 附录 G、`docs/FAQ.md` §12、`docs/DEPLOYMENT.md` §12、`docs/RELEASE.md` §12、`docs/TRACE.md` P63、`docs/api-contract.md` §15、README/docs/README 只追加 P63 小节，`examples/fwdstack.yaml` 只追加注释示例；本文件既有编号与旧 P59/P60/P61/P62 续记保留不变 |

复验命令：

```sh
go test ./internal/queue -run '^TestDropSampler' -count=1 -v
go test ./internal/queue/shaper -run 'DropInterval' -count=1 -v
go test ./internal/contracts -run '^TestContract(ShaperDropInterval|FairFlowDropInterval)' -count=1 -v
go test ./cmd/fwdstack -run 'DropInterval' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/queue/shaper -run '^$' -bench '^Benchmark(Shaper|Fair|FairFlow|Prio)SampledAQMDropInterval$' -benchmem -benchtime=2s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/queue ./internal/queue/shaper ./internal/queue/fifo ./internal/contracts ./cmd/fwdstack ./internal/forward -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增包级/跨包/CLI 契约测试全部 PASS；4 项采样基准 5 样本 PASS，B/op 与
allocs/op 在各自 5 个样本内均为 104/2，中位数与范围见 `docs/benchmarks.md`
§61；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、目标 6 包 `-race`、
`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿。`conntrack`/`nat`/
`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

## 16. P63×P64 rebase 收口：跨 kind raw 矩阵随 `drop_interval` 扩展修正（2026-12-20）

> 追加节：不改既有 §1–§15 与既有 §3.x 编号。`p63-next` rebase 到
> `origin/main@8ad52a0`（已含 P63 §13 与 P64 §14）时发现一处**真实语义冲突**：
> §14 的 `TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen` 把
> `drop_interval` 列为“仅 `fifo` 支持”，断言 `shaper`/`fair`/`prio` 传该键必须在
> `stage=queue` 前失败；而 §15 的 P63 代码改动正是把同一旋钮推广到
> `shaper`/`prio`/`fair`（`shaper.go`/`prio.go`/`fair.go` 的 raw 白名单与
> `parseRawInt` 解析）。两者不可同时成立，rebase 后该用例 3 个子例真实失败
> （`OpenDevice calls = 1, want 0`），说明它并非文档编号冲突而是行为契约冲突。

| 处置 | 说明 |
|---|---|
| 生产代码 | 保留 P63 全部实现：`shaper`/`prio` 接受 `drop_interval`，`fair` 接受 `drop_interval` 与 `flow_drop_interval`，`fifo` 改为委托共享 `queue.DropSampler`。不因旧契约回退新能力 |
| `TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen` | 删除 `shaper`/`fair`/`prio` 的 3 条 `drop_interval` 负例，改为 3 条 `flow_drop_interval` 负例（`fifo`/`shaper`/`prio` 各 1 条，该键仍为 `fair` 独占）；`flow_drop_threshold`/`flow_ecn_threshold` 六条负例原样保留，合计仍为 9 个子例 |
| `TestContractDataplaneAcceptedRawPerKind` | 正向对照同步补全：`shaper`/`prio` 增加 `drop_interval`，`fair` 增加 `drop_interval` 与 `flow_drop_interval`，与上一条负例互为对照，避免“一律拒绝”或“一律接受”造成的假绿 |
| 文档 | §14 该行按历史记录保留（P64 当时的契约事实），其 `drop_interval` 部分自 §15 起由本节取代；§4 末尾“仍未覆盖”清单中的“`drop_interval` 与 `fair`/`prio`/`shaper` 的组合（该旋钮仅 `fifo` 支持）”同样按历史记录保留，自 §15 起已由 `TestNew{Shaper,Prio,Fair}DropInterval*` 与 `TestContract{ShaperDropInterval,FairFlowDropInterval}*` 覆盖；`docs/benchmarks.md` 的 P63 基准节顺延为 §61，不动 §59/§60 |

复验命令与结果（`origin/main@8ad52a0` + 本分支 16 commits）：

```sh
go test ./cmd/fwdstack -run '^TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen$|^TestContractDataplaneAcceptedRawPerKind$' -count=1 -v
gofmt -l .
go build ./...
go vet ./...
```

结果：9 条负例与 4 条正向子例全部 PASS（负例逐条校验 `OpenDevice` 0 次、
`iface.open`/`queue.attach` 均 0、`stage=queue`、stderr 同时含 kind 与 raw 键、
`trace.stop` 落盘；正向子例校验 `queue.attach` 1 次且 kind/limit 正确、无
`dataplane.start.error`）；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`
全绿。

## 17. P66 续记：出口 owner 批量出队/批量写、写失败归因与 CLI 运行时统计快照（2026-12-20）

> 追加节：不改既有 §1–§16 与既有 §3.x 编号。分支 `p66-next`，基于
> `origin/main@3597e2c`（已含 P63 §15/§16 与 P64 §14）。核对既有覆盖后仍有
> 三处真实能力缺口：§4 明确记录 `DequeueBatch` 经 `forward.Engine.Run` 出口
> owner 的批量出队路径“引擎当前逐包 `Dequeue`”；`Run` 内设备 `Write` 失败或
> 短写被 `_ =` 丢弃、无任何计数，且同步 `Send` 路径把它误记为 `queue_full`；
> CLI `runDataplane` 从不构造 `stats.Collector`，因此 `Engine.Snapshot()` 恒为
> 零、没有任何可被脚本读取的运行时统计出口。本轮补齐上述缺口，并把 2 项
> 出口批量基准追加为 `docs/benchmarks.md` §62（接续 main 现有最大 §61）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `stats.Report` / `Snapshot.Report()` / `Snapshot.JSON()`（`internal/stats/report.go`） | 新增操作者可依赖的稳定 JSON 投影：顶层键 `uptime_ms`/`global`/`ifaces`/`queues`/`conntrack`/`nat`/`tcpterm`；`Ifaces`/`Queues` 由 `map[int]` 改为十进制字符串键（避免 Go `map[int]` 的 JSON 编码形状）；队列 `DelayP50/P99` 转为 `delay_p50_ms`/`delay_p99_ms` 浮点毫秒、`BacklogPackets`→`backlog_packets`；conntrack 丢弃 256 项 `PerProto` 数组；`JSON()` 输出单行紧凑对象并以 `\n` 结尾，便于 NDJSON 消费；负 uptime 钳为 0 |
| `TestSnapshotReportJSONShape` / `TestSnapshotReportZeroValue` / `TestSnapshotReportNegativeUptime`（`internal/stats/report_test.go`） | 固定上述键名与形状：`ifaces`/`queues` 必须用 `"12"` 这类十进制字符串键、`reason` 深拷贝、`conntrack` 不得泄漏 `PerProto`、`uptime_ms` 为 1250、`delay_p50_ms=3`/`delay_p99_ms=2.5`；零值快照编码为 `{}` 而非 `null`；`Report()` 是值投影，改返回值不影响快照 map；负 uptime 输出 0 |
| `TestContractDataplaneAssemblesStatsCollector`（`cmd/fwdstack/stats_json_contract_test.go`） | CLI `runDataplane` 经 `daemonOptions.OnStats` 暴露真实 `*stats.Collector` 并传入 `forward.Dependencies.Stats`：转发 2 个 31 B 包后 collector 快照全局与入接口均为 2 包/62 B、0 drop（未注入前恒为 0）；未加 `-stats-json` 时 stdout 不含 `"uptime_ms"` |
| `TestContractDataplaneStatsJSONSnapshot` | 带 `-stats-json` 时 stdout 恰好 3 行：启动行、一行 JSON、停止行；JSON 可被 `encoding/json` 解码，`global` 为 3 包/93 B、0 drop，`ifaces["0"]` 为 3 包/93 B，挂载的 `queues["1"]` 为 3 包/93 B/0 backlog |
| `TestContractStatsJSONRequiresDataplane` | `-stats-json` 与 `-check-config`/`-print-config` 组合时退出 2、stderr 含 `-stats-json is only valid when starting the data plane`、stdout 空，与 `-run-for` 的模式边界一致，不被静默忽略 |
| `DropWriteError` / `Engine.drainQueue` / `Engine.writeBatch` / `Engine.collectEgress`（`internal/forward/forward.go`） | 新增 `DropWriteError`（`String()` 为 `write_error`）。出口 owner 在队列实现 `queue.BatchDequeuer` 且设备 `BatchSize()>1` 时用 `DequeueBatch` 取一批并一次 `Write` 写出；`BatchSize()<=1` 时退回逐包 `Dequeue`+`Write`。`collectEgress` 把 `egressCh` 中已排队的包非阻塞地合并成一批（生产者仍逐包投递，否则 `Run` 下永远只形成单包批）；每批的 `[][]byte` 视图复用引擎持有的 scratch，不在热路径分配。写失败或短写按设备未接受的包数逐个记 `DropWriteError`，随后归还全部缓冲；同步 `emitEgress` 的写失败从 `queue_full` 改记 `write_error` |
| `TestEgressBatchesDequeueAndWrite` / `TestEgressBatchSizeOneWritesPerPacket`（`internal/forward/p66_egress_batch_test.go`） | `BatchSize()==4` + FIFO（`BatchDequeuer`）下 4 个队列包由 1 次 `Write` 写出且保序、backlog 0、池 0；`BatchSize()==1` 的正向对照仍为 3 次单包 `Write`，证明批量不会在不能分帧的后端上合并（Linux/Wintun/Android 均返回 1） |
| `TestEgressWriteErrorCountsDropWriteError` / `TestEgressShortWriteCountsRemainingPackets` / `TestSendWriteErrorIsNotQueueFull` | 设备 `Write` 返回错误时 2 个包全部记 drop、`queue_full==0`、池 0；4 包批中设备只接受 1 包时恰好记 2 个 drop（未接受的包）；同步 `Send` 的写失败记 1 次 drop 且池 0 |
| `TestContractEgressBatchedRunWritesOneBatchPerDrain`（`internal/contracts/p66_egress_contract_test.go`） | `config.Parse` 双接口/双路由 + `queues[1]`（`kind=fifo`、`limit=16`）→ `fifo.Register` 注册表构造 `BatchDequeuer` → `forward.New`/`AddInterface`/`Run` + `clock.VirtualClock` + `stats.Collector` + trace；`BatchSize()==8` 设备首包 `Write` 被测试闸门挂起（`waitRunning` 先等引擎读循环进入该设备，避免 `Ingest` 在 `Run` 置位前走同步写路径），随后 5 个包在 `egressCh` 排队；放行后这 5 个包被合并为 1 次 `Write`（最大批次 `==6-1`），写出顺序与 payload 一致，collector 记 6 包/0 drop，取消后池 0 |
| `TestContractEgressWriteErrorTraceAndStats` | 同一 `Run` 路径、`BatchSize()==4`、设备写恒定失败：3 个包各产生 1 条 `forward.drop(reason=write_error)`（共 3），`queue_full` 为 0，全局与接口 1 各 3 drop，取消后池 0；等待期间只轮询设备（`queue.Stats` 是单属主，不能与 `Enqueue` 并发读），collector 在 `Run` 返回后才读 |
| `TestContractEgressShortWriteCountsOnlyRejected` | 首包 `Write` 被闸门挂起、随后 3 个包合并成 1 批，设备只接受该批 1 包：`Write` 批次恰为 `[1 3]`（确定性断言，不依赖时序切分），恰好 2 个 drop（未接受的包），池 0 |
| `BenchmarkEgressDrainBatch32` / `BenchmarkEgressDrainPerPacket32`（`internal/forward/p66_egress_batch_bench_test.go`） | 2 项 `internal/forward` 包级基准（`Limit=32`、`Pool(65535)`、64 B IPv4/UDP 模板；`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`，2 轮）：批量项 `BatchSize()==32` 每轮 1 次 `Write`，中位 **11.51 µs/op**（10.42–11.93，97 allocs/op）；逐包项 `BatchSize()==1` 每轮 32 次 `Write`，中位 **16.97 µs/op**（15.79–17.16，128 allocs/op）；两项计时后均断言 `BacklogPackets==0`、`pool.Outstanding()==0`、设备收包数 `==b.N×32`，批量项另断言 `Write` 次数 `==b.N`；31 次 allocs/op 差额经 pprof 核实来自基准设备自身的逐包拷贝（`drainQueue` flat alloc 为 0），方法与边界见 `docs/benchmarks.md` §62 |
| 文档与边界 | `docs/api-contract.md` §16、`docs/CONFIG.md` §13、`docs/DESIGN.md` 附录 H、`docs/FAQ.md` §13、`docs/DEPLOYMENT.md` §13、`docs/RELEASE.md` §13、`docs/TRACE.md` P66、`docs/benchmarks.md` §62、CHANGELOG、README/docs/README 只追加 P66 小节；本文件既有编号与旧 §1–§16 保留不变 |

复验命令：

```sh
go test ./internal/stats -run '^TestSnapshotReport' -count=1 -v
go test ./internal/forward -run '^TestEgress|^TestSendWriteError' -count=1 -v
go test ./internal/contracts -run '^TestContractEgress' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneAssemblesStatsCollector$|^TestContractDataplaneStatsJSONSnapshot$|^TestContractStatsJSONRequiresDataplane$' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkEgressDrain' -benchmem -benchtime=1s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/stats ./internal/forward ./internal/contracts ./cmd/fwdstack -count=1
go test ./internal/contracts -run '^TestContractEgress' -count=10
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 3 项 stats JSON 投影单元测试、5 项 `internal/forward` 批量/写失败
单元测试、3 项跨包 `Run` 路径契约与 3 项 CLI 运行时统计契约全部 PASS；2 项
出口批量基准 2 轮 × 5 样本 PASS（批量 11.51→10.82 µs/op、逐包 16.97→15.95 µs/op，
量级一致），allocs/op 稳定为 97 与 128（差额已用 pprof 归因到基准设备拷贝）；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、目标 4 包
`-race`、`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿。本轮不改
`internal/queue` 各队列实现、`internal/config` 生产代码或 `tunio` 后端；
`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub。

## 18. P67 续记：conntrack 分片表、NAT44 SNAT/DNAT/回绕与 forward/CLI 接通（2026-12-21）

> 追加节：不改既有 §1–§17 与既有 §3.x 编号。分支 `p67-next`，基于
> `origin/main@258ea1d`（已含 P66 §17）。§3.21/§3.32 与 §17 末尾记录
> `conntrack`/`nat` 仍是 stub、`forward` 只做无状态转发、CLI 不构造二者；
> 本轮把两包落地为真实实现并接入 `forward.Engine` 与 `cmd/fwdstack`，修改
> 现有契约测试 `TestContractConfigConntrackNATBoundary`（原
> `...StayExplicitStubs`）只断言真实表/NAT44 行为，TCPTracker/gVisor/portmap
> 等其余 stub 断言保持原样。`port_map`（`internal/portmap`）、`queue/tuncake`、
> gVisor adapter 仍为 stub，不在本轮范围。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `conntrack.Table`（`internal/conntrack/conntrack.go`） | 双向 key 分片表：`Lookup` 取一取一放分片 `RWMutex` 读锁，`LastSeen`/`Packets`/`Bytes` 与全部统计为原子量，`Update` 不持表锁；`Create` 串行化、双方向 key 幂等（同 entry 二次 `Create` 返回 nil）、冲突活跃 entry 返回 `ErrExists`、关闭后返回 `ErrClosed`；容量满时按 `LastSeen` 最旧淘汰非 dying 且无 pin 的 entry（`Evictions++`），无法淘汰返回 `ErrLimit`；`Delete`/`GC`/淘汰/`Close` 对每条 entry 恰好调用一次 `OnDelete`（在释放表锁后回调） |
| 超时与 TCP 状态机（同上） | 默认 `MaxEntries=65536`、`Buckets=256`（向上取 2 的幂，上限 4096）、`GCInterval=1s`、`EstablishedTimeout=120h`（432000s）。默认超时：TCP SYN_SENT 120s、SYN_RECV 60s、未 assured established 300s、assured established=配置值、FIN_WAIT/TIME_WAIT 120s、CLOSE_WAIT 60s、LAST_ACK 30s、CLOSE 10s；UDP/ICMP/ICMPv6 30s；其它 600s。`TCPTracker.Update`：空 flags、SYN+FIN、SYN+RST 为 `DropInvalid`；非 loose 的新流纯 ACK/SYN-ACK 为 `DropInvalid`；SYN→SYN_SENT、SYN-ACK→SYN_RECV、ACK→ESTABLISHED、FIN 按方向进 FIN_WAIT/CLOSE_WAIT、双向 FIN→TIME_WAIT、LAST_ACK ACK/RST→CLOSE、RST→CLOSE；双向均见置 `StatusAssured`，established 用 `EstablishedTimeout`；同状态重复 ACK 计入 `Retrans`（饱和 255）；每次 `Update` 计入 `PerProto[proto].Packets/Bytes`（含被拒绝包） |
| `nat.NAT`（`internal/nat/nat.go`） | NAT44 规则与分配器：`ApplyDNAT` 匹配 `Enabled && Proto && Dest`，`InIf` 需等于入接口（`Hairpin=true` 时允许任意入接口），不匹配时不计数，目标非法时 `DNATFailures++` 且返回 false；命中记录 `DstXlate`/`StatusDstNAT` 并重算 `KeyOrig`/`KeyReply`，`DNATAllocs++`。`ApplySNAT` 按出接口与源前缀匹配第一条规则，`To` 为空时取 `InterfaceAddrs[outIf]`（无 IPv4 地址则 `SNATFailures++` 并返回 `ErrExhausted`）；`MappingEndpointDependent` 按 `(zone,proto,src,sport,dst,dport)` 区分映射，`EndpointIndependent` 忽略外层 `dst/dport` 复用；同 key 不同外部地址返回 `ErrExhausted`；同 entry 重复 `ApplySNAT` 幂等。端口分配：TCP/UDP 与 ICMPv4 echo（proto 1 且 `SPort!=0`）需要端口，先试首选内部端口（在范围内且空闲），冲突时用内部 tuple 的 FNV-1a 哈希起始位置线性探测；全部占用则 `PortExhausted++`/`SNATFailures++` 返回 `ErrExhausted`。`Release` 幂等、引用计数归零后释放 mapping 与端口，可直接挂 `conntrack.Config.OnDelete` |
| `nat.RewriteForward`/`RewriteReply`（包级与 `(*NAT)` 方法） | nil entry/buffer/info 返回 `ErrInvalid`；无 `SrcSet`/`DstSet` 或非 IPv4 为 no-op；forward 应用 DNAT（目的地址/端口）再 SNAT（源地址/端口），reply 用 `Orig` 还原（DNAT 还原回 reply 源、SNAT 还原回 reply 目的）；重写 IPv4 地址与非分片 L4 头并重算 IPv4 头校验和、TCP/UDP/ICMP 校验和；IPv4 UDP 零校验和保持为 0；ICMPv4 echo request（type 8）SNAT 改写 identifier 为分配的外部 ID，echo reply（type 0）还原为原始 `Orig.SPort`，并重算 ICMP 校验和；`(*NAT)` 方法在 IPv4 且存在翻译时 `Rewrites++`，包级 helper 不计数 |
| `TestLookupBidirectionalAndNATKeys` / `TestGCExpiresByProtocolAndState` / `TestCapacityEvictsOldestAndCloseClears` / `TestUpdateTCPStateMachineAndStats` / `TestLookupStatsAndZeroEntryUpdate` / `TestConcurrentCreateLookupUpdateDeleteGCDoesNotRace`（`internal/conntrack/conntrack_test.go`） | 固定双向与 NAT key 查询、UDP/TCP 超时边界（`now-last==timeout` 不删、超 1ns 删）与 `OnDelete` 仅一次、最旧淘汰/Close 清空/Close 后 `Create` 返回 `ErrClosed`、TCP 握手/FIN/双向 FIN/RST/SYN+FIN 拒绝/assured/established timeout/per-proto 包字节、nil entry 与零 tuple、4 写 + 2 读 goroutine 并发 Create/Lookup/Update/Delete/GC/Stats 无竞态/无计数下溢（`-race` 通过） |
| `TestSNATAllocationReuseAndRelease` / `TestSNATEndpointIndependentAndExhaustion` / `TestDNATForwardReplyRewriteAndChecksums` / `TestSNATUDPAndICMPRewriteChecksums` / `TestRewriteHelpersRejectInvalidAndNoop` / `TestHairpinDNATWithSNATForwardReply` / `TestSNATICMPEchoIDRemapAndDistinctHosts` / `TestConcurrentSNATAllocateRelease`（`internal/nat/nat_test.go`） | 固定 SNAT 分配/复用/释放/端口耗尽与首选后哈希探测、endpoint-dependent vs independent 复用差异、`InterfaceAddrs` 回退、DNAT forward/reply TCP 校验和、UDP/ICMP 校验和与 IPv4 UDP 零校验和保留、nil 参数 `ErrInvalid`/无翻译 no-op/disabled 无分配无计数、hairpin 忽视入接口且 reply 还原发布地址与端口、非 hairpin 入接口不匹配不命中、ICMP echo ID 重映射且在端口范围内区分不同内部主机并写入 `KeyReply` 供 reply 查找、4 goroutine 2000 次并发 SNAT/Release 全部成功且释放后端口可复用（`-race` 通过） |
| `forward.Engine` 的 conntrack/NAT 管线（`internal/forward/forward.go`） | 仅当 `Dependencies.Conntrack != nil` 时跟踪；`transportTuple` 对 TCP/UDP 取端口，对 ICMPv4/ICMPv6 echo request 把 identifier 放 `SPort`、reply 放 `DPort`，其它 ICMP 与未知协议仅按地址/协议跟踪。已有流按 `KeyOrig`/`KeyReply` 判定方向，`Update` 返回 `DropInvalid` 时记 `DropCTInvalid`（`ct_invalid`）并归还缓冲；随后按方向 `RewriteReply`/`RewriteForward`，错误记 `DropMalformed` 或 `DropNATExhausted`（`nat_exhausted`）。新流先 `Update` 校验（无效包不分配端口、不插入表），TTL<=1 记 `DropTTL` 且不分配；DNAT 在路由查找前应用、用翻译后的目的地址查路由，SNAT 在目标接口确定后、`Create` 前应用（耗尽记 `nat_exhausted`），任一失败/无路由/无目标接口/`Create` 失败（`ct_limit`）都归还缓冲且不残留表项/端口；`Create` 后递减 TTL 再走既有出口 owner。`Run` 在 `Dependencies.Conntrack != nil` 时用 `cfg.Conntrack.GCInterval`（<=0 取 1s）与注入时钟启动 `conntrackGC`，周期调用 `GC(clk.Now())`，context 取消即退出 |
| `TestIngestConntrackNATForwardReplyAndGC` / `TestForwardConntrackDropInvalidNATExhaustedAndTTL` / `TestRunConntrackGCExpiresFlowAndReleasesNATPort` / `TestIngestConntrackNATTCPSession`（`internal/forward/p67_nat_test.go`） | 固定 UDP SNAT+DNAT 正向与 reply 的地址/端口/校验和/TTL、转发后计数与 GC 删表；TCPLoose=false 下无 SYN 的纯 ACK 被判 `ct_invalid` 且 CT/NAT 均零分配；TTL=1 丢包不建表不分配；单端口范围下第二条流 `nat_exhausted`（`PortExhausted=1`/`SNATFailures=1`/`SNATAllocs=1`/`Entries=1`），删除首条 entry 后端口可复用；`Run` + VirtualClock 推进 31s 触发 GC 经 `OnDelete` 释放 NAT 端口并可重新分配；trace 按序产生 `ct_invalid`/`ttl`/`nat_exhausted` 且全局 drops 为 3；TCP 完整 SYN→SYN-ACK→ACK→RST 会话经 SNAT 双向改写、状态 SYN_SENT→SYN_RECV→ESTABLISHED→CLOSE、assured 与 5 天 established timeout |
| `TestRunDataplaneNATSNATForwardAndReply` / `TestRunDataplaneNATInvalidConfigFailsBeforeOpen` / `TestNATConfigFromConfigMapsFieldsAndRejectsInvalid`（`cmd/fwdstack/p67_nat_daemon_test.go`） | 固定 CLI `runDataplane` 真实构造 conntrack 并仅在 `nat.enabled` 时构造 `nat.NAT`、把 `nat.Release` 设为 `OnDelete`、关闭时 `ct.Close` 释放全部 NAT 端口；`scriptedDevice` 双接口下 SNAT 正反向包地址/端口/校验和/TTL 正确，SIGTERM 退出 0 且 `OnStats` 快照 `CT{Inserts:1,LookupHit:1,Entries:0}`、`NAT{SNATAllocs:1,Rewrites:2,PortExhausted:0}`；非法 `nat.mode` 在 `OpenDevice` 前以退出码 1、`stage=nat`、stderr 含 `nat.mode: unsupported mode` 失败且不打开设备；`natConfigFromConfig` 映射 mode/port 范围/hairpin/SNAT `To` 空与显式地址/DNAT `proto` 默认 tcp/`enabled`/接口地址，并对非法 mode/source/to/proto/dest 分别在打开设备前报错 |
| `TestContractConfigConntrackNATBoundary`（`internal/contracts/runtime_adapters_contract_test.go`） | `config.Parse` 归一化 `nat.mode`/`dnat.proto` 大小写与空白后映射到 `conntrack.Config`/`nat.Config`；真实 `conntrack.Table` 完成 Create（幂等）/双方向 Lookup/Update(SYN)/Stats/GC（60s 保留、121s 过期）/Lookup miss/Close 两次；真实 `nat.NAT` 完成 `RewriteForward(nil)`/`RewriteReply(nil)`=`ErrInvalid`、配置派生 DNAT 命中、SNAT 分配到配置端口范围内（动态值）、`KeyReply` 与翻译后 tuple 一致、`Stats{DNATAllocs:1,SNATAllocs:1}` 及 Release；断言 `TCPTracker`/gVisor/portmap 仍为显式 stub 的测试原样保留 |
| `docs/benchmarks.md` §63（`internal/conntrack/bench_test.go`、`internal/nat/nat_bench_test.go`、`internal/forward/p67_nat_bench_test.go`） | 8 项基准单轮 × 5 样本（`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`）：conntrack Lookup 85.70 ns/0 allocs、UpdateUDP 52.63 ns/0、CreateDelete 663.1 ns/0；NAT ApplySNATRelease 527.9 ns/136 B/2 allocs、RewriteForward 61.68 ns/0、RewriteReply 63.22 ns/0、NewFlowDecide 489.1 ns/112 B/1；forward IngestUDPConntrackNAT 667.3 ns/128 B/3 |
| 文档与边界 | `docs/CONFIG.md` §14、`docs/api-contract.md` §17、`docs/DESIGN.md` 附录 I、`docs/FAQ.md` §14、`docs/DEPLOYMENT.md` §14、`docs/RELEASE.md` §14、`docs/TRACE.md` P67、`docs/PRODUCT-GAPS.md` §7、`docs/benchmarks.md` §63、CHANGELOG、README、`docs/README.md` 只追加 P67 小节；既有 §1–§17 与旧 stub 历史描述保留。本轮不改 `internal/config` 校验/默认值、`internal/portmap`、`internal/queue`、`internal/tcpterm` 或 `tunio` 后端 |

复验命令：

```sh
go test ./internal/conntrack ./internal/nat ./internal/forward -count=1
go test ./internal/contracts -run '^TestContractConfigConntrackNATBoundary$' -count=1 -v
go test ./cmd/fwdstack -run '^TestRunDataplaneNAT|^TestNATConfigFromConfig' -count=1 -v
go test -race ./internal/conntrack ./internal/nat ./internal/forward -count=1
GOMAXPROCS=1 taskset -c 19 go test ./internal/conntrack ./internal/nat ./internal/forward \
  -run '^$' -bench 'Benchmark(TableLookupHit|TableUpdateUDP|TableCreateDelete|NATApplySNATRelease|NATRewriteForwardUDP|NATRewriteReplyUDP|NATNewFlowDecide|ForwardIngestUDPConntrackNAT)$' \
  -benchmem -benchtime=1s -count=5
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1 -p 1
```

本轮新增 6 项 conntrack 单元测试、8 项 NAT 单元测试、4 项 forward 集成测试、
3 项 CLI/映射测试，更新 1 项契约测试，新增 8 项基准（`docs/benchmarks.md` §63）。
`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、目标三包 `-race`、全量
`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿；基准 8 项均为 PASS。

## 19. P67 续记：fair IPv6 AQM 与 `flow_limit`/`flow_drop_threshold`/`drop_interval` 交互契约（2026-12-20）

> 追加节：不改既有 §1–§17 与既有 §3.x 编号。分支 `p67-par-contract`，基于
> `origin/main@258ea1d`（已含 P66 §17 与 §62）。§4 明确列出的未覆盖项
> “AQM 与 `flow_limit`/`flow_drop_threshold` 在 IPv6 下的交互”此前只有
> IPv4 的 fair AQM 契约（P60）与 IPv4 的 `flow_drop_interval` 契约（P63）；
> 本轮补齐 IPv6 5 元组 FlowHash 下的共享/每流 AQM、`flow_limit` 硬上限与
> 确定性采样优先级，并新增 2 项 IPv6 fair AQM 拒绝路径包级基准
> （`docs/benchmarks.md` §64，接续 main 现有最大 §63）。不新增依赖，不改
> `internal/queue/shaper`、`internal/forward`、`internal/config` 或 CLI 生产
> 代码；`portmap`/`queue/tuncake`/gVisor adapter 仍为 stub（`conntrack`/`nat` 已由 main §18 落地）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestP67FairIPv6FlowLimitWinsOverPerFlowAQM`（`internal/queue/shaper/p67_ipv6_aqm_test.go`） | IPv6 40 B 包、`limit=4`/`flows=2`/`flow_limit=2`/`flow_drop_threshold=1`/`flow_drop_interval=2`：flow 11 首包入队；第二个包命中 per-flow 候选 1 返回 `ResultAQMDropped`；第三个包候选 2 入队；第四个包在 `flow_limit=2` 处被硬上限拦截，返回 `ResultDropped` 并记 `flow_full`，**不推进** per-flow sampler；出队首包后 flow 计数降为 1，下一包命中候选 3 仍为 `ResultAQMDropped`（若过期采样器被推进则会误放行），`aqm_drop=2`/`flow_full=1`，入队 IPv6 包的 DSCP/ECN 字节与 `Meta.ECN` 保持不变，`Close` 后池 0 |
| `TestP67FairIPv6SharedAQMPrecedesFlowTable`（同上） | `flows=1`、共享 `drop_threshold=1`/`drop_interval=2` 且 per-flow 阈值同时开启：flow 11 首包占满唯一 flow 槽；共享候选 1 的 flow 22 包在 flow 查找前被 `ResultAQMDropped` 丢弃且不新建 flow；共享候选 2 的 flow 33 包通过采样器后仍被 flow 表容量拦截为 `ResultDropped`（`flow_table_full`）且不新建 flow；共享候选 3 的 flow 11 包再次 `ResultAQMDropped`，flow 11 自己的 sampler 全程未推进；统计 `Packets=1/Drops=3/aqm_drop=2/flow_table_full=1/flow_full=0`、`len(flows)==1`，出队后池 0 |
| `TestContractFairAQMFlowLimitIPv6ForwardRunAndStats`（`internal/contracts/p67_fair_ipv6_aqm_contract_test.go`） | `config.Parse` IPv6 双接口双路由 + `fair` `limit=6`/`rate=800`/`burst=53b`/`flows=2`/`quantum=51`/`flow_limit=3`/`ecn_threshold=2`/`drop_threshold=4`/`drop_interval=2`/`flow_drop_threshold=2`/`flow_drop_interval=2` → `shaper.RegisterFair` 注册表（构造 `*shaper.Fair` 与 `BatchDequeuer`）→ `forward.New`/`Ingest` + `clock.VirtualClock` + `stats.Collector` + 内存 trace + `Run`：首包立即写出；flow A 的 per-flow 候选 1 丢/2 放/3 丢、第 4 个候选前先命中 `flow_limit=3` 记 `flow_full`；flow B 由 forward 的 IPv6 5 元组 FlowHash 建流，`drop_threshold=4` 后共享采样器候选取 1 丢/2 放/3 丢/4 放但随后被 flow B 独立 per-flow 候选 1 丢/5 丢/6 放，末包再被硬 `limit` 拦截为 `queue_full`；队列/collector/engine 三层快照一致为 7 包/357 B/7 drops（`aqm_drop=5`/`flow_full=1`/`queue_full=1`），`Run` 前 6 backlog，按精确 490 ms + 5×510 ms 以 DRR 顺序 A1/B1/A2/B2/A3/B3 写出，`ecn_threshold=2` 只把前 5 个 ECT 包标 CE（最后 Not-ECT 保持），三层最终 5 marks/0 backlog，`forward.drop` trace 恰好 `reason=aqm`×5 + `reason=queue_full`×2（bytes=51），`Close` 后池 0 |
| `TestContractDataplaneFairAQMFlowLimitIPv6`（`cmd/fwdstack/p67_fair_ipv6_aqm_contract_test.go`） | CLI `runDataplane` IPv6 数据面挂 `fair` `limit=4`/`rate=800`/`burst=53b`/`flows=2`/`quantum=51`/`flow_limit=3`/`drop_threshold=3`/`drop_interval=2`/`flow_drop_threshold=1`/`flow_drop_interval=2`：首个包立即写出，flow A 依次 per-flow 丢/放/丢/放填到 3 包，flow B 的 b01 被共享候选 1 丢、b02 通过共享候选 2 入队成第 4 包、b03 在硬 limit 处 `queue_full`；真实 800 bit/s 令牌重填下按 DRR 写出 a01→b02→a03→a05（首延迟 ≥300 ms 对应 490 ms 理论值），IPv6 51 B 包的 hop limit=63、DSCP/ECN 不变、地址/端口/UDP 伪首部校验和/payload 保持，tun0 无写；trace 恰好 1 条 `queue.attach(kind=fair,limit=4)`、3 条 `forward.drop(reason=aqm,ifindex=1,bytes=51)` 与 1 条 `forward.drop(reason=queue_full,ifindex=1,bytes=51)`，SIGTERM 退出 0、stderr 空、设备关闭 |
| `BenchmarkForwardFairSharedAQMDropRejectIPv6` / `BenchmarkForwardFairPerFlowAQMDropRejectIPv6`（`internal/forward/p67_ipv6_aqm_bench_test.go`） | 2 项 `internal/forward` IPv6 fair AQM 拒绝路径包级基准（64 B IPv6/UDP 模板、`Limit=64`、`Pool(65535)`；`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`）：共享项 `drop_threshold=1` 预填后每次 `Ingest` 走 IPv6 解析/路由/TTL/FlowHash 标注 + 共享阈值采样丢弃（不查 flow）；per-flow 项 `flow_limit=4`/`flow_drop_threshold=1` 预填与循环同源端口的 flow 后每次通过 `flow_limit` 硬检查再被该 flow 采样器丢弃；中位 **704.8 ns/op**（652.8–1211）与 **662.7 ns/op**（661.9–683.4），均 104 B/op、2 allocs/op，计时后断言恰好 `b.N` 次 `aqm_drop`、`Packets=1`、backlog=1、0 `flow_full`/`flow_table_full`/`ECNmarks`；方法与边界见 `docs/benchmarks.md` §64 |
| 文档与边界 | 本文件只追加 §19；`docs/benchmarks.md` 只追加 §64；不改既有 §1–§18/§63 与旧测试；`go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿后仅推分支 `p67-par-contract` |

复验命令：

```sh
go test ./internal/queue/shaper -run '^TestP67' -count=1 -v
go test ./internal/contracts -run '^TestContractFairAQMFlowLimitIPv6' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplaneFairAQMFlowLimitIPv6$' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForwardFair(Shared|PerFlow)AQMDropRejectIPv6$' -benchmem -benchtime=1s -count=5
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/queue/shaper ./internal/contracts ./internal/forward ./cmd/fwdstack -count=1
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 2 项 shaper 包级测试、1 项跨包 `forward.Engine.Run` 契约与 1 项
CLI 数据面契约全部 PASS；2 项 IPv6 fair AQM 拒绝路径基准 5 样本 PASS，B/op
与 allocs/op 在 5 个样本内稳定为 104/2，中位数与范围见 `docs/benchmarks.md`
§64；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、目标 4 包
`-race`、`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿。本轮不改
生产代码，未实现的 `portmap`/`queue/tuncake`/gVisor adapter
仍为 stub（`conntrack`/`nat` 已由 main §18 落地）。

## 20. P68 续记：portmap `-L/-R` Manager 落地与 CLI `-L` 数据面接通（2026-12-21）

> 追加节：不改既有 §1–§18 与既有 §3.x 编号。分支 `p68-next`，基于
> `origin/main@928e1bf`（已含 P67 §18/§19 与 benchmarks §63/§64）。§3.x/§18/§19 末尾记录 `portmap` 仍为
> stub、`port_map` 不生效；本轮把 `internal/portmap` 落地为真实 `Manager`
> 并把启用 `direction: L` 的映射接入 `cmd/fwdstack` 数据面。更新既有契约测试
> `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` 中 portmap 的 stub
> 断言为真实行为，测试名与 gVisor/TCPTracker stub 断言保持；CLI `-R` 因无
> nexus `RemoteTransport` 在打开设备前失败，gVisor 与 `tuncake` 仍为 stub。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `portmap.Manager` 接口（`internal/portmap/portmap.go`） | `Apply(ctx, specs)`/`Status() []Status`/`Stats() Stats`/`Close(ctx)`；`NewManager(cfg, st, d, pub, rt ...RemoteTransport)` 第五参为可选变参，旧四参调用兼容，`d == nil` 回退 `net.Dialer`；`st` 仅 `-L` 需要、`rt` 仅 `-R` 需要，缺失返回 `ErrMissingDependency`；`Close` 幂等、`Close` 后 `Apply` 返回 `ErrClosed`；`Status` 按 `Spec.ID` 排序并提供 `Spec`/`Listening`/`Active`/`LastError`；`Stats` 提供 `Accepts`/`Dialed`/`Active`/`Bytes`/`Errors`/`Rejected` |
| spec 归一化与校验 | `Apply` 先校验全部声明并以 `errors.Join` 聚合 `ErrInvalidSpec` 且不触碰既有状态：`id` 去空白非空唯一；`direction` 只能 `LocalForward`/`RemoteForward`；`proto` 留空归一化 `tcp` 且仅接受 `tcp`；`bind` 有效且端口非 0，IPv4-mapped 地址 unmapped 归一化；同 `direction+bind` 不允许重复（含禁用条目）；`target` 去空白非空且为 `host:port`，host 非空、端口 `1..65535`，`unix:` 明确拒绝；`IdleTimeout`/`MaxConns` 非负 |
| 声明式 reconcile 与发布 | 缺失的旧映射停止并 `Unpublish`；禁用映射停止监听/`Unpublish` 但保留状态行；同 `direction+bind` 的 target/参数变化原地 `Publish` 新 spec 并更新状态（不重建 listener、不断已有连接）；`bind` 或方向变化先 `startMapping` 新 listener，成功后再 `stopMapping` 旧 listener；`Publish` nil 跳过，最多尝试 3 次（重试间隔 10ms，遵守 `ctx`），失败时关闭刚建 listener/取消 accept 并记录 `Status.LastError`；`Unpublish` 仅在原映射实际监听时调用 |
| listener 与连接生命周期 | `-L` 经 `tcpterm.Stack.Listen(bind)`，`-R` 经 `RemoteTransport.Listen(ctx, spec)`（`netListener` 将 context 取消转换为关闭底层 listener）；`halfConn` 统一；accept 计数 `Accepts++`；`MaxConns > 0` 时活跃连接数达到上限立即关闭新连接并 `Rejected++`，不发起 dial；dial 超时 10s，成功 `Dialed++`，失败记 `Errors`/`LastError` 并关闭入站；relay 为两个 goroutine + 32 KiB `sync.Pool` buffer 双向拷贝，正常 EOF 传播 `CloseWrite`/`CloseRead` 半关闭，错误/超时关闭两侧，双向总字节累计 `Bytes`；空闲超时默认 5m（`IdleTimeout <= 0` 取默认），随读写活动刷新 deadline，超时计 `Errors`；accept 非 timeout 错误 `Errors++`、记录 `LastError`、`Listening=false` 并退出循环 |
| `Close(ctx)` | 停止全部 listener/取消 accept，仅对曾监听的映射 `Unpublish`，按 deadline 等待活跃连接排空；超时强制关闭活跃连接、`Errors++` 并返回 `ctx.Err()`（`errors.Join`）；重复 `Close` 返回 `nil`；关闭后重复关闭不重复 `Unpublish` |
| `TestSpecValidationAndDuplicateErrors` / `TestMissingDependencyReportsStatusAndError` / `TestLocalForwardBidirectionalHalvesAndStatus` / `TestMaxConnsRejectsWithoutDialing` / `TestDialFailureAndLastError` / `TestPublishRetryFailureReconcileAndUpdate` / `TestUnexpectedAcceptFailureMarksNotListening` / `TestRemoteForwardUsesTransportAndDialer` / `TestIdleTimeoutClosesActiveRelay` / `TestCloseDeadlineForcesActiveConnectionAndReturnsError` / `TestApplyCanceledPublishContext`（`internal/portmap/portmap_test.go`） | 11 项确定性单测，使用 fake stack/listener/dialer/publisher/remote 与内存双工 pipe：非法 spec 与重复 id/bind（含禁用 bind）、缺失 `-L` 栈/`-R` transport 错误及状态 `LastError`、`-L` 双向+半关闭+`Status`/`Stats`、`MaxConns` 不 dial 并计 `Rejected`、dial 失败记 `Errors`/`LastError`、publish 失败重试与原地更新/禁用/移除/换 bind 回滚及失败保留旧状态、listener 被关闭触发致命 accept 后 `Listening=false` 且 `Errors` 不重复、`-R` transport+自定义 dialer、空闲超时关闭活跃连接并计错误、短 deadline `Close` 强制关闭并返回 `DeadlineExceeded` 且 `Errors>0`、取消的 `Apply` 上下文关闭并清理 listener；`go test -race ./internal/portmap -count=1` PASS |
| `cmd/fwdstack` 的 `port_map:` 接线（`cmd/fwdstack/daemon.go`） | `portMapSpecsFromConfig` 在打开设备前校验并映射全部 `port_map` 条目（id 非空唯一、bind 合法非 0 且 unmap、direction L/R、同 direction+bind 不重复、proto 留空或 tcp、target host:port 端口 1..65535、idle_timeout/max_conns 非负）；非法或启用 `R` 映射时 `runDataplane` 以退出码 1、`stage=portmap`、stderr 字段错误失败且 `OpenDevice` 0 次；禁用 `R` 允许启动；启用 `L` 时按 `tcp.*` 构造 native TCP 栈（`MaxConns`/`RecvBuffer`/`SendBuffer`/`IdleTimeout`/`ShutdownGrace`/`MaxConnsPerListener`/`ConnRate`/`ConnBurst`/`Trace`）与共享 `hostpath.Table`，注入 `forward.Dependencies.HostPath/TCPTerm`，native `SetSink` 调 `engine.Send`；`portMgr.Apply` 成功后将每个启用 `L` 的 `spec.Bind` 注册到 `hostpath.AddListener`；停止顺序为关闭设备 → `portMgr.Close(5s)` → `engine.Close` → `tcpStack.Close` → `ct.Close` |
| `TestRunDataplaneLocalPortMapHandshake` / `TestRunDataplaneLocalPortMapRelaysBytes` / `TestRunDataplaneRemotePortMapFailsBeforeOpen` / `TestPortMapSpecsFromConfigMapsAndRejectsInvalid` / `TestRunDataplaneInvalidPortMapFailsBeforeOpen` / `TestRunDataplaneDisabledRemotePortMapStarts`（`cmd/fwdstack/p68_portmap_daemon_test.go`） | 6 项 CLI/映射测试：启用 `-L` 经真实 native 栈完成 SYN→SYN-ACK 握手；真实本地 TCP target 经 `-L` 双向转发 `hello`/`world`、校验回复 IPv4/TCP 校验和与端口并在 SIGTERM 后干净退出；启用 `-R` 在 `OpenDevice` 前以退出码 1、`stage=portmap` 失败且不输出启动行；config→spec 映射补齐字段并拒绝空 id/重复 id/重复 bind（含禁用项）/非法 bind/端口 0/方向/proto/target/负 idle/max；非法 `target`/空 `id` 在打开设备前退出 1；禁用 `-R` 可正常启动并 SIGTERM 退出 0 |
| `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs`（`internal/contracts/runtime_adapters_contract_test.go`） | portmap 断言更新为真实 `portmap.NewManager`（无栈/无 transport 时 `Apply` 返回 `ErrMissingDependency` 且 `Status.LastError` 非空、空 spec `Apply` 成功、`Stats` 可读、`Close` 幂等、`Close` 后 `Apply` 返回 `ErrClosed`）；测试名与 gVisor/TCPTracker 仍为显式 stub 的断言保持不变 |
| 文档与边界 | `docs/CONFIG.md` §15、`docs/api-contract.md` §18、`docs/DESIGN.md` 附录 J、`docs/FAQ.md` §15、`docs/DEPLOYMENT.md` §15、`docs/RELEASE.md` §15、`docs/TRACE.md` P68、`docs/PRODUCT-GAPS.md` §8、`docs/benchmarks.md` §65、CHANGELOG、README、`docs/README.md` 与 examples 注释只追加 P68 小节；既有 §1–§19 与旧 stub 历史描述保留。本轮不改 `internal/config` 校验/默认值、`internal/tcpterm`、`internal/forward`、`internal/queue` 或 `tunio` 后端；未新增独立基准，不把既有基准数字改标为 P68 |

## 21. P65 续记：fair/prio AQM 早丢弃的 IPv6 跨包/CLI/SendUDP 契约、AQM×ECN 组合与 forward IPv6 拒绝基准（2026-12-20）

> 追加节：不改既有 §1–§20 与既有 §3.x 编号；§13–§19 的 P63/P64/P66/P67 与 §20 的 P68 记录保留不变。分支
> `p65-par-bench`，基于 `origin/main@928e1bf`（已含 P63 §15/§16、P66 §17、P67 §18/§19 与 benchmarks §61/§62/§63/§64）；
> 只新增契约测试、`internal/forward` 包级基准与文档，不改生产代码。核对既有
> 覆盖后仍有以下缺口：§14 只把 fair/prio 的阈值 **ECN 标记** 扩到 IPv6，AQM
> **早丢弃** 的 IPv6 路径只在 `internal/queue/shaper` 包级（§8/§10）与
> `shaper` 单 kind 的 `forward.Engine.Run`（§10 的 P61 续记）验证过，fair/prio
> 的 IPv6 AQM 拒绝经 `config.Parse` → `queue.Registry` → `forward.Engine` 与
> CLI `runDataplane` 都没有契约；P61 的 `SendUDP` AQM/hard-limit 区分只在
> `shaper`+IPv4 上固定（`internal/forward/p61_aqm_direct_test.go`），fair/prio 与
> IPv6 的本地生成路径未覆盖；AQM 早丢弃与阈值 ECN 标记 **同时开启** 时“被拒包
> 不标记、放行包按剩余计数标记”的组合只在 `shaper`+IPv6（§10 P61 续记）与
> `fifo`（§11/§12）上验证，fair 的共享/per-flow 双阈值与 prio 的严格优先级
> 下都没有组合契约；`docs/benchmarks.md` 也没有 fair/prio 的 IPv6 AQM 拒绝
> 数字（§60 只有 IPv4）。本轮补齐上述缺口，并把 2 项 forward IPv6 基准追加为
> `docs/benchmarks.md` §66（接续 main 现有最大 §65，不改既有编号）。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestContractFairAQMThresholdIPv6ForwardRunAndStats`（`internal/contracts/p65_aqm_ipv6_contract_test.go`） | `config.Parse` IPv6 双接口/双路由 + `queues[1]`（`kind=fair`、`limit=6`、`rate=800`、`burst=53b`、`flows=2`、`quantum=51`、`flow_limit=4`、`drop_threshold=3`、`flow_drop_threshold=2`）→ `shaper.RegisterFair` 注册表构造 `*shaper.Fair` 且实现 `BatchDequeuer` → `forward.New`/`Ingest`/`Run` + `clock.VirtualClock(1_000)` + `stats.Collector`：即时 51 B IPv6/UDP a01 在空队列立即写出；A 流 a02/a03 依次入队到 per-flow count 2，a04 被 `flow_drop_threshold=2` 拒绝（共享计数仍 2）；B 流 b01 把共享计数填到 3，b02 被共享 `drop_threshold=3` 拒绝（非 `flow_full`/`flow_table_full`）；4 包按 DRR 在精确 490/510/510 ms 写成 a01/a02/b01/a03，每包 51 B、hop limit 63、IPv6 地址/DSCP 0/ECN 0/UDP 伪首部校验和/payload 均保持；queue/collector/engine 三层快照运行前 4 包/204 B/2 drop/0 mark/3 backlog，运行后 4 包/204 B/2 drop/0 mark/0 backlog，仅 `aqm_drop` 一类原因，`Close` 后池 0 |
| `TestContractPrioAQMThresholdIPv6ForwardRunAndStats` | `config.Parse` IPv6 + `queues[1]`（`kind=prio`、`limit=4`、`rate=800`、`burst=53b`、`bands=2`、`dscp=46=0`、`default_band=1`、`drop_threshold=2`）→ `shaper.RegisterPrio` → `forward.Run`：即时 h01(DSCP46) 写出；l01/h02 把共享计数填到 2，h03(DSCP46) 与 l02 均被共享 `drop_threshold=2` 拒绝（高优先级不豁免）；3 包按严格优先级在精确 490/510 ms 写成 h01/h02/l01，DSCP 46/46/0、ECN 0 保持；三层快照 3 包/153 B/2 drop/0 mark/0 backlog，仅 `aqm_drop`，`Close` 后池 0 |
| `TestContractFairAQMECNInterplayIPv6ForwardRunAndStats`（`internal/contracts/p65_aqm_ecn_interplay_ipv6_contract_test.go`） | `kind=fair`、`limit=8`、`rate=800`、`burst=53b`、`flows=2`、`quantum=51`、`drop_threshold=4`、`ecn_threshold=3`、`flow_ecn_threshold=2` 同时开启：即时 i01(DSCP46/ECT(0)) 在计数 1 低于全部阈值保持 ECT(0)；A 流 a01/a02/a03 与 B 流 b01 把共享计数填到 4，a04 被共享 `drop_threshold=4` 拒绝且**不被标记、不计入 ECNMarks**；4 包按 DRR 在精确 490/510/510/510 ms 写成 a01/b01/a02/a03，计数依次 4/3/2/1，a01 与 b01 由共享 `ecn_threshold=3` 标 CE、a02 在共享计数已降到 2 时仅由 per-flow `flow_ecn_threshold=2` 标 CE、a03 为 Not-ECT 保持 0；三层快照运行前 5 包/255 B/1 drop/0 mark/4 backlog，运行后 5 包/255 B/1 drop/3 mark/0 backlog，`Close` 后池 0 |
| `TestContractPrioAQMECNInterplayIPv6ForwardRunAndStats` | `kind=prio`、`limit=6`、`rate=800`、`burst=53b`、`bands=2`、`dscp=46=0`、`default_band=1`、`drop_threshold=3`、`ecn_threshold=2` 同时开启：即时 i01(高 band/ECT(0)) 在计数 1 保持 ECT(0)；l01(低)/h01(高)/l02(低) 把共享计数填到 3，h02(高/ECT(1)) 与 l03(低/ECT(1)) 均被共享 `drop_threshold=3` 拒绝且不标记；3 包按严格优先级在精确 490/510/510 ms 写成 h01/l01/l02，计数 3/2/1，h01 与 l01 由 `ecn_threshold=2` 标 CE、l02 为 Not-ECT 保持 0；三层快照 4 包/204 B/2 drop/2 mark/0 backlog，`Close` 后池 0 |
| `TestP65ForwardSendUDPFairAQMDropIPv6` / `TestP65ForwardSendUDPPrioAQMDropIPv6`（`internal/forward/p65_sendudp_aqm_test.go`） | 本地生成路径的 fair/prio IPv6 对照：IPv6 拓扑 `2001:db8:1::/64`→`2001:db8:2::/64`，`NewFair`/`NewPrio`（`limit=4`、`rate=100gbit`、`burst=1mb`、`drop_threshold=1`，prio 另加 `bands=2`/`dscp=46=0`/`default_band=1`）挂到接口 1，预填 1 个 51 B 池化包命中共享阈值；`SendUDP` 返回 `ErrAQMDropped` 且**不是** `ErrEgressFull`，tun1 写 0 次，队列快照 1 包/51 B/1 drop/1 backlog/仅 `aqm_drop`，collector 与 engine 的全局/接口 1 丢弃各 1，`trace` 恰好 1 条 `forward.drop(reason=aqm, ifindex=1, bytes=51)`；prio 项同时证明共享阈值判断位于 DSCP→band 分类之前（DSCP 46 高 band 也被拒） |
| `TestContractDataplaneFairAQMThresholdIPv6`（`cmd/fwdstack/p65_aqm_ipv6_contract_test.go`） | CLI `runDataplane` + 双 `scriptedDevice`：tun1 挂载 `kind=fair`/`limit=6`/`rate=800`/`burst=53b`/`flows=2`/`quantum=51`/`flow_limit=4`/`drop_threshold=3`/`flow_drop_threshold=2`，trace 写 `queue.attach(iface=tun1,ifindex=1,kind=fair,limit=6)` 且 stdout 含 `queues=1`；6 包 a01/a02/a03/a04/b01/b02 中 a04 与 b02 被拒，4 包按 DRR 写出且首延迟 >=300 ms（真实 800 bit/s 重填），每包 51 B、hop limit 63、IPv6 地址/DSCP 0/ECN 0、UDP 伪首部校验和与 payload 保持；`forward.drop` 恰好 2 条且均 `reason=aqm`/`ifindex=1`/`bytes=51`；tun0 无写、无多余写；SIGTERM 退出 0、stderr 空、两设备关闭 |
| `TestContractDataplanePrioAQMThresholdIPv6` | 同文件：tun1 挂载 `kind=prio`/`limit=4`/`bands=2`/`dscp=46=0`/`default_band=1`/`drop_threshold=2`；5 包 h01/l01/h02/h03/l02 中 h03 与 l02 被拒，3 包按严格优先级写成 h01/h02/l01，DSCP 46/46/0、ECN 0 保持，首延迟 >=300 ms，`queue.attach(kind=prio,limit=4)`，`forward.drop` 恰好 2 条 `reason=aqm`/`bytes=51`，退出 0、设备关闭 |
| `BenchmarkForwardFairAQMDropRejectIPv6` / `BenchmarkForwardPrioAQMDropRejectIPv6`（`internal/forward/p65_aqm_ipv6_bench_test.go`） | 新增 2 项 `internal/forward` 包级 IPv6 基准（`Limit=64`、`Pool(65535)`、51 B IPv6/UDP 模板；1 轮 × 5 样本，`GOMAXPROCS=1 taskset -c 19 -benchtime=1s -count=5`）：fair 共享阈值 `drop_threshold=1` 预填 1 包后每次 `Ingest` 断言 `VerdictDrop`，中位 **891.2 ns/op**（875.1–923.7，176 B/op、4 allocs/op）；prio `bands=2`/`dscp=46=0`/`default_band=1` 同口径，中位 **958.2 ns/op**（917.8–971.6，176 B/op、4 allocs/op）；两项计时后均断言 `Packets=1`、`Bytes=51`、`Drops=Reason["aqm_drop"]=b.N`、`ECNMarks=0`、`BacklogPackets=1`、`BacklogBytes=51`、仅 `aqm_drop` 一类原因；方法与边界见 `docs/benchmarks.md` §66 |

复验命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test -race ./internal/portmap -count=1
go test ./internal/contracts -run '^TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs$' -count=1 -v
go test ./cmd/fwdstack -run '^TestRunDataplaneLocalPortMap|^TestRunDataplaneRemotePortMap|^TestPortMapSpecsFromConfig|^TestRunDataplaneInvalidPortMap|^TestRunDataplaneDisabledRemotePortMap' -count=1 -v

go test ./internal/contracts -run '^TestContract(Fair|Prio)AQMThresholdIPv6|^TestContract(Fair|Prio)AQMECNInterplayIPv6' -count=1 -v
go test ./internal/forward -run '^TestP65ForwardSendUDP(Fair|Prio)AQMDropIPv6$' -count=1 -v
go test ./cmd/fwdstack -run '^TestContractDataplane(Fair|Prio)AQMThresholdIPv6$' -count=1 -v
GOMAXPROCS=1 taskset -c 19 go test ./internal/forward -run '^$' \
  -bench '^BenchmarkForward(Fair|Prio)AQMDropRejectIPv6$' -benchmem -benchtime=1s -count=5
go test -race ./internal/contracts ./internal/forward ./internal/queue/fifo ./internal/queue/shaper -count=1
go test -race ./cmd/fwdstack -run '^TestContractDataplane(Fair|Prio)AQMThresholdIPv6$' -count=1 -v
go test ./... -count=1 -p 1
git diff --check
```

结果：新增 11 项 `internal/portmap` 单测与 6 项 CLI/映射测试、更新 1 项 portmap
契约测试；`go test -race ./internal/portmap`、目标契约测试、CLI 映射测试、
`gofmt -l .`（无输出）、`go build ./...`、`go vet ./...`、全量
`go test ./... -count=1 -p 1` 与 `git diff --check` 均通过。本轮未新增基准
（`docs/benchmarks.md` §65），不改既有队列/TCP 栈实现或配置校验；CLI `-R`
需要未来 nexus `RemoteTransport`，portmap 自身 `Status`/`Stats` 尚未进入
`-stats-json`。

结果：新增 2 项 IPv6 AQM 跨包契约（fair/prio 经 `forward.Engine.Run`）、2 项
AQM×ECN 组合契约（fair 双阈值与 prio 严格优先级）、2 项 `SendUDP` 本地生成
IPv6 AQM 拒绝契约与 2 项 CLI IPv6 AQM 数据面契约全部 PASS；2 项 forward IPv6
AQM 基准 1 轮 × 5 样本 PASS（fair 中位 891.2 ns/op、范围 875.1–923.7；
prio 中位 958.2 ns/op、范围 917.8–971.6，仅作同机量级记录），B/op 与
allocs/op 在 5 个样本内稳定为 176/4；`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、
`go test ./... -count=1 -p 1` 与 `git diff --check` 全绿。`-race` 方面，
`internal/contracts`/`internal/forward`/`internal/queue/fifo`/`internal/queue/shaper`
四个包与本节新增的 2 项 CLI IPv6 AQM 测试（`-run` 定向）均通过，
`go test -race ./cmd/fwdstack`（整包）在本分支最终状态同样通过。
过程中曾观察到两类**非确定性**失败并已分别定位：（1）P60 遗留的
`cmd/fwdstack/aqm_contract_test.go` 中 `startAQMDataplane` 的守护协程写
`bytes.Buffer`、`waitWrite` 在测试协程同时 `String()` 读取，在超时/失败路径
上会报数据竞争；（2）本文件同类的 `stdout`/`stderr` 读取。本文件已改用
互斥锁保护的 `p65SyncBuffer`（`Write`/`String`/`Len`/`Contains` 全部加锁），
定向 `-race` 与整包 `-race` 均无报告；遗留夹具
`cmd/fwdstack/aqm_contract_test.go` 本轮未修改（其失败仅在负载高时的超时
路径触发，整包重跑通过），如需彻底消除应另开一轮改用同样加锁缓冲。本轮不改
`internal/queue/fifo`、`internal/queue/shaper`、`internal/forward`、
`internal/config` 生产代码；`conntrack`/`nat`/`portmap`/`queue/tuncake`/gVisor
adapter 仍为 stub。

### 21.1 并入 `origin/p65-par-contract` 的缺失覆盖（2026-12-21）

并入自 `origin/p65-par-contract` 的缺失覆盖（原对比基于 `origin/main@928e1bf`；本轮 rebase 到
`origin/main@8731f96` 后复验通过）：其主线与本支高度重叠，但仍有本支缺失的可执行覆盖，
已按“保留双方全部代码/测试”并入本支：

- CLI 数据面：`cmd/fwdstack/p65_aqm_ipv6_marking_contract_test.go` 新增
  `TestContractDataplaneFairAQMThresholdIPv6Marking` 与
  `TestContractDataplanePrioAQMThresholdIPv6Marking`，固定 6 包/5 包场景下空队列即时包与
  DSCP/ECN（ECT(0)/ECT(1)）原样保留、DRR/严格优先级写出顺序、`queue.attach`、2 条
  `forward.drop(reason=aqm,bytes=51)`、tun0 零写与 SIGTERM 干净退出；并向 `tun0.readCh`
  投递加超时保护。
- 跨包契约：`internal/contracts/p65_no_marking_ipv6_contract_test.go` 新增
  `TestContractFairAQMThresholdIPv6NoMarkingForwardRunAndStats` 与
  `TestContractPrioAQMThresholdIPv6NoMarkingForwardRunAndStats`，在未配置 ECN 阈值时校验
  即时包与放行包的 DSCP/ECN（含 ECT(1)）不被改写、精确 490/510 ms 虚拟时钟排空与三层快照。
- 包级基准：`internal/forward/p65_perflow_aqm_bench_test.go` 新增
  `BenchmarkForwardFairFlowAQMDropReject`，补齐 fair `flow_drop_threshold` per-flow 拒绝路径
  的 IPv4 64 B 基准（与共享阈值基准及 IPv6 基准并列）。

合计 12 项契约测试（原有 8 项 + 并入 4 项）与 3 项 forward 基准（原有 2 项 + 并入 1 项）；
上述用例与基准内建断言均已在最新 main 基线上实测通过，编号仍沿用本文件 §21 与
`docs/benchmarks.md` §66；rebase 到 `origin/main@8731f96` 后 `go build ./...`、`go vet ./...`
与 `go test ./... -count=1` 全绿。

## 22. P69 续记：常驻 HTTP 观测端点、`metrics` 配置与 Prometheus 投影（2026-12-21）

> 追加节：不改既有 §1–§21 与既有 §3.x 编号。分支 `p69-next`，基于
> `origin/main@212eb6e`（已含 P68 §20、P67 §18/§19、P66 §17 与 P65 §21）。§17/§18 及
> `docs/api-contract.md` §16 记录 `-stats-json` 只在进程退出前输出一次；
> 本轮新增可选常驻端点作为运行中采样能力，不替换 `-stats-json`，也不改
> `conntrack`/`nat`/`forward`/`queue` 热路径与既有 trace 事件词汇。
> `internal/queue/tuncake`、`internal/tcpterm/gvisor` 与 `log_level` 落地及
> 磁盘背压策略仍不在本轮范围。

| 契约测试/基准/文档 | 固定行为 |
|---|---|
| `TestMetricsDefaultsAndParse` / `TestMetricsValidation`（`internal/config/metrics_test.go`） | `Default()` 为 `metrics.enabled=false`、`metrics.listen="127.0.0.1:9100"` 且 `Validate()` 通过；仅写 `enabled: true` 保留默认 listen；`listen` 首尾空白被去除；`Write`→`Parse` 与配置值深等价；缺端口、非数字/0/70000 端口、host 空白、NUL 地址均返回 `*ValidationError` 且消息含 `metrics.listen`/`invalid port`/`whitespace`/`NUL` |
| `TestFwdStatsEndpointMatchesSnapshotJSON`（`internal/livestats/livestats_test.go`） | `GET /debug/fwdstats` 返回 200、`Content-Type=application/json`、`Cache-Control=no-store`、`X-Content-Type-Options=nosniff`、`Content-Length` 等于响应字节数；body 为单行紧凑 JSON + `\n`，可解码为 `stats.Report`，`global`/`ifaces`（十进制键）/`queues`（含 backlog、ms 延迟、reason 对象）/`conntrack`/`nat`/`tcpterm` 均来自同一 `stats.Collector` 快照且字段值一致 |
| `TestFwdStatsEndpointIsStableForStaticSnapshot` / `TestHandlerHeadHasHeadersButNoBody`（同上） | 固定快照的 `GET /debug/fwdstats` body 与 `Snapshot.JSON()` 逐字节相同；`GET`/`HEAD /metrics` 与 `/debug/fwdstats` 均 200，`HEAD` body 为空且 `Content-Type`/`Content-Length` 与 GET 一致 |
| `TestMetricsEndpointPrometheusFormat`（同上） | `GET /metrics` 返回 200、`Content-Type=text/plain; version=0.0.4; charset=utf-8`；全局/接口/队列/conntrack/NAT/tcpterm 所有 metric family 的 `# HELP` 后紧跟 `# TYPE`；接口与队列标签按数字 id 升序；uptime 与 p50/p99 延迟以秒输出 6 位小数（1.500000/0.002000/0.009000），backlog/entries 等与 JSON 字段数值一致；空行与无值样本不允许出现 |
| `TestMetricsEndpointEscapesLabelsAndSortsReasons` / `TestMetricsNegativeCountersClampToZero`（同上） | 队列 `Reason` 键按字典序输出，标签值中的 `\`/`"`/换行分别转义为 `\\`/`\"`/`\n`；空快照仍输出完整 family 元数据与全局零值 gauge；负 backlog/entries/max_entries/conns 全部钳为 0 |
| `TestHandlerMethodsAndPaths`（同上） | 两个已知路径上的 `POST`/`PUT`/`DELETE` 返回 405 且 `Allow: GET, HEAD`；`/`、`/metrics/extra`、`/debug/fwdstats/extra`、`/debug`、`/unknown` 返回 404；`NewHandler(nil)` 对两个路径返回 503 |
| `TestHandlerConcurrentScrapesWithLiveCollector`（同上） | 8 个 goroutine 并发对真实 `httptest.Server` 交替抓取两个端点、同时写入 `AddGlobal`/`AddIface`；每次请求 200、带 `no-store`，JSON 可解码且 Prometheus 含 `fwdstack_packets_total`；`-race` 下无数据竞争 (`-race` PASS) |
| `TestRunDataplaneMetricsEndpointLive`（`cmd/fwdstack/metrics_endpoint_test.go`） | 配置 `metrics.enabled: true` + `listen: 127.0.0.1:9100`，测试经 `ListenMetrics` 绑定临时回环端口并记录传入地址必须为配置值；`OpenDevice` 后真实转发 2 个 UDP 包（62 B）至带 FIFO 的出口，运行中 `GET /debug/fwdstats` 得到 `global=2/62/0`、`ifaces["0"]=2/62`、`queues["1"]=2/62/backlog=0`，`GET /metrics` 含对应 `fwdstack_packets_total 2`/`bytes_total 62`/`iface`/`queue` 样本与 `fwdstack_uptime_seconds`；实时 `POST /metrics` 405+`Allow: GET, HEAD`、未知路径 404；SIGTERM 后退出 0、stderr 空、启动首行含 `metrics=<实际地址>` 与 `forwarding=udp`、停止后端点连接被拒；trace 恰有 1 条 `metrics.start(addr,endpoints="/metrics,/debug/fwdstats")` 与 1 条 `metrics.stop(addr)`、0 条 `metrics.serve.error` |
| `TestRunDataplaneMetricsDisabledByDefault`（同上） | 配置未启用时 `ListenMetrics` 调用次数为 0、不调用 `OnMetricsAddr`、退出 0、stderr 空，启动/停止 stdout 中不含 `metrics=`（保持既有格式） |
| `TestRunDataplaneMetricsBindErrorFailsBeforeOpen`（同上） | `ListenMetrics` 返回 `bind: address already in use` 时退出码 1、`OpenDevice` 调用 0 次、stderr 含 `listen metrics 127.0.0.1:9100: bind: address already in use`、stdout 无 `data plane started`；trace 为 `dataplane.start.error(stage="metrics")`×1 + `dataplane.stop`×1 + `trace.stop`×1，且无 `metrics.start`/`metrics.stop` |
| `TestContractMetricsConfigToLiveEndpoints`（`internal/contracts/p69_livestats_contract_test.go`） | `config.Parse` 归一化 `metrics.enabled=true`/`listen="127.0.0.1:9200"`；实时 `stats.Collector`（全局/接口/带 reason 队列）经 `livestats.NewHandler` 同时暴露 JSON 与 Prometheus，两份响应的 global/iface/queue/reason 数值一致且头正确；追加 3 包/192 B 后第二次抓取 JSON 与 Prometheus 均立即反映 7 包/448 B（运行中采样无需重启或停止） |
| `BenchmarkPrometheusText` / `BenchmarkSnapshotJSON` / `BenchmarkFwdStatsHandler`（`internal/livestats/bench_test.go`） | 3 项微基准（固定 2 接口/1 队列/2 reason/全子系统快照）：`GOMAXPROCS` 默认共享机 `-benchtime=300ms -count=5` 中位 **12,565 ns/op / 3,764 ns/op / 6,040 ns/op**，B/op 与 allocs/op 稳定为 41,352/42、3,299/21、5,374/34；方法、范围与边界见 `docs/benchmarks.md` §67 |
| 文档与边界 | 本文件只追加 §22；`docs/benchmarks.md` 只追加 §67；`docs/api-contract.md` 只追加 §19（HTTP 端点 ID `H01`–`H05`）；`docs/CONFIG.md` §16、`docs/DESIGN.md` 附录 K、`docs/TRACE.md` P69、`docs/FAQ.md` §16、`docs/DEPLOYMENT.md` §16、`docs/RELEASE.md` §16、`docs/README.md` §16、`docs/PRODUCT-GAPS.md` §9、`README.md`、`CHANGELOG.md` 均只追加；不改既有 §1–§21/§66 与旧测试、不新增依赖；仅推分支 `p69-next` |

复验命令：

```sh
go test ./internal/config -run '^TestMetrics' -count=1 -v
go test ./internal/livestats -count=1 -race -v
go test ./internal/contracts -run '^TestContractMetricsConfigToLiveEndpoints$' -count=1 -v
go test ./cmd/fwdstack -run '^TestRunDataplaneMetrics' -count=1 -race -v
go test ./internal/livestats -run '^$' -bench . -benchmem -benchtime=300ms -count=5
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
git diff --check
```

结果：`internal/config` 新增 2 项测试、`internal/livestats` 8 项包级测试（含
`-race`）、1 项跨包契约与 3 项 CLI 数据面测试全部 PASS；3 项基准 5 样本 PASS，
B/op 与 allocs/op 在 5 样本内一致（41,352/42、3,299/21、5,374/34）。最终
`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、`go test ./... -count=1`
与 `git diff --check` 全绿；未实现的 `queue/tuncake`/gVisor adapter、
`log_level` 落地与磁盘背压策略仍保持原状。

## 23. P70 续记：`port_map` 的 SIGHUP 统一配置重载契约（2026-12-21）

> 追加节：不改既有 §1–§22 的编号或历史条目。分支 `p70-next`，基于 main
> `8731f96`（P68 portmap 落地）。本轮只新增 CLI 运行时重载 `port_map` 的控制面
> 能力：不新增配置字段/CLI flag/依赖，不改 `internal/config` 的字段与默认值，
> 不改 `forward`/`portmap`/`tcpterm` 数据面热路径；`portmap.Manager` 仍按 P68
> 契约实现 `Apply`/`Status`/`Stats`/`Close`，CLI `-R`、gVisor、`tun-cake`、
> `port_map` 统计进入 JSON/指标与 IPv6 NAT66 边界不变。

| 契约项 | 位置 | 不变式与断言 |
|---|---|---|
| 平台重载信号 | `internal/platform/platform.go`、`signals_unix.go`、`signals_windows.go` | `ReloadSignals()` 在 Unix/Android 返回 `[]os.Signal{SIGHUP}`，Windows 返回空切片；`ShutdownSignals()` 与 `platform-info` 输出不变。测试 `TestReloadSignalsMatchPlatform`（`internal/platform/reload_signals_test.go`）固定平台差异 |
| 重载校验与不可变边界 | `cmd/fwdstack/daemon.go` 的 `reloadDataplaneConfig`、`cmd/fwdstack/main.go` | `-config` 路径经 `daemonOptions.ConfigPath` 传入；重载重新 `config.Load` 同一路径，除 `port_map` 外任一配置节变化返回含 `only port_map` 的错误；畸形/校验失败返回 `config reload:` 错误；`port_map` 形状经既有 `portMapSpecsFromConfig`，启用 `R` 仍返回 `RemoteTransport` 错误；启动无启用 `L`（无 Manager）时新增首个 `L` 返回 `not enabled at startup`，仅禁用条目/无本地映射变更可成功更新配置副本。测试 `TestReloadDataplaneConfigGuardsAndValidation` |
| hostpath 监听集合同步 | `cmd/fwdstack/daemon.go` 的 `syncHostListeners` | 仅 `Manager.Status()` 中 `Listening && Direction == LocalForward` 的 `Spec.Bind` 进入 `hostpath.Table`，远程或未监听条目被排除；期望集合变化时先 `RemoveListener` 消失项再 `AddListener` 新项并维护活跃 map；`Apply` 失败也按实际状态同步。测试 `TestSyncHostListenersTracksListeningLocalBindsOnly` |
| SIGHUP 端到端 reconcile 与输出 | `cmd/fwdstack/daemon.go`、`cmd/fwdstack/p70_hot_reload_daemon_test.go` | 生产信号通知在启用路径时追加 `ReloadSignals`，重载信号不写 `dataplane.signal`/不触发停止；成功 stdout 追加 `fwdstack: configuration reloaded (port_map=N)` 并写 trace `config.reload(path, port_map=N)`，失败 stderr `fwdstack: config reload: ...`、trace `config.reload.error(path, error)` 且进程/当前映射继续运行；真实 daemon 测试固定初始 `L` 握手、`SIGHUP` 后新增映射 SYN-ACK、旧映射不再回 SYN-ACK、不可变字段失败后当前映射仍响应、trace 恰为 1 次 `config.reload` + 1 次 `config.reload.error`、SIGTERM 退出码 0 与停止行 |
| 既有契约保持 | `cmd/fwdstack/daemon.go`、`internal/config`、`internal/forward`、`internal/portmap` | 不新增配置字段/flag；正常启动行与停止行、`-stats-json` 字段集合与退出码 0/1/2 不变（仅成功重载追加一行 stdout）；重载复用 `Manager.Apply` 的 P68 语义，不改变数据面热路径与丢弃/队列/conntrack/NAT/tcpterm 行为；无新增第三方依赖 |
| 文档与基准边界 | `docs/CONFIG.md` §17、`docs/api-contract.md` §20、`docs/DESIGN.md` 附录 L、`docs/FAQ.md` §17、`docs/DEPLOYMENT.md` §17、`docs/RELEASE.md` §17、`docs/TRACE.md` P70、`docs/PRODUCT-GAPS.md` §10、`docs/benchmarks.md` §68、`docs/README.md` §17、CHANGELOG、README | 只追加 P70 小节，保留既有 §1–§22 与历史编号/描述不变；不存在可独立计时的逐包热路径变更，§68 明确不新增伪造基准数字，既有性能参考仍为 §54/§56/§62/§63 |

## 24. P71 续记：NAT 任意接口通配、配置校验收紧与 CLI 运行前预检（2026-12-21）

> 追加节：不改写既有 §1–§23 与 §3.x 编号。P71 修复 P69/P70 验收的 P1
> “省略 NAT `iface` 静默绑定接口 0”，并补齐同类的配置预检漏报；本记录基于
> `origin/main@4ca9306`。gVisor 与 `queue/tuncake` 仍为 stub，CLI 无 nexus
> `RemoteTransport`。

| 契约测试/文档 | 固定行为 |
|---|---|
| `TestSNATWildcardInterfaceMatchesEveryEgress` / `TestDNATWildcardInterfaceMatchesEveryIngress` / `TestNATConcreteInterfaceRuleOverridesWildcard`（`internal/nat/wildcard_test.go`） | `nat.AnyInterface = -1` 规则对出/入接口 0/1/2 均生效并累计分配计数；同时存在具体接口与通配规则时具体接口先命中（即使通配规则声明在前），其他接口回退通配规则 |
| `TestP71NATConfigFromConfigWildcardAndUnknownInterface` / `TestP71RunDataplaneWildcardSNATForwardAndReply`（`cmd/fwdstack/p71_preflight_test.go`） | `natConfigFromConfig` 将省略 `iface` 的 SNAT/DNAT 映射为 `nat.AnyInterface`、显式接口映射为索引、未知显式接口返回 `nat.snat[i].iface`/`nat.dnat[i].iface` 错误；CLI `runDataplane` 配双 TUN 与省略 `iface` 的 SNAT 时，tun0 入站 UDP 经 tun1 以外部地址发出且校验和/载荷正确，回包反向还原到内网地址并干净退出 |
| `TestP71NATRuleAddressPortAndUnspecifiedValidation` / `TestP71PortMapV4MappedDuplicateBindRejected`（`internal/config/p71_validate_test.go`） | `config.Validate` 拒绝 DNAT `dest`/`to` 端口 0、DNAT `dest`/`to` 或显式 SNAT `to` 为 `0.0.0.0`，仍接受省略 `iface`；`config.Parse` 对 `10.0.0.1:8080` 与 `[::ffff:10.0.0.1]:8080` 报 `duplicate bind 10.0.0.1:8080` |
| `TestP71CheckConfigRuntimePreflight`（`cmd/fwdstack/p71_preflight_test.go`） | `-check-config`：合法 FIFO raw 与禁用 `R` 通过；启用 `R` 退出 1 并提示 `RemoteTransport`；两个队列的未知 raw 键与越界阈值一次性聚合；`shaper` 缺 `rate`、`ifaces[0].queue: fair` 缺 `rate`、`tuncake`（`unknown kind`）、DNAT 0 端口、v4-mapped 重复 bind 均退出 1 且 stdout 为空 |
| `internal/contracts/runtime_adapters_contract_test.go` | 测试助手 `natConfigFromConfig` 同步空 `iface` → `nat.AnyInterface`，`TestContractConfigConntrackNATBoundary` 继续通过 |
| 文档与边界 | `docs/CONFIG.md` §18、`docs/DESIGN.md` 附录 M、`docs/api-contract.md` §21、`docs/PRODUCT-GAPS.md` §11、`docs/benchmarks.md` §69、`docs/FAQ.md` §18、`docs/DEPLOYMENT.md` §18、`docs/RELEASE.md` §18、`docs/TRACE.md` P71、`docs/README.md` §18、README P71、CHANGELOG 只追加/补充本轮说明；库级 `config.Validate` 仍不拒绝启用 `R`/`tuncake`，默认启动路径的阶段/trace 边界与 `-stats-json` 投影不变 |

## 25. P72 续记：portmap `Status`/`Stats` 经 collector 进入 `-stats-json`、`/debug/fwdstats` 与 `/metrics`（2026-12-21）

P72 只追加只读观测投影，不改动 portmap relay、数据面转发、既有 JSON 字段或
Prometheus family 的语义。契约矩阵：

| 用例 | 断言 |
|---|---|
| `TestCollectorPortmapSourceSnapshotCopyAndClear`（`internal/stats/p72_portmap_test.go`） | `Collector.SetPortmap` 后 `Snapshot().Portmap` 等于 `Manager.Stats()`、`PortmapMappings` 拷贝全部 `Status`；修改返回 slice 不污染后续快照；typed nil source 清除后归零且数组为空 |
| `TestReportPortmapJSONShapeAndDeterministicOrdering`（同上） | `Snapshot.JSON()` 同时包含 `portmap` 与 `portmap_mappings` 顶层键；`portmap` 六字段值一致；映射按 `id` 升序，`direction` 为 `L`/`R`、`bind` 为 `host:port`、`enabled`/`listening`/`active`/`last_error` 保留；零快照编码 `portmap_mappings: []` 而非 `null` |
| `TestCollectorPortmapConcurrentSnapshots`（同上） | 并发 `Snapshot()` 与交替 `SetPortmap(pm/nil)` 在 `-race` 下无数据竞争 |
| `TestPrometheusPortmapMappingOrderLabelsAndEscaping`（`internal/livestats/p72_portmap_test.go`） | `/metrics` 聚合样本 `fwdstack_portmap_{accepts,dialed,bytes,errors,rejected}_total` 与 `active` 存在，负 active 钳 0；逐映射 `listening`/`active`/`info` 按 id 升序，`"` 转义为 `\"`，`last_error` 不进入标签 |
| `TestFwdStatsEndpointIncludesPortmapProjection`（同上） | `/debug/fwdstats` 与 `Snapshot.JSON()` 同源，含 `"portmap"`/`"portmap_mappings"` 以及 `id`/`direction`/`listening` 字段 |
| `TestContractPortmapStatsProjection`（`internal/contracts/p72_portmap_stats_contract_test.go`） | `config.Parse` 的启用 `L` 与禁用 `R` 映射经 `portmap.NewManager.Apply` 后注册到 `stats.Collector`：`Snapshot`/JSON/Prometheus 三处都显示 `web` listening=true、`ssh` listening=false；关闭 manager 后快照保留两映射且 `web` listening=false；既有 JSON 键与 Prometheus family 不丢失 |
| `TestRunDataplanePortmapStatsProjectionLiveAndShutdown`（`cmd/fwdstack/p72_portmap_stats_test.go`） | 真实 `runDataplane` 启用 `metrics` 并配置启用 `L` + 禁用 `R`：运行中 `/debug/fwdstats` 返回 `portmap_mappings` 两条（ssh 非监听、web 监听），`portmap` 为零；`/metrics` 含 portmap 聚合 0 值与逐映射 listening/info 样本；SIGTERM 后 `-stats-json` 行可解析，映射仍保留且 `web` listening=false，stderr 空 |
| `TestRunDataplaneDisabledOnlyPortMapStatusProjected`（同上） | 仅含禁用 `R` 映射的配置仍成功启动并创建 manager，退出后 `OnStats` collector 快照含该映射（`enabled=false`、`listening=false`、`last_error=""`）且聚合计数为零 |
| 文档与边界 | 只追加 `docs/CONFIG.md` §19、`docs/api-contract.md` §22、`docs/DESIGN.md` 附录 N、本文件 §25、`docs/FAQ.md` §19、`docs/DEPLOYMENT.md` §19、`docs/RELEASE.md` §19、`docs/TRACE.md` P72、`docs/PRODUCT-GAPS.md` §12、`docs/benchmarks.md` §70、`docs/README.md` §19、`README.md`、`CHANGELOG.md`；不改 `port_map`/`forward`/queue 数据面实现或热路径，不新增依赖；`port_map` 仍仅 `tcp` 且禁用 `R` 仍可启动 |

复验命令：

```sh
go test ./internal/stats -run 'Portmap' -count=1 -race -v
go test ./internal/livestats -run 'Portmap|FwdStatsEndpointIncludes' -count=1 -race -v
go test ./internal/contracts -run '^TestContractPortmapStatsProjection$' -count=1 -v
go test ./cmd/fwdstack -run 'PortMap' -count=1 -race -v
go build ./...
go vet ./...
go test ./... -count=1
git diff --check
```

## 25. P73 续记：`fwdstack stats` 子命令与常驻端点查询契约（2026-12-21）

> 追加节：不改 §1–§24。分支 `p73-next` 基于 main `4ca9306`（已含 P69 端点
> 与 P70 SIGHUP 重载）。本轮仅新增 CLI 只读查询子命令，不新增配置字段/flag
> 之外的依赖，不改数据面、`-stats-json`、启动/停止行或 HTTP 端点本身。

| 契约项 | 位置 | 不变式与断言 |
|---|---|---|
| 子命令分发 | `cmd/fwdstack/main.go` | 仅当首个参数精确为 `stats` 时进入 `runStats`；其余参数继续原单命令 flag 解析，`-config`/`-check-config`/`-print-config`/`-stats-json`/`-run-for` 行为与退出码 0/1/2 不变；usage 增加 `fwdstack stats` 两行但不改动既有 usage 行 |
| 参数与 URL 解析 | `cmd/fwdstack/stats.go` 的 `runStats`、`statsTargetURL`、`metricsBaseURL` | `-url`/`-config` 必须二选一（缺失或同时给出退出 2）；`-timeout` 默认 5s 且 `<=0` 退出 2；额外位置参数、未知 flag、非法 scheme/host/路径/query/fragment/userinfo 退出 2；`-prometheus` 切到 `/metrics`，默认 `/debug/fwdstats`；`metrics.listen` 的空 host/`0.0.0.0`→`127.0.0.1`、`::`→`::1`，端口 1..65535 |
| 配置模式 | 同上 + `internal/config.Load` | `-config` 复用严格解析/校验/聚合错误；`metrics.enabled: false` 退出 1、stderr 含 `metrics endpoint is disabled`、stdout 空；启用时只读配置不打开设备/不建引擎；不新增配置字段与默认值 |
| HTTP 查询 | `cmd/fwdstack/stats.go` | 单次 `GET`，`Accept` 为 JSON 或 Prometheus 内容类型，客户端超时由 `-timeout` 控制；仅 200 逐字节 `io.Copy` 到 stdout 退出 0；非 200 截断 512 字节错误体、换行折空格、stderr `fwdstack: stats request <target>: HTTP <code>...` 退出 1；连接/超时/读错误退出 1 且 stdout 空；不写 trace、不改计数器 |
| 测试 | `cmd/fwdstack/p73_stats_command_test.go` | `TestStatsCommandPrintsResponseBodyVerbatim`、`TestStatsCommandLiveEndpointsMatchCollector`、`TestStatsCommandDerivesEndpointFromConfig`、`TestStatsCommandRefusesDisabledOrInvalidConfig`、`TestStatsCommandReportsHTTPAndTransportFailures`、`TestStatsCommandUsageErrorsAndHelp`、`TestStatsURLHelpers`（含 `-race` 通过） |
| 边界 | `internal/livestats`、`internal/stats`、`internal/forward`、`internal/queue`、`internal/portmap` | 端点/JSON 字段/队列/转发热路径均未改；P72 并行线的 portmap 统计字段不在本轮断言；无认证/TLS、无 `log_level` 落地、无 `tuncake`/gVisor、无新增第三方依赖 |
| 文档与基准 | `docs/CONFIG.md` §19、`docs/api-contract.md` §22、`docs/DESIGN.md` 附录 N、`docs/FAQ.md` §19、`docs/DEPLOYMENT.md` §19、`docs/RELEASE.md` §19、`docs/TRACE.md` P73、`docs/PRODUCT-GAPS.md` §12、`docs/benchmarks.md` §70、`docs/README.md` §19、README、CHANGELOG | 全部只追加新编号，不改旧节；§70 明确无新增独立基准，既有 §67/§68 与性能参考不变 |

## 26. P73 续记：`port_map[].target` 的 `unix:` 目标契约（2026-12-21）

> 追加节：不改 §1–§25；§20 中“`target` 仅 `host:port`、`unix:` 明确拒绝”
> 为 P68 当时状态，P73 起按下表扩展。

| 契约项 | 位置 | 不变式与断言 |
|---|---|---|
| 目标解析 | `internal/porttarget/porttarget.go`（`Parse`） | trim 首尾空白；`unix:` 前缀大小写不敏感，余下路径非空、以 `/` 开头、无 NUL/Unicode 控制字符且 `<=107` 字节，返回 `Network="unix"`/`Address=path`/`Raw=trimmed`；`host:port` 经 `net.SplitHostPort`，host 非空、无空白/控制字符、≤253 字节，端口 1..65535，返回 `Network="tcp"`/`Address=trimmed`；拒绝 `unix:` 空路径、相对路径、NUL、控制字符与超长路径 |
| 配置校验 | `internal/config/validate.go` 的 `validateTarget` + `config.Load` | `port_map[i].target` 复用共享解析，错误以字段前缀聚合进 `ValidationError`；`-check-config` 非法 target 退出 1、不打开设备；归一化只 trim 不重写前缀大小写；不新增配置字段/默认值 |
| 库级 spec 归一化 | `internal/portmap/portmap.go` 的 `normalizeSpec` | 复用共享解析，trim 后的 `Raw` 写入 `Spec.Target`；非法形状包装 `ErrInvalidSpec` 并以既有 `Apply` 聚合语义返回且不触碰 listener；`host:port` 原有字段/行为不变 |
| 连接拨号 | `internal/portmap/portmap.go` 的 `mapping.handle` | 按目标解析结果调用 `Dialer.DialContext(ctx, network, address)`：unix 目标传 `("unix", path)`，TCP 目标传 `("tcp", host:port)`；保留 10s dial 超时、失败 `Errors++`/`LastError`/关闭入站、`max_conns` 拒绝先于拨号、relay/空闲超时/半关闭/字节计数不变；解析错误作为防御路径同样计入 `Errors`/`LastError` |
| CLI 预检与重载 | `cmd/fwdstack/daemon.go` 的 `portMapSpecsFromConfig`、`reloadDataplaneConfig` | 打开设备前用共享解析检查 target 并 trim 保存到 `portmap.Spec.Target`，非法返回 `port_map[i].target %q: ...` 退出 1/`stage=portmap`；`SIGHUP` 重载经 `config.Load` + 同预检 + `Manager.Apply`，unix target 支持新增/禁用/删除/原地更新；`direction: R` 仍需 nexus `RemoteTransport`，CLI 启用仍在打开设备前失败，禁用条目只校验形状 |
| 测试 | `internal/porttarget/porttarget_test.go`、`internal/config/p73_port_target_test.go`、`internal/portmap/portmap_test.go`、`cmd/fwdstack/p73_unix_target_daemon_test.go` | 3 项解析测试；2 项 config round-trip/聚合校验测试；`TestUnixTargetUsesUnixDialNetwork` 固定 fake dialer network/addr 与内存 relay；3 项 CLI 测试固定 `portMapSpecsFromConfig`、真实 `-check-config` 与真实 Unix socket listener 的 `runDataplane` TCP 握手/双向字节/校验和/干净停止 |
| 边界与基准 | `docs/CONFIG.md` §20、`docs/api-contract.md` §23、`docs/DESIGN.md` 附录 O、`docs/FAQ.md` §20、`docs/DEPLOYMENT.md` §20、`docs/RELEASE.md` §20、`docs/TRACE.md` P73、`docs/PRODUCT-GAPS.md` §13、`docs/benchmarks.md` §71、`docs/README.md` §20、README、CHANGELOG | 只追加新节/新编号，不改旧节；Unix socket 存在性/权限不在启动检查，只在拨号时暴露；无新增字段/flag/依赖/trace 事件，逐包热路径未变，§71 明确不新增独立基准 |

## 25. P74 续记：`log_level` 诊断管线与 trace 降级告警契约（2026-12-21）

> 追加节：不改写既有 §1–§24 与 §3.x 编号。P74 基于 `origin/main@167d236`，
> 不新增配置字段/CLI flag/依赖，不改数据面热路径、丢弃原因或 `-stats-json`
> 字段集合。

| 契约项 | 位置 | 不变式与断言 |
|---|---|---|
| 诊断级别解析与过滤 | `internal/logging/logging.go` | `ParseLevel` 接受 `debug`/`info`/`warn`/`warning`/`error`，空或未知回退 `info`；`Enabled` 按 `level >= threshold`；输出固定 `fwdstack: <level>: <message>\n`，CR/LF 转义为 `\n`；nil `*Logger`/nil writer 安全，并发写入逐行完整。测试 `TestParseLevelAndString`、`TestThresholdFiltering`、`TestEnabledAndNilSafety`、`TestNewlinesEscapedAndConcurrentSafe` |
| 配置 → 日志阈值契约 | `internal/config`、`internal/contracts/p74_logging_contract_test.go` | `config.Parse` 归一化 `DEBUG/INFO/warning/error` 后映射到对应 logger 阈值（`warning -> warn`），不支持的 `verbose` 仍被配置校验拒绝；warn 输出换行转义。测试 `TestContractConfigLogLevelDrivesLoggerThreshold` |
| daemon 诊断接线 | `cmd/fwdstack/daemon.go` | `runDataplane` 在 Tracer 之前创建 logger；`log_level: debug` 输出启动/路由/队列/接口/portmap/metrics/信号/停止 debug 行；默认 `info` 正常生命周期 stderr 为空；`metrics.serve.error`/引擎异常除 trace 外追加 logger error/warn。测试 `TestP74LogLevelDebugEmitsDiagnostics`、`TestP74LogLevelInfoOmitsDebugDiagnostics` |
| trace 降级可见性 | `cmd/fwdstack/daemon.go`、`internal/trace/tracekit.go` | 启动/运行期降级经 `OnStorageError` 输出一次 `fwdstack: warn: trace persistence degraded: ...`，`log_level: error` 抑制告警；启动行仅降级时追加 `trace_degraded=true`（metrics 开启时位于 trace 与 metrics 之间）；每 1 秒 `CheckStorage` 发现运行期写失败后停止 ticker 并继续转发；运行期降级后 `Close()` 返回 nil。测试 `TestP74LogLevelErrorSuppressesTraceDegradedWarning`、`TestP74LogLevelWarnShowsTraceDegradedWarning`、`TestP74RuntimeTraceDegradationWarnsOnce`、`TestContractDataplaneTraceDegradedFallback`、`TestCheckStorageFallsBackOnRuntimeWriteFailure` |
| 既有契约保持 | `cmd/fwdstack/daemon.go`、`internal/config`、`internal/trace` | 正常启动/停止行、`-stats-json` 投影、退出码 0/1/2、`trace_path: "-"` 内存模式与 SIGHUP 仅 `port_map` 可重载边界不变；`trace.degraded`/`trace.start`/`trace.stop` 事件名与字段不变；不新增第三方依赖或热路径逐包开销 |
| 文档与基准边界 | `docs/CONFIG.md` §19、`docs/DESIGN.md` 附录 N、`docs/TRACE.md` P74、`docs/api-contract.md` §22、`docs/FAQ.md` §19、`docs/DEPLOYMENT.md` §19、`docs/RELEASE.md` §19、`docs/PRODUCT-GAPS.md` §12、`docs/benchmarks.md` §70、`docs/README.md` §19、README P74、CHANGELOG | 只追加 P74 小节，保留既有编号/历史描述；无新增逐包热路径，§70 明确不新增伪造基准数字 |

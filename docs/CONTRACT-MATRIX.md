# 跨模块契约矩阵

> 历史分支：`p11-contract-tests`（基于 `main` `2f353d3`）；P13 增补
> Windows/Android 适配层契约；P14 增补 Android fd 默认值与兼容路径。
> 日期：2026-12-12
> 范围：`internal/` 中已经实现的数据面算子之间的输入、输出与错误语义。
> `forward`、`conntrack`、`nat`、`hostpath`、`portmap`、`queue`、`clock`、
> `stats` 和 gVisor adapter 仍是 stub，不在本轮契约断言范围内。

## 1. 边界矩阵

| 边界 | 生产方 | 消费方 | 固定契约 | 测试 |
|---|---|---|---|---|
| IP → ICMP | `ip.Parse` | `icmp.Handler.Handle` | 协议号必须与 IP 版本匹配；分片必须先重组；错误包被消费并返回 sentinel，绝不 panic、不回包 | `TestContractICMPRejectsProtocolFamilyMismatch`、`TestContractICMPFragmentWaitsForReassembly` |
| IP → UDP | `ip.Parse` | `udp.Mux.Deliver` | `Info.L4Off/L4Len` 是唯一的传输层视图；扩展头之后仍能按目的地址和端口精确匹配；校验和语义与 IP 版本一致 | `TestContractIPv6ExtensionHeadersReachUDPMux`，以及 `internal/udp` 既有用例 |
| IPv4 重组 → UDP | `ip.Reassembler` | `udp.Mux.Deliver` | 乱序分片完成后得到非分片、校验和有效的完整包；调用 `Deliver` 不转移 buffer 所有权 | `TestContractIPv4ReassemblyFeedsUDPMux` |
| IPv4 重组 → TCP | `ip.Reassembler` | `tcpterm/native.Inject` | 重组后的 SYN 必须能被 native 引擎接受；SYN-ACK 是校验和有效的 IPv4/TCP 包，五元组与监听地址一致 | `TestContractReassembledTCPHandshakeReachesNativeEngine` |
| buffer 池 → 重组器 | `pkt.Pool` | `ip.Reassembler` | 输入分片由重组器消费并归还；完成包是新所有权的池对象，调用方使用后归还；`Outstanding()` 可检测泄漏 | `TestContractIPv4ReassemblyFeedsUDPMux`、`TestContractICMPFragmentWaitsForReassembly` |
| 链路 → TCP | `tunio.Device` | `tcpterm/native` | 对端消失时 `Read` 返回 `io.EOF`，`Write` 返回错误；非法批次返回 `errBadBuffer` | 既有 `internal/tunio` 契约测试 |
| 配置 → 路由 | `config.Parse` | `route.Table` | 校验通过的每条路由都必须可安装；最长前缀、直连路由、网关可达性语义一致；地址族不匹配两层都拒绝 | `TestContractConfigRoutesFeedRouteTable`、`TestContractConfigGatewayReachabilityIsRuntime`、`TestContractConfigAndRouteAgreeOnFamilyMismatch` |
| 故障 → 告警 → trace | `resilience.Controller` | `alert.Deduper` → `alert.TracePublisher` → `trace.Tracer` | 一次状态迁移只产生一个事件；raised 是 error 级、cleared 是 info 级；去重窗口不得吞掉恢复告警 | `TestContractFaultRecoveryReachesTrace`、`TestContractAlertDeduperKeepsTransitionsDistinct` |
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

## 4. 未覆盖边界

- `forward.Ingest` 尚未实现，因此“解析 → 重组 → 本地/转发判定 → 路由”的总顺序只能由上述相邻边界的组合间接约束。
- `conntrack`/`nat` 是 stub，NAT 校验和改写、双向 tuple 和端口耗尽没有可执行契约。
- `queue` 是 stub，`Enqueue` 消费 buffer、满队列丢弃和 `NextDeadline` 语义尚未固定。
- `portmap`、`hostpath`、`stats` 和 gVisor adapter 仍是 stub；实现落地后应在本文矩阵中增加对应行和测试入口。
- Wintun 契约在 Linux 上验证配置/包边界并由交叉编译覆盖 Windows 测试二进制；真实 DLL、适配器创建和权限仍由 Windows runner 验收。Android 真机上的 `VpnService.establish()` 网络切换同样由设备/模拟器验收，共享 fd 生命周期契约已在 linux/android 构建中执行。

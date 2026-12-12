# fwdstack

**用户态 L3/L4 网络协议栈（Go）。**

不只是队列管理——在 TUN 层实现完整的用户态网络栈：IP 转发、NAT、连接跟踪、
端口映射。目标：把 nexus 手机 VPN 的数据面整体用户态化（Go），tun-cake 是它的
队列管理子系统，本项目是它的骨架。

## 当前状态

| 能力 | 状态 |
|---|---|
| IPv4/IPv6 解析、校验和、分片重组、路由表 | ✅ 内部包已实现 |
| ICMP / UDP 本地终结与转发算子 | ✅ 内部包已实现 |
| 用户态 TCP 状态机（握手、重传、SACK、连接管理） | ✅ `internal/tcpterm/native` |
| TUN 上的真实 TCP 终结 | ✅ `cmd/fwdstack-demo` + e2e 脚本 |
| 完整 `forward.Engine` 路由/NAT/队列管线 | 🚧 仍为 stub，后续工作包 |
| TUN → 内核的 UDP/ICMP 转发 | 🚧 后续工作包 |

## 设计目标（完整产品）

1. **IP 包解析与路由**：IPv4/IPv6 收发、路由表、分片重组
2. **用户态 TCP**：完整状态机、重传/SACK、连接管理
3. **UDP/ICMP**：转发与本地终结
4. **NAT44/NAT66**：连接跟踪表、超时回收
5. **端口映射**：`-L/-R` 语义，发布到 nexus 网络
6. **可插拔队列**：队列层留出接口，tun-cake 可作为插件挂载

技术选型：Go 1.22+；TUN 基于 `internal/tunio`（wireguard/tun 兼容接口）；
TCP 采用自研 `internal/tcpterm/native`，gVisor adapter 仅保留为 stub。

## 快速开始：真实进程端到端演示

`scripts/e2e-tcp-proxy.sh` 用真实的 `curl` 和 Python HTTP 服务验证 TCP 终结层：

```text
curl -> 内核路由 198.18.0.0/24 -> TUN fwdst0
     -> fwdstack-demo（用户态 TCP 状态机）-> 127.0.0.1:19000（python http.server）
```

```sh
# 需要 Linux、root（创建 TUN 和路由）、Go、ip、curl、python3
sudo ./scripts/e2e-tcp-proxy.sh
```

成功输出示例：

```text
PASS: curl -> TUN fwdst0 -> native TCP -> python backend
  small: 40 bytes
  large: 262144 bytes, sha256 ...
  demo:  fwdstack-demo: stats accepted=2 conns=0 injected=189 outbound=203 retransmits=0 dropped=2
```

脚本会自动创建/销毁 TUN、启动/停止后端进程，并校验小响应和 256 KiB 响应的
字节一致性。手工运行时：

```sh
# 1. 启动后端进程
python3 -m http.server 9000 --bind 127.0.0.1

# 2. 启动用户态 TCP 终结（会创建 TUN）
go run ./cmd/fwdstack-demo \
  -tun fwdst0 -listen 198.18.0.1:8080 -backend 127.0.0.1:9000

# 3. 另一个终端配置 TUN 并访问
sudo ip link set fwdst0 up
sudo ip addr add 198.18.0.2/24 dev fwdst0
curl --noproxy '*' http://198.18.0.1:8080/
```

该演示覆盖 TUN 读写、以太网以下的 IPv4/TCP 解析与构造、三次握手、数据分段、
ACK、FIN 关闭和真实进程代理；它不覆盖 `forward` 的路由/NAT/队列，也不代表
最终产品数据面的完整路径。

## 基准与回归门禁

P1 基线记录在 [docs/benchmarks.md](docs/benchmarks.md)，并由 `go test` 自动门禁：

```sh
# 全量测试（包含 bench 阈值测试）
go test ./... -count=1

# 只跑门禁（约 6 秒）
go test ./bench/ ./internal/tcpterm/native/ -run TestPerformanceGate -count=1 -v

# 只看真实基准数字
go test ./bench/ -run '^$' -bench . -benchmem -benchtime=2s -count=7
```

门禁对 `allocs/op`、`B/op` 严格，对 `ns/op` 宽松（共享开发机噪声），只拦截
明显劣化。阈值和覆盖范围见 `docs/benchmarks.md` §6.1。

## 可观测

关键事件埋在 UDP/ICMP/路由等路径，异步写 NDJSON；接入与查询见
[docs/TRACE.md](docs/TRACE.md)。TCP 终结层事件见
[docs/TCP-TERM.md](docs/TCP-TERM.md)。

## 工作包

见 docs/coordinator/00-overview.md 与 issues。

# 真实 TUN 端到端验收

> 状态：P6 落地。`scripts/e2e-product.sh` 在真实 Linux TUN 上同时验证
> ICMP echo、UDP echo 和 TCP 代理，不是内存 sink 基准。P37 补齐 IPv6 真实
> TUN 路径，并在容器内复验 ICMPv6/UDPv6/TCPv6（§9）。

## 1. 覆盖路径

```
ping 198.18.0.1
  -> 内核路由 -> TUN fwdst0 -> fwdstack-demo -> ICMP echo reply
UDP datagram -> 198.18.0.1:18081
  -> TUN -> fwdstack-demo -> UDP echo
curl http://198.18.0.1:18080/<file>
  -> TUN -> native TCP -> 127.0.0.1:19000 (python http.server)
```

三条路径共用同一个 TUN 设备和同一个 `fwdstack-demo` 进程。脚本不使用
AF_PACKET、回环替换或 mock；TUN 由 `internal/tunio` 真正打开，地址和路由由
`ip` 命令配置。

## 2. 前置条件

- Linux，root（创建 TUN、添加地址/路由）；
- `/dev/net/tun` 存在；
- Go（用于构建 demo；也可以预先提供 `bin/fwdstack-demo`）；
- `ip`、`ping`、`curl`、`python3`、`sha256sum`；
- `fwdst0` 和 `198.18.0.0/24` 未被占用。

```sh
ls -l /dev/net/tun
ip link show fwdst0        # 应不存在
ip route show | grep 198.18.0.0/24
```

## 3. 运行

```sh
# 默认拓扑和端口
sudo ./scripts/e2e-product.sh

# 自定义 TUN 名、地址或端口
sudo TUN=fwdst9 STACK_IP=198.19.0.1 HOST_IP=198.19.0.2 \
  TCP_PORT=28080 UDP_PORT=28081 BACKEND_PORT=29000 \
  ./scripts/e2e-product.sh

# 指定基线输出位置
sudo E2E_OUT=/tmp/e2e-baseline.json ./scripts/e2e-product.sh
```

脚本在退出时清理 TUN、demo 和 HTTP 后端；失败时会打印 demo 与后端日志。

## 4. 断言

| 路径 | 断言 |
|---|---|
| ICMP | `ping -c 5` 退出码 0，丢包率 0%，收到 5 个 reply |
| UDP | 发送 5 个带唯一内容的 datagram，5 个原样回显（每个最多重试 3 次） |
| TCP 小响应 | `marker.txt` 内容逐字节一致 |
| TCP 大响应 | 256 KiB 随机文件逐字节一致，记录耗时、吞吐和 SHA-256 |
| 进程统计 | `icmp_replies >= 1`、`udp_echoes >= 5`、`accepted >= 2` |
| 进程状态 | demo 正常打印最终 `stats` 行，无非预期退出 |

任何内容损坏、丢包、超时或统计缺失都会让脚本以非零状态退出。

## 5. 基线 JSON

默认写入 `out/e2e-baseline.json`；仓库中提交的参考基线位于
[docs/e2e-baseline.json](e2e-baseline.json)。字段：

| 字段 | 含义 |
|---|---|
| `captured_at` | UTC 采集时间 |
| `commit` / `git_dirty` | 采集时的 commit 与工作区状态 |
| `kernel` / `go` | 内核和 Go 版本 |
| `topology` | TUN 名、地址与三条路径类型 |
| `icmp` | 发送/接收/丢包率/平均 RTT |
| `udp` | 发送/接收/平均 RTT |
| `tcp` | 小响应字节数、大响应字节数/耗时/吞吐/SHA-256 |
| `demo_stats` | demo 退出前打印的统计行 |
| `result` | 通过时为 `pass` |

一次通过运行的形状示例（数值随机器负载变化）：

```json
{
  "icmp": {"sent": 5, "received": 5, "loss_pct": 0.0, "rtt_avg_ms": 0.09},
  "udp": {"sent": 5, "received": 5, "avg_rtt_ms": 0.061},
  "tcp": {"small_bytes": 40, "large_bytes": 262144,
          "large_seconds": 0.0073, "large_speed_mbps": 299.593},
  "result": "pass"
}
```

RTT 和吞吐只用于确认“路径真的通了且没有数量级异常”，不是生产容量承诺。
共享开发机、CPU 频率和内核版本都会影响数字。

## 6. 与基准门禁的关系

- `go test ./...` 的性能门禁使用假时钟/内存 sink，检查协议实现的分配和
  ns/op 回归；
- `scripts/e2e-product.sh` 检查真实 TUN、系统调用、路由和三条用户可见路径；
- 两者互补：基准门禁适合每次提交，真实 TUN 验收适合发布前和网络栈改动后。

## 7. 常见失败

| 现象 | 检查 |
|---|---|
| `root is required` | 用 root 或具备 `CAP_NET_ADMIN` 的命名空间运行 |
| `/dev/net/tun is missing` | `sudo modprobe tun`；容器映射设备 |
| `interface fwdst0 already exists` | 删除残留接口或换 `TUN=` |
| `route ... already exists` | 换 `STACK_IP`/网段，或清理旧路由 |
| demo 未 ready | 看脚本失败时打印的 demo 日志 |
| TCP 内容不一致 | 检查后端、磁盘空间和脚本的超时设置 |
| ICMP/UDP 失败但 TCP 正常 | 确认 `-icmp` 未关闭、`-udp` 地址与 `-listen` 同 IP |

## 8. 文档巡检与相关入口

P10 文档迭代在 2026-12-12（commit `194c431`）按 README 快速开始复跑：

- `./scripts/release.sh` 与 `sha256sum -c dist/*.sha256` 通过；
- `sudo ./scripts/e2e-product.sh` 通过：ICMP 5/5、UDP 5/5、TCP 小/大响应内容一致；
- `./scripts/chaos-drill.sh` 通过。

该次运行写入 `out/e2e-baseline.json`（`/out/` 已忽略，不提交）；仓库参考基线
仍是 [docs/e2e-baseline.json](e2e-baseline.json)。不同机器和负载下 RTT/吞吐会
变化，只比较路径是否通过、内容是否一致和统计是否齐全。

## 9. IPv6 路径与容器复验（P37）

P37 基于 `main@48d1e5a`（P35 合入后的主线）补齐全链路的 IPv6 真实 TUN
验收，rebase 到 `main@1238151` 后在容器内复验。
入口脚本：

```sh
# 宿主机（root，/dev/net/tun）
sudo ./scripts/e2e-ipv6.sh

# 容器（自动构建 scripts/container/ipv6-e2e.Dockerfile）
sudo ./scripts/container-ipv6-e2e.sh
```

拓扑与 §1 相同，只把地址族换成 IPv6：

```
ping -6 fd00:198:18::1
  -> 内核路由 -> TUN fwdst6 -> fwdstack-demo -> ICMPv6 echo reply
UDPv6 datagram -> [fd00:198:18::1]:18081
  -> TUN -> fwdstack-demo -> UDPv6 echo
curl http://[fd00:198:18::1]:18080/<file>
  -> TUN -> native TCPv6 -> 127.0.0.1:19000 (python http.server)
```

### 9.1 复验发现与修复

复验发现 `cmd/fwdstack-demo` 仍是 IPv4-only：`-listen`/`-udp` 拒绝 IPv6 地址，
`readLoop` 丢弃所有非 IPv4 包。`internal/icmp`、`internal/udp` 和
`internal/tcpterm/native` 已能处理 IPv6，但真实 TUN 入口没有把它们接起来，
因此此前的 IPv6 覆盖只到内存契约，无法在容器内跑通用户可见路径。

P37 的修复：

- `-listen`/`-udp` 接受 IPv4 或 IPv6，仍要求 UDP 地址与 listen 地址完全一致；
- `readLoop` 接收 IPv6 单包，ICMPv4/ICMPv6 共用 handler，UDP 与 native TCP
  继续按协议号分发；分片仍跳过（demo 不做重组）；
- UDP 回显改为 `buildUDP`，按地址族生成 IPv4/IPv6 头与伪首部校验和；
  IPv6 的零校验和编码为 `0xffff`；
- 新增 `cmd/fwdstack-demo` 的 `TestBuildUDP`，覆盖双栈头、校验和、载荷和
  地址族不匹配拒绝。

### 9.2 容器环境与证据

容器镜像由 `scripts/container/ipv6-e2e.Dockerfile` 构建：

```dockerfile
FROM golang:1.23-alpine
RUN apk add --no-cache bash curl git iproute2 iputils python3
```

`scripts/container-ipv6-e2e.sh` 以
`--device /dev/net/tun --cap-add NET_ADMIN` 启动，并显式设置
`net.ipv6.conf.all.disable_ipv6=0`、`net.ipv6.conf.default.disable_ipv6=0`；
宿主 Go module cache 只读挂载，避免容器重新下载依赖。

P37 实跑环境与结果（2026-12-14）：

| 项目 | 值 |
|---|---|
| 运行提交 | `a74a643`（P37，rebase 到 `main@1238151`） |
| 宿主 | Linux 5.15.0-139-generic x86_64，Go 1.23.1 |
| 容器 | `fwdstack-ipv6-e2e:local`，镜像 ID `fca3fd2d3bcf`，303 MB |
| 容器 Go | go1.23.12 linux/amd64 |
| 容器内检查 | `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿 |
| IPv6 契约 | `go test ./internal/contracts -run '^TestXplatIPv6' -v`：124 条 `--- PASS` |
| ICMPv6 | `ping -6 -c 5`：5/5，丢包 0%，平均 0.066 ms |
| UDPv6 | 5/5 原样回显，平均 0.058 ms |
| TCPv6 小响应 | 36 字节逐字节一致 |
| TCPv6 大响应 | 262144 字节逐字节一致，1.3 ms，约 1650 Mbit/s |
| demo 统计 | `icmp_replies=5 udp_echoes=5 accepted=2 parse_errors=0` |
| 基线 | [e2e-ipv6-baseline.json](e2e-ipv6-baseline.json) |

同一脚本在宿主机（非容器）也通过：ICMPv6 5/5、UDPv6 5/5、TCPv6
262144 字节一致，`parse_errors=0`。IPv4 路径用
`scripts/e2e-product.sh` 回归，仍为 5/5、5/5、大小响应一致，说明双栈改动
没有破坏原路径。

容器共享宿主内核，因此这里验证的是 Linux TUN + IPv6 用户态数据面，不是
macOS/Windows 原生 TUN，也不是生产网卡吞吐。ICMPv6/UDPv6/TCPv6 的跨 target
契约仍见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.9/§3.10。

相关入口：[文档总索引](README.md)、[基准与门禁](benchmarks.md)、
[混沌演练](CHAOS.md)、[GA 检查清单](GA-CHECKLIST.md)。

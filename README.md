# fwdstack

**用户态 L3/L4 网络协议栈（Go）。**

不只是队列管理——在 TUN 层实现完整的用户态网络栈：IP 转发、NAT、连接跟踪、
端口映射。目标：把 nexus 手机 VPN 的数据面整体用户态化（Go），tun-cake 是它的
队列管理子系统，本项目是它的骨架。

## 设计目标

1. **IP 包解析与路由**：IPv4/IPv6 收发、路由表、分片重组
2. **用户态 TCP**：完整的 TCP 状态机（三握手、拥塞控制、保活）——
   参考 对 gvisor-netstack / lwIP 的取舍
3. **UDP/ICMP**：转发与本地终结
4. **NAT44/NAT66**：连接跟踪表、超时回收
5. **端口映射**：`-L/-R` 语义，发布到 nexus 网络
6. **可插拔队列**：队列层留出接口，tun-cake 可作为插件挂载

## 技术选型（W-01 复核）

- Go 1.22+；TUN 用 wireguard/tun
- TCP 栈路线二选一（W-01 裁决）：自研状态机 vs 嵌入 gvisor-netstack
- 性能基线：单核 50k pps 小包不丢（非 AQM 丢弃）

## 可观测

关键事件埋在 UDP/ICMP/路由等路径，异步写 NDJSON；接入与查询见
[docs/TRACE.md](docs/TRACE.md)。

## 工作包

见 docs/coordinator/00-overview.md 与 issues。

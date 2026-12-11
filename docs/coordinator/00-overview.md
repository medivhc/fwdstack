# fwdstack 协调者总览

> 2026-12-11 建仓。目标：TUN 层用户态 L3/L4 协议栈。

## 阶段与门槛

**阶段 0**：W-01 设计评审 ─▶ W-02 骨架

**阶段 1（串行）**
- W-10 帧收发与 IP 层（解析、校验和、分片重组、路由表）
- W-11 ICMP + UDP 转发与本地终结
- W-12 连接跟踪 + NAT44
- W-13 用户态 TCP（路线按 W-01 裁决）
- W-14 端口映射 -L/-R 与 nexus 发布对接
- W-15 队列插件接口（tun-cake 挂载点）+ e2e 性能基线

**门槛 G1**：合成流量 e2e 全绿；单核 50k pps 小包基线达标。

## 决策记录

- D1：Go；TUN 用 wireguard/tun
- D2：TCP 栈自研 vs gvisor-netstack 嵌入——W-01 裁决（预判：MVP 嵌入 gvisor，后续自研替换）
- D3：MVP 只做 IPv4 NAT；IPv6 透传

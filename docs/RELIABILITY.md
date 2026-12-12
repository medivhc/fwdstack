# 可靠性契约测试

本文记录 fwdstack 对数据面错误路径的可靠性契约，以及对应的测试入口。
契约测试的目标不是覆盖正常转发，而是固定“失败时会发生什么”：调用方必须能
观察到错误、连接状态必须一致、资源必须回收，且坏输入不能污染已有流量。

## 错误分类与契约

| 错误分类 | 契约 | 测试 |
|---|---|---|
| 断连 | 对端 RST 后，阻塞中的 `Read` 立即以 `ErrReset` 返回；后续读写返回同一错误；连接从表中移除；迟到的报文按未知流处理。 | `TestContractDisconnectPeerResetWakesBlockedRead` |
| 断连 | 链路对端消失时，`tunio.Device.Read` 返回 `io.EOF` 而不是零长度包；写入返回错误，便于出口循环停止。 | `TestContractDevicePeerDisconnect` |
| 超时 | `Read` 截止时间到期返回 `os.ErrDeadlineExceeded`，但连接保持 `ESTABLISHED`；清除 deadline 后仍可继续收发。 | `TestContractTimeoutReadDeadlineLeavesConnUsable` |
| 超时 | 主动建连的 context 到期后，`Dial` 返回 context 错误；半开连接被移除，发出 RST，握手失败计数只增加一次。 | `TestContractTimeoutDialCancellationCleansUp` |
| 坏包 | 空包、截断 IP/TCP 头、非法 TCP 数据偏移、坏 IPv4/TCP 校验和、分片和非 TCP 包均返回对应 sentinel；不建连、不回包、计入 drop。 | `TestContractBadPacketRejectionMatrix` |
| 坏包 | 已建立连接上的损坏报文被丢弃，不触发 RST，也不改变连接状态；后续合法数据仍可正常传输。 | `TestContractBadPacketLeavesEstablishedFlowIntact` |
| 坏包 | 设备层非法批次（长度不匹配、offset 越界）返回 `errBadBuffer`，不 panic、不产生零长度帧。 | `TestContractDeviceRejectsInvalidBuffers` |
| 重试 | RTO 重传必须复用原序列号和原 payload；收到累计 ACK 后停止重传，额外 timer tick 不得重复发送。 | `TestContractRetryIsExactAndStopsAfterAcknowledgement` |
| 重试 | 重试次数受 `MaxRetransmits` 限制；耗尽后连接复位，读写返回 `ErrTimeout`，后续 tick 不再发包。 | `TestContractRetryExhaustionIsTerminal` |
| 重试 | 出口 sink 临时失败时，段保持未确认状态并计入 `OutboundErrors`；链路恢复后的下一次 RTO 能成功补发。 | `TestContractRetrySurvivesTransientSinkFailure` |

## 运行方式

```sh
# 仅运行可靠性契约测试
go test ./internal/tcpterm/native ./internal/tunio -run '^TestContract' -count=1

# 提交前的完整验证
go build ./... && go vet ./... && go test ./...
```

TCP 契约测试使用 `native_test.go` 中的假时钟直接驱动 RTO 和 tick，因此不依赖
真实等待；只有 `Read` deadline 测试使用 `time.Time` 的真实语义。

## 故障注入演练

P7 在契约测试之上增加了三类确定性混沌演练：节点断连、网络抖动和磁盘满。
演练同时验证降级动作、告警去重和恢复路径，入口为 `internal/chaos` 与
`scripts/chaos-drill.sh`。真实 staging 的 `tc netem`、TUN down 和受限 tmpfs
步骤见 [CHAOS.md](CHAOS.md)。

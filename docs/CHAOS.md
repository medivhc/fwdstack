# 混沌演练与降级手册

> 状态：P7 GA hardening 落地。本文定义 fwdstack 的故障注入演练、降级决策、
> 告警接入点和真实环境演练步骤。确定性演练可在普通开发机上运行；真实
> netem/磁盘演练只在 staging 或受控主机上执行。

## 1. 目标与边界

P7 的目标不是证明“永不故障”，而是回答三个可验收的问题：

1. 故障发生时，进程是否仍能观察、告警并继续服务可服务的部分？
2. 故障恢复后，状态是否能回到健康，且不会重复刷告警？
3. 发布前是否有可重复执行的演练和检查清单？

当前 `forward.Engine` 仍是 stub，因此 P7 的确定性演练聚焦已经存在的边界：
链路设备契约、trace 落盘、队列/限速策略和告警决策层。完整转发总装后，应把
`resilience.Controller` 接到 `forward` 的接口生命周期和出口队列上。

非目标：

- 不模拟内核、网卡固件或云厂商网络故障；
- 不把真实 `tc netem` 演练放进单元测试；
- 不承诺故障期间零丢包；P7 承诺的是失败可见、降级可控、恢复可验证。

## 2. 故障矩阵

| 故障 | 注入点 | 预期行为 | 默认决策 | 告警级别 |
|---|---|---|---|---|
| 节点断连 | `chaos.Link` / `tunio.Device` | `Read` 返回 `io.EOF`，`Write` 返回 `ErrLinkDown`；仅该接口 fail closed | `fail_closed` | critical |
| 网络抖动 | 确定性延迟/重排调度 | 有界延迟内不丢包；超过阈值进入限速/节流 | `throttle` | warning |
| 磁盘满 | trace 启动探针或运行期写失败 | 关闭 NDJSON 持久化，保留内存 ring，数据面不阻塞 | `memory_only` | critical |
| 队列饱和 | egress queue `ResultDropped` | 不无限增长，丢新包并计数 | `drop_newest` | warning |
| trace 写错误 | 运行期 `CheckStorage` | 同磁盘满；只降级可观测性，不降级转发 | `memory_only` | critical |

恢复信号使用同一 `Fault` 加 `Active=false`；控制器只在状态迁移时发一次告警，
恢复时发 `info` 级别 cleared 告警。

## 3. 确定性演练

实现位于：

- `internal/chaos`：故障注入链路、手动时钟、三项演练；
- `internal/resilience`：故障信号到降级动作/告警的策略层；
- `internal/alert`：告警模型、fanout、去重和 trace 接入点；
- `internal/trace`：启动探针与运行期 storage check。

运行三项演练：

```sh
./scripts/chaos-drill.sh

# 等价的最小命令
go test ./internal/chaos -run '^TestChaosDrills$' -count=1 -v
```

演练内容：

### 3.1 节点断连（node-disconnect）

1. 链路上行时写入并读回一个包；
2. 注入 `Disconnect`，断言 `Read` 返回 `io.EOF`、`Write` 返回
   `ErrLinkDown`，飞行中的包计入 drop；
3. 向 `resilience.Controller` 上报 `NodeDisconnected`，断言动作为
   `fail_closed`、产生一条 critical 告警；
4. 重复上报同一故障，断言不重复告警、不重复触发 hook；
5. `Reconnect` 后数据再次通过；上报恢复，断言动作 `restore`、状态回到健康。

### 3.2 网络抖动（network-jitter）

1. 用固定延迟序列 `[30ms, 5ms, 20ms, 10ms, 0]` 循环注入 50 个包；
2. 手动时钟推进 1ms，按 due time 投递；断言 50/50 到达、0 丢弃、出现重排；
3. 断言最大观测延迟达到 30ms；上报 `NetworkJitter`，动作为 `throttle`，
   告警级别 warning；
4. 关闭 jitter，验证链路恢复并上报 `restore`。

### 3.3 磁盘满（disk-full）

1. 通过 `trace.Config.StorageProbe` 注入 `syscall.ENOSPC`；
2. 断言 `trace.New` 不失败、`Tracer.Degraded()==true`、`Dir()==""`、
   `Stats().Persist==false`；
3. 继续写 trace 事件，断言内存 ring 仍保留 `trace.degraded` 和业务事件；
4. 上报 `DiskFull`，断言动作 `memory_only`、critical 告警；
5. 在同一进程中继续走内存链路，证明可观测性降级不阻塞数据面；
6. 上报恢复，断言策略状态回到健康。

## 4. 降级策略

`internal/resilience` 的默认策略：

| Fault | Action | 说明 |
|---|---|---|
| `NodeDisconnected` | `ActionFailClosed` | 只关闭受影响接口；其他接口继续服务 |
| `NetworkJitter` | `ActionThrottle` | 降低出口速率/排队时延，不直接把链路判死 |
| `DiskFull` | `ActionMemoryOnly` | 关闭 trace 持久化，保留内存 ring |
| `QueueSaturated` | `ActionDropNewest` | 队列不无界增长；丢新包并计数 |
| `TraceWriteError` | `ActionMemoryOnly` | 运行期写失败与启动磁盘满同一路径 |

自定义策略示例：

```go
policy := resilience.DefaultPolicy()
policy.Actions[resilience.NetworkJitter] = resilience.ActionFailClosed
policy.Severities[resilience.NetworkJitter] = alert.Critical
ctrl := resilience.New(policy, publisher, hook)
```

`Controller.Report` 是并发安全的；重复故障是幂等的，`Snapshot` 返回按稳定 key
排序的活动故障。`Hook` 在锁外调用，适合执行“关闭接口”“调低令牌桶速率”等
快速动作；慢操作应投递到后台 worker。

## 5. 告警接入点

`alert.Publisher` 是唯一的告警出口。推荐组合：

```go
publisher := alert.Fanout{
	alert.TracePublisher{Tracer: tr}, // 已有 NDJSON 采集
	alert.Func(func(a alert.Alert) {  // 接到现有 on-call/告警平台
		// 这里应使用非阻塞发送（buffered channel / 后台 worker）
		_ = sendToPagerDutyOrWebhook(a)
	}),
}
publisher = alert.NewDeduper(publisher, 30*time.Second, nil)

ctrl := resilience.New(resilience.DefaultPolicy(), publisher, func(d resilience.Decision) {
	switch d.Action {
	case resilience.ActionMemoryOnly:
		// trace 已自行降级；这里可切换 metrics exporter 或记录运维事件
	case resilience.ActionFailClosed:
		// 停止该接口的 ingress/egress worker
	case resilience.ActionThrottle:
		// 调低令牌桶速率
	}
})
```

约束：

- `Publish` 不得在包热路径上阻塞；慢后端用缓冲队列或独立 goroutine；
- `Fingerprint` 稳定标识同一故障，`Deduper` 按 `(Fingerprint, Name)` 在窗口内
  抑制同一事件的抖动刷屏；raised 与 cleared 是不同事件，恢复告警不得被窗口吞掉；
- 告警至少包含 `fault`、`component`、`interface`、`severity` 和人类可读
  `message`；
- 恢复使用 `info` 级别 cleared 告警，便于值班人员确认恢复；
- 生产接入点建议同时保留 trace，避免外部告警系统故障时完全丢失证据。

## 6. trace 磁盘满降级

启动时：

```go
tr, err := trace.New(trace.Config{
	Path: "./out/trace.ndjson",
	OnStorageError: func(err error) {
		ctrl.Report(resilience.Signal{
			Fault: resilience.DiskFull, Active: true,
			Component: "trace", Message: err.Error(),
		})
	},
})
if err != nil {
	return err
}
if tr.Degraded() {
	// 进程继续运行；trace 只在内存 ring 中
}
```

- `StorageProbe` 在启用持久化前创建、`fsync` 并删除一个探针文件；默认实现是
  `trace.ProbeStorage`。测试可注入 `ENOSPC`。
- 运行期由健康循环周期性调用 `tr.CheckStorage()`。一旦 `Flush` 失败或
  `WriteErrors` 增长，tracer 停止 NDJSON writer、置 `Degraded`、发
  `trace.degraded` 事件并调用 `OnStorageError`；后续 `Emit` 仍在内存 ring 中。
- 降级后 `Flush` 返回原始 storage error，`Stats().Persist=false`，避免运维误判
  事件已落盘。修复磁盘后应重启进程以恢复持久化，或由上层显式创建新 tracer。

## 7. 真实环境演练（staging）

> 以下命令会改变主机网络或文件系统。只在 staging/受控主机执行，并准备回滚。

### 7.1 节点断连

```sh
# 方式一：关闭 TUN 链路
sudo ip link set dev fwdst0 down
# 观察：转发循环收到 io.EOF，resilience 产生 fail_closed + critical 告警

sudo ip link set dev fwdst0 up
# 观察：恢复信号产生 info cleared，接口重新可用
```

### 7.2 网络抖动

```sh
# 入口网卡注入 30ms ± 10ms 延迟、10% 重排
sudo tc qdisc add dev eth0 root netem delay 30ms 10ms distribution normal \
  reorder 10% 50%

# 验证：吞吐下降但进程不退出；超过阈值时产生 throttle + warning 告警
# 清理：
sudo tc qdisc del dev eth0 root
```

### 7.3 磁盘满

```sh
# 用受限 tmpfs 模拟 trace 目录磁盘满（不要把 /var/lib/fwdstack 直接挂满）
sudo mkdir -p /mnt/fwdstack-trace
sudo mount -t tmpfs -o size=1m tmpfs /mnt/fwdstack-trace

# 让 fwdstack trace_path 指向 /mnt/fwdstack-trace/trace.ndjson，启动后写满：
sudo dd if=/dev/zero of=/mnt/fwdstack-trace/fill bs=1k count=2048 || true

# 观察：日志出现 trace.degraded，Stats.Persist=false，业务链路继续；
# 清理：
sudo rm -f /mnt/fwdstack-trace/fill
sudo umount /mnt/fwdstack-trace
```

### 7.4 演练记录

每次 staging 演练至少记录：版本/commit、故障注入命令、开始/结束时间、告警
是否按预期到达、业务可用性、恢复时间、未预期行为。发布检查清单见
[GA-CHECKLIST.md](GA-CHECKLIST.md)。

## 8. 限制与后续

- 当前确定性演练不覆盖真实内核 TUN 队列、epoll 边缘触发和网卡 offload；
  这些仍依赖 `scripts/e2e-product.sh` 和 staging 演练。
- `forward.Engine` 总装后，需要把 `Link.Events`/`Read` 错误接到
  `NodeDisconnected`，把 queue `ResultDropped` 接到 `QueueSaturated`，把
  `CheckStorage` 接到健康循环。
- 真实混沌演练不应在共享生产主机上执行；`tc` 规则、tmpfs 和 TUN 操作都必须
  有明确回滚步骤。

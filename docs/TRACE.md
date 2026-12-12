# Trace / 事件埋点

fwdstack 使用 [`medivhc/tracekit`](https://github.com/medivhc/tracekit) 记录可选的
结构化事件。热路径只写进程内 ring，后台 goroutine 负责把事件异步刷成 NDJSON；
未注入 `*trace.Tracer` 时所有埋点都是空操作，参数也不会被格式化。

## 接入

```go
tr, err := trace.New(trace.Config{Path: "./out/trace.ndjson"})
if err != nil {
    return err
}
defer tr.Close()

routes := route.NewWithTrace(tr)
icmpH := icmp.NewHandler(icmp.Config{Trace: tr}, tx)
udpMux := udp.NewMux(udp.Config{Trace: tr}, tx)
```

`trace.Config.Path`：

- 空：默认 `./out/trace.ndjson`
- `-`：仅内存 ring，不落盘
- 目录：该目录下写分段文件
- `*.ndjson` 文件：写其父目录（tracekit 使用不可变分段
  `tracekit-<start>-<seq>.ndjson`，不做原地追加）

配置文件中对应 `config.Config.Trace`（开关）与 `config.Config.TracePath`
（默认 `./out/trace.ndjson`）。

磁盘满降级：

- `trace.New` 先通过 `ProbeStorage` 创建/同步/删除探针文件；失败时不阻止启动，
  自动退回内存 ring，并发出 `trace.degraded`；
- 运行期健康循环调用 `Tracer.CheckStorage()`，写失败后停止 NDJSON writer；
- `Tracer.Degraded()`、`StorageError()`、`Stats().Persist` 可用于告警和健康检查。
  细节与告警接入见 [CHAOS.md](CHAOS.md) 第 6 节。

## 已接入的事件类别

| 类别 | 事件 |
| --- | --- |
| 会话/生命周期 | `trace.start`、`trace.stop`、`udp.mux.open`、`udp.mux.close`、`udp.endpoint.bind`、`udp.endpoint.close`、`tcp.listen`、`tcp.listener.close`、`tcp.conn.open`、`tcp.conn.close`、`tcp.shutdown.begin`、`tcp.shutdown.done` |
| 错误 | `udp.deliver.error`、`udp.write.error`、`icmp.handle.error`、`icmp.tx_error`、`route.invalid` |
| 降级 | `trace.degraded`（持久化不可用，切换到内存 ring） |
| 状态转换 | `route.add`、`route.remove`、`route.replace`、`icmp.error`、`icmp.error_suppressed`、`icmp.rate_limited`、`tcp.conn.idle_timeout`、`tcp.conn.recover`、`tcp.conn.retransmit`、`tcp.conn.reset_sent`、`tcp.shutdown.force` |
| 准入/背压 | `tcp.conn.rate_limited`、`tcp.conn.listener_full`、`tcp.conn.limit_reached` |
| 外部 I/O | `udp.deliver`、`udp.write`、`icmp.echo` |

所有事件都挂在进程根 span 或其后代 span 上。tracekit 的线格式中：

- `trace`：trace id（同一进程/请求链共享）
- `span`：当前事件所属 span id
- `parent`：父 span id

## 查询

```sh
jq 'select(.event == "udp.deliver")' out/*.ndjson
```

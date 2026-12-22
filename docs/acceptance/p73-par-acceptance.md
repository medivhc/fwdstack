# P73 产品验收走查报告（并行线 p73-par-acceptance）

> 日期：2026-12-21。基线：`origin/main@4ca9306`（最新 main，含 P68 portmap、
> P69 常驻指标端点、P70 SIGHUP `port_map` 热重载）。分支：
> `p73-par-acceptance`。环境：Linux/amd64、Go 1.23.1、root 且存在
> `/dev/net/tun`；首跑时 `uptime` 约 5 小时、load average 1.20，期间主机负载
> 一度升至 12–19。本文只记录基于该基线的实际执行结果与问题，不改写既有文档。

## 1. 验收范围与方法

按操作者部署与运维旅程覆盖基线新增和已有的完整产品入口：

1. **构建与测试**：`go build ./...`、`go vet ./...`、`go test ./... -count=1`
   （含性能门禁），偶发红按串行重跑确认并记录具体数值。
2. **CLI 与配置预检**：版本/平台信息/帮助、示例配置校验与回显往返、互斥参数、
   聚合错误、未知字段、队列 raw 与 NAT 边界。
3. **生命周期与可观测性**：真实 TUN 打开/关闭、路由与队列挂载、trace 事件、
   `-stats-json`、常驻 `metrics:` 的 `/metrics` 与 `/debug/fwdstats`、绑定失败
   `stage=metrics`、trace 持久化降级。
4. **P68/P70 port_map 与热重载**：真实启动启用 `L` 映射、`R` 启动拒绝、
   有效 SIGHUP reconcile、不可变字段/坏 YAML/无启动 `L`/`R` 重载拒绝、
   进程存活与 trace 事件。
5. **脚本与跨平台入口**：`trace-query-smoke.sh`、`chaos-drill.sh`、
   `smoke-xplat.sh` 与定向契约/包级测试。

问题编号从 `P73-01` 开始；严重级别与 P69 保持同一约定（P0 发布阻断、P1 核心
语义错误、P2 预检/文档/可观测性缺口、P3 边界与计数瑕疵）。

## 2. 结论摘要

- `go build ./...`、`go vet ./...` 通过。`go test ./... -count=1` 首跑触发
  1 项性能门禁红，串行重跑通过；最终再完整串行复跑一次 `go test ./... -count=1`
  全绿（含 `bench`）。另有一次并发定向测试出现时钟型超时，串行重跑与全量复跑
  均通过，具体数值见 §3.1。
- CLI/配置/示例配置往返、真实双 TUN 生命周期、trace、`-stats-json`、常驻
  `metrics:` 双端点、P70 SIGHUP 成功/失败路径与启动失败清理均实际执行通过。
- 走查发现 **1 项 P1（P69-01 遗留）、3 项 P2（含 P69 遗留与入口文档/示例注释
  矛盾）、1 项 P3（P69-07 遗留）**，无 P0。P73 基线新增的 P68 `L` 映射、P69
  指标端点、P70 热重载主路径工作正常；主要风险仍是配置预检漏报、trace 降级静默
  和入口文档与实现漂移。
- 验收结论：**P68/P69/P70 全链路与构建/测试主路径通过；建议优先修复 NAT 可选
  `iface` 静默落到索引 0（P73-02）与 `-check-config` 预检漏报（P73-03），并同步
  入口文档/示例注释（P73-01）。**

## 3. 实际执行记录

### 3.1 构建、vet、全量测试与偶发红复核

```sh
go build ./...
go vet ./...
go test ./... -count=1
```

- `go build ./...`、`go vet ./...`：退出码 0。
- 首跑 `go test ./... -count=1`：退出码 1。唯一失败为
  `TestDataPlaneMedianGate/UDPLocalDeliverIPv6`：
  `median ns/op = 2528.00, budget 2436.50 (FS baseline 974.60 x2.50,
  FWDSTACK_PERF_SCALE=1.00)`；当时 `uptime` load average 1.20。其余包均 PASS。
- 串行复核 `go test ./bench -run '^TestDataPlaneMedianGate$' -count=1 -v`：
  退出码 0，PASS（64.19s）。该次运行日志中出现三条“高于 30% FS 边界”的提示但
  未超 2.5x 门禁预算：`ICMPv6Echo` 351.00（边界 335.79）、`ICMPv6Error` 634.00
  （边界 608.14）、`UDPLocalDeliverIPv6` 2050.00（边界 1266.98），整体门禁 PASS；
  执行时 load average 约 7.8。
- 并发执行定向测试时，`internal/contracts` 的
  `TestContractShaperDropIntervalForwardRunAndStats` 曾报
  `timed out waiting for p07 write 310ms after p05`；单独串行重跑该用例 PASS
  （0.03s），随后全量串行重跑 PASS。
- 最终串行 `go test ./... -count=1`：退出码 0，耗时约 2m03s（`bench` 101.82s、
  `cmd/fwdstack` 50.12s，其余包全部 ok）；执行时 load average 12.81。
- 文档收尾复核（同一基线 `4ca9306`，文档提交前）：在 `uptime` 约 5 小时 45 分、
  load average 1.20 下再次执行精确命令
  `go build ./... && go vet ./... && go test ./... -count=1`，全部退出 0
  （`bench` 101.845s、`cmd/fwdstack` 24.781s，其余包均 ok），未复现性能门禁红；
  `./scripts/chaos-drill.sh`（`chaos: PASS`）与 `./scripts/smoke-xplat.sh`
  （`smoke-xplat: OK`，四个交叉目标构建 + IPv4/IPv6/扩展头契约）亦通过。
- 收尾复核临时探针（运行后已删除，不留在提交中）：双接口省略 NAT `iface` 时
  `natConfigFromConfig` 得到 `SNAT OutIf=0`、`DNAT InIf=0`，对接口 1 调
  `ApplySNAT`/`ApplyDNAT` 均不生效且统计全 0（P73-02）；DNAT `dest/to` 的 `:0`
  规则通过 `-check-config`，运行时 `ApplyDNAT=false` 并累加 `dnat_failures=1`
  （P73-03）；`ifaces[0].queue: shaper` 与 `queues[].kind: tuncake` 均
  `-check-config` 退出 0、启动阶段以 `stage=queue` 退出 1。

### 3.2 CLI 与配置预检

使用 `go build -o /tmp/opencode/p73-fwdstack ./cmd/fwdstack` 后的二进制实测：

| 场景 | 实际结果 |
|---|---|
| `-version` | `fwdstack 0.7.0-dev (commit none, built unknown)`，退出 0 |
| `-platform-info` | 9 行 `key=value`，`tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true`，退出 0 |
| `-h` | 退出 0，stdout 0 字节，usage 写 stderr（1286 字节） |
| `-config examples/fwdstack.yaml -check-config` | `fwdstack: configuration OK (...)`，退出 0 |
| 示例 `-print-config` → 再 `-check-config` | 退出 0；两次 `-print-config` 逐字节一致 |
| `-check-config -print-config` | stderr 报互斥，退出 2 |
| `-stats-json -check-config` | stderr 报只能启动数据面使用，退出 2 |
| `-nope` | 未知 flag，退出 2 |
| 多错误坏配置 `-check-config` | stdout 空，stderr 聚合 23 条问题（覆盖 log_level/metrics/ifaces/routes/conntrack/nat/icmp/tcp/queues/port_map），退出 1 |
| `nat` 下误写未知字段 `unknown_key` | 严格解析拒绝（`field unknown_key not found in type config.NATConfig`），退出 1 |
| `queues[0].raw` 写 `typo_key: 1`/`ecn_threshold: 99`/`drop_interval: 0` | **`-check-config` 退出 0（误绿）**；启动以 `stage=queue` 失败并退出 1，见 P73-03 |
| `nat.dnat` 的 `dest`/`to` 端口写 0 | **`-check-config` 退出 0**；运行时才拒绝，见 P73-03 |
| `nat.snat` 省略 `iface`（双接口） | **`-check-config` 退出 0**；代码仍映射为接口索引 0，见 P73-02 |
| 未声明 `ifaces` 时 `queues[0].iface: 7` | `-check-config` 退出 0；启动行 `queues=1` 但快照 `"queues":{}`，见 P73-05 |
| 启用 `R` 映射启动时 | 退出 1，stderr `fwdstack: portmap: remote (-R) mappings require a nexus RemoteTransport, which is not available in this build`，未创建 TUN |

### 3.3 真实 TUN 生命周期、常驻 metrics、trace 与 stats

构造临时配置：真实 TUN `p73w25a`/`p73w25b`（各含 IPv4+IPv6）、4 条
IPv4/IPv6 路由、conntrack 128 项、NAT44 SNAT+DNAT、接口 0 `fifo`（含
`ecn_threshold`/`drop_threshold`/`drop_interval`）、接口 1 `fair`（含 rate/
burst/flows/flow_limit 与共享及 per-flow 阈值/间隔）、`metrics.enabled: true`
监听 `127.0.0.1:19173`、trace 写入 `/tmp/opencode/p73-run/trace.ndjson`、
`port_map` 启用一个 `direction: L` 的 `127.0.0.1:18073 -> 10.73.0.2:80`。

```sh
p73-fwdstack -config <tmp.yaml> -check-config
p73-fwdstack -config <tmp.yaml> -run-for 0 -stats-json
```

实际结果：

- `-check-config` 退出 0；数据面启动行：
  `fwdstack: data plane started (pid=..., ifaces=2, routes=4, queues=2,
  trace=/tmp/opencode/p73-run/trace.ndjson, metrics=127.0.0.1:19173,
  forwarding=udp)`；stderr 为空。
- `ip link show p73w25a/p73w25b` 均显示设备存在且 mtu 1500；进程停止后均提示
  `Device ... does not exist`，TUN 已清理。
- `GET /metrics`：HTTP 200，Prometheus 文本含 `# HELP/# TYPE` 与
  `fwdstack_uptime_seconds`、`fwdstack_packets_total`、
  `fwdstack_iface_packets_total`、`fwdstack_queue_packets_total` 等族；
  `GET /debug/fwdstats`：HTTP 200，842 字节单行 JSON，含
  `uptime_ms`/`global`/`ifaces`/`queues`/`conntrack`/`nat`/`tcpterm`，运行中
  `queues` 有 `"0"`/`"1"`，conntrack `max_entries=128`。
- 端点边界：`GET /nope` 返回 404；`POST /metrics` 返回 405 且
  `Allow: GET, HEAD`。进程停止前 `-stats-json` 在停止行前输出一行稳定 JSON，
  随后 `fwdstack: data plane stopped (signal:terminated)`。
- metrics 绑定失败实测：先由另一进程占用 `127.0.0.1:19174`，再以占用地址启动：
  退出 1，stderr `fwdstack: listen metrics 127.0.0.1:19174: listen tcp
  127.0.0.1:19174: bind: address already in use`，stdout 仅 JSON 快照 +
  `data plane stopped (startup_error)`，未创建配置中的 TUN `p73m0`。
- trace 事件（`tracekit-*.ndjson`，trace_path 会分段落盘）：`trace.start`、
  `dataplane.start`、`metrics.start`、4 条 `route.add`、2 条 `iface.open`、
  `udp.mux.open`、2 条 `queue.attach`（`fifo`/`fair`）、2 条 `tcp.listen`、
  `config.reload`×2、`config.reload.error`×2、`metrics.stop`、2 条
  `tcp.listener.close`、`tcp.shutdown.begin/done`、2 条 `iface.close`、
  `udp.mux.close`、`dataplane.signal`、`dataplane.stop`、`trace.stop`。
- 未在本轮向真实 TUN 注入业务报文；报文级转发/AQM/IPv6/NAT/portmap 由仓库内
  确定性契约测试覆盖（见 §3.5）。

### 3.4 P70 SIGHUP 热重载

在上述真实 TUN 进程上依次执行：

| 场景 | 实际结果 |
|---|---|
| 修改配置文件新增第 2 个启用的 `L` 映射，先 `-check-config` 通过（退出 0），再 `kill -HUP` | stdout 追加 `fwdstack: configuration reloaded (port_map=2)`；进程存活；trace 新增 `tcp.listen`（累计 2 条）与 `config.reload` |
| 修改不可变字段 `ifaces[0].mtu: 1500 -> 1400`，`kill -HUP` | stderr 追加 `fwdstack: config reload: only port_map may be changed at runtime; restart for other sections`；进程继续运行；trace 写 `config.reload.error` |
| 将配置改为坏 YAML `ifaces: [bad`，`kill -HUP` | stderr 追加 `fwdstack: config reload: config ...: parse: yaml: line 1: did not find expected ',' or ']'`；进程继续运行；trace 写 `config.reload.error` |
| 恢复为含 2 个 `L` 映射的有效配置，`kill -HUP` | 再次输出 `configuration reloaded (port_map=2)`；随后 `SIGTERM` 正常停止并输出 stats JSON |
| 启动时无启用 `L` 映射，运行中改为新增首个启用的 `L`，`kill -HUP` | stderr `fwdstack: config reload: local port mappings were not enabled at startup; restart to add the first -L mapping`；进程继续运行至 SIGTERM |
| 启动时有启用 `L` 映射，运行中改为启用 `R`，`kill -HUP` | stderr `fwdstack: portmap: remote (-R) mappings require a nexus RemoteTransport, which is not available in this build`；进程继续运行至 SIGTERM |

`-stats-json` 在最终停止前输出，`tcpterm` 段为全零计数（本轮未建立真实 TCP
流），`conntrack.max_entries=128`，`nat` 六项计数存在。

### 3.5 脚本、定向契约与跨平台入口

以下入口均实际执行并通过：

```sh
go test ./cmd/fwdstack -run '^(TestCoreAPI|TestContractDataplane|TestP70|TestReloadDataplane|TestSyncHost|TestRunDataplaneHotReload|TestRunDataplaneMetrics|TestMetrics|TestP68|TestP67|TestStatsJSON|TestQueueWiring)' -count=1 -v
go test ./internal/contracts ./internal/forward ./internal/portmap ./internal/livestats ./internal/config -count=1
./scripts/trace-query-smoke.sh
./scripts/chaos-drill.sh
./scripts/smoke-xplat.sh
```

- `cmd/fwdstack` 定向运行退出 0（42.8s），覆盖核心 API、数据面生命周期、P67/P68/
  P69/P70、metrics 端点与统计快照契约。
- `internal/contracts` 首次与其它包并发执行出现一次时序超时（见 §3.1），串行
  重跑该用例及最终全量 `go test ./... -count=1` 均通过；`internal/forward`、
  `internal/portmap`、`internal/livestats`、`internal/config` 均 ok。
- `trace-query-smoke.sh`：`trace-query-smoke: PASS`（含 `dataplane.start/stop`、
  `udp.mux.open/close`）。
- `chaos-drill.sh`：`chaos: PASS`（node-disconnect/network-jitter/disk-full 及
  trace 降级/恢复确定性演练）。
- `smoke-xplat.sh`：`smoke-xplat: OK`（cross targets: windows/amd64、
  android/arm64、darwin/arm64、darwin/amd64；IPv4/IPv6 矩阵、扩展头断言与
  host binary 校验通过）。

## 4. 问题分级清单

### P73-01（P2）入口文档与示例注释仍称 port_map/conntrack/NAT 未接入

- **位置**：
  - `examples/fwdstack.yaml:10-12` 顶部注释称 “Since P67 the conntrack and NAT44
    sections below are wired ... port_map is still not wired into forwarding.”，
    而文件末尾 P68 注释又说明启用 `L` 映射已接入，前后矛盾；
  - `README.md:5`“规划中的 conntrack/NAT44/端口映射”、`:55-56`“运行路径仍是
    stub”、`:114-116` 能力表三项“未实现”、`:126` daemon 行“NAT/端口映射未接入”、
    `:331`/`:425` 称未接通、`:629` 排障表称端口映射仍是 stub、`:805-807` 仓库结构
    仍标 stub；
  - `docs/CONFIG.md:6`/`:19`/`:62`/`:361`/`:617` 仍称 conntrack/nat/port_map
    未接通或 `port_map` 仍未接入。
- **现象**：上述文件末尾虽有 P67/P68/P69/P70 续记，但首屏状态、能力表、快速
  开始、排障和示例顶部注释仍给出相反结论；示例文件内部即自相矛盾。
- **影响**：新操作者可能跳过 `port_map`/NAT/conntrack 配置，或按“stub”误判故障；
  示例配置注释降低了 P68/P70 功能发现性。
- **建议**：遵循只追加约定，在这些入口顶部/紧邻处各追加一行指向文末 P67–P70
  续记的说明，并修正 `examples/fwdstack.yaml` 顶部注释；后续再统一整理历史表述。

### P73-02（P1，P69-01 遗留）省略可选 NAT `iface` 仍被静默绑定到接口索引 0

- **位置**：`internal/config/validate.go:173`/`:193` 经 `checkIfaceRef` 对空
  `iface` 直接返回（`:357-362`）；`cmd/fwdstack/daemon.go:890`/`:923`
  `natConfigFromConfig` 直接写 `OutIf: idx[rule.Iface]`、`InIf: idx[rule.Iface]`，
  Go map 对不存在的空键返回 0。
- **实测**：双接口 `lan`/`wan` 配置仅写
  `nat.snat[0].source` + `to`（省略 `iface`），`-check-config` 退出 0，
  `-print-config` 回显 `iface: ""`；源码路径仍把规则映射到接口 0，不会作用于
  `wan`（索引 1）。本轮未重复 P69 的探针运行，但代码路径在 `4ca9306` 未变。
- **影响**：操作者省略可选接口期望规则对所有接口生效时，NAT 会静默只作用在
  第一个接口，可能造成 `wan` 侧流量未翻译或错误翻译。
- **建议**：配置校验拒绝空 `iface` 并要求显式指定，或在 NAT 中用明确通配哨兵
  表示“任意接口”并在 `ApplySNAT`/`ApplyDNAT` 匹配全部接口；同步补省略
  `iface` 的配置映射与双接口运行时测试。

### P73-03（P2，P69-02/P69-03 遗留）`-check-config` 仍漏报 `queues[].raw` 语义与 DNAT 0 端口

- **位置**：`internal/config/validate.go:272-276` 仅检查 raw 键非空；实际严格解析
  在队列构造阶段。`validate.go:185-191` 只校验 DNAT 地址族，不校验端口非 0；
  `internal/nat/nat.go` 对 `To.Port()==0` 运行时拒绝。
- **实测**：
  - `fifo` 配置 `raw: {ecn_threshold: 99, drop_interval: 0, typo_key: 1}`：
    `-check-config` 输出 `configuration OK` 并退出 0；`-run-for 50ms` 报
    `create queue 0 for interface 0: queue: invalid config: fifo unknown raw
    parameter "typo_key" (want ecn_threshold, drop_threshold or drop_interval)`
    并退出 1。
  - `nat.dnat` 配置 `dest: 203.0.113.1:0`、`to: 10.0.0.2:0`：
    `-check-config` 输出 `configuration OK` 并退出 0。
- **影响**：明显非法的 AQM/整形参数与 0 端口 DNAT 规则通过部署预检，被 CI/部署
  脚本当作“配置可用”，直到启动数据面或运行时才暴露。
- **建议**：在 `-check-config` 路径中构造已注册队列（不打开设备）复用同一套 raw
  解析并聚合错误；`validate` 对 `nat.dnat[].dest`/`.to` 校验端口非 0，并补聚合
  错误与 CLI 预检测试。

### P73-04（P2，P69-06 遗留）trace 持久化降级对 CLI 操作者仍静默

- **位置**：`cmd/fwdstack/daemon.go:118-130` 只把 `tr.Path()` 放入启动行，未检查
  `tr.Degraded()`/`StorageError()`；启用 metrics 时启动行也没有 persist 状态。
- **实测**：`trace: true`、`trace_path: /proc/p73-nope/trace.ndjson`，
  `-run-for 60ms` 退出 0、stderr 为空，stdout 启动行仍显示
  `trace=/proc/p73-nope/trace.ndjson`，实际未落盘，仅内存 ring。
- **影响**：生产排障时操作者以为 trace 已持久化，进程退出后证据丢失。
- **建议**：在不破坏“降级继续转发”的前提下，启动行增加 `persist=true|false`
  或 `trace_degraded` 字段并输出一行明确 stderr 警告；至少在 `-stats-json`/
  指标端口中暴露 trace 持久化状态。

### P73-05（P3，P69-07 遗留）未声明 `ifaces` 时跳过接口引用范围校验，`queues=N` 与实际挂载不一致

- **位置**：`internal/config/validate.go:128`/`:255`/`checkIfaceRef` 在
  `len(ifaceNames)==0` 时放行；`cmd/fwdstack/daemon.go:270-273` 路由找不到接口
  名时静默用索引 0；启动行 `queues=N` 取 `len(queuedIfaces)` 而非实际 attach 数。
- **实测**：仅含 `queues: [{iface: 7, kind: fifo, limit: 8}]` 的配置：
  `-check-config` 退出 0；`-run-for 50ms -stats-json` 退出 0，启动行
  `ifaces=0, routes=0, queues=1`，但 JSON 为 `"queues":{}`，无 `queue.attach`。
- **影响**：用无接口配置做冒烟/脚本解析 `queues=N` 会得到与真实挂载数不一致的
  计数；未知路由/NAT 接口名可能被静默折叠为索引 0。
- **建议**：未声明 `ifaces` 时若存在 `routes[]`/`queues[]`/带 `iface` 的 NAT
  规则应直接校验失败（或明确只允许空引用）；启动行输出实际 attach 的队列数。

## 5. 已确认的已知限制（不作为本轮新问题）

- `port_map` 启用的 `direction: R` 仍因缺少 nexus `RemoteTransport` 在启动或
  热重载时明确失败；`L` 映射以内部 native TCP 栈 + `hostpath` 虚拟监听实现，
  不占用宿主 OS 监听 socket；`portmap.Status`/`Stats` 未进入 `-stats-json` 或
  `metrics:` 端点。
- P70 热重载只允许修改 `port_map`；启动时没有启用 `L` 映射的进程无法在运行中
  添加首个本地映射，需重启；其余任何配置节变化均按设计拒绝。
- trace 落盘由 tracekit 分段产生（`tracekit-*.ndjson`），`trace_path` 指定的是
  逻辑路径；该行为与既有验收一致。
- CLI 仍仅装配 `forwarding=udp`；native TCP 终结通过 `port_map` 的 `L` 映射
  接入，未启用 `L` 时 `tcp.*`（除校验外）不生效；`log_level` 与
  `tcp.congestion` 未被运行时消费；`internal/queue/tuncake` 与
  `internal/tcpterm/gvisor` 仍为 stub。
- NAT 仅支持 IPv4 NAT44，不做 NAT66/NAT64；本轮未向真实 TUN 注入业务报文，
  报文级转发/AQM/NAT/portmap 语义由仓库内确定性契约测试覆盖。

## 6. 验收结论

- `go build ./...`、`go vet ./...` 通过；`go test ./... -count=1` 经串行复核后
  全绿（首跑性能门禁红的具体指标与重跑值已记录在 §3.1）。
- P68/P69/P70 主链路实际可运行：真实双 TUN 生命周期、`L` 映射启动、常驻
  `/metrics` 与 `/debug/fwdstats`、metrics 绑定失败提前退出且不打开设备、SIGHUP
  有效 reconcile 与各类失败拒绝、trace 事件与 `-stats-json` 均得到可复现结果；
  `trace-query-smoke.sh`、`chaos-drill.sh`、`smoke-xplat.sh` 均 PASS。
- 仍存在 1 项 P1（P73-02：NAT 省略 `iface` 静默落到索引 0）与 3 项 P2、1 项 P3，
  集中在配置预检、trace 降级可观测性与入口文档一致性。建议下一轮优先修复
  P73-02/P73-03，并为 P73-04/P73-05 补可执行的预检/告警测试。

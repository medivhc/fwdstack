# P69 产品验收走查报告（并行线 p69-par-acceptance）

> 日期：2026-12-21。基线：`origin/main@928e1bf`（最新 main）。分支：
> `p69-par-acceptance`。环境：Linux/amd64、Go 1.23.1、root 且存在
> `/dev/net/tun`；`uptime` 为 13 天，`go test ./... -count=1` 首跑全绿，未触发
> 性能门禁重跑。本文只记录基于该基线的实际执行结果与问题，不改写既有文档。

## 1. 验收范围与方法

按操作者部署旅程走查产品入口，而不是只看包级单测：

1. **CLI**：帮助/版本/平台信息、配置校验、有效配置回显、互斥参数与退出码。
2. **配置**：示例配置、坏配置聚合报错、未知字段、NAT/队列/接口引用边界。
3. **启动与生命周期**：真实 TUN 打开/关闭、trace、`-run-for`、`-stats-json`、
   路由与队列挂载事件。
4. **转发与 NAT**：P67 conntrack/NAT44 配置映射、运行时统计、CLI 端到端测试入口。
5. **AQM 与 IPv6**：FIFO/shaper/fair/prio 的阈值 ECN/AQM 参数、
   IPv6 跨包/CLI 契约、分片与扩展头契约入口。
6. **文档与可观测性**：入口文档与 P67 实现是否一致、trace 降级是否对操作者可见。

本报告的问题编号从 `P69-01` 开始；严重级别定义：

- **P0**：崩溃、数据损坏、安全或核心路径完全不可用，发布阻断。
- **P1**：核心配置或转发语义错误且静默生效，需优先修复。
- **P2**：预检漏报、文档误导、可观测性缺口或明显未打通的产品路径。
- **P3**：边界不一致、计数/提示瑕疵或低风险体验问题。

## 2. 结论摘要

- `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿；示例配置
  `-check-config` 成功；`-print-config` 往返逐字节一致；真实 TUN 生命周期与
  `-stats-json` 输出正常；`scripts/trace-query-smoke.sh` PASS。
- 走查发现 **1 项 P1、5 项 P2、1 项 P3**，无 P0。P1 为 NAT 规则省略可选
  `iface` 时被静默绑定到接口索引 0，可能让操作者以为规则对所有接口生效。
- 验收结论：**核心构建/测试与基础 CLI 生命周期通过；不建议在 P69-01 修复或
  明确文档语义前宣称“省略 `iface` 的 NAT 规则可泛化匹配接口”。**

## 3. 实际执行记录

### 3.1 构建、vet、全量测试

```sh
go build ./...
go vet ./...
go test ./... -count=1
```

结果：全部退出码 0；`bench`、`cmd/fwdstack`、`internal/contracts`、
`internal/conntrack`、`internal/nat`、`internal/forward`、`internal/queue/...`、
`internal/tcpterm/native` 等包均 PASS。执行时主机负载约 5.5，未出现性能门禁假红。

### 3.2 CLI 与配置预检

使用 `go build -o /tmp/opencode/p69-fwdstack ./cmd/fwdstack` 后的二进制实测：

| 场景 | 实际结果 |
|---|---|
| `-version` | 输出 `fwdstack 0.7.0-dev (commit none, built unknown)`，退出 0 |
| `-platform-info` | 9 个 `key=value` 行，`tun_backend=Linux TUN (/dev/net/tun)`，退出 0 |
| `-h` / `--help` | 退出 0，stdout 0 字节，usage 写 stderr |
| `-config examples/fwdstack.yaml -check-config` | 输出 `configuration OK`，退出 0 |
| 示例配置 `-print-config` → 再 `-check-config` | 退出 0；两次 `-print-config` 逐字节相同 |
| `-check-config -print-config` | stderr 报互斥，退出 2 |
| `-stats-json -check-config` | stderr 报只能启动数据面使用，退出 2 |
| `-nope` | 报未知 flag + usage，退出 2 |
| 多错误坏配置 `-check-config` | stdout 为空，stderr 一次列出 22 条问题（log_level/mtu/addrs/queue/route/conntrack/nat/tcp/queues/port_map），退出 1 |
| `examples/fwdstack.yaml` 中 `nat` 下误写 `tcp` | 严格解析拒绝未知字段，退出 1 |
| `queues[0].raw` 写 `typo_key: 1`/`ecn_threshold: 99`/`drop_interval: 0` | **`-check-config` 退出 0（误绿）**；启动才以 `stage=queue` 退出 1，见 P69-03 |
| `nat.dnat` 的 `dest`/`to` 端口写 0 | **`-check-config` 退出 0**；运行时 `nat.ApplyDNAT` 拒绝并计 `dnat_failures`，见 P69-02 |
| `nat.snat`/`dnat` 省略 `iface` | `-check-config` 退出 0；运行时被映射为接口索引 0，见 P69-01 |
| 未声明 `ifaces` 时 `queues[0].iface: 7` | `-check-config` 退出 0；启动行 `queues=1` 但快照 `"queues":{}`，见 P69-07 |

### 3.3 真实 TUN 生命周期、队列与统计

构造临时配置：两个真实 TUN 接口 `p69w22a`/`p69w22b`（各含 IPv4+IPv6 地址）、
4 条 IPv4/IPv6 路由、conntrack 128 项、NAT44 SNAT、接口 0 `fifo`（含
`ecn_threshold: 8`/`drop_threshold: 24`/`drop_interval: 2`）、接口 1 `fair`
（含 `rate`/`burst`/`flows`/`flow_limit`/`ecn_threshold`/`flow_ecn_threshold`/
`drop_threshold`/`flow_drop_threshold`/`drop_interval`/`flow_drop_interval`），
trace 写入 `/tmp/opencode/p69-trace.ndjson`。

```sh
p69-fwdstack -config <tmp.yaml> -check-config
p69-fwdstack -config <tmp.yaml> -run-for 300ms -stats-json
```

实际结果：

- `-check-config` 退出 0；运行退出 0，stderr 为空。
- stdout 为三行：`data plane started (ifaces=2, routes=4, queues=2,
  trace=/tmp/opencode/p69-trace.ndjson, forwarding=udp)`、一行稳定 JSON、`data
  plane stopped (run_for_elapsed)`。
- JSON 含 `global`/`ifaces`/`queues`/`conntrack`/`nat`/`tcpterm`；`queues` 有
  `"0"`/`"1"` 两项，`conntrack.max_entries=128`，`nat` 为六项计数。
- tracekit 在目标父目录写入分段 NDJSON，实际事件含 `trace.start`、
  `dataplane.start`、4 条 `route.add`、2 条 `iface.open`、`udp.mux.open`、2 条
  `queue.attach`（`fifo`/`fair`）、`iface.close`、`udp.mux.close`、
  `dataplane.stop`、`trace.stop`。
- 进程退出后 `ip link show p69w22a/p69w22b` 均提示设备不存在，TUN 已清理。
- 未在本轮向真实 TUN 注入业务报文；报文级转发/AQM/IPv6 由仓库内确定性契约测试
  覆盖（见 3.4）。

### 3.4 转发、AQM 与 IPv6 契约入口

以下入口均实际执行并退出 0：

```sh
go test ./cmd/fwdstack -run '^TestCoreAPI' -count=1
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1
go test ./cmd/fwdstack -run 'P67|P64|FairIPv6|IPv6|AQM' -count=1
go test ./internal/contracts -run '^TestXplatIPv6' -count=1
go test ./internal/forward -count=1
./scripts/trace-query-smoke.sh
```

覆盖了 19 个 CLI + 10 个库级 API 端点、数据面生命周期与 trace/路由映射、
P67 conntrack/NAT44（含 CLI 真实 SNAT 转发/回包与非法配置先失败）、
P64 阈值 ECN IPv6、P67 fair IPv6 AQM flow_limit/采样、IPv6 协议/三层/扩展头
契约，以及转发引擎队列/分片路径。`trace-query-smoke.sh` 输出
`trace-query-smoke: PASS`。

## 4. 问题分级清单

### P69-01（P1）省略可选 NAT `iface` 被静默绑定到接口索引 0

- **位置**：`cmd/fwdstack/daemon.go:519`、`cmd/fwdstack/daemon.go:552`；
  `internal/config/validate.go:328-339` 允许空 `iface`。
- **现象**：`nat.snat[].iface` / `nat.dnat[].iface` 文档标为“可选”，但
  `natConfigFromConfig` 直接写 `OutIf: idx[rule.Iface]` / `InIf: idx[rule.Iface]`。
  Go map 对不存在的空键返回 0，因此省略 `iface` 的规则实际只匹配第 0 个接口。
- **实测**：双接口 `lan=0`、`wan=1` 且 NAT 规则省略 `iface` 时：
  - `-check-config` 退出 0，`-print-config` 显示 `iface: ""`；
  - 探针调用 `natConfigFromConfig` 得到 `SNAT OutIf=0`、`DNAT InIf=0`；
  - 对 `outIf=1` 调 `ApplySNAT` 后 `SrcSet=false`，对 `inIf=1` 调
    `ApplyDNAT` 返回 `false`（规则不会在 `wan` 上生效）。
- **影响**：操作者省略可选接口期望规则对所有接口生效时，NAT 会静默只作用在
  第一个接口，可能造成 `wan` 侧流量未翻译或错误翻译，且启动前无任何提示。
- **建议**：在配置校验中拒绝空 `iface`（并要求显式指定），或在 `nat` 中用明确
  的通配哨兵表示“任意接口”并在 `ApplySNAT`/`ApplyDNAT` 中匹配所有接口；
  同时补省略 `iface` 的配置映射与双接口运行时测试。

### P69-02（P2）DNAT 端口 0 通过预检，但运行时拒绝并计入 `dnat_failures`

- **位置**：`internal/config/validate.go:184-190` 只校验地址族；`internal/nat/nat.go:204-207`
  对 `rule.To.Port() == 0` 直接返回失败并累加 `dnatFailures`。
- **实测**：配置
  ```yaml
  nat:
    enabled: true
    dnat:
      - iface: wan
        proto: udp
        dest: 203.0.113.1:0
        to: 10.0.0.2:0
        enabled: true
  ```
  `-check-config` 仍输出 `configuration OK` 并退出 0。
- **影响**：明显非法的 0 端口规则通过部署预检；运行时规则永不命中，仅在统计中
  累加 `dnat_failures`，与 `port_map.bind` 对 0 端口的明确拒绝不一致。
- **建议**：`validate` 对 `nat.dnat[].dest` 与 `.to` 均校验端口非 0，并补聚合
  错误与 CLI 预检测试；同时评估是否拒绝 `nat.snat[].to` 的全零/未指定地址。

### P69-03（P2）`-check-config` 不校验 `queues[].raw` 语义，非法 AQM/整形参数误绿

- **位置**：`internal/config/validate.go:272-276` 仅检查 raw 键非空；实际严格
  解析在 `internal/queue/fifo`、`internal/queue/shaper` 的构造阶段。
- **实测**：配置 `kind: fifo, limit: 8, raw: {ecn_threshold: 99, drop_interval: 0,
  typo_key: 1}` 时：
  - `-check-config` 输出 `configuration OK`，退出 0；
  - `-run-for 100ms` 报 `queue: invalid config: fifo unknown raw parameter
    "typo_key"`（换其它非法值时分别报阈值/间隔越界）并退出 1。
- **影响**：`docs/CONFIG.md` §4.7 已说明参数在运行时工厂解析，但产品预检命令
  返回成功会被 CI/部署脚本当作“配置可用”；拼写错误、越界阈值、缺 `rate` 均要到
  启动阶段才暴露，且多错时受 map 遍历顺序影响只报其中一条。
- **建议**：在 `-check-config` 路径中构造已注册队列（不打开设备）以复用同一套
  raw 解析并聚合错误；或把 raw 解析下沉为配置层可调用的校验函数。同步补 CLI
  契约测试，避免两套校验继续漂移。

### P69-04（P2）`tcp.*` 与 `log_level` 被接受校验但 CLI 数据面不消费

- **位置**：`internal/config/config.go`/`validate.go` 定义并校验 `tcp`、`log_level`；
  `cmd/fwdstack/daemon.go` 未引用 `cfg.TCP`、`cfg.LogLevel` 或 `cfg.PortMap`
  （非测试源码检索无命中）。`docs/CONTRACT-MATRIX.md` 已注明 CLI 仅
  `forwarding=udp`、未接 TCP 终结，`port_map` 仍是已知 stub。
- **实测**：示例配置包含完整 `tcp:` 块且校验成功；启动行固定
  `forwarding=udp`，帮助/文档未在字段旁标明这些值不影响当前进程。`log_level`
  也没有日志管线消费（仅有配置校验与 `-print-config` 回显）。
- **影响**：操作者修改 `tcp.max_conns`/`conn_rate`/`congestion` 或
  `log_level` 后观察不到任何行为变化，容易误以为已生效；`port_map` 虽在
  CONFIG/README 部分位置标注未接入，但 `tcp`/`log_level` 缺少同等显眼提示。
- **建议**：在 `docs/CONFIG.md` §2/§4.6 与 README 配置段对“仅校验/预留字段”
  加显式标注（或启动时输出现有未接线条目摘要），后续再决定是否把 `tcp:` 映射到
  native TCP、落地日志级别。

### P69-05（P2）入口文档主体仍称 conntrack/NAT 为 stub/未接通，与 P67 实现矛盾

- **位置（实测行号）**：
  - `README.md:5`“规划中的 conntrack/NAT44/端口映射”、`:54-56`“运行路径仍是
    stub”、`:114-115` 能力表“未实现”、`:133-134` 不适合场景仍称不处理有状态
    NAT、`:126` daemon 行“NAT/端口映射未接入”、`:331` 称只解析校验、`:425`
    “conntrack/NAT44/portmap 仍未接入”、`:658-660` 称仍为 stub；
  - `docs/CONFIG.md:5-6` 状态块“仍未被接通”、`:62`、`:361`、`:385-386` 同样
    称 `conntrack`/`nat` 未接入/stub；
  - `docs/FAQ.md:3` 仍标“对应当前 P8”、`:23`/`:94` 称未接入、`:40`/`:114`/
    `:317`/`:326` 称 stub；
  - `docs/DEPLOYMENT.md:23`、`:39`、`:50`、`:233`、`:293` 仍称 NAT/conntrack
    未落地。
  这些文件末尾虽分别追加了 P67 更新节（如 `README.md:936`、`docs/CONFIG.md:613`），
  但首屏状态/能力矩阵/快速开始/排障仍给出相反结论。
- **影响**：新操作者从 README/CONFIG 顶部会认为 conntrack/NAT 不可用，可能跳过
  `conntrack:`/`nat:` 配置或按 FAQ 错误排查；支持人员也可能按“stub”判断故障。
- **建议**：遵循只追加约定，在顶部状态块/能力表紧邻处加一行“见文末 P67 更新：
  conntrack/NAT44 已接入，port_map/tuncake/gVisor 仍为 stub”的指向；后续新轮次
  再统一整理历史表述，避免入口页与实现继续漂移。

### P69-06（P2）trace 持久化降级对 CLI 操作者静默，启动行仍回显目标路径

- **位置**：`cmd/fwdstack/daemon.go:118` 创建 tracer 后仅在 `traceStatus = tr.Path()`
  回显配置路径；未检查 `tr.Degraded()`/`StorageError()`；`docs/TRACE.md:32-38`
  说明降级发内存事件且 `Degraded()` 可用于告警；`cmd/fwdstack/runtime_contract_test.go:65`
  的契约甚至固定降级时 stderr 为空。
- **实测**：`trace: true`、`trace_path: /proc/p69-nope/trace.ndjson`（不可创建）：
  - `-check-config` 退出 0；
  - `-run-for 60ms` 退出 0，stderr 为空，stdout 为
    `data plane started (... trace=/proc/p69-nope/trace.ndjson ...)`，无任何
    `persist=false`/降级警告，文件实际未落盘。
- **影响**：生产排障时操作者以为 trace 已开启且写入指定路径，实际只有内存 ring，
  进程退出后证据全部丢失；CLI 未接 alert publisher，健康检查也无输出。
- **建议**：在不破坏“降级继续转发”的前提下，在启动行增加
  `persist=true|false`（或 `trace_degraded` 字段）并在 stderr 输出一行明确警告；
  若契约要求 stderr 为空，至少让启动行不再把未落盘路径表现为已启用，并在
  `-stats-json` 中暴露 trace persist 状态。

### P69-07（P3）未声明 `ifaces` 时跳过接口引用范围校验，`queues=N` 与实际挂载不一致

- **位置**：`internal/config/validate.go:127`（routes）、`:254`（queues）、
  `:333`（NAT `checkIfaceRef`）都在 `len(ifaces)==0` 时放行未知接口；
  `cmd/fwdstack/daemon.go:270-273` 路由找不到接口名时静默用 `ifIndex=0`；
  启动行 `queues=N` 取 `len(queuedIfaces)` 而非实际 attach 数。
- **实测**：配置仅含
  ```yaml
  queues:
    - iface: 7
      kind: fifo
      limit: 8
  ```
  `-check-config` 退出 0；`-run-for 50ms -stats-json` 退出 0，stdout 启动行
  `ifaces=0, routes=0, queues=1`，但 JSON 为 `"queues":{}`，trace 也没有
  `queue.attach`（队列实际未挂到任何接口）。
- **影响**：用无接口配置做冒烟/脚本解析 `queues=N` 时会得到与真实挂载数不一致的
  计数；未知路由/NAT 接口名被静默折叠为索引 0，掩盖配置错误。
- **建议**：未声明 `ifaces` 时，若存在 `routes[]`、`queues[]` 或带 `iface` 的
  NAT 规则应直接校验失败（或明确只允许空引用）；启动行改为输出实际 attach 的
  队列数，并在无接口却配置队列时给出警告。

## 5. 已确认的已知限制（不作为本轮新问题）

- `port_map`（`-L/-R`）仍未接入 CLI 转发运行时；`internal/portmap` 保持 stub。
- `internal/queue/tuncake` 与 `internal/tcpterm/gvisor` 仍为 stub；配置
  `tuncake` 会在打开设备前以 `stage=queue` 失败，不会静默回退 FIFO。
- CLI 仅装配 `forwarding=udp`（UDP mux/ICMP + 转发引擎），native TCP 终结仍是
  库级/嵌入式入口；上一节 P69-04 仅针对配置字段缺少显眼“未消费”提示。
- NAT 只支持 IPv4 NAT44，不做 NAT66/NAT64；`port_map`、tuncake、gVisor 的
  stub 边界与 P67 续记一致。
- 无常驻 HTTP 指标端点/`fwdstack stats` 子命令；`-stats-json` 仅在停止前输出
  一次；没有配置热加载与日志级别管线。

## 6. 验收结论

- 构建、vet、全量测试（含性能门禁）与 3.4 的定向契约入口均实际通过；CLI
  基本端点、错误聚合、示例配置往返、真实 TUN 生命周期/队列挂载/trace/
  `-stats-json` 与 `trace-query-smoke.sh` 均得到可复现结果。
- 仍存在 1 项 P1（P69-01：NAT 可选 `iface` 静默落到索引 0）与 5 项 P2、1 项
  P3，主要集中在配置预检与入口文档一致性。建议先处理 P69-01，并在后续轮次
  为 P69-02/P69-03 补可执行的预检测试。

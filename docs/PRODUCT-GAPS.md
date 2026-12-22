# 阶段 5：产品完成度 gap 盘点

> 日期：2026-12-12。基线：`p4-reliability`（可靠性契约测试已合入）。
> 本文按“可发布产品”而不是“可演示库”盘点缺口，并记录本阶段选择实施的一项。

## 1. 盘点方法

判断标准不是“有没有代码”，而是操作者能否在不读源码的情况下完成：

1. 安装、准备 TUN、写配置并确认配置正确；
2. 启动、观察、排障、优雅退出；
3. 失败后可诊断、可恢复，不静默丢包。

## 2. Gap 矩阵

| 维度 | 已有能力 | 产品缺口 | 风险 |
|---|---|---|---|
| 配置体验 | `config.Default()`、结构体字段、文档中的字段说明 | `config.Load/Validate` 是 stub；CLI 是 stub；没有可解析的示例配置；未知字段无人拦截；错误一次只报一个 | **阻塞安装与运维**：无法在启动前发现配置错误，所有部署文档的 `--config` 都不可用 |
| 错误恢复 | P4 断连/超时/坏包/重试契约测试；native TCP 的 RST、idle timeout、限流、优雅关闭；`tunio` 的短读/断链处理 | 进程级信号与重启策略、trace 落盘失败降级、forward/conntrack/NAT/queue 错误路径都还依赖 stub；没有 daemon 级 shutdown 编排 | 高：数据面未总装前无法给出端到端恢复承诺 |
| 可观测性 | tracekit 事件已接入 IP/route/ICMP/UDP/native TCP；native `Stats()`；基准与回归门禁 | `stats.Collector/Snapshot` 是 stub；`queue.Stats` 是 stub；没有运行中指标端点、没有日志级别落地、没有磁盘满/背压降级策略 | 中高：daemon 上线后无法回答“现在丢在哪一段” |
| 安装文档 | `README`、`DEPLOYMENT`、`FAQ`、`TCP-FORWARDING`、`TRACE`、`RELIABILITY`、e2e 脚本 | 文档承诺的 YAML 配置实际不可加载；没有 systemd unit 文件、发布产物、容器镜像、升级/回滚说明；安装检查不可执行 | 中：文档与实现不一致会直接误导部署 |

## 3. 本阶段选择：配置体验

选择实现 **配置加载、校验、归一化和 CLI 配置检查**，理由：

1. **它是所有安装路径的前置条件**：`DEPLOYMENT.md` 的 systemd 示例、`TCP-FORWARDING.md`
   的 `--config`、FAQ 的启动说明都依赖它；在此之前，文档只能写“未实现”。
2. **收益独立且可验证**：不依赖尚未总装的 forward/conntrack/NAT，能在本阶段给出
   明确的验收标准：严格解析、默认值合并、一次性报告全部错误、可回显有效配置。
3. **风险低**：只增加一个成熟的 YAML 依赖，不触碰热路径和包所有权规则；可用确定性
   单元测试覆盖。
4. **为后续 daemon 工作清障**：`cmd/fwdstack` 先从 stub 变成可用的配置工具，后续
   接入 `forward.Engine` 时只需替换“校验后执行”的分支。

### 3.1 依赖决策

部署文档和 systemd 示例承诺的是 YAML 配置，因此本阶段引入
`gopkg.in/yaml.v3 v3.0.1`（成熟、纯 Go、原生支持 `time.Duration` 和严格未知字段
检查）。这是对 `docs/DESIGN.md` §3.2 “config → stdlib” 的一处有意扩展；若协调者
要求零新依赖，可以退回 JSON（yaml.v3 同时兼容 JSON），但会破坏现有部署文档的
YAML 承诺。该依赖不进入数据面热路径。

未选择完整转发总装的原因：`forward`、`conntrack`、`nat`、`hostpath`、`queue` 仍是
stub，一次性实现会同时改动多个高风险包，无法在本阶段给出可信的 build/vet/test
与可靠性承诺。未选择可观测性端点，是因为指标采集器本身依赖这些 stub；先做配置
更符合依赖顺序。

## 4. 本阶段交付

- `internal/config`：`Load` / `Parse` / `Write`、默认值归一化、聚合式校验、
  `ValidationError`。
- `cmd/fwdstack`：`-config`、`-check-config`、`-print-config`、`-version`；
  配置错误退出码 1，用法错误退出码 2。
- `examples/fwdstack.yaml`：可被 CLI 校验的完整示例。
- `docs/CONFIG.md`：配置参考、CLI 用法、校验规则与限制。
- 单元测试覆盖解析、默认值、未知字段、多文档、往返、校验矩阵和 CLI 退出码。

## 5. 后续建议优先级

1. 数据面总装：`forward.Engine` + `conntrack` + `nat` + `hostpath` + queue 注册表。
2. 运行时可观测性：`stats.Collector`、队列统计、指标端点/`fwdstack stats`。
3. daemon 运维：信号处理、重启、trace 落盘失败降级、systemd unit 与发布产物。
4. 恢复能力：NAT 端口耗尽、conntrack 表满、队列满、TUN 写失败的端到端契约。

## 6. P66 回填：可观测性缺口的当前状态（2026-12-20）

§2 矩阵把“`stats.Collector/Snapshot` 是 stub；`queue.Stats` 是 stub；没有运行中
指标端点”列为中高风险，§5 把“运行时可观测性”列为第 2 优先级。这些描述记录的是
阶段 5 的状态，后续轮次已部分回填；本节只追加现状，不改写 §1–§5 的历史结论。

已回填：

- `stats.Collector`/`Snapshot` 与 `queue.Stats` 早已不是 stub：collector 聚合
  全局/接口计数器、队列快照（含 `Reason` 深拷贝）以及 conntrack/NAT/tcpterm
  快照；`forward.Engine.Snapshot()` 转发同一实例。
- P66 起 CLI `runDataplane` 真的创建并注入 `stats.Collector`。此前虽然
  collector 可用，但 daemon 从不构造它，`Engine.Snapshot()` 恒为零。
- P66 新增 `-stats-json`：进程停止前向 stdout 输出一行稳定 JSON
  （`internal/stats/report.go` 的 `Report`/`JSON`），脚本可解析
  `uptime_ms`/`global`/`ifaces`/`queues`/`conntrack`/`nat`/`tcpterm`。
- P66 把设备写失败从“静默丢弃”改为 `write_error` 丢弃原因，使“丢在哪一段”
  这个问题第一次能把链路故障和队列拥塞分开。

仍未回填：

- 没有常驻指标端点（HTTP `/metrics`、`/debug/fwdstats`）或 `fwdstack stats`
  子命令；`-stats-json` 只在生命周期结束时输出一次，不能用于运行中采样。
- 没有日志级别落地，也没有磁盘满/背压降级策略。
- `conntrack`/`nat`/portmap/tun-cake/gVisor adapter 仍是 stub，因此
  `conntrack`/`nat` 快照段在真实部署中仍为结构性零值。

## 7. P67 回填：conntrack 与 NAT44 缺口状态（2026-12-21）

§2 矩阵与 §5/§6 把“连接跟踪与 TCP 状态表”“NAT44（SNAT/DNAT）”列为 stub，
§6 结尾仍写 `conntrack`/`nat` 是 stub、快照段为结构性零值。这些是历史状态；
本节只追加现状，不改写 §1–§6 的既有结论。

已回填：

- `internal/conntrack` 不再是 stub：实现分片双向 key 表、原子热路径计数、
  TCP 状态机与超时、按协议/状态 GC、容量满淘汰最旧表项、`OnDelete` 与
  `Close` 清理，并带并发 `-race` 测试与 3 项基准。
- `internal/nat` 不再是 stub：实现 NAT44 SNAT/DNAT、endpoint-dependent/
  independent 映射、首选端口 + 哈希探测、端口耗尽统计、`InterfaceAddrs`
  回退、hairpin DNAT、ICMPv4 echo identifier 重映射与 TCP/UDP/ICMP 校验和
  重算，并带并发 `-race` 测试与 4 项基准。
- `forward.Engine` 已接入二者：按方向更新/重写已有流；新流先校验 TCP 状态机
  再按“DNAT → 路由 → SNAT → 建表”；`Run` 按 `gc_interval` 跑 GC；新增
  `ct_invalid`/`nat_exhausted` 丢弃原因；失败/TTL/无路由路径不残留表项或端口。
- CLI `runDataplane` 总是按 `conntrack:` 构造表、仅在 `nat.enabled` 时构造 NAT
  并挂 `OnDelete = nat.Release`，停止时 `ct.Close()` 释放端口；非法 NAT 配置在
  打开设备前 `stage=nat` 退出 1。
- `-stats-json` 的 `conntrack`/`nat` 段现在反映真实表/分配器计数，不再是结构性
  零值（退出时 `entries` 因 `ct.Close()` 归零，累计插入/命中/分配/改写保留）。

仍未回填：

- `internal/portmap`（`-L/-R` 端口映射）、`internal/queue/tuncake` 与
  `internal/tcpterm/gvisor` adapter 仍是 stub；`port_map:` 配置可校验但不生效。
- 没有常驻指标端点（HTTP `/metrics`、`/debug/fwdstats`）或 `fwdstack stats`
  子命令；`-stats-json` 仍只在进程停止时输出一次。
- NAT 只做 IPv4，不做 NAT66/NAT64；没有 NAT 端口块持久化/重启保留，也没有
  应用层网关（ALG，如 FTP/SIP 载荷改写）。IP 分片会先由 `forward` 的重组路径
  合并为完整报文再进入 conntrack/NAT，NAT 本身不逐分片改写。
- 没有多核扩展性/真实 TUN + NAT 吞吐压测数字；§6 的基准是单核单流成本。

## 8. P68 回填：端口映射 `-L/-R` 缺口状态（2026-12-21）

§7 结尾把 `internal/portmap`（`-L/-R` 端口映射）列为仍未回填的 stub，
`port_map:` 配置可校验但不生效。本节只追加现状，不改写 §1–§7 的历史结论。

已回填：

- `internal/portmap` 不再是 stub：实现声明式 `Manager`（校验、重复检测、
  reconcile、publish 最多尝试 3 次/回滚与 `LastError`、`Status`/`Stats`、
  幂等关闭与 deadline 排空）；支持 `-L`（`tcpterm.Stack.Listen`）和 `-R`
  （可选 `RemoteTransport`）两条 listener 路径；连接侧实现 10s dial 超时、
  默认 5m 空闲超时、`MaxConns` 拒绝、32 KiB 池化双向 relay 与半关闭传播。
- CLI `runDataplane` 在打开设备前校验 `port_map` 形状；启用的
  `direction: L` 真实接入 native TCP 栈与共享 `hostpath.Table`，native sink
  复用 `engine.Send` 出口路径，listener 注册到 hostpath，停止时按序排空并
  关闭；配置非法或启用 `R` 以 `stage=portmap` 在打开设备前退出 1。禁用 `R`
  条目允许存在。
- 测试覆盖 `internal/portmap/portmap_test.go`（11 项，含并发 `-race`）与
  `cmd/fwdstack/p68_portmap_daemon_test.go`（6 项，含真实本地 TCP target
  经 `-L` 的握手与双向字节转发），并更新
  `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` 中 portmap stub
  断言为真实行为。

仍未回填：

- 没有 nexus `RemoteTransport` 适配器与 CLI `direction: R` 运行路径，也没有
  远端映射的认证/ACL；当前 CLI 启用任何 `R` 映射会在打开设备前失败。
- 没有配置热重载入口；库级 `Apply` 支持 reconcile，但 CLI 只在启动时调用
  一次。portmap 的 `Status`/`Stats` 尚未进入 `-stats-json`，也没有 HTTP 指标
  端点或 `fwdstack stats` 子命令。
- `target` 只支持 `host:port`，不支持 `unix:` 或 nexus 内部服务名；`proto`
  只支持 `tcp`，不支持 UDP 映射；`tcpterm/gvisor` adapter 与
  `queue/tuncake` 仍是 stub。
- 没有针对 `-L` relay 吞吐/延迟的独立基准；新路径复用已有 native TCP 栈、
  hostpath 与 forward 出口路径，其基线仍以既有 native/forward/§63 记录为准。

## 9. P69 回填：常驻运行时观测端点状态（2026-12-21）

§2 矩阵与 §5/§6/§7/§8 记录的“没有运行中指标端点、`-stats-json` 只在退出时输出
一次”是 P69 之前的状态；本节只追加现状，不改写 §1–§8 的既有结论。

已回填：

- 常驻运行时观测端点：新增 `internal/livestats` 与顶层
  `metrics.enabled`/`metrics.listen` 配置（默认关闭、`127.0.0.1:9100`）。
  启用后 CLI `runDataplane` 在安装路由/打开设备前绑定监听，运行期间提供只读
  `GET /debug/fwdstats`（与 `-stats-json` 同形的 `stats.Report` JSON，每次
  请求取新快照）与 `GET /metrics`（Prometheus 文本，含全局/接口/队列/
  conntrack/NAT/tcpterm 计数器与 gauges）；绑定失败在打开设备前以
  `stage=metrics` 退出 1，停止时先关监听。禁用时行为、启动/停止行不变。
- 观测数据源已覆盖 P67 的真实 conntrack/NAT44 计数：常驻 JSON/Prometheus
  与退出时 `-stats-json` 均读取同一个 `stats.Collector`，不再是结构性零值。

仍未回填：

- 没有 `fwdstack stats` 子命令（运行中观测改由上述 HTTP 端点提供）；
  `metrics:` 端点没有认证/TLS/访问控制，默认仅回环，远程部署需自行加管理网
  或反向代理限制。
- 没有日志级别落地（`log_level` 仍只校验/归一化，不控制输出过滤），也没有
  磁盘满/背压降级策略。
- `internal/queue/tuncake` 与 `internal/tcpterm/gvisor` adapter 在本支线仍为
  stub；IPv6 不做 NAT66，NAT 端口块持久化/重启保留与 ALG 仍未实现。

## 10. P70 回填：端口映射配置热重载缺口状态（2026-12-21）

§8 结尾把“没有配置热重载入口；库级 `Apply` 支持 reconcile，但 CLI 只在启动时
调用一次”列为仍未回填。本节只追加现状，不改写 §1–§8 的历史结论。

已回填：

- CLI 现在消费 `SIGHUP`（Unix/Android；`platform.ReloadSignals()`，Windows 为空）
  重新加载 `-config` 同一文件：只允许 `port_map` 变化，其余配置节任何差异都拒绝
  并保留当前配置；新文件经 `config.Load` 严格解析/归一化/聚合校验后再经
  `portMapSpecsFromConfig` 校验形状，最后调用 `portmap.Manager.Apply` 做声明式
  reconcile（新增/删除/禁用/换 bind，同 bind 改 target/参数原地更新）。
- `hostpath.Table` 的本地 listener 注册随 `Manager.Status()` 中实际
  `Listening && direction == L` 的 bind 增删同步；远程/未监听条目不注册。成功
  时 stdout 追加 `fwdstack: configuration reloaded (port_map=N)`、trace 写
  `config.reload(path, port_map)`；失败时 stderr 打印 `fwdstack: config reload: ...`、
  trace 写 `config.reload.error(path, error)` 且进程/现有映射继续运行。启动时
  无启用 `L` 映射的进程不能运行中添加首个本地映射，明确报错要求重启；启用
  `R` 仍在无一 nexus `RemoteTransport` 时被拒绝。
- 新增 `cmd/fwdstack/p70_hot_reload_daemon_test.go`（校验/不可变字段/首映射
  边界/`hostpath` 同步/真实 `SIGHUP` 增删映射与 trace 断言）与
  `internal/platform/reload_signals_test.go`；无新增配置字段、flag、依赖或
  独立基准（`docs/benchmarks.md` §68）。

仍未回填：

- `portmap.Status`/`Stats` 仍未进入 `-stats-json` 或常驻 HTTP 指标端点；没有
  `fwdstack stats` 子命令。
- CLI `direction: R` 与 nexus `RemoteTransport`/ACL、`target` 的 `unix:`/nexus
  服务名与 UDP 映射仍未实现；配置热重载只覆盖 `port_map`，其他配置节与 `log_level`
  落地、磁盘满/背压降级仍需重启或后续轮次。
- `internal/queue/tuncake` 与 `internal/tcpterm/gvisor` adapter 仍为显式 stub；
  IPv6 不做 NAT66，NAT 端口块持久化与 ALG 仍未实现。

## 11. P71 回填：配置预检与 NAT 任意接口缺口状态（2026-12-21）

P69/P70 验收报告记录 1 项 P1（省略 NAT `iface` 静默绑定接口 0）以及若干 P2
预检漏报；本节只追加 P71 的回填现状，不改写 §1–§10 的历史结论。

已回填：

- P1：`internal/nat.AnyInterface = -1` 通配哨兵；`natConfigFromConfig` 把
  省略的 `snat[].iface`/`dnat[].iface` 映射为任意接口，具体接口规则优先于
  通配规则；显式接口名不存在时启动前报错。双接口真实 SNAT 转发/回包与映射
  单元测试固定该行为。
- 预检漏报（P70-02/P70-03/P70-04/P70-05 对应项）：`-check-config` 现在通过
  `preflightConfig` 复用 `portMapSpecsFromConfig` 与真实 `fifo`/`shaper`/
  `fair`/`prio` 工厂，拒绝启用 `R`、`tuncake`（本构建未注册）、非法队列
  `raw`（多错聚合）与 v4-mapped 等价重复 bind；`config.Validate` 拒绝 DNAT
  0 端口与未指定地址 `0.0.0.0`。`port_map[].idle_timeout`/入口文档历史表述/
  trace 降级提示等其余 P70 验收条目仍未在本轮回填。

仍未回填（延续 §6–§10 与 P69/P70 验收记录）：

- 没有 nexus `RemoteTransport` 适配器与 CLI `direction: R` 运行路径；启用
  `R` 现在在 `-check-config` 预检阶段即明确失败，运行时仍以 `stage=portmap`
  失败；禁用 `R` 不影响启动。
- `portmap` 的 `Status`/`Stats` 尚未进入 `-stats-json` 或常驻 HTTP 指标端点，
  也没有 `fwdstack stats` 子命令；`internal/queue/tuncake` 与
  `internal/tcpterm/gvisor` 仍为 stub。
- 没有常驻日志级别管线（`log_level` 仅校验/回显），也没有新的 `-L` relay
  独立基准；`port_map[].idle_timeout: 0` 仍为 portmap 固定默认 5 分钟而非
  继承 `tcp.idle_timeout`（仅文档与代码语义仍待统一）。

## 12. P72 回填：portmap 观测投影缺口状态（2026-12-21）

§8/P68 记录的“portmap 的 `Status`/`Stats` 尚未进入 `-stats-json`，也没有
HTTP 指标端点”在 P69 之后只补了通用端点；本节只追加 P72 现状，不改写

## 12. P74 回填：日志级别与 trace 降级可见性缺口状态（2026-12-21）

§6–§11 把“`log_level` 仅校验/回显、没有常驻日志级别管线”以及 P69-06
“trace 持久化降级对 CLI 操作者静默”列为仍未回填；本节只追加 P74 的现状，不改写
§1–§11 的历史结论。

已回填：

- `internal/stats` 新增 `PortmapSource`、`Collector.SetPortmap` 与
  `Snapshot.Portmap`/`PortmapMappings`；`stats.Report`（`-stats-json` 与
  `/debug/fwdstats` 同源）新增 `portmap` 聚合计数（accepts/dialed/active/
  bytes/errors/rejected）与按 `id` 排序的 `portmap_mappings` 状态数组
  （id/direction/proto/bind/target/enabled/listening/active/last_error；空时
  稳定输出 `[]`）。
- `internal/livestats` 在 `/metrics` 追加 portmap 聚合 counter/gauge 与逐映射
  `mapping_listening`/`mapping_active`/`mapping_info` 样本；标签按 Prometheus
  规则转义、映射按 `id` 升序、负 gauge 钳 0，`last_error` 只保留在 JSON。
- CLI `runDataplane` 在 `port_map` Apply 成功后把 manager 注册到共享
  collector；仅禁用条目时也保留 manager 展示非监听状态；停止阶段先关闭
  manager，退出时 `-stats-json` 保留映射且 `listening=false`，运行中端点
  反映实时监听状态。启动/停止行、trace 事件与逐包热路径不变。

仍未回填（截至 P72 支线）：

- 没有 nexus `RemoteTransport` 适配器与 CLI `direction: R` 运行路径，也没有
  远端映射认证/ACL；`proto` 仍只支持 `tcp`，`target` 仍只支持 `host:port`
  （不支持 UDP 映射或 `unix:`）。
- 没有 `fwdstack stats` 子命令、`log_level` 落地或磁盘满/背压降级策略；
  `metrics:` 端点仍无认证/TLS/ACL，默认仅回环。
- `internal/queue/tuncake` 与 `internal/tcpterm/gvisor` adapter 仍为 stub；
  IPv6 不做 NAT66，NAT 端口块持久化/重启保留与 ALG 仍未实现。
- 未新增 portmap 独立吞吐/延迟或大规模映射序列化基准；性能参考仍以既有
  native/forward/§63 与 §67 为准。

## 12. P73 回填：`fwdstack stats` 查询客户端缺口状态（2026-12-21）

§6–§11 反复把“没有 `fwdstack stats` 子命令、运行中观测只能靠 HTTP 端点”列为
未回填项。本节只追加现状，不改写 §1–§11 的历史结论。

已回填：

- 新增 `fwdstack stats` 子命令（`cmd/fwdstack/stats.go`）：`-url <base-url>`
  或 `-config <file>` 二选一；默认 GET `/debug/fwdstats`，`-prometheus` 改抓
  `/metrics`，`-timeout` 默认 5s；`-config` 复用 `config.Load` 并要求
  `metrics.enabled: true`，从 `metrics.listen` 推导回环可达地址；仅 HTTP 200
  逐字节输出响应体到 stdout，错误按用法（2）/配置或请求（1）区分且 stdout
  为空。新增 `cmd/fwdstack/p73_stats_command_test.go` 覆盖实时 JSON/Prometheus、
  二次增量、disabled/非法配置、503/连接拒绝/超时与参数/URL/帮助矩阵。
- 既有单命令 flag 模式、启动/停止行、`-stats-json`、数据面热路径、配置字段与
  依赖均未改变；查询不写 trace。

仍未回填：

- 常驻端点本身仍无认证/TLS/写操作；`fwdstack stats` 只是读取端点的客户端，
  不提供远程管理或配置下发。
- `port_map` 的 `Status`/`Stats` 进入 JSON/指标由并行线 P72 负责；本支线
  `internal/queue/tuncake`、`internal/tcpterm/gvisor` 仍为 stub，`log_level`
  落地与磁盘满/背压降级策略仍未实现。

## 13. P73 回填：`port_map[].target` Unix socket 目标缺口状态（2026-12-21）

§6/§8/§10 记载“`target` 只支持 `host:port`，不支持 `unix:`”；本节只追加现状，
不改写既有历史条目。

已回填：

- 新增共享 `internal/porttarget` 解析器（`unix:/absolute/path`，前缀大小写
  不敏感、绝对路径、无 NUL/控制字符、按字节 `<=107`）并保留/收紧
  `host:port` 校验；`config.Validate`、CLI `portMapSpecsFromConfig`（含
  `-check-config`、P70 `SIGHUP` 重载与启动 preflight）及
  `portmap.Manager` 的 `Spec` 归一化/`handle` 统一使用该解析器。
- `portmap` 的 `-L` 连接到 Unix 目标时使用 `DialContext(..., "unix", path)`，
  `bind` 仍为 native TCP 监听；fwdstack 只 dial，不创建/清理 socket 文件。
  新增 `internal/porttarget` 3 项、`internal/config/p73_port_target_test.go`
  2 项、`internal/portmap` `TestUnixTargetUsesUnixDialNetwork`（并更新目标
  校验测试）与 `cmd/fwdstack/p73_unix_target_daemon_test.go` 3 项（含真实
  TUN 脚本设备 → Unix socket 目标双向中继），受影响包 `-race` 通过。
- 无新增配置字段、flag、trace 事件、依赖或独立基准（`docs/benchmarks.md`
  §71）。

仍未回填：

- 抽象命名空间 Unix socket（`@name`）、UDP 映射与 nexus 内部服务名仍不支持；
  CLI `direction: R`/nexus `RemoteTransport` 与 ACL 仍被拒绝；`bind` 仍只支持
  `ip:port`。
- `port_map` 的 `Status`/`Stats` 进入 `-stats-json`/指标由并行线 P72 负责；
  `internal/queue/tuncake`、`internal/tcpterm/gvisor` 仍为 stub，`log_level`
  落地与磁盘满/背压降级策略仍未实现。
- `log_level` 已接入 CLI 诊断 logger：新增 stdlib-only `internal/logging`，
  按配置阈值过滤 stderr 诊断（`fwdstack: <level>: <message>`，换行转义），
  `debug` 输出控制面阶段记录、默认 `info` 正常生命周期 stderr 仍为空、`warn`/
  `error` 逐级抑制；stdout 生命周期行与致命错误格式/退出码不变。
- trace 持久化降级不再静默：启动探针失败与运行期每秒 `CheckStorage()` 失败均
  经 `OnStorageError` 输出一次 `fwdstack: warn: trace persistence degraded: ...`，
  启动行仅在降级时追加 `trace_degraded=true`；运行期降级后 `Tracer.Close()` 不
  再报存储错误，干净关机退出 0。`log_level: error` 可抑制 warn 告警但保留启动行
  标记与 `trace.degraded` 事件。

仍未回填（延续 §6–§11）：

- nexus `RemoteTransport` 适配器与 CLI `direction: R`；`portmap.Status`/`Stats`
  进入 `-stats-json` 或指标端点；`internal/queue/tuncake` 与
  `internal/tcpterm/gvisor` 仍为 stub。
- `log_level` 仍不可 SIGHUP 热重载；磁盘满/背压的通用降级策略（除 trace 降级
  外）与 `port_map[].idle_timeout: 0` 继承 `tcp.idle_timeout` 语义仍待后续轮次。

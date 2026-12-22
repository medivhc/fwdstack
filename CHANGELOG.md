# Changelog

All notable changes to fwdstack are recorded here. Versions follow semantic
versioning; dates are UTC.

## [Unreleased]

- P73 `port_map[].target` 支持 `unix:/absolute/path` 目标：新增共享解析包
  `internal/porttarget`（`Parse` 返回 dial network/address 并校验），
  `internal/config`、`internal/portmap` 与 `cmd/fwdstack/portMapSpecsFromConfig`
  统一复用。`unix:` 前缀大小写不敏感，解析前去除首尾空白；路径必须非空、以 `/`
  开头、不含 NUL 或控制字符且不超过 107 字节（Linux `sun_path` 含结尾 NUL 共
  108 字节），拒绝相对路径与抽象命名空间；`host:port` 仍被接受，端口校验保持
  1..65535、host 非空/无空白/≤253 字节并新增控制字符拒绝。配置加载、
  `-check-config` 与重载在打开设备前以 `port_map[i].target: ...` 聚合/返回
  形状错误；端口映射在每次 accept 后按目标选择 `net.Dialer.DialContext` 的
  `unix` network 与路径（保留既有 10s dial 超时、relay、空闲超时、max_conns
  与状态语义，Unix socket 可达性只在连接时检查，失败计 `Errors` 并写
  `LastError`）。fwdstack 不创建、不清理该 socket 文件（由目标服务负责）；
  方向 `R` 仍需 nexus `RemoteTransport`，nexus 服务名与 UDP
  映射仍未支持；不新增配置字段、flag、依赖、trace 事件或数据面逐包热路径
  变化，无新增独立基准（`docs/benchmarks.md` §71）。新增
  `internal/porttarget/porttarget_test.go`（3 项）、
  `internal/config/p73_port_target_test.go`（2 项）、
  `internal/portmap/portmap_test.go` 的 `TestUnixTargetUsesUnixDialNetwork` 与
  `cmd/fwdstack/p73_unix_target_daemon_test.go`（3 项，覆盖真实 Unix socket
  listener 经 `runDataplane` 的 TCP 握手/双向字节转发/校验和/干净停止与
  `-check-config`）；同步 CHANGELOG、README、docs/README §20、CONFIG §20、
  api-contract §23、DESIGN 附录 O、CONTRACT-MATRIX §26、FAQ §20、DEPLOYMENT
  §20、RELEASE §20、TRACE P73、PRODUCT-GAPS §13、benchmarks §71，文档只追加
  不重写既有编号。
- P73 新增 `fwdstack stats` 只读查询子命令：首个参数精确为 `stats` 时进入，
  支持 `-url <base-url>` 或 `-config <file>` 二选一（必须恰有一个，否则退出 2）、
  `-prometheus`（抓 `/metrics`，默认 `/debug/fwdstats`）与 `-timeout`（默认 5s，
  必须 > 0）。`-url` 接受 `http://`/`https://` 基地址，路径只允许空、`/` 或目标
  端点（允许尾斜杠），拒绝缺少 host/userinfo/query/fragment/不匹配路径（退出 2）；
  `-config` 复用既有 `config.Load` 严格解析/校验并要求 `metrics.enabled: true`，
  从 `metrics.listen` 推导查询地址（空 host/`0.0.0.0`→`127.0.0.1`、`::`→`::1`）。
  单次 `GET` 带 JSON 或 Prometheus `Accept` 与客户端超时；仅 HTTP 200 将响应体
  逐字节写到 stdout 并退出 0；配置加载/disabled/连接/超时/非 200/读失败退出 1
  且 stdout 为空，非 200 错误体最多读 512 字节并把换行折成空格。不写 trace、
  不改计数器/数据面/配置字段/依赖/既有启动停止行与 `-stats-json` 字段集合；新增
  `cmd/fwdstack/stats.go`、`cmd/fwdstack/p73_stats_command_test.go`（7 个测试
  函数，覆盖真实 `livestats` JSON/Prometheus、二次增量、配置推导、disabled/
  非法配置、503/拒绝连接/超时与用法矩阵），无新增独立基准
  （`docs/benchmarks.md` §70）；同步 CHANGELOG、README、docs/README §19、
  CONFIG §19、api-contract §22、DESIGN 附录 N、CONTRACT-MATRIX §25、FAQ §19、
  DEPLOYMENT §19、RELEASE §19、TRACE P73、PRODUCT-GAPS §12 与 benchmarks §70，
  文档只追加不重写既有编号；`port_map` 统计投影由 P72 并行线处理，
  `tuncake`/gVisor、`log_level` 与磁盘背压策略仍未回填。
- P74 `log_level` 诊断日志管线与 trace 降级可见性：新增 stdlib-only
  `internal/logging`（`Level`/`ParseLevel`/`Logger`，按 `log_level` 阈值过滤，
  输出单行 `fwdstack: <level>: <message>`，CR/LF 转义、nil/Discard 安全、并发
  写入串行化）；`runDataplane` 在创建 Tracer 前构造 logger，`debug` 输出启动
  摘要/路由/队列/接口/portmap/metrics/信号/停止等控制面记录，默认 `info` 正常
  生命周期 stderr 保持为空，`warn`/`error` 逐级过滤，stdout 启动/停止/重载行与
  既有致命错误格式/退出码不变。trace 持久化降级接入 `OnStorageError`：启动
  探针失败或运行期每秒 `CheckStorage()` 写失败时输出一次
  `fwdstack: warn: trace persistence degraded: ...`，启动行仅在降级时追加
  `trace_degraded=true`（健康/`trace_path: "-"` 保持字节不变），`log_level:
  error` 可抑制告警但保留标记与 `trace.degraded` 事件；运行期降级后
  `Tracer.Close()` 跳过第二次 tracekit Close 并返回 nil，干净关机退出 0。
  metrics Serve 意外错误与引擎异常返回追加 logger error/warn 诊断。新增
  `internal/logging/logging_test.go`、`internal/contracts/p74_logging_contract_test.go`、
  `cmd/fwdstack/p74_logging_test.go`，更新 `cmd/fwdstack/runtime_contract_test.go`
  降级契约与 `internal/trace/tracekit_test.go` 运行期降级 Close 断言；未新增
  配置字段/CLI flag/第三方依赖或独立基准（`docs/benchmarks.md` §70）。同步
  CHANGELOG、README P74、docs/README §19、CONFIG §19、api-contract §22、DESIGN
  附录 N、CONTRACT-MATRIX §25、FAQ §19、DEPLOYMENT §19、RELEASE §19、TRACE P74、
  PRODUCT-GAPS §12 与 benchmarks §70；docs 仅追加不重写既有编号。

- P69 常驻运行时观测端点与 `metrics:` 配置：新增 `internal/livestats` 包，
  `NewHandler(Source)` 只读提供 `GET /debug/fwdstats`（`application/json`，与
  `-stats-json` 复用同一 `stats.Report` 投影，每次请求取新快照，单行紧凑 JSON
  + `\n`）与 `GET /metrics`（`text/plain; version=0.0.4; charset=utf-8`，
  固定 family 顺序、数字 id 升序、队列 reason 字典序与标签转义，覆盖全局/
  接口/队列/conntrack/NAT/tcpterm 计数器与 gauges，uptime/延迟单位秒，负 gauge
  钳 0）；`HEAD` 返回相同头与 `Content-Length` 但无 body，非 GET/HEAD 返回 405
  + `Allow: GET, HEAD`，未知路径 404，`nil` source 503；两个端点均带
  `Cache-Control: no-store`/`X-Content-Type-Options: nosniff`。`internal/config`
  新增顶层 `metrics.enabled`（默认 `false`）/`metrics.listen`（默认
  `127.0.0.1:9100`，去首尾空白、空串落默认，按 `host:port` 校验端口
  1..65535、host 无空白/≤253 字节/禁 NUL，错误聚合为 `ValidationError` 前缀
  `metrics.listen:`）。CLI `runDataplane` 在启用时于安装路由/打开设备前绑定
  监听并启动 HTTP server：绑定失败以退出码 1、`stage=metrics` 失败且不调用
  `OpenDevice`；成功时启动行在 `trace=` 与 `forwarding=` 之间追加
  `metrics=<实际地址>`（禁用时保持既有输出不变），trace 记 `metrics.start`
  （`addr`/`endpoints`）与 `metrics.stop`（`addr`），仅意外 Serve 错误记
  `metrics.serve.error`；停止时先关闭监听再按既有顺序清理。新增
  `daemonOptions.ListenMetrics`/`OnMetricsAddr` 测试注入点。新增测试
  `internal/config/metrics_test.go`、`internal/livestats/livestats_test.go`、
  `internal/contracts/p69_livestats_contract_test.go`、
  `cmd/fwdstack/metrics_endpoint_test.go` 与 3 项基准
  （`internal/livestats/bench_test.go`，`docs/benchmarks.md` §67）；同步
  CHANGELOG、README、docs/README §16、CONFIG §16、api-contract §19（H01–H05）、
  DESIGN 附录 K、CONTRACT-MATRIX §22、FAQ §16、DEPLOYMENT §16、RELEASE §16、
  TRACE P69、PRODUCT-GAPS §9、benchmarks §67 与 examples。未新增依赖，docs 仅
  追加不重写既有编号；`tuncake`/gVisor、`log_level` 与磁盘背压策略
  仍未回填，未新增 `fwdstack stats` 子命令。

- P70 `port_map` SIGHUP 热重载：CLI 生产启动把 `-config` 路径传入
  `daemonOptions.ConfigPath`，Unix/Android 额外监听 `SIGHUP`（`platform.ReloadSignals()`；
  Windows 为空），收到后重新 `config.Load` 同一文件并要求除 `port_map` 外配置节
  保持不变；新 `port_map` 经既有 `portMapSpecsFromConfig` 校验后用
  `portmap.Manager.Apply` 声明式 reconcile（新增/删除/禁用/换 bind，同 bind 改
  target/参数原地更新不重建 listener），并同步 `hostpath.Table` 中实际监听的
  本地 bind。成功 stdout 追加 `fwdstack: configuration reloaded (port_map=N)`、
  trace 写 `config.reload(path, port_map=N)`；失败 stderr 输出
  `fwdstack: config reload: ...`、trace 写 `config.reload.error(path, error)`，
  进程与现有映射继续运行。启动时无启用 `L` 映射不能运行中添加首个本地映射
  （明确要求重启），启用 `R` 仍因缺少 nexus `RemoteTransport` 被拒绝。新增
  `cmd/fwdstack/p70_hot_reload_daemon_test.go`（不可变字段/畸形 YAML/首映射
  边界/启用 R/仅禁用条目、hostpath 同步、真实 SIGHUP 增删映射与 trace）与
  `internal/platform/reload_signals_test.go`；无新增配置字段/flag/依赖/独立
  基准（`docs/benchmarks.md` §68）。同步 CHANGELOG、README、docs/README §17、
  CONFIG §17、api-contract §20、DESIGN 附录 L、CONTRACT-MATRIX §23、FAQ §17、
  DEPLOYMENT §17、RELEASE §17、TRACE P70、PRODUCT-GAPS §10；docs 仅追加不重写
  既有编号。

- P71 NAT 任意接口通配与 CLI 运行前预检：修复省略 `nat.snat[]/dnat[]`
  `iface` 被静默绑定到接口索引 0 的 P1。`internal/nat` 新增
  `AnyInterface = -1`，`ApplySNAT`/`ApplyDNAT` 对通配规则匹配任意接口，具体
  接口规则优先（组内按声明顺序，hairpin 语义不变）；`natConfigFromConfig`
  将省略 `iface` 映射为通配、显式未知接口返回字段路径错误。
  `config.Validate` 拒绝 DNAT `dest`/`to` 端口 0、DNAT `dest`/`to` 与显式
  SNAT `to` 为 `0.0.0.0`，并在 `Unmap` 后比较 `port_map[].bind` 重复
  （v4-mapped 等价地址预检即报错）。`cmd/fwdstack -check-config` 新增
  `preflightConfig`：不打开设备/不修改配置，复用 `portMapSpecsFromConfig`
  与真实 `fifo`/`shaper`/`fair`/`prio` 工厂校验队列 `raw`/`ifaces[].queue`
  回退并聚合多错，拒绝本构建不可用的启用 `direction: R`（无 nexus
  `RemoteTransport`）与 `tuncake`（`unknown kind`）；库级 `config.Validate`
  仍保留 `R`/`tuncake` 给嵌入方注入能力，默认启动路径的阶段/trace 边界与
  `-stats-json` 不变。新增 `internal/nat/wildcard_test.go`、
  `internal/config/p71_validate_test.go` 与
  `cmd/fwdstack/p71_preflight_test.go`（含双接口真实 SNAT 转发/回包与
  `-check-config` 预检矩阵），同步契约测试 `natConfigFromConfig` 助手；
  未新增依赖或独立基准（`docs/benchmarks.md` §69）。同步 CONFIG §18、
  api-contract §21、DESIGN 附录 M、CONTRACT-MATRIX §24、FAQ §18、
  DEPLOYMENT §18、RELEASE §18、TRACE P71、PRODUCT-GAPS §11、docs/README §18
  与 README P71。
- P72 portmap 运行时观测投影：`internal/stats` 新增 `PortmapSource`
  (`Stats()`/`Status()`)、`Collector.SetPortmap` 与 `Snapshot.Portmap`/
  `PortmapMappings`；`stats.Report` 新增 `portmap`（`accepts`/`dialed`/
  `active`/`bytes`/`errors`/`rejected`）与 `portmap_mappings`（按 `id` 排序的
  `id`/`direction`/`proto`/`bind`/`target`/`enabled`/`listening`/`active`/
  `last_error` 数组，空时稳定输出 `[]`，既有顶层键与字段不变）。原
  `internal/portmap.Manager` 的聚合计数与逐映射状态第一次进入 `-stats-json`
  与 `/debug/fwdstats`。`internal/livestats` 在 `/metrics` 的 tcpterm family
  之后追加 6 个 portmap 聚合 counter/gauge
  （`fwdstack_portmap_{accepts,dialed,bytes,errors,rejected}_total`、
  `fwdstack_portmap_active`）以及逐映射
  `fwdstack_portmap_mapping_{listening,active,info}`（标签
  `id/direction/proto/bind` 或加 `target/enabled`，按 id 升序、标签转义、
  负 gauge 钳 0；`last_error` 仅保留在 JSON）。CLI `runDataplane` 在
  `port_map` 成功 `Apply` 后把 manager 注册到同一个 `stats.Collector`，
  并保留仅有禁用条目时的 manager 以投影非监听状态；启用本地映射时运行中
  端点显示 `listening=true/1`，停止阶段先关闭 manager，退出时 `-stats-json`
  保留映射并把 `listening` 置 `false`；启动/停止行与既有 trace 事件不变。
  新增 `internal/stats/p72_portmap_test.go`、
  `internal/livestats/p72_portmap_test.go`、
  `internal/contracts/p72_portmap_stats_contract_test.go` 与
  `cmd/fwdstack/p72_portmap_stats_test.go`；未新增依赖或独立基准
  （`docs/benchmarks.md` §70，P69 §67 序列化基线仍可复跑）。同步
  `docs/CONFIG.md` §19、`docs/api-contract.md` §22、`docs/DESIGN.md` 附录 N、
  `docs/CONTRACT-MATRIX.md` §25、`docs/FAQ.md` §19、`docs/DEPLOYMENT.md` §19、
  `docs/RELEASE.md` §19、`docs/TRACE.md` P72、`docs/PRODUCT-GAPS.md` §12、
  `docs/README.md` §19 与 README P72。
- P68 端口映射 `-L/-R` 落地并接入 CLI `-L`：`internal/portmap` 实现真实
  `Manager`（`Apply` 声明式 reconcile、归一化/重复校验、同 bind 原地更新、
  先建新后关旧、`Publish` 最多尝试 3 次/失败回滚与 `LastError`、`Status` 排序、
  `Stats` 计数、幂等 `Close` 与 deadline 排空/强制关闭计错误），`NewManager`
  以可选变参保留旧四参调用兼容；`-L` 经 `tcpterm.Stack.Listen`，`-R` 经
  可选 `RemoteTransport`。连接路径实现 `MaxConns` 拒绝、10s dial 超时、默认
  5m 空闲超时、32 KiB 池化双向 relay 与 `CloseWrite`/`CloseRead` 半关闭传播。
  CLI 在打开设备前用 `portMapSpecsFromConfig` 校验形状；启用 `R` 因无 nexus
  `RemoteTransport` 以 `stage=portmap` 失败，禁用 `R` 可启动；启用 `L` 时按
  `tcp.*` 构造 native TCP 栈与共享 `hostpath.Table`，注入
  `forward.Dependencies.HostPath/TCPTerm`，native sink 指向 `engine.Send`，
  listener 注册 hostpath，停止按设备→portmap→engine→tcpstack→conntrack 清理；
  `-stats-json` 的 `tcpterm` 段反映真实栈计数。新增
  `internal/portmap/portmap_test.go`（11 项）与
  `cmd/fwdstack/p68_portmap_daemon_test.go`（6 项，含真实本地 TCP target 经
  `-L` 双向转发），并更新
  `TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs` 的 portmap 断言
  为真实行为（gVisor 仍为 stub）；未新增独立基准（`docs/benchmarks.md` §65）。
  同步 CHANGELOG、README、docs/README、CONFIG §15、api-contract §18、DESIGN
  附录 J、CONTRACT-MATRIX §20、FAQ §15、DEPLOYMENT §15、RELEASE §15、TRACE
  P68、PRODUCT-GAPS §8 与 examples 注释。未新增依赖，docs 仅追加不重写既有
  编号；CLI `-R`/tuncake/gVisor 仍缺，IPv6 NAT66 不变。

- P67 conntrack 与 NAT44 落地并接入 forward/CLI：`internal/conntrack` 实现
  分片双向 key 表（`Lookup` 单分片读锁、热路径原子计数/`Update` 不持表锁）、
  TCP 状态机（SYN_SENT/SYN_RECV/ESTABLISHED/FIN_WAIT/CLOSE_WAIT/LAST_ACK/
  TIME_WAIT/CLOSE、loose/liberal、`StatusAssured`、`EstablishedTimeout`）、
  按协议/状态超时 `GC`、容量满淘汰最旧表项、`OnDelete` 仅在释放表锁后回调且
  每条 entry 最多一次、`Close` 幂等与 `ErrClosed`/`ErrExists`/`ErrLimit`。
  `internal/nat` 实现 NAT44：SNAT 规则按出接口+源前缀匹配、`To` 留空回退
  接口 IPv4 地址、endpoint-dependent/independent 映射复用、首选端口后确定
  哈希探测、端口耗尽 `ErrExhausted`/`PortExhausted`/`SNATFailures`、DNAT
  含 `Hairpin`、幂等 `Release`（可挂 `conntrack.Config.OnDelete`）、TCP/UDP/
  ICMP 校验和重算且保留 IPv4 UDP 零校验和、ICMPv4 echo identifier 重映射
  与多主机区分。`forward.Engine` 新增 `Dependencies.Conntrack`/`NAT` 接线：
  已有流按方向 `Update`（非法 `ct_invalid`）并 `RewriteForward`/`RewriteReply`
  （耗尽 `nat_exhausted`），新流先校验状态机再 `ApplyDNAT` → 路由 → `ApplySNAT`
  → `RewriteForward` → `Create`，TTL/无路由/失败路径不建表不占端口；`Run`
  按 `conntrack.gc_interval` 与注入时钟跑 GC。CLI 总是构造 conntrack、仅
  `nat.enabled` 时构造 NAT 并设置 `OnDelete = nat.Release`，非法 NAT 配置在
  打开设备前 `stage=nat` 退出 1，停止时 `ct.Close()`；`-stats-json` 的
  `conntrack`/`nat` 段反映真实计数。契约测试
  `TestContractConfigConntrackNATBoundary` 改为断言真实表/NAT 行为。新增
  `internal/conntrack/conntrack_test.go`、`internal/nat/nat_test.go`、
  `internal/forward/p67_nat_test.go`、`cmd/fwdstack/p67_nat_daemon_test.go`
  与 8 项基准（`docs/benchmarks.md` §63）；同步 CHANGELOG、README、
  docs/README、CONFIG §14、api-contract §17、DESIGN 附录 I、CONTRACT-MATRIX
  §18、FAQ §14、DEPLOYMENT §14、RELEASE §14、TRACE P67、PRODUCT-GAPS §7。
  未新增依赖，docs 仅追加不重写既有编号；`port_map`/`tuncake`/gVisor 仍为
  stub，IPv6 不做 NAT66。

- P66 出口批量路径、写失败归因与运行时统计快照：`forward.Engine` 的出口
  owner 此前无条件逐包 `Queue.Dequeue` + `Device.Write`，`queue.BatchDequeuer`
  与 `tunio.Device.BatchSize()` 均未被使用，`Run` 内设备写失败或短写被 `_ =`
  丢弃且无任何计数（同步 `Send` 还误记 `queue_full`）；CLI `runDataplane` 也
  从不构造 `stats.Collector`，`Engine.Snapshot()` 恒为零。现在出口 owner 在
  队列实现 `BatchDequeuer` 且 `BatchSize()>1` 时用 `DequeueBatch` 取整批并由
  一次 `Write` 写出（`[][]byte` 视图复用引擎 scratch，上限
  `maxEgressBatch=32`），`collectEgress` 把 `egressCh` 中已排队包非阻塞合并，
  `BatchSize()==1` 的后端仍逐包写；新增 `forward.DropWriteError`
  （`write_error`），只对设备未接受的包计数，同步 `Send` 同步改用该原因。
  `internal/stats` 新增 `Report`/`Snapshot.Report()`/`Snapshot.JSON()` 稳定
  JSON 投影（十进制字符串接口键、浮点毫秒延迟、丢弃原因对象、不含
  `conntrack.PerProto`）；CLI 新增 `-stats-json`（与 `-check-config`/
  `-print-config` 互斥，组合时退出 2），在 `dataplane.stop` 前输出一行快照，
  并通过 `daemonOptions.OnStats` 暴露同一 collector。新增
  `internal/stats/report_test.go`、`internal/forward/p66_egress_batch_test.go`、
  `internal/contracts/p66_egress_contract_test.go`、
  `cmd/fwdstack/stats_json_contract_test.go` 与 2 项出口批量基准
  （`docs/benchmarks.md` §62）；同步 CHANGELOG、README、docs/README、
  CONFIG §13、api-contract §16、DESIGN 附录 H、CONTRACT-MATRIX §17、FAQ §13、
  DEPLOYMENT §13、RELEASE §13、TRACE P66。未新增依赖，docs 仅追加不重写
  既有编号。

- P65 fair/prio AQM 早丢弃的 IPv6 契约与基准：沿 P60/P64 继续，把
  `fair`/`prio` 的共享 `drop_threshold`（fair 另含 `flow_drop_threshold`）从
  IPv4 扩到 IPv6 的可执行契约，并固定 AQM 与阈值 ECN 同时开启时的组合语义。
  新增 `internal/contracts/p65_aqm_ipv6_contract_test.go`（fair 双阈值与 prio
  严格优先级经 `config.Parse` → `queue.Registry` → `forward.Engine.Run` +
  `clock.VirtualClock` + `stats.Collector` 的 IPv6 早丢弃、DRR/严格优先级
  排空与三层快照一致）、`internal/contracts/p65_aqm_ecn_interplay_ipv6_contract_test.go`
  （`drop_threshold` 与 `ecn_threshold`/`flow_ecn_threshold` 同开：被拒包不
  标记不计 `ECNMarks`、放行包按剩余计数标记）、
  `internal/forward/p65_sendudp_aqm_test.go`（本地生成 `SendUDP` 在 fair/prio
  IPv6 上返回 `ErrAQMDropped` 而非 `ErrEgressFull`，队列/collector/engine
  丢弃各 1、tun1 零写、trace 恰一条 `forward.drop(reason=aqm, bytes=51)`）与
  `cmd/fwdstack/p65_aqm_ipv6_contract_test.go`（CLI `runDataplane` 真实
  token 重填下的 fair/prio IPv6 早丢弃、DRR/严格优先级写出顺序、
  `queue.attach` 与 2 条 `forward.drop`、SIGTERM 干净退出）。新增 2 项
  `internal/forward` 包级 IPv6 基准 `BenchmarkForwardFairAQMDropRejectIPv6` /
  `BenchmarkForwardPrioAQMDropRejectIPv6`（1 轮 × 5 样本，中位 891.2 /
  958.2 ns/op，176 B/op、4 allocs/op）。同步 CONTRACT-MATRIX（追加 §21 P65
  续记）与 benchmarks（§66）。未改生产代码、未新增依赖，docs 仅追加不重写
  既有编号。并并入原 `p65-par-contract` 的 fair per-flow AQM 基准、CLI/跨包无标记 DSCP/ECN
  保留契约（4 项契约测试 + 1 项包级基准）。（本节原记 CONTRACT-MATRIX §15 / benchmarks §61；rebase 到
  `origin/main@928e1bf` 后 main 已含 P63 §15/§16、P66 §17、P67 §18/§19 与
  benchmarks §61/§62/§63/§64，顺延为 §20/§65；再 rebase 到
  `origin/main@8731f96` 后 main 已含 P68 §20 与 benchmarks §65，顺延为
  §21/§66。）

- P61 FIFO 阈值 ECN/AQM：`internal/queue/fifo` 的 `fifo` 队列支持可选 raw
  `ecn_threshold` 与 `drop_threshold`（整数 `0..limit`、默认 0 关闭），并将
  ECN 改写逻辑提取为共享 `queue.MarkECN`（`shaper` 的 `markECN` 委托同一
  实现）；未知/重复/空 raw 键与非法阈值在构造时返回
  `queue.ErrInvalidConfig`。`FIFO.Dequeue` 在成功出队时按当前排队包数（含
  将出队包）`>= ecn_threshold` 标记 ECT(0)/ECT(1)→CE 并更新 `Meta.ECN`、
  IPv4 校验和或 IPv6 traffic class ECN 位，Not-ECT/已 CE/畸形包不改写，
  实际转换计入 `ECNMarks`；`FIFO.Enqueue` 在关闭/空包/满队列硬检查之后按
  `>= drop_threshold` 早丢弃并返回 `ResultAQMDropped`/`aqm_drop`，阈值等于
  `limit` 仍走 `queue_full`/`ResultDropped`；`Close` 排空不经过出队标记
  路径。默认阈值 0 保持 FIFO 既有立即转发行为；`forward` 复用既有
  `DropAQM`/`ErrAQMDropped` 映射与 `forward.drop(reason="aqm")` 记账，CLI
  打开设备前校验非法参数并在合法挂载时接受两个阈值。新增
  `internal/queue/fifo/threshold_test.go`、`internal/forward/fifo_threshold_test.go`、
  `internal/contracts/p61_fifo_threshold_contract_test.go` 与
  `cmd/fwdstack/fifo_ecn_contract_test.go`，扩充
  `cmd/fwdstack/queue_wiring_test.go` 合法 FIFO raw 与非法值启动边界；同步
  CHANGELOG、README、docs/README、CONFIG/DESIGN/CONTRACT-MATRIX（追加 §9
  P61 续记）/FAQ/DEPLOYMENT/RELEASE/TRACE/api-contract/benchmarks（§55
  无新增基准）、examples/fwdstack.yaml 注释示例。未新增依赖，docs 仅追加
  不重写既有编号。

- P63 整形队列 AQM 采样：`internal/queue` 新增共享确定性采样器
  `DropSampler`（`DefaultDropInterval=1`、`MaxDropInterval=65535`、
  `NewDropSampler`/`Interval`/`Candidates`/`Drop`，无随机源，`<1` 钳到 1），
  `fifo` 的 `drop_interval` 改为委托同一实现且默认行为与 P62 一致。`shaper`
  与 `prio` 新增可选 raw `drop_interval`，`fair` 新增 `drop_interval` 与
  per-flow `flow_drop_interval`（均 `1..65535`、默认 1），阈值命中后按候选
  计数丢弃（`ResultAQMDropped`/`aqm_drop`）或放行，放行包仍可按
  `ecn_threshold` 出队标 CE；硬检查（`queue_full`/`exceeds_burst`/
  `flow_full`/`flow_table_full`）仍先于采样，采样不改变 FIFO/DRR/严格优先级
  调度、令牌桶、`NextDeadline` 与 `Close` 排空回收。新增
  `internal/queue/sampler.go` 与其单元测试、
  `internal/queue/shaper/drop_interval*_test.go`、
  `internal/contracts/p63_drop_interval_contract_test.go`、
  `cmd/fwdstack/drop_interval_contract_test.go` 与 4 项
  `Benchmark(Shaper|Fair|FairFlow|Prio)SampledAQMDropInterval`；同步
  CONFIG §12、DESIGN 附录 G、FAQ §12、DEPLOYMENT §12、RELEASE §12、TRACE
  P63、api-contract §15、CONTRACT-MATRIX §15、benchmarks §61、README/
  docs/README 与 examples/fwdstack.yaml 注释示例。未新增依赖，docs 仅追加。
  （本节原记 CONTRACT-MATRIX §13 / benchmarks §59；rebase 到
  `origin/main@8ad52a0` 后已含 P63 §13 与 P64 §14/§59/§60，故顺延为 §15/§61。）

- P62 FIFO AQM `drop_interval`：沿 P61 FIFO 阈值 AQM 继续，`internal/queue/fifo`
  新增可选 raw `drop_interval`（整数 `1..65535`，默认 1）。当 `drop_threshold`
  命中时按 AQM 候选计数做确定性采样：第 1、1+N、1+2N... 个候选返回
  `ResultAQMDropped`/`aqm_drop`，其余候选照常入队并可在 `Dequeue` 按
  `ecn_threshold` 标记 ECT→CE；`drop_interval=1` 保持 P61 硬丢弃行为不变。
  硬上限 `queue_full` 仍优先于 AQM 候选判断；仅 `drop_threshold` 命中时递增
  候选计数。新增 `internal/queue/fifo/threshold_test.go` 中的校验/行为/默认兼容
  测试与 `BenchmarkFIFOAQMDropInterval`；同步 CONFIG/CONTRACT-MATRIX（§11）/
  benchmarks（§57）/README/docs README。未改 queue/forward/CLI 接口语义。

- P60 shaper/fair/prio AQM 早丢弃阈值：`internal/queue` 新增
  `ResultAQMDropped`，`shaper`/`prio` 新增可选 raw `drop_threshold`，`fair`
  新增共享 `drop_threshold` 与既有 flow 的 `flow_drop_threshold`，均为整数
  `0..limit`、默认 0 关闭。`Enqueue` 在关闭/空包/`queue_full`/`exceeds_burst`
  硬检查之后，若当前排队包数 `>=` 阈值则消费并归还新包、记 `aqm_drop` 原因并
  返回 `ResultAQMDropped`；阈值等于 `limit` 与硬上限仍保留原
  `ResultDropped`/既有原因及 accepted 统计，`fair` 共享阈值先于 flow 创建、
  per-flow 阈值仅对既有 flow 且在 `flow_limit` 之后生效，`prio` 对高低优先级
  同样执行，`shaper` 被 AQM 丢弃包不进入 ECN 标记，FIFO/DRR/严格优先级/
  `NextDeadline`/`Close` 排空回收不变。`forward` 新增 `ErrAQMDropped` 与统一
  `recordQueueDrop`，将 `ResultAQMDropped` 映射为既有 `DropAQM`（trace
  `forward.drop` 的 `reason="aqm"`），`Ingest` 返回 `VerdictDrop`、直连
  `emitEgress`/`Send`/`SendUDP` 返回 `ErrAQMDropped`（硬丢弃仍
  `ErrEgressFull`），`Run` egress owner 的入队拒绝与关闭排空拒绝也记录一次
  forward 全局/接口 drop，队列 `Drops`/`Reason["aqm_drop"]` 与 forward 各计
  一次不双计；CLI 打开设备前校验非法阈值并以 `stage=queue` 退出 1。新增
  `internal/queue/shaper/aqm_test.go`（校验/早丢弃/硬上限/ECN 交互/fair
  双阈值/prio 严格优先级）、`internal/forward/aqm_test.go`（直连
  `Ingest`/`Send` 与虚拟时钟 `Run`/deadline/trace）、
  `internal/contracts/p60_aqm_contract_test.go`（三类队列配置→注册表→
  `forward.Engine.Run`→stats）与 `cmd/fwdstack/aqm_contract_test.go`（三类
  CLI 真实 timer 数据面/trace），并扩充 `cmd/fwdstack/queue_wiring_test.go`
  合法挂载与非法 raw（负数/非整数/超 limit）用例；同步 CHANGELOG、README、
  docs/README、CONFIG/ DESIGN/ CONTRACT-MATRIX（追加 §8 P60 续记）/FAQ/
  DEPLOYMENT/RELEASE/TRACE/api-contract/benchmarks（§54 无新增基准）、
  examples/fwdstack.yaml 注释示例。未新增依赖，docs 仅追加不重写既有编号。

- P58 fair 阈值 ECN 标记：`internal/queue/shaper` 的 flow-fair DRR 出口队列
  `fair` 新增可选 raw 参数 `ecn_threshold`（共享总排队包数阈值）与
  `flow_ecn_threshold`（DRR 选中 flow 排队包数阈值），均为整数 0..`limit`，
  默认 0 关闭。`Fair.Dequeue` 在共享令牌足够后、弹出选中 flow 队头前判断
  总包数或选中 flow 包数是否达阈值（计数含将出队包），命中时通过共享
  `markECN`（原 `markPrioECN`）将 ECT(0)=2/ECT(1)=1 改为 CE=3：IPv4 更新
  TOS 低 2 位、`Meta.ECN` 并重算首部校验和，IPv6 更新 traffic class ECN 位
  与 `Meta.ECN`，DSCP 保持；Not-ECT/已 CE/畸形包不改写，仅实际转换计入
  `Fair.Stats().ECNMarks` 与转发队列快照；令牌不足返回 nil、默认阈值 0 时
  不标记不计数，DRR 顺序、共享桶、`NextDeadline`、丢弃原因与 `Close`
  排空回收不变，`fair` 仍不做 AQM 丢弃。补充 `fair` 校验/标记/阻塞/畸形包
  单元测试、`forward` 真实转发集成测试、CLI 合法与非法阈值（打开设备前
  失败）测试及配置→注册表 raw 透传契约测试；同步 README、CHANGELOG、
  examples/fwdstack.yaml 示例与 CONFIG/DESIGN/CONTRACT-MATRIX（新增 §3.33）
  /FAQ/TRACE/DEPLOYMENT/RELEASE/api-contract/xplat-smoke/文档索引。

- P57 prio 跨包/CLI 契约补齐、4 项包级基准与编号修复：新增
  `internal/contracts/p57_prio_contract_test.go`，固定 `config.Parse` prio
  （`rate=800`/`burst=35b`/`bands=2`/`dscp=46=0`/`default_band=1`，limit=4）→
  `shaper.RegisterPrio` 注册表 → `forward.Engine.Run` + `clock.VirtualClock` +
  `stats.Collector`：首包 DSCP 46 立即写出，36 B 包记 `exceeds_burst`，随后
  低/高/低/高四包占满 limit 后再入队记 `queue_full`，Run 后按严格优先级在
  270 ms 与连续 310 ms 精确 deadline 依次写出 H02/H03/L01/L02（各 deadline
  前 1 ns 不写），TTL/DSCP/ECN/IPv4/UDP 校验和/payload 保持，取消 + `Close`
  排空阻塞包并保证池零泄漏；新增 `cmd/fwdstack/prio_contract_test.go`，固定 CLI
  `runDataplane` 挂载 prio（trace `queue.attach(kind=prio,limit=8)`、`queues=1`）
  及真实 800 bits/s/35 B 桶下低/高/高入队输出高/高/低（非 FIFO），首延迟包
  至少等待 180 ms，SIGTERM 退出 0、stderr 空且设备关闭。新增
  `internal/queue/shaper/prio_bench_test.go` 的
  `BenchmarkPrioEnqueueDequeue`、`BenchmarkPrioStrictPriority`、
  `BenchmarkPrioBlockedDequeue` 与 `BenchmarkPrioNextDeadline`，3×5 合并中位数
  分别为 165.3 ns/op（112 B/op、3 allocs/op）、718.6 ns/op（464 B/op、
  12 allocs/op）、4.939 ns/op（0/0）与 7.436 ns/op（0/0），记录在
  `docs/benchmarks.md` §49（相关报告与入口顺延为 §50）。从 `ff48d67` 恢复
  被 P56-par 合并覆盖的 P56 `prio` 历史小节为 `docs/CONTRACT-MATRIX.md`
  §3.31，新增本轮 §3.32，同步顶部历史、§1 prio 契约/CLI 行、§4 未覆盖边界、
  README、docs/README、CONFIG、DEPLOYMENT 与本节引用。仅改测试、基准与文档，
  不改生产代码。

- P56 fair 跨包/CLI 契约补齐、4 项包级基准与编号修复：新增
  `internal/contracts/p56_fair_contract_test.go`，固定 `config.Parse` fair
  （`rate=800`/`burst=35b`/`flows=2`/`quantum=31`/`flow_limit=2`，limit=6）→
  `shaper.RegisterFair` 注册表 → `forward.Engine.Run` + `clock.VirtualClock` +
  `stats.Collector`：首包立即写出，FlowHash A/B 各 2 包留队，A04/C01/36 B 包
  分别记 `flow_full`/`flow_table_full`/`exceeds_burst`，Run 后按 DRR 在 270 ms
  与连续 310 ms 精确 deadline 依次写出 B1/A2/B2/A3（各 deadline 前 1 ns 不写），
  TTL/校验和/payload 保持，取消 + `Close` 排空阻塞包并保证池零泄漏；新增
  `cmd/fwdstack/fair_contract_test.go`，固定 CLI `runDataplane` 挂载 fair
  （trace `queue.attach(kind=fair,limit=8)`、`queues=1`）及真实 800 bits/s/35 B
  桶下 A/A/B 入队输出 A2/B1/A3（非 FIFO），首延迟包至少等待 180 ms，SIGTERM
  退出 0、stderr 空且设备关闭。新增 `internal/queue/shaper/fair_bench_test.go` 的
  `BenchmarkFairEnqueueDequeue`、`BenchmarkFairDRRRoundRobin`、
  `BenchmarkFairBlockedDequeue` 与 `BenchmarkFairNextDeadline`，3×5 合并中位数
  分别为 257.6 ns/op（192 B/op、4 allocs/op）、944.4 ns/op（624 B/op、
  14 allocs/op）、5.174 ns/op（0/0）与 7.537 ns/op（0/0），记录在
  `docs/benchmarks.md` §48（相关报告与入口顺延为 §50）。从 `2446d56` 恢复
  被 P55-par 合并覆盖的 P55 `fair` 历史小节为 `docs/CONTRACT-MATRIX.md`
  §3.29，新增本轮 §3.30，同步顶部历史、§1 fair 契约/CLI 行、§4 未覆盖边界、
  README、docs/README、CONFIG、DEPLOYMENT 与本节引用并修正旧 §48/§3.26 指向。
  仅改测试、基准与文档，不改生产代码。

- P55 shaper 跨包契约、CLI 整形数据面与包级基准：新增
  `internal/contracts/p55_shaper_contract_test.go`，固定 `config.Parse`
  shaper 配置 → 注册表 → `forward.Engine.Run` + `clock.VirtualClock` +
  `stats.Collector` 边界：首包同步立即写出，第二包由出口 owner 按
  `NextDeadline` 布防虚拟定时器并在精确 270 ms 放行（269,999,999 ns 不写、
  270,000,000 ns 写出），36 B 超桶包记 `exceeds_burst`，取消 + `Close` 排空
  阻塞包并保持池零泄漏；新增 `cmd/fwdstack/shaper_contract_test.go`，固定
  CLI `runDataplane` 真实 800 bits/s/35 B 桶下第二包至少延迟 180 ms 才经
  tun1 写出、trace 记录 `queue.attach(iface=tun1,ifindex=1,kind=shaper,limit=8)`、
  两包 TTL/校验和/payload 正确且优雅关闭。新增
  `internal/queue/shaper/shaper_bench_test.go` 的
  `BenchmarkShaperEnqueueDequeue`、`BenchmarkShaperBlockedDequeue` 与
  `BenchmarkShaperNextDeadline`，3×5 合并中位数分别为 123.1 ns/op
  （104 B/op、2 allocs/op）、3.803 ns/op（0/0）与 5.922 ns/op（0/0），记录在
  `docs/benchmarks.md` §47（相关报告与入口顺延为 §50）。修复 P54 并行合并
  遗留的重复 §3.24 与丢失 shaper 小节：P53 分片重组顺延为
  `docs/CONTRACT-MATRIX.md` §3.25、P54 shaper 恢复为 §3.26、P54-par 为
  §3.27、新增 P55 为 §3.28，并同步 §1/§4、顶部历史、README、docs/README、
  CONFIG、DEPLOYMENT 与索引引用。仅改测试、基准与文档，不改生产代码。

- P54 本机 TCP 完整流、IPv6 本地/错误边界与 CLI IPv6 契约及基准：新增
  `internal/contracts/p54_boundaries_contract_test.go` 与
  `cmd/fwdstack/ipv6_contract_test.go`，固定本机 TCP 经 `forward.Engine` +
  `hostpath` + `tcpterm/native` 的完整握手/双向数据/回包路由/FIN→EOF 流程
  （零 forward drop、池平衡），未分片 IPv6 本地 ICMPv6 echo/UDPv6 交付回包/
  转发与 `Engine.Send`/`SendUDP` 错误及缓冲所有权边界，以及 `config.Parse`
  IPv6 接口/路由 → CLI `runDataplane` 的本地回声与转发路径；同时校正 §4 中
  “CLI 尚未自动挂载 queues[]”的过期表述。新增
  `BenchmarkForwardSendUDPIPv6`、`BenchmarkForwardIngestUDPWithQueue` 与
  `BenchmarkForwardLocalICMPEcho`，3×5 合并中位数分别为 412.4 ns/op
  （240 B/op、4 allocs/op）、352.3 ns/op（128 B/op、3 allocs/op）与
  8,675 ns/op（约 65,907 B/op、8 allocs/op），记录在
  `docs/benchmarks.md` §45（相关报告与入口现见 §50）；新增
  `docs/CONTRACT-MATRIX.md` §3.27 并同步 §1/§4、顶部历史、README、
  docs/README 与索引引用。仅改测试、基准与文档，不改生产代码。

- P53 分片重组与本地终结跨包契约及基准：新增
  `internal/contracts/forward_reassembly_contract_test.go`，固定 3 条 P52-next
  合入后的跨包边界：配置/路由 → `forward.Engine.Ingest` 的 IPv6 乱序分片转发与
  本地 UDP 交付/`Engine.SendUDP` 回包（未完成分片只缓冲并返回 `VerdictDrop`、
  无 egress/无 malformed drop，完成后去 Fragment 头、hop limit-1、UDPv6
  校验和与 payload 保持）；IPv4 三片乱序转发与冲突重叠片拒绝（只记 1 次
  malformed drop、无新 egress，后续有效包仍可转发）；`hostpath` +
  `tcpterm/native` 经 `forward.Engine.Ingest` 的非本机 SYN 转发、本地 SYN
  拦截并返回 `VerdictTerminated` 兼由 native sink 产出 SYN-ACK、坏 TCP
  校验和转为 forward drop。新增 `internal/ip/bench_test.go` 的
  `BenchmarkReassembleIPv6OutOfOrder` 与 `internal/forward/bench_test.go` 的
  `BenchmarkForwardIngestIPv4Fragments`/`BenchmarkForwardIngestIPv6Fragments`，
  3×5 合并中位数分别为 1,270 ns/op（832 B/op、12 allocs/op）、1,691 ns/op
  （832 B/op、13 allocs/op）与 1,616 ns/op（856 B/op、13 allocs/op），记录在
  `docs/benchmarks.md` §43（相关报告与入口现见 §50）；新增
  `docs/CONTRACT-MATRIX.md` §3.25 并同步 §1/§4、顶部历史、README、docs/README
  与 `docs/CONFIG.md` 引用。仅改测试、基准与文档，不改生产代码。

- P52 IPv6 分片重组：`internal/ip` 的 `Reassembler` 在 IPv4 之外支持 IPv6
  Fragment 头（RFC 8200）：`Info` 记录 Fragment 头位置、前驱 Next Header 位置
  与 Fragment Next Header；按 version/src/dst/id/FragNext 建键缓存乱序分片，
  保留首片元数据与不可分片扩展头链，完成时去除 8 字节 Fragment 头、回填前驱
  Next Header 并更新 IPv6 载荷长度；原子分片还原为未分片包，非分片 IPv6
  原样透传；重叠冲突、非 8 字节对齐、超限与超时继续按有界重组表计数拒绝。
  `forward.Engine.Ingest` 对 IPv4/IPv6 分片统一先重组再进入本地 UDP/ICMP 或
  转发路径，未完成分片不再误记为 malformed drop。新增 IPv6 乱序、扩展头
  前置/后置、原子分片、透传、冲突拒绝、转发双接口与 UDPv6 校验和测试，并
  同步 `TestContractForwardAssemblyAndQueueStatsBoundary` 到 P51/P52 真实
  `forward.Engine` 边界（移除未实现 stub 断言，保留 queues→FIFO→stats 快照
  与深拷贝契约）。README、FAQ、DESIGN、RELEASE、DEPLOYMENT、CONTRACT-MATRIX
  与本节同步移除“IPv6 分片透传不重组”的过期表述，保留“IPv6 不做
  NAT66/NAT64”的产品限制；`conntrack`/`nat`/`portmap` 与 CLI `queues[]` 挂载
  在 P52 时仍为后续缺口（其中 CLI `queues[]` 挂载已由 P53 补齐）。

- P51 并行边界契约与基准：新增 `internal/contracts/runtime_adapters_contract_test.go`，
  固定 3 条此前未覆盖的跨包边界：配置 → `conntrack`/`nat` 显式 stub
  （NAT mode/DNAT proto 归一化与 rules/超时/接口索引映射、`Tuple.Reverse`/`IsZero`、
  NAT 零 `Stats`，未实现入口返回或 panic `ErrNotImplemented`）；配置 → TCP
  终结/`port_map` 适配器（`config.Default().TCP` 与 `native.DefaultConfig` 共享
  默认值、归一化 congestion 映射 gVisor、配置派生 native 引擎可构造且空
  `Match=false`、gVisor `New` 与 portmap `Apply`/`Close` 返回
  `ErrNotImplemented`、`Status` panic、L/R spec 映射）；`forward.New` 总装依赖 +
  配置 `queues[]` → FIFO 注册表 → `stats.Collector` 快照（默认/显式 limit、
  超限丢新与 `queue_full`、`Reason` 深拷贝、出队后 backlog 下降，`forward`
  未实现入口返回/ panic `ErrNotImplemented`）。新增
  `BenchmarkCollectorSnapshotWithFIFO`、`BenchmarkTupleReverse`、
  `BenchmarkEngineMatch`，并补记 P50 漏记的 `BenchmarkMatchTCPLocalPrefix`
  3×5 基线到 `docs/benchmarks.md` §39（相关报告与入口顺延为 §40；合并中位数
  分别为 1,533 ns/op 1,688 B/op 9 allocs/op、9.469 ns/op 零分配、24.71 ns/op
  零分配、76.73 ns/op 零分配）。删除 `docs/CONTRACT-MATRIX.md` 重复的 §3.20，
  新增 §3.21，并同步 §1 矩阵、§4 未覆盖边界、README、docs/README 与
  `docs/CONFIG.md` 的运行时 stub 边界引用。仅改测试、基准与文档，不改生产代码。
- P50 契约/文档刷新：把 P49 并行合并后的运行时基础组件
  `hostpath`/`stats`/`clock` 从 FIFO 队列的 §3.18 校正为独立的
  §3.20，恢复 FIFO 队列小节为 §3.18，并把 P49 队列契约保持在 §3.19；
  同步 CONTRACT-MATRIX 顶部历史、§1 边界矩阵、§4 未覆盖边界与
  README/docs/README/CONFIG 引用，明确 `hostpath`/`stats`/`clock` 已实现
  但尚未接入 `forward`，而 `portmap`、`queue/tuncake`、gVisor adapter
  仍是 stub。新增 `internal/contracts` 跨包契约覆盖 `clock`/`hostpath`/
  `stats` 与现有 FIFO/配置边界；P50 声明 `BenchmarkMatchTCPLocalPrefix` 基准
  但漏记到 `docs/benchmarks.md`（实际 3×5 基线由 P51 补记入 §39）。仅改测试、
  基准与文档，不改生产代码。

### Added

- P49 契约/基准/文档刷新：新增 `internal/contracts/queue_contract_test.go`，
  用 `TestContractConfigQueuesFeedFIFORegistry` 与
  `TestContractConfigAndQueueAgreeOnBoundaries` 固定配置 `queues[]` 到
  `queue.Registry`/`fifo` 的跨包边界：0-based iface、kind 归一化、默认
  limit 10240 在两层一致、显式 limit 成为运行时硬上限、负 limit 与未知 kind
  两层都拒绝，以及 `tuncake` 仅配置层可识别而运行时仍返回
  `ErrUnknownKind`/`ErrNotImplemented`。`internal/queue/fifo/fifo_bench_test.go`
  新增 `BenchmarkFIFODequeueBatch`；`docs/benchmarks.md` §38 记录三项 FIFO
  基准 3×5 基线（`BenchmarkFIFOEnqueueDequeue` 115.3 ns/op、
  `BenchmarkFIFOFullDrop` 118.5 ns/op、`BenchmarkFIFODequeueBatch`
  4,230 ns/op，相关报告与入口见 §40）。修复 P48 并行合并造成的重复
  §3.17：FIFO 队列小节改为 §3.18（API 契约保持 §3.17），同步
  CONFIG/README/CHANGELOG 引用，补回合并时丢失的 P48 FIFO changelog、
  CONTRACT-MATRIX 矩阵行与索引描述，并更新 `docs/CONTRACT-MATRIX.md` §3.19
  与 README/docs/README 索引。仅改测试、基准与文档，不改生产代码。
- P48 FIFO 出口队列与注册表：把 `internal/queue` 从 stub 落地为可用的类型
  注册表（`Factory`/`Registry`，大小写不敏感与空白归一化，拒绝 nil/空 kind、
  重复注册与未知 kind，并发 `New`/`Register` 安全），并实现
  `internal/queue/fifo` 有界 FIFO：按序入队/出队、`Limit=0` 采用默认
  10240、负数配置返回 `ErrInvalidConfig`、满队列丢新包并归还缓冲池、
  `DequeueBatch` 最多批量搬运并保持顺序、`NextDeadline` 无定时需求、
  `Close` 排空归还全部缓冲且幂等、关闭后 `Enqueue` 返回 `ResultClosed` 并
  消费包。`queue.Config` 新增可选 `Pool` 以支持丢弃/关闭时回收，统计固定
  接受包/字节、丢弃原因（`queue_full`/`closed`/`nil_buffer`）与 backlog。
  新增 `internal/queue/queue_test.go`、`internal/queue/fifo/fifo_test.go` 与
  队列基准，并同步 README/CONFIG/DESIGN/CONTRACT-MATRIX/FAQ；`forward` 尚未
  接入队列，`tuncake` 适配器仍为 stub。
- P48 契约/基准/文档刷新：按 `docs/api-contract.md` §8 把进程级端点从 E01–E15
  扩到 E01–E19（总端点 25→29），在 `cmd/fwdstack/api_contract_test.go` 新增
  4 个端点（`-run-for` 负数、`-run-for` 搭配 `-check-config`/`-print-config`、
  无 `-config` 的 `-print-config`），均以缺失配置文件调用证明用法校验先于
  读取配置，stderr 恰好一行且 stdout 为空。新增
  `cmd/fwdstack/runtime_contract_test.go` 固定 trace 内存模式不写文件、trace
  探针失败降级后仍启动/停止且退出 0、CLI 路由 `iface`/`metric`/`gateway`
  映射到 `route.add` 字段。`bench` 侧新增
  `internal/config.BenchmarkWrite`（`config.Write` / `-print-config` 3×5：
  131,663 ns/op、167,424 B/op、555 allocs/op），记录在
  `docs/benchmarks.md` §37（相关报告顺延为 §38）。同步修正
  `docs/api-contract.md` §9“E08 拒绝启动”的过期表述，并更新
  `docs/CONTRACT-MATRIX.md` §3.17、`docs/TRACE.md`、`docs/CONFIG.md` 与
  README 索引。仅改测试、基准与文档，不改生产代码。
- P47 契约/基准/文档刷新：在 `cmd/fwdstack/dataplane_contract_test.go` 新增
  5 条 CLI 数据面生命周期契约测试（路由失败先于打开设备、多接口逆序关闭、
  部分启动失败清理、关闭失败仍退出 1 并刷新 trace、上下文取消清理），固定
  异常路径的退出码、stdout/stderr 与 trace 事件；把 FS-iter B 的 P45 数据面
  时延/吞吐复跑与 `TestDataPlaneMedianGate` 20 项基线补记到
  `docs/benchmarks.md` §36（P43 仍为 §34/§35，相关报告顺延为 §37），并同步
  `docs/CONTRACT-MATRIX.md` §3.16、`docs/api-contract.md`、README 索引。
  仅改测试与文档，不改生产代码。
- P46 跨平台矩阵补齐 Windows/Android 四 target：把共享 `xplatTargets` 从
  linux/darwin 扩到 linux/darwin/android/windows（Android VpnService fd 与
  Windows Wintun 均为无 virtio-net headroom 的整包 profile），IPv4 协议对照
  矩阵（7 用例/target，28 叶子）、IPv4 三层转发（24 叶子）以及 UDP/TCP 转发
  与并发契约全部在四 target 上执行，四侧归一化签名逐字节一致；
  `xplatIPv6Targets` 复用同一组四 target。`scripts/smoke-xplat.sh` 把 IPv4
  矩阵改为逐 target 精确校验 ICMP/UDP/TCP = 2/3/2、IPv4 三层检查四 target
  每层至少 2 条，并新增 windows/amd64 产物身份/后端隔离检查（GOOS/GOARCH、
  `Wintun (wintun.dll)` 标记，排除 Linux TUN 与 Android 标记）及 Windows
  平台/Wintun 契约测试编译检查。`go test ./internal/contracts -run Xplat -v`
  为 11 个顶层用例、351 个 RUN 节点、0 FAIL。仅改契约测试、冒烟脚本与文档，
  不改生产代码；Linux 原生 PASS，macOS/Windows/Android 仍为 Linux 模拟
  target 的 PASS(SIM)，原生执行保持 NATIVE-ONLY。详见
  `docs/CONTRACT-MATRIX.md` §3.15 与 `docs/xplat-smoke.md` §4.10。
- 数据面中位数门禁：把 `fs-next-bench` 提供的 `TestDataPlaneMedianGate`
  （`bench/datapath_gate_test.go`）合入当前 main，覆盖报文/ICMP/UDP、TCP 与
  IPv6 边缘用例的 20 个数据面中位数，3 轮取中位数、1.30× 警告 / 2.50×
  失败，分配预算沿用 P17；20 worker 与延迟分位不进门禁。门禁基线取自
  `docs/benchmarks.md` §34 的 FS-iter B 复跑数字。
- P42 IPv6 协议与扩展头交叉补测：在 `origin/main@9af2af0` 上新增 6 条协议矩阵
  用例（`ICMPv6/echo-reply-consumed`、`ICMPv6/short-echo-rejected`、
  `UDPv6/zero-length-datagram`、`UDPv6/length-below-header-rejected`、
  `TCPv6/data-offset-rejected`、`TCPv6/fragment-direct-inject-rejected`）与
  2 条扩展头分片时序用例（`fragment-before-dest-options`、
  `non-first-fragment-opaque-payload`），全部在 linux/darwin/android/windows
  四 target 上交叉执行。协议矩阵 13→19 用例（52→76 叶子），扩展头 12→14
  （48→56 叶子），三层转发保持 24；`smoke-xplat.sh` 同步精确计数为
  6/7/6 与每条 target 14 条，`-run Xplat` 为 11 个顶层用例、285 个 RUN
  节点、0 FAIL。仅新增契约测试与文档，不改生产代码。详见
  `docs/CONTRACT-MATRIX.md` §3.14、`docs/xplat-smoke.md` §4.8 与
  `docs/api-contract.md` §11。
- FS-iter(A) IPv6 扩展头与跨平台契约矩阵扩充：在 `origin/main@ec3fb85` 上把
  `TestXplatIPv6ExtensionHeaderContract` 从 7 个用例/target 扩到 12
  （`ah-header-lengths`、`mixed-chain-order`、`fragment-after-dest-options`、
  `no-next-header`、`truncated-ah-rejected`），叶子 28→48；协议矩阵每协议
  增加一条扩展头端到端用例（ICMPv6 echo / UDPv6 datagram / TCPv6 handshake），
  用例 10→13、叶子 40→52，四侧签名仍逐字节一致。三层转发保持 24。
  `smoke-xplat.sh` 改为精确校验协议矩阵 4/5/4 与扩展头 12 条/target；
  `-run Xplat` 为 11 个顶层用例、247 个 RUN 节点、0 FAIL。仅改契约测试与
  脚本，不改生产代码。详见 `docs/CONTRACT-MATRIX.md` §3.13 与
  `docs/xplat-smoke.md` §4.7。
- P41 契约测试：IPv6 扩展头链上限跨平台契约。`TestXplatIPv6ExtensionHeaderContract`
  新增 `extension-chain-limit`，在 linux/darwin/android/windows 四 target 上固定
  16 层目的选项头仍解析出 UDP、17 层返回 `ip.ErrMalformed`，与
  `TestParseIPv6ExtensionChainBoundary` 的单测上限一致；扩展头套件由 6 个
  用例扩到 7 个（24 → 28 条 target 叶子）。协议矩阵与三层转发保持 40/40、
  24/24，`smoke-xplat.sh` 退出码 0；`docs/CONTRACT-MATRIX.md` 新增 §3.12，
  `docs/xplat-smoke.md` 补 §4.6。
- P40 文档：IPv6 三平台状态矩阵复验与部署边界。在 `origin/main@9bdd43e` 上
  复跑 IPv6 协议矩阵（10 用例 × 4 target）、三层转发与扩展头套件，叶子计数
  40/24/24 全部 PASS，`smoke-xplat.sh` 退出码 0 并完成
  windows/amd64、android/arm64、darwin/arm64、darwin/amd64 交叉编译与身份
  校验。Linux 为原生 PASS；macOS、Windows 与 Android 仍为 Linux 模拟 target
  的 PASS(SIM)，原生执行保持 NATIVE-ONLY。`docs/DEPLOYMENT.md` 新增 §2.1，
  按平台写明 IPv6 透传的部署范围、Wintun/VpnService 真机验收要求与“只透传、
  不做 NAT66”边界；`docs/CONTRACT-MATRIX.md` 新增 §3.11 复验记录，
  `docs/xplat-smoke.md` 补 §4.5 实跑证据，`docs/PLATFORMS.md` 同步平台索引。
- P40 数据面延迟/吞吐复跑：在 `origin/main@9bdd43e`（P37 索引、P38 UDP 与
  热路径门禁、P39 路由迭代之后）上用 §27 的同一组命令复跑数据面全组与
  8 个延迟场景，3 轮 × 5 样本取中位数。固定单核转发因 P37 索引下降
  9%～22%（IPv4 16/128/1024 条规则 -20.4%/-19.3%/-22.0%，IPv6
  -8.9%/-9.6%/-10.7%），纯 Lookup 下降 2.9%～50.6%；20 worker 四组
  -20.0%～+1.3%，IPv6 并发梯度 -0.9%～-9.5%；报文/TCP 与 IPv6 边缘项在
  -12.1%～+6.7% 内，最大变慢为 `BenchmarkICMPv6Error` +6.7%，无 >10%
  回归，热路径项仍为 0 B/op、0 allocs/op。延迟侧 E-core 转发 p50 从 105
  降到 81 ns、P-core 从 66 降到 47 ns，UDP/TCP 在 -1%～+5% 内。方法与
  完整表见 `docs/benchmarks.md` §32。
- P39 UDP 基准回归复测与边界补强：在 `origin/main@9aaec9b` 上以同机交替
  P38 对照复跑 `BenchmarkUDPDataPath` 与 `BenchmarkUDPDataPathLatency`；
  12 项吞吐最大变慢 +6.1%，p50 最大 +2.9%，p99 的 64 B egress 短样本抖动
  经 30 样本复核为 +2.3%/+5.6%，无稳定 >10% 回归，未修改生产数据面。
  新增 `TestDeliverZeroLengthPayload`（IPv4/IPv6）、
  `TestDeliverMaxIPv4Payload`（65,507 B）、`TestWriteToZeroLengthPayload`
  与 `TestReadFromZeroLengthBuffer` 四个边界测试。方法与完整对照表见
  `docs/benchmarks.md` §31。
- P39 文档迭代：把根 README 重排为部署旅程（概览/能力 → 前置条件 → 快速开始
  → 配置 → 启动/部署 → 验证 → 运维/故障排查 → 参考），并修正构建与平台身份
  命令统一使用 `CGO_ENABLED=0`。在 `origin/main@91fc152` 上复核
  `docs/xplat-smoke.md`：四 target IPv6 矩阵、分层和扩展头仍为 40/24/24，
  `smoke-xplat.sh`、`chaos-drill.sh`、`release.sh`、全量测试和
  `sudo ./scripts/e2e-product.sh` 均通过；同步脚本输出措辞、四目标交叉编译
  列表、LX-05 RUN 节点数（208）和 P39 真实 TUN 结果。
- P38 UDP 数据路径基准与契约补强：在 `origin/main@e3e4d79` 上新增
  `bench/udp_bench_test.go`，覆盖 IPv4/IPv6、64/512/1200 B 的
  `deliver-read` 与 `egress` 两个方向，以及 p50/p90/p99/p99.9/max 时延分位。
  19 号 E-core、3 轮 × `-count=5` 取 15 样本中位数：1200 B deliver-read
  为 958.40/982.00 ns（1,252.0/1,222.0 MB/s），egress 为 210.20/209.90 ns
  （5,709.7/5,715.9 MB/s）；deliver-read 稳定为 2 allocs/op，egress 为
  1 alloc/op，均未池化。方法与完整 3×5 表见 `docs/benchmarks.md` §29。
- P38 UDP 契约缺口：新增 `TestXplatProtocolMatrix/UDP/ip-padding-ignored`，
  固定 UDP 长度字段是数据报边界、IPv4 尾部填充不交付也不参与校验和；新增
  `TestContractUDPMuxPayloadOwnership`、`TestDeliverCopiesPayload`、
  `TestWriteToCopiesPayload` 与 `TestBindUnmapsIPv4Mapped`，固定
  `Deliver`/`WriteTo` 的 payload 所有权和 v4-mapped IPv6 绑定/egress 目标
  归一化。`docs/CONTRACT-MATRIX.md` 的 UDP
  对照矩阵同步为 3 个用例、25 个子测试（1 顶层 + 3 协议 + 7 用例 + 14 叶子）。
- P38 热路径 3×5 复测与中位数门禁：在 `origin/main@e3e4d79`（P37 索引优化已
  合入）上按“3 轮 × 每轮 `-count=5`”复测纯 Lookup、固定单核转发与 20 worker
  并发。16 个单核热路径项相对 P37 在 **+0.0%～+6.4%** 内，无 >10% 回归，全部
  仍为 0 B/op、0 allocs/op；20 worker 4 项在 **+3.1%～+15.6%** 内，该组共享
  0–19 号核且采集窗口内仍有并行基准，数字只作记录。新增
  `bench/hotpath_gate_test.go` 的 `TestHotPathPerformanceGate`：把 16 个中位数
  写成参考值，测试内每个用例跑 3 次取中位数，`>1.20×` 记警告、`>2.50×` 失败，
  `ns` 预算随 `FWDSTACK_PERF_SCALE` 缩放，`B/op`/`allocs/op` 固定要求 0，
  `-short`/`-race` 跳过。共享机受到并行 agent 占核与 `loadavg` 峰值 175 的干扰，
  单核组采集 11 轮、接受 3 轮，丢弃标准与逐轮记录见 `docs/benchmarks.md` §30。
- P37 转发路径路由查找索引优化：在 `origin/main@4286dbe` 上把不可变路由快照的
  `map[netip.Prefix]Route` 改为按前缀长度分桶、以 32/128 位网络序整数为键、
  值为槽位下标的索引；查找命中后返回快照内 `*Route`，只在公开
  `route.Table.Lookup` 边界复制一次。最长前缀、metric/ifindex 决胜、网关
  直连校验、≤4 条小表线性路径与 IPv4/IPv6 隔离语义保持不变，公开接口未变。
  19 号 E-core、`-count=5` 取中位数：纯 Lookup 1024 条规则从 52.47/53.31 ns
  降到 25.29/35.66 ns（IPv4/IPv6，-51.8%/-33.1%），固定单核转发从
  104.5/106.6 ns 降到 78.85/92.65 ns（-24.5%/-13.1%），20 worker 从
  6.122/6.475 ns 降到 4.712/5.443 ns（-23.0%/-15.9%）；全部仍为
  0 B/op、0 allocs/op。新增 `TestLookupIndexLengthAndFamilyIsolation`、
  `TestLookupIndexZeroAllocs`，并保留线性参考、4-in-6 与 `/128` 边缘测试。
  方法与前后对比见 `docs/benchmarks.md` §28。
- P36 IPv6 三平台矩阵复验：在 `origin/main@578ca14` 上重跑
  `TestXplatIPv6ProtocolMatrix`（10 用例 × 4 target = 40 叶子）、IPv6 三层
  （24 叶子）与扩展头（24 叶子），linux/darwin/android/windows 全部 PASS，并用
  `scripts/smoke-xplat.sh` 完成 windows/amd64、android/arm64、darwin/arm64、
  darwin/amd64 交叉编译与产物/身份校验。Linux 为原生 PASS，macOS/Windows 仍为
  模拟 target 的 PASS(SIM)、原生执行 NATIVE-ONLY；证据路径与逐 target 计数写入
  `docs/CONTRACT-MATRIX.md` §3.10，`docs/xplat-smoke.md` 同步 P36 复核状态。
- P36 数据面基准复测：在 `origin/main@578ca14` 上按 §25.1 的 6 条命令复跑 37 项，
  每组 3 个干净轮次 × `-count=5`。`6d856f8..578ca14` 只有文档与冒烟脚本变更，
  37 项在 **-1.9%～+6.0%** 内，无 >10% 回归；最大变慢为
  `BenchmarkForwardIPv4Scaling/rules=16/workers=20` 的 +6.0%，并发 TCP
  650.90 ns/op（+3.0%）。转发/Lookup/扩展头仍为 0 B/op、0 allocs/op。
  P35 合并时丢失的 P34 IPv6 边缘章节已恢复为 §24 并复跑 9 项，`docs/benchmarks.md`
  新增 §25（37 项）与 §26（/128 边缘补充），原“相关报告与入口”顺延为 §28。
- P36 `/128` 主机路由边缘补充：新增 `TestLookupIPv6HostRouteEdges`，覆盖
  `/128` 胜过 `/64`/`/32`/`::/0`、`::`/`ffff:…:ffff`/`fe80::1` 边界、`/127`
  邻接、同前缀多接口 metric/ifindex 决胜、Remove/Replace 回落、网关必须直连本
  接口、≤4 条小表线性路径与 1024 `/64` + 1 `/128` 的 0 分配；新增
  `BenchmarkForwardIPv6HostRouteMixed`（16/128/1024 条 `/64` 内嵌一条 `/128`），
  命中主机路由仍为 0 B/op、0 allocs/op。
- P36 数据面与 IPv6 吞吐/延迟基准刷新：在 `origin/main@48d1e5a` 上复跑 §23 的
  37 项数据面吞吐基准，37 项在 -9.3%～+5.9% 内，无 >10% 回归。该范围包含一处
  数据面生产代码变更（IPv6 扩展头链边界允许恰好 `maxExtHeaders` 个扩展头），
  2 层扩展头路径的 `BenchmarkForwardIPv6ExtensionHeader` 为 114.10 ns（-0.1%）。
  新增 `bench/latency_bench_test.go`：`BenchmarkDataPlaneLatency` 覆盖 IPv4/IPv6
  转发、IPv6 纯查找、本地 UDPv4/UDPv6、TCP 往返与 TCP 建连共 8 个场景，按批采样
  并报告 p50/p90/p99/p999/max；分别在 19 号 E-core 与 3 号 P-core 上各测一组。
  转发 p50 为 105/107 ns（E-core）与 66/66 ns（P-core），UDP p99 约 2.4/1.3 µs，
  TCP 往返 p99 约 6.3/3.7 µs，TCP 建连长尾受单 P 调度影响。并复测 16 层扩展头链与
  /128 主机路由 9 项吞吐基线。`docs/benchmarks.md` 新增 §27（含环境、方法、延迟
  与吞吐表、回归判定），原“相关报告与入口”顺延为 §28。
- P35 IPv6 矩阵收口：`TestXplatIPv6ProtocolMatrix` 的 10 个用例（ICMPv6 3 /
  UDPv6 4 / TCPv6 3）在 linux/darwin/android/windows 四个 target 上精确齐全，
  `scripts/smoke-xplat.sh` 从“每协议 ≥2 条”收紧为每 target 精确计数（40 条
  叶子），并保留四个边界用例的逐 target 断言。`docs/CONTRACT-MATRIX.md` 新增
  §3.9，逐用例标注 Linux **PASS**、macOS/Windows **PASS(SIM)** 与原生
  **NATIVE-ONLY**，写明未原生验证原因（无 macOS runner、无树内 darwin TUN、
  无 Windows runner/`wintun.dll`）；`docs/xplat-smoke.md` 同步 P35 复核状态。
- P35 数据面基准复测：在 `origin/main@6d856f8` 上按 §22 的 6 条命令复跑 37 项，
  每组 3 个干净轮次 × `-count=5`。`b936420..6d856f8` 只有文档变更，36 项在
  -6.4%～+4.2% 内，无 >10% 回归；并发 TCP 631.7 ns/op 相对 P34 记录值 +20.9%，
  但回到 P33 水平（+2.9%），判为基线离群值，不触发修复。转发/Lookup/扩展头
  仍为 0 B/op、0 allocs/op，报文/TCP 分配路径与 §22.6 一致。
  `docs/benchmarks.md` 新增 §23，原“相关报告与入口”顺延为 §24。
- P34 数据面基准复测：在 `origin/main@b936420` 上按“3 轮 × 每轮 `-count=5`”
  复跑全部 37 项数据面基准，并与 §21 的 P33 发布候选基线逐项对比。
  `bd450c0..b936420` 之间只有 IPv6 契约测试、跨平台冒烟脚本与文档变更，数据面
  生产代码未改；37 项全部在 -14.8%～+7.6% 内，最大变慢为 IPv6 并发梯度 2
  worker 的 +7.6%（R1 负载尖峰，R2/R3 已回落到 P33 附近），无 >10% 回退，
  未触发修复。转发/Lookup/扩展头仍为 0 B/op、0 allocs/op，报文/TCP 分配路径
  与 P33 一致。`docs/benchmarks.md` 新增 §22。
- P33 转发路径三场景基准刷新：在 `origin/main@8d51ca2` 上按“3 轮 × 每轮
  `-count=5`”复跑固定单核规则规模、20 worker 并发与 IPv6 并发梯度，共 15
  样本/组并与 P32 对比。18 个对比项最大变慢 +5.7%（IPv4 1024 规则 / 20
  worker）、最大变快 -6.4%（IPv4 16 规则 / 20 worker），无 >10% 回归，未修改
  生产代码；转发项仍为 0 B/op、0 allocs/op，第 4 轮紧邻窗口验证差异 ≤5.6%。
  `docs/benchmarks.md` 新增 §20，原“相关报告与入口”顺延为 §21。
- P33 IPv6 四目标矩阵与结构边界：`xplatIPv6Targets` 在 linux/darwin/android
  之外加入 windows（Wintun 整包、无 headroom），分层契约（4 target × 3 层 ×
  2 = 24 叶子）、扩展头契约（4 × 6 = 24 叶子）与协议对照矩阵（10 用例 × 4
  target = 40 叶子）统一覆盖四套 profile；新增 `ICMPv6/packet-too-big` 与
  `UDPv6/bad-length-rejected` 用例。`smoke-xplat.sh` 按四 target 统计 IPv6
  叶子并检查四个边界用例；`docs/xplat-smoke.md`、`CONTRACT-MATRIX.md`、
  `PLATFORMS.md` 与 README 索引同步。
- P33 发布候选：`docs/RELEASE.md` 新增 §1，汇总当前功能边界与 Linux / Windows /
  Android / darwin 平台支持矩阵；在 `origin/main@bd450c0` 上按“3 轮 × 每轮
  `-count=5`”复跑数据面 37 项并与 P32 对比，全部在 -4.2%～+8.3% 内，无 >10%
  回归（最大为并发 TCP +8.3%），未改数据面代码；转发/Lookup/扩展头仍为
  0 B/op、0 allocs/op。`docs/benchmarks.md` 新增 §21（与 §20 的转发三场景交叉验证），
  原“相关报告与入口”顺延为 §22；`go build`、`go vet`、`go test ./...`
  全绿。
- P32 数据面与 IPv6 场景基准刷新：在 `origin/main@4d80374` 上按“3 轮 × 每轮
  `-count=5`”复跑固定单核规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、
  报文/TCP 与 IPv6 场景，共 15 样本/组并与 P31 对比。37 个对比项最大变慢
  +6.4%（20 worker TCP 并发），无 >10% 回归，未修改生产代码；转发/Lookup/扩展头
  仍为 0 B/op、0 allocs/op，报文/TCP 分配路径与 P31 一致。
  `docs/benchmarks.md` 新增 §19，原“相关报告与入口”顺延为 §20。
- P32 基准独立复核（`p32-bench-iter`）：在相同 `4d80374` 上独立复跑 37 项，
  固定单核、纯 Lookup 与报文/TCP 组变化 -1.3%～+5.2%；首轮 20-worker 组遇
  `loadavg` 12.5 尖峰，出现 +10%～+18% 假回归，负载回落后复跑回到
  -4.5%～+4.8%。并发 TCP 的 +16.9% 通过 P31 提交 `b4a1170` 与当前分支交错 A/B
  （基线 600.3 ns、当前 614.7 ns，比值 1.024）判定为共享机漂移，未触发修复；
  `docs/benchmarks.md` 新增 §19.8 记录复跑与 A/B 证据。
- P32 IPv6 三平台矩阵与 Android 冒烟：新增 `xplatIPv6Targets`，把 IPv6 分层
  契约（linux/darwin/android × 3 层 × 2 = 18 叶子）、扩展头契约（3 target ×
  6 = 18 叶子）与协议对照矩阵（8 用例 × 3 target = 24 叶子）统一到
  linux/darwin/android 三套 profile；新增 `UDPv6/zero-checksum-rejected` 与
  `TCPv6/bad-checksum-rejected` 两个校验和边界用例。`smoke-xplat.sh` 增加
  android/arm64 产物身份与后端隔离检查、VpnService 契约编译检查，并按三 target
  统计 IPv6 叶子；`docs/xplat-smoke.md` 新增 Android 用例段与 P32 实跑记录，
  `CONTRACT-MATRIX.md` 新增 §3.7，PLATFORMS/README 同步。
- P31 数据面与 IPv6 场景基准刷新：在 `origin/main@b4a1170` 上按“3 轮 × 每轮
  `-count=5`”复跑固定单核规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、
  报文/TCP 与 IPv6 场景，共 15 样本/组并与 P29 对比。37 个对比项最大变慢
  +6.6%（IPv4 16 条规则 / 20 worker），无 >10% 回归，未修改生产代码；
  转发/Lookup/扩展头仍为 0 B/op、0 allocs/op，报文/TCP 分配路径与 P29 一致。
  `docs/benchmarks.md` 新增 §18，原“相关报告与入口”顺延为 §19。
- P31 核心 API 契约：新增 `cmd/fwdstack/api_contract_test.go`，把 CLI 与配置库
  收敛为 25 个带稳定 ID 的端点——15 个进程级（帮助、版本、平台信息、
  check/print、默认模式拒绝、用法错误矩阵、文件/大小错误）与 10 个库级
  （`config.Default/Parse/Load/Write`、`platform.Current`、`version.Full`），
  逐项固定退出码、stdout/stderr 归属与稳定子串，并新增并发混合端点基线。
  新增 `docs/api-contract.md`（端点表、退出码、配置严格性、兼容规则）；
  `CONTRACT-MATRIX.md` 增加矩阵行与 §3.6，README/docs 索引与 CONFIG.md 同步。
- P30 IPv6 跨平台协议对照矩阵：新增
  `internal/contracts/xplat_ipv6_matrix_test.go` 的
  `TestXplatIPv6ProtocolMatrix`，把 P21 的 linux/darwin 归一化签名比对扩展到
  ICMPv6（echo-reply、checksum-rejected）、UDPv6（datagram-roundtrip、
  bad-checksum-rejected）、TCPv6（handshake-tuple、mss-segmentation），每协议
  ≥2 用例、共 12 条 target 叶子，两侧签名逐字节一致；`docs/CONTRACT-MATRIX.md`
  新增 §3.5 并补充矩阵行与测试入口。
- P29 数据面转发路径 3×5 复测：在 `origin/main@1ff0f3c` 上按“3 轮 × 每轮
  `-count=5`”复测固定单核规则规模、20 worker 并发、IPv6 并发梯度、纯 Lookup、
  报文/TCP 与 IPv6 场景，逐项与 P27 对比；30 个对比项最大变慢 +3.8%，无
  >10% 回归，未修改生产代码。分配路径与 P27 逐项一致，转发/Lookup 仍为
  0 B/op、0 allocs/op。`docs/benchmarks.md` 新增 §17。
- P28 macOS 数据面冒烟扩展：新增 darwin build-tag 用例
  `TestPlatformSmokeDarwin`（后端占位、vnet_hdr=false、权限/信号/目录）与
  `TestContractUnsupportedPlatformDevice`（`Open`/`FromFD` 返回明确错误）；
  `cross-check.sh` 默认目标增加 `darwin/amd64`，`smoke-xplat.sh` 新增 darwin
  双架构产物身份/后端隔离断言与 darwin 模拟 target 协议矩阵统计；
  `docs/xplat-smoke.md` 增补 MAC-09–MAC-12 并记录 Linux 本机实跑结果。
- P27 数据面复跑与 IPv6 场景基准：在 `origin/main@1911c0e` 上复跑转发规则
  规模、IPv6 并发梯度、纯 Lookup、报文与 TCP 组，并与 P25 逐项对比（固定
  单核/Lookup/串行组变化 ±2% 内，20 worker 最大 +6.9%）；新增
  `BenchmarkForwardIPv6ExtensionHeader`、`BenchmarkICMPv6Echo`、
  `BenchmarkICMPv6Error`、`BenchmarkUDPLocalDeliverIPv6`，扩展头转发 115.8
  ns（无扩展头 107.7 ns），全部转发/Lookup 路径 0 B/op、0 allocs/op。
  `docs/benchmarks.md` 新增 §16。
- P26 跨平台冒烟状态复核：`docs/xplat-smoke.md` 增加三平台分层状态总览并
  更新 Linux 实跑数字；`scripts/smoke-xplat.sh` 新增两条可执行用例——XS-12
  校验 `-platform-info` 的 GOOS/后端/vnet_hdr/目录/信号与宿主一致，XS-13
  构建并执行宿主二进制，校验 `-version`、二进制与 `go run` 身份一致、合法
  配置通过且非法配置被拒。
- P25 数据面性能复跑：在 `origin/main@3c6804f` 上复跑 IPv4/IPv6 规则规模、
  20-worker 并发、IPv6 1–20 worker 梯度、纯 Lookup 以及报文/TCP 串行组。
  相对 P24/P17 无 >10% 回退（最大变慢 +3.9%，其余在噪声内），分配数与参考
  基线逐项一致；`docs/benchmarks.md` 新增 §15，门禁参考值不变。
- P21 ICMP/UDP/TCP 跨平台对照矩阵：新增 `TestXplatProtocolMatrix`，每个协议
  ≥2 个对照用例（ICMP echo/fragment、UDP roundtrip/malformed、TCP
  handshake/MSS），在 linux（10 B virtio-net headroom）与 darwin（无 headroom）
  下各跑一次并比较归一化签名，两侧必须完全一致；`docs/CONTRACT-MATRIX.md`
  增补对照矩阵表、签名示例与运行方式。
- P24 并行基准：新增 `BenchmarkForwardIPv6Scaling` 与 `BenchmarkLookupIPv6`，
  在固定单核/20-worker 下对比 IPv4/IPv6 的 1/16/128/1024 条规则、IPv6
  1024 条规则的 1–20 worker 梯度及纯查找成本；IPv4 相对 P20 无 >1.4% 回退，
  IPv6 与 IPv4 同量级（1024 规则单 worker 106.2 ns，20 worker 聚合约
  193 GB/s），全部 0 B/op、0 allocs/op。`docs/benchmarks.md` 新增 §14。
- P22 IPv6 跨平台契约：新增 `TestXplatIPv6LayeredForwardingContract`，在
  linux/darwin 两套 target 下固定 ICMPv6 echo reply、UDPv6 本地交付/egress
  归属、TCPv6 握手/流回环各 2 条断言，覆盖 IPv6 伪首部校验和与 UDP 校验和
  `0xffff` 编码；`scripts/smoke-xplat.sh` 同步检查 IPv6 每层通过数 >= 2。
- P21 跨平台冒烟清单：新增 `docs/xplat-smoke.md`，按 Linux/macOS/Windows
  分层列出构建、平台身份、ICMP/UDP/TCP 契约、适配层、真实 TUN/Wintun 与目标
  编译用例，记录 Linux 本机（root + `/dev/net/tun`）全部通过的结果，并明确
  macOS/Windows 原生补跑与手工 Wintun 收发清单；同步登记到 README 与文档索引。
- P19 发布前 E2E：新增 `scripts/release-e2e.sh`，按“构建 → 冒烟 → 示例拓扑
  连通 → 产出报告”串起 `release.sh`、`smoke-xplat.sh`、`chaos-drill.sh` 和
  `e2e-product.sh`，拓扑阶段直接使用发布归档内的 `fwdstack-demo`；报告写入
  `out/release-e2e/`，并新增 `docs/release-e2e.md` 记录阶段、环境变量和实跑
  结果。`e2e-product.sh` 新增 `DEMO=` 覆盖，`release.sh` 打包并校验新脚本。
- W-40 跨平台：Windows Wintun packet-ring 后端（纯 Go syscall，无 cgo）、Android
  `VpnService` fd 接入与 `ReplaceFD` 生命周期重建、共享
  `internal/tunio/tundev` 包边界封装、Windows QPC 单调时钟、
  `-platform-info` 平台差异输出、`scripts/cross-check.sh` 与
  windows/amd64、android/arm64 CI 矩阵；新增 `docs/PLATFORMS.md`。
- P15 跨平台发布准备：新增 `scripts/smoke-xplat.sh`（cross-check、平台身份
  冒烟、Wintun/Android 契约、`-platform-info` 和版本文档一致性），补齐
  Linux/Windows/Android 平台身份冒烟测试；新增 `docs/INSTALL.md` 和
  `docs/RELEASE-NOTES-xplat.md`。
- P16 跨平台契约：`internal/contracts/xplat_forward_test.go` 以 table-driven
  方式在 linux（10 B virtio-net headroom）与 darwin（无 headroom）两套 target
  下固定 TCP/UDP 转发语义，覆盖 0 长度包、最大 IPv4 数据报/超长长度字段、
  远大于 MSS 的流写，以及并发同源端口的交付、分段与重复绑定行为；新增
  `darwin/arm64` 原生 CI job，并把 darwin 加入 `cross-check.sh`/
  `smoke-xplat.sh` 的默认交叉目标。
- P18 ICMP/UDP/TCP 分层冒烟：新增 `TestXplatLayeredForwardingContract`，在
  linux/darwin 两套 target 下分别固定 ICMP echo reply、UDP 本地交付/出口归属、
  TCP 握手/流回环各 2 条断言；`scripts/smoke-xplat.sh` 统计每层通过的叶子用例，
  任一目标任一层的通过数少于 2 即失败。
- P20 路由查找索引：`internal/route` 的不可变快照增加“前缀长度 → 掩码前缀 →
  最佳路由”索引，`Lookup` 按实际出现的前缀长度从长到短探测，网关可达性改用
  同接口直连路由子索引；规则数不超过 4 时保留线性扫描。同机 1024 条规则的
  单 worker 转发决策从 8.6 µs 降到 104 ns，20 worker 聚合从 2.46 GB/s 提到
  202 GB/s，仍保持 0 B/op、0 allocs/op。`docs/benchmarks.md` 新增 §13。

### Changed

- P43 路由索引掩码预计算与 IPv6 矩阵收尾复验：在 `origin/main@90c8f61`
  上把 `internal/route` 每个前缀长度的掩码移到快照构建时计算
  （`lengthIndex.mask4/maskHi/maskLo`），删除包路径逐次调用
  `mask4()`/`mask6()`；公开 API、最长前缀语义、≤4 条线性路径与
  `blockedRoute` 哨兵不变。纯 Lookup 在 16/128/1024 条规则下 IPv4
  -3.8%/-8.1%/-6.2%、IPv6 -0.5%～-3.3%，带网关单 worker 转发 ±1%，
  20 worker -4.3%～+0.4%，全部仍为 0 B/op、0 allocs/op。新增
  `BenchmarkForwardGatewayParallel`，热路径门禁增加两个网关基线；同一轮
  复验 P40 网关折叠在最新 main 上仍为单 worker -17.3%/-22.0%、20 worker
  -14.9%/-19.3%（对照 `682fde6`）。另复跑 IPv6 四 target 矩阵，
  协议/扩展头/三层为 19/14/6 个用例（76/56/24 叶子），`-run Xplat` 为
  11 个顶层用例、285 个 RUN 节点、0 FAIL。详见 `docs/benchmarks.md` §35
  与 `docs/xplat-smoke.md` §4.9。
- P17 性能门禁复校准：在 `main@02dff71` 上复跑 61 项全矩阵、固定单核和
  20-worker 并行基准，复核 `scripts/smoke-xplat.sh`，并按实测刷新三个
  `TestPerformanceGate` 的 ns/op 参考值；把 TCP 热路径分配预算从 W-15
  优化前的 `6,432 B/op / 12 allocs/op` 收紧到 `1,760 B/op / 6 allocs/op`。
  `docs/benchmarks.md` 新增 §12，记录完整数字、>5% 项的 7 轮复测分析以及
  xplat smoke 结果。
- P10 文档迭代：按 README 快速开始完整走通构建/测试、配置校验、发布归档、
  混沌演练和真实 TUN 三路径验收；新增 `docs/README.md` 文档总索引。
- `README.md` 能力矩阵补充 P8 转发决策基准与性能回归门禁，并增加「验证报告与
  基线」入口；已知限制记录 `route.Lookup` 线性扫描在 1024 条规则下的吞吐衰减。
- `docs/benchmarks.md`、`docs/E2E.md` 补齐基准/验收报告与参考基线入口；
  FAQ、DEPLOYMENT、TCP-FORWARDING 的状态说明对齐到 P8（0.7.0）。
- `docs/RELEASE.md`、`README.md`、`docs/README.md` 和 `docs/PLATFORMS.md`
  接入跨平台安装/冒烟入口；发布归档补充 `cross-check.sh`、`smoke-xplat.sh`
  和跨平台文档。

## [0.7.0] - 2026-12-12

GA hardening: deterministic fault-injection drills, degradation policy,
alerting integration points and a release checklist.

### Added

- `internal/chaos`: manual clock, in-memory fault-injecting link and
  deterministic node-disconnect, network-jitter and disk-full drills.
- `internal/resilience`: fault-to-action controller with fail-closed,
  throttle, memory-only and drop-newest policies, idempotent state transitions
  and recovery hooks.
- `internal/alert`: transport-neutral alert model, fanout, de-duplication,
  recorder and structured-trace publisher.
- `trace.Config.StorageProbe` / `OnStorageError`, `trace.ProbeStorage` and
  `Tracer.CheckStorage`; ENOSPC now degrades tracing to a memory-only ring
  instead of preventing startup or blocking the data path.
- `scripts/chaos-drill.sh`, `docs/CHAOS.md` and `docs/GA-CHECKLIST.md`.
- CI runs the deterministic chaos drills before packaging.

### Changed

- Release packaging includes the chaos drill script and verifies the P7 docs.
- `docs/RELEASE.md` checklist now requires chaos drills, staging fault
  injection and alert integration sign-off.
- Version bumped to `0.7.0`; source builds report `0.7.0-dev`.

## [0.6.0] - 2026-12-12

Release engineering and end-to-end acceptance for the current library build.

### Added

- `internal/version` with version, commit and build-date ldflags metadata;
  `fwdstack -version` now prints the full build identity.
- `VERSION`, `CHANGELOG.md`, `scripts/release.sh` and `docs/RELEASE.md`.
- Repeatable Linux `tar.gz` release packaging with SHA-256 verification and an
  unpacked-binary smoke test.
- `scripts/e2e-product.sh`: one real-TUN acceptance run covering ICMP echo,
  UDP echo and TCP proxying, with a JSON baseline record.
- `cmd/fwdstack-demo` now terminates ICMP echo and UDP echo in addition to TCP.
- `docs/E2E.md` and a committed `docs/e2e-baseline.json`.
- `internal/config` parse/validate benchmarks and a P5 configuration gate.
- Minimal GitHub Actions workflow for build, vet, test and packaging smoke.

### Changed

- `docs/benchmarks.md` records the P5 configuration baseline and explains the
  additional gate.
- `docs/DEPLOYMENT.md`, `docs/FAQ.md`, `docs/CONFIG.md` and
  `docs/TCP-FORWARDING.md` were walked through against the actual CLI and fixed
  where they still described pre-P5 behaviour.
- `README.md` now documents installation, release artifacts and the three-path
  acceptance script.

### Fixed

- Stale “no configuration validation entry point” text in
  `docs/TCP-FORWARDING.md`; configuration validation has been available since
  P5 via `-check-config`.
- Deployment and FAQ instructions that referred to source-tree commands without
  explaining how to use an unpacked release tarball.

## [0.5.0] - 2026-12-12

### Added

- Strict YAML/JSON configuration loading with default merging and aggregated
  validation (`internal/config`).
- `fwdstack -config FILE -check-config` and `-print-config`, plus
  `examples/fwdstack.yaml`.
- `docs/CONFIG.md` and `docs/PRODUCT-GAPS.md`.

## [0.4.0] - 2026-12-12

### Added

- Disconnect, timeout, malformed-packet and retry contract tests.
- `docs/RELIABILITY.md`.

## [0.3.0] - 2026-12-12

### Added

- Operator documentation: deployment, FAQ, TCP forwarding and product gaps.
- Native TCP forwarding and configuration references.

## [0.2.0] - 2026-12-12

### Added

- Cross-package benchmarks, TCP connect/payload/buffer scenarios and gVisor
  comparison placeholder.
- Executable performance regression gate and a real-TUN TCP proxy demo
  (`cmd/fwdstack-demo`, `scripts/e2e-tcp-proxy.sh`).

## [0.1.0] - 2026-12-12

### Added

- TUN framing, IPv4/IPv6 parsing, checksums, IPv4 reassembly and routing.
- ICMP and UDP local termination.
- Native TCP state machine with retransmission, SACK and connection management.
- Structured NDJSON tracing.

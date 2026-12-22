# fwdstack 文档索引

> 状态：P10 文档迭代（2026-12-12，0.7.0）；P15 增补跨平台安装与发布说明；
> P31 增补核心 API 契约（当时 15 个 CLI + 10 个库级端点，P48 扩至 19 个
> CLI）；P32 把 IPv6 跨平台对照矩阵扩到 linux/darwin/android 并补 Android
> 冒烟；P33 再把矩阵扩到
> linux/darwin/android/windows 四 target、刷新基准，并在 docs/RELEASE.md
> 汇总功能边界与平台矩阵；P34 在 v1.1 候选冻结后加固 IPv6 扩展头链上限与
> `/128` 主机路由，并补对应基准；P44 让 CLI 初始化 tracekit 并接管数据面
> 生命周期（路由/TUN/信号关闭），补 tracekit query 端到端验证；P46 把 IPv4
> 协议矩阵、三层与 UDP/TCP 转发契约扩到 linux/darwin/android/windows 四
> target，并补 Windows 产物身份与契约编译冒烟；P47 补 CLI 数据面生命周期
> 失败/关闭契约，P48 扩进程级端点至 E16–E19（共 29 个）并补 trace/路由运行时
> 契约、`BenchmarkWrite` 配置序列化基线与有界 FIFO 出口队列/注册表；P49 补
> 配置 `queues[]` → FIFO 跨包契约、FIFO 队列基准，并把重复的 P48 FIFO 小节
> 编号校正为 §3.18；P49 另把 `hostpath`/`stats`/`clock` 运行时基础组件落地
> 并补包级契约，编号为 §3.20；P51 补配置 → `conntrack`/`nat`、TCP/portmap
> 适配器与 `forward` 总装/FIFO/`stats` 快照跨包契约（§3.21）；P51 落地
> `forward.Engine` 与 CLI UDP 数据面（§3.22），P52 补齐 IPv6 分片重组并接入
> `forward.Engine` 入站路径（§3.23）；P53 固定配置/路由 → `forward` 的
> IPv4/IPv6 分片转发/本地 UDP、IPv4 重叠拒绝与 `hostpath`+native 本地 TCP
> 终结跨包契约（§3.25）；P54 新增 token-bucket 出口整形队列 `shaper`，并让
> `forward` 出口 owner 按 `NextDeadline` 定时唤醒（§3.26），另补本机 TCP 完整
> 流、未分片 IPv6 本地/错误边界与 CLI IPv6 数据面契约（§3.27）；P55 补齐
> `shaper` 经 `forward.Engine.Run` 虚拟时钟 deadline/超桶丢弃/关闭排空与 CLI
> 真实整形转发延迟契约（§3.28）及 3 项 shaper 基准（§47）；P55 并行新增
> flow-fair DRR 出口整形队列 `fair`、FlowHash 标注与 CLI 挂载契约（§3.29）；
> P56 补齐 `fair` 配置 → 注册表 → `forward.Engine.Run` 与 CLI `runDataplane`
> 真实 DRR 数据面契约（§3.30），并补 4 项 fair 基准（§48）；P56 并行落地多
> band 严格优先级整形队列 `prio`、DSCP/ECN 标注与 CLI 挂载（§3.31）；P57 补齐
> `prio` 配置 → 注册表 → `forward.Engine.Run` 与 CLI `runDataplane` 真实严格
> 优先级数据面契约（§3.32），并补 4 项 prio 基准（§49，相关报告与入口顺延为
> §50）；P58 为 `fair` 增加可选 `ecn_threshold`/`flow_ecn_threshold` 阈值 ECN
> 标记及跨包/CLI/文档契约（§3.33）。
> 根目录 [README](../README.md) 提供产品定位、能力矩阵和快速开始；本页按使用
> 场景索引其余文档与验收报告。

## 1. 入门与配置

| 文档 | 内容 |
|---|---|
| [../README.md](../README.md) | 产品定位、部署旅程（概览→前置条件→快速开始→配置→启动/部署→验证→运维/排障→参考）、能力矩阵与已知限制 |
| [INSTALL.md](INSTALL.md) | Linux tar.gz/源码、Windows Wintun、Android VpnService fd 安装与升级 |
| [CONFIG.md](CONFIG.md) | YAML/JSON 配置格式、默认值、校验规则、CLI 与 Go API |
| [api-contract.md](api-contract.md) | 核心 API 端点表、退出码、输出流向、配置严格性与兼容规则 |
| [FAQ.md](FAQ.md) | 常见问题、状态说明与故障排查 |
| [DEPLOYMENT.md](DEPLOYMENT.md) | 当前可运行形态、TUN/权限准备、IPv6 平台状态与部署边界（§2.1）、目标部署形态 |
| [PLATFORMS.md](PLATFORMS.md) | Linux/Windows/Android 平台矩阵、Wintun/VpnService fd 接入、路径/权限/信号差异 |
| [xplat-smoke.md](xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟用例清单、本机实跑结果与目标平台补跑方式；P32 覆盖 IPv6 三平台矩阵与 Android 产物身份，P35 收紧逐 target 计数，P36 复验 40/24/24 条叶子，P39 在 `main@91fc152` 上复核矩阵、交叉编译与真实 TUN，P40 在 `main@9bdd43e` 收尾复验 40/24/24、208 个 RUN 节点与真实 TUN 三路径，FS-iter(A) 在 `ec3fb85` 上把协议矩阵扩到 52 叶子、扩展头扩到 48 叶子并精确校验（§4.7），P42 再扩到 76/56 叶子（285 个 RUN 节点，§4.8），P43 在 `90c8f61` 上复验同一规模并确认路由索引掩码预计算不改变契约（§4.9），P46 把 IPv4 协议矩阵/三层/转发契约扩到四 target 并补 Windows 产物身份与契约编译检查（`Xplat` 351 个 RUN 节点，§4.10） |

最短自检路径（不需要 root/TUN）：

```sh
go build ./... && go vet ./... && go test ./...
go run ./cmd/fwdstack -config examples/fwdstack.yaml -check-config
./scripts/trace-query-smoke.sh
./scripts/smoke-xplat.sh
./scripts/release.sh && (cd dist && sha256sum -c ./*.sha256)
./scripts/chaos-drill.sh
```

需要 root 和 `/dev/net/tun` 的发布前验收：

```sh
sudo ./scripts/e2e-product.sh
```

## 2. 运行与运维

| 文档 | 内容 |
|---|---|
| [DEPLOYMENT.md](DEPLOYMENT.md) | 部署、TUN、权限、IPv6 平台状态（§2.1）、systemd 草案与可执行的验证步骤 |
| [RELEASE.md](RELEASE.md) | 版本元数据、tar.gz 归档、SHA-256 与解包验收；P33 增补功能边界与平台矩阵 |
| [TRACE.md](TRACE.md) | tracekit 事件、CLI 数据面生命周期事件、tracekit query 与磁盘满降级 |
| [TCP-FORWARDING.md](TCP-FORWARDING.md) | native TCP 终结、`-L/-R` 模型与配置示例 |
| [CHAOS.md](CHAOS.md) | 混沌演练、降级策略、告警接入点与 staging 故障注入 |

## 3. 设计与实现

| 文档 | 内容 |
|---|---|
| [DESIGN.md](DESIGN.md) | 阶段 0 设计基线、接口、不变量与决策记录 |
| [TCP-TERM.md](TCP-TERM.md) | native TCP 状态机、指标、追踪与基准 |
| [RELIABILITY.md](RELIABILITY.md) | 断连、超时、坏包、重试的可靠性契约与测试 |
| [CONTRACT-REVIEW.md](CONTRACT-REVIEW.md) | 配置/CLI 契约与 TCP 数据路径边界审查记录 |
| [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) | 已实现模块之间的跨包输入/输出/错误语义矩阵；P38 补 UDP 长度/填充边界、payload 所有权与 v4-mapped 地址归一化；P40 复验 IPv6 三平台矩阵 40/24/24（§3.11）；P41 增补扩展头链 16/17 层上限的四 target 契约（§3.12）；FS-iter(A) 扩到协议矩阵 52 叶子、扩展头 48 叶子（§3.13）；P42 补 6 条协议边界与 2 条扩展头分片时序用例，协议矩阵 76、扩展头 56 叶子（§3.14）；P46 把共享 `xplatTargets` 扩到 linux/darwin/android/windows，IPv4 协议矩阵 28 叶子、三层 24 叶子，四侧签名一致（§3.15）；P47 补 CLI 生命周期失败/关闭契约（§3.16）；P48 扩 E16–E19 并补 trace 内存/降级回退与路由字段映射契约（§3.17）；P48 落地 FIFO 出口队列与注册表（§3.18）；P49 补配置 queues → FIFO 跨包契约与 FIFO 基准并校正重复编号（§3.19）；P49 另落地 hostpath/stats/clock 运行时基础契约（§3.20）；P51 固定配置 → conntrack/NAT、TCP/portmap 适配器与 forward 总装/FIFO/stats 快照 3 条跨包契约，删除重复 §3.20（§3.21）；P51 落地转发引擎与 CLI UDP 数据面（§3.22）；P52 实现 IPv6 分片重组并接入转发入站路径（§3.23）；P53 固定配置/路由 → forward 的 IPv6/IPv4 乱序分片转发与本地 UDP 交付/回包、IPv4 重叠冲突拒绝及 hostpath+native 本地 TCP 终结边界（§3.25）；P54 新增 shaper token-bucket 整形队列、配置→registry 契约与 egress deadline 调度（§3.26），并补本机 TCP 完整流、未分片 IPv6 本地/错误边界与 CLI IPv6 数据面（§3.27）；P55 补齐 shaper 经 forward.Engine.Run 精确 deadline/超桶丢弃/关闭排空与 CLI 真实整形转发契约（§3.28）；P55 并行新增 flow-fair DRR `fair` 队列、FlowHash 标注与 CLI 挂载（§3.29）；P56 补齐 `fair` 配置→注册表→`forward.Engine.Run` 与 CLI 真实 DRR 数据面契约、4 项 fair 基准并恢复 fair 历史小节（§3.30）；P56 并行落地 `prio` 多 band 严格优先级队列与 DSCP/ECN 标注/CLI 挂载（§3.31）；P57 补齐 `prio` 配置→注册表→`forward.Engine.Run` 与 CLI 真实严格优先级数据面契约、4 项 prio 基准并恢复 prio 历史小节（§3.32）；P58 为 `fair` 增加可选 `ecn_threshold`/`flow_ecn_threshold` 阈值 ECN 标记、`ECNMarks` 与跨包/CLI 契约（§3.33） |

## 4. 验证报告与基线

| 报告 / 产物 | 内容 |
|---|---|
| [RELEASE-NOTES-xplat.md](RELEASE-NOTES-xplat.md) | P15 跨平台发布说明、产物边界、验证矩阵与已知限制 |
| [benchmarks.md](benchmarks.md) | 基准方法、P1/P2/P5/P8/P17/P20/P24/P25/P27/P29/P31/P32/P33/P34/P35/P36/P37/P38/P39/P40/P43 数字、自动回归门禁与后续计划（P37 见 §28，P38 见 §29、热路径门禁见 §30，P39 见 §31，P40 数据面全组复跑见 §32，P40 网关索引优化见 §33，P43 同引擎并行会话吞吐与每会话内存见 §34，P43 掩码预计算与矩阵收尾见 §35，P45 数据面中位数门禁基线见 §36 与 bench/datapath_gate_test.go，P48 配置序列化基准 `BenchmarkWrite` 见 §37，P49 FIFO 队列 3 项基准见 §38，P50 hostpath `BenchmarkMatchTCPLocalPrefix` 与 P51 的 `BenchmarkCollectorSnapshotWithFIFO`/`BenchmarkTupleReverse`/`BenchmarkEngineMatch` 基准见 §39，P52 的转发引擎 IPv4/IPv6 入口、`SendUDP` 与 CLI UDP echo 回环 4 项基准见 §41；P53 的直接 IPv6 两片重组（1,270 ns/op、832 B/op、12 allocs/op）与 IPv4/IPv6 两片转发入站（1,691/1,616 ns/op、832/856 B/op、13 allocs/op）3 项基准见 §43；P54 的 IPv6 `SendUDP`（412.4 ns/op、240 B/op、4 allocs/op）、挂载 FIFO 入站（352.3 ns/op、128 B/op、3 allocs/op）与本地 ICMP echo（8,675 ns/op、约 65,907 B/op、8 allocs/op）3 项基准见 §45；P55 的 shaper 入出队（123.1 ns/op、104 B/op、2 allocs/op）、阻塞出队（3.803 ns/op、0 alloc）与 NextDeadline（5.922 ns/op、0 alloc）3 项基准见 §47；P56 的 fair 入出队（257.6 ns/op、192 B/op、4 allocs/op）、A/B DRR 轮转（944.4 ns/op、624 B/op、14 allocs/op）、阻塞出队（5.174 ns/op、0 alloc）与 NextDeadline（7.537 ns/op、0 alloc）4 项基准见 §48；P57 的 prio 入出队（165.3 ns/op、112 B/op、3 allocs/op）、严格优先级轮转（718.6 ns/op、464 B/op、12 allocs/op）、阻塞出队（4.939 ns/op、0 alloc）与 NextDeadline（7.436 ns/op、0 alloc）4 项基准见 §49，相关报告与入口现见 §50） |
| [E2E.md](E2E.md) | 真实 TUN ICMP/UDP/TCP 三路径验收、断言与失败排查 |
| [xplat-smoke.md](xplat-smoke.md) | Linux/macOS/Android/Windows 数据面冒烟清单、实跑记录与原生补跑约定 |
| [e2e-baseline.json](e2e-baseline.json) | 仓库内提交的参考验收基线（字段说明见 E2E.md §5） |
| [CHAOS.md](CHAOS.md) | 确定性混沌演练与 staging 故障注入证据要求 |
| [GA-CHECKLIST.md](GA-CHECKLIST.md) | GA 发布检查清单、证据命令与签收表 |

复跑约定：

- `go test ./...` 会执行 `bench/gate_test.go`、`internal/config/gate_test.go`
  等性能门禁；`-short` 跳过门禁，`-race` 下也自动跳过。
- 基准数字必须用相同 CPU 亲和性、`GOMAXPROCS`、`-benchtime` 和 `-count`
  对比，方法见 [benchmarks.md](benchmarks.md) §1–§2。
- 真实 TUN 验收写入 `out/e2e-baseline.json`（`/out/` 已忽略）；提交的参考
  基线是 `docs/e2e-baseline.json`，不要用单次运行覆盖而不说明环境差异。

## 5. 项目记录

| 文档 | 内容 |
|---|---|
| [coordinator/00-overview.md](coordinator/00-overview.md) | 阶段划分、门槛与协调者决策记录 |
| [PRODUCT-GAPS.md](PRODUCT-GAPS.md) | 阶段 5 产品完成度 gap 盘点（历史记录） |

## 6. 文档维护约定

- 文档中的命令必须在当前仓库可执行；快速开始与验收入口变更时同步更新本页。
- 新增文档需要在本页和根 README 的文档表中登记，并说明所属分类。
- 相对链接必须能在 GitHub 与本地 Markdown 预览中打开；不要引用未提交的
  `out/`、`dist/` 产物作为唯一证据。
- 文档与实现冲突时以源码和可执行测试为准，并在 issue/PR 中指出文件和行号。

## 7. P59 增补

P59 为 `shaper` 增加可选 `raw.ecn_threshold`（`0..limit`，默认 0 关闭）阈值
ECN 标记：与 `prio`/`fair` 复用 `markECN`，仅成功出队且排队包数达标时把
ECT(0)/ECT(1) 改写为 CE、同步 `Meta.ECN` 与 IPv4 校验和/IPv6 ECN 位并计入
`ECNMarks`；阻塞、默认关闭、Not-ECT/已 CE/畸形包不标记，FIFO/桶/deadline/
丢弃/关闭语义不变。配置说明见 [CONFIG.md](CONFIG.md) §8，设计见
[DESIGN.md](DESIGN.md) 附录 C，跨包与 CLI 契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P59 续记。

## 8. P60 增补

P60 为 `shaper`/`prio` 增加可选 raw `drop_threshold`、为 `fair` 增加共享
`drop_threshold` 与既有 flow 的 `flow_drop_threshold`（整数 `0..limit`，默认 0
关闭）：`Enqueue` 在硬上限/超桶检查后按队列占用提前丢弃并返回
`queue.ResultAQMDropped`，记 `aqm_drop` 原因；`forward` 映射为 `DropAQM`/
`ErrAQMDropped` 并记录既有全局/接口 drop 与 `forward.drop(reason="aqm")`，
FIFO/DRR/严格优先级、`NextDeadline`、ECN 标记与关闭排空不变。配置见
[CONFIG.md](CONFIG.md) §9，设计见 [DESIGN.md](DESIGN.md) 附录 D，契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P60 续记。

## 9. P61 增补

P61 为有界 `fifo` 出口队列增加可选 raw `ecn_threshold` 与 `drop_threshold`
（整数 `0..limit`，默认 0 关闭），并把 ECN 改写统一到共享 `queue.MarkECN`：
成功出队时按排队包数（含将出队包）阈值把 ECT(0)/ECT(1) 标为 CE 并计入
`ECNMarks`；`Enqueue` 在关闭/空包/满队列硬检查后按占用阈值提前丢弃，返回
`queue.ResultAQMDropped` 并记 `aqm_drop`。阈值等于 `limit` 仍保留
`queue_full`/`ResultDropped`；默认 0、FIFO 顺序、`NextDeadline` 与 `Close`
排空回收不变，且 `Close` 丢弃不触发 ECN 标记。`forward` 复用既有
`DropAQM`/`ErrAQMDropped`/`forward.drop(reason="aqm")` 记账；CLI 打开设备前
校验非法 raw 并以 `stage=queue` 退出 1。配置见 [CONFIG.md](CONFIG.md) §10，
设计见 [DESIGN.md](DESIGN.md) 附录 E，契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P61 续记。

## 10. P62 增补

P62 为 FIFO AQM 增加可选 `drop_interval`（1..65535，默认 1）：`drop_threshold`
命中时按候选计数确定性采样丢弃（`aqm_drop`）或放行入队，放行包仍可按
`ecn_threshold` 在出队时标 CE；`drop_interval=1` 保持 P61 硬丢弃。见
[CONFIG.md](CONFIG.md) §11、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §11、
[benchmarks.md](benchmarks.md) §57。

## 11. P63 增补

P63 把 P62 的 FIFO AQM 采样旋钮推广到 `shaper`/`prio`/`fair`：三类队列均可
追加可选 `drop_interval`（1..65535，默认 1），`fair` 另有 per-flow 的
`flow_drop_interval`；阈值命中时按候选计数确定性采样丢弃（`aqm_drop`）或
放行入队，放行包仍可按 `ecn_threshold` 出队标 CE，默认 1 保持 P60 硬丢弃。
计数逻辑提取为共享 `queue.DropSampler`，`fifo` 委托同一实现且默认行为不变。
见 [CONFIG.md](CONFIG.md) §12、[DESIGN.md](DESIGN.md) 附录 G、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §15、[benchmarks.md](benchmarks.md)
§61。

## 12. P66 增补

P66 让 `forward.Engine` 的出口 owner 真正使用批量能力：队列实现
`queue.BatchDequeuer` 且设备 `BatchSize()>1` 时一次 `DequeueBatch` 由一次
`Device.Write` 写出，`collectEgress` 合并 `egressCh` 已排队包；`BatchSize()==1`
的后端仍逐包写。设备写失败/短写新增 `write_error` 丢弃原因（原先 `Run` 内
静默丢弃、同步 `Send` 误记 `queue_full`）。CLI 新增 `-stats-json`，在停止前
输出一行稳定 JSON 快照，且 `runDataplane` 现在真的注入 `stats.Collector`。
见 [CONFIG.md](CONFIG.md) §13、[api-contract.md](api-contract.md) §16、
[DESIGN.md](DESIGN.md) 附录 H、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §17、
[benchmarks.md](benchmarks.md) §62。

## 13. P67 增补

P67 落地真实 `conntrack.Table`（分片双向 key 表、TCP 状态机/超时、GC、容量
淘汰、`OnDelete`）与 NAT44（SNAT/DNAT、endpoint 模式、端口分配/耗尽、hairpin、
ICMP echo ID 重映射、校验和重写），并接入 `forward.Engine` 与 CLI 数据面
（`stage=nat` 启动前校验、`Run` GC、新增 `ct_invalid`/`nat_exhausted` 丢弃
原因、`-stats-json` 真实 conntrack/NAT 计数）。见
[CONFIG.md](CONFIG.md) §14、[api-contract.md](api-contract.md) §17、
[DESIGN.md](DESIGN.md) 附录 I、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §18、
[benchmarks.md](benchmarks.md) §63。

## 14. P68 增补

P68 落地真实 `internal/portmap`（`-L` 经 `tcpterm.Stack.Listen`、`-R` 经可选
`RemoteTransport`；声明式 reconcile、publish 最多尝试 3 次/`LastError`、
`MaxConns`、10s dial 超时、默认 5m 空闲超时、32 KiB 池化双向 relay 与半关闭、
`Status`/`Stats`、带 deadline 的幂等 `Close`），并把启用的 `direction: L`
接入 CLI 数据面：打开设备前校验 `port_map` 形状，启用 `R` 因无 nexus 传输以
`stage=portmap` 失败，启用 `L` 时构造 native TCP 栈与共享 `hostpath.Table`
注入 `forward.Engine`，native sink 复用 `engine.Send`，listener 注册到
hostpath 并纳入停止清理；`-stats-json` 的 `tcpterm` 段随之反映真实栈计数。
见 [CONFIG.md](CONFIG.md) §15、[api-contract.md](api-contract.md) §18、
[DESIGN.md](DESIGN.md) 附录 J、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §20、
[benchmarks.md](benchmarks.md) §65。

## 15. P69 增补：产品验收走查（并行线，编号接 main §14）

P69 产品验收并行线基于 `origin/main@928e1bf` 完成 CLI/配置/转发/AQM/IPv6
全链路走查，报告见 [acceptance/p69-par-acceptance.md](acceptance/p69-par-acceptance.md)。
实测 `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿，示例配置
校验与真实 TUN 生命周期/队列挂载/`-stats-json` 正常；走查记录 **1 项 P1、5 项
P2、1 项 P3**（无 P0），重点为省略可选 NAT `iface` 时静默绑定接口索引 0、
DNAT 0 端口与队列 `raw` 预检漏报、`tcp`/`log_level` 字段未被 CLI 数据面消费、
入口文档主体仍称 conntrack/NAT 为 stub、trace 持久化降级静默以及无 `ifaces`
时接口引用校验跳过。验收执行命令、复现配置与分级建议均见报告正文。

## 16. P69 增补

P69 新增可选常驻运行时观测端点：配置顶层 `metrics.enabled`/`metrics.listen`
（默认关闭、`127.0.0.1:9100`），启用后 `runDataplane` 在打开设备前绑定监听并
提供只读 `GET /metrics`（Prometheus 文本）与 `GET /debug/fwdstats`（与
`-stats-json` 同形的实时 JSON 快照）；绑定失败以 `stage=metrics` 退出 1，
停止时先关监听，禁用时启动/停止行与行为不变。见
[CONFIG.md](CONFIG.md) §16、[api-contract.md](api-contract.md) §19、
[DESIGN.md](DESIGN.md) 附录 K、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §22、
[benchmarks.md](benchmarks.md) §67。

## 17. P70 增补

P70 为 CLI 增加 `port_map` 的 `SIGHUP` 热重载：同一 `-config` 文件经
`config.Load` 严格校验且只允许 `port_map` 变化，随后经 `portmap.Manager.Apply`
声明式 reconcile 本地映射并同步 `hostpath` 监听集合；成功 stdout 追加
`fwdstack: configuration reloaded (port_map=N)`、trace `config.reload`，失败
stderr `fwdstack: config reload: ...`、trace `config.reload.error` 且现有映射继续
运行。Unix/Android 有效，Windows 无重载信号；启动时无启用 `L` 映射不能运行中
添加首个本地映射，`R` 仍受限于 nexus `RemoteTransport`。见
[CONFIG.md](CONFIG.md) §17、[api-contract.md](api-contract.md) §20、
[DESIGN.md](DESIGN.md) 附录 L、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §23、
[benchmarks.md](benchmarks.md) §68。

## 18. P71 增补

P71 修复省略 NAT `iface` 静默绑定接口 0 的 P1：`internal/nat` 新增
`AnyInterface = -1` 通配哨兵，SNAT/DNAT 省略 `iface` 时匹配任意接口，具体接口
规则优先于通配规则；`natConfigFromConfig` 对显式未知接口报错。`config.Validate`
收紧 NAT 0 端口/未指定地址与 `port_map` v4-mapped 等价重复 bind；CLI
`-check-config` 新增 `preflightConfig`，用真实队列工厂预检 `raw` 语义并聚合
错误，拒绝本构建不可用的启用 `R` 与 `tuncake`。见 [CONFIG.md](CONFIG.md) §18、
[api-contract.md](api-contract.md) §21、[DESIGN.md](DESIGN.md) 附录 M、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §24、[benchmarks.md](benchmarks.md) §69。

## 19. P72 增补

P72 把 `internal/portmap.Manager` 的 `Stats()`/`Status()` 接入 `stats.Collector`：
`stats.Report`（同时用于 `-stats-json` 与 `/debug/fwdstats`）新增 `portmap`
聚合计数与按 `id` 排序的 `portmap_mappings` 状态数组（空时 `[]`）；
`/metrics` 追加 portmap 聚合 counter/gauge 与逐映射 `listening/active/info`
样本。`runDataplane` 在 Apply 成功后注册 manager，仅有禁用映射时也保留非监听
状态；停止阶段先关闭 manager，退出快照中映射保留且 `listening=false`。见
[CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25、
[benchmarks.md](benchmarks.md) §70。

## 19. P73 增补

P73 增加 `fwdstack stats` 只读查询子命令：`-url <base-url>` 或 `-config <file>`
二选一，默认 GET `/debug/fwdstats` 并把 200 响应体原样写到 stdout，
`-prometheus` 改抓 `/metrics`，`-timeout` 默认 5s；`-config` 要求
`metrics.enabled: true` 并从 `metrics.listen` 推导本地查询 URL。用法/URL/参数
错误退出 2，配置、网络或非 200 响应退出 1且 stdout 为空。命令不改变启动/停止
行、`-stats-json`、数据面热路径或 trace 事件。见
[CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25、
[benchmarks.md](benchmarks.md) §70。

## 19. P73 增补：并行验收走查（编号接 main §18）

P73 产品验收并行线基于 `origin/main@4ca9306`（含 P68 portmap、P69 常驻指标
端点、P70 SIGHUP `port_map` 热重载）完成全链路走查，报告见
[acceptance/p73-par-acceptance.md](acceptance/p73-par-acceptance.md)。
`go build ./...`、`go vet ./...` 通过；`go test ./... -count=1` 首跑出现 1 项
性能门禁红（`UDPLocalDeliverIPv6` 2528.00 ns/op 对预算 2436.50），串行复核与
最终全量串行复跑均全绿。真实双 TUN 生命周期、常驻 `/metrics` 与
`/debug/fwdstats`、指标绑定失败 `stage=metrics`、SIGHUP 有效 reconcile 与不可变
字段/坏 YAML/无启动 `L`/`R` 重载拒绝、trace 事件与 `-stats-json` 均实测通过；
`trace-query-smoke.sh`、`chaos-drill.sh`、`smoke-xplat.sh` PASS。走查记录
**1 项 P1、3 项 P2、1 项 P3**（无 P0）：遗留 P69-01 NAT 省略 `iface` 静默绑定
索引 0、`-check-config` 仍漏报队列 raw 与 DNAT 0 端口、trace 降级静默、无
`ifaces` 时队列计数不一致，以及入口文档/示例注释仍称 port_map/conntrack/NAT
未接入。执行命令、实测数值与分级建议见报告正文。

## 20. P73 增补：`port_map` 的 `unix:` 目标

P73 扩展 `port_map[].target`：除 `host:port` 外还接受
`unix:/absolute/path`（前缀大小写不敏感、路径非空/绝对/无 NUL 或控制字符且
≤107 字节），由新共享包 `internal/porttarget` 在配置校验、CLI 形状检查与
portmap 拨号路径统一解析。`config.Load`/`-check-config` 对非法 target 返回
`port_map[i].target` 聚合错误并在打开设备前失败；`SIGHUP` 重载复用同一路径。
每个被接受的映射连接按目标以 `unix` network 拨号，失败计 `Errors` 并写
`LastError`；Unix socket 不要求在启动时存在。方向 `R`、nexus 服务名、UDP 映射
与 `unix:` 目标的独立基准仍不在本轮范围；无新增配置字段/flag/依赖/trace
事件，无新增独立基准（`docs/benchmarks.md` §71）。见
[CONFIG.md](CONFIG.md) §20、[api-contract.md](api-contract.md) §23、
[DESIGN.md](DESIGN.md) 附录 O、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §26。

## 19. P74 增补

P74 让 `log_level` 真正驱动 CLI 诊断 logger（新增 stdlib-only
`internal/logging`，输出 `fwdstack: <level>: <message>` 到 stderr）：`debug` 输出
启动/路由/队列/接口/portmap/metrics/信号/停止阶段记录，默认 `info` 正常生命周期
stderr 仍为空，`warn`/`error` 逐级过滤；stdout 生命周期行与致命错误格式/退出码
不变。trace 持久化降级（启动探针失败或运行期每秒健康检查失败）输出一次
`fwdstack: warn: trace persistence degraded: ...`，启动行仅在降级时追加
`trace_degraded=true`；运行期降级后 `Close()` 不再返回存储错误。见
[CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[TRACE.md](TRACE.md) P74、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25、[benchmarks.md](benchmarks.md) §70。

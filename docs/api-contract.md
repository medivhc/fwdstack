# 核心 API 契约（CLI / 配置库）

> 状态：P31 落地（2026-12-13）。P31 在 `origin/main@b4a1170` 上把分散在
> `cmd/fwdstack/cli_contract_test.go` 与 `internal/config` 的断言收敛成一张
> 可按 ID 引用的端点表，并补齐此前未固定的结构约束。本文是该表的文字版；
> `cmd/fwdstack/api_contract_test.go` 是可执行版，二者必须同步修改。
> P42 在 §11 增补 IPv6 数据面契约套件的交叉入口与计数；P48 扩到 29 个端点
> （19 个进程级 E01–E19 + 10 个库级 L01–L10），并补 CLI 数据面 trace/路由契约入口。

## 1. 范围与稳定性承诺

fwdstack 目前没有 HTTP 管理端点、指标端点或 gRPC 服务；`stats.Collector`
已可在库级采集快照，但尚未暴露为运维端点。因此“核心 API”指两类已经对调用方
可见的接口：

1. **进程级端点**：`cmd/fwdstack` 的命令行调用。运维脚本、systemd unit、发布
   验收脚本依赖它的退出码、输出流向和稳定消息。
2. **库级端点**：`internal/config`、`internal/platform` 与 `internal/version`
   的公开函数。`internal/` 不构成模块外的 Go API，但仓库内所有命令、测试与
   后续 daemon 都通过这些入口读取配置和平台信息。

本文固定 **29 个端点**：19 个进程级（E01–E19）与 10 个库级（L01–L10）。每个
端点有稳定 ID、固定输入、确定性的 stdout/stderr 归属和退出码。以下变化视为
破坏性变更，必须走 §8 的流程：

- 删除或重命名端点 ID；
- 改变某个端点的退出码，或把成功输出从 stdout 移到 stderr（反向亦然）；
- 删除调用方可以匹配的稳定子串；
- 改变配置文档的严格性、默认值或 4 MiB 上限；
- 改变 `platform-info` 的字段集合或 `version.Full()` 的格式。

新增端点、新增配置字段、新增 `platform-info` 字段属于兼容变更；新增字段必须
同时更新本文与契约测试。

## 2. 进程级端点（CLI）

调用形式为 `fwdstack <args>`；测试通过 `run(args, stdout, stderr)` 直接执行，
不启动长期数据面、不需要 root 或 TUN。`<valid>` 指包含
`ifaces: [{name: tun0}]` 的合法配置；`<invalid>` 指至少含一个校验错误的配置；
`<daemon>` 指不含接口的合法配置，配合 `-run-for` 可做有界生命周期测试。

| ID | 调用 | 退出码 | stdout | stderr | 固定契约 | 测试 |
|---|---|---:|---|---|---|---|
| E01 | `-h` | 0 | 空 | usage + flags | 短帮助；stdout 保持空，便于 `fwdstack -h >/dev/null` 后只读 stderr | `E01-help-short` |
| E02 | `--help` | 0 | 空 | usage | 长帮助与 E01 等价，包含 `platform-info` 入口 | `E02-help-long` |
| E03 | `-version` | 0 | `fwdstack <version> (commit <sha>, built <time>)` | 空 | 单行；与 `version.Full()` 完全一致，不附加颜色或时间戳 | `E03-version` |
| E04 | `-platform-info` | 0 | 9 个 `key=value` 行 | 空 | 字段与取值见 §6；每键恰好出现一次 | `E04-platform-info` |
| E05 | `-config <valid> -check-config` | 0 | `fwdstack: configuration OK (<path>)` | 空 | 恰好一行；路径原样回显 | `E05-check-config-valid` |
| E06 | `-config <invalid> -check-config` | 1 | 空 | `fwdstack: config <path>: invalid configuration:` + 每条问题 | 聚合报告全部问题，每条 `  - field: detail`；`log_level`/`nat.mode`/`tcp.max_conns` 各出现一次 | `E06-check-config-invalid` |
| E07 | `-config <valid> -print-config` | 0 | 生效配置 YAML | 空 | 输出可被 `config.Parse` 重新读取；重复执行逐字节一致；默认值与 iface 默认 MTU 已填充 | `E07-print-config` |
| E08 | `-config <daemon> -run-for=1ms` | 0 | `fwdstack: data plane started (...)` + `fwdstack: data plane stopped (run_for_elapsed)` | 空 | 有界启动生命周期：校验配置、初始化 trace、安装路由、构造配置的 FIFO/`shaper`/`fair`/`prio` 出口队列、打开接口、装配 `forward.Engine` 与 UDP mux/ICMP，到期后逆序关闭并刷新 trace；启动行固定包含 `forwarding=udp`（P53 起含 `queues=N`） | `E08-default-mode-starts-daemon` |
| E09 | `-check-config`（无 `-config`） | 2 | 空 | `fwdstack: -config is required with -check-config or -print-config` | 用法错误；不读取 stdin、不猜默认路径 | `E09-missing-config-flag` |
| E10 | `-nope` | 2 | 空 | `flag provided but not defined: -nope` + usage | 未知 flag 一律失败，不做前缀/缩写匹配 | `E10-unknown-flag` |
| E11 | `-version extra` | 2 | 空 | `fwdstack: unexpected argument "extra"` + usage | 不接受位置参数；即使前面的 flag 可独立成功也先拒绝 | `E11-positional-argument` |
| E12 | `-config <valid> -check-config -print-config` | 2 | 空 | `fwdstack: -check-config and -print-config are mutually exclusive` | 模式互斥，不执行任一模式 | `E12-exclusive-modes` |
| E13 | `-config <missing> -check-config` | 1 | 空 | 含 `no such file or directory` | 文件错误归入退出码 1（运行期失败），不是用法错误 | `E13-missing-file` |
| E14 | `-config <4 MiB+1> -check-config` | 1 | 空 | 含 `limit is 4194304` | 上限在 Parse 前按文件大小和受限读取双重检查 | `E14-oversized-file` |
| E15 | 无参数 | 2 | 空 | `usage: fwdstack` | 无参数不启动、不读取任何文件，打印 usage 到 stderr | `E15-no-arguments` |
| E16 | `-config <missing> -run-for=-1s` | 2 | 空 | `fwdstack: -run-for must be >= 0` | 负数时长是用法错误，先于读取配置判定；恰好一行，不打印 usage | `E16-negative-run-for` |
| E17 | `-config <missing> -run-for=1s -check-config` | 2 | 空 | `fwdstack: -run-for is only valid when starting the data plane` | `-run-for` 只允许默认数据面模式；先于读取配置与执行检查判定；恰好一行 | `E17-run-for-with-check-config` |
| E18 | `-config <missing> -run-for=1s -print-config` | 2 | 空 | `fwdstack: -run-for is only valid when starting the data plane` | 与 E17 同一组合错误，`-print-config` 同样拒绝；恰好一行 | `E18-run-for-with-print-config` |
| E19 | `-print-config`（无 `-config`） | 2 | 空 | `fwdstack: -config is required with -check-config or -print-config` | 与 E09 同一缺参规则；stdout 空、不读取 stdin、恰好一行 | `E19-print-config-requires-config` |

通用输出规则：成功载荷只写 stdout；诊断、usage、校验错误只写 stderr；错误行
以 `fwdstack: ` 开头；输出不含 ANSI 颜色、时间戳或随机前缀，脚本可稳定匹配。
`-h`/`--help` 是唯一“成功但写 stderr”的端点，因为 Go `flag` 的 usage 语义如
此，且 E01/E02 明确固定了该流向。

## 3. 库级端点

`internal/` 包不承诺模块外 semver；这里的“固定”指仓库内调用方可以依赖的
行为，以及 CLI 端点所依赖的同一套语义。

| ID | 入口 | 固定契约 | 测试 |
|---|---|---|---|
| L01 | `config.Default()` | 返回可直接 `Validate()` 的完整默认值：`log_level=info`、`trace_path=./out/trace.ndjson`、`trace=false`、NAT `endpoint-dependent` + `1024..65535` 且默认关闭、TCP `max_conns=1024`、收发缓冲各 1 MiB、`cubic`、idle 10m、grace 5s、ICMP `100/100`、conntrack `65536` + 1s GC + `tcp_loose=true`、`DefaultMTU=1500`、`DefaultQueueLimit=10240` | `L01-default-invariants` |
| L02 | `config.Parse([]byte)` 空文档 | 空串、仅注释、单个 `---`、`null` 都等价于 `Default()`，不报错 | `L02-parse-empty-document-is-defaults` |
| L03 | `config.Parse` 归一化 | 枚举大小写不敏感并在加载后归一化（`log_level`、`nat.mode`、`tcp.congestion`、`dnat.proto`、`port_map.proto/direction`、`ifaces[].queue`、`queues[].kind`）；省略字段保留默认值；`ifaces[].mtu=0` 落为 1500 | `L03-parse-normalizes-and-defaults` |
| L04 | `config.Parse` JSON | YAML 1.2 是 JSON 超集，`{"tcp":{"max_conns":64}}` 可解析并与 YAML 走同一套默认值/校验 | `L04-parse-json-subset` |
| L05 | `config.Parse` 严格性 | 未知字段、多个 YAML 文档、语法错误一律返回错误；错误信息包含字段名或 `multiple YAML documents are not supported` | `L05-parse-rejects-unknown-and-multi-doc` |
| L06 | `config.Parse` 大小上限 | 文档超过 4 MiB（`4194304` 字节）在解码前拒绝，错误含 `limit` | `L06-parse-size-limit` |
| L07 | `config.Load(path)` | 空/空白路径、目录、缺失文件、超过 4 MiB 的文件分别返回可匹配的错误；不跟随特殊文件无限读取 | `L07-load-path-contract` |
| L08 | `config.Write` / `config.Marshal` | 相同配置重复写入逐字节一致；`Parse(Write(cfg))` 与 `cfg` 深等价；`Marshal` 结果同样可重新解析为 `cfg` | `L08-write-round-trip` |
| L09 | `platform.Current()` | `GOOS/GOARCH` 等于 `runtime`；`TUNBackend`、`Privileges` 非空；`ConfigDir`/`StateDir` 为绝对路径；`ShutdownSignals` 非空且不重复；非 Windows 平台包含 SIGTERM（`terminated`） | `L09-platform-current` |
| L10 | `version.Full()` | 匹配 `^\S+ \(commit \S+, built \S+\)$`，包含 `version.Version`；源码构建为 `0.7.0-dev (commit none, built unknown)`，发布构建由 ldflags 注入 | `L10-version-full` |

## 4. 退出码与错误模型

| 退出码 | 语义 | 典型端点 |
|---:|---|---|
| 0 | 请求成功完成（含 `-h`/`--help` 与正常停止的数据面） | E01–E05、E07、E08 |
| 1 | 输入已给出但处理失败：文件不可读、解析/校验失败、trace/路由/接口启动失败或关闭失败 | E06、E13、E14 |
| 2 | 用法错误：缺参数、未知 flag、位置参数、互斥模式、`-run-for` 取值或模式组合非法 | E09–E12、E15–E19 |

错误对象不使用 panic 传递；`config.ValidationError` 聚合全部问题，CLI 只做
前缀和换行格式化。调用方可以匹配 `fwdstack: ` 前缀、`invalid configuration`
以及字段名，但不应解析具体自然语言句子。

## 5. 配置文档契约

- 格式为 YAML；JSON 文档同样接受。UTF-8，最大 4 MiB。
- 仅接受单个文档；`---` 分隔的多文档被拒绝。
- 未知字段被拒绝（`KnownFields(true)`），避免拼写错误静默生效。
- 以 `config.Default()` 为底，文档覆盖出现的字段；省略字段保留默认值。
- 枚举归一化后再校验，因此 `WARN`、`RENO`、`ENDPOINT-INDEPENDENT` 可用。
- `time.Duration` 使用 Go 字符串（`500ms`、`2s`、`5m`、`120h`）。
- “0 表示默认值”的字段（`ifaces[].mtu`、`queues[].limit`、`nat.port_min`、
  `nat.port_max`）显式写 0 与省略等价；`icmp.burst` 是例外，显式 0 才从
  `icmp.rate` 推导。
- `-print-config` 的输出是自包含的有效配置，可直接作为下一次输入。

字段级语义与示例见 [CONFIG.md](CONFIG.md)。

## 6. `platform-info` 字段

| 字段 | 取值 | 说明 |
|---|---|---|
| `goos` | `runtime.GOOS` | 构建目标操作系统 |
| `goarch` | `runtime.GOARCH` | 构建目标架构 |
| `cgo` | `true`/`false` | 是否启用 cgo；发布冒烟要求 `false` |
| `tun_backend` | 非空字符串 | Linux TUN、Wintun、VpnService 或 build-only 后端 |
| `vnet_hdr` | `true`/`false` | 该后端是否支持 virtio-net header |
| `privileges` | 非空字符串 | 创建/配置设备的权限提示 |
| `config_dir` | 绝对路径 | `FWDSTACK_CONFIG_DIR` 或平台默认 |
| `state_dir` | 绝对路径 | `FWDSTACK_STATE_DIR` 或平台默认 |
| `shutdown_signals` | 逗号分隔、非空、不重复 | Unix 含 `interrupt,terminated`；Windows 仅 `interrupt` |

字段顺序当前固定为上述顺序，但调用方应按键解析，不依赖行号。

## 7. 并发与可重入

`run()` 把所有 flag 状态放在调用栈内，不使用包级变量；不同端点可以在同一进程
内并发调用。`TestCoreAPIEndpointsAreConcurrencySafe` 以 4 轮 × 8 个端点的并发
混合负载对比串行基线，要求退出码和 stdout/stderr 逐字节一致。库级入口只读取
环境变量和文件，不修改全局状态；`config.Write` 对同一输入是确定性的。

## 8. 变更流程

1. 新增端点：分配下一个稳定 ID，补 `cmd/fwdstack/api_contract_test.go` 的表项
   和本文对应行；同一提交内完成。
2. 修改既有端点：先确认是否属于 §1 的破坏性变更。破坏性变更必须提升主版本
   （或在本项目 1.0 前于 CHANGELOG 明确标注并给出替代端点），且不得静默改变
   流向或退出码。
3. 新增 `platform-info` 字段：更新 §6、`E04` 的键集合断言与
   `docs/xplat-smoke.md` 的字段检查。
4. 文档与测试同时评审；只改其一视为未完成。

## 9. 非目标

- 不定义 HTTP/REST、gRPC、Unix socket 或指标端点；运行时观测尚未实现。
- 不承诺 `internal/` 包可被模块外导入，也不为其提供语义化版本。
- 不把“配置校验通过”表述为“具备完整 NAT 网关能力”：E08 已启动基础数据面
  （IPv4/IPv6 路由转发、UDP mux、ICMP）并固定输出 `forwarding=udp`；P53 起
  CLI 按配置自动挂载 FIFO/`shaper`/`fair`/`prio` 出口队列并输出 `queues=N`，
  P57 起 `prio` 的 `ecn_threshold`、P58 起 `fair` 的 `ecn_threshold`/
  `flow_ecn_threshold` 可在出队时做阈值 ECN 标记，但队列内部统计与
  conntrack/NAT44/portmap 仍不是端点契约范围。
- 不覆盖真实 TUN、权限、跨平台二进制执行；这些见
  [xplat-smoke.md](xplat-smoke.md) 与 [E2E.md](E2E.md)。

## 10. 验证

```sh
# 29 个端点（19 CLI + 10 库级），逐 ID 输出 PASS
go test ./cmd/fwdstack -run '^TestCoreAPI' -count=1 -v

# CLI 数据面生命周期、trace 与路由字段映射（P47/P48）
go test ./cmd/fwdstack -run '^TestContractDataplane' -count=1 -v

# 并发混合负载
go test ./cmd/fwdstack -run '^TestCoreAPIEndpointsAreConcurrencySafe$' -count=1 -race

# 配置库自身的完整契约与门禁
go test ./internal/config ./cmd/fwdstack -count=1
```

Linux/amd64、go1.23.1 本机实跑：19/19 进程级、10/10 库级通过；完整
`go test ./...` 通过。其他平台由交叉编译和
[PLATFORMS.md](PLATFORMS.md) 中的目标平台冒烟覆盖。

## 11. 数据面契约交叉引用

本文的 29 个端点不包含 IP/ICMP/UDP/TCP 算子级契约；后者由
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 维护。P42 复核后的 IPv6 入口：

| 套件 | 用例/target | 目标叶子 | 命令 |
|---|---:|---:|---|
| IPv6 协议矩阵 | 19 | 76 | `go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v` |
| IPv6 三层转发 | 6 | 24 | `go test ./internal/contracts -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v` |
| IPv6 扩展头 | 14 | 56 | `go test ./internal/contracts -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v` |

三套用例都在 linux/darwin/android/windows 四套 target 上执行，并要求归一化
签名逐字节一致；逐平台状态、未原生验证项与每次扩充记录见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.9–§3.15。CLI 数据面生命周期在
E08 之外另有失败/清理边界契约（P47，`go test ./cmd/fwdstack -run
'^TestContractDataplane' -count=1 -v`），记录在
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.16；trace 内存/降级回退与路由
字段映射契约（P48，同一测试入口）记录在 §3.17。新增或修改数据面用例
不改变本文 §1 的 29 个 API 端点，但必须同步契约矩阵与本表计数。

## 12. P59 数据面补充

P59 起 CLI 对 `kind: shaper` 队列额外接受可选 raw `ecn_threshold`（整数
`0..limit`，默认 0 关闭），用于成功出队前的阈值 ECN 标记；字段合法且运行时
构造成功时 `queue.attach(kind=shaper)` 与既有启动行 `queues=N` 语义不变，
非法值（负数、非整数、超 `limit`）仍在打开设备前以退出码 1/`stage=queue`
失败且不产生 `iface.open`/`queue.attach`。本文 §1 的 29 个 CLI 端点与
§10 的 10 个库级端点定义不变；详细跨包契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P59 续记。

## 13. P60 数据面补充

P60 起 CLI 对 `kind: shaper`/`kind: prio` 队列额外接受可选 raw
`drop_threshold`，对 `kind: fair` 接受共享 `drop_threshold` 与既有 flow 的
`flow_drop_threshold`（均为整数 `0..limit`，默认 0 关闭）；合法挂载仍输出
`queue.attach` 与 `queues=N`，非法值（负数、非整数、空值或超 `limit`）仍在
打开设备前以退出码 1/`stage=queue` 失败且不产生 `iface.open`/`queue.attach`。
AQM 丢弃通过新增 `queue.ResultAQMDropped`/`forward.ErrAQMDropped` 与既有
`forward.DropAQM` 暴露，直连 `Ingest` 仍返回 `VerdictDrop`，`forward.drop`
trace 原因 `aqm`；本文 §1 的 29 个 CLI 端点与 §10 的 10 个库级端点定义不变。
详细跨包契约见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P60 续记。

## 14. P61 数据面补充

P61 起 CLI 对 `kind: fifo` 队列额外接受可选 raw `ecn_threshold` 与
`drop_threshold`（均为整数 `0..limit`，默认 0 关闭）；合法挂载仍输出
`queue.attach(kind=fifo,limit=...)` 与 `queues=N`，非法值（负数、非整数、
空值、超 `limit`、未知/重复/空键）在打开设备前以退出码 1/`stage=queue`
失败且不产生 `iface.open`/`queue.attach`。FIFO 成功出队按阈值标记 ECN 并
透出 `ECNMarks`；`ResultAQMDropped` 复用 `forward.ErrAQMDropped` 与既有
`forward.DropAQM`（`forward.drop` 原因 `aqm`），直连 `Ingest` 仍返回
`VerdictDrop`；本文 §1 的 29 个 CLI 端点与 §10 的 10 个库级端点定义不变。
详细跨包契约见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P61 续记。

## 15. P63 数据面补充

P63 起 CLI 对 `kind: shaper`/`prio`/`fair` 队列额外接受可选 raw
`drop_interval`，`fair` 另接受 `flow_drop_interval`（均为整数 `1..65535`、
默认 1）；合法挂载仍输出 `queue.attach(kind=…,limit=…)` 与 `queues=N`，非法
值（`0`、负数、`>65535`、非整数、空值、未知/重复/空键）在打开设备前以退出
码 1/`stage=queue` 失败且不产生 `iface.open`/`queue.attach`。采样丢弃仍复用
`forward.ErrAQMDropped` 与既有 `forward.DropAQM`（`forward.drop` 原因
`aqm`），直连 `Ingest` 返回 `VerdictDrop`，`Send`/`SendUDP` 返回
`ErrAQMDropped`（非 `ErrEgressFull`）；`fifo` 的 `drop_interval` 语义不变。
本文 §1 的 29 个 CLI 端点与 §10 的 10 个库级端点定义不变。详细跨包契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §15。

## 16. P66 数据面补充：`-stats-json` 运行时统计快照

> 追加节：不改既有 §1–§15。§1 曾记录“fwdstack 目前没有指标端点”，§2 的
> E01–E19 表也不含运行时统计出口；P66 起新增一个**有界生命周期结束时**输出的
> JSON 快照，仍是 CLI 端点而不是常驻 HTTP/metrics 服务。

| ID | 调用 | 退出码 | stdout | 固定契约 |
|---|---|---:|---|
| E20 | `-config <daemon> -run-for=1ms -stats-json` | 0 | 启动行 + 一行 JSON + 停止行 | 恰好 3 行；JSON 在停止行之前，以 `\n` 结尾，可被 `encoding/json` 解码为 `stats.Report` |
| E21 | `-config <valid> -check-config -stats-json` | 2 | 空 | stderr `fwdstack: -stats-json is only valid when starting the data plane`；不执行检查 |
| E22 | `-config <valid> -print-config -stats-json` | 2 | 空 | 同 E21 的一条错误；stdout 保持空 |

`stats.Report` 的稳定键（脚本可依赖）：

```json
{"uptime_ms":0,"global":{"packets":0,"bytes":0,"drops":0,"ecn_marks":0},
 "ifaces":{},"queues":{},
 "conntrack":{"entries":0,"max_entries":0,"inserts":0,"evictions":0,
   "gc_deleted":0,"lookup_hit":0,"lookup_miss":0,"invalid":0,"create_failed":0},
 "nat":{"snat_allocs":0,"snat_failures":0,"dnat_allocs":0,"dnat_failures":0,
   "port_exhausted":0,"rewrites":0},
 "tcpterm":{"conns":0,"accepted":0,"dialed":0,"injected":0,"inject_drops":0,
   "outbound":0,"handshake_err":0,"retransmits":0,"recovered":0,"dropped":0,
   "rate_limited":0,"idle_timeouts":0,"resets":0,"graceful_closed":0}}
```

- `ifaces`/`queues` 的键是十进制字符串形式的接口索引（`"0"`、`"12"`），不是
  JSON 数组；没有对应接口或队列时是空对象 `{}` 而不是 `null`。
- `queues.<id>.reason` 是丢弃原因到计数的对象，从未丢弃时为 `null`；键名与
  `queue.Stats.Reason` 一致（`queue_full`/`aqm_drop`/`exceeds_burst`/
  `flow_full`/`flow_table_full`/`nil_buffer`/`closed`）。
- 队列延迟是浮点毫秒（`delay_p50_ms`/`delay_p99_ms`），不是 Go duration。
- conntrack 不含内部 256 项 `PerProto` 数组；需要按协议统计时应扩展本契约而不是
  泄漏内部结构。
- 新增丢弃原因 `write_error`（`forward.DropWriteError`）：设备写失败或短写。
  它与 `queue_full` 分开，脚本不应把两者合并。

## 17. P67 数据面补充：conntrack/NAT44 依赖与丢弃原因

> 追加节：不改既有 §1–§16。§16 记录 `conntrack`/`nat` 的 JSON 段此前结构性
> 为零；P67 起 `forward.Engine` 可通过 `Dependencies.Conntrack` 与
> `Dependencies.NAT` 使用真实实现，CLI 已按配置注入。

库级接口：

- `conntrack.New(cfg conntrack.Config, clk clock.Clock) conntrack.Table`：
  `Config` 字段 `MaxEntries`/`Buckets`/`GCInterval`/`TCPLoose`/`TCPLiberal`/
  `EstablishedTimeout`/`OnDelete`；`Table` 方法 `Lookup`/`Create`/`Update`/
  `Delete`/`GC`/`Stats`/`Close`。零值/关闭表的语义见 `docs/CONTRACT-MATRIX.md`
  §18。
- `nat.New(cfg nat.Config, clk clock.Clock) *nat.NAT`：`Config` 字段
  `Enabled`/`Mode`/`SNAT`/`DNAT`/`PortMin`/`PortMax`/`Hairpin`/
  `InterfaceAddrs`；方法 `ApplyDNAT`/`ApplySNAT`/`Release`/`RewriteForward`/
  `RewriteReply`/`Stats`/`Enabled`。包级 `nat.RewriteForward`/`RewriteReply`
  保持无状态 helper 语义（nil 参数返回 `nat.ErrInvalid`，无翻译 no-op）。
- `forward.New(cfg, Dependencies{...})` 新增使用 `Conntrack conntrack.Table`
  与 `NAT *nat.NAT`：`NAT` 只在 `Conntrack != nil` 时随流应用；若要 SNAT 端口
  随表项释放，调用方需把 `nat.Release` 挂到 `conntrack.Config.OnDelete`。引擎
  `Close` 不关闭 conntrack（所有权在调用方/CLI）。

新增 `forward.drop` 原因（`reason` 字段，见 `docs/TRACE.md` P67）：

| 名称 | 常量 | 含义 |
|---|---|---|
| `ct_invalid` | `forward.DropCTInvalid` | TCP 状态机拒绝（空 flags/SYN+FIN/SYN+RST/非 loose 的乱序 ACK 等） |
| `nat_exhausted` | `forward.DropNATExhausted` | SNAT 无可用地址/端口（或 ICMP echo identifier 范围耗尽） |

既有 `ttl`、`malformed`、`ct_limit`、`no_route` 继续复用；新流在 `ttl`/
`no_route`/`ct_invalid` 路径不分配端口、不插入表项。`ct_limit` 仅当表满且所有
表项都被 pin 住或标记 dying 时出现（正常容量满会淘汰最旧表项并计入
`evictions`）。

CLI：

- 非法 NAT 映射在 `OpenDevice` 之前以退出码 1、`stage=nat` 失败，stderr 含
  具体字段名（如 `nat.mode: unsupported mode "magic"`）。
- `-stats-json` 中 `conntrack` 与 `nat` 字段名不变（§16），数值来自真实
  `Table.Stats()`/`NAT.Stats()`；进程停止时 conntrack `Close` 会清空
  `entries`，因此退出时 `entries` 通常为 0，而 `inserts`/`lookup_hit`/
  `snat_allocs`/`rewrites` 保留累计值。

## 18. P68 数据面补充：portmap `Manager` 与 `port_map` CLI 边界

> 追加节：不改 §1–§17 的端点编号、退出码或输出流向。P68 不新增 CLI flag、
> 不新增进程级端点、不删除配置字段。

### 18.1 `internal/portmap` 库级语义

- `NewManager(cfg, st, d, pub, rt ...RemoteTransport) Manager`：第五个参数为
  可选变参，旧的四参调用保持兼容。`d == nil` 回退到 `net.Dialer`；`st` 仅
  `-L` 需要，`rt` 仅 `-R` 需要，缺失时 `Apply` 返回 `ErrMissingDependency`。
- `Manager` 接口新增 `Stats() Stats`（`Accepts`/`Dialed`/`Active`/`Bytes`/
  `Errors`/`Rejected`），`Status() []Status` 按 `Spec.ID` 排序并保留
  `Spec`/`Listening`/`Active`/`LastError`；`Close` 后 `Apply` 返回
  `ErrClosed`，`Close` 重复调用返回 `nil`。
- `Apply(ctx, specs)` 先归一化并校验全部 spec（`id` 非空唯一、`direction`
  为 L/R、`proto` 为空或 `tcp`、`bind` 合法且端口非 0、同 direction+bind
  不重复（含禁用条目）、`target` 为 `host:port` 且端口 1..65535、idle/max
  非负），任一项非法返回 `ErrInvalidSpec`（`errors.Join` 聚合）且不改动现有
  状态。合法声明式 reconcile：新增/更新/禁用/删除；同方向同 bind 的
  target/参数变更原地发布更新且不重建 listener，bind 或方向改变时先建新
  listener 再关旧；`Publish` 最多尝试 3 次（间隔 10ms，遵守 `ctx`），失败
  关闭新 listener 并记录 `LastError`。
- 生命周期：accept 后按 `MaxConns` 拒绝超限连接（计入 `Rejected`，不 dial）；
  dial 超时 10s；转发采用 32 KiB 池化 buffer，传播 `CloseWrite`/`CloseRead`
  半关闭；`IdleTimeout <= 0` 使用默认 5 分钟，空闲超时关闭两侧并计入
  `Errors`；`Bytes` 为双向字节合计。listener 出现非超时的 accept 错误时
  `Listening=false` 并保留 `LastError`。
- `Close(ctx)` 停止 listener、`Unpublish`、等待活跃连接排空；`ctx` 到期强制
  关闭并计错误且返回 `ctx.Err()`。

### 18.2 CLI `port_map:` 行为

- 打开设备前由 `portMapSpecsFromConfig` 校验条目形状；非法条目退出码 1、
  `stage=portmap`、stderr 含 `port_map[i].<field>`，不写 `iface.open`/启动行。
- 启用的 `direction: R` 因缺少 nexus `RemoteTransport` 在打开设备前以
  `stage=portmap` 失败；`enabled: false` 的 `R` 不阻止启动。
- 启用的 `L` 启用 native TCP 终结栈 + 共享 `hostpath.Table`：
  `forward.Dependencies.HostPath/TCPTerm` 被注入，native sink 调用
  `engine.Send`，映射 listener 注册到 hostpath；停止顺序为关闭设备 →
  `portMgr.Close` → `engine.Close` → `tcpStack.Close` → `ct.Close`。
- `-stats-json` 的字段集合与含义不变（§16）；`tcpterm` 段现在反映真实
  native 栈计数。portmap 自身的 `Status`/`Stats` 目前只通过 Go API 暴露，
  未加入命令行 JSON 或新端点。
- 既有退出码、stdout/stderr 归属、`forwarding=udp` 启动行和无 trace 时的
  输出契约均不变；`-L` 数据面流量仍先经 `hostpath` 本地 TCP 判定进入
  `tcpterm`，不进入 conntrack/NAT。

## 19. P69 常驻 HTTP 观测端点（`metrics:`）

> 追加节：不改既有 §1–§18。§1/§9 记录的“没有指标端点”是 P69 之前的状态；
> P69 起默认关闭的 `metrics:` 配置在数据面运行期间提供只读 HTTP 端点。
> §2 的 E01–E19 与 §16 的 E20–E22（`-stats-json` 停止时输出）定义不变；
> 新增服务级端点使用独立 ID 空间 `H01`–`H05`（仅 `metrics.enabled: true`
> 时存在），不改变既有 29 个进程级/库级契约。

配置契约（顶层 `metrics:`）：

| 字段 | 类型 | 默认 | 固定行为 |
|---|---|---|---|
| `metrics.enabled` | bool | `false` | `true` 时 `runDataplane` 在安装路由/打开任何 TUN 前绑定监听并启动 HTTP server；`false` 时不监听、不新增 goroutine、启动/停止行与 P69 前逐字节一致 |
| `metrics.listen` | string | `127.0.0.1:9100` | 去除首尾空白；省略/空串落为默认值；`host:port` 格式，端口 `1..65535` 十进制整数，host 不含空白、≤253 字节，禁 NUL；非法返回 `*config.ValidationError` 且问题前缀 `metrics.listen:`；`-check-config` 退出 1 |

端点表：

| ID | 方法与路径 | 启用前提 | 成功响应 | 固定契约 | 测试 |
|---|---|---|---|---|---|
| H01 | `GET /debug/fwdstats` | `metrics.enabled: true` 且监听绑定成功 | 200，`Content-Type: application/json`，`Cache-Control: no-store`，`X-Content-Type-Options: nosniff`，body 为一行紧凑 JSON + `\n` | body 可解码为 `stats.Report` 且与 §16 的 JSON 形状/键名/单位完全一致（`ifaces`/`queues` 键为十进制字符串、reason 无丢弃时为 `null`、延迟与 `uptime_ms` 为毫秒）；每次请求取实时快照，运行中可重复抓取 | `TestFwdStatsEndpointMatchesSnapshotJSON`、`TestRunDataplaneMetricsEndpointLive` |
| H02 | `GET /metrics` | 同上 | 200，`Content-Type: text/plain; version=0.0.4; charset=utf-8`，同 H01 的缓存/安全头，body 为 Prometheus 文本 + `\n` | metric 前缀 `fwdstack_`，固定 family 顺序（全局→接口 id 升序→队列 id 升序→conntrack→NAT→tcpterm），每 family 配对 `# HELP`/`# TYPE`；对队列 reason 输出 `fwdstack_queue_drops_by_reason_total{iface="<id>",reason="<key>"}`；uptime/延迟单位为**秒**（6 位小数），负 gauge 钳 0；每次抓取同一快照 | `TestMetricsEndpointPrometheusFormat`、`TestContractMetricsConfigToLiveEndpoints` |
| H03 | `HEAD /debug/fwdstats`、`HEAD /metrics` | 同上 | 200，头与 `Content-Length` 同 GET，body 为空 | 与 GET 同一快照投影路径；不得写 body | `TestHandlerHeadHasHeadersButNoBody` |
| H04 | 对 H01/H02 路径使用非 GET/HEAD 方法 | 同上 | 405，`Allow: GET, HEAD`，body `method not allowed` | 端点只读；不修改计数器/队列/转发或 trace | `TestHandlerMethodsAndPaths`、`TestRunDataplaneMetricsEndpointLive` |
| H05 | 启用后访问未知路径（含 `/metrics/extra`、`/debug/fwdstats/extra`、`/`、`/debug`） | 同上 | 404，body `404 page not found` | 仅精确匹配两个路径，不做前缀/目录转发 | `TestHandlerMethodsAndPaths`、`TestRunDataplaneMetricsEndpointLive` |

服务边界与错误模型：

- 监听绑定失败（端口占用/无权限等）在安装路由与 `OpenDevice` 之前退出 1，
  stderr 为 `fwdstack: listen metrics <addr>: <err>`，trace 记
  `dataplane.start.error(stage="metrics")`，不产生 `metrics.start`/`metrics.stop`
  与 `iface.open`。
- 启用时启动行在 `trace=` 与 `forwarding=` 之间包含 `metrics=<实际地址>`；
  停止时先关闭监听（`metrics.stop`）再关闭设备，端点停止后不再接受连接；正常
  关闭不产生 `metrics.serve.error`。
- 端点无认证/TLS/CORS、无写操作；默认 `127.0.0.1:9100` 仅回环，跨主机访问由
  部署方限制管理网/反向代理。本阶段不新增 `fwdstack stats` 子命令，
  `-stats-json` 仍是退出前单次 stdout 输出（§16），两者可同时使用。
- 库级 `livestats.NewHandler(Source)` 对 `nil` source 返回 503；未知方法与
  路径契约同 H04/H05；指标与 JSON 数值同源（见
  [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §22 与
  [benchmarks.md](benchmarks.md) §67）。

## 20. P70 数据面补充：`SIGHUP` 重载 `port_map` 的 CLI 边界

> 追加节：不改 §1–§19 的端点/flag/退出码/输出流向契约。P70 不新增 CLI flag、
> 不改变 `-stats-json` 字段集合，也不改变正常启动/停止行；只在收到重载信号时
> 追加固定输出与 trace 事件。

- 信号契约：`platform.ReloadSignals()` 在 Unix/Android 返回 `[]os.Signal{SIGHUP}`，
  Windows 返回空切片；`platform.ShutdownSignals()` 不变。生产启动且提供
  `-config` 路径（`daemonOptions.ConfigPath` 非空）时，信号通道同时监听关闭
  信号与重载信号；关闭信号仍走既有 `dataplane.signal` + `dataplane.stop` 路径，
  重载信号不触发停止，也不写 `dataplane.signal`。
- 重载仅允许修改 `port_map`：`config.Load` 必须成功且规范化后的其余配置节与
  当前运行配置逐字段相等，否则 stderr 打印 `fwdstack: config reload: ...` 并继续
  运行。非法/未知字段、多文档、校验错误、`port_map` 形状错误、启用的
  `direction: R` 均使该次重载失败且不中断已有映射。
- 成功时 stdout 追加一行 `fwdstack: configuration reloaded (port_map=N)\n`，
  trace 写 `config.reload(path=..., port_map=N)`；`N` 为配置中 `port_map` 条目
  总数（含 `enabled: false`）。失败时 trace 写
  `config.reload.error(path=..., error=...)`，不写 `config.reload`。两类事件都是
  既有 root trace 上的普通事件，不新增 trace 文件或 span。
- reconcile 复用 `portmap.Manager.Apply`：同 `direction`+`bind` 的 target/参数
  变化原地更新且不断已有连接，新增/删除/禁用/换 bind 按 P68 §18 的声明式
  语义执行；本地监听的 `hostpath` 注册表随实际 `Listening` 的 `L` 条目增删，
  `R` 条目或未监听的禁用项不进入 `hostpath`。
- 启动时没有任何启用的 `L` 映射时不创建管理器，因此运行中不能添加首个 `L`
  映射（重载返回明确错误，需重启）；启动时已有一个启用的 `L` 后，可在运行中
  增删/禁用/重绑其它 `L`。`-stats-json` 的 JSON 投影、退出码 0/1/2 与 stdout
  行数（除成功重载的追加行外）保持既有契约。
- 测试固定：`cmd/fwdstack/p70_hot_reload_daemon_test.go` 的
  `TestReloadDataplaneConfigGuardsAndValidation`（不可变字段拒绝、畸形 YAML、
  首映射启动边界、启用 `R` 拒绝、仅禁用条目可接受）、
  `TestSyncHostListenersTracksListeningLocalBindsOnly`（hostpath 只跟踪监听的
  `L` bind 并在移动时先删旧再加新）、
  `TestRunDataplaneHotReloadPortMapReconcilesListeners`（真实 `SIGHUP` 增删映射、
  stdout 重载行、旧映射不再回 SYN-ACK、不可变字段失败后映射仍存活、SIGTERM
  正常停止与 trace 事件计数）；`internal/platform/reload_signals_test.go` 固定
  `ReloadSignals` 平台差异。

## 21. P71 数据面补充：NAT 通配语义与 `-check-config` 预检契约

- **NAT 规则接口通配**：`nat.SNATRule.OutIf` / `nat.DNATRule.InIf` 可使用
  新增常量 `nat.AnyInterface`（`-1`）匹配任意接口。CLI 配置中省略
  `snat[].iface`/`dnat[].iface` 即映射为该哨兵；显式接口名仍解析为配置索引，
  找不到时启动前返回带字段路径的错误。匹配时具体接口规则优先于通配规则，
  两组内按声明顺序；不改变 SNAT/DNAT 的其他规则条件、hairpin、端口分配与
  校验和行为。
- **配置校验**：`config.Validate` 新增拒绝 DNAT `dest`/`to` 端口 `0`、DNAT
  `dest`/`to` 与显式 SNAT `to` 为未指定地址 `0.0.0.0`；`port_map[]` 重复
  `bind` 在 `Unmap` 后比较（v4-mapped IPv6 与等价 IPv4 视为重复）。省略
  NAT `iface` 仍合法。库级校验继续不拒绝启用 `direction: R` 或 `tuncake`。
- **CLI `-check-config`**：在字段校验成功后执行运行时形状预检；合法时输出
  不变的单行 `fwdstack: configuration OK (<path>)`、退出 0。预检失败时 stdout
  为空，stderr 为 `fwdstack: runtime preflight failed:` 后接
  `  - ` 分隔的问题列表、退出 1，覆盖：`port_map[]` 形状/重复与启用 `R`
  （需要 nexus `RemoteTransport`，本构建不提供）、真实队列工厂对 `queues[]`
  及 `ifaces[].queue` 回退的 `raw` 语义校验（多队列错误聚合），以及
  `tuncake`（本构建未注册工厂，`unknown kind`）。预检不打开设备、不监听、
  不改变配置。
- **默认启动路径**：`runDataplane` 的 `stage=queue`/`stage=portmap`/
  `stage=nat` 失败边界、trace 事件名、stdout 启动/停止行、`-stats-json`
  投影与 §16/§17/§18 完全一致；`-print-config` 仍只做 load/normalize/
  validate 后回显，不运行 `-check-config` 预检。

## 22. P72 数据面补充：portmap 统计与 status 投影

> 追加节：不改变 §16–§19 的既有字段、端点或退出码；本节只扩展观测投影。

`stats.Report`（`-stats-json` 与 `GET /debug/fwdstats`，既有 H01 端点）新增：

| 字段 | 类型 | 契约 |
|---|---|---|
| `portmap` | object | 聚合计数：`accepts`/`dialed`/`active`/`bytes`/`errors`/`rejected`，未启用或未创建 manager 时全 0 |
| `portmap_mappings` | array | 按 `id` 升序；空时为 `[]` 而非 `null`；元素字段固定为 `id`(string)、`direction`(`L`/`R`)、`proto`(string)、`bind`(string)、`target`(string)、`enabled`(bool)、`listening`(bool)、`active`(int)、`last_error`(string) |

固定语义：

- `portmap_mappings` 在运行中的 `GET /debug/fwdstats` 反映实时状态；启用中的
  `L` 映射为 `listening=true`，禁用或已关闭的映射为 `false`，仍保留条目。
- CLI 停止顺序中 portmap manager 在 `-stats-json` 输出前关闭，因此退出快照
  的 `listening` 为 `false`，累计计数与映射条目保留。
- `GET /metrics`（既有 H02 端点）在 tcpterm family 之后追加：
  `fwdstack_portmap_{accepts,dialed,bytes,errors,rejected}_total`（counter）、
  `fwdstack_portmap_active`（gauge，负值钳 0）、
  `fwdstack_portmap_mapping_listening{id,direction,proto,bind}`、
  `fwdstack_portmap_mapping_active{id,direction,proto,bind}`（gauge，负值钳 0）
  与 `fwdstack_portmap_mapping_info{id,direction,proto,bind,target,enabled}`（1）。
  映射样本按 `id` 升序、标签值按 Prometheus 规则转义；`last_error` 不进入
  Prometheus 标签。
- 新增投影不引入认证/TLS/写端点，不改变 H03–H05 的方法/路径/HEAD 契约，也
  不改变启动/停止行、退出码或 trace 事件名。

对应测试：`internal/stats/p72_portmap_test.go`、
`internal/livestats/p72_portmap_test.go`、
`internal/contracts/p72_portmap_stats_contract_test.go` 与
`cmd/fwdstack/p72_portmap_stats_test.go`；跨包契约见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25。

## 22. P73 数据面补充：`fwdstack stats` 查询子命令

> 追加节：不改 §1–§21。P73 在既有单命令 flag 模式前增加唯一的只读子命令
> `stats`（仅当 `os.Args[1] == "stats"` 时进入）；不新增配置字段、不改变
> 数据面启动/停止输出与退出码、`-stats-json` 字段集合或 HTTP 端点契约。

命令形式：

```text
fwdstack stats -url <base-url> [-prometheus] [-timeout <duration>]
fwdstack stats -config <file> [-prometheus] [-timeout <duration>]
```

| 场景 | 退出码 | stdout | stderr |
|---|---:|---|---|
| 成功获取 200（JSON 默认 / Prometheus 需 `-prometheus`） | 0 | 响应体逐字节（与 `livestats` 端点输出一致，通常一行 + `\n`） | 空 |
| 缺少 `-url`/`-config`、二者同时给出、`-timeout <= 0`、额外位置参数、未知 flag、非法 URL/路径/协议/userinfo/query | 2 | 空 | `fwdstack stats: ...`（flag 解析错误沿用 `flag` 包输出） |
| `-config` 加载/校验失败 | 1 | 空 | `fwdstack: <config error>` |
| `-config` 合法但 `metrics.enabled: false` | 1 | 空 | `fwdstack: config <path>: metrics endpoint is disabled (set metrics.enabled: true)` |
| 连接失败/超时/读响应体失败 | 1 | 空 | `fwdstack: stats request <target>: <error>` |
| 收到非 200（如 404/405/503） | 1 | 空 | `fwdstack: stats request <target>: HTTP <code>[: <body>]`；错误体最多 512 字节、换行折成空格 |
| `fwdstack stats -h` | 0 | 空 | `usage: fwdstack stats ...` 与 flag 列表 |

URL 与配置推导契约：

- `-url` 允许 `http`/`https`、必须含 host；拒绝 userinfo、query、fragment；
  路径只允许空、`/`、或所选目标端点（`/debug/fwdstats` 或 `/metrics`）并可带
  尾部 `/`。`-prometheus` 决定目标端点，路径与端点不匹配时退出 2。
- `-config` 必须指向可被 `config.Load` 严格加载的配置；`metrics.enabled: true`
  时用 `metrics.listen` 构造 `http://host:port`。空 host 或未指定 IPv4 地址
  归一为 `127.0.0.1`，未指定 IPv6（`::`）归一为 `::1`，IPv6 按
  `net.JoinHostPort` 输出方括号。
- 请求为单次 `GET`，`Accept` 分别为 `application/json` 或
  `text/plain; version=0.0.4; charset=utf-8`；默认超时 `5s`。
- 命令不发起其它请求、不跟随重定向之外的额外路径（使用 Go 默认 client 超时
  仅限制总时长），不写 trace、不访问数据面内部对象；`-config` 只读文件。

测试固定：`cmd/fwdstack/p73_stats_command_test.go` 的
`TestStatsCommandPrintsResponseBodyVerbatim`（站点根/尾斜杠/端点路径三种 URL
形态、GET 方法、路径、Accept 与逐字节 stdout）、
`TestStatsCommandLiveEndpointsMatchCollector`（真实 `livestats.NewHandler` 上
JSON 与二次增量抓取、Prometheus 内容）、
`TestStatsCommandDerivesEndpointFromConfig`（`-config` 推导地址与两种端点）、
`TestStatsCommandRefusesDisabledOrInvalidConfig`、
`TestStatsCommandReportsHTTPAndTransportFailures`（503 错误体折叠、连接拒绝、
超时）、`TestStatsCommandUsageErrorsAndHelp` 与 `TestStatsURLHelpers`。

## 23. P73 数据面补充：`port_map[].target` 的 `unix:` 目标契约

> 追加节：不改 §1–§22 的既有编号与 `host:port` 语义。本轮只扩展配置/校验/
> 拨号契约，不新增配置字段、CLI flag、依赖或 trace 事件。

| 输入 | 结果 |
|---|---|
| `target: 10.0.0.2:80`、`[2001:db8::1]:443` 等 `host:port` | 通过；trim 后作为 TCP 地址，`Dialer` 收到 `network="tcp"`、`addr=target` |
| `target: unix:/run/fwdstack/app.sock`（含 `unix:`/`UNIX:` 前缀、首尾空白） | 通过；trim 后保存原文，`Dialer` 收到 `network="unix"`、`addr="/run/fwdstack/app.sock"` |
| `unix:` / 只有 `unix:` 前缀 | 拒绝：`unix socket path must not be empty` |
| `unix:relative.sock`、`unix:./a.sock` | 拒绝：`unix socket path ... must be absolute (start with /)` |
| 路径含 NUL | 拒绝：`unix socket path must not contain NUL` |
| 路径含换行/其他控制字符 | 拒绝：`unix socket path must not contain control characters` |
| 路径字节数 > 107 | 拒绝：`unix socket path is <N> bytes (max 107)` |
| TCP host 为空、含空白/控制字符、>253 字节或端口非 1..65535 | 拒绝：`host must not be empty` / `host %q contains whitespace` / `host %q contains control characters` / `host is longer than 253 bytes` / `port %q must be 1..65535` |
| `port_map[].id`/`bind`/`direction`/`proto`/`idle_timeout`/`max_conns` 或 `enabled` | 规则与 §18/§20 相同，不变 |

- 配置契约：`config.Parse`/`Load` 归一化时只 trim `target`；`Validate` 通过
  共享 `internal/porttarget.Parse` 校验，形状错误以 `port_map[i].target: ...`
  纳入 `ValidationError`（退出码 1），`-check-config` 不打开设备。`SIGHUP`
  重载经同一读取/校验/`Manager.Apply` 路径，unix target 支持新增/禁用/删除及
  同 direction+bind 的原地 target 更新（10s dial 超时、空闲超时、max_conns、
  半关闭传播与既有 TCP 目标一致）。
- 运行契约：Listener 仍只在 `bind` 上接受本地 TCP；每连接按 `Spec.Target`
  选择 `unix` 或 `tcp` network 拨号。Unix socket 不存在/无权限/拒绝连接不阻止
  配置加载或 daemon 启动，只在连接到达时失败：计入 portmap `Errors`、写
  `Status.LastError`、关闭入站连接，不产生 `dialed`/字节计数；`max_conns`
  超限仍在拨号前拒绝。
- 边界契约：`port_map[].proto` 仍仅 `tcp`，UDP 映射、nexus 服务名/`-R` CLI
  适配器与抽象命名空间 socket 仍未支持；不改动启动/停止行、`-stats-json`、
  trace 事件或转发逐包路径。测试固定于 `internal/porttarget/porttarget_test.go`、
  `internal/config/p73_port_target_test.go`、`internal/portmap/portmap_test.go`
  与 `cmd/fwdstack/p73_unix_target_daemon_test.go`。

## 22. P74 数据面补充：`log_level` 诊断阈值与 trace 降级可见性

> 追加节：不改 §1–§21 的 flag、退出码表与 `-stats-json` 字段集合。P74 不新增
> CLI flag/配置字段，只让既有 `log_level` 控制诊断日志，并让 trace 持久化降级
> 在 stderr 与启动行可见。

- **诊断输出**：`runDataplane` 按 `log_level`（`debug`/`info`/`warn`/`error`，
  `warning` 归一化为 `warn`，空/未知回退 `info`）过滤写入 stderr 的诊断记录，
  固定格式 `fwdstack: <level>: <message>\n`，消息内换行转义为 `\n`。默认
  `info` 下正常生命周期 stderr 为空；`debug` 追加控制面阶段记录（启动摘要、
  路由/队列/接口/portmap 数量、metrics 监听地址、信号、停止原因）；`error`
  仅保留 error 诊断。stdout 启动/停止/重载行与既有致命错误格式、退出码
  0/1/2 不变，`-stats-json` 输出位置与内容不变。
- **trace 降级告警**：启动探针失败或运行期健康检查失败时 stderr 输出
  `fwdstack: warn: trace persistence degraded: <error>; events are kept in
  memory`（每次降级一次；`log_level: error` 可抑制）。启动行仅在降级时于
  `trace=<path>` 后追加 `trace_degraded=true`，健康时与既有字节格式一致；
  `metrics` 启用且降级时顺序为 `trace=<path>, trace_degraded=true,
  metrics=<addr>, forwarding=udp`。降级仍继续转发并正常退出 0。
- **运行期健康检查**：持久化健康且 trace 启用时每 1 秒 `CheckStorage()`；运行期
  降级后 `Close()` 不返回 storage error（不出现 `fwdstack: close trace:` 失败、
  退出码仍 0）。`metrics.serve.error` 与 `dataplane.engine.error` 事件保留，并
  分别追加 logger error/warn 诊断行。
- **契约测试**：`internal/logging/logging_test.go`、`internal/contracts/
  p74_logging_contract_test.go`、`cmd/fwdstack/p74_logging_test.go`、
  `cmd/fwdstack/runtime_contract_test.go` 的 `TestContractDataplaneTraceDegradedFallback`
  与 `internal/trace/tracekit_test.go` 的 `TestCheckStorageFallsBackOnRuntimeWriteFailure`
  固定上述边界。

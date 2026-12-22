# fwdstack 发布工程

> 状态：P15 跨平台发布准备（2026-12-13，仓库版本 `0.7.0`）；P33 发布候选在
> §1 汇总当前功能边界与平台支持矩阵，P34 在候选冻结后补 IPv6 扩展头链上限与
> `/128` 主机路由加固，P36 复验三平台 IPv6 矩阵并刷新数据面/边缘基准；P46
> 把 IPv4 协议矩阵、三层与 UDP/TCP 转发契约扩到 linux/darwin/android/windows
> 四 target 并补 Windows 产物身份冒烟。本文说明版本号、构建元数据、Linux
> 发布归档、校验和与解包验收；Windows/Android 的源码安装、
> CI 构建与跨平台冒烟见 [INSTALL.md](INSTALL.md) 和
> [RELEASE-NOTES-xplat.md](RELEASE-NOTES-xplat.md)。
> fwdstack 是纯 Go 项目，正式发布物是 Linux `tar.gz`；**不存在 Python wheel**，
> 文末说明为什么以及用什么验证替代。

## 1. 当前功能边界与平台支持（P33）

> 本节是 P33 发布候选的“能做什么 / 不能做什么”快照，来源是 [README](../README.md)
> 的“现在能用什么”、[PLATFORMS.md](PLATFORMS.md) §1 与
> [PRODUCT-GAPS.md](PRODUCT-GAPS.md)。当前版本 `0.7.0`，正式发布物是 Linux
> `tar.gz`；它已经能完成配置校验、平台后端确认、ICMP/UDP/TCP 三路径验收和性能
> 门禁，但**还不是完整的转发守护进程**。

### 1.1 功能边界

已经可用（有实现和测试，不代表生产强度）：

- **平台 TUN**：Linux `/dev/net/tun`（可选 `IFF_VNET_HDR`）、Windows Wintun
  DLL、Android `VpnService` fd，以及已有 fd 接管。
- **包与路由**：固定上限缓冲池、IPv4/IPv6 解析与校验和、IPv4/IPv6 分片重组
  （P52 补齐 IPv6，含乱序、重叠、上限与超时）、不可变快照上的最长前缀路由。
- **本机 L4 终结**：ICMPv4/ICMPv6 echo 与错误生成/限速、UDP endpoint 复用、
  native TCP 终结（握手、重传、SACK、窗口、FIN/RST）。
- **配置与运维**：YAML/JSON 加载、默认值归一化、聚合校验、有效配置回显；
  `-check-config` / `-print-config` / `-platform-info` / `-version`。
- **可观测与降级**：NDJSON trace、磁盘满降级为内存 ring、resilience 决策、
  告警去重、确定性混沌演练（断连/抖动/磁盘满）。
- **发布与验证**：Linux tar.gz + SHA-256 + 解包 smoke、真实 TUN 三路径验收、
  转发/Lookup/报文/TCP 基准与 `TestPerformanceGate` 回归门禁。
- **跨平台契约**：linux/darwin/android/windows 四 target 的 IPv4/IPv6 分层、
  扩展头、协议对照矩阵与 UDP/TCP 转发一致性（P46 补齐 IPv4 侧 Windows/Android）。

尚未实现（因此不能作为生产转发器）：

| 缺口 | 包/入口 | 影响 |
|---|---|---|
| 完整有状态转发（conntrack/NAT/端口映射） | `internal/forward`、`internal/conntrack`、`internal/nat`、`internal/portmap` | 基础 IPv4/IPv6 路由转发 daemon 已可用，FIFO/`shaper`/`fair`/`prio` 出口队列已可由 CLI 自动挂载；NAT/端口映射尚未接入 |
| 连接跟踪与 TCP 状态表 | `internal/conntrack` | 仍是 stub，无状态化转发/NAT 基础 |
| NAT44（SNAT/DNAT） | `internal/nat` | 仍是 stub，不能做地址转换 |
| `-L/-R` 端口映射 | `internal/portmap` | 配置可写但不生效 |
| FIFO / shaper / fair / prio / tun-cake 队列 | `internal/queue` | FIFO、token-bucket 整形 `shaper`、flow-fair DRR `fair` 与多 band 严格优先级 `prio` 可用，CLI 按 `queues[]`/`ifaces[].queue` 自动挂载到 `forward.Interface.Queue`（P53/P54/P55/P56）；P57 起 `prio` 支持可选 `ecn_threshold` 阈值 ECN 标记，P58 起 `fair` 支持可选 `ecn_threshold`/`flow_ecn_threshold` 阈值 ECN 标记；tun-cake 仍是 stub，配置后会在打开设备前失败 |
| gVisor TCP adapter | `internal/tcpterm/gvisor` | 只有 native TCP 实现 |
| 完整 NAT 网关启动流程 | `cmd/fwdstack` | `-config` 已启动基础 IPv4/IPv6 转发 daemon；NAT44/portmap 未接入 |

其它边界：

- 发布归档只覆盖 `linux/amd64` 与 `linux/arm64`；Windows 走源码/Wintun DLL，
  Android 走 App 内嵌库，暂不生成 MSI/ZIP/AAR。
- 纯 Go 项目，不存在 Python wheel；验证替代见 §7。
- 性能数字只用于同机回归，不是生产容量承诺；IPv6 分片重组已由 P52 支持。
- `conntrack`、`nat`、`portmap` 等 stub 包的存在不改变“当前不能作为完整
  NAT 网关生产部署”的结论；`forward` 基础数据面与 FIFO/`shaper`/`fair`/`prio` 队列已落地。

### 1.2 平台支持矩阵

| 平台/架构 | TUN 后端 | 构建与测试 | 运行时要求 | 状态 |
|---|---|---|---|---|
| linux/amd64、linux/arm64 | `/dev/net/tun`，可选 `IFF_VNET_HDR` | 原生 `go build`/`go test` | root 或 `CAP_NET_ADMIN` | 完整支持 |
| windows/amd64 | Wintun DLL（纯 Go syscall，无 cgo） | Windows CI 原生 `go build`/`go test -short` | 同架构 `wintun.dll`；创建适配器通常需要 Administrator | 数据面可用 |
| android/arm64 | `VpnService.establish()` 返回的 fd | 交叉编译 + 测试二进制编译（CI 不执行 arm64 二进制） | App 持有 `VpnService` 同意；无需 root | 库嵌入可用 |
| darwin/arm64、darwin/amd64 | 无（未实现 `tun_darwin`/NetworkExtension） | macOS CI 原生 `go build`/`go test -short`；Linux 只交叉编译 | — | 仅构建；TCP/UDP 与 linux 走同一套一致性契约 |
| 其它 GOOS | 无 | 可编译，`tunio.Open`/`FromFD` 返回明确错误 | — | 仅构建 |

“数据面可用”指 `tunio.Device` 能收发完整 IP 包；`forward` 已可做基础
IPv4/IPv6 路由转发，但 `conntrack`、`nat`、`portmap` 仍未完成，不因平台支持
而变成完整 NAT 网关或生产可用。平台差异、交叉编译与冒烟命令
见 [PLATFORMS.md](PLATFORMS.md)，安装步骤见 [INSTALL.md](INSTALL.md)。

### 1.3 v1.1 候选后的 IPv6/边缘加固（P34）

P33 冻结的 v1.1 发布候选基线之后，P34 只加固 IPv6 边缘路径，不改变对外配置、
平台矩阵或 `VERSION`（仓库语义版本仍为 `0.7.0`）：

- **扩展头链上限修正**：`maxExtHeaders = 16` 现在表示“最多 16 个扩展头之后
  仍能识别传输层”。此前 16 个扩展头会在走完链后被误判为链过长；17 个及以上
  仍以 `ErrMalformed` 拒绝。新增 `TestParseIPv6ExtensionChainBoundary` 固定
  这两个边界。
- **最大前缀主机路由**：1024 条 `/128` 路由进入转发基准，验证最长前缀查找在
  最大前缀长度下仍是索引命中，没有退化成线性扫描。
- **扩展头链深度基准**：1/4/8/12/16 个 8 字节 destination-options 头，量化
  每增加一个头带来的解析成本，并保持 0 B/op、0 allocs/op。
- **门禁不变**：`go build`、`go vet`、`go test ./...` 全绿；数字与结论见
  [benchmarks.md](benchmarks.md) §22。

### 1.4 P36 三平台矩阵复验与边缘基准（2026-12-13）

P36 在 `origin/main@578ca14` 上复验 P35 收口的 IPv6 矩阵，并刷新数据面与
`/128` 边缘基准；不改变对外配置、平台支持或 `VERSION`（仍为 `0.7.0`）：

- **三平台矩阵**：`TestXplatIPv6ProtocolMatrix` 的 10 个用例在
  linux/darwin/android/windows 四套 target 上全部 PASS（40/40 叶子），IPv6
  三层与扩展头分别为 24/24；`scripts/smoke-xplat.sh` 完成四目标交叉编译与
  产物/身份校验。Linux 为原生 PASS，macOS/Windows/Android 仍为 **PASS(SIM)**，
  原生执行保持 **NATIVE-ONLY**；证据与逐 target 计数见
  [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.10。
- **数据面复测**：37 项相对 P35 在 **-1.9%～+6.0%** 内，无 >10% 回归；20
  worker 组用补跑稳定轮次替换被外部负载抬高的窗口，并发 TCP 650.90 ns/op
  （+3.0%）。转发、Lookup、扩展头仍为 0 B/op、0 allocs/op。数字见
  [benchmarks.md](benchmarks.md) §25。
- **边缘章节恢复**：P35 合并时覆盖了 P34 的 IPv6 边缘表，P36 恢复为 §24 并在
  §24.5 复跑 9 项（相对 P34 为 -1.6%～-0.1%）。
- **`/128` 边缘补充**：新增 `TestLookupIPv6HostRouteEdges` 的 8 个子用例
  （混合前缀、地址边界、`/127` 邻接、重复路由、控制面迁移、网关可达性、小表
  线性路径、0 分配）与 `BenchmarkForwardIPv6HostRouteMixed`；1024 条 `/64` +
  1 条 `/128` 命中为 105.40 ns、0 B/op、0 allocs/op（§26）。
- **门禁不变**：`gofmt`、`go build`、`go vet`、`go test ./...` 全绿。

## 2. 版本来源

| 位置 | 作用 |
|---|---|
| `VERSION` | 单一版本源，当前为 `0.7.0` |
| `internal/version.Version` | 源码构建默认 `0.7.0-dev`，发布时由 `-ldflags -X` 覆盖 |
| `internal/version.Commit` | 构建时的短 git commit；源码构建为 `none` |
| `internal/version.Date` | UTC 构建时间；源码构建为 `unknown` |
| `CHANGELOG.md` | 按版本记录新增、变更和修复 |

`fwdstack -version` 输出完整构建身份：

```sh
$ ./fwdstack -version
fwdstack 0.7.0 (commit 1a2b3c4, built 2026-12-12T01:37:13Z)
```

源码直接 `go build` 时输出 `fwdstack 0.7.0-dev (commit none, built unknown)`。
发布脚本必须同时注入三个变量，避免出现“版本对、提交不对”的归档。

## 3. 构建发布归档

```sh
# 默认读取 VERSION，输出到 dist/，使用当前 GOARCH
./scripts/release.sh

# 显式指定版本和输出目录
./scripts/release.sh 0.7.0 /tmp/fwdstack-dist

# 交叉构建（发布归档只支持 linux/amd64、linux/arm64）
GOARCH=arm64 ./scripts/release.sh
```

Windows/Android 的构建与测试编译由 `.github/workflows/ci.yml` 的
`cross-platform` 矩阵、`scripts/cross-check.sh` 和 `scripts/smoke-xplat.sh`
验证，不走本发布脚本；平台差异见 [PLATFORMS.md](PLATFORMS.md)。当前不生成
Windows MSI/ZIP 或 Android AAR，安装方式见 [INSTALL.md](INSTALL.md)。

脚本执行以下步骤：

1. 校验 `go`、`GOOS=linux` 和受支持的 `GOARCH`；
2. 用 `CGO_ENABLED=0`、`-trimpath` 和 `-ldflags "-s -w -X ..."` 构建
   `fwdstack` 与 `fwdstack-demo`；
3. 打包 CLI、demo、README、CHANGELOG、VERSION、docs、examples，以及
   `scripts/e2e-product.sh`、`scripts/chaos-drill.sh`、`scripts/cross-check.sh`
   和 `scripts/smoke-xplat.sh`；
4. 写入 `RELEASE-METADATA.txt`；
5. 生成 `tar.gz` 和同名 `.sha256`；
6. **解包归档并实际运行**：校验 `-version` 的完整字符串、用归档内示例配置
   执行 `-check-config`、确认验收/混沌脚本和 P7 文档存在且可执行。

产物：

```
dist/
  fwdstack-0.7.0-linux-amd64.tar.gz
  fwdstack-0.7.0-linux-amd64.tar.gz.sha256
```

`RELEASE-METADATA.txt` 示例：

```text
version=0.7.0
commit=1a2b3c4
date=2026-12-12T01:37:13Z
goos=linux
goarch=amd64
go=go1.23.1
packaging=tarball
python_wheel=not-applicable
```

## 4. 校验下载

```sh
sha256sum -c fwdstack-0.7.0-linux-amd64.tar.gz.sha256
tar -tzf fwdstack-0.7.0-linux-amd64.tar.gz | head
```

脚本自身也会执行 `sha256sum -c` 和解包 smoke test；手工下载后仍应独立校验。

## 5. 安装与首次运行

Linux 归档的最短路径：

```sh
tar -xzf fwdstack-0.7.0-linux-amd64.tar.gz
cd fwdstack-0.7.0-linux-amd64

sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo

fwdstack -version
fwdstack -platform-info
fwdstack -config examples/fwdstack.yaml -check-config
```

Windows（Wintun DLL + 源码构建）和 Android（VpnService fd 嵌入）的安装步骤见
[INSTALL.md](INSTALL.md)。当前发布物仍不包含可运行的转发 daemon：`fwdstack`
负责配置校验/打印，`fwdstack-demo` 用于真实 TUN 的三路径验收。二者都
**不需要** Python 运行时。

## 6. 真实 TUN 验收

```sh
sudo ./scripts/e2e-product.sh
```

脚本会创建 TUN、启动 `fwdstack-demo` 和本地 HTTP 后端，验证 ICMP echo、
UDP echo、TCP 代理，并写出 `out/e2e-baseline.json`。方法与断言见
[E2E.md](E2E.md)。

发布前最低检查：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
./scripts/chaos-drill.sh
./scripts/release.sh
sudo ./scripts/e2e-product.sh
sha256sum -c dist/*.sha256
```

以上检查可以一次跑完并留档：

```sh
sudo ./scripts/release-e2e.sh
```

脚本按“构建 → 冒烟 → 示例拓扑连通 → 产出报告”执行，报告写入
`out/release-e2e/release-e2e-report.{md,json}`；阶段、环境变量和一次完整实跑
记录见 [release-e2e.md](release-e2e.md)。

混沌演练（节点断连、网络抖动、磁盘满）和 staging 真实故障注入步骤见
[CHAOS.md](CHAOS.md)；完整 GA 签收项见 [GA-CHECKLIST.md](GA-CHECKLIST.md)。

## 7. 为什么没有 wheel

fwdstack 是 Go 二进制/库项目，没有 `pyproject.toml`、`setup.py` 或 Python
包目录，因此生成 wheel 没有意义，也会误导使用者。等价的发布验证是：

- 归档内的二进制在干净目录解包后能运行 `-version`；
- 归档内的示例配置能通过 `-check-config`；
- 归档内的 E2E/混沌脚本存在且可执行，P7 文档随包发布；
- `.sha256` 能被 `sha256sum -c` 验证。

如果未来提供 Python 绑定，应单独设计 binding 包和 wheel 发布流程，不能把 Go
CLI 塞进 wheel 冒充发布物。

## 8. 发布检查清单

P7 GA 的完整签收表见 [GA-CHECKLIST.md](GA-CHECKLIST.md)。发布前至少确认：

- [ ] `sudo ./scripts/release-e2e.sh` 全绿，报告已归档到
      [release-e2e.md](release-e2e.md)。
- [ ] `VERSION` 与 `CHANGELOG.md` 新条目一致。
- [ ] `go test ./... -count=1` 全绿（含性能门禁）。
- [ ] `./scripts/smoke-xplat.sh` 通过（cross-check、平台冒烟、契约测试、
      `-platform-info` 与版本文档一致性）。
- [ ] `docs/INSTALL.md`、`docs/PLATFORMS.md` 与 `docs/RELEASE-NOTES-xplat.md`
      随归档发布且内容与当前 `VERSION` 一致。
- [ ] `./scripts/chaos-drill.sh` 三项确定性故障演练通过。
- [ ] staging 节点断连/网络抖动/磁盘满演练完成并记录。
- [ ] 告警接入点已指向真实值班通道，去重窗口已确认。
- [ ] 真实 TUN 三路径验收通过，基线 JSON 已更新。
- [ ] `./scripts/release.sh` 解包 smoke test 通过。
- [ ] `sha256sum -c` 通过。
- [ ] 只推送目标分支，不直接改 `main`。

## 9. P59 队列能力补充

P59 起 `internal/queue/shaper` 的 token-bucket 整形队列 `shaper` 支持可选
`ecn_threshold` 阈值 ECN 标记：成功出队且排队包数达标时把 ECT(0)/ECT(1)
改写为 CE、同步 `Meta.ECN` 与 IPv4 校验和/IPv6 ECN 位并透出 `ECNMarks`，
`shaper` 仍不做 AQM 丢弃、FIFO/限速/deadline/关闭行为不变；CLI 会在打开设备
前校验该参数并以 `stage=queue` 拒绝非法值。`prio`/`fair` 的阈值 ECN 能力与
`tun-cake` 仍为 stub 的边界不变。详见 [CONFIG.md](CONFIG.md) §8 与
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P59 续记。

## 10. P60 队列能力补充

P60 起 `internal/queue/shaper` 的 `shaper`/`fair`/`prio` 支持可选阈值 AQM
早丢弃：`shaper`/`prio` 的 raw `drop_threshold` 与 `fair` 的共享
`drop_threshold`/既有 flow `flow_drop_threshold`（整数 `0..limit`，默认 0
关闭）。`Enqueue` 在硬上限/超桶检查后按占用丢弃新包、归还池并记 `aqm_drop`/
`ResultAQMDropped`；`forward` 映射为 `DropAQM`/`ErrAQMDropped` 并记录既有
全局/接口 drop 与 `forward.drop(reason="aqm")`，队列与转发各计一次。FIFO/DRR/
严格优先级、`NextDeadline`、ECN 阈值标记与关闭排空回收不变；CLI 打开设备前
校验非法阈值并以 `stage=queue` 退出 1。`conntrack`/`nat`/portmap/tun-cake
stub 边界不变。详见 [CONFIG.md](CONFIG.md) §9 与
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾 P60 续记。

## 11. P61 队列能力补充

P61 起 `internal/queue/fifo` 的默认有界 `fifo` 队列支持可选 raw
`ecn_threshold` 与 `drop_threshold`（整数 `0..limit`，默认 0 关闭），并复用
共享 `queue.MarkECN`：成功出队且排队包数达标时把 ECT(0)/ECT(1) 标为 CE、
同步 `Meta.ECN` 与 IPv4 校验和/IPv6 ECN 位并计入 `ECNMarks`；`Enqueue` 在
硬上限检查后按阈值早丢弃、归还池并记 `aqm_drop`/`ResultAQMDropped`；
`forward` 复用既有 `DropAQM`/`ErrAQMDropped` 与 `forward.drop(reason="aqm")`
记账。默认 0、FIFO 顺序、`NextDeadline`、批量出队与 `Close` 排空回收不变，
关闭排空不触发 ECN 标记；CLI 打开设备前校验非法 raw（含未知/重复键）并以
`stage=queue` 退出 1。`shaper`/`fair`/`prio` 的 P59/P60 能力与
`conntrack`/`nat`/portmap/tun-cake stub 边界不变。详见
[CONFIG.md](CONFIG.md) §10 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) 末尾
P61 续记。

## 12. P63 队列能力补充

P63 把 P62 的 FIFO AQM 采样旋钮推广到 `internal/queue/shaper`：
`shaper`/`prio`/`fair` 均新增可选 raw `drop_interval`，`fair` 另有 per-flow
`flow_drop_interval`（均 `1..65535`、默认 1）。计数逻辑提取为共享
`internal/queue` 的 `queue.DropSampler`，`fifo` 改为委托同一实现，默认行为
与 P62 完全一致。阈值命中后按候选计数确定性丢弃（`aqm_drop`/
`ResultAQMDropped`）或放行，放行包仍可按 `ecn_threshold` 出队标 CE；采样
不改变 FIFO/DRR/严格优先级调度、令牌桶、`NextDeadline` 与 `Close` 排空回收，
硬检查仍先于采样。CLI 打开设备前校验非法 raw 并以 `stage=queue` 退出 1。
`conntrack`/`nat`/portmap/tun-cake stub 边界不变。详见
[CONFIG.md](CONFIG.md) §12 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §15。

## 13. P66 出口批量路径与运行时统计

P66 让 `forward.Engine` 的出口 owner 真正使用批量能力：当队列实现
`queue.BatchDequeuer` 且设备 `BatchSize()>1` 时，一次 `DequeueBatch` 的结果
由一次 `Device.Write` 写出，`[][]byte` 视图复用引擎持有的 scratch；
`collectEgress` 把 `egressCh` 中已排队的包非阻塞合并，否则 `Run` 路径永远只
形成单包批。`BatchSize()==1` 的后端（Linux/Wintun/Android 当前全部如此）仍
逐包写，行为与时延预算不变。

同时修复两处记账缺陷：`Run` 内设备写失败/短写原先被 `_ =` 丢弃、完全不计
数，同步 `Send` 路径还把它误记为 `queue_full`。现在新增
`forward.DropWriteError`（`write_error`），只对设备未接受的包计数，保证
“写出 + drop == 出队”。

CLI 侧新增 `-stats-json`：`runDataplane` 现在创建唯一 `stats.Collector` 并注入
`forward.Dependencies.Stats`（此前从未注入，`Snapshot()` 恒为零），停止前输出
一行稳定 JSON（`internal/stats/report.go` 的 `Report`/`JSON`）。该标志与
`-check-config`/`-print-config` 互斥，组合时退出 2。

新增测试：`internal/stats/report_test.go`、`internal/forward/p66_egress_batch_test.go`、
`internal/contracts/p66_egress_contract_test.go`、
`cmd/fwdstack/stats_json_contract_test.go`，以及 2 项
`internal/forward` 出口批量基准（`docs/benchmarks.md` §62）。默认路径与
`conntrack`/`nat`/portmap/tuncake/gVisor stub 边界不变。详见
[CONFIG.md](CONFIG.md) §13、[api-contract.md](api-contract.md) §16 与
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §17。

## 14. P67 conntrack/NAT44 能力补充

P67 把 `internal/conntrack` 与 `internal/nat` 从 stub 落地并接入数据面：

- `conntrack.Table`：分片双向 key 表、原子热路径计数、TCP 状态机（loose/
  liberal、assured、established 超时）、按协议/状态超时 GC、容量满淘汰最旧
  表项、`OnDelete` 回调与 `Close` 幂等清理。默认值沿用配置文档（65536/256/
  1s/120h）。
- `nat.NAT`：NAT44 SNAT/DNAT，endpoint-dependent/independent 映射复用、
  首选端口 + 确定哈希探测分配、端口耗尽统计、`InterfaceAddrs` 回退、
  hairpin DNAT、ICMPv4 echo identifier 重映射，以及 TCP/UDP/ICMP 校验和重算
  （IPv4 UDP 零校验和保持）。`Release` 幂等并挂为 conntrack `OnDelete`。
- `forward.Engine`：已有流按方向更新并重写；新流先校验 TCP 状态机，再
  “DNAT → 路由 → SNAT → 建表”；新增 `ct_invalid`/`nat_exhausted` 丢弃原因，
  TTL/无路由/失败路径不残留表项或端口；`Run` 按 `gc_interval` 用注入时钟跑
  GC。CLI 总是构造 conntrack、仅在 `nat.enabled` 时构造 NAT，非法 NAT 配置在
  打开设备前 `stage=nat` 退出 1，停止时 `ct.Close()` 释放全部 NAT 端口。
- 新增测试：`internal/conntrack/conntrack_test.go`、`internal/nat/nat_test.go`、
  `internal/forward/p67_nat_test.go`、`cmd/fwdstack/p67_nat_daemon_test.go`，
  并更新 `internal/contracts/runtime_adapters_contract_test.go` 中
  `TestContractConfigConntrackNATBoundary` 为真实行为断言。新增 8 项基准见
  `docs/benchmarks.md` §63（conntrack 查表/更新/建删、NAT SNAT/改写/新流决策、
  forward conntrack+SNAT 整包）。
- 未改动边界：`internal/config` 字段/默认值/校验、`internal/portmap`、
  `internal/queue/tuncake`、`internal/tcpterm/gvisor`、`TCPTracker` stub 与
  `tunio` 后端保持原样；IPv6 不做 NAT66。默认 `nat.enabled: false` 时行为与
  P66 一致。

详见 [CONFIG.md](CONFIG.md) §14、[api-contract.md](api-contract.md) §17、
[DESIGN.md](DESIGN.md) 附录 I 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §18。

## 15. P68 portmap（-L/-R）能力补充

P68 把 `internal/portmap` 从 stub 落地为真实端口映射管理器，并把
`direction: L` 接入 CLI 数据面：

- `portmap.Manager`：声明式 `Apply`/`Status`/`Stats`/幂等 `Close`；spec
  校验与重复检测、缺失依赖 `ErrMissingDependency`、关闭后 `ErrClosed`；
  `Publish` 最多尝试 3 次并在失败时回滚 listener/记录 `LastError`；同
  direction+bind 原地更新不打断连接，bind/方向变更先建新后关旧，禁用/删除
  会 `Unpublish`。新增每映射 `MaxConns` 拒绝、10s dial 超时、默认 5m 空闲
  超时、32 KiB 池化双向 relay、半关闭传播、`Accepts`/`Dialed`/`Active`/
  `Bytes`/`Errors`/`Rejected` 统计，以及带 deadline 的排空关闭（超时强制
  关闭并计错误）。
- 两种监听路径：`-L` 经 `tcpterm.Stack.Listen`，`-R` 经可选
  `RemoteTransport.Listen`（`NewManager` 第五参为 variadic，旧四参调用兼容）。
  `Close` 后状态保留且 `Listening=false`，非 timeout 的 accept 致命错误也会
  清除监听状态。
- CLI：`portMapSpecsFromConfig` 在打开设备前校验 `port_map` 形状；启用
  `direction: R` 因缺少 nexus `RemoteTransport` 以退出 1、`stage=portmap`
  失败；禁用 `R` 可启动。启用 `L` 时按 `tcp.*` 构造 native TCP 栈和共享
  `hostpath.Table`，注入 `forward.Dependencies.HostPath/TCPTerm`，native
  sink 指向 `engine.Send`，listener 注册到 hostpath；停止时按设备 →
  portmap → engine → tcpstack → conntrack 顺序清理。
- 新增测试：`internal/portmap/portmap_test.go`（11 项单元测试）、
  `cmd/fwdstack/p68_portmap_daemon_test.go`（6 项 CLI/映射测试，含真实本地
  TCP target 双向转发与握手），并更新
  `internal/contracts/runtime_adapters_contract_test.go` 中 portmap stub
  断言为真实行为；gVisor 仍为显式 stub。本轮未新增独立基准（`docs/benchmarks.md`
  §65 说明沿用既有 native/forward 基线）。

边界：无 nexus `RemoteTransport` 适配器/CLI `-R` 鉴权、无运行中配置 reload、
portmap `Status`/`Stats` 未加入 `-stats-json`、不支持 `unix:` target/UDP 映射；
`internal/config` 字段/校验、`internal/tcpterm`、`internal/forward` 队列与
`tunio` 后端未改。详见 [CONFIG.md](CONFIG.md) §15、
[api-contract.md](api-contract.md) §18、[DESIGN.md](DESIGN.md) 附录 J、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §20。

## 16. P69 常驻运行时观测端点能力补充

P69 新增可选的常驻 HTTP 观测端点，把运行时计数器从“停止时一次”扩展为
“运行中可反复采样”：

- `internal/config` 新增顶层 `metrics: {enabled, listen}`：`enabled` 默认
  `false`；`listen` 默认 `127.0.0.1:9100`，加载时去除首尾空白，空值落为默认，
  按 `host:port` 校验（端口 1..65535、host 无空白且 ≤253 字节、禁止 NUL），
  错误以 `metrics.listen:` 开头并纳入聚合 `ValidationError`。
- 新增 `internal/livestats`：`NewHandler(Source)` 提供只读 `GET`/`HEAD`
  `/debug/fwdstats`（`application/json`，与 `-stats-json` 的 `stats.Report`
  同形且每次请求取新快照）与 `/metrics`（`text/plain; version=0.0.4;
  charset=utf-8`，固定 metric 排序与标签转义，延迟/uptime 为秒，负 gauge
  钳 0）；非 GET/HEAD 返回 `405` + `Allow: GET, HEAD`，未知路径 `404`，两个
  端点均带 `Cache-Control: no-store`/`X-Content-Type-Options: nosniff`。
- `cmd/fwdstack` 的 `runDataplane` 在 `metrics.enabled: true` 时于安装路由和
  打开设备前绑定监听并启动 HTTP server，失败以退出码 1、`stage=metrics` 结束
  且不调用 `OpenDevice`；启动行只在启用时追加 `metrics=<实际地址>`（关闭时
  保持既有行不变），trace 记录 `metrics.start`/`metrics.stop`（未预期 Serve
  错误才记 `metrics.serve.error`）；停止时先关闭监听。新增测试注入点
  `daemonOptions.ListenMetrics`/`OnMetricsAddr`。
- 新增测试：`internal/config/metrics_test.go`、
  `internal/livestats/livestats_test.go`、
  `internal/contracts/p69_livestats_contract_test.go`、
  `cmd/fwdstack/metrics_endpoint_test.go`；新增 3 项 `internal/livestats`
  基准（`docs/benchmarks.md` §67）。
- 边界：未新增第三方依赖；未新增 `fwdstack stats` 子命令、认证/TLS 或
  写端点；`-stats-json`、`internal/portmap`、`internal/queue/tuncake`、
  `internal/tcpterm/gvisor`、`log_level` 与磁盘背压策略保持原状；数据面
  禁用该端点时不产生额外 goroutine 或热路径开销，启动/停止行字节不变。

详见 [CONFIG.md](CONFIG.md) §16、[api-contract.md](api-contract.md) §19、
[DESIGN.md](DESIGN.md) 附录 K、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §22
与 [benchmarks.md](benchmarks.md) §67。

## 17. P70 `port_map` 热重载能力补充

P70 为 CLI 增加 `SIGHUP` 运行时重载：重新 `config.Load` 同一 `-config` 文件，
要求除 `port_map` 外的配置节保持不变，再经既有 `portMapSpecsFromConfig` 与
`portmap.Manager.Apply` 对本地映射做声明式 reconcile，并同步
`hostpath.Table` 中实际监听的本地 bind（新增/删除/禁用/换 bind；同 bind 改
target/参数原地更新且不重建 listener）。成功时 stdout 追加
`fwdstack: configuration reloaded (port_map=N)` 并写 trace `config.reload`；失败
（畸形/校验错误、不可变字段变化、非法 `port_map`、启用 `R`、`Apply` 失败）打印
`fwdstack: config reload: ...`、写 `config.reload.error` 且进程与现有映射继续
运行。`platform.ReloadSignals()` 在 Unix/Android 返回 `SIGHUP`，Windows 为空。
启动时没有启用的 `L` 映射则无法运行中添加首个本地映射，需重启；`-R` 的 nexus
适配器、portmap 统计进入 JSON/指标、gVisor/tun-cake 与 IPv6 NAT66 仍未落地。
详见 [CONFIG.md](CONFIG.md) §17、[api-contract.md](api-contract.md) §20、
[DESIGN.md](DESIGN.md) 附录 L、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §23 与
[benchmarks.md](benchmarks.md) §68。

## 18. P71 NAT 任意接口通配与运行前预检

P71 修复 P69/P70 验收发现的 P1 配置语义问题并收紧预检：

- `internal/nat` 新增 `AnyInterface = -1` 通配接口哨兵，SNAT/DNAT 规则匹配
  任意接口；具体接口规则优先于通配规则（各自保持声明顺序）。CLI
  `natConfigFromConfig` 把省略的 `iface` 映射为 `AnyInterface`，显式但未知
  的接口名返回字段路径错误，不再静默落到接口 0。
- `internal/config` 校验新增：DNAT `dest`/`to` 端口不得为 0、DNAT
  `dest`/`to` 与显式 SNAT `to` 不得为 `0.0.0.0`；`port_map[]` 重复 bind 在
  `Unmap` 后比较，v4-mapped 与 IPv4 等价地址提前拒绝。
- `cmd/fwdstack -check-config` 新增 `preflightConfig`：用真实队列工厂预检
  `queues[]`/`ifaces[].queue` 的 `raw` 语义并聚合错误，拒绝本构建无法运行的
  启用 `direction: R` 与 `tuncake` 队列；不打开设备、不改变库级
  `config.Validate` 对嵌入方注入能力的保留。
- 新增 `internal/nat/wildcard_test.go`、`internal/config/p71_validate_test.go`
  与 `cmd/fwdstack/p71_preflight_test.go`（含双接口真实 SNAT 转发/回包与
  `-check-config` 预检矩阵），并同步契约测试助手；未新增独立基准
  （`docs/benchmarks.md` §69）。

边界：CLI `-R`/nexus `RemoteTransport`、portmap 统计进入 `-stats-json`、
`port_map.idle_timeout` 文档语义、trace 降级提示与入口文档历史表述不在本轮
范围。详见 [CONFIG.md](CONFIG.md) §18、[api-contract.md](api-contract.md) §21、
[DESIGN.md](DESIGN.md) 附录 M、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §24。

## 19. P72 portmap 运行时观测投影能力补充

P72 将 `internal/portmap.Manager` 的 `Stats()`/`Status()` 接入 `stats.Collector`，
补齐端口映射的运行时可观测性：

- `stats.Report`（`-stats-json` 与 `/debug/fwdstats` 共用）新增 `portmap`
  聚合计数（`accepts`/`dialed`/`active`/`bytes`/`errors`/`rejected`）与按
  `id` 排序的 `portmap_mappings` 状态数组（`id`/`direction`/`proto`/`bind`/
  `target`/`enabled`/`listening`/`active`/`last_error`）；空数组稳定输出
  `[]`，既有顶层键和字段不变。
- `/metrics` 在 tcpterm family 后追加 portmap 聚合 counter/gauge 与逐映射
  `mapping_listening`/`mapping_active`/`mapping_info`；标签按 Prometheus 规则
  转义、映射按 `id` 升序、负 gauge 钳 0，`last_error` 仅在 JSON。
- CLI `runDataplane` 在 `port_map` Apply 成功后注册 manager；仅有禁用条目时
  仍创建 manager 以展示非监听状态；停止时先关闭 manager，退出快照保留映射
  且 `listening=false`。启动/停止行、trace、错误路径与热路径不变。
- 新增测试覆盖 stats collector/Report、livestats Prometheus/JSON、跨包
  `config → portmap → collector → livestats` 以及真实 CLI 运行中/停止快照；
  未新增依赖或独立基准（见 `docs/benchmarks.md` §70）。
- 边界：`port_map` 仍仅支持 `tcp`，启用 `R` 仍因无 nexus `RemoteTransport`
  在打开设备前失败；UDP 映射、`unix:` target、`fwdstack stats`、`log_level`
  与 `tuncake`/gVisor 仍未实现。

详见 [CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25
与 [benchmarks.md](benchmarks.md) §70。

## 19. P73 `fwdstack stats` 查询能力补充

P73 为 CLI 增加 `fwdstack stats` 只读查询子命令：`-url <base-url>` 或
`-config <file>` 二选一，默认 `GET /debug/fwdstats`，`-prometheus` 改为
`GET /metrics`，`-timeout` 默认 5s（必须 > 0）。`-url` 接受 `http://`/`https://`
基地址（空路径、`/` 或精确端点路径，不允许 userinfo/query/fragment）；`-config`
经既有 `config.Load` 严格校验并要求 `metrics.enabled: true`，从 `metrics.listen`
推导地址（通配 host 归一为回环）。仅 HTTP 200 时响应体逐字节写到 stdout 并退出
0；用法/URL 错误退出 2，配置/disabled/传输失败/非 200/读失败退出 1 且 stdout
为空。命令不写 trace、不改计数器、不新增配置字段/依赖/热路径开销，既有启动/
停止行、`-stats-json` 与退出码契约不变。新增
`cmd/fwdstack/p73_stats_command_test.go`（7 个测试函数，含真实 `livestats`
端点的 JSON/Prometheus 与二次增量抓取、配置推导、disabled/非法配置、503/拒绝
连接/超时与用法矩阵），无新增独立基准（`docs/benchmarks.md` §70）。详见
[CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25、
[FAQ.md](FAQ.md) §19、[DEPLOYMENT.md](DEPLOYMENT.md) §19 与
[benchmarks.md](benchmarks.md) §70。未新增 `portmap` 统计字段（由 P72 并行线
处理），`tuncake`/gVisor、`log_level` 与磁盘背压策略仍待后续轮次。

## 20. P73 `port_map` 的 `unix:` 目标支持

P73 扩展 `port_map[].target`：除 `host:port` 外接受 `unix:/absolute/path`
（前缀大小写不敏感、trim 首尾空白、路径非空/绝对/无 NUL 或控制字符且
≤107 字节；拒绝相对路径与抽象命名空间）。新增 `internal/porttarget` 共享解析
包，`internal/config` 校验、`internal/portmap` 归一化/拨号与
`cmd/fwdstack/portMapSpecsFromConfig` 预检统一复用；`config.Load`、
`-check-config` 与 `SIGHUP` 重载非法 target 以 `port_map[i].target: ...` 失败
且不打开设备，`unix:` 目标连接使用 `Dialer.DialContext("unix", path)`，保留
10s dial 超时、relay、空闲超时、`max_conns` 与 `Status`/`Stats` 语义；socket
可达性只在连接时检查，失败计 `Errors`/`LastError`。新增
`internal/porttarget/porttarget_test.go`、`internal/config/p73_port_target_test.go`
与 `cmd/fwdstack/p73_unix_target_daemon_test.go`，并在
`internal/portmap/portmap_test.go` 固定 `unix` network 拨号与 relay；真实 Unix
socket listener 经 `runDataplane` 完成 TCP 握手与双向转发。无新增配置字段/
flag/依赖/trace 事件，逐包热路径不变，无新增独立基准（`docs/benchmarks.md`
§71）。仍未支持 nexus 服务名 target、UDP 映射、CLI `direction: R` 与
`portmap.Status`/`Stats` 统计投影。详见 [CONFIG.md](CONFIG.md) §20、
[api-contract.md](api-contract.md) §23、[DESIGN.md](DESIGN.md) 附录 O、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §26、[FAQ.md](FAQ.md) §20、
[DEPLOYMENT.md](DEPLOYMENT.md) §20、[TRACE.md](TRACE.md) P73 与
[benchmarks.md](benchmarks.md) §71。

## 19. P74 `log_level` 诊断与 trace 降级可见性能力补充

P74 让 `log_level` 配置真正驱动 CLI 诊断 logger（`internal/logging`，stdlib
only）：`debug` 输出控制面阶段记录，默认 `info` 正常运行时 stderr 为空，`warn`
/`error` 逐级过滤；stdout 生命周期行与既有致命错误格式、退出码不变。trace 启动
探针失败或运行期每秒健康检查发现写失败时，通过 `OnStorageError` 输出一次
`fwdstack: warn: trace persistence degraded: ...`，启动行仅在降级时追加
`trace_degraded=true`；运行期降级后的 `Tracer.Close()` 不再返回存储错误，保证
干净关机退出 0。新增 `internal/logging` 包测试、跨包 config→logging 契约测试与
CLI 日志/降级测试，并更新既有 trace 降级契约测试；未新增配置字段/CLI flag/
第三方依赖或独立基准（`docs/benchmarks.md` §70）。`tuncake`/gVisor、nexus
`RemoteTransport`、port_map 统计投影与 `idle_timeout` 继承语义仍未落地。详见
[CONFIG.md](CONFIG.md) §19、[api-contract.md](api-contract.md) §22、
[DESIGN.md](DESIGN.md) 附录 N、[TRACE.md](TRACE.md) P74、
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §25 与
[benchmarks.md](benchmarks.md) §70。

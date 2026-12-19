# 跨平台数据面冒烟用例清单（Linux / macOS / Android / Windows）

> 状态：P21 落地（2026-12-13）；P22 增补 IPv6 三层用例与实跑记录；P26 在
> `main@cb01d46` 上复核三平台验证状态，并新增 XS-12 后端身份断言与 XS-13
> 构建产物/配置校验两个可执行冒烟用例；P28 扩展 macOS 数据面冒烟：新增
> darwin 双架构产物身份/后端隔离断言、darwin 模拟 target 协议矩阵统计、
> 原生 `TestPlatformSmokeDarwin`，以及不支持平台 TUN 错误契约，并记录 Linux
> 本机可执行结果；P30 增补 IPv6 扩展头跨平台契约与冒烟叶子统计；P32 把 IPv6
> 协议对照矩阵扩展到 linux/darwin/android 三套 target，补 UDPv6 零校验和拒绝
> 与 TCPv6 校验和拒绝用例，并新增 Android 产物身份/VpnService 编译冒烟；P33
> 把 IPv6 矩阵扩到 linux/darwin/android/windows 四套 target，新增 ICMPv6
> packet-too-big 与 UDPv6 坏长度拒绝用例，矩阵/分层/扩展头分别达到 40/24/24
> 条 target 叶子；P35 把矩阵检查收紧为“每 target 精确 10 个用例”，逐用例标注
> Linux/macOS/Windows 状态与未原生验证原因（见 CONTRACT-MATRIX.md §3.9）；
> P36 在 `main@578ca14` 上复验该矩阵，40/24/24 条叶子全部 PASS，并记录环境、
> 命令与日志路径（CONTRACT-MATRIX.md §3.10）；P39 在 `main@91fc152` 上复核
> 四 target 矩阵、三层、扩展头（40/24/24）、四目标交叉编译和真实 TUN 三路径，
> 结论不变，并把脚本输出片段同步到当前措辞；P41 把扩展头链上限加入四 target
> 契约，扩展头增至 7 个用例/target（28 叶子）；FS-iter(A) 在 `ec3fb85` 上再
> 扩到 12 个扩展头用例/target（48 叶子）和 13 个协议矩阵用例/target
> （52 叶子），三层保持 24；P42 在 `9af2af0` 上再补 6 条协议边界与 2 条
> 扩展头分片时序用例，协议矩阵 19 个用例/target（76 叶子）、扩展头 14 个
> （56 叶子），三层保持 24；P43 在 `90c8f61` 上复验同一规模（76/56/24，
> `Xplat` 11 个顶层用例/285 个 RUN 节点），并确认路由索引掩码预计算没有改变
> 契约行为（§4.9）；P46 在 `main@5b95b7a` 上把共享 `xplatTargets` 扩到
> linux/darwin/android/windows，IPv4 协议矩阵（7 用例/target，28 叶子）、IPv4
> 三层（24 叶子）和 UDP/TCP 转发契约均覆盖四 target，`Xplat` 为 11 个顶层
> 用例/351 个 RUN 节点，并新增 Windows 产物身份与契约编译冒烟（§4.10）。本文
> 把数据面在四个平台上的最小冒烟用例收敛成一张可复跑的清单，并记录本机
> （Linux）实跑结果；macOS/Windows 的原生执行由对应 runner 或设备按同一清单补跑。
>
> 范围：IP 解析、ICMP、UDP、TCP native 终结、路由查找、TUN/adapter 适配层与
> 跨平台契约。P51 起 `forward.Engine` 已有基础 IPv4/IPv6 转发并接入
> `hostpath`/`stats`/`clock`/UDP mux/ICMP；`conntrack`、`nat`、`portmap` 仍是
> stub，`queue/fifo`、`queue/shaper`（`shaper`/`fair`/`prio`；`fair` 支持可选
> `ecn_threshold`/`flow_ecn_threshold`，`prio` 支持可选 `ecn_threshold` 阈值
> ECN 标记）可由 CLI 按配置自动挂载，`queue/tuncake` 仍为 stub，
> 不属于本轮平台冒烟范围。
> 完整发布门禁见
> [release-e2e.md](release-e2e.md)，平台差异见 [PLATFORMS.md](PLATFORMS.md)。

## 1. 用例分层与判定

| 分层 | 含义 | 本机可执行 | 判定 |
|---|---|---|---|
| L1 构建与单测 | `gofmt`/`go build`/`go vet`/`go test` | 是（Linux） | 退出码 0，无 FAIL |
| L2 平台身份 | `fwdstack -platform-info` 的 GOOS/后端/权限/信号字段 | 是（当前宿主） | 字段与平台契约一致 |
| L3 契约矩阵 | `internal/contracts` 的 ICMP/UDP/TCP（含 IPv4/IPv6 与扩展头）xplat 用例 | 是（linux/darwin/android/windows 四套 target，均在本机模拟执行） | 每个顶层用例 PASS |
| L4 适配层契约 | Wintun 包边界、tundev 共享封装、Windows 选项拒绝 | 部分是（不加载 DLL 的用例） | 每个用例 PASS |
| L5 真实设备 | Linux TUN、Windows Wintun 适配器 | 仅 Linux（root + `/dev/net/tun`） | 路径逐字节一致、统计齐全 |
| L6 目标编译 | 非宿主目标的 `go build` + 测试二进制编译 | 是（Linux 交叉编译） | 所有目标编译通过 |

结果标记：

- **PASS**：本机已执行并通过；
- **COMPILE-ONLY**：本机只验证交叉编译，未执行目标平台二进制；
- **NATIVE-ONLY**：必须在目标平台原生执行，本机不执行；
- **SKIP**：前置条件不满足（如无 TUN、无 DLL、无管理员权限），需记录原因。

当前验证状态总览（P46 复核，2026-12-19，`main@5b95b7a`）：

| 平台 | L1 构建/单测 | L2 平台身份 | L3 契约矩阵 | L4 适配层 | L5 真实设备 | L6 交叉编译 |
|---|---|---|---|---|---|---|
| Linux（本机） | **PASS** | **PASS** | **PASS**（IPv4 四平台 52/52、IPv6 四平台 156/156；`Xplat` 351 RUN 节点） | **PASS** | **PASS**（TUN） | **PASS** |
| macOS | **COMPILE-ONLY** | **NATIVE-ONLY**（`TestPlatformSmokeDarwin` 已编译） | **PASS**（模拟 darwin target 本机执行）/ **NATIVE-ONLY** | **NATIVE-ONLY**（`TestContractUnsupportedPlatformDevice` 已编译） | **SKIP**（无树内后端） | **COMPILE-ONLY**（arm64 + amd64） |
| Android | **COMPILE-ONLY** | **COMPILE-ONLY**（`TestPlatformSmokeAndroid` 已编译） | **PASS**（模拟 android target 本机执行）/ **COMPILE-ONLY** | **PASS**（fd 共享封装）/ **NATIVE-ONLY**（设备 fd） | **NATIVE-ONLY**（VpnService） | **COMPILE-ONLY**（arm64） |
| Windows | **COMPILE-ONLY** | **NATIVE-ONLY**（PlatformSmokeWindows 已编译） | **PASS**（模拟 windows target 本机执行）/ **COMPILE-ONLY** | **PASS**（不加载 DLL）/ **NATIVE-ONLY**（DLL） | **NATIVE-ONLY**（Wintun） | **COMPILE-ONLY**（含 P46 产物身份与契约编译） |

IPv4/IPv6 协议对照矩阵的逐用例状态见
[CONTRACT-MATRIX.md §3.9–§3.15](CONTRACT-MATRIX.md#315-p46-windowsandroid-矩阵补齐2026-12-19)：
P46 起 IPv4 矩阵每 target 7/7（28 叶子）、IPv6 矩阵每 target 19/19（76 叶子），
四侧签名一致。Linux 为原生 **PASS**；macOS、Windows 与 Android 由 Linux 模拟
target 验证（**PASS(SIM)**），原生执行仍为 **NATIVE-ONLY**，原因分别是无
macOS runner / 无树内 darwin TUN，无 Windows runner / `wintun.dll`，以及无
Android 设备/模拟器执行 `VpnService.establish()`。Windows/Android 的产物
身份、平台契约测试编译检查在 P46 已纳入本机冒烟。

P36 复验（`main@578ca14`，`2026-12-13T23:43:47+08:00`）重新执行了矩阵、
三层与扩展头三套用例：linux/darwin/android/windows 的协议矩阵为 10/10 每
target（40/40），三层为 6/6 每 target（24/24），扩展头为 6/6 每 target
（24/24）；`smoke-xplat.sh` 完成四目标交叉编译并输出
`smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)`。
证据文件为 `out/p36-matrix/`（被 git 忽略），命令与逐 target 叶子数见
[CONTRACT-MATRIX.md §3.10](CONTRACT-MATRIX.md#310-p36-ipv6-三平台矩阵复验2026-12-13)。

P39 复核（`main@91fc152`，2026-12-14）在 P37/P38 合并后重跑同一清单：P37 只改
路由索引，P38 只改 UDP 基准/UDP 契约（IPv4 协议矩阵因此增加 UDP 长度/填充
用例），四 target IPv6 矩阵、三层和扩展头仍为 40/24/24，`smoke-xplat.sh`
仍完成四目标交叉编译与产物身份校验；真实 TUN 三路径也在本轮以 `sudo` 复跑
通过。复核命令、环境和输出见 §4.4。

FS-iter(A) 在 `main@ec3fb85` 上扩充了两套 IPv6 用例：协议矩阵每协议增加一条
扩展头端到端用例，达到 13 个用例/target（52/52 叶子）；扩展头新增 AH 长度、
混合链、fragment-after-ext、no-next-header 与截断 AH，达到 12 个用例/target
（48/48 叶子）；三层转发保持 6 个用例/target（24/24）。`smoke-xplat.sh` 对
协议矩阵继续精确校验 4/5/4 条，对扩展头改为精确 12 条并逐条校验新增叶子，
整组 `-run Xplat` 为 11 个顶层用例、247 个 RUN 节点。实跑记录见 §4.7，
契约记录见 [CONTRACT-MATRIX.md §3.13](CONTRACT-MATRIX.md#313-fs-itera-ipv6-扩展头与协议矩阵扩充2026-12-14)。

P42 在 `main@9af2af0` 上补 6 条协议边界（入站 echo reply 消费、短 echo 拒绝、
UDP 零长度交付、UDP 长度小于头、TCP data offset、TCP fragment 直接注入）与
2 条扩展头分片时序（fragment 在目的选项之前、非首片不透明载荷），协议矩阵
达到 19 个用例/target（76/76 叶子），扩展头达到 14 个（56/56），三层保持
24；`-run Xplat` 为 11 个顶层用例、285 个 RUN 节点。实跑记录见 §4.8，契约
记录见 [CONTRACT-MATRIX.md §3.14](CONTRACT-MATRIX.md#314-p42-ipv6-协议与扩展头交叉补测2026-12-14)。

P46 在 `main@5b95b7a` 上补齐 Windows/Android 的 IPv4 侧矩阵：共享
`xplatTargets` 扩到 linux/darwin/android/windows，IPv4 协议矩阵 7 用例/target
（28 叶子）、IPv4 三层 24 叶子，UDP/TCP 转发与并发契约同步覆盖四 target，
IPv6 套件复用同一 target 列表；`smoke-xplat.sh` 增加 IPv4 逐 target 精确计数、
windows/amd64 产物身份/后端隔离与 Windows 平台/Wintun 契约编译检查。实跑
记录见 §4.10，契约记录见
[CONTRACT-MATRIX.md §3.15](CONTRACT-MATRIX.md#315-p46-windowsandroid-矩阵补齐2026-12-19)。

## 2. 环境与通用命令

本机记录（P26 首次记录，P39 复核沿用同一主机）：

| 项 | 值 |
|---|---|
| 主机 / 内核 | `xc-pc-linux` / `Linux 5.15.0-139-generic` |
| 架构 / Go | `linux/amd64` / `go1.23.1` |
| cgo | `CGO_ENABLED=0`（发布冒烟要求 cgo=false） |
| 权限 | `appen` 普通用户 + 可免密 `sudo`；`/dev/net/tun` 存在，L5 以 root 执行 |
| 基础工具 | `ip`、`ping`、`curl`、`python3`、`sha256sum` 均可用 |
| 基线 | P46：`origin/main@5b95b7a`；P39：`origin/main@91fc152`；P26：`origin/main@cb01d46` |

通用入口（在仓库根目录执行；Go 不在 PATH 时先 `export PATH=/usr/local/go/bin:$PATH`）：

```sh
# 一键非宿主目标编译 + 平台/适配层/三层契约冒烟
./scripts/smoke-xplat.sh

# 只做交叉编译与测试二进制编译
./scripts/cross-check.sh

# 分层契约：ICMP/UDP/TCP 每层至少 2 条断言
go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v
# IPv6 分层契约：ICMPv6/UDPv6/TCPv6 每层至少 2 条断言
go test ./internal/contracts -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v

# 完整 xplat 转发一致性矩阵（IPv4/IPv6 矩阵与转发契约均含 linux/darwin/android/windows）
go test ./internal/contracts -run Xplat -count=1

# 平台身份
CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info
```

## 3. 用例清单

### 3.1 Linux（原生执行）

| ID | 层 | 用例 | 命令 | 通过条件 | 本机结果 |
|---|---|---|---|---|---|
| LX-01 | L1 | 格式、编译、vet、全量测试 | `gofmt -l . && go build ./... && go vet ./... && go test ./... -count=1` | 无输出文件、全部包 `ok` | **PASS** |
| LX-02 | L1 | 契约竞态检查 | `go test -race ./internal/contracts ./internal/icmp ./internal/ip ./internal/udp ./internal/route -count=1` | 全部包 `ok` | **PASS** |
| LX-03 | L2 | 平台身份字段 | `CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info` | `goos=linux`、`tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true`、`cgo=false`、信号含 interrupt/terminated | **PASS** |
| LX-04 | L3 | ICMP/UDP/TCP 三层 xplat（IPv4，P46 扩四 target） | `go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v` | linux/darwin/android/windows × 3 层 × 2 条 = 24 条叶子全部 PASS | **PASS**（24/24） |
| LX-04b | L3 | ICMPv6/UDPv6/TCPv6 三层 xplat（P33） | `go test ./internal/contracts -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v` | linux/darwin/android/windows × 3 层 × 2 条 = 24 条 IPv6 叶子全部 PASS | **PASS**（24/24） |
| LX-04c | L3 | IPv6 扩展头 xplat（P30/P32/P33/P41/FS-A/P42） | `go test ./internal/contracts -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v` | linux/darwin/android/windows × 14 条 = 56 条叶子全部 PASS，包含链上限与分片时序 | **PASS**（56/56） |
| LX-04d | L3 | IPv6 四平台对照矩阵（P33/FS-A/P42） | `go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v` | linux/darwin/android/windows × 19 个用例 = 76 条叶子全部 PASS，四侧签名一致 | **PASS**（76/76） |
| LX-04e | L3 | IPv4 四平台对照矩阵（P46） | `go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v` | linux/darwin/android/windows × (ICMP 2 + UDP 3 + TCP 2) = 28 条叶子全部 PASS，四侧签名一致 | **PASS**（28/28） |
| LX-05 | L3 | 完整 xplat 转发矩阵 | `go test ./internal/contracts -run Xplat -count=1 -v` | 11 个顶层用例全部 PASS | **PASS**（11 个顶层用例 / 351 个 RUN 节点，P46 复核；P42/P43 为 285 节点） |
| LX-06 | L4 | Wintun/Tundev 共享封装 | `go test ./internal/wintun ./internal/tunio/tundev -run TestContract -count=1 -v` | 包边界、ring 容量、Android fd 重建/超长包用例 PASS | **PASS**（4 个用例） |
| LX-07 | L5 | 真实 TUN ICMP | `sudo ./scripts/e2e-product.sh`（先单独看 ICMP 段） | `ping -c 5` 退出 0、丢包 0%、收到 5 个 reply | **PASS**（5/5，RTT 0.06 ms） |
| LX-08 | L5 | 真实 TUN UDP | 同上脚本 UDP 段 | 5 个 datagram 全部原样回显 | **PASS**（5/5，RTT 0.036 ms） |
| LX-09 | L5 | 真实 TUN TCP | 同上脚本 TCP 段 | 40 B 小响应逐字节一致；256 KiB 大响应 SHA-256 一致 | **PASS**（262144 B，2,097 Mb/s） |
| LX-10 | L5 | 进程统计与清理 | 同上脚本结束 | `icmp_replies>=1`、`udp_echoes>=5`、`accepted>=2`、`parse_errors=0`，TUN/路由被清理 | **PASS** |
| LX-11 | L6 | 非宿主目标编译 | `./scripts/cross-check.sh` | windows/amd64、android/arm64、darwin/arm64、darwin/amd64 的 `go build` 与 `go test -exec=true` 全部通过 | **PASS** |
| LX-12 | L2 | 后端身份断言（XS-12） | `./scripts/smoke-xplat.sh` 的 “backend identity” 段 | `goos`/`goarch` 与 `go env` 一致；Linux 下 `tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true`；`config_dir`/`state_dir`/`shutdown_signals` 非空 | **PASS** |
| LX-13 | L1+L2 | 构建产物与配置校验（XS-13） | `./scripts/smoke-xplat.sh` 的 “host binary” 段 | `-version` 含 `VERSION`；二进制 `-platform-info` 与 `go run` 逐字段一致；`examples/fwdstack.yaml` 通过 `-check-config`，非法 YAML 被拒并输出 `invalid configuration` | **PASS** |

真实 TUN 用例需要 root 和 `/dev/net/tun`，并保证 `fwdst0`、`198.18.0.0/24`、
端口 18080/18081/19000 未被占用。失败排查见 [E2E.md](E2E.md) §7。若机器没有
root/TUN，把 LX-07–LX-10 标为 **SKIP**，不要用内存 sink 结果替代。

XS-12/XS-13 直接内置在 `smoke-xplat.sh` 中，不做平台分叉判定，而是按当前宿主
的 GOOS 选择期望值；因此 Linux/macOS/Windows 原生跑同一个脚本即可复用这两条
用例，无需额外维护三份断言。

### 3.2 macOS（原生执行 / Linux 上仅编译）

macOS 在树内没有 TUN 后端（`tunio.Open` 返回明确的不支持错误），因此真实 TUN
路径不适用；数据面用例的价值是验证纯 Go 的 IP/ICMP/UDP/TCP 与路由在 darwin
上语义一致，以及 build tag 没有把 linux 专用代码带进来。

| ID | 层 | 用例 | 命令（在 macOS 上） | 通过条件 | 本机状态 |
|---|---|---|---|---|---|
| MAC-01 | L1 | 短测试全套 | `CGO_ENABLED=0 go test -short ./... -count=1` | 全部包 `ok` | **COMPILE-ONLY** |
| MAC-02 | L2 | 平台身份 | `CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info` | `goos=darwin`、`tun_backend=unsupported (build-only)`、`vnet_hdr=false`、`cgo=false`、信号含 interrupt/terminated | **NATIVE-ONLY** |
| MAC-03 | L3 | 三层 xplat（IPv4 + IPv6 + 扩展头） | `go test ./internal/contracts -run 'Xplat.*(LayeredForwardingContract|ExtensionHeaderContract)' -count=1 -v` | ICMP/UDP/TCP、ICMPv6/UDPv6/TCPv6 与 IPv6 扩展头各至少 2 条 PASS；darwin target 在宿主上真实执行 | **COMPILE-ONLY** |
| MAC-04 | L3 | 完整 xplat 矩阵 | `go test ./internal/contracts -run Xplat -count=1` | 11 个顶层用例 PASS | **COMPILE-ONLY** |
| MAC-05 | L4 | tundev / 非 Linux 后端契约 | `go test ./internal/tunio/... ./internal/wintun -count=1` | 共享封装用例 PASS；`Open` 对不支持的后端返回明确错误 | **COMPILE-ONLY** |
| MAC-06 | L5 | 真实 TUN | — | 不适用（无树内 TUN 后端） | **SKIP** |
| MAC-07 | L6 | 四目标交叉编译 | `SMOKE_TARGETS="windows/amd64 android/arm64 darwin/arm64 darwin/amd64" ./scripts/smoke-xplat.sh` | 所有目标编译通过，darwin 两个架构都包含 | **COMPILE-ONLY**（Linux 侧已验证） |
| MAC-08 | L2/L1 | 后端身份与产物校验（XS-12/XS-13） | `./scripts/smoke-xplat.sh` | `tun_backend=unsupported (build-only)`、`vnet_hdr=false`；二进制与 `go run` 输出一致；合法/非法配置校验符合预期 | **NATIVE-ONLY** |
| MAC-09 | L2 | darwin 平台身份冒烟（P28） | `go test ./internal/platform -run TestPlatformSmokeDarwin -count=1 -v` | `goos=darwin`、`tun_backend=unsupported (build-only)`、`vnet_hdr=false`、权限提示含 `no TUN backend`、信号含 interrupt/terminated、目录覆盖生效 | **NATIVE-ONLY**（Linux 上已编译） |
| MAC-10 | L4 | 不支持平台 TUN 错误契约（P28） | `go test ./internal/tunio -run TestContractUnsupportedPlatformDevice -count=1 -v` | `Open`/`FromFD` 都返回 nil 设备与包含 “implemented on Linux, Windows” 的错误，不 panic | **NATIVE-ONLY**（Linux 上已编译） |
| MAC-11 | L6 | darwin 双架构产物身份与后端隔离（P28） | `./scripts/smoke-xplat.sh` 的 “darwin binaries” 段（`cross-check.sh` 只验证编译，不校验产物身份） | `go version -m` 报告正确的 GOOS/GOARCH；产物含 `unsupported (build-only)`，且不含 Linux TUN / Wintun 后端标记 | **PASS**（本机执行） |
| MAC-12 | L3 | darwin 协议对照矩阵（P28/P46） | `go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v`；`smoke-xplat.sh` 的 “IPv4 data-plane profile” 段 | darwin target 精确出现 ICMP 2 + UDP 3 + TCP 2 = 7 个叶子 PASS，且 linux/darwin/android/windows 归一化签名一致 | **PASS**（本机执行） |
| MAC-13 | L3 | darwin IPv6 校验和边界（P32） | `go test ./internal/contracts -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v` | UDPv6 零校验和与 TCPv6 坏校验和分别在 darwin target 下被拒绝，签名与 linux/android 一致 | **PASS**（本机模拟 target） |

MAC-11/MAC-12 在 Linux 本机即可执行：前者交叉构建 darwin 两个架构并检查产物身份，
后者让四套模拟 target 在同一次 `go test` 中执行并比对归一化签名。MAC-09/MAC-10
是真正的 darwin build-tag 用例，Linux 只通过
`cross-check.sh` 的 `go test -exec=true` 验证编译，执行留给 `macos-latest`。

CI 对应：`macos-latest` 原生执行 `go test -short ./...`（包含 MAC-03/MAC-04/
MAC-09/MAC-10）与 `TestXplatLayeredForwardingContract`；Linux 侧
`cross-check.sh` 默认编译 `darwin/arm64` 与 `darwin/amd64` 的测试二进制，
`smoke-xplat.sh` 另外断言两个架构的产物身份与后端隔离，防止 build tag 漂移。
macOS 上如果 `go test` 触发了 linux 专用文件，说明 build tag 回归，应在合并前
修复。

### 3.3 Windows（原生执行 / Linux 上仅编译）

Wintun 是 packet ring，且创建适配器通常需要 Administrator 与同架构
`wintun.dll`。不加载 DLL 的配置/边界用例可以在普通用户下执行；真实收发必须
在 Windows 上完成。

| ID | 层 | 用例 | 命令（在 Windows 上） | 通过条件 | 本机状态 |
|---|---|---|---|---|---|
| WIN-01 | L1 | 短测试全套 | `go test -short ./... -count=1` | 全部包 `ok` | **COMPILE-ONLY** |
| WIN-02 | L2 | 平台身份 | `go run ./cmd/fwdstack -platform-info`（PowerShell） | `goos=windows`、`tun_backend=Wintun (wintun.dll)`、`vnet_hdr=false`、权限提示含 Administrator、关机信号只有 `interrupt` | **NATIVE-ONLY** |
| WIN-03 | L2 | 平台冒烟测试 | `go test ./internal/platform -run TestPlatformSmokeWindows -count=1 -v` | 后端、vnet_hdr、权限、信号、目录字段 PASS | **NATIVE-ONLY**（Linux 上被 build tag 排除） |
| WIN-04 | L4 | Wintun 选项拒绝 | `go test ./internal/tunio -run TestContractWindows -count=1 -v` | `MultiQueue`/`VnetHdr`/负 MTU/过小 MTU/过长名称在加载 DLL 前被拒绝；`FromFD` 明确不支持 | **NATIVE-ONLY**（Linux 上被 build tag 排除） |
| WIN-05 | L4 | Wintun 包与 ring 边界 | `go test ./internal/wintun -run TestContract -count=1 -v` | 每次读写恰好一个完整 IP 包、包长上限 65535 B、ring 容量校验 PASS | **PASS**（不加载 DLL，Linux 也执行） |
| WIN-06 | L5 | 真实 Wintun 适配器收发 | 手工清单，见 §3.4 | 打开 `fwdst0`、MTU 1500、单包往返成功、`Close` 幂等 | **NATIVE-ONLY**（需 DLL + 管理员） |
| WIN-07 | L6 | 非宿主目标编译 | Linux 侧 `./scripts/cross-check.sh`；Windows 原生以 WIN-01 为准 | windows/amd64 编译与测试二进制编译通过 | **COMPILE-ONLY**（Linux 侧已验证） |
| WIN-08 | L2/L1 | 后端身份与产物校验（XS-12/XS-13） | `./scripts/smoke-xplat.sh`（管理员或普通用户均可） | `tun_backend=Wintun (wintun.dll)`、`vnet_hdr=false`；二进制与 `go run` 输出一致；合法/非法配置校验符合预期 | **NATIVE-ONLY** |
| WIN-09 | L6 | windows/amd64 产物身份与后端隔离（P46） | `./scripts/smoke-xplat.sh` 的 “windows binary” 段 | `go version -m` 报告 `GOOS=windows GOARCH=amd64`；产物含 `Wintun (wintun.dll)`，且不含 Linux TUN / Android VpnService 后端标记 | **PASS**（本机执行） |
| WIN-10 | L6 | Windows 平台/Wintun 契约测试编译（P46） | `./scripts/smoke-xplat.sh` 的 “windows platform and Wintun contracts” 段 | `TestPlatformSmokeWindows`（`./internal/platform`）与 `TestContractWindows`（`./internal/tunio`）的 windows/amd64 测试二进制编译通过；拒绝配置和 `FromFD` 用例仍由原生 runner 执行 | **PASS**（Linux 交叉编译）/ 原生执行 **NATIVE-ONLY** |

`go test -short ./...` 已经包含纯 Go 的 `internal/contracts` xplat 用例，因此
Windows 原生跑短测试即可覆盖四套 target 上 ICMP/UDP/TCP 的语义一致性；三层
冒烟的 `smoke-xplat.sh` 会额外检查四 target 每层通过数，建议在 Windows runner
上也跑一次。P46 起 Linux 侧冒烟还会校验 windows/amd64 产物身份并显式编译
WIN-03/WIN-04 对应的平台与 Wintun 契约测试二进制。

### 3.4 Windows 真实 Wintun 手工清单（WIN-06）

前置：Windows 10/11、管理员 PowerShell、与进程架构一致的 `wintun.dll`。

1. 把 `wintun.dll` 放到 `fwdstack.exe` 同目录，或设置
   `FWDSTACK_WINTUN_DLL`；
2. 运行 `fwdstack -platform-info`，确认 `tun_backend=Wintun (wintun.dll)`、
   `vnet_hdr=false`；
3. 用 `tunio.Open`（或集成 demo）创建 `fwdst0`，确认 MTU 为 1500；
4. 从一个完整 IPv4/IPv6 包写入并读回，确认没有 Ethernet 头、virtio-net 头或
   ring 头泄漏到上层；
5. 连续写入两个包，确认 `BatchSize()==1` 且不会把两个包拼进一次 send；
6. 关闭设备两次，确认 `Close` 幂等；检查适配器已从系统中移除。

任一步失败都记录 Windows 版本、`wintun.dll` 版本、进程架构与错误文本；这类
失败不能由 Linux 交叉编译替代。

### 3.5 Android（交叉编译 / 模拟目标）

Android 由宿主应用通过 `VpnService.establish()` 取得 fd，再交给
`tunio.FromVpnService`；fwdstack 不直接创建 TUN，也不需要 root。Linux CI 只能
交叉编译 android/arm64 并执行模拟 target，真实 fd 生命周期与网络重建留给设备/
模拟器。P32 在 IPv6 对照矩阵中把 android 作为独立 target（无 virtio-net
headroom），并新增 Android 产物身份与 VpnService 契约编译检查；P33 起矩阵
同时覆盖 windows target；P46 起 IPv4 协议矩阵、三层与 UDP/TCP 转发契约同样在
android target 上执行。

| ID | 层 | 用例 | 命令（在 Linux 或设备上） | 通过条件 | 本机状态 |
|---|---|---|---|---|---|
| AND-01 | L1 | android/arm64 构建 | `CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./...` | 全部包编译通过 | **PASS**（交叉编译） |
| AND-02 | L2 | Android 平台身份 | `CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -run TestPlatformSmokeAndroid ./internal/platform` | `goos=android`、`tun_backend=Android VpnService fd`、`vnet_hdr=false`、权限提示含 `VpnService`、信号含 interrupt/terminated | **COMPILE-ONLY**（Linux 上只编译） |
| AND-03 | L3 | IPv4/IPv6 四平台对照矩阵 android 叶子（P46） | `go test ./internal/contracts -run '^(TestXplatProtocolMatrix|TestXplatIPv6ProtocolMatrix)$' -count=1 -v` | IPv4 7/7 用例与 IPv6 19/19 用例在 android target 下全部 PASS，签名与 linux/darwin/windows 一致；IPv4/IPv6 分层各 6/6、扩展头 14/14 另计 | **PASS**（IPv4 28/28 叶子、IPv6 76/76 叶子，四侧签名一致） |
| AND-04 | L4 | VpnService fd 共享封装 | `go test ./internal/tunio/tundev -run TestContractAndroid -count=1 -v`；`CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -run TestContractAndroid ./internal/tunio ./internal/tunio/tundev` | `ReplaceFD` 保持 Device/名称/MTU/事件通道并关闭旧 fd；超长包返回 `io.ErrShortBuffer`；android 侧测试二进制编译通过 | **PASS**（共享封装本机执行）/ **COMPILE-ONLY**（android 专用用例） |
| AND-05 | L6 | android/arm64 产物身份与后端隔离 | `./scripts/smoke-xplat.sh` 的 “android binary” 段 | `go version -m` 报告 `GOOS=android GOARCH=arm64`；产物含 `Android VpnService fd`，且不含 Linux TUN / Wintun 后端标记 | **PASS**（本机执行） |
| AND-06 | L6 | 非宿主目标测试二进制编译 | `./scripts/cross-check.sh`（含 android/arm64） | android/arm64 的 `go build` 与 `go test -exec=true` 全部通过 | **PASS** |

AND-03 的 android target 与 darwin/windows 一样没有 virtio-net headroom，但保留
独立名字，避免 Android-only 的 fd/校验和回归被 macOS/Windows 签名掩盖；P46
起 IPv4/IPv6 协议矩阵、三层与 UDP/TCP 转发契约共用这个 target 列表。真实设备
上的 `VpnService.establish()`、`protect()` 配对与网络重建后 `ReplaceFD` 仍按
[PLATFORMS.md](PLATFORMS.md) §4 的设备清单执行，不能用模拟 target 代替。

## 4. 本机实跑结果（Linux）

P26 在 `origin/main@cb01d46` 上完成了下表全部用例；P39 在
`origin/main@91fc152` 上复跑了免 root 的 LX-01–LX-06、LX-11–LX-13，并以
`sudo` 复跑 LX-07–LX-10，结果一致（LX-05 的 RUN 节点数从 170 增至 208）。
P39 的真实 TUN 数字与命令见 §4.4；下表保留 P26 的原始证据，P46 的四 target
计数、命令与输出见 §4.10。

| 用例 | 结果 | 关键证据 |
|---|---|---|
| LX-01 | PASS | `gofmt -l .` 无输出；`go build ./...`、`go vet ./...` 通过；`go test ./...` 全部包 `ok` |
| LX-02 | PASS | `contracts/icmp/ip/udp/route` 在 `-race` 下全部 `ok` |
| LX-03 | PASS | `goos=linux goarch=amd64 cgo=false`、`tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true`、`shutdown_signals=interrupt,terminated` |
| LX-04 | PASS | 12/12 叶子：linux/darwin × ICMP/UDP/TCP × 2 |
| LX-04b | PASS | 24/24 叶子：linux/darwin/android/windows × ICMPv6/UDPv6/TCPv6 × 2 |
| LX-04c | PASS | 56/56 叶子：linux/darwin/android/windows × 扩展头 14 条 |
| LX-04d | PASS | 76/76 叶子：linux/darwin/android/windows × (ICMPv6 6 + UDPv6 7 + TCPv6 6) |
| LX-05 | PASS | 11 个顶层用例 PASS；`-v` 输出 P26 为 170、P39 为 208、FS-A 为 247、P42 为 285 个 RUN 节点 |
| LX-06 | PASS | `TestContractWintunPacketAndRingBoundaries` + 3 个 tundev 用例 PASS |
| LX-07 | PASS | ICMP `sent=5 received=5 loss=0.0% rtt_avg=0.074 ms` |
| LX-08 | PASS | UDP `sent=5 received=5 avg_rtt=0.055 ms` |
| LX-09 | PASS | TCP `small=40 B`、`large=262144 B`、`sha256=729b6981…6a7e421`、`2097.152 Mb/s` |
| LX-10 | PASS | demo stats：`accepted=2 icmp_replies=5 udp_echoes=5 parse_errors=0 dropped=0` |
| LX-11 | PASS | windows/amd64、android/arm64、darwin/arm64、darwin/amd64 的 build 与测试二进制编译全部通过 |
| LX-12 | PASS | `backend identity OK (linux/amd64, cgo=false)`；身份字段与 `go env` 及 LX-03 一致 |
| LX-13 | PASS | `host binary and config validation OK (fwdstack 0.7.0-dev …)`；非法网关地址族被拒 |

真实 TUN 基线（P26 本次写入 `/tmp`，未覆盖仓库内
[docs/e2e-baseline.json](e2e-baseline.json)）：

```json
{
  "captured_at": "2026-12-13T05:01:45Z",
  "commit": "cb01d46",
  "icmp": {"sent": 5, "received": 5, "loss_pct": 0.0, "rtt_avg_ms": 0.074},
  "udp":  {"sent": 5, "received": 5, "avg_rtt_ms": 0.055},
  "tcp":  {"small_bytes": 40, "large_bytes": 262144, "large_speed_mbps": 2097.152},
  "result": "pass"
}
```

P26 当时 `smoke-xplat.sh` 的结尾输出（历史记录）：

```text
smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin)
smoke-xplat: IPv6 extension header assertions OK (>= 2 each on linux+darwin)
smoke-xplat: VERSION=0.7.0
smoke-xplat: backend identity OK (linux/amd64, cgo=false)
smoke-xplat: host binary and config validation OK (fwdstack 0.7.0-dev (commit none, built unknown))
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64)
```

P39 起脚本已把 IPv6 断言扩到四 target，结尾输出以 §4.4 为准。

### 4.1 P28 macOS 冒烟扩展实跑（Linux 本机 / 2026-12-13）

分支：`p28-xplat-macos`，基于 `origin/main@358863a`。除本文档与
`scripts/{smoke-xplat,cross-check}.sh` 外，新增
`internal/platform/platform_darwin_smoke_test.go` 与
`internal/tunio/tunio_other_contract_test.go`；两者都是 darwin build-tag 用例，
Linux 上通过 `go test -exec=true` 验证编译。

| 用例 | 本机结果 | 关键证据 |
|---|---|---|
| MAC-09 | COMPILE-ONLY | `GOOS=darwin GOARCH=arm64 go test -exec=true ./internal/platform` 通过；实际执行留给 `macos-latest` |
| MAC-10 | COMPILE-ONLY | `GOOS=darwin GOARCH=arm64 go test -exec=true ./internal/tunio` 通过；实际执行留给 `macos-latest` |
| MAC-11 | PASS | `darwin/arm64`、`darwin/amd64` 产物 `go version -m` 均报告对应 GOOS/GOARCH；两者都含 `unsupported (build-only)`，且不含 `Linux TUN (/dev/net/tun)`、`Wintun (wintun.dll)` 标记 |
| MAC-12 | PASS | 6 个 darwin 叶子（ICMP/UDP/TCP × 2）PASS，日志逐条输出 `linux == darwin` 归一化签名 |

本机 `smoke-xplat.sh` 新增段落输出：

```text
smoke-xplat: darwin profile matrix OK (ICMP/UDP/TCP >= 2 each)
smoke-xplat: darwin/arm64 binary identity OK
smoke-xplat: darwin/amd64 binary identity OK
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

`cross-check.sh` 默认目标已扩展为
`windows/amd64 android/arm64 darwin/arm64 darwin/amd64`，因此 Linux CI 的
`smoke-xplat.sh` 会同时编译两个 darwin 架构的测试二进制，并校验产物身份。

本机未执行、仍待 macOS runner 的部分：MAC-09/MAC-10 的真实运行，以及
MAC-02/MAC-03/MAC-04 的原生 `-platform-info` 与契约执行；这些不能由 Linux
交叉编译替代。

### 4.2 P32 IPv6 三平台矩阵扩展实跑（Linux 本机 / 2026-12-13）

分支：`p32-ipv6-matrix-ext`，基于 `origin/main@4d80374`。除本文档与
`scripts/smoke-xplat.sh` 外，只修改 `internal/contracts` 的 IPv6 套件：
`xplat_ipv6_matrix_test.go` 把对照矩阵的 target 从 linux/darwin 扩到
linux/darwin/android，并新增 `UDPv6/zero-checksum-rejected` 与
`TCPv6/bad-checksum-rejected` 两个校验和边界用例；`xplat_ipv6_test.go` 与
`xplat_ipv6_ext_test.go` 复用同一 target 列表，使分层与扩展头套件也覆盖 android。

| 用例 | 本机结果 | 关键证据 |
|---|---|---|
| AND-01 | PASS | `CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./...` 通过 |
| AND-02 | COMPILE-ONLY | `go test -exec=true -run TestPlatformSmokeAndroid ./internal/platform` 通过编译 |
| AND-03 | PASS | 矩阵 24/24、分层 18/18、扩展头 18/18；每协议 × 3 target，日志逐条输出 `linux == darwin == android` 签名 |
| AND-04 | PASS / COMPILE-ONLY | `TestContractAndroidVpnFD*` 3 条共享封装用例本机 PASS；android 专用测试二进制编译通过 |
| AND-05 | PASS | `go version -m` 报告 `GOOS=android GOARCH=arm64`；产物含 VpnService 标记，不含 Linux TUN/Wintun 标记 |
| AND-06 | PASS | `cross-check.sh` 的 android/arm64 build 与测试二进制编译通过 |
| MAC-13 | PASS | darwin target 下 UDPv6 零校验和、TCPv6 坏校验和均被拒绝，签名与 linux/android 一致 |

本机 `smoke-xplat.sh` 新增/更新段落输出（P32 当时的措辞；P39 已改为四 target
精确计数，当前输出见 §4.4）：

```text
smoke-xplat: IPv6 profile matrix OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android)
smoke-xplat: android/arm64 binary identity OK
smoke-xplat: android contracts compile OK
```

Android 设备端仍未执行：真实 `VpnService.establish()`、`protect()` 配对和网络
重建后的 `ReplaceFD` 需要设备/模拟器，按 §3.5 与 PLATFORMS.md §4 补跑。

### 4.3 P33 IPv6 四目标矩阵扩展实跑（Linux 本机 / 2026-12-13）

分支：`p33-bench-ipv6-iter`，基于 `origin/main@8d51ca2`。只修改
`internal/contracts` 的 IPv6 套件与 `scripts/smoke-xplat.sh`：`xplatIPv6Targets`
在 linux/darwin/android 之外加入 windows（Wintun 整包、无 headroom），矩阵新增
`ICMPv6/packet-too-big`（ICMPv6 错误 MTU 下限钳制到 1280 并引用原包）与
`UDPv6/bad-length-rejected`（UDP 长度字段大于 IPv6 载荷时返回 `udp.ErrMalformed`
且不产生 egress）；分层、扩展头与协议矩阵统一覆盖四套 target。

矩阵规模从 8 用例 × 3 target 变为 10 用例 × 4 target：40 条 target 叶子；
分层套件 4 target × 3 层 × 2 = 24 条，扩展头套件 4 target × 6 = 24 条。

| 用例 | 本机结果 | 关键证据 |
|---|---|---|
| LX-04b | PASS | 分层 24/24；每层每 target 2 条，日志逐条输出 linux == darwin == android == windows 签名 |
| LX-04c | PASS | 扩展头 24/24；hop-by-hop/dest-options、hop-limit、routing、fragment-first/non-first、truncated 六条在四 target 一致 |
| LX-04d | PASS | 矩阵 40/40；ICMPv6 3 + UDPv6 4 + TCPv6 3 共 10 个用例 × 4 target |
| AND-03 | PASS | android target 10/10 用例、40/40 叶子；新增 packet-too-big 与 bad-length 的 android 签名与另外三侧一致 |
| WIN-03 | PASS | windows target 10/10 用例、40/40 叶子；Wintun 无 headroom 路径与 darwin 签名一致 |

本机 `smoke-xplat.sh` 新增/更新段落输出（P33 当时的措辞；P39 的矩阵结论行已
改为 `10 cases x 4 targets = 40 leaves`，见 §4.4）：

```text
smoke-xplat: IPv6 profile matrix OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 extension header assertions OK (>= 2 each on linux+darwin+android+windows)
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

Windows 原生 Wintun 收发与 Android 设备端 VpnService 仍未在本机执行，按 §5
在对应 runner/设备补跑。

### 4.4 P39 文档巡检复验（Linux 本机 / 2026-12-14）

分支：`p39-docs-iteration`，基于 `origin/main@91fc152`；只改文档，无生产代码
改动。环境：`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`；
普通用户 `appen`，通过免密 `sudo` 执行真实 TUN 验收。

执行命令：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
go test -race ./internal/contracts ./internal/icmp ./internal/ip ./internal/udp ./internal/route -count=1
CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info
go test ./internal/contracts -run Xplat -count=1 -v
./scripts/smoke-xplat.sh
./scripts/chaos-drill.sh
./scripts/release.sh
(cd dist && sha256sum -c ./*.sha256)
sudo ./scripts/e2e-product.sh
```

| 检查 | 结果 | 关键证据 |
|---|---|---|
| gofmt | PASS | 无输出 |
| build / vet | PASS | 无错误输出 |
| 全量测试 | PASS | 所有包 `ok`，无 FAIL |
| 竞态检查 | PASS | `contracts/icmp/ip/udp/route` 在 `-race` 下全部 `ok` |
| 平台身份 | PASS | `goos=linux goarch=amd64 cgo=false`、`tun_backend=Linux TUN (/dev/net/tun)`、`vnet_hdr=true` |
| xplat 矩阵 | PASS | 11 个顶层用例，208 个 RUN 节点 |
| `smoke-xplat.sh` | PASS | 退出码 0；40/24/24 条叶子；四目标交叉编译与产物身份通过 |
| `chaos-drill.sh` | PASS | 确定性断连/抖动/磁盘满与 trace 回退全部 PASS |
| `release.sh` | PASS | 生成 `fwdstack-0.7.0-linux-amd64.tar.gz` 与 `.sha256`，校验和验证通过 |
| `e2e-product.sh` | PASS | ICMP 5/5、loss 0.0%、RTT 0.082 ms；UDP 5/5、RTT 0.089 ms；TCP 262144 B 校验和一致；demo `parse_errors=0 dropped=0` |

P39 的真实 TUN 基线写入 `out/e2e-baseline.json`，未覆盖仓库内提交的
[docs/e2e-baseline.json](e2e-baseline.json)。本轮 TCP 吞吐为 131.072 Mb/s，
只说明路径正确，不作为容量基线。

`smoke-xplat.sh` 当前的关键输出：

```text
smoke-xplat: darwin profile matrix OK (ICMP/UDP/TCP >= 2 each)
smoke-xplat: IPv6 profile matrix OK (10 cases x 4 targets = 40 leaves)
smoke-xplat: darwin/arm64 binary identity OK
smoke-xplat: darwin/amd64 binary identity OK
smoke-xplat: android/arm64 binary identity OK
smoke-xplat: android contracts compile OK
smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 extension header assertions OK (>= 2 each on linux+darwin+android+windows)
smoke-xplat: VERSION=0.7.0
smoke-xplat: backend identity OK (linux/amd64, cgo=false)
smoke-xplat: host binary and config validation OK (fwdstack 0.7.0-dev (commit none, built unknown))
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

已知限制（P39 未改变）：

- macOS/Windows/Android 侧仍是 Linux 上的模拟 target，原生执行保持
  **NATIVE-ONLY**；没有新增 macOS/Windows runner 或 Android 设备证据。
- `release-e2e.sh` 本轮未执行；它串联的构建、冒烟、混沌和 `e2e-product.sh`
  已分别通过，完整发布报告仍按需在 root 环境复跑。
- 性能门禁和基准数字随机器负载变化；本次只确认功能与契约，不刷新基准表。

### 4.5 P40 IPv6 矩阵与部署边界复验（Linux 本机 / 2026-12-14）

分支：`p40-docs-ipv6`，基于 `origin/main@9bdd43e`；只改文档，无生产代码改动。
环境：`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`。

执行命令：

```sh
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6LayeredForwardingContract$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts \
  -run '^TestXplatIPv6ExtensionHeaderContract$' -count=1 -v
./scripts/smoke-xplat.sh
```

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv6 协议矩阵 | PASS | 10 用例 × 4 target = 40/40 叶子，0 FAIL |
| IPv6 三层转发 | PASS | 24/24 叶子，0 FAIL |
| IPv6 扩展头 | PASS | 24/24 叶子，0 FAIL |
| `smoke-xplat.sh` | PASS | 退出码 0；40 leaves；四目标交叉编译与身份校验通过 |

平台状态与 §4.4 相同：Linux 原生 PASS；macOS、Windows 与 Android 仍为 Linux
上模拟 target 的 PASS(SIM)，原生执行保持 NATIVE-ONLY。部署边界写入
[DEPLOYMENT.md](DEPLOYMENT.md) §2.1，矩阵复验记录见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.11。

### 4.6 P41 IPv6 扩展头链上限契约（Linux 本机 / 2026-12-14）

分支：`p41-contract-extlimit`，基于 `origin/main@682fde6`；只新增契约测试，
不改生产代码。环境：`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、
`CGO_ENABLED=0`。`TestXplatIPv6ExtensionHeaderContract` 新增
`extension-chain-limit`：16 层目的选项头仍能解析出 UDP，17 层返回
`ip.ErrMalformed`。

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv6 协议矩阵 | PASS | 40/40 叶子，0 FAIL |
| IPv6 三层转发 | PASS | 24/24 叶子，0 FAIL |
| IPv6 扩展头 | PASS | 7 用例 × 4 target = 28/28 叶子（新增 `extension-chain-limit`） |
| `smoke-xplat.sh` | PASS | 退出码 0；四目标交叉编译与身份校验通过 |

平台状态不变：Linux 原生 PASS；macOS、Windows 与 Android 仍为 Linux 上模拟
target 的 PASS(SIM)，原生执行保持 NATIVE-ONLY。契约记录见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.12。

### 4.7 FS-iter(A) IPv6 扩展头与协议矩阵扩充（Linux 本机 / 2026-12-14）

分支：`fs-next-contract`，基于 `origin/main@ec3fb85`；只改
`internal/contracts` 与 `scripts/smoke-xplat.sh`，不改生产代码。环境同
§4.4（`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`）。

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv6 协议矩阵 | PASS | 13 用例 × 4 target = 52/52 叶子，四侧签名一致 |
| IPv6 扩展头 | PASS | 12 用例 × 4 target = 48/48 叶子，新增 5 条四侧一致 |
| IPv6 三层转发 | PASS | 24/24 叶子，未改动 |
| `Xplat` 全组 | PASS | 11 个顶层用例、247 个 RUN 节点、0 FAIL |
| `smoke-xplat.sh` | PASS | 退出码 0；精确校验协议矩阵 4/5/4 与扩展头 12 条，四目标交叉编译与产物身份通过 |

新增扩展头叶子：`ah-header-lengths`、`mixed-chain-order`、
`fragment-after-dest-options`、`no-next-header`、`truncated-ah-rejected`；
新增协议矩阵叶子：`ICMPv6/echo-behind-ext-chain`、
`UDPv6/datagram-behind-ext-chain`、`TCPv6/handshake-behind-ext-chain`。
平台状态不变：Linux 原生 PASS；macOS、Windows 与 Android 为 Linux 上模拟
target 的 PASS(SIM)。契约记录见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.13。

### 4.8 P42 IPv6 协议与扩展头交叉补测（Linux 本机 / 2026-12-14）

分支：`p42-contract-iter`，基于 `origin/main@9af2af0`；新增 8 条契约用例并
同步 `scripts/smoke-xplat.sh` 计数，不改生产代码。环境同 §4.4
（`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`）。

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv6 协议矩阵 | PASS | 19 用例 × 4 target = 76/76 叶子，0 FAIL，四侧签名一致 |
| IPv6 扩展头 | PASS | 14 用例 × 4 target = 56/56 叶子，0 FAIL |
| IPv6 三层转发 | PASS | 24/24 叶子，未改动 |
| `Xplat` 全组 | PASS | 11 个顶层用例、285 个 RUN 节点、0 FAIL |
| `smoke-xplat.sh` | PASS | 退出码 0；精确校验协议矩阵 6/7/6 与扩展头 14 条，四目标交叉编译与产物身份通过 |

新增协议矩阵叶子：`ICMPv6/echo-reply-consumed`、
`ICMPv6/short-echo-rejected`、`UDPv6/zero-length-datagram`、
`UDPv6/length-below-header-rejected`、`TCPv6/data-offset-rejected`、
`TCPv6/fragment-direct-inject-rejected`；新增扩展头叶子：
`fragment-before-dest-options`、`non-first-fragment-opaque-payload`。

平台状态不变：Linux 原生 PASS；macOS、Windows 与 Android 为 Linux 上模拟
target 的 PASS(SIM)。契约记录见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.14。

### 4.9 P43 路由索引复验与矩阵收尾（Linux 本机 / 2026-12-14）

分支：`p43-fwd-gate`，基于 `origin/main@90c8f61`。本轮只改
`internal/route` 的索引掩码预计算、`bench` 基准/门禁与文档，不改契约用例与
生产协议行为；在提交前复跑 IPv6 矩阵，确认数据面契约未受影响。环境同
§4.4（`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`）。

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv6 协议矩阵 | PASS | 19 用例 × 4 target = 76/76 叶子，四侧签名一致 |
| IPv6 扩展头 | PASS | 14 用例 × 4 target = 56/56 叶子 |
| IPv6 三层转发 | PASS | 24/24 叶子 |
| `Xplat` 全组 | PASS | 11 个顶层用例、285 个 RUN 节点、0 FAIL |
| `smoke-xplat.sh` | PASS | 退出码 0；精确校验协议矩阵 6/7/6 与扩展头 14 条，四目标交叉编译与产物身份通过 |

本轮计数与 P42（§4.8）一致，说明把逐包掩码计算移到快照构建时只影响查找
成本，不改变包头解释、校验和或转发结果。平台状态不变：Linux 原生 PASS；
macOS、Windows 与 Android 为 Linux 上模拟 target 的 PASS(SIM)。性能数据见
[benchmarks.md §35](benchmarks.md)，契约记录见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md) §3.14。

### 4.10 P46 Windows/Android 四 target 矩阵补齐（Linux 本机 / 2026-12-19）

分支：`p46-par-xplat-targets`，基于 `origin/main@5b95b7a`；只改
`internal/contracts`、`scripts/smoke-xplat.sh` 与文档，不改生产代码。环境同
§4.4（`xc-pc-linux`、Linux 5.15、amd64、Go 1.23.1、`CGO_ENABLED=0`）。

本轮把共享 `xplatTargets` 从 linux/darwin 扩到 linux/darwin/android/windows，
使 IPv4 协议矩阵、IPv4 三层与 UDP/TCP 转发/并发契约和 IPv6 套件共用同一组
target；Android 代表 VpnService fd 整包语义，Windows 代表 Wintun 整包语义，
均为 0 字节 headroom。`TestXplatProtocolMatrix` 与 IPv6 矩阵一样校验四侧归一化
签名逐字节一致。

| 检查 | 结果 | 关键证据 |
|---|---|---|
| IPv4 协议矩阵 | PASS | 7 用例 × 4 target = 28/28 叶子，0 FAIL，四侧签名一致 |
| IPv4 三层转发 | PASS | 4 target × 3 层 × 2 = 24/24 叶子，0 FAIL |
| IPv6 协议矩阵 | PASS | 19 用例 × 4 target = 76/76 叶子，未回退 |
| IPv6 三层 / 扩展头 | PASS | 24/24、56/56 叶子，未回退 |
| `Xplat` 全组 | PASS | 11 个顶层用例、351 个 RUN 节点、0 FAIL（P42/P43 为 285） |
| `smoke-xplat.sh` | PASS | 退出码 0；IPv4 28 叶子、IPv6 76 叶子、四目标交叉编译与产物身份/契约编译全部通过 |

执行命令：

```sh
gofmt -l .
go build ./...
go vet ./...
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatProtocolMatrix$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v
CGO_ENABLED=0 go test ./internal/contracts -run Xplat -count=1 -v
./scripts/smoke-xplat.sh
```

`smoke-xplat.sh` 新增/更新的关键输出：

```text
smoke-xplat: linux/darwin/android/windows IPv4 data-plane profile (simulated targets, host execution)
smoke-xplat: IPv4 profile matrix OK (7 cases x 4 targets = 28 leaves)
smoke-xplat: linux/darwin/android/windows IPv6 data-plane profile (simulated targets, host execution)
smoke-xplat: IPv6 profile matrix OK (19 cases x 4 targets = 76 leaves)
smoke-xplat: windows binary (amd64 identity and backend isolation)
smoke-xplat: windows/amd64 binary identity OK
smoke-xplat: windows platform and Wintun contracts (compile-only)
smoke-xplat: windows contracts compile OK
smoke-xplat: host platform, adapter and linux/darwin/android/windows forwarding contracts
smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)
smoke-xplat: IPv6 extension header assertions OK (14 each on linux+darwin+android+windows)
smoke-xplat: OK (cross targets: windows/amd64 android/arm64 darwin/arm64 darwin/amd64)
```

平台边界未放宽：Linux 原生 PASS；macOS、Windows、Android 的矩阵执行仍是在
Linux 上模拟 target 的 **PASS(SIM)**；Windows 真实 Wintun（`wintun.dll` +
管理员）与 Android 设备端 `VpnService` 仍为 **NATIVE-ONLY**。Windows/Android
新增的本机证据是产物身份与后端隔离、以及平台/Wintun/VpnService 契约测试的
交叉编译检查。

## 5. 未在本机执行的项目

P39 补跑了 Linux 的免 root 用例，并以 `sudo` 复跑真实 TUN 三路径；仍未执行
的项目与原因如下（结论未变）：

| 项目 | 原因 | 补跑位置 / 方式 |
|---|---|---|
| macOS 原生 `go test -short ./...` | 本机是 Linux，不能执行 darwin 二进制 | `macos-latest` CI job，或一台 macOS 开发机 |
| macOS `-platform-info` 与无 TUN 错误路径 | 同上 | macOS 本机，按 MAC-02/MAC-05 |
| macOS `TestPlatformSmokeDarwin` / `TestContractUnsupportedPlatformDevice` | darwin build tag 在 Linux 被排除，只编译不执行 | `macos-latest` 的 `go test -short ./...`，按 MAC-09/MAC-10 |
| Windows 原生平台/Wintun 契约 | Linux 上 `windows` build tag 被排除；P46 已增加产物身份与测试二进制编译检查，但仍不执行 | `windows-latest` CI job，或 Windows 开发机，按 WIN-01–WIN-05 |
| Windows 真实 Wintun 收发 | 需要 DLL、管理员和真实适配器 | Windows 设备，按 §3.4 |
| Android 设备端 VpnService fd | P32/P46 已覆盖四 target 模拟矩阵、共享 fd 封装与 VpnService 契约编译；真实 `establish()`/`protect()`/网络重建仍需设备 | Android 设备/模拟器，见 [PLATFORMS.md](PLATFORMS.md) §4 |

## 6. 维护约定

- 新增平台或适配层时，先补本清单的行，再补测试；文档中的命令必须能在当前
  仓库直接执行。
- 每次复验都要记录日期、基线 commit、运行用户/权限和命令；脚本输出措辞变化时，
  同步更新本页的“当前输出”片段，历史片段保留并标注时点。
- 任何 **NATIVE-ONLY** 用例在目标平台失败，都应附上 GOOS/GOARCH、内核或
  Windows 版本、Go 版本、命令和完整错误文本。
- 真实 TUN/Wintun 的结果只用于路径与内容正确性，不作为吞吐承诺；数字随共享
  机器负载变化。
- 与 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)、[PLATFORMS.md](PLATFORMS.md)、
  [E2E.md](E2E.md) 的用例重叠时，以本页的 ID 引用，避免三处维护不同断言。

相关入口：[文档索引](README.md)、[跨平台部署](PLATFORMS.md)、
[契约矩阵](CONTRACT-MATRIX.md)、[真实 TUN 验收](E2E.md)、
[发布前 E2E](release-e2e.md)。

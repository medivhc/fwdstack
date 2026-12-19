# 平台支持：Linux / Windows / Android

> 状态：W-40 落地（2026-12-12）；P16 增补 linux/darwin TCP/UDP 转发一致性
> 契约（2026-12-13）；P32 把 IPv6 协议对照矩阵扩到 linux/darwin/android，
> 并在跨平台冒烟中增加 Android 产物身份与 VpnService 编译检查；P33 再把
> IPv6 矩阵扩到 windows（Wintun 整包），补 Packet Too Big 与 UDPv6 坏长度
> 拒绝用例；P40 在 `origin/main@9bdd43e` 上复验 IPv6 四 target 矩阵（40/24/24
> 条叶子），并把三平台状态与部署边界同步到 `DEPLOYMENT.md` §2.1。P41 把扩展
> 头契约扩到 7 用例 × 4 target（28 条叶子），固定 16 层扩展头链上限；
> FS-iter(A) 在 `ec3fb85` 上再扩到 12 个扩展头用例（48 叶子）与 13 个协议
> 矩阵用例（52 叶子），三层保持 24；P42 再补 6 条协议边界与 2 条扩展头分片
> 时序用例，协议矩阵 76、扩展头 56 条目标叶子；P46 把共享 `xplatTargets`
> 扩到 linux/darwin/android/windows，IPv4 协议矩阵 28 叶子、三层 24 叶子与
> UDP/TCP 转发契约均在四 target 上执行，并新增 Windows 产物身份与契约编译
> 冒烟。本文说明三个
> 平台的 TUN 后端、构建/测试矩阵、路径/权限/
> 信号差异，以及 Windows Wintun 与 Android VpnService fd 的共享封装。数据面
> 本身的完成度仍以 [README](../README.md) 和 [FAQ](FAQ.md) 为准。

## 1. 支持矩阵

| 平台/架构 | TUN 后端 | 构建与测试 | 运行时要求 | 状态 |
|---|---|---|---|---|
| linux/amd64、linux/arm64 | `/dev/net/tun`，可选 `IFF_VNET_HDR` | 原生 `go build`/`go test` | root 或 `CAP_NET_ADMIN` | 完整支持 |
| windows/amd64 | Wintun DLL（`wintun.dll`，纯 Go syscall，无 cgo） | 原生 Windows CI `go build`/`go test -short` | 与二进制同架构的 `wintun.dll`；创建适配器通常需要 Administrator | 数据面可用 |
| android/arm64 | `VpnService.establish()` 返回的 fd | 交叉编译 + 测试二进制编译（CI 不执行 arm64 二进制） | Android 应用持有 `VpnService` 同意；无需 root | 库嵌入可用 |
| darwin/arm64、darwin/amd64 | 无（未实现 `tun_darwin`/NetworkExtension） | macOS CI 原生 `go build`/`go test -short`；Linux 上只交叉编译两个架构 | — | 仅构建；TCP/UDP 数据面与 linux 走同一套一致性契约 |
| 其它 GOOS | 无 | 可编译，`tunio.Open`/`FromFD` 返回明确错误 | — | 仅构建 |

“数据面可用”指 `tunio.Device` 已能收发完整 IP 包；`forward`、`conntrack`、`nat`、
`portmap` 仍是仓库级别未完成的模块，不因平台支持而变成生产可用。
IPv4/IPv6 数据面的逐用例平台状态见 [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)
§3.9–§3.15，部署侧边界见 [DEPLOYMENT.md](DEPLOYMENT.md) §2.1。

## 2. 最小验证

本机只做交叉编译和测试编译检查：

```sh
./scripts/cross-check.sh
# 等价于
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -exec=true -count=1 ./...
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./...
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -count=1 ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go test -exec=true -count=1 ./...
```

`-exec=true` 只编译测试二进制，不执行目标平台代码；Windows 在
`windows-latest`、darwin 在 `macos-latest` 上原生执行 `go test -short`，Android
需要设备/模拟器，CI 只验证编译。

发布前可运行一条更完整的跨平台冒烟（不需要 Windows/Android 设备）：

```sh
./scripts/smoke-xplat.sh
```

它会串联 `cross-check.sh`、Linux 平台身份测试、Wintun/Android 共享契约测试、
`-platform-info` 字段和版本文档一致性检查；P46 起 ICMP/UDP/TCP 三层转发冒烟
与 IPv4 协议矩阵覆盖 linux/darwin/android/windows 四套 target：三层每 target
每层至少 2 条通过断言，IPv4 矩阵每 target 精确校验 ICMP 2 + UDP 3 + TCP 2 =
7 条叶子（共 28 条），少于要求即失败；IPv6 分层、扩展头与协议对照矩阵从 P33
起同样覆盖四套 target，并检查 ICMPv6 Packet Too Big、UDPv6 零校验和/坏长度
与 TCPv6 坏校验和拒绝。P42 起 IPv6 协议矩阵每 target 精确校验 ICMPv6 6 +
UDPv6 7 + TCPv6 6 = 19 条，扩展头精确校验 14 条并逐条覆盖 AH、混合链、
fragment-after-ext、no-next-header 与截断 AH。脚本还会交叉构建 darwin
arm64/amd64、android/arm64 与 windows/amd64 产物，分别校验
`unsupported (build-only)`、`Android VpnService fd`、`Wintun (wintun.dll)`
后端标记并排除其它平台标记；Android 与 Windows 的平台/契约测试二进制也会
在交叉编译段明确编译检查。三层用例也可单独运行：

```sh
go test ./internal/contracts -run '^TestXplatLayeredForwardingContract$' -count=1 -v
```

完整的四 target TCP/UDP 转发一致性矩阵（含 0 长度、超大包、并发同源端口）
仍用：

```sh
go test ./internal/contracts -run Xplat -count=1
```

安装步骤见 [INSTALL.md](INSTALL.md)，契约矩阵见
[CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)。

查看当前平台选中的后端、路径和关机信号：

```sh
go run ./cmd/fwdstack -platform-info
```

输出字段：`goos`、`goarch`、`cgo`、`tun_backend`、`vnet_hdr`、`privileges`、
`config_dir`、`state_dir`、`shutdown_signals`。

三个桌面平台的最小冒烟用例、判定和本机实跑记录见
[xplat-smoke.md](xplat-smoke.md)。

## 3. Windows（Wintun）

### 3.1 安装与打开

1. 从 <https://www.wintun.net/> 下载与进程架构一致的 `wintun.dll`
   （windows/amd64 用 amd64 版本）。
2. 把 DLL 放到 `fwdstack.exe` 同目录，或设置环境变量：

   ```powershell
   $env:FWDSTACK_WINTUN_DLL = 'C:\Program Files\fwdstack\wintun.dll'
   ```

3. 以管理员身份创建适配器（Wintun 驱动/适配器创建通常需要提升权限）：

   ```go
   dev, err := tunio.Open(tunio.Config{
       Name:  "fwdst0",
       MTU:   1500,
       // 可选；留空时依次使用 FWDSTACK_WINTUN_DLL 和 DLL 搜索路径。
       DLLPath: `C:\Program Files\fwdstack\wintun.dll`,
   })
   ```

代码路径：`internal/wintun`（DLL 绑定与 packet ring）+
`internal/tunio/tunio_windows.go`（`tunio.Device` 适配）。绑定使用
`syscall.NewLazyDLL`/`GetProcAddress`，**不需要 cgo，也不需要 MinGW/MSVC**。

### 3.2 包边界语义

- Wintun 是 packet ring，不是字节流：每次 receive 恰好一个 IP 包，每次 send
  必须 allocate 一个完整包再提交。
- `tunio` 对上层始终暴露完整 IP 包，不暴露 Wintun ring 头、Ethernet 头或
  virtio-net 头。`VnetHdr: true` 在 Windows 返回明确错误，不会静默忽略。
- `BatchSize()` 为 1；不能把多个包拼进一个 Wintun send。
- MTU 由 `Config.MTU` 提供给栈（默认 1500）；Wintun DLL 本身不返回 MTU。
- `FromFD` 在 Windows 不可用；Windows 必须走 `Open`/Wintun。

### 3.3 时钟、路径、信号

| 项 | Windows 行为 |
|---|---|
| 单调时钟 | `internal/clock` 使用 `QueryPerformanceCounter`（QPC），不受墙钟调整影响 |
| 配置目录 | `%AppData%\fwdstack`（可用 `FWDSTACK_CONFIG_DIR` 覆盖） |
| 状态目录 | `%LocalAppData%\state\fwdstack`（可用 `FWDSTACK_STATE_DIR` 覆盖） |
| 关机信号 | 只有 `os.Interrupt`（Ctrl+C / 服务停止）；没有 `SIGTERM`/`SIGHUP` |
| 权限 | 创建 Wintun 适配器可能要求 Administrator；配置文件读取本身不要求提升 |
| 路径分隔符 | `filepath` 自动使用 `\`；配置里不要写死 `/dev/net/tun` 等 Linux 路径 |

## 4. Android（VpnService fd）

### 4.1 接入方式

Android 不能由 fwdstack 直接创建 TUN。应用先通过 `VpnService.Builder` 建立
隧道，再把 `ParcelFileDescriptor` 的 fd 交给 Go：

```kotlin
val pfd: ParcelFileDescriptor = builder
    .addAddress("10.8.0.2", 32)
    .addRoute("0.0.0.0", 0)
    .setMtu(1500)
    .establish()
    ?: error("VpnService.establish failed")

// fd 的所有权转交给 fwdstack；不要再让 ParcelFileDescriptor 关闭它。
val fd = pfd.detachFd()
nativeStart(fd)
```

```go
dev, err := tunio.FromVpnService(fd, tunio.Config{Name: "vpn0", MTU: 1500})
if err != nil {
    return err
}
defer dev.Close()
```

`FromFD(fd, name)` 仍然存在，兼容只需要 fd 的调用方；`FromVpnService` 额外返回
`*tunio.VpnDevice`，用于网络重建时换 fd。

### 4.2 生命周期重建

VpnService 在网络切换或系统回收后可能重新 `establish()`，旧 fd 会失效。不要
重建整个转发栈，换 fd 即可：

```go
if vpn, ok := dev.(*tunio.VpnDevice); ok {
    if err := vpn.ReplaceFD(newFD); err != nil {
        return err
    }
}
```

`ReplaceFD` 会设置非阻塞、原子替换底层 `*os.File` 并关闭旧 fd；`Device`、名字、
事件通道和读循环保持不变。`Close` 仍然幂等。

### 4.3 fd 模式下的 conntrack/NAT 语义

- VpnService 提供的 fd 是 **L3 TUN**：读写的是完整 IP 包，没有 Ethernet/ARP，
  也没有 `IFF_VNET_HDR`。`VnetHdr: true` 在 Android 返回明确错误。
- conntrack key 是 IP 五元组，与链路类型无关；NAT44 在内存中改写地址/端口和
  校验和，不依赖 Linux netfilter、iptables 或 root。因此同一份
  `conntrack`/`nat` 逻辑在 Linux TUN 和 Android fd 上语义一致。
- 一个 VpnService fd 是一个逻辑接口。需要“内网侧 + 外网侧”两个接口的转发时，
  外网侧由应用/底层隧道提供；fwdstack 目前还没有完整的第二接口/出口 socket
  管线（见 README 的未实现项）。
- 应用必须对承载隧道/上游连接的 socket 调用 `VpnService.protect()`，否则流量会
  再次进入 VPN，形成回环。`protect()` 属于 Android 应用层，不在 `tunio` 内。
- MTU 由 `VpnService.Builder.setMtu` 决定，传给 `tunio.Config.MTU`；IPv4 分片在
  conntrack 前重组、出口按路由 MTU 处理的约定与 Linux 相同。

### 4.4 路径、权限、信号

| 项 | Android 行为 |
|---|---|
| 配置目录 | 默认遵循 `XDG_CONFIG_HOME`/`HOME`；应用通常显式设置 `FWDSTACK_CONFIG_DIR` |
| 状态目录 | 默认 `$XDG_STATE_HOME` 或 `~/.local/state`；应用应设置 `FWDSTACK_STATE_DIR` 到应用私有目录 |
| 关机信号 | `os.Interrupt` + `SIGTERM`（进程被系统回收时不一定送达，需处理 fd EOF/EAGAIN） |
| 权限 | 无 root；由系统 VpnService 同意和 `protect()` 控制 |
| 直接 `Open` | 不支持；返回错误并提示改用 `FromVpnService` |

## 5. 共享封装：`internal/tunio/tundev`

Wintun 和 Android VpnService 都实现同一个窄接口，避免两套包边界/生命周期实现
漂移（对应 issue 第 3 项）：

```go
type Backend interface {
    ReadPacket(dst []byte) (n int, err error) // 恰好一个完整 IP 包
    WritePacket(pkt []byte) error             // 恰好一个完整 IP 包
    MTU() (int, error)
    Name() (string, error)
    Close() error
}
```

`tundev.PacketDevice` 在 Backend 之上统一提供：

- `Read`/`Write` 的 offset、sizes、短缓冲校验；
- `BatchSize() == 1` 与“空读不是空包”的契约；
- `Events()`、`EventUp`/`EventDown` 与幂等 `Close()`；
- fd 后端的 `ReplaceFD`（Android 重建）和 Wintun 后端的 DLL ring 读取。

当前实现：

| Backend | 位置 | 说明 |
|---|---|---|
| Linux TUN fd | `internal/tunio/tunio_linux.go` | 保留 `IFF_VNET_HDR` 处理；`FromFD` 走 fd 路径 |
| Android VpnService fd | `internal/tunio/tundev/fd_unix.go` + `tunio_android.go` | 与 Linux 共用 fd 封装，新增 `ReplaceFD` |
| Windows Wintun | `internal/wintun` + `tunio_windows.go` | 纯 Go syscall；packet ring 语义与 fd 后端对齐 |

与 tun-cake W-30/W-31 的约定保持一致：**平台后端只负责“整包收发 + 生命周期”，
地址/路由/MTU 策略和转发栈留在调用方**。如果 tun-cake 后续导出公共 wintun/fd
facade，fwdstack 应优先复用其接口形状；在此之前以本节的 Backend 契约和
`tundev` 测试为准，避免复制两份实现后各自演化。

## 6. CI 矩阵与无 cgo 约定

`.github/workflows/ci.yml` 包含：

- `build-test-release`（ubuntu）：gofmt、build、vet、全量 test、混沌演练、发布
  打包与校验和；
- `cross-platform` 矩阵：
  - `windows-amd64`：`windows-latest` 原生 build/vet/`go test -short`；
  - `darwin-arm64`：`macos-latest` 原生 build/vet/`go test -short`；
  - `android-arm64`：ubuntu 交叉 build/vet + `go test -exec=true` 编译测试。
- 本机 `smoke-xplat.sh` 另外在四套模拟 target 上执行 IPv4/IPv6 协议矩阵、
  三层与扩展头契约（P46 起 IPv4 也覆盖 Windows/Android），并校验
  windows/amd64、android/arm64、darwin/arm64、darwin/amd64 产物身份与后端
  隔离；真实 Windows Wintun 与 Android 设备路径仍按 §8 在目标平台验收。

无 cgo 约定：

- 当前实现全部 `CGO_ENABLED=0` 可构建；Windows 用 `syscall` 动态加载 Wintun，
  Android 直接用 VpnService fd。
- 新增依赖如果需要 cgo，必须在对应 issue 和本文写明原因、目标架构和交叉编译
  方案，不能把 cgo 作为默认路径。
- `-platform-info` 的 `cgo=` 字段可用于确认发布物是否含 cgo。

当前发布脚本 `scripts/release.sh` 仍只打 Linux `tar.gz`；Windows/Android 目前由
CI 做构建与测试编译验证。跨平台安装包（Windows zip、Android AAR/embedding
包）列入后续发布工作，不在 W-40 的验收范围内。

## 7. 已知限制

- Windows 没有 `FromFD`；Wintun 适配器创建依赖外部 DLL，仓库不内置二进制。
- Android 不能在 CI 主机执行 arm64 测试；需要设备/模拟器做真机验收。
- Android fd 只有一条 L3 链路，完整双接口转发/出口 socket 管线仍待 `forward`
  模块落地。
- Windows 只有 Ctrl+C/服务停止信号，没有 Unix 的 `SIGHUP` 重载语义。
- 多队列 TUN 在三个平台都未实现（`MultiQueue: true` 返回错误）。

## 8. 平台验收清单

- [ ] `./scripts/smoke-xplat.sh` 通过（内部执行 `cross-check.sh`、平台冒烟与
      契约测试）。
- [ ] `go run ./cmd/fwdstack -platform-info` 显示正确后端与目录。
- [ ] Windows：放置同架构 `wintun.dll`，管理员 `tunio.Open` 成功，读写一个 IP 包。
- [ ] Android：`VpnService.establish()` 后 `FromVpnService` 成功，`protect()` 已配对；
      网络切换后 `ReplaceFD` 保持读循环。
- [ ] `docs/PLATFORMS.md` 与实现/CI 同步更新。

# 安装指南：Linux / Windows / Android

> 状态：P15 跨平台发布准备（2026-12-13，仓库版本 `0.7.0`）。
> 本文给出三条安装路径、安装后的自检命令和升级/卸载方式。平台实现差异、
> TUN 后端和权限边界的完整说明见 [PLATFORMS.md](PLATFORMS.md)；发布归档和
> 版本元数据见 [RELEASE.md](RELEASE.md)；本发布列车的变更摘要见
> [RELEASE-NOTES-xplat.md](RELEASE-NOTES-xplat.md)。

## 1. 选择安装方式

| 平台 | 当前推荐方式 | 发布物 | 需要 root/管理员 |
|---|---|---|---|
| Linux | 解包官方 `tar.gz`，或从源码构建 | `fwdstack-<version>-linux-amd64.tar.gz` / `linux-arm64` | 打开/配置 TUN 时需要 root 或 `CAP_NET_ADMIN`；配置校验不需要 |
| Windows | 从源码构建 `fwdstack.exe`，放在同架构 `wintun.dll` 旁 | 源码/CI 构建产物；暂未提供 MSI/ZIP 安装包 | 创建 Wintun 适配器通常需要 Administrator；配置校验不需要 |
| Android | 在 App 内嵌 Go 库，通过 `VpnService` fd 接入 | 源码/CI 编译验证；暂未提供 AAR | 不需要 root；由系统 `VpnService` 授权控制 |

当前 `fwdstack` 仍是**库形态 + 配置检查工具 + demo 验收栈**，不是完整转发
daemon。安装完成后可用 `-check-config`、`-print-config`、`-platform-info` 和
验收脚本检查环境，但不要把它当作生产转发服务。

## 2. Linux：官方 tar.gz

从发布页或 `./scripts/release.sh` 的产物取得两个文件：

```text
fwdstack-0.7.0-linux-amd64.tar.gz
fwdstack-0.7.0-linux-amd64.tar.gz.sha256
```

```sh
VERSION=0.7.0
sha256sum -c "fwdstack-${VERSION}-linux-amd64.tar.gz.sha256"
tar -xzf "fwdstack-${VERSION}-linux-amd64.tar.gz"
cd "fwdstack-${VERSION}-linux-amd64"
```

安装二进制并做最小自检：

```sh
sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo

fwdstack -version
fwdstack -platform-info
fwdstack -config examples/fwdstack.yaml -check-config
```

`-platform-info` 应显示 `goos=linux`、`cgo=false`、`tun_backend=Linux TUN
(/dev/net/tun)`、`vnet_hdr=true`，以及配置/状态目录和关机信号。

TUN 准备：

```sh
sudo modprobe tun
ls -l /dev/net/tun
sudo setcap cap_net_admin+ep /usr/local/bin/fwdstack-demo   # 或直接用 root/sudo
```

真实三路径验收需要 root：

```sh
sudo ./scripts/e2e-product.sh
```

部署目录、systemd 草案和故障排查见 [DEPLOYMENT.md](DEPLOYMENT.md)。

## 3. Linux：从源码构建

要求 Go 1.22+，且不需要 cgo：

```sh
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

CGO_ENABLED=0 go build -trimpath -o bin/fwdstack ./cmd/fwdstack
CGO_ENABLED=0 go build -trimpath -o bin/fwdstack-demo ./cmd/fwdstack-demo

./bin/fwdstack -version
./bin/fwdstack -platform-info
./bin/fwdstack -config examples/fwdstack.yaml -check-config
```

发布前的最小自检：

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
./scripts/chaos-drill.sh
./scripts/release.sh
./scripts/smoke-xplat.sh
```

## 4. Windows：Wintun

### 4.1 从源码构建

在 Go 1.22+ 的 Windows 终端中：

```powershell
git clone https://github.com/medivhc/fwdstack.git
cd fwdstack

$env:CGO_ENABLED = "0"
go build -trimpath -o bin\fwdstack.exe .\cmd\fwdstack
go build -trimpath -o bin\fwdstack-demo.exe .\cmd\fwdstack-demo
```

也可以从 Linux 交叉构建，但只能在 Windows 上运行：

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  go build -trimpath -o dist/fwdstack.exe ./cmd/fwdstack
```

### 4.2 安装 Wintun DLL

1. 从 <https://www.wintun.net/> 下载与进程架构一致的 `wintun.dll`
   （windows/amd64 使用 amd64 版本）。
2. 把 `wintun.dll` 放到 `fwdstack.exe` 同目录，或设置：

   ```powershell
   $env:FWDSTACK_WINTUN_DLL = 'C:\Program Files\fwdstack\wintun.dll'
   ```

3. 建议安装目录：

   ```powershell
   New-Item -ItemType Directory -Force 'C:\Program Files\fwdstack'
   Copy-Item bin\fwdstack.exe 'C:\Program Files\fwdstack\'
   Copy-Item wintun.dll 'C:\Program Files\fwdstack\'
   # 可选：把 C:\Program Files\fwdstack 加入 PATH
   ```

当前没有 MSI/ZIP 安装包，也没有 Windows 服务安装器；升级就是替换 exe 和
DLL，回滚就是恢复上一份文件。配置文件默认在 `%AppData%\fwdstack`，状态/跟踪
默认在 `%LocalAppData%\state\fwdstack`，可分别用 `FWDSTACK_CONFIG_DIR`、
`FWDSTACK_STATE_DIR` 覆盖。

### 4.3 安装后自检

```powershell
cd 'C:\Program Files\fwdstack'
.\fwdstack.exe -version
.\fwdstack.exe -platform-info
.\fwdstack.exe -config .\examples\fwdstack.yaml -check-config
```

预期 `-platform-info` 包含：

```text
goos=windows
cgo=false
tun_backend=Wintun (wintun.dll)
vnet_hdr=false
shutdown_signals=interrupt
```

`vnet_hdr=false` 是预期行为：Wintun 是 packet ring，不提供 `IFF_VNET_HDR`。
创建适配器时请用管理员终端；仅做配置校验不需要提升权限。真实适配器读写需要
本机 DLL 和驱动，CI 只执行无 DLL 的配置/契约测试。

## 5. Android：VpnService fd

Android 没有独立可执行安装包，也没有已发布的 AAR。当前接入方式是**在应用内
嵌 Go 代码**：应用先建立 `VpnService`，再把 `ParcelFileDescriptor` 的 fd 交给
`tunio.FromVpnService`。`internal/tunio` 是仓库内部包，因此实际集成需要在
本仓库内增加公开 facade/JNI 桥，或把相同适配层放进应用自己的 Go 模块；这一步
不在当前发布物中。

### 5.1 App 侧建立 fd

```kotlin
val pfd: ParcelFileDescriptor = builder
    .addAddress("10.8.0.2", 32)
    .addRoute("0.0.0.0", 0)
    .setMtu(1500)
    .establish()
    ?: error("VpnService.establish failed")

// 所有权转交给 fwdstack；不要再用 ParcelFileDescriptor 关闭它。
val fd = pfd.detachFd()
nativeStart(fd)
```

### 5.2 Go 侧接入

```go
dev, err := tunio.FromVpnService(fd, tunio.Config{Name: "vpn0", MTU: 1500})
if err != nil {
    return err
}
defer dev.Close()

if vpn, ok := dev.(*tunio.VpnDevice); ok {
    // 网络切换/系统回收后重新 establish，只换 fd，不重建转发栈。
    _ = vpn.ReplaceFD(newFD)
}
```

约束：

- fd 是 L3 TUN，读写完整 IP 包，没有 Ethernet/ARP，也没有 `IFF_VNET_HDR`。
- 应用必须对承载隧道/上游连接的 socket 调用 `VpnService.protect()`，否则流量
  会再次进入 VPN。
- `ReplaceFD` 会关闭旧 fd；旧 fd 不要重复关闭。
- 一个 VpnService fd 是一条逻辑链路；完整双接口转发/出口 socket 管线仍未实现。

### 5.3 构建检查

仓库层面验证 Android 目标可编译、测试二进制可编译：

```sh
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./...
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -count=1 ./...
```

若应用需要用 NDK/cgo 生成 JNI 共享库，cgo 只属于应用侧桥接层；fwdstack 的
TUN/平台实现本身保持 `CGO_ENABLED=0` 可构建。Android 真机验收清单见
[PLATFORMS.md](PLATFORMS.md) §8。

## 6. 统一验证入口

在 Linux 构建机或 CI 上运行跨平台冒烟（不需要 Windows/Android 设备）：

```sh
./scripts/smoke-xplat.sh
```

它会：

1. 交叉编译 windows/amd64、android/arm64 并编译测试二进制；
2. 在本机执行 Linux 平台冒烟和 Wintun/Android 共享适配契约测试；
3. 检查 `fwdstack -platform-info` 字段和 `cgo=false`；
4. 校验 `VERSION` 与发布文档一致。

更完整的矩阵仍由 CI 执行：Windows 原生 `go test -short ./...`，Android 只编译
测试二进制。真实 Wintun 适配器和 Android 设备验收需要对应环境。

## 7. 升级与卸载

Linux 归档安装：

```sh
sudo fwdstack -version
sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack   # 覆盖旧版本
sudo install -m 0755 bin/fwdstack-demo /usr/local/bin/fwdstack-demo
```

卸载：

```sh
sudo rm -f /usr/local/bin/fwdstack /usr/local/bin/fwdstack-demo
rm -rf ~/.config/fwdstack ~/.local/state/fwdstack   # 确认不再需要配置/状态后
```

Windows：停止进程，替换 `fwdstack.exe`/`wintun.dll`；卸载时删除安装目录和
`%AppData%\fwdstack`、`%LocalAppData%\state\fwdstack`。Android：在 App 内关闭
VPN、释放 fd，再移除嵌入库；无需 root 清理。

## 8. 常见问题

| 现象 | 检查 |
|---|---|
| `tunio: open /dev/net/tun: ...` | 是否加载 `tun` 模块、是否有 root 或 `CAP_NET_ADMIN`、`/dev/net/tun` 是否存在 |
| Windows `open wintun adapter: ...` | `wintun.dll` 是否与 exe 同架构、路径是否正确、是否以管理员身份创建适配器 |
| Android `FromVpnService` 失败 | fd 是否由 `VpnService.establish()` 返回、是否已 `detachFd()`、是否重复关闭 |
| `vnet_hdr=false`（Windows/Android） | 预期行为；这两个后端不提供 virtio-net 头 |
| `-platform-info` 目录不符合预期 | 显式设置 `FWDSTACK_CONFIG_DIR` / `FWDSTACK_STATE_DIR` |
| 配置校验失败 | 见 [CONFIG.md](CONFIG.md) 的字段、默认值和聚合错误说明 |

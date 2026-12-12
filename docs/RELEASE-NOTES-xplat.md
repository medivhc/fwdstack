# fwdstack 跨平台发布说明（p15-xplat-release）

> 发布列车：`p15-xplat-release`
> 代码基线：`origin/main` `4b7be3b`（W-40 跨平台、P13/P14 契约测试已合入）
> 日期：2026-12-13（UTC）
>
> **版本说明**：本次不修改 `VERSION`，仓库版本仍为 `0.7.0`；发布说明、分支和
> 安装文档以本文件为准。Windows/Android 目前提供源码与 CI 验证路径，不发布
> 独立 MSI/ZIP/AAR 安装包，二进制仍按 `0.7.0` 语义版本线管理。

## 1. 发布亮点

### 1.1 Windows Wintun 与 Android VpnService

- Windows 新增 cgo-free Wintun 后端：`internal/wintun` 动态加载
  `wintun.dll`，以 packet ring 每次收发一个完整 IP 包；
  `internal/tunio/tunio_windows.go` 提供 `tunio.Device` 适配。
- Android 新增 `VpnService` fd 接入：应用通过
  `VpnService.establish()` 取得 fd，交给 `tunio.FromVpnService`；
  `VpnDevice.ReplaceFD` 在网络重建时只换 fd，保持 Device、名称、MTU 和事件
  通道稳定。
- Wintun 与 Android fd 共用 `internal/tunio/tundev` 的整包边界、关闭幂等和
  事件语义，避免两套平台实现漂移。
- Windows 单调时钟改用 QPC；`-platform-info` 输出 GOOS/GOARCH、cgo、TUN
  后端、vnet_hdr、权限提示、配置/状态目录和关机信号。

### 1.2 跨平台构建、契约与冒烟

- `.github/workflows/ci.yml` 增加 windows/amd64 原生 build/vet/test-short，以及
  android/arm64 交叉 build/vet/测试二进制编译矩阵。
- `scripts/cross-check.sh`：一条命令交叉构建并编译 windows/amd64、
  android/arm64 的全部测试二进制。
- `scripts/smoke-xplat.sh`：发布前快速冒烟，串联 cross-check、Linux 平台冒烟、
  Wintun/Android 共享适配契约、`-platform-info` 字段和版本文档一致性检查。
- 新增平台身份冒烟测试：Linux 断言 `/dev/net/tun`、vnet_hdr 和信号；
  Windows 断言 Wintun、无 vnet_hdr、仅 `interrupt`；Android 断言 VpnService
  fd、无 vnet_hdr 和 `interrupt`+`SIGTERM`。
- 新增 Wintun 包边界/ring/名称契约，以及 Android fd 重建、过短缓冲、校验
  失败不接管 fd 的契约测试。

### 1.3 安装与发布文档

- 新增 [INSTALL.md](INSTALL.md)：Linux tar.gz/源码、Windows Wintun、Android
  `VpnService` fd 三条安装路径，以及统一验证、升级和卸载步骤。
- [PLATFORMS.md](PLATFORMS.md) 仍是平台差异的权威说明；
  [RELEASE.md](RELEASE.md) 记录归档、校验和与发布检查清单。
- Linux 发布归档继续包含 `docs/`、示例配置、e2e/混沌脚本；本发布新增安装
  指南和本说明，`scripts/smoke-xplat.sh` 也随归档提供。

## 2. 发布产物

当前正式归档仍只有 Linux：

```text
dist/fwdstack-0.7.0-linux-amd64.tar.gz
dist/fwdstack-0.7.0-linux-amd64.tar.gz.sha256
dist/fwdstack-0.7.0-linux-arm64.tar.gz
dist/fwdstack-0.7.0-linux-arm64.tar.gz.sha256
```

归档内与跨平台相关的文件：

- `bin/fwdstack`、`bin/fwdstack-demo`
- `docs/PLATFORMS.md`、`docs/INSTALL.md`、`docs/RELEASE-NOTES-xplat.md`
- `scripts/cross-check.sh`、`scripts/smoke-xplat.sh`
- `scripts/e2e-product.sh`、`scripts/chaos-drill.sh`

以下**不是**本次发布物：

- Windows MSI/ZIP、签名 exe、服务安装器；
- Android AAR、JNI/gomobile 桥、APK；
- 完整转发 daemon（`forward`、NAT、conntrack、portmap、queue 仍为 stub）。

校验：

```sh
sha256sum -c fwdstack-0.7.0-linux-amd64.tar.gz.sha256
tar -tzf fwdstack-0.7.0-linux-amd64.tar.gz | grep -E 'PLATFORMS|INSTALL|smoke-xplat'
```

## 3. 安装与升级

完整步骤见 [INSTALL.md](INSTALL.md)。最短路径：

Linux：

```sh
tar -xzf fwdstack-0.7.0-linux-amd64.tar.gz
cd fwdstack-0.7.0-linux-amd64
sudo install -m 0755 bin/fwdstack /usr/local/bin/fwdstack
fwdstack -version && fwdstack -platform-info
```

Windows：

```powershell
go build -trimpath -o bin\fwdstack.exe .\cmd\fwdstack
# 把同架构 wintun.dll 放到 exe 同目录，或设置 FWDSTACK_WINTUN_DLL
.\bin\fwdstack.exe -platform-info
```

Android：在 App 内持有 `VpnService`，把 `establish()` 的 fd 交给
`tunio.FromVpnService`，并对外部 socket 调用 `protect()`；当前没有官方 AAR。

升级/回滚：

- Linux：替换归档内二进制，保留或备份 `~/.config/fwdstack` 与
  `~/.local/state/fwdstack`；
- Windows：替换 exe/DLL，保留 `%AppData%\fwdstack` 与
  `%LocalAppData%\state\fwdstack`；
- Android：重新 `establish()` 后调用 `ReplaceFD`；回滚安装上一版嵌入库。

## 4. 验证矩阵

| 项目 | 命令 | 结果 |
|---|---|---|
| 格式/构建/vet/Linux 全量测试 | `gofmt -l . && go build ./... && go vet ./... && go test ./... -count=1` | 通过 |
| 跨平台构建/测试编译 | `./scripts/cross-check.sh` | 通过 |
| 跨平台发布冒烟 | `./scripts/smoke-xplat.sh` | 通过 |
| Linux 平台身份 | `go test ./internal/platform -run TestPlatformSmoke` | 通过 |
| Wintun 共享契约 | `go test ./internal/wintun -run TestContract` | 通过 |
| Android fd 契约 | `go test ./internal/tunio/tundev -run TestContractAndroid` | 通过 |
| Windows 原生测试 | `go test -short ./... -count=1`（windows-latest） | CI 执行 |
| Android 测试编译 | `go test -exec=true -count=1 ./...`（android/arm64） | CI 执行 |
| 发布归档 | `./scripts/release.sh` + `sha256sum -c` | 通过 |
| 真实 TUN 三路径 | `sudo ./scripts/e2e-product.sh` | 发布前环境执行 |

## 5. 已知限制

- Windows/Android 没有独立安装包、签名流程或自动更新；Windows 需要外部同架构
  `wintun.dll`，创建适配器通常需要 Administrator。
- Android 的 `internal/tunio` 不是公开 facade，当前没有 AAR；实际嵌入需要应用
  自行提供 JNI/gomobile 桥，且 Android 测试在 CI 只编译不执行。
- Windows 只接收 `os.Interrupt`，没有 Unix `SIGHUP` 重载语义；`FromFD` 在
  Windows 明确不可用。
- Android fd 只有一条 L3 链路，完整双接口/出口 socket 管线仍待 `forward`
  实现；应用必须自行调用 `protect()`。
- 发布归档仍是 Linux tar.gz；跨平台构建产物由 CI/源码构建产生，不进入
  `dist/` 的正式归档。
- 数据面整体仍不是生产 daemon：`forward`、NAT44、conntrack、portmap、queue
  和 gVisor adapter 尚未完成。

## 6. 相关文档

- [INSTALL.md](INSTALL.md)：三条平台安装路径。
- [PLATFORMS.md](PLATFORMS.md)：Wintun/VpnService 后端、路径、权限、信号和
  真机验收清单。
- [RELEASE.md](RELEASE.md)：版本元数据、Linux 归档和校验和。
- [CONTRACT-MATRIX.md](CONTRACT-MATRIX.md)：平台适配层契约测试入口。
- [E2E.md](E2E.md) 与 [e2e-baseline.json](e2e-baseline.json)：真实 TUN 基线。
- [GA-CHECKLIST.md](GA-CHECKLIST.md)：发布前签收项。

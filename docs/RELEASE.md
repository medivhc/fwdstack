# fwdstack 发布工程

> 状态：P15 跨平台发布准备（2026-12-13，仓库版本 `0.7.0`）。本文说明版本号、
> 构建元数据、Linux 发布归档、校验和与解包验收；Windows/Android 的源码安装、
> CI 构建与跨平台冒烟见 [INSTALL.md](INSTALL.md) 和
> [RELEASE-NOTES-xplat.md](RELEASE-NOTES-xplat.md)。
> fwdstack 是纯 Go 项目，正式发布物是 Linux `tar.gz`；**不存在 Python wheel**，
> 文末说明为什么以及用什么验证替代。

## 1. 版本来源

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

## 2. 构建发布归档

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

## 3. 校验下载

```sh
sha256sum -c fwdstack-0.7.0-linux-amd64.tar.gz.sha256
tar -tzf fwdstack-0.7.0-linux-amd64.tar.gz | head
```

脚本自身也会执行 `sha256sum -c` 和解包 smoke test；手工下载后仍应独立校验。

## 4. 安装与首次运行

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

## 5. 真实 TUN 验收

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

## 6. 为什么没有 wheel

fwdstack 是 Go 二进制/库项目，没有 `pyproject.toml`、`setup.py` 或 Python
包目录，因此生成 wheel 没有意义，也会误导使用者。等价的发布验证是：

- 归档内的二进制在干净目录解包后能运行 `-version`；
- 归档内的示例配置能通过 `-check-config`；
- 归档内的 E2E/混沌脚本存在且可执行，P7 文档随包发布；
- `.sha256` 能被 `sha256sum -c` 验证。

如果未来提供 Python 绑定，应单独设计 binding 包和 wheel 发布流程，不能把 Go
CLI 塞进 wheel 冒充发布物。

## 7. 发布检查清单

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

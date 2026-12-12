# 发布前 E2E 清单（一键脚本）

> 一条命令串起发布前的四个阶段：**构建 → 冒烟 → 示例拓扑连通 → 产出报告**。
> 脚本：[`scripts/release-e2e.sh`](../scripts/release-e2e.sh)。
> 报告：`out/release-e2e/release-e2e-report.md` 和 `.json`（`out/` 已忽略，不提交）。

## 1. 为什么需要

[GA-CHECKLIST.md](GA-CHECKLIST.md) 把代码质量、混沌演练、真实 TUN 和发布产物
拆成多项人工签收。逐条手敲容易漏项，也很难把“同一版本、同一次运行”的证据
留在一起。`release-e2e.sh` 把与发布直接相关的检查收成一条命令：

- 构建阶段先跑格式化、编译、vet 和完整测试，再用 `scripts/release.sh`
  生成可分发 tar.gz 并解包校验；
- 冒烟阶段跑跨平台交叉编译/契约冒烟和确定性混沌演练；
- 拓扑阶段用**发布归档里的** `fwdstack-demo` 在真实 TUN 上验证 ICMP、UDP、
  TCP 三条示例路径；
- 报告阶段把版本、commit、环境、各阶段耗时/日志、归档校验和、拓扑指标
  汇总成 Markdown + JSON。

发布前只需要保存报告并在 [GA-CHECKLIST.md](GA-CHECKLIST.md) 中引用一次。

## 2. 运行

```sh
# 完整发布门禁（Linux + root + /dev/net/tun）
sudo ./scripts/release-e2e.sh

# 没有 root/TUN 的机器：只跑构建和冒烟
RELEASE_E2E_SKIP_TUN=1 ./scripts/release-e2e.sh

# 复跑时换 TUN 名/网段/端口，避免与本机其他实验冲突
sudo TUN=fwdrel9 STACK_IP=198.19.0.1 HOST_IP=198.19.0.2 \
  TCP_PORT=28080 UDP_PORT=28081 BACKEND_PORT=29000 \
  ./scripts/release-e2e.sh
```

脚本会自己把 `go` 补进 `PATH`（`/usr/local/go/bin`），无需手动 export。
退出码只在**所有启用的阶段都通过**时为 0。

## 3. 阶段与判定

| 阶段 | 实际命令 | 通过条件 |
|---|---|---|
| build | `gofmt -l .`、`go build ./...`、`go vet ./...`、`go test ./... -count=1`、`scripts/release.sh` | 全部退出 0；发布归档解包校验通过 |
| smoke | `scripts/smoke-xplat.sh`、`scripts/chaos-drill.sh` | 跨平台目标编译/契约冒烟、平台身份、确定性故障演练全部通过 |
| topology | `scripts/e2e-product.sh`（`DEMO=` 指向归档内 demo） | ICMP 5/5、UDP 5/5、TCP 小/大响应逐字节一致、demo 统计齐全 |
| report | 汇总 `out/release-e2e/` 下的阶段日志与 `e2e-baseline.json` | 总是生成，失败运行也会保留证据 |

拓扑阶段默认使用 `TUN=fwdrel0` 和 `198.18.0.0/24`。如果接口或路由已存在，
[E2E.md](E2E.md) 第 7 节列出了排查方式。

## 4. 报告字段

`release-e2e-report.json`：

| 字段 | 含义 |
|---|---|
| `version` / `commit` / `branch` / `git_dirty` | 本次运行对应的构建身份 |
| `started_at` | UTC 开始时间 |
| `host` | hostname、kernel、arch、Go 版本 |
| `overall` | `pass` / `fail` |
| `stages[]` | 阶段名、结果、耗时（ms）、日志路径 |
| `artifact` | tar.gz 路径、SHA-256、归档内 demo 路径 |
| `topology` | `scripts/e2e-product.sh` 写出的基线 JSON（ICMP/UDP/TCP/demo_stats） |

Markdown 报告是同一份数据的阅读版，适合直接贴到发布 issue。

## 5. 环境变量

| 变量 | 默认 | 作用 |
|---|---|---|
| `RELEASE_E2E_OUT` | `out/release-e2e` | 报告、日志、归档与解包目录的根 |
| `RELEASE_E2E_ARTIFACT_DIR` | `$OUT/artifacts` | `scripts/release.sh` 的输出目录 |
| `RELEASE_E2E_SKIP_BUILD` | `0` | 跳过构建阶段（复用已有归档时） |
| `RELEASE_E2E_SKIP_SMOKE` | `0` | 跳过冒烟阶段 |
| `RELEASE_E2E_SKIP_TUN` | `0` | 跳过真实 TUN 拓扑阶段 |
| `TUN` / `STACK_IP` / `HOST_IP` / `TCP_PORT` / `UDP_PORT` / `BACKEND_PORT` | 见 [E2E.md](E2E.md) | 透传给拓扑脚本 |

## 6. 本机实跑记录

<!-- RELEASE-E2E-ARCHIVE -->

_待填充：完整运行一次后，把 `out/release-e2e/release-e2e-report.md` 的关键
字段和本机环境抄录到这里。_

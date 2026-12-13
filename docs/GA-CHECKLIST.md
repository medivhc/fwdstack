# fwdstack GA 发布检查清单（P7）

> 适用：0.7.x 及之后的 GA hardening 发布。每一项都必须有可复现的证据，
> 不接受“应该没问题”。只推送目标分支，不直接改 `main`。

## 1. 版本与变更记录

- [ ] `VERSION` 与 `CHANGELOG.md` 最新条目一致。
- [ ] `internal/version.Version` 的源码默认值只比发布版本多 `-dev`。
- [ ] `CHANGELOG.md` 记录了新增的混沌演练、降级路径、告警接入点和行为变化。
- [ ] 若修改了配置格式或默认值，`docs/CONFIG.md` 与 `examples/fwdstack.yaml` 同步。

证据：

```sh
cat VERSION
head -40 CHANGELOG.md
grep -n 'Version =' internal/version/version.go
```

## 2. 代码质量门禁

- [ ] `gofmt -l .` 无输出。
- [ ] `go build ./...` 通过。
- [ ] `go vet ./...` 通过。
- [ ] `go test ./... -count=1` 全绿。
- [ ] 高风险并发改动额外跑 `go test -race ./internal/alert ./internal/resilience ./internal/chaos ./internal/trace -count=1`。
- [ ] 未引入未说明的新依赖；如新增依赖，issue/PR 中说明理由和版本锁定。

证据：CI 日志或本地完整输出。

## 3. 确定性混沌演练

- [ ] `./scripts/chaos-drill.sh` 通过。
- [ ] 节点断连：`Read` 返回 `io.EOF`、`Write` 返回 `ErrLinkDown`，决策为
      `fail_closed` + critical 告警。
- [ ] 网络抖动：50/50 包到达、0 丢弃、出现重排，决策为 `throttle` + warning。
- [ ] 磁盘满：trace 自动降级为 memory-only，`Stats.Persist=false`，内存 ring
      保留事件，决策为 `memory_only` + critical 告警。
- [ ] 重复故障不重复告警；恢复产生且仅产生一条 `info` cleared 告警。
- [ ] 新增故障类型时，同时补充 `internal/chaos` 演练和 `docs/CHAOS.md`。

证据：

```sh
./scripts/chaos-drill.sh
```

## 4. 降级路径签收

- [ ] 断连只影响故障接口；其他接口/进程不退出（当前数据面总装后验证）。
- [ ] 抖动进入 throttle，不把可恢复的延迟误判为永久故障。
- [ ] 磁盘满 / trace 写失败不阻塞转发热路径，不导致进程崩溃。
- [ ] 队列饱和执行 `drop_newest` 或等价有界策略，计数可观测。
- [ ] 恢复后 `resilience.Controller` 状态回到健康，hook 收到 `ActionRestore`。
- [ ] 降级动作和恢复动作都有结构化 trace/指标证据。

## 5. 告警接入

- [ ] 生产接入至少一个真实 `alert.Publisher`（on-call webhook、metrics 或日志
      采集）；只接 trace 仅接受用于开发环境。
- [ ] `alert.NewDeduper` 的窗口与值班策略一致，避免故障风暴刷屏。
- [ ] critical（断连/磁盘满/trace 写失败）和 warning（抖动/队列饱和）分流到
      正确的接收端。
- [ ] 告警包含 `fault`、`component`、`interface`、`severity`、`message` 和稳定
      `fingerprint`。
- [ ] 恢复告警为 `info`；值班人员能从告警确认恢复，而不是只看到故障消失。
- [ ] 发布前用测试 publisher 或 staging 通道实际收到三类告警。

## 6. 真实 TUN 与 staging 演练

- [ ] `sudo ./scripts/release-e2e.sh` 全绿，报告已归档到
      [release-e2e.md](release-e2e.md)（构建、冒烟、示例拓扑一次留证）。
- [ ] `sudo ./scripts/e2e-product.sh` 通过，`out/e2e-baseline.json` 已更新。
- [ ] `sudo ./scripts/e2e-ipv6.sh` 通过，ICMPv6/UDPv6/TCPv6 内容一致，
      `out/e2e-ipv6.json` 已更新。
- [ ] `sudo ./scripts/container-ipv6-e2e.sh` 通过，容器镜像、TUN/权限参数与
      基线已归档（见 [E2E.md](E2E.md) §9）。
- [ ] staging 节点断连演练通过，记录恢复时间。
- [ ] staging `tc netem` 抖动演练通过，确认 throttle 告警和回滚命令。
- [ ] staging 受限 tmpfs 磁盘满演练通过，确认 `trace.degraded`、内存 ring、
      进程继续运行。
- [ ] 每个演练都有明确回滚步骤和操作人。
- [ ] 演练期间没有在共享生产主机上注入网络/磁盘故障。

参考命令见 [CHAOS.md](CHAOS.md) 第 7 节。

## 7. 发布产物

- [ ] `./scripts/release.sh` 成功，生成 `dist/fwdstack-<version>-linux-<arch>.tar.gz`。
- [ ] `.sha256` 校验通过：`sha256sum -c dist/*.sha256`。
- [ ] 归档解包后 `bin/fwdstack -version` 的 version/commit/date 与元数据一致。
- [ ] 归档内 `examples/fwdstack.yaml` 能通过 `-check-config`。
- [ ] 归档包含 `scripts/chaos-drill.sh` 且可执行。
- [ ] 归档包含 `docs/CHAOS.md` 和本检查清单。
- [ ] 确认没有把密钥、token、私有配置或测试凭据打进归档。

## 8. 升级、回滚与沟通

- [ ] 发布说明列出降级行为变化、告警级别和新增运维入口。
- [ ] 回滚包/上一版本仍可下载，回滚命令已演练。
- [ ] 若降级策略改变（例如默认从 fail-closed 改为 throttle），提前通知值班。
- [ ] 磁盘满修复后明确要求重启以恢复持久化（或执行上层重建 tracer）。
- [ ] 发布后用真实流量观察至少一个告警窗口，确认没有告警风暴。

## 9. 分支与合并

- [ ] 工作分支为 `p7-ga-hardening`（或后续约定的 `pNN-*`）。
- [ ] 只推送目标分支，绝不 push `main`。
- [ ] 合并由协调者验收后执行，提交标题带阶段/工作项前缀。
- [ ] 合并前 `git status` 干净，未提交调试日志或临时文件。

## 10. 签收

| 角色 | 姓名/账号 | 日期 | 结论 |
|---|---|---|---|
| 实现 | | | |
| 评审 | | | |
| 发布/运维 | | | |
| 协调者 | | | |

未完成项必须写明原因、风险和后续 owner；GA 发布不得带着未解释的 critical
项上线。

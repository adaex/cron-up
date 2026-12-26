# 贡献指南

使用 Go 1.24 或更新版本，仅依赖标准库。提交前运行以下隔离检查

```sh
gofmt -l .
go vet ./...
go test -race ./...
```

| 文件 | 负责的行为 |
| --- | --- |
| `main.go`、`internal/display` | 命令、只读总览、标题和路径 |
| `workspace.go` | 工作区发现、配置校验、任务文件维护与冲突检查 |
| `schedule.go` | 本地时间五段 cron、预热时间与换代间隔 |
| `patrol.go` | 进程锁、按工作区处理任务、等待登记和失败冷却 |
| `herdr.go` | 终端身份、启动命令、进程祖先关系与 Claude 会话登记 |
| `service.go` | 配置路径、LaunchAgent 和 Homebrew 稳定入口 |

## 兼容性复核

Claude Code 的任务文件与登记格式属于内部实现。升级时在隔离目录测试两个客户端，让原会话保持在线并持有目录调度锁，分别验证未移交任务、已移交任务、同一时刻到期的周期任务和一次性任务，最后检查会话退出后的补投。核对两个会话的实际收件记录。仅凭 `lastFiredAt` 无法判断任务是否完成

Claude Code 2.1.358 中观察到，一个会话混合接收多个周期任务和一次性任务后，已投递的周期任务有时未更新 `lastFiredAt`，退出时可能在其他会话重投。保持每条任务使用独立会话。不要让 cron-up 直接发送任务提示词

核对 Herdr 时分别检查 `hc ls --json` 的摘要与 `hc get --json` 的完整状态。终端地址、标签、工作目录、根 PID 和启动时间必须匹配。Claude 会话登记中的启动时间可能用 UTC，写回时保持登记原文。已工作过的终端仅在新一代预热前且状态为 idle、done 或 blocked 时可替换。登记等待预算、跨轮超时和冷却常量见 `patrol.go`

## 发布

在指定的 Apple Silicon Mac 上准备 Go、Git、GitHub CLI 和 GnuPG。版本为年份减 2020、月份、仓库内累计序号，月份不补零，序号跨月递增。修改 `VERSION`，完成检查，提交并推送到 main

```sh
./scripts/release.sh
./scripts/update-tap.sh "$HOME/repo/adaex--homebrew-tap"
```

第一个脚本要求当前提交与 origin/main 一致，重新测试、构建、执行 ad hoc 代码签名、签署校验文件和 Git 标签，随后上传 GitHub Release。已发布的版本不得移动标签。第二个脚本下载发布物、核对签名及校验值，生成 Formula。检查 Tap 的改动后单独提交并推送

升级后检查 `cron-up version`、总览、列表和巡检日志，核实 LaunchAgent 已加载、退出码为零，任务数量与已有会话符合预期。变更用户可观察行为时同步修改 README、帮助与测试

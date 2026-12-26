# 贡献指南

使用 Go 1.24 或更新版本。项目只依赖 Go 标准库，测试使用临时工作区、模拟的 Herdr 命令和独立的子进程

```sh
gofmt -l .
go vet ./...
go test -race ./...
```

## 代码结构

| 文件 | 负责的行为 |
| --- | --- |
| `main.go`、`internal/display` | 命令、总览、标题和路径显示 |
| `workspace.go` | 工作区发现、配置校验、任务文件更新与冲突检查 |
| `schedule.go` | 五段 cron 表达式、当地时间和会话预热窗口 |
| `patrol.go` | 巡检互斥、会话复用与替换、等待登记和失败冷却 |
| `herdr.go` | 启动终端、核验进程关系、读取 Claude Code 会话登记 |
| `service.go` | 配置路径、LaunchAgent 和 Homebrew 命令入口 |

修改用户可见行为时，同步更新 README、命令帮助和对应测试

## 验证任务投递

cron-up 准备会话并更新任务归属，Claude Code 负责投递提示词。核对任务文件或登记格式时，在隔离目录启动两个 Claude Code 客户端，让创建任务的客户端保持在线并持有目录调度锁

1. 保留一条任务作为对照，将另一条交给独立会话。检查两个会话各自收到的任务
2. 让一次性任务与周期任务同时到期，核对会话记录和任务文件中的 `lastFiredAt`
3. 退出执行会话，检查另一个客户端是否重复收到已经投递的任务

在 Claude Code 2.1.358 中，同一会话同时接收周期任务和一次性任务时，周期任务的 `lastFiredAt` 可能没有更新，随后又被其他会话接收。测试以会话实际收到的提示词为准，任务的执行结果需单独核实

## 验证终端身份

Herdr Core 0.1.23 的 `hc ls --json` 返回终端摘要，`hc get --json` 提供完整状态。操作终端前核对地址、标签、工作目录、根 PID 和进程启动时间。Claude Code 的会话登记可能使用 UTC 时间，写回任务文件时保留登记中的时间字符串

周期任务只有在本次会话已收到任务、下一次预热窗口已开始、两个窗口之间有间隔时，才考虑替换会话。此时还要确认终端处于 `idle`、`done` 或 `blocked` 状态。等待登记、超时与冷却时间见 `patrol.go`

## 发布

在指定的 Apple Silicon Mac 上准备 Go、Git、GitHub CLI 和 GnuPG。版本号格式为 `(年份 − 2020).月份.发布序号`。月份不补零，序号从 1 开始，跨月递增。若首次发布在 2026 年 12 月，版本号就是 `6.12.1`

1. 修改 `VERSION`，运行隔离检查，提交并推送到 `main`
2. 执行 `./scripts/release.sh`。脚本核对当前提交与 `origin/main`，运行测试、构建二进制并执行 ad hoc 代码签名，签署校验文件和 Git 标签，随后上传 GitHub Release。已发布的标签保持不变
3. 执行 `./scripts/update-tap.sh "$HOME/repo/adaex--homebrew-tap"`。脚本下载发布物，核对签名与校验值，生成 Homebrew Formula。检查 Tap 的改动后单独提交并推送
4. 安装发布版本，检查 `cron-up version`、总览、列表和巡检日志。确认 LaunchAgent 已加载、巡检退出码为零，任务数量和会话状态符合预期

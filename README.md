# cron-up

在 macOS 上为 Claude Code 的持久定时任务提前打开独立交互会话。Claude Code 负责按时投递，任务结果留在 Herdr 终端里，随时可以接着看或继续对话

## 安装

支持 Apple Silicon Mac。先安装 Claude Code、[Herdr Core](https://herdr.dev/core) 和 Homebrew，确认在 Herdr 的交互式 zsh 中能用 `claude` 进入目标工作区，并提前完成目录信任和必要授权。已核对 Claude Code 2.1.358 和 Herdr Core 0.1.23

```sh
brew install adaex/tap/cron-up
cron-up list
cron-up install
cron-up
```

首次安装默认扫描 `~/space` 及其下三层目录。也可以通过 `cron-up install --roots "$HOME/code,$HOME/work"` 指定完整的扫描列表。再次安装时省略该选项会沿用已有配置

**只扫描你信任的工作区**。后台会话以当前用户身份运行，沿用 Claude Code 的权限、项目指令、工具和网络设置。扫描目录限定任务发现范围，会话仍能访问目录之外的资源。安装会立即尝试巡检，并按下文规则修改任务文件

## 创建和查看任务

在目标目录打开 Claude Code，请它使用 CronCreate 创建 `durable: true` 的定时任务。任务保存在该目录下的 `.claude/scheduled_tasks.json`。无需把提示词再交给 cron-up

| 命令 | 用途 |
| --- | --- |
| `cron-up` | 看版本、服务状态、最近一次巡检和接下来的五条安排 |
| `cron-up list` | 查看全部任务的设定时间、表达式、工作区模型、标题和终端地址 |
| `cron-up logs`、`cron-up logs -f` | 查看或跟随巡检日志 |
| `cron-up run` | 立即执行一轮巡检，实际投递时间由 Claude Code 决定 |
| `hc read <地址>`、`hc attach <地址>` | 查看输出或接入终端，按 `Ctrl+\` 脱离 |
| `cron-up version` | 查看版本 |

每条任务有独立的 Herdr 终端，标题取提示词的首个非空行。终端按 `herdr.space=cron-tasks` 归组。Herdr 默认用首个终端的目录命名空间，因此首次启动任务前会按需保留一个位于 `/tmp/cron-tasks` 的空 zsh。如果首个标签页被移走，名称可能随之变化。要让名称不受排序影响，可以在 Herdr App 中把空间显式命名为 `cron-tasks`

### 工作区模型

默认直接使用交互式 zsh 中的 `claude`，会加载日常的 shell 函数和模型路由。要为某个工作区指定模型，在 `.claude/cron-up.json` 中写入一个模型名

```json
{ "model": "claude-sonnet-4-6" }
```

新会话会加上 `--model` 参数。整个工作区统一生效，已有会话保持原来的模型。删除配置文件即可恢复默认值。配置错误时暂停该工作区的新启动，并在列表和日志中提示

## 巡检行为

用户级 LaunchAgent `local.cron-up` 每五分钟启动一次短命令，巡检结束即退出。机器睡眠期间无法准时唤醒会话，Claude Code 和 zsh 终端在两次巡检间仍会占用资源

- 周期任务提前六分钟准备会话，一次性任务额外提前九十秒。列表显示 cron 设定时间，实际到达可能有偏移
- 每轮会给有效且 ID 唯一的显式周期任务补上 `permanent: true`，并尽量从 `00000001` 起分配空闲的小 ID，以减少 Claude Code 按 ID 引入的延迟。任务文件、已记录的终端和同目录活跃终端占用的编号会保留
- 即使创建任务的会话仍在线，也会为每条任务独立预热。确认工作目录、进程关系和会话登记后才更新任务的 `createdBySessionId`、`createdByPid` 和 `createdByProcStart`。原创建者会话不会被关闭
- 周期任务运行后保留会话，到下一次预热时才会尝试换代。如果会话还在工作、状态未知或身份不符，会保留原会话。高频任务在相邻预热窗口重叠时复用会话。一次性任务完成或任务被删除时，保留终端供查看
- 任务文件通过同目录临时文件替换，写入前复查原文。Claude Code 与 cron-up 没有共用写锁，仍存在并发修改和重复投递的可能。涉及发送消息、写入外部系统等操作时，请在任务本身做去重

## 升级和卸载

```sh
brew upgrade adaex/tap/cron-up
cron-up
```

后续升级沿用 Homebrew 的稳定链接。更改 `hc` 安装位置或扫描目录后重新执行 `cron-up install`

从[旧版 npm 仓库](https://github.com/adaex/cron-up-deprecated)切换时，先安装 Homebrew 版本，用 `"$(brew --prefix)/bin/cron-up" install` 接管原有服务。确认总览、任务和会话正常后，再用 `npm uninstall -g cron-up` 移除旧命令。不要先运行旧版的卸载命令。旧配置中的 `executor: "claude"` 会被兼容读取，其他执行器须先手动确认迁移到 Claude Code

```sh
cron-up uninstall
brew uninstall cron-up
```

卸载会移除巡检服务和启动脚本，保留已有 Herdr 终端、`~/.local/share/cron-up` 下的配置和状态、`~/Library/Logs/cron-up` 下的日志，以及任务文件上已经完成的修改。仍在线的 Claude Code 会话可以继续自行投递任务

开发、兼容性和发布说明见[贡献指南](CONTRIBUTING.md)

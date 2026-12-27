# cron-up

cron-up 在 macOS 上为每条 Claude Code 定时任务提前打开一个独立会话。到了设定时间，Claude Code 在对应会话里执行任务。你可以在 Herdr 里查看结果，接着提问

比如，你让 Claude Code 每个工作日早上九点整理项目进展。创建任务后就可以关掉这次对话。第二天打开 Herdr 的 `cron-tasks` 空间，找到这条任务，就能看到报告，继续追问某次提交的细节

## 快速开始

需要一台装有 Homebrew、[Herdr Core](https://herdr.dev/core) 和 Claude Code 的 Apple Silicon Mac。在 Herdr 的交互式 zsh 中进入目标工作区，运行 `claude`，完成登录、目录信任和任务所需的授权

### 1. 创建任务

在 Claude Code 中描述要做的事、执行时间和重复规则，例如

> 请用 CronCreate 创建一条持久定时任务，设置 `durable: true`。每周一到周五上午九点，阅读这个仓库过去 24 小时的提交，按功能整理成一份简报，附上提交编号。把简报留在会话里

Claude Code 将任务写入工作区的 `.claude/scheduled_tasks.json`。cron-up 直接读取这份文件

### 2. 安装并确认扫描范围

```sh
brew install adaex/tap/cron-up
cron-up list
```

默认扫描 `~/space` 及其下三层目录。`cron-up list` 只读展示发现的任务。确认列表和扫描范围后启用巡检

```sh
cron-up install
cron-up
```

如需自定义扫描范围，启用巡检时通过 `--roots` 提供完整列表，例如 `cron-up install --roots "$HOME/code,$HOME/work"`。以后可以用同一命令调整范围，省略 `--roots` 时沿用已保存的设置

> [!IMPORTANT]
> **只选择你信任的工作区**。启用后会立即尝试巡检，并自动更新任务文件。会话以你的身份运行，沿用 Claude Code 的权限、项目指令和工具配置，可以联网，也可以访问扫描目录以外的文件

### 3. 查看结果

打开 Herdr 的 `cron-tasks` 空间。任务进入预热窗口后，空间里会出现以提示词首个非空行命名的终端。也可以用 `cron-up list` 找到对应的 Herdr 地址，在终端里查看输出或继续对话

| 想做什么 | 命令 |
| --- | --- |
| 查看巡检状态和接下来的安排 | `cron-up` |
| 查看全部任务、工作区模型和终端地址 | `cron-up list` |
| 读取任务输出 | `hc read <地址>` |
| 进入任务会话 | `hc attach <地址>`，按 `Ctrl+\` 脱离 |
| 查看巡检日志 | `cron-up logs`，加 `-f` 持续跟踪 |
| 立即检查哪些任务需要准备会话 | `cron-up run` |
| 查看版本 | `cron-up version` |

## 选择工作区模型

默认使用你在交互式 zsh 中运行 `claude` 时的模型。要为整个工作区指定模型，在该目录的 `.claude/cron-up.json` 中写入

```json
{
  "model": "claude-sonnet-4-6"
}
```

cron-up 启动会话时会把模型名传给 `claude --model`。配置只影响新会话。删除这个文件即可使用日常默认模型。配置有误时，该工作区暂停启动新会话，具体原因见 `cron-up list` 和巡检日志

## 任务何时运行

macOS 通过用户级 LaunchAgent `local.cron-up` 每五分钟运行一次巡检。cron-up 完成本轮检查后退出，Herdr 中的会话可以继续运行

| 任务 | 准备会话的时间 | 执行后的会话 |
| --- | --- | --- |
| 周期任务 | 设定时间前六分钟内 | 保留到下次准备会话时。相邻时间窗口重叠时复用同一会话 |
| 一次性任务 | 设定时间前七分半钟内 | 保留终端，方便查看结果 |

正在工作、状态未知或身份无法确认的会话都会保留。你可以在任务终端里继续提问，也可以退出 Claude 或切到另一段对话。确认原任务会话已退出或已切换后，下一次预热会移除旧终端的任务标签、保留终端及其中内容，并另开新终端执行任务。删除任务也会保留对应终端

Herdr 默认根据首个标签页的目录显示空间名称，cron-up 会按需保留一个位于 `/tmp/cron-tasks` 的空 zsh。若希望名称始终固定，可在 Herdr App 中把空间命名为 `cron-tasks`

列表显示任务设定的时间。实际执行时间由 Claude Code 决定，可能提前或延后。Mac 睡眠时无法按时准备会话

## 自动维护任务文件

- **保留周期任务**。对明确设为周期、有效且 ID 唯一的任务，巡检会补上 `permanent: true`，并尽量从 `00000001` 开始分配空闲的小 ID，减少 Claude Code 根据 ID 引入的延迟
- **指定执行会话**。新会话登记后，cron-up 核对工作目录和进程身份，更新任务的 `createdBySessionId`、`createdByPid` 和 `createdByProcStart`。创建任务的对话可以继续使用

等待会话启动期间，工作区里的其他任务也可能更新。cron-up 会重新读取任务文件，只为内容未变的任务更新归属，并在替换文件前再次检查内容。Claude Code 与 cron-up 可能同时写入，任务也可能重复投递。对于发消息、写入外部系统等操作，建议让任务先检查本次操作是否已经完成

## 升级与卸载

通过 Homebrew 升级。若移动了 `hc` 的安装位置，或 `cron-up` 提示配置需更新，请再次执行 `cron-up install`

```sh
brew upgrade adaex/tap/cron-up
```

停止巡检并卸载命令

```sh
cron-up uninstall
brew uninstall cron-up
```

卸载会移除 LaunchAgent 和启动脚本，保留 Herdr 终端、任务文件及其中的修改、`~/.local/share/cron-up` 下的配置和状态，以及 `~/Library/Logs/cron-up` 下的日志。在线的 Claude Code 会话仍可执行定时任务

开发与发布请参阅[贡献指南](CONTRIBUTING.md)

# cron-up

为 **Claude Code 的 durable 定时任务**按需预热交互会话，减少因原会话关闭、电脑上没有在线会话而造成的漏跑。每个需要 cron-up 预热且能唯一识别的任务使用独立后台会话，任务仍由 Claude Code 自己投递和执行

工作区也可以通过 `.claude/cron-up.json` 选择 `executor: "codex"`：cron-up 不再为该工作区预热 Claude，而是在 cron 落点后的巡检中新建 Codex 交互终端并发送原任务 prompt。任务仍由 Claude Code 的 CronCreate 创建，仍读取同一个 `.claude/scheduled_tasks.json`

目前仅支持 macOS，依赖 launchd、Herdr Core 和 zsh；不提供通用的任务创建入口，也不是通用命令行 AI agent 调度器。会话按任务需要创建，满足回收条件后退出，短周期 Claude 任务也可能持续复用现有会话

所有后台会话都由 Herdr 管理，可以在 Herdr 中查看、接管和读取历史；`hc` 是必需依赖

> [!WARNING]
> cron-up 依赖 Claude Code 未公开且无稳定性承诺的内部实现。当前核心行为以 **2.1.302** 的本机核对结果为依据，其他版本不代表已经验证；不同机制的核对版本见[内部机制与兼容性](docs/internals.md)。升级 Claude Code 后，先运行 `cron-up` 查看告警，再确认任务能正常预热和投递

## 它解决什么问题

在 Claude Code 中用 CronCreate 创建 `durable: true` 的任务后，任务记录在当前工作目录的 `.claude/scheduled_tasks.json` 中。任务到点时，该目录需要有正在运行的交互 `claude` 会话：

- 原创建者会话还开着时，任务优先投递给它，cron-up 不为其预热或改写归属
- 原创建者会话已经关闭时，cron-up 在任务进入预热窗口后尝试启动专属后台会话，并改写该任务的归属字段
- 电脑休眠期间错过的周期任务不会补执行；一次性任务的补执行见[任务时间与执行](#任务时间与执行)

职责边界如下：

| 环节 | 负责方 |
| --- | --- |
| 创建和保存任务 | Claude Code 的 CronCreate 工具 |
| Claude 执行器：判断触发时刻、投递 prompt、执行任务 | Claude Code 交互会话 |
| Claude 执行器：提前准备会话、调整任务归属、回收会话 | cron-up |
| Codex 执行器：按 cron 落点启动终端并发送 prompt | cron-up |
| Codex 执行器：接收 prompt 后的实际执行 | Codex 交互会话 |
| 定时驱动巡检 | macOS launchd |

cron-up 不负责创作任务内容，也不能保证每个任务都执行成功。授权、模型、工具、任务脚本和上游调度仍可能失败

### 核心行为

- **工作区执行器只有 `claude` 与 `codex` 两种**：缺省为 `claude`，完全走原有预热；配置为 `codex` 后整个工作区统一改为到点投递，不支持逐任务覆盖。此开关不迁移或停用 Claude Code 原生任务，原 Claude 会话是否仍在线、是否会自行投递由用户自行处理
- **自动补 `permanent`、自动改小周期任务 ID 是最强约束**：对所有具有有效 ID 的显式周期任务每轮无条件执行，没有任务级或全局开关，也不依赖原创建者会话是否在线；两种执行器都保留这项维护
- **一任务一个 Claude 会话**：不为减少进程数而合并不同任务的会话。当前采用长期保留，在下一代预热启动前按规则关闭上一代；不会仅因界面静默几分钟就提前回收。未来若探索 idle 一小时等短期回收，只改变回收时机，不改变一任务一会话模型
- **命名锚点是临时方案**：它只用于弥补当前 hc 不能直接创建、命名 space 并设置所需目录的能力缺口；hc 原生支持后应删除锚点，不把它发展成长期的空间管理层。真实任务终端的固定归组不受影响

## 安装前须知

### 环境与兼容性

- **macOS**：使用 launchd 和 zsh，暂不支持其他系统
- **Node.js 22 或更高版本**：cron-up 没有 npm 第三方运行时依赖
- **Claude Code**：核心行为已在 2.1.302 核对；更低或更高版本均应按未验证版本对待，不要仅凭版本号推断兼容。`--name` 会话命名与终端标题链路已在 2.1.319 单独核对，详见[内部机制与兼容性](docs/internals.md)
- **Herdr Core**：`PATH` 或 `~/.local/bin/hc` 中必须有可执行的 `hc`；当前已在 0.1.18 核对，其他版本按未验证处理。install 会把实际找到的 `hc` 所在目录写入 cron-up 服务的 `PATH`
- **可用的 `claude` 命令**：已完成登录和所需配置，并且能从 Herdr Core 的登录会话环境中启动；对应可执行文件必须在该环境的 `PATH` 中可用
- **Codex 工作区额外需要可用的 `codex` 命令**：同样能从 Herdr Core 的登录会话环境中启动，已完成登录、目录信任和所需授权；只有选择 `executor: "codex"` 的工作区使用它，cron-up 不通过 `codex exec` 执行任务
- **目录信任与工具授权**：先在该工作目录手动启动一次对应执行器，完成信任确认及无法在无人值守时回答的授权。Claude 预热可能停在提问界面并被判为卡死；Codex 的 `hc send` 成功也只表示文本已写入终端，不保证它已经越过启动提问或完成任务

fnm、volta、Homebrew、官网 pkg 等 Node 安装方式均可用于提供 `node`。nvm 等把 Node 放在版本目录中的安装方式，在切换或删除版本后需要重新运行 `cron-up install`；这里说的是 Node 的启动链，不代表所有 Claude Code 安装和 shell 配置都经过验证

### 安全与自动修改

> [!CAUTION]
> `roots` 是**任务扫描与信任范围，不是沙箱**。cron-up 不统一设置执行器权限模式，后台会话以当前 macOS 用户身份运行，分别遵循 Claude Code 或 Codex 自身配置；配置为自动执行或跳过确认时，任务可在无人值守时调用工具。任务可以访问 roots 之外的位置，也可能通过模型、MCP 或任务工具联网

只扫描你信任其**整个工作区内容**的目录，而不只是检查任务文件。预热或 Codex 投递会在工作区启动完整的交互 Agent，任务、`CLAUDE.md`、`.claude`、`AGENTS.md` 中的项目指令与配置，以及任务可能调用的脚本，都可能影响无人值守会话

目录归你所有并不等于内容可信：clone 到 roots 下的外部仓库、团队共享仓库或他人可写目录，都可能带来由他人编写的任务和项目指令，不能只审核 `.claude/scheduled_tasks.json`

安装后，每轮巡检会按需自动维护扫描到的任务文件：

1. 给所有具有有效 ID 的显式周期任务补 `permanent: true`，使其绕开 Claude Code 的 7 天周期任务回收
2. 把这些周期任务的随机大 ID 改成任务文件内未占用的小号（`00000001` 起），消除 Claude Code 按 ID 计算的周期投递延迟；一次性任务和无 ID 条目不维护
3. 对使用 Claude 执行器、已经进入预热窗口且原归属会话不在场的任务，改写 `createdBySessionId`、`createdByPid` 和 `createdByProcStart`；Codex 工作区不做归属改写

这些行为没有任务级开关，自动续期和周期任务 ID 改小也不依赖原创建者会话是否在线。手动删除 `permanent` 或把周期任务改回随机大 ID 后，只要任务仍在扫描范围内，后续巡检还会补回或重新改小。不希望某个工作区被修改时，应把它移出 roots；已经写入的字段不会自动恢复，详见[卸载与数据保留](#卸载与数据保留)

## 快速开始

### 1. 安装并选择扫描范围

```bash
npm i -g cron-up
cron-up install --roots ~/code,~/work
```

`--roots` 接受逗号分隔的目录列表，每次提供的是完整列表，不是在原列表上追加。第二步会写入配置、启动脚本和 LaunchAgent，并立即尝试首轮巡检

不带 `--roots` 时会沿用可读取且 roots 类型有效的现有配置；首次安装使用默认范围 `~/space`、`~/workspace`、`~/tasks`，不存在的目录会跳过。使用默认范围前，同样要确认其中现在及未来出现的任务和项目指令都可信

已有配置无法解读时，不带 `--roots` 的 install 会停止，不会回退默认范围并扩大自动写入；必须直接修复配置，或显式提供完整 roots，详见[配置无法解读时](#配置无法解读时)

扫描范围按下面的路径深度计算：

- root 本身，以及 root 下的第 1、2、3 层目录都会检查任务文件
- 例如 `<root>/<repo>/<subdir>/<nested>` 是 root 下第 3 层，可以发现；再深一层不会发现
- 不深入符号链接形式的子目录，并跳过依赖目录和常见系统目录，完整名单见 `src/constants.mjs` 中的 `PRUNE_DIRS`

工作区指**包含 `.claude/scheduled_tasks.json` 的那个精确目录**，不自动等同于 Git 仓库根目录。若任务是在仓库子目录的 Claude Code 会话里创建，它属于该子目录

### 2. 创建第一个任务

进入 roots 覆盖的工作目录并启动 Claude Code，然后在 Claude Code 中提出请求，例如：

> 在当前工作目录用 CronCreate 创建一个 `durable: true` 的一次性任务，约 5 分钟后在会话里回复“cron-up 验证成功”

CronCreate 是 Claude Code 内部工具，不是在终端里直接执行的 shell 命令。当前由 cron-up 按生命周期保留和回收会话，不要求任务执行 `/exit`；已经完成登记的会话主动退出也不等同于启动失败，后续是否重新预热仍由任务窗口决定

### 3. 验证发现和预热

依次用 `cron-up list` 确认任务已被发现并查看时间，用 `cron-up run` 立即巡检一次，再用 `cron-up` 查看服务、会话和告警。需要查看后台界面时，运行 `cron-up logs <目录名或任务id>`；完整命令和日志选项见[日常使用](#日常使用)

定时巡检每 5 分钟一轮。使用 Claude 执行器时，周期任务在设定时间前 6 分钟进入预热窗口；所有一次性任务都统一再增加 90 秒前瞻，最早可在设定时间前 7.5 分钟进入窗口。实际启动由窗口内的巡检触发，具体时间取决于巡检相位，并不是固定提前 6 或 7.5 分钟

其中，落在 `:00` 或 `:30` 的 Claude 一次性任务按当前上游规则还可能提前至多 90 秒投递

Claude 任务还没到预热窗口时，`cron-up run` 不会为它提前常驻一个会话；Codex 工作区不经过这个预热窗口，直接按落点巡检投递。若已经有一轮巡检在运行，后到的一轮会跳过

## 日常使用

```bash
cron-up                        # 总览：服务、配置、最近任务、后台会话与告警
cron-up list                   # 列出任务时间、摘要、执行器与运行状态
cron-up run                    # 立即手动巡检一次
cron-up logs                   # 查看最近 100 行巡检日志
cron-up logs team-space        # 查看匹配的后台会话
cron-up logs 00000002 -f       # 接入活跃的匹配会话
```

无参数时查看巡检日志。给出匹配片段时，会话可以按目录名、任务 id、Herdr 地址或显示标题查找；命中多个时会列出候选，请补充更长的片段。会话历史使用 `hc read`，`-f` 对活跃会话改为 `hc attach`

### 在 Herdr 中查看后台会话

每次 Claude 预热都会创建一个独立的 Herdr 终端，固定归入 `cron-tasks` space，并用任务 prompt 的首个非空行设置会话标题。可以用 `hc ls` 查看，用 `hc attach <地址>` 接入，按 `Ctrl+\` 脱离；终端地址也会记录在巡检日志中

命名锚点只是当前 hc 能力不足时的临时方案。只有确实要新建 Claude 会话前才检查锚点；平静巡检、复用、原创建者在线和孤儿认领都不会查询或补建。锚点只是普通 zsh，不启动 Claude，准备失败不阻塞任务预热；hc 原生支持后删除

命名锚点和两种任务终端都通过 `hc run` 启动无参数 `/bin/zsh`。任务终端再用 `hc send` 写入启动命令：Claude 发送 `claude` 及可选的 `--name`、`--model`，Codex 发送 `codex` 及可选的 `--model`，然后仅 Codex 再发送完整 prompt。prompt 是独立参数，不拼进 shell 命令。两种终端都保持独立，退出或被回收后历史仍由 Herdr 保留，可以继续用 `cron-up logs <匹配片段>` 查看

cron-up 只通过 `hc` 操作 Herdr Core，不调用 App 能力。机器标签、标题兼容、锚点命名及停止前身份核验见[内部机制](docs/internals.md#herdr-启动层)

### 看懂总览和任务列表

总览优先看以下信息：

- **服务与上次巡检**：launchd 已加载不等于巡检仍在成功运行，心跳可以帮助识别启动链失效
- **最近**：按 cron 设定落点排序；尾窗中只提示设定时间已到，不预测实际投递秒数
- **任务会话**：统一汇总 Claude 与 Codex 的活跃会话，每条会话标明执行器；冷却、终端接管和失效数量仍单独列出
- **需要留意**：配置、启动链、会话登记、会话启动与投递失败，以及失去扫描范围的会话等告警

下面是 `cron-up list` 的输出格式示例，日期、时间和 pid 以本机实际输出为准：

```text
共 1 个工作区、2 个定时任务

~/code/my-project  ·  Claude / claude-opus-5-5
  10-24 19:52          一次性   52 19 24 10 *     验证 cron-up [预热中 12345]
  10-25 09:00          周期     0 9 * * *         每日汇总
```

块首始终显示工作区执行器；配置模型时追加在执行器后面，例如 `~/code/my-project  ·  Codex / your-model`。执行器和模型只在这里出现一次，任务行末尾的括号只放该任务的动态状态

工作区位于家目录下时，块首路径优先显示为 `~/…`，家目录外仍显示绝对路径。这只改变展示，内部扫描和会话认领仍使用绝对路径。类型列只区分一次性和周期；`permanent` 仍是内部维护字段，不在列表中展示

常见状态和标签：

| 显示 | 含义 |
| --- | --- |
| 时间列 | 显示 cron 设定落点，不是实际投递承诺；延迟尾窗中仍显示本次待投递的落点 |
| `启动中 <pid>` | 会话进程已启动，尚未在 Claude Code 会话登记中确认 |
| `预热中 <pid>` | 已确认后台会话登记且预热进程存活；归属是否已写回可结合巡检日志判断 |
| `待预热` | 已进入预热窗口，但当前还没有承接会话；结合总览告警判断原因 |
| `冷却中` / `失败N次` | 预热启动失败，正在退避或已经累计失败；修复环境后等待自动重试 |
| `终端接管` | 用户通过 `--resume` 接管了该会话，cron-up 不再另拉或结束它 |
| `已投递` | Codex prompt 已成功写入本落点的 Herdr 终端，只表示完成投递，不表示执行成功 |
| `待投递` / `待投失败N次` | Codex 落点尚未完成终端投递；启动或 send 失败后会保留落点并按退避规则重试 |
| 标签为空 | 可能还没到预热窗口，也可能原创建者会话仍在线，需要结合时间列和总览判断 |
| `已错过` | 一次性任务的设定时间已经过去；有效 `createdAt` 是 cron-up 判断错过待补的必要字段 |
| `一年内无` | cron 可解析，但 366 天展示窗口内没有未来落点；二月三十日这类日历上永远不出现的表达式也归入此状态 |
| `无ID不调度` | 手写条目缺少非空字符串 id，巡检不维护也不预热；通过 CronCreate 重建 |
| `cron 无效` | 表达式解析失败，或字段值域、区间导致合法值集合为空，巡检会跳过该任务 |

## 任务时间与执行

文档和命令输出均使用 macOS 本机时间。`list` 和总览只显示 **cron 设定落点**，不提供秒级预计投递时间；Claude Code 的实际投递与执行仍可能提前或延后

周期任务的原生随机 ID 可能带来按 ID 计算的投递偏移，cron-up 每轮自动改小 ID 以消除这段偏移；已经运行的会话可能要到下一代启动后才完全使用新 ID。一次性任务落在 `:00` 或 `:30` 时还可能提前至多 90 秒，因此预热窗口会统一多留 90 秒

电脑休眠期间，launchd 醒来后只补跑一轮巡检：错过的周期任务不会补执行；错过的一次性任务通常会在后台会话启动时由 Claude Code 补执行，缺少有效 `createdAt` 时无法识别这种补执行

Codex 工作区不使用 Claude 的预热前瞻和 ID 抖动。每轮巡检只处理自上一轮以来新到的最近周期落点，实际启动取决于巡检相位，可能晚于 cron 设定时间；漏过多个周期落点时只投最近一次，不逐次补跑。启动或 send 失败的落点会保留为待投状态，后续巡检重试；新周期落点到来后不再补更早日期的周期落点

Codex 一次性任务按 `createdAt` 之后的首个落点判断是否待投，因此休眠后仍可补投；`deliveredSlot` 用于防止同一落点重复发送。prompt 写入终端后不等待回答、不判断执行结果，也不因 Codex 会话退出而重发

上游窗口规则、已知例外和展示边界见[内部机制](docs/internals.md#投递时间算法)

## 会话生命周期与恢复

- 每个任务使用独立 Claude 会话。本代任务触发后，会话保留到下一代预热窗口；下一代启动前按规则结束上一代，不会仅因界面静默几分钟就提前回收
- 新会话启动失败会按任务计数，连续失败后暂时冷却；修复环境后等待自动重试。已登记会话主动退出只记录事实，未登记就退出才按启动异常提示排查
- 高频任务没有独立换代间隙时会继续复用会话；同分钟多个任务会同时拉起多个 Claude 进程，低频会话保留期间也持续占用内存
- Codex 每次新落点使用新终端，启动前先按进程指纹、工作区和任务标签回收上一代；旧终端无法安全停止时保留新落点为待投，不直接双开。任务删除后也按同一身份核验回收终端
- Codex 投递状态只用于去重和失败重试，不读取 Claude 会话登记，也不把终端存活或退出解释为任务执行结果

后台会话可以在终端用 `claude --resume <sessionId>` 恢复。若原后台进程已经退出而同一 sessionId 仍在终端运行，cron-up 会停止管理它，不结束用户终端；该会话关闭后，后续巡检可以重新预热

登记等待、卡死、换代条件与失败老化等完整规则见[内部机制](docs/internals.md#巡检与会话生命周期)

## 自动维护的写入边界

同一轮中的自动续期、周期任务 ID 改小和归属改写会合并为带 mtime 乐观检测的原子写入；检测到 Claude Code 同时修改任务文件时，本轮写入暂缓，后续重试

每次改号都会在巡检日志中逐任务记录「工作区、任务摘要、旧 ID → 新 ID」。改号后按新 ID 操作，旧新对应关系可从当轮日志查证

这不是与 Claude Code 共用的互斥锁，仍存在极小竞态窗口，详见[内部机制](docs/internals.md#任务文件维护与并发)。卸载 cron-up 不会撤销已经写入任务文件的修改

## 配置与产物

配置文件为 `~/.local/share/cron-up/config.json`，只有扫描范围一个字段：

```json
{ "roots": ["/Users/you/code", "/Users/you/work"] }
```

可以直接编辑 roots，通常最多等下一轮巡检生效；也可以运行：

```bash
cron-up install --roots "$HOME/code,$HOME/work"
```

重跑 install 会重写配置、启动脚本与 LaunchAgent

巡检间隔、提前量、扫描深度、失败退避等均为固定行为，完整常量和生命周期规则见[内部机制](docs/internals.md#巡检与会话生命周期)

### 按工作区选择执行器与模型

在工作区放置可选的 `.claude/cron-up.json`。把整个工作区已有任务交给 Codex 投递：

```json
{ "executor": "codex" }
```

`executor` 只接受 `claude` 和 `codex`，省略时为 `claude`。这是工作区级唯一开关，不支持任务级覆盖；自动续期和周期任务 ID 改小仍照常执行

配置为 `codex` 后，cron-up 不为该工作区预热 Claude、不读取其任务归属、不启动 `codex exec`，而是在落点后的巡检中启动交互 Codex 并发送原 prompt。**它不会移除、暂停或重建 Claude Code 原生任务，也不判断原 Claude 会话是否仍在运行**；需要停止 Claude 自己投递时由用户另行处理，否则两边可能各自执行

Claude 或 Codex 工作区都可以同时指定新会话的模型：

```json
{ "executor": "codex", "model": "your-model" }
```

省略 `model` 时不传 `--model`，沿用所选执行器自身配置。配置后，Claude 启动命令追加 `--model <值>`，Codex 同样追加 `--model <值>`；模型值由对应执行器解释，cron-up 不维护模型清单，也不提前验证模型是否可用

模型配置只影响之后新启动的会话，不重启已有会话，也不改变仍在线的 Claude 原创建者会话。`list` 块首显示的是当前配置，不是运行中会话的实际模型。JSON 损坏、`executor` 不是受支持值或 `model` 类型不对时会暂停该工作区的新启动，但不影响自动续期、周期任务 ID 改小和已有会话管理

旧版 `tasks.<任务id>.model` 覆盖已不再支持；存在 `tasks` 字段时会明确告警，请删除该字段，只保留顶层配置，避免静默使用错误模型

此文件完全由用户维护，巡检、install、uninstall 和 `--purge` 都不会创建、修改或删除它

| 产物 | 位置 |
| --- | --- |
| 命令行与代码 | npm 全局目录，具体位置取决于 Node 与 npm 安装方式 |
| 配置文件 | `~/.local/share/cron-up/config.json` |
| 工作区配置（可选） | `<工作区>/.claude/cron-up.json`，支持顶层 `executor` 与 `model`，完全由用户维护 |
| 运行状态 | `~/.local/share/cron-up/state.json`，按工作区与任务 id 记录预热或 Codex 投递落点 |
| 巡检心跳 | `~/.local/share/cron-up/heartbeat`，每轮成功完成后写入 |
| LaunchAgent | `~/Library/LaunchAgents/local.cron-up.plist` |
| 启动脚本 | `~/.local/share/cron-up/cron-up-service` |
| 巡检日志 | `~/Library/Logs/cron-up/launchd.{out,err}.log` |
| Herdr 会话界面与历史 | 由 Herdr Core 管理，cron-up 不另写会话日志 |
| Claude Code 对话记录 | `~/.claude/projects/<目录编码>/<会话ID>.jsonl`，由 Claude Code 管理 |

Herdr 会话的界面与历史可能包含任务输出，其保存位置和权限由 Herdr 管理；cron-up 的 `--purge` 不删除这些记录

巡检日志会记录版本、进入窗口时不另拉会话的原因、Claude 登记对应的 sessionId 与进程、逐任务过户，以及 Codex 的投递落点和终端写入是否完成。这些日志只记录会话管理与终端投递，不证明任务执行成功；任务是否完成、是否等待人工回答，仍要结合对应会话记录判断

cron-up 自身的巡检和会话管理不主动访问 npm registry 或其他网络服务；安装和升级时由 npm 访问 registry。被启动的 Claude Code 或 Codex 会话仍可能联网，cron-up 不对其网络活动作限制

### 配置无法解读时

不带 roots 重跑 install 时，只有可读取且 roots 类型有效的现有配置才会被沿用。已有配置存在但无法解读时，install 会以退出码 2 停止，不修改配置或 LaunchAgent，也不执行本次 install 的首轮巡检；不会回退到默认范围 `~/space`、`~/workspace`、`~/tasks`，因为这可能突然扩大自动续期、改号和其他任务文件写入的范围

修复时可以直接改正上述配置文件，再重跑 install；也可以显式传入完整的 `--roots` 重建。只有首次安装、没有现有配置时，不带 roots 才使用默认范围

## 升级与启动链维护

升级 cron-up：

```bash
npm i -g cron-up@latest --prefer-online
cron-up install
cron-up
```

最后一步确认首行版本、launchd 状态、上次退出码和“需要留意”。刚发布新版本时 registry 与本机缓存可能有延迟，维护者发版后的逐机升级使用显式版本号，见[发布后的逐机升级与验收](docs/release.md#每次发版后的逐机升级与验收)

launchd 的初始 PATH 很小，因此 install 会把 `node`、`cron-up` 与实际找到的 `hc` 所在 bin 目录写入 `~/.local/share/cron-up/cron-up-service`。两种 Agent 都由 Herdr 先启动无参数 zsh，再通过 `hc send` 写入启动命令，沿用 Herdr Core 的登录会话环境，而不是仅靠前述目录

出现以下情况后应重跑 `cron-up install`：

- 切换、删除或更换 Node 安装方式
- 修改 roots 或需要重建 LaunchAgent
- 总览提示启动脚本失效、PATH 找不到 node／cron-up，或巡检心跳沉默

若对应 Agent 无法在 Herdr 终端中启动，先检查 Herdr Core 登录会话环境的 `PATH`、命令安装位置与登录状态，再按需重跑 install。手动 `cron-up run` 成功而 launchd 失败时，也应优先比较这些环境的差异

## 卸载与数据保留

`cron-up uninstall` 管理的是本机服务和 cron-up 自有产物，不等于删除所有相关数据：

| 操作或数据 | `cron-up uninstall` | `cron-up uninstall --purge` |
| --- | --- | --- |
| 停止仍可安全跟踪的 Claude／Codex 后台会话与命名锚点 | 是 | 是 |
| 移除 LaunchAgent 和 plist | 是 | 是 |
| 删除 `/tmp/cron-tasks` 锚点目录 | 否 | 否，由系统按临时目录规则清理 |
| 删除 `~/.local/share/cron-up` 中的配置、状态、心跳和启动脚本 | 否 | 是 |
| 删除 `~/Library/Logs/cron-up` 中的巡检日志 | 否 | 是 |
| 删除 Herdr 保存的预热终端历史 | 否 | 否 |
| 卸载 npm 全局 `cron-up` 命令 | 否 | 否 |
| 删除 Claude Code 任务或 `~/.claude/projects` 对话记录 | 否 | 否 |
| 删除各工作区的 `.claude/cron-up.json` | 否 | 否 |
| 恢复任务文件中的 `permanent`、`createdBy*` 字段 | 否 | 否 |

完全移除命令行和 cron-up 自有产物：

```bash
cron-up uninstall --purge
npm uninstall -g cron-up
```

Claude Code 任务和对话记录需要在 Claude Code 侧另行处理。卸载后任务文件仍然存在，但 cron-up 不再提供预热、Codex 投递、续期、周期任务 ID 改小或会话回收；不要把这个状态理解为任务字段已经恢复原状

## 故障排查

| 现象 | 排查方法 |
| --- | --- |
| 总览提示“冷却中” | 运行 `cron-up logs <目录名或任务id>` 查看启动界面；常见原因是目录信任、工具授权、登录状态或 shell 环境。修复后等待自动重试；冷却结束本身不代表问题已经修复 |
| 设定时间到了但没有执行 | 上游投递可能提前或延后，先看总览是否提示等待上游投递，再看对应会话日志，并确认当时电脑没有休眠；`list` 的设定落点不是实际执行承诺 |
| Codex 显示“已投递”但没有执行 | “已投递”只表示两次 `hc send` 成功。用 `cron-up logs <目录名或任务id>` 查看是否停在 codex 命令、目录信任、登录或权限界面；cron-up 不根据执行结果重发 |
| 总览提示“启动脚本已失效 / PATH 找不到 node 或 hc” | 按[升级与启动链维护](#升级与启动链维护)检查并重跑 `cron-up install` |
| 总览提示“巡检已沉默” | 先运行 `cron-up logs` 查看巡检和 stderr 提示，再检查启动链并重跑 install |
| `last exit code=2` | 通常是配置损坏或 roots 类型不对；直接修复 `~/.local/share/cron-up/config.json`，或按[配置无法解读时](#配置无法解读时)的说明显式传入完整 roots 重跑 install |
| 手动 `cron-up run` 正常、定时执行不正常 | 比较终端、launchd 与 Herdr Core 登录会话环境的 PATH、Node 和 Agent 命令；换过 Node 安装方式后重跑 install |
| 任务表显示“已错过” | 对一次性任务检查后台会话是否启动及其日志；手写任务缺少有效 `createdAt` 时，cron-up 不会按错过待补处理 |
| 日志里出现“卡死” | 表示超过登记宽限后由巡检终止，常见于人工作答界面，也可能是会话登记或启动形态变化；先看会话日志和总览的登记格式告警 |

## 已知限制

- 仅支持 macOS，且 Claude 执行链依赖未公开的 Claude Code 内部实现；上游升级可能改变任务归属、登记格式、进程结构和投递算法
- `executor: "codex"` 只改变 cron-up 的行为，不会暂停 Claude Code 原生调度；是否关闭或移走原 Claude 会话由用户处理
- Codex 的两次 `hc send` 只确认文本写入终端，不确认 Codex 已完成启动、接受 prompt 或执行成功；目录信任、登录、命令路由和权限问题需要先看对应 Herdr 界面
- 电脑休眠期间，Claude 错过的周期任务不会补执行；Codex 周期任务只考虑最近落点，不逐次补投。一次性任务的补执行分别依赖上游机制或有效 `createdAt` 与投递状态
- 每个进入窗口且原归属不在场的 Claude 任务对应一个会话，同分钟大量任务可能带来明显内存压力；Codex 同落点的多个任务也会分别启动终端
- 只调度具有唯一非空字符串 id 的任务；无 id 的手写条目会显示并跳过，不生成匿名身份。一次性任务还需要毫秒时间戳 `createdAt` 才能判断错过待补
- 工作区的任务文件被整体删除或目录移出 roots 后，仍在运行的预热可能不再被回收；总览会列出能识别的此类会话，需要人工处理
- Codex 的终端写入与 state 落盘不是一个事务；send 成功后进程崩溃或状态丢失时仍可能重投，不承诺 exactly-once
- mtime 乐观检测不能完全关闭跨进程写入竞态；需要绝对写入保证时，应由上游提供共享锁或公开写接口
- 即使预热和投递正常，任务仍可能因模型、工具、权限、网络或 prompt 本身而失败

## 更多文档

- [内部机制与兼容性](docs/internals.md)：任务归属、生命周期常量、投递算法、并发与版本证据
- [贡献指南](CONTRIBUTING.md)：开发、测试和文档同步要求
- [发布流程](docs/release.md)：版本号、签名 tag、trusted publishing 与逐机升级

## License

MIT（[LICENSE](LICENSE)）

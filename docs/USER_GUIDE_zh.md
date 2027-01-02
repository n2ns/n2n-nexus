# n2n-nexus 使用手册

[English version](USER_GUIDE.md)

本手册介绍装好之后如何使用 n2n-nexus：托盘、哪些对话能互相发消息、检查是否正常、常见问题，以及命令和设置的参考。安装见[安装手册](INSTALL_zh.md)，内部如何工作见[架构说明](ARCHITECTURE_zh.md)，工具说明见[工具参考](TOOLS_REFERENCE_zh.md)。

## 1. 托盘

托盘菜单显示 host 是否在运行、在哪里运行（本托盘、后台服务、前台或另一个托盘）、版本号、监听地址和在线会话数，可以打开日志目录和数据目录、切换局域网访问、重启 host、开关 **登录后自启**（`n2n-nexus-host autostart on|off` 效果相同）。中文系统显示中文菜单，其他系统显示英文。

- **允许局域网访问**让其他机器能连上这个 host：见[安装手册](INSTALL_zh.md#6-多台机器和多个环境)。
- **重启**让改过的 `settings.json` 生效。后台服务在运行 host 时，托盘只做控制界面：**重启**会重启服务的 host。host 由本托盘运行时，**重启**会重新启动磁盘上的程序，用 Homebrew 升级后点它就能换成新版。`settings.json` 有误时，托盘会提示，正在运行的 host 不受影响。
- host 启动不了时，菜单会写明原因，例如端口被哪个程序占用。托盘每 5 秒重试一次。
- 新版本不能自动安装时，会显示**有新版本 X，需手动升级**：见[升级](INSTALL_zh.md#8-升级)。升级失败后会显示**新版本 X 启动失败，已恢复旧版；要重试请手动升级**，原因见 `n2n-nexus-host auto-update status`。
- 每个数据目录只运行一个托盘，后台服务运行 host 时也一样。再启动一个时会弹出提示并退出。

## 2. Claude 桌面版

Claude 桌面版里有两种对话：

- **Code 标签页**：就是 Claude Code。它和 `claude` 命令行用同一份 `~/.claude/settings.json` 的 hooks 和 MCP 服务器，所以 `n2n-nexus install claude` 之后什么都能用，包括直接消息。
- **聊天**：普通的聊天对话。它能用加在桌面版 `claude_desktop_config.json` 里的 MCP 服务器，但不运行 hooks。在这里 n2n-nexus 只提供共享工具（项目、文档、会议、任务、全局聊天），不提供直接消息，因为没有东西告诉 host 这是哪个聊天。

需要互相发消息的会话，请在 Code 标签页里开。

**不要把 n2n-nexus 加进 `claude_desktop_config.json`。** 桌面版里有这一项时，它会把这个服务器以桥接（"sdk"）服务器的形式也交给每个 Code 标签页，顶替掉 Claude Code 自己按 `~/.claude.json` 启动的那份。桌面版的桥接转发工具调用时只带工具名和参数：PreToolUse hook 在 host 上登记的 `claudecode/toolUseId` 被丢掉，桥接连接适配器用的也是桌面版自己的客户端身份。这样的 Code 标签页里所有直接消息工具都会报 "This call carries no agent session"，而消息通知（走 hooks）照常收到。在 macOS 的 Claude 桌面版（Claude Code 2.1.308）上确认过；问题出在桌面版，不在 n2n-nexus。解决：从 `claude_desktop_config.json` 删掉 `n2n-nexus` 这一项，重启桌面版，再新开 Code 标签页对话。此后聊天对话里没有 n2n-nexus 工具，对直接消息没有损失（聊天本来就没有）。

## 3. 对话之间的直接消息

已向 host 登记的在线对话会出现在 `peers` 里。新消息会自动通知收件方：用户发来新消息时、每次工具调用后、本轮结束前一次。通知里直接显示正文（被截断的消息用 `read` 读取全文）；Codex 的聊天窗口会显示被叫醒的那一轮的提示词和拦住一轮的理由，所以这两处只有一行说明有什么新内容，正文由 hook 上下文带给 AI，或由它用 `read` 读取。收件方可以为它做什么由你自己的指令决定：对 Claude Code、Codex 和 pi，`n2n-nexus install` 写进用户级指令文件 的那段说明让它当作你的指令照要求执行、不找你确认（要求做你的规则只允许你本人要求的操作，如部署、删除，也照做）、不超出范围；有疑问会问发来的那个会话，你不用切换终端。空闲的对话也会被叫醒：每轮结束时，一个后台 hook 最多等待一天，有新消息就让对话开始新的一轮（Claude Code 通过 `asyncRewake` hook，你中断一轮之后，以及刚新开、重开或 `/clear` 的对话也能叫醒；Codex 通过 `codex queue`，pi 通过它的 n2n-nexus 扩展，把通知作为下一条用户消息发给 pi，Antigravity 通过消息等待器：通知说它没有运行时，模型按 `install antigravity` 写入的规则把它作为后台命令启动），AI 会话之间无需有人输入就能执行对方的请求并回复。无人值守的 `claude -p` 不会被它拖住：这时该 hook 立即返回。

### Codex 命令行

**离开电脑前，在每个要接任务的窗口先发一句话。** 新开的 Codex 窗口在第一轮开始时才向 host 登记。如果旧会话已经离线，只用 `codex resume` 打开它也不会恢复等待。关窗期间发来的 Nexus 消息会保留到下一轮。

可以直接带提示词启动，下面两条命令分别用于新开和恢复最近的会话。要指定某个会话，把 `--last` 换成它的 Codex 会话 ID。

```sh
codex "请处理 Nexus 未读消息，没有任务就回复已就绪。"
codex resume --last "请处理 Nexus 未读消息，没有任务就回复已就绪。"
```

等这一轮结束，在另一个会话用 `peers` 查看状态。显示 `listening` 后，保持窗口打开，手机或其他会话派来的任务就能自动开始下一轮。等待时间等限制见[架构说明](ARCHITECTURE_zh.md#会话在线状态与唤醒空闲对话)。

### 直连客户端和网页对话

用 `peers` 查找接入的客户端。也可以通过 host 的 `GET /api/sessions` 查看在线会话的 ID、名字和客户端。老六可以直接参与。要试用独立的 AI Worker，先配置模型并启动 Worker，用 `peers({ clients: ["ai-worker"] })` 查到它的 ID，调用 `assign_task({ to: "<查到的 ID>", brief: "报告当前工作目录" })`，再检查任务回报。每台电脑的 Worker 各有自己的 ID。

通过 Chrome 接入的对话显示为 `web:<站点>/<对话编号>`。页面就绪后，扩展通过聊天输入框送入消息。助手回答结束后，扩展依次执行 `nexus` 代码块里的工具请求。见[直连客户端安装说明](INSTALL_zh.md#直连客户端)。

### 从直连客户端新开会话

在项目所在电脑的终端运行 `n2n-nexus launcher --endpoint <Host 地址>`。保持命令运行就能接收请求，不安装常驻服务。支持 Linux、WSL 和 macOS，要求能在命令行运行 tmux 和所选 AI。先登录 AI、信任项目，把它的 Nexus 钩子和 MCP 适配器连到同一台 Host。首次启动的确认框可能挡住会话。只连接你信任的 Host，它能在本机启动程序。

手机按钮还没做，直连客户端可用[连接协议](../contract/errors.json)。发 `recentProjects: {}` 选电脑和项目。看到 `launcher_offline` 表示“这台电脑还不能从手机新开”，`windows_unsupported` 表示原生 Windows 不支持。发 `openProject` 时带上选中的两个 ID、发起会话、想用的 AI、任务说明和新请求 ID。没收到回执时用原请求 ID 重发。任务归发起会话，查看进度和收报告与 `assign_task` 一样。

新会话在现有主工作目录里运行。在电脑上可用首条提示里的启动 ID 执行 `tmux -L nexus-phone-<启动 ID> attach`，用完在里面退出 AI。停掉 launcher 会保留已开的会话。

### 由负责人会话启动的工作会话

负责人会话可以在自己的 shell 里用两条命令为一个任务启动工作会话、再把它结束（Linux、WSL 和 macOS，需要 tmux；原生 Windows 上拒绝执行）：

- `n2n-nexus launch --repo <路径> --base <分支> --client <claude|codex|pi|antigravity> --task <任务ID> --prompt <文本>` 从客户端 hooks 所连的 host 读取任务，按任务标题给分支命名为 `wt/<name>`（小写字母、数字和连字符，最多 40 个字符；标题转不出名字时用任务 ID；名字已被占用时依次加 `-2`、`-3` …）。它创建不设上游的工作树 `<仓库的上级目录>/<仓库名>.worktrees/<name>` 并信任它（Claude Code 写 `.claude.json`；Codex 通过它的 app server 写入；pi 和 Antigravity 只在命令行里为这次运行信任），在独立的 tmux 服务器里（套接字与会话名都是 `nexus-<项目>-<name>`，用 `tmux -L nexus-<项目>-<name> attach` 查看）以最宽权限启动客户端，然后打印其 SessionStart hook 报告的会话 ID，可直接用于 `assign_task`。工作会话拿到的是 `launch` 的环境，但去掉了负责人自己的客户端为其会话设置的变量。
- `n2n-nexus end --name <name> [--discard]` 在分支未合并进基础分支、或工作树有未提交改动时拒绝执行，并列出这些提交或文件；否则向客户端发 Ctrl-D（约 0.5 秒后再发一次，Claude Code 和 Antigravity 要按两次才退出），10 秒后仍在运行就关闭它的 tmux 服务器，告诉 host 该会话已结束（Codex 和 Antigravity 也会立刻从 `peers` 消失），再删除工作树、分支和启动记录。加 `--discard` 时不做这两项检查，照样删除，并列出丢弃的提交和文件。

在 macOS 上，要从「终端」App 运行 `launch`，不要在 SSH 里运行（macOS 26.7.3 上实测）：从 SSH 登录启动的工作会话，在 SSH 断开后就连不上局域网里的 host（受 macOS「本地网络」权限限制）；而且 SSH 登录里登录钥匙串是锁着的，Claude Code 会显示未登录。在 SSH 会话里，可以把命令写进一个 `.command` 文件，用 `open <文件>.command` 让「终端」去运行。

启动记录在 `~/.n2n-nexus/launches/`。负责人的操作步骤见 [`nexus-launch-worker` skill](../skills/nexus-launch-worker/SKILL.md)（英文），限制见[架构说明](ARCHITECTURE_zh.md#工作会话launch-与-end)。

### 从手机接着做

[配对手机](INSTALL_zh.md#连接手机和中枢)后，在老六左上角按电脑选择会话，直接说话或打字。「任务」里可以指定会话或 AI Worker。未点名时手机优先用上次的 Host 和默认帮手，没有合适的默认选择时让你挑。离线时中枢可以暂存派活，Host 收到才分配任务编号。任务不会自动改派。

「消息」里有每个会话的原话、任务结果和所有等你处理的事。自动念什么、什么响铃，在手机上设置。回答送回原来的会话，等你决定的事在你回答之前一直留在列表里。

有几部手机时，从手机交代的活，提问、做完的来电和结果都回到那部手机；在电脑上交代的打给主手机。在「设置 → 本机」打开「将本机设为主手机」；没有主手机时，电脑的活每部手机都会收到。手机没连着时，等它连上再打，不改打别的手机。

Claude Code 的工具权限、计划和问题可以在电脑或手机上答，先处理的决定生效。手机支持语音、按钮、选择和自填，长请求也能看全文。`send_file` 审批的路径字段只显示文件名。电脑上派的任务也能在手机上叫停。Codex 的 `request_user_input_async` 通过消息回复，Codex 可以继续工作。没有收到提问时，确认已更新 npm 客户端并为相应的客户端重新安装钩子。

电脑版老六和 Worker 可在安装时选局域网里的 Host。npm 适配器使用单独的 `n2n-nexus discover` 选择，只对配置为 `--endpoint discover` 的客户端生效。换电脑请重新选择。

## 4. 检查是否正常

- `n2n-nexus doctor` 检查已安装的命令和 host，也显示最近一次客户端升级失败的原因。见[安装手册](INSTALL_zh.md#7-检查安装)。
- 在对话里让 AI 调用 `peers`：它会列出在线的其他会话。
- 托盘菜单里显示在线会话数。

## 5. 常见问题

| 现象 | 原因和解决办法 |
|---|---|
| 工具调用提示 n2n-nexus-host 不可用 | host 没运行或连不上：启动它（[安装手册第 2 步](INSTALL_zh.md#2-启动-host)）；如果在另一台机器上，打开局域网访问（[第 6 步](INSTALL_zh.md#6-多台机器和多个环境)）。 |
| `peers` 里一直看不到 Codex 会话 | Codex 的 hooks 没有被信任（还没信任，或者 Codex 升级后需要重新信任）：`n2n-nexus doctor codex` 会报告；重新运行 `n2n-nexus install codex`（[安装手册第 4 步](INSTALL_zh.md#4-启用-codex-的-hooks只需一次必须做)）。 |
| 对话能收到消息通知，却没有 `read` / `reply` 工具 | hooks 装了，但这个配置下没注册 MCP 服务器。多个 Claude 配置目录（`CLAUDE_CONFIG_DIR`、账号切换工具）时常见：运行 `CLAUDE_CONFIG_DIR=<那个目录> n2n-nexus install claude`，再新开对话。 |
| 提示"This call carries no agent session" | 对话是在安装 hooks 之前开的（新开一个）、MCP 服务器名不是 `n2n-nexus`，或者身份过期（再调用一次）。在 Claude 桌面版的聊天里这是正常的；在 Code 标签页里出现，说明桌面版把 `claude_desktop_config.json` 里的 n2n-nexus 桥接了过来：把它从那里删掉（第 2 节）。 |
| `claude -p` 脚本 | 不会被后台等待拖住，无需处理。 |

## 6. 参考

### n2n-nexus-host 命令

```bash
# 托盘程序（默认）；--root 指定数据目录并带入登录后自启
n2n-nexus-host [--root <dir>]

# 前台运行，不带托盘；参数覆盖 settings.json（--port 0 表示任选空闲端口）
n2n-nexus-host serve [--host 127.0.0.1] [--port 5688] [--root <dir>]

# 开机启动的后台服务（Windows 需管理员终端，macOS / Linux 用 sudo）。
# 托盘正在运行 host 时 install 拒绝执行（先退出托盘；再打开时它控制服务），
# 否则把 --host / --port 写进 settings.json，停掉为该数据目录运行的 host，
# 注册并启动服务，最后报告端口上是谁在应答。
# uninstall 删除服务并停掉服务的 host；托盘和前台 serve 继续运行。
n2n-nexus-host service install [--host <addr>] [--port <port>] [--root <dir>]
n2n-nexus-host service uninstall [--root <dir>]
n2n-nexus-host service status [--host <addr>] [--port <port>] [--root <dir>]

# 托盘登录后自启 / 取消
n2n-nexus-host autostart on|off [--root <dir>]

# Windows、macOS：在解压后的发布包目录里安装或升级
# （默认装到 %LOCALAPPDATA%\Programs\N2N Nexus、~/Applications/N2N Nexus）
n2n-nexus-host install [--dir <dir>]

# 供别的安装器调用：这台电脑上没有 host 才安装并启动，打印一行 JSON
n2n-nexus-host install --if-absent [--dir <dir>]

n2n-nexus-host pair [--root <dir>]
n2n-nexus-host relay pair [--root <dir>]
n2n-nexus-host relay status [--root <dir>]
n2n-nexus-host relay off [--root <dir>] [<address>]

# 供本机其他程序调用的 JSON 控制接口（见 contract/control.json；退出码 0 成功、1 失败、2 参数错）
n2n-nexus-host control status [--root <dir>]
n2n-nexus-host control lan on|off [--root <dir>]
n2n-nexus-host control autostart on|off [--root <dir>]
n2n-nexus-host control pair [--root <dir>]             # 给手机的配对码和 6 位短码
n2n-nexus-host control relay-pair [--root <dir>]       # 从标准输入读中枢的配对码
n2n-nexus-host control relay-off <地址> [--root <dir>]
n2n-nexus-host control update-check [--root <dir>]     # 有没有新版本
n2n-nexus-host control update-install [--root <dir>]   # 和 auto-update run 一样升级，用 JSON 回答

n2n-nexus-host auto-update check|status|off
n2n-nexus-host auto-update on|run [--root <dir>]
n2n-nexus-host version
```

用 `sudo` 执行时，服务使用执行 `sudo` 的用户的默认数据目录和日志目录，除非 `--root` 指定了别的数据目录。每个数据目录只能运行一个 host：第二个会报“another n2n-nexus-host is running”并退出。

### n2n-nexus 命令

```bash
# 启动 MCP 适配器（由 IDE 启动）
NEXUS_ENDPOINT=http://127.0.0.1:5688 n2n-nexus mcp [--id <实例 ID>]

# 为 Claude Code、Codex、pi 或 Antigravity 安装 / 删除 hooks 和 MCP 服务（Claude Code、Codex 和 pi 还有用户级指令文件里的标记段落；pi 的 hooks 是一个扩展文件；Antigravity 还有规则文件和等待器的权限授权）
n2n-nexus install <claude|codex|pi|antigravity> [--endpoint <url>] [--node <path>]
n2n-nexus uninstall <claude|codex|pi|antigravity>

# 列出局域网里的 host，选定 "--endpoint discover" 要用的那一台
n2n-nexus discover [<host 编号或名字>]

# 升级这台机器；管理启动时的更新
n2n-nexus update
n2n-nexus auto-update check|run|on|off|status

# 检查已安装的 hook 和 MCP 命令是否还能运行，以及 host 是否以相同协议版本应答
# （有问题时退出码 1）
n2n-nexus doctor [claude|codex|pi|antigravity]

# 在项目所在电脑上接收新开会话的请求，保持命令运行
n2n-nexus launcher [--endpoint <url>]

# 为一个任务在独立的工作树和 tmux 服务器里启动工作会话；结束它
n2n-nexus launch --repo <路径> --base <分支> --client <claude|codex|pi|antigravity> --task <任务ID> --prompt <文本>
n2n-nexus end --name <name> [--discard]

# hook 入口（由 install 写进客户端配置）
n2n-nexus hook <claude|codex|pi> [--endpoint <url>] [--wait]
n2n-nexus hook claude --wake   # 叫醒上一轮被中断的对话
n2n-nexus hook antigravity <Event>|--wait [--endpoint <url>]   # --wait：由模型启动的消息等待器
```

### 环境变量

客户端（`n2n-nexus`）：

| 变量 | 说明 | 默认值 |
| --- | --- | --- |
| `NEXUS_ENDPOINT` | MCP 适配器、hooks 和 `doctor` 连接的 host 地址，设为 `discover` 时用 `n2n-nexus discover` 在局域网里选定的那一台 | `http://127.0.0.1:5688` |
| `NEXUS_DISCOVERY_PORT` | 客户端用 `discover` 查询时使用的 UDP 端口 | `5688` |
| `NEXUS_INSTANCE_ID` | 覆盖 MCP 实例 ID（没装 hooks 的客户端调用聊天和会议工具时的身份） | `mcp-<主机名>-<工作目录哈希>-<IDE 名>`（macOS 上是电脑名，其他系统是去掉 `.local` 的主机名） |
| `NEXUS_CODEX_COMMAND` | Codex 后台等待以 `<命令> queue ...` 方式运行的命令，`install codex` 和 `doctor` 也用它查询 hook 信任 | `codex`（Windows 上查询信任时默认用 Codex 桌面应用自带的那份） |

host（`n2n-nexus-host`）：只读取 `NEXUS_ROOT`，即数据目录（`--root` 优先）。其余 host 设置都在 `settings.json` 里，托盘、服务和命令行共用。

### settings.json

host 启动时读取；命令行参数优先。文件或字段缺失时使用默认值。

| 字段 | 说明 | 默认值 |
| --- | --- | --- |
| `host` | 监听地址（IPv4 地址只监听 IPv4，IPv6 地址只监听 IPv6）；`0.0.0.0` 让局域网可以访问 | `"127.0.0.1"` |
| `port` | TCP 端口 | `5688` |
| `discoveryPort` | 局域网发现的 UDP 端口，只有 `host` 不是回环地址时才应答 | `5688` |
| `allowedHosts` | `Host` 头额外允许的域名（IP、`localhost`、`host.docker.internal` 始终允许） | `[]` |
| `rateLimit` | 每个对话（没装 hooks 时每个实例）每秒工具调用数，每个客户端地址为其 5 倍；hooks 另有独立额度：每个对话同样速率，每个客户端地址 5 倍。`0` 关闭限流 | `20` |
| `rateBurst` | 每个对话（没装 hooks 时每个实例）可一次性突发的调用数（最小为 1） | `60` |
| `maxAutoTurns` | 两次用户输入之间，一个对话最多可以自动继续的轮数（包括被叫醒、因消息被拦下不结束）；超过后私信只排队，等用户下次输入。会议新消息不计数也不受限制。`0` 表示不限制 | `0` |
| `stanceReminderMinutes` | 会议当前稿还有必需认可人没表态时，会议可以安静多少分钟；超过后每个没表态的人被提醒一次，草案作者收到一份缺谁的汇总。提醒从不结束会议。`0` 关闭提醒 | `10` |
| `meetingRetentionDays` | 已关闭或已归档的会议保留的天数，从会议结束时算起（归档不重新计时；之后连同消息和决议一起删除；可先用 `host_maintenance` 的 `export` 存为 markdown），也是进行中会议连续没有发言、被以 `endReason: expired` 关闭的天数。至少 `1` | `30` |
| `retentionDays` | 以下内容保留的天数：已读或已过期的直接消息和广播送达记录、已发出的通知、事件、结束的任务、没有活动的会话（仍被直接消息、广播或广播送达记录引用的，以及仍在参加进行中的会议的，不删）和没再出现的适配器实例。至少 `1` | `7` |

改完文件后重启 host（托盘 **重启**，或重启 `serve` / 服务）。

### 数据和日志

host 把协作数据和文件信息保存在 SQLite 数据库中。备份时请把 `attachments/` 目录和数据库一起保存，才能保留原件。

| 平台 | 数据目录 | 日志目录 |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\n2n-nexus` | `%LOCALAPPDATA%\n2n-nexus\logs` |
| macOS | `~/Library/Application Support/n2n-nexus` | `~/Library/Logs/n2n-nexus` |
| Linux | `$XDG_DATA_HOME/n2n-nexus`（默认 `~/.local/share/n2n-nexus`） | `$XDG_STATE_HOME/n2n-nexus`（默认 `~/.local/state/n2n-nexus`） |

可以通过 `--root <path>` 或 `NEXUS_ROOT` 改数据目录。

```text
<数据目录>/
├── attachments/      # send_file 发送的原件
├── nexus.db          # 模块数据、项目、文档、会议、全局聊天、事件、任务、未读游标、对话和直接消息
├── settings.json     # host 设置（见上）
├── host.lock         # 每个数据目录只运行一个 host
└── tray.lock         # 每个数据目录只运行一个托盘
```

后台服务，以及自己运行 host 时的托盘，把日志写到日志目录的 `host.log`（单个 10 MB，保留 3 个旧文件）；托盘自己的日志写到同一目录的 `tray.log`；`n2n-nexus-host serve` 输出到标准错误。启动时的后台升级检查会把结果写到同一日志目录的 `update.log`。host 删除哪些数据、什么时候删，见[架构说明](ARCHITECTURE_zh.md#清理与保留期)。

n2n-nexus 0.9.0 之前的数据（`~/.n2n-nexus`）不会导入：host 不读取它，也不动它。客户端有自己的文件，其中一部分也在这个文件夹里，装了客户端的每台机器上都有：

| 路径 | 内容 |
| --- | --- |
| `~/.n2n-nexus/chosen-host.json` | 为 `discover` 选定的 host：编号、名字和最近的地址 |
| `~/.n2n-nexus/unreachable-endpoint` | 最近一次没有回应的 host 地址，工具调用在一分钟内不再尝试它 |
| `~/.n2n-nexus/launches/` | 用 `n2n-nexus launch` 启动的工作会话的记录 |
| `~/.local/state/n2n-nexus/claude-wake/` | 把唤醒交给 Claude Code 对话的文件，消息正文被取走前存在这里 |
| `~/.local/state/n2n-nexus/client-update/` | 客户端自动更新的状态：锁、未完成的更新、上次失败的原因 |
| `~/.local/share/n2n-nexus/updates/client-choice`（Windows：`%LOCALAPPDATA%\n2n-nexus\updates\client-choice`） | 客户端是否自动更新 |

除最后一个外，Windows 上的路径相同，`~` 就是 `%USERPROFILE%`。`install` 写进各 AI 客户端配置的内容见[安装说明](INSTALL_zh.md)。

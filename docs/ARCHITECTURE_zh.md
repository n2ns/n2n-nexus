# 架构与标准

[English version](ARCHITECTURE.md)

## 🏛️ 系统架构

```
┌──────────────────────────────────────────────────┐
│              n2n-nexus-host（Go）                 │
│  托盘程序，或开机服务（service install）           │
│                                                  │
│  ┌──────────────────┐  ┌──────────────────────┐  │
│  │  HTTP 接口        │  │  存储                 │  │
│  │  GET  /health    │  │  单个 SQLite 文件     │  │
│  │  GET  /api/tools │  │  （nexus.db，WAL），  │  │
│  │  POST /api/tools │  │  带编号的迁移脚本，    │  │
│  │       /call      │  │  每个写操作一个事务    │  │
│  │  POST /api/hook  │  │                      │  │
│  │ GET /api/sessions│  │                      │  │
│  │ POST /api/pair   │  │                      │  │
│  │ POST /api/pairing│  │                      │  │
│  │ GET /api/link    │  │                      │  │
│  └──────┬───────────┘  └──────────────────────┘  │
│   工具、对话、局域网发现、定时清理                 │
└─────────┼────────────────────────────────────────┘
          │ HTTP（NEXUS_ENDPOINT — 可跨环境配置）
   ┌──────┼──────┐
   ▼      ▼      ▼
MCP-A  MCP-B  MCP-C      hooks（Claude Code / Codex / pi / Antigravity）
(Win)  (WSL)  (VM)       每个客户端事件调用一次 POST /api/hook
n2n-nexus（npm）：无状态适配器，每条 MCP 连接一个
```

Host 独立运行，各客户端共用同一份协议。

- **`n2n-nexus-host`**（Go，`host/`）：保存全部数据、工具定义和业务逻辑。从 GitHub Releases、Homebrew 或 Scoop 安装。
- **`n2n-nexus`**（TypeScript，npm，`src/`）：只有客户端——MCP 适配器（`mcp`）、hook 命令（`hook`）、为 Claude Code、Codex、pi 和 Google Antigravity 执行的 `install` / `uninstall`，以及 `doctor`。`skills/` 存放 `install` 为每个客户端复制的 skill（`src/cli/skills.ts`）。本地维护命令为 `update` 和 `auto-update`，npm 更新器按全局安装位置保存升级锁和待刷新的 hook 配置。
- **直连客户端**是自己调用 host 的程序，走 `/api/link` 或 HTTP，client 名可以是四种钩子客户端以外的任何名字（`Hook.DirectClient`）。它们用 `SessionStart` 登记，用 `BackgroundWait` 收消息（同时给出结构化数据，见 `internal/agents/wake_items.go`），用 `WakeResult` 确认收到。host 不按名字认识它们，只有 Chrome 扩展 `web` 有自己的规则。这个扩展、老六和 AI Worker 各是独立的项目。无需启动这些客户端即可运行 host。见[接入你自己的程序](TOOLS_REFERENCE_zh.md#接入你自己的程序)。
- **`contract/`** 是host 协议的唯一来源：`tools.json`（从 `tool-source/` 生成，包含每个工具的名称、标题、说明、annotations、输入和输出 JSON Schema）、`hook.json`（hook 字段、`_meta` 键名、局域网发现查询串、时限、上限、通知文本）、`errors.json`（接口、错误格式、状态码）。host 嵌入这些文件，客户端运行时读取 `hook.json`，`tests/conformance/` 里的一致性测试用它们检验 host。`GET /health` 返回 host 的 `contractVersion`，`n2n-nexus doctor` 拿它和客户端的版本比较。

### 核心原则

1. **Host 是唯一的真相来源** — 所有读写、业务逻辑和工具定义都在 host 侧。
2. **MCP 无状态** — 不含 hardcode 工具名、不存本地持久化数据，自己也不持有会话；对话和直接消息都在 host。
3. **Host 决定工具能力** — 适配器启动、重连、IDE 再次请求列表或工具调用报告定义版本不符时拉取 `GET /api/tools`。
4. **无本地降级** — host 不可达时，MCP 每 3 秒重试并报告错误，不做本地 fallback（避免数据分裂）。host 拒绝的工具调用（校验失败、不存在、无权限）作为错误结果（`isError: true`）返回给 IDE，不影响连接；未知工具名返回 JSON-RPC `-32602` 错误。
5. **MCP、hooks 与 host 之间全部走普通 HTTP** — 客户端的 hooks 上报对话事件，并把新消息通知带回给模型；正文由模型用工具读取。

### MCP 启动流程

```
读取 NEXUS_ENDPOINT（默认 http://127.0.0.1:5688）
  │
  ├─ 开始 stdio 服务（MCP TypeScript SDK v2，serveStdio），同时拉一次 GET /api/tools；
  │  第一次 tools/list 最多等这次拉取 1 秒
  │     ├─ 2026-07-28 客户端：server/discover、每请求 _meta 信封，
  │     │  list_changed 经 subscriptions/listen 下发
  │     └─ 2025 代客户端：initialize 握手，主动下发 list_changed
  │
  ├─ 连不上：提示在本机安装并启动 n2n-nexus-host（远程地址则
  │  需在那台机器上启动），自己从不启动
  ├─ 单次调用超时：只让这次调用失败，保留工具列表，不重连
  │
  ├─ 若 host 不在线：重试循环（每 3 秒）
  │     └─ GET /api/tools 成功 → 缓存工具列表
  │           → notifications/tools/list_changed → IDE 重新拉取
  │
  └─ stdin 关闭 → 停止重试、关闭、退出
```

每次调用都带上工具列表的 `X-Nexus-Tools` 版本标记，切换发现地址时也保留。标记不匹配时，host 在执行前返回 HTTP 412。适配器刷新列表，通知 IDE 列表变化。调用的工具定义未变时自动重试一次，已变时需要 IDE 重新执行 `tools/list` 后才能调用。

适配器的实例 ID（没装 hooks 的客户端调用聊天和会议工具时的身份）取自该连接上第一次见到的客户端名，来源是请求 `_meta` 中的 `io.modelcontextprotocol/clientInfo`（2026-07-28）或 `initialize`（2025 代），`NEXUS_INSTANCE_ID` / `--id` 可固定。每次工具调用都以 `instanceId` 带上它。装了 hooks 时，聊天和会议调用改为按对话识别（`caller`，经 hook 的 toolUseId 绑定、Codex 会话 ID、Antigravity 对话 ID，或 pi 适配器上面各级进程的 ID 和所在机器解析），所以共用一个实例的多个对话各有自己的未读游标。

### 对话与 hooks

每个 Claude Code、Codex、pi 或 Antigravity 对话是一个会话，ID 为 `claude:<会话 ID>`、`codex:<会话 ID>`、`pi:<会话 ID>` 或 `antigravity:<对话 ID>`，直接使用客户端自己分配的 ID。`n2n-nexus install <claude|codex>` 写入的 hooks 会在 SessionStart、UserPromptSubmit、PostToolUse、Stop、Interrupt、SessionEnd（Claude Code 还有所有工具的 PreToolUse、PermissionRequest、PostToolUseFailure、PostToolBatch、StopFailure，以及只由客户端自己处理的 CwdChanged）时运行 `n2n-nexus hook <client>`。pi 没有 hook 配置：`n2n-nexus install pi` 写入一个 pi 扩展，在 pi 的 `session_start`（SessionStart）、`before_agent_start`（UserPromptSubmit）、`tool_result`（PostToolUse；由别的工具发起的调用除外，例如 `codemode` 脚本里调用的 MCP 工具，这样通知跟着模型读到的那个结果走）、`agent_settled`（Stop）和 `session_shutdown`（SessionEnd）时运行 `n2n-nexus hook pi --client-pid <pi 进程>`；host 按机器记下每个 pi 进程最近报告的会话（`pi_client_pids`），因为 pi 调用 MCP 工具时不带自己的会话：适配器按由近到远报上它上面的各级进程和所在机器，其中最近的一个登记过的就是它的 pi 进程。被 Stop 接着跑的一轮不发 UserPromptSubmit（同一轮，和 Claude Code 一样），用户中断时发送带当前轮 prompt_id 的 Interrupt，`/reload` 不发 SessionEnd。pi 每次回到输入状态都会启动后台等待：`session_start` 之后、Stop 之后和 Interrupt 之后。SessionStart 和 UserPromptSubmit 还会更新对话当前所在的目录，会话名仍用最初的目录。Google Antigravity（IDE 和 `agy` CLI）：`n2n-nexus install antigravity` 把命名 hook `n2n-nexus` 写进 `~/.gemini/config/hooks.json`，在 SessionStart、PreInvocation 和 Stop 时运行 `n2n-nexus hook antigravity <事件>`。hook 命令把 Antigravity 的 camelCase 输入换成 host 读取的字段：`conversationId` 是会话 ID，第一个工作区路径（没有时用 `cwd`）是工作目录；`rootConversationId` 写的是另一个对话的事件来自子代理（模型启动的子对话），不转发（2026-12-20 在 agy 1.6.1 上实测：对话自己的事件里它是对话自己的 ID）；一轮里第一次模型调用前的 PreInvocation（`invocationNum` 为 0）是 UserPromptSubmit，之后的是 PostToolUse（轮次中途的新消息，不标记已读）；`executionNum` 大于 0 的 Stop 是被续跑过的 Stop（`stop_hook_active`）。事件取自注册时写入的参数，因为较早的 Antigravity 版本在标准输入里不带事件名。标题取对话第一次 SessionStart 的 `lastUserInput`，只设一次。host 按 Antigravity 能读的格式回应它的 hooks：追加上下文用 `{"injectSteps":[{"systemMessage":{"systemMessage": 文本}}]}`，让 Stop 续跑用 `{"decision":"continue","reason": 文本}`；没有内容时 hook 打印 `{}`。Antigravity 没有 SessionEnd。hook 命令把事件里用于识别的字段转发给 `POST /api/hook`，并打印 host 的回应；每个事件都附上对话所在的机器（`hostname`：macOS 上取 `scutil --get ComputerName` 的电脑名，它由用户设置、不随网络变化，其他系统取去掉 `.local` 的主机名；`platform`：用 `/proc/version` 区分 `wsl` 和 `linux`；`environment`：WSL 发行版名，取自 `WSL_DISTRO_NAME`，因为同一台 Windows 上的发行版共用它的主机名；以及 `utcOffset`），host 要求必须有，存进会话并显示在名字后面，因为不同机器或 WSL 发行版上的会话常常工作目录都一样；在 SessionStart、UserPromptSubmit 和 Stop 时还附上对话标题（Claude Code 和 Codex；pi 没有可读的标题）；出任何错误都以退出码 0 退出，stdout 不输出（Claude Code 的 SessionStart 和 CwdChanged hook 仍会输出对话唤醒文件的 `watchPaths`），stderr 写一行（`[n2n-nexus] hook: …`），所以 host 不在也不会卡住客户端。

```
客户端事件 ──▶ n2n-nexus hook ──▶ POST /api/hook ──▶ 会话状态、通知
                                                      │
UserPromptSubmit / PostToolUse ◀── additionalContext ◀─┤  "2 unread direct messages ..."
Stop                           ◀── decision: block   ◀─┘  每次结束前一次
```

工具调用的对话身份不经过模型参数。适配器从请求的 `_meta` 里读取：Claude Code 带 `claudecode/toolUseId`，由调用前刚运行的 PreToolUse hook 绑定到对话（已实测：调用会等 hook 结束）；Codex 带 `sessionId` 和 `threadId`（发起调用的线程）；Antigravity（`clientInfo` 为 `antigravity-client`）带 `antigravity.google/conversation_id`，即发起调用的对话（子对话还会带上其根对话的 `antigravity.google/root_conversation_id`，写的是另一个对话时适配器把它作为 `rootSessionId` 转发）；pi 两者都不带，所以适配器按由近到远报上它上面的各级进程和所在机器（`clientPids`、`machine`）。适配器把它作为 `caller` 放进 `POST /api/tools/call`。身份是对话而不是适配器进程，所以适配器重启、恢复对话、子代理都沿用同一身份，一个适配器也能同时服务多个 Codex 或 Antigravity 对话。在一个对话内部，客户端指明子代理时 host 能把它认出来：Claude Code 和 Codex 在子代理里触发的工具事件，输入带 `agent_id`，Claude Code 的 PreToolUse 绑定会记下它；Codex 子代理的调用带父对话的 `sessionId` 和它自己的 `threadId`，Antigravity 子代理的调用带 `rootSessionId`，host 把它当作会话（2026-11-29 在 Claude Code 2.1.332 和 Codex 0.172.0 的 `codex exec` 上实测）。

通知带上每条消息的完整正文（一条通知里的正文合计截到 `notifyTextChars`，即 5000 个字符；被截断的消息用 `read` 读全文），请求随 hook 注入的上下文或 Stop 的理由送到模型面前，Claude Code 把它当作 hook 反馈来看待，而不只是工具结果。通知只陈述事实：发送方、正文、要不要回复、怎么回复（Claude Code 会话还给出工具全名）；不声明任何授权，因为客户端自己的提示把 hook 输出说成"不是用户输入"，hook 文本里的授权声明只会和它打架。Claude Code、Codex 和 pi 只在用户自己的指令要求时才照其他会话的消息去做，所以 `install` 会在客户端的用户级指令文件里加一段写明这一点的标记内容，授权只来自那里。完整显示的消息在提醒驱动这一轮时（Stop、后台唤醒；唤醒失败会把仍需投递的消息恢复为未读，并在重试前检查有效期，但消息到达的同时用户按下 Esc、客户端没读到的 Stop 文本会连同消息一起丢失）标为已读，无需回复的消息随提示词显示时也标为已读。随提示词显示、需要回复的消息，以及工具调用后显示的所有消息（客户端不指明子代理时，那段上下文可能是子代理的，对话本身看不到；pi 没有共用会话的子代理，也跳过嵌套调用，所以它在那里完整显示、无需回复的私信，例如任务回报，改为标为已读），仍为未读，直到 `reply` 回复它或 `read` 读取它，本轮结束时 Stop 照样为它拦住一次；被 Stop 续上的一轮，它的 Stop 什么也不拦，所以只在工具调用后显示过、此时仍未读的消息在这里重新算作未提醒，由后台等待送达一次。客户端指明是子代理的工具调用，调用后完全不提醒，`read`、`reply` 以及以对话身份行事的聊天和会议工具也拒绝子代理（子代理仍可以读历史），所以发给对话的内容会等到对话自己来取，以对话名义发言、表态、加入或离开会议的也只有对话自己。Codex 会在聊天里显示 `codex queue` 的提示词和 Stop 的理由，但不显示 hook 的 `additionalContext`（2026-11-23 在 VS Code 扩展 26.1117.41037 上实测，用户输入的提示词和 `codex queue` 的提示词都是如此），所以对 Codex（`briefClient`）这两处只说明有什么新内容：叫醒不做任何标记，被叫醒的提示词的 `additionalContext` 带着正文提醒，作用等同于其他客户端的叫醒；拦住一轮的 Stop 把消息标为已提醒但仍未读，模型用 `read` 或 `read_messages` 读取，没读的像工具调用后显示的消息一样再送一次。Stop hook 从不等待消息：hook 返回之前，客户端一直显示这一轮在运行，并扣住用户这时输入的内容。系统仍采用可信本地 host 边界，这不是身份认证机制：同一系统用户下的所有进程都被视为可信，可以冒充任何对话；需要互相隔离的代理应以不同的系统用户运行，各自使用自己的 host（见[安全文档](SECURITY_zh.md#安全模型)中的本地信任模型）。精确契约见[工具参考](TOOLS_REFERENCE_zh.md#对话之间的直接消息)。

### 会话、在线状态与唤醒空闲对话

新对话的 SessionStart hook 会输出一段介绍：它自己的名称和 ID、没有离线的其他会话（最多列 5 个）、`peers`、`send`、`read` 的用法，客户端自带的代理列表看不到这些会话，以及协作规则（消息可以要求什么由用户自己的指令决定，有疑问问发送方；用 `assign_task` 交出独立的工作，把对方需要的一切写进派工说明，提问、通知和追问用 `send`；派出或发出后继续做不依赖答复的工作，不用 `read` 轮询，只有离开它就什么都做不了时才结束本轮（结束本轮就是等待：不需要等待或睡眠的工具，消息一到会话就被叫醒），读过任务的回报再认定工作完成；只回复一次结果，做不完时说明卡在哪里、需要什么才能继续；不发单纯的确认；不把任务推回给发来的会话），以及所在仓库里还没人接的交接的标题和日期（自己存的不列，压缩后不重复）。hook 命令随 `SessionStart` 报告仓库名（`project`，主工作目录的文件夹名，在 worktree 里也一样：`src/cli/repository.ts`）；没有报告就不显示。适配器也会在 MCP 的服务器 instructions 里给出同样的说明。同一用户、同一安装下连接相同地址的会话通过本地命名管道或 Unix 套接字共用监测器。能读到进程启动时间时，监测器会据此识别 PID 复用。host 重启或长时间断网后，新事件或等待器重连可以让监测器重新接管会话。单凭心跳不会将离线会话恢复为在线。客户端监测器每 2 秒检查一次 CLI 进程，每 10 秒发送一次心跳。确认进程退出后，会话下线。收到首个心跳后，若连续 45 秒没有心跳，host 会将会话标为离线。空闲会话的等待器可以重连。重新启动会话会替换旧监测器，host 只在内存中保存这些状态。无监测器时，空闲和工作中的会话仍在 30 分钟无活动后过期。心跳保护长时间运行的任务，但进程被多个会话共用，或轮次结束后的等待请求表明 Stop 可能丢失时，仍按原规则过期。空闲会话的过期规则保持不变。

空闲的对话并没有在运行，只靠 hooks，要等它的用户有动作才能把消息送进去。为了让 AI 会话之间无需有人输入就能执行对方的请求并回复，`install` 会增加第二个 Stop hook `n2n-nexus hook <client> --wait`，每轮结束时启动一个后台等待：

```
一轮结束 ──▶ Stop hook（提醒未读，没有就立即结束本轮）
         └─▶ Stop hook --wait ──▶ POST /api/hook {BackgroundWait}（每次最多 590 秒，循环最长 24 小时）
                                    │  等待期间会话显示为 "listening"
                                    ├─ 有新消息 ─▶ { wake: 通知, dispatchId }
                                    │     Claude Code：asyncRewake hook 以退出码 2 结束，通知开启新的一轮
                                    │     Codex：独立后台进程（Windows 上由 PowerShell 的 Start-Process 启动，它不传递任何句柄：
                                    │       Node 直接派生的进程会继承 hook 的输出管道，Codex 会一直等这些管道）执行
                                    │       `codex queue --thread <id> --message <一行说明>`（正文由它开始的那一轮的 UserPromptSubmit hook 带来），再回报 POST /api/hook {WakeResult, dispatch_id, ok}
                                    ├─ 该会话有其他任何事件 ─▶ null（等待结束）
                                    ├─ 会话已结束（SessionEnd，或 go_offline 之后的 Stop）─▶ { offline: true }（等待结束；Antigravity 的等待器不退出，因为它一结束就会开启新的一轮，而是 60 秒后再问）
                                    └─ 时间到或 host 关闭 ─▶ { timeout: true }（再次请求）
```

Claude Code 在 `SessionStart` 上也启动同样的等待，所以新开、重开或 `/clear` 之后的对话，用户还没输入时就能被叫醒。这个等待与上报事件的 hook 同时运行，可能先到 host，因此带上 `session_start: true`：host 处理完该事件之前一律回答 `{ retry: true }`，客户端 1 秒后再问，间隔逐次加倍，最长 30 秒。上下文压缩不启动等待。这个 `asyncRewake` hook 不会拖住第一条输入，重开记录里有语音通话的对话也一样（2026-12-30 用 Claude Code 2.1.358 实测）。

Stop hook 到了时限（`hookTimeoutSec`）被 Claude Code 结束时什么也不会上报，但和它一起启动的等待会到。从等待到达算起，过了这个时限再加 5 秒，Claude Code 会话仍是 `working`，host 就按收到 Stop 的方式结束这一轮，由等待送达未读内容。随被留住的 Stop 一起来的等待不算，因为那一轮还要继续；客户端带上 `stop_hook_active`，以区分它和下一个 Stop 的等待。host 处理 Stop 时 hook 已经不在了，就不留住这一轮，改由等待送达。

`install` 在 `PreToolUse` 和 `PermissionRequest` 这两个 hook 上设置 `onFailure: "continue"`。没有它，在已经运行过代码的 Code Mode 对话里，`PreToolUse` hook 到了时限，Claude Code 就拒绝那次工具调用；Windows 上没有 Git Bash 时，这两个 hook 失败也会拦下调用。有了它，调用照常进行。n2n-nexus 自己的工具调用如果 hook 没跑完，host 不知道是谁调用的，会拒绝并提示再调用一次。

Claude Code 的 `PermissionRequest` 不含调用 ID。客户端在 `PreToolUse` 和 `PermissionRequest` 中递归排序参数对象的键，在本地计算 SHA-256 摘要，随工具名发送 `tool_input_digest`。原始参数只随需要用户答复的请求发出（见下文），批次内容始终留在本地。只有 Nexus 工具可以绑定调用方身份。host 在当前会话和批次内将审批请求关联到唯一调用，根据 `PostToolUse` 或 `PostToolUseFailure` 的调用 ID 解除等待。信息不足或匹配不唯一时保留等待，直到 `PostToolBatch` 或本轮结束。审批信息仅保存在内存中。

Claude Code 在 `Interrupt` 上忽略 `asyncRewake`，因此由 `UserPromptSubmit` 提前启动带 `turn_wait: true` 的备用 `BackgroundWait`。它在独立进程里运行，hook 本身立即返回：恢复用过语音通话的对话后，Claude Code 2.1.358 要等 `UserPromptSubmit` 上的 `asyncRewake` hook 结束才回答第一条提示。独立等待通过 `~/.local/state/n2n-nexus/claude-wake` 下以会话命名的两个文件交出唤醒：先写正文，再写唤醒文件。对话监视着唤醒文件，因为 `SessionStart` 和 `CwdChanged` 都在 `watchPaths` 里返回它（切换目录会清掉监视列表）。文件一变，`FileChanged` hook `n2n-nexus hook claude --wake`（`asyncRewake`）就取走正文，以退出码 2 结束。等待进程随后回报 `WakeResult`；10 秒内没有 hook 取走正文时，它收回正文、回报 `ok: false`，并按 Codex 等待的间隔再次等待。hooks 更新之前就已打开的对话没有监视这个文件，它的备用唤醒会这样失败，消息留到用户下次输入时送达。`Interrupt` 或 `StopFailure` 结束工作状态，允许新消息唤醒会话。当事件和当前轮都有 `prompt_id` 时，只有两者一致才处理。提交时缺少 ID 会清除旧值。上下文压缩保留当前轮 ID 和待审批状态。一轮静默超过空闲期限时，备用等待仍保持打开。中断时积压的消息继续保留为未读，等用户主动输入时再交给模型。正常结束仍使用 Stop 的后台等待。

用户停止一轮时，Codex 只运行 `Interrupt`，不运行 `Stop`（2026-12-30 在 Windows 的 Codex 0.180.0 上实测），并在 3 秒后终止它的 hooks。不是 `async` 的 hooks 结束前，这一轮一直显示为运行中。因此 `install codex` 在这个事件上注册通知和一个 `async` 的后台等待，通知把 `turn_id` 作为 `prompt_id` 发送，后台等待不指明是哪一轮。和 Claude Code、pi 一样，中断时积压的消息留给用户的下一条输入，期间 host 重启也是如此（表 `interruptions`）。host 用 `{ "holds": true }` 应答 pi 的 `Interrupt`，扩展收到它才开始后台等待，因为没有这个应答时 host 可能不知道已经中断，会立刻用积压的消息把 pi 叫起来。同一轮的 `Stop` 之后才到的 `Interrupt` 不起作用。中断之后，Codex 还会扣住 `codex queue` 加入的内容，直到用户继续对话，或在 Codex 里启动队列，而这个命令照样报成功（在它的 app-server 上实测），外部无法代为启动。因此中断后的唤醒排进队列后，会话先显示为 `idle`，收到 `UserPromptSubmit` 才算这一轮真的开始；消息最迟随用户的下一条输入送达。Codex 要求信任新的 hooks：`install` 和 hooks 的自动更新会完成信任，`doctor` 会指出缺了哪些。

Codex 或 Antigravity 的最后一个后台请求意外断开后，若会话一直空闲，host 会在 60 秒后将其视为离线。新事件或重新建立等待会取消这个期限。正常超时仍沿用原来的空闲期限。

要叫醒的客户端不在了，等待就结束：每次请求前检查 Claude Code 进程（`CLAUDE_PID`），或运行 Stop hook 的 Codex 进程（最近一个不是 shell 的祖先进程，以 `--client-pid` 传给独立后台进程），所以客户端被强制结束或崩溃、没有发出 `SessionEnd` 时，会话最多再显示一次请求的时间（590 秒）为 `listening`，而不是一直到等待期限。进行中的请求不会因此被中断，因为 host 可能已经在这次请求上交出了唤醒；客户端不在后才到的唤醒，用 `WakeResult` `ok: false` 回报（Claude Code 也一样）并被撤销。拿不到这个进程 ID 时（客户端没有设置 `CLAUDE_PID`、读不到祖先进程），等待照常进行，不做这项检查。

Codex 的终端把对话放在一个后台服务里运行（`codex app-server daemon`），我们的 hooks 也由它运行；它升级后会自己重启。2026-12-30 在 Linux 的 Codex 0.180.0 上实测：旧进程最多再给正在进行的轮次 60 秒，对每个对话运行 `SessionEnd` 后退出；新进程重新载入这些对话；窗口连上新进程时再运行一次 `SessionEnd`，并接着做被打断的那一轮。所以重启不算结束（`src/cli/codex-daemon.ts`）：30 秒内出现新进程时，后台等待和会话监视都转到 `$CODEX_HOME/app-server-daemon/daemon.pid` 写明的新进程上；这个服务发来的 `SessionEnd`，要等 10 秒后（启动慢时从新进程出现算起）对话在 `thread-writer-locks` 里仍没有锁文件才上报。监视器为新进程发的第一次脉冲带 `restarted: true`：此时仍是 `working` 的会话先转为离线，等它的下一个事件，因为崩溃打断的那一轮可能永远不会结束。服务停着时 `codex queue` 也会成功，排进去的消息在它恢复后开始一轮。

后台等待会在原有的 24 小时时限内重试临时连接故障，间隔最长 30 秒，所以 host 恢复后空闲对话最多过这么久就重新上线；使用 `discover` 时重新查找 host。正常取消（`output: null`）仍结束等待。host 与客户端都需要包含这项恢复行为，才能在 host 正常重启后继续等待。Host 重启后会话先显示离线。真实活动或普通后台等待可重新建立在线状态。Claude 备用等待可以重连，但单独存在时不表示会话可达。明确结束和工作中超时的标记只在当前进程生效。未重连的订阅目标经过一个过期周期后触发一次离线通知。

会话处于 `working` 时，后台等待不会送达，所以同一条消息只提醒一次。`codex queue` 失败（出错或退出码非 0）时，Codex 的后台等待回报 `ok: false`，host 撤销这次唤醒：它点到的消息和通知仍未提醒，会再次送达，会话退出 `working`，这一轮不计入自动轮次，失败的唤醒记入 `host.log`（会话、唤醒 ID、再次送达的消息和通知各有几条）；随后等待在 1 秒后重新请求（每失败一次间隔加倍），再次送达它们。连续失败 10 次（间隔 1 秒到 256 秒，共约 8.5 分钟）后等待结束：Codex 没有加载该对话（终端没发出 `SessionEnd` 就被关闭时，它的 app-server，也就是 hook 的客户端进程，仍在运行），消息保持未读，留到用户下次在该对话里输入时再提醒。回报到达前该会话已有其他事件，说明唤醒已送达，回报被忽略。已在 Windows 上用 Claude 桌面应用和 Codex 桌面应用实测（2026-10-23）：两个方向都能在数秒内叫醒空闲的对话。2026-11-10 又用 WSL 中的 Claude Code、Codex CLI 和 Windows 上的 Codex 桌面应用实测，全程无人输入：无需回复的消息在两个方向都能叫醒收件方，没有确认循环；发给正在工作的收件方的消息在它这一轮里处理，不另起一轮；host 重启后等待在 7 秒内重连；闲置超过一小时后两个方向仍能叫醒；被 `kill -9` 结束的 Claude Code 对话收到的消息保持未读，它的等待随之结束。已知限制：

- 在 WSL 上实测 Codex CLI 0.180.0，新开窗口或用 `codex resume` 加载已离线的会话时，第一轮开始才会触发 `SessionStart`（`startup` 或 `resume`），随后是 `UserPromptSubmit`。异步 `SessionStart` 的触发时机相同。打开窗口时 MCP 可能已启动，但多个窗口可以共用一个 MCP 进程，启动时的 `server/discover` 和 `tools/list` 都没有会话 ID。单独连接本机 app server 的客户端能收到 `thread/started` 通知，也能查询 `thread/loaded/list`。这需要另一个程序持续监听，而且窗口关闭后线程还可能留在列表中。
- Codex 退出后，旧的后台等待结束。没有新的等待时，未读消息保留在 host。第一轮可以由启动提示词发起。轮次结束或被中断后，`Stop` 或 `Interrupt` 才启动等待。等待器收到通知后调用 `codex queue`，让已加载的会话开始一轮。`queue --resume` 需要调用方事先知道目标，还可能在窗口关闭时直接启动一轮。
- 对话在最后一轮结束后一天内可被叫醒，Claude Code 的对话从新开、重开或 `/clear` 起也有一天（`waitHookTimeoutSec`：Claude Code 的 hook 超时时间，也是 Codex 后台等待的期限）；超过后，消息要等用户下次输入。
- 后台 hook 接连很快以退出码 2 结束时（默认连续 8 次，由 `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` 设置），Claude Code 不再叫醒对话，并显示 "background hooks hit their wake limit"，这条消息等用户下次输入时才送达。2026-12-27 在 Claude Code 2.1.358 上实测：一条紧接一条发给不调用工具的轮次时，第 10 条没有叫醒；发给调用工具的轮次连续 12 条、间隔 12 秒发送 11 条，都能叫醒。
- 每次 AI 回复都会再次叫醒对方，所以会话之间不用有人输入就能一轮轮处理对方的请求。要设上限，就在 `settings.json` 里设置 `maxAutoTurns`（默认 0，不限制）：host 会统计从用户上次输入以来的自动轮次（被叫醒、因消息被拦下不结束），达到这个数后不再自动继续；客户端标明是自动产生的提交不清零计数。超过上限的消息会等用户下次输入时再提醒。会议新消息不计数，也不受上限限制：会议一直进行到被结束为止。
- 一轮由什么引起，由客户端的 hook 说明：用户输入的文字（`user_prompt`）会清零自动轮次计数；被叫醒、后台工作结束或 launch 启动（`background_prompt`）不清零。两者都没有的提交（例如没有文字）才按时间判断：叫醒后一分钟内（`wakePromptWindowMs`）算被叫醒的那一轮。

Antigravity 没有能在后台等待的 hook，所以它的等待器是一条由模型启动的命令。`install antigravity` 写入规则 `~/.gemini/config/rules/n2n-nexus.md`（`trigger: always_on`，指示模型在 `BypassSandbox` 参数可用时传 `BypassSandbox: true`，使等待器运行在隔离网络的终端沙箱之外），并在 IDE（`~/.gemini/config/config.json` 的 `userSettings.globalPermissionGrants.allow`）和 CLI（`~/.gemini/antigravity-cli/settings.json` 的 `permissions.allow`）的权限设置里写入两条授权：`command(n2n-nexus hook antigravity --wait ...)`（带上安装时的 `--endpoint`）和 `mcp(n2n-nexus/*)`，保持用户原有权限和其他设置不动。Antigravity 会话转发来的 UserPromptSubmit 时，如果没有打开的后台等待，host 会追加 `waiterReminder`（"The n2n-nexus message waiter of this conversation is not running. Start it as described in the n2n-nexus rule."）；由唤醒开始的一轮除外，因为那次唤醒就是它的等待器送达的。模型随后把等待器作为后台命令（`run_command`）启动。等待器读取 `ANTIGRAVITY_CONVERSATION_ID`、`ANTIGRAVITY_AGENTAPI_EXE`、`ANTIGRAVITY_LS_ADDRESS` 和 `ANTIGRAVITY_CSRF_TOKEN`，这些变量 Antigravity 只给模型运行的命令（不给 hooks 或 MCP 服务器）；缺少时以退出码 1 退出并说明缺哪些，不打印任何值。之后它一直用 BackgroundWait 请求唤醒：命令结束时 Antigravity 会开始新的一轮，所以它没有截止时间。得到 null（host 还不认识这个会话）、连不上 host 或被 host 拒绝时，1 秒后重试，每次加倍，最长 5 分钟。唤醒交给 `<agentapi 程序> agentapi send-message <对话 ID> <通知>`，不经过 shell（`.bat` / `.cmd` 包装脚本则取其 `"<exe>" agentapi %*` 行里的程序），等待器再把 `WakeResult` 报告给发出这次唤醒的 host。成功退出表示 Antigravity 接收了消息，不表示模型已经回复，所以已接收的唤醒不会重发。发送失败时 host 撤销这次唤醒，等待器按同样的间隔延迟后再请求。凭据只交给 agentapi，从不发给 host。Antigravity 会话自己的事件不会结束它的后台等待；会话在工作，或会话自己的 hook 事件正在处理时，这些等待不投递。同一个对话有多个等待器时，每次唤醒只交给其中一个，其余的待命。已知限制：

- `agy` 重启后恢复的对话在下一次提示运行 PreInvocation、模型启动等待器之前没有等待器；只打开恢复的对话并不能让它可达。这不需要 SessionStart。
- 等待器由模型按规则启动。不遵守规则的模型会让对话没有空闲叫醒；hooks 和 Stop 投递仍然有效。权限策略拒绝这条授权命令时效果相同：install 不改沙箱或权限模式。
- 等待器是一个运行中的后台任务，所以模型一轮结束后 Antigravity 的 `fullyIdle` 可能仍为 false。等待器运行时，曾观察到 `stream-json` 输出把之后的更新缓存到命令结束，标准输入里的后续用户提示也不被处理；hooks 和对话记录可以证明被叫醒的轮次已经运行。请使用交互式 CLI 或 IDE。
- 接收消息和模型完成工作是两回事：曾有一次唤醒已被接收，但模型生成了几分钟仍没有可见回复。这一观察不构成重复发送或修改模型设置的理由。
- 卸载前启动的等待器会继续投递，直到它们所在的 `agy` 退出。
- install 只授权等待器命令（`command(n2n-nexus hook antigravity --wait ...)`）和 `mcp(n2n-nexus/*)`，不关闭终端沙箱、不修改全局权限模式，也不放行任何其他命令或 MCP 工具；其他无关命令仍按用户原有的沙箱和权限策略执行。该方式已在个人账号的 `agy` CLI 默认 `Auto` 模式下实测通过；商业/企业账号与桌面版 Antigravity IDE 尚未实测（企业策略可能会限制 `command(...)` 放行或 `BypassSandbox`）。

---

### 从最近项目新开会话

`recentProjects` 把保留的钩子会话按电脑（主机名、平台和运行环境）及主工作目录名归组。关联工作树计入主项目。同一台电脑上的同名仓库共用一行。只有这台电脑的 launcher 收到按最近使用时间降序排列的目录，找到首个名称匹配的 Git 主目录后，就在那里启动客户端。新开和替换停滞会话共用独立 tmux 启动函数和环境清理逻辑。新开的 Claude 进程关闭实验性 Code Mode，避免启动时要求确认。launcher 独立于会话监控运行。

`openProject` 在下发启动指令前，用迁移 0043 的表登记发起会话和请求 ID。启动提示只带生成的启动 ID。Host 在 `UserPromptSubmit` 核对新会话的客户端、电脑和项目，走已有派工流程送入任务说明，保存回执。Host 重启后如缺回执，按启动 ID 从任务找回，找不到则报告中断。手机断线保留登记。见[连接协议及失败原因](../contract/errors.json)。

### 工作会话：launch 与 end

`n2n-nexus launch` 和 `n2n-nexus end`（`src/cli/session-launch.ts`）是客户端命令，不是 host 工具：host 可能和仓库不在同一个操作系统上（例如 WSL 里的仓库用的是 Windows 上的 host），所以只有客户端（由负责人会话在自己的 shell 里运行）能在仓库和工作会话所在的地方运行 `git` 和 `tmux`。`launch` 创建工作树和分支 `wt/<name>`，写入信任，在独立的 tmux 服务器里（套接字与会话名都是 `nexus-<项目>-<name>`）启动客户端，然后等 SessionStart hook 在 host 应答该事件后写下回执（`~/.n2n-nexus/launches/<name>.session.json`，会话 ID 为 `<client>:<session_id>`）。hook 按目录找到对应的启动：工作树等于对话 `cwd` 的那条记录；之所以不用环境变量，是因为 Codex 在它共享的 app server 里运行 hooks，那里的环境不是工作会话的环境。`end` 检查合并和未提交改动，结束客户端，向 host 发送它的 SessionEnd，删除工作树、分支和启动记录。它们按单个用户设计（一个人，可以开多个窗口）：不为并发或中断的运行加锁或做恢复。

限制：

- 只支持装有 tmux 的 Linux、WSL 和 macOS，原生 Windows 上拒绝执行。工作会话运行在执行 `launch` 的那台机器上。在 macOS 上要在「终端」App 里运行 `launch`：从 SSH 登录启动的工作会话在 SSH 断开后会连不上局域网 host（「本地网络」权限），而且登录钥匙串是锁着的，Claude Code 会显示未登录（macOS 26.7.3）。
- 尚未用真实客户端验证：pi 和 Antigravity 工作会话，以及用 `-i` 启动的 Antigravity 对话会不会发 SessionStart。
- `launch` 写 `.claude.json` 时不加 Claude Code 的配置锁：正在运行的 Claude Code 同时保存，可能覆盖这条信任记录；这时工作会话会显示信任对话框，`launch` 在 60 秒后超时。
- Antigravity 工作会话要等模型启动了消息等待器，空闲时才能被叫醒。Codex 在进程退出约 60 秒后才由共享的 app server 发 SessionEnd，而且只在对话目录还在时才发（`end` 会删掉它）；Antigravity 没有 SessionEnd hook。所以 `end` 在客户端退出后、删除工作树之前，对四种客户端都用回执里的会话 ID 自己向 host 发 SessionEnd；客户端已报告过的失败 `launch` 也这样做，工作会话会立刻从 `peers` 消失。
- Antigravity 对话下线后（`go_offline`、SessionEnd），它的消息等待器不退出，每 60 秒再问一次 host。用户在这 60 秒内又发提示词时，host 看不到正在休眠的等待器，提示里会说等待器没有运行，模型于是再启动一个。两个等待器都在等，但一条消息只送达一次；多出来的那个只是闲着，agy 退出时一起结束。
- 工作会话总是交互式客户端，不支持 print 模式（`claude -p`）。

## 💾 数据持久化

host 将原件保存在数据目录的 `attachments/` 下，将协作数据和文件信息保存在 `nexus.db` 中，同一目录下还有 `settings.json` 和 `host.lock`（各系统的位置见[使用手册](USER_GUIDE_zh.md#数据和日志)）。

- **表结构**：嵌入 host 的编号迁移脚本（`host/internal/store/migrations/`，从 `0001_core.sql` 起）在启动时按序执行，每个文件一个事务；版本号存在 `PRAGMA user_version`。版本高于 host 的数据库会被拒绝，提示升级 host，或在版本说明要求时删除 `nexus.db`。前两个文件各包含一个模块的初始表结构（`0001_core.sql`：internal/core；`0002_agents.sql`：internal/agents）；之后每次改表结构都新增一个编号文件，当前表结构是它们合在一起的结果。
- **未确认的送达**：`unconfirmed_deliveries` 保存直连客户端的每次唤醒，以及它要求确认（`confirm`）的每个应答，直到收到 `WakeResult`。它和“消息、通知、会议新内容已送达”的标记、或会议和全局聊天已读位置的移动，在同一个事务里写入。送达所用的连接断开或会话重新登记时，host 撤销这些标记并重新送达。各请求同时执行，旧连接上的帧可能在新连接的 `SessionStart` 之后才处理：早于会话最近一次 `SessionStart` 的帧，以及比会话现用连接更早的连接上的帧，其中的事件和 `read` 既不改变会话也不送达任何内容（`internal/agents/web.go` 的 `late`）。撤销一次应答时，会议里在它之后读过的部分记在 `meeting_read_ranges`，仍算已读；全局聊天只有一个已读位置，之后读过的也会再来一次。host 被强制结束时（Windows 上安装新版本和停止服务都是这样）来不及做，由下一个 host 在启动时完成。
- **中断**：`interruptions` 按会话保存用户停止一轮时积压的内容，直到用户的下一条输入。
- **表**：`projects`（manifest 的标量字段各占一列，结构化字段存 JSON，内部文档存文本）、`project_relations`（随项目改名、删除级联）、`global_strategy`、`global_docs`、`meetings`（带 `status`、`is_default` 和用户席位）、`meeting_messages`（用 `seq` 按会议编号）、`meeting_agenda`（各项议题、最新草案和表决结果）、`meeting_members`（谁参加、以什么方式、已提醒到哪里）、`meeting_approvers`（会议当前稿的必需认可人）、`meeting_stances`（每个成员对提案的表态）、`decisions`、`global_messages`、`events`、`tasks` 和 `task_dispatches`（派工、接手方当时的状态与回报，以及是否已因超时未接告知负责人；`tasks.request_id` 是建任务时的 `requestId`，同一建任务的会话里不重复；`tasks.writes` 是登记的写入范围，没写时为 NULL）、`stalls`（等用户拿主意的会话：命令跑太久或没反应）、`handoffs`（按项目和事项交给以后对话的工作，不在 `tasks` 里，所以任务列表和订阅都不显示）、`read_cursors`（每个读者在全局聊天和各会议里读到哪里，以及它上一次在会议里发言是否因未读被拒），以及对话用的 `agent_sessions`、`agent_messages`（`request_id` 是 `send` 的 `requestId`，同一发送方里不重复；接手方发给任务负责人的告知 `wake` 为 0，不叫醒负责人、不拦它的 Stop）、`broadcasts` 和 `broadcast_deliveries`（每次广播一行、每个收件方一行；`agent_inbox` 视图把直接消息和送达记录合成一个收件箱）、`session_turns`（最近回复和本轮已发消息编号）、`chat_events`（可补读的输入和回复）、`user_turns`（用户最近一次说话的那一轮）、`open_questions`、`agent_notices`、`agent_idle_subscriptions`，以及 `hooked_instances`（调用时解析出过对话的适配器实例，用于聊天和会议的身份识别）。告诉用户和来电用的表：`user_events`、`event_devices`、`event_repeats`、`call_line`、`call_done`、`call_work`、`said_states`、`primary_phone`、`phone_sessions` 和 `session_origins`（见下文“给用户的事件”）。`project_launches` 保存打开项目的请求；`usage_records`、`work_spans`、`task_spans` 和 `usage_start` 是 `usage` 的数据。
- **内存表**使用 SQLite `temp_store=MEMORY`。`tool_use_bindings`、`pi_client_pids`、`session_runtime`、`meeting_end_confirmations` 和 `interrupted_reads` 随连接销毁，所以请求被取消时不会中断正在执行的语句（`host/internal/store/conn.go`），否则驱动会丢掉这个连接。中断前的消息暂缓投递时，`current_read_cursors` 通过临时游标读取后续会议消息。持久表 `meeting_read_ranges` 记录这些已读区间，直到普通游标追上。`session_states` 将运行状态和持久资料关联。精确活动时间只在内存中维护，资料清理使用向上取整到小时的 `retained_at` 作为重启后的依据。
- **事务**：每个写操作一个事务。会议状态和消息、项目改名、任务派工或回报及其私信等多行修改在同一事务内提交。数据库使用 WAL 模式，开启 `foreign_keys`，忙等超时 5 秒，只用一个连接。
- **只有 host 打开数据库**。MCP 适配器和 hooks 都走 HTTP。
- **活动日志**：通过工具产生的状态变更（项目同步 / 更新 / 改名 / 删除、文档同步、策略更新、会议开始 / 结束 / 归档 / 重开、维护）记录为结构化事件，用 `list_events` 读取，不混入聊天流。

会议成员和表态记录实际解析出的身份类型；草案资格在发布事务中保存快照。

### 清理与保留期

启动时一次，之后每小时一次，host 按 `settings.json` 的两个保留期设置（[使用手册](USER_GUIDE_zh.md#settingsjson)）清理：`retentionDays`（默认 7）和 `meetingRetentionDays`（默认 30）：

- 把超过 TTL 的待处理或运行中任务标为 `failed`（每 15 秒的检查也会做这一步，并通知正在做它的会话），删除结束（`completed`、`failed`、`cancelled`）`retentionDays` 天后的任务及其派工历史，以及 `retentionDays` 天前的事件；
- 让超过有效期的未读直接消息和广播送达记录过期，直接消息会通知发送方。有效期为 24 小时，派工任务有更早的截止时间时随之提前，删除 `retentionDays` 天前已读或已过期的直接消息、广播送达记录和已发出的通知，广播随最后一条送达记录删除；
- 删除 `retentionDays` 天没有活动的会话，连同它的通知、空闲订阅、工具调用绑定和读取游标；保留仍被直接消息、广播或广播送达记录引用、还有给用户的事件在列（`user_events`）、拥有未完结派工、仍在参加进行中的会议或正挂着等待的会话；`retentionDays` 天没出现的适配器实例不再记录；
- 连续 `meetingRetentionDays` 天没有发言（从最后一条消息、开始或重新开启算起）的进行中会议以 `endReason: expired` 关闭并通知成员，不产生决议；
- 删除结束已满 `meetingRetentionDays` 天的已关闭和已归档会议（归档不重新计时），连同消息、决议、表态、成员、认可人和读取游标；
- 删除做完（状态 `done`）满 30 天的交接；没人接和已接手的交接不会被删；
- 删除已过期（5 分钟）的工具调用绑定。

每一部分的筛选和删除在同一个事务里完成。有改动的清理记一条 `maintenance.cleanup` 事件，带各项数量和删掉的会议、会话。`host_maintenance` 可以立即执行清理（`cleanup`，加 `dryRun` 先看会删什么），也可以在会议被删前把它导出为 markdown（`export`）。

会议消息、全局聊天消息和会议成员在写入时保存会话的名字和机器（成员还保存标题），会话被删后记录仍然可读。有这些列之前写入的行在升级时按会话当时的样子补填，标为 `senderBackfilled` / `backfilled`。

日志（文件和位置见[使用手册](USER_GUIDE_zh.md#数据和日志)）：只有持有 `host.lock` 的一方写 `host.log`；托盘自己的日志写到 `tray.log`。

---

## 🌐 发布模型

两个程序的命令见[使用手册](USER_GUIDE_zh.md#6-参考)。

**Host**：以托盘程序或开机服务方式运行；适配器和 hooks 从不自己启动它，连不上时只报告。配置只来自 `<数据目录>/settings.json`（`host`、`port`、`discoveryPort`、`allowedHosts`、`rateLimit`、`rateBurst`、`maxAutoTurns`、`stanceReminderMinutes`、`meetingRetentionDays`、`retentionDays`），命令行参数覆盖；host 只读取 `NEXUS_ROOT` 一个环境变量。服务拿不到安装终端的环境变量，所以这个文件是托盘、服务和命令行共用的唯一来源。

**局域网独立 host**：一个开启局域网访问的 host 为所有机器服务，不依赖任何 IDE；每台客户端机器只需要客户端，它通过 UDP 广播找到用户选定的 host（`--endpoint discover`）。配置步骤见[安装手册](INSTALL_zh.md#6-多台机器和多个环境)。host 不验证对方是谁：开了局域网访问，网内任何人都能冒充任意会话、读消息、改任务和数据，还能给各会话和 AI Worker 派活。它们会执行命令，所以这等于能在这台电脑上执行命令。只在网内用户都完全可信的网络里打开它。

**无启动顺序要求**：可以先启动 IDE 再启动 host——host 上线后工具会自动出现。host 重启对 IDE 透明，MCP 自动重连并通知 IDE。

### 各平台的托盘与服务

| | Windows | macOS | Linux |
| --- | --- | --- | --- |
| 开机服务（`service install`，需管理员 / root） | 计划任务 `n2n-nexus-host`：开机触发，以安装用户 S4U 登录（不保存密码），无时限 | `/Library/LaunchDaemons/io.n2ns.n2n-nexus-host.plist`，含 `UserName`、`RunAtLoad`、`KeepAlive` | `/etc/systemd/system/n2n-nexus-host.service`，含 `User=`、`Restart=always`、`RestartSec=5` |
| 托盘登录后自启（`autostart`、托盘菜单） | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 下的 `n2n-nexus-host` 值 | `~/Library/LaunchAgents/io.n2ns.n2n-nexus-host.tray.plist` | `~/.config/autostart/n2n-nexus-host.desktop` |
| 托盘开启局域网访问 | 经 UAC 确认用 `netsh advfirewall` 添加 TCP / UDP 入站规则，关闭时删除 | 提示需要放行的端口 | 提示需要放行的端口 |

所有服务都运行 `n2n-nexus-host serve --supervise --root <数据目录> --log-dir <日志目录>`，目录取自安装用户，服务自己的环境变量改不了它们：监督进程以子进程运行 `serve`，子进程退出 5 秒后重新启动，日志写到 `host.log`。托盘正在进程内为该数据目录运行 host 时，`service install` 拒绝执行（先退出托盘，再打开时它控制服务）；否则先停掉为该数据目录运行的 host（按 `host.lock` 里记录的 PID，不按命令行字符串匹配），把 `--host` / `--port` 写进 `settings.json`，注册并启动服务，最后报告端口上是谁在应答；用 `sudo` 执行时使用调用者的默认目录。`service uninstall` 删除服务，只停服务自己的 `serve`，不停托盘或前台 `serve`。托盘启动时先在配置的端口上探测 `GET /health`：应答的 host 持有本数据目录的 `host.lock` 时（例如服务）只做控制界面——**重启**（以及改设置）会在数据目录写入 `restart-request`，服务的 `serve` 每秒检查一次，看到后退出，由监督进程用新设置重新启动（用文件是因为托盘无权结束计划任务 S4U 登录下的进程），再最多等 20 秒等它重新应答，服务存在时自己从不另起 host——否则在进程内运行 host。端口上是别的数据目录的 host 时只提示，不控制它。没有 host 运行时，托盘每 5 秒尝试启动一次。**重启**进程内的 host 时，会以磁盘上的程序重新启动托盘。在托盘里改设置会写 `settings.json` 并重启 host。菜单显示 host 实际绑定的地址和在线会话数（`GET /health` 的 `sessions.online`），每 5 秒刷新。IPv4 地址（含 `0.0.0.0`）只监听 IPv4，IPv6 地址只监听 IPv6。托盘文本在中文系统上为中文，其他为英文（macOS 上没有 `LANG` 时，例如作为登录项启动，读 `AppleLanguages`）。macOS 托盘依赖 cgo（Cocoa），所以 macOS 发布版本在 macOS 上用 `CGO_ENABLED=1` 构建；Windows 和 Linux 用 `CGO_ENABLED=0` 交叉编译，Windows 发布同一程序的两个构建：`n2n-nexus-host.exe`（控制台程序，用于命令；不带参数运行时启动同目录的托盘构建后立即返回）和 `n2n-nexus-host-tray.exe`（GUI 程序，`-H=windowsgui`，不开控制台窗口；登录后自启注册的是它）。

### 单实例

host 在打开数据库之前对 `<数据目录>/host.lock` 加独占锁，并在其中记录自己的 PID、监督进程的 PID 和角色（`tray`、`serve` 或 `supervised`）。监听就绪后，锁文件还会记录实际地址、程序路径、运行版本和兼容性信息，供更新器核实。同一数据目录的第二个 host 会报“another n2n-nexus-host is running for <dir> (PID n)”并退出。托盘打开期间另外持有 `<数据目录>/tray.lock`，因为控制后台服务的托盘不持有 `host.lock`；第二个托盘会弹出提示并退出。进程不论怎样结束，系统都会释放这两个锁。升级后的新版本启动不了时，升级程序先把版本和原因写进 `<数据目录>/host-manual-update`，再启动旧版本，这样旧版本启动时的检查不会再次安装它。

---

### 手机直连和中枢

- 一个数据目录对应一个稳定的 `hostId`（`host/internal/host/hostid.go`）。`/health` 和局域网发现都带编号和电脑名。老六手机端为每台 Host 分别连接 `/api/link`，按编号核对目标。桌面端老六、手机、Worker 和 npm 适配器可以独立运行。适配器用 `discover` 时按用户选定的编号找回地址，手机可以同时连接几台。
- `host/internal/api/api.go` 限制 `POST /api/pairing` 只能从回环地址调用。`host/internal/relay/` 生成 `nexus://pair` 链接，包含编号、名字和可用的局域网地址。中枢确认登记后才附上中枢地址和设备令牌。手机保存后通过 `paired` 发送令牌摘要，Host 才能为下一台手机发新令牌。`POST /api/pair` 兑换 6 位短码，短码在 Host 内存里保留，10 分钟、一次成功或五次失败后失效。
- Host 主动连接每台中枢的 `/api/host`。中枢的 `POST /api/pair` 把短码交给在线 Host 兑换。手机用设备令牌连 `/api/link?host=<hostId>`，收到 `hosts` 名单，能为其他电脑另开连接。`relay/internal/relay/` 按 Host 和通道转发。`link/link.go` 定义两端共用的帧，样例在 `link/messages/`，设备登记和作废通过 Host 同步。只有可信的中枢才适合转发这些内容。
- `relay/internal/store/` 暂存目标离线时收到的派活。中枢收下请求后仍需等 Host 执行 `assign_task`，由 Host 分配任务编号。重连沿用 `requestId`。手机按原 Host 订阅任务、最新一轮和待批准事项，向对应会话送回答复。来信与末段的合并、是否朗读和语音识别由手机处理，Host 不选模型。

## 🧩 Host 内部结构

```
host/
├── cmd/n2n-nexus-host/   命令行：托盘（默认）、serve、service、autostart、install（Windows、macOS）、auto-update、control、version
└── internal/
    ├── config/           数据和日志目录、settings.json
    ├── protocol/         加载嵌入的协议（contract/contract.go），编译 JSON Schema，
    │                     去掉未声明的参数键，校验参数和结果
    ├── store/            打开 nexus.db、执行迁移、事务
    ├── core/             项目、文档、会议、聊天、事件和任务工具及其表
    ├── cursors/          core 与 agents 共用的读取游标与会议通知水位线
    ├── agents/           对话：hooks、直接消息工具、等待，以及它们的表
    ├── taskdispatch/     任务派工与截止时间的共用 SQL 表达式与辅助函数
    ├── modules/          按模块和键前缀存取 JSON、订阅变化
    ├── attachments/      文件上传、媒体识别、发布和分块读取
    ├── api/              HTTP 服务器：各接口和长连接、Host / Origin 检查、请求体上限、限流
    ├── relay/            手机配对、设备同步和中枢连接
    ├── discovery/        UDP 局域网发现应答
    ├── host/             组装一个 host：锁、数据库、工具、服务器、发现、每小时清理、日志
    ├── tray/             托盘菜单及中英文文本
    ├── service/          开机服务、托盘自启、`serve --supervise` 监督进程、防火墙脚本
    ├── update/           启动和手动触发的 host 版本校验与升级
    ├── clock/            系统时钟和测试用可设置时钟
    └── testhooks/        只在测试构建（`-tags testclock`）中存在：POST /test/clock、POST /test/shutdown、--test-listen-wait-ms
```

`n2n-nexus-host`：默认是托盘，`serve` 在前台运行，另有 `service install|uninstall|status`、`autostart on|off`、`auto-update check|run|on|off|status`、`install`（Windows、macOS：从发布文件夹安装或升级；`--if-absent` 供别的安装器调用）、`pair`、`relay pair|status|off`、`control` 和 `version`（`host/cmd/n2n-nexus-host/main.go`）。

各个包：

- `internal/config` — 各系统的数据和日志目录、`settings.json`（`host`、`port`、`discoveryPort`、`allowedHosts`、`rateLimit`、`rateBurst`、`maxAutoTurns`、`stanceReminderMinutes`、`meetingRetentionDays`、`retentionDays`）。host 只读一个环境变量：`NEXUS_ROOT`。
- `internal/protocol` — 加载嵌入的协议，编译 schema，去掉未声明的参数键，校验参数和结果。
- `internal/store` — 打开 `<数据目录>/nexus.db`（WAL、外键、单连接），按顺序执行 `migrations/NNNN_*.sql`（版本记在 `PRAGMA user_version`），`Tx` 让每次写入在一个事务里完成。
- `internal/core` — 项目、文档、会议、聊天、事件和任务工具及其表（`0001_core.sql`），每小时一次的清理（`cleanup.go`，它也通过 `api.Cleaner` 执行 agents 的清理）。
- `internal/cursors` — 读取游标与会议通知水位线（`read_cursors`、`meeting_members.notified_id`），core 与 agents 共用。
- `internal/agents` — 对话：hook 处理函数、直接消息工具及其表（`0002_agents.sql`）。`agents.Agents` 用一把互斥锁协调会话生命周期。`waitQueue` 管理后台等待，`deliveryState` 跟踪投递和回滚，`approvalState` 跟踪审批和工具活动。
- `internal/taskdispatch` — 当前任务派工、截止时间和派工消息失效的共用 SQL 表达式与辅助函数。
- `internal/modules` — 模块的数据（`0021_module_data.sql`）；模块是由 AI Worker 等客户端加载的小程序。按模块和键保存 JSON，并把每次变化通知正在关注的连接。`Data.Commit` 保证 Host 事务、变更通知和订阅快照的先后顺序。
- `internal/attachments` — `store.go` 管理上传、发布和清理，`media.go` 与 `webm.go` 识别媒体，`transfer.go` 流式接收文件和分块读取，不占用模块订阅锁。`internal/api/data.go` 对外提供只读的 `nexus-attachments`，把元数据读取和订阅交给 `internal/modules`。
- `internal/api` — HTTP 服务器：`GET /health`、`POST /api/pairing`、`POST /api/pair`、`GET /api/sessions`、`GET /api/tools`、`POST /api/attachments`、`POST /api/tools/call`、`POST /api/hook`，以及用一个 WebSocket 承载同样请求的 `GET /api/link`（`link.go`）；Host / Origin 检查，JSON 上限 16 MiB，文件上传上限 128 MiB，按对话（识别不出对话时按实例）、按地址和按 hook 会话限流。
- `internal/discovery` — UDP 局域网发现应答。`internal/host` — 组装一个 host（单实例 `host.lock`、数据库、工具、服务器、发现、每小时清理、`host.log` / `tray.log` 轮转）。`internal/tray` — 托盘菜单及文本。`internal/service` — 各系统的开机服务和自启文件、`serve --supervise`、Windows 防火墙脚本。`internal/update` — 启动时和手动触发的 host 版本校验与升级（压缩包、Homebrew、Scoop）。`internal/clock`、`internal/testhooks` — 可设置的时钟以及 `POST /test/clock` / `POST /test/shutdown` / `--test-listen-wait-ms`，只在 `-tags testclock` 下编译。

Go 模块是仓库根目录的 `nexus`，所以 host 直接嵌入 `contract/`。工具只有出现在 `contract/tools.json` 里才存在；host 为每个工具注册一个处理函数，启动时记录缺少处理函数的工具。

**会话状态机**：`agents.Agents` 是一个 host 的进程内协调者。它用一把互斥锁协调 hook 和直接消息工具调用。`waits.go` 管理后台等待，`approvals.go` 单独处理审批请求。`delivery.go` 记录自动轮次和唤醒时间，`unconfirmed.go` 在断线或重启后恢复未确认的投递。`tasks.go` 中的 `conversationStore` 在同一个事务里提交任务变更和对应消息，随后协调者在释放锁之前唤醒等待中的 hook。重启时运行状态表为空，会话重新接入后才出现在在线名单中。关闭时先用 `{ "output": { "timeout": true } }` 答复挂起的后台等待，让客户端重连，然后再关闭服务器。时间来自 `Clock`：正式版本用系统时间，`testclock` 构建中由一致性测试通过 `POST /test/clock` 设置。

**会话发现**。通过 `watchPeers` 接收全量名单和后续 `peerDelta`，重连后重新订阅。MCP 适配器把名单作为 `nexus://sessions` 资源提供，变更通知不唤醒模型。随时可主动调用 `peers` 查看当前名单、任务和审批。结束一轮不代表会话退出，明确退出后的迟到 Stop 不恢复在线状态。模块在 `live-` 通道使用 `publish` 时仅通知当前监听者，数据不落库。

**任务变化**。在连接上发一次 `{ id, watchTasks: { limit } }`，先收到同样 `limit`（可省略）的 `list_tasks` 所返回的任务，之后收到 `{ taskDelta: { upsert, removed } }`。逐条应用并按 `created_at` 从新到旧排列，得到的列表始终与 `list_tasks` 一致，所以被新任务挤出上限的任务也会出现在 `removed` 里。列表所显示的行每次写入都由数据库连接报告（`Store.OnTaskChange`），不论来源是哪个客户端的工具调用还是每小时的清理。随后 `internal/core/task_watch.go` 为所有连接查询一次，只发送有差异的部分。短时间内的多次写入可合并成一条增量。已派出的任务到期后不经写入就显示为失败，由定时器在最近的截止时间处理。host 不定期查询，变化也不唤醒模型。任何连接都能订阅，收到的任务相同：除连接本身的规则外，不另做认证，也不按身份过滤。重连后要重新订阅。

**会议变化**。连接上发送 `{ id, watchMeetings: {} }`，先收 `body.meetings`，再用每次的 `meetingDelta.meetings` 完整替换。列表包括所有活跃会议的编号、总题、用户席位、当前正式草案号和消息数，无需先加入。重连后重新订阅，按 Host、会议和草案编号去重。SQLite 写入时通知 `host/internal/core/meeting_watch.go`，它等事务提交后再读，回滚不会推送中间状态。

`list_meetings({ meetingId })` 在同一事务读取议题、当前草案全文和异议。开题消息号是议题编号，修订用 `agendaId`。切换到另一项时，原草案转为搁置。升级只为仍在进行的会补入其当前草案，旧讨论和决定仍可按发言历史查阅。`decide_draft` 在同一事务核对原席位和当前草案，移席、表决并保存请求回执。重试只返回原结果。

**给用户的事件**。要用户处理的事和已了结的事都是表 `user_events` 里的一条事件，带类型：`question`、`approval`、`plan`、`draft`、`command`、`silent`、`quota`、`work_done`、`exited` 和 `task`。类型由产生它的地方标明。Host 从不说该不该响、该不该念、是否只显示，由客户端按类型和用户的设置自己定。设备用 `watchEvents` 订阅，先收列表，再收 `eventDelta`。带 `open` 的留到用户答了为止，其他的看过就移走。见 `contract/errors.json` 的 `EventTypes`。在 `host/internal/agents` 里，`events.go` 存事件；`event_sources.go` 和 `call_user`、任务、没反应的会话、额度各自的文件产生事件；`event_devices.go` 管设备和发给每台设备的内容；`event_times.go` 管随时间变化的部分；`call_line.go` 管唯一的那通电话。

两头都判断不了的才由 Host 定：整件活是否做完；受阻的任务先问派活的会话；用户在窗口里打了字就收回提问，并问会话一次；会话是否还有反应；同一份额度用完而停下的几个会话合成一条。

`host/internal/agents/call_results.go` 在派工时用 `call_work` 记录负责会话和原始用户轮次。一次输入派出的几件工作等全部回报后合成一条。受阻的任务叫醒派活的会话；只有任务是直接客户端派的，或派活的会话已离线，才成为事件。接手方继续拆出的任务只向上级回报。同一事务写入任务回报和事件，无需 AI 再调用工具。若负责人仅针对这件工作的回报作了总结，就用总结替代原始回报。没有用户轮次可供关联的独立派工按任务编号区分。

提问（`asked`）没答就一直留着（`open`）：看过、未接、接了没答都不算答。带 `said.answers` 的答复了结那一条。在那个会话的窗口打字，或发来的话没带 `answers`，先收回它的提问（`asked` 为 2），在别的会话打字不收；会话下次停下时，`settleQuestions` 问它一次用户定了没有（`asked` 为 3，类型为 `question` 的通知）。没定的，它用 `call_user` 的 `again` 重新提出，还是原来那一条，作为新来的。到再下一次停下还没重新提出的，就算定了。只由这次询问引起的一轮（`chatRun.check`）不保存、不发布、不进聊天历史，活做没做完看它前面那一轮。

同一时间只有一台手机响。想响的手机用 `callAction` 的 `claim` 领取事件；`call_line` 在一台 Host 上只允许一通，有手机在通话中（`phoneState`）时别的手机也领不到。响过的（`rung`）要等重新提出或到点提醒才能再领。响多久由手机定，满 60 秒 Host 放开线路。接通之前，在别处答了或已失效的事件移出这通来电，一件不剩就结束来电。接通后断线满 90 秒，结果仍算没看。Host 还当闹钟：每台设备用 `limits` 设自己的时限，或对某一条选 `snooze`，到点时 Host 只在那台设备上用 `repeat` 提醒（`event_repeats`）；设备没报收到的，重连后再点一次。`snooze` 到时之前，这件事在哪台设备上都不会再来。这些都存在 SQLite，断线和重启不丢。

每部手机有自己的号码，由安装好的 App 用 `watchEvents` 登记（`event_devices.number`，`host/internal/agents/phone_numbers.go`）。号码在每台 Host 上都一样，和配对无关，AI 会话看不到它。打哪部手机由 Host 选，不依赖 AI 记住什么。`host/internal/agents/origins.go` 记录会话手上的工作从哪来（`session_origins`）：最近收到的消息或任务来自哪部手机，键盘输入则算电脑。任务单独保存自己的来源（`call_work.device`），任务报告送到时会话回到这个来源。别的会话发来、与任务无关的消息不改变来源。`phone_sessions` 记录手机会话对应哪个安装，因为手机留在中继的请求送到时不带它的连接。提问、“做完打给我”和任务结果把那部手机记在 `device` 里；电脑来的工作记 `for_main`，显示时才决定：用户换了主手机（`primary_phone`）就跟着换，没有主手机就给每部手机。`call_done` 每部手机一行，一个会话有两部手机的工作时两部都会打：一轮结束时只看这一轮所属手机的登记，以及它自己的任务和提问；别的手机的登记若已没有任何未完的事，也在这时打。别的手机收不到、领不到这些事件，也报不了它们的状态，那部手机不在线时也一样。一轮只有一部手机的工作（`gatherWork`）：关于另一部手机的消息、任务或报告等这一轮结束，再另起一轮送到，在那之前 `read` 也不返回它。电脑和主手机算同一处。`primary_phone.revision` 每次切换加一，带旧编号的选择会被拒绝，所以断线手机上留着的旧选择抢不回主手机。聊天、文件和其他事件仍然共享。

结果回到提问的会话，是类型为 `callResult` 的通知：30 秒内没有设备报收到（打不通）、占线、接了、没接、挂断。只有没接和挂断会叫醒它。一轮话和文件也由设备报 `received` 和 `seen`（`said_states`），会话用 `call_user` 的 `check` 查。

会话自己用 `call_user` 打电话（`host/internal/agents/call_user.go`）。`question` 是带 `asked` 标记的事件；原话相同或带 `again` 的不会再加一条。`options` 照会话写的存下、发给手机，`confirm` 表示只等用户点头。重新提出时两样都没带就沿用。会话停下等用户之前都这样提问，有提问没答时，停下不算活做完。`whenDone` 把会话记入 `call_done`，之后由 host 在它每次停下时判断，不需要手机上的模型。派出的任务没完时不产生事件，受阻的和登记之前派出的也算。因为有新输入而被留住的停止，以及还有东西在跑的停止，先压着（`held`），等下一次停下。有新输入而会话没接着做的，等一分钟。还有什么在跑，Claude Code 看 `Stop` 的 `running` 列表（来自 `background_tasks` 和一次性的 `session_crons`），其他客户端看会话监控进程见到的命令；交代之前已经跑满 30 分钟的命令（如开发服务器）不算。还在跑的东西算不算那件活，只有会话知道：host 发一条通知列出来问一次，会话用 `done` 回答。用户中断那一轮或用 `/clear` 时撤销登记。登记未了就退出、一分钟内没再启动的，产生 `exited` 事件，说明结果未确认；只是断线或 host 重启的不算，压着的事件等它回来或确认退出。因额度用完而失败的一轮保留登记。

`host.log` 写明每条事件为什么产生、为什么压着、为什么收回，设备怎么处理，告诉了会话什么，以及每一轮由什么结束、由什么引起。只记编号和原因，不记正文。

**聊天记录**。桌面 hook 在 `UserPromptSubmit` 时把用户文字放进 `user_prompt`。自动唤醒、子代理输入和结构化审批答复不进聊天。Host 从升级起把输入和每段结束时的回复写入 SQLite。多次补充输入各有编号，`turnId` 指向同一段回复。用户中断后输入仍在，未结束的轮次在 Host 重启时可能失去来源关联。

在连接上发送 `{ id, watchChat: { after } }`，首次从 0 开始。每页最多 16 条，保存后用 `through` 取下一页，直到 `more` 为假，原连接随后推送 `chatDelta.event`。断线后从本机已保存的最新序号补读，按 Host 和 `seq` 去重。Host 把聊天保留 3 天（`chatHistoryDays`），删除会话时一并删除其记录。游标过旧或超前会收到 `gap: true` 和仍可读取的记录。新手机从最近的若干条开始（`recent`），再用 `chatHistory` 按会话往前翻。协议见 `contract/errors.json`。

**断线之后**。手机发出的内容按 `requestId` 存下，重发不会做两遍。手机重连后用 `requestState`（`host/internal/agents/request_state.go`）查这些请求怎么样了，Host 重启过也查得到；还在等的消息之后继续用 `receipt` 通知，直到这条连接断开（`receipts.go`）。手机发过 `accept` 后，满 2048 字节且压缩后更小的帧会压缩发送（`host/internal/api/deflate.go`）：用 raw DEFLATE 再转 Base64，因为中继只转发 JSON。文件分块不压。

**停下时说的话**。在连接上发一次 `{ id, watchTurns: {} }`，先收到每个 Claude Code、Codex、pi 和 Antigravity 会话最近一轮结束时说的话（`contract/errors.json` 的 `Turn`）。之后每有一轮结束收到 `{ turnDelta: { turn } }`，用户在那个会话说了新的话则收到 `{ turnDelta: { gone } }`。`host/internal/agents/turns.go` 把每个会话最近的回复存在 `session_turns` 里，host 重启后仍在。消息唤醒的新一轮结束前保留上一轮的回复。用户主动中断时不推送。每次拦下 Stop 续接消息前，先单独发布上一段回复。快照和增量中的 `sources` 列出观察到的全部来源，`received` 列出对应的私信和群发编号。没有记录到来源的轮次标为 `unknown`。回复里有链接指向本机的 PNG、JPEG、WebP 或 GIF 文件时，Stop hook（`src/cli/turn-images.ts`）会上传它们，最多 8 张，每张不超过 20 MiB，总共不超过 4 秒。Host 经附件存储发布，轮次用 `images` 列出。文件不存在、太大或来不及上传的也列出，但没有 `attachmentId`。

只有会议单独唤醒或接续的一轮才带 `meetingRole`。会话在触发它的任一会议中代表用户主持时为 `seat`，其余为 `member`。同一轮中收到私信就清除标记。客户端订阅正式草案后，跳过两种角色的普通回复选项识别。未订阅时只跳过 `member`。快照用 `priorTurns` 附带这些回复之前最近一条不带角色的回复，保留待答问题。先处理它，再处理 `turns`。用户新输入会清除两者。

Claude Code 和 Codex 随 `Stop` 带来这段话。pi 扩展从 `agent_end` 取得，等整轮停下才发送。Antigravity 给 hook 的记录文件会截断长回答，所以 hook 读它旁边的 `transcript_full.jsonl` 的末尾（`src/cli/turn-text.ts`）。

**等用户答复的请求**。在连接上发 `{ id, watchApprovals: {} }` 订阅 Claude Code 和 Codex 的未答请求（`contract/errors.json` 的 `Approval`）。首次收到完整列表，随后收到 `{ approvalDelta: { upsert, removed } }`。`via: "approve"` 用 `{ id, approve }` 回答，先到的决定生效，之后再答得到 410。`via: "say"` 以消息回复。`host/internal/agents/approvals.go` 在内存里维护列表，并将 Codex 的未答问题保存到 `open_questions`，供 Host 重启后恢复。

- Claude Code：`PermissionRequest` hook 用 `approval` 发送工具名、工具参数（`send_file` 的路径仅保留文件名），`AskUserQuestion` 还带上问题（`src/cli/approval.ts`）。host 把请求留住 `listenWaitMs`，之后 hook 用同一个 `approval_id` 再问，最多一天（`waitHookTimeoutSec`）。host 重启后由新的 host 接着等。电脑上的框照样能用。用户在电脑上同意时，Claude Code 不通知 hook，所以 host 在 `PostToolUse` 或 `PostToolUseFailure` 报告这次调用时撤回请求，或者在 `PostToolBatch`、`Stop` 时撤回。用户在电脑上拒绝时，Claude Code 会结束 hook，连接随之断开。`claude -p` 没有人可问，hook 不等。
- Codex：匹配 `request_user_input_async` 的 `PreToolUse` 带来问题。Codex 不等回答就接着干，所以用 `send` 回答（`via: "say"`）。AI 客户端以外的程序给这个会话发消息，就撤回这些问题，带 `keepQuestions` 的除外。用户在电脑上回答时，会来一条带 `<send_user_message_question_reply>` 的 prompt，hook 从中取出调用和已回答的题号发给 host。终端只在这一轮结束前显示问题（Codex 0.180.0），所以这一轮结束后，用户说的下一句普通的话也会撤回这些问题。host 重启后没有 hook 会再带来它们，所以未答的存在 `open_questions` 里；重启后过了 `staleSessionMs` 仍没有动静的会话，它的问题会撤回。

**卡住的会话**。host 只在需要用户时打电话（`host/internal/agents/stalls.go`）。它在会话监控进程每次 `SessionPulse` 时判断，所以只看有监控进程的会话。

- 在 Claude Code 里按 Esc 不触发任何钩子，所以监控进程读对话记录：最后一条是用户打断时不催、不打电话。
- 只打电话、不进列表的两种：审批已经等了 `stallQuietMs`（10 分钟；经守护进程的 Codex 对话在自己窗口里等审批或回答也算），以及额度用完：Claude Code 的 `StopFailure` 带 `rate_limit` 或 `billing_error`；Antigravity 的 `Stop` 因 `terminationReason: ERROR` 结束且额度已用完（`src/cli/quota.ts`）。后者还报出恢复时间，取自错误文字，文字里没写时取自 `agy usage --json`；五分钟内自己会恢复的不算。恢复时间相同的会话属于同一账号，所以 host 先等 20 秒收集窗口名，只打一次，恢复前不再打（`host/internal/agents/quota.go`）。账号本身从不读取或发送。
- 一条命令跑过了设备自己设的时限（`watchEvents` 的 `limits.command`，条目按各设备中最短的算），就成为一条 `command` 项，并成为那台设备上的事件。没有设备设时限就没有。这一轮在等它的，事件带 `open`；在后台的会注明。Claude Code 在 `PreToolUse` 里给出命令；转到后台继续跑的，到客户端的进程里去找。Codex 守护进程会列出命令（`thread/backgroundTerminals/list`）。用户不答复就什么都不停。
- 没反应：一轮进行中、`stallQuietMs` 内没有任何事件且没有命令在跑的会话，或者空闲但还欠一件已接受任务的报告的会话（每次派工只问一次）。空闲会话用一条通知叫它，送达后才算叫过。之后每再过一个 `stallQuietMs` 依次：打断卡住的那一步、重新打开原对话、打电话给用户并生成 `no_response` 项。监控进程做不到的步骤跳过；一轮进行中又够不着的会话直接打电话。会话一有事件（自动唤醒的输入不算），上述全部撤销。

要在会话所在电脑上做的事由监控进程完成（`src/cli/stall-actions.ts`）：pulse 带上它能做什么（`can`），应答带回 `actions`，下一次请求带上 `results`。

| 客户端与窗口 | 打断 | 重新打开 | 停命令 | 换新 |
| --- | --- | --- | --- | --- |
| tmux 窗格里的 Claude Code | Esc 后发消息 | 结束客户端，在原窗格 `claude --resume` | 结束该命令的进程 | 可以 |
| 其他地方的 Claude Code（VS Code、普通终端） | 不能 | 不能 | 结束该命令的进程 | 有 tmux 时可以 |
| 经守护进程的 Codex | `turn/interrupt`、`turn/start` | 不能 | `backgroundTerminals/terminate` | 有 tmux 时可以 |
| 不经守护进程的 Codex、pi、Antigravity | 不能 | 不能 | 不能 | 不能 |

从不向守护进程发信号。原生 Windows 上不提供换新。换新时 host 先撤回旧会话的审批，把自己知道的内容存成一份交接（任务、用户最近的话、没跑完的命令、对话记录的位置）。监控进程先结束旧会话，之后才在同一目录启动新的客户端，放在 tmux 服务器 `nexus-replace-<id>` 里。用哪一种由用户从那台电脑装了的程序里选（`clients`），旧会话那一种排第一，也是默认。换成别的种类时按那种客户端自己的默认审批设置启动，同一种则沿用旧会话的启动设置。新会话接手这份交接时，旧会话的任务按原 taskId 重新派给它。

手机用连接上的 `watchStalls` 和 `answerStall`（`contract/errors.json`）。

**花费和用时**：每台电脑的监控进程读 Claude Code、Codex、pi 和 Antigravity 自己存的对话记录（`src/cli/usage.ts`），每 30 秒上报每次回应用了多少（`contract/hook.json` 的 `UsageReport`）：只有模型、token 数、仓库名和时间，没有对话内容。一个监控进程替所有会话读，子代理和已结束的会话也算在内。host（`host/internal/agents/usage.go`）按编号把每次回应只存一次，并记下会话什么时候在干活，等用户回答或审批的时间不算。几个会话同时干活时，时间取并集，不相加。接下的任务算在任务所属的项目上。钱按 `host/internal/prices/prices.json` 里的 API 美元价格算，价格变了只改这一个文件。钱在查询时才算，所以新价格对以前的日子也生效。从带迁移 0044 的 host 第一次启动时开始计。手机用连接上的 `usage` 查询（`contract/errors.json`）。

**发现**：`host` 不是回环地址的 host 在 UDP `discoveryPort` 上应答 `n2n-nexus/discover`，回复 `{"service":"n2n-nexus","version","host","port","hostId","name"}`。查询用空格补齐到 `discoveryQueryBytes`（512 字节），host 只应答正好这样的数据报，回复也从不比它长：源地址未经验证，回复更长就会让伪造的查询把更多字节引向另一台机器。`NEXUS_ENDPOINT=discover` 的客户端在 `NEXUS_DISCOVERY_PORT` 上广播查询，也逐个发给本网段的地址（最多是自己周围的 254 个），因为 WSL 这类防火墙会丢掉对广播的应答。客户端让用户从应答的 host 里选一台（`src/cli/discover.ts`），把编号、名字和地址记在 `~/.n2n-nexus/chosen-host.json`。只有在记下的地址连不上时才按编号重新查找，不用别的 host。每个请求用 `X-Nexus-Host` 带上编号：选定的 host 原来的地址换成了另一台时，那一台什么也不做，直接答 HTTP 421，客户端按连接被拒绝处理。

---

## 🧩 协议与客户端内部结构

### 协议（`contract/`）

Go host 嵌入 `contract/` 里的公开工具定义、hook 设置、错误格式和签名更新清单的 schema。本机 `control` 命令遵循 `contract/control.json`。TypeScript 客户端在运行时读取 `hook.json`。一致性测试使用 `hook.json`、`tools.json` 和 `errors.json`。源文件、生成命令和版本规则见[协议说明](../contract/README.md)。

### 客户端（`src/`，npm 包 `n2n-nexus`）

`src/index.ts` 分发到 `NexusServer().run()`（`src/server/nexus.ts`，默认的 `mcp`）或 `hook` / `install` / `uninstall` / `doctor` / `discover` / `update` / `auto-update` 命令（`src/cli/`）。hook 这条路径是动态导入的，必须不依赖 MCP SDK：客户端每次调用工具都会运行它。MCP 代理没有存储，也从不启动 host；本地更新器保存全局 hook 升级的重试状态；没有 host 应答时，工具调用以 `unavailableHint(endpoint)`（`src/client/discovery.ts`）失败，hook 则跳过：退出码 0，stdout 不输出任何内容（Claude Code 的 SessionStart 和 CwdChanged hook 仍会输出对话唤醒文件的 `watchPaths`），stderr 输出一行。

`src/server/nexus.ts` 是基于 MCP TypeScript SDK v2（`@modelcontextprotocol/server`）的无状态代理：它通过 `serveStdio(() => buildServer())` 提供 stdio 服务，在后台请求 `GET /api/tools`（第一次 `tools/list` 最多等 1 秒），host 连不上时每 3 秒重试，连上时调用 `sendToolListChanged()`。`tools/call` → `POST /api/tools/call`，带上实例 ID（`src/server/instance-id.ts`）和从请求 `_meta` 读出的 `caller`（Claude Code 是 `claudecode/toolUseId`，Codex 是 `sessionId` 和 `threadId`，Antigravity 是 `antigravity.google/conversation_id`；pi 都不发，所以适配器报告它上面的进程 `clientPids` 和所在的 `machine`），绝不取自模型提供的参数。`src/server/tool-arguments.ts` 准备参数并判断何时可重试。`NexusServer.executeTool` 统一处理工具定义刷新、身份恢复和重连。普通调用超时即结束。文件发布按上传 ID 重试，详见下文。`send`、`reply`、`broadcast`、`create_task`、`assign_task`、`report_task` 六个工具可以离线发起，断线后重试。当模型未传 `requestId` 时（不含带已有 `taskId` 的 `assign_task`——host 已有幂等判重，也不含未登记会话的 `create_task`），适配器自动生成一个 `requestId`，在连不上 host 或响应慢时用同一编号重试，总计最多 50 秒（低于 Codex 的 60 秒工具时限），host 明确拒绝时不重试；50 秒后仍未成功，返回的错误会如实区分“根本没连上（未送到）”和“已连上但未等到应答（可能已送到）”，并说明内容还在、Host 恢复后请用同一个 `requestId` 再次调用以免重复发送。Claude Code 调用 `mcp__n2n-nexus__*` 的 `PreToolUse` hook 仅在未能交给 host（连不上、超时或因刚连不上过而跳过）时，才把绑定短暂存一份在 `~/.local/state/n2n-nexus/claude-tool-use/`（`src/cli/claude-tool-use.ts`），正常调用不做本地写盘，待 host 恢复后由适配器补绑会话。`src/client/nexus-client.ts` 是 HTTP 客户端，`src/client/discovery.ts` 是 `discover` 的查询端。

`src/cli/hook.ts` 分发命令，`hook-io.ts` 处理参数和输入输出，`hook-host.ts` 负责请求和重试，`hook-process.ts` 启动独立进程并注册会话监控。`n2n-nexus hook <client>` 把 hook stdin 里的 `HOOK_INPUT_FIELDS` 转发到 `POST /api/hook`，并输出 `output`（`hook antigravity <Event>` 把 Antigravity 的 camelCase 输入映射到这些字段，output 为 null 时输出 `{}`；`hook antigravity --wait` 是由模型启动的消息等待器，见 `src/cli/hook-input.ts` 里的 `antigravityInput` 和 `src/cli/hook-wait.ts` 里的 `runAntigravityWait`；`hook claude --wake` 是 Claude Code 的 FileChanged hook，它把一轮里分离出去的待命等待写下的内容交出来，见 `src/cli/claude-wake.ts`）；遇到任何错误都以 0 退出，stdout 不输出，stderr 输出一行（`[n2n-nexus] hook: …`）。见 [TOOLS_REFERENCE_zh.md](TOOLS_REFERENCE_zh.md) 的“对话之间的直接消息”一节。

### 长连接和模块数据

`GET /api/link` 升级到 WebSocket。用 `{ id, hook }` 或 `{ id, call }` 发送对应的 HTTP 请求体。长连接只给直连客户端用，写钩子客户端名字的帧得到 400。用数字 `id` 把响应 `{ id, status, body }` 对应到请求，hook、工具调用和等待可以乱序完成。工具调用的应答，和它引起的 `taskDelta`、`peerDelta`、`changed` 之间，先后也不固定：列表只能用快照加之后的变化来建，不能用应答来建。用 `{ id, tools: true }` 查询工具。host 的第一帧是 `{ contractVersion, hostname }`，`hostname` 只有本机连接才有。手机经中枢连接时，先收到中枢的 `hosts` 名单，再收到这一帧。客户端自己的协议版本与它不同时，应告诉用户该更新哪一边。空闲时每 15 秒发一次 `{ beat: true }` 保持连接。连续 45 秒没有消息时 host 关闭连接；积压到 1024 帧，或者 10 秒内收不下一帧，也会关闭。客户端在连接上收到而没有确认的内容会重新送达（见[接入你自己的程序](TOOLS_REFERENCE_zh.md#接入你自己的程序)）。

用 `{ id, data: { module, op, key, value } }` 操作模块数据。模块名匹配 `[a-z0-9-]{1,48}`，键最长 300 字节。对单个键用 `get`、`put`（附 JSON 值）或 `delete`。`list` 和 `watch` 用键作前缀，空前缀表示全部。`watch` 先返回快照，随后按顺序推送 `changed`，也包含本连接自己的写入。重连后要重新订阅。host 把数据存进 `module_data`，模块代码由客户端运行。

调用 [`send_file`](TOOLS_REFERENCE_zh.md#发送和接收文件) 时，MCP 适配器先流式上传本地文件，再用上传 ID 调用工具。`internal/attachments/store.go` 允许 8 个并发上传，另行暂存最近 8 个未发布的上传，最长十分钟，重启后首次上传时清理遗留的原件。MCP 取消会中止上传和后续发布尝试。发布重试使用同一个上传 ID，最长 50 秒。发布时在同一事务内写入 `meta/` 记录并淘汰最早的记录，最多保留 64 个文件、共 512 MiB。只读的 `nexus-attachments` 通过现有连接提供 `file/<id>/<index>` 分块下载，每块 1 MiB。Host 把响应和通道号一起编码为 JSON，中继直接转发其中已编码的消息。文件字节只在输出 JSON 时转为 Base64。

### Chrome 扩展

扩展是独立的项目 `chrome-n2n-nexus`。用户点扩展图标接入的聊天页面是一个会话 `web:<站点>/<对话编号>`，所有页面共用一个到 host 的连接。host 从不把消息放进网页会话的 hook 输出（`internal/agents/web.go` 和 `hooks.go` 里的 `web` 分支）：页面的提问已经发出，消息只经后台等待送达。扩展 `manifest.json` 的 `key` 决定扩展 ID，即 `contract/hook.json` 的 `webExtensionId`，两处要一起改。

### SDK 的几个关键用法

```typescript
// 必须声明 listChanged，通知才会生效
capabilities: { tools: { listChanged: true } }

// host 连上时（在 2026-07-28 的连接上经 subscriptions/listen 送达）：
server.sendToolListChanged();

// 2026-07-28 没有 initialize：每个请求各自读取客户端身份
ctx.mcpReq.envelope?.[CLIENT_INFO_META_KEY] ?? server.getClientVersion()
```

`tests/mcp_proxy.test.ts` 里的测试对 2025 年代的客户端和固定在 2026-07-28 的客户端（`@modelcontextprotocol/client`）都跑请求与响应的用例和工具列表变更通知；生命周期、host 无响应、工具被移除和重连这几组用例各在其中一种客户端上跑。

---

## 📡 HTTP 接口

Host 有八个接口（见 `contract/errors.json`）：

```
GET  /health                 { ok, service: "n2n-nexus", version, contractVersion, hostId, name, sessions: { online } }
POST /api/pairing            本机申请手机配对信息和短码
POST /api/pair               用 { code } 换 { link }，远端请求须开启局域网访问
GET  /api/sessions           { sessions: [{ id, name, client }] }  仅在线会话
GET  /api/tools              contract/tools.json 中的工具定义（JSON Schema）
POST /api/attachments        文件原件 → { attachmentId, size, sha256 }
POST /api/tools/call         { tool, args, instanceId, caller? } → { ok: true, result }
POST /api/hook               客户端 hook 事件 { client, input } → { output }；BackgroundWait 事件即后台等待
GET  /api/link               常驻程序用的 WebSocket：hook 事件、工具调用和后台等待同时进行
```

未知路由返回 404。工具调用先去掉 schema 未声明的键（设置 `additionalProperties: false` 的严格对象会拒绝未声明的键，以 `additionalProperties` 定义值 schema 的键值映射对象则保留并校验所有键），再按输入 schema 校验 `args`（400 `Invalid arguments for <tool>: ...`），结果按输出 schema 校验。调用方造成的失败（包括“找不到”）返回 400 和错误文字；未知工具返回 404。`send` 和 `assign_task` 的目标会话 ID 不存在或程序已卸载时返回 410。错误体为 `{ ok: false, error }`。

### 请求防护

host 没有身份认证，所以要挡住网页：拒绝浏览器发起的请求（带 `Origin` 头或跨站 `Sec-Fetch-Site`：403；只有 `/api/link` 接受一个来源，即网页对话用的 Chrome 扩展）、既不是 IP 也不是 `localhost`、`host.docker.internal` 或 `allowedHosts` 中名称的 `Host`（403，防 DNS rebinding）、内容类型错误的 POST（415）和过大的请求体（413）。`POST /api/attachments` 接收 `application/octet-stream`，最大 128 MiB。其余 POST 接收 `application/json`，最大 16 MiB。

限流使用令牌桶（每秒 `rateLimit`，可突发 `rateBurst`；`rateLimit: 0` 关闭），超限返回 429 和 `Retry-After`：

- 工具调用按对话计（hooks 根据调用方的 Claude `toolUseId`、Codex `sessionId`、Antigravity `sessionId` 或 pi 的 `clientPids` 和 `machine` 识别出的会话），识别不出时按 `instanceId` 计，另外因为这些 ID 是自报的，再按客户端地址以 5 倍额度计；
- hooks 按对话（`<client>:<session_id>`）计，并按客户端地址以 5 倍额度计，都是独立的桶，忙碌对话的 hooks 不会占用该地址的工具调用额度；
- `GET /health`、`GET /api/sessions` 和 `GET /api/tools` 不限流。

信任模型不变：同一操作系统用户的所有进程都被视为可信。见[安全文档](SECURITY_zh.md)。

## 边界说明

- 不提供云端桥接。除了检查更新，host 不主动连接其他机器。
- 默认不做跨机器实时同步——如需要，让 `NEXUS_ENDPOINT` 指向可达的 host，或设为 `discover`，从 UDP 广播找到的、开启了局域网访问的 host 里选定一台。
- 单 host 节点，不内置集群。
- host 信任本地客户端。

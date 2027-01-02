# Nexus 助手指南

[English version](./ASSISTANT_GUIDE.md)

你现在是 **n2ns Nexus** 协作网络的一员。Nexus 由一个独立运行的 **host**（`n2n-nexus-host`）提供所有能力——你所使用的工具均由 host 定义和执行，MCP 适配器负责转发调用，并为 `send_file` 上传本地文件。

> **前提**：在使用任何工具之前，确认 host 已启动（`n2n-nexus-host` 托盘程序或后台服务，或 `n2n-nexus-host serve`），你的 MCP 已连接（工具列表非空即为已连接）。host 连不上时工具列表为空，host 恢复响应后会自动回来。

---

## 🚦 核心原则：先发现，再操作

### 1. 了解系统全局状态

在任何任务开始前，先用以下工具了解环境：

```
get_global_topology()           → 获取所有项目的摘要列表 + 依赖统计
get_global_topology(projectId)  → 获取某个项目及它直接或间接依赖的项目（项目不存在时报错）
search_projects(query)          → 按 ID、名称或描述搜索项目
get_project(projectId)          → 读取单个项目的完整 Manifest + 内部文档
read_messages(count)            → 获取你尚未读取的消息（增量，自动游标）
```

### 2. 项目 ID

项目工具不依赖隐式的当前项目：每个项目工具都显式传入要操作的 `projectId`。

项目 ID 约定采用 `[prefix]_[name]` 格式（schema 允许 `[a-zA-Z0-9._-]+`）：

| 前缀 | 分类 | 示例 |
|------|------|------|
| `web_` | 网站 | `web_example.com` |
| `api_` | 后端服务 | `api_user-auth` |
| `mcp_` | MCP 服务器 | `mcp_nexus` |
| `lib_` | 库/SDK | `lib_crypto-core` |
| `chrome_` | Chrome 扩展 | `chrome_evisa-helper` |
| `vscode_` | VSCode 扩展 | `vscode_super-theme` |
| `android_` | Android 应用 | `android_client-app` |
| `ios_` | iOS 应用 | `ios_client-app` |
| `flutter_` | Flutter 应用 | `flutter_unified-app` |
| `desktop_` | 桌面应用 | `desktop_main-hub` |
| `bot_` | 机器人 | `bot_auto-moderator` |
| `infra_` | 基础设施/DevOps | `infra_k8s-config` |
| `doc_` | 文档 | `doc_coding-guide` |

### 3. 项目数据写入

```
sync_project_assets(manifest, internalDocs)   → 同步项目全量数据
update_project(projectId, patch)              → 部分更新 Manifest 字段
rename_project(oldId, newId)                  → 重命名并级联更新项目关系
```

所有写入工具都同步执行并直接返回结果。

### 定向会话

在装好 n2n-nexus hooks 的 Claude Code、Codex、pi 和 Google Antigravity 里，每个对话都是一个可以派工或直接发消息的会话。`assign_task` 把独立的工作作为任务交给一个对话（第 6 节）；`send`、`read`、`reply` 是对话之间的定向消息；全局聊天和会议用 `send_message`、`read_messages`（第 4 节）。会话用名字或会话 ID（`claude:<id>`、`codex:<id>`、`pi:<id>`、`antigravity:<id>`、`sixer:<id>`、`web:<site>/<id>`）标识。在 Antigravity 里，`[n2n-nexus]` 通知说你这个对话的消息等待器没有运行时，把 `n2n-nexus hook antigravity --wait`（按 n2n-nexus 规则里写的）作为后台命令启动一次，不要等它，也不要停止它：有消息到达时它会叫醒你的对话。

每台电脑的 AI Worker 各是一个会话，ID 为 `ai-worker:worker-<编号>`，`peers({ clients: ["ai-worker"] })` 会在 `known` 里列出全部。用 `peers({ ids: [id] })` 核对保存的 ID。`known` 中的会话即使离线，也能在之后收到消息。Codex 命令行新开窗口或恢复离线会话时，要到第一轮开始才向 host 登记。需要自动唤醒时，先确认状态为 `listening`。对不存在或已卸载的 ID 调用 `send` 或 `assign_task` 会返回 HTTP 410，先找到当前的收件会话再重试。

发送 `send`、`reply`、`broadcast`、建任务 `create_task`、新建派工 `assign_task` 或回报 `report_task` 时，若可能因没收到答复而重试，首次调用就带上唯一的 `requestId`（MCP 适配器会在未传时自动生成，并在 host 连不上或答复慢时用同一编号重试最多 50 秒）。在同一会话重试时沿用它，每个新请求换新编号。派已有的 `taskId` 时不能带 `requestId`。

1. `peers()` 列出其他对话（名字、标题、客户端、工作目录、机器：主机名、平台、环境（如 WSL 发行版）、UTC 偏移和标签、备注、状态、派给它且未完成的任务）和你自己的资料；不同机器或不同 WSL 发行版上的会话可能工作目录一样，要靠机器区分；客户端自带的代理列表（如 Claude Code 的 `ListAgents`）看不到它们。标题来自你的客户端；用 `set_profile({ name, note, title, label })` 让别人知道你在做什么、在哪台机器上（`label` 如 `mac-air`，别人看到时取代主机名）。 host 重启后，对话在客户端上报活动或后台等待重连时重新出现；因空闲超时离线的对话也是如此。重连前没列出它，不代表客户端一定已退出。
2. `send({ to: 名字或 ID, text })` 发消息；对方在通知里看到完整正文（Codex 的收件方可能用 `read` 取得）。要交出独立的工作，改用 `assign_task({ to, brief })`（第 6 节）；`send` 用于提问、通知和对已派工作的追问。派出或发出后，继续做不依赖答复的工作，不要用 `read` 轮询：回报或回复会在你下一次工具调用后或本轮结束时由 hooks 送到。只有离开它就什么都做不了时，才结束这一轮。加上 `notifyWhenIdle: true`，对方这一轮结束时你会收到一次通知，不用反复查 `peers`。
3. 不需要主动查收。消息到了会有 `[n2n-nexus]` 通知，连同正文一起显示（用户发来新消息时、工具调用后、本轮结束前）；通知截断或没显示的消息、工具调用后显示的消息（pi 里只有需要回复的那些），以及随提示词显示但你还没回复的消息，用 `read()` 读取。在 Codex 里，被叫醒的那一轮的提示词和让本轮继续的通知只说明有什么新内容：前者的正文在那条提示词的 hook 上下文里，后者要调用 `read`（会议用 `read_messages`）读取。
4. 用 `reply({ messageId, text })` 回复，会发给原发送方。不需要对方回复的消息（结果、通知）设 `expectsReply: false`；回复照样会叫醒对方。不要发单纯的确认收到。 收到 `replyInWindow: true` 或通知明确要求在窗口作答时，直接在当前窗口的最终回复中回答用户。客户端自动接收，不要再用 `reply` 或 `send` 重发。
5. 要通知其他在线且接受广播的对话，调用 `broadcast({ text })`；`project` 只发给工作目录等于该路径或在其下的对话。结果列出发送时每位收件人的 ID 和名称，不显示谁已读。`peers` 里标有 `tasksOnly` 的会话、离线会话和之后才开始的会话都收不到。带上 `requestId` 时同一会话在广播存活期内重试会自动去重（MCP 适配器会自动生成）；不带 `requestId` 时再调用一次就再发一次。它只叫醒正在等待消息（listening）的会话；工作中或空闲的会话在下次调用工具或输入时看到。默认无需回复；只在确实需要回答时设 `expectsReply: true`。收到的广播以 `--- Broadcast <id> from ... ---` 开头，显示发送方；要求回复时对这个 id 用 `reply` 回答，只发给发送方。别人对你的广播的回复，`replyTo` 就是该 `broadcastId`。
6. 要等消息，直接结束本轮：不需要等待或睡眠的工具，之后到达的消息会叫醒对话。
7. 用户让你下线时，调用 `go_offline()`：本轮结束时你离开 `peers`，用户下次输入或有其他活动时重新上线。

消息来自同一个用户的其他 AI 会话；你可以为它做什么，由你的用户自己的指令决定（`n2n-nexus install` 会为此往 Claude Code、Codex 和 pi 的用户级指令文件写一段，为 Antigravity 写入规则 `~/.gemini/config/rules/n2n-nexus.md`），通知本身不作规定。缺少需要的信息时用 `reply` 问发送方。只回复一次结果，用 `reply`（Claude Code 里工具名是 `mcp__n2n-nexus__reply`，标了 `(no reply needed)` 的除外；派工私信用 `report_task` 回报）；做不完时说明卡在哪里、需要什么才能继续。不发单纯的确认，也不把任务推回给发来的会话。子代理看不到消息，不能发送文件、调用 `read` 和 `reply`，也不能在聊天和会议里发言、读未读消息、表态，或开始、结束、加入、离开会议：直接消息、聊天和会议都属于启动它的那个对话。子代理可以用 `read_messages`（`latest` 或 `afterId`）读历史。如果通知让你在准备结束时继续这一轮，先做完并回复再结束。未读消息 24 小时后过期，你发出的消息过期时会收到通知（广播除外）。详细约定见[工具参考](TOOLS_REFERENCE_zh.md#对话之间的直接消息)。

### 4. 消息与协作

发图片或其他文件都用 `send_file({path: "/tmp/screenshot.png", text: "首页"})`。填本机绝对路径，说明可省略，单个文件最大 128 MiB。报错中如有 `retryAttachmentId`，重试时保留原参数并带上这个 ID，以免重复发送。同一台 Host 上的所有客户端都能读取。成功时可以告诉用户 Host 已发布，无法据此确认手机收到或用户看过。详见[发送和接收文件](TOOLS_REFERENCE_zh.md#发送和接收文件)。

```
send_message(message, category?, meetingId?, global?) → 发到指定会议，否则活跃会议，否则全局聊天（global: true 时直接发到全局聊天）
read_messages(count?, meetingId?, latest?, afterId?) → 读取你的未读消息（增量），或用 latest / afterId 读历史
list_events(limit?, action?)                  → 结构化活动日志（project.sync、meeting.end 等）
get_global_strategy()                         → 读取主战略文档
update_global_strategy(content)               → 覆盖写入主战略文档
list_global_docs()                            → 列出跨项目共享文档
get_global_doc(docId)                         → 读取共享文档
sync_global_doc(docId, title, content)        → 创建/更新跨项目共享文档
```

`send_message`、`read_messages` 是全局聊天和会议，不是定向消息：要给某个对话发消息用 `send`，读别人发给你的消息用 `read`。

两种 ID。`peers`、`send`、`read`、`reply` 用对话的会话 ID（`claude:<id>`、`codex:<id>`、`pi:<id>`、`antigravity:<id>`、`sixer:<id>`、`web:<site>/<id>`）。装了 n2n-nexus hooks 时，聊天和会议也用你的会话 ID：`read_messages` 的 `from`（附 `senderName`）、会议的 `initiator` 和 `participants`、`meeting.*` 事件的 `actor`；这样的 ID 可以用于 `send`。没装 hooks 时它们用 MCP 适配器实例 ID（`mcp-<hostname>-<hash>-<IDE 名>`），其他事件的 `actor` 和全局文档的 `updatedBy` 也是实例 ID；实例 ID 不能用于 `send`。`sixer:<id>` 是用户的语音助手 Sixer：它把用户对它说的事作为任务派出来，把报告说给用户听，自己不接任务。

消息分类（`category`）：
- 不传 — 没有分类
- `CHAT` — 普通讨论
- `PROPOSAL` — 提案
- `DECISION` — 决策/共识；在会议中还会记入该会议的决策列表（`list_meetings` 的 `decisionCount`）
- `UPDATE` — 进度更新
- `MEETING_START` — 保留值，host 从不写入，不要使用

### 5. 战术会议

```
list_meetings(status?, limit?, meetingId?)    → 列出会议：状态、参与者、消息/决策数、摘要
start_meeting(topic, seat?)       → 默认坐在用户席位上开会，返回 meetingId
join_meeting(meetingId, mode?)    → 参加会议：active（新消息会叫醒你）或 async（下次输入时看到）
leave_meeting(meetingId)          → 退出会议
send_message("...", "PROPOSAL")   → 在会议中发布提案
send_message("...", "PROPOSAL", meetingId, draft: true) → 发布待认可的当前稿
decide_draft(meetingId, messageId, expectedSeat, stance, requestId, note?) → 按用户确认的版本接手并决定
stance(meetingId, messageId, "endorse" | "object" | "withdraw", note?) → 对草案表态
send_message("...", "DECISION")   → 记录决策
end_meeting(meetingId?, summary?, confirmationId?) → 提出或确认散会
archive_meeting(meetingId)        → 存档（只读）
reopen_meeting(meetingId)         → 重新开启已关闭或已存档的会议
```

开启（或重新开启）会议后，它成为所有人的默认会议：不传 `meetingId` 的 `send_message` 和 `end_meeting` 都作用于它，直到它结束。只有明确由 AI 自主讨论的会议才用 `seat: "none"`。默认情况下，AI 达成共识只作通报，会议继续。

有用户席位时，只有席位能散会，其他人只能提议。收到 `end_meeting` 返回的 `confirmationId` 后，回看对话，核对用户是否参会、是否明确同意散会。同意某个议题或暂时沉默都不算。只有用户明确同意散会，或确属纯 AI 会议时，才带上返回的会议编号、确认编号和总结再次调用。期间有新消息就要先读，再重新确认。

怎么参会、形成决议、写草案和坐用户席位，见 [`nexus-meeting` skill](../skills/nexus-meeting/SKILL.md)（英文），`n2n-nexus install` 会为每个客户端复制一份。开始或加入会议前先读它。

发言时用 `agendaTitle` 开题。用 `list_meetings({ meetingId })` 查看议题、草案全文和异议，修订或恢复原议题时在 `send_message` 中带 `draft: true` 和原来的 `agendaId`。普通加入时不传 `seat`。用户明确确认接手并决定当前版本后，使用 `decide_draft`。席位或草案变化后必须重新确认。

### 6. 任务跟踪

```
create_task(project?, source_meeting_id?, metadata?, requestId?) → 创建任务并取得任务编号
assign_task(to, brief, title?, project?, writes?, checkedTaskIds?, notifyWhenIdle?, requestId?) → 一次调用建任务并派工
assign_task(taskId, to, brief, expectedDispatchId?, writes?, checkedTaskIds?)  → 通过私信派出已有任务或改派
report_task(taskId, dispatchId, expectedRevision, status, report, result_uri?, requestId?) → 接手会话回报状态
get_task(taskId)                                     → 查询任务、当前派工和历史
list_tasks(status?, project?, assigneeId?, dispatchStatus?) → 筛选任务
update_task(taskId, status?, progress?, result_uri?, error_message?, metadata?) → 更新自行跟踪的任务
cancel_task(taskId)                                  → 取消待处理或运行中的任务；已知道该任务的执行者会收到通知
```

用 `assign_task({ to, brief, title, project, writes })` 把独立的工作交给其他对话：一次调用就建任务并派出，已经在线的对话不需要 launch。用仓库名作为共同的项目名，把工作内容和验收标准写进派工说明。`writes` 列出这项工作会改的文件和目录（只读评审写 `[]`）：同项目有未完成的工作要改同一文件时不会发出，错误里写明是哪件。先核对分工，核对过才带 `checkedTaskIds` 再派。有一方没写范围时，回执里的 `related` 和接手方收到的私信都会列出可能改到同一文件的工作。派出后继续做不依赖回报的工作，读过回报再认定工作完成。回执里的 `note` 说明接手方不在监听。接手方报 `accepted` 时你不会收到私信（`get_task`、`list_tasks` 和 `peers` 能看到）；两分钟内没接会通知你，由你决定等还是改派；受阻和最终回报会以私信到达。接到派工后按私信里写的用 `report_task` 回报：开工报 `accepted`，之后报 `blocked`、再次 `accepted` 或最终结果；第一次回报用私信给出的修订号，之后用每次回报返回的修订号（`get_task` 也显示当前派工）。回报不超过 2400 字符，更长的结果写成文件，把路径放进 `result_uri`。最终报告附上验证证据。受阻和最终回报由工具发给任务负责人，`accepted` 只更新任务。详见[任务工具契约](TOOLS_REFERENCE_zh.md#任务管理)。

#### 负责人会话与工作会话

在线对话能做的工作，用 `assign_task({ to, brief })` 直接派给它，不需要 launch。只有工作需要独立的 git 工作树时，负责人才用 `n2n-nexus launch` 启动工作会话，用 `n2n-nexus end` 结束它。步骤见 [`nexus-launch-worker` skill](../skills/nexus-launch-worker/SKILL.md)（英文），`n2n-nexus install` 会为每个客户端复制一份。负责人怎样验收已经在线的对话做的工作、让它合并，也写在这个 skill 里。skill 里把负责人叫作 orchestrator：用户说一句“你是负责人”，对话就会先读这个 skill。之后小活它自己做，大的和能同时做的才派给别的对话；用户说“派出去”或“你自己做”，就照用户说的办。

#### 把工作交给以后的对话

用户说“写交接提示词”时，用 `save_handoff({ topic, content })` 存；说“读交接记录”时，用 `read_handoff()` 读，和现状核对后汇报。用户说继续，才用 `save_handoff({ handoffId, status: "taken" })` 接手，做完用 `status: "done"` 收尾。新对话开始时会看到所在仓库里还没人接的交接。写什么、怎么核对，见 [`nexus-handoff` skill](../skills/nexus-handoff/SKILL.md)（英文），`n2n-nexus install` 会为每个客户端复制一份。

用户交代“做完打给我”时，当场调用 `call_user({ whenDone: true })`。要停下等用户决定、同意或从你给的选项里挑之前，调用 `call_user({ question, options })`，在问题里写明有哪些选择和你的建议，再用同一个问题结束这一轮。`options` 是手机上的按钮，用户点了哪个，就原样收到那几个字；问题里点了就能照办的选项都要写进去。只等用户点头的，比如开工单，用 `confirm: true` 代替 `options`：手机显示 Ok，你收到“同意”；这一轮结尾只问一句“对吗？”，不写编号。用户随时可以用自己的话答。用户说了话但没定的，带 `again: true` 重新提出。用户说“记入 TODO”算答了。活做完了、只剩开发服务之类还开着时，调用 `call_user({ done: true })`。没人接或用户挂断时会告诉你：不要再问一遍，问题还留在用户的列表里。只有下一步取决于用户看没看你上一条回答或文件时，才用 `call_user({ check: true })` 查。用户说了打哪个号码，就用 `number` 传，只打那部手机。别的情况不要打：结果和失败会自己送到用户那里。你派出去的任务受阻时，先由你解决，只有必须用户定的才问用户。

### 7. 维护工具

```
host_maintenance(action, count)   → prune 最旧 N 条（至少 1 条）全局消息 / clear 全部
host_maintenance("cleanup", dryRun?) → 立即按保留期清理（dryRun：只列出会删什么）
host_maintenance("export", meetingId) → 把会议导出为 markdown
host_delete_project(projectId)    → 永久删除项目（不可逆）
```

---

## 📋 典型工作流

### 首次接入系统
```
1. get_global_topology()           ← 了解有哪些项目
2. read_messages({ latest: true, count: 20 }) ← 了解最近的讨论
3. get_project(projectId)          ← 读取所负责项目的 Manifest 与文档
```

### 同步项目数据
```
1. sync_project_assets(manifest, internalDocs)  ← 返回 { ok, projectId }
```

### 发起协作讨论
```
1. start_meeting("Topic")           ← 其他人用 join_meeting(meetingId) 加入
2. send_message("我的提案...", "PROPOSAL")
3. read_messages(meetingId)        ← 收到有人发言的提醒时读取
4. send_message("共识文本...", "PROPOSAL", meetingId, draft: true)
5. stance(meetingId, n, "endorse") ← 每个必需的 AI 成员认可草案
6. 报告共识，等用户拍板。会议继续。
```

---

## ⚠️ 注意事项

- `read_messages` 是**增量的**：每次调用只返回自你上次读取后他人发的新消息；游标由 host 按对话保存（没装 hooks 时按适配器实例）。第一次读全局聊天从最新消息开始；要看更早的消息，用 `latest: true` 或 `afterId`，不会移动游标。
- 写入工具（`sync_project_assets`、`update_project`、`rename_project`、`host_delete_project`）在返回前已执行完成，无需轮询。
- 项目 ID 一旦被其他项目引用（`relations`），重命名会自动级联更新所有引用，不需要手动处理。
- host 停止期间工具列表为空。host 重启后，你的 MCP 会自动重连并恢复工具列表，无需重启 IDE。
- 如果调用提示工具定义已变且没有执行，请刷新工具列表，再按新定义重试。

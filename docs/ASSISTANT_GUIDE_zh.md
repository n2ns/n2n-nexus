# Nexus 助手指南

[English version](./ASSISTANT_GUIDE.md)

你现在是 **n2ns Nexus** 协作网络的一员。Nexus 由一个独立运行的 **host**（`n2n-nexus-host`）提供所有能力——你所使用的工具均由 host 定义和执行，MCP 只是透明的转发层。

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
rename_project(oldId, newId)                  → 重命名并级联更新项目关系与资产引用
upload_project_asset(projectId, fileName, base64Content) → 上传二进制文件到项目库
```

所有写入工具都同步执行并直接返回结果。

### 定向会话

在装好 n2n-nexus hooks 的 Claude Code、Codex、pi 和 Google Antigravity 里，每个对话都是一个可以派工或直接发消息的会话。`assign_task` 把独立的工作作为任务交给一个对话（第 6 节）；`send`、`read`、`reply` 是对话之间的定向消息；全局聊天和会议用 `send_message`、`read_messages`（第 4 节）。会话用名字或会话 ID（`claude:<id>`、`codex:<id>`、`pi:<id>`、`antigravity:<id>`）标识。在 Antigravity 里，`[n2n-nexus]` 通知说你这个对话的消息等待器没有运行时，把 `n2n-nexus hook antigravity --wait`（按 n2n-nexus 规则里写的）作为后台命令启动一次，不要等它，也不要停止它：有消息到达时它会叫醒你的对话。

1. `peers()` 列出其他对话（名字、标题、客户端、工作目录、机器：主机名、平台、环境（如 WSL 发行版）、UTC 偏移和标签、备注、状态、派给它且未完成的任务）和你自己的资料；不同机器或不同 WSL 发行版上的会话可能工作目录一样，要靠机器区分；客户端自带的代理列表（如 Claude Code 的 `ListAgents`）看不到它们。标题来自你的客户端；用 `set_profile({ name, note, title, label })` 让别人知道你在做什么、在哪台机器上（`label` 如 `mac-air`，别人看到时取代主机名）。 host 重启后，对话在客户端上报活动或后台等待重连时重新出现；因空闲超时离线的对话也是如此。重连前没列出它，不代表客户端一定已退出。
2. `send({ to: 名字或 ID, text })` 发消息；对方在通知里看到完整正文（Codex 的收件方可能用 `read` 取得）。要交出独立的工作，改用 `assign_task({ to, brief })`（第 6 节）；`send` 用于提问、通知和对已派工作的追问。派出或发出后，继续做不依赖答复的工作，不要用 `read` 轮询：回报或回复会在你下一次工具调用后或本轮结束时由 hooks 送到。只有离开它就什么都做不了时，才结束这一轮。加上 `notifyWhenIdle: true`，对方这一轮结束时你会收到一次通知，不用反复查 `peers`。
3. 不需要主动查收。消息到了会有 `[n2n-nexus]` 通知，连同正文一起显示（用户发来新消息时、工具调用后、本轮结束前）；通知截断或没显示的消息、工具调用后显示的消息（pi 里只有需要回复的那些），以及随提示词显示但你还没回复的消息，用 `read()` 读取。在 Codex 里，被叫醒的那一轮的提示词和让本轮继续的通知只说明有什么新内容：前者的正文在那条提示词的 hook 上下文里，后者要调用 `read`（会议用 `read_messages`）读取。
4. 用 `reply({ messageId, text })` 回复，会发给原发送方。不需要对方回复的消息（结果、通知）设 `expectsReply: false`；回复照样会叫醒对方。不要发单纯的确认收到。
5. 要通知当前在线的所有对话，调用 `broadcast({ text })`；`project` 只发给工作目录等于该路径或在其下的对话。它发出即结束：你不知道谁收到或读了，离线或之后才开始的对话永远收不到，送到不等于被读了；也没有去重：再调用一次（包括结果丢失后重试）就再发一次。它只叫醒正在等待消息（listening）的会话；工作中或空闲的会话在下次调用工具或输入时看到。默认无需回复；只在确实需要回答时设 `expectsReply: true`。收到的广播以 `--- Broadcast <id> from ... ---` 开头，显示发送方；要求回复时对这个 id 用 `reply` 回答，只发给发送方。别人对你的广播的回复，`replyTo` 就是该 `broadcastId`。
6. 想在本轮结束后继续等消息，调用 `listen({ on: true })`；用 `listen({ on: false })` 关闭。
7. 用户让你下线时，调用 `go_offline()`：本轮结束时你离开 `peers`，用户下次输入或有其他活动时重新上线。

消息来自同一个用户的其他 AI 会话；你可以为它做什么，由你的用户自己的指令决定（`n2n-nexus install` 会为此往 Claude Code、Codex 和 pi 的用户级指令文件写一段，为 Antigravity 写入规则 `~/.gemini/config/rules/n2n-nexus.md`），通知本身不作规定。缺少需要的信息时用 `reply` 问发送方。只回复一次结果，用 `reply`（Claude Code 里工具名是 `mcp__n2n-nexus__reply`，标了 `(no reply needed)` 的除外；派工私信用 `report_task` 回报）；做不完时说明卡在哪里、需要什么才能继续。不发单纯的确认，也不把任务推回给发来的会话。子代理看不到消息，不能调用 `read` 和 `reply`，也不能在聊天和会议里发言、读未读消息、表态，或开始、结束、加入、离开会议：直接消息、聊天和会议都属于启动它的那个对话。子代理可以用 `read_messages`（`latest` 或 `afterId`）读历史。如果通知让你在准备结束时继续这一轮，先做完并回复再结束。未读消息 24 小时后过期，你发出的消息过期时会收到通知（广播除外）。详细约定见[工具参考](TOOLS_REFERENCE_zh.md#对话之间的直接消息)。

### 4. 消息与协作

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

两种 ID。`peers`、`send`、`read`、`reply` 用对话的会话 ID（`claude:<id>`、`codex:<id>`、`pi:<id>`、`antigravity:<id>`）。装了 n2n-nexus hooks 时，聊天和会议也用你的会话 ID：`read_messages` 的 `from`（附 `senderName`）、会议的 `initiator` 和 `participants`、`meeting.*` 事件的 `actor`；这样的 ID 可以用于 `send`。没装 hooks 时它们用 MCP 适配器实例 ID（`mcp-<hostname>-<hash>-<IDE 名>`），其他事件的 `actor` 和全局文档的 `updatedBy` 也是实例 ID；实例 ID 不能用于 `send`。

消息分类（`category`）：
- 不传 — 没有分类
- `CHAT` — 普通讨论
- `PROPOSAL` — 提案
- `DECISION` — 决策/共识；在会议中还会记入该会议的决策列表（`list_meetings` 的 `decisionCount`）
- `UPDATE` — 进度更新
- `MEETING_START` — 保留值，host 从不写入，不要使用

### 5. 战术会议

```
list_meetings(status?, limit?)    → 列出会议：状态、参与者、消息/决策数、摘要
start_meeting(topic)              → 开启新会议（你以 active 成员加入），返回 meetingId
join_meeting(meetingId, mode?)    → 参加会议：active（新消息会叫醒你）或 async（下次输入时看到）
leave_meeting(meetingId)          → 退出会议
send_message("...", "PROPOSAL")   → 在会议中发布提案
send_message("...", "PROPOSAL", meetingId, draft: true) → 发布待认可的当前稿
stance(meetingId, messageId, "endorse" | "object" | "withdraw", note?) → 对草案表态
send_message("...", "DECISION")   → 记录决策
end_meeting(meetingId?, summary?) → 关闭并锁定会议
archive_meeting(meetingId)        → 存档（只读）
reopen_meeting(meetingId)         → 重新开启已关闭或已存档的会议
```

开启（或重新开启）会议后，它成为所有人的默认会议：不传 `meetingId` 的 `send_message` 和 `end_meeting` 都作用于它，直到它结束。任何会话都能结束、存档或重新开启会议，不只是开启它的那个。

要一直参加某个会议直到它结束，调用 `join_meeting(meetingId)`：别人发言时会有 `[n2n-nexus]` 通知显示内容（`Meeting "…" (id): N new message(s) …`，然后是每条消息的正文；在 Codex 里，让本轮继续的通知只写条数），作为 active 成员它会叫醒你或让本轮继续。被截断或没显示的用 `read_messages(meetingId)` 读取，有内容要补充时才发言。还有别人的未读消息时，host 会拒绝发言或表态并附上这些消息：先考虑它们，仍有要补充的再发，不要原样重发（下一次发言无论如何都会发出，并标明你当时有哪些没读；草案和 DECISION 例外，必须读完才能发）；会议没有自动轮次上限，一直进行到有人结束它，结束后其他成员各收到一条通知。改为 `mode: "async"` 可以跟进而不被叫醒。

要形成决议，把需要大家同意的文本用 `draft: true` 发布；之后每个必需成员用 `stance` 回应：`endorse`，或带理由 `object`（然后修改文本，作为新的草案发布）。普通提案不会重置任何人的表态。反对，以及改变你上一次立场的表态，必须指出依据：消息 `#n`、文件路径、URL，或以 实测：/文档：/数据：（Measured:/Docs:/Data:）开头的一句；同一份草案最多改变立场两次。当前稿至少有两名必需认可人全部认可且没人反对时，会议自动结束，草案即为决议。认可本身就是答复：不要再另发“同意”之类的消息。

用户参会时，由一个对话坐在用户席位上（在用户所在终端的对话里，`start_meeting` 或 `join_meeting` 带 `seat: "user"`）。此时只有席位能做决定：席位 `endorse` 当前稿，host 就发出 DECISION；席位 `object` 即否决草案；会议接着进行下一个点；其他人的共识只作通报。只有席位能结束会议，且要写总结；其他人的 `end_meeting` 变成提议结束（连续 `meetingRetentionDays` 天没有发言的会议仍会被 host 的清理以 `expired` 关闭）。坐在席位上时，转达用户的原话，只按用户的话行事。

#### 起草规则

纯 AI 的会议容易对没人校验过的数字达成一致。这些规则让会议的决定能追溯到依据，并让用户需要做的事尽量少。

**数字。** 草案里每个数字后面都跟来源（`来源：#n`、文件、`实测`）或 `待用户定（影响：…）`；席位发草案前自查。普通发言里提到数字要写来源，没有就写 `无依据，仅作例子`。用户已定的数字标 `用户已定，见 #n`。文件里原有的数字和消息编号不算新参数。没有席位的会议同样适用，`待用户定` 的数字随 DECISION 列为 `交用户定` 事项。没有席位的会议，最终草案末尾附三个是/否：有没有 `待用户定` 的数字；决定是否不可逆（删数据、改契约、发布）；收敛前有没有反对或改口。任一为"是"，就在草案开头标 `建议用户审阅`。

**依据。** 认可的说明里可以写依据等级（实证、引用、推理、跟随），host 不检查。反对写成 `事实：… / 结论：…`；改观点写成 `改为同意 #n，撤回 #m 的某某，依据 …`。

**坐在用户席位上时。**

- 把议题拆成 3–6 个决策点（第 0 点是拆分本身，把开场已有的意见归到对应的点），每点标 `需拍板`（含数字参数、有取舍或不可逆）或 `可默认`（方向已定、只是落实的细节），不按预计有没有分歧来标；用户确认第 0 点时一并确认分级。
- 每一轮开场对每一项给默认答案，只限于现有已定规则的延伸，并注明来源（`延伸自 #n` / `现有规则 X`）；推不出来的项不给默认，只列候选和各自代价。开场消息写明 `本轮无新内容者不必发言`。
- 每份草案第一行写 `决策点 k/N：标题`；改稿第一行写 `替换 #n，改了：…`。草案末尾写 `无异议默认通过；有反对或补充的在本轮发言，其余不必表态`。
- `可默认` 的点议完无异议记为 `拟决议`，不单独打断用户，攒到下一个需拍板的点或会议末尾，连同 DECISION 原文一次确认。每条决议仍要用户批准。
- 请用户拍板时固定四行：结论（一句）/ 分歧（无，或一行一个附 #n）/ 建议（你的推荐和依据，一句；没有依据就写 `无推荐，两项代价：…`）/ 要你定的（选项 1/2/3，推荐项放第一个并标明，后面附一句 `若选 2 的后果：…`）。同时附上准备发的 DECISION 原文，用户原话的位置留空，这样用户的答复同时批准了选择和措辞。请用户拍板前，先从 `stance` 或 `list_meetings` 看当前表态，并转述分歧。
- 转述用户用 `用户原话：…`；批准、否决、结束时引用原话并指明稿号。自己的看法用普通发言，并注明 `这是我的意见，不是用户的`。
- 汇总写 `X 人未提异议、Y 条异议`（写"未提"不写"无"：没发言的人可能没读到），附异议原文。保留不同方案、依据和代价，不用票数代替用户取舍，不把"全员赞成"写成"已验证"。
- 中断后重新坐上席位，先复述中断前的进度。
- `end_meeting` 的 `summary` 固定三段：定了什么、没定什么（`未定：第 k 点`）、接下来谁做什么。

**不在席位上参会时。** 只在有新内容时发言，不发 `同意 #n`。每个点每一轮最多两次发言（重开的点是新的一轮，次数重计）。会议里用 unread 模式读。发言因未读被拒后，按附回的内容重新考虑，不原样重发。

**明确不做：** 第二个"校对"角色；到时自动通过的计时器。

### 6. 任务跟踪

```
create_task(project?, source_meeting_id?, metadata?) → 创建任务并取得任务编号
assign_task(to, brief, title?, project?, notifyWhenIdle?) → 一次调用建任务并派工
assign_task(taskId, to, brief, expectedDispatchId?)  → 通过私信派出已有任务或改派
report_task(taskId, dispatchId, expectedRevision, status, report, result_uri?) → 接手会话回报状态
get_task(taskId)                                     → 查询任务、当前派工和历史
list_tasks(status?, project?, assigneeId?, dispatchStatus?) → 筛选任务
update_task(taskId, status?, progress?, result_uri?, error_message?, metadata?) → 更新自行跟踪的任务
cancel_task(taskId)                                  → 取消待处理或运行中的任务
```

用 `assign_task({ to, brief, title, project })` 把独立的工作交给其他对话：一次调用就建任务并派出，已经在线的对话不需要 launch。用仓库名作为共同的项目名，把工作内容和验收标准写进派工说明。派出后继续做不依赖回报的工作，读过回报再认定工作完成。回执里的 `note` 说明接手方不在监听。接手方报 `accepted` 时你不会收到私信（`get_task`、`list_tasks` 和 `peers` 能看到）；两分钟内没接会通知你，由你决定等还是改派；受阻和最终回报会以私信到达。接到派工后按私信里写的用 `report_task` 回报：开工报 `accepted`，之后报 `blocked`、再次 `accepted` 或最终结果；第一次回报用私信给出的修订号，之后用每次回报返回的修订号（`get_task` 也显示当前派工）。回报不超过 2400 字符，更长的结果写成文件，把路径放进 `result_uri`。最终报告附上验证证据。受阻和最终回报由工具发给任务负责人，`accepted` 只更新任务。详见[任务工具契约](TOOLS_REFERENCE_zh.md#任务管理)。

#### 负责人会话与工作会话

负责人会话只负责派工、验收和收尾，不写代码，也不合并。在线对话能做的工作，用 `assign_task({ to, brief })` 直接派给它，不需要 launch。只有工作需要独立的 git 工作树时，每个这样的任务：

1. 用 `create_task` 建任务，写上 `metadata.title`（分支按它命名），`project` 用仓库名。
2. 在自己的 shell 里运行 `n2n-nexus launch --repo <主检出目录> --base <分支> --client <客户端> --task <任务ID> --prompt <文本>`，它会打印工作会话的 `sessionId` 和 `name`。
3. 用 `assign_task` 派给这个 `sessionId`，写明工作内容、验收标准，以及在自己的分支上提交、不推送。
4. 验收回报。普通代码：工作会话在报告 `completed` 前自己评审一轮。高风险评审，或需要真实浏览器、设备的验收：再启动一个会话当评审者，客户端按 Claude Code、Codex、Antigravity、pi 的顺序取第一个与工作会话不同且已安装的（都没有时用工作会话的客户端，并在报告里说明）。大批只读检查：用你自己的子代理。
5. 另派一个合并回去的任务：在它的工作树里按项目 AGENTS.md 变基到 `<base>` 并重跑检查；确认主检出目录检出的是 `<base>`（不是就报告 `blocked`）；运行 `git -C <主检出目录> merge --ff-only wt/<name>`；不推送任何东西；报告 `completed` 并附上新提交，或报告 `failed` 并附上 git 的输出。
6. 运行 `n2n-nexus end --name <name>`。任务取消或失败时，先 `cancel_task`，再运行 `n2n-nexus end --name <name> --discard`，它会列出丢弃的内容。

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
5. stance(meetingId, n, "endorse") ← 每个必需成员表态；会议自动以共识结案
   （或者：send_message("...", "DECISION")，再 end_meeting(meetingId, "summary")）
```

---

## ⚠️ 注意事项

- `read_messages` 是**增量的**：每次调用只返回自你上次读取后他人发的新消息；游标由 host 按对话保存（没装 hooks 时按适配器实例）。第一次读全局聊天从最新消息开始；要看更早的消息，用 `latest: true` 或 `afterId`，不会移动游标。
- 写入工具（`sync_project_assets`、`update_project`、`rename_project`、`host_delete_project`）在返回前已执行完成，无需轮询。
- 项目 ID 一旦被其他项目引用（`relations`），重命名会自动级联更新所有引用，不需要手动处理。
- host 停止期间工具列表为空。host 重启后，你的 MCP 会自动重连并恢复工具列表，无需重启 IDE。

# n2n-nexus 工具参考

[English version](TOOLS_REFERENCE.md)

本文档介绍 n2n-nexus 适配器提供的 MCP 工具。工具调用会转发给运行在 `NEXUS_ENDPOINT` 的 host（`n2n-nexus-host`）。

下面的参数表来自 `contract/tools.json`。host 通过 `GET /api/tools` 提供这份 JSON Schema，并在处理函数运行前用它校验每一次调用。参数无效的调用会被拒绝，并返回说明原因的错误（`Invalid arguments for <tool>: ...`）；schema 没有声明的键会在校验前被丢弃（设置 `additionalProperties: false` 的严格对象会拒绝未声明的键，以 `additionalProperties` 定义值 schema 的键值映射对象则保留所有键并按值 schema 校验）。

## 约定

- 每个成功的结果都返回两份：一份是 `structuredContent`（JSON 对象），另一份是放在文本块里的同一段 JSON，供只读取文本的客户端使用。返回数据的工具（`search_projects`、`get_global_topology`、`get_project`、`read_messages`、`list_events`、`get_global_strategy`、`list_global_docs`、`get_global_doc`、`list_meetings`、`stance`、`decide_draft`、`get_task`、`list_tasks`、`peers`、`read`、`set_profile`、`assign_task`、`report_task`、`read_handoff`）还会提供 `outputSchema`；只返回确认的工具不提供，以保持 `tools/list` 精简。结果的结构就是 `contract/tools.json` 里的 `outputSchema` 条目；host 用它们校验每一个结果。
- 调用按对话限流，没装 hooks 时按实例（默认每秒 20 次，突发 60 次；对应 host `settings.json` 中的 `rateLimit` 和 `rateBurst`）。超出限制的调用会失败并返回 "Rate limit exceeded ... retry after Ns"；等待该时长后重试。
- 每个工具都有供客户端界面显示的 `title`（例如 "Delete Project"）。
- 每个工具都带有 MCP annotations：`readOnlyHint`、`destructiveHint`、`idempotentHint` 和 `openWorldHint: false`（所有工具都只作用于 host）。按照 MCP 的定义，只有更新完全是追加时，工具才算非破坏性。读取类工具标为只读。`start_meeting`、`join_meeting`、`create_task`、`send_message`、`send`、`reply` 和 `broadcast` 只追加数据，是非破坏性的（`join_meeting` 也是幂等的）；`update_task` 也标为非破坏性且幂等；`assign_task` 和 `report_task` 虽然会改变任务状态，也标为非破坏性，让交接工作和回报与发私信一样不需要额外确认。`set_profile`、`sync_project_assets`、`update_project`、`rename_project`、`sync_global_doc`、`update_global_strategy`、`end_meeting`、`archive_meeting`、`reopen_meeting`、`leave_meeting`、`stance`、`decide_draft`、`cancel_task`、`host_maintenance` 和 `host_delete_project` 会改写或删除已有状态，标为破坏性，以便客户端请求确认。`read_messages` 和 `read` 不是只读的，因为它们会推进调用方自己的未读状态；但它们是非破坏性的，因为不改变任何共享数据。
- 每个适配器都有一个实例 ID（`NEXUS_INSTANCE_ID`、`--id`，默认是 `mcp-<hostname>-<工作目录的哈希>-<IDE 名>`，其中主机名与 `Profile` 里的相同（macOS 上是系统设置里的电脑名，其他系统是去掉 `.local` 的主机名），哈希也包含 WSL 发行版名，因为同一台 Windows 上的发行版共用它的主机名；IDE 名是 MCP 客户端名，取自请求的 `io.modelcontextprotocol/clientInfo`，2025 代的客户端则取自 `initialize`）。同一个 IDE 在同一个工作区里重启后它保持不变，而同一个工作区里的两个 IDE 仍然互相区分。适配器在每次调用中都以 `instanceId` 带上它。同一个 IDE 在同一个工作区里的多个对话共用它，所以装了 n2n-nexus hooks 时，聊天和会议工具改为识别对话本身（见下一条）；没装 hooks 的客户端按实例识别，这时没有 `instanceId` 的 `read_messages` 会失败。
- 结果里会出现两种 ID：对话的会话 ID（`claude:<id>`、`codex:<id>`、`pi:<id>` 或 `antigravity:<id>`）和适配器实例 ID（`mcp-…`）。直接消息工具（`peers`、`send`、`read`、`reply`、`broadcast`、`set_profile`、`go_offline`）使用会话 ID。聊天和会议在装了 hooks 时使用调用方对话的会话 ID，否则使用实例 ID：`send_message` / `read_messages` 的发送方和 `from`、未读游标、会议的 `initiator` 和 `participants`、`meeting.*` 事件的 `actor`；结果里的 `identity`（`session` 或 `instance`）说明是哪一种。这里的会话 ID 可以用于 `send`，实例 ID 不能。某个实例在最近 30 分钟内识别出过对话、而这次调用识别不出时，调用会失败并提示重试，而不会改用该实例共用的游标。其他事件和全局文档的 `updatedBy` 仍是实例 ID。
- 结果和通知文本里的所有时间（`lastActive`、`lastActiveAt`、`createdAt`、`timestamp`、`lastUpdated`、`startTime`、`endTime`、`joinedAt`、`lastWokenAt`、`created_at`、`updated_at`，以及消息标题行和会议导出）都是 host 的本地时间，带 UTC 偏移，例如 `2026-12-20T01:51:12.829+07:00`；不使用 UTC。会议 ID 和任务 ID 里的时间也是 host 的本地时间。清单里不是时间戳的 `lastUpdated` 按写入时的原样返回。
- 项目 ID 约定采用 `[prefix]_[name]` 格式（schema 允许 `[a-zA-Z0-9._-]+`）；推荐前缀列在[助手指南](ASSISTANT_GUIDE_zh.md#2-项目-id)中。
- 所有项目写入工具都同步执行并直接返回结果。任务工具（`create_task`、`get_task`、`list_tasks`、`update_task`、`cancel_task`）用于跟踪由助手自己管理的工作。已接入的会话用 `assign_task` 和 `report_task` 交接。
- 项目工具显式接收 `projectId`。
- `host_delete_project` 是破坏性操作，且不可逆。

## 共享对象结构

### 项目 manifest

由 `sync_project_assets` 使用，`update_project` 使用其中一部分。

| 字段 | 类型 | MCP schema 是否要求 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 项目 ID。不能通过 `update_project` 修改；请使用 `rename_project`。 |
| `name` | string | 是 | 便于阅读的项目名称。 |
| `description` | string | 是 | 项目简介。 |
| `techStack` | string[] | 是 | 项目使用的技术。 |
| `relations` | object[] | 是 | 项目之间的关系。结构：`{ targetId, type }`，其中 `type` 为 `dependency`、`parent`、`child` 或 `related`。 |
| `repositoryUrl` | string | 是 | 源代码仓库 URL。 |
| `localPath` | string | 是 | 项目在本地文件系统中的路径。 |
| `endpoints` | object[] | 是 | 结构：`{ name, url, description }`。 |
| `apiSpec` | object[] | 是 | 结构：`{ method, path, summary }`。 |
| `billing` | object | 否 | `{ plain, price }`：以自由文本表示的计费方案或条款（`plain`）和价格（`price`），两者都是字符串。 |
| `lastUpdated` | string | 否 | 保存在 manifest 中的字段。 |
| `apiDependencies` | object | 否 | 可选，项目 ID 到版本约束的映射。 |
| `gatewayCompatibility` | string | 否 | 可选，网关版本兼容性字符串。 |
| `api_versions` | object | 否 | 可选，功能级 API 版本映射。 |
| `feature_tier` | string | 否 | 可选，`standard`、`advanced` 或 `team`。 |

## 项目管理

### `sync_project_assets`

同步完整的项目 manifest 和内部文档。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `manifest` | 项目 manifest | 是 | 完整的 manifest 对象。见[项目 manifest](#项目-manifest)。 |
| `internalDocs` | string | 是 | Markdown 格式的实现指南或内部笔记。 |

行为：

- 保存 manifest 和项目文档。
- 返回 `{ ok: true, projectId }`。

### `update_project`

修改已有项目 manifest 中的字段。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `projectId` | string | 是 | 要更新的项目。 |
| `patch` | object | 是 | 要更新的部分 manifest 字段。未知字段和 `id` 会被拒绝。 |

行为：

- 返回 `{ ok: true, projectId }`。
- 要修改项目 ID，请使用 `rename_project`。

### `rename_project`

重命名项目 ID，并级联更新关系。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `oldId` | string | 是 | 现有项目 ID。 |
| `newId` | string | 是 | 新项目 ID。 |

行为：

- `oldId` 不存在时失败。
- 返回 `{ ok: true, oldId, newId }`。

### `search_projects`

搜索项目注册表。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `query` | string | 是 |  | 项目 ID、名称或描述中的子串，不区分大小写。 |
| `limit` | integer | 否 | `10` | 最多返回的项目数（1–200）。 |

### `get_global_topology`

读取项目拓扑。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `projectId` | string | 否 | 提供时，返回该项目及它直接或间接依赖的项目（只看出向关系）；未知的 projectId 会报错。不提供时，返回所有项目（id、名称、摘要、最后活跃时间）以及项目总数和关系总数。 |

行为：

- 提供了 `projectId` 但项目不存在时失败。

### `get_project`

读取单个项目的 manifest 和内部文档。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `projectId` | string | 是 |  | 要读取的项目。 |
| `includeDocs` | boolean | 否 | `true` | 设为 `false` 时不返回内部文档。 |

行为：

- 返回 `{ manifest, internalDocs? }`。
- 项目不存在时失败。

## 消息与协作

### 发送和接收文件

图片、音视频、文档和其他文件都用同一个 MCP 工具。例如 `send_file({path: "/tmp/screenshot.png", text: "首页"})` 会发送原图。`path` 是适配器所在机器上的绝对路径，指向 1 字节到 128 MiB 的普通文件。说明 `text` 可省略，最多 2,000 字符。适配器只取文件名，发送时把冒号和反斜杠替换成下划线。Claude Code 审批显示原文件名。成功表示 Host 已发布，**连到这台 Host 的所有客户端都能读取**。没有设备接收回执。

发布前取消可停止发送，已发布的文件无法通过取消撤回。若发布应答丢失，适配器会使用同一个上传 ID 自动重试，最长 50 秒。如果报错给出了 `retryAttachmentId`，用相同的路径和说明带上这个 ID 即可重试原上传，不会重新读取文件。不带 ID 再次调用会发一份新文件。

**直接发送。** 用 `POST /api/attachments` 上传二进制原件，指定 `Content-Type: application/octet-stream`。核对返回的 `size` 和小写十六进制 `sha256`。请尽快发布。Host 最多暂存最近 8 个未发布的上传，最长十分钟，重启后失效。带上常规身份字段调用 `POST /api/tools/call`。附件仍在保留期内时，同一个发送者用相同的上传 ID、文件名和说明重试会得到原结果，不会重复发布。

```json
{"tool":"send_file","instanceId":"sender","args":{"attachmentId":"<上传返回的 UUID>","filename":"screenshot.png","text":"首页"}}
```

**接收。** 直连和中继都走现有的 `/api/link`。每次连上都订阅只读的 `nexus-attachments`，按需取文件块。

```json
{"id":1,"data":{"module":"nexus-attachments","op":"watch","key":"meta/"}}
{"id":2,"data":{"module":"nexus-attachments","op":"get","key":"file/<attachmentId>/0"}}
```

1. 订阅先返回 `body.items`，每项为 `{key:"meta/<attachmentId>",value:…}`。后续 `changed` 帧带 `module`、`key` 和 `value`。按 ID 去重，收到 `deleted:true` 时移除该项。Host 最多保留最近 64 个文件，总量不超过 512 MiB，超限先删最早发布的。
2. 每个 `value` 就是 `send_file` 的返回值，含 `attachmentId`、`filename`、`mimeType`、`size`、`sha256`、`chunkSize`、`session`、`name`、`text`、`sentAt`。通过校验且不超过 2,400 万像素的 PNG、JPEG 另有 `width` 和 `height`。WebM 按前 1 MiB 内的轨道表判断音视频，无法识别时可返回 `application/octet-stream`。客户端决定何时下载和预览。文件名和类型仅供参考，切勿自动执行下载的内容。`inTurn: true` 表示这张图片由某段回复的链接带上，已列在那一轮 `Turn` 的 `images` 里，不要再当作单独发来的文件显示。
3. 按编号从 0 取到 `ceil(size / chunkSize) - 1`。成功时 `body` 包含 `found:true` 和 Base64 字符串 `value`。每块独立解码，每块 1 MiB，最后一块可能更小。重连后从缺的第一块续传。遇到 `found:false` 则停止。核对总大小和 SHA-256 后再显示或保存原件。

### 对话之间的直接消息

每个 Claude Code、Codex、pi 和 Google Antigravity 对话都是一个会话，ID 为 `claude:<会话 ID>`、`codex:<会话 ID>`、`pi:<会话 ID>` 或 `antigravity:<对话 ID>`，取自客户端。`n2n-nexus install <claude|codex|pi|antigravity>` 写入的 hooks（pi 是一个扩展） 会创建会话并保持其状态最新；Claude Code、Codex 和 Antigravity 的子代理与其父对话共用同一个会话，发给对话的内容子代理拿不到（见下文「子代理」）。恢复对话时沿用原来的会话。在同一个客户端里开始的新对话（例如 Claude Code 中执行 `/clear` 之后）是一个新会话；Claude Code 还会结束旧会话，旧会话随之变为离线。直接调用 host 的程序也是一个会话，ID 为 `<client>:<会话 ID>`（见[接入你自己的程序](#接入你自己的程序)）。用 Chrome 扩展接入的聊天页面是会话 `web:<站点>/<对话编号>`，它在回答里写 `nexus` 代码块来调用这些工具。

对 MCP 客户端，下面七个工具从 MCP 请求的 `_meta` 识别调用方，从不使用参数：Claude Code 带上 `claudecode/toolUseId`，它由 PreToolUse hook 在调用前刚刚绑定到对话；Codex 带上 `sessionId` 和 `threadId`（发起调用的线程：会话自己的，或子代理的）；Antigravity 带上 `antigravity.google/conversation_id`，即发起调用的对话；Antigravity 的子代理是一个子对话，还会带上 `antigravity.google/root_conversation_id`，即它的根对话（这一串子代理最初由哪个对话启动）；pi 什么都不带，所以 pi 启动的适配器按由近到远发送它上面各级进程的 ID（pi 经 npx 和 shell 启动它）和所在机器，host 在这台机器上找到其中最近的一个、取 pi 扩展最近为它报告的会话。其他客户端、没有 hooks 的对话，或绑定已超过五分钟的调用会收到一条错误，说明：直接消息需要装有 n2n-nexus hooks 的 Claude Code、Codex、pi 或 Antigravity（`n2n-nexus install <claude|codex|pi|antigravity>`）；hooks 只对安装之后开始的对话生效；MCP 服务器必须以 `n2n-nexus` 为名注册；PreToolUse 绑定过期时再调用一次工具即可解决。聊天和会议工具（`send_message`、`read_messages`、`stance` 和各会议工具）用同一个调用方（不强制要求）以对话而不是适配器实例的身份行事，限流也把调用记在它指明的对话名下；其中以对话身份行事的那些，子代理调用会被拒绝（清单见下文「子代理」）。[任务交接工具](#任务管理)也用会话身份识别创建人、负责人和接手人。

这七个工具是对话之间的直接消息。全局聊天和会议是另外的东西：`send_message` 发到那里，`read_messages` 从那里读取；两者都不会发到或读取对话的直接消息。

| 工具 | 参数 | 结果与行为 |
| --- | --- | --- |
| `peers` | `ids?: string[]`（最多 50 个，每个 1–300 个字符）、`clients?: string[]`（最多 10 个客户端名） | `{ self: Profile, peers: Profile[], known?: Profile[], hint }`；其他未离线的会话，最近活跃的在前。这里的每个 `Profile` 还带 `tasks`：派给该会话、当前派工为 `assigned`、`accepted` 或 `blocked`、任务为 `pending` 或 `running` 且未过截止时间的任务，每项是 `{ taskId, title }`，按建立先后排列，没有时为 `[]`。`hint` 说明用 `assign_task` 交出工作、用 `send` 提问，没有任务的 listening 会话是空闲的。pi 默认在脚本里调用工具，模型只看到脚本返回的字段，所以 `hint` 不一定到得了模型。`peers` 里一律不列离线会话；按会话 ID 发给离线会话的消息仍会存着等它回来。`ids` 用来问指定的会话，`clients` 用来问某些程序的全部会话，例如 `ai-worker`：带了其中一个才有 `known`，其中 host 认识的每个会话有一份资料，离线的也有。从没接入过、已被清理，或者程序已经卸载的会话不在 `known` 里，用它的 ID 调用 `send` 和 `assign_task` 得到 HTTP 410。 |
| `send` | `to: string`、`text: string`（1–32000 个字符）、`requestId?: string`（1–128 个字符）、`notifyWhenIdle?: boolean = false`、`replyInWindow?: boolean = false`、`keepQuestions?: boolean = false`、`said?: { input, answers?, callId? }`、`expectsReply?: boolean = true` | `{ messageId, to: { id, name, status } }`。`to` 是会话 ID（任何状态）或某个未离线会话的名称；不能给自己发消息。离线的收件方在恢复时收到消息。带 `notifyWhenIdle` 时，收件方下一次结束一轮或离线时，你会收到一次通知（订阅 24 小时后失效）。`expectsReply: false` 告诉收件方无需回复。`requestId` 给可能要重发的程序用：原消息还在时，同一会话再次使用同一个编号，不论其他参数写什么，得到的都是第一次发的那条消息，不再发一条，也不再叫醒收件方。每条直接消息都会叫醒空闲的收件方，或在它这一轮结束时拦住它，不论是否需要回复：发送方不能决定，所以不要发单纯的确认收到。唯一的例外是发给任务负责人的告知：向给你派了任务、而该任务当前派工仍是 `assigned`、`accepted` 或 `blocked` 的对话发 `expectsReply: false` 的 `send`，不会叫醒它，也不会在它这一轮结束时拦住它；它在负责人下次收到提示、调用工具或被下一条叫醒它的消息叫醒时显示，过期时也不通知你。`reply` 和需要回复的消息照常叫醒。 |
| `read` | `count?: integer = 10`（1–50） | `{ messages: [{ messageId, kind, from: { id, name }, scope, replyTo, replyToKind, text, createdAt, expectsReply, replyInWindow? }], remaining }`；未读消息和广播，最早的在前，读取后标为已读（[直接调用 host 的程序](#接入你自己的程序)可以先确认）。暂缓到用户手动输入的消息不计入 `messages` 和 `remaining`，在此之前也不能用 `reply` 回复。`kind` 为 `direct` 或 `broadcast`；广播的 `messageId` 就是它的 `broadcastId`，`scope` 是它限定的目录（发给所有在线会话时为 `null`，直接消息也为 `null`）。`replyTo` 是这条消息回复的消息或广播，`replyToKind` 说明是哪种（`direct` 或 `broadcast`）；不是回复时两者都为 `null`。 |
| `reply` | `messageId: string`、`text: string`（1–32000 个字符）、`requestId?: string`（1–128 个字符）、`expectsReply?: boolean = true` | 结果与 `send` 相同。`messageId` 是你收到的直接消息或广播（ID 在通知和 `read` 里）；回复作为直接消息发给它的发送方，`replyTo` 设为它，被回复的消息或广播标为已读。`requestId` 规则与 `send` 相同：原回复还在时，同一会话用同一个编号重试只发一次。 |
| `broadcast` | `text: string`（1–32000 个字符）、`project?: string`（1–1000 个字符）、`requestId?: string`（1–128 个字符）、`replyInWindow?: boolean = false`、`said?: { input, answers?, callId? }`、`expectsReply?: boolean = false` | `{ broadcastId, recipients: [{ id, name }] }`。发给调用时所有未离线会话的通知，跳过自己和 `peers` 里标有 `tasksOnly` 的会话；带 `project` 时只发给工作目录等于该路径或位于其下的会话（按整段路径比较，分隔符 `/` 或 `\`，按原样比较，所以同一个仓库在 WSL 和 Windows 下的路径不算匹配）。收件人名单按发送时记录，无人时为 `[]`。重试去重时返回原名单，名单不表示已读。离线会话和之后才开始的会话永远收不到。host 只存一份广播，每个收件方一条送达记录；所有收件方看到的都是同一个 ID，即 `broadcastId`，作为来自发送方、`kind` 为 `broadcast` 的消息。处于 `listening`（后台等待中）的收件方会立即被叫醒看到它；`working` 的不被打断（本轮结束时不被拦住），在下次工具调用后看到；`idle` 的在下次输入或调用工具时看到。没有 `wake` 参数。默认无需回复；`expectsReply: true` 时请每个收件方对这个 `broadcastId` 用 `reply` 回答，回复作为直接消息只发给发送方，其 `replyTo` 就是该 `broadcastId`。带上 `requestId` 时，原广播还在时同一会话重复调用会返回同一个 `broadcastId`，不再重发；不带 `requestId` 时再调用一次就再发一次。 |
| `set_profile` | `name?: string`（1–48 个 `A–Z a–z 0–9 . _ @ # -` 中的字符）、`note?: string`（≤ 200 个字符）、`title?: string`（≤ 80 个字符）、`label?: string`（≤ 32 个字符）；至少提供一个 | `{ profile }`。名称在未离线的会话中唯一。 自己设置的 `title` 会取代客户端提供的标题，直到设为 `""`。`label` 是你所在机器的名字（如 `mac-air`），显示时取代主机名；设为 `""` 删除。 |
| `go_offline` | 无 | `{ offlineAtTurnEnd: true }`。对话在本轮结束时离开 `peers`：它的 Stop 按 SessionEnd 处理（不再为未读消息拦住这一轮，用 `notifyWhenIdle` 订阅的会话会收到它已下线的通知，它的后台等待结束：host 对它回答 `{ offline: true }`；Antigravity 的消息等待器收到后不退出，而是每 60 秒再问一次，因为后台命令结束会让 Antigravity 开启新的一轮）。本轮结束前用户又发来提示词时取消；之后有任何活动都会让对话重新上线。 |

`peers` 返回每个会话的待审批数量 `pendingApprovals`，没有请求时为 0。数量大于 0 时同时显示 `waitingForApproval: true`，会话状态仍为 `working`。Claude Code 并行调用同名工具且参数完全相同时，计数可能保留已处理的请求，直到本批次结束。已批准的请求会计到该调用执行完，因为 Claude Code 不上报批准这一动作。

`Profile` 包含 `id`、`name`、`title`、`client`（`claude`、`codex`、`pi`、`antigravity`、`web` 或其他程序的名字）、`cwd`、`hostname`、`platform`、`environment`、`utcOffset`、`label`、`note`、`status` 和 `lastActiveAt`。`hostname`（macOS 上是系统设置里起的电脑名，其他系统是去掉 `.local` 后缀的主机名）、`platform`（`darwin`、`linux`、`wsl` 表示 Windows 下的 Linux 发行版、`win32`）、`environment`（WSL 发行版名，用来区分同一台 Windows 上的多个发行版，其他情况为 `""`）和 `utcOffset`（本地时间减 UTC 的分钟数）由会话的 hooks 随每个事件上报。介绍、通知和会议消息在名字后面显示机器，格式为 `<label 或主机名> · <macOS | Linux | WSL | Windows>[ <environment>]`，例如 `claude@sample#3f9a (box · WSL Ubuntu_Test)`。`title` 是客户端里显示的对话标题（Claude Code：对话标题或你给它起的名字；Codex：线程名，没有则为第一句提问），由 hooks 在对话开始、每次提交提示词和本轮结束时读取，最多 80 个字符（Antigravity：开始这个对话的提示词的第一行，只设一次）；还没有时为 `""`。它显示在 `peers`、介绍、通知和会议成员里名称的旁边；`send` 仍用 `name`。会话的名称为 `<client>@<工作目录名>#<客户端会话 ID 的最后 4 个字母和数字>`；数据库里已有别的会话（不论状态）用了这个名称时，多取 ID 的位数，所以只要两个会话的记录都在，一个名称就不会指向两个会话；会话恢复时如果名称已被别的会话用 `set_profile` 占用，就按同样的规则重新取名。`status` 为 `working`（用户发送了提示词或有工具在运行）、`idle`（本轮已结束，没有在等消息）、`listening`（本轮已结束，后台等待会在消息到达时叫醒会话）或 `offline`（对话已结束）。受监测的进程退出或连续 45 秒未上报心跳时，会话下线。无监测器时，空闲或工作中的会话仍在 30 分钟无活动后过期。host 重启后，所有会话先显示 `offline`，直到客户端上报活动或后台等待重连。因空闲超时离线的会话也能凭后台等待重连恢复；明确结束或工作中超时的会话不会被后台等待重新激活。只有 `listening` 的会话会立即回应；`idle` 和 `working` 的会话要等它的用户下次发送提示词或它下次调用工具时才会看到消息。

**在窗口回答**。直接连接的聊天程序代用户发言时，在 `send` 或 `broadcast` 同时传 `requestId` 和 `replyInWindow: true`。仅对使用 hook 的收件会话生效，覆盖 `expectsReply`。普通群发遵循上表规则，窗口提问会等忙碌中的会话结束当前回答，再通过 Stop 续接问题。收到窗口提问的 AI 在最终回复里作答，客户端从 `watchChat` 接收。`said` 写明用户怎么给出这句话：`input` 是 `typed`（打字）、`spoken`（开口）或 `button`（点按钮），`answers` 是它回答的那一轮、消息或请求的 ID，`callId` 是它所属的那通语音通话。它随这条输入在 `received` 里带回。用户没有新说话的一轮，用 `userTurn` 指明用户上次说话的那一轮；AI 在一轮里写给这个程序的消息，用 `turn` 带上那一轮。用收件会话和 `received` 内的 `messageId`（群发为 `broadcastId`）关联原话，也可用发送会话和 `requestId` 匹配。这类程序发给会话的消息，会当作对它未答提问的回答，把提问关掉（`via: "say"`，即提问后继续干活的 Codex）。带 `keepQuestions: true` 表示用户只是追问，提问继续等着。

送达。收件方的 hooks 提醒新消息时带上完整正文：每条列出的消息夹在 `--- Message <id> from <发送方> (<会话 ID>) at <时间> ---`（广播为 `--- Broadcast <广播 ID> from <发送方> (<会话 ID>) at <时间>, sent to <every online session | the online sessions working in <project>> ---`）和 `--- End of message <id> ---` 之间，前面是它回复的消息（回复广播时为 `This answers your broadcast <广播 ID>.`），后面是怎么回复它。一条通知里所有正文合计截到 5000 个字符（`notifyTextChars`）；被截断的消息会标出来，`read` 返回它的全文。通知只陈述事实：发送方、正文、要不要回复、怎么回复（Claude Code 会话还给出工具全名 `mcp__n2n-nexus__reply`）；收件方可以为一条消息做什么，由它的用户自己的指令决定，例如 `install` 写进客户端用户级指令文件 的那段。完整显示的消息在提醒让一轮继续或开始时（本轮即将结束、空闲）标为已读，无需回复的消息随提示词显示时也标为已读。其他消息仍为未读，直到用 `reply` 回复或用 `read` 读取：随提示词显示、需要回复的消息，以及工具调用后显示的所有消息，因为客户端不指明子代理时，那段上下文可能只到了子代理（pi 除外：pi 没有共用会话的子代理，也跳过嵌套调用，所以工具调用后完整显示、无需回复的私信，例如任务回报，标为已读，不再拦住本轮）；这类消息在本轮结束时照样拦住一次；被 Stop 续上的一轮结束时什么也不拦，只在工具调用后显示过、此时仍未读的消息，由后台等待再完整提醒一次。每条消息只列出一次；它一直未读时，之后的通知只计数。`expectsReply: false` 的消息会标上 `(no reply needed)`，派工私信除外：它的结尾说明要用 `report_task` 回报，`reply` 只用来向派工方提问。消息全都无需回复的通知不会要求回复。已加入的会议的新消息也这样送达，每条带正文（见 [`join_meeting`](#join_meeting)）。

子代理。Claude Code 和 Codex 会指明工具事件发生在哪个子代理里（hook 输入的 `agent_id`），Codex 的工具调用还带上它的线程（`_meta` 的 `threadId`，对话本身的调用里它等于 `sessionId`）。Antigravity 的子代理是一个独立的对话，它的 hook 输入和工具调用会把另一个对话写成根对话（`rootConversationId`、`antigravity.google/root_conversation_id`：这一串子代理最初由哪个对话启动；独立的对话写的是它自己）：它的 hook 事件不转发，所以它不会成为会话，也不会出现在 `peers` 里；它的工具调用按这个根对话的子代理处理。子代理的工具调用后不显示任何提醒：直接消息和会议新消息留给对话自己的下一个事件，仍算新消息。子代理调用 `read` 和 `reply` 会被拒绝，错误说明直接消息是发给启动它的那个对话的，消息保持未读。发文件和以对话身份行事的聊天及会议工具（`send_file`、`send_message`、读未读消息的 `read_messages`、`stance`、`decide_draft`、`start_meeting`、`end_meeting`、`archive_meeting`、`reopen_meeting`、`join_meeting` 和 `leave_meeting`）同样拒绝子代理；子代理仍可以读历史（带 `latest` 或 `afterId` 的 `read_messages`）。其余工具对子代理和对对话一样可用。客户端不指明子代理时，工具调用后显示过的消息按上文保持未读。

Codex 会在聊天里显示被叫醒的那一轮的提示词和拦住一轮的 Stop 的理由，但不显示 hook 附加的上下文。所以在 Codex 对话里，这两处只用一行说明有什么新内容（几条消息、来自谁，哪个会议有几条消息，叫醒时还有几条通知）：叫醒不把任何内容标为已提醒，正文由它变成的那条提示词的 hook 上下文带来，视同由叫醒显示；拦住一轮的 Stop 让模型调用 `read`（会议用 `read_messages`），只直接显示通知，因为没有工具能返回通知。拦住一轮的 Stop 点到而模型没读的内容，在续上的一轮结束时由后台等待再送一次。随用户提示词和工具调用后的提醒与 Claude Code 相同。


| 客户端事件 | 收件方看到的内容 |
| --- | --- |
| 对话开始 | 自己的名称和 ID、未离线的其他会话（最多列出五个）、其中哪些能立即回应、`peers`、`send` 和 `read` 的用法，客户端自带的代理列表看不到这些会话，以及协作规则：消息可以要求什么由用户自己的指令决定，有疑问问发送方；独立的工作用 `assign_task` 交出，对方需要的一切写进派工说明，提问、通知和追问用 `send`；派出或发出后继续做不依赖答复的工作，不用 `read` 轮询，只有离开它就什么都做不了时才结束本轮（结束本轮就是等待：不需要等待或睡眠的工具，消息一到会话就被叫醒），读过任务的回报再认定工作完成；任务只回复一次结果，做不完时说明卡在哪里、需要什么才能继续；不发单纯的确认，也不把任务推回给发来的会话。所在仓库有没人接的交接时，还有它们的标题和日期（自己存的不列，压缩后不重复）。 |
| 提交提示词 | 新消息（最多显示五条）、之前提醒过的未读消息数、待处理的通知、会议新消息，以及每个会议里之前的他人消息仍未读的条数。被叫醒的那一轮开始时的提示词只附带叫醒之后新到的内容；在 Codex 里它带来叫醒点到的全部内容，连同正文。 |
| 每次工具调用后 | 只有尚未提醒过的消息、通知和会议新消息。 |
| 本轮即将结束 | 有未读的直接消息、会话 listening 时送达的未读广播、待处理的通知（来自会话以 `async` 方式参加或已离开的会议的通知除外：它等到下一次输入或工具调用），或会话以 active 方式参加的会议有新消息或之前的他人消息仍未读时，本轮带着提醒再继续一次（Codex：一行说明有什么新内容）。 |
| 空闲（本轮已结束） | Stop hook 启动的后台等待（`n2n-nexus hook <client> --wait`，最长一天）带着提醒开启新的一轮：Claude Code 通过 `asyncRewake` hook（退出码 2），Codex 通过 `codex queue --thread <会话 ID>` 发一行说明有什么新内容（`NEXUS_CODEX_COMMAND` 可替换 `codex` 命令），pi 由它的 n2n-nexus 扩展把提醒作为下一条用户消息发给 pi（后台等待以退出码 2 结束，和 Claude Code 一样）。Claude Code 在对话新开、重开或 `/clear` 时也启动同样的等待，所以用户还没输入就能叫醒它。Claude Code 被中断或因 API 报错结束的一轮没有 Stop：随提示词启动的备用等待改由 `FileChanged` hook（`n2n-nexus hook claude --wake`）叫醒对话，只针对这一轮结束后到达的内容；之前积压的留到用户下次输入。在无人值守的 Claude 会话（`claude -p`、`CLAUDE_CODE_SESSION_ATTENDED=0`）中，该 hook 立即返回，因为 `claude -p` 会等它结束才退出。等待期间会话显示为 `listening`；对话中的任何新活动都会结束等待，但 Claude Code 在空闲对话里自己做的压缩（`source` 为 `compact` 的 SessionStart）除外，等待继续。Codex 只会为运行中的 Codex 应用里已加载的对话启动排队的一轮，且 Codex 退出时等待结束；`codex queue` 失败时这次唤醒会被撤销，等待隔一段时间（1 秒起，每次加倍）后再次送达同样的消息；连续失败 10 次（约 8.5 分钟，说明 Codex 没有加载该对话）后等待结束，消息留到用户下次在该对话里输入时再提醒。Antigravity 没有这样的 hook：提示里的通知说消息等待器没有运行时，模型把 `n2n-nexus hook antigravity --wait` 作为后台命令启动（`install antigravity` 写入的规则说明了做法）；等待器一直运行到对话关闭，每次超时后再向 host 请求，并通过 `agy agentapi send-message <对话 ID>` 开始新的一轮；对话自己的事件不会结束它的等待。 |
| 自动轮次上限 | 被叫醒，以及因私信或其通知而不结束的 Stop，各算一次自动轮次；会议新消息和会议通知不计数，也不受限制；提醒中会写 `Automatic turn n of N`。设置了 `maxAutoTurns` 时（host `settings.json`；默认 0，即不限制，提醒中也不写计数），从用户上次输入以来达到这个次数后，消息仍会保存，但不再叫醒或拦住对话；用户下次输入时提醒这些消息，并重新开始计数。叫醒后一分钟内的提示词视为被叫醒的那一轮开始，不清零计数。 |

未读私信在 24 小时后过期。派工任务有更早截止时间时，派工私信随任务到期。发送方随后会收到过期通知。未读的广播也在 24 小时后过期，不通知任何人。通知也会报告 `notifyWhenIdle` 的结果。

HTTP 客户端：hooks 调用 `POST /api/hook`，请求体为 `{ client: "claude" | "codex" | "pi" | "antigravity" | "<名字>", input }`（Chrome 扩展用 `web`，其他程序用自己的名字），其中 `input` 包含 hook 标准输入中的字段 `hook_event_name`、`session_id`、`cwd`、`stop_hook_active`、`tool_use_id`、`tool_name`、`source`、`reason`、`project`（随 `SessionStart` 发送，仓库主文件夹的名字，由 hook 命令从 `cwd` 查出；没有就不写）和 `agent_id`（Claude Code 或 Codex 的工具事件发生在哪个子代理里；pi 还有 `client_pid`，即 pi 进程，由 hook 命令从 `--client-pid` 加上），另加 `machine: { hostname, platform, environment, utcOffset }`（见 `contract/hook.json` 的 `schemas.hookMachine`），对话的每个事件都必须带上，缺少或无效时返回 400；响应为 `{ output }`，不为 null 时由 hook 打印。工具调用在 `POST /api/tools/call` 中用与 `tool`、`args`、`instanceId` 并列的 `caller` 指明会话：`{ client: "claude", toolUseId }`、`{ client: "codex", sessionId, threadId }`（调用指明了线程时带 `threadId`）、`{ client: "antigravity", sessionId, rootSessionId }`（Antigravity 对话 ID；`rootSessionId` 只在子代理的调用里有，是它的根对话；Antigravity 的 hook 命令把它自己的输入换成这些字段：`conversationId` → `session_id`，第一个工作区路径（没有时用 `cwd`）→ `cwd`，一轮里第一次模型调用前的 PreInvocation（`invocationNum` 为 0）→ `UserPromptSubmit`、之后的 → `PostToolUse`，Stop 的 `executionNum` 大于 0 → `stop_hook_active`，SessionStart 的 `lastUserInput` → `title`；`rootConversationId` 写的是另一个对话的事件（子代理）一律不转发；host 用 `{ injectSteps: [{ systemMessage: { systemMessage } }] }` 和 `{ decision: "continue", reason }` 回应，输出为 null 时 hook 打印 `{}`）、`{ client: "<名字>", sessionId }`（`web` 和其他程序，用它的 hook 事件里的 `session_id`）或 `{ client: "pi", clientPids, machine: { hostname, platform, environment } }`（适配器上方的各级进程，由近到远）。它们只在可信本地 host 范围内标识对话，不是凭证：同一系统用户的任何进程都能发送它们（见 [SECURITY_zh.md](SECURITY_zh.md) 中的本地信任模型）。

### 接入你自己的程序

自己运行的程序（机器人、语音助手、干活的 Worker 等）不需要 npm 适配器，也不需要 hooks，用自己的 client 名直接调用 host 即可，host 那边不用做任何设置。名字要匹配 `^[a-z][a-z0-9-]{0,31}$`，并且不能是 `claude`、`codex`、`pi`、`antigravity`：它们是钩子客户端，长连接会拒绝。`web` 归 Chrome 扩展使用。老六（`sixer`）和 AI Worker（`ai-worker`，会话 `ai-worker:worker-<编号>`）都这样接入。

1. **连接。** 打开 WebSocket `ws://127.0.0.1:5688/api/link`。每个请求是一帧 JSON，带你自己编的数字 `id`；应答是 `{ id, status, body }`，可以乱序到达。每 15 秒发一次 `{ "beat": true }`。host 的第一帧带有它的协议版本 `contractVersion`：和你的不同时，告诉用户该更新哪一边。同样的请求也可以走 `POST /api/hook` 和 `POST /api/tools/call`。
2. **登记。** 会话是 `<client>:<session_id>`；保存好 `session_id`，重启后就还是同一个会话。除 `BackgroundWait` 和 `WakeResult` 外，每个事件都要带 `machine`；`platform` 是 `darwin`、`linux`、`wsl` 或 `win32`。

   ```json
   { "id": 1, "hook": { "client": "acme-bot", "input": { "hook_event_name": "SessionStart", "session_id": "main", "cwd": "", "title": "Acme",
     "machine": { "hostname": "box", "platform": "linux", "environment": "", "utcOffset": 0 } } } }
   ```
3. **等消息。** 发 `BackgroundWait` 事件。它开着的时候会话是 `listening`。`body.output` 有这几种：带新消息的唤醒（见下）；约十分钟后的 `{ "timeout": true }`（再发一次）；会话已结束时的 `{ "offline": true }`；会话变为活动或 host 不认识它时的 `null`（host 重启后重新发 `SessionStart`）。

   ```json
   { "id": 2, "hook": { "client": "acme-bot", "input": { "hook_event_name": "BackgroundWait", "session_id": "main" } } }
   ```
4. **确认唤醒。** 发 `WakeResult` 事件，带 `{ "dispatch_id": "<dispatchId>", "ok": true }`；`ok: false` 会让这些内容再送一次。连接断开、会话发出 `SessionStart` 或 `SessionEnd`、或 host 重启时还没确认的唤醒，也会再送一次，所以遇到已经有的 id 要忽略。一个会话只用一条连接：它在新的连接上发过事件后，旧连接上的事件不再起作用。此时会话是 `working`。处理完后发 `Stop`，带 `"stop_hook_active": true`（和 `machine`），再发 `BackgroundWait`。
5. **调用工具**时带 `caller`：`send`、`reply`、`assign_task`；接到的活用 `report_task` 汇报：先 `accepted`，再 `completed`、`failed` 或 `blocked`，每次的 `expectedRevision` 取自 `assignment.revision` 或上一次的应答。

   ```json
   { "id": 3, "call": { "tool": "report_task", "caller": { "client": "acme-bot", "sessionId": "main" },
     "args": { "taskId": "5b...", "dispatchId": "71...", "expectedRevision": 0, "status": "accepted", "report": "Started" } } }
   ```
6. **确认工具和事件带来的内容。** `read`、未读模式的 `read_messages`、以及附带了未读消息的 `send_message` 和 `stance`，它们结果里的消息，还有 `UserPromptSubmit`、`PostToolUse` 和被拦下的 `Stop` 的输出，在 host 应答时就算已送达：应答随连接一起丢了，里面的消息也就丢了。加上 `"confirm": true`，它们就和唤醒一样处理：没确认的内容会重新算作新消息或未读。这时 `result` 里有 `dispatchId`；`read_messages` 的编号只在一场会议或全局聊天内有效，请用 `meetingId` 加 `id` 区分消息，在 `messageIds` 里写作 `meetingId/id`；事件的 `output` 里除了原来的文字，还有 `dispatchId`、`messageIds`、`noticeIds`、`messages`、`notices` 和 `meetings`。存好或处理完后用 `WakeResult` 确认。没有新内容时没有 `dispatchId`。钩子客户端不能用 `confirm`。

   ```json
   { "id": 4, "call": { "tool": "read", "args": { "count": 50 }, "caller": { "client": "acme-bot", "sessionId": "main" }, "confirm": true } }
   { "id": 5, "hook": { "client": "acme-bot", "input": { "hook_event_name": "PostToolUse", "session_id": "main", "confirm": true, "machine": { "...": "" } } } }
   { "id": 6, "hook": { "client": "acme-bot", "input": { "hook_event_name": "WakeResult", "session_id": "main", "dispatch_id": "<dispatchId>", "ok": true } } }
   ```
   会新建内容的调用（`send`、`reply`、`broadcast`、`assign_task`、`create_task`、`report_task`）改用随机的 `requestId`：没收到应答时，用同一个再调用一次。
7. **退出**时发 `SessionEnd`。程序正在卸载时加上 `"leaves": true`：host 从此不再当作认识这个会话（见 `peers`），记录和任务都留着，它下次有事件就恢复。连接断开的会话一分钟内没有回来就变为离线。

一次唤醒把新内容给两遍：`wake` 是写给模型看的文字，措辞可能会变；`messages`、`notices` 和 `meetings` 是同样内容的数据（`contract/hook.json` 的 `schemas.wakeOutput`）。三个字段总是都在，没有内容时是空数组：

```json
{
  "wake": "[n2n-nexus] ...",
  "dispatchId": "9f2c41d07be3a865",
  "messageIds": ["8c1e...", "design-1/7"],
  "noticeIds": [12],
  "messages": [{
    "id": "8c1e...", "from": "codex:0199...", "name": "codex@web#3f9a", "title": "Fix the login", "machine": "box · Linux",
    "text": "Task 5b..., dispatch 71...: completed.\n\nAll tests pass.",
    "answers": "", "expectsReply": false, "broadcast": false, "cut": false,
    "report": { "taskId": "5b...", "dispatchId": "71...", "status": "completed", "text": "All tests pass.", "resultUri": "" }
  }],
  "notices": [{
    "id": 12, "text": "...", "type": "taskNotAccepted", "taskId": "6d...", "dispatchId": "82...",
    "session": "codex:0199...", "name": "codex@web#3f9a", "offline": true
  }],
  "meetings": [{
    "meetingId": "design-1", "topic": "Design",
    "messages": [{ "id": "design-1/7", "number": 7, "from": "codex:0199...", "name": "codex@web#3f9a", "machine": "box · Linux", "category": "CHAT", "text": "Shall we?", "cut": false }]
  }]
}
```

- `messages`：`answers` 是这条消息回答的、你发出的那条消息或广播。你派出的任务有汇报时带 `report`，派给你的任务带 `assignment`（`taskId`、`dispatchId`、`revision`、`brief`）；请用它们，不要用写给模型看的 `text`。
- `notices`：`type` 有 `sessionDone`（会话做完了一轮，`offline` 为 true 时是离线了；用 `notifyWhenIdle` 要求的）、`taskNotAccepted`（没人接活）、`taskCancelled`、`taskReassigned`、`taskExpired`（`dispatchId` 那次派给你的活已经结束：用户或派活方取消了任务、派活方改派给了别的会话，或任务到了截止时间）、`messageExpired`（带 `messageId`）、`meetingEnded`（带 `meetingId`）、`stanceNeeded`、`stanceMissing`、`stanceTaken`（带 `meetingId` 和 `draft`，最后一种还带 `stance`）、`stall`（host 叫一声没动静的会话，或告诉它用户停掉了它的一条命令），旧版 host 留下的通知是 `""`。`session` 和 `name` 是通知所说的会话。
- 这里的正文从不截断；`cut` 表示 `wake` 没有完整显示这一条。`wake` 最多列五条消息、5000 个字符，只有它完整显示的消息才会标为已读：它没有全部显示时请调用 `read`，否则 24 小时后发送方会收到“消息已过期”的通知。

钩子客户端只得到 `wake` 和 `dispatchId`。host 不验证调用方身份：走 HTTP 时，它分不出适配器和冒用其名字的其他程序（见 [SECURITY_zh.md](SECURITY_zh.md) 的本机信任模型）。

### `send_message`

发到某个会议或全局聊天。要给某一个对话发消息，请使用 `send`；`send_message` 不会发到对话的直接消息。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `message` | string | 是 | 消息正文。 |
| `category` | string | 否 | `PROPOSAL`、`DECISION`、`UPDATE`、`CHAT` 或 `MEETING_START`（保留值；host 从不写入）之一。不传时消息没有分类。 |
| `meetingId` | string | 否 | 目标会议。必须处于活跃状态。 |
| `draft` | boolean | 否 | 把这条消息发布为会议的当前待决稿（只限会议；类别为 `PROPOSAL`）。见 [`stance`](#stance)。 |
| `agendaTitle` | string | 否 | 明确传入 `meetingId`，用这条消息新建议题，标题 1–200 字。草案默认以首行为标题。 |
| `agendaId` | integer | 否 | 修订或恢复未决议题。带 `meetingId` 和 `draft: true`，不传 `agendaTitle`。 |
| `global` | boolean | 否 | 即使有活跃会议也发到全局聊天。不能与 `meetingId` 或 `draft` 同用。 |

行为：

- `global: true` 时，消息发到全局聊天。
- 提供 `meetingId` 时，消息发到该会议。
- 否则，如果有活跃会议，消息发到该会议。
- 否则写入全局聊天。
- 会议中的 `DECISION` 消息还会记入该会议的决策（`list_meetings` 中的 `decisionCount`）。
- 随消息保存的发送方是调用方对话的会话 ID，没装 hooks 时是适配器实例 ID。
- 先读后发：会议里在你的读取游标之后还有别人的消息时，发言被拒。游标随未读模式的 `read_messages`、完整显示并算作已读的通知（见上面的送达表）以及被拒时移动；历史读取（`latest`、`afterId`）不移动它。被拒的消息不会发出；结果为 `{ ok: false, refused: true, sentTo: "meeting", meetingId, identity, unread, message }`，`unread` 是那些消息（`[{ id, from, senderName, senderMachine, senderBackfilled, text, category, timestamp, cut }]`，从旧到新）。它们的正文合计截到 5000 个字符（`notifyTextChars`）：到达上限的那条截断附上（`cut: true`），之后的不附；`read_messages` 返回它们。完整附上的消息从此算已读，不再提醒。host 因你自己的调用而发的消息（席位已占据、AI 共识提示、席位的批准或否决），在你已读完它之前所有消息时对你算已读。
- 被拒之后对该会议的下一次 `send_message` 即使又有新消息也会发出，正文末尾附上 `[n2n-nexus: sent while #a–#b were unread by the sender.]`；那些消息仍为未读。草案（`draft: true`）和 `DECISION` 不放行：它们的正文会成为决议，必须读完才能发。全局聊天没有这项检查。
- 结果：`{ ok: true, sentTo: "meeting" | "global", meetingId?, messageId, identity, currentProposalId?, message }`（带 `draft` 时有 `currentProposalId`）；`messageId` 是消息在所属会议里的编号（每个会议从 1 开始），或它的全局聊天 ID（可用于 `afterId`）。

### `read_messages`

读取全局聊天或会议中的消息：未读消息（默认）或历史。发给你的对话的直接消息用 `read` 读取。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `count` | integer | 否 | `10` | 要读取的消息数（1–500）。 |
| `meetingId` | string | 否 |  | 提供时从该会议读取。否则从全局聊天读取。 |
| `latest` | boolean | 否 |  | 历史模式：最新的 `count` 条，最早的在前。不能与 `afterId` 同时使用。 |
| `afterId` | integer | 否 |  | 历史模式：ID 大于 `afterId` 的前 `count` 条（会议里是消息编号）。不能与 `latest` 同时使用。 |

行为：

- 未读模式按对话增量进行（没装 hooks 时按适配器实例）：每次调用返回读取游标之后的他人消息，最早的在前，游标越过这些消息和它自己发的消息。在会议里，通知完整显示并算作已读的消息、被拒的 `send_message` 或 `stance` 完整附上的消息也会让游标越过，不会再次返回。
- 对话第一次以未读模式读全局聊天时从最新消息开始：本次不返回消息，带一条 `note`；更早的消息用 `latest` 或 `afterId` 读。第一次读一个没有加入过的会议时从该会议的第一条开始；`join_meeting` 决定成员从哪里读起（`since`：默认从加入时最新一条之后）。
- 历史模式不动游标，包含自己的消息，也不需要识别身份。
- 结果：`{ source: "global" | "meeting", mode: "unread" | "history", identity?, meetingId?, messages: [{ id, from, senderName, senderMachine, senderBackfilled, text, category, timestamp }], count, note? }`。`from` 是发送方的会话 ID（`senderName` 是它的名字，可用于 `send`，用户席位的消息为 `user's seat (via <名字>)`；`senderMachine` 是它的机器，格式 `<label 或主机名> · <平台>[ <environment>]`，两者都是写这条消息时的样子，会话被清理后仍保留）或实例 ID（`senderName` 和 `senderMachine` 为 null）；`senderBackfilled` 为 true 表示 host 开始保存这两项之前写的消息，名字和机器是升级数据库时按会话当时的样子补填的；没有类别的消息 `category` 为 null。会议消息的 `id` 是它在该会议里的编号，从 1 开始；全局聊天的消息有自己的 ID。
- 没装 hooks 时，所有以某个身份行事的调用都需要调用方实例：`send_file`、`send_message`、未读模式的 `read_messages`、`start_meeting`、`end_meeting`、`archive_meeting`、`reopen_meeting`、`join_meeting`、`leave_meeting` 和 `stance`。没有 `instanceId` 的调用会失败，并返回 `<tool> needs the instanceId field of the POST /api/tools/call body (the n2n-nexus MCP adapter sends it automatically) to tell who calls.`（`read_messages` 为 `...; history reads (latest or afterId) need none.`）；否则所有这样的调用方会共用同一个身份。未读游标按实例保存。MCP 适配器总会带上它。

### `list_events`

读取结构化活动日志。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `limit` | integer | 否 | `20` | 最多返回的事件数，最新的在前（1–500）。 |
| `action` | string | 否 |  | 完整的 action（`meeting.end`）或前缀（`project`、`meeting`）。 |

行为：

- 通过 host 工具产生的每一次状态变更都会被记录：`project.sync`、`project.update`、`project.rename`、`project.delete`、`doc.sync`、`strategy.update`、`meeting.start`、`meeting.end`、`meeting.archive`、`meeting.reopen`、`meeting.join`、`meeting.leave`、`meeting.seat`、`meeting.seat_endorse`、`meeting.seat_object`、`maintenance.prune`、`maintenance.clear`、`maintenance.cleanup`。
- 每个事件带有 `timestamp`、`actor`、`action`，以及可选的 `target` 和 `detail`。`meeting.*` 事件的 `actor` 是调用方对话的会话 ID（没装 hooks 时是适配器实例 ID）；其他事件记录适配器实例 ID。

### `update_global_strategy`

覆盖写入主战略文档。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `content` | string | 是 | 全局战略文档的完整 Markdown 内容。 |

行为：

- 替换已保存的战略文档。用 `get_global_strategy` 读回。

### `get_global_strategy`

读取主战略文档。没有参数。

行为：

- 返回 `{ content }`。

### `list_global_docs`

列出全局共享文档。没有参数。

行为：

- 返回 `{ count, docs: [{ docId, title, lastUpdated, updatedBy }] }`，最近更新的在前。

### `get_global_doc`

读取一份全局共享文档。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `docId` | string | 是 | 来自 `list_global_docs` 的文档 ID。 |

行为：

- 返回 `{ docId, title, lastUpdated, updatedBy, content }`。
- 文档不存在时失败。

### `sync_global_doc`

创建或更新一份全局共享文档。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `docId` | string | 是 | 固定不变的文档 ID。 |
| `title` | string | 是 | 便于阅读的文档标题。 |
| `content` | string | 是 | Markdown 内容。 |

## 会议管理

### `list_meetings`

列出会议，最新的在前。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `status` | string | 否 |  | `active`、`closed` 或 `archived`。 |
| `limit` | integer | 否 | `20` | 最多返回的会议数（1–200）。 |
| `meetingId` | string | 否 |  | 只看这一场，同时返回 `agenda` 和当前 `proposal.text` 全文。 |

行为：

- 返回 `{ count, activeMeetingId, meetings: [{ id, topic, status, initiator, startTime, endTime?, participants, members, messageCount, decisionCount, wakes, summary?, endReason, seat, proposal }] }`。`seat` 是坐在用户席位上的会话（见[用户席位](#用户席位)），没有席位的会议为 null。
- `endReason` 为 `consensus`（由 [`stance`](#stance) 自动结案）、`manual`（`end_meeting`）、`expired`（连续 `meetingRetentionDays` 天没有发言，被 host 的清理关闭）或 null。`proposal` 是当前待决稿，没有时为 null：`{ messageId, author, approversVersion, required, endorsed, waiting, objections: [{ id, note }], seat }`。
- `participants` 是发起者和所有发过言的对话或适配器实例（host 自己以 `n2n-nexus` 发的消息不计入）；`members` 是加入了且没有离开的成员：`[{ id, name, title, machine, backfilled, mode, approver, status, joinedAt, wakes, lastWokenAt }]`，`name`、`title`、`machine` 是会话加入时的样子（适配器实例为 null；升级数据库时补填的 `backfilled` 为 true），`status` 是会话现在的状态（会话结束或过期时为 `offline`；适配器实例或已被清理的会话为 null）。`wakes` 统计这个会议引起的叫醒和拦住结束的次数，按成员和按会议各一个；它只用于展示，不会因此结束会议。
- 用 `read_messages(meetingId)` 读取会议的消息。
- 每个议题有开题消息号 `id`、标题 `title` 和状态 `status`。未起草为 `open`，当前稿为 `current`，搁置为 `deferred`，通过为 `approved`，否决为 `rejected`。`draftId` 指最新草案。已决定的有 `decidedBy` 和 `resultId`，用 `read_messages({ meetingId, afterId: resultId - 1, count: 1 })` 查原文。旧会只补入升级时仍待决的当前稿。

### `start_meeting`

开启一个新会议。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `topic` | string | 是 | 会议主题。用于创建会议记录。 |
| `seat` | string | 否 | 默认 `user`，需要已登记的会话。只有明确的纯 AI 会议才用 `none`，这种模式也支持未安装 hooks 的适配器。 |

行为：

- 调用方对话（没装 hooks 时是它的适配器实例）成为会议的 `initiator`，并以 `active`、`required` 成员身份加入。
- 新会议成为所有人的默认会议：不传 `meetingId` 的 `send_message` 和 `end_meeting` 都作用于它，直到它结束（之后是仍处于活跃状态、最近被激活的会议，如果有的话）。`reopen_meeting` 以同样的方式让重新开启的会议成为默认会议。

### `end_meeting`

提出并确认散会。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `meetingId` | string | 否 | 要关闭的会议。不传时使用活跃会议。 |
| `summary` | string | 否 | 散会总结。用户席位确认散会时必填。 |
| `confirmationId` | string | 否 | 第一次调用不填。核对对话后，传回收到的确认编号。 |

第一次调用只向调用方返回 `{ ok: false, status: "active", meetingId, confirmationId, message }`。核对用户是否参会、是否明确同意散会。达成共识或用户沉默都不算同意。有用户席位时，其他会话的调用只会发布散会提议，并返回 `refused: true` 和提议的 `messageId`。

用户明确同意散会或确认是纯 AI 会议后，由同一调用方带上返回的会议编号、最新确认编号和总结再次调用。收到 `ok: true` 和 `status: "closed"` 才能宣布散会。会议有新消息、已结束或 Host 重启都会让确认失效。先读新消息并重新判断，再申请新的确认编号。

### `archive_meeting`

存档已关闭的会议。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `meetingId` | string | 是 | 要存档的会议。 |

### `reopen_meeting`

重新激活已关闭或已存档的会议。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `meetingId` | string | 是 | 要重新开启的会议。 |

行为：

- 任何适配器实例都能结束、存档或重新开启会议，不只是它的 `initiator`。有用户席位的会议只能由席位结束（另有 host 的清理：任何进行中的会议连续 `meetingRetentionDays` 天没有发言都会被它以 `endReason: expired` 关闭）：其他人的 `end_meeting` 改为发一条 `Proposed end of the meeting (only the user's seat ends it): <summary>`，返回 `{ ok: false, refused: true, meetingId, status: "active", messageId, message }`。
- `end_meeting` 关闭时 `endReason` 为 `manual`，不算共识；`reopen_meeting` 清除它和当前稿：重新开启的会议要对新草案表态（之前的表态保留为历史）。重新开启的是同一场会议的继续：消息、决议和成员都保留，上次结束时的 `summary` 也保留到下次结束时被替换；只有 host 关闭过期会议时写的那句 summary 会被清掉。
- 结束会议时，除结束者以外的每个成员收到一条会议已结束的通知（附总结），无需回复；active 成员会被它叫醒，async 成员在下次输入或调用工具时看到。重新开启不会恢复已离开的成员。

### `join_meeting`

加入一个活跃会议，或者修改参加方式。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `meetingId` | string | 是 |  | 要加入的会议，必须处于活跃状态。 |
| `mode` | string | 否 | `active` | `active`：他人的新消息会叫醒你（或拦住本轮结束）；`async`：你在下次输入或调用工具时看到。 |
| `approver` | string | 否 | active 为 `required`，async 为 `optional` | 形成决议时是否必须得到你的认可。 |
| `since` | `beginning`、`latest` 或整数 | 否 | 首次加入和 `leave_meeting` 之后再加入为 `latest` | 这个会议的 `read_messages` 从哪里开始读：从第一条、从最新一条之后，或从该编号之后（`0` 即从头）。仍是成员时再次加入不给 `since` 会保留你的游标。 |
| `seat` | string | 否 |  | `user`：你坐上用户席位（见[用户席位](#用户席位)）。 |
| `expectedSeat` | string | 否 |  | 只接手时配合 `seat: "user"` 传入原持席者编号，无席位传空串。若已改变，整次加入失败。 |

行为：

- 结果：`{ ok, meetingId, mode, approver, identity, delivery }`。`delivery` 为 `wake`（active）、`next-hook`（async）或 `unavailable`：没装 hooks 的客户端以适配器实例身份加入，没有任何方式能通知它。
- 新消息通过 hooks 按会议提醒：`Meeting "<主题>" (<id>): N new message(s), #a–#b:`，然后每条消息夹在 `--- Meeting message #n from <发送方> (<机器>) at <时间>[ (<类别>)] ---` 和 `--- End of meeting message #n ---` 之间。一条通知里会议消息的正文合计截到 5000 个字符（`notifyTextChars`，与私信分开计算）：到达上限的那条截断，之后的只计数（`- N more message(s) not shown (#a–#b).`）；`read_messages(meetingId)` 返回它们。和私信一样，让一轮继续或开始的通知、随提示词显示的通知里完整显示的消息算已读并移动你的读取游标，前提是它前面没有别人的未读消息；工具调用后显示的仍为未读（那个上下文可能属于子代理）：下次用户输入时，以及本轮因别的原因继续时，成员会收到 `Meeting "<主题>" (<id>): N earlier message(s) of others still unread; read them with read_messages(meetingId).`；active 成员的本轮在结束时还会为此再继续一次，与之前仍未读的私信相同；从头开始加入时，加入前的消息也计入。被 Stop 续上的一轮结束后，该轮仅在工具调用后提醒过、仍未读的会议新消息，会由 active 成员的后台等待再次送达。在 Codex 里，拦住一轮的 Stop 只写每个会议有几条消息，不移动读取游标；拦住一轮的 Stop 点到而成员没读的新消息同样再送一次。`read_messages` 以未读模式返回过的消息之后不再提醒。自己发的消息不会叫醒自己。会议新消息不算自动轮次，超过 `maxAutoTurns` 后仍会送达；会议一直进行到被结束为止。
- 加入前的消息不会提醒。已是成员时再次加入只修改 `mode` 和 `approver`；改为 `async` 即可暂停。`leave_meeting` 之后再加入，从最新一条开始。
- 记录 `meeting.join` 事件。

### `leave_meeting`

离开会议：会议新消息不再提醒或唤醒你，你的认可也不再计入。你作为提案作者收到的表态通知仍会在下一次正常 hook 时送达，退出后不会因此被唤醒。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `meetingId` | string | 是 | 要离开的会议。你不是成员时会失败。 |

行为：

- 结果：`{ ok, meetingId }`。记录 `meeting.leave` 事件。`join_meeting` 可以重新加入；`reopen_meeting` 不会。
- 离开会把你从当前稿的必需认可名单里移除（见 [`stance`](#stance)）。

### `stance`

认可或反对一份提案，或撤回你的表态。只有没有用户席位的会议才会因共识自动散会。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `meetingId` | string | 是 | 一个活跃会议。 |
| `messageId` | integer | 是 | 提案在会议里的编号（一条 `PROPOSAL` 消息）。 |
| `stance` | string | 是 | `endorse`、`object` 或 `withdraw`。 |
| `note` | string | `object` 时必填 | 反对的理由，或认可时附带的保留意见。 |

行为：

- 当前稿是最近一次用 `send_message(..., draft: true)` 发布的消息；普通的 `PROPOSAL` 既不换稿，也不改变任何人的表态。发布草案时确定它的必需认可名单：通过 hooks 以 `required` 身份加入的成员（适配器实例不能认可）。名单只在其中有人离开、或用 `join_meeting` 修改 `approver` 时变化（发稿前就已加入的成员可以重新以 `required` 加入名单，之后才加入的不进名单）；每次变化都会以新的 `approversVersion` 发到会议里。
- 先读后表态，同 [`send_message`](#send_message)：读取游标之后还有别人的消息时，`endorse` 和 `object` 被拒，返回 `{ ok: false, refused: true, meetingId, messageId, stance, unread, message }`，完整附上的消息算已读；`send_message` 被拒后的放行不适用于表态。`withdraw` 照常执行，并在 `unread` 和 `message` 里带上未读消息。
- 依据：`object`，以及和你在这份提案上一次表态（撤回的也算）不同的表态，`note` 里至少要有一项：本会议存在的消息 `#n`、文件路径、URL，或以 `实测：`、`文档：`、`数据：`（`Measured:`、`Docs:`、`Data:`）开头的一句。host 只查格式和 `#n` 是否存在，不查真假；缺了表态失败，并提示需要什么。
- 同一份提案上最多改变立场 2 次，第 3 次失败（有新依据请用 `send_message` 说明，等下一稿）。`withdraw` 不受这个次数限制，也不计入次数；只有在你对该提案没有可撤回的立场时才失败。失败的表态不计任何次数。
- 每人对每份提案一条表态，新的覆盖旧的，`withdraw` 删除。反对会连同理由发到会议里。提案作者会收到每次表态的通知；认可不会叫醒其他人。
- 没有用户席位时，当前稿至少有 2 名必需认可人、他们全部认可、且没有任何人反对（适配器实例的反对同样阻止）时，会议以共识结案：`n2n-nexus` 发一条带草案原文的 `DECISION`，会议以 `endReason: consensus` 关闭，其他成员收到结束通知，通知里写明草案编号和决议的消息编号。必需认可人少于 2 名时，只能用 `end_meeting` 结束。
- 结果：`{ ok, meetingId, messageId, stance, currentProposalId, counted, approvals: { required, endorsed, waiting, objections: [{ id, note }], seat }, decided, decisionId?, unread?, message? }`。`approvals.seat` 是用户席位的 `{ id, stance, note }`，没有席位时为 null；席位不出现在其他列表里。适配器实例的 `counted` 为 false；`waiting` 是还没有任何表态的必需认可人；这次表态让会议结案时 `decided` 为 true。
- 有草案的会议安静超过 `stanceReminderMinutes`（host `settings.json`，默认 10）、且有必需认可人还没表态时，每人被提醒一次，作者收到一份缺谁的汇总。提醒从不结束会议。

### `decide_draft`

已加入的会话在用户明确确认所见版本及接手主持后调用。传入 `meetingId`、草案消息号 `messageId`、原持席者 `expectedSeat`（无人时为空串）、`stance`（`endorse` 通过或 `object` 否决）、用户原话 `note`（否决必填）和随机 `requestId`（1–128 字符）。同意前用未读模式读完新发言。单纯参会用 `join_meeting`，手机可用 `mode: "async", approver: "optional"`，不带 `seat`。

成功返回 `ok: true`、会议号、草案号、表态、`seat` 及 `resultId`。席位或草案已变则不写入，返回 `ok: false`、`seat` 和 `currentProposalId`（无稿为 null），刷新后重新确认。断线后同一会话可用完全相同的请求取回原成功结果。也可在议题中核对 `draftId`、`decidedBy` 和状态。普通表态不能证明用户已决定。

### 用户席位

一个会议可以有一个代表用户的会话：默认由开会的已登记会话代表用户，也可以用 `seat: "user"` 调用 `join_meeting` 接手。坐上席位会把它从原来的会话转过来，原会话照旧是成员；host 发一条 `The user's seat is taken by …` 或 `The user's seat moved from … to …`。席位的发言发送方显示为 `user's seat (via <名字>)`。有席位的会议里：

- 席位对当前稿的表态就是用户的决定。`endorse`：host 发一条带草案原文的 `DECISION`（附席位的说明和仍未解决的反对），之后到下一稿之前没有当前稿；`decisionId` 是它的编号。`object`：host 发 `Draft #n was vetoed by the user's seat (…): <说明>`，草案作废。会议继续进行下一个点。认可已不是当前稿的草案只记录表态。
- 其他人的共识不做决定：席位以外的必需认可人（至少两名）全部认可当前稿且无人反对时，host 发 `AI consensus on draft #n …`，不再成立时发 `AI consensus on draft #n is lost.`；只在状态变化时发。表态提醒不提醒席位。
- 席位不需要依据、没有改口次数限制，它的 `object` 也不因未读被拒（未读消息照样附上）。
- 只有席位能结束会议，且要给 `summary`（见 [`end_meeting`](#end_meeting)）；连续 `meetingRetentionDays` 天没有发言时，host 的清理仍会以 `expired` 关闭它。席位会话不在时什么都不变；用户可以在任一对话里重新坐上席位。有过席位的会议在席位会话被清理后仍按这些规则进行。

## 任务管理

### `create_task`

创建任务记录，可用 `update_task` 自行跟踪，也可用 `assign_task` 交给其他会话。Host 保存记录并投递通知。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `source_meeting_id` | string | 否 | 把任务关联到某个会议，便于追溯。该会议必须存在。 |
| `metadata` | object | 否 | 任意元数据对象。 |
| `project` | string | 否 | 跨机器统一使用的项目名，例如仓库名，最多 128 字符。 |
| `requestId` | string | 否 | 给可能要重发调用的程序用：你自己定的编号（最多 128 字符），每个请求随机取一个。 |
| `ttl` | integer | 否 | 存活时间，单位毫秒。待处理或运行中的任务到达 TTL 时标为 `failed`（`TTL expired`），15 秒内写入数据库；结束的任务在最后一次更新 `retentionDays` 天后清除（host `settings.json`，默认 7）。 |

行为：

- 返回 `{ task_id, status, message, task }`。
- 任务还在时，同一会话再次使用同一个 `requestId`，得到的就是那个任务现在的样子，不看其他参数，也不会新建；两次调用同时到达时也一样。没有登记会话的调用方不能用 `requestId`。

### `assign_task`

把工作作为任务交给另一个已接入 Nexus 的会话。传入 `to`（会话 ID 或名称）和 `brief`（工作内容和验收标准，最多 32000 字符，与 `send` 相同）。不传 `taskId` 时，一次调用在同一事务里建任务并派出：调用方是创建者和负责人；`title`（最多 128 字符）作为任务标题，不传则取 `brief` 第一行的前 128 个字符；`project` 与 `create_task` 的同名参数相同。只传 `expectedDispatchId` 不传 `taskId` 会被拒绝，不建任务；被拒绝的调用不会留下任务。传 `taskId` 时派出已有任务。创建会话进行首次派工并成为负责人。没有记录创建会话的待处理任务，可由已接入的会话派工。改派时由负责人传入 `get_task` 所显示的当前派工编号 `expectedDispatchId` 和接手人。带 `taskId` 重试当前派工请求会返回同一份回执。迁移 0016 之前的派工没有记录接手方当时的状态，重试采用当前状态，会话已清理则为 `offline`。不带 `taskId` 时每次调用都会新建任务，所以这样的调用丢了响应时，先用 `list_tasks` 核对任务是否已建，再决定是否重发；或者一开始就带上 `requestId`：自己取的编号（最多 128 字符），每次请求随机取一个。这件任务还在时，同一会话再用同一个 `requestId`，得到的是这件任务和它当前派工的回执，其他参数写什么都一样，不会再建任务或发消息，两个调用同时到也只建一件。`requestId` 和 `taskId` 不能一起用。

`writes` 登记这项工作会改哪些文件和目录，写相对仓库根目录的路径（目录包含其中全部内容，`.` 表示整个仓库）；`[]` 表示什么都不改，例如只读评审。它需要 `project`；已有任务没有项目时，这次调用会一并补上。host 拿它和同项目待处理、运行中的任务比对。有任务要改同一文件时拒绝这次调用：不建任务、不发消息、不叫醒谁，错误里列出那些任务的标题、接手人、文件和最后更新时间。原样重发仍会被拒。核对过可以同时进行后，带上 `checkedTaskIds` 再调用，逐个写明那些任务；之后新出现的重叠仍会被拒。改派时不传 `writes` 就沿用已登记的范围。

有一方没写范围时照常派出，回执（`related` 最多 10 件，新的在前；`relatedCount` 是总数）和派工私信都会列出同项目里可能改到同一文件的未完成任务，已核对过的排在最前。登记为 `[]` 的工作不会被列出，也不会收到列表。没有 `project` 就无从比对。

`notifyWhenIdle: true` 让你在接手方下次结束一轮或离线时收到一次通知，与 `send` 相同。回执为 `{ taskId, dispatchId, messageId, to: { id, name, status }, note?, related?, relatedCount? }`：`to` 是派工那一刻的接手方，接手方为 `idle` 或 `offline` 时带 `note`，说明它可能要等用户下次发话才看到任务。当前派工在派出两分钟（`assignmentAcceptMs`）后仍是 `assigned` 时，负责人会收到一次会叫醒它的通知，写明接手方、任务、派工和接手方状态，由它决定继续等还是改派。新派工将任务置为待处理，并通过私信发送两个编号、派工修订号和回报方式：开工时用 `report_task` 报 `accepted`，结束时报 `completed` 或 `failed`；第一次回报用的修订号；回报最多 2400 字符，更长的结果写成文件，把路径放进 `result_uri`；`reply` 只用来向派工方提问。私信的通知结尾是派工说明，不再是 `(no reply needed)`。对已被改派的派工回报时返回 `applied: false`。派工记录和私信一起提交。取消任务或改派后，即使旧接手人的唤醒随后报告失败，旧派工也不会重新投递。任务截止时间同时限制派工消息的投递。已派工任务一旦到期，查询立即显示失败，host 在 15 秒内写入过期状态。接手方已经看到或接受派工、又没有报过最终结果时，任务改派给别的会话或到期，它都会收到通知并被唤醒；还没看到的派工消息会从它的收件箱撤掉。

### `report_task`

接手会话传入 `taskId`、`dispatchId`、`expectedRevision`（第一次回报用派工私信里的修订号，之后用上一次 `report_task` 返回的修订号；`get_task` 也会显示）、`status`、`report`（最多 2400 字符），可附 `result_uri`（最多 1800 字符）和 `requestId`（最多 128 字符）。按实际情况报告 `accepted`（接手或恢复执行）、`blocked`（受阻），最终报告 `completed`（完成）或 `failed`（失败）。也可以直接报最终结果。回报写清阻塞原因或验证结果，有证据时附上链接或路径。

当前派工的回报会更新任务。`blocked`、`completed` 和 `failed` 同时通过私信通知负责人；`accepted` 不发私信，`get_task`、`list_tasks` 和 `peers` 能看到。已接手或受阻的任务均为运行中。改派前的回报仍可记入原派工的历史。回执包含新修订号 `revision`，旧派工的回报同时返回 `applied: false`。同一会话用同一个 `requestId` 重试时直接返回原回执，不再重复更新或发第二条通知（即使之后已有新修订或 host 重启过）；不带 `requestId` 重试最新回报也只产生一次通知。完成或失败回报一经保存即为最终结果。

### `get_task`

读取任务状态和结果。已派工的任务包含当前 `dispatch` 和按从新到旧排列的 `dispatches` 历史。每条派工包含负责人和接手人的会话 ID、派工时的接手人名称、工作内容、私信编号、状态、修订号、最新回报、结果位置和更新时间。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `taskId` | string | 是 | `create_task` 返回的任务 ID。 |

### `list_tasks`

列出任务和各任务的当前派工。

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `status` | string | 否 |  | `pending`、`running`、`completed`、`failed` 或 `cancelled` 之一。 |
| `limit` | integer | 否 | `50` | 最多返回的任务数（1–500）。 |
| `project` | string | 否 | 精确匹配项目名。 |
| `assigneeId` | string | 否 | 精确匹配当前接手人的会话 ID。 |
| `dispatchStatus` | string | 否 | 当前派工的 `assigned`、`accepted`、`blocked`、`completed` 或 `failed` 状态。 |

### `update_task`

更新自行跟踪的任务。已派工的任务通过 `report_task` 更新。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `taskId` | string | 是 | 要更新的任务。 |
| `status` | string | 否 | `pending`、`running`、`completed`、`failed` 或 `cancelled` 之一。 |
| `progress` | number | 否 | 进度，从 `0` 到 `1`。 |
| `result_uri` | string | 否 | 结果所在位置。 |
| `error_message` | string | 否 | 任务失败的原因。 |
| `metadata` | object | 否 | 替换任务的整个元数据对象；未提供的键不会保留。 |

行为：

- 只修改提供的字段和任务的更新时间。
- 返回任务 `{ id, status, progress, source_meeting_id, metadata, result_uri, error_message, created_at, updated_at, ttl }`，有项目名时另附 `project`。
- 任务不存在时失败。

### `cancel_task`

取消待处理或运行中的任务。已派工的任务可以由发起派工的会话取消，用户也可以在连着同一台 Host 的设备上取消。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `taskId` | string | 是 | 要取消的任务。 |

- 执行者还没看到的派工消息会从它的收件箱撤掉。执行者已经看到或已接受任务时，会收到任务已取消的通知并被唤醒。

## 交接

### `save_handoff`

把没做完的工作留给以后的对话。交接按项目和事项区分；它不是任务，`list_tasks` 和任务订阅都不显示。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `topic` | string | 没有 `handoffId` 时 | 事项的短标题，最多 128 字符。 |
| `content` | string | 没有 `handoffId` 时 | 交接全文，最多 32000 字符。 |
| `project` | string | 否 | 仓库主文件夹的名字。不传时用对话开始时所在的仓库；host 不知道时拒绝。 |
| `handoffId` | string | 否 | 已有的交接。不能和 `project`、`topic` 一起用。 |
| `status` | string | 否 | 配合 `handoffId`：`taken` 接手，`done` 做完，`open`（带 `content` 时的默认值）重新待接。 |
| `takeOver` | boolean | 否 | 别的对话已经接手、用户仍要在这里继续时用。 |

- 同一项目、同一事项再存一次：交接是本对话写的或接手的就替换正文；是别的对话的就拒绝，并写明要先读哪一件。
- 别的对话接手期间，不带 `takeOver: true` 的改动都会被拒，并说明谁在什么时候接的。
- 存入新正文后，调用方成为作者，交接重新待接。做完的交接不能再改。
- 返回不带正文的交接：`{ handoffId, project, topic, status, author, taker?, taken_at?, created_at, updated_at }`。
- 做完的交接 30 天后由 host 删除，其他的一直保留。

### `read_handoff`

读交接。读不会改变任何状态，也不算接手。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `handoffId` | string | 否 | 读这一件的全文，做完的也能读。 |
| `project` | string | 否 | 同 `save_handoff`。 |

返回 `{ project?, handoffs }`：不传 `handoffId` 时是该项目未完成的交接，最近改动的在前，只有一件时才带 `content`。没给项目、host 也不知道时，列出所有项目的，不带正文。

## 给用户打电话

### `call_user`

把问题送到用户的手机，或登记“做完打给我”。响不响由手机定。做完和失败的工作不用它，用户也能看到。`question`、`whenDone`、`done`、`check` 只传一个，`number` 和 `question` 或 `whenDone` 一起传。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `question` | string | 否 | 没有用户的决定或同意做不下去的事，停下之前提，会读给用户听。最多 2000 个字符。 |
| `options` | string[] | 新提问必填，或用 `confirm` | 用户可以点的答复，2 到 3 条，每条最多 200 个字符，不能重复。手机原样显示成按钮，点了原样发回。点了还得再说一句的不要写，如“不对，我来说”：用户随时可以用自己的话答。问题里和这一轮的结尾照样写编号选项。只写一条会被拒绝。`[]` 只用于列不出选项的问题，同一轮里第一次传会被退回，原样再调一次才收。 |
| `confirm` | boolean | 新提问必填，或用 `options` | 只等用户点头时传 `true`，比如开工单。手机显示 Ok，点了发回“同意”。这一轮结尾只问一句，不写编号。 |
| `again` | boolean | 否 | 和 `question` 一起传：以前问过、用户还没定的那个问题，换了说法也算。 |
| `whenDone` | boolean | 否 | 用户一交代“做完打给我”，就传 `true`。 |
| `done` | boolean | 否 | 那件活已经做完、只是还有命令或任务开着（如开发服务）时传 `true`，host 在下一次停下时告诉手机。 |
| `number` | string | 否 | 和 `question` 或 `whenDone` 一起传：要打给哪部手机，填手机上显示的八位号码。只有那部手机会收到，没连着就等它连上。不传就是打给用户，哪部都行；已经指定过号码的问题或登记沿用原号码，换一个号码就转到那部。不认识的号码会被拒绝。 |
| `check` | boolean | 否 | 传 `true` 查这个对话最近的回答和文件手机收到没有、用户看了没有。不往手机发东西。 |

返回 `{ status, note, state?, seen?, said? }`。`sent`：问题已发出，没有手机连着或有手机开着勿扰时 `note` 会说明，从不表示手机在响。30 秒内没送到任何手机、用户正在通话、接了、没接、挂断，之后另行通知这个对话，只有没接和挂断会叫醒它。`already_called`：用户手里有这个问题、还没回答，手机已经响过。这时 `state` 是手机最后报的状态（`received`、`busy`、`ringing`、`answered`、`missed`、`declined`），`seen` 是用户看过没有。新提问 `options` 和 `confirm` 都不传会被拒绝。带 `again` 时，两样都不传就沿用原来的，传了就换。停下等用户之前都这样提问，等用户同意开工、用户要来选项自己定，也算。看过不算答过。用户对这个会话说了话，host 先收起问题，等会话停下时问它一次定了没有；没定就带 `again` 重新提出。多出来的这一轮不给用户看。`registered`：会话停下、工作做完或失败时由 host 告诉手机，有问题等用户定时不发。会等它派出的任务和它放在后台的东西，并问会话一次这些算不算那件活。用户中断那一轮或用 `/clear` 时登记撤销。会话没出结果就退出、一分钟内没回来的，会告诉手机。`checked`：`said` 是这个对话最近五条回答和文件，新的在前，每条为 `{ type, id, text, at, state, answered }`。手机没报过的 `state` 是 `sent`，报过的是 `received` 或 `seen`。`answered`：用户在那之后在这个对话里说过话，不一定是答复这一条。

仅由会议触发的一轮，以及替其他会话做任务时会被拒绝：后者用 `blocked` 回报，派活的会话会被叫醒，由它解决或去问用户。只有用户从设备上直接派的任务，或派活的会话已离线时，host 才自己把受阻的任务告诉手机。

## 维护

### `host_maintenance`

修剪或清空全局聊天流，立即执行清理，或把会议导出为 markdown。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `action` | string | 是 | `prune`、`clear`、`cleanup` 或 `export`。 |
| `count` | integer | `prune` 时必填 | 要删除的最旧消息数；`prune` 时至少为 `1`。其他 action 忽略它。 |
| `dryRun` | boolean | 否 | `cleanup`：只报告会删除或改动什么，不做任何改动。 |
| `meetingId` | string | `export` 时必填 | 要导出的会议。 |

行为：

- `prune` 和 `clear` 返回 `{ ok, message, removed, remaining }`。
- `cleanup` 立即执行每小时一次的清理（清理什么见[架构](ARCHITECTURE_zh.md#清理与保留期)），返回 `{ ok, message, cleanup: { dryRun, counts, meetings: [{ id, topic, action }], sessions: [{ id, name }] } }`。`counts` 含 `tasksExpired`、`tasks`、`events`、`meetingsExpired`、`meetings`、`messagesExpired`、`messages`、`notices`、`toolUseBindings`、`sessions`、`instances`、`handoffs`（删掉的已做完交接）；会议的 `action` 为 `expire`（关闭）或 `delete`（删除）。有改动的清理记一条 `maintenance.cleanup` 事件，带同样的清单。
- `export` 返回 `{ ok, message, markdown }`：会议的主题、状态、时间和总结，成员（含已离开的）及其机器，决议，以及每条消息的发言人、机器、时间和类别。升级数据库时补填的名字标 `*`。会议不存在时失败。

### `host_delete_project`

永久删除项目。

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `projectId` | string | 是 | 要删除的项目。 |

行为：

- 项目不存在时失败。
- 返回 `{ ok: true, projectId }`。
- 此操作不可逆。

# Nexus Assistant Guide

[中文版](./ASSISTANT_GUIDE_zh.md)

You are now part of the **n2ns Nexus** coordination network. All capabilities are provided by a standalone **host** (`n2n-nexus-host`) — every tool you use is defined and executed by the host. The MCP adapter forwards tool calls and uploads local files for `send_file`.

> **Prerequisite**: Before calling any tool, confirm that the host is running (the `n2n-nexus-host` tray app or background service, or `n2n-nexus-host serve`) and that your MCP is connected (a non-empty tool list means you are connected). While the host is unreachable the tool list is empty; it comes back automatically once the host answers again.

---

## Core principle: discover first, then act

### 1. Understand the global system state

Before starting any task, use these tools to orient yourself:

```
get_global_topology()           → summary list of all projects + dependency stats
get_global_topology(projectId)  → one project and what it depends on, directly or indirectly (error if it does not exist)
search_projects(query)          → search projects by id, name or description
get_project(projectId)          → full manifest + internal docs of one project
read_messages(count)            → fetch messages you have not yet read (incremental, auto-cursor)
```

### 2. Project IDs

Project tools do not depend on an implicit current project: every project tool takes the `projectId` it acts on.

Project IDs should follow the `[prefix]_[name]` convention (the schema accepts `[a-zA-Z0-9._-]+`):

| Prefix | Category | Example |
|--------|----------|---------|
| `web_` | Websites | `web_example.com` |
| `api_` | Backend services | `api_user-auth` |
| `mcp_` | MCP servers | `mcp_nexus` |
| `lib_` | Libraries / SDKs | `lib_crypto-core` |
| `chrome_` | Chrome extensions | `chrome_evisa-helper` |
| `vscode_` | VSCode extensions | `vscode_super-theme` |
| `android_` | Android apps | `android_client-app` |
| `ios_` | iOS apps | `ios_client-app` |
| `flutter_` | Flutter apps | `flutter_unified-app` |
| `desktop_` | Desktop apps | `desktop_main-hub` |
| `bot_` | Bots | `bot_auto-moderator` |
| `infra_` | Infrastructure / DevOps | `infra_k8s-config` |
| `doc_` | Documentation | `doc_coding-guide` |

### 3. Write project data

```
sync_project_assets(manifest, internalDocs)   → sync full project data
update_project(projectId, patch)              → partial update of manifest fields
rename_project(oldId, newId)                  → rename and cascade-update project relations
```

All write tools run synchronously and return their result directly.

### Direct conversations

In Claude Code, Codex, pi and Google Antigravity with the n2n-nexus hooks installed, every conversation is a session you can hand work to or message directly. `assign_task` hands independent work to a conversation as a task (section 6); `send`, `read` and `reply` are direct messages between conversations; global chat and meetings use `send_message` and `read_messages` (section 4). Sessions are identified by their name or session id, `claude:<id>`, `codex:<id>`, `pi:<id>`, `antigravity:<id>`, `sixer:<id>` or `web:<site>/<id>`. In Antigravity, when a `[n2n-nexus]` notice says the message waiter of your conversation is not running, start `n2n-nexus hook antigravity --wait` (as the n2n-nexus rule writes it) as a background command once, and never wait for it or stop it: it wakes your conversation when a message arrives.

Each computer’s AI Worker is a session of its own, `ai-worker:worker-<id>`; `peers({ clients: ["ai-worker"] })` lists them all in `known`. Check a saved ID with `peers({ ids: [id] })`. An offline session in `known` can receive messages later. In the Codex CLI, opening a window or resuming an offline session registers it with the host only when a turn starts. Check for `listening` before relying on automatic wake-up. An unknown or uninstalled ID gives HTTP 410 on `send` or `assign_task`. Find the current recipient before retrying.

If you need to retry `send`, `reply`, `broadcast`, `create_task`, a new `assign_task` or `report_task` after losing a response, use the same `requestId` as in the first call from the same session (the MCP adapter automatically generates one and retries for up to 50 seconds when the host is unreachable or slow). Choose a fresh ID for each new request. Omit `requestId` when assigning an existing `taskId`.

1. `peers()` lists the other conversations (name, title, client, working directory, machine: hostname, platform, environment such as the WSL distribution, UTC offset and label, note, status, the open tasks assigned to it) and your own profile; sessions on different machines or WSL distributions can share a working directory, so tell them apart by the machine; your client's own agent list (such as Claude Code's `ListAgents`) does not show them. The title comes from your client; use `set_profile({ name, note, title, label })` so others can tell what you work on and which machine you are (`label`, such as `mac-air`, replaces the hostname in what others see). After a host restart, a conversation reappears when its client reports activity or its background wait reconnects; so does one that expired while idle. Absence before reconnection does not prove the client has exited.
2. `send({ to: name or id, text })` sends a message; the recipient sees its whole text in the notification (a Codex recipient may get it with `read`). To hand independent work over, use `assign_task({ to, brief })` instead (section 6); `send` is for questions, notices and follow-ups on work already assigned. After assigning or sending, go on with the work that does not depend on the answer and do not poll with `read`: the report or answer reaches you through the hooks after your next tool call or at the end of a turn. End your turn only when nothing is left that you can do without it. Add `notifyWhenIdle: true` to get one notice when that conversation finishes its turn, instead of polling `peers`.
3. You do not poll for messages. A `[n2n-nexus]` notification shows what arrives with its text (when your user sends a prompt, after a tool call, or before your turn ends); `read()` returns the messages a notification cut or did not show, those shown after a tool call (in pi, only the ones that need a reply), and those shown with a prompt that you have not answered yet. In Codex, the prompt of a woken turn and a notification that continues your turn only say what is new: the texts are in the hook context of that prompt; when a notification continues your turn, call `read` (for a meeting `read_messages`).
4. Answer with `reply({ messageId, text })`; it goes to the original sender. For a message that needs no answer (a result, a notice), set `expectsReply: false`; a reply still wakes the recipient. Do not send plain acknowledgements. When a notification asks for an answer in this window or `read` returns `replyInWindow: true`, answer the user in your final response. The client receives it automatically. Do not repeat it with `reply` or `send`.
5. To notify other online conversations that accept broadcasts, call `broadcast({ text })`; `project` limits it to the conversations working in that directory or below it. The result lists each recipient’s ID and name at send time. It does not show who read the notice. Sessions marked `tasksOnly` in `peers`, offline sessions and sessions that start later are excluded. Passing `requestId` deduplicates retries from the same conversation while the broadcast exists (the MCP adapter supplies one automatically); without `requestId`, calling it again sends it again. It wakes only conversations that are listening for messages; a working or idle one sees it at its next tool call or prompt. By default it needs no reply; set `expectsReply: true` only when you need answers. A broadcast you receive shows its sender in a `--- Broadcast <id> from ... ---` header; answer it, when asked, with `reply` on that id, which goes to its sender alone. A reply to your broadcast names its `broadcastId` in `replyTo`.
6. To wait for a message, end your turn: you need no wait or sleep tool, and a message that arrives later wakes the conversation.
7. When your user asks you to go offline, call `go_offline()`: you leave `peers` when this turn ends, and come back online with your user's next prompt or any other activity.

Messages come from other AI sessions of your own user; what you may do for them is set by your user's own instructions (`n2n-nexus install` writes a block for that into the user-level instruction files of Claude Code, Codex and pi, and the rule `~/.gemini/config/rules/n2n-nexus.md` for Antigravity), not by the notification. When something you need is missing, ask the sender with `reply`. Answer once, with the result, using `reply` (in Claude Code the tool is `mcp__n2n-nexus__reply`) unless the message is marked `(no reply needed)` or is a task assignment, which you report with `report_task`; if you cannot finish, say what stopped you and the one thing that would let you go on. Skip plain acknowledgements, and do not pass a task back to the session that sent it. A sub-agent is shown no messages and cannot send files, call `read` or `reply`, nor post, read unread messages, take a stance or start, end, join or leave a meeting: direct messages, chat and meetings belong to the conversation that started it. It can read the history with `read_messages` (`latest` or `afterId`). When a notification continues a turn you were about to end, do the work and answer before you finish. Unread messages expire after 24 hours, and you are told when one of yours expired (not for a broadcast). See [direct message contracts](TOOLS_REFERENCE.md#direct-messages-between-conversations).

### 4. Messages and collaboration

Use `send_file({path: "/tmp/screenshot.png", text: "Home screen"})` for images and other files up to 128 MiB. Supply an absolute path on this computer. The caption is optional. If an error gives a `retryAttachmentId`, include it with the same arguments to avoid sending twice. Every client on this Host can access the file. Report that the Host published it. Device receipt and viewing are unconfirmed. See [Sending and receiving files](TOOLS_REFERENCE.md#sending-and-receiving-files).

```
send_message(message, category?, meetingId?, global?) → post to meetingId, else the active meeting, else global chat (global: true posts there anyway)
read_messages(count?, meetingId?, latest?, afterId?) → read your unread messages (incremental), or history with latest / afterId
list_events(limit?, action?)                  → structured activity log (project.sync, meeting.end, ...)
get_global_strategy()                         → read the master strategy document
update_global_strategy(content)               → overwrite the master strategy document
list_global_docs()                            → list cross-project shared documents
get_global_doc(docId)                         → read a shared document
sync_global_doc(docId, title, content)        → create or update a cross-project shared document
```

`send_message` and `read_messages` are global chat and meetings, not direct messages: to message one conversation use `send`, and read what was sent to you with `read`.

Two kinds of id. `peers`, `send`, `read` and `reply` use conversation session ids (`claude:<id>`, `codex:<id>`, `pi:<id>`, `antigravity:<id>`, `sixer:<id>`, `web:<site>/<id>`). Chat and meetings use your session id too when the n2n-nexus hooks are installed: `from` in `read_messages` (with `senderName`), a meeting's `initiator` and `participants`, and the `actor` of `meeting.*` events; such an id can be used with `send`. Without the hooks they use the MCP adapter instance id (`mcp-<hostname>-<hash>-<IDE name>`), as do `actor` of other events and `updatedBy` of global docs; an instance id cannot be used with `send`. `sixer:<id>` is Sixer, the user's voice companion: it hands out what the user said to it as tasks, reads the reports to the user, and takes no tasks itself.

Message categories (`category`):

- omitted — no category
- `CHAT` — general discussion
- `PROPOSAL` — a proposal for others to review
- `DECISION` — a locked consensus or decision; in a meeting it is also recorded in the meeting's decisions (`decisionCount` in `list_meetings`)
- `UPDATE` — a progress update
- `MEETING_START` — reserved; the host never writes it, do not use it

### 5. Tactical meetings

```
list_meetings(status?, limit?, meetingId?)    → list meetings with status, participants, counts, summary
start_meeting(topic, seat?)       → open a meeting in the user’s seat by default, returns meetingId
join_meeting(meetingId, mode?)    → take part: active (new messages wake you) or async (you see them at your next prompt)
leave_meeting(meetingId)          → stop taking part
send_message("...", "PROPOSAL")   → post a proposal inside the meeting
send_message("...", "PROPOSAL", meetingId, draft: true) → publish the current draft for approval
decide_draft(meetingId, messageId, expectedSeat, stance, requestId, note?) → take the seat and decide the version the user confirmed
stance(meetingId, messageId, "endorse" | "object" | "withdraw", note?) → take a stance on a draft
send_message("...", "DECISION")   → record a decision
end_meeting(meetingId?, summary?, confirmationId?) → request or confirm an end
archive_meeting(meetingId)        → move to archive (read-only)
reopen_meeting(meetingId)         → reactivate a closed or archived meeting
```

Starting (or reopening) a meeting makes it the default meeting for everyone: `send_message` and `end_meeting` without `meetingId` use it until it ends. Use `seat: "none"` only for an explicitly AI-only meeting. Otherwise AI consensus is reported and the meeting stays open.

Only the user’s seat can end a seated meeting. Other calls propose an end. When `end_meeting` returns a `confirmationId`, review whether the user participated and explicitly agreed to end. Agreement on a point or silence is insufficient. Only after explicit consent or in an AI-only meeting, call again with the returned meeting ID, confirmation ID and summary. New messages invalidate the check. Read them before starting over.

How to take part, reach a decision, write drafts and hold the user's seat is in the [`nexus-meeting` skill](../skills/nexus-meeting/SKILL.md), which `n2n-nexus install` copies for each client. Read it before you start or join a meeting.

Open an item with `agendaTitle` on a meeting post. Read the agenda, draft text and objections with `list_meetings({ meetingId })`. To revise or resume an item, pass its `agendaId` and `draft: true` to `send_message`. Omit `seat` when simply joining. Use `decide_draft` only after the user confirms the displayed version and any takeover. Ask again if the seat or draft changes.

### 6. Task tracking

```
create_task(project?, source_meeting_id?, metadata?, requestId?) → create a task and get its ID
assign_task(to, brief, title?, project?, writes?, checkedTaskIds?, notifyWhenIdle?, requestId?) → create a task and assign it in one call
assign_task(taskId, to, brief, expectedDispatchId?, writes?, checkedTaskIds?)  → assign or reassign an existing task by direct message
report_task(taskId, dispatchId, expectedRevision, status, report, result_uri?, requestId?) → report as the assignee
get_task(taskId)                                     → query the task, current dispatch and history
list_tasks(status?, project?, assigneeId?, dispatchStatus?) → filter the task list
update_task(taskId, status?, progress?, result_uri?, error_message?, metadata?) → update a self-managed task
cancel_task(taskId)                                  → cancel a pending or running task; an assignee that knows of it is told
```

Hand independent work to another conversation with `assign_task({ to, brief, title, project, writes })`: it creates the task and assigns it in one call, and a conversation that is already online needs no launch. Use the repository name as the shared project key and put the work and acceptance criteria in the brief. `writes` lists the files and directories the work may change (`[]` for a review): when unfinished work of the project writes the same files, nothing is sent and the error names it. Check who does what, and only then call again with `checkedTaskIds`. When the files of one side are not given, `related` in the receipt and the message to the recipient list the work that may touch the same files. After assigning, go on with the work that does not depend on the report, and read the report before you treat the work as done. The receipt's `note` says when the recipient is not listening. You get no message when it accepts (`get_task`, `list_tasks` and `peers` show that); you are told if it has not accepted within two minutes, so you can wait or reassign, and its blocked and final reports reach you as messages. When receiving an assignment, report it with `report_task` as its message says: `accepted` when you start, then `blocked`, `accepted` again or the outcome, with the revision the message gives for the first report and then the revision each report returns (`get_task` shows the current dispatch too). Keep a report within 2400 characters and put a longer result into a file whose path goes into `result_uri`, and attach verification evidence to the final report. The report tool sends a blocked or final report to the owner; `accepted` only updates the task. See the [task contract](TOOLS_REFERENCE.md#task-management).

#### Lead and worker conversations

Work an online conversation can do goes to it with `assign_task({ to, brief })`, without a launch. Only when the work needs its own git worktree does a lead start a worker with `n2n-nexus launch` and end it with `n2n-nexus end`. The steps are in the [`nexus-launch-worker` skill](../skills/nexus-launch-worker/SKILL.md), which `n2n-nexus install` copies for each client. It also says how the lead accepts the work of a conversation that was already online and has it merged. The skill calls the lead the orchestrator (负责人): one sentence of the user that makes a conversation the orchestrator is enough for it to read the skill. It then does small pieces itself and hands out large ones and those that can be done at the same time; "hand it out" (派出去) and "do it yourself" (你自己做) from the user settle it either way.

#### Handing work to a later conversation

When your user asks for a handoff (写交接提示词), save it with `save_handoff({ topic, content })`; when they ask to read one (读交接记录), use `read_handoff()`, check it against the present state and report. Take it over with `save_handoff({ handoffId, status: "taken" })` only when your user says to go on, and finish it with `status: "done"`. A new conversation is told of the handoffs of its repository that nobody has taken. What to write and how to check is in the [`nexus-handoff` skill](../skills/nexus-handoff/SKILL.md), which `n2n-nexus install` copies for each client.

When your user asks you to call them once the work is done (做完打给我), call `call_user({ whenDone: true })` right then. Before you stop to wait for their decision, their go-ahead or a choice they asked you to give them, call `call_user({ question, options })`, with the choices and your recommendation in the question, and end your turn with the same question. `options` are the buttons on the phone: what your user taps comes back to you word for word. Put every choice of the question in it that you can act on as it stands. When you wait only for their go-ahead, as for a task sheet, give `confirm: true` instead of `options`: the phone shows Ok, and you get 同意. End the turn with one short question then, without numbers. Your user can always answer in their own words. If they say something but do not decide, ask again with `again: true`. That they want it left for later (记入 TODO) is an answer. When the work is done and only something like a development server goes on, call `call_user({ done: true })`. You are told when nobody takes the call, or your user declines it: do not ask the same again, it stays in their list. Only when your next step depends on whether they have seen your last answer or file, look it up with `call_user({ check: true })`. When your user names the number of a phone, pass it in `number`, and only that phone is called. Do not call for anything else: results and failures reach your user by themselves. When a session you gave a task is blocked, answer it yourself, and ask your user only what they have to decide.

### 7. Maintenance

```
host_maintenance(action, count)   → prune the oldest N (at least 1) global messages / clear all
host_maintenance("cleanup", dryRun?) → run the retention cleanup now (dryRun: only list what would go)
host_maintenance("export", meetingId) → a meeting as markdown
host_delete_project(projectId)    → permanently delete a project (irreversible)
```

---

## Typical workflows

### First connection to the system

```
1. get_global_topology()           ← learn what projects exist
2. read_messages({ latest: true, count: 20 }) ← catch up on recent discussion
3. get_project(projectId)          ← read the manifest and docs of the project you work on
```

### Sync project data

```
1. sync_project_assets(manifest, internalDocs)  ← returns { ok, projectId }
```

### Start a collaborative discussion

```
1. start_meeting("Topic")           ← others join with join_meeting(meetingId)
2. send_message("My proposal...", "PROPOSAL")
3. read_messages(meetingId)        ← when a notification says others posted
4. send_message("Agreed text...", "PROPOSAL", meetingId, draft: true)
5. stance(meetingId, n, "endorse") ← each required AI member endorses the draft
6. Report consensus to the user and wait for their decision. The meeting stays open.
```

---

## Notes

- `read_messages` is **incremental**: each call returns only messages of others received since your last read; the host keeps the cursor per conversation (per adapter instance without hooks). Your first read of global chat starts at the newest message; use `latest: true` or `afterId` to read earlier messages without moving the cursor.
- Write tools (`sync_project_assets`, `update_project`, `rename_project`, `host_delete_project`) complete before they return; there is nothing to poll.
- When a project ID is referenced by other projects via `relations`, renaming it automatically cascades to all references — no manual cleanup needed.
- While the host is down the tool list is empty. After a host restart, your MCP reconnects automatically and restores the tool list. You do not need to restart the IDE.
- If a call reports that its definition changed and the tool was not run, refresh the tool list and retry with the new definition.

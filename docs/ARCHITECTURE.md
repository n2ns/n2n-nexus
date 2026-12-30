# Architecture & Standards

[中文版](ARCHITECTURE_zh.md)

## 🏛️ System Architecture

```
┌──────────────────────────────────────────────────┐
│              n2n-nexus-host (Go)                 │
│  Tray app, or a boot service (`service install`) │
│                                                  │
│  ┌──────────────────┐  ┌──────────────────────┐  │
│  │  HTTP API        │  │  Storage             │  │
│  │  GET  /health    │  │  one SQLite file     │  │
│  │  GET  /api/tools │  │  (nexus.db, WAL),    │  │
│  │  POST /api/tools │  │  numbered migrations,│  │
│  │       /call      │  │  one transaction     │  │
│  │  POST /api/hook  │  │  per write           │  │
│  │ GET /api/sessions│  │                      │  │
│  │ GET /api/link    │  │                      │  │
│  └──────┬───────────┘  └──────────────────────┘  │
│  Tools, conversations, LAN discovery, cleanup    │
└─────────┼────────────────────────────────────────┘
          │ HTTP  (NEXUS_ENDPOINT — cross-env capable)
   ┌──────┼──────┐
   ▼      ▼      ▼
MCP-A  MCP-B  MCP-C      hooks (Claude Code / Codex / pi / Antigravity)
(Win)  (WSL)  (VM)       POST /api/hook per client event
n2n-nexus (npm): stateless adapter, one per MCP connection
```

The host runs independently. Clients share its protocol.

- **`n2n-nexus-host`** (Go, `host/`): owns all data, tool definitions and business logic. Installed from GitHub Releases, Homebrew or Scoop.
- **`n2n-nexus`** (TypeScript, npm, `src/`): the client only — the MCP adapter (`mcp`), the hook command (`hook`), `install` / `uninstall` for Claude Code, Codex, pi and Google Antigravity, and `doctor`. `skills/` holds the skills that `install` copies for each client (`src/cli/skills.ts`). The local maintenance commands are `update` and `auto-update`. The npm updater stores a lock and pending hook refreshes per global prefix.
- **Direct clients** are the programs that call the host themselves, through `/api/link` or HTTP, under any client name but those of the four hook clients (`Hook.DirectClient`). They register with `SessionStart`, receive messages through `BackgroundWait`, which also gives them as data (`internal/agents/wake_items.go`), and acknowledge delivery with `WakeResult`. The host knows none of them by name, except that `web`, the Chrome extension in `adapters/chrome/`, has rules of its own. Sixer and AI Worker are separate applications of this kind. The host runs without any of them. See [Connect your own program](TOOLS_REFERENCE.md#connect-your-own-program).
- **`contract/`** is the single source of the host protocol: `tools.json` (generated from `tool-source/`, with every tool's name, title, description, annotations, input and output JSON Schema), `hook.json` (hook fields, `_meta` keys, the LAN discovery query, timings, limits, notification texts) and `errors.json` (endpoints, error body, status codes). The host embeds these files, the client reads `hook.json` at run time, and the conformance tests in `tests/conformance/` check a host against them. `GET /health` reports the host's `contractVersion`; `n2n-nexus doctor` compares it with the client's.

### Core Principles

1. **The host is the single source of truth** — all reads/writes, business logic, and tool definitions live in the host.
2. **MCP is stateless** — no hardcoded tool names, no local persistent data and no session of its own; conversations and direct messages live in the host.
3. **The host decides tool capability** — the adapter fetches `GET /api/tools` at startup, on reconnect, on an explicit repeat list request and when a tool call reports a revision mismatch.
4. **No local fallback** — if the host is unreachable, the MCP reports an error and retries every 3 s. No split-brain degradation. A tool call the host rejects (validation, not found, permission) is returned to the IDE as an error result (`isError: true`) and does not affect the connection; an unknown tool name is a JSON-RPC `-32602` error.
5. **Plain HTTP between MCP, hooks and host** — the client's hooks report conversation events and carry new-message notifications back to the model; the model reads the text with a tool.

### MCP Startup Flow

```
Read NEXUS_ENDPOINT (default: http://127.0.0.1:5688)
  │
  ├─ Serve stdio (MCP TypeScript SDK v2, serveStdio) and GET /api/tools once;
  │  the first tools/list waits up to 1 s for that fetch
  │     ├─ 2026-07-28 clients: server/discover, per-request _meta envelope,
  │     │  list_changed delivered on subscriptions/listen
  │     └─ 2025-era clients: initialize handshake, unsolicited list_changed
  │
  ├─ Nothing answers: say to install and start n2n-nexus-host on this machine,
  │  or on the remote machine for a remote endpoint; never start one
  ├─ A call not answered in time fails alone: tool list kept, no reconnect
  │
  ├─ If the host was down: retry loop (every 3 s)
  │     └─ GET /api/tools succeeds → cache tool list
  │           → notifications/tools/list_changed → IDE re-fetches
  │
  └─ stdin closes → stop retrying, close, exit
```

The adapter sends the list's `X-Nexus-Tools` revision with each call, including when discovery switches hosts. A mismatch returns HTTP 412 before execution. The adapter refreshes the list, notifies the IDE of changes and retries once if the requested definition is unchanged. A changed definition needs a new `tools/list` before the call can run.

The adapter's instance ID (the identity of chat and meeting calls from clients without hooks) uses the first client name seen on the connection, from the request's `io.modelcontextprotocol/clientInfo` (2026-07-28) or from `initialize` (2025 era), unless `NEXUS_INSTANCE_ID` / `--id` pins it. Every tool call carries it as `instanceId`. With the hooks installed, chat and meeting calls are identified by the conversation instead (`caller`, resolved through the hook's toolUseId binding, the Codex session id, the Antigravity conversation id, or for pi the adapter's parent process IDs and machine), so conversations sharing an instance keep their own unread cursors.

### Conversations and hooks

Each Claude Code, Codex, pi or Antigravity conversation is one session, `claude:<session id>`, `codex:<session id>`, `pi:<session id>` or `antigravity:<conversation id>`, using the ID the client itself assigns. `n2n-nexus install <claude|codex>` writes hooks that run `n2n-nexus hook <client>` on SessionStart, UserPromptSubmit, PostToolUse, Stop, Interrupt and SessionEnd (and, for Claude Code, PreToolUse on all tools, PermissionRequest, PostToolUseFailure, PostToolBatch, StopFailure and, handled by the client alone, CwdChanged). pi has no hook configuration: `n2n-nexus install pi` writes a pi extension that runs `n2n-nexus hook pi --client-pid <pi process>` on pi's `session_start` (SessionStart), `before_agent_start` (UserPromptSubmit), `tool_result` (PostToolUse; not for a call another tool made, such as the MCP tool a `codemode` script runs, so that an announcement goes with the result the model reads), `agent_settled` (Stop) and `session_shutdown` (SessionEnd), and the host keeps which session each pi process on each machine reported last (`pi_client_pids`), because pi's MCP tool calls carry no session of their own: the adapter names the processes above it, nearest first, and its machine, and the nearest one listed is its pi process. The extension does not send UserPromptSubmit for a run its Stop continued (the same turn, as in Claude Code), sends Interrupt with the current prompt ID when the user aborts a run, and sends no SessionEnd on `/reload`. It starts the background wait whenever pi goes to its prompt: after `session_start`, after a Stop and after an Interrupt. SessionStart and UserPromptSubmit also bring the directory the conversation is in now; the name of the session keeps the first one. Google Antigravity (the IDE and the `agy` CLI): `n2n-nexus install antigravity` writes the named hook `n2n-nexus` into `~/.gemini/config/hooks.json`, which runs `n2n-nexus hook antigravity <Event>` on SessionStart, PreInvocation and Stop. The hook command maps Antigravity's camelCase input onto the fields the host reads: `conversationId` is the session id, the first workspace path (else `cwd`) the working directory; an event whose `rootConversationId` names another conversation comes from a sub-agent, a sub-conversation the model started, and is not forwarded (verified on agy 1.6.1, 2026-12-20: a conversation's own events carry its own id there); the PreInvocation before a turn's first model call (`invocationNum` 0) is UserPromptSubmit and the later ones are PostToolUse (mid-turn news, nothing marked read); a Stop with `executionNum` above 0 is a continued Stop (`stop_hook_active`). The event is the registered argument, since older Antigravity versions sent no event name on stdin. The title is the `lastUserInput` of the conversation's first SessionStart, set once. The host answers Antigravity hooks in the shapes Antigravity reads: `{"injectSteps":[{"systemMessage":{"systemMessage": text}}]}` for added context and `{"decision":"continue","reason": text}` to continue a Stop; the hook prints `{}` when there is nothing. Antigravity has no SessionEnd hook. The hook command forwards the event's identifying fields to `POST /api/hook` and prints the host's answer; to every event it adds the conversation's machine (`hostname`: on macOS the computer name from `scutil --get ComputerName`, which unlike the host name is set by the user and does not change with the network, elsewhere the host name without `.local`; `platform` with `wsl` told from `linux` by `/proc/version`; `environment`, the WSL distribution from `WSL_DISTRO_NAME`, because distributions on one Windows machine share its host name; and `utcOffset`), which the host requires, stores with the session and shows after its name, because sessions on different machines or WSL distributions often share a working directory; on SessionStart, UserPromptSubmit and Stop it also adds the conversation's title (Claude Code and Codex; pi has none to read); on any error it exits 0 with nothing on stdout (Claude Code's SessionStart and CwdChanged hooks still print the `watchPaths` of the conversation's wake file) and one line on stderr (`[n2n-nexus] hook: …`), so a missing host never blocks the client.

```
Client event ──▶ n2n-nexus hook ──▶ POST /api/hook ──▶ session status, notifications
                                                        │
UserPromptSubmit / PostToolUse ◀── additionalContext ◀──┤  "2 unread direct messages ..."
Stop                           ◀── decision: block   ◀──┘  once per stop
```

Tool calls name their conversation outside the model's arguments. The adapter reads it from the request's `_meta`: Claude Code sends `claudecode/toolUseId`, which the PreToolUse hook bound to the conversation just before the call (verified: the call waits for the hook); Codex sends `sessionId` and `threadId`, the thread making the call; Antigravity (`clientInfo` `antigravity-client`) sends `antigravity.google/conversation_id`, the calling conversation (a sub-conversation also sends its root's `antigravity.google/root_conversation_id`, which the adapter forwards as `rootSessionId` when it names another conversation); pi sends neither, so the adapter names the processes above it, nearest first, and its machine (`clientPids`, `machine`). The adapter forwards it as `caller` in `POST /api/tools/call`. Because the identity is the conversation, not the adapter process, an adapter restart, a resumed conversation and a sub-agent all keep it, and one adapter can serve several Codex or Antigravity conversations. Inside a conversation the host tells a sub-agent apart where the client names it: Claude Code and Codex put `agent_id` in the input of a tool event that fires in a sub-agent, which the PreToolUse binding records for Claude Code, a Codex sub-agent's call carries its parent's `sessionId` with its own `threadId`, and an Antigravity sub-agent's call its root as `rootSessionId`, which the host takes as the session (verified on Claude Code 2.1.332 and on Codex 0.172.0 with `codex exec`, 2026-11-29).

Notifications carry each message whole (the texts of one notification together cut at `notifyTextChars`, 5000 characters; `read` returns a cut message), so the request reaches the model in the hook's injected context or Stop reason, where Claude Code weighs it as hook feedback, rather than only as tool output. They state facts only: the sender, the text, whether a reply is wanted and how to send it (for a Claude Code session also the tool's full name); they claim no authorization, because the client's own notices present hook output as something other than user input, and a claim in the hook text would only contradict them. Claude Code, Codex and pi act on another session's message only where the user's own instructions call for it, so `install` adds a marked block with that instruction to the client's user-level instruction files, the one place that grants it. A message shown whole is marked read when the announcement drives the turn (Stop, background wake; a failed wake restores eligible messages to unread and checks expiry before retrying, but a Stop text the client never read, because the user pressed Esc as it arrived, is gone with the message), and, if it needs no reply, when a prompt shows it. One that asks for a reply shown with a prompt, and every message shown after a tool call (where the client does not name its sub-agents, that context can be a sub-agent's, which the conversation never sees; pi, which has no sub-agents sharing a session and skips nested calls, marks a direct message shown whole there that needs no reply, such as a task report, read instead), stays unread until `reply` answers it or `read` returns it, so Stop still holds the turn once for it; the Stop of a turn that a Stop already continued holds nothing, so there a message that only a tool call showed and that is still unread counts as not announced again, and the background wait delivers it once. A tool call that the client says is a sub-agent's gets no notification at all, and `read`, `reply` and the chat and meeting tools that act as the conversation refuse a sub-agent (it can still read the history), so what is addressed to the conversation waits for the conversation, and only the conversation speaks, takes a stance and joins or leaves in its name. Codex shows the prompt of `codex queue` and the reason of a Stop in its chat, but not a hook's `additionalContext` (seen in the VS Code extension 26.1117.41037 on 2026-11-23, with a prompt the user typed and one from `codex queue`), so for Codex (`briefClient`) both only say what is new: a wake marks nothing and the woken prompt's `additionalContext` announces it with the texts, as the wake does in the other clients; a held Stop marks its messages announced but unread, the model gets them with `read` or `read_messages`, and those it does not read are offered again as after a tool call. The Stop hook never waits for messages: the client shows the turn as running until the hook returns, and holds what the user types meanwhile. This remains a trusted local host, not an authentication boundary: every process of the same operating-system user is trusted and could act as any conversation, and agents that must be isolated run as different users with their own hosts (see the local trust model in [SECURITY.md](../SECURITY.md)). See [tool reference](TOOLS_REFERENCE.md#direct-messages-between-conversations).

### Sessions, presence and waking idle conversations

A new conversation's SessionStart hook prints an introduction: its own name and ID, the other sessions that are not offline (up to five), how to use `peers`, `send` and `read`, that the client's own agent list does not show these sessions, and the collaboration rules (what a message may ask is set by the user's own instructions, with questions going to the sender; hand independent work on with `assign_task` and everything the recipient needs in its brief, and use `send` for questions, notices and follow-ups; after assigning or sending, go on with the work that does not depend on the answer instead of polling with `read`, end the turn only when nothing is left to do without it (ending the turn is how to wait: no wait or sleep tool, the message wakes the session), and read a task's report before treating the work as done; answer once with the result, or with what stopped the work and the one thing that would let it go on; no plain acknowledgements; no task passed back to its sender). The adapter also sends MCP server instructions with the same guidance. Within a user account and installation, sessions connecting to the same endpoint share one monitor over a local pipe or Unix socket. It checks process start times when available to detect PID reuse. After host restart or a long outage, monitoring can reattach when a new event or a reconnecting waiter establishes presence. A heartbeat alone cannot bring a session online. The monitor checks the CLI process every two seconds and sends a heartbeat every ten seconds. A confirmed exit ends the session. After the first heartbeat, 45 seconds of silence marks it offline. An idle waiter can reconnect. A new session replaces the old monitor. The host keeps this state in memory. Without a monitor, idle and working sessions expire after 30 minutes of inactivity. A heartbeat protects a long working turn, unless the process has hosted multiple sessions or a post-turn wait indicates that Stop may have been lost. A shared process cannot prove that any particular conversation is still active. Idle sessions still expire normally.

An idle conversation is not running, so hooks alone can only reach it when its user acts. To let AI sessions carry out each other's requests and answer without anyone typing, `install` adds a second Stop hook, `n2n-nexus hook <client> --wait`, that starts a background wait when a turn ends:

```
turn ends ──▶ Stop hook (announces unread, else ends the turn at once)
          └─▶ Stop hook --wait ──▶ POST /api/hook {BackgroundWait}  (up to 590 s per request, repeated for up to 24 h)
                                     │  session shows as "listening"
                                     ├─ new message ─▶ { wake: notification, dispatchId }
                                     │     Claude Code: asyncRewake hook exits 2, the notification starts a turn
                                     │     Codex: detached process (on Windows started by PowerShell's Start-Process, which
                                     │       passes no handles on: a process Node spawns would inherit the hook's output pipes
                                     │       and Codex would wait for them) runs `codex queue --thread <id> --message <one line>`,
                                     │       (the UserPromptSubmit hook of the turn it starts brings the texts)
                                     │       then reports POST /api/hook {WakeResult, dispatch_id, ok}
                                     ├─ any other event of the session ─▶ null (wait ends)
                                     ├─ the session ended (SessionEnd, or the Stop after go_offline) ─▶ { offline: true } (wait ends; Antigravity's waiter, whose end would start a turn, asks again after 60 s)
                                     └─ time runs out or host shuts down ─▶ { timeout: true } (ask again)
```

Claude Code omits the call ID from `PermissionRequest`. On `PreToolUse` and `PermissionRequest`, the client hashes the input locally with SHA-256 after sorting object keys recursively. It sends `tool_input_digest` alongside the tool name. Raw tool input and batch contents stay local. Only Nexus tools bind the caller identity. The host matches each request to a unique call in the current session and batch, then clears it by ID on `PostToolUse` or `PostToolUseFailure`. Missing or ambiguous matches stay pending until `PostToolBatch` or the turn ends. The host keeps this state in memory.

Claude Code ignores `asyncRewake` on `Interrupt`. A `UserPromptSubmit` hook starts a standby `BackgroundWait` with `turn_wait: true`, in a detached process: the hook itself returns at once, because Claude Code 2.1.358 waits for an `asyncRewake` hook on `UserPromptSubmit` before it answers the first prompt after resuming a conversation that used a voice call. The detached wait hands a wake over through two files in `~/.local/state/n2n-nexus/claude-wake`, named after the session: it writes the text, then the wake file, which the conversation watches because `SessionStart` and `CwdChanged` return it in `watchPaths` (a directory change drops the watch list). The change runs the `FileChanged` hook `n2n-nexus hook claude --wake` (`asyncRewake`), which takes the text and exits 2. The wait reports `WakeResult`; when no hook took the text within 10 s, it takes it back, reports `ok: false` and waits again with the delays of the Codex wait. A conversation started before its hooks were updated has no watched file, so its standby wakes fail this way and the messages wait for the user's next prompt. An `Interrupt` or `StopFailure` hook ends the working state and allows new messages to wake the session. When both IDs are present, the hook must match the current `prompt_id`. A submission without an ID clears the previous ID. Compaction preserves the current ID and pending approvals. The standby wait stays open when the turn is silent past the inactivity limit. Items pending at interruption stay unread until a manual prompt. Normal completion uses the existing Stop waiter.

Codex runs only `Interrupt`, not `Stop`, for a turn the user stops (measured with Codex 0.180.0 on Windows, 2026-12-30), and stops its hooks after 3 s. The turn shows as running until those that are not `async` end. So `install codex` registers the event and an `async` background wait on it; the notification sends the `turn_id` as `prompt_id`, the wait names no turn. Items pending at the interruption stay for the user's next prompt, as with Claude Code and pi, also when the host restarts meanwhile (table `interruptions`). The host answers an `Interrupt` of pi with `{ "holds": true }`: only then does the extension open the wait, because a host up to 0.23.0 would wake pi at once with what was pending. An `Interrupt` that arrives after the `Stop` of the same turn changes nothing. After an interrupt Codex also holds back what `codex queue` adds until the user goes on or its queue is started in Codex itself, and the command succeeds all the same (measured with its app-server); nothing outside can start it. So a wake queued after an interrupt leaves the session `idle` until its `UserPromptSubmit` shows that the turn began, and the message comes with the user's next prompt at the latest. Codex asks for trust in new hooks: `install` and the automatic refresh of the hooks give it, and `doctor` names what is missing.

If the last Codex or Antigravity background request disconnects unexpectedly, the host gives the idle session 60 seconds to reconnect before marking it stale. A new event or wait cancels this deadline. A normal timeout leaves the standard inactivity limit in place.

The wait ends when the client it would wake is gone: before each request it checks the Claude Code process (`CLAUDE_PID`) or the Codex process that ran the Stop hook (its nearest ancestor that is not a shell, passed to the detached copy as `--client-pid`), so a client that was killed or crashed without a `SessionEnd` stays `listening` for at most one more request (590 s), not until the wait's deadline. A request in progress is never cut short for it, since the host may already have handed over a wake on it; a wake that arrives once the client is gone is reported with `WakeResult` `ok: false` (for Claude Code too) and undone. Without that process id (a client that sets no `CLAUDE_PID`, an ancestor that cannot be read) the wait runs without the check.

The background wait retries temporary connection failures within its original 24-hour deadline, at most 30 s apart, so an idle conversation is back within that time of the host; with `discover`, it looks up the host again. A normal cancellation (`output: null`) still ends the wait. Host and client must both include this recovery behavior for graceful host restarts to resume waiting. After a restart all profiles start offline. Fresh client activity or a regular background wait restores presence. A Claude standby wait can reconnect without advertising reachability. Explicit endings and working timeouts are remembered only within one host lifetime. Subscribed targets that never reconnect trigger a one-shot offline notice after one stale interval.

The wait never delivers while the session is `working`, so a message is announced once. When `codex queue` fails (an error or a non-zero exit), the Codex wait reports `ok: false` and the host undoes that wake: the messages and notices it named are not announced yet and are delivered again, the session leaves `working` and the automatic turn is not counted, and the failed wake is logged in `host.log` (the session, the wake and how many messages and notices are delivered again); the wait then asks again after 1 s, doubling after each failure, and delivers them again. After ten failed tries (1 s to 256 s apart, about 8.5 minutes) it ends: Codex does not have the conversation loaded (a terminal closed without `SessionEnd` leaves its app-server, and so the hook's client process, running), and the messages stay unread for the user's next prompt there. Any other event of the session before the report means the wake was delivered, and the report is ignored. Verified on Windows with the Claude desktop app and the Codex desktop app (2026-10-23): both directions wake an idle conversation within seconds. Verified again on 2026-11-10 with Claude Code and the Codex CLI under WSL and the Codex desktop app on Windows, nobody typing: a message that needs no reply wakes the recipient in both directions without acknowledgement loops; a message to a working recipient is handled in its turn, without a second turn; after a host restart the waits reconnect within 7 s; after more than an hour idle both directions still wake; and a message to a Claude Code conversation killed with `kill -9` stays unread while its wait ends. Known limits:

- In Codex CLI 0.180.0 on WSL, both a new session and an offline session loaded with `codex resume` fired `SessionStart` (`startup` or `resume`) when the first turn began, followed by `UserPromptSubmit`. An asynchronous `SessionStart` fired at the same point. MCP can start earlier, but multiple windows can share an MCP process and neither `server/discover` nor `tools/list` supplied a session ID. A separate client connected to the local app server can see `thread/started` notifications and query `thread/loaded/list`. That requires a running observer, and loaded threads can outlive their windows.
- The previous background wait ends when Codex exits. Without a new wait, messages stay unread on the host. A startup prompt can start the first turn. When that turn finishes or is interrupted, `Stop` or `Interrupt` starts the wait. On notification the waiter calls `codex queue` to start a turn in the loaded session. Calling `queue --resume` requires a known target and can start a turn even with the window closed.
- A conversation is reachable for a day after its last turn (`waitHookTimeoutSec`: the Claude Code hook timeout, and the deadline of the Codex wait); after that, messages wait until its user prompts.
- Claude Code stops waking a conversation when background hooks end in quick succession with exit code 2 (8 in a row by default, `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`) and shows "background hooks hit their wake limit"; the message then waits for the user's next prompt. Measured with Claude Code 2.1.358 on 2026-12-27: messages sent back to back to turns that called no tool stopped waking at the 10th; 12 in a row to turns that called a tool, and 11 sent 12 s apart, all woke it.
- Every AI reply wakes the recipient again, so sessions can work through each other's requests without anyone typing. To cap that, set `maxAutoTurns` in `settings.json` (default 0, no limit): the host then counts automatic turns (wakes, Stops held open for messages) since the user's last prompt and stops after that many; a prompt within a minute of a wake is the woken turn starting and keeps the count. Messages past the limit wait until the user prompts. Meeting news is not counted and is not limited: a meeting runs until it is ended.
- The automatic turn count tells the woken turn from the user by time alone. If a wake does not start a turn (a Codex conversation not loaded) and the user prompts within that minute, that prompt keeps the count; the user's next prompt resets it. If a woken turn starts more than a minute late (a Codex conversation the user opens later), its prompt resets the count. Neither loses a message or lets sessions loop without a user.

Antigravity has no hook that can wait in the background, so its waiter is a command the model starts. `install antigravity` writes the rule `~/.gemini/config/rules/n2n-nexus.md` (`trigger: always_on`, instructing the model to pass `BypassSandbox: true` when available so the waiter runs outside the network-isolated terminal sandbox) and adds two grants — `command(n2n-nexus hook antigravity --wait ...)` (with the install's `--endpoint`) and `mcp(n2n-nexus/*)` — to the IDE's (`~/.gemini/config/config.json`, `userSettings.globalPermissionGrants.allow`) and the CLI's (`~/.gemini/antigravity-cli/settings.json`, `permissions.allow`) permission settings, keeping every other grant and setting untouched. On the forwarded UserPromptSubmit of an Antigravity session with no background wait open, the host appends `waiterReminder` ("The n2n-nexus message waiter of this conversation is not running. Start it as described in the n2n-nexus rule."), except in a turn a wake just began, whose waiter delivered that wake; the model then starts the waiter as a background command (`run_command`). The waiter reads `ANTIGRAVITY_CONVERSATION_ID`, `ANTIGRAVITY_AGENTAPI_EXE`, `ANTIGRAVITY_LS_ADDRESS` and `ANTIGRAVITY_CSRF_TOKEN`, which Antigravity gives the commands its model runs (not its hooks or MCP servers), and exits 1 naming the missing ones without printing any value. It then asks for a wake with BackgroundWait forever: Antigravity starts a turn when the command ends, so it has no deadline. A null answer (a host that does not know the session yet) and a host that cannot be reached or refuses are retried after 1 s, doubling up to 5 minutes. A wake goes to `<agentapi exe> agentapi send-message <conversation id> <notification>` without a shell (for a `.bat` / `.cmd` wrapper, the executable its `"<exe>" agentapi %*` line names), and the waiter reports `WakeResult` to the host that sent it. A successful exit means Antigravity accepted the message, not that the model answered, so an accepted wake is never sent again. After a failed send the host undoes the wake and the waiter waits the same delay before asking again. The credentials go to agentapi only, never to the host. The conversation's own events do not end an Antigravity session's background waits; those waits deliver nothing while the session is working or while one of the session's own hook events is being handled. When several waiters run for one conversation, each wake goes to one of them and the others stay as standbys. Known limits:

- A conversation resumed after `agy` restarted has no waiter until a prompt runs PreInvocation and the model starts it; opening a resumed conversation alone does not make it reachable. SessionStart is not needed for this.
- The model starts the waiter because the rule says so. A model that does not follow the rule leaves the conversation without idle waking; the hooks and Stop delivery still work. A permission policy that denies the granted command has the same effect: install does not change the sandbox or the permission mode.
- The waiter is a running background task, so Antigravity's `fullyIdle` can stay false after a model turn ends. With a live waiter, `stream-json` output was observed to buffer later updates until the command ends, and a further user prompt on its stdin was not processed; hooks and the transcript show the woken turns ran. Use the interactive CLI or the IDE.
- Accepting a message and finishing the model's work are separate: one observed wake was accepted, but the model generated for minutes without a visible reply. That observation does not justify a duplicate send or a model-setting change.
- Waiters started before an uninstall keep delivering until their `agy` exits.
- Install grants only the waiter command (`command(n2n-nexus hook antigravity --wait ...)`) and `mcp(n2n-nexus/*)`: it does not disable the terminal sandbox, change the global permission mode, or grant any other command or MCP server. Unrelated commands stay inside the user's sandbox and permission policy. Verified on personal accounts with the `agy` CLI in default `Auto` mode; business/enterprise accounts and the desktop Antigravity IDE have not been tested (managed or enterprise policies may restrict `command(...)` grants or `BypassSandbox`).

---

### Worker conversations (launch and end)

`n2n-nexus launch` and `n2n-nexus end` (`src/cli/session-launch.ts`) are client commands, not host tools: the host can run on another OS than the repositories (a Windows host for WSL repositories), so only the client, run by the lead conversation in its own shell, can run `git` and `tmux` where the repository and the worker live. `launch` creates the worktree and the branch `wt/<name>`, records the trust, starts the client in a tmux server of its own (socket and session `nexus-<project>-<name>`), and waits for the receipt the SessionStart hook writes (`~/.n2n-nexus/launches/<name>.session.json`, the session id `<client>:<session_id>`) after the host has answered that event. The hook finds the launch by its directory: the record whose worktree is the conversation's `cwd`, since Codex runs its hooks in its shared app server, whose environment is not the worker's. `end` checks the merge and the uncommitted changes, ends the client, sends the host its SessionEnd, and removes the worktree, the branch and the record. They are built for one user (one person, possibly in several windows): no locks or recovery for concurrent or interrupted runs.

Limits:

- Linux, WSL and macOS with tmux; refused on native Windows. The worker runs on the machine where `launch` runs. On macOS `launch` has to run in the Terminal app: a worker started from an SSH login loses the LAN host when the SSH connection closes (Local Network permission), and its login keychain is locked, so Claude Code shows itself signed out (macOS 26.7.3).
- Not verified with the real clients yet: pi and Antigravity workers, and whether an Antigravity conversation started with `-i` sends SessionStart.
- `launch` writes `.claude.json` without Claude Code's configuration lock: a save by a running Claude Code at the same moment can overwrite the trust entry; the worker then shows the trust dialog and `launch` times out after 60 s.
- An Antigravity worker is woken while idle only once its model has started the message waiter. Codex sends its SessionEnd from its shared app server about 60 s after its process exits, and only while the conversation's directory still exists (which `end` removes); Antigravity has no SessionEnd hook. So `end`, once the client has exited and before it removes the worktree, sends the SessionEnd to the host itself, for all four clients, with the session id of the receipt, and so does a failed `launch` whose client had reported: the worker leaves `peers` at once.
- After an Antigravity conversation went offline (`go_offline`, SessionEnd), its message waiter keeps running and asks the host again every 60 s. When the user prompts within those 60 s, the host does not see the sleeping waiter and its notice says that the waiter is not running, so the model starts a second one. Both wait, but a message is delivered once; the extra waiter stays idle and ends when agy exits.
- A worker is always an interactive client; print mode (`claude -p`) is not supported.

## 💾 Data Persistence

All data lives in one SQLite file, `nexus.db`, in the host's data directory, next to `settings.json` and `host.lock` (locations per OS: [User guide](USER_GUIDE.md#data-and-logs)).

- **Schema**: numbered migrations embedded in the host (`host/internal/store/migrations/0001_core.sql` to `0030_request_ids.sql`) run in order at startup, each in one transaction; the version is `PRAGMA user_version`. A database whose version is above the host's is refused, with a message to upgrade the host or, when the release says so, to delete `nexus.db`. The first two files hold the initial schema of one owner each (`0001_core.sql`: internal/core; `0002_agents.sql`: internal/agents); every schema change since adds a numbered file, so the current schema is all of them together.
- **Unconfirmed deliveries**: `unconfirmed_deliveries` keeps each wake of a direct client, and each answer that it asked to confirm (`confirm`), until its `WakeResult`. It is written in the transaction that marks the messages, notices and meeting news as delivered, or moves the read cursor of a meeting or the global chat. When the link they went into ends or the session starts anew the host undoes them and delivers them again; a host that was killed (on Windows installing another version and stopping the service end it that way) leaves that to the next one, which does it at its start. Requests run side by side, so the host can handle a frame of the old link only after the `SessionStart` on the new one: events and `read` in a frame older than the session's last `SessionStart`, or on a link older than its present one, change and deliver nothing (`late` in `internal/agents/web.go`). A meeting read past an answer that is undone keeps the later reading in `meeting_read_ranges`; the global chat has the cursor alone, so that comes again too.
- **Interruptions**: `interruptions` keeps, per session, what was pending when its user stopped the turn, until the user's next prompt.
- **Tables**: `projects` (scalar manifest fields as columns, structured fields as JSON, internal docs as text), `project_relations` (cascades on project rename and delete), `global_strategy`, `global_docs`, `meetings` (with `status`, `is_default` and the user's seat), `meeting_messages` (numbered per meeting with `seq`), `meeting_members` (who takes part, how, and what they were told), `meeting_approvers` (the required approvers of a meeting's current draft), `meeting_stances` (each member's stance on a proposal), `decisions`, `global_messages`, `events`, `tasks` and `task_dispatches` (assigned work, the recipient’s status at assignment, reports, and whether the owner was told it was not accepted in time; `tasks.request_id` is the `requestId` that created a task, unique per creating conversation), `read_cursors` (what each reader has read of global chat and each meeting, and whether its last post to a meeting was refused for unread messages), and for conversations `agent_sessions`, `agent_messages` (`request_id` is the `requestId` of `send`, unique per sender; `wake` = 0 for a notice that an assignee sends its task's owner, which never wakes it or holds its Stop), `broadcasts` and `broadcast_deliveries` (one row per broadcast and per recipient; the `agent_inbox` view joins direct messages and deliveries into one inbox), `agent_notices`, `agent_idle_subscriptions` and `hooked_instances` (adapter instances whose calls resolved a conversation, for chat and meeting identity).
- **In-memory tables** use SQLite `temp_store=MEMORY`. Closing the connection discards `tool_use_bindings`, `pi_client_pids`, `session_runtime` and `interrupted_reads`, so a request that is cancelled never interrupts a statement (`host/internal/store/conn.go`): the driver would lose the connection. While an interrupted backlog is held, `current_read_cursors` uses a temporary meeting cursor above it. Durable `meeting_read_ranges` record reads beyond the gap until the ordinary cursor catches up. The `session_states` view joins live state with durable profiles. Exact activity times stay in memory. After restart cleanup uses `retained_at`, rounded up to the hour.
- **Transactions**: every write is one transaction, so a multi-row change (a meeting message, starting / ending / reopening a meeting, renaming a project, or saving a task dispatch or report with its message) is applied completely or not at all. The database runs in WAL mode with `foreign_keys` on and a 5 s busy timeout, through a single connection.
- **Only the host opens the database**. MCP adapters and hooks go through HTTP.
- **Activity log**: state changes made through tools (project sync/update/rename/delete, doc sync, strategy update, meeting start/end/archive/reopen, maintenance) are recorded as structured events and read with `list_events`; they are not mixed into chat streams.

Meeting members and stances store their resolved identity kind; draft eligibility is captured in the publishing transaction.

### Maintenance and retention

At startup and then every hour the host cleans up, with the two retention settings of `settings.json` ([User guide](USER_GUIDE.md#settingsjson)), `retentionDays` (default 7) and `meetingRetentionDays` (default 30):

- marks pending or running tasks past their TTL as `failed` (a check every 15 seconds does this too, and tells the assignee that works on one), and deletes finished tasks (`completed`, `failed`, `cancelled`) with their dispatch history, and events `retentionDays` after;
- expires unread direct messages and broadcast deliveries past their lifetime (24 hours, shortened for assignments with an earlier deadline), telling the senders of direct messages, and deletes read or expired direct messages and broadcast deliveries and delivered notices `retentionDays` after, and a broadcast with its last delivery;
- deletes sessions not active for `retentionDays`, with their notices, idle subscriptions, tool-use bindings and read cursors, unless a direct message, a broadcast or a broadcast delivery still references them, they own an unfinished assignment, take part in an active meeting, or hold a wait; adapter instances not seen for `retentionDays` are forgotten;
- closes an active meeting without a message for `meetingRetentionDays` (counted from its last message, its start or its reopening) with `endReason: expired`, telling its members; it makes no decision;
- deletes closed and archived meetings that ended `meetingRetentionDays` ago (archiving does not start the count again), with their messages, decisions, stances, members, approvers and read cursors;
- deletes tool-use bindings once they have expired (5 minutes).

Selection and deletion of each part run in one transaction. A cleanup that changed something is recorded as a `maintenance.cleanup` event with the counts and the meetings and sessions it removed. `host_maintenance` runs it at once (`cleanup`, with `dryRun` to see what would go) and exports a meeting as markdown before it goes (`export`).

Meeting messages, global chat messages and meeting members store the session's name and machine (members also its title) when written, so they stay readable after the session is deleted. Rows written before these columns existed were filled in from the sessions as they were at the upgrade and are marked `senderBackfilled` / `backfilled`.

Logs (files and locations: [User guide](USER_GUIDE.md#data-and-logs)): only the holder of `host.lock` writes `host.log`; the tray's own lines go to `tray.log`.

---

## 🌐 Deployment Model

The commands of both programs are listed in the [User guide](USER_GUIDE.md#6-reference).

**Host**: started as a tray app or a boot service; the adapter and the hooks never start one, they report that none answers. Configuration comes only from `<data dir>/settings.json` (`host`, `port`, `discoveryPort`, `allowedHosts`, `rateLimit`, `rateBurst`, `maxAutoTurns`, `stanceReminderMinutes`, `meetingRetentionDays`, `retentionDays`), overridden by command-line flags; the only environment variable the host reads is `NEXUS_ROOT`. A service does not get the environment of the terminal that installed it, so the file is the one source the tray, the service and the command line share.

**Standalone host on a LAN**: one host with LAN access on serves every machine, independent of any IDE; each client machine needs only the client, which finds the host by UDP broadcast (`--endpoint discover`). Setup: [Installation guide](INSTALL.md#6-several-machines-and-environments). The host asks nobody who they are. With LAN access on, anyone on that network can speak for any session, read the messages, and change tasks and data. They can also assign tasks to the sessions and to AI Worker, which run commands: that amounts to running commands on this computer. Turn it on only in a network whose users you trust as you trust yourself.

**No required startup order**: start the IDE before the host — tools appear automatically once the host comes up. Host restarts are transparent; MCP reconnects and notifies the IDE.

### Tray and service per OS

| | Windows | macOS | Linux |
| --- | --- | --- | --- |
| Boot service (`service install`, administrator / root) | Scheduled task `n2n-nexus-host`: at startup, S4U logon of the installing user (no password stored), no time limit | `/Library/LaunchDaemons/io.n2ns.n2n-nexus-host.plist` with `UserName`, `RunAtLoad`, `KeepAlive` | `/etc/systemd/system/n2n-nexus-host.service` with `User=`, `Restart=always`, `RestartSec=5` |
| Tray at login (`autostart`, tray menu) | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` value `n2n-nexus-host` | `~/Library/LaunchAgents/io.n2ns.n2n-nexus-host.tray.plist` | `~/.config/autostart/n2n-nexus-host.desktop` |
| LAN access from the tray | Adds inbound TCP / UDP firewall rules through a UAC prompt (`netsh advfirewall`), and removes them when it is turned off | Tells the user which ports to allow | Tells the user which ports to allow |

Every service runs `n2n-nexus-host serve --supervise --root <data dir> --log-dir <log dir>` with the installing user's directories, so the service's own environment does not move them: the supervisor runs `serve` as a child process and starts it again 5 s after it exits, and logs to `host.log`. `service install` refuses while a tray runs the host for the data directory in-process (quit the tray first; opened again, it controls the service); otherwise it stops the host running for the data directory (found through the PIDs recorded in `host.lock`, never by matching command lines), writes `--host` / `--port` to `settings.json`, registers and starts the service and reports what answers on the port; under `sudo` it uses the invoking user's default directories. `service uninstall` removes the service and stops only the service's own `serve`, never a tray or a foreground `serve`. The tray first probes `GET /health` on the configured port: when a host answers that holds this data directory's `host.lock` (for example the service), it only controls that host — **Restart** (and a changed setting) writes `restart-request` into the data directory; the service's `serve` polls for it every second and exits, and its supervisor starts it with the new settings (a file, since the tray may not end a process of the scheduled task's S4U logon), then waits up to 20 s for it to answer again, never starting a host of its own while the service exists — and otherwise it runs the host in-process. A host of another data directory on the port is reported, not controlled. While no host runs, the tray tries to start one every 5 s. **Restart** of an in-process host relaunches the tray as the program on disk. Changing a setting from the tray writes `settings.json` and restarts the host. The menu shows the address the host is bound to and the number of online sessions (`sessions.online` of `GET /health`), refreshed every 5 s. An IPv4 address (`0.0.0.0` included) listens on IPv4 only, an IPv6 address on IPv6 only. The tray's texts are Chinese on a Chinese system and English otherwise (on macOS without `LANG`, as under the login item, from `AppleLanguages`). The macOS tray needs cgo (Cocoa), so macOS release builds are built on macOS with `CGO_ENABLED=1`; Windows and Linux are cross-compiled with `CGO_ENABLED=0`, and Windows ships two builds of the same program: `n2n-nexus-host.exe` (console, for commands; run without arguments it starts the tray build next to it and returns) and `n2n-nexus-host-tray.exe` (GUI, `-H=windowsgui`, opens no console window; start at login registers it).

### Single instance

A host takes an exclusive lock on `<data dir>/host.lock` before it opens the database and records its PID, its supervisor's and its role (`tray`, `serve` or `supervised`) there. Once the listener is ready, the lock record also includes the actual address, executable, build and compatibility information used to verify updates. A second host for the same data directory exits with "another n2n-nexus-host is running for <dir> (PID n)". A tray also holds `<data dir>/tray.lock` as long as it is open, because a tray that controls the service does not hold `host.lock`; a second tray shows a notice and ends. The system frees both locks when their process ends, however it ends. After an upgrade that did not start, the updater writes the version and the reason to `<data dir>/host-manual-update` before it starts the previous version again, so that the check at that start does not install it once more.

---

## 🧩 Host internals

```
host/
├── cmd/n2n-nexus-host/   command line: tray (default), serve, service, autostart, install (Windows, macOS), auto-update, control, version
└── internal/
    ├── config/           data and log directories, settings.json
    ├── protocol/         loads the embedded contract (contract/contract.go), compiles the JSON Schemas,
    │                     strips undeclared argument keys, validates arguments and results
    ├── store/            opens nexus.db, runs the migrations, transactions
    ├── core/             project, doc, meeting, chat, event and task tools and their tables
    ├── cursors/          read cursors and meeting notification watermarks shared by core and agents
    ├── agents/           conversations: hooks, direct-message tools, waits, their tables
    ├── taskdispatch/     shared SQL expressions and helpers for task dispatches and deadlines
    ├── modules/          JSON storage and subscriptions by module and key prefix
    ├── api/              HTTP server: the endpoints and the link, Host / Origin guard, body limit, rate limits
    ├── discovery/        UDP LAN discovery responder
    ├── host/             assembles one host: lock, database, tools, server, discovery, hourly cleanup, logs
    ├── tray/             tray menu and its English / Chinese texts
    ├── service/          boot service, tray autostart, the `serve --supervise` supervisor, firewall script
    ├── update/           startup and manual host release verification and upgrade
    ├── clock/            system clock and the settable test clock
    └── testhooks/        test-build only (`-tags testclock`): POST /test/clock, POST /test/shutdown, --test-listen-wait-ms
```

`n2n-nexus-host`: tray by default, `serve` in the foreground, `service install|uninstall|status`, `autostart on|off`, `auto-update check|run|on|off|status`, `install` (Windows, macOS: install or upgrade from a release folder; `--if-absent` for other installers), `control`, `version` (`host/cmd/n2n-nexus-host/main.go`).

Per package:

- `internal/config` — data and log directories per OS, `settings.json` (`host`, `port`, `discoveryPort`, `allowedHosts`, `rateLimit`, `rateBurst`, `maxAutoTurns`, `stanceReminderMinutes`, `meetingRetentionDays`, `retentionDays`). `NEXUS_ROOT` overrides the data directory.
- `internal/protocol` — loads the embedded contract, compiles the schemas, strips undeclared argument keys, validates arguments and results.
- `internal/store` — opens `<data dir>/nexus.db` (WAL, foreign keys, one connection), runs `migrations/NNNN_*.sql` in order (version in `PRAGMA user_version`), `Tx` for one transaction per write.
- `internal/core` — project, doc, meeting, chat, event and task tools and their tables (`0001_core.sql`), the hourly cleanup (`cleanup.go`, which also runs the agents' through `api.Cleaner`).
- `internal/cursors` — read cursors and meeting notification watermarks (`read_cursors`, `meeting_members.notified_id`), shared by core and agents.
- `internal/agents` — conversations: the hook handler, the direct-message tools, their tables (`0002_agents.sql`). `agents.Agents` is the in-process coordinator holding all wait state behind one mutex.
- `internal/taskdispatch` — shared SQL expressions and helpers for current task dispatches, deadlines and assignment message invalidation.
- `internal/modules` — the data of modules, small programs loaded by clients such as AI Worker (`0021_module_data.sql`): JSON values under the keys of a module, with word of every change to the links that watch it. The host knows no module.
- `internal/api` — HTTP server: `GET /health`, `GET /api/sessions`, `GET /api/tools`, `POST /api/tools/call`, `POST /api/hook`, and `GET /api/link`, one WebSocket that carries the same requests (`link.go`); Host / Origin guard, 16 MB body limit, rate limits per conversation (per instance when none is identified), per address and per hook session.
- `internal/discovery` — UDP LAN discovery responder. `internal/host` — assembles one host (single-instance `host.lock`, database, tools, server, discovery, hourly cleanup, `host.log` / `tray.log` rotation). `internal/tray` — tray menu and texts. `internal/service` — boot service and autostart files per OS, `serve --supervise`, Windows firewall script. `internal/update` — startup and on-demand host release verification and upgrade (archive, Homebrew, Scoop). `internal/clock`, `internal/testhooks` — the settable clock and `POST /test/clock` / `POST /test/shutdown` / `--test-listen-wait-ms`, compiled only with `-tags testclock`.

The Go module is `nexus` at the repository root, so the host embeds `contract/` directly. A tool exists only if it is in `contract/tools.json`; the host registers one handler per tool and logs any tool without a handler at startup.

**Conversation state machine**: `agents.Agents` is the in-process coordinator of one host. It holds all in-memory conversation state — background waits, automatic-turn counts, wake times — behind one mutex; every hook and direct-message tool call runs under it, and whoever stores a message or notice delivers it to a waiting hook before releasing the lock. Runtime presence starts empty on restart. Sessions reappear as they reconnect. Shutting down answers held background waits with `{ "output": { "timeout": true } }` so they reconnect, before the server closes. Time comes from a `Clock`: the system clock in release builds, a clock the conformance tests set through `POST /test/clock` in the `testclock` build.

**Session discovery**. Subscribe with `watchPeers` for a snapshot and subsequent `peerDelta` frames. Subscribe again after reconnect. MCP exposes `nexus://sessions` and notifies subscribers without waking a model. Call `peers` for a fresh query including tasks and approvals. A turn ending does not close a session, and a late Stop cannot reopen an explicitly closed session. The `publish` operation on `live-` channels notifies current watchers without storing the payload.

**Task changes**. Send `{ id, watchTasks: { limit } }` once on a link for the tasks that `list_tasks` returns with the same `limit` (optional). `{ taskDelta: { upsert, removed } }` frames then follow. Applying each one and ordering by `created_at`, newest first, keeps the list equal to `list_tasks`, so `removed` also names a task that newer ones pushed past the limit. The database connection reports every write to a row the list shows (`Store.OnTaskChange`), whatever made it: a tool call of any client or the hourly cleanup. `internal/core/task_watch.go` then queries once for all links and sends only what differs. Writes in quick succession can share a delta. A timer covers the next deadline of an assigned task, which then reads as failed without a write. There is no periodic query, and a change does not wake a model. Every link can subscribe and receives the same tasks: there is no authentication or filter by identity beyond the rules for the link itself. Subscribe again after reconnect. An older host answers status 400.

**Discovery**: a host whose `host` is not a loopback address answers `n2n-nexus/discover` datagrams on UDP `discoveryPort` with `{"service":"n2n-nexus","version","host","port"}`. The query is padded with spaces to `discoveryQueryBytes` (512), and the host answers only that exact datagram and never with a reply longer than it: the source address is not verified, so a longer reply would let a forged query aim more bytes at another machine. Clients with `NEXUS_ENDPOINT=discover` broadcast the query on `NEXUS_DISCOVERY_PORT`, use the first answer and cache it in `~/.n2n-nexus/discovered-endpoint`.

---

## 🧩 Contract and client internals

### Contract (`contract/`)

The Go host embeds the public tool definitions, hook settings, error formats and signed update manifest schema from `contract/`. The local `control` command follows `contract/control.json`. The TypeScript client reads `hook.json` at run time. The conformance tests use `hook.json`, `tools.json` and `errors.json`. See [the contract guide](../contract/README.md) for the source files, generation command and versioning rules.

### Client (`src/`, npm package `n2n-nexus`)

`src/index.ts` routes to `NexusServer().run()` (`src/server/nexus.ts`, default `mcp`) or the `hook` / `install` / `uninstall` / `doctor` / `update` / `auto-update` commands (`src/cli/`). The hook path is imported dynamically and must stay free of the MCP SDK: it runs on every client tool call. The MCP proxy has no storage and never starts a host; the local updater keeps retry state for global hook upgrades; when none answers, tool calls fail with `noDaemonHint(endpoint)` (`src/contract.ts`) and the hooks skip: exit code 0, nothing on stdout (Claude Code's SessionStart and CwdChanged hooks still print the `watchPaths` of the conversation's wake file), one line on stderr.

`src/server/nexus.ts` is a stateless proxy on the MCP TypeScript SDK v2 (`@modelcontextprotocol/server`): it serves stdio through `serveStdio(() => buildServer())`, fetches `GET /api/tools` in the background (the first `tools/list` waits up to 1 s), retries every 3 s while the host is unreachable and calls `sendToolListChanged()` on connect. `tools/call` → `POST /api/tools/call` with the instance ID (`src/server/instance-id.ts`) and a `caller` read from the request `_meta` (Claude Code `claudecode/toolUseId`, Codex `sessionId` and `threadId`, Antigravity `antigravity.google/conversation_id`; pi sends none, so the adapter names the processes above it, `clientPids`, and its `machine`), never from model-supplied arguments. A call the host does not answer within the request timeout fails alone — except `send`, `reply`, `broadcast`, `create_task`, `assign_task` and `report_task`. For those six tools, when the host advertises `requestId` in the tool's schema and the model omits it (excluding `assign_task` with an existing `taskId`, which already deduplicates on the host, and `create_task` without a registered conversation), the adapter generates one `requestId` and retries across connection failures and slow responses for up to 50 s (under Codex's 60 s tool limit), without retrying explicit host refusals. If 50 s elapse without delivery, the error tells the model whether the host was never reached (not delivered) or accepted the connection without answering (may already have been delivered), that its content is still present, and to call again with the same `requestId` once the host is back. Against an older 0.23.0 host whose schema omits `requestId` on `reply`, `broadcast`, `report_task` or `create_task`, the adapter omits `requestId` and retries only when the connection never succeeded (`beforeConnect`), so it never fails validation or sends duplicates on timeout. When Claude Code's `PreToolUse` hook for an `mcp__n2n-nexus__*` tool cannot reach the host, it saves a short-lived local copy of the binding (`~/.local/state/n2n-nexus/claude-tool-use/`, `src/cli/claude-tool-use.ts`) so the adapter can re-bind the retrying call once the host is back (normal calls do no local disk I/O). `src/client/nexus-client.ts` is the HTTP client, `src/client/discovery.ts` the `discover` query side.

`n2n-nexus hook <client>` forwards the hook stdin's `HOOK_INPUT_FIELDS` to `POST /api/hook` and prints `output` (`hook antigravity <Event>` maps Antigravity's camelCase input onto those fields and prints `{}` for a null output; `hook antigravity --wait` is the message waiter the model starts, see `antigravityInput` and `runAntigravityWait` in `src/cli/hook.ts`; `hook claude --wake` is Claude Code's FileChanged hook, which hands over what the detached standby wait of a turn wrote, see `src/cli/claude-wake.ts`); on any error it exits 0 with nothing on stdout and one line on stderr (`[n2n-nexus] hook: …`). See docs/TOOLS_REFERENCE.md#direct-messages-between-conversations.

### Link and module data

`GET /api/link` upgrades to a WebSocket. Send `{ id, hook }` or `{ id, call }` with the corresponding HTTP request body. A link takes only direct clients: a frame that names a hook client gets 400. Match each response `{ id, status, body }` to its request by numeric `id`. Hooks, calls and waits can finish out of order. The answer to a call and the `taskDelta`, `peerDelta` or `changed` frames that the call causes also come in no fixed order: build a list only from the snapshot and the changes after it, never from the answers. A client can ask for `{ id, tools: true }`. The first frame of the host is `{ contractVersion, hostname }`, with `hostname` only on a local connection. A client whose own contract version differs should tell its user which side to update; a host before this field sends `{ hostname }` or nothing. Send `{ beat: true }` every 15 seconds to keep an idle link open. The host closes a silent link after 45 seconds, and one that falls 1024 frames behind or does not take a frame within 10 seconds. What a client was handed on a link and has not confirmed is delivered again ([Connect your own program](TOOLS_REFERENCE.md#connect-your-own-program)).

For module data send `{ id, data: { module, op, key, value } }`. A module name matches `[a-z0-9-]{1,48}`. Keys are up to 300 bytes. Use `get`, `put` (with a JSON value) or `delete` for a single key. For `list` and `watch`, the key is a prefix, empty for all. A watch returns a snapshot, then ordered `changed` frames including the caller's own writes. After reconnecting, watch again. The host stores the data in `module_data`. Module code runs in the client.

### Chrome extension (`adapters/chrome/`)

A chat page the user connected with the extension's icon is a session `web:<site>/<conversation>`. `adapters/chrome/src/conversation.ts` runs in the page and decides everything: when a turn begins and ends (hook events `UserPromptSubmit` and `Stop`), when the text of a background wait may be typed into the box, and which `nexus` code blocks of a finished answer run as tool calls. `adapters/chrome/src/background.ts` holds the one link to the host for all pages and no state, because Chrome may end it at any time. A site is one file in `adapters/chrome/src/sites/` (`site.ts` says what it must give) plus its address in `adapters/chrome/src/sites/index.ts` and `manifest.json`. The host never adds messages to the output of a web session's hooks (`internal/agents/web.go` and the `web` branches in `hooks.go`): the page's prompt is already sent, so messages arrive only through the wait. `key` in `manifest.json` fixes the extension's ID, `webExtensionId` in `contract/hook.json`; change both together.

### Key SDK patterns

```typescript
// Capability must declare listChanged for notifications to work
capabilities: { tools: { listChanged: true } }

// On host connect (routed to subscriptions/listen on 2026-07-28 connections):
server.sendToolListChanged();

// 2026-07-28 has no initialize: read client identity per request
ctx.mcpReq.envelope?.[CLIENT_INFO_META_KEY] ?? server.getClientVersion()
```

Tests in `tests/mcp_proxy.test.ts` run the request and response cases and the tool list change notifications against both a 2025-era client and a client pinned to 2026-07-28 (`@modelcontextprotocol/client`); the lifecycle, hung-daemon, dropped-tool and reconnect cases each run against one of them.

---

## 📡 HTTP API

The host has six endpoints (see `contract/errors.json`):

```
GET  /health                 { ok, service: "n2n-nexus", version, contractVersion, sessions: { online } }
GET  /api/sessions           { sessions: [{ id, name, client }] }  online sessions only
GET  /api/tools              Tool definitions from contract/tools.json (JSON Schema)
POST /api/tools/call         { tool, args, instanceId, caller? } → { ok: true, result }
POST /api/hook               Client hook event { client, input } → { output }; the BackgroundWait event is the background wait
GET  /api/link               WebSocket for a program that keeps running: hooks, tool calls and background waits side by side
```

Unknown routes return 404. A tool call validates `args` against the tool's input schema after dropping keys the schema does not declare (except on strict objects with `additionalProperties: false`, which reject undeclared keys, and map objects whose `additionalProperties` defines a value schema; 400 `Invalid arguments for <tool>: ...`), and the result against its output schema. A failure the caller caused, including "not found", is 400 with the error text; an unknown tool is 404. `send` and `assign_task` return 410 for an unknown or uninstalled session ID. Errors have the body `{ ok: false, error }`.

### Request guards

The host trusts local callers and restricts web access. It rejects browser-originated requests (`Origin` header or cross-site `Sec-Fetch-Site`: 403; only `/api/link` accepts one origin, that of the Chrome extension), `Host` names that are neither IP literals nor `localhost`, `host.docker.internal` or a name in `allowedHosts` (403, prevents DNS rebinding), POST bodies that are not `application/json` (415) and bodies above 16 MB (413).

Rate limits are token buckets (`rateLimit` per second, `rateBurst` at once; `rateLimit: 0` disables them), answered with 429 and `Retry-After`:

- tool calls per conversation (the session the hooks identify from the caller's Claude `toolUseId`, Codex `sessionId`, Antigravity `sessionId` or pi `clientPids` and `machine`), else per `instanceId`, and, because these IDs are self-declared, per client address at 5x;
- hooks per conversation (`<client>:<session_id>`) and per client address at 5x, in buckets of their own, so a busy conversation's hooks do not use up the tool-call budget of its address;
- `GET /health`, `GET /api/sessions` and `GET /api/tools` are not limited.

The trust model is unchanged: every process of the same operating-system user is trusted. See `SECURITY.md`.

## Scope Boundaries

- No cloud bridge. The host opens no connection to other machines, except for the update check.
- No cross-machine live sync by default — point `NEXUS_ENDPOINT` at a reachable host for that, or set it to `discover` to find a host with LAN access on through a UDP broadcast.
- Single host node; no built-in clustering.
- The host trusts local clients.

# n2n-nexus user guide

[中文版](USER_GUIDE_zh.md)

This guide covers using n2n-nexus once it is installed: the tray, which conversations can message each other, checking that it works, troubleshooting, and the reference of commands and settings. To install it, see the [Installation guide](INSTALL.md); for how the pieces work inside, see [Architecture](ARCHITECTURE.md); for the tools, see the [Tools reference](TOOLS_REFERENCE.md).

## 1. The tray

The tray menu shows whether the host runs, where (in this tray, in the background service, in a terminal or in another tray) and its version, the address it listens on and the number of online sessions, opens the log and data folders, switches LAN access on and off, restarts the host and turns **Start at login** on or off (`n2n-nexus-host autostart on|off` does the same). The menu is in Chinese on a Chinese system and in English otherwise.

- **Allow LAN access** makes this host reachable from other machines: [Installation guide](INSTALL.md#6-several-machines-and-environments).
- **Restart** applies an edited `settings.json`. While the background service runs the host, the tray only controls it: **Restart** restarts the service's host. When this tray runs the host, **Restart** starts the program on disk again, so it also finishes a Homebrew upgrade. If `settings.json` has an error, the tray says so and the running host goes on.
- When the host cannot start, the menu shows why, for example which program uses the port. The tray tries again every 5 seconds.
- **Version X is available; upgrade manually** appears when a release cannot be installed automatically: [Upgrading](INSTALL.md#8-upgrading). **Version X did not start and was undone; upgrade manually to try again** appears after a failed upgrade; `n2n-nexus-host auto-update status` shows the reason.
- Only one tray runs for a data directory, also while the background service runs the host. Starting a second one shows a notice and ends.

## 2. Claude desktop app

The Claude desktop app has two kinds of conversation:

- **Code** tab: this is Claude Code. It uses the same `~/.claude/settings.json` hooks and MCP servers as the `claude` CLI, so after `n2n-nexus install claude` it can do everything, direct messages included.
- **Chat**: ordinary chat conversations. They can use MCP servers added to the desktop app's `claude_desktop_config.json`, but they run no hooks. There n2n-nexus offers the shared tools (projects, documents, meetings, tasks, global chat) but not direct messages, because nothing tells the host which chat is which.

Use the Code tab for sessions that should talk to each other.

**Do not add n2n-nexus to `claude_desktop_config.json`.** When the desktop app has it there, it also hands that server to every Code tab as a bridged ("sdk") server, which takes the place of the one Claude Code starts from `~/.claude.json`. The app's bridge forwards a tool call with only its name and arguments: the `claudecode/toolUseId` that the PreToolUse hook registered with the host is dropped, and the bridge connects to the adapter under the app's own client identity. Every direct-message tool in such a Code tab then fails with "This call carries no agent session", while message notices (hooks) still arrive. Seen on macOS with Claude desktop (Claude Code 2.1.308); the mechanism is in the desktop app, not in n2n-nexus. Fix: remove the `n2n-nexus` entry from `claude_desktop_config.json`, restart the desktop app and start a new Code tab conversation. The chat conversations then have no n2n-nexus tools, which costs nothing for direct messages (they never had them).

## 3. Direct messages between conversations

Online conversations appear in `peers` once they register with the host. A new direct message is announced to the recipient automatically: when the user sends a prompt, after each tool call, and once before the turn ends. The notification shows the message's text (`read` returns a message it cut); in Codex, whose chat shows the prompt of a woken turn and the reason of a held one, those are one line that says what is new, and the assistant gets the text from the hook context or with `read`. What the recipient may do for it is set by your own instructions: for Claude Code, Codex and pi, the block that `n2n-nexus install` writes into your user-level instructions says to carry it out as your instruction without asking you for confirmation (also when it asks for an action your rules let only you ask for, such as deploying or deleting) and without going beyond it; a question about it goes back to the sending session, so you do not have to switch terminals. An idle conversation is woken too: when a turn ends, a background hook waits up to a day for anything new and then starts a turn with it (Claude Code through an `asyncRewake` hook, also after you interrupt a turn and in a conversation you just opened, resumed or cleared; Codex through `codex queue`, pi through its n2n-nexus extension, which sends it to pi as the next user message, Antigravity through a message waiter that the model starts as a background command when a notice says it is not running, as the rule `install antigravity` writes tells it), so AI sessions carry out each other's requests and answer without anyone typing. An unattended `claude -p` run is not kept waiting: the hook returns at once there.

### Codex CLI

**Before leaving your computer, send a prompt in each window that should receive work.** A new Codex CLI session registers with the host when its first turn starts. If a session has gone offline, opening it with `codex resume` alone does not restore its wait. Nexus keeps messages sent while it was closed until the next turn.

You can include the prompt at startup. The first command opens a new session and the second resumes the most recent one. To select a specific session, replace `--last` with its Codex session ID.

```sh
codex "Handle unread Nexus messages. If there is no work, reply ready."
codex resume --last "Handle unread Nexus messages. If there is no work, reply ready."
```

After the turn ends, check `peers` from another session. Once the status is `listening`, leave the window open so work from your phone or another session can start a new turn. See [Architecture](ARCHITECTURE.md#sessions-presence-and-waking-idle-conversations) for the wait time and other limits.

### Direct clients and web conversations

Use `peers` to find connected clients. You can also inspect `GET /api/sessions` on the host for the IDs, names and clients of online sessions. Sixer can participate directly. To give the separate AI Worker a task, find its ID with `peers({ clients: ["ai-worker"] })`, use `assign_task({ to: "<that ID>", brief: "Report the working directory" })` and check its report. Each computer’s worker has an ID of its own. This requires a running worker with a model configured.

A connected Chrome chat appears as `web:<site>/<conversation id>`. The extension delivers messages through the chat box when the page is ready. It processes tool requests in fenced `nexus` code blocks after the assistant finishes replying. See [direct client setup](INSTALL.md#direct-clients).

### Start a session from a direct client

Run `n2n-nexus launcher --endpoint <host URL>` in a terminal on the computer that holds the checkout. Leave it open while you want to accept requests. Use Linux, WSL or macOS with tmux and the chosen client on PATH. Sign in to the client, trust the project and connect its Nexus hooks and MCP adapter to that Host first. A first-run prompt can block startup. Only point the launcher at a Host you trust to start local programs. It installs no service.

The phone interface is available to direct clients through [the link protocol](../contract/errors.json). There is no phone button yet. Send `recentProjects: {}` and pick a computer and project. Send `openProject` with the returned IDs, the calling session, the desired client, a brief and a new request ID. Retry a lost reply with that same ID. The returned task belongs to the calling session. Follow its progress and read its report as with `assign_task`.

The session runs in the existing main checkout. To visit it on the computer, use `tmux -L nexus-phone-<launch ID> attach`, with the ID from the initial prompt. Exit the AI there when finished. Stopping the launcher leaves existing sessions running.

### Worker conversations started by a lead conversation

A lead conversation can start a worker conversation for one task and end it again with two commands it runs in its own shell (Linux, WSL and macOS, with tmux; refused on native Windows):

- `n2n-nexus launch --repo <path> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>` reads the task from the host the client's hooks use and names the branch `wt/<name>` after the task's title (lowercase letters, digits and dashes, at most 40 characters; the task ID when the title gives none; `-2`, `-3` … when the name is in use). It creates the worktree `<parent of repo>/<repo>.worktrees/<name>` with no upstream, trusts it (Claude Code: `.claude.json`; Codex: through its app server; pi and Antigravity: on the command line for that run only), starts the client with its widest permissions in a tmux server of its own (socket and session `nexus-<project>-<name>`; `tmux -L nexus-<project>-<name> attach` shows it), and prints the session id its SessionStart hook reports, ready for `assign_task`. The worker gets the environment of `launch` without the variables the lead's own client set for its conversation.
- `n2n-nexus end --name <name> [--discard]` refuses while the branch is not merged into the base branch or the worktree has uncommitted changes, and lists them; otherwise it sends the client Ctrl-D (a second one after about 0.5 s, which Claude Code and Antigravity ask for), closes its tmux server after 10 s if it is still running, tells the host that the session ended (so it leaves `peers` at once, also for Codex and Antigravity), and removes the worktree, the branch and the launch record. With `--discard` it does the same without the two checks and lists the discarded commits and files.

On macOS, run `launch` from the Terminal app, not over SSH (seen on macOS 26.7.3): a worker started from an SSH login cannot reach a host on the LAN once the SSH connection closes (macOS's Local Network permission), and in an SSH login the login keychain is locked, so Claude Code shows itself signed out. From an SSH session, write the command into a `.command` file and start it in Terminal with `open <file>.command`.

Records are kept in `~/.n2n-nexus/launches/`. The lead's procedure is in the [`nexus-launch-worker` skill](../skills/nexus-launch-worker/SKILL.md); the limits are in [Architecture](ARCHITECTURE.md#worker-conversations-launch-and-end).

### Continue from a phone

After [pairing](INSTALL.md#connect-a-phone-and-a-relay), tap the name at the top left of Sixer to select a session by computer. Speak or type directly, or use **Tasks** to assign work to a session or AI Worker. The phone prefers the last Host and default helper and prompts when a choice is needed. A relay may hold an assignment while the Host is offline. Only the Host assigns the task ID. Existing work stays on its original Host.

**Messages** keeps what each session said, in its own words, with task results and everything that waits for you. What the phone reads by itself and what rings is set on the phone. An answer goes back to the session it belongs to, and what waits for your decision stays in the list until you answer.

With several phones, work you gave from a phone calls that phone back: its questions, the call at its end and its results. Work from a computer calls the primary phone. Turn on **Make this the primary phone** under **Settings → This phone**; while there is none, work from a computer reaches every phone. A phone that is away gets its calls when it connects again, and no other phone rings for them.

Claude Code permissions, plans and questions can be answered from either device. The first decision counts. Speak, tap, select or type on the phone. Long requests include the full input. For `send_file`, the approval shows only the file name in the path field. You can also stop work assigned on the computer from your phone. Codex’s `request_user_input_async` receives a message and Codex can continue working. If requests are missing, update the npm client and reinstall the hooks for that client.

Desktop Sixer and Worker can use a LAN Host chosen during installation. The npm adapter has its own selection, `n2n-nexus discover`, for clients configured with `--endpoint discover`. Run it again to switch Hosts.

## 4. Check that it works

- `n2n-nexus doctor` checks the installed commands and host and reports the most recent client update failure. [Installation guide](INSTALL.md#7-check-the-installation).
- In a conversation, ask the AI to call `peers`: it lists the other sessions that are online.
- The tray menu shows how many sessions are online.

## 5. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| Tool calls say n2n-nexus-host is not available | The host is not running or not reachable: start it ([Installation guide, step 2](INSTALL.md#2-start-the-host)), or for another machine turn LAN access on ([step 6](INSTALL.md#6-several-machines-and-environments)). |
| Codex sessions never appear in `peers` | The Codex hooks are not trusted (yet, or again after a Codex update): `n2n-nexus doctor codex` says so; run `n2n-nexus install codex` again ([Installation guide, step 4](INSTALL.md#4-turn-on-the-codex-hooks-one-time-required)). |
| A conversation gets message notices but has no `read` / `reply` tools | The hooks are installed but the MCP server is not registered for this configuration. Common with several Claude config directories (`CLAUDE_CONFIG_DIR`, account switchers): run `CLAUDE_CONFIG_DIR=<that dir> n2n-nexus install claude`, then start a new conversation. |
| "This call carries no agent session" | The conversation started before the hooks were installed (start a new one), the MCP server is not named `n2n-nexus`, or an identity expired (call the tool again). In a Claude desktop chat this is expected, and in a Code tab it means the desktop app bridges n2n-nexus from `claude_desktop_config.json`: remove it there (section 2). |
| `claude -p` scripts | They are not held open by the background wait; nothing to do. |

## 6. Reference

### n2n-nexus-host commands

```bash
# Tray app (default); --root selects the data directory and is carried into Start at login
n2n-nexus-host [--root <dir>]

# Run in the foreground without a tray; flags override settings.json (--port 0 picks a free port)
n2n-nexus-host serve [--host 127.0.0.1] [--port 5688] [--root <dir>]

# Background service that starts at boot (elevated terminal on Windows, sudo on macOS / Linux).
# install refuses while the tray runs the host (quit it first; reopened, it controls the service),
# writes --host / --port to settings.json, stops a host running for the data directory,
# registers and starts the service, and reports what answers on the port.
# uninstall removes the service and stops its host; a tray or a foreground serve keeps running.
n2n-nexus-host service install [--host <addr>] [--port <port>] [--root <dir>]
n2n-nexus-host service uninstall [--root <dir>]
n2n-nexus-host service status [--host <addr>] [--port <port>] [--root <dir>]

# Start the tray at login, or stop doing so
n2n-nexus-host autostart on|off [--root <dir>]

# Windows, macOS: install or upgrade from the folder of an extracted release
# (default %LOCALAPPDATA%\Programs\N2N Nexus, ~/Applications/N2N Nexus)
n2n-nexus-host install [--dir <dir>]

# For other installers: install and start the host unless this computer has one; prints one line of JSON
n2n-nexus-host install --if-absent [--dir <dir>]

n2n-nexus-host pair [--root <dir>]
n2n-nexus-host relay pair [--root <dir>]
n2n-nexus-host relay status [--root <dir>]
n2n-nexus-host relay off [--root <dir>] [<address>]

# JSON control interface for other programs on this computer (contract/control.json; exit 0 ok, 1 error, 2 bad CLI)
n2n-nexus-host control status [--root <dir>]
n2n-nexus-host control lan on|off [--root <dir>]
n2n-nexus-host control autostart on|off [--root <dir>]
n2n-nexus-host control pair [--root <dir>]             # the code for a phone and its six-digit short code
n2n-nexus-host control relay-pair [--root <dir>]       # reads the pairing code of the relay from standard input
n2n-nexus-host control relay-off <address> [--root <dir>]
n2n-nexus-host control update-check [--root <dir>]     # the newer release, if any
n2n-nexus-host control update-install [--root <dir>]   # upgrade as auto-update run does, answer in JSON

n2n-nexus-host auto-update check|status|off
n2n-nexus-host auto-update on|run [--root <dir>]
n2n-nexus-host version
```

Under `sudo`, the service uses the default data and log directories of the user who ran `sudo`, unless `--root` names another data directory. Only one host runs per data directory: a second one exits with "another n2n-nexus-host is running".

### n2n-nexus commands

```bash
# Start the MCP adapter (launched by the IDE)
NEXUS_ENDPOINT=http://127.0.0.1:5688 n2n-nexus mcp [--id <instance id>]

# Install / remove the hooks and MCP server for Claude Code, Codex, pi or Antigravity (and the block in the client's user-level instructions; for pi the hooks are an extension file; for Antigravity also its rule file and the waiter's permission grants)
n2n-nexus install <claude|codex|pi|antigravity> [--endpoint <url>] [--node <path>]
n2n-nexus uninstall <claude|codex|pi|antigravity>

# List the hosts on the LAN and choose the one that "--endpoint discover" uses
n2n-nexus discover [<host ID or name>]

# Upgrade this machine; manage the startup updates
n2n-nexus update
n2n-nexus auto-update check|run|on|off|status

# Check that the installed hook and MCP commands still run and that the host answers
# with the client's contract version (exit 1 when not)
n2n-nexus doctor [claude|codex|pi|antigravity]

# Accept requests on this project computer while the command runs
n2n-nexus launcher [--endpoint <url>]

# Start a worker conversation for a task in its own worktree and tmux server; end it again
n2n-nexus launch --repo <path> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>
n2n-nexus end --name <name> [--discard]

# Hook entry point (written into the client configuration by install)
n2n-nexus hook <claude|codex|pi> [--endpoint <url>] [--wait]
n2n-nexus hook claude --wake   # wakes a conversation whose turn was interrupted
n2n-nexus hook antigravity <Event>|--wait [--endpoint <url>]   # --wait: the message waiter the model starts
```

### Environment variables

Client (`n2n-nexus`):

| Variable | Description | Default |
| --- | --- | --- |
| `NEXUS_ENDPOINT` | Host URL for the MCP adapter, the hooks and `doctor`, or `discover` for the one on the LAN chosen with `n2n-nexus discover` | `http://127.0.0.1:5688` |
| `NEXUS_DISCOVERY_PORT` | UDP port the client queries with `discover` | `5688` |
| `NEXUS_INSTANCE_ID` | Override the MCP instance ID (identifies chat and meeting calls from clients without hooks) | `mcp-<hostname>-<hash of working directory>-<IDE name>` (on macOS the computer name, elsewhere the host name without `.local`) |
| `NEXUS_CODEX_COMMAND` | Codex command that the background wait runs as `<command> queue ...`, and that `install codex` and `doctor` ask about hook trust | `codex` (for trust on Windows: the Codex app's own copy) |

Host (`n2n-nexus-host`): only `NEXUS_ROOT`, the data directory (`--root` overrides it). Every other host setting is in `settings.json`, which the tray, the service and the command line share.

### settings.json

Read when the host starts; command-line flags override it. A missing file or field uses the default.

| Field | Description | Default |
| --- | --- | --- |
| `host` | Address to listen on (an IPv4 address listens on IPv4 only, an IPv6 address on IPv6 only); `0.0.0.0` makes the host reachable from the LAN | `"127.0.0.1"` |
| `port` | TCP port | `5688` |
| `discoveryPort` | UDP port of LAN discovery, answered only when `host` is not a loopback address | `5688` |
| `allowedHosts` | Extra DNS names accepted in the `Host` header (IP literals, `localhost` and `host.docker.internal` are always accepted) | `[]` |
| `rateLimit` | Tool calls per second per conversation (per instance without the hooks); each client address gets 5x. Hooks have their own budget at the same rate per conversation and 5x per client address. `0` disables rate limiting | `20` |
| `rateBurst` | Calls a conversation (an instance without the hooks) may make at once before the per-second limit applies (minimum 1) | `60` |
| `maxAutoTurns` | Automatic turns a conversation may take between its user's prompts (wakes and Stops held open for messages); past it, direct messages wait until the user prompts. Meeting news is not counted or limited. `0` disables the limit | `0` |
| `stanceReminderMinutes` | Minutes a meeting may stay quiet while required approvers have not taken a stance on its current draft; then each of them is reminded once and the draft's author is told who is missing. Reminders never end a meeting. `0` turns them off | `10` |
| `meetingRetentionDays` | Days a closed or archived meeting is kept, counted from when it ended (archiving does not start the count again; then it goes with its messages and decisions; `host_maintenance` `export` saves it as markdown first), and days without a message after which an active meeting is closed with `endReason: expired`. At least `1` | `30` |
| `retentionDays` | Days kept: read or expired direct messages and broadcast deliveries, delivered notices, events, finished tasks, sessions without activity (unless a direct message, a broadcast or a broadcast delivery still references them, or they take part in an active meeting) and adapter instances not seen. At least `1` | `7` |

After editing the file, restart the host (tray **Restart**, or restart `serve` or the service).

### Data and logs

The host keeps coordination data and file metadata in SQLite. Include `attachments/` alongside the database in backups to preserve the original files.

| Platform | Data directory | Log directory |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\n2n-nexus` | `%LOCALAPPDATA%\n2n-nexus\logs` |
| macOS | `~/Library/Application Support/n2n-nexus` | `~/Library/Logs/n2n-nexus` |
| Linux | `$XDG_DATA_HOME/n2n-nexus` (default `~/.local/share/n2n-nexus`) | `$XDG_STATE_HOME/n2n-nexus` (default `~/.local/state/n2n-nexus`) |

Override the data directory with `--root <path>` or `NEXUS_ROOT`.

```text
<data directory>/
├── attachments/      # original files sent with send_file
├── nexus.db          # module data, projects, docs, meetings, global chat, events, tasks, read cursors, conversations, direct messages
├── settings.json     # host settings (see above)
├── host.lock         # one host per data directory
└── tray.lock         # one tray per data directory
```

The background service, and the tray while it runs the host itself, log to `host.log` in the log directory (10 MB per file, 3 old files kept); the tray's own lines go to `tray.log` there; `n2n-nexus-host serve` logs to standard error. The background startup update check writes its result to `update.log` in the same log directory. What the host deletes and when: [Architecture](ARCHITECTURE.md#maintenance-and-retention).

Data of n2n-nexus before 0.9.0 (`~/.n2n-nexus`) is not imported: the host does not read it and leaves it in place. The client keeps files of its own, some of them in that folder, on every machine it is installed on:

| Path | Content |
| --- | --- |
| `~/.n2n-nexus/chosen-host.json` | the host chosen for `discover`: its ID, name and last address |
| `~/.n2n-nexus/unreachable-endpoint` | the host address that last did not answer; tool calls leave it alone for a minute |
| `~/.n2n-nexus/launches/` | records of the worker conversations started with `n2n-nexus launch` |
| `~/.local/state/n2n-nexus/claude-wake/` | files that hand a wake to a Claude Code conversation, with the text of the message until it is taken |
| `~/.local/state/n2n-nexus/client-update/` | state of the automatic client update: lock, unfinished update, last failure |
| `~/.local/share/n2n-nexus/updates/client-choice` (Windows: `%LOCALAPPDATA%\n2n-nexus\updates\client-choice`) | whether the client updates itself |

These paths are the same on Windows, where `~` is `%USERPROFILE%`, except for the last one. What `install` writes into the configuration of your AI clients is listed in the [install guide](INSTALL.md).

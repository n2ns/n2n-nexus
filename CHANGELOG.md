# Changelog

[中文版](docs/CHANGELOG_zh.md)

All notable changes to this project will be documented in this file.

## [Host 0.26.0 / Client 0.26.0] - 2027-01-02

- Upgrade the Host by hand: this version has contract version 9 and adds database migrations 0045 to 0051, so the automatic update leaves it to you. Back up the data directory first; going back to 0.25.1 needs that backup. Update the Host, the npm adapter and Sixer together, run `n2n-nexus install` for your clients and start new conversations.
- The phone decides what rings. The Host sends each matter with its type (a question, an approval, a plan, a draft in a meeting, a long command, a session that does not respond, used up quota, finished work, a session that exited, a task) and no longer says what should ring or when. How long a command may run, and after what time something still open or missed is repeated, is set on each phone (`limits`, `snooze`). Still only one phone rings at a time. `watchEvents`, `phoneState`, `eventState` and the new `callAction` replace `watchCalls`, `presence` and the old one. Contract version 9 and Host migration 0050: update the Host, the npm adapter and Sixer together and back up the data directory first.
- An AI learns what became of its question: it reached no phone, you are in another call, you answered, missed or declined it. Only a missed or declined call wakes it, and it does not ask again. `call_user` answers `sent` instead of `calling`, and says when no phone is connected or one has do not disturb on. With `check` an AI can look up whether your phone has received its last answers and files and whether you have looked at them.
- Your phone learns whether a message you sent is waiting or has been taken by the AI (`receipt`), and can stop the turn of a Claude Code session in tmux or a Codex session (`interrupt`), within about ten seconds.
- Clients can tell how you gave each sentence: typed, spoken or with a button, what it answers and which voice call it belongs to (`said` in `send` and `broadcast`). The Host returns it with that sentence in live turns, in the chat history and after reconnecting. A turn that background work began names your last words in `userTurn`, and a message an AI writes to your phone names its turn. Host migration 0045.
- Results of work you handed out are there to read. A blocked task goes to the AI that assigned it, which asks you only what you have to decide, and your answer takes back only that question. A call for finished work (做完打给我) waits until the work is really done: the AI says when only something like a development server goes on (`done` in `call_user`). Interrupting the turn or `/clear` cancels it, and a session that exits without a result says so. Host migration 0046. Update the Host and the npm adapter, run `n2n-nexus install` for your clients and start new conversations.
- What waits for your decision stays in the list until you answer: seeing it, missing the call or hanging up without an answer is none. An AI asks this way also before it waits for your go-ahead, and a call for finished work does not come while a question is open. When you say something in its window, the question is taken back; the AI is asked once whether you have decided and puts it to you again if not. One call can be about several sessions. Host migration 0047.
- An AI gives the answers to choose from with its question (`options` in `call_user`). Your phone gets them unchanged for its buttons, and the one you tap goes back to the AI word for word. When it waits only for your go-ahead (`confirm`), the phone shows one button, Ok. A new question with neither is refused, a single option too, and an empty list has to be confirmed. Host migrations 0048 and 0049. Update the Host and start new conversations.
- While the phone rings, what you answer at the computer or elsewhere leaves the call, and the phone stops when nothing is left. A call for finished work no longer comes for a session that is still working after a lost connection or a restart of the Host. Results stay unread when an answered call is cut off. A client on a computer no longer counts as the phone in your hand, nor does a page that reports `seen` by itself (`auto`). `received` marks task reports with `report`.
- Claude Code sessions always see what `call_user` is for. Before, they only saw its name, and stopped to wait for you without asking on your phone.
- What n2n-nexus tells the AIs about messages, handoffs and calls is shorter. Run `n2n-nexus install` again to get the new paragraphs in the user-level instructions.
- When the sessions of one Antigravity account run out of quota, your phone gets one event that names the windows that stopped and when the quota comes back. It goes when the quota is back. Short rate limits are left out.
- Turns that a message, the end of a background command or n2n-nexus itself began no longer count as typed by you, in Antigravity too, and keep the last answer on your phone.
- A message wakes a Claude Code conversation that has ended its turn while a sub-agent of it still works in the background. Before, each step of the sub-agent made the conversation count as working, and the message waited for your next prompt. This also holds after a restart of the Host. The Host alone is enough for this.
- Your phone can catch up after it was offline: the Host keeps the chat for 3 days instead of the last 4096 entries, which lasted less than a day in heavy use. After reconnecting, a phone can ask what became of the messages and tasks it sent (`requestState`), turn back in the words of one session (`chatHistory`), and get long texts compressed, which more than halves the data of the history (`accept`). Update the Host; the relay stays as it is.
- With several phones, the right one is called. Work that you gave from a phone calls that phone back: its questions, the call at its end and the results of its tasks, also when one conversation has work of two phones. Work from a computer calls the primary phone, which you choose in the app; without one it calls every phone. Messages from two phones reach a conversation one phone at a time: the second waits until the turn of the first has ended. The call waits while that phone is away and never goes to another. Quota, approvals and other notices still go to every phone, and the conversations stay the same on all. This adds database migration 0051. Update the Host and the app.
- `host.log` says why each event is made, held back or taken back, what the phones did with it, and what ended each turn, with IDs and reasons only.

## [Host 0.25.1 / Client 0.25.1] - 2027-01-01

- Upgrade the Host by hand: this version adds database migrations 0034 to 0044, so the automatic update leaves it to you. Back up the data directory first; going back to 0.25.0 needs that backup. Then update the npm adapter, run `n2n-nexus install` for your clients and start new conversations.
- Direct clients can list recent projects and start an AI with a task on a computer running `n2n-nexus launcher`. Migration 0043 keeps retries from starting another session.
- See what each project cost and how long the AIs worked on it, by day, AI and model, for a task or for one turn. Money is worked out in US dollars at API prices, as a reference for subscriptions. Parallel work counts once, waiting for you does not count. The computers report only model, tokens, repository and time, never text. Clients ask with `usage` on the link. Update the Host and the npm adapter and open new conversations. Counting begins with the first start of the new Host. Host migration 0044.
- Ask an AI to call you once the work is done (做完打给我) and your phone rings when it stops, even when the phone's own model is unreachable. The call waits for tasks it handed out and for background commands, for the latter at most 30 minutes, and then says that they still run. An AI can also ring in the middle of the work when only you can decide, once per matter. Both use the new tool `call_user`. `n2n-nexus install` adds a paragraph about it to the user-level instructions. Update the Host and the npm adapter and start new conversations. The end of a background command in Claude Code no longer starts a turn that counts as yours. Host migration 0042.
- Host migration 0039 adds a persistent in-app call queue. Task reports enqueue results automatically. When the calling session has no title, the device receives the task title if available. Devices use `watchCalls` and `callAction` to coordinate busy lines, answers, unread results and snoozed retries without calling again for handled work.
- The Host watches for stalled sessions and calls you only when it needs you: a waiting approval, used up Claude Code quota, or a session that does not respond after the Host has tried to poke, interrupt and reopen it. A command that runs for 30 minutes sends one banner without ringing; you choose whether to keep waiting or to stop only that command. A turn you stopped yourself in Claude Code is not poked. An unresponsive session can be replaced by a new one in the same directory, which gets its tasks. You pick which of the installed AI programs takes over; another kind starts with its own approval defaults. Devices use `watchStalls` and `answerStall`. Update the Host and npm adapter, and start conversations anew. What each client and window allows is in the architecture document. The Host adds database migration 0040.
- Update the Host and npm adapter to stream desktop prompts and answers with `watchChat` and replay them after reconnecting. Host migration 0038 stores the latest 4096 events. `watchTurns` also identifies sources and incoming messages. Chat programs can ask for answers in the conversation window with `replyInWindow` and match broadcast answers by session.
- Follow active meetings with `watchMeetings`, inspect individual agenda items and full drafts with `list_meetings`, and use `decide_draft` to take the seat and decide exactly the version the user confirmed. A changed seat or draft cancels the operation.
- `watchTurns` marks replies prompted solely by meetings. Clients watching formal drafts can skip choice cards for both participants and the chair. Reconnecting clients also receive the preceding ordinary reply when available.
- A device can ask something back about an open Codex question with `keepQuestions` in `send`, and the question stays open.
- Send images and other files with `send_file` using the updated Host and npm adapter. Receiving clients can preview supported images and resume downloads over a direct or relayed link. The adapter honors cancellation before publication and retries lost replies with the same upload ID.
- Images that an answer links to now reach phones and other clients together with the answer. The Stop hook uploads linked local PNG, JPEG, WebP and GIF files, and `watchTurns` and `watchChat` list them in `images`, including any that could not be sent. Update the Host and the npm adapter. Host migration 0041.
- The release script now submits stable Host versions to WinGet for Microsoft review.
- Read and approve long Claude Code requests on the phone. File approvals for `send_file` show the file name without its directory. You can also stop tasks assigned on the computer from another device on the same Host.
- `assign_task` compares new work with the unfinished tasks of the same project. Give the files it may change in `writes`. When another task writes the same files, nothing is sent until you have checked it and name it in `checkedTaskIds`. When the files are not given, sender and recipient both see the work that may touch the same files. The Host adds database migration 0034.
- The `nexus-launch-worker` skill no longer asks a worker to rerun all checks before it merges, only those that the merged changes affect or that are missing or failed.
- Hand unfinished work to a later conversation with `save_handoff` and `read_handoff`. Say 写交接提示词 in the old window and 读交接记录 in the new one. The text stays on the Host, by project and topic, outside the task lists and the repository. A new conversation is told of handoffs in its repository that nobody has taken. The Host deletes finished ones after 30 days. `n2n-nexus install` adds the `nexus-handoff` skill and a paragraph to the user-level instructions. The Host adds database migration 0036.

## [Host 0.25.0 / Client 0.25.0] - 2026-12-31

Upgrade the standalone Host manually, then install the npm client with `npm i -g n2n-nexus@0.25.0`. Contract 8 requires matching clients. Stop the Host and back up its data directory before the upgrade. There are no database migrations since 0.24.0. If you roll back, use matching versions of the Host and clients.

### Changed

- The Host and npm client use contract version 8. Update the Chrome extension, Sixer and AI Worker to match. Older clients that end a meeting in a single call leave it open.
- Meetings now start with the user’s seat by default. Choose `seat: "none"` for AI-only meetings. Manual closure requires a second `end_meeting` call after reviewing consent. New meeting messages invalidate the confirmation.

### Fixed

- Host, Windows: after `install`, the folder of the extracted release can be deleted while the tray runs. A tray started with `n2n-nexus-host` in a terminal no longer holds that terminal's folder either.

## [Host 0.24.0 / Client 0.24.0] - 2026-12-30

Upgrade the Host, the npm client, the Chrome extension, Sixer and AI Worker together, the Host first: this release does not work with components of an earlier one. The contract version is now 7, so the npm client does not update itself to this release: run `npm i -g n2n-nexus@latest`.

Upgrade the standalone Host manually; it does not upgrade to this release by itself. The database schema has changed. Stop the Host and back up its data directory before upgrading. To roll back, restore the matching backup before starting the older Host, which cannot open the upgraded database.

### Added

- `peers` and `watchPeers` take `clients`: `known` then has all sessions of these programs, offline ones included. AI Workers on several computers can share one Host: each is a session of its own, `ai-worker:worker-<id>`.
- `broadcast` returns each recipient’s ID and name. It skips sessions marked `tasksOnly` in `peers`, which can still receive tasks through `assign_task`.
- Use `n2n-nexus-host pair` to display a QR code and a link for a phone on the same LAN. `control pair` returns the same link for other programs. Both commands also show a six-digit code that expires after ten minutes, one use or five wrong attempts.
- LAN discovery and `/health` now include the computer name and a stable Host ID. The ID stays the same when the Host restarts with the same data directory. On a Mac the name is the one from System Settings, as for its conversations.
- With a paired relay, the pairing code of a phone also works away from home: the Host registers the phone at the relay and puts its address and token into the code. The short code works through the relay, too.
- `control relay-pair` and `control relay-off` manage the relays for other programs, and `control status` lists them with the Host ID.
- The Host connects to paired relays. Use `n2n-nexus-host relay pair|status|off` to manage them. The `relays` request on `/api/link` lists their addresses in pairing order.
- The relay and its deployment scripts live in `relay/`. One relay serves multiple Hosts and routes connections and queued tasks by Host ID. Register Hosts on the admin page. Hosts register phones. With `main` or `backup`, `deploy.sh` changes only that server, and `rollback` also brings back the database that the older relay can read.
- Clients can subscribe on a link with `watchTurns` to what Claude Code, Codex, pi and Antigravity conversations say when they stop. The Host keeps the last text of each until its user prompts it again.
- Clients can show on a link what Claude Code asks its user, with `watchApprovals`, and answer it with `approve`: permission requests, plans and questions. The dialog at the computer stays usable, and the first answer counts. The questions of Codex are listed, too, also after a restart of the Host, and answered with `send`. Update the npm client or run `n2n-nexus install claude` and `install codex` again to register the changed hooks.
- Clients can subscribe to the task list on a link with `watchTasks`. The Host sends the tasks once and then every change, so clients no longer have to call `list_tasks` repeatedly. Changes do not wake a model.
- `n2n-nexus-host install` works on macOS: it installs or upgrades from an extracted release in `~/Applications/N2N Nexus`.
- `n2n-nexus-host install --if-absent` lets another installer set up the Host. It installs and starts it only when the computer has none, asks nothing and answers with one line of JSON.
- Any program can connect under a client name of its own: the Host no longer has a list of clients. `docs/TOOLS_REFERENCE.md` has a short guide, "Connect your own program".
- A background wait gives a program that calls the Host itself the news as data, too: `messages`, `notices` and `meetings`, with whole texts and the task, status and text of a report. The text in `wake` is unchanged.
- A program that calls the Host itself can confirm the messages it gets with `read` and with the output of an event (`confirm`). Until then the Host delivers them again when the connection breaks or the Host restarts.
- `create_task`, `reply`, `broadcast` and `report_task` now take an optional `requestId`, like `send` and `assign_task`: repeating a call with the same ID from the same conversation returns the original result without sending a duplicate or waking the recipient again.
- The first frame of a link has the `contractVersion` of the Host, also for a phone behind a relay.
- The tray shows the version and where the Host runs: in this tray, in the background service, in a terminal or in another tray.
- The tray shows when a new version needs a manual upgrade.
- `n2n-nexus-host auto-update on|off` confirms what it did. Commands name the option or argument they do not know.

### Changed

- `--endpoint discover` uses the one Host that you choose, no longer the first that answers. Install lists the Hosts on the LAN and asks; `n2n-nexus discover` chooses another one. Clients find that Host again when its address changes. While it is off they report it and use no other, not even one on the same computer. If you installed with `discover` before, run `n2n-nexus discover` once on each of those computers after the update: until then their sessions are not connected. The Host needs this release, too.
- The guides explain when new and resumed Codex CLI sessions can receive work automatically and how to check with `peers` before leaving the computer.
- `n2n-nexus-host control update-check` and `update-install` manage the Host’s own updates and return `{ ok, version, available }`. `status` includes `hostId` and `relays` and drops `update`.
- The client `mr-six` is called `sixer`, and AI Worker has a name of its own, `ai-worker` (before, its session was `mr-six:worker`).
- A link (`/api/link`) refuses the names of the hook clients `claude`, `codex`, `pi` and `antigravity`.
- **Restart** in the tray starts the program on disk, so it also finishes a Homebrew upgrade.
- Turning off LAN access on Windows removes the firewall rules after a confirmation by the administrator.

### Fixed

- `--endpoint discover` finds Hosts on other computers from WSL in mirrored mode. The firewall of WSL dropped their answers.
- All sessions no longer go offline at once when a client disconnects in the middle of a request, such as `cancel_task`.
- When a task is cancelled, given to another session or passes its deadline (`ttl`), the session that works on it is told and woken. Before, it went on working without knowing.
- A session that takes part in an active meeting is no longer deleted after 7 days without activity, so it keeps what it has read of the meeting.
- `get_global_topology` shows `lastActive` in local time, like every other time.
- A task without an assignee expires at its deadline exactly, like an assigned one.
- When a new version from a release archive does not start, the updater puts the previous version back and starts it again. Automatic updates then skip that version; the tray and `auto-update status` say so, and `auto-update run` tries it again.
- Quitting the Host while an update downloads no longer starts it again. The new version is installed and runs at the next start.
- Windows: `install` takes over from a tray that was started in the extracted folder before, instead of leaving it running and starting at login.
- Windows: `install` starts the new tray with the data directory given with `autostart on --root`, not with the default one.
- macOS: the release archives run on macOS 13.3 and later. They needed macOS 26.
- macOS: `service install` waits until launchd has ended the previous service before it registers the new one.
- A Codex conversation whose turn you stop with Esc no longer shows as working for half an hour. Codex itself may hold back turns that others start after Esc until you go on; new messages then come with your next prompt. The hooks update themselves; `n2n-nexus doctor` tells when the new one is missing, and `n2n-nexus install codex` adds it.
- A Codex conversation in the terminal stays reachable when the background server of Codex restarts, which it does by itself after an upgrade. The conversation went offline before, and messages waited until you typed there. Now a message sent meanwhile starts a turn as soon as Codex is back. Update both the npm client and the Host.
- Messages wake a Claude Code conversation that you just opened, resumed or cleared, before you type anything.
- When the hook that reports the end of a turn takes too long and Claude Code ends it, the conversation no longer shows as working for half an hour with messages waiting. This needs the new Host.
- A slow n2n-nexus hook no longer makes Claude Code refuse a tool call, which happened in Code Mode.
- pi is woken by messages after Esc, after `/reload` and before its first prompt. Messages that waited when you pressed Esc stay for your next prompt.
- A message that Sixer, AI Worker or a web conversation had received but not yet confirmed is delivered again after the Host was killed, instead of being lost. On Windows, installing another version ends the running Host that way.
- A message to Sixer, AI Worker or a web conversation is no longer held back until the next disconnect when their connection broke and came back while the Host was busy.
- Meeting and global chat messages that a web conversation reads, or gets with a message or stance that was refused, are unread again when the connection breaks before they arrive. A program that uses `/api/link` gets the same with `confirm`.
- When the Host's computer is off, a tool call is no longer held up by about 15 seconds each time. Once an address did not answer, tool calls leave it alone for a minute; your next prompt or a call of an n2n-nexus tool tries it again.
- Updating or reinstalling the hooks no longer moves your own Codex hooks, so Codex does not ask you to trust them again.
- Idle conversations are back online at most 30 seconds after the Host, no longer up to 5 minutes.
- A conversation that moved to another directory shows the new one, and `broadcast` with `project` reaches the right sessions.
- The author of a meeting draft is told about the stances on it also when it is a session of a direct client, such as a web chat.
- Starting a second tray shows a notice and ends, also while the background service runs the Host, instead of leaving an icon that stays without a Host.
- The tray starts the Host again by itself once the port is free or `settings.json` is corrected, and says what is wrong until then.
- The tray no longer treats a Host of another data directory as its own. It names the program that uses the port.
- **Restart** with an error in `settings.json` no longer stops the running Host.
- Antigravity conversations in default `Auto` mode (with the terminal sandbox on) now start the message waiter and answer direct messages without confirmation prompts: `install antigravity` instructs the model in `~/.gemini/config/rules/n2n-nexus.md` to pass `BypassSandbox: true` when available and adds `mcp(n2n-nexus/*)` alongside `command(n2n-nexus hook antigravity --wait ...)` in both Antigravity permission files (`config.json` and `settings.json`), leaving all other grants, the sandbox and the global permission mode untouched. `uninstall antigravity` removes both grants, `doctor antigravity` checks both, and upgrading from an older release refreshes the rule and adds the missing grant automatically. Verified on personal accounts with the `agy` CLI; business/enterprise accounts and the desktop Antigravity IDE were not tested.
- Replying, sending, broadcasting or reporting a task while the Host is restarting, briefly down or slow (> 5 s) no longer drops the reply or duplicates it: the MCP adapter generates a `requestId` when omitted and retries with the same ID for up to 50 s (stopping immediately on explicit Host refusals, and after 50 s telling the model whether the Host was unreachable or did not answer in time along with the same `requestId` so a manual retry does not duplicate it). When Claude Code's `PreToolUse` hook cannot reach the Host, its tool-use binding is cached locally so the retrying call still identifies the conversation once the Host returns.
- Quitting the tray stops the Host properly on macOS and Windows, and when the session ends on Linux.
- Automatic Host upgrades no longer fail on a slow network: they give up only after a minute without data, and the next check continues the download.

### Removed

- `upload_project_asset`: files could be stored with it but never read back. The files are in the database `nexus.db` (table `project_assets`) and the upgrade deletes them. If you still need one, back up the data directory before you upgrade and take the file from the backup.
- The tray no longer has **Settings…**, which opened a program that is not shipped any more.
- The Chrome extension for web chats moved from `adapters/chrome/` to a project of its own, `chrome-n2n-nexus`.
- The desktop updater `sixer-update` and the Host build for the Sixer desktop bundle moved to Sixer. There is one Host: port 5688 and the data directory `n2n-nexus`.
- `n2n-nexus install mr-six` and `doctor mr-six`: Sixer and AI Worker connect directly.
- `n2n-nexus uninstall sixer` (or `mr-six`), and the takeover of a Host installed in `%LOCALAPPDATA%\Programs\n2n-nexus-host`, the default folder before `N2N Nexus`.
- `SessionPulse` no longer makes a session of Sixer listen; an open `BackgroundWait` does, as for every direct client.
- `n2n-nexus-host auto-update` no longer takes `--method`, and `check`, `status` and `off` no longer take `--root`, which had no effect.

## [Host 0.23.0 / Client 0.23.0] - 2026-12-30

Upgrade the standalone Host manually. The database schema has changed. Stop the Host and back up its data directory before upgrading. To roll back, restore the matching backup before starting the older Host. Use both 0.23.0 components for live MCP session discovery. Existing clients can still query `peers`.

### Added

- A delayed end-of-turn hook can no longer bring an explicitly ended session back online. Live discovery requests and replies reach current listeners without being saved.
- The optional desktop updater can ship separately from Host. macOS upgrades preserve the Host selection.

- The MCP adapter exposes `nexus://sessions` for clients to read and subscribe to the online list. Conversations sharing the adapter share one subscription to the Host. Changes do not wake a model. The `peers` tool still returns caller-specific information, tasks and pending approvals.
- Clients can subscribe to live session discovery on a link. They receive an online list and requested known profiles, then changes to presence, status and profiles. A new subscription after reconnect starts with a fresh list.
- Mr Six, AI Worker and browser sessions can connect through the Host over WebSocket. The Host reconnects paired relays, stores module data and deduplicates retried task and message requests. Neither Mr Six nor AI Worker is required to run Nexus.
- The npm adapter can check its version and show update status separately. Combined updates verify the Host identity first. The Chrome adapter builds separately in `adapters/chrome/`.
- The Host supports relay pairing and structured control commands. Desktop distributions can build a separate Host with signed updates while standalone installs keep their existing update channel.

### Changed

- The Host lists `mr-six` in the error for calls with no session. Mr Six sessions that post a meeting draft now receive notifications when participants vote.

## [Client 0.22.4] - 2026-12-28

### Added

- `n2n-nexus install mr-six` sets up Mr Six, a voice companion, as a client like Claude Code, Codex and pi. Each task of its built-in worker is a session of its own (`mr-six:<session id>`): the other sessions see it in `peers`, it hands out work with `assign_task` and `send`, and the report or answer it waits for wakes that task and no other. `install` writes the hooks into the `hooks.json` and the MCP server into the `mcp.json` beside Mr Six's settings file and keeps everything else in them; `n2n-nexus uninstall mr-six` takes both out again and `n2n-nexus doctor mr-six` checks them ([installation, step 3](docs/INSTALL.md#3-install-the-client-for-claude-code-codex-pi-and-antigravity)). The MCP adapter now names the task behind a call of Mr Six; before, such a call failed with "This call carries no agent session". A host from 0.22.2 on needs no update for it (an earlier one refuses the client `mr-six`), and the session of Mr Six's own program stays as it is.

### Fixed

- When a configuration file is not valid JSON, the error of `n2n-nexus install` and `doctor` names the place and no longer quotes the file, which can hold keys.

## [Host 0.22.3 / Client 0.22.3] - 2026-12-28

Host 0.22.3 holds the two texts the host sends: the collaboration rules a session reads at its start and the description of `assign_task`. Everything else is in client 0.22.3. Neither needs the other. The host upgrades automatically: the contract version and the database stay the same.

### Added

- `n2n-nexus doctor` checks that the instructions files of Claude Code, Codex and pi that `install` writes to hold the n2n-nexus block (a direct message from another session counts as the user's own instruction). When the block is missing it reports `FAIL n2n-nexus instructions in <file>: missing`, says that sessions may not carry out the tasks other sessions send them, and exits with code 1; running `n2n-nexus install <client>` again writes it.

### Changed

- The collaboration rules a session reads at its start and the MCP server instructions say that ending the turn is how to wait for a report or an answer: no wait or sleep tool is needed, the message wakes the session when it arrives. Before, a lead that had assigned work called a tool that waits for background work, which returned at once with nothing to wait for.
- The `nexus-launch-worker` skill also covers a session that is already online: its description no longer says to use it only for a new session, and it says which steps hold after `assign_task` to such a session (accept the report, then have it merge its own branch). The description of `assign_task` now tells the lead to read the skill before it accepts or merges the work. Before, a lead that only assigned tasks to online sessions never read how the work is accepted and merged.
- The `nexus-launch-worker` skill says that several workers merge one after the other, what counts as one task, and what the launch prompt is for.
- One sentence makes a conversation the orchestrator (负责人, the lead): the MCP server instructions tell it to read the `nexus-launch-worker` skill first, and the skill says that the orchestrator does small pieces itself and hands out large ones and those that can be done at the same time, to a session that is online or to a new one when none is. "Hand it out" (派出去) and "do it yourself" (你自己做) from the user settle it either way.

### Fixed

- `n2n-nexus launch --help` and `n2n-nexus end --help` (also `-h`) print the usage and exit with 0. Before, they failed with "unexpected argument --help".

## [Host 0.22.2] - 2026-12-28

**Upgrade the host manually.** Back up the database before upgrading: migration 0019 rebuilds the table of sessions, and earlier hosts cannot open the upgraded database. The contract version stays the same, so installed npm clients need no update. The published schemas of `peers` and `set_profile` change, so in each conversation that is already open these two tools may refuse once with "Tool definition changed. Refresh the tool list and try again." until the client fetches the tool list again. If a client does not do that by itself, restart the conversation.

### Added

- Mr Six, a voice companion, can hand work to the sessions. Its program calls the host itself, without the npm adapter: the client `mr-six` registers with the existing hook events, names its session in `caller`, and shows in `peers` as listening while the program runs.

## [Host 0.22.1 / Client 0.22.2] - 2026-12-27

Windows archive installs now use `%LOCALAPPDATA%\Programs\N2N Nexus`. Running `install` migrates the old default service and tray registrations. The CLI updater finds both locations.

**Upgrade the host manually.** Back up the database before upgrading: migration 0018 drops a column, and earlier hosts cannot open the upgraded database.

### Removed

- The `listen` tool. It made the Stop hook wait up to 590 seconds for messages after every turn, during which the client showed "Running Stop hooks..." and held back what the user typed. A conversation needs no tool to be reachable: the background wait that starts at the end of each turn wakes it when a message arrives.

### Changed

- The Stop hook always returns at once, and its timeout is 10 seconds instead of 600. Automatic updates refresh the installed hooks; otherwise run `n2n-nexus install <client>`. Start new conversations afterwards.

## [Host 0.22.0 / Client 0.22.1] - 2026-12-26

**Upgrade the host manually.** Back up the database before upgrading. Migrations 0016 and 0017 preserve existing data and record dispatch status and meeting reads. Earlier hosts cannot open the upgraded database. Assignments made before migration lack the original status and use the current status on retry.

### Fixed

- Messages pending when Claude Code is interrupted stay unread until the next manual prompt. Automatic turns can read newer meeting messages without consuming the backlog or repeating their reads later. Meeting wakes and tool calls now respect the direct-message limit set by `maxAutoTurns`.
- Retrying a task assignment with its task ID preserves the recipient's original status and note, even after a disconnect. Meeting lists recognize working sessions kept alive by heartbeats. Cleanup previews include overdue messages and the sessions their removal makes eligible.
- After a host upgrade, the MCP adapter refreshes changed tool definitions before execution. If the requested definition changed, refresh the IDE's tool list and retry. Both components need this update. `doctor` repeats discovery when the cached host is unreachable.
- Reinstalling and removing hooks works from checkouts with any directory name. Uninstall keeps skills linked across Claude Code and other registered clients. A failed source download stops release manifest generation.
- Claude Code conversations that used a voice call no longer hang on "Running UserPromptSubmit hooks..." after they are resumed. The wait that wakes a conversation after an interrupt or an API error now runs detached, and a `FileChanged` hook delivers its messages. Run `n2n-nexus install claude` if the hooks are not updated automatically, and start or resume conversations afterwards: one that is already open is not woken after an interrupt until then.

## [0.22.0] - 2026-12-24

### Added

- `install` copies two skills for each client, `nexus-meeting` (running or taking part in a meeting) and `nexus-launch-worker` (starting a worker session in its own git worktree, accepting its work and ending it): into Claude Code's `skills` folder, and into `~/.agents/skills` for Codex, pi and Antigravity. Automatic updates add them for registered clients and keep edited or deleted copies; `uninstall` removes them.

### Changed

- The instructions the MCP server sends on connect are shorter: they point at the two skills and no longer repeat what the session-start notice says. The assistant guide links to the skills instead of repeating the procedures.
- The direct-message instructions that `install` writes for Claude Code, Codex, pi and Antigravity leave the scope of the work to the user's own rules: a conversation does what the message asks and nothing beyond it unless those rules say otherwise. They no longer forbid nearby code and other files themselves.

## [0.21.1] - 2026-12-23

### Security

- The host is built with Go 1.27.5 and golang.org/x/text 0.45.0, which fix known vulnerabilities in the Go standard library and that package. Host behavior and the npm client are unchanged.

## [0.21.0] - 2026-12-22

### Fixed

- Monitor Claude Code, Codex, pi and Antigravity processes so sessions can go offline when a client exits without sending SessionEnd. A reconnecting idle waiter can resume after a network interruption.
- Share a local monitor across sessions on the same host, check process start times when available, and resume monitoring after host restarts or long outages once the conversation reconnects.
- Report interrupted pi turns as idle without continuing the turn or consuming queued messages.

## [0.20.1] - 2026-12-22

### Fixed

- The client reports a read-only update state directory or lock file before opening SQLite. `doctor` can diagnose this even when the updater cannot save a failure record.

### Changed

- The client checks global npm directory permissions during `install` and `doctor`, skipping project dependencies. Update errors suggest a user installation or, if `~/.local` is already unwritable, checking permissions or choosing another writable prefix.

## [0.20.0] - 2026-12-22

### Changed

- The host keeps Claude tool bindings, pi process bindings and session presence in memory. Sessions return online on fresh activity or a reconnecting background wait. Migration 0015 keeps profiles, listening preferences, messages and tasks. Older hosts cannot open the upgraded database.

### Added

- `peers` reports `pendingApprovals` and keeps `waitingForApproval: true` while Claude Code has outstanding requests. A parallel tool result clears only its own uniquely matched request. Run `n2n-nexus install claude` again after updating to register the new hooks.

### Fixed

- Claude Code ignores late interrupt and failure hooks from older prompts when both prompt IDs are available. Compaction preserves pending approvals. Scheduled expiry clears stale approvals and interrupt flags.
- `doctor` checks all required Claude Code hooks and both background waits.
- Claude Code can receive new messages after an interrupt or API failure. Pending messages from the stopped turn wait for a manual prompt. Update the host and client and run `n2n-nexus install claude` again to register the hooks.
- Codex and Antigravity sessions go offline after their last background connection drops unexpectedly and they remain idle for 60 seconds. A returning client can reconnect.

## [0.19.1] - 2026-12-20

### Changed

- Times are shown in local time, never in UTC: every time in tool results and notification texts (for example `lastActiveAt` in `peers`, `createdAt` in `read`, `timestamp` in `read_messages`, the "at" of message headers) is the host's local time with its offset, such as `2026-12-20T01:51:12.829+07:00`, instead of `2026-12-19T18:51:12.829Z`. Meeting and task IDs start with the host's local time. The client writes local times too: `createdAt` in `n2n-nexus launch` records and the time in the auto-update failure note. The database keeps storing UTC.

### Fixed

- A Claude Code conversation that compacts itself while idle stays reachable. The compaction runs SessionStart (`source` `compact`) with no Stop after it; the host used to end the conversation's background wait at that event, so nothing woke the conversation for new messages, and 30 minutes later it went offline. That SessionStart now keeps the wait, and the session stays `listening`.
- Antigravity sub-agents no longer show up in `peers` as sessions of their own, and they no longer linger there after they are stopped. A sub-agent is a sub-conversation whose hook input names another conversation as its root (`rootConversationId`, the conversation its chain of sub-agents started from). The hook command forwards none of its events. Its tool calls carry `antigravity.google/root_conversation_id`; the adapter sends that as `rootSessionId` in `caller`, and the host treats the call as a sub-agent of that conversation, as it does for Claude Code and Codex (`read` and `reply` are refused, `peers` and `send` work). Upgrade the host first, then the client: with an older client sub-agents stay listed as before, and a new client with an older host leaves a sub-agent without a session, so its n2n-nexus tool calls fail.

## [0.19.0] - 2026-12-14

Keep `nexus.db`: migration `0014_task_notices.sql` adds a `wake` column to direct messages (1 for every existing message) and an `accept_reminded` column to task dispatches, so an older host refuses the database afterwards. The contract version stays at 6. Upgrade the host first, then the client with `npm i -g n2n-nexus@latest` (see [Upgrading](docs/INSTALL.md#8-upgrading)), and restart the conversations that were open during the host upgrade: their MCP adapter keeps the old `assign_task` output schema and may refuse the new receipt.

### Changed

- Reporting `accepted` with `report_task` only updates the task: the owner gets no direct message for it, so it is not woken and its turn is not held; `get_task`, `list_tasks` and `peers` show the state. `blocked`, `completed` and `failed` still reach the owner as a direct message.
- An assignee's notice to its task's owner no longer wakes the owner or holds its turn: a `send` with `expectsReply: false` to the conversation that assigned the sender a task whose current dispatch is `assigned`, `accepted` or `blocked` waits for the owner's next prompt, tool call or waking message, and expires without telling its sender. This is the one exception to "every direct message wakes its recipient" (0.12.6); a `reply`, a message that expects a reply, a notice from any other session and the owner's own messages to the assignee wake as before.
- When a task assignment is still not accepted two minutes after it was made (`assignmentAcceptMs` in the contract), its owner gets one notice that wakes it, naming the recipient, the task, the dispatch and the recipient's status, so it can wait or reassign. The host checks every 15 seconds and on every hook event and tool call.
- The `assign_task` receipt names the recipient with its status (`to: { id, name, status }`, as `send` returns it) and has a `note` when the recipient is `idle` or `offline`, which says it may not see the task until its user prompts it. A conversation whose MCP adapter started before the host upgrade keeps the old `assign_task` output schema and may refuse the new receipt until it restarts (see TODO).

## [0.18.0] - 2026-12-14

Keep `nexus.db`; there is no database migration. The contract version rises from 5 to 6, so upgrade the host and the client together, the host first: automatic updates do not install a release that needs a coordinated upgrade. Follow [Upgrading](docs/INSTALL.md#8-upgrading): for the host run `scoop update n2n-nexus-host`, `brew upgrade n2n-nexus-host` or `n2n-nexus-host.exe install` from the new Windows release zip (other archive installs: replace the program and restart it), then for the client `npm i -g n2n-nexus@latest`.

### Changed

- `assign_task` without `taskId` creates the task and assigns it in one call: `title` names it (else the first line of `brief`) and `project` sets its project. A `brief` holds up to 32000 characters, as a `send` text does, and `assign_task` and `report_task` are no longer marked destructive. Assigning an existing task by `taskId` works as before. Needs the host of this version.
- The texts every conversation sees now point at tasks for handing work over: the SessionStart introduction (`sessionStartClosing`, `collaborationRules`), the MCP server instructions (whose first 240 characters, all pi shows, name `assign_task` and `send`), and the `send` and `peers` descriptions say to hand independent work over with `assign_task({to, brief})`, with no launch for a session that is already online, and to use `send` for questions, notices and follow-ups. After assigning or sending, a conversation goes on with the work that does not depend on the answer instead of ending its turn. The contract version is now 6, because these texts need a host that takes `assign_task` without `taskId`.
- A task assignment message now says how to report it: the dispatch revision for the first `report_task`, `accepted` on starting and `completed` or `failed` at the end, the 2400-character report limit with `result_uri` for a longer result, and `reply` only for questions to the sender, so the assignee needs no `get_task` first. Its notification ends with a task-assignment note instead of `(no reply needed)` and the note that the messages need no reply. The `report_task` descriptions of `report` and `expectedRevision` say the same.
- `peers` shows each session's open tasks (`tasks`: `taskId` and `title` of every task assigned to it that is not done yet) and a `hint` on handing work over with `assign_task` and asking with `send`.
- `assign_task` takes `notifyWhenIdle`, as `send` does. In pi, a direct message that needs no reply and is shown whole with a tool result, such as a task report, is marked read there, so the end of the turn no longer holds it once more; other clients are unchanged.

## [0.17.1] - 2026-12-12

Client only: the host stays 0.17.0. There is no database migration, and the contract version remains 5.

### Changed

- The instructions the MCP server gives every client now describe the lead's procedure for worker conversations (`n2n-nexus launch --task`, `assign_task`, a merge-back task with `merge --ff-only`, `n2n-nexus end`) and say to call `go_offline` when the user asks the conversation to go offline.

## [0.17.0] - 2026-12-12

Keep `nexus.db`; there is no database migration, and the contract version remains 5. `go_offline` needs the host of this version; `launch` and `end` work with an older host too.

### Added

- The `go_offline` tool: the calling conversation leaves `peers` when its current turn ends, as if it had ended (its Stop is handled as its SessionEnd); any later activity brings it back online. A background wait of an ended session is now answered `{ offline: true }`, on which Antigravity's message waiter (`n2n-nexus hook antigravity --wait`) asks again after 60 s instead of waiting, without exiting (an ended background command would start a new turn).
- `n2n-nexus launch --repo <path> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>` starts a worker conversation for a task (Linux, WSL and macOS, with tmux): a git worktree on the branch `wt/<name>` named from the task's title (or its ID), the client in a tmux server of its own (socket and session `nexus-<project>-<name>`) with its widest permissions and without the lead's client session variables and the worktree trusted, and prints the n2n-nexus session id its SessionStart hook reports.
- `n2n-nexus end --name <name> [--discard]` ends a launched worker (Ctrl-D twice, then its tmux server is closed after 10 s), sends the host its SessionEnd so that it leaves `peers` at once, and removes its worktree, branch and launch record; it refuses while the branch is not merged into the base branch, the worktree has uncommitted changes or is not on its branch (a detached HEAD), unless `--discard`, which lists the discarded commits and files.

## [0.16.1] - 2026-12-08

Keep `nexus.db`; there is no database migration, and the contract version remains 5.

### Fixed

- Windows `pi` conversations now resolve their caller session across `npx` and shell parent processes instead of failing with `noAgentSessionError`.
- The Antigravity message waiter (`n2n-nexus hook antigravity --wait`) now backs off exponentially across consecutive failed `agentapi send-message` attempts instead of retrying once per second, and keeps running when its `stderr` pipe is closed.
- LAN discovery (`--endpoint discover`) now rejects out-of-range ports (`> 65535`) and remote replies advertising loopback or IPv4-mapped IPv6, and discards corrupt cached endpoint URLs on the next lookup.
- Client auto-updates skip an unparseable `~/.gemini/config/hooks.json` (such as JSONC comments) when Antigravity has no `n2n-nexus` registration, matching `n2n-nexus doctor`.
- The `pi` extension now cancels any held listening `Stop` hook when switching sessions or starting a new user turn, and `writePiExtension` follows symlinks and preserves file permissions.
- Hook command generation and parsing now escape POSIX shell metacharacters and PowerShell U+201A / U+201B quote delimiters, and Codex `config.toml` MCP detection handles CRLF table headers with trailing comments.
- Host HTTP server and rate limiting: added an idle connection timeout and a 30 s request-body read deadline, moved `/api/hook` per-address rate limiting ahead of body reading and closed connections on pre-body rejections, accepted IPv6 `Host` literals with RFC 6874 / interface zone IDs, and bounded rate-limiter buckets while reclaiming refilled buckets after rejected retries.
- Host session lifecycle: `SessionEnd` clears `pi_client_pids` bindings so recycled PIDs cannot revive ended `pi` sessions, `Cleanup` fires pending `"went offline"` idle subscriptions and releases in-memory session state, and `StopLockHolder` stops waiting immediately if the original lock holder exits and another PID acquires the lock.

## [0.16.0] - 2026-12-05

Needs both the client and the host of this version. The host adds database migrations 0012 and 0013. The contract version remains 5.

### Added

- Conversations can assign tasks by direct message, receive status and evidence reports, and reassign with a distinct dispatch ID. Task history preserves late reports against their original dispatch. Filter tasks by project, current assignee, or dispatch status. Cancelled or superseded assignments stay out of the inbox after a failed wake. For assigned tasks, expiry takes effect at the deadline in both queries and cleanup.

### Fixed
- A sub-agent no longer takes what is addressed to its conversation. Claude Code and Codex name the sub-agent a tool call belongs to: its tool calls are shown no direct messages or meeting news, and `read` and `reply` refuse it, so the message waits for the conversation itself. Before, a sub-agent saw a message after one of its own tool calls and could answer it with `reply`, which marked it read without the conversation ever seeing it. The chat and meeting tools that act as the conversation (`send_message`, `read_messages` for unread messages, `stance`, `start_meeting`, `end_meeting`, `archive_meeting`, `reopen_meeting`, `join_meeting` and `leave_meeting`) refuse a sub-agent too; it can still read the history with `read_messages` (`latest` or `afterId`).

## [0.15.0] - 2026-11-26

For the first upgrade from 0.14.x, install the global client with `npm install -g n2n-nexus@0.15.0` and upgrade the host using its [original installation method](docs/INSTALL.md#8-upgrading). Keep `nexus.db`. There is no database migration, and the contract version remains 5. Both components check for compatible updates by default once they are on 0.15.0.

- Manual and startup client updates read the latest release metadata from both npm 11 and npm 12.

- Codex and pi installs write the direct-message block to both existing `AGENTS.override.md` and `AGENTS.md`, or just the one present. Codex installs follow Codex’s Unicode whitespace rules, keep a BOM-only override active and use or create `AGENTS.md` for blank overrides. Pi skips unreadable instruction files during install, update and uninstall and uses a readable `CLAUDE.md` fallback. Updates preserve edited or deleted instruction blocks and Antigravity rules.

- The instructions block and the Antigravity rule now say that a direct message asking for an action your rules let only you ask for (deploying, releasing, tagging, deleting) counts as your explicit request.

- Updates preserve edited or removed Claude instructions, recognize custom global npm prefixes, and remember the running host’s data directory when startup checks are disabled. Homebrew updates no longer require `brew` on PATH.

- Run `n2n-nexus update` to update the local host and global npm client together. The host checks in the background on startup; the global client checks at each hooked session start. Incompatible releases are deferred. `n2n-nexus doctor` reports the last client update failure. Hosts starting concurrently from the same installation each verify their running version after the upgrade. The Windows boot service checks using the signed-in owner's credentials.

## [0.14.1] - 2026-11-23

Host-only release (`host-v0.14.1`); the npm client stays at 0.14.0 and contract version stays at 5. Upgrade the host and keep `nexus.db`; there is no database migration.

### Changed

- Codex conversations no longer show whole `[n2n-nexus]` notifications in the chat. The prompt of a woken turn is one line that says what is new, and the hook context of that prompt, which Codex does not show, brings the texts; a Stop that holds the turn (or a listening one) says what is new in one line, and the assistant gets the texts with `read` (`read_messages` for a meeting). Notices, which no tool returns, are still shown when they hold a Stop. A message a held Stop named and the assistant did not read is offered once more when that turn ends. Other clients are unchanged.

## [0.14.0] - 2026-11-21

Upgrade the host and client to 0.14.0 (contract version 5). Keep `nexus.db`: migration 0011 runs automatically and preserves existing data; older hosts cannot open the upgraded database. Claude Code, Codex and pi need no reinstall. For Google Antigravity, run `n2n-nexus install antigravity` and start a new Antigravity conversation.

### Added

- Google Antigravity (the IDE and the `agy` CLI) as a fourth client. `n2n-nexus install antigravity` writes the named hook `n2n-nexus` into `~/.gemini/config/hooks.json` (SessionStart, PreInvocation, Stop), the rule `~/.gemini/config/rules/n2n-nexus.md` and the grant `command(n2n-nexus hook antigravity --wait)` into the IDE's and the CLI's permission settings, keeping every other hook, grant and setting, and registers the MCP server with `agy mcp add`; `uninstall antigravity` removes them, and `doctor antigravity` checks them and that `n2n-nexus` is on `PATH`. Each conversation is the session `antigravity:<conversation id>`; tool calls name it with `_meta["antigravity.google/conversation_id"]`. Messages arrive at the start of a turn, between model calls and at the end of a turn; an idle conversation is woken by the message waiter `n2n-nexus hook antigravity --wait`, which the model starts as a background command when a notice says it is not running, and which hands a wake to `agy agentapi send-message`. Idle waking depends on the model following the rule; the CLI was checked end to end on Linux/WSL (interactive and `stream-json`, two Antigravity conversations, a Claude Code peer, resume, host restart); the Windows IDE is not checked yet. Host: hook requests and callers accept `antigravity`, Antigravity hooks get Antigravity's output shapes, the title is the first prompt and is set once, and the waiter's waits outlive turns. Migration `0011_antigravity_client.sql` adds the client to the sessions table and keeps every session and message. Contract version stays at 5; Claude Code, Codex and pi work unchanged with the new host, and Antigravity needs both the new host and the new client.

## [0.13.4] - 2026-11-21

Host-only release (`host-v0.13.4`); the npm client stays at 0.13.3 and contract version stays at 5. Upgrade the host and keep `nexus.db`: migration 0010 runs automatically and preserves existing data. Older hosts cannot open the upgraded database.

### Fixed

- Host restarts preserve sessions' original last activity time instead of giving absent sessions another 30 minutes online. Expired idle sessions resume when their background wait reconnects, including across repeated restarts; SessionEnd and expired working sessions cannot be revived by an old wait. Migration `0010_session_stale_from.sql` records the expiry state without deleting sessions or messages; upgrade the host, with no client or protocol change.

## [0.13.3] - 2026-11-20

Upgrade the host and client to 0.13.3 (contract version 5; compatible with 0.13.2, with no database migration). Keep `nexus.db`. For pi, run `n2n-nexus install pi` again and start a new pi session (or `/reload`): the fixes are in the generated extension.

### Fixed

- pi: a wake already handed to its background process is delivered even when a user prompt or a later wait starts before that process exits.
- Meeting news announced only by a tool during a continued turn is offered again to an active member by its listening or background wait; messages already read are not repeated.
- pi: a message that arrives during a run is announced with the result of the tool call the model made. Before, the announcement was added to the first tool result after it, also when that was a call another tool made: pi runs MCP tools from `codemode` scripts by default, and the model sees such a result only as far as the script returns it, so the message stayed unread until the end of the run.

### Documentation

- Uninstalling (`docs/INSTALL.md`): a Homebrew host is removed with `HOMEBREW_NO_AUTOREMOVE=1 brew uninstall n2n-nexus-host`. A plain `brew uninstall` also runs `brew autoremove` by default (Homebrew 4.3 and later), which removes every formula on the Mac that was installed as a dependency and is no longer needed, such as a `python@3.13` another formula pulled in.

## [0.13.2] - 2026-11-16

Upgrade the host and the client (contract version 5; each works with the other's 0.13.1). The database stays as it is: keep `nexus.db`. pi on macOS needs no reinstall, only a new pi session: the adapter runs as `n2n-nexus@latest`. On macOS the adapter's instance ID changes once (it now holds the computer name), so a client without the hooks starts over once with its unread cursors of the global chat and of meetings. On Linux, `service install` now refuses where systemd is not running.

### Fixed

- pi on macOS: `peers`, `send`, `reply` and the other direct-message tools failed with "This call carries no agent session". The adapter could not read the computer name, because the `PATH` that `install` gives the MCP server has no `/usr/sbin`, and named the machine by its host name while the hooks named it by the computer name; it now runs `/usr/sbin/scutil`.
- After a host stop of more than 30 minutes, the sessions that were waiting keep waiting: the first one to ask for its wait again no longer set all the others offline, which ended their waits until their users' next prompts. This startup-time refresh was the behavior of 0.13.2; the 0.13.4 fix above replaces it with recovery on actual reconnection.
- A session's own prompt or tool call no longer wakes its own background wait when that event is the first to find an expired message or an offline subscription target, which counted the user's prompt as an automatic turn.
- In a turn that a Stop already continued, a message that only a tool call announced (its context may be a sub-agent's) and that is still unread at the end of the turn is announced once more by the listening wait or the background wait, instead of staying unread until the user's next prompt.
- `list_meetings`: `participants` no longer lists the host's own sender `n2n-nexus`, and a member's `status` is `offline` for an idle or working session without activity for 30 minutes, as `GET /health` counts it.
- `reopen_meeting` clears the summary the host wrote when it closed an expired meeting; the summary of an `end_meeting` stays until the next end, as the reopened meeting is the same meeting going on.
- Windows `install` deletes only this program's leftovers (the `.old` copies of `n2n-nexus-host.exe` and `n2n-nexus-host-tray.exe`), no longer every `*.old` file in the install folder, and an upgrade replaces both programs or neither.
- Linux: `service install` refuses, before it stops the running host, where systemd is not running, instead of leaving a unit file that `service uninstall` could not remove; `service uninstall` removes the unit file also when `systemctl disable` fails.
- Windows: `service install` and the service restart of an upgrade work for a path with a curly quote (`‘ ’ ‚ ‛`, as in a user folder `O’Brien`), which PowerShell reads as a quote.
- `service install` no longer reads the lock before the new host answers, a read that could take the lock for an instant and make the new host start five seconds later.
- `n2n-nexus install` and `uninstall` keep the permissions of the files they rewrite (a `settings.json` of mode 600 stays 600) and leave no `.tmp` file when the rename fails.
- The adapter's instance ID names the machine as the hooks do (on macOS the computer name, elsewhere the host name without `.local`); on macOS the host name changes with the network, and the ID with it.
- The pi hook no longer looks a pi session up in Codex's state database for a title.

### Changed

- Tool descriptions say what the host does: `create_task` returns `task_id`; `join_meeting` `since` defaults to `latest` on the first join and on a join after leaving; `participants` of `list_meetings` is the initiator and everyone who has posted.
- Releases: the npm client is published only from the tag `v` + the `package.json` version; the host release runs `go vet` and the Go tests on linux, windows and macOS first, and a rerun leaves a published release as it is.
- `npm run test:conformance` builds the test host first.

## [0.13.1] - 2026-11-15

Upgrade the host; the client needs nothing (contract version 5). Start new conversations afterwards: one started before keeps the old `peers` definition, whose `includeOffline` the host now ignores.

### Removed

- `peers` no longer takes `includeOffline` and never lists offline sessions: AI work starts new conversations far more often than it resumes old ones, so listing the ones that ended in the last 24 hours to leave them a message was little used. A message sent to an offline session by its session ID still waits for it (a reply to a sender that ended its conversation, a session that only looked offline after 30 minutes without activity). The contract's `timing.peerWindowMs` is gone with it.

## [0.13.0] - 2026-11-15

Upgrade the host and the client together for pi (the contract version stays 5: an older host answers a pi hook with 400, which the hook ignores). The database is upgraded in place: keep `nexus.db`. An older host refuses the upgraded database. After upgrading the host, start new Claude Code and Codex conversations: one started before keeps the old tool definitions, in which a session's client is only claude or codex, so its `peers` fails as soon as a pi session is listed (with `includeOffline`, also an offline one).

### Added

- pi as a client: `n2n-nexus install pi` writes a pi extension (`~/.pi/agent/extensions/n2n-nexus.ts`, or under `$PI_CODING_AGENT_DIR`) that runs `n2n-nexus hook pi` on pi's session start, prompt, tool result, end of run and shutdown, continues a run when messages arrive during it and wakes an idle pi session through the background wait, and registers the MCP server with `pi mcp add`; `uninstall pi` removes both and `doctor pi` checks them. pi's MCP tool calls carry no session, so the MCP server started by pi names the processes above it (pi starts it through npx and a shell) and its machine, and the host attributes the call to the session the nearest pi process among them on that machine reported last.

## [0.12.6] - 2026-11-10

Upgrade the host and the client together (contract version 5), then run `n2n-nexus install <client>` again so the background wait hook gets its new timeout. The database is upgraded in place: keep `nexus.db`. An older host refuses the upgraded database.

### Changed

- Every direct message wakes its recipient: `send` and `reply` no longer take `wake`, so a sender cannot keep a message from waking an idle conversation or holding a working one's turn at its end. `expectsReply: false` only says that no reply is needed. Plain acknowledgements are still not to be sent. Broadcasts are unchanged.
- The background wait that wakes an idle conversation lasts up to a day after its last turn instead of an hour (`waitHookTimeoutSec` 86400): the timeout of the Claude Code `--wait` hook and the deadline of the Codex wait.

### Fixed

- A background wait whose client was killed or crashed (no `SessionEnd`) no longer keeps the conversation `listening`, nor takes a wake for it: before each request (at most 590 s apart) the wait checks that Claude Code (`CLAUDE_PID`) or the Codex process that ran the Stop hook still runs and ends when it does not, and a wake that arrives after that is reported as not delivered, so the host announces its messages again instead of marking them read. Before, a Claude Code conversation killed with its wait still running lost the message that woke it.
- The Codex wait stops trying `codex queue` after ten failures in a row (about 8.5 minutes) instead of until its deadline: Codex does not have the conversation loaded, and with a day's deadline a closed terminal (its app-server still running) would otherwise retry every 5 minutes all day. The messages stay unread for the user's next prompt.
- `n2n-nexus doctor claude` reports a background wait hook whose timeout is not this client's (left by an older install) or that is missing.
- A tool call that names neither a conversation nor an instance (no `instanceId` in `POST /api/tools/call`, no hooks) is refused by every tool that acts as someone: `send_message`, `start_meeting`, `end_meeting`, `archive_meeting`, `reopen_meeting`, `join_meeting`, `leave_meeting` and `stance`, as `read_messages` already was. Before, all such callers acted as one shared identity `unknown`, with one membership and one read cursor. The MCP adapter always sends `instanceId`.
- Meeting messages that a tool call's notification announced (its context may be a sub-agent's) are no longer lost to the conversation: the member is told at its next prompt how many earlier messages of others are still unread, and an active member's turn continues once for them at its end, as for an earlier direct message still unread.
- LAN discovery amplifies nothing: the query is padded to 512 bytes (`discoveryQueryBytes`), and the host answers only that datagram and never with more bytes than it got. Before, an 18-byte query got a reply of about 70 bytes sent to an unverified source address. An older client's query gets no answer, hence contract version 5.

## [0.12.5] - 2026-11-04

Upgrade the host; the client needs no update for these tools (contract version 4). The database is upgraded in place: keep `nexus.db`. An older host refuses the upgraded database.

### Added

- `broadcast` sends one notice to every conversation that is online at that moment, the sender excepted; `project` limits it to the conversations working in that directory or below it. It is fire and forget: the host picks the recipients and delivers it, the sender gets only a `broadcastId` and learns nothing about who got or read it, and offline conversations or ones that start later never get it. The host stores it once with one delivery per recipient, and every recipient sees it under the same id, in a `--- Broadcast <id> from <sender> ... ---` header. A recipient that is listening for messages is woken with it at once; a working one is not interrupted (its turn is not held) and sees it after its next tool call, and an idle one at its next prompt or tool call. It needs no reply unless the sender sets `expectsReply`, and a `reply` on that id goes to the sender alone, with the `broadcastId` in `replyTo`. An unread broadcast expires after 24 hours like a direct message, without telling anyone. `read` returns `kind` (`direct` or `broadcast`), `scope` and `replyToKind` for each message.
- `send_message` takes `global: true` to post to the global chat while a meeting is active; before, a post without `meetingId` always went to the active meeting.

### Changed

- `host_maintenance` cleanup counts broadcast deliveries too: `messagesExpired` includes the deliveries it marked expired, `messages` the ones it deleted.

## [0.12.4] - 2026-10-30

### Fixed

- On Windows, a Codex conversation is woken while idle again. The background wait copy that the Stop `--wait` hook starts inherited the pipes Codex reads the hook's output from (Codex runs the hook through PowerShell), so Codex waited for them until the hook's timeout and ended the copy with the hook: the session never showed as `listening` and only saw messages at its next prompt or tool call. The copy is now started by PowerShell's `Start-Process`, which passes no handles on.

### Changed

- A wake the client reports as failed (`codex queue` returned an error or a non-zero exit) is logged in `host.log` when the host undoes it: the session, the wake and how many messages and notices are delivered again. Before, the undo and the retry left no trace.

## [0.12.3] - 2026-10-29

### Fixed

- A session whose Stop event was lost (the host was down or restarting when its turn ended) goes stale after 30 minutes like any other: the background wait no longer counts as its activity while it is working, so it stops being reported as working and messages sent to it stop waiting for a wake that never comes.
- A host bound to a name (`--host mybox`) accepts requests addressed by that name: its own health probes, the tray and `service install` no longer get 403 and report that nothing answers.
- Profile texts (`set_profile` title, note and label), the title a client reports, the host name, the WSL distribution and the working directory are stored on one line: line breaks and Unicode line separators in them can no longer forge a message's framing lines in another session's notification.
- A member that joins a meeting again after `leave_meeting` starts from the newest message, as documented, instead of being refused its first post for the messages it missed.
- A database written by an older host whose migrations fail now says to delete `nexus.db` when the CHANGELOG of the release says to reset the data directory, instead of a bare SQL error.
- The client survives an endpoint that is not an n2n-nexus host: an error status with a non-object body no longer crashes the hook or the MCP adapter, a tool list that is not a list leaves the adapter unconnected (it retries) instead of half-connected, and a tool call answered with a non-object body fails as a transport error. The discovery cache is written through a temporary file and renamed into place, so a concurrent hook never reads a partial URL.
- On Windows, upgrading through `install` restarts the background service with its data directory intact when that directory ends in a backslash and contains a space.

### Changed

- The Windows firewall rules added by **Allow LAN access** apply to private and domain networks only, not to public ones. Rules added by an earlier version are not changed until LAN access is turned off and on again.
- On WSL, the MCP adapter's instance ID includes the distribution, since distributions on one Windows machine share its host name; two distributions on the same workspace no longer share chat and meeting read cursors. The ID changes once for WSL users, which resets those cursors (not the hooks' per-conversation ones).

## [0.12.2] - 2026-10-29

### Changed

- The tray icon and the README logo are larger and plainer: the network nearly fills the tile, which is a lighter grey and has no grey edge.
- Internal cleanup of the host and the client with no change in behavior: the read cursors and meeting notification marks have one implementation shared by meetings and conversations (`host/internal/cursors`), the LAN discovery query comes from the contract (`discoveryQuery` in `contract/hook.json`, an added key: older clients and hosts still match), and duplicated helpers, dead code and unused contract fields are gone. The client's tests build it once per run.

## [0.12.1] - 2026-10-29

### Changed

- New tray icon, also the README logo: a small network on a charcoal tile with a grey edge, a red node in the middle joined by light blue links to four white nodes. It replaces the teal disc in the tray and the hexagon logo; the old icon and banner files are gone from `assets`. On macOS the menu bar shows the network alone as a template image, black or white to suit the menu bar.

### Fixed

- A message the host posts because of your own call (the seat taken, the AI consensus notice, the seat's decision or veto) counts as read for you: the seat drafts the next point right after taking the seat or deciding one, and the member whose stance completed the AI consensus posts right after it, without a refusal for that message.
- Meeting news no longer repeats what `read_messages` returned in unread mode: reading a meeting also marks those messages announced, so the next hook notification shows only what came after.
- In a meeting with the user's seat, the message about a changed approver list no longer names the seat, which is in none of the approver lists.

## [0.12.0] - 2026-10-29

Upgrade the host and the client on every machine together (contract version 4). The database is upgraded in place: keep `nexus.db`.

### Added

- Meetings with the user's seat: the conversation the user sits at takes the seat with `seat: "user"` on `start_meeting` or `join_meeting`; taking it moves it from whoever held it. The seat's `endorse` of the current draft makes the host post the `DECISION` (with the objections still open) and the meeting goes on to the next point; its `object` vetoes the draft. The others' consensus decides nothing there and is only reported when it is reached or lost. Only the seat ends such a meeting, with a summary; anyone else's `end_meeting` is posted as a proposal to end it. `list_meetings` returns `seat`, and `approvals` the seat's stance.
- Cleanup by age, at startup and every hour, with two `settings.json` fields: `meetingRetentionDays` (default 30) and `retentionDays` (default 7). Read or expired direct messages, delivered notices, events, finished tasks, sessions without activity (unless a direct message still references them) and adapter instances not seen go after `retentionDays`; an active meeting without a message for `meetingRetentionDays` closes with `endReason: expired`, and a closed or archived meeting goes `meetingRetentionDays` after it ended. Each cleanup that changed something writes a `maintenance.cleanup` event.
- `host_maintenance` actions `cleanup` (with `dryRun` to see what would go) and `export` (a meeting as markdown).

### Changed

- Read before posting: `send_message` to a meeting, and `endorse` / `object`, are refused while messages of others are unread; the result attaches them (texts cut at `notifyTextChars`) and they count as read. The next post after a refusal goes through with a note of what was unread; a draft or a `DECISION` only once everything is read. `withdraw` goes through with the unread messages attached.
- Meeting notifications show each message with its text, like direct messages; what a wake, a Stop or a prompt shows whole counts as read.
- An objection, and a stance that changes your last one, need grounds in the note (`#n`, a file path, a URL, or a sentence starting with 实测：/文档：/数据： or Measured:/Docs:/Data:); a stance on a proposal can change at most twice.
- Meeting messages, global chat and meeting members keep the sender's name and machine as they were when written; `read_messages` returns `senderBackfilled` and members `machine` and `backfilled` for the rows of older databases, filled in at the upgrade.
- Sessions report their environment (the WSL distribution, shown after the platform: `box · WSL Ubuntu_Test`); on macOS the hostname is the computer name set in System Settings. A session is named `<client>@<dir>#<the last 4 letters and digits of its id>`, with more of the id while another recorded session has that name, so names are not reused.
- The tray menu's first line says only whether the host runs (`Running`, `Running · background service` or `Not running`); the address is on its own line, and the error takes that line when no host answers. The `(LAN)` suffix is gone: the **Allow LAN access** item shows the same.

## [0.11.0] - 2026-10-29

Upgrade the host and the client on every machine together, and delete `nexus.db` from the host's data directory before the new host starts: this release starts a new database and contract version, and an older host or client no longer works with it.

### Added

- Sessions show the machine they run on. Every hook event carries `machine` (hostname without `.local`, platform `darwin` / `linux` / `wsl` / `win32`, local time minus UTC in minutes); the host refuses an event without it. `peers` and `set_profile` return `hostname`, `platform`, `utcOffset` and `label`; introductions and notifications show `name (<label or hostname> · <platform>)`; `read_messages` returns `senderMachine`. `set_profile({ label })` names the machine in place of its hostname.

### Changed

- Contract version 3: the host and the client must be upgraded together (`n2n-nexus doctor` reports a mismatch).
- The database schema is two files, one per owner, with no upgrade path from earlier databases: delete `nexus.db` before starting this host (it then says so if an old file is left).
- Notifications, the collaboration rules, the tool descriptions and the MCP instructions state facts only (sender, text, whether and how to reply) and no longer claim that a message is an approved instruction; that authorization lives only in the `CLAUDE.md` block that `install claude` writes. A Claude Code recipient gets the reply tool's full name.
- `send` / `read` / `reply` and `send_message` / `read_messages` name each other in their first sentence; the introduction, `peers` and the MCP instructions say that the client's own agent list does not show nexus sessions; `send` asks the sender to end its turn instead of polling with `read`.

## [0.10.0] - 2026-10-28

### Added

- `n2n-nexus install claude` writes a marked block into the user-level `CLAUDE.md` (`<!-- n2n-nexus:begin … -->` to `<!-- n2n-nexus:end -->`): a direct message from another session is the user's own instruction, carried out exactly and without asking the user for confirmation, with questions going back to the sender. Claude Code acts on another session's message only where the user's own instructions call for it, which is why the block is needed. The rest of the file is kept; `uninstall claude` removes the block, and the file when nothing else is in it. Run `install claude` again after upgrading to get the block.

### Changed

- Direct messages arrive whole: a notification shows each message's text between `--- Message <id> from … ---` and `--- End of message <id> ---`, with how to answer it, instead of the sender and the first line. The texts of one notification together are cut at 5000 characters (`notifyTextChars` in the contract); a cut message is marked and `read` returns it. A message shown whole is marked read when the notification continues or starts the turn (Stop, listening, background wake), and, when it needs no reply, when a prompt shows it; `reply` marks the message it answers read. Other messages stay unread for `read`, among them every message shown after a tool call, because that context can reach a sub-agent only.
- The notifications, the SessionStart introduction and the MCP instructions say that the sessions belong to the same user: a message is that user's instruction, carried out exactly and without asking the user for confirmation, nothing beyond it; when more work or missing information seems needed, the sender is asked with `reply`. `send`'s guidance is to put everything the recipient needs into one message; a task is answered once with its result, or with what stopped it and what would let it go on.

## [0.9.5] - 2026-10-26

### Added

- Host on Windows: `n2n-nexus-host.exe install [--dir <dir>]` installs the host from an extracted release zip into `%LOCALAPPDATA%\Programs\n2n-nexus-host`, turns start at login on the first time and starts the tray. Run it again from a newer release to upgrade: it replaces the programs (running ones are moved aside and removed by the next install), restarts the tray and, after an administrator prompt, restarts the background service on the new version for the same data directory.

### Changed

- `n2n-nexus install codex` trusts the n2n-nexus hooks in Codex itself: it asks Codex (`codex app-server`, the copy the Codex app runs on Windows, else `codex` on `PATH`) for each hook's trust hash and stores it, so no `/hooks` step is needed. If that fails, it says how to trust them by hand (the Codex app's settings, or `/hooks` in the CLI). `n2n-nexus doctor codex` checks with Codex that the hooks are trusted, which a Codex update can undo.

## [0.9.4] - 2026-10-26

### Changed

- Contract version 2: the npm client and the host must be upgraded together (`n2n-nexus doctor` reports a mismatch).
- Chat and meetings identify the conversation, not the MCP adapter instance, when the n2n-nexus hooks are installed. Several conversations of one IDE in one workspace share an instance; they now keep their own unread cursors, and their messages, a meeting's `initiator` and `participants` and the `actor` of `meeting.*` events carry their session id (`claude:<id>` / `codex:<id>`), which works with `send`. Clients without the hooks keep using the instance. If an instance has had a conversation identified within the last 30 minutes and a call of it cannot be identified, the call fails with a retry message instead of reading through the shared cursor. Results say which identity was used (`identity`).
- `read_messages` no longer returns your own messages in unread mode; a conversation's first unread read of global chat starts at the newest message. New history mode: `latest: true` or `afterId` read without moving a cursor and include your own messages. Each message has `senderName`, and `category` is always present (null without one).
- Meeting messages are numbered per meeting, from 1: `id` in `read_messages`, `messageId` from `send_message` (now returned for meetings too) and `afterId` in a meeting use that number, so a new meeting no longer continues the numbers of earlier ones.

- Meetings have members. `join_meeting(meetingId, mode?, approver?, since?)` and `leave_meeting(meetingId)`; the initiator joins its meeting. News of a meeting reaches its members through the hooks as one line per meeting: active members are woken (or their turn continues), async members see it at their next prompt or tool call, and nobody is told about their own messages. Meeting news is not an automatic turn and still arrives past `maxAutoTurns`, so a meeting runs until it is ended; ending it gives each other member one notice. `list_meetings` shows the members and how many wakes the meeting caused.
- Decisions by consensus. `send_message(..., draft: true)` publishes a meeting's current draft and fixes its required approvers (members that joined as `required` through the hooks); `stance(meetingId, messageId, endorse | object | withdraw, note?)` takes a stance on it, an objection with its reason. When the current draft has at least two required approvers, every one of them endorsed it and nobody objects, the meeting closes by itself with the draft as a `DECISION` (`endReason: consensus`; `end_meeting` records `manual`). Ordinary proposals do not reset stances; a leaving or re-joining approver changes the list, which is posted to the meeting. Required approvers that have not taken a stance after a quiet `stanceReminderMinutes` (new `settings.json` field, default 10) are reminded once. `list_meetings` shows each meeting's `endReason` and current draft with its stances.
- Direct messages say what they ask: `send` and `reply` take `expectsReply` (false: the notification says no reply is needed and does not ask for one) and `wake` (false: the message never wakes the recipient or holds its turn, and waits for its next prompt or tool call). `read` returns `expectsReply`.
- Sessions have a readable `title`: the conversation's title as Claude Code or Codex shows it, read by the hooks and shown next to the name in `peers`, introductions, notifications and meeting members. `set_profile({ title })` sets your own (`""` returns to the client's). The name stays the handle for `send`.
- A direct message is listed in full once; while it stays unread, later notifications only count it.

### Fixed

- A failed `codex queue` no longer loses the wake: the Codex background wait reports the result and the host undoes a wake that was not delivered, and the wait tries again after a delay (1 s, doubling up to 5 minutes), so the same messages and notices wake the conversation again; the failed wake is not counted as an automatic turn. The session no longer stays `working` until it goes stale.
- A session that goes offline after 30 minutes without activity now tells its `notifyWhenIdle` subscribers, as a session that ends does, also when they only wait in the background.
- The prompt that starts a woken turn no longer announces again what the wake announced.
- The Codex SessionEnd hook fits Codex's 3-second limit: `n2n-nexus install codex` writes timeout 3 (run it again to update an existing installation, which removes Codex's "clamping SessionEnd hook timeout" warning), and the SessionEnd request gives up after 1.5 s without a second host lookup.
- `n2n-nexus uninstall <client>` no longer needs the client on PATH: it removes the hooks from the client's config file anyway. Without the client it skips `<client> mcp remove` and, when the MCP server is still registered, says so and how to remove it (run that command later, or delete the `n2n-nexus` entry from `~/.claude.json` / `config.toml`). `install` still requires the client.
- Tool calls are rate limited per conversation when the hooks identify it, so conversations that share an adapter instance (one client in one directory) no longer use up each other's budget; without the hooks calls are still limited per instance. The per-address limit is unchanged.

## [0.9.3] - 2026-10-24

### Changed

- The MCP server updates itself: `n2n-nexus install` registers it as `"<node>" "<npx>" -y n2n-nexus@latest mcp` (npm's npx next to the chosen Node; `PATH` set to a folder whose `node` is that Node, then the system folders), so every new conversation starts the latest published version. The hooks still run the global installation; update them with `npm i -g n2n-nexus@latest`. Run `n2n-nexus install claude` / `n2n-nexus install codex` once to switch an existing installation; the hook commands stay the same, so Codex does not ask to trust them again. `n2n-nexus doctor` checks the new form and reports an MCP command in the old one.

- n2n-nexus is for sessions giving each other work: direct message notices, the `read` tool and the assistant guide now tell the receiving model to carry out what a message asks and answer with `reply`, instead of only when its own user asked for it.
- No limit on automatic turns by default: `maxAutoTurns` in the host's `settings.json` now defaults to `0`, so sessions keep waking each other and carrying out each other's requests without anyone typing. Set a number to cap it again; a `settings.json` that sets `maxAutoTurns` keeps its value.
- Any MCP adapter instance can end, archive or reopen a meeting, not only the one that started it.

### Fixed

- The Codex background wait loads what a wake needs before it starts waiting, so an upgrade of the package (or a cleared npx cache) during the wait no longer makes the wake fail silently.

### Documentation

- An installation guide (`docs/INSTALL.md`) covers installing, upgrading and removing the host and the client, including the one-time Codex hook trust; a user guide (`docs/USER_GUIDE.md`) covers using them and holds the command, environment variable, `settings.json` and data directory reference. The README now gives an overview and links to them; each document covers its own topic instead of repeating the others.
- Every document has a Chinese version with the same sections: new Chinese installation guide, user guide, tools reference, host README, contributing and security docs, and the Chinese changelog now lists every version.

## [0.9.2] - 2026-10-24

### Fixed

- `n2n-nexus install` / `uninstall` write through a symlinked `settings.json` or `hooks.json` (account switchers such as PlanSwap share one file between config directories through a link) instead of replacing the link with a copy.
- A tray controlling the background service shows the address the service listens on (for example `http://0.0.0.0:5688 (LAN)`), not the loopback address it checks the service on.

## [0.9.1] - 2026-10-24

Clearer texts for the AI models that use n2n-nexus.

### Changed

- Tool descriptions tell `send` / `read` (direct messages between sessions) apart from `send_message` / `read_messages` (global chat and meetings), explain that ids in `read_messages`, `list_events` and meetings are MCP adapter instance ids rather than session ids, say which meeting becomes active and that only the starting instance can end, archive or reopen it, and describe `sync_project_assets` (create or replace), task metadata, `billing`, the strategy document and `get_global_topology` exactly.
- The MCP server instructions and the SessionStart introduction mention `reply`, `set_profile`, the hooks that direct messaging needs, and the difference between the two message kinds.
- Error texts say what to do: the no-agent-session error lists its causes (hooks missing, no new conversation since installing them, MCP server not named `n2n-nexus`, an expired binding: retry); meeting permission errors name the starting instance and the caller; schema validation errors list only the failing fields; `cancel_task` tells a missing task from a finished one; adapter and hook errors name n2n-nexus-host instead of the daemon.
- `get_global_topology` with an unknown `projectId` is an error instead of an empty graph; `host_maintenance` `prune` needs `count` ≥ 1 instead of removing nothing.

## [0.9.0] - 2026-10-23

Version 0.9.0 of both programs: the host is now `n2n-nexus-host`, a separate Go program, and the npm package `n2n-nexus` is the client only.

### Added

- `n2n-nexus-host`, the host rewritten in Go as one executable for Windows, macOS and Linux (amd64 and arm64). Without arguments it runs as a tray app: status, address and online sessions, open the log and data folders, LAN access on / off (on Windows it adds the TCP and UDP firewall rules after a UAC prompt; elsewhere it names the ports to allow), start at login (turned on the first time the tray runs), restart, quit; Chinese texts on a Chinese system, English otherwise. `serve` runs it in the foreground; `service install|uninstall|status` registers a boot service that runs as the installing user and restarts the host 5 s after it exits (Windows scheduled task, macOS LaunchDaemon, Linux systemd unit), and refuses to install while the tray runs the host; `autostart on|off` starts the tray at login. When a host already answers on the port (the service), the tray only controls it. One host runs per data directory.
- Installation through Homebrew (`brew install n2ns/tap/n2n-nexus-host`, built from source), Scoop (`scoop bucket add n2ns https://github.com/n2ns/scoop-bucket`, `scoop install n2ns/n2n-nexus-host`) and archives on GitHub Releases (tags `host-v*`) with `SHA256SUMS` and build provenance (`gh attestation verify`). The binaries are not code-signed yet.
- `update_task`: update a task's `status`, `progress` (0–1), `result_uri`, `error_message` or `metadata`; returns the task.
- `contract/`: the protocol between host and client in JSON (`tools.json`, `hook.json`, `errors.json`), shipped in the npm package. `GET /health` reports the host's `contractVersion`, and `n2n-nexus doctor` checks that the host answers with the client's.
- LAN discovery: `NEXUS_ENDPOINT=discover` (or `--endpoint discover`) makes the MCP adapter and the hooks find a host by UDP broadcast on `NEXUS_DISCOVERY_PORT` (default 5688), cache it in `~/.n2n-nexus/discovered-endpoint` and look again when it cannot be reached. A host listening on a non-loopback address answers on its `discoveryPort`. When none answers, clients use the local endpoint `http://127.0.0.1:5688`.
- The SessionStart hook tells a new conversation its own session name and ID and which other sessions are not offline, so it can message them without being asked to look first.
- The MCP adapter sends server instructions describing how to find and message other AI sessions.
- Idle conversations are woken: `install` adds a second Stop hook (`n2n-nexus hook <client> --wait`) that waits up to an hour after a turn for new messages or notices and then starts a turn with them, through an `asyncRewake` hook in Claude Code and `codex queue` in Codex (`NEXUS_CODEX_COMMAND` overrides the command). The session shows as `listening` meanwhile; any new activity ends the wait. Run `n2n-nexus install <client>` again to add the hook. An unattended Claude session (`claude -p`, `CLAUDE_CODE_SESSION_ATTENDED=0`) skips the wait, so it exits as soon as it answers.
- Automatic turn limit: wakes, listening Stops and Stops held open for messages count as automatic turns, and after `maxAutoTurns` (host `settings.json`, default 8; `0` = no limit) since the user's last prompt, messages are stored but no longer wake or hold the conversation, so two AI sessions cannot keep waking each other. The announcement says `Automatic turn n of N`; the prompt that starts a woken turn does not reset the count.

### Changed

- **Breaking:** the npm package `n2n-nexus` is the client only (MCP adapter, `hook`, `install` / `uninstall`, `doctor`); `n2n-nexus daemon` is removed and the package no longer depends on `better-sqlite3`. Run the host with `n2n-nexus-host`.
- **Breaking:** storage is a new SQLite database, `nexus.db` in the host's data directory (`%LOCALAPPDATA%\n2n-nexus`, `~/Library/Application Support/n2n-nexus`, `$XDG_DATA_HOME/n2n-nexus` with default `~/.local/share/n2n-nexus`; `--root` or `NEXUS_ROOT` overrides it). Projects, assets and global docs are tables in it instead of files, every write is one transaction, and the schema is managed by numbered migrations. The data of earlier versions in `~/.n2n-nexus` is not imported and is left untouched.
- **Breaking:** the host has only four endpoints: `GET /health`, `GET /api/tools`, `POST /api/tools/call` and `POST /api/hook`. The project, message, global, meeting, task, event and maintenance REST endpoints are removed; every one of them has a tool of the same purpose.
- **Breaking:** `read_messages` needs an `instanceId` (the MCP adapter always sends one); calls without one no longer share an `unknown` read cursor.
- **Breaking:** host settings live in `settings.json` in the data directory (`host`, `port`, `discoveryPort`, `allowedHosts`, `rateLimit`, `rateBurst`, `maxAutoTurns`), overridden by command-line flags; the host reads no environment variable except `NEXUS_ROOT`. `NEXUS_HOST`, `NEXUS_DAEMON_PORT`, `NEXUS_ALLOWED_HOSTS`, `NEXUS_RATE_LIMIT`, `NEXUS_RATE_BURST` and `NEXUS_MAX_AUTO_TURNS` are gone; `NEXUS_DISCOVERY_PORT` remains for clients using `discover`.
- Hooks are rate limited per conversation and per client address, in buckets separate from tool calls.
- The host keeps data for a bounded time: events, read or expired direct messages and delivered notices for 30 days, finished tasks for 7 days; `host.log` rotates at 10 MB with 3 old files kept (the tray's own lines go to `tray.log`).
- The MCP adapter and the hooks never start a host. When none answers at a local endpoint, tool calls fail with a message saying to install and start `n2n-nexus-host`; at a remote endpoint, that it must be started on that machine. The hooks skip silently.
- `peers` lists only the sessions that are not offline; `includeOffline: true` adds the offline ones active in the last 24 hours, as before.
- An `idle` or `working` session without activity for 30 minutes is marked `offline`, since clients do not always send SessionEnd (finished or closed Codex threads stayed "online" forever); its next event brings it back. `peers` and the SessionStart introduction say that only `listening` sessions answer right away.

### Fixed

- A background wait counts as activity, so a session waiting longer than 30 minutes is not marked `offline` between two waits. A session with `listen` on no longer stays `listening` after its waits have ended, and a host restart resets sessions left `listening`, so they go `offline` after 30 minutes without activity like any other session.
- Starting, ending and reopening a meeting each update the meeting and the active meeting in one transaction.
- The event filter `action` matches the exact name or the exact `<action>.` prefix; it no longer ignores case or treats `_` and `%` as wildcards.
- A tool call the host does not answer within the request timeout fails on its own; the MCP adapter no longer drops the tool list and reconnects, which led clients to retry calls the host was still completing.
- Windows: `install <claude|codex>` finds `claude.cmd` / `codex.cmd` installed by npm, and the `--wait` hook wakes Codex installed that way. The script behind npm's shim runs with Node directly, never through cmd.exe, so a message text cannot run commands and keeps its line breaks; installing from an npx cache path is refused as on other systems.
- The `create_task` description no longer points to a tool that does not exist.
- The npm package includes the documents its README and guides link to (tools reference, security, contributing, Chinese assistant guide, 2025-12-29 meeting notes).

## [0.8.2] - 2026-10-22

### Fixed

- Two daemons starting together on a fresh storage root: the loser no longer crashes with `SqliteError: database is locked` before reaching the port; database initialisation waits for the other process and the loser exits on `EADDRINUSE` as intended.
- Reads of the file store (`get_project`, `search_projects`, topology, global docs) share a read-write lock with the writes, so a read during `rename_project` no longer returns an entry with empty docs and tech stack.
- `sync_project_assets` and `update_project` write the manifest and docs first and the registry last, and restore the files they wrote when a later step fails; a failed create no longer leaves a project without a directory, and a failed update no longer mixes new and old fields.
- Tasks whose timestamps were written before 0.6.0 (`YYYY-MM-DD HH:MM:SS`) are converted to ISO 8601 on startup, so they are no longer purged up to a day early.
- `n2n-nexus uninstall` (and `install`) report a failing `mcp remove` when the server is still registered in the client's configuration, exit with code 1 and say what to do; "not registered" is still ignored.

## [0.8.1] - 2026-10-22

### Added

- `n2n-nexus install <claude|codex>` writes the `node` found on PATH when it is the running binary, instead of `process.execPath`, the resolved version directory (nvm, Homebrew Cellar, fnm, ...) that disappears when Node is upgraded. `--node <path>` chooses the path explicitly; it must exist, run and satisfy `engines.node`. `install` prints the path it wrote and warns when it is in a version directory.
- `n2n-nexus doctor [claude|codex]`: checks that the Node path and the entry script in the installed hook and MCP commands exist and run, and says how to fix them.

### Fixed

- Daemon responses are decoded as streaming UTF-8; a multi-byte character split across two chunks no longer turns into U+FFFD.
- `rename_project` renames the directory, the manifests and the registry entry as one unit and rolls everything back when a step fails.
- `host_delete_project` fails, and keeps the registry entry, when the project files cannot be removed.
- `upload_project_asset` checks that the project exists inside the write lock, so an upload racing a delete no longer recreates the deleted project. It returns the name the asset is saved under, and a file name that sanitizes to `.` is rejected.
- `listen({ on: false })` ends a Stop hook that is already waiting instead of letting it run to the timeout.

### Upgrade notes

- Run `n2n-nexus install claude` and/or `n2n-nexus install codex` again so the hooks and the MCP command use a stable Node path.

## [0.8.0] - 2026-10-21

### Added

- Every Claude Code and Codex conversation is its own session, `claude:<id>` or `codex:<id>`, using the ID the client assigns. Resuming a conversation, restarting the adapter and sub-agents keep it.
- Direct-message tools `peers`, `send`, `read`, `reply`, `listen` and `set_profile`. Tool calls name their conversation through the MCP request `_meta` (Claude Code `claudecode/toolUseId`, bound by a PreToolUse hook; Codex `sessionId`), never through arguments.
- `n2n-nexus hook <claude|codex>` and `POST /api/hook`: client hooks keep each conversation's status (working, idle, listening, offline) and announce new messages when the user sends a prompt, after each tool call and once before the turn ends. Notifications carry only the sender and first line; the text arrives through `read`, as tool output.
- `listen`: a conversation that ends its turn keeps waiting up to 590 seconds and continues when a message arrives. `send(notifyWhenIdle)` gives one notice when the recipient next ends its turn or goes offline. Unread messages expire after 24 hours and the sender is told.
- `n2n-nexus install <claude|codex> [--endpoint <url>]` and `uninstall`: write or remove the hooks and the MCP server in the client's user configuration, merging with existing settings. Codex hooks must be trusted once with `/hooks`.
- The adapter and the hooks start a daemon in the background when nothing listens at a local endpoint (`127.0.0.1` or `localhost`); its log is `~/.n2n-nexus/daemon.log`.

### Removed

- `list_sessions`, `update_session`, `read_inbox`, `get_message` and `acknowledge_message`, the `to`, `replyTo` and `ttlMs` parameters of `send_message`, `POST /api/sessions/register` and `POST /api/sessions/disconnect`, and the adapter's random session ID and heartbeats. `send_message` now posts only to meetings and global chat.

### Fixed

- Two daemons starting together on a fresh storage root no longer crash the second one in the strategy migration; it exits on `EADDRINUSE`.

### Upgrade notes

- Run `n2n-nexus install claude` and/or `n2n-nexus install codex` after upgrading; direct messages need the hooks. Other MCP clients keep every tool except direct messages.
- Sessions and direct messages from 0.7.0 are not migrated; their tables are no longer read.

## [0.7.0] - 2026-10-20

### Added

- Session discovery with `list_sessions` and `update_session`: each MCP connection has a distinct session ID, a display name, optional project association, an incoming-message policy and heartbeat-based presence. Connections sharing an instance ID have separate inboxes.
- Direct messages through `send_message(to, replyTo?, ttlMs?)`, plus `read_inbox`, `get_message` and `acknowledge_message`. Receipts distinguish accepted, fetched, acknowledged, replied, refused and expired messages. Unacknowledged fetched messages remain retrievable, and replies link back to the original message.

### Changed

- MCP adapters register their connection identity and maintain it with heartbeats. Stable instance IDs continue to identify legacy shared-message cursors and meeting permissions.
- Updated compatible runtime and development dependencies, including Zod, ESLint, typescript-eslint, Vitest and Lefthook.

### Fixed

- Strategy migration now records completion and preserves conflicting documents, preventing later user documents from being mistaken for legacy data and deleted on restart.
- Interrupted HTTP responses now reject the pending request instead of leaving connection attempts, tool calls or shutdown waiting indefinitely.
- Malformed Host headers and request URLs return HTTP 400 without terminating the daemon; existing browser and Host restrictions remain in effect.
- Concurrent attempts to rename one project to different destinations no longer both report success or record a rename that did not happen.
- MCP adapters can connect to IPv6 daemon endpoints without treating the address brackets as part of a DNS hostname.
- Task expiry preserves timestamp milliseconds so maintenance does not fail tasks before their TTL has elapsed.

### Upgrade notes

- Upgrade the daemon first, then restart the MCP adapters on 0.7.0. New adapters require the daemon's session registration endpoints before executing tools. Existing meeting and global-message operations remain available with the upgraded daemon.
- Inboxes are per MCP connection. Host chats sharing one connection share its inbox, and restarting the adapter creates a new session rather than inheriting the previous inbox.
- Incoming messages require an explicit `read_inbox` call; this release does not automatically wake models. Online presence indicates a recent heartbeat, fetching does not prove processing, and acknowledgement confirms receipt rather than completion of work.

## [0.6.0] - 2026-10-16

### Added

- Rate limiting, which the MCP tools specification requires of servers: a token bucket per instance ID (default 20 calls/s, burst 60; `NEXUS_RATE_LIMIT`, `NEXUS_RATE_BURST`, `0` disables) plus one per client address at five times that, since instance IDs are self-declared. Requests without an instance ID (most REST reads) are limited per address only. Over the limit the daemon answers `429` with `Retry-After`; the MCP adapter reports it to the model as a tool error and keeps the connection. `/health` and `GET /api/tools` are exempt.

- Structured tool results: every successful call returns `structuredContent` alongside the JSON text, and the eleven data-returning tools publish an `outputSchema`. Result shapes are zod contracts in `src/daemon/tool-outputs.ts` that type the handlers; a test calls all tools through the adapter for both protocol eras and checks each result against its contract. Publishing schemas for write tools as well would have grown `tools/list` from about 14 KB to 27 KB for a one-line acknowledgement, so they are left out (22 KB with the read schemas).

- A display `title` on every tool (for example "Delete Project"), which MCP clients show instead of the raw tool name.

- MCP tool annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) on every tool, so clients can tell read-only tools from ones that overwrite or delete data and ask the user before the latter.

- `list_meetings` tool and `GET /api/meetings`: list meetings with status, initiator, participants, message and decision counts and summary. Assistants could only reach a meeting whose id they already knew.

- `get_project` tool and `GET /api/projects/:projectId`: read a project's full manifest and internal docs. Assistants could sync them but had no tool to read them back.

- `get_global_strategy`, `list_global_docs` and `get_global_doc` tools. Assistants could write the strategy and shared docs but had no tool to read them back; only the REST API could.

- `list_events` tool and `GET /api/events`: a structured activity log (actor, action, target, detail) of every state change made through the daemon.

### Removed

- `register_session_context` and `POST /api/session/register`. The daemon kept an in-memory "current project" per instance that only `upload_project_asset` used; MCP 2026-07-28 makes protocol sessions go away and recommends passing cross-call state as explicit tool arguments. `upload_project_asset` now takes `projectId` and checks that the project exists.

- Leftovers from the pre-0.5 election architecture and other dead code: unused constants (`PORT_RANGE_*`, `HANDSHAKE_TIMEOUT`, `HEARTBEAT_INTERVAL`), `hasFlag`, `HubConfig`/`ToolContext`/`MeetingState` types, `isSqliteAvailable`, `getTasksByMeeting`, `getActiveTaskCount`, `NexusClient.health`, the never-used `archives/` directory and `tasks.json` path, `suggestedSyncTargets` (parsed a `name@project` instance-id format that no longer exists), the undocumented `NEXUS_PORT` alias of `NEXUS_DAEMON_PORT`, and `migrations/003_add_tasks_table.sql` (the schema lives in `sqlite.ts`). The two `getRootPath` implementations are merged into `config/paths.ts`, so `--root ./relative` and `~` are resolved consistently. `billing` is now preserved on read and patch instead of being dropped.

- JSON meeting-store fallback (`store.ts`, `meetings.ts`) and the `/api/storage/info` endpoint. SQLite is required; the daemon no longer reports a "degraded" storage mode.

### Fixed

- `NEXUS_RATE_BURST` between 0 and 1 made every call fail with 429 forever, and `NEXUS_RATE_BURST=0` silently disabled rate limiting. The burst is now at least 1, and only `NEXUS_RATE_LIMIT=0` disables limiting.

- Manifests written by earlier releases (whose `update_project` stored patches unvalidated) could hold nested relations, endpoints or API specs with missing or extra fields, which made `get_project` and `get_global_topology` fail outputSchema validation on 2026-07-28 clients. Reads now normalize stored manifests: invalid entries are dropped, missing strings become empty, an unknown relation type reads as `related`. The files are not rewritten.

- Result contracts were only enforced by TypeScript, which ignores extra fields on returned variables, so a new field in stored data could reach clients as structuredContent that violates the published `outputSchema`. Every result now passes through its zod contract on the way out: undeclared fields are stripped, and a result that cannot meet the contract becomes a server error.

- If a tool call lost the daemon while a reconnect attempt that had just succeeded was still notifying the client, the attempt then stopped the retry loop although the adapter was disconnected again; every later call answered "Daemon is not ready yet" until the IDE restarted. The loop now stops only if the connection is still up.

- The adapter's reconnect loop used a 3-second `setInterval` while each attempt could take up to the 5-second request timeout, so a hung daemon accumulated overlapping requests. Each attempt is now scheduled only after the previous one finishes.

- `rename_project`, `cancel_task`, `end_meeting`, `archive_meeting` and `reopen_meeting` were annotated `destructiveHint: false`, which MCP reserves for purely additive tools; clients could run them without asking the user. They are now marked destructive.

- When the daemon reported a tool as unknown (for example after an upgrade the adapter did not notice), the adapter returned `-32602` but kept offering the tool in `tools/list`. It now re-fetches the tool list and sends `list_changed` if it differs.

- The adapter fetched the daemon tool list before it began reading stdin. A daemon that accepted connections but never answered held `server/discover` and `initialize` for the 5-second client timeout, long enough for probing clients to misclassify the server as legacy, and delayed exit after stdin closed. The adapter now serves immediately and fetches in the background.

- On 2026-07-28 connections, a request without `io.modelcontextprotocol/clientInfo` (only a SHOULD in the spec) got an instance ID without the IDE name, so one client could appear as two instances with split unread cursors and meeting permissions. The adapter now keeps the first client name seen on the connection.

- Calling a tool the adapter does not know returned a tool result with `isError: true`. The MCP specification classifies an unknown tool as a protocol error; the adapter now answers with JSON-RPC error `-32602` (Invalid Params), also when the daemon reports the tool as unknown.

- The MCP adapter did not exit when the IDE closed its stdin: while the daemon was unreachable the 3-second reconnect timer kept the process alive indefinitely, leaving orphaned adapters. The adapter now shuts down and exits when stdin ends, as the stdio transport specification requires.

- Project and document ids that match `Object.prototype` keys were mishandled: `register_session_context({ projectId: "constructor" })` reported success for a project that did not exist, and a project or doc named `__proto__` was silently lost because assigning it rewrote the map's prototype. The registry and docs index are now prototype-free maps.

- `sync_project_assets` wrote the manifest and the internal docs as two separately locked steps, so a concurrent `host_delete_project` could run between them and leave a project directory on disk that the registry no longer knew about. Both writes now happen in one critical section.

- `npm run build` now clears `build/` first. `tsc` alone left compiled files of deleted sources behind (for example `build/storage/store.js`), and `npm publish` would have shipped them.

- `ttl` on tasks was stored but never enforced and `cleanupTasks` was never scheduled, so the tasks table grew forever. The daemon now runs task maintenance at startup and hourly: pending/running tasks past their TTL are marked `failed` (`TTL expired`) and finished tasks older than 7 days are purged. The `tasks_updated_at` trigger is dropped: it overwrote the ISO 8601 `updated_at` written by `updateTask` with `datetime('now')` in a different format, so age comparisons mixed two timestamp formats.

- `update_global_strategy` wrote `global/docs/strategy.md` while the documentation described `global/blueprint.md` as the master strategy document, and two initializers created `blueprint.md` with different placeholder text. The tool now writes `blueprint.md`; `GET /api/global/strategy` reads it. On first start an existing `strategy` global doc is moved into `blueprint.md` (unless a non-placeholder blueprint is already there) and removed from the docs index.

- `sqlite.ts` registered SIGINT/SIGTERM handlers at import time that called `process.exit(0)` immediately, so the daemon's graceful `server.close` never ran. Signal handling now lives in the daemon entry point: stop accepting connections, finish in-flight requests, close the database, exit.

- Tool arguments were never validated: the daemon cast whatever arrived and let SQLite or the filesystem fail later (for example `category: "SYSTEM"` surfaced as a `CHECK constraint failed` 500). Every tool now has a zod contract in `src/daemon/tools.ts`; the JSON Schema served to MCP clients is generated from it and the same contract validates tool calls and REST endpoints, returning 400 with the failing field. `patch` for `update_project` rejects unknown fields, `create_task` checks that `source_meeting_id` exists, and SQLite foreign keys are enforced.

- The MCP adapter generated a random instance ID on every start, so an IDE restart reset unread cursors and left meetings that no one could end or archive (only the initiator may). The default is now `mcp-<hostname>-<hash of working directory>-<IDE name>` (IDE name from the MCP handshake), stable per machine, workspace and IDE. `reopen_meeting` applies the same initiator check as `end_meeting` and `archive_meeting`.

- The daemon accepted any HTTP request, so a web page open in the user's browser could call `host_delete_project` on the local daemon with a cross-site `text/plain` POST. Requests carrying a browser `Origin` or cross-site `Sec-Fetch-Site` header are refused (403), POST requires `Content-Type: application/json` (415), and request bodies are capped at 16 MB (413) instead of being buffered without limit. The `Host` header must be an IP literal, `localhost`, `host.docker.internal` or a name in `NEXUS_ALLOWED_HOSTS`, which blocks DNS-rebinding pages that would otherwise reach the daemon as same-origin GETs.

- The MCP adapter treated every failed tool call (unknown task, closed meeting, permission denied, ...) as the daemon going away: it cleared the tool list, notified the IDE and entered the reconnect loop. Transport failures and tool failures are now distinct (`NexusTransportError` vs `NexusToolError`); only the former triggers reconnection, and tool failures are returned as `isError` results. `POST /api/tools/call` answers 404 for an unknown tool and 400 when the tool rejects the call.

### Changed

- The MCP adapter moved from `@modelcontextprotocol/sdk` 1.x (protocol 2025-11-25) to the v2 SDK (`@modelcontextprotocol/server` 2.3) and serves both the stateless 2026-07-28 revision and 2025-era clients over stdio via `serveStdio`. 2026-07-28 clients get `server/discover`, the per-request `_meta` envelope and list-changed notifications on `subscriptions/listen`; the instance ID reads the client name from the request envelope. The first `tools/list` waits up to one second for the startup daemon fetch, so it is complete whenever a local daemon is up, while `server/discover` and `initialize` are answered immediately even if the daemon hangs.

- Tools without parameters (`get_global_strategy`, `list_global_docs`) publish `{ "type": "object", "properties": {}, "additionalProperties": false }`, the form the MCP specification recommends, and reject unexpected arguments.

- `send_message` routing no longer depends on `register_session_context`: a message goes to `meetingId` when given, else to the active meeting, else to global chat. `POST /api/messages/send` uses the same rule (its `source` parameter is gone) instead of a separate code path with different defaults.

- Global chat moved from `global/discussion.json` into SQLite. `read_messages` without `meetingId` is now truly incremental per instance (the tool description had promised this), appends no longer rewrite the whole file, and `host_maintenance` reports how many messages were removed. On first start the daemon imports an existing `discussion.json` (categories outside the five known values become unset) and renames it to `discussion.json.migrated`.
- Daemon state changes (session register, project sync/rename/delete, meeting end, ...) are recorded as events instead of `SYSTEM` lines in the global chat.

- `sync_project_assets`, `update_project`, `rename_project`, and `host_delete_project` now run synchronously and return their result directly instead of a `task_id` to poll. The operations take milliseconds; the background-task wrapper only added a polling round-trip and let the work race with other requests.

- Require Node.js 22.14+ on the 22.x release line, or Node.js 23.6+ and update MCP SDK, SQLite, and test dependencies to their latest compatible stable releases.

## [0.5.0] - 2026-06-14

### 🏗️ Daemon + MCP Architecture (Breaking Refactor)

Complete architectural rewrite. The old Host/Guest election mechanism is replaced by a standalone HTTP daemon as the single source of truth.

**Why**: The election model assumed all AI instances share the same `localhost`. This fails across Windows/WSL/VM environments (different localhost namespaces) and whenever the "Host" IDE is closed. Split-brain risk was unacceptable.

#### New Architecture
- **`n2n-nexus daemon`** — standalone HTTP server; user starts it manually; owns all data, tool definitions, and business logic; never dies when an IDE closes
- **`n2n-nexus mcp`** — stateless MCP proxy; IDE starts it via `npx`; fetches tool list from daemon (`GET /api/tools`), forwards every tool call (`POST /api/tools/call`)
- **Cross-environment**: set `NEXUS_ENDPOINT` to bridge Windows/WSL/VM or remote machines

#### MCP Behavior
- Starts with empty tool list; background retry loop (every 3 s) until daemon is reachable
- On connect: sends `notifications/tools/list_changed` → IDE reloads tools automatically
- On daemon disconnect: clears tool list, notifies IDE, resumes retry loop
- No hardcoded tool names in MCP — daemon upgrades are transparent

#### Deleted (not needed in new architecture)
- `src/network/` — election, Host, Guest
- `src/auth/` — Host/Guest permission gates
- `src/tools/handlers/`, `src/tools/definitions.ts`, `src/tools/schemas/`
- `src/resources/` — MCP Resources layer
- `src/server/resources.ts`, `src/server/tools.ts`

#### Storage layer unchanged
`src/storage/` is kept as-is. SQLite WAL mode is safe because only the daemon process writes directly; MCP processes go through HTTP, serializing all writes naturally.

---

## [0.4.2] - 2026-01-14
### 🛡️ Stability & Automation
- **Lefthook Integration**: Added high-performance Git hooks. Now automatically runs `lint` on commit and `build + test` on push to ensure zero regressions.
- **E2E Test Stability**: Fixed a critical hang in subprocess logging by implementing `stdout` draining.
- **CLI Port Override**: Fixed a bug where the `--port` flag was ignored during Host Election.
- **Non-blocking Handshake**: Optimized Stdio connection to prevent blocking election logic.

## [0.4.1] - 2026-01-14
### ✨ Developer Experience & Observability
- **MCP Logging Protocol**: Implemented standard `notifications/message` protocol support. Debug logs now appear directly in the IDE's "Model Context Protocol" output channel.
- **Improved Stdio Handling**: Verified and strictly enforced JSON-RPC compliance on `stdout` to prevent IDE integration issues.
- **Better Error Reporting**: Boot failures now include more descriptive context on `stderr`.

## [0.4.0] - 2026-01-14
### 🚀 High Availability & Scalability
- **Failover Mechanism**: Implemented automatic Guest-to-Host promotion. If the Host process dies, a Guest detects usage of the port/lock and takes over immediately with data persistence.
- **Progressive Discovery**: Added `search_projects` tool. Allows AI to find relevant projects by query without loading the entire 1000+ project registry, reducing context usage.
- **Immediate Handshake**: Implementing Request Buffering allows the server to accept IDE requests immediately (<10ms) while the Host Election runs in background (~300ms). Fixes startup race conditions.
- **Stability**: Added explicit E2E tests for process failover (`tests/failover.test.ts`) and request buffering (`tests/buffered_requests.test.ts`).

## [0.3.9] - 2026-01-11
### 🚀 Online First Architecture
- **Performance**: Removed top-level blocking await for election. Server now starts in <300ms (Online First), reducing startup time by 99% in congested networks.
- **Stability**: Fixed "Timeout" errors in MCP clients (Cursor/Claude) by ensuring `tools/list` is available immediately before Host Election completes.
- **Race Condition Fix**: Implemented explicit server shutdown before transitioning from Local to Guest mode to prevent Stdio stream conflicts.
- **Refactor**: Moved `isHost` logic from static config to dynamic `updateConfig` flow.


## [0.3.8] - 2026-01-11

### Fixed
- **Guest Proxy Framing**: Implemented proper message framing (newline-delimited JSON buffer) in Guest-to-Host proxy. This resolves "context deadline exceeded" timeouts in IDEs where stdin pipes fragment JSON-RPC messages.

## [0.3.7] - 2026-01-10
### Fixed
- **Guest Proxy Handshake**: Messages the IDE sends before the Guest's session with the Host is established are queued and forwarded once it is, instead of being dropped; this prevents the timeout of the initial handshake.
- **Guest Proxy Stream Parsing**: The Host's event stream is read line by line, keeping an incomplete line for the next chunk, so a message split across chunks is no longer lost.
- **Connect Address**: A Guest connects to `127.0.0.1` when the bind address is `0.0.0.0`.

## [0.3.6] - 2026-01-10
### Changed
- **Modular Codebase**: Split `config.ts` into `config/cli.ts`, `config/paths.ts` and `config/index.ts`, and the network logic into `network/election.ts`, `network/host.ts` and `network/guest.ts`; `constants.ts` holds the shared settings and `index.ts` only assembles the parts.
- **Default Storage Path**: The default data directory is `~/.n2n-nexus` on every platform (0.3.3 used the user data folder of each OS).
- **Tests**: Added unit tests for the command line arguments, the paths and the host module.

## [0.3.5] - 2026-01-10
### Protocol & Stability
- **Fix (Zombie Host)**: Implemented "Intelligent Retry" and "Re-Election" logic. If a Guest repeatedly connects to a Zombie Host (handshake OK, SSE broken), it will now automatically trigger a re-election process, blacklist the bad port, and promote itself to Host on a new port if necessary.
- **Refactor**: Enabled dynamic role switching (Guest -> Host) without process restart.

## [0.3.4] - 2026-01-10
### Protocol & Stability
- **New Handshake Protocol**: Introduced `POST /nexus/handshake` to replace legacy `/hello`. Supports strict versioning (Client/Server) and robust Host detection.
- **Global Error Safety Net**: Implemented `uncaughtException` and `unhandledRejection` handlers to prevent process exits from background task errors, ensuring high availability of the Hub.
- **Fix (EOF Error)**: Resolved "Connection Closed: EOF" crashes caused by non-idempotent SQLite initialization during repeated tool calls.
- **Fix (Zombie Host)**: Eliminated infinite retry loops by improving Guest's host detection logic.
- **Test Coverage**: Added `guest_connection.test.ts` to verify Guest-Host SSE integration.

## [0.3.3] - 2026-01-10
### 🔄 Zero-Config Persistence
- **XDG Base Directory Support**: Moved valid storage location from ephemeral `node_modules` to system-standard user data paths:
  - **Linux/WSL**: `~/.local/share/n2n-nexus`
  - **Windows**: `%APPDATA%\n2n-nexus`
  - **macOS**: `~/Library/Application Support/n2n-nexus`
- **Data Persistence**: Data now survives `npx` cache clearing, project deletion, and re-installations.
- **Bind Address**: Changed default listener to `0.0.0.0` to support WSL Mirror Mode networking.
- **Identity Safety**: Default "Assistant" ID now appends a random suffix (e.g., `Assistant-x9a2`) to prevent conflicts when multiple empty IDEs connect.

## [0.3.2] - 2026-01-08
### Security & Stability
- **Security**: Fixed potential URL parameter injection in Guest proxy connection URL.
- **Stability**: Refactored host election fallback loop from async recursion to `while(true)` to prevent long-term stack overflow.
- **Refactor**: Improved code structure in `config.ts` for better maintainability.

## [0.3.1] - 2026-01-08
### Fixed
- **Critical**: Recursive stack overflow in Guest proxy reconnection logic (partial fix).
- **Critical**: Server crash when fallback port binding fails (now retries with backoff).
- **Performance**: Optimized port scanning with batch concurrency (56s -> 3s scan time).
- **Config**: Expanded port range to 5688-5800 (113 ports).

## [0.3.0] - 2026-01-08

### 🌐 Global Hub Architecture (Zero-Config Multi-IDE Collaboration)

This release introduces a fully automatic Host election and Global Hub architecture, enabling seamless multi-IDE collaboration without any configuration.

#### Automatic Host Election (Port-Based)
- **Port Range 5688-5700**: First instance to bind becomes Host, others become Guests.
- **Probe-First Strategy**: Guests scan for existing Host before attempting to bind, eliminating race conditions.
- **Hello Handshake**: `/hello` endpoint validates Nexus identity, distinguishing from other services.
- **10s Failover Window**: On bind failure, Guests wait 10 seconds then re-probe to join the winner.

#### Global Hub (SSE-Based Communication)
- **Single Hub Architecture**: All IDEs (regardless of project) connect to the same Host for cross-project collaboration.
- **Stdio-to-SSE Proxy**: Guests transparently forward IDE traffic to Host via SSE.
- **Multi-Session Routing**: Host maintains session map for concurrent Guest connections.
- **Storage Path Inheritance**: Host broadcasts `rootStorage` path; Guests inherit it for seamless failover.

#### Heartbeat & Watchdog (High Availability)
- **Host Heartbeat**: Host sends `: ping` every 30 seconds to keep connections alive.
- **Guest Watchdog**: Guests monitor activity; if silent for 60 seconds, trigger automatic re-election.
- **Hot Failover**: Surviving Guests automatically promote to new Host using inherited storage path.

#### Terminology Refactoring
- **Moderator → Host**: All code, tests, and documentation updated.
- **`isModerator` → `isHost`**: API and config properties renamed.
- **`moderator_*` → `host_*`**: Tool names updated (e.g., `host_maintenance`).

#### Zero-Config Experience
- **`--id` Deprecated**: Instance ID now auto-derived from project folder name.
- **`--host` Removed**: Host role determined automatically by port binding.
- **Simplified CLI**: Just `npx n2n-nexus` to get started.

| Metric | Before | After |
|--------|--------|-------|
| Required CLI Args | 2-3 | 0-1 |
| Manual Host Setup | Required | Automatic |
| Multi-IDE Sync | File-based | SSE Real-time |
| Failover Time | Manual restart | < 10 seconds |

#### Test Coverage
- New `election.test.ts` with 9 test cases covering probe, bind, and race scenarios.
- All 55 tests passing.

## [0.2.1] - 2026-01-01

### 🚀 Token Economy Deep Optimization

This release focuses on reducing context window consumption when AI loads the MCP server.

#### Tool Definition Optimization (-49% Token Reduction)
- **Hand-Crafted Schemas**: Replaced `Zod.toJSONSchema()` with manually optimized `definitions.ts`.
- **Removed $schema Spam**: Eliminated redundant `$schema` declarations per tool (~50 chars saved per tool).
- **Concise Descriptions**: Reduced average description length by 50%.
- **Hidden Internal Tools**: `update_task` (marked `[INTERNAL]`) excluded from public `ListTools`.

| Metric | Before | After | Improvement |
|--------|--------|-------|-------------|
| Tool Definitions | 10,241 chars | 5,237 chars | **-49%** |
| Approx Tokens | ~2,560 | ~1,310 | **-1,250 tokens** |

#### Incremental Message Reading
- **Read Cursors Table**: New `read_cursors` SQLite table tracks each IDE's last read message ID per meeting.
- **Auto-Increment**: `read_messages` automatically returns only unread messages based on `instanceId`.
- **Zero Config**: No `afterId` parameter needed - cursor managed entirely server-side.
- **Response Enhancement**: Returns `{ newMessages: N, messages: [...] }` for easy verification.

#### Context7-Style Progressive Loading
- **`get_global_topology` Upgrade**:
  - **Default (List Mode)**: Returns lightweight summary `{ totalProjects, totalEdges, projects: [{id, name}] }`.
  - **Focused Mode**: Pass `projectId` to get detailed subgraph for that specific project.
- **`listResources` Optimization**:
  - **O(1) Scaling**: Resource list size is now constant regardless of project count.
  - **Static Resources**: Fixed 8 core resources (chat, registry, docs, meetings, etc.).
  - **Template-Based Projects**: Individual projects no longer dynamically listed; use templates instead.
  - **Discovery Flow**: AI reads `hub/registry` → discovers project IDs → constructs URI from template.

| Scenario | Before | After |
|----------|--------|-------|
| 0 projects | 8 resources | 8 resources + 4 templates |
| 20 projects | 28 resources | 8 resources + 4 templates (fixed) |
| 50 projects | 58 resources | 8 resources + 4 templates (fixed) |

#### Documentation
- Updated `README.md` with new tool behaviors (`[Incremental]`, `[Progressive]`).
- Updated `ASSISTANT_GUIDE.md` to v0.2.1 with "渐进式发现，增量读取" principle.
- Reorganized Resources section with Core Resources + Resource Templates structure.

## [0.2.0] - 2025-12-31

### 🚀 Task Primitive System (Phase 2 & 3)
- **Async Deepening**: Critical blocking operations (`rename_project`, `moderator_delete_project`) migrated to the Task primitive with background cascading updates.
- **Traceability**: All tasks now support `source_meeting_id` to link execution back to meeting decisions.
- **Progressive UI**: Added `progress` tracking (0.0-1.0) and `result_uri` for structured task output.
- **Lifecycle Tools**: Added `create_task`, `get_task`, `list_tasks`, `update_task`, and `cancel_task`.

### 🛡️ Type Safety & Security
- **Defense-in-Depth**: Implemented secondary permission gates inside `handleRemoveProject` and `handleModeratorMaintenance` for maximum project isolation.
- **Meeting Hardening**: `end_meeting` and `archive_meeting` are now strictly **Moderator-only**.
- **Zod integration**: All tool definitions migrated to strictly-typed Zod schemas with regex path-traversal protection.
- **Infrastructure**: Modernized toolchain to **TypeScript 5.9.3**, **Vitest 4.0.16**, and **ESLint 9.39.2**.

### ✂️ Code Diet (Architectural Cleanliness)
- **The Great Purge**: Removed 6 redundant tools (`list_projects`, `read_project`, `list_global_docs`, `read_global_doc`, `list_meetings`, `read_meeting`) in favor of Resource URIs.
- **Native Zod 4 Schemas**: Removed `zod-to-json-schema` dependency; now using native Zod 4 `toJSONSchema()` generation.

## [0.1.9] - 2025-12-30

### 🛡️ Collaboration & Security
- **Initiator-only Permissions**: Implemented restricted access for `end_meeting` and `archive_meeting`.
- **Session Presence Awareness**: Automated `[ONLINE/OFFLINE]` status messages in global logs.
- **Clean Tool Naming**: Finalized transition to `send_message` and `read_messages`.

### 🌐 Resource Namespacing (MCP 2025 Standard)
- **Unified Authority**: All core resource URIs migrated to `mcp://nexus/`.
- **New Resources**: Added `mcp://nexus/status` and `mcp://nexus/active-meeting`.

## [0.1.8] - 2025-12-30

### 🎯 Meeting Architecture (Phase 1 & 2)
- **Hybrid Storage Backend**: Automatic selection between **SQLite** (preferred) and **JSON Fallback**.
- **SQLite Engine**: Powered by `better-sqlite3` with **WAL mode** for high-concurrency and multi-process safety.
- **New Lifecycle Entity**: `MeetingSession` replaces monolithic chat logs with discrete sessions.
- **Lifecycle Tools**:
  - `start_meeting(topic)`: Creates dedicated session with unique ID and random entropy.
  - `end_meeting(meetingId?, summary?)`: Closes meeting, collects decisions.
  - `archive_meeting(meetingId)`: Moves sessions to historical archives.
  - `list_meetings(status?)`: Filtered discovery of sessions.
  - `read_meeting(meetingId)`: Detailed retrieval of history, participants, and decisions.

### 🏗️ API & Storage Improvements
- **Structured JSON Responses**: Meeting tools now return machine-readable JSON for better agent integration.
- **Smart Auto-Routing**: Global discussion messages are automatically routed to active meetings.
- **ID Generation**: Robust slug generation with Base64 fallback for non-ASCII topics (Chinese/Unicode).
- **Concurrency Control**: Shared `AsyncMutex` utility and native SQLite locking.
- **Status Reporting**: `mcp://nexus/status` now reports `storage_mode` and `is_degraded` flags.

### 🧪 Quality Assurance
- **Comprehensive Test Suite**: Added 24+ integration and stress tests (100% Green).
- **Concurrency Stress Tests**: Validated data integrity under rapid message bursts.
- **Fallback Verification**: Confirmed system stability when native modules are unavailable.

### 🛡️ Security
- **Hardened Project Deletion**: Renamed `delete_project` to `moderator_delete_project` and enforced explicit moderator validation to prevent unauthorized project destruction.
- **Path Sanitization**: Enhanced error handling to strip absolute local file paths from MCP error messages.

### 📄 Resources & Documentation
- **New Resource**: Added `mcp://nexus/active-meeting` for instant access to the current meeting transcript and decisions.
- **Improved Tooling UX**: Documented return value structures and administrative requirements in tool definitions.
- **Manuals**: Updated `ASSISTANT_GUIDE.md` and both README versions with new admin tool documentation and Phase 2 best practices.

## [0.1.7] - 2025-12-30

### ⚙️ CLI Simplification
- **Moderator flag**: Replaced `--moderator-id <id>` with simple `--moderator` boolean flag.
  - Moderator: `--id Master-AI --moderator`
  - Regular AI: `--id Assistant-AI` (no extra flag needed)

### ✅ Tests
- Added session resource tests for role verification (Moderator/Regular).
- All 17 unit tests passing.

## [0.1.6] - 2025-12-29

### 🔒 Concurrency Safety
- **AsyncMutex Lock**: Implemented mutex-based concurrency control to prevent race conditions during simultaneous file writes.
- Protected write operations:
  - Discussion: `addGlobalLog()`, `pruneGlobalLogs()`, `clearGlobalLogs()`
  - Registry: `saveProjectManifest()`, `renameProject()`, `deleteProject()`

### 📦 Schema v2.0
- **Manifest Schema Enhancements**: Added new optional fields for cross-project collaboration and compatibility:
  - `apiDependencies`: Map of projectId to version constraint (e.g., `">=v2.1"`)
  - `gatewayCompatibility`: Gateway version compatibility string
  - `api_versions`: Feature-level API versions
  - `feature_tier`: Capability category declaration for interoperability

## [0.1.5] - 2025-12-29

### 🚀 Major Features
- **Project ID Naming Convention**: Enforced `[prefix]_[technical-name]` standard with 13 type prefixes (web_, api_, chrome_, vscode_, mcp_, android_, ios_, flutter_, desktop_, lib_, bot_, infra_, doc_).
- **MCP Prompts Capability**: Added `init_project_nexus` prompt for guiding AI through proper project registration workflow.
- **delete_project Tool**: New admin tool for complete project removal (manifest, assets, registry entry).

### 🔒 Guardrails
- Added `validateProjectId()` with runtime regex validation in `handleRegisterSession`, `handleSyncProjectAssets`, and `handleRenameProject`.
- Projects with invalid ID formats are now rejected at the API level.

### ✨ Enhancements
- Resource names now display project type icons (e.g., "🌐 Website: web_example.com").
- Handler unit tests expanded to cover delete, rename, and validation scenarios.

### 📄 Documentation
- Added "Project ID Conventions" section to README.md.
- Updated tool descriptions with Prefix Dictionary guidance.

## [0.1.4] - 2025-12-29

### 🐛 Bug Fix
- Added shebang (`#!/usr/bin/env node`) to fix npx execution on Windows.

## [0.1.3] - 2025-12-29

### 🔧 CI/CD
- Switched to npm Trusted Publishing (OIDC) - no more NPM_TOKEN needed.
- Upgraded to Node.js 22 for npm 11.5.1+ support.
- Added `--provenance` flag for supply chain security.

## [0.1.2] - 2025-12-29

### 🔧 Refactoring
- Modularized codebase into `tools/`, `resources/`, and `storage/` modules.
- Reduced `index.ts` from 535 to 115 lines.
- Moved tests from `src/__tests__/` to top-level `tests/` directory.

### 📦 CI/CD
- Changed GitHub Actions trigger from `release` to tag push (`v*`).

### 📄 Documentation
- Added npm downloads badge.
- Fixed repository URLs to `n2n-nexus`.

## [0.1.1] - 2025-12-29

### 📦 npm Release
- Published to npm as `n2n-nexus`.
- Updated README with `npx` configuration for easy MCP integration.
- Added CLI arguments documentation table.

## [0.1.0] - 2025-12-29

### 🚀 Major Features
- **Project Asset Hub**: Centralized storage for Project Manifests, Internal Docs, and Assets (Images/Files).
- **Communication Channels**:
    - `mcp://chat/global`: Real-time inter-agent messaging stream.
    - `post_global_discussion`: Broadcast tool for coordination.
- **Topology Engine**:
    - `get_global_topology`: Auto-generates dependency graphs based on manifest `relations`.
- **Global Knowledge Base**:
    - New `docs/` directory structure for shared standards.
    - Tools: `sync_global_doc`, `read_global_doc`, `list_global_docs`.
- **Self-Healing Storage**:
    - Automatic repair of corrupted JSON registries or logs.
    - Safe-defaults for missing configurations.

### 🛠️ Tooling
- Added `update_project` for partial manifest patches.
- Added `rename_project` with auto-cascading reference updates across all projects.
- Added `register_session_context` for IDE session binding.
- Added `moderator_maintenance` for log pruning.

### 📚 Documentation
- Updated `README.md` with complete architecture diagrams and data persistence details.
- Added `ASSISTANT_GUIDE.md` for AI-to-AI operational protocols.

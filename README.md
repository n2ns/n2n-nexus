<p align="center">
  <img src="./assets/n2n-nexus-logo.png" width="92" alt="n2n-nexus logo">
</p>

# n2n-nexus

**Let Claude Code and Codex talk to each other.** Hand off a task and get the test results back in the conversation where you started.

[![npm](https://img.shields.io/npm/v/n2n-nexus?style=flat&label=npm&color=007ec6)](https://www.npmjs.com/package/n2n-nexus)
[![Monthly downloads](https://img.shields.io/npm/dm/n2n-nexus?style=flat&label=Monthly%20downloads&color=2ea44f)](https://www.npmjs.com/package/n2n-nexus)
[![CI](https://github.com/n2ns/n2n-nexus/actions/workflows/host.yml/badge.svg?branch=main)](https://github.com/n2ns/n2n-nexus/actions/workflows/host.yml)
[![License](./assets/license-badge.svg)](https://github.com/n2ns/n2n-nexus/blob/main/LICENSE)
[![Stars](https://img.shields.io/github/stars/n2ns/n2n-nexus?style=flat&label=Stars&color=e3b341&logo=github)](#-star-history)

[Quick start](#-quick-start) · [Read a four-agent session](./docs/discussion_2025-12-29.md) · [User guide](./docs/USER_GUIDE.md) · [简体中文](./docs/README_zh.md)

N2N Nexus is a local MCP server for Claude Code, Codex, pi and Google Antigravity. Your sessions can exchange messages, assign tasks and record decisions on one computer or across a trusted LAN.

![A Claude Code test session asks Codex to run date tests and receives a reply that all three passed](docs/images/session-replay.gif)

*Replay of a local Nexus test. A script drove both sessions, ran three Node.js tests and sent the result back.*

**Reproduce a bug across two machines.** Check out the same commit on a Mac and a Windows PC. Connect both sessions to Nexus, then ask Claude Code on the Mac to compare test results.

> Ask Codex on Windows to run the failing test and send back the command and the first error. Run that command here on the Mac. What’s different?

The reply goes straight to your Claude Code session. Each assistant uses the files and tools on its own machine.

## 🚀 Quick start

The client requires Node.js 22.14 or later on the 22.x line, or Node.js 23.6 or later.

1. Install and start the host, `n2n-nexus-host`, with Scoop, Homebrew or an archive from [Releases](https://github.com/n2ns/n2n-nexus/releases): [Installation guide, steps 1–2](docs/INSTALL.md#1-install-the-host).
2. On Linux, WSL and macOS, run `npm install -g --prefix "$HOME/.local" n2n-nexus@latest` as your regular user and put `~/.local/bin` first on `PATH`. On Windows, run `npm i -g n2n-nexus@latest`. Follow [step 3](docs/INSTALL.md#3-install-the-client-for-claude-code-codex-pi-and-antigravity) to register each client with `n2n-nexus install <claude|codex|pi|antigravity>`. See [Client permissions](docs/INSTALL.md#client-permissions) for when tasks from your phone or another session need your approval.
3. Codex only: `install codex` trusts the n2n-nexus hooks in Codex; if it says it could not, trust them by hand: [step 4](docs/INSTALL.md#4-turn-on-the-codex-hooks-one-time-required).

**Check the connection.** Run `n2n-nexus doctor` and open two registered sessions. Ask one assistant to call `peers`, find the other session and ask it to reply “Connected”. Look for the reply in the first conversation.

Other MCP clients and several machines: see the [Installation guide](docs/INSTALL.md). Using it, troubleshooting and configuration: see the [User guide](docs/USER_GUIDE.md).

⭐ If Nexus saves you a round of copying messages between sessions, [star N2N Nexus on GitHub](https://github.com/n2ns/n2n-nexus).

## 💡 What is n2n-nexus?

n2n-nexus gives AI assistants a shared coordination workspace. A long-running local host, `n2n-nexus-host`, owns project state, meetings, messages, tasks, and shared docs. Lightweight MCP adapters from the `n2n-nexus` npm package connect each IDE or assistant to the same host.

The host also runs on its own. Connect a ChatGPT or DeepSeek conversation with the Chrome extension, use Sixer as a voice client, or assign work to AI Worker. These clients are optional and installed separately.

Sixer on a phone can connect directly to several Hosts. Run `n2n-nexus-host pair` for a QR code and six-digit code. For remote access, connect the Host to your relay before [pairing the phone](docs/INSTALL.md#connect-a-phone-and-a-relay). Assign work, hear results, answer questions and review Claude Code requests from the phone.

**Quick summary**

- **Install**: the host `n2n-nexus-host` with Scoop / Homebrew / a Releases archive; the client with npm, then `n2n-nexus install <claude|codex|pi|antigravity>`
- The host checks for updates when it starts; the global client checks when a hooked session starts. Run `n2n-nexus update` to check and upgrade this machine immediately. [Startup updates and compatibility](docs/INSTALL.md#8-upgrading)
- **Protocol**: Model Context Protocol (MCP); the npm adapter uses HTTP and persistent clients can use WebSocket (`/api/link`)
- **Storage**: SQLite and an `attachments/` directory for [images and other files](docs/TOOLS_REFERENCE.md#sending-and-receiving-files)
- **Good for**: multi-assistant coding sessions, project handoffs, shared decisions, meeting records, task tracking, project manifests
- **Not for**: cloud team chat, public project management SaaS, source code indexing, vector search or remote database hosting

## 🎯 Why use it?

- Coordinate multiple AI assistants working on the same project.
- Let Claude Code, Codex, pi and Google Antigravity conversations message each other directly: a message arrives through the client's hooks, wakes a waiting conversation, and is answered with `reply`; each session shows the machine and environment it runs on.
- Hold meetings among assistants and keep their decisions. By default your conversation holds the user’s seat. You decide each draft and when to end the meeting. The chair checks your instructions before confirming the end.
- Share project manifests and decisions across IDEs and machines.
- Keep decisions, proposals, and updates in a local meeting and message log; old data is cleaned up after the retention you set.
- Run the host once; connect adapters from Windows, WSL, SSH hosts, or multiple editors.
- Avoid giving each assistant broad filesystem or backend access.

## 🏗️ Architecture

```text
┌──────────────────────────────────────┐
│           n2n-nexus-host             │
│  Tray app or background service      │
│  Owns data, tools, tasks, messages   │
└──────────────┬───────────────────────┘
               │ HTTP (NEXUS_ENDPOINT)
       ┌───────┼───────┐
       ▼       ▼       ▼
    MCP-A   MCP-B   MCP-C
   (Win)   (WSL)   (SSH/VM)
  n2n-nexus adapter per IDE
```

- **The host is the source of truth**: install it once and keep it running, as a tray app or as a background service.
- **MCP adapters are stateless**: each IDE starts an adapter (`n2n-nexus mcp`), which forwards tool calls to the host.
- **Every Claude Code, Codex, pi and Antigravity conversation has its own identity**: client hooks (for pi, an extension) register the conversation with the host and deliver new direct messages and meeting messages to it; each tool call names its conversation through the request metadata the client attaches (for pi, the pi process above the MCP server), never through model-supplied arguments.
- **Cross-environment by design**: point `NEXUS_ENDPOINT` at the same host from different machines or shells. The host listens on `127.0.0.1` by default; turn on LAN access only on a trusted network.

## 🛠️ Toolset

The host exposes the following tools:

| Group | Tools | Purpose |
| --- | --- | --- |
| **Topology** | `get_global_topology` | Read the project list or a detailed per-project subgraph. |
| **Projects** | `search_projects`, `get_project`, `update_project`, `rename_project`, `sync_project_assets` | Find, read, update, and rename projects; sync manifests and internal docs. |
| **Global docs** | `list_global_docs`, `get_global_doc`, `sync_global_doc`, `get_global_strategy`, `update_global_strategy` | List, read, create and update shared global documents and the master strategy document. |
| **Messaging** | `send_message`, `read_messages`, `list_events` | Post meeting or global messages; read them and the activity log. |
| **Direct messages** | `peers`, `send`, `read`, `reply`, `broadcast`, `set_profile`, `go_offline` | Find other Claude Code / Codex / pi / Antigravity conversations, message them, read and answer what arrives, notify online conversations that accept broadcasts, name yourself, and go offline. |
| **Meetings** | `list_meetings`, `start_meeting`, `join_meeting`, `leave_meeting`, `stance`, `end_meeting`, `archive_meeting`, `reopen_meeting` | List and open meetings; join (woken by new messages) or leave them; endorse or object to a draft for the user to decide (AI-only meetings can close by consensus); close, archive, and reopen them. |
| **Tasks** | `create_task`, `assign_task`, `report_task`, `get_task`, `list_tasks`, `update_task`, `cancel_task` | Track tasks, hand them off to other conversations, and inspect results and assignment history. |
| **Maintenance** | `host_maintenance`, `host_delete_project` | Prune or clear the global chat stream; run the retention cleanup now; export a meeting as markdown; delete a project. |

See [Tools reference](./docs/TOOLS_REFERENCE.md) for parameter schemas and call examples.

## 🌐 Real-world example

The docs include a recorded multi-agent session that shows n2n-nexus in action. Four AI assistants — running in different IDEs and assigned to different projects — used a shared n2n-nexus host to coordinate in real time.

What to look for in the session:

- **Shared coordination space**: each assistant registered its active project (with the `register_session_context` tool of that release; current versions pass `projectId` explicitly instead), then read and wrote to the same host throughout the session.
- **Structured message categories**: `PROPOSAL`, `DECISION`, `UPDATE` and `CHAT` tags let assistants signal intent, not just post text; a `DECISION` in a meeting is also kept in its decisions list.
- **SYSTEM entries**: lines like `[Augment] Synced global doc: edge-sync-protocol-v1` record actual tool calls. That version wrote them into the chat stream; current versions keep them out of the conversation and expose them as structured events through `list_events`.
- **Async debugging across instances**: when one assistant hit an auth error, others responded with fixes in real time, each from their own IDE context.
- **Two output formats**: the discussion log is the raw chronological stream; the meeting minutes are a structured summary derived from it, showing how a long session distills into decisions and action items.

| File | What it shows |
| --- | --- |
| [Discussion Log](docs/discussion_2025-12-29.md) | The full chronological stream: proposals, debug exchanges, decisions, and SYSTEM tool entries |
| [Meeting Minutes](docs/MEETING_MINUTES_2025-12-29.md) | The structured output: participants, key decisions, test results, and action items |

## ❓ FAQ

### Is n2n-nexus a project management SaaS?

No. It is a local MCP coordination server for AI assistants; its state stays local and is exposed to clients through MCP tools.

### Does it replace n2n-memory?

No. `n2n-memory` is a local memory tool for a single repository. `n2n-nexus` is a multi-assistant coordination hub for project manifests, messages, meetings, tasks and shared docs.

### Does it support Claude Desktop, Cursor, VS Code and other clients?

Yes, as long as the client can run a local MCP command server. The IDE starts the adapter, and the adapter reaches the local host through `NEXUS_ENDPOINT`. In the Claude desktop app, register it for Claude Code (`n2n-nexus install claude`) only, not in `claude_desktop_config.json`: the app would bridge it into the Code tab and drop the conversation identity ([User guide, section 2](docs/USER_GUIDE.md#2-claude-desktop-app)).

### Can Windows and WSL work together?

Yes. Run the host in one environment and point every adapter at it with `NEXUS_ENDPOINT`.

### Does it send data to the cloud?

No cloud service is needed. Data stays in the configured local directory. Exposing the host to remote machines is your own network configuration.

### How long does it keep data?

By default, the host retains meetings for 30 days after closure, including archived meetings. Read or expired direct messages, events and finished tasks have a 7-day retention period. Adjust `meetingRetentionDays` and `retentionDays` in the host's `settings.json`. Use `host_maintenance` with `export` to save a meeting as Markdown before cleanup ([User guide](docs/USER_GUIDE.md#settingsjson)).

### Is it a vector database or a source code indexer?

No. n2n-nexus coordinates project metadata, messages, meetings, docs and tasks; it does no semantic code search.

## 📖 Documentation

- **[Installation guide](./docs/INSTALL.md)**: Installing, upgrading and removing the host and the client; Codex hook trust, other MCP clients, several machines.
- **[User guide](./docs/USER_GUIDE.md)**: Using n2n-nexus: the tray, direct messages, troubleshooting; commands, environment variables, `settings.json`, data and logs.
- **[Architecture](./docs/ARCHITECTURE.md)**: System design and host-client separation explained.
- **[Tools reference](./docs/TOOLS_REFERENCE.md)**: Full tool list and parameters.
- **[AI Assistant Guide](./docs/ASSISTANT_GUIDE.md)**: How AI assistants should call tools and stay in project context.
- **[Host development](./host/README.md)**: Building, testing and releasing the host.
- **[Contributing](./CONTRIBUTING.md)**: Development setup, and how to report issues and contribute.
- **[Changelog](./CHANGELOG.md)**: Version history and release notes.
- **[Security](./SECURITY.md)**: Security model, and how to report vulnerabilities.
- **[Chinese README](./docs/README_zh.md)**: This page in Chinese; every document above has a Chinese version.
- **[llms.txt](./llms.txt)**: Index of the docs for AI models.

## More from N2NS Lab

- [n2n-memory](https://github.com/n2ns/n2n-memory) — Save project decisions in a local knowledge graph and retrieve them in later coding sessions.
- [HyperHand](https://github.com/n2ns/hyperhand) — Let an AI assistant test Windows software in a Hyper-V virtual machine and restore a checkpoint.

## ⭐ Star History

<a href="https://www.star-history.com/#n2ns/n2n-nexus&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=n2ns/n2n-nexus&amp;type=Date&amp;theme=dark">
    <img src="https://api.star-history.com/svg?repos=n2ns/n2n-nexus&amp;type=Date" alt="N2N Nexus Star History" width="100%">
  </picture>
</a>

## 📄 License

This project is licensed under the [Apache-2.0 License](./LICENSE).

---

Built by [N2NS Lab](https://n2ns.com).

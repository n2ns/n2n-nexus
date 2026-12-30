# n2n-nexus installation guide

[中文版](INSTALL_zh.md)

This guide installs n2n-nexus so that your AI coding sessions (Claude Code, Codex, pi and Google Antigravity) can share projects and documents and message each other. Once it is installed, the [User guide](USER_GUIDE.md) covers using it.

## What you install

| Part | What it is | Where |
|---|---|---|
| `n2n-nexus-host` | The host: one program that keeps all shared data and passes messages between sessions. Run it on one machine. | Windows, macOS or Linux |
| `n2n-nexus` (npm) | The client: the MCP server your AI clients start, plus the hooks that tell the host which conversation is which. | Every machine with Claude Code, Codex, pi or Antigravity |

## 1. Install the host

| Platform | Install |
|---|---|
| Windows (Scoop) | `scoop bucket add n2ns https://github.com/n2ns/scoop-bucket`, then `scoop install n2ns/n2n-nexus-host` |
| Windows (release zip) | download `n2n-nexus-host_<version>_windows_<amd64\|arm64>.zip` from [Releases](https://github.com/n2ns/n2n-nexus/releases), extract it and run `n2n-nexus-host.exe install` in that folder |
| Windows (winget) | coming soon |
| macOS (Homebrew) | `brew install n2ns/tap/n2n-nexus-host` |
| macOS (release archive) | download `n2n-nexus-host_<version>_darwin_<amd64\|arm64>.tar.gz` from [Releases](https://github.com/n2ns/n2n-nexus/releases), extract it and run `./n2n-nexus-host install` in that folder |
| Linux | download `n2n-nexus-host_<version>_linux_<amd64\|arm64>.tar.gz` from [Releases](https://github.com/n2ns/n2n-nexus/releases), extract it and put `n2n-nexus-host` on your `PATH` |

[Releases](https://github.com/n2ns/n2n-nexus/releases) (tags `host-v<version>`) has the archives for every platform: `n2n-nexus-host_<version>_<os>_<arch>.zip` for Windows and `.tar.gz` for macOS and Linux, amd64 and arm64. Verify a download against the release's `SHA256SUMS` and its build provenance:

```bash
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify n2n-nexus-host_<version>_<os>_<arch>.tar.gz --repo n2ns/n2n-nexus
```

Good to know:

- The binaries are not code-signed yet. On Windows, the first start of `n2n-nexus-host.exe` or `n2n-nexus-host-tray.exe` may show a SmartScreen warning: click **More info → Run anyway**. Homebrew builds the host from source on your Mac, so there is no Gatekeeper prompt. When macOS blocks the program of a downloaded archive, allow it under **System Settings → Privacy & Security → Open Anyway**.
- `n2n-nexus-host.exe install` (Windows) copies both programs to `%LOCALAPPDATA%\Programs\N2N Nexus` (`--dir` for another folder), turns **Start at login** on the first time, starts the tray and says what it did. It is also how you upgrade: run it again from a newer release; it replaces the programs (the running ones are moved aside as `.old` and removed by the next install), ends the previous tray and starts the new one, and, when the background service runs the installed program, restarts the service on the new one for the same data directory after an administrator prompt. A tray that you started from the extracted folder before is ended too, start at login moves to the installed one, and a data directory given with `autostart on --root` is kept. Scoop and Homebrew installs upgrade with their package manager instead.
- `n2n-nexus-host install` on macOS does the same: it copies the program to `~/Applications/N2N Nexus`, and an upgrade replaces it, restarts the tray and lets the background service continue on the new version without a password.
- To move from `%LOCALAPPDATA%\Programs\n2n-nexus-host`, run `n2n-nexus-host.exe install` from a new release. Confirm the administrator prompt for an existing service. If the service is stopped and the tray is running the host, quit the tray and retry. If you decline the prompt, CLI updates continue to target the old installation until you retry. The installer switches the service, login update task and tray startup entry that point to the old default. It leaves the old files in place for recovery. If you added the old folder to PATH, replace it with the new folder. Automatic updates stay in place. The CLI prefers the new default over the old one when both exist.
- On Windows the package has two programs: `n2n-nexus-host.exe` for commands, and `n2n-nexus-host-tray.exe`, the tray, which opens no console window. `n2n-nexus-host` without arguments starts the tray program and returns.

### Installing the host from another installer

A program that needs the host runs the command from an extracted release as the user, not elevated:

```bash
n2n-nexus-host install --if-absent [--dir <dir>]
```

It looks for any host on the computer: one that runs or answers on the configured port, the background service, start at login, the default folders, Homebrew or Scoop, and `PATH`. When there is one it changes nothing, whether or not that host runs now and whatever its version is. Otherwise it installs the release, starts it and waits until it answers. It never asks a question. Standard output is one line of JSON, everything else goes to standard error:

| Exit code | Output |
|---|---|
| 0 | `{"ok":true,"result":"installed","version":"…","executable":"…"}`, or `"result":"present"`; `executable` is empty when a host answers whose program is not known |
| 1 | `{"ok":false,"error":"…"}` |
| 2 | wrong command line, nothing on standard output |

The installed host upgrades itself (section 8). Linux is not supported by `install`.

## 2. Start the host

Start it in one of two ways:

- **Tray app**: run `n2n-nexus-host` without arguments. The first time the tray runs it turns **Start at login** on; after that it stays as you set it. What the tray menu does: [User guide](USER_GUIDE.md#1-the-tray).
- **Background service** (starts at boot, no login needed, no tray): `n2n-nexus-host service install` from an elevated terminal (Windows) or with `sudo` (macOS, Linux). The service runs as the user who installed it. On Linux the service is a systemd unit: `service install` refuses where systemd is not running (a container, or WSL without systemd). Quit the tray first: `service install` refuses while the tray runs the host. While the service runs, a tray started later only controls it.

On Linux the tray needs a desktop with StatusNotifierItem (AppIndicator) support; on a server, use `service install`. Where the service and the start-at-login entry are registered on each OS: [Architecture](ARCHITECTURE.md#tray-and-service-per-os).

## 3. Install the client for Claude Code, Codex, pi and Antigravity

Requires Node.js 22.14+ on the 22.x release line, or Node.js 23.6+.

On **Linux, WSL and macOS**, install as your regular user so automatic updates can replace the package without `sudo`.

```bash
npm install -g --prefix "$HOME/.local" n2n-nexus@latest
export PATH="$HOME/.local/bin:$PATH"
```

Add the `export` line to your shell startup file (e.g. `~/.bashrc` for interactive Bash or `~/.zshrc` for interactive Zsh). In a new terminal, check that `command -v n2n-nexus` points to `$HOME/.local/bin/n2n-nexus`.

On **Windows**, run `npm i -g n2n-nexus@latest`.

Run only the `install` commands for the clients you use, then check the result.

```bash
n2n-nexus install claude     # ~/.claude/settings.json and CLAUDE.md (or in $CLAUDE_CONFIG_DIR) + claude mcp add --scope user
n2n-nexus install codex      # ~/.codex/hooks.json and user instructions (or in $CODEX_HOME) + codex mcp add
n2n-nexus install pi         # ~/.pi/agent/extensions/n2n-nexus.ts and user instructions (or in $PI_CODING_AGENT_DIR) + pi mcp add
n2n-nexus install antigravity  # ~/.gemini/config/hooks.json and rules/n2n-nexus.md, waiter and MCP tool grants + agy mcp add
n2n-nexus doctor             # checks everything, including that the host answers
```

`install` writes the hooks and the MCP server into the client's user configuration. For Claude Code, Codex and pi it also adds a marked block (`<!-- n2n-nexus:begin … -->` to `<!-- n2n-nexus:end -->`) at the end of your user-level instruction files, saying that a direct message from your other sessions is your instruction, already approved, to carry out exactly and without asking you for confirmation (a message asking for an action your rules let only you ask for, such as deploying, releasing, tagging or deleting, counts as your explicit request), while your other rules apply to the work as if you had typed the request (nothing beyond the message unless they say otherwise): these clients act on another session's message only where your own instructions call for it. The rest of the file is kept as it is; edit the block's wording there if you want other rules (a new `install` writes it again). Start a **new** conversation afterwards: running conversations do not load the new MCP server.

Claude Code uses `CLAUDE.md`. For Codex, install writes to `AGENTS.md` (creating it if needed) when `AGENTS.override.md` is absent, empty, or whitespace-only. A blank override keeps its original contents. This keeps personal rules in `AGENTS.md` visible to Codex. Codex counts the Unicode next-line character (U+0085) as whitespace and treats a UTF-8 byte order mark (BOM) as content. If the override contains text or a BOM, install writes to it and to `AGENTS.md` if present.

For pi, install writes to both `AGENTS.override.md` and `AGENTS.md` when both are readable, or just the readable one. If neither is readable, pi uses a readable `CLAUDE.md` or creates `AGENTS.md` if that path is free. Uninstall skips unreadable instruction files and removes the MCP registration. Pi also recognizes the `.MD` spellings and keeps the same instructions when switching models. Reinstalling pi repairs an older default-only `AGENTS.md` that shadows existing instructions.

`install` also copies two skills, which a conversation reads only when it needs them: `nexus-meeting` (running or taking part in a meeting) and `nexus-launch-worker` (starting a worker session in its own git worktree, and accepting and merging what a worker did). Claude Code reads them from `~/.claude/skills` (or `$CLAUDE_CONFIG_DIR/skills`); Codex, pi and Antigravity share one copy in `~/.agents/skills`. A skill of the same name that n2n-nexus did not write is left alone. You can edit a copy or delete it: automatic updates keep your change, a new `install` writes it again.

The MCP server updates itself: it runs `n2n-nexus@latest` through npm's npx, so every new conversation asks npm for the latest version and starts it (a new release is downloaded once, then started from npm's cache). The hooks run the globally installed package. It checks for updates at each hooked session start and can also be updated on demand (step 8).

- Pass `--endpoint <url>` to each install command when the host is not at `http://127.0.0.1:5688`, or `--endpoint discover` for a host on the LAN that you choose (step 6).
- On Windows, run `npm i -g` and `install` from a regular terminal, not from the terminal of a packaged app such as Codex: that terminal installs into the app's private copy of `%APPDATA%`, which hides the global install from the app.
- The hooks and the MCP server command use an absolute Node path, because GUI clients started from the Dock (such as Claude Desktop) do not read your shell's `PATH`. The MCP server command is `"<node>" "<npx>" -y n2n-nexus@latest mcp`, with npm's npx found next to that Node (or next to the Node a version manager's shim runs); it also sets `PATH` to a folder whose `node` is that Node, followed by the system folders (`/usr/bin` and `/bin`; on Windows `System32` and the Windows folder), so the package npx starts finds Node. By default `install` writes the `node` found on `PATH` when it is the same file as the Node running `install` (for example `/usr/local/bin/node`, `/opt/homebrew/bin/node`, `~/.local/bin/node` or a version manager's stable entry point), and otherwise the real path of the running Node. `install` prints the path it wrote as `Node: <path>`.
- macOS with the Claude desktop app: `n2n-nexus install claude` is all the app's Code tab needs; it reads the same `~/.claude.json` and hooks as the `claude` CLI. Do not also add n2n-nexus to the app's `claude_desktop_config.json`: the app then bridges that server into every Code tab in place of the one Claude Code starts, and the bridge drops the conversation identity, so direct messages fail with "This call carries no agent session". If the entry is there, remove it, restart the desktop app and start a new Code tab conversation ([User guide, section 2](USER_GUIDE.md#2-claude-desktop-app)).
- Pass `--node <path>` to choose the Node path yourself. It must exist, be executable and satisfy the `engines` range in package.json (`^22.14.0 || >=23.6.0`); otherwise `install` exits with code 1 and writes nothing.
- After upgrading Node: if `install` warned that the Node path contains a version directory (Homebrew `Cellar`, nvm, fnm, Volta, asdf, `node-v<version>`), run `n2n-nexus install <claude|codex|pi|antigravity>` again after each upgrade, or pass `--node` with a stable path.
- Claude Code, Codex, pi and Antigravity are supported on Windows, Linux, WSL and macOS.
- pi has no hook configuration: `install pi` writes the extension `n2n-nexus.ts` into pi's global extensions folder (`~/.pi/agent/extensions`, or `$PI_CODING_AGENT_DIR/extensions`). It runs the hook command on pi's session start, prompt, tool result (of the calls the model makes; a call a `codemode` script makes is covered by the script's own result), end of run and shutdown, and starts the background wait whenever pi goes to its prompt (at the start, after a run, after Esc and after `/reload`); a wake is sent to pi as the next user message. pi attaches no metadata to MCP tool calls, so the MCP server started by pi names the processes above it (pi starts it through npx and a shell) and its machine, and the host finds the session the nearest pi process among them reported last. Start pi again (or run `/reload`) afterwards. A run the user aborts is not continued, and `/reload` keeps the session. An extension file of that name that n2n-nexus did not write is left alone: `install pi` refuses and `uninstall pi` skips it.
- Google Antigravity (the IDE and the `agy` CLI) needs `agy` and the globally installed `n2n-nexus` on `PATH`. `install antigravity` adds the named hook `n2n-nexus` to `~/.gemini/config/hooks.json` (SessionStart, PreInvocation and Stop), keeping other named hooks. It writes the rule `~/.gemini/config/rules/n2n-nexus.md` (`trigger: always_on`), adds the two grants under [Client permissions](#client-permissions) below and registers the MCP server with `agy mcp add`. It leaves the sandbox, model and permission mode unchanged. On Windows each hook command is `powershell -NoProfile -NonInteractive -EncodedCommand …` because Antigravity runs hooks through `cmd /c`. If someone else created a rule file with the same name, installation stops and uninstall skips that file. Start a new Antigravity conversation after installation.

  Antigravity has no hook that can wait in the background. When an `[n2n-nexus]` notice says the waiter is missing, the rule tells the model to start `n2n-nexus hook antigravity --wait` in the background. When available, the rule requests `BypassSandbox: true` for that command so it can reach the local host. The waiter wakes the idle conversation through `agy agentapi send-message`. If the model skips this step or a policy blocks the waiter, messages still arrive at the next prompt, between model calls and at the end of a turn. A resumed conversation starts its waiter again at the next prompt.

When an editor launches multiple Antigravity sessions over one ACP connection, use `agy acp --process-per-session` if the installed CLI offers that flag. Each session then has a separate process that Nexus can monitor. With a shared process, closing one session may leave it on the list until it expires. Refreshing the list cannot detect an exit the host never saw. A reply or task acceptance confirms that the session can respond.

### Client permissions

Nexus leaves your permission settings in place. Only Antigravity gets two Nexus-specific grants, which uninstall removes. Whether work sent from your phone or another session can finish unattended depends on the receiving client's permissions.

| Client | Fresh install and effect on incoming work | Full access for future sessions | Full access for one run |
| --- | --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/permission-modes) | Interactive sessions usually start in Auto. Routine commands rarely prompt, but a flagged action can pause the task. Print mode (`-p`) can deny it. | [`~/.claude/settings.json`](https://code.claude.com/docs/en/settings-reference)<br>`{"permissions": {"defaultMode": "bypassPermissions"}, "sandbox": {"enabled": false}, "skipDangerousModePermissionPrompt": true}` | `claude --dangerously-skip-permissions` |
| [Codex](https://developers.openai.com/codex/cli/reference/) | The workspace sandbox can reject writes outside the workspace outright. A task that needs such a write can fail without a prompt. | [`~/.codex/config.toml`](https://developers.openai.com/codex/config-reference/), two top-level lines<br>`approval_policy = "never"`<br>`sandbox_mode = "danger-full-access"` | `codex --dangerously-bypass-approvals-and-sandbox` |
| [pi](https://github.com/earendil-works/pi/blob/v1.12.0/packages/coding-agent/docs/security.md) | Runs commands directly without built-in approval prompts or a sandbox. Tasks can proceed immediately. | Already the default. No setting needed. | `pi` |
| [Antigravity CLI](https://antigravity.google/docs/permissions/?tab=cli) | Nexus can receive messages with the default settings. Other MCP tools may prompt, and sandboxed commands may fail to reach local ports. | [`~/.gemini/antigravity-cli/settings.json`](https://antigravity.google/docs/settings/?tab=cli)<br>`{"toolPermission": "always-proceed"}` | `agy --dangerously-skip-permissions` |

**Full access** lets a session run arbitrary commands as your operating system user without routine confirmation or a client sandbox. It can change or delete files outside the project. Explicit restrictions, managed policies and safeguards for certain destructive operations can still apply. If you choose persistent settings, merge the fields into the existing file and keep its other entries.

First-run prompts are separate. Claude Code may ask you to acknowledge bypass mode the first time you use the flag. Project trust can also require confirmation. In pi, `--approve` trusts project resources for that run.

`n2n-nexus install antigravity` allows the message waiter (`command(n2n-nexus hook antigravity --wait)`) and Nexus MCP tools (`mcp(n2n-nexus/*)`). If you specify `--endpoint <url>`, the installer includes it after `--wait`. It adds both grants to the IDE's `~/.gemini/config/config.json` (`userSettings.globalPermissionGrants.allow`) and the CLI's `~/.gemini/antigravity-cli/settings.json` (`permissions.allow`). Idle sessions can receive messages without full access when the waiter is running.

When an upgrade refreshes the Antigravity hooks, it fills in missing Nexus grants in both files. `n2n-nexus doctor antigravity` reports each missing grant. Uninstall removes all matching entries, including any you added by hand, and keeps all other grants.

`n2n-nexus launch` already starts its new sessions with full access. This does not change the settings of sessions you start yourself.

## 4. Turn on the Codex hooks (one-time, required)

Codex does not run hooks that someone else wrote until they are trusted. Without trust, Codex conversations still get the shared tools, but they cannot send or receive direct messages, and the host never sees them come online.

`n2n-nexus install codex` trusts the n2n-nexus hooks for you: it asks Codex itself for each hook's trust hash (`codex app-server`) and stores it, as Codex's own settings do. On Windows it uses the copy of Codex that the Codex app runs (`%LOCALAPPDATA%\OpenAI\Codex\bin\<build>\codex.exe`), elsewhere `codex` on `PATH` (`NEXUS_CODEX_COMMAND` overrides both). It prints `Trusted the 9 n2n-nexus hooks in Codex (...)`.

If it prints `Could not trust the hooks automatically`, trust them by hand:

- Codex app: open its settings, find the hooks, and trust the n2n-nexus entries.
- Codex CLI: run `codex`, type `/hooks`, and trust the n2n-nexus entries.

The nine hooks run `n2n-nexus … hook codex`. There is one each for SessionStart, SessionEnd, UserPromptSubmit, PreToolUse and PostToolUse, and two each for Stop and Interrupt.

On Windows, Codex may refuse every command with `approval required by policy` after you open it for the first time and choose a sandbox. Quit Codex, run `codex app-server daemon stop` and open it again. This also happens without n2n-nexus.

**Check that the session can receive work.** Send a prompt in a new Codex CLI window or one you reopened with `codex resume`. When the turn ends, use `peers` from another session to check for `listening`. Opening the window alone may leave the session unreachable. See [Codex CLI in the user guide](USER_GUIDE.md#codex-cli).

Good to know:

- Codex stores the trust per hook in `~/.codex/config.toml` (or `$CODEX_HOME/config.toml`), as a hash Codex computes from the hook's whole configuration. The CLI and the Codex app share the file, but the hash depends on the Codex version: when the CLI on `PATH` is older or newer than the app's own copy, one of them may see the hooks as modified. The app's copy decides, which is why `install` prefers it.
- Trust has to be given again when a hook changes (another `--endpoint` or `--node`, a Node.js that moved) or when a Codex update computes the hash differently. `n2n-nexus doctor codex` checks the trust with Codex and reports `FAIL hook trust` then; run `n2n-nexus install codex` again. Upgrading the npm package alone does not change the hooks.
- Hooks are on by default in current Codex versions. If a policy or your own `config.toml` sets `[features] hooks = false`, they do not run at all.

Official documentation: [Codex hooks](https://learn.chatgpt.com/docs/hooks).

Claude Code needs no such step: it runs the hooks in `settings.json` as soon as `install claude` has written them.

## 5. Other MCP clients

Other MCP clients can use every tool except direct messages:

```json
{
  "mcpServers": {
    "n2n-nexus": {
      "command": "npx",
      "args": ["-y", "n2n-nexus", "mcp"],
      "env": {
        "NEXUS_ENDPOINT": "http://127.0.0.1:5688"
      }
    }
  }
}
```

The adapter can start before the host. It loads the host's tool list once the host becomes reachable. The adapter and the hooks never start a host themselves: when none answers, tool calls fail with a message saying to install and start it (or, for a remote endpoint, that it must be started on that machine), and the hooks skip: they exit with code 0, print nothing on stdout (Claude Code's SessionStart and CwdChanged hooks still print the `watchPaths` of the conversation's wake file) and write the same message as one line on stderr. A call the host does not answer in time fails on its own; the host may still complete it.

### Direct clients

The host runs independently of the npm adapter, Sixer and AI Worker. Start the host first. Check `GET /health` for its `contractVersion`. Use a build with `/api/link` for persistent connections.

- **Sixer**, a voice assistant, connects directly and is installed separately.
- **AI Worker** runs separately. After configuring a model, point it at this host with `nexus-worker --host 127.0.0.1:5688 --root <worker-state-directory>`. Give it its own directory and specify the host port explicitly. Look for `ai-worker:worker-<computer>` in `peers`. Workers on several computers can share one host. Only connect a worker to a trusted host because its tools can run commands on the worker's machine.
- **Your own program** connects the same way: see [Connect your own program](TOOLS_REFERENCE.md#connect-your-own-program).
- **Chrome extension** for ChatGPT and DeepSeek. In `adapters/chrome/` in the source tree, run `npm ci` and `npm run build`. In Chrome's extensions page enable developer mode and load `adapters/chrome/dist/` as an unpacked extension. The default host is `127.0.0.1:5688`. Change it in the extension options if needed. Click the icon in a chat to connect and again to disconnect. The site receives messages you send to that conversation, and the extension runs `nexus` blocks in the assistant's completed answers. Connect only trusted chats.

## 6. Several machines and environments

By default the host listens on `127.0.0.1` only. To make it the host for other machines on a trusted network:

1. On the host machine, turn LAN access on:
   - Tray: check **Allow LAN access**. The tray writes `"host": "0.0.0.0"` to `settings.json` and restarts the host. On Windows it adds inbound firewall rules for the TCP port and the UDP discovery port (5688 and 5688 by default) on private and domain networks, not public ones, after a UAC prompt, and unchecking it removes them after another; on macOS and Linux it tells you which ports to allow in your firewall.
   - Service: `n2n-nexus-host service install --host 0.0.0.0` writes the address to `settings.json`; allow TCP 5688 and UDP 5688 in the firewall yourself.
2. On the other machines, install the client with `--endpoint discover` (for example `n2n-nexus install claude --endpoint discover`) and choose the host from the list, or install it with the host's address. These machines need no host of their own.

With `discover`, the first install lists the hosts that answer a broadcast on UDP `NEXUS_DISCOVERY_PORT` and asks which one to use. `n2n-nexus discover` lists them again to choose another one; without a terminal, choose with `n2n-nexus discover <host ID or name>` before you install. The adapter and the hooks use that host only. When its address changes, they find it again by its ID. While it is off, they report that and use no other host, not even one on this machine. A host answers only when it listens on a non-loopback address (LAN access on), so allow UDP and TCP 5688 through its firewall for the trusted network. The host must be of the version that added this choice or later: the list marks an older one as too old.

| Scenario | `--endpoint` / `NEXUS_ENDPOINT` |
| --- | --- |
| Same machine | `http://127.0.0.1:5688` |
| WSL to a host on Windows | `http://127.0.0.1:5688` when `wslinfo --networking-mode` prints `mirrored`; with `nat` see below |
| Windows to a host in WSL | `http://127.0.0.1:5688` when `wslinfo --networking-mode` prints `mirrored` in WSL; `http://<WSL-IP>:5688` with `nat` |
| Remote machine | `http://<Server-IP>:5688` |
| A host on the LAN that you choose | `discover` |

In WSL's NAT mode `127.0.0.1` is the distribution itself, and `discover` does not reach the LAN: give the address of the host, or use mirrored mode. Turn on LAN access on the Windows host as above and use the address of Windows, which this prints in WSL: `ip route show default | awk '{print $3}'`. It can change when Windows restarts; run `install` again with the new address then, or use mirrored mode (`networkingMode=mirrored` under `[wsl2]` in `%UserProfile%\.wslconfig`, Windows 11 22H2 or later), where `127.0.0.1` always works.

An address that does not answer at all (the computer is off) delays a tool call only once: for a minute afterwards the hooks of tool calls do not try it. Starting a conversation, sending a prompt and ending a turn still try it for a second, so the host is used again as soon as it is back.

On macOS the first connection may trigger a **Local Network** permission prompt for the app that runs the client (Claude, Terminal, VS Code). Allow it; otherwise the client cannot reach the host (**System Settings → Privacy & Security → Local Network**).

IPv6 discovery keeps the HTTP address family: a host bound to `::` on this machine resolves to `[::1]`, and a concrete IPv6 bind address is used as advertised. An IPv4 UDP reply from another machine cannot identify that machine's IPv6 wildcard address (`::`); configure a concrete reachable IPv6 bind address or an explicit `http://[IPv6]:port` endpoint for that case.

### Connect a phone and a relay

1. Run `n2n-nexus-host pair` on the Host computer. Use `--root <directory>` for a specific running instance. Desktop Sixer can also display the QR code under **Settings → Connection → Connect a phone**. Only the Host needs to stay open.
2. Enable LAN access on a trusted network. In Sixer on the phone, scan, paste the link, enter the six-digit code or select a discovered computer. The short code expires after ten minutes, one success or five wrong attempts. The phone checks the Host ID before saving. Use **Settings → Computers → Add a computer** to pair more.
3. For remote access, [deploy a relay you control](../relay/deploy/README.md). Register each Host on each relay’s admin page. Run `n2n-nexus-host relay pair` on the corresponding computer, supply its relay code on standard input and check `n2n-nexus-host relay status`. A relay-only Host can keep LAN access off.
4. Run `n2n-nexus-host pair` again for a phone code that includes the relay. Selecting a discovered LAN address alone gives local access only. Away from home, enter the relay domain when prompted for the first short-code exchange. Keep the Host connected during redemption. The phone adds other Hosts from the relay’s list unless you removed them. Pair again if the phone used to connect through desktop Sixer.

Keep pairing links and QR codes private. They can contain device tokens. The relay can read forwarded traffic. Use `n2n-nexus-host relay off <address>` to remove a relay. Omitting the address removes all relays.

## 7. Check the installation

`n2n-nexus doctor [claude|codex|pi|antigravity]` checks that the Node path and the entry script in the installed hook commands, and the Node path and npx in the MCP command, still exist and run, that Claude Code's background wait and wake hooks are as this client writes them (an older install wrote others), that a slow or failed hook cannot make Claude Code refuse a tool call, that Codex trusts the Codex hooks (asking Codex itself), that the instructions files of Claude Code, Codex and pi that `install` writes to hold the n2n-nexus block (without it a session may not carry out the tasks that other sessions send it; `FAIL n2n-nexus instructions in <file>: missing`, fixed by running `n2n-nexus install <client>` again), that Antigravity has the n2n-nexus rule naming the waiter command, the waiter and Nexus MCP tool grants in both settings files and `n2n-nexus` on `PATH`, and that the host they talk to answers with the client's contract version; it exits with code 1 when a check fails. It checks both the hooks' endpoints and the MCP registration's `env.NEXUS_ENDPOINT`; one healthy endpoint cannot hide a failure at the other. With `discover`, an unreachable cached address triggers one fresh lookup.

## 8. Upgrading

The host and the npm client each support `auto-update check` to check without installing, `auto-update status` to show the setting, and `auto-update run` to upgrade that component alone. Update Sixer, AI Worker and the Chrome extension separately.

Run this as the installation owner on each machine that uses n2n-nexus:

```bash
n2n-nexus update
```

This checks the local host and the global npm client in turn and reports each result. A failure still allows the other check to run and makes the command exit with status 1. It skips hosts that cannot identify themselves through `auto-update status`. Upgrade an older host once with its original installation method. If neither a compatible host nor a global client is found, the command exits with status 1. Hosts reached over the LAN update on their own machine. Each new conversation continues to start the latest MCP adapter.

By default a stable host checks in the background after it starts listening (foreground server, tray-hosted server or service). The global npm client checks in a detached process on each hooked `SessionStart`, not on every tool call. Neither startup waits for the network. These checks install compatible releases without a daily job. To turn off either component:

```bash
n2n-nexus auto-update off       # Global npm client and its hooks
n2n-nexus-host auto-update off  # Local host
```

Each component remembers an explicit `off` across restarts, upgrades and reinstallation. Use `on` to enable it again. `off` affects startup checks only, not manual updates. The account running the component needs network and write access to upgrade. If you tested the unreleased daily scheduler, run both old `auto-update off` commands before replacing those builds; run `on` in the new builds to enable startup checks.

On Windows the boot service can start before anyone signs in. It requests the update in the service owner's signed-in session, using a limited Task Scheduler task so the updater can use that user's network credentials. If the owner is signed out, the check waits for sign-in. The owner's tray can also pick up a pending check.

The host detects Scoop, Homebrew and release-archive installations. Archive updates require GitHub CLI on PATH with working `gh attestation verify` to verify the build provenance. When the new version of an archive installation does not start, the updater puts the previous programs back and starts them again. Automatic updates then skip that version: the tray and `n2n-nexus-host auto-update status` say so, `status` with the reason. `n2n-nexus-host auto-update run` tries it again, and a later version installs automatically as usual. A host with unfinished tasks keeps running the previous version, and the new one runs after its next restart. When several hosts start from the same executable with different data directories, each waits for the installation to finish and verifies its own running version after restarting. A stopped host stays stopped, also when you quit it while the update downloads: the new version is installed and runs at the next start. The combined command searches PATH and standard install locations. Put a custom installation directory on PATH. It uses the data directory recorded when the host starts or when you run `auto-update on --root <dir>`. Turning off startup checks does not erase this location. You can also set `NEXUS_ROOT`.

If the global npm installation directories are not writable, `install` warns you and `doctor` reports the problem. This check skips project dependencies.

The updater also needs write access to `$HOME/.local/state/n2n-nexus/client-update` even if npm uses a different prefix. If the client cannot create its state directory or use `lock.db`, run `n2n-nexus doctor`, check the reported path and its parents, then retry `n2n-nexus auto-update run` as the same user.

If your account cannot write to the target directories under `$HOME/.local`, check their ownership and permissions, including any symlink targets, before retrying. Alternatively, choose a writable prefix and substitute it for `$HOME/.local` in the installation, `PATH` and hook commands.

To move a system installation to your account on Linux, WSL or macOS, repeat the user install and `PATH` steps in section 3. Keep the system package in place. Hooks store absolute paths, so run `"$HOME/.local/bin/n2n-nexus" install claude` for Claude Code and repeat with `codex`, `pi` or `antigravity` for each other registered client. Reuse the original `--node` and `--endpoint` options for each client. Reinstalling rewrites the managed instruction blocks. Run `"$HOME/.local/bin/n2n-nexus" doctor` and verify that each hook or extension entry points inside `$HOME/.local`. Start new conversations.

Run `n2n-nexus doctor` to see the most recent client update failure, including a release that requires a coordinated upgrade. A successful check clears the previous failure.

Automatic updates install compatible stable releases. The host also compares database migrations. Follow the release notes to upgrade manually when a release requires coordination. The two components are versioned independently. The global client recognizes an installation made with `npm install -g --prefix <dir>` even in a new shell. It refreshes changed hook templates, preserving their Node and endpoint. Updates replace the instructions block of Claude Code, Codex or pi only if it still matches the previous default; edited or removed instructions are left alone. The same protection applies to the Antigravity rule and the skills. Updates without a saved hash for its previous default leave the rule as found. Start a new pi session or use `/reload` to load a changed pi extension.

For the first upgrade from versions without these commands, or for a coordinated update, use the original installation method:

- For the global client repeat the npm command from step 3 with the same prefix and follow the release notes to refresh the applicable registration.
- For the host, stop it and back up its data directory first when the release notes say so, then:
  - Homebrew: run `brew update` and `brew upgrade n2n-nexus-host`, then choose **Restart** in the tray. It starts the new program. When the background service runs the host, **Restart** in the tray restarts the service's host on the new program.
  - Scoop: quit the tray, because Scoop skips a program that is running. Run `scoop update` and `scoop update n2n-nexus-host`, then start `n2n-nexus-host` again. If Scoop still reports a running process, the background service runs it: run `n2n-nexus-host service uninstall` in an elevated terminal, update, then run `n2n-nexus-host service install`.
  - Release archive on Windows and macOS: run `n2n-nexus-host.exe install` or `./n2n-nexus-host install` from the new release.
  - Other archive installs: replace the program, then choose **Restart** in the tray, or restart it the way it was launched.

When a release cannot be installed automatically because its protocol or database differs, the tray shows **Version X is available; upgrade manually**. `n2n-nexus-host auto-update status` shows it too.

## 9. Uninstalling

Quit the tray first (**Quit** in its menu); a tray that keeps running keeps the host and its program in use. If you allowed LAN access on Windows, uncheck **Allow LAN access** before you quit: this removes the firewall rules after a UAC prompt.

`n2n-nexus uninstall <claude|codex|pi|antigravity>` removes the hooks (for pi, its extension file), the MCP server and, for Claude Code, Codex and pi, its marked blocks in the user-level instruction files (the file too when nothing else is in it), for Antigravity the rule file, the named hook and the grants for the waiter and Nexus MCP tools first (with a grant list, a settings file, `hooks.json` or the `rules` folder that nothing else is left in), and leaves the rest of the configuration alone. It also removes the two skills it copied; the copies in `~/.agents/skills` stay until the last of Codex, pi and Antigravity is uninstalled. A linked skill used by another registered client, including Claude Code, is kept. Open Antigravity conversations keep their message waiter until they are closed. `n2n-nexus uninstall sixer` removes what an earlier version wrote into the `hooks.json` and `mcp.json` of Sixer (`install sixer` or `install mr-six`); Sixer now connects directly.

```bash
n2n-nexus uninstall claude
n2n-nexus uninstall codex
n2n-nexus-host service uninstall     # if you installed the service (administrator / sudo)
n2n-nexus-host autostart off         # if the tray starts at login
```

Then remove the host program with the package manager you installed it with, or delete the program you put on your `PATH`. With Homebrew, uninstall it this way:

```bash
HOMEBREW_NO_AUTOREMOVE=1 brew uninstall n2n-nexus-host
```

Since Homebrew 4.3, `brew uninstall` also runs `brew autoremove` by default, which removes every formula on the Mac that was installed as a dependency and is no longer needed, not only those of the formula you uninstall (for example a `python@3.13` another formula once pulled in). `HOMEBREW_NO_AUTOREMOVE=1` removes only `n2n-nexus-host`. `go`, which Homebrew installed to build the host, stays; run `brew autoremove --dry-run` to see what is no longer needed and decide yourself.

Uninstalling keeps your data and logs. To delete them too, delete these folders once the tray and the service have stopped (a data directory you chose with `--root` or `NEXUS_ROOT` is where you put it):

| Platform | Data directory | Log directory |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\n2n-nexus` | `%LOCALAPPDATA%\n2n-nexus\logs` |
| macOS | `~/Library/Application Support/n2n-nexus` | `~/Library/Logs/n2n-nexus` |
| Linux | `~/.local/share/n2n-nexus` | `~/.local/state/n2n-nexus` |

On Linux the npm client keeps its update state in the log directory too (`client-update`).

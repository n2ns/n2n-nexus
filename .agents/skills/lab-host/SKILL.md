---
name: lab-host
description: A test Host for as long as a test takes, apart from the user's own. Start it, make a pairing code for a phone, put another version on it, open a test session with a name, read its window, send a sentence the way a phone does, trace who sent what and whether it arrived, set one up on a Mac, and delete all of it. Use it for a test that must not run on the user's own Host, such as one of a changed Host (临时测试 Host、配对码、开测试会话、代替手机送话、查消息收没收到). Not for the user's own Host.
---

# A test Host for one test

The phones and the apps stay on the user's own Host at port 5688, and what works there is tested there. Start one of these only for what that Host must not take part in, such as a changed Host, and end it with `down` when the test is over. It listens to the whole local network at a free port, which `status` shows. Its directory is what `~/.local/state/nexus-lab` leads to; there is one at a time.

```bash
cd <n2n-nexus>/.agents/skills/lab-host/scripts
./lab-host up [commit]
./lab-host status
./lab-host pair <file> [--usb]
./lab-host start
./lab-host down
./lab-host update [commit]
./lab-host session <window> <claude|codex>
./lab-host window <window> [lines above the screen]
./lab-host reopen <window>
./lab-host close <window>
./lab-host say [--relay <address>] <window|session ID> <text>
./lab-host approvals
./lab-host approve <ID|last> <JSON>
./lab-host trace [--text] [ID]
./lab-host mac up <ssh name> [commit]
./lab-host mac pair <ssh name> <file>
./lab-host mac down <ssh name>
```

Whatever happens on this Host comes up on every phone that is connected with it: an approval covers the page that is being tested, the end of a turn is read out, an update cuts the connection. So `update`, `session`, `reopen`, `close`, `say` and `approve` first ask who uses a phone (`hold.sh who` and `iphone.sh who`). When another session does, they print who it is and do nothing. The session that has the phone can run them. Before you type into a window or start something else that asks for an approval, look at `hold.sh who` yourself.

## The Host

- `up` builds a commit, by default the local `main`, in a new directory and starts it. It is on no relay: for a test away from home, pair it with `relay pair` of `./host`, and revoke it there afterwards.
- `down` ends the Host, its windows and everything else that runs from the directory, and deletes it. It cannot take the Host off a phone that was paired with it: do that on the phone.
- `status`: the version, the address it listens at, the relays in their order, where a pairing code leads to and the sessions with their window, title and ID. Look at it before a test. When the relay of the pairing code is not a public address, a phone cannot connect away from home.
- `pair` writes the pairing link into a file that only you can read and does not print it, because it has a token. Hand the file on by its path and delete it when the phone has the code. `--usb` adds the address that a phone reaches through `adb reverse tcp:<port> tcp:<port>`.
- `start` is for after a restart of the computer. It does nothing when the Host runs.
- `update` builds a commit, by default the local `main`, and puts it on the Host and all windows. The Host is away for a few seconds; data, pairings and sign-ins stay. An open session uses the new client after `reopen`.
- Never run `./host` in the directory without arguments, not even to see its help: it starts as a tray program and registers itself to start at sign-in. Its commands are in `./host --help`.

## Sessions

- `session` opens Claude Code or Codex in a home directory of its own with the name of the window as its title, so that you find it in the list of the phone. It has only the rules that `n2n-nexus install` writes and uses the user's sign-in through a link. When it asks for a sign-in, stop and tell the user. It has no Antigravity, which asks for a sign-in in every new window.
- `window` prints the screen. To type into it: `tmux -S <directory>/<window>/tmux.sock attach`, leave with Ctrl+B and D.
- `close` ends the session and deletes its directory. Close what you opened, never the windows of others.

## In place of a phone

- `say` sends a sentence and waits for the turn that it leads to, up to 150 seconds. `--relay wss://...` goes the way of a phone away from home; the addresses are in `status`.
- For an approval, switch the window to manual mode with Shift+Tab. `approvals` prints what waits until you stop it, `approve last '{"allow":true}'` answers. A question of Codex is answered with `say`.
- `trace` says who sent what to whom, when it was shown and read, and which message answers which. Without an ID it lists the last 20 messages. The ID is that of a message (its start is enough), a task or a meeting; a meeting shows its drafts, the stances and the DECISION. The texts appear only with `--text`.

## Another computer

- `mac up` sets up a Host with one Codex session in `~/nexus-lab` on a Mac, `mac down` ends it and deletes all of it. Ask whether anyone still needs it before `down`.
- Put a test directory on Windows only where you can delete it yourself, such as the temporary directory of the user: create an empty one and delete it before you use the place.

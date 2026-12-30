---
name: lab-host
description: The shared test Host that phones and test sessions connect to. See how it is now, make a pairing code for a phone, put a new version on it, open a test session with a name, read its window, send a sentence the way a phone does, trace who sent what and whether it arrived, and set up a second one on a Mac. Use it for every test that needs a running Host (测试 Host、配对码、开测试会话、代替手机送话、查消息收没收到). Not for the user's own Host.
---

# The shared test Host

It listens to the whole local network at port 15940 and is connected to the relays. It stays on: several sessions and phones use it at the same time, so nobody stops it or clears its data. Its directory is what `~/.local/state/nexus-lab` leads to.

```bash
cd <n2n-nexus>/.agents/skills/lab-host/scripts
./lab-host status
./lab-host pair <file> [--usb]
```

- `status`: the version, the address it listens at, the relays in their order, where a pairing code leads to and the sessions with their window, title and ID. Look at it before a test. When the first address of a relay is not public, a phone cannot connect away from home.
- `pair` writes the pairing link into a file that only you can read and does not print it, because it has a token. Hand the file on by its path and delete it when the phone has the code. `--usb` adds the address that a phone reaches through `adb reverse tcp:15940 tcp:15940`.

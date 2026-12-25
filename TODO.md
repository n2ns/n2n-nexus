# Nexus Project TODO List

## Backlog

### Near-term
- [ ] Leads dispatch with tasks by default: steps 1–5 of [docs/plans/task-dispatch-by-default.md](docs/plans/task-dispatch-by-default.md) shipped in 0.18.0; its real-client run (section 3) is still to do
- [ ] A running MCP adapter keeps its tool list across a host upgrade — it refetches the list only when a call finds the host down or a tool gone, so after the host was upgraded to 0.18.0 between calls, Claude Code conversations started before it validated the new `peers` result (`hint`, `tasks`) against the old output schema and refused it (seen in 3 of 3 running Claude Code conversations on 2026-12-14; pi, Codex and Antigravity accepted the result). Proposed: the adapter notices a changed host version or tool list and sends the tool list change
- [ ] `n2n-nexus doctor` reports a stale cached `discover` endpoint as an unreachable host instead of looking the host up again (seen on 2026-12-14 after the host machine's LAN address changed)
- [ ] winget: N2NS.n2n-nexus-host 0.19.1 is submitted as microsoft/winget-pkgs#511740 (2026-12-20). The earlier PR, microsoft/winget-pkgs#460226 (first as 0.9.0, last updated to 0.18.0 on 2026-12-14), passed validation (Validation-Completed) and still waits for a moderator's approval; the CLA is agreed. Once one is merged, change "coming soon" in docs/INSTALL.md / docs/INSTALL_zh.md to `winget install N2NS.n2n-nexus-host`, and submit later versions from the `winget-manifests.zip` of each release
- [ ] Confirm the detached standby wait and the `FileChanged` wake (see Unreleased in CHANGELOG.md) in the VS Code extension's own window: a resumed voice conversation answers its first prompt, and a conversation is woken after an interrupt. Tested on 2026-12-25 with a test host and the extension's program run from a script: idle, after an interrupt, after a directory change, and in a voice conversation
- [ ] Codex messages left waiting after Codex restarts — the background wait ends with the Codex app and `codex queue` only starts a turn for a conversation loaded in the app, so messages wait until the user prompts that conversation; consider a per-machine waker that loads the conversation through the app-server
- [ ] Hide Codex background sessions (e.g. `codex@memories`) from peers and the SessionStart introduction; they never answer
- [ ] Tell automatic turns apart from user prompts by content instead of the one-minute window (see ARCHITECTURE known limits)
- [ ] Check whether Codex restarts the stdio adapter repeatedly when a chat opens (the HTTP probe saw a dozen short connections per chat) and whether the host sees instances flapping
- [ ] Consider showing Codex `client_type` (desktop app / CLI) from `_meta["x-codex-turn-metadata"]` in peers; store only that field
- [ ] Do not disturb while a question waits for the user — when a session has asked its user a question (numbered choices) and the user has not answered, a direct message, a finished sub-agent or another wake starts a new turn, and that turn writes a report or repeats the question in the chat, burying the question. Proposed: a session marks itself as waiting for its user (e.g. a `set_profile` field, or set by the hooks when a turn ends on a question); while it is set the host does not wake it, the messages stay unread and arrive with the user's next prompt, and peers shows the state so senders know the answer will wait. Requested by the user on 2026-11-26.
- [ ] Meetings, from the feedback of the sessions in meetings 20261028195736-n2n-nexus-jseh and 20261028212543-n2n-nexus-dac6, not covered by the user-seat plan ([docs/plans/human-seat-meetings.md](docs/plans/human-seat-meetings.md)) (to be discussed, nothing decided):
  - Sessions do not learn that a meeting started unless invited; proposed: tell every online session (without waking it) when a meeting starts.
  - `join_meeting` refuses a closed meeting; proposed: say in the error that `read_messages(meetingId)` reads it.
  - The notes of endorsements reach only the draft's author; proposed: show them in the `stance` result and in `list_meetings`.
  - A participant's position is spread over several messages that retract each other; proposed: show each member's latest stance and the open objections in one place.
  - Rounds instead of free posting: the chair opens a round, each member has one post in it, and the posts are released together when the round ends; free chat stays for small discussions.
  - A revised draft records which draft it replaces and shows the changed paragraphs; endorsements of unchanged parts carry over.
  - Messages addressed to members (`to` or @name): only those named are woken, the others see them at their next tool call.
  - At the end of a meeting, a markdown document of the topics, positions, decisions and open questions for the user, merged with the manual meeting export.
  - Show what a meeting cost, so the user can tell what is worth a meeting: `list_meetings` already shows the messages (`messageCount`), the wakes (per meeting and per member) and `startTime` / `endTime`; the reads and the duration as one figure are still missing.

### Future
- [ ] Code signing for the Go host binaries — the first releases ship unsigned (Windows SmartScreen / Defender warnings; macOS avoided with a Homebrew formula built from source). Windows: apply for free open-source signing at SignPath.io (n2n-nexus is Apache-2.0), or buy a Certum open-source code signing certificate; macOS notarization needs the Apple Developer Program ($99/year). Signing adds one release step and changes nothing else
- [ ] Authentication layer — API key for host access (production deployments)
- [ ] Cross-machine live sync — host-to-host bridge (beyond baseline scope)
- [ ] IDE sidebar integration — optional SSE endpoint for real-time message display
- [ ] Streaming task progress — periodic progress notifications

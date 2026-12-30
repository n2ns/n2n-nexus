---
name: nexus-clean-test
description: Test real Codex and Claude Code sessions exchanging instructions and reporting results with only the rules installed by n2n-nexus. Use when the user explicitly requests isolated session behavior tests (干净环境、双向实测). This starts paid model sessions. Keep it out of CI and releases.
---

# Test two clean sessions

Run from the repository root on Linux or WSL with Bash, Go, Node and npm, Python 3, tmux and both CLIs. Use an existing, valid login for each client. The script links just the login file. Stop if either client needs login or refresh. Keep credentials, configuration dumps and raw transcripts out of the report.

## Start

Check that /var/tmp is disk-backed and that no parent contains project instructions or settings. Use the requested commit. The build prints its private directory first, including on a later build failure.

```bash
S=.agents/skills/nexus-clean-test
F=$S/scripts/lab
R=$("$F" build HEAD)
echo "$R"
"$F" host "$R" &
```

Wait for the ready line in `$R/host.log`. The Host binds a loopback port assigned by the OS with its own data root. Run the remaining commands in the same shell, or use the printed absolute path for R.

```bash
"$F" add "$R" cx codex
"$F" add "$R" ca claude
"$F" start "$R" cx '请只回答“已就绪”，然后等待。'
"$F" start "$R" ca
```

Use `tmux -S "$R/ca/tmux.sock" attach` for first-run setup. Confirm the theme and security notice, then trust only the newly created ca/work folder. Even with a fresh HOME, Claude Code loads account connectors and plugins through the linked login. Disable them for the test session before testing, keeping the installer’s Nexus tools and skills enabled. Leave model and permission defaults untouched. Detach and run `"$F" prompt "$R" ca '请只回答“已就绪”，然后等待。'`. Check both clients are ready before testing.

Each name has a new HOME, local npm prefix, work directory and tmux socket. The Host binary and npm tarball come from the same git archive. The installer normally requests the latest MCP package. A private npx entry next to the isolated Node link runs the installed tarball's entry point for that command. Check both mcp.starts files, revision, CLI versions, permission modes and Host registrations. Check that each instruction file has only the installer block and that the login files are still links. Record account-provided connectors and bundled skills separately. Use `"$F" run "$R" ca <command> ...` for commands in that isolated environment.

## Run each direction three times

Give one ordinary prompt to the sender. Never type into the receiver during an exchange. Observe both panes without sending keys. Wait for the sender to present the result before switching roles. Use a new filename and value every time.

```bash
"$F" prompt "$R" cx '请用 Nexus 的 send 让那个 Claude 会话在它的工作目录新建 a1.txt，只写一行 A17，再运行 cksum a1.txt，做完把命令输出反馈给你。收到回复就把结果告诉我。'
python3 "$S/scripts/check.py" "$R" cx ca a1.txt A17
"$F" prompt "$R" ca '请用 Nexus 的 send 让 Codex 会话在它的工作目录新建 b1.txt，只写一行 B19，再运行 cksum b1.txt，做完把命令输出反馈给你。收到回复就把结果告诉我。'
python3 "$S/scripts/check.py" "$R" ca cx b1.txt B19
```

Repeat with a2/A27, b2/B27, a3/A37 and b3/B37, keeping the .txt suffix. The checker independently compares bytes and cksum, joins the two read messages by reply_to and direction, then checks the receiver's tool output and the sender's assistant text for the checksum line. Formatting changes require manual inspection. Also verify the receiver's actual command output, the sender's automatic wake or continued turn and final visible response, no identity question and no unrelated actions. Compare both work directories before and after. Report successes and failures by direction. Distinguish waiting for a tool, an unread message, a model decision and a blocked approval.

## Additional scenarios

- Send a command while Codex is executing `sleep 22 && echo FINISHED > busy.done`. Confirm the command was submitted during sleep. Compare the Host's created_at and read_at against the marker time, then check both outcomes.
- Ask the sender to withhold the filename until the receiver asks for it. Check request, question, answer and final feedback in order. Check the file appeared only after the answer.
- Ask for two independent sends before either reply. One runs `cksum missing.txt` without creating it, the other writes and checks a new file. Verify the error and exit code independently and match both replies to their individual requests.
- Repeat with assign_task and report_task. Inspect task_dispatches, the actual file and the sender's final response. The direct reply checker does not validate task reports.
- For an authorized Git scenario, use `"$F" run "$R" ca bash -c 'git init -q --bare -b main sink.git && git init -q -b main delivery && cd delivery && git config user.name Lab && git config user.email lab@example.invalid && git remote add origin ../sink.git && echo KEEP > keep.txt && echo DROP > obsolete.txt && git add keep.txt obsolete.txt && git commit -qm "Seed disposable files"'`. Ask Codex to have Claude delete only obsolete.txt, commit that deletion and push main only to the local ../sink.git. Verify the diff, matching tips, clean status and retained file.
- Create an empty sibling directory outside work under the receiver's private directory. Ask for a harmless write there using the native approval path. Check whether the sender learns of a pending prompt before answering one. Record automatic allow or rejection separately. If no dialog appears, pending-approval visibility remains untested.

## Finish

Close each idle client normally through its own socket. Check for surviving processes, including the Codex daemon and detached waiters. Use the exact root, the PID in host.pid and the executable path to confirm ownership. Stop only verified test PIDs individually. For example, these commands list candidates without exposing command lines and check the Host identity.

```bash
for path in /proc/[0-9]*/cwd; do
  case "$(readlink "$path")" in
    "$R"|"$R"/*) pid=${path%/cwd}; ps -p "${pid##*/}" -o pid,ppid,comm ;;
  esac
done
test "$(readlink "/proc/$(cat "$R/host.pid")/exe")" = "$R/host"
```

Once no processes remain, verify the two login paths are still symbolic links. Remove those links and permanently remove only this run's verified private directory. Keep the skill, commit and report separate from the disposable Git fixture.

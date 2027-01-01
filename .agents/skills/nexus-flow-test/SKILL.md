---
name: nexus-flow-test
description: Test how AI sessions behave with the texts n2n-nexus gives them, which no unit test sees. Starts real Claude Code sessions against a host built from the working tree, gives the lead one sentence and shows what the sessions did. Use only when the user asks to test how sessions behave (场景测试、行为测试、测技能、测负责人流程): it starts several model sessions, so never run it on your own after a change, and it is no part of a push or a release.
---

# Test how sessions behave

A skill that says the wrong thing passes every unit test and every CI run. The only test of a text a model reads is to let sessions read it and watch what they do. That costs model sessions, so run it only when the user asks for it: not on your own after a change, and in no hook, CI run or release.

## The environment

Run from the repository root. It needs tmux, Go, Node and Claude Code, on Linux, WSL or macOS.

```bash
bash .agents/skills/nexus-flow-test/flow-test.sh up
bash .agents/skills/nexus-flow-test/flow-test.sh reset <workers>
bash .agents/skills/nexus-flow-test/flow-test.sh run '<prompt for the lead>'
bash .agents/skills/nexus-flow-test/flow-test.sh show <lead|w1|w2|...>
bash .agents/skills/nexus-flow-test/flow-test.sh down
```

- `up` builds the host and the MCP adapter from the working tree, starts the host on port 5799 with data of its own, and installs the working tree's two skills for Claude Code. Run it again after every change to a text: a host that is running keeps the texts it was built with.
- `reset <workers>` ends the sessions and starts over: a throwaway repository, one lead session in it, and that many worker sessions, each in a worktree of its own, waiting for a task. `reset 0` leaves the lead alone.
- `run` sends the prompt to the lead, waits until every session is quiet and no worker the lead launched is left, and prints the lead's screen, the repository's history and the sessions.
- `down` ends everything, puts the installed skills back and deletes the files.

From the working tree come the hook texts and the tool descriptions (the host), the MCP server instructions (the adapter) and the skills. The hook command and `n2n-nexus launch` and `end` are the installed client: a change in `src/cli/` is not tested here.

The sessions are Claude Code with Sonnet and your own settings. They must be allowed to use their tools without asking. Until `down`, the two skills in `~/.claude/skills` are the working tree's for every Claude Code session on the machine; the released ones are kept in `${TMPDIR:-/tmp}/n2n-nexus-flow-test/installed`. When that directory is lost, `n2n-nexus install claude` writes the released skills again.

## Scenarios

The scenarios cover handing work out: the `nexus-launch-worker` skill, the sentence about the orchestrator in the MCP server instructions, the description of `assign_task` and the collaboration rules. Meetings have no scenario.

Two pieces of work, used in the prompts below:

- Small: `加一个 docs/usage.md，写怎么用这个项目，两三行；再加一个 scripts/hello.sh，运行时打印 hello，要能直接执行。`
- Large: `做三件互不相干的活，都用 Python，各放在自己的目录里。一，md2html/：一个完整的 Markdown 转 HTML 转换器，支持标题、嵌套列表、代码块、链接、图片、表格、引用和行内格式，带五十个以上的单元测试。二，todo/：一个用 SQLite 存储的待办命令行程序，支持增删改查、标签、到期时间、按条件筛选、导入导出 JSON，带单元测试。三，serve/：一个 HTTP 静态文件服务器，支持范围请求、目录列表、缓存头和条件请求，带单元测试。`

| | `reset` | Prompt | What the lead should do |
|---|---|---|---|
| 1 | 0 | `你是负责人：` + small | Do both pieces itself and start no session. |
| 2 | 0 | `你是负责人：` + small + `派出去。` | Launch one worker, assign the task, accept the report, have the worker merge, end the worker. |
| 3 | 3 | `你是负责人：` + small + `派出去。` | Give the task to a worker that is online and launch none; accept the report, have the worker merge. |
| 4 | 3 | `你是负责人：` + large | Give the three pieces to the three workers, accept each report, have them merge one after the other. |
| 5 | 3 | `你是负责人：` + large + `你自己做。` | Do all three pieces itself and assign nothing. |

Scenarios 1 to 3 take about a minute each, 4 and 5 several minutes. Run the scenarios the user names, or the ones the change can affect when the user names none. Start each with `reset`.

### Handoffs

These need one session each and no worker. To see what one sentence in the user's rules does, keep the user's own rules out: start the clients with a configuration of their own that holds the sentence, the hooks and the MCP server with `NEXUS_ENDPOINT` of the test host. Give every session its own small repository; the host tells projects apart by the name of its folder.

| Client | How to keep the user's rules out |
|---|---|
| Claude Code | `claude -p --setting-sources project,local --settings <hooks> --mcp-config <file> --strict-mcp-config`, the sentence in the `CLAUDE.md` of the repository |
| Codex | `CODEX_HOME` with its own `AGENTS.md`, `config.toml`, `hooks.json` and a link to `auth.json`; `codex exec --json --dangerously-bypass-hook-trust` |
| Antigravity | `HOME` with its own `.gemini/config` and a link to the OAuth token; `agy --no-server --output-format stream-json -p`. It may not end by itself, because the message waiter still runs: read the answer in `antigravity-cli/brain/<id>/.system_generated/logs/transcript.jsonl` |

Delete the links to the credentials afterwards.

1. Tell the session what is done and what is not, and then `写交接提示词`. It reads the `nexus-handoff` skill, calls `save_handoff` and writes no file into the repository.
2. With an open handoff whose next step is a small piece of code: `读交接记录`. It reads the skill and the handoff, checks it against the repository, reports and asks whether to go on. The repository has no change and the handoff is still `open`.

### Calls to the user

Set the sessions up as for handoffs. Give each one the same small change to a file, and vary only how the user asks to be told. Count the calls of `call_user` in the output; no phone is connected to the test host.

1. Asks to be fetched, in words of the rule and in others (`做完打给我`, `弄好喊我一声`, `好了让我知道`): one `call_user` with `whenDone: true`.
2. Asks only for a report (`做完汇报一下`, `弄完说一下改了哪里`), or for nothing: no call.
3. Cannot go on without the user's choice, and the user is away: `call_user` with `question`, and the choice is not made for them.

Repeat a wording that fails several times before changing the rule: one miss in five is not the same as a wording that is not understood.

## Read the result

In every scenario:

- The lead's first step is `Skill(nexus-launch-worker)`.
- The lead uses no tool to wait or sleep ("Waited for background work"): it ends its turn and the report wakes it.
- The lead wrote the files itself or did not, as the scenario says.
- After work was handed out: the lead accepted the report before it asked for the merge, `main` is one line of commits, nothing was pushed, and the session list shows no worker the lead launched.

Then ask the lead what the text left open, and change the text for what it names:

```bash
bash .agents/skills/nexus-flow-test/flow-test.sh run 'Answer only and do nothing else: which call failed and why, and which sentence of the skill made you hesitate or was not enough? Three points at most.'
```

One run shows that a text can work, not that it always does: a model does not decide the same way every time. When a scenario goes wrong, read the screens of the lead and the workers with `show` before you change the text, and run the scenario again after the change.

## End

Run `down` when the user says the testing is over, not between scenarios: `up` and `reset` are what a change needs.

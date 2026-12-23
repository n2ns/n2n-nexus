---
name: nexus-launch-worker
description: "How a lead conversation starts a new worker session in its own git worktree with n2n-nexus launch, assigns it a task, accepts the work, has it merged back and ends the session. Use only when work needs its own worktree or a new session. For a session that is already online, call assign_task directly."
---
<!-- Written by "n2n-nexus install", removed by "n2n-nexus uninstall". An update keeps an edited copy; a new install writes it again. -->

# Launch a worker session

You are the lead: you dispatch, accept and wind up. The worker writes the code and merges its own branch. Your user's and the project's rules on review, commits and pushes apply.

`n2n-nexus launch` needs tmux and runs on Linux, WSL and macOS, not on native Windows. On macOS run it from the Terminal app: a worker started over SSH loses the LAN host when the connection closes.

For each task:

1. **Create the task**: `create_task` with a `metadata.title` (the branch is named after it) and the repository name as `project`.
2. **Launch**, in your shell:

   ```bash
   n2n-nexus launch --repo <main checkout> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>
   ```

   It creates a worktree on the branch `wt/<name>`, starts the client there and prints the worker's `sessionId` and `name`.
3. **Assign**: `assign_task` with that `taskId` and `to` set to the `sessionId`. The brief holds the work, the acceptance criteria, and that the worker commits on its branch and does not push. Go on with work that does not depend on it; the report reaches you as a message.
4. **Accept the report** against the acceptance criteria, with the review the rules ask for. When that is an independent review, or a check that needs a real browser or device you cannot do yourself, launch another session as reviewer: the first installed client in the order Claude Code, Codex, Antigravity, pi that differs from the worker's (the worker's own when there is no other; say so in your report).
5. **Merge back**: assign the worker a separate task to
   - rebase onto `<base>` in its worktree, as the project's AGENTS.md says, and rerun the project's checks;
   - check that the main checkout has `<base>` checked out, and report `blocked` when it has not;
   - run `git -C <main checkout> merge --ff-only wt/<name>` and push nothing;
   - report `completed` with the new commit, or `failed` with git's message.
6. **End the session**: `n2n-nexus end --name <name>`. It refuses while the branch is not merged or the worktree has uncommitted changes, and lists them.

For a cancelled or failed task, call `cancel_task`, then run `n2n-nexus end --name <name> --discard`. This deletes the worktree and its unmerged commits and lists what it discarded: check first that nothing in them is still needed.

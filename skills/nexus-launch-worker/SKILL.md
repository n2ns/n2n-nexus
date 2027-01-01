---
name: nexus-launch-worker
description: "For the orchestrator (负责人): the conversation that its user puts in charge of a piece of work. Which pieces it does itself and which it hands out (派出去), and how it hands work to worker sessions and brings it back: giving a task to a session that is online with assign_task or starting a new worker in its own git worktree with n2n-nexus launch, accepting the report, having the worker merge its own branch and ending the session. Read it first when your user makes you the orchestrator, the lead or 负责人, and before you accept or merge what another session did."
---
<!-- Written by "n2n-nexus install", removed by "n2n-nexus uninstall". An update keeps an edited copy; a new install writes it again. -->

# Orchestrate worker sessions

This is for the orchestrator (负责人; other texts of n2n-nexus say the lead). As the orchestrator you answer for the work and decide who does each piece. Do a small piece yourself: a session that takes it over has to read the project first, which costs more than the piece. Hand out a piece that would fill much of your own context, and pieces that can be done at the same time. What your user says settles it: "hand it out" (派出去) means another session does the work however small it is, and "do it yourself" (你自己做) means you do it however large it is.

For the work you hand out, you dispatch, accept and wind up. The worker writes the code and merges its own branch. When a session that can do the work is online (`peers` lists them), give it the task; when none is, launch one. Your user's and the project's rules on review, commits and pushes apply. A session that got a task is a worker and needs none of this: it does what the brief says and reports with `report_task`.

A session that is already online needs no launch: give it the task with `assign_task` (step 3) and leave out steps 1, 2 and 6. Steps 4 and 5 hold for it too: accept its report, then have it merge its own branch as in step 5, with the name of that branch in place of `wt/<name>`. If it committed on `<base>` in the main checkout, there is nothing to merge.

`n2n-nexus launch` needs tmux and runs on Linux, WSL and macOS, not on native Windows. On macOS run it from the Terminal app: a worker started over SSH loses the LAN host when the connection closes.

For each task, where a task is what one worker does: give pieces that are small or touch the same files to one worker, and pieces that can be done at the same time in different files to a worker each.

1. **Create the task**: `create_task` with a `metadata.title` (the branch is named after it) and the repository name as `project`.
2. **Launch**, in your shell:

   ```bash
   n2n-nexus launch --repo <main checkout> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>
   ```

   It creates a worktree on the branch `wt/<name>`, starts the client there and prints the worker's `sessionId` and `name`. The prompt is the first thing the worker reads: tell it that it is a worker of this project and that its task follows.
3. **Assign**: `assign_task` with that `taskId`, `to` set to the `sessionId`, the repository name as `project`, and in `writes` the files and directories the work may change (`[]` for a review). When unfinished work writes the same files, nothing is sent and the error names it: wait for it, or give both to one worker. Call again with `checkedTaskIds` only after you have checked that they can go on together. When the receipt lists `related` work, check it the same way. The brief holds the work, the acceptance criteria, and that the worker commits on its branch and does not push. Go on with work that does not depend on it; the report reaches you as a message.
4. **Accept the report** against the acceptance criteria, with the review the rules ask for. When that is an independent review, or a check that needs a real browser or device you cannot do yourself, launch another session as reviewer: the first installed client in the order Claude Code, Codex, Antigravity, pi that differs from the worker's (the worker's own when there is no other; say so in your report).
5. **Merge back**, one worker after the other when there are several, because each one rebases onto what the one before has merged: assign the worker a separate task to
   - rebase onto `<base>` in its worktree, as the project's AGENTS.md says, and run only the checks that the merged changes affect or that are missing or failed: what passed on unchanged inputs is not run again;
   - check that the main checkout has `<base>` checked out, and report `blocked` when it has not;
   - run `git -C <main checkout> merge --ff-only wt/<name>` and push nothing;
   - report `completed` with the new commit, or `failed` with git's message.
6. **End the session**: `n2n-nexus end --name <name>`. It refuses while the branch is not merged or the worktree has uncommitted changes, and lists them.

For a cancelled or failed task, call `cancel_task`, then run `n2n-nexus end --name <name> --discard`. This deletes the worktree and its unmerged commits and lists what it discarded: check first that nothing in them is still needed.

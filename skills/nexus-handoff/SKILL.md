---
name: nexus-handoff
description: "How to hand unfinished work from this conversation to a later one through n2n-nexus with save_handoff and read_handoff: what a handoff holds, and how to check one before going on with it. Use when your user asks to write or save a handoff or a handoff prompt (写交接提示词, 写交接, 存交接, 交给新窗口), to read one (读交接记录, 读交接, 接着上次的做), or when the start of a conversation names handoffs nobody has taken. Not for giving work to a session that is online now: use assign_task."
---
<!-- Written by "n2n-nexus install", removed by "n2n-nexus uninstall". An update keeps an edited copy; a new install writes it again. -->

# Handoffs

Your user's own rules come first. A handoff is kept on the n2n-nexus host: write no handoff file into the repository, and create no task for it.

## Writing one

1. Look at the state first (`git status`, the branch, the last commits, running processes). Do not write it from memory.
2. Save it with `save_handoff({ topic, content })`. `topic` is a short title of the matter in your user's language. One matter is one handoff; different matters get one each. The host knows the repository you started in; give `project`, the name of the repository's main folder, when the work is in another one.
3. Write `content` for a reader who knows nothing of this conversation:
   - the goal, and what a finished result looks like;
   - what is done, what is not, and the next step;
   - where the code is: machine, directory, branch, commit, and what is not committed or not pushed;
   - what was tested, on which version and with which result, and what was not tested;
   - what your user decided, in their own words, and the limits they set;
   - what was tried and did not work, and what still runs or waits.
   Mark what you did not check. Write no keys, passwords or tokens: say where they are kept.
4. Tell your user the topic, and that a new conversation goes on with it when they say "read the handoff" (读交接记录).

Saving the same topic again from this conversation replaces the text. When the host says that another conversation saved it, read that one first.

## Reading one

1. `read_handoff()` gives the unfinished handoffs of this repository: the whole text when there is one, else the titles. Choose by what your user said and read it with `handoffId`; ask when it is not clear which one they mean.
2. Check it against the present state: branch, commits, files, running processes. Things may have changed since it was written.
3. Report briefly: the goal, where it stands, the next step, and whatever no longer agrees with the handoff. Change nothing yet. Reading takes nothing over.
4. When your user says to go on, call `save_handoff({ handoffId, status: "taken" })` first, then work. When another conversation has taken it, the host says who and when: tell your user, and use `takeOver: true` only when they want it here all the same.
5. When the work is finished, call `save_handoff({ handoffId, status: "done" })`. When it goes on in yet another conversation, save the new state with the same `handoffId` and `content`: it is open again. The host deletes a finished handoff after 30 days and keeps the others.

/**
 * `n2n-nexus launch`: start an interactive client (Claude Code, Codex, pi or
 * Antigravity) for one task in its own git worktree, in a tmux server of its own,
 * and print the n2n-nexus session id its SessionStart hook reports.
 * `n2n-nexus end` ends the worker again and removes its worktree and branch.
 * The lead conversation runs both with its own shell. Linux, WSL and macOS only
 * (tmux). See docs/USER_GUIDE.md.
 */
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import { isHookClient, type HookClient } from "../contract.js";
import { configuredEndpoint, resolveEndpoint } from "../client/discovery.js";
import { NexusClient } from "../client/nexus-client.js";
import { antigravityHookCommands, antigravityHooksFile } from "./antigravity.js";
import { onPath } from "./client-command.js";
import { claudeJsonDir } from "./client-dirs.js";
import { codexProgram, codexProjectTrust } from "./codex-trust.js";
import { ANTIGRAVITY_WAIT_ENV } from "./hook.js";
import { machineInfo } from "./machine.js";
import { hookEndpoint, isOurs, parseAntigravityHookCommand } from "./hook-command.js";
import { configFile, linkTarget, readConfig, readJsonObject, replaceFile } from "./hook-config.js";
import { CLIENT_COMMANDS } from "./install.js";
import { type LaunchRecord, promptDigest, readReceipt, readRecord, receiptFile, recordFile, writeJsonAtomic } from "./launch-files.js";
import { localTimestamp } from "./local-time.js";
import { piExtensionFile, readPiExtension, readPiExtensionFile } from "./pi.js";

/** A refusal or failure, with the reason to print. */
export class LaunchError extends Error { }

/**
 * Variables a running client sets for its own conversation and its commands:
 * a worker started from the lead's shell must not inherit them (CLAUDE_PID, for
 * one, would make its background wait watch the lead's process).
 */
export const CLIENT_SESSION_ENV = [
    "CLAUDECODE", "CLAUDE_PID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_CHILD_SESSION",
    "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_MESSAGING_SOCKET",
    "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_CODE_SSE_PORT", "CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS",
    ...ANTIGRAVITY_WAIT_ENV
];

export const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

type Run = { status: number | null; stdout: string; stderr: string };

/** Run a program with an argument array, never through a shell. */
function run(command: string, args: string[], env?: NodeJS.ProcessEnv): Run {
    const result = spawnSync(command, args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], env, maxBuffer: 64 * 1024 * 1024 });
    if (result.error) throw result.error;
    return { status: result.status, stdout: result.stdout, stderr: result.stderr };
}

export const git = (dir: string, args: string[]): Run => run("git", ["-C", dir, ...args]);

/** git's trimmed output; a failure throws with git's message. */
export function gitOk(dir: string, args: string[]): string {
    const result = git(dir, args);
    if (result.status !== 0) throw new LaunchError(`git ${args.join(" ")} failed: ${result.stderr.trim()}`);
    return result.stdout.trim();
}

/** tmux on a launch's own server, whose socket is named after its session (the user's own tmux server is never touched). */
export const tmux = (session: string, args: string[], env?: NodeJS.ProcessEnv): Run => run("tmux", ["-L", session, ...args], env);

export const sessionExists = (session: string): boolean => tmux(session, ["has-session", "-t", `=${session}`]).status === 0;

/** Commits on the branch, or on the worktree's HEAD, that `base` lacks, one line each. */
export function unmergedCommits(record: LaunchRecord): string[] {
    const tips = [record.branch];
    if (fs.existsSync(record.worktree)) tips.push(gitOk(record.worktree, ["rev-parse", "HEAD"]));
    return gitOk(record.repo, ["log", "--oneline", ...tips, "--not", record.base, "--"]).split("\n").filter(Boolean);
}

/** Whether the worktree has its branch checked out (not a detached HEAD, as in a rebase stopped halfway). */
export const onBranch = (record: LaunchRecord): boolean =>
    git(record.worktree, ["symbolic-ref", "-q", "HEAD"]).stdout.trim() === `refs/heads/${record.branch}`;

/** Tracked changes and untracked files (not ignored) in the worktree, as `git status --porcelain` lines. */
export function uncommittedFiles(record: LaunchRecord): string[] {
    const status = git(record.worktree, ["status", "--porcelain", "--untracked-files=all"]);
    if (status.status !== 0) throw new LaunchError(`git status failed in ${record.worktree}: ${status.stderr.trim()}`);
    return status.stdout.split("\n").filter(Boolean);
}

/** Remove the record and the receipt of a launch that is over. */
export function removeLaunchFiles(name: string): void {
    fs.rmSync(receiptFile(name), { force: true });
    fs.rmSync(recordFile(name), { force: true });
}

/** `--name value` options and bare flags; anything else is an error. */
export function parseOptions(argv: string[], names: string[], flags: string[] = []): Record<string, string | true> {
    const out: Record<string, string | true> = {};
    for (let i = 0; i < argv.length; i++) {
        const arg = argv[i];
        if (flags.includes(arg)) out[arg.slice(2)] = true;
        else if (names.includes(arg) && i + 1 < argv.length) out[arg.slice(2)] = argv[++i];
        else throw new LaunchError(`unexpected argument ${arg}`);
    }
    return out;
}

// ---------------------------------------------------------------------------
// Names
// ---------------------------------------------------------------------------

/** The name a task gives: its title in lowercase letters, digits and dashes (at most 40), else its ID. */
export function nameFromTask(taskId: string, title: unknown): string {
    if (typeof title === "string") {
        const slug = title.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/, "");
        if (slug) return slug;
    }
    return taskId.toLowerCase().replace(/_/g, "-");
}

/** The names tried in turn: the name itself, then <name>-2 to <name>-99 within 40 characters. */
export function candidates(name: string): string[] {
    const list = [name];
    for (let n = 2; n <= 99; n++) list.push(`${name.slice(0, 40 - String(n).length - 1).replace(/-+$/, "")}-${n}`);
    return list;
}

/** The worktree of `name`: <parent of repo>/<repo basename>.worktrees/<name>. */
export const worktreePath = (repo: string, name: string): string => path.join(path.dirname(repo), `${path.basename(repo)}.worktrees`, name);

/** The tmux session: nexus-<project>-<name>, the project being the repository's directory name as tmux keeps it. */
export const sessionName = (repo: string, name: string): string => `nexus-${path.basename(repo).replace(/[^A-Za-z0-9_-]/g, "_")}-${name}`;

/** Whether `name` is in use: the branch wt/<name>, its worktree path, its record or its tmux session exists. */
const taken = (repo: string, name: string): boolean =>
    git(repo, ["show-ref", "--verify", "--quiet", `refs/heads/wt/${name}`]).status === 0
    || fs.existsSync(worktreePath(repo, name))
    || fs.existsSync(recordFile(name))
    || sessionExists(sessionName(repo, name));

// ---------------------------------------------------------------------------
// launch
// ---------------------------------------------------------------------------

/** The --endpoint of the client's installed SessionStart hook, if it has one. */
function installedEndpoint(client: HookClient): string | undefined {
    try {
        if (client === "pi") {
            const text = readPiExtensionFile(piExtensionFile());
            return text === undefined ? undefined : readPiExtension(text)?.endpoint;
        }
        if (client === "antigravity") {
            const commands = antigravityHookCommands(readJsonObject(antigravityHooksFile())).get("SessionStart") ?? [];
            return commands.map(parseAntigravityHookCommand).find((parsed) => parsed !== undefined)?.endpoint;
        }
        const groups = readConfig(configFile(client)).hooks?.SessionStart;
        const hooks = (Array.isArray(groups) ? groups as Array<{ hooks?: unknown } | null> : []).flatMap((group) => (Array.isArray(group?.hooks) ? group.hooks : []));
        const ours = hooks.find((hook) => isOurs(hook, client)) as { command: string } | undefined;
        return ours ? hookEndpoint(ours.command) : undefined;
    } catch {
        return undefined;
    }
}

/** The task's title, read from the host the client's hooks use. */
async function taskTitle(client: HookClient, taskId: string): Promise<unknown> {
    const endpoint = await resolveEndpoint(configuredEndpoint(installedEndpoint(client)));
    const task = await new NexusClient({ endpoint }).callTool("get_task", { taskId }) as { metadata?: { title?: unknown } } | undefined;
    return task?.metadata?.title;
}

/** Set projects[<worktree>].hasTrustDialogAccepted in Claude Code's .claude.json, keeping every other key and the file's mode. */
export function trustClaude(worktree: string): void {
    const file = linkTarget(path.join(claudeJsonDir(), ".claude.json"));
    let config: Record<string, unknown> = {};
    try {
        config = JSON.parse(fs.readFileSync(file, "utf8"));
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    }
    const projects = (typeof config.projects === "object" && config.projects !== null ? config.projects : {}) as Record<string, Record<string, unknown>>;
    projects[worktree] = { ...(projects[worktree] ?? {}), hasTrustDialogAccepted: true };
    config.projects = projects;
    replaceFile(file, JSON.stringify(config, null, 2));
}

/** The client's command line in the pane: its widest permissions, trust for this run where it keeps no record, the prompt last. */
function clientArgv(client: HookClient, prompt: string, worktree: string, repo: string): string[] {
    switch (client) {
        case "claude": return ["claude", "--permission-mode", "bypassPermissions", "--allowedTools", "mcp__n2n-nexus__*", "--", prompt];
        case "codex": return ["codex", "--dangerously-bypass-approvals-and-sandbox", "--", prompt];
        case "pi": return ["pi", "--approve", "--", prompt];
        case "antigravity": return ["agy", "--settings", JSON.stringify({ trustedWorkspaces: [worktree, repo] }), "--dangerously-skip-permissions", "-i", prompt];
    }
}

/** The environment of this process without the client session variables (CLIENT_SESSION_ENV): the worker's environment. */
export function workerEnv(): NodeJS.ProcessEnv {
    const env = { ...process.env };
    for (const name of CLIENT_SESSION_ENV) delete env[name];
    return env;
}

/** `--help` or `-h` alone: as the value of an option it is what the user wrote there. */
const asksForHelp = (argv: string[]): boolean => argv.length === 1 && (argv[0] === "--help" || argv[0] === "-h");

const LAUNCH_USAGE = "Usage: n2n-nexus launch --repo <path> --base <branch> --client <claude|codex|pi|antigravity> --task <taskId> --prompt <text>";

/** `n2n-nexus launch`; resolves to the exit code. */
export async function runLaunch(argv: string[]): Promise<number> {
    if (asksForHelp(argv)) {
        process.stdout.write(`${LAUNCH_USAGE}\n`);
        return 0;
    }
    let record: LaunchRecord | undefined;
    let worktreeAdded = false;
    let sessionStarted = false;
    try {
        let options;
        try {
            options = parseOptions(argv, ["--repo", "--base", "--client", "--task", "--prompt"]);
        } catch (error) {
            throw new LaunchError(`${(error as Error).message}\n${LAUNCH_USAGE}`);
        }
        const { repo: repoArg, base, client, task: taskId, prompt } = options;
        if (typeof repoArg !== "string" || typeof base !== "string" || typeof taskId !== "string" || typeof prompt !== "string" || !isHookClient(client)) throw new LaunchError(LAUNCH_USAGE);

        // 1. Checks.
        if (process.platform === "win32") throw new LaunchError("launch needs tmux, which native Windows does not have: run it in WSL");
        for (const command of ["tmux", CLIENT_COMMANDS[client]]) {
            if (!onPath(command)) throw new LaunchError(`"${command}" is not on PATH`);
        }
        const top = git(repoArg, ["rev-parse", "--show-toplevel"]);
        if (top.status !== 0 || fs.realpathSync(top.stdout.trim()) !== fs.realpathSync(repoArg)) throw new LaunchError(`${repoArg} is not the top directory of a git checkout`);
        const repo = fs.realpathSync(repoArg);
        if (git(repo, ["show-ref", "--verify", "--quiet", `refs/heads/${base}`]).status !== 0) throw new LaunchError(`${base} is not a local branch of ${repo}`);
        let title: unknown;
        try {
            title = await taskTitle(client, taskId);
        } catch (error) {
            throw new LaunchError(`cannot read task ${taskId}: ${(error as Error).message}`);
        }

        // 2. The name and the record.
        const derived = nameFromTask(taskId, title);
        const name = candidates(derived).find((candidate) => !taken(repo, candidate));
        if (!name) throw new LaunchError(`${derived} and ${derived}-2 to -99 are all in use`);
        record = {
            name, taskId, client, repo, base, branch: `wt/${name}`, worktree: worktreePath(repo, name),
            tmuxSession: sessionName(repo, name), createdAt: localTimestamp(),
            promptDigest: promptDigest(prompt)
        };
        fs.mkdirSync(path.dirname(recordFile(name)), { recursive: true, mode: 0o700 });
        writeJsonAtomic(recordFile(name), record);

        // 3. The worktree, on a new branch with no upstream.
        gitOk(repo, ["worktree", "add", "--no-track", "-b", record.branch, record.worktree, base]);
        worktreeAdded = true;

        // 4. Trust.
        if (client === "claude") trustClaude(record.worktree);
        if (client === "codex") {
            const program = codexProgram();
            if (!program) throw new LaunchError(`the "codex" command could not be run to record the trust of ${repo}`);
            await codexProjectTrust(program, repo);
        }

        // 5. The client, in a tmux server of its own started with the worker's environment.
        fs.rmSync(receiptFile(name), { force: true });
        const started = tmux(record.tmuxSession, ["new-session", "-d", "-s", record.tmuxSession, "-c", record.worktree, "--",
            ...clientArgv(client, prompt, record.worktree, repo)], workerEnv());
        if (started.status !== 0) throw new LaunchError(`tmux new-session failed: ${started.stderr.trim()}`);
        sessionStarted = true;

        // 6. The session id from its SessionStart hook.
        const waitMs = Number(process.env.NEXUS_LAUNCH_TEST_WAIT_MS) || 60_000;
        // Tests only: a late first look, so that a client can report and exit before it.
        await sleep(Number(process.env.NEXUS_LAUNCH_TEST_FIRST_POLL_MS) || 0);
        const deadline = Date.now() + waitMs;
        let sessionId: string | undefined;
        for (;;) {
            // Whether the client still runs is asked first: one that reported and then exited is no worker.
            const running = sessionExists(record.tmuxSession);
            sessionId = readReceipt(name);
            if (!running) throw new LaunchError("the client exited");
            if (sessionId !== undefined) break;
            if (Date.now() >= deadline) throw new LaunchError(`no SessionStart hook reported within ${Math.round(waitMs / 1000)} s: run "n2n-nexus doctor ${client}"`);
            await sleep(500);
        }

        // 7.
        const { branch, worktree, tmuxSession } = record;
        process.stdout.write(JSON.stringify({ name, taskId, sessionId, branch, worktree, tmuxSession }) + "\n");
        return 0;
    } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        const kept = record ? await undo(record, worktreeAdded, sessionStarted) : "";
        process.stderr.write(`[n2n-nexus] launch: ${message}${kept}\n`);
        return 1;
    }
}

/**
 * After a failure: end the client this run started, as end does, then remove the
 * worktree, the branch, the record and the receipt when the branch and the
 * worktree hold no work; returns the note about what was kept.
 */
async function undo(record: LaunchRecord, worktreeAdded: boolean, sessionStarted: boolean): Promise<string> {
    try {
        if (sessionStarted) {
            await endClient(record);
            // A client whose SessionStart hook ran before it failed: its session ends on the host too.
            const ended = await sendSessionEnd(record);
            if (ended) process.stderr.write(`[n2n-nexus] launch: the host did not confirm that session ${readReceipt(record.name)} ended (${ended}); it may stay online in peers\n`);
        }
        if (worktreeAdded) {
            if (!onBranch(record) || unmergedCommits(record).length > 0 || uncommittedFiles(record).length > 0) {
                return `. Kept the worktree ${record.worktree} and the branch ${record.branch}, which have work in them: finish with "n2n-nexus end --name ${record.name}" (or with --discard)`;
            }
            // Nothing in them (checked above): removed without --force, and the branch has no commit its base lacks.
            gitOk(record.repo, ["worktree", "remove", record.worktree]);
            gitOk(record.repo, ["branch", "-D", record.branch]);
        }
        removeLaunchFiles(record.name);
        return "";
    } catch (error) {
        return `. Could not remove what the launch created (${(error as Error).message}): finish with "n2n-nexus end --name ${record.name} --discard"`;
    }
}

// ---------------------------------------------------------------------------
// end
// ---------------------------------------------------------------------------

const END_USAGE = "Usage: n2n-nexus end --name <name> [--discard]";

/**
 * End the client: Ctrl-D, and about 0.5 s later Ctrl-D again unless its
 * server is gone (pi and Codex exit on the first; Claude Code and Antigravity
 * ask for a second; Codex does not exit on /exit typed into its pane), then
 * up to 10 s for its session to end, after which its tmux server is closed.
 */
async function endClient(record: LaunchRecord): Promise<void> {
    if (!sessionExists(record.tmuxSession)) return;
    const ctrlD = () => tmux(record.tmuxSession, ["send-keys", "-t", `=${record.tmuxSession}:`, "C-d"]);
    ctrlD();
    await sleep(500);
    if (sessionExists(record.tmuxSession)) ctrlD();
    const deadline = Date.now() + 10_000;
    while (Date.now() < deadline) {
        if (!sessionExists(record.tmuxSession)) return;
        await sleep(200);
    }
    tmux(record.tmuxSession, ["kill-server"]);
}

/**
 * Send the host the SessionEnd of the launch's conversation (the session id in
 * its receipt), through POST /api/hook as the client's own hook would, to the host
 * its hooks use. Returns "" when sent or when there is no receipt, else the error.
 */
async function sendSessionEnd(record: LaunchRecord): Promise<string> {
    const sessionId = readReceipt(record.name);
    const client = record.client as HookClient;
    const prefix = `${client}:`;
    if (!sessionId?.startsWith(prefix)) return "";
    try {
        const endpoint = await resolveEndpoint(configuredEndpoint(installedEndpoint(client)));
        await new NexusClient({ endpoint }).hook({ client, input: { hook_event_name: "SessionEnd", session_id: sessionId.slice(prefix.length), machine: machineInfo() } });
        return "";
    } catch (error) {
        return (error as Error).message;
    }
}

/** `n2n-nexus end`; resolves to the exit code. */
export async function runEnd(argv: string[]): Promise<number> {
    if (asksForHelp(argv)) {
        process.stdout.write(`${END_USAGE}\n`);
        return 0;
    }
    try {
        let options;
        try {
            options = parseOptions(argv, ["--name"], ["--discard"]);
        } catch (error) {
            throw new LaunchError(`${(error as Error).message}\n${END_USAGE}`);
        }
        const { name, discard } = options;
        if (typeof name !== "string") throw new LaunchError(END_USAGE);
        if (process.platform === "win32") throw new LaunchError("end needs tmux, which native Windows does not have: run it in WSL");
        const record = readRecord(name);
        if (!record) throw new LaunchError(`there is no launch named ${name}`);

        // 2. Merged and committed, unless discarding.
        const hasBranch = git(record.repo, ["show-ref", "--verify", "--quiet", `refs/heads/${record.branch}`]).status === 0;
        const hasWorktree = fs.existsSync(record.worktree);
        const commits = hasBranch ? unmergedCommits(record) : [];
        const merged = !hasBranch || git(record.repo, ["merge-base", "--is-ancestor", record.branch, record.base]).status === 0;
        const files = hasWorktree ? uncommittedFiles(record) : [];
        if (discard !== true) {
            if (hasWorktree && !onBranch(record)) throw new LaunchError(`${record.worktree} does not have ${record.branch} checked out (a detached HEAD, such as a rebase stopped halfway): finish or abort that first, or end with --discard`);
            if (!merged) throw new LaunchError(`${record.branch} is not merged into ${record.base}:\n${commits.join("\n")}`);
            if (files.length) throw new LaunchError(`${record.worktree} has uncommitted changes:\n${files.join("\n")}`);
        }

        // 3. The client, then the end of its session on the host, while the worktree still exists: Codex runs
        // its own SessionEnd hook from its shared app server about 60 s after it exits, and only while the
        // conversation's cwd exists; Antigravity has none.
        await endClient(record);
        const ended = await sendSessionEnd(record);
        if (ended) process.stderr.write(`[n2n-nexus] end: the host did not confirm that session ${readReceipt(record.name)} ended (${ended}); it may stay online in peers (a Codex session's own SessionEnd cannot run once its worktree is removed)\n`);

        // 4. The worktree and the branch.
        if (hasWorktree) gitOk(record.repo, ["worktree", "remove", ...(discard === true ? ["--force"] : []), record.worktree]);
        if (hasBranch) gitOk(record.repo, ["branch", "-D", record.branch]);

        // 5.
        removeLaunchFiles(name);
        process.stdout.write(JSON.stringify({ name, ended: true, ...(discard === true ? { discardedCommits: commits, discardedFiles: files } : {}) }) + "\n");
        return 0;
    } catch (error) {
        process.stderr.write(`[n2n-nexus] end: ${error instanceof Error ? error.message : String(error)}\n`);
        return 1;
    }
}

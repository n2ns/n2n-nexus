/**
 * n2n-nexus launch (src/cli/session-launch.ts) and the SessionStart receipt
 * (src/cli/launch-files.ts, src/cli/hook.ts), against the test host, real git
 * and real tmux, with stand-in clients that record their arguments and input
 * and run the real hook command. Each test has its own HOME, so its own launch
 * directory, client configuration and tmux socket names.
 */
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll } from "vitest";

import { ENTRY, REPO, cliEnv, runCli, type CliResult } from "./cli.js";
import { antigravityHookCommand, hookCommand } from "../../src/cli/hook-command.js";
import { renderPiExtension } from "../../src/cli/pi.js";
import { RULE_MARK, waiterCommand, waiterGrant } from "../../src/cli/antigravity.js";

const TMP = path.join(REPO, "tests", "tmp", "session-launch");

export type Client = "claude" | "codex" | "pi" | "antigravity";
export const COMMANDS: Record<Client, string> = { claude: "claude", codex: "codex", pi: "pi", antigravity: "agy" };

/**
 * A stand-in client. It logs its arguments, some environment variables and each
 * Ctrl-D it gets to $STUB_LOG, then by $STUB_MODE: runs the SessionStart hook
 * (unless "nohook" or "commit-exit"), exits at once ("exit"),
 * or runs it and exits ("hook-exit"); "commit-exit" commits a file and exits;
 * "ignore-exit" ignores Ctrl-D. Claude Code and Antigravity exit on a second Ctrl-D,
 * Codex and pi on the first. As codex with "app-server" it
 * answers hooks/list, config/read and config/value/write from files in CODEX_HOME.
 */
const STUB = String.raw`
const fs = require("fs");
const path = require("path");
const { spawnSync } = require("child_process");
const base = path.basename(process.argv[1], ".cjs");
const client = base === "agy" ? "antigravity" : base;
const args = process.argv.slice(2);
if (client === "codex" && args[0] === "app-server") appServer();
else main();

function main() {
    const log = (entry) => fs.appendFileSync(process.env.STUB_LOG, JSON.stringify(entry) + "\n");
    log({ client, argv: args, cwd: process.cwd(), env: Object.fromEntries(["CLAUDECODE", "CLAUDE_PID", "ANTIGRAVITY_CSRF_TOKEN", "STUB_OTHER"].map((k) => [k, process.env[k] ?? null])) });
    const mode = process.env.STUB_MODE || "";
    if (mode === "exit") process.exit(3);
    if (mode !== "nohook" && mode !== "commit-exit") {
        const sessionId = "stub-" + process.pid;
        const input = client === "antigravity"
            ? { hookEventName: "SessionStart", conversationId: sessionId, workspacePaths: [process.cwd()] }
            : { hook_event_name: "SessionStart", session_id: sessionId, cwd: process.cwd(), source: "startup" };
        const hookArgs = [...(client === "antigravity" ? ["hook", "antigravity", "SessionStart"] : ["hook", client]), ...(process.env.STUB_HOOK_ENDPOINT ? ["--endpoint", process.env.STUB_HOOK_ENDPOINT] : [])];
        spawnSync(process.env.STUB_NODE, [process.env.STUB_ENTRY, ...hookArgs], { input: JSON.stringify(input), stdio: ["pipe", "ignore", "ignore"] });
        log({ hook: sessionId });
    }
    if (mode === "hook-exit") process.exit(4);
    if (mode === "commit-exit") {
        fs.writeFileSync("work.txt", "work\n");
        spawnSync("git", ["add", "work.txt"]);
        spawnSync("git", ["-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "work"]);
        process.exit(5);
    }
    const stubborn = mode === "ignore-exit";
    // Like the real clients: Claude Code and Antigravity exit on a second Ctrl-D, Codex and pi on the first.
    const needed = client === "claude" || client === "antigravity" ? 2 : 1;
    let presses = 0;
    if (process.stdin.isTTY) process.stdin.setRawMode(true);
    process.stdin.on("data", (chunk) => {
        for (const byte of chunk) {
            if (byte !== 4) continue;
            presses++;
            log({ key: "C-d" });
            if (presses >= needed && !stubborn) process.exit(0);
        }
    });
    setInterval(() => {}, 1000);
}

function appServer() {
    const home = process.env.CODEX_HOME;
    const stateFile = path.join(home, "stub-config.json");
    const read = () => { try { return JSON.parse(fs.readFileSync(stateFile, "utf8")); } catch { return {}; } };
    let buf = "";
    process.stdin.setEncoding("utf8");
    process.stdin.on("data", (chunk) => {
        buf += chunk;
        let end;
        while ((end = buf.indexOf("\n")) >= 0) {
            const m = JSON.parse(buf.slice(0, end));
            buf = buf.slice(end + 1);
            if (typeof m.id !== "number") continue;
            let result = {};
            if (m.method === "hooks/list") {
                const file = path.join(home, "hooks.json");
                const config = JSON.parse(fs.readFileSync(file, "utf8"));
                const hooks = [];
                for (const [event, groups] of Object.entries(config.hooks || {})) for (const g of groups) for (const h of g.hooks || [])
                    hooks.push({ key: event + ":" + hooks.length, command: h.command, sourcePath: file, currentHash: "h", trustStatus: process.env.STUB_CODEX_UNTRUSTED ? "untrusted" : "trusted" });
                result = { data: [{ hooks }] };
            } else if (m.method === "config/read") {
                result = { config: read() };
            } else if (m.method === "config/value/write") {
                const state = read();
                state[m.params.keyPath] = { ...(state[m.params.keyPath] || {}), ...m.params.value };
                fs.writeFileSync(stateFile, JSON.stringify(state));
            }
            process.stdout.write(JSON.stringify({ id: m.id, result }) + "\n");
        }
    });
}
`;

export type Env = { dir: string; home: string; repo: string; stubs: string; log: string; tmuxDir: string; env: NodeJS.ProcessEnv };

let counter = 0;

export function git(dir: string, args: string[]): string {
    const result = spawnSync("git", ["-C", dir, ...args], { encoding: "utf8" });
    if (result.status !== 0) throw new Error(`git ${args.join(" ")}: ${result.stderr}`);
    return result.stdout.trim();
}

export const gitCommit = (dir: string, message: string) => git(dir, ["-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", message]);

/**
 * A fresh HOME with the hooks of every client installed from ENTRY (with
 * --endpoint `hookEndpoint` when given), the stand-ins first on PATH and a
 * repository on main. `endpoint` is NEXUS_ENDPOINT.
 */
export function makeEnv(endpoint: string | undefined, hookEndpoint?: string): Env {
    const dir = path.join(TMP, `t${process.pid}-${++counter}`);
    fs.rmSync(dir, { recursive: true, force: true });
    const home = path.join(dir, "home");
    const stubs = path.join(dir, "bin");
    const repo = path.join(dir, "src", "repo");
    for (const d of [home, stubs, repo]) fs.mkdirSync(d, { recursive: true });
    for (const command of Object.values(COMMANDS)) {
        const file = path.join(stubs, command);
        fs.writeFileSync(`${file}.cjs`, STUB);
        fs.writeFileSync(file, `#!/bin/sh\nexec '${process.execPath}' '${file}.cjs' "$@"\n`, { mode: 0o755 });
    }
    const node = process.execPath;
    const claudeEvents = ["SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop"];
    const hooksOf = (client: "claude" | "codex", events: string[]) => ({
        hooks: Object.fromEntries(events.map((event) => [event, [{ hooks: [{ type: "command", command: hookCommand(node, ENTRY, client, hookEndpoint), timeout: 30 }] }]]))
    });
    fs.mkdirSync(path.join(home, ".claude"), { recursive: true });
    fs.writeFileSync(path.join(home, ".claude", "settings.json"), JSON.stringify(hooksOf("claude", claudeEvents)));
    fs.writeFileSync(path.join(home, ".claude.json"), JSON.stringify({ numStartups: 3, projects: { "/other": { allowedTools: [] } } }, null, 2), { mode: 0o640 });
    fs.chmodSync(path.join(home, ".claude.json"), 0o640);
    fs.mkdirSync(path.join(home, ".codex"), { recursive: true });
    fs.writeFileSync(path.join(home, ".codex", "hooks.json"), JSON.stringify(hooksOf("codex", claudeEvents.filter((e) => e !== "PreToolUse"))));
    fs.mkdirSync(path.join(home, ".pi", "agent", "extensions"), { recursive: true });
    fs.writeFileSync(path.join(home, ".pi", "agent", "extensions", "n2n-nexus.ts"), renderPiExtension({ node, entry: ENTRY, endpoint: hookEndpoint }));
    fs.writeFileSync(path.join(home, ".pi", "agent", "trust.json"), "{\"/x\":true}\n");
    const gemini = path.join(home, ".gemini");
    fs.mkdirSync(path.join(gemini, "config", "rules"), { recursive: true });
    fs.mkdirSync(path.join(gemini, "antigravity-cli"), { recursive: true });
    fs.writeFileSync(path.join(gemini, "config", "hooks.json"), JSON.stringify({ "n2n-nexus": Object.fromEntries(["SessionStart", "PreInvocation", "Stop"].map((event) =>
        [event, [{ type: "command", command: antigravityHookCommand(node, ENTRY, event, hookEndpoint), timeout: 30 }]])) }));
    fs.writeFileSync(path.join(gemini, "config", "rules", "n2n-nexus.md"), `---\ntrigger: always_on\n---\n${RULE_MARK}\n\nstart \`${waiterCommand(hookEndpoint)}\`\n`);
    fs.writeFileSync(path.join(gemini, "config", "config.json"), JSON.stringify({ userSettings: { globalPermissionGrants: { allow: [waiterGrant(hookEndpoint)] } } }));
    fs.writeFileSync(path.join(gemini, "antigravity-cli", "settings.json"), JSON.stringify({ permissions: { allow: [waiterGrant(hookEndpoint)] } }));
    git(repo, ["init", "-q", "-b", "main"]);
    fs.writeFileSync(path.join(repo, ".gitignore"), "ignored/\n*.log\n");
    git(repo, ["add", ".gitignore"]);
    gitCommit(repo, "init");
    const log = path.join(dir, "stub.log");
    // Every tmux server of the test, the default one included, lives here: none of the user's is reached.
    // Under /tmp, not os.tmpdir(): macOS's /var/folders/... is so long that a socket path of a long
    // session name passes the 104-byte limit of a Unix socket ("File name too long").
    const tmuxDir = fs.mkdtempSync(process.platform === "win32" ? path.join(os.tmpdir(), "nxl-") : "/tmp/nxl-");
    const env = cliEnv({
        TMUX_TMPDIR: tmuxDir,
        STUB_HOOK_ENDPOINT: hookEndpoint ?? "", HOME: home, PATH: `${stubs}:${process.env.PATH}`, STUB_LOG: log, STUB_NODE: node, STUB_ENTRY: ENTRY,
        NEXUS_ENDPOINT: endpoint ?? "", NEXUS_LAUNCH_TEST_WAIT_MS: "15000", CODEX_HOME: path.join(home, ".codex"),
        PI_CODING_AGENT_DIR: path.join(home, ".pi", "agent"), NEXUS_LAUNCH_TEST: ""
    });
    for (const key of ["CLAUDE_CONFIG_DIR", "NEXUS_CODEX_COMMAND", "TMUX"]) delete env[key];
    if (!endpoint) delete env.NEXUS_ENDPOINT;
    return { dir, home, repo, stubs, log, tmuxDir, env };
}

export function stubLog(e: Env): Array<Record<string, unknown>> {
    try {
        return fs.readFileSync(e.log, "utf8").split("\n").filter(Boolean).map((line) => JSON.parse(line));
    } catch {
        return [];
    }
}

export const launchDir = (e: Env) => path.join(e.home, ".n2n-nexus", "launches");
export const readJson = (file: string) => JSON.parse(fs.readFileSync(file, "utf8"));

export function launch(e: Env, client: Client, taskId: string, extra: NodeJS.ProcessEnv = {}, prompt = "do the task"): Promise<CliResult> {
    return runCli(["launch", "--repo", e.repo, "--base", "main", "--client", client, "--task", taskId, "--prompt", prompt], { env: { ...e.env, ...extra }, timeoutMs: 90_000 });
}

export function end(e: Env, name: string, discard = false): Promise<CliResult> {
    return runCli(["end", "--name", name, ...(discard ? ["--discard"] : [])], { env: e.env, timeoutMs: 90_000 });
}

/** tmux in the test's own socket directory, on the server named `socket`. */
export const tmux = (e: Env, socket: string, args: string[]) => spawnSync("tmux", ["-L", socket, ...args], { encoding: "utf8", env: { ...process.env, TMUX_TMPDIR: e.tmuxDir, TMUX: "" } });

/** The tmux servers that answer in the test's socket directory. */
function servers(e: Env): string[] {
    let all: string[] = [];
    try {
        all = fs.readdirSync(path.join(e.tmuxDir, `tmux-${os.userInfo().uid}`));
    } catch { /* none */ }
    return all.filter((socket) => tmux(e, socket, ["list-sessions"]).status === 0);
}

/** The sessions on every tmux server of the test, as "<socket>/<session>". */
export function sessions(e: Env): string[] {
    return servers(e).flatMap((socket) => tmux(e, socket, ["list-sessions", "-F", "#{session_name}"]).stdout.split("\n").filter(Boolean).map((session) => `${socket}/${session}`)).sort();
}

/** Kill the tmux servers a test left and remove its socket directory, so nothing outlives it. */
export function killServers(e: Env): void {
    for (const socket of servers(e)) tmux(e, socket, ["kill-server"]);
    fs.rmSync(e.tmuxDir, { recursive: true, force: true });
}

/** Throw unless the launch left nothing: no launch files, no branch but main, no worktree, no tmux session. */
export function nothingLeft(e: Env): void {
    const files = fs.existsSync(launchDir(e)) ? fs.readdirSync(launchDir(e)) : [];
    if (files.length) throw new Error(`launch files left: ${files.join(", ")}`);
    const branches = git(e.repo, ["for-each-ref", "--format=%(refname)", "refs/heads/"]);
    if (branches !== "refs/heads/main") throw new Error(`branches left: ${branches}`);
    const worktrees = path.join(path.dirname(e.repo), "repo.worktrees");
    if (fs.existsSync(worktrees) && fs.readdirSync(worktrees).length) throw new Error(`worktrees left: ${fs.readdirSync(worktrees).join(", ")}`);
    if (sessions(e).length) throw new Error(`tmux sessions left: ${sessions(e).join(", ")}`);
}

/** Wait until `check` holds (polling), or throw after `ms`. */
export async function until(check: () => boolean, ms = 10_000): Promise<void> {
    const deadline = Date.now() + ms;
    while (!check()) {
        if (Date.now() > deadline) throw new Error("condition not reached");
        await new Promise((resolve) => setTimeout(resolve, 50));
    }
}

afterAll(() => {
    fs.rmSync(TMP, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
});

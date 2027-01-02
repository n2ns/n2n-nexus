/**
 * What the session monitor does on the machine of a session the host takes for
 * stalled or the user stops: type or start a message, interrupt a step, reopen the conversation,
 * stop one command, or stop the session and start a new one in its directory.
 * Claude Code is reached through its tmux pane and its processes, Codex through
 * its shared daemon (`codex app-server proxy`). The daemon itself is never
 * signalled: it is not a process of any one session.
 */
import { spawn, spawnSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import type { HookClient } from "../contract.js";
import { onPath } from "./client-command.js";
import { processAlive, SHELL_NAMES } from "./client-process.js";
import { codexProgram } from "./codex-trust.js";
import { readRecord } from "./launch-files.js";
import { processStamps } from "./process-stamp.js";
import { workerEnv } from "./session-launch.js";
import { HOOK_CLIENTS, isHookClient } from "../contract.js";
import { CLIENT_COMMANDS } from "./install.js";

/** `tmux`: "&lt;socket&gt;,&lt;pane&gt;" as the hooks of a Claude Code conversation in a tmux pane see it. */
export type Target = { client: HookClient; session: string; pid: number; daemon?: string; tmux?: string };
/** `clients`: with `replace`, the AI programs that are installed here and can take over. */
export type Capabilities = { rescue: boolean; reopen: boolean; stop: boolean; replace: boolean; terminals: boolean; clients?: HookClient[] };
export type Action = { id: string; type: "say" | "interrupt" | "rescue" | "reopen" | "stop" | "replace"; text: string; turnId?: string; command?: string; terminal?: string; cwd?: string; client?: string };
export type Terminal = { id: string; command: string };

const sleep = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));

// ---------------------------------------------------------------------------
// Processes
// ---------------------------------------------------------------------------

type Proc = { pid: number; ppid: number; name: string; command: string };

function processes(): Proc[] {
    if (process.platform === "linux") {
        const list: Proc[] = [];
        for (const entry of fs.readdirSync("/proc")) {
            if (!/^\d+$/.test(entry)) continue;
            try {
                const stat = fs.readFileSync(`/proc/${entry}/stat`, "utf8");
                const close = stat.lastIndexOf(")");
                list.push({ pid: Number(entry), ppid: Number(stat.slice(close + 2).split(" ")[1]), name: stat.slice(stat.indexOf("(") + 1, close), command: "" });
            } catch { /* gone */ }
        }
        return list;
    }
    const windows = process.platform === "win32";
    const result = windows
        ? spawnSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command",
            "Get-CimInstance Win32_Process | ForEach-Object { '{0} {1} {2} {3}' -f $_.ProcessId, $_.ParentProcessId, $_.Name, ($_.CommandLine -replace '[\\r\\n]+', ' ') }"], { encoding: "utf8", windowsHide: true, timeout: 15_000, maxBuffer: 64 * 1024 * 1024 })
        : spawnSync("/bin/ps", ["-A", "-ww", "-o", "pid=,ppid=,command="], { encoding: "utf8", timeout: 5000, maxBuffer: 64 * 1024 * 1024 });
    return (result.stdout ?? "").split(/\r?\n/).flatMap(line => {
        const match = windows ? /^(\d+) (\d+) (\S+) (.*)$/.exec(line) : /^\s*(\d+)\s+(\d+)\s+(.*)$/.exec(line);
        if (!match) return [];
        const command = match[windows ? 4 : 3];
        const name = windows ? match[3] : path.basename(command.split(" ")[0]);
        return [{ pid: Number(match[1]), ppid: Number(match[2]), name, command }];
    });
}

/** The arguments of one process of this session, with its command line split. */
function argvOf(pid: number): string[] {
    if (process.platform === "linux") return fs.readFileSync(`/proc/${pid}/cmdline`, "utf8").split("\0").filter(Boolean);
    return processes().find(p => p.pid === pid)?.command.split(" ").filter(Boolean) ?? [];
}

const commandLine = (p: Proc): string => p.command || (process.platform === "linux" ? argvOf(p.pid).join(" ") : "");

function descendants(all: Proc[], pid: number): Proc[] {
    const found: Proc[] = [];
    for (let parents = [pid]; parents.length;) {
        const next = all.filter(p => parents.includes(p.ppid) && p.pid !== pid && !found.includes(p));
        found.push(...next);
        parents = next.map(p => p.pid);
    }
    return found;
}

async function alive(pid: number): Promise<boolean> {
    return processAlive(pid) && (await processStamps([pid])).get(pid) !== "exited";
}

/** SIGTERM, and SIGKILL for what is still there a few seconds later. Throws when a process survives. */
async function end(pids: number[]): Promise<void> {
    const signal = (pid: number, name: NodeJS.Signals) => {
        try { process.kill(pid, name); } catch { /* gone */ }
    };
    for (const pid of pids) signal(pid, "SIGTERM");
    for (const name of ["SIGKILL", undefined] as const) {
        const deadline = Date.now() + 5000;
        let left = pids;
        while (left.length && Date.now() < deadline) {
            await sleep(200);
            left = (await Promise.all(left.map(async pid => await alive(pid) ? pid : 0))).filter(Boolean);
        }
        if (!left.length) return;
        if (name) for (const pid of left) signal(pid, name);
        else throw new Error(`process ${left.join(", ")} did not end`);
    }
}

// Shells quote the command they are given in their own ways.
const bare = (text: string) => text.replace(/['"\\\s]/g, "");

/** The topmost shell below the client that runs `command`. */
function shellOf(all: Proc[], clientPid: number, command: string): Proc | undefined {
    const wanted = bare(command);
    return descendants(all, clientPid).find(p => SHELL_NAMES.includes(p.name.replace(/\.exe$/i, "").toLowerCase()) && bare(commandLine(p)).includes(wanted));
}

/** Which of these background commands of the session run no more. */
export function endedCommands(clientPid: number, commands: Array<{ id: string; command: string }>): string[] {
    const all = processes();
    // A list without the client itself could not be read.
    return all.some(p => p.pid === clientPid) ? commands.filter(c => !shellOf(all, clientPid, c.command)).map(c => c.id) : [];
}

/** End the shell of the session's client that runs `command`, with what it started; the client stays. */
export async function stopCommand(clientPid: number, command: string): Promise<void> {
    const all = processes();
    const shell = shellOf(all, clientPid, command);
    if (!shell) throw new Error("no process of this session runs that command");
    const tree = [shell, ...descendants(all, shell.pid)].map(p => p.pid);
    await end(tree);
}

// ---------------------------------------------------------------------------
// Claude Code's transcript
// ---------------------------------------------------------------------------

const transcripts = new Map<string, string>();

/** Whether the user stopped the last turn: Claude Code runs no hook then, only its transcript says so. */
export function claudeInterrupted(session: string): boolean {
    try {
        let file = transcripts.get(session);
        if (!file) {
            const projects = path.join(process.env.CLAUDE_CONFIG_DIR || path.join(os.homedir(), ".claude"), "projects");
            file = fs.readdirSync(projects).map(dir => path.join(projects, dir, `${session}.jsonl`)).find(f => fs.existsSync(f));
            if (!file) return false;
            transcripts.set(session, file);
        }
        const size = fs.statSync(file).size;
        const tail = Buffer.alloc(Math.min(size, 256 * 1024));
        const handle = fs.openSync(file, "r");
        try { fs.readSync(handle, tail, 0, tail.length, size - tail.length); } finally { fs.closeSync(handle); }
        for (const line of tail.toString().split("\n").reverse()) {
            let entry: { type?: string; isSidechain?: boolean; isMeta?: boolean; message?: { content?: unknown } };
            try { entry = JSON.parse(line); } catch { continue; }
            if ((entry.type !== "user" && entry.type !== "assistant") || entry.isSidechain || entry.isMeta) continue;
            const content = entry.message?.content;
            const text = typeof content === "string" ? content : Array.isArray(content) ? (content[0] as { text?: string } | undefined)?.text : undefined;
            return entry.type === "user" && !!text?.startsWith("[Request interrupted by user");
        }
    } catch { /* no transcript */ }
    return false;
}

// ---------------------------------------------------------------------------
// Claude Code in tmux
// ---------------------------------------------------------------------------

type Pane = { socket: string; id: string; pid: number; cwd: string };

function tmux(args: string[], env?: NodeJS.ProcessEnv): string {
    const result = spawnSync("tmux", args, { encoding: "utf8", timeout: 5000, env });
    if (result.status !== 0) throw new Error(`tmux ${args.join(" ").slice(0, 100)}: ${result.stderr?.trim() || result.error?.message}`);
    return result.stdout.trim();
}

/** The pane the client runs in; undefined when it runs in none (a terminal inherited TMUX from elsewhere). */
export function paneOf(target: Target): Pane | undefined {
    const [socket, id] = target.tmux?.split(",") ?? [];
    if (!socket || !id || process.platform === "win32") return undefined;
    try {
        const [panePid, cwd] = tmux(["-S", socket, "display-message", "-p", "-t", id, "#{pane_pid}\t#{pane_current_path}"]).split("\t");
        const pid = Number(panePid);
        if (pid !== target.pid && !descendants(processes(), pid).some(p => p.pid === target.pid)) return undefined;
        return { socket, id, pid, cwd };
    } catch {
        return undefined;
    }
}

async function type(pane: Pane, text: string): Promise<void> {
    tmux(["-S", pane.socket, "send-keys", "-t", pane.id, "-l", "--", text]);
    // Enter in the same burst would be taken as part of a paste.
    await sleep(500);
    tmux(["-S", pane.socket, "send-keys", "-t", pane.id, "Enter"]);
}

const FLAGS = ["--permission-mode", "--model"];
const LIST_FLAGS = ["--allowedTools", "--add-dir"];

/** The options of a running Claude Code that a new process of it should keep; its prompt and its session go. */
export function keptFlags(argv: string[], more: string[] = []): string[] {
    const kept: string[] = [];
    for (let i = 1; i < argv.length && argv[i] !== "--"; i++) {
        const [flag] = argv[i].split("=", 1);
        if (flag === "--dangerously-skip-permissions") kept.push(flag);
        else if ([...FLAGS, ...LIST_FLAGS, ...more].includes(flag)) {
            kept.push(argv[i]);
            if (argv[i] !== flag) continue;
            do {
                if (i + 1 < argv.length && !argv[i + 1].startsWith("-")) kept.push(argv[++i]);
            } while (LIST_FLAGS.includes(flag) && i + 1 < argv.length && !argv[i + 1].startsWith("-"));
        }
    }
    return kept;
}

const quote = (s: string) => `'${s.replace(/'/g, "'\\''")}'`;

/** End the client and resume the same conversation in its pane. */
async function reopen(target: Target, pane: Pane, text: string): Promise<void> {
    const argv = ["claude", ...keptFlags(argvOf(target.pid), ["--settings", "--setting-sources", "--mcp-config"]), "--resume", target.session, "--", text];
    const at = ["-S", pane.socket];
    if (pane.pid !== target.pid) {
        // Started from a shell, which stays.
        await end([target.pid]);
        await type(pane, argv.map(quote).join(" "));
        return;
    }
    tmux([...at, "set-option", "-p", "-t", pane.id, "remain-on-exit", "on"]);
    try {
        await end([target.pid]);
        tmux([...at, "respawn-pane", "-k", "-t", pane.id, "-c", pane.cwd, "--", ...argv]);
    } finally {
        tmux([...at, "set-option", "-p", "-u", "-t", pane.id, "remain-on-exit"]);
    }
}

// ---------------------------------------------------------------------------
// Codex, through its daemon
// ---------------------------------------------------------------------------

type Call = (method: string, params: unknown) => Promise<unknown>;

/** JSON-RPC with the daemon: WebSocket frames over the stdio of `codex app-server proxy`. */
async function withDaemon<T>(use: (call: Call) => Promise<T>): Promise<T> {
    const program = codexProgram();
    if (!program) throw new Error(`the "codex" command could not be run`);
    const child = spawn(program.command, [...program.args, "app-server", "proxy"], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true });
    const waiting = new Map<number, { resolve: (v: unknown) => void; reject: (e: Error) => void }>();
    const fail = (error: Error) => {
        for (const w of waiting.values()) w.reject(error);
        waiting.clear();
    };
    let data = Buffer.alloc(0);
    let message: Buffer[] = [];
    let upgraded: (() => void) | undefined;
    const handshake = new Promise<void>((resolve, reject) => { upgraded = resolve; waiting.set(0, { resolve: () => {}, reject }); });
    child.on("error", fail);
    child.stdin.on("error", () => { /* reported by close */ });
    child.on("close", () => fail(new Error("the Codex daemon closed the connection")));
    child.stdout.on("data", (chunk: Buffer) => {
        data = Buffer.concat([data, chunk]);
        if (upgraded) {
            const head = data.indexOf("\r\n\r\n");
            if (head < 0) return;
            if (!data.subarray(0, head).toString().startsWith("HTTP/1.1 101")) return fail(new Error("the Codex daemon refused the connection"));
            data = data.subarray(head + 4);
            upgraded();
            upgraded = undefined;
            waiting.delete(0);
        }
        for (;;) {
            if (data.length < 2) return;
            let length = data[1] & 127;
            let start = 2;
            if (length === 126) { if (data.length < 4) return; length = data.readUInt16BE(2); start = 4; }
            else if (length === 127) { if (data.length < 10) return; length = Number(data.readBigUInt64BE(2)); start = 10; }
            if (data.length < start + length) return;
            const final = data[0] & 128;
            const opcode = data[0] & 15;
            const payload = data.subarray(start, start + length);
            data = data.subarray(start + length);
            if (opcode > 1) continue;
            message.push(payload);
            if (!final) continue;
            const reply = JSON.parse(Buffer.concat(message).toString()) as { id?: number; method?: string; result?: unknown; error?: { message?: string } };
            message = [];
            const w = reply.method === undefined && reply.id !== undefined ? waiting.get(reply.id) : undefined;
            if (!w) continue;
            waiting.delete(reply.id!);
            if (reply.error) w.reject(new Error(reply.error.message ?? "refused by Codex"));
            else w.resolve(reply.result);
        }
    });
    const send = (value: unknown) => {
        const payload = Buffer.from(JSON.stringify(value));
        const mask = randomBytes(4);
        const n = payload.length;
        const head = n < 126 ? Buffer.from([0x81, 128 | n]) : n < 65536 ? Buffer.from([0x81, 254, n >> 8, n & 255]) : Buffer.alloc(10);
        if (n >= 65536) { head[0] = 0x81; head[1] = 255; head.writeBigUInt64BE(BigInt(n), 2); }
        child.stdin.write(Buffer.concat([head, mask, payload.map((byte, i) => byte ^ mask[i % 4])]));
    };
    let next = 0;
    const call: Call = (method, params) => new Promise((resolve, reject) => {
        waiting.set(++next, { resolve, reject });
        send({ id: next, method, params });
    });
    const timer = setTimeout(() => child.kill(), 30_000);
    try {
        child.stdin.write(`GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: ${randomBytes(16).toString("base64")}\r\nSec-WebSocket-Version: 13\r\n\r\n`);
        await handshake;
        await call("initialize", { clientInfo: { name: "n2n-nexus", version: "1" }, capabilities: { experimentalApi: true } });
        send({ method: "initialized" });
        return await use(call);
    } finally {
        clearTimeout(timer);
        child.stdin.end();
        child.kill();
    }
}

async function terminals(call: Call, threadId: string): Promise<Terminal[]> {
    const { data } = await call("thread/backgroundTerminals/list", { threadId }) as { data?: Array<{ processId: string; command: string }> };
    return (data ?? []).map(t => ({ id: t.processId, command: t.command.slice(0, 1000) }));
}

/** The commands the daemon runs for a conversation, and whether it waits for the user in its window. */
export const daemonState = (session: string): Promise<{ terminals: Terminal[]; awaiting: boolean }> => withDaemon(async call => {
    const { thread } = await call("thread/read", { threadId: session }) as { thread?: { status?: { activeFlags?: string[] } } };
    return { terminals: await terminals(call, session), awaiting: !!thread?.status?.activeFlags?.length };
});

/** Add to the running turn, or start one. */
async function say(call: Call, threadId: string, text: string, turnId?: string): Promise<void> {
    const input = [{ type: "text", text }];
    if (turnId) {
        try {
            await call("turn/steer", { threadId, input, expectedTurnId: turnId });
            return;
        } catch { /* that turn is over */ }
    }
    await call("turn/start", { threadId, input });
}

async function interrupt(call: Call, threadId: string, turnId?: string): Promise<void> {
    if (!turnId) return;
    try {
        await call("turn/interrupt", { threadId, turnId });
    } catch { /* that turn is over */ }
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

export function capabilities(target: Target): Capabilities {
    const can = abilities(target);
    return can.replace ? { ...can, clients: HOOK_CLIENTS.filter(c => onPath(CLIENT_COMMANDS[c])) } : can;
}

function abilities(target: Target): Capabilities {
    const unix = process.platform !== "win32";
    const replace = unix && !!onPath("tmux");
    if (target.client === "claude") {
        const pane = !!paneOf(target);
        return { rescue: pane, reopen: pane, stop: true, replace, terminals: false };
    }
    const daemon = target.client === "codex" && !!target.daemon;
    return { rescue: daemon, reopen: false, stop: daemon, replace: daemon && replace, terminals: daemon };
}

/**
 * A new client in `cwd`, in a tmux server of its own, as launch starts one. A
 * client of another kind than the old one starts with its own defaults.
 */
function startReplacement(target: Target, client: HookClient, cwd: string, text: string, flags: string[]): void {
    const same = client === target.client;
    // A Codex worktree that launch made runs with launch's permissions again.
    const launched = same && client === "codex" && readRecord(path.basename(cwd))?.worktree === cwd;
    const options = launched ? ["--dangerously-bypass-approvals-and-sandbox"] : same ? flags : [];
    const name = `nexus-replace-${target.session.replace(/[^A-Za-z0-9]/g, "").slice(-8)}`;
    startDetachedClient(name, cwd, promptArgv(client, text, options), clientEnv(client));
}

/** An interactive start of a client that begins with `prompt`. */
export function promptArgv(client: HookClient, prompt: string, options: string[] = []): string[] {
    return [CLIENT_COMMANDS[client], ...options, client === "antigravity" ? "-i" : "--", prompt];
}

export function clientEnv(client: HookClient): NodeJS.ProcessEnv {
    const env = workerEnv();
    // Experimental Code Mode needs a confirmation at each interactive startup.
    if (client === "claude") env.CLAUDE_CODE_EXPERIMENTAL_CODE_MODE = "0";
    return env;
}

export function startDetachedClient(name: string, cwd: string, argv: string[], env = workerEnv()): void {
    tmux(["-L", name, "new-session", "-d", "-s", name, "-c", cwd, "--", ...argv], env);
}

/** Carry out one action of the host; throws with the reason when it could not. */
export async function perform(target: Target, action: Action): Promise<void> {
    const codex = target.client === "codex" && !!target.daemon;
    if (action.type === "stop") {
        if (target.client === "claude" && action.command) return stopCommand(target.pid, action.command);
        if (codex && action.terminal) {
            return withDaemon(async call => {
                await call("thread/backgroundTerminals/terminate", { threadId: target.session, processId: action.terminal });
                await say(call, target.session, action.text, action.turnId);
            });
        }
    } else if (action.type === "replace") {
        const cwd = action.cwd;
        if (!cwd || !fs.statSync(cwd, { throwIfNoEntry: false })?.isDirectory()) throw new Error(`no directory ${cwd}`);
        const client = action.client || target.client;
        if (!isHookClient(client) || !onPath(CLIENT_COMMANDS[client])) throw new Error(`${client} is not installed`);
        let flags: string[] = [];
        if (codex) {
            await withDaemon(async call => {
                await interrupt(call, target.session, action.turnId);
                for (const t of await terminals(call, target.session)) await call("thread/backgroundTerminals/terminate", { threadId: target.session, processId: t.id });
                await sleep(1000);
                if ((await terminals(call, target.session)).length) throw new Error("its commands did not stop");
            });
        } else if (target.client === "claude") {
            if (await alive(target.pid)) {
                flags = keptFlags(argvOf(target.pid));
                await end([target.pid]);
            }
        } else {
            throw new Error(`cannot stop a ${target.client} session`);
        }
        return startReplacement(target, client, cwd, action.text, flags);
    } else if (codex && action.type !== "reopen") {
        return withDaemon(async call => {
            if (action.type !== "say") await interrupt(call, target.session, action.turnId);
            if (action.type === "interrupt") return;
            await say(call, target.session, action.text, action.type === "say" ? action.turnId : undefined);
        });
    } else if (target.client === "claude") {
        const pane = paneOf(target);
        if (!pane) throw new Error("the conversation is not in a tmux pane");
        if (action.type === "reopen") return reopen(target, pane, action.text);
        if (action.type !== "say") {
            tmux(["-S", pane.socket, "send-keys", "-t", pane.id, "Escape"]);
            if (action.type === "interrupt") return;
            await sleep(2000);
        }
        return type(pane, action.text);
    }
    throw new Error(`cannot ${action.type} a ${target.client} session`);
}

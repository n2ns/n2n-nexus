import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { spawn, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import dgram from "node:dgram";
import fs from "node:fs";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

import { DISCOVERY_QUERY, MAX_TITLE_CHARS, WAKE_RETRY_FIRST_DELAY_MS, WAKE_RETRY_MAX_DELAY_MS } from "../src/contract.js";
import { hookClientPid } from "../src/cli/client-process.js";
import { OFFLINE_RECHECK_MS, agentapiProgram, nextQueueRetry, waitForWake } from "../src/cli/hook.js";
import { machineInfo } from "../src/cli/machine.js";
import { NexusClient, NexusToolError, NexusTransportError, REQUEST_TIMEOUT_CODE } from "../src/client/nexus-client.js";
import { ENTRY, REPO, cliEnv, runCli, type CliResult } from "./helpers/cli.js";
import { closedPort, listen } from "./helpers/http.js";
import { cleanupExecutables, writeExecutable } from "./helpers/executable.js";

// Tests the built CLI (built by the globalSetup).
const TMP = path.join(REPO, "tests", "tmp", "hook-cli");
const HOME = path.join(TMP, "home");
const wakePath = (session: string) => path.join(HOME, ".local/state/n2n-nexus/claude-wake", session);

function runHook(args: string[], stdin: string, env: NodeJS.ProcessEnv = {}, cwd?: string, entry = ENTRY): Promise<CliResult> {
    // CODEX_HOME points at an empty folder unless a test sets it: never read the user's own Codex state.
    // The home directory holds the wake files of Claude conversations.
    return runCli(["hook", ...args], { env: cliEnv({ NEXUS_ENDPOINT: "", CODEX_HOME: path.join(TMP, "no-codex-home"), HOME, USERPROFILE: HOME, ...env }), stdin, cwd, entry });
}

/**
 * The machine a hook run with WSL_DISTRO_NAME=`distro` must report, worked out here and not by
 * the code under test (the host name alone is its own: machine.test.ts covers how it is read).
 */
function expectedMachine(distro: string) {
    let platform: string = process.platform;
    if (platform === "linux") {
        let version = "";
        try {
            version = fs.readFileSync("/proc/version", "utf8");
        } catch {
            // no /proc: plain Linux
        }
        if (/microsoft/i.test(version)) platform = "wsl";
    }
    return { hostname: machineInfo().hostname, platform, environment: platform === "wsl" ? distro : "", utcOffset: 0 - new Date().getTimezoneOffset() };
}

type FakeDaemon = {
    endpoint: string;
    requests: Array<{ url: string; body: unknown }>;
    activeConnections: () => number;
    respond: (body: Record<string, unknown>) => { delayMs?: number; status?: number; raw: string };
    close: () => Promise<void>;
};

async function startFakeDaemon(): Promise<FakeDaemon> {
    const fake: Partial<FakeDaemon> = { requests: [], respond: () => ({ raw: JSON.stringify({ output: null }) }) };
    const sockets = new Set<net.Socket>();
    const replies = new Set<NodeJS.Timeout>();
    const { server, endpoint } = await listen((req, res) => {
        let raw = "";
        req.setEncoding("utf8").on("data", (chunk) => { raw += chunk; });
        req.on("end", () => {
            const body = JSON.parse(raw) as Record<string, unknown>;
            // A monitor also reports the usage of the models, at times of its own: usage.test.ts has that.
            if ((body.input as { hook_event_name?: string } | undefined)?.hook_event_name === "UsageReport") {
                res.writeHead(200, { "Content-Type": "application/json" });
                res.end(JSON.stringify({ output: null }));
                return;
            }
            fake.requests!.push({ url: req.url ?? "", body });
            const reply = fake.respond!(body);
            const timer = setTimeout(() => {
                replies.delete(timer);
                if (res.destroyed) return;
                res.writeHead(reply.status ?? 200, { "Content-Type": "application/json" });
                res.end(reply.raw);
            }, reply.delayMs ?? 0);
            replies.add(timer);
        });
    });
    server.on("connection", (socket) => { sockets.add(socket); socket.on("close", () => sockets.delete(socket)); });
    fake.activeConnections = () => sockets.size;
    fake.endpoint = endpoint;
    fake.close = () => new Promise<void>((resolve) => {
        for (const timer of replies) clearTimeout(timer);
        for (const socket of sockets) socket.destroy();
        server.close(() => resolve());
    });
    return fake as FakeDaemon;
}

async function toolsAnswer(port: number): Promise<boolean> {
    return new Promise((resolve) => {
        const req = http.get(`http://127.0.0.1:${port}/api/tools`, { timeout: 1000 }, (res) => {
            res.resume();
            resolve(res.statusCode === 200);
        });
        req.on("error", () => resolve(false));
        req.on("timeout", () => req.destroy());
    });
}

async function waitFor(check: () => boolean, timeoutMs: number): Promise<boolean> {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
        if (check()) return true;
        await new Promise((resolve) => setTimeout(resolve, 50));
    }
    return check();
}

afterAll(async () => {
    fs.rmSync(TMP, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
});

describe("n2n-nexus hook, forwarding", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });

    it("forwards the sub-agent a tool event fires in (agent_id), not its type", async () => {
        const stdin = { hook_event_name: "PreToolUse", session_id: "s1", cwd: "/work", tool_use_id: "t1", tool_name: "Bash", agent_id: "agent-1", agent_type: "general-purpose" };
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ ...stdin, tool_input_digest: "b".repeat(64) }), { WSL_DISTRO_NAME: "Test_Distro" });
        expect(fake.requests).toEqual([{
            url: "/api/hook",
            body: { client: "claude", input: { hook_event_name: "PreToolUse", session_id: "s1", cwd: "/work", tool_use_id: "t1", tool_name: "Bash", agent_id: "agent-1", machine: expectedMachine("Test_Distro") } }
        }]);
    });

    it("names the turn of a Codex event as its prompt, and sends an Interrupt once within the limit Codex sets", async () => {
        const stdin = { hook_event_name: "Interrupt", session_id: "s1", cwd: "/work", turn_id: "turn-1", permission_mode: "default" };
        await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify(stdin), { WSL_DISTRO_NAME: "Test_Distro" });
        expect(fake.requests.map((r) => r.body)).toEqual([
            { client: "codex", input: { hook_event_name: "Interrupt", session_id: "s1", cwd: "/work", prompt_id: "turn-1", machine: expectedMachine("Test_Distro") } }
        ]);
        fake.respond = () => ({ delayMs: 5000, raw: JSON.stringify({ output: null }) });
        const slow = await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify(stdin));
        expect(slow.ms).toBeLessThan(3000);
        expect(fake.requests).toHaveLength(2);
    });

    it("leaves an address that did not answer alone for a minute, except when a turn begins or ends", async () => {
        const mark = path.join(HOME, ".n2n-nexus", "unreachable-endpoint");
        const send = (event: string, endpoint = fake.endpoint) => runHook(["claude", "--endpoint", endpoint], JSON.stringify({ hook_event_name: event, session_id: "s1", cwd: "/work", tool_name: "Bash", tool_use_id: "t1" }));
        const events = () => fake.requests.map((r) => ((r.body as { input: { hook_event_name: string } }).input.hook_event_name));
        const silent = () => { fs.mkdirSync(path.dirname(mark), { recursive: true }); fs.writeFileSync(mark, fake.endpoint + "\n"); };
        for (const event of ["SessionStart", "UserPromptSubmit", "Stop"]) {
            silent();
            for (const tool of ["PreToolUse", "PostToolUse", "PostToolBatch"]) {
                const skipped = await send(tool);
                expect(skipped).toMatchObject({ code: 0, stdout: "" });
                expect(skipped.stderr).toContain("did not answer");
            }
            expect(events()).toEqual([]);
            await send(event);
            expect(fs.existsSync(mark)).toBe(false);
            await send("PostToolUse");
            expect(events()).toEqual([event, "PostToolUse"]);
            fake.requests.length = 0;
        }
        // Another address is not concerned, and after a minute a tool call tries again.
        fs.writeFileSync(mark, "http://192.0.2.1:5688\n");
        await send("PostToolUse");
        expect(events()).toEqual(["PostToolUse"]);
        silent();
        fs.utimesSync(mark, new Date(Date.now() - 61_000), new Date(Date.now() - 61_000));
        await send("PostToolUse");
        expect(events()).toEqual(["PostToolUse", "PostToolUse"]);
        expect(fs.existsSync(mark)).toBe(false);
    });

    it("tries a silent address again for our own tools, whose calls need their PreToolUse", async () => {
        const mark = path.join(HOME, ".n2n-nexus", "unreachable-endpoint");
        fs.mkdirSync(path.dirname(mark), { recursive: true });
        fs.writeFileSync(mark, fake.endpoint + "\n");
        const event = { hook_event_name: "PreToolUse", session_id: "s1", cwd: "/work", tool_use_id: "t1" };
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ ...event, tool_name: "mcp__other__peers" }));
        expect(fake.requests).toEqual([]);
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ ...event, tool_name: "mcp__n2n-nexus__peers" }));
        expect(fake.requests).toHaveLength(1);
        expect(fs.existsSync(mark)).toBe(false);
    });

    it("sends the hooks of tool calls again once anything has reached the address: a wait, a heartbeat, the MCP adapter", async () => {
        const mark = path.join(HOME, ".n2n-nexus", "unreachable-endpoint");
        // The mark holds the address as it was configured, with or without a scheme.
        const silent = (address = fake.endpoint) => { fs.mkdirSync(path.dirname(mark), { recursive: true }); fs.writeFileSync(mark, address + "\n"); };
        const env = { HOME: process.env.HOME, USERPROFILE: process.env.USERPROFILE };
        Object.assign(process.env, { HOME, USERPROFILE: HOME });
        try {
            const client = new NexusClient({ endpoint: fake.endpoint });
            silent();
            fake.respond = () => ({ raw: JSON.stringify({ tools: [] }) });
            await client.callTool("peers", {}).catch(() => { });
            expect(fs.existsSync(mark)).toBe(false);
            silent(new URL(fake.endpoint).host);
            await client.hook({ client: "claude", input: { hook_event_name: "SessionPulse" } });
            expect(fs.existsSync(mark)).toBe(false);
            // A wait is answered only when a message comes: the connection counts.
            silent();
            fake.respond = () => ({ delayMs: 60_000, raw: "{}" });
            const wait = client.hook({ client: "claude", input: { hook_event_name: "BackgroundWait" } }, 5000).catch(() => { });
            await vi.waitFor(() => expect(fs.existsSync(mark)).toBe(false), 2000);
            await wait;
        } finally {
            for (const [key, value] of Object.entries(env)) if (value === undefined) delete process.env[key]; else process.env[key] = value;
        }
    }, 15_000);

    it("waits once, not at every tool call, for a computer that is off", async () => {
        // TEST-NET-1: nobody answers there. A network that refuses it at once leaves nothing to wait for.
        const send = (event: string) => runHook(["claude", "--endpoint", "http://192.0.2.1:5688"], JSON.stringify({ hook_event_name: event, session_id: "s1", cwd: "/work", tool_name: "Bash", tool_use_id: "t1" }));
        await send("PreToolUse");
        for (const event of ["PostToolUse", "PostToolBatch", "UserPromptSubmit"]) expect((await send(event)).ms).toBeLessThan(3000);
        fs.rmSync(path.join(HOME, ".n2n-nexus", "unreachable-endpoint"), { force: true });
    }, 30_000);

    it("matches reordered Claude inputs locally and never forwards a supplied digest, or the arguments of a call that asks nothing", async () => {
        const base = { session_id: "s1", cwd: "/work", tool_name: "Bash" };
        const pre = { ...base, hook_event_name: "PreToolUse", tool_use_id: "tool-1" };
        const request = { ...base, hook_event_name: "PermissionRequest" };
        const first = { z: [{ b: 1, a: "private" }, 2], a: true };
        const reordered = { a: true, z: [{ a: "private", b: 1 }, 2] };
        const changed = { a: true, z: [2, { a: "private", b: 1 }] };
        const expected = [];
        for (const [event, tool_input, normalized] of [
            [pre, first, reordered], [request, reordered, reordered], [request, changed, changed], [request, {}, {}]
        ] as const) {
            const payload = { ...event, tool_input, tool_input_digest: "a".repeat(64) };
            await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify(payload), { WSL_DISTRO_NAME: "Test_Distro" });
            const tool_input_digest = createHash("sha256").update(JSON.stringify(normalized)).digest("hex");
            expected.push({
                url: "/api/hook",
                body: { client: "claude", input: { ...event, tool_input_digest, machine: expectedMachine("Test_Distro"),
                    ...(event === request ? { approval_id: expect.any(String), approval: { kind: "permission", via: "approve", tool: "Bash", input: tool_input, truncated: false } } : {}) } }
            });
        }
        expect(fake.requests).toEqual(expected);
    });

    it("asks on until the user has answered on the phone, also after the connection broke, and prints the decision", async () => {
        const question = { question: "Which?", header: "Pick", options: [{ label: "One", description: "first", preview: "x" }], multiSelect: false };
        const ask = async (tool_name: string, tool_input: object, ...answers: object[]) => {
            fake.requests.length = 0;
            fake.respond = () => ({ raw: JSON.stringify({ output: answers.shift() }) });
            const stdin = { hook_event_name: "PermissionRequest", session_id: "s1", cwd: "/work", tool_name, tool_input };
            const { stdout } = await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify(stdin));
            const inputs = fake.requests.map((r) => (r.body as { input: { approval_id: string; approval: object } }).input);
            expect(new Set(inputs.map((input) => input.approval_id)).size).toBe(1);
            return { approval: inputs.at(-1)!.approval, count: inputs.length, decision: stdout && (JSON.parse(stdout) as { hookSpecificOutput: object }).hookSpecificOutput };
        };
        const decided = (decision: object) => ({ hookEventName: "PermissionRequest", decision });

        const asked = await ask("AskUserQuestion", { questions: [question] }, { approval_id: "x", timeout: true }, { approval: { allow: true, answers: { "Which?": "neither" } } });
        expect(asked).toEqual({
            count: 2,
            approval: { kind: "question", via: "approve", tool: "AskUserQuestion", input: { questions: [question] }, truncated: false,
                questions: [{ ...question, options: [{ label: "One", description: "first" }] }] },
            decision: decided({ behavior: "allow", updatedInput: { questions: [question], answers: { "Which?": "neither" } } })
        });
        const plan = await ask("ExitPlanMode", { plan: "p" }, { approval: { allow: false, message: "smaller" } });
        expect(plan.approval).toMatchObject({ kind: "plan", input: { plan: "p" } });
        expect(plan.decision).toEqual(decided({ behavior: "deny", message: "smaller" }));
        const file = await ask("mcp__n2n-nexus__send_file", { path: "/private/draft.png", text: "draft" }, { approval: { allow: true } });
        expect(file.approval).toMatchObject({ input: { path: "draft.png", text: "draft" } });
        expect(file.decision).toEqual(decided({ behavior: "allow" }));
        expect(JSON.stringify(fake.requests)).not.toContain("/private/");
        const agreed = await ask("ExitPlanMode", { plan: "p" }, { approval: { allow: true } });
        expect(agreed.decision).toEqual(decided({ behavior: "allow", updatedInput: { plan: "p" } }));
        const input = { content: "界".repeat(30_000) };
        const long = await ask("Write", input, { approval: { allow: true } });
        expect(long).toEqual({ count: 1, approval: { kind: "permission", via: "approve", tool: "Write", input, truncated: false },
            decision: decided({ behavior: "allow" }) });
    });

    it("takes what Codex asks from its tool call, and what a prompt answers", async () => {
        const base = { session_id: "s1", cwd: "/work" };
        const send = async (event: object) => {
            fake.requests.length = 0;
            await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ ...base, ...event }));
            return (fake.requests[0].body as { input: Record<string, unknown> }).input;
        };
        const tool_input = { questions: [{ title: "Color?", options: ["green", "red"] }] };
        expect((await send({ hook_event_name: "PreToolUse", tool_name: "request_user_input_async", tool_use_id: "c1", tool_input })).approval).toEqual({
            kind: "question", via: "say", tool: "request_user_input_async", input: tool_input, truncated: false,
            questions: [{ question: "Color?", header: "", options: [{ label: "green", description: "" }, { label: "red", description: "" }], multiSelect: false }]
        });
        const reply = [{ answer: "green", question: "Color?", questionItemId: JSON.stringify(["request_user_input_async", "c1", 0]) }];
        const prompt = `<send_user_message_question_reply>\n${JSON.stringify(reply)}\n</send_user_message_question_reply>`;
        const answered = await send({ hook_event_name: "UserPromptSubmit", prompt });
        expect(answered.answered_questions).toEqual([{ tool_use_id: "c1", question: 0 }]);
        expect(answered).not.toHaveProperty("prompt");
        expect(answered).not.toHaveProperty("user_prompt");
        expect((await send({ hook_event_name: "UserPromptSubmit", prompt: "  下一步？" })).user_prompt).toBe("  下一步？");
        expect(await send({ hook_event_name: "UserPromptSubmit", prompt: "[n2n-nexus] New: 1 message" })).not.toHaveProperty("user_prompt");
        // As Claude Code 2.1.358 submits the output of an asyncRewake hook.
        const wake = "<task-notification>\n<summary>Stop hook feedback</summary>\n</task-notification>\n<system-reminder>\nStop hook blocking error from command \"Stop\": [n2n-nexus] 1 new direct message";
        expect(await send({ hook_event_name: "UserPromptSubmit", prompt: wake })).not.toHaveProperty("user_prompt");
    });

    it("says what a Claude session left running and that a prompt is not the user's", async () => {
        const send = async (event: object) => {
            fake.requests.length = 0;
            await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ session_id: "s1", cwd: "/work", ...event }));
            return (fake.requests[0].body as { input: Record<string, unknown> }).input;
        };
        const stop = { hook_event_name: "Stop", last_assistant_message: "Compiling" };
        expect((await send({
            ...stop, background_tasks: [{ id: "b1", type: "shell", status: "running", command: "make all" }, { id: "a1", type: "subagent", status: "running" }],
            session_crons: [{ id: "c1", recurring: false, prompt: "look again" }, { id: "c2", recurring: true, prompt: "daily" }]
        })).running).toEqual(["make all", "", ""]);
        expect((await send({ ...stop, background_tasks: [] })).running).toEqual([]);
        expect(await send(stop)).not.toHaveProperty("running");
        const notice = await send({ hook_event_name: "UserPromptSubmit", prompt: "<task-notification>\n<task-id>b1</task-id>" });
        expect(notice.background_prompt).toBe(true);
        expect(notice).not.toHaveProperty("user_prompt");
    });

    it.each(["PostToolUse", "PostToolUseFailure", "PostToolBatch"])("keeps %s tool payloads out of the host request", async event => {
        const input = { hook_event_name: event, session_id: "s1", cwd: "/work" };
        const payload = { tool_input: { command: "private" }, tool_input_digest: "a".repeat(64), error: "private", tool_calls: [{ tool_response: "private" }] };
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ ...input, ...payload }), { WSL_DISTRO_NAME: "Test_Distro" });
        expect(fake.requests).toEqual([{
            url: "/api/hook",
            body: { client: "claude", input: { ...input, machine: expectedMachine("Test_Distro") } }
        }]);
    });

    it("names the prompt an interrupt belongs to", async () => {
        const input = { hook_event_name: "Interrupt", session_id: "s1", cwd: "/work", prompt_id: "p1", source: "user", reason: "stop" };
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ ...input, via: "terminal" }), { WSL_DISTRO_NAME: "Test_Distro" });
        expect(fake.requests).toEqual([{
            url: "/api/hook",
            body: { client: "claude", input: { ...input, machine: expectedMachine("Test_Distro") } }
        }]);
    });

    it("forwards only the contract fields and prints the output as one JSON line", async () => {
        const output = { hookSpecificOutput: { hookEventName: "PostToolUse", additionalContext: "[n2n-nexus] 1 unread" } };
        fake.respond = () => ({ raw: JSON.stringify({ output }) });
        const stdin = {
            hook_event_name: "PostToolUse", session_id: "s1", cwd: "/work", tool_use_id: "t1", tool_name: "Bash",
            transcript_path: "/tmp/t.jsonl", tool_input: { command: "ls" }, tool_response: { stdout: "x".repeat(10_000) }
        };
        const result = await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify(stdin), { WSL_DISTRO_NAME: "Test_Distro" });

        expect(result.code).toBe(0);
        expect(result.stdout).toBe(JSON.stringify(output) + "\n");
        expect(fake.requests).toEqual([{
            url: "/api/hook",
            body: { client: "claude", input: { hook_event_name: "PostToolUse", session_id: "s1", cwd: "/work", tool_use_id: "t1", tool_name: "Bash", machine: expectedMachine("Test_Distro") } }
        }]);
    });

    it("forwards Stop and SessionEnd fields for codex", async () => {
        await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "c1", stop_hook_active: true, last_assistant_message: "hi" }));
        await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionEnd", session_id: "c1", reason: "exit", source: "x" }));
        expect(fake.requests.map((r) => r.body)).toEqual([
            { client: "codex", input: { hook_event_name: "Stop", session_id: "c1", stop_hook_active: true, last_assistant_message: "hi", machine: machineInfo() } },
            { client: "codex", input: { hook_event_name: "SessionEnd", session_id: "c1", source: "x", reason: "exit", machine: machineInfo() } }
        ]);
    });

    it("prints nothing when the output is null", async () => {
        const result = await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "PostToolUse", session_id: "s" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(fake.requests).toHaveLength(1);
    });

    it("prefers --endpoint over NEXUS_ENDPOINT and falls back to NEXUS_ENDPOINT", async () => {
        const stdin = JSON.stringify({ hook_event_name: "SessionStart", session_id: "s" });
        await runHook(["claude", "--endpoint", fake.endpoint], stdin, { NEXUS_ENDPOINT: "http://127.0.0.2:1" });
        expect(fake.requests).toHaveLength(1);
        await runHook(["claude"], stdin, { NEXUS_ENDPOINT: fake.endpoint });
        expect(fake.requests).toHaveLength(2);
    });

    it("uploads the local images that the last answer links to, and names those it could not send", async () => {
        const dir = path.join(TMP, "pictures");
        fs.mkdirSync(path.join(dir, "out (1)"), { recursive: true });
        fs.writeFileSync(path.join(dir, "a b.png"), "one");
        fs.writeFileSync(path.join(dir, "out (1)", "b.jpg"), "two");
        const uploads: string[] = [];
        let input: Record<string, unknown> = {};
        const host = await listen((req, res) => {
            let raw = "";
            req.setEncoding("utf8").on("data", chunk => { raw += chunk; });
            req.on("end", () => {
                if (req.url !== "/api/attachments") {
                    input = JSON.parse(raw).input;
                    return res.end(JSON.stringify({ output: null }));
                }
                uploads.push(raw);
                const attachmentId = "00000000-0000-4000-8000-000000000001";
                res.end(JSON.stringify({ attachmentId, size: raw.length, sha256: createHash("sha256").update(raw).digest("hex") }));
            });
        });
        try {
            const text = "1. [Blue](<a b.png>)\n2. ![](" + pathToFileURL(path.join(dir, "out (1)", "b.jpg")).href + ")\n3. [Gone](gone.webp)\n"
                + "[again](a%20b.png) [site](https://example.com/c.png) [code](src/a.ts)\n```\n[sample](sample.png)\n```\n";
            await runHook(["claude", "--endpoint", host.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "s", cwd: dir, last_assistant_message: text }));
            expect(uploads.sort()).toEqual(["one", "two"]);
            expect(input.images).toEqual([
                { name: "Blue", filename: "a b.png", attachmentId: expect.any(String) },
                { name: "b.jpg", filename: "b.jpg", attachmentId: expect.any(String) },
                { name: "Gone", filename: "gone.webp" }
            ]);
        } finally {
            await host.close();
        }
    });

    it("gives up on a slow host for Stop as for other events", async () => {
        const output = { decision: "block", reason: "[n2n-nexus] new message" };
        fake.respond = () => ({ delayMs: 6_000, raw: JSON.stringify({ output }) });
        const [stop, post] = await Promise.all([
            runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "s" })),
            runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "PostToolUse", session_id: "s" }))
        ]);
        // Neither waited for the answer (it would have printed it): the requests timed out first.
        for (const result of [stop, post]) {
            expect(result).toMatchObject({ code: 0, stdout: "" });
            expect(result.stderr).toContain("timed out after 5000 ms");
        }
    }, 20_000);

    it("gives a SessionEnd a short budget, within Codex's 3 s SessionEnd limit", async () => {
        fake.respond = () => ({ delayMs: 4_000, raw: JSON.stringify({ output: null }) });
        const result = await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionEnd", session_id: "c1" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(result.ms).toBeLessThan(3_000);
        expect(fake.requests).toHaveLength(1);
    }, 20_000);

    it("stays silent on bad input, a bad client argument and a malformed response", async () => {
        const event = JSON.stringify({ hook_event_name: "UserPromptSubmit", session_id: "s" });
        const cases: CliResult[] = [];
        cases.push(await runHook(["claude", "--endpoint", fake.endpoint], "not json"));
        cases.push(await runHook(["claude", "--endpoint", fake.endpoint], "[1,2]"));
        cases.push(await runHook(["cursor", "--endpoint", fake.endpoint], event));
        cases.push(await runHook(["--endpoint", fake.endpoint], event));
        expect(fake.requests).toHaveLength(0);

        for (const raw of ["not json", JSON.stringify({ output: "text" }), JSON.stringify({ nope: 1 }), JSON.stringify({ output: [1] })]) {
            fake.respond = () => ({ raw });
            cases.push(await runHook(["claude", "--endpoint", fake.endpoint], event));
        }
        for (const result of cases) {
            expect(result.code).toBe(0);
            expect(result.stdout).toBe("");
            expect(result.stderr.trim().split("\n")).toHaveLength(1);
        }
    }, 20_000);
});

describe("n2n-nexus hook antigravity, forwarding", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });

    /** Run `hook antigravity <args>` with `stdin`; returns the result and the input it forwarded (undefined: none). */
    async function hook(args: string[], stdin: Record<string, unknown>) {
        fake.requests.length = 0;
        const result = await runHook(["antigravity", ...args, "--endpoint", fake.endpoint], JSON.stringify(stdin));
        const body = fake.requests[0]?.body as { client: string; input: Record<string, unknown> } | undefined;
        expect(fake.requests.length).toBeLessThanOrEqual(1);
        if (body) expect(body.client).toBe("antigravity");
        return { result, input: body?.input };
    }
    const base = { conversationId: "conv-1", cwd: "/home/u", workspacePaths: ["", "/work/a", "/work/b"], transcriptPath: "/t.jsonl", artifactDirectoryPath: "/a", modelName: "m" };

    it("maps SessionStart, its title from lastUserInput, and prints {} for a null output", async () => {
        const { result, input } = await hook(["SessionStart"], { ...base, hookEventName: "SessionStart", lastUserInput: `  ${"x".repeat(MAX_TITLE_CHARS + 5)}\nsecond line` });
        expect(result).toMatchObject({ code: 0, stdout: "{}\n", stderr: "" });
        expect(input).toEqual({ hook_event_name: "SessionStart", session_id: "conv-1", cwd: "/work/a", title: "x".repeat(MAX_TITLE_CHARS), monitor_id: expect.any(String), machine: machineInfo() });
    });

    it("sends the last answer of the turn from the transcript with a Stop, and goes on without a transcript", async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), "nexus-turn-text-"));
        const transcriptPath = path.join(dir, "transcript.jsonl");
        const stop = async () => (await hook(["Stop"], { ...base, transcriptPath, executionNum: 0 })).input!.last_assistant_message;
        const lines = (...records: object[]) => records.map((r) => JSON.stringify(r) + "\n").join("");
        const answer = (content?: string) => ({ source: "MODEL", type: "PLANNER_RESPONSE", content });
        try {
            expect(await stop()).toBeUndefined();
            const before = [{ type: "USER_INPUT", content: "hi" }, answer("Let me look."), { type: "GENERIC", content: "x".repeat(600_000) }];
            fs.writeFileSync(transcriptPath, lines(...before, answer("Shor"), answer()));
            expect(await stop()).toBe("Shor");
            // The full transcript beside it has long answers whole.
            const full = path.join(dir, "transcript_full.jsonl");
            fs.writeFileSync(full, lines(...before, answer("Shorter?\nGo on?"), answer()));
            expect(await stop()).toBe("Shorter?\nGo on?");
            // What was said before a long tool result, and nothing said since the last prompt.
            fs.writeFileSync(full, lines(...before));
            expect(await stop()).toBe("Let me look.");
            fs.writeFileSync(full, lines(...before, { type: "USER_INPUT", content: "next" }, answer()));
            fs.rmSync(transcriptPath);
            expect(await stop()).toBeUndefined();
            fs.writeFileSync(full, lines(...before, { type: "USER_INPUT", content: "again" }));
            const prompt = await hook(["PreInvocation"], { ...base, transcriptPath, invocationNum: 0 });
            expect(prompt.input?.user_prompt).toBe("again");
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });

    it("tells the user's prompt from a wake, and a turn that failed from one that answered", async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), "nexus-turn-text-"));
        const transcriptPath = path.join(dir, "transcript.jsonl");
        const write = (...records: object[]) => fs.writeFileSync(transcriptPath, records.map((r) => JSON.stringify(r) + "\n").join(""));
        const typed = (step_index: number) => ({ step_index, source: "USER_EXPLICIT", type: "USER_INPUT", content: "hi" });
        const sdk = (step_index: number) => ({ step_index, source: "SYSTEM_SDK", type: "SYSTEM_MESSAGE", content: "hook" });
        const answer = (step_index: number) => ({ step_index, source: "MODEL", type: "PLANNER_RESPONSE", content: "Old answer" });
        const begin = async (initialNumSteps: number) => (await hook(["PreInvocation"], { ...base, transcriptPath, invocationNum: 0, initialNumSteps, lastUserInput: "hi" })).input!;
        const stop = async (more: object) => (await hook(["Stop"], { ...base, transcriptPath, executionNum: 0, ...more })).input!;
        const error = "RESOURCE_EXHAUSTED, HTTP 429): Individual quota reached. Resets in 3h58m38s.";
        try {
            write(typed(0));
            expect(await begin(1)).toMatchObject({ user_prompt: "hi" });
            write(typed(0), sdk(1));
            expect(await begin(2)).toMatchObject({ user_prompt: "hi" });
            write(typed(0), sdk(1), answer(2));
            for (const input of [await begin(3), await begin(4)]) {     // a wake, and one after a step that failed
                expect(input).toMatchObject({ background_prompt: true });
                expect(input).not.toHaveProperty("user_prompt");
            }
            // The wake is written before the model fails: the answer before it belongs to another turn.
            write(typed(0), sdk(1), answer(2), { step_index: 3, source: "SYSTEM", type: "SYSTEM_MESSAGE", content: "wake" });
            const failed = await stop({ terminationReason: "ERROR", error });
            expect(failed).toMatchObject({ ended_by: "error" });
            expect(failed).not.toHaveProperty("last_assistant_message");
            expect(JSON.stringify(failed)).not.toContain("Individual");
            const wait = Date.parse(failed.quota_resets_at as string) - Date.now();
            expect(Math.abs(wait - ((3 * 60 + 58) * 60 + 38) * 1000)).toBeLessThan(10_000);
            expect(await stop({ terminationReason: "ERROR", error: "HTTP 429: quota reached. Resets in 40s." })).not.toHaveProperty("quota_resets_at");
            expect(await stop({ terminationReason: "USER_CANCELED" })).toMatchObject({ ended_by: "user" });
            expect(await stop({ terminationReason: "NO_TOOL_CALL" })).not.toHaveProperty("ended_by");
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    }, 30_000);

    it("maps PreInvocation by invocationNum and Stop by executionNum, with the registered event argument", async () => {
        // Historical payloads carry no hookEventName: the registered argument names the event.
        expect((await hook(["PreInvocation"], { ...base, invocationNum: 0 })).input).toMatchObject({ hook_event_name: "UserPromptSubmit", session_id: "conv-1" });
        expect((await hook(["PreInvocation"], { ...base, hookEventName: "PreInvocation", invocationNum: 3 })).input).toMatchObject({ hook_event_name: "PostToolUse" });
        expect((await hook(["Stop"], { ...base, hookEventName: "Stop", executionNum: 1, continuationActive: false, fullyIdle: false })).input)
            .toEqual({ hook_event_name: "Stop", session_id: "conv-1", cwd: "/work/a", stop_hook_active: true, machine: machineInfo() });
        expect((await hook(["Stop"], { ...base, executionNum: 0, continuationActive: true })).input).toMatchObject({ stop_hook_active: false });
        // Without an argument, hookEventName names it.
        expect((await hook([], { ...base, hookEventName: "PreInvocation", invocationNum: 0 })).input).toMatchObject({ hook_event_name: "UserPromptSubmit" });
        // cwd: the first workspace path, else cwd, else none.
        expect((await hook(["Stop"], { conversationId: "c", workspacePaths: [], cwd: "/home/u" })).input).toMatchObject({ cwd: "/home/u" });
        expect((await hook(["Stop"], { conversationId: "c" })).input).not.toHaveProperty("cwd");
    });

    it("forwards nothing for a sub-agent's events: its rootConversationId names another conversation", async () => {
        const sub = { ...base, conversationId: "conv-sub", rootConversationId: "conv-1" };
        for (const [args, stdin] of [[["SessionStart"], { ...sub, hookEventName: "SessionStart", lastUserInput: "task" }], [["PreInvocation"], { ...sub, invocationNum: 0 }],
            [["PreInvocation"], { ...sub, invocationNum: 2 }], [["Stop"], { ...sub, executionNum: 0 }]] as [string[], Record<string, unknown>][]) {
            const { result, input } = await hook(args, stdin);
            expect(result, args[0]).toMatchObject({ code: 0, stdout: "{}\n", stderr: "" });
            expect(input, args[0]).toBeUndefined();
        }
        // The root conversation names itself as its root.
        expect((await hook(["PreInvocation"], { ...base, rootConversationId: "conv-1", invocationNum: 0 })).input).toMatchObject({ hook_event_name: "UserPromptSubmit", session_id: "conv-1" });
    });

    it("prints the host's output as one JSON line and skips events the host does not handle", async () => {
        const output = { injectSteps: [{ systemMessage: { systemMessage: "[n2n-nexus] 1 new direct message" } }] };
        fake.respond = () => ({ raw: JSON.stringify({ output }) });
        expect((await hook(["PreInvocation"], { ...base, invocationNum: 0 })).result).toMatchObject({ code: 0, stdout: JSON.stringify(output) + "\n" });
        const skipped = await hook(["PostToolUse"], { ...base, hookEventName: "PostToolUse" });
        expect(skipped.result).toMatchObject({ code: 0, stdout: "{}\n", stderr: "" });
        expect(skipped.input).toBeUndefined();
    });

    it("gives up on a slow host for Stop as for other events of Antigravity", async () => {
        const output = { decision: "continue", reason: "[n2n-nexus] new message" };
        fake.respond = () => ({ delayMs: 6_000, raw: JSON.stringify({ output }) });
        const [stop, pre] = await Promise.all([
            runHook(["antigravity", "Stop", "--endpoint", fake.endpoint], JSON.stringify({ ...base, executionNum: 0 })),
            runHook(["antigravity", "PreInvocation", "--endpoint", fake.endpoint], JSON.stringify({ ...base, invocationNum: 1 }))
        ]);
        for (const result of [stop, pre]) {
            expect(result).toMatchObject({ code: 0, stdout: "" });
            expect(result.stderr).toContain("timed out after 5000 ms");
        }
    }, 20_000);
});

describe("n2n-nexus hook antigravity --wait", () => {
    let fake: FakeDaemon;
    let dir: string;
    beforeEach(async () => {
        fake = await startFakeDaemon();
        dir = path.join(TMP, "antigravity-wait");
        fs.rmSync(dir, { recursive: true, force: true });
        fs.mkdirSync(dir, { recursive: true });
    });
    afterEach(async () => { await fake.close(); });
    afterAll(() => cleanupExecutables());

    const SECRET = "csrf-secret-value-123";
    /** A fake agy that records each call's arguments and exits with the next code in ./codes (0 when none is left). */
    function fakeAgy(codes: number[]): { exe: string; calls: () => string[][] } {
        const record = path.join(dir, "agentapi.jsonl");
        const codesFile = path.join(dir, "codes.json");
        fs.writeFileSync(codesFile, JSON.stringify(codes));
        const exe = writeExecutable(path.join(dir, "agy"), `
const fs = require("node:fs");
fs.appendFileSync(${JSON.stringify(record)}, JSON.stringify({ args: process.argv.slice(2), token: process.env.ANTIGRAVITY_CSRF_TOKEN }) + "\\n");
const codes = JSON.parse(fs.readFileSync(${JSON.stringify(codesFile)}, "utf8"));
const code = codes.shift() ?? 0;
fs.writeFileSync(${JSON.stringify(codesFile)}, JSON.stringify(codes));
process.exit(code);
`);
        const calls = () => fs.existsSync(record) ? fs.readFileSync(record, "utf8").trim().split("\n").map((l) => JSON.parse(l) as { args: string[]; token: string }).map((c) => {
            expect(c.token).toBe(SECRET);                      // agentapi gets the credentials
            return c.args;
        }) : [];
        return { exe, calls };
    }
    const env = (exe: string, extra: NodeJS.ProcessEnv = {}) => ({
        ANTIGRAVITY_CONVERSATION_ID: "conv-9", ANTIGRAVITY_AGENTAPI_EXE: exe, ANTIGRAVITY_LS_ADDRESS: "127.0.0.1:1", ANTIGRAVITY_CSRF_TOKEN: SECRET, ...extra
    });
    /** Start the waiter; it never ends by itself, so the test ends it. */
    function startWaiter(environment: NodeJS.ProcessEnv, endpoint = fake.endpoint) {
        const child = spawn(process.execPath, [ENTRY, "hook", "antigravity", "--wait", "--endpoint", endpoint], { env: cliEnv({ NEXUS_ENDPOINT: "", ...environment }), stdio: ["ignore", "pipe", "pipe"] });
        let stderr = "";
        child.stderr.setEncoding("utf8").on("data", (chunk: string) => { stderr += chunk; });
        const exited = new Promise<number | null>((resolve) => child.on("close", resolve));
        return { child, stderr: () => stderr, stop: async () => { child.kill("SIGKILL"); await exited; } };
    }
    const events = () => fake.requests.map((r) => (r.body as { input: { hook_event_name: string } }).input.hook_event_name);
    const stamps: number[] = [];

    it("exits 1 without the variables Antigravity gives its commands, naming them and not their values", async () => {
        const result = await runHook(["antigravity", "--wait", "--endpoint", fake.endpoint], "", { ANTIGRAVITY_CONVERSATION_ID: "conv-9", ANTIGRAVITY_CSRF_TOKEN: SECRET });
        expect(result.code).toBe(1);
        expect(result.stdout).toBe("");
        expect(result.stderr).toContain("ANTIGRAVITY_AGENTAPI_EXE, ANTIGRAVITY_LS_ADDRESS not set");
        expect(result.stderr).not.toContain(SECRET);
        expect(fake.requests).toHaveLength(0);
    });

    it("hands each wake to agentapi send-message once, reports it, and goes on waiting after timeouts", async () => {
        const agy = fakeAgy([0]);
        let waits = 0;
        fake.respond = (body) => {
            const input = body.input as { hook_event_name: string };
            if (input.hook_event_name !== "BackgroundWait") return { raw: JSON.stringify({ output: null }) };
            waits++;
            return { raw: JSON.stringify({ output: waits === 2 ? { wake: "line one\nline \"two\" & more", dispatchId: "d1" } : { timeout: true } }), delayMs: waits > 3 ? 60_000 : 0 };
        };
        const waiter = startWaiter(env(agy.exe));
        expect(await waitFor(() => waits >= 4, 10_000)).toBe(true);
        await waiter.stop();
        expect(agy.calls()).toEqual([["agentapi", "send-message", "conv-9", "line one\nline \"two\" & more"]]);
        expect(events().slice(0, 4)).toEqual(["BackgroundWait", "BackgroundWait", "WakeResult", "BackgroundWait"]);
        expect(fake.requests[2].body).toEqual({ client: "antigravity", input: { hook_event_name: "WakeResult", session_id: "conv-9", dispatch_id: "d1", ok: true } });
        expect(fake.requests[0].body).toEqual({ client: "antigravity", input: { hook_event_name: "BackgroundWait", session_id: "conv-9" } });
        expect(JSON.stringify(fake.requests)).not.toContain(SECRET);       // the credentials never reach the host
        expect(waiter.stderr()).toBe("");
    }, 20_000);

    it("keeps running when the host answers that the conversation has ended, and asks again only later", async () => {
        // An ended background command would make Antigravity start a new turn and bring the conversation back.
        const agy = fakeAgy([]);
        fake.respond = () => ({ raw: JSON.stringify({ output: { offline: true } }) });
        const waiter = startWaiter(env(agy.exe));
        let exited = false;
        waiter.child.on("close", () => { exited = true; });
        await new Promise((resolve) => setTimeout(resolve, 3000));
        expect(exited).toBe(false);
        expect(events()).toEqual(["BackgroundWait"]);
        expect(OFFLINE_RECHECK_MS).toBe(60_000);
        expect(agy.calls()).toEqual([]);
        await waiter.stop();
    }, 20_000);

    it("backs off after a null answer, a refusing host and consecutive failed sends, doubling the delay", async () => {
        const agy = fakeAgy([1, 1]);
        stamps.length = 0;
        let n = 0;
        fake.respond = (body) => {
            const input = body.input as { hook_event_name: string };
            if (input.hook_event_name !== "BackgroundWait") return { raw: JSON.stringify({ output: null }) };
            stamps.push(Date.now());
            n++;
            if (n === 1) return { raw: JSON.stringify({ output: null }) };                                  // session not known yet
            if (n === 2) return { status: 400, raw: JSON.stringify({ ok: false, error: "Invalid hook request" }) }; // the host refuses it
            if (n === 3) return { raw: JSON.stringify({ output: { wake: "hi", dispatchId: "d2" } }) };
            if (n === 4) return { raw: JSON.stringify({ output: { wake: "hi", dispatchId: "d2b" } }) };     // host undid d2 and re-delivers
            return { raw: JSON.stringify({ output: { timeout: true } }), delayMs: 60_000 };
        };
        const waiter = startWaiter(env(agy.exe));
        expect(await waitFor(() => n >= 5, 20_000)).toBe(true);
        await waiter.stop();
        const gaps = stamps.slice(1, 5).map((t, i) => t - stamps[i]);
        expect(gaps[0]).toBeGreaterThanOrEqual(WAKE_RETRY_FIRST_DELAY_MS - 50);
        expect(gaps[1]).toBeGreaterThanOrEqual(2 * WAKE_RETRY_FIRST_DELAY_MS - 50);
        // The first wake resets the host-unreachable backoff so the first failed send waits the first delay;
        // consecutive failed sends double the delay instead of resetting it on every re-delivered wake.
        expect(gaps[2]).toBeGreaterThanOrEqual(WAKE_RETRY_FIRST_DELAY_MS - 50);
        expect(gaps[2]).toBeLessThan(2 * WAKE_RETRY_FIRST_DELAY_MS);
        expect(gaps[3]).toBeGreaterThanOrEqual(2 * WAKE_RETRY_FIRST_DELAY_MS - 50);
        expect(fake.requests.find((r) => (r.body as { input: { hook_event_name: string } }).input.hook_event_name === "WakeResult")?.body)
            .toEqual({ client: "antigravity", input: { hook_event_name: "WakeResult", session_id: "conv-9", dispatch_id: "d2", ok: false } });
        expect(agy.calls()).toEqual([["agentapi", "send-message", "conv-9", "hi"], ["agentapi", "send-message", "conv-9", "hi"]]);
        expect(waiter.stderr()).toContain("agentapi send-message failed (exit code 1)");
        expect(waiter.stderr()).not.toContain(SECRET);
    }, 30_000);

    it("reports a wake to the host that sent it, found by discovery, and does not send it again when the report fails", async () => {
        const agy = fakeAgy([0]);
        // The chosen host is gone from its address; discovery finds the fake daemon, which sends the wake.
        const home = path.join(dir, "home");
        fs.mkdirSync(path.join(home, ".n2n-nexus"), { recursive: true });
        fs.writeFileSync(path.join(home, ".n2n-nexus", "chosen-host.json"), JSON.stringify({ id: "a", name: "pc", endpoint: `http://127.0.0.1:${await closedPort()}` }));
        const udp = dgram.createSocket({ type: "udp4", reuseAddr: true });
        await new Promise<void>((resolve) => udp.bind(0, () => resolve()));
        const reply = Buffer.from(JSON.stringify({ service: "n2n-nexus", version: "test", host: "0.0.0.0", port: Number(new URL(fake.endpoint).port), hostId: "a", name: "pc" }));
        udp.on("message", (msg, rinfo) => { if (msg.toString("utf8") === DISCOVERY_QUERY) udp.send(reply, rinfo.port, rinfo.address); });
        let waits = 0;
        fake.respond = (body) => {
            const input = body.input as { hook_event_name: string };
            if (input.hook_event_name === "WakeResult") return { status: 500, raw: JSON.stringify({ ok: false, error: "boom" }) };
            waits++;
            return { raw: JSON.stringify({ output: waits === 1 ? { wake: "found you", dispatchId: "d3" } : { timeout: true } }), delayMs: waits > 1 ? 60_000 : 0 };
        };
        const waiter = startWaiter(env(agy.exe, { HOME: home, USERPROFILE: home, NEXUS_DISCOVERY_PORT: String(udp.address().port) }), "discover");
        try {
            expect(await waitFor(() => waits >= 2, 15_000)).toBe(true);
        } finally {
            await waiter.stop();
            udp.close();
        }
        expect(events()).toEqual(["BackgroundWait", "WakeResult", "BackgroundWait"]);
        expect(fake.requests[1].body).toEqual({ client: "antigravity", input: { hook_event_name: "WakeResult", session_id: "conv-9", dispatch_id: "d3", ok: true } });
        expect(agy.calls()).toEqual([["agentapi", "send-message", "conv-9", "found you"]]);
    }, 30_000);

    it("finds the executable a .cmd wrapper runs agentapi with", () => {
        const wrapper = path.join(dir, "agentapi.cmd");
        fs.writeFileSync(wrapper, `@echo off\r\n"C:\\Program Files\\Antigravity\\agy.exe" agentapi %*\r\n`);
        expect(agentapiProgram(wrapper)).toBe("C:\\Program Files\\Antigravity\\agy.exe");
        fs.writeFileSync(wrapper, `@echo off\r\n"%~dp0bin\\agy.exe" agentapi %*\r\n`);
        expect(agentapiProgram(wrapper)).toBe(path.join(dir, "bin\\agy.exe"));
        fs.writeFileSync(wrapper, "@echo off\r\nexit 1\r\n");
        expect(agentapiProgram(wrapper)).toBeNull();
        expect(agentapiProgram("/opt/agy/agy")).toBe("/opt/agy/agy");
    });

    it("keeps running when stderr is closed and a failed wake logs a note (EPIPE)", async () => {
        const agy = fakeAgy([1, 0]);
        let waits = 0;
        fake.respond = (body) => {
            const input = body.input as { hook_event_name: string };
            if (input.hook_event_name !== "BackgroundWait") return { raw: JSON.stringify({ output: null }) };
            waits++;
            return { raw: JSON.stringify({ output: waits <= 2 ? { wake: "hi", dispatchId: `d-${waits}` } : { timeout: true } }), delayMs: waits > 2 ? 60_000 : 0 };
        };
        const child = spawn(process.execPath, [ENTRY, "hook", "antigravity", "--wait", "--endpoint", fake.endpoint], {
            env: cliEnv(env(agy.exe)),
            stdio: ["ignore", "ignore", "pipe"]
        });
        child.stderr.destroy();
        let prematureExit: number | null | undefined;
        child.on("close", (code) => { prematureExit = code; });
        try {
            expect(await waitFor(() => waits >= 2 || prematureExit !== undefined, 5_000)).toBe(true);
            expect(prematureExit).toBeUndefined();
        } finally {
            child.kill("SIGKILL");
        }
    }, 15_000);
});

describe("n2n-nexus hook, conversation title", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });

    /** A Claude transcript: `head` records, then filler lines up to `fillerBytes`, then `tail` records. */
    function transcript(name: string, head: object[], tail: object[], fillerBytes = 0): string {
        fs.mkdirSync(TMP, { recursive: true });
        const file = path.join(TMP, `${name}.jsonl`);
        const line = JSON.stringify({ type: "assistant", message: { content: "x".repeat(1000) } }) + "\n";
        const lines = [
            ...head.map((r) => JSON.stringify(r) + "\n"),
            line.repeat(Math.ceil(fillerBytes / line.length)),
            ...tail.map((r) => JSON.stringify(r) + "\n")
        ];
        fs.writeFileSync(file, lines.join(""));
        return file;
    }

    /** Run the hook and return the input it forwarded. */
    async function forwarded(client: string, stdin: Record<string, unknown>, env: NodeJS.ProcessEnv = {}): Promise<Record<string, unknown>> {
        fake.requests.length = 0;
        const result = await runHook([client, "--endpoint", fake.endpoint], JSON.stringify(stdin), env);
        expect(result).toMatchObject({ code: 0, stderr: "" });
        // A Claude SessionStart names the file to watch, whatever the host answers.
        if (client !== "claude" || stdin.hook_event_name !== "SessionStart") expect(result.stdout).toBe("");
        expect(fake.requests).toHaveLength(1);
        return (fake.requests[0].body as { input: Record<string, unknown> }).input;
    }

    it("forwards what Claude Code and Codex say at the end of a turn", async () => {
        for (const client of ["claude", "codex"]) {
            expect((await forwarded(client, { hook_event_name: "Stop", session_id: "s", last_assistant_message: "Go on?" })).last_assistant_message).toBe("Go on?");
        }
    });

    it("forwards the last custom title of a Claude transcript before its automatic title", async () => {
        const file = transcript("claude-titles", [], [
            { type: "custom-title", customTitle: "Old name", sessionId: "s" },
            { type: "ai-title", aiTitle: "Auto title", sessionId: "s" },
            { type: "custom-title", customTitle: "  Renamed  ", sessionId: "s" },
            { type: "ai-title", aiTitle: "Later auto title", sessionId: "s" }
        ], 300 * 1024);
        const input = await forwarded("claude", { hook_event_name: "UserPromptSubmit", session_id: "s", transcript_path: file, prompt: "hi" });
        expect(input).toEqual({ hook_event_name: "UserPromptSubmit", session_id: "s", user_prompt: "hi", title: "Renamed", machine: machineInfo(), monitor_id: expect.any(String) });
    });

    it("forwards the automatic title when the transcript has no custom one", async () => {
        const file = transcript("claude-ai-title", [], [{ type: "ai-title", aiTitle: "First", sessionId: "s" }, { type: "ai-title", aiTitle: "Second", sessionId: "s" }]);
        expect((await forwarded("claude", { hook_event_name: "Stop", session_id: "s", transcript_path: file })).title).toBe("Second");
    });

    it("finds a title that is only at the start of a long transcript", async () => {
        const file = transcript("claude-head-title", [{ type: "ai-title", aiTitle: "From the start", sessionId: "s" }], [], 600 * 1024);
        expect((await forwarded("claude", { hook_event_name: "SessionStart", session_id: "s", transcript_path: file })).title).toBe("From the start");
    });

    it("keeps the first line of a title, cut to MAX_TITLE_CHARS characters", async () => {
        const long = transcript("claude-long-title", [], [{ type: "custom-title", customTitle: "界".repeat(100), sessionId: "s" }]);
        expect((await forwarded("claude", { hook_event_name: "Stop", session_id: "s", transcript_path: long })).title).toBe("界".repeat(MAX_TITLE_CHARS));
        const multi = transcript("claude-multiline-title", [], [{ type: "ai-title", aiTitle: "\n  First line \nsecond line", sessionId: "s" }]);
        expect((await forwarded("claude", { hook_event_name: "Stop", session_id: "s", transcript_path: multi })).title).toBe("First line");
    });

    it("forwards no title when the transcript is missing", async () => {
        const input = await forwarded("claude", { hook_event_name: "SessionStart", session_id: "s", transcript_path: path.join(TMP, "no-such.jsonl") });
        expect(input).toEqual({ hook_event_name: "SessionStart", session_id: "s", machine: machineInfo(), monitor_id: expect.any(String) });
    });

    it("reads no title on PostToolUse", async () => {
        const file = transcript("claude-post-tool", [], [{ type: "custom-title", customTitle: "Named", sessionId: "s" }]);
        const input = await forwarded("claude", { hook_event_name: "PostToolUse", session_id: "s", transcript_path: file, tool_use_id: "t", tool_name: "Bash" });
        expect(input).not.toHaveProperty("title");
    });

    it("forwards a Codex thread's name before its title, from the newest state database", async () => {
        const home = path.join(TMP, "codex-home");
        fs.mkdirSync(home, { recursive: true });
        const { DatabaseSync } = await import("node:sqlite");
        const databases: Array<[string, Array<[string, string, string]>]> = [
            ["state_2.sqlite", [["c1", "stale", "stale"]]],
            ["state_5.sqlite", [["c1", "My thread", "first prompt"], ["c2", "", "What is\nthis?"]]]
        ];
        for (const [file, rows] of databases) {
            const db = new DatabaseSync(path.join(home, file));
            db.exec("CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT, title TEXT NOT NULL)");
            for (const row of rows) db.prepare("INSERT INTO threads VALUES (?, ?, ?)").run(...row);
            db.close();
        }
        const env = { CODEX_HOME: home };
        expect((await forwarded("codex", { hook_event_name: "Stop", session_id: "c1" }, env)).title).toBe("My thread");
        expect((await forwarded("codex", { hook_event_name: "UserPromptSubmit", session_id: "c2" }, env)).title).toBe("What is");
        expect(await forwarded("codex", { hook_event_name: "SessionStart", session_id: "c3" }, env)).not.toHaveProperty("title");
        expect(await forwarded("codex", { hook_event_name: "PostToolUse", session_id: "c1" }, env)).not.toHaveProperty("title");
    });

    it("reads no title for a pi session from Codex's state database, even when a Codex thread has its id", async () => {
        const home = path.join(TMP, "codex-home-pi");
        fs.mkdirSync(home, { recursive: true });
        const { DatabaseSync } = await import("node:sqlite");
        const db = new DatabaseSync(path.join(home, "state_1.sqlite"));
        db.exec("CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT, title TEXT NOT NULL)");
        db.prepare("INSERT INTO threads VALUES (?, ?, ?)").run("p1", "A Codex thread", "first prompt");
        db.close();
        const env = { CODEX_HOME: home };
        expect((await forwarded("codex", { hook_event_name: "SessionStart", session_id: "p1" }, env)).title).toBe("A Codex thread");
        for (const event of ["SessionStart", "UserPromptSubmit", "Stop"]) {
            expect(await forwarded("pi", { hook_event_name: event, session_id: "p1" }, env)).not.toHaveProperty("title");
        }
    });

    it("forwards no Codex title without a state database", async () => {
        const home = path.join(TMP, "codex-empty-home");
        fs.mkdirSync(home, { recursive: true });
        expect(await forwarded("codex", { hook_event_name: "SessionStart", session_id: "c1" }, { CODEX_HOME: home })).toEqual({ hook_event_name: "SessionStart", session_id: "c1", monitor_id: expect.any(String), machine: machineInfo() });
        expect(await forwarded("codex", { hook_event_name: "Stop", session_id: "c1" }, { CODEX_HOME: path.join(TMP, "no-such-home") })).not.toHaveProperty("title");
    });
});

describe("NexusClient, error status with a non-object body", () => {
    it("rejects with the status instead of crashing the process", async () => {
        const server = await listen((req, res) => {
            req.resume();
            req.on("end", () => { res.writeHead(500, { "Content-Type": "application/json" }); res.end("null"); });
        });
        try {
            const client = new NexusClient({ endpoint: server.endpoint, timeoutMs: 2000 });
            await expect(client.hook({ client: "claude", input: {} })).rejects.toMatchObject({ name: "NexusToolError", message: "HTTP 500", status: 500 });
        } finally {
            await server.close();
        }
    });

    it("rejects a tool call answered 200 with a non-object body as a transport error", async () => {
        const server = await listen((req, res) => {
            req.resume();
            req.on("end", () => { res.writeHead(200, { "Content-Type": "application/json" }); res.end("null"); });
        });
        try {
            const client = new NexusClient({ endpoint: server.endpoint, timeoutMs: 2000 });
            await expect(client.callTool("peers", {})).rejects.toBeInstanceOf(NexusTransportError);
        } finally {
            await server.close();
        }
    });
});

describe("waitForWake recovery", () => {
    const endpoint = "http://127.0.0.1:5799";
    beforeEach(() => { vi.useFakeTimers(); });
    afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); });

    it.each(["ECONNREFUSED", "ECONNRESET", REQUEST_TIMEOUT_CODE])("resumes the same wait after %s", async (code) => {
        const hook = vi.spyOn(NexusClient.prototype, "hook")
            .mockRejectedValueOnce(new NexusTransportError("host restarting", code))
            .mockResolvedValueOnce({ output: { wake: "hello after restart", dispatchId: "d1" } });
        const result = expect(waitForWake("codex", "s", endpoint, 600_000)).resolves.toMatchObject({ text: "hello after restart", dispatchId: "d1", endpoint });
        await Promise.all([result, vi.advanceTimersByTimeAsync(1000)]);
        expect(hook).toHaveBeenCalledTimes(2);
    });

    it("asks a host that was away for long again within 30 seconds", async () => {
        const hook = vi.spyOn(NexusClient.prototype, "hook").mockRejectedValue(new NexusTransportError("offline", "ECONNREFUSED"));
        const result = waitForWake("codex", "s", endpoint, 24 * 3600_000);
        await vi.advanceTimersByTimeAsync(3 * 3600_000);
        hook.mockResolvedValue({ output: { wake: "back", dispatchId: "d1" } });
        const calls = hook.mock.calls.length;
        await vi.advanceTimersByTimeAsync(30_000);
        expect(hook).toHaveBeenCalledTimes(calls + 1);
        await expect(result).resolves.toMatchObject({ text: "back" });
    });

    it("ends retries at the original deadline", async () => {
        const hook = vi.spyOn(NexusClient.prototype, "hook").mockRejectedValue(new NexusTransportError("offline", "ECONNREFUSED"));
        const result = expect(waitForWake("codex", "s", endpoint, 2500)).resolves.toBeNull();
        await Promise.all([result, vi.advanceTimersByTimeAsync(2500)]);
        expect(hook).toHaveBeenCalledTimes(2);
        expect(vi.getTimerCount()).toBe(0);
    });

    it("keeps session cancellation and invalid replies terminal", async () => {
        const hook = vi.spyOn(NexusClient.prototype, "hook").mockResolvedValueOnce({ output: null });
        await expect(waitForWake("codex", "s", endpoint, 600_000)).resolves.toBeNull();
        for (const error of [new NexusToolError("not allowed", 403), new NexusTransportError("Invalid JSON response")]) {
            hook.mockRejectedValueOnce(error);
            await expect(waitForWake("codex", "s", endpoint, 600_000)).rejects.toBe(error);
        }
        expect(hook).toHaveBeenCalledTimes(3);
        expect(vi.getTimerCount()).toBe(0);
    });
});

describe("n2n-nexus hook --wait", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });
    const waitRequest = (sessionId: string) => ({ url: "/api/hook", body: { client: expect.any(String), input: { hook_event_name: "BackgroundWait", session_id: sessionId } } });

    it("carries the Stop prompt ID into a detached wait", async () => {
        await runHook(["codex", "--wait", "--session", "c1", "--endpoint", fake.endpoint, "--prompt-id", "turn"], "");
        expect(fake.requests[0].body).toEqual({ client: "codex", input: { hook_event_name: "BackgroundWait", session_id: "c1", prompt_id: "turn" } });
    });

    it("claude: the wait of a SessionStart is asked again until the host knows the session, and wakes the conversation", async () => {
        const answers = [{ retry: true }, { timeout: true }, { wake: "[n2n-nexus] hello", dispatchId: "d1" }];
        fake.respond = () => ({ raw: JSON.stringify({ output: answers.shift() }) });
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionStart", source: "startup", session_id: "n1" }));
        expect(result).toMatchObject({ code: 2, stdout: "", stderr: "[n2n-nexus] hello\n" });
        const input = { hook_event_name: "BackgroundWait", session_id: "n1" };
        expect(fake.requests.map(r => (r.body as { input: unknown }).input)).toEqual([{ ...input, session_start: true }, { ...input, session_start: true }, input]);
    }, 15000);

    it("claude: a compaction starts no wait, and the wait of a Stop says whether the turn had been continued", async () => {
        fake.respond = () => ({ raw: JSON.stringify({ output: null }) });
        const wait = (stdin: object) => runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ session_id: "n2", ...stdin }));
        expect(await wait({ hook_event_name: "SessionStart", source: "compact" })).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(fake.requests).toHaveLength(0);
        await wait({ hook_event_name: "Stop", prompt_id: "p1", stop_hook_active: true });
        expect((fake.requests[0].body as { input: unknown }).input).toEqual({ hook_event_name: "BackgroundWait", session_id: "n2", prompt_id: "p1", stop_hook_active: true });
    }, 15000);

    it("claude: the prompt hook returns at once and leaves a detached standby wait, marked as one across retries", async () => {
        let n = 0;
        fake.respond = () => ({ delayMs: 1500, raw: JSON.stringify({ output: ++n === 1 ? { timeout: true } : null }) });
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "UserPromptSubmit", session_id: "s1", prompt_id: "p1" }));
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(n).toBeLessThan(2);
        expect(await waitFor(() => fake.requests.length === 2 && fake.activeConnections() === 0, 10000)).toBe(true);
        const input = { hook_event_name: "BackgroundWait", session_id: "s1", prompt_id: "p1", turn_wait: true };
        expect(fake.requests.map(r => (r.body as { input: unknown }).input)).toEqual([input, input]);
    }, 15000);

    it("claude: hands a standby wake to the FileChanged hook once and reports it delivered", async () => {
        fake.respond = (body) => ({ raw: JSON.stringify({ output: (body.input as Record<string, unknown>).hook_event_name === "BackgroundWait" ? { wake: "[n2n-nexus] line one\nline two", dispatchId: "d1" } : null }) });
        const wait = runHook(["claude", "--wait", "--session", "w1", "--turn-wait", "--endpoint", fake.endpoint], "");
        expect(await waitFor(() => fs.existsSync(wakePath("w1")), 10000)).toBe(true);
        const changed = JSON.stringify({ hook_event_name: "FileChanged", session_id: "w1", file_path: wakePath("w1") });
        expect(await runHook(["claude", "--wake"], changed)).toMatchObject({ code: 2, stdout: "", stderr: "[n2n-nexus] line one\nline two\n" });
        expect(await runHook(["claude", "--wake"], changed)).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(await wait).toMatchObject({ code: 0, stderr: "" });
        expect(fake.requests.at(-1)!.body).toEqual({ client: "claude", input: { hook_event_name: "WakeResult", session_id: "w1", dispatch_id: "d1", ok: true } });
    }, 20000);

    it("claude: takes back a standby wake no hook came for, reports it failed and waits again", async () => {
        let n = 0;
        fake.respond = (body) => ({ raw: JSON.stringify({ output: (body.input as Record<string, unknown>).hook_event_name === "BackgroundWait" && ++n === 1 ? { wake: "lost", dispatchId: "d1" } : null }) });
        expect(await runHook(["claude", "--wait", "--session", "w2", "--turn-wait", "--endpoint", fake.endpoint], "")).toMatchObject({ code: 0, stderr: "" });
        expect(fake.requests.map(r => (r.body as { input: Record<string, unknown> }).input)).toEqual([
            { hook_event_name: "BackgroundWait", session_id: "w2", turn_wait: true },
            { hook_event_name: "WakeResult", session_id: "w2", dispatch_id: "d1", ok: false },
            { hook_event_name: "BackgroundWait", session_id: "w2", turn_wait: true }
        ]);
        expect(await runHook(["claude", "--wake"], JSON.stringify({ session_id: "w2" }))).toMatchObject({ code: 0, stderr: "" });
    }, 30000);

    it("claude: SessionStart and CwdChanged name the file to watch, also without a host, and SessionEnd removes it", async () => {
        const start = JSON.stringify({ hook_event_name: "SessionStart", session_id: "w3" });
        fake.respond = () => ({ raw: JSON.stringify({ output: { hookSpecificOutput: { hookEventName: "SessionStart", additionalContext: "hello" } } }) });
        expect(JSON.parse((await runHook(["claude", "--endpoint", fake.endpoint], start)).stdout)).toEqual({ hookSpecificOutput: { hookEventName: "SessionStart", additionalContext: "hello", watchPaths: [wakePath("w3")] } });
        expect(fs.existsSync(wakePath("w3"))).toBe(true);
        const sent = fake.requests.length;
        expect(JSON.parse((await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "CwdChanged", session_id: "w3" }))).stdout)).toEqual({ hookSpecificOutput: { hookEventName: "CwdChanged", watchPaths: [wakePath("w3")] } });
        expect(fake.requests).toHaveLength(sent);
        const offline = await runHook(["claude", "--endpoint", `http://127.0.0.1:${await closedPort()}`], start);
        expect(JSON.parse(offline.stdout)).toEqual({ hookSpecificOutput: { hookEventName: "SessionStart", watchPaths: [wakePath("w3")] } });
        expect(offline.stderr).toContain("No n2n-nexus-host");
        fake.respond = () => ({ raw: JSON.stringify({ output: null }) });
        expect((await runHook(["claude", "--endpoint", fake.endpoint], start, { CLAUDE_CODE_SESSION_ATTENDED: "0" })).stdout).toBe("");
        await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionEnd", session_id: "w3" }));
        expect(fs.existsSync(wakePath("w3"))).toBe(false);
    }, 30000);

    it("claude: asks again after a timeout, then exits 2 with the notification on stderr", async () => {
        let n = 0;
        fake.respond = () => ({ raw: JSON.stringify({ output: ++n === 1 ? { timeout: true } : { wake: "[n2n-nexus] 1 new direct message", dispatchId: "d1" } }) });
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "s1" }));
        expect(result).toMatchObject({ code: 2, stdout: "" });
        expect(result.stderr).toBe("[n2n-nexus] 1 new direct message\n");
        expect(fake.requests).toEqual([waitRequest("s1"), waitRequest("s1")]);
    });

    it("claude: returns at once in an unattended session (claude -p), which would otherwise wait for it", async () => {
        fake.respond = () => ({ delayMs: 5000, raw: JSON.stringify({ output: { timeout: true } }) });
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "s1" }), { CLAUDE_CODE_SESSION_ATTENDED: "0" });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(result.ms).toBeLessThan(3000);
        expect(fake.requests).toHaveLength(0);
    });

    it("claude: exits 0 without output when the session became active", async () => {
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "s1" }));
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(fake.requests).toHaveLength(1);
    });

    it("exits 0 with one line on stderr when the wait fails: a refusing host, bad input, an unknown client", async () => {
        const stop = JSON.stringify({ hook_event_name: "Stop", session_id: "s1" });
        fake.respond = () => ({ status: 500, raw: JSON.stringify({ ok: false, error: "boom" }) });
        const refused = [
            await runHook(["claude", "--wait", "--endpoint", fake.endpoint], stop),
            await runHook(["pi", "--wait", "--session", "s1", "--endpoint", fake.endpoint], "")
        ];
        expect(fake.requests).toHaveLength(2);
        for (const result of refused) expect(result).toEqual({ code: 0, stdout: "", stderr: "[n2n-nexus] hook --wait: boom\n", ms: expect.any(Number) });

        const failed = [
            await runHook(["claude", "--wait", "--endpoint", fake.endpoint], "not json"),
            await runHook(["cursor", "--wait", "--endpoint", fake.endpoint], stop)
        ];
        expect(fake.requests).toHaveLength(2);
        for (const result of failed) {
            expect(result).toMatchObject({ code: 0, stdout: "" });
            expect(result.stderr).toMatch(/^\[n2n-nexus\] hook --wait: .+\n$/);
        }
    });

    it("codex: returns at once and leaves a detached wait running for the session", async () => {
        fake.respond = () => ({ delayMs: 500, raw: JSON.stringify({ output: null }) });
        const result = await runHook(["codex", "--wait", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "Stop", session_id: "c1" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(await waitFor(() => fake.requests.length === 1, 5000)).toBe(true);
        expect(fake.requests[0]).toEqual(waitRequest("c1"));
        // Well within Codex's 10 s hook timeout (HOOK_TIMEOUT_SEC). On Windows the launching PowerShell
        // also looks up the Codex process (Get-CimInstance), which takes seconds on a cold CI runner.
        expect(result.ms).toBeLessThan(8000);
        // Let the detached process receive null and exit before teardown closes its connection.
        expect(await waitFor(() => fake.activeConnections() === 0, 5000)).toBe(true);
    }, 15000);

    it.skipIf(process.platform !== "win32")("codex on Windows: the wait copy does not hold the pipes of the hook Codex runs through PowerShell", async () => {
        // The copy keeps waiting (timeout: true, answered late) while the hook's pipes must already have closed.
        fake.respond = () => ({ delayMs: 8000, raw: JSON.stringify({ output: { timeout: true } }) });
        const command = `& ${[process.execPath, ENTRY, "hook", "codex", "--wait", "--endpoint", fake.endpoint].map((arg) => `'${arg}'`).join(" ")}`;
        const started = Date.now();
        const result = await new Promise<CliResult>((resolve, reject) => {
            const child = spawn(path.join(process.env.SystemRoot || "C:\\Windows", "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), ["-NoProfile", "-NonInteractive", "-Command", command], {
                env: cliEnv({ NEXUS_ENDPOINT: "", CODEX_HOME: path.join(TMP, "no-codex-home") }), stdio: ["pipe", "pipe", "pipe"]
            });
            let stdout = "";
            let stderr = "";
            child.stdout.setEncoding("utf8").on("data", (chunk: string) => { stdout += chunk; });
            child.stderr.setEncoding("utf8").on("data", (chunk: string) => { stderr += chunk; });
            child.on("error", reject);
            child.on("close", (code) => resolve({ code, stdout, stderr, ms: Date.now() - started }));
            child.stdin.end(JSON.stringify({ hook_event_name: "Stop", session_id: "c1" }));
        });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(result.ms).toBeLessThan(6000);
        expect(await waitFor(() => fake.requests.length === 1, 5000)).toBe(true);
        expect(fake.requests[0]).toEqual(waitRequest("c1"));
        // End the copy: its next request gets null.
        fake.respond = () => ({ raw: JSON.stringify({ output: null }) });
        expect(await waitFor(() => fake.requests.length === 2 && fake.activeConnections() === 0, 15000)).toBe(true);
    }, 30000);

    const wakeResult = (ok: boolean) => ({ url: "/api/hook", body: { client: "codex", input: { hook_event_name: "WakeResult", session_id: "c1", dispatch_id: "d7", ok } } });

    /** The first background wait gets a wake, later ones null (the session became active); WakeResult gets null. */
    const wakeFirst = () => {
        let waits = 0;
        return (body: Record<string, unknown>) => ({
            raw: JSON.stringify({ output: (body.input as { hook_event_name?: string }).hook_event_name === "BackgroundWait" && ++waits === 1 ? { wake: "hello from nexus", dispatchId: "d7" } : null })
        });
    };

    /** Run the Codex wait with ./queue (run by NEXUS_CODEX_COMMAND=node) recording its arguments and exiting with exitCode. */
    async function codexWake(name: string, exitCode: number): Promise<void> {
        const dir = path.join(TMP, name);
        fs.mkdirSync(dir, { recursive: true });
        const record = path.join(dir, "queued.json");
        fs.rmSync(record, { force: true });
        // NEXUS_CODEX_COMMAND=node runs ./queue (the first argument) from the working directory
        // (an ES module: the repository's package.json sets "type": "module").
        fs.writeFileSync(path.join(dir, "queue"), `import fs from "node:fs";\nfs.writeFileSync(${JSON.stringify(record)}, JSON.stringify(process.argv.slice(2)));\nprocess.exit(${exitCode});\n`);
        fake.respond = wakeFirst();
        const result = await runHook(
            ["codex", "--wait", "--session", "c1", "--endpoint", fake.endpoint], "",
            { NEXUS_CODEX_COMMAND: process.execPath }, dir
        );
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(JSON.parse(fs.readFileSync(record, "utf8"))).toEqual(["--thread", "c1", "--message", "hello from nexus"]);
    }

    it("codex: hands the notification to codex queue for the session and reports the delivery", async () => {
        await codexWake("codex-queue", 0);
        expect(fake.requests).toEqual([waitRequest("c1"), wakeResult(true)]);
    });

    it("codex: reports a failed codex queue and waits again, so the host can wake the session again", async () => {
        await codexWake("codex-queue-failed", 1);
        expect(fake.requests).toEqual([waitRequest("c1"), wakeResult(false), waitRequest("c1")]);
    });

    it("codex: reports a codex command that cannot be started as failed and waits again", async () => {
        fake.respond = wakeFirst();
        const result = await runHook(
            ["codex", "--wait", "--session", "c1", "--endpoint", fake.endpoint], "",
            { NEXUS_CODEX_COMMAND: path.join(TMP, "no-such-codex") }
        );
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(fake.requests).toEqual([waitRequest("c1"), wakeResult(false), waitRequest("c1")]);
    });
});

describe("n2n-nexus hook --wait, client gone", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });
    /** The id of a process that has exited. */
    const gonePid = () => String(spawnSync(process.execPath, ["-e", ""]).pid);
    /** A process standing in for the client, and a way to end it. */
    const client = () => {
        const child = spawn(process.execPath, ["-e", "setTimeout(() => {}, 60000)"], { stdio: "ignore" });
        return { pid: String(child.pid), kill: () => { child.kill(); } };
    };
    const stop = (sessionId: string) => JSON.stringify({ hook_event_name: "Stop", session_id: sessionId });
    const inputs = () => fake.requests.map((r) => (r.body as { input: unknown }).input);

    it.each(["claude", "codex", "pi", "antigravity"])("%s reports a process exit with the same monitor token", async kind => {
        const processUnderTest = client();
        fake.respond = () => {
            processUnderTest.kill();
            return { raw: JSON.stringify({ output: { active: true } }) };
        };
        try {
            const result = await runHook([kind, "--monitor", "token", "--session", "s1", "--client-pid", processUnderTest.pid, "--endpoint", fake.endpoint], "");
            expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
            const pulse = { hook_event_name: "SessionPulse", session_id: "s1", monitor_id: "token" };
            // A Claude Code monitor also says what it can do for a stalled session.
            const can = kind === "claude" ? { can: expect.any(Object) } : {};
            expect(inputs()).toEqual([{ ...pulse, ...can, exited: false }, { ...pulse, exited: true, resume: true }]);
        } finally {
            processUnderTest.kill();
        }
    }, 12000);

    it.skipIf(process.platform === "win32")("stops only the command the host names and reports it", async () => {
        const child = spawn(process.execPath, ["-e", `require("node:child_process").spawn("bash", ["-c", "sleep 47; true"], { stdio: "ignore" }); setTimeout(() => {}, 60000)`], { stdio: "ignore" });
        type Pulse = { results?: unknown[] };
        let asked = false;
        fake.respond = () => {
            const actions = asked ? undefined : [{ id: "stall-1", type: "stop", text: "", command: "sleep 47; true" }];
            asked = true;
            return { raw: JSON.stringify({ output: { active: true, actions } }) };
        };
        const run = runHook(["claude", "--monitor", "token", "--session", "s1", "--client-pid", String(child.pid), "--endpoint", fake.endpoint], "");
        try {
            await vi.waitFor(() => expect((inputs() as Pulse[]).find(p => p.results)?.results).toEqual([{ id: "stall-1", ok: true }]), { timeout: 12000 });
            expect(child.exitCode).toBeNull();
        } finally {
            child.kill();
            await run;
        }
    }, 22000);

    it("shares a worker across sessions and retires only the ended session", async () => {
        const owner = client();
        const args = (id: string) => ["codex", "--monitor", id, "--session", id, "--client-pid", owner.pid, "--endpoint", fake.endpoint];
        fake.respond = body => ({ raw: JSON.stringify({ output: { active: (body.input as WatchPulse).session_id === "a" } }) });
        type WatchPulse = { session_id: string; shared?: boolean; exited?: boolean };
        const seen = (id: string) => (inputs() as WatchPulse[]).filter(p => p.session_id === id);
        const leader = runHook(args("a"), "");
        try {
            await vi.waitFor(() => expect(seen("a")).toHaveLength(1), { timeout: 5000 });
            expect((await runHook(args("b"), "")).code).toBe(0);
            await vi.waitFor(() => {
                expect(seen("b")[0]?.shared).toBe(true);
                expect(seen("a").some(p => p.shared)).toBe(true);
            }, { timeout: 6000 });
        } finally {
            owner.kill();
            expect((await leader).code).toBe(0);
        }
        expect(seen("a").at(-1)?.exited).toBe(true);
        expect(seen("b")).toHaveLength(1);
    }, 22000);

    it("keeps the new registration when the previous acknowledgement arrives late", async () => {
        const owner = client();
        const args = (token: string) => ["codex", "--monitor", token, "--session", "same", "--client-pid", owner.pid, "--endpoint", fake.endpoint];
        fake.respond = body => ({
            raw: JSON.stringify({ output: { active: true } }),
            delayMs: (body.input as { monitor_id: string }).monitor_id === "old" ? 3000 : 0
        });
        const leader = runHook(args("old"), "");
        try {
            await vi.waitFor(() => expect(inputs().length).toBe(1), { timeout: 5000 });
            await runHook(args("new"), "");
            await vi.waitFor(() => expect(inputs().length).toBe(2), { timeout: 5000 });
            await new Promise(resolve => setTimeout(resolve, 3200));
        } finally {
            owner.kill();
            await leader;
        }
        expect(inputs().at(-1)).toMatchObject({ monitor_id: "new", exited: true });
    }, 22000);

    it("reports a reused PID as exited even when the new process is running", async () => {
        const result = await runHook(["pi", "--monitor", "t", "--session", "r", "--client-pid", String(process.pid),
            "--stamp", "different-start", "--endpoint", fake.endpoint], "");
        expect(result.code).toBe(0);
        expect(inputs()).toEqual([expect.objectContaining({ exited: true })]);
    }, 10000);

    it("starts only the requested monitor and never prints its private acknowledgement", async () => {
        fake.respond = body => {
            const input = body.input as Record<string, unknown>;
            return { raw: JSON.stringify({ output: input.hook_event_name === "SessionPulse" ? { active: false } : { nexusMonitor: true } }) };
        };
        const result = await runHook(["claude", "--endpoint", fake.endpoint], JSON.stringify({
            hook_event_name: "UserPromptSubmit", session_id: "s1", monitor_id: "not-from-stdin"
        }), { CLAUDE_PID: String(process.pid) });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        await vi.waitFor(() => expect(fake.requests).toHaveLength(2), { timeout: 5000 });
        const first = inputs()[0] as Record<string, unknown>;
        expect(first.monitor_id).toEqual(expect.any(String));
        expect(first.monitor_id).not.toBe("not-from-stdin");
        expect(inputs()[1]).toEqual({ hook_event_name: "SessionPulse", session_id: "s1", monitor_id: first.monitor_id, can: expect.any(Object), exited: false });
    }, 15000);

    it("does not register a subagent or run a monitor without a PID", async () => {
        await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionStart", session_id: "s", agent_id: "child" }));
        await runHook(["codex", "--endpoint", fake.endpoint, "--monitor", "id", "--session", "s"], "");
        expect(inputs()).toHaveLength(1);
        expect(inputs()[0]).not.toHaveProperty("monitor_id");
    });

    it("claude: does not wait once Claude Code (CLAUDE_PID) is gone", async () => {
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], stop("s1"), { CLAUDE_PID: gonePid() });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(fake.requests).toHaveLength(0);
    });

    it("claude: lets the request in progress end, then asks no more once Claude Code is gone", async () => {
        const claude = client();
        fake.respond = () => { claude.kill(); return { delayMs: 500, raw: JSON.stringify({ output: { timeout: true } }) }; };
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], stop("s1"), { CLAUDE_PID: claude.pid });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs()).toEqual([{ hook_event_name: "BackgroundWait", session_id: "s1" }]);
    });

    it("claude: reports a wake that arrives after Claude Code is gone as not delivered", async () => {
        const claude = client();
        fake.respond = (body) => {
            if ((body.input as { hook_event_name?: string }).hook_event_name !== "BackgroundWait") return { raw: JSON.stringify({ output: null }) };
            claude.kill();
            return { delayMs: 500, raw: JSON.stringify({ output: { wake: "hello", dispatchId: "d9" } }) };
        };
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], stop("s1"), { CLAUDE_PID: claude.pid });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs()).toEqual([
            { hook_event_name: "BackgroundWait", session_id: "s1" },
            { hook_event_name: "WakeResult", session_id: "s1", dispatch_id: "d9", ok: false }
        ]);
    });

    it("claude: wakes while Claude Code runs", async () => {
        let n = 0;
        fake.respond = () => ({ raw: JSON.stringify({ output: ++n === 1 ? { timeout: true } : { wake: "still here", dispatchId: "d1" } }) });
        const result = await runHook(["claude", "--wait", "--endpoint", fake.endpoint], stop("s1"), { CLAUDE_PID: String(process.pid) });
        expect(result).toMatchObject({ code: 2, stderr: "still here\n" });
        expect(fake.requests).toHaveLength(2);
    });

    it("codex: the detached wait asks no more once the Codex process (--client-pid) is gone", async () => {
        const codex = client();
        fake.respond = () => { codex.kill(); return { delayMs: 500, raw: JSON.stringify({ output: { timeout: true } }) }; };
        const result = await runHook(["codex", "--wait", "--session", "c1", "--client-pid", codex.pid, "--endpoint", fake.endpoint], "");
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs()).toEqual([{ hook_event_name: "BackgroundWait", session_id: "c1" }]);
    });
});

describe("n2n-nexus hook, Codex daemon restarted", () => {
    let fake: FakeDaemon;
    const home = path.join(TMP, "codex-daemon-home");
    const file = path.join(home, "app-server-daemon", "daemon.pid");
    const daemons: ReturnType<typeof spawn>[] = [];
    /** A process standing in for the daemon, named in its file. */
    const daemon = () => {
        const child = spawn(process.execPath, ["-e", "setTimeout(() => {}, 60000)"], { stdio: "ignore" });
        daemons.push(child);
        fs.mkdirSync(path.dirname(file), { recursive: true });
        fs.writeFileSync(file, JSON.stringify({ pid: child.pid }));
        return child;
    };
    const inputs = () => fake.requests.map((r) => (r.body as { input: Record<string, unknown> }).input);
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { for (const child of daemons.splice(0)) child.kill(); await fake.close(); });

    it("goes on waiting and hands a wake to the new daemon once", async () => {
        const old = daemon();
        const dir = path.join(TMP, "codex-daemon-queue");
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, "queue"), "");
        let waits = 0;
        fake.respond = (body) => {
            const event = (body.input as { hook_event_name: string }).hook_event_name;
            if (event !== "BackgroundWait") return { raw: JSON.stringify({ output: null }) };
            if (++waits === 1) {
                old.kill();
                setTimeout(daemon, 1000);
                return { delayMs: 300, raw: JSON.stringify({ output: { timeout: true } }) };
            }
            return { raw: JSON.stringify({ output: { wake: "hello", dispatchId: "d1" } }) };
        };
        const result = await runHook(["codex", "--wait", "--session", "c1", "--client-pid", String(old.pid), "--endpoint", fake.endpoint], "",
            { CODEX_HOME: home, NEXUS_CODEX_COMMAND: process.execPath }, dir);
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs().map((i) => i.hook_event_name)).toEqual(["BackgroundWait", "BackgroundWait", "WakeResult"]);
        expect(inputs()[2]).toMatchObject({ dispatch_id: "d1", ok: true });
    }, 15000);

    // The parent stands in for the daemon that runs the hook; on Windows Codex has no daemon.
    it.skipIf(process.platform === "win32").each([true, false])("reports a SessionEnd of the daemon only for a conversation that is not loaded again (%s)", async (loaded) => {
        fs.mkdirSync(path.dirname(file), { recursive: true });
        fs.writeFileSync(file, JSON.stringify({ pid: process.pid }));
        const lock = path.join(home, "thread-writer-locks", "c1.lock");
        fs.rmSync(lock, { force: true });
        const result = await runHook(["codex", "--endpoint", fake.endpoint], JSON.stringify({ hook_event_name: "SessionEnd", session_id: "c1", reason: "other" }), { CODEX_HOME: home });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs()).toEqual([]);
        if (loaded) {
            fs.mkdirSync(path.dirname(lock), { recursive: true });
            fs.writeFileSync(lock, "");
            await new Promise((resolve) => setTimeout(resolve, 12000));
            expect(inputs()).toEqual([]);
        } else {
            await vi.waitFor(() => expect(inputs()).toEqual([expect.objectContaining({ hook_event_name: "SessionEnd", session_id: "c1" })]), { timeout: 14000 });
        }
    }, 25000);

    it("keeps the session of the old daemon and reports the exit of the new one", async () => {
        const old = daemon();
        let next: ReturnType<typeof daemon> | undefined;
        fake.respond = (body) => {
            const { restarted } = body.input as { restarted?: boolean };
            if (restarted) { fs.rmSync(file); next!.kill(); return { raw: JSON.stringify({ output: { active: false } }) }; }
            old.kill();
            next = daemon();
            return { raw: JSON.stringify({ output: { active: true } }) };
        };
        const result = await runHook(["codex", "--monitor", "t", "--session", "c1", "--client-pid", String(old.pid), "--daemon", file, "--endpoint", fake.endpoint], "", { CODEX_HOME: home });
        expect(result).toMatchObject({ code: 0, stdout: "", stderr: "" });
        expect(inputs().map(({ exited, restarted }) => ({ exited, restarted }))).toEqual([{ exited: false, restarted: undefined }, { exited: false, restarted: true }]);
    }, 15000);
});

describe("nextQueueRetry", () => {
    it("doubles the delay after each failed codex queue and gives up before it reaches the maximum", () => {
        const delays: number[] = [];
        for (let delay: number | null = WAKE_RETRY_FIRST_DELAY_MS; delay !== null; delay = nextQueueRetry(delay)) delays.push(delay);
        // 1, 2, 4, ... 256 s: ten tries in about 8.5 minutes, then the wait ends.
        expect(delays).toEqual([1, 2, 4, 8, 16, 32, 64, 128, 256].map((s) => s * 1000));
        expect(delays.every((d) => d < WAKE_RETRY_MAX_DELAY_MS)).toBe(true);
    });
});

describe("hookClientPid", () => {
    it.skipIf(process.platform === "win32")("is the parent process when that is not a shell", () => {
        expect(hookClientPid()).toBe(process.ppid);
    });

    it.skipIf(process.platform === "win32")("skips the shell a hook command runs through", () => {
        // "; true" keeps sh from replacing itself with node, as a client's shell does.
        const script = `import { hookClientPid } from ${JSON.stringify(pathToFileURL(path.join(REPO, "build", "cli", "client-process.js")).href)}; console.log(hookClientPid());`;
        const out = spawnSync("sh", ["-c", `"${process.execPath}" --input-type=module -e '${script}'; true`], { encoding: "utf8" });
        expect(out.stdout.trim()).toBe(String(process.pid));
    });
});

describe("n2n-nexus hook --wait, package changed during the wait", () => {
    let fake: FakeDaemon;
    beforeEach(async () => { fake = await startFakeDaemon(); });
    afterEach(async () => { await fake.close(); });

    it("codex: still wakes Codex when the installed package loses a module while it waits", async () => {
        // A copy of the package, so a file can disappear from it as an upgrade or a cleared npx cache would do.
        const pkgDir = path.join(TMP, "pkg-copy");
        fs.rmSync(pkgDir, { recursive: true, force: true });
        fs.mkdirSync(pkgDir, { recursive: true });
        for (const name of ["build", "contract", "package.json"]) fs.cpSync(path.join(REPO, name), path.join(pkgDir, name), { recursive: true });
        const dir = path.join(TMP, "codex-queue-changed");
        fs.mkdirSync(dir, { recursive: true });
        const record = path.join(dir, "queued.json");
        fs.rmSync(record, { force: true });
        fs.writeFileSync(path.join(dir, "queue"), `import fs from "node:fs";\nfs.writeFileSync(${JSON.stringify(record)}, JSON.stringify(process.argv.slice(2)));\n`);
        fake.respond = () => {
            fs.rmSync(path.join(pkgDir, "build", "cli", "client-command.js"), { force: true });   // removed while the wait is held
            return { delayMs: 200, raw: JSON.stringify({ output: { wake: "hello after the change", dispatchId: "d1" } }) };
        };
        const result = await runHook(
            ["codex", "--wait", "--session", "c1", "--endpoint", fake.endpoint], "",
            { NEXUS_CODEX_COMMAND: process.execPath }, dir, path.join(pkgDir, "build", "index.js")
        );
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(JSON.parse(fs.readFileSync(record, "utf8"))).toEqual(["--thread", "c1", "--message", "hello after the change"]);
    });
});

describe("runCli, which these tests run the CLI with", () => {
    /** A host that holds every background wait open. */
    async function holdingDaemon(): Promise<FakeDaemon> {
        const fake = await startFakeDaemon();
        fake.respond = () => ({ delayMs: 60_000, raw: JSON.stringify({ output: { timeout: true } }) });
        return fake;
    }
    const wait = (fake: FakeDaemon, timeoutMs?: number) => runCli(["hook", "claude", "--wait", "--endpoint", fake.endpoint],
        { env: cliEnv({ NEXUS_ENDPOINT: "" }), stdin: JSON.stringify({ hook_event_name: "Stop", session_id: "s1" }), timeoutMs });
    let abandoned: FakeDaemon | undefined;
    afterAll(async () => { await abandoned?.close(); });

    it("ends a CLI that is still running after its time limit, and rejects", async () => {
        const fake = await holdingDaemon();
        try {
            await expect(wait(fake, 1000)).rejects.toThrow("was still running after 1000 ms and was ended");
            expect(await waitFor(() => fake.activeConnections() === 0, 3000)).toBe(true);
        } finally {
            await fake.close();
        }
    });

    it("(first of two) a test ends without waiting for its CLI, as one that timed out does", async () => {
        abandoned = await holdingDaemon();
        void wait(abandoned).catch(() => undefined);
        expect(await waitFor(() => abandoned!.requests.length === 1, 5000)).toBe(true);
    });

    it("(second of two) that CLI was ended when its test was over: a background wait would go on for a day", async () => {
        expect(await waitFor(() => abandoned!.activeConnections() === 0, 3000)).toBe(true);
    });
});

describe("listen, the stand-in servers of these tests", () => {
    it("rejects when the port is taken instead of never settling", async () => {
        const taken = await listen();
        try {
            await expect(listen(undefined, taken.port)).rejects.toMatchObject({ code: "EADDRINUSE" });
        } finally {
            await taken.close();
        }
    });
});

describe("n2n-nexus hook, no daemon", () => {
    it("exits 0 without output when the daemon is unreachable", async () => {
        const port = await closedPort();
        const result = await runHook(["claude", "--endpoint", `http://127.0.0.1:${port}`], JSON.stringify({ hook_event_name: "PostToolUse", session_id: "x" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        // It gave up on the refused connection, not on the request's 5 s timeout (the limit leaves room for a slow process start).
        expect(result.stderr).toContain(`No n2n-nexus-host at http://127.0.0.1:${port}`);
        expect(result.ms).toBeLessThan(4_000);
    });

    it("never starts a local daemon: it says on stderr how to start one", async () => {
        const port = await closedPort();
        const result = await runHook(["codex", "--endpoint", `http://127.0.0.1:${port}`], JSON.stringify({ hook_event_name: "SessionStart", session_id: "x" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(result.stderr).toContain(`No n2n-nexus-host at http://127.0.0.1:${port}`);
        expect(result.stderr).toContain("Install n2n-nexus-host (https://github.com/n2ns/n2n-nexus/releases)");
        expect(result.stderr).toContain("n2n-nexus-host serve");
        await new Promise((resolve) => setTimeout(resolve, 1000));
        expect(await toolsAnswer(port)).toBe(false);
    }, 15_000);

    // A LAN address of this machine refuses like a remote host would; the hint must not say to start a daemon here.
    const lanAddress = Object.values(os.networkInterfaces()).flat().find((a) => a && a.family === "IPv4" && !a.internal)?.address;
    it.runIf(lanAddress)("says to start the daemon on that machine when a non-loopback endpoint refuses", async () => {
        const port = await closedPort();
        const endpoint = `http://${lanAddress}:${port}`;
        const result = await runHook(["codex", "--endpoint", endpoint], JSON.stringify({ hook_event_name: "SessionStart", session_id: "x" }));
        expect(result).toMatchObject({ code: 0, stdout: "" });
        expect(result.stderr).toContain(`No n2n-nexus-host at ${endpoint}`);
        expect(result.stderr).toContain("on that machine");
        expect(result.stderr).toContain("n2n-nexus-host serve --host <address>");
        expect(result.stderr).not.toContain("Install n2n-nexus-host");
    }, 15_000);
});

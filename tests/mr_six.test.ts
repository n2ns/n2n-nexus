// Mr Six as a client, end to end: what `n2n-nexus install mr-six` wrote is run here the way Mr Six runs
// it (each hook through the shell with the event on stdin, each tool call through the adapter with the
// task's session in _meta), against a real host.
import { spawn, type ChildProcess } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";

import { NexusServer } from "../src/server/nexus.js";
import { agentKit, context, ids, type HookOutput } from "./conformance/agents.js";
import { until, useHost } from "./conformance/harness.js";
import { REPO, cliEnv, runCliSync } from "./helpers/cli.js";

const TMP = path.join(REPO, "tests", "tmp", "mr-six");
const HOME = path.join(TMP, "home");
/** Where the worker of Mr Six runs its hooks. */
const WORK = path.join(TMP, "work");
const HOOKS_FILE = path.join(TMP, "config", "hooks.json");
// The home directory is a temporary one: nothing here reads or writes the settings of a real Mr Six.
const env = cliEnv({ NEXUS_ENDPOINT: "", MR_SIX_CONFIG: path.join(TMP, "config", "config.json"), HOME, USERPROFILE: HOME, CODEX_HOME: path.join(TMP, "no-codex-home") });

const host = useHost({ rateLimit: 0 });
const { hook, codexTool, profile, status, endSessions } = agentKit(host);

type Entry = { type: string; command: string; async?: boolean; asyncRewake?: boolean };
type Ended = { code: number | null; stdout: string; stderr: string };
const children = new Set<ChildProcess>();
let proxy: NexusServer;
let adapter: Client;

/** One hook command as Mr Six starts it: `sh -c`, on Windows `cmd /D /S /C "<command>"`, the event on stdin. */
function start(command: string, input: Record<string, unknown>): { ended: Promise<Ended>; running: () => boolean } {
    const child = process.platform === "win32"
        ? spawn("cmd", ["/D", "/S", "/C", `"${command}"`], { cwd: WORK, env, windowsVerbatimArguments: true })
        : spawn("sh", ["-c", command], { cwd: WORK, env });
    children.add(child);
    let stdout = "";
    let stderr = "";
    child.stdout.setEncoding("utf8").on("data", (chunk: string) => { stdout += chunk; });
    child.stderr.setEncoding("utf8").on("data", (chunk: string) => { stderr += chunk; });
    const ended = new Promise<Ended>((resolve, reject) => {
        child.on("error", reject);
        child.on("close", (code) => { children.delete(child); resolve({ code, stdout, stderr }); });
    });
    child.stdin.end(JSON.stringify(input));
    return { ended, running: () => children.has(child) };
}

const entries = (event: string): Entry[] => {
    const hooks = (JSON.parse(fs.readFileSync(HOOKS_FILE, "utf8")) as { hooks: Record<string, { hooks: Entry[] }[]> }).hooks;
    return (hooks[event] ?? []).flatMap((group) => group.hooks);
};
const eventInput = (session: string, event: string, input: Record<string, unknown>) => ({ ...input, session_id: session, hook_event_name: event, cwd: WORK });

/** An event of a task: every hook of it that Mr Six waits for; returns what they printed for the model. */
async function tell(session: string, event: string, input: Record<string, unknown> = {}): Promise<HookOutput[]> {
    const outputs: HookOutput[] = [];
    for (const entry of entries(event).filter((e) => !e.async && !e.asyncRewake)) {
        const { code, stdout, stderr } = await start(entry.command, eventInput(session, event, input)).ended;
        expect({ code, stderr }, `${event}: ${entry.command}`).toEqual({ code: 0, stderr: "" });
        if (stdout) outputs.push(JSON.parse(stdout) as HookOutput);
    }
    return outputs;
}

/** The answer of a task's model that says it waits for somebody: now Mr Six starts the Stop hooks that can wake the task. */
function wait(session: string) {
    const waking = entries("Stop").filter((e) => e.asyncRewake);
    expect(waking).toHaveLength(1);
    return start(waking[0].command, eventInput(session, "Stop", { stop_hook_active: false, last_assistant_message: "WAITING" }));
}

/** A tool call of a task, as the MCP client of Mr Six makes it. */
async function call<T>(session: string, name: string, args: Record<string, unknown> = {}): Promise<T> {
    const result = await adapter.callTool({ name, arguments: args, _meta: { sessionId: session } });
    expect(result.isError, JSON.stringify(result.content)).toBeFalsy();
    return result.structuredContent as T;
}

beforeAll(async () => {
    fs.rmSync(TMP, { recursive: true, force: true });
    fs.mkdirSync(WORK, { recursive: true });
    const endpoint = `http://127.0.0.1:${host.port}`;
    const installed = runCliSync(["install", "mr-six", "--endpoint", endpoint], { env });
    expect(installed.code, installed.stderr).toBe(0);

    const previous = { endpoint: process.env.NEXUS_ENDPOINT, instance: process.env.NEXUS_INSTANCE_ID };
    process.env.NEXUS_ENDPOINT = endpoint;
    process.env.NEXUS_INSTANCE_ID = "mr-six-test";
    proxy = new NexusServer();
    const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
    await proxy.run({ transport: serverSide });
    for (const [name, value] of [["NEXUS_ENDPOINT", previous.endpoint], ["NEXUS_INSTANCE_ID", previous.instance]] as const) {
        if (value === undefined) delete process.env[name];
        else process.env[name] = value;
    }
    adapter = new Client({ name: "mr-six", version: "1" });
    await adapter.connect(clientSide);
}, 60_000);

afterEach(async () => {
    await endSessions();
    for (const child of children) child.kill("SIGKILL");
    children.clear();
});

afterAll(async () => {
    await adapter?.close();
    await proxy?.shutdown();
    fs.rmSync(TMP, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
});

describe("Mr Six with the hooks and the MCP server that install wrote", () => {
    it("makes each task a session: its tool calls name it, and a report wakes the task that waits for it and no other", async () => {
        const s = ids();
        const [one, program] = [s("one"), s("six")];
        const [task, other] = [randomUUID(), randomUUID()];
        const id = (session: string) => `mr-six:${session}`;

        // The program of Mr Six, which calls the host itself, is online beside its tasks and stays as it is.
        const run = { monitor_id: "run-1", title: "老六", cwd: "" };
        await hook("mr-six", "SessionStart", program, run);
        await hook("mr-six", "SessionPulse", program, run);
        await hook("codex", "SessionStart", one, { title: "一号" });

        // Before its first event the host does not know the task.
        expect((await adapter.callTool({ name: "peers", arguments: {}, _meta: { sessionId: task } })).isError).toBe(true);

        const [introduction] = await tell(task, "SessionStart", { source: "startup" });
        expect(context(introduction)).toContain(`(${id(task)})`);
        await tell(task, "UserPromptSubmit", { prompt: "查一下明天的天气\n要带伞吗" });
        expect(await profile(id(task))).toMatchObject({ client: "mr-six", status: "working", title: "查一下明天的天气", cwd: WORK });

        const peers = await call<{ self: { id: string }; peers: { id: string }[] }>(task, "peers");
        expect(peers.self.id).toBe(id(task));
        expect(peers.peers.map((p) => p.id)).toEqual(expect.arrayContaining([`codex:${one}`, id(program)]));
        const { taskId, dispatchId } = await call<{ taskId: string; dispatchId: string }>(task, "assign_task", { to: `codex:${one}`, brief: "look it up" });
        expect(await tell(task, "PostToolUse", { tool_name: "mcp__n2n-nexus__assign_task", tool_use_id: "call-1", tool_input: {}, tool_response: "{}" })).toEqual([]);
        // A task at work is not listening, however long it works: no process heartbeat stands in for it.
        expect(await status(id(task))).toBe("working");

        // A second task on the same machine waits for something else.
        await tell(other, "SessionStart", { source: "startup" });
        await tell(other, "UserPromptSubmit", { prompt: "另一件事" });

        // Both models answer that they wait: the Stop hooks have nothing to say, and the waiting ones are started.
        for (const session of [task, other]) expect(await tell(session, "Stop", { stop_hook_active: false, last_assistant_message: "WAITING" })).toEqual([]);
        const [waiting, waitingOther] = [wait(task), wait(other)];
        await until(async () => (await status(id(task))) === "listening" && (await status(id(other))) === "listening", 20_000);

        expect((await codexTool(one, "report_task", { taskId, dispatchId, expectedRevision: 0, status: "completed", report: "明天有雨" })).status).toBe(200);
        const woken = await waiting.ended;
        expect(woken.code).toBe(2);
        expect(woken.stdout).toBe("");
        expect(woken.stderr).toContain("明天有雨");
        expect(woken.stderr).toContain(`codex:${one}`);
        // Only the task that assigned it: the other one waits on, and the program got no message.
        expect(waitingOther.running()).toBe(true);
        expect(await status(id(other))).toBe("listening");
        expect((await host.callTool<{ messages: unknown[] }>("read", {}, undefined, { client: "mr-six", sessionId: program })).payload.result!.messages).toEqual([]);
        expect(await status(id(program))).toBe("listening");

        // The woken task reads the report as its own, finishes and ends; the wake was the announcement.
        const read = await call<{ messages: { text: string }[] }>(task, "read");
        expect(read.messages.map((m) => m.text).join("\n")).not.toContain("另一件事");
        expect(await tell(task, "Stop", { stop_hook_active: false, last_assistant_message: "明天有雨，带伞。" })).toEqual([]);
        await tell(task, "SessionEnd", { reason: "other" });
        expect(await status(id(task))).toBe("offline");

        // A task that ends while it waits: Mr Six ends its hook; the host has let the wait go by then.
        await tell(other, "SessionEnd", { reason: "other" });
        expect(await waitingOther.ended).toMatchObject({ code: 0, stderr: "" });
        expect(await status(id(other))).toBe("offline");
        expect(await status(id(program))).toBe("listening");
    }, 60_000);
});

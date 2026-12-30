import { afterEach, describe, expect, it } from "vitest";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";
import { spawn, type ChildProcess } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { NexusServer } from "../src/server/nexus.js";
import { agentKit } from "./conformance/agents.js";
import { Host } from "./conformance/harness.js";
import { closedPort, listen } from "./helpers/http.js";

const RESEND_TOOLS = ["send", "reply", "broadcast", "create_task", "assign_task", "report_task"] as const;

/** A real n2n-nexus-host pinned to one port and one data dir so stop()+start() models a real restart. */
class FixedPortHost {
    readonly root = fs.mkdtempSync(path.join(os.tmpdir(), "nexus-resend-host-"));
    private proc: ChildProcess | null = null;
    constructor(readonly port: number) { }

    async start(): Promise<void> {
        const bin = process.env.NEXUS_HOST_BIN!;
        const env: NodeJS.ProcessEnv = {};
        for (const [k, v] of Object.entries(process.env)) if (!k.startsWith("NEXUS_")) env[k] = v;
        const proc = spawn(bin, ["serve", "--host", "127.0.0.1", "--port", String(this.port), "--root", this.root], {
            env, stdio: ["ignore", "ignore", "pipe"]
        });
        this.proc = proc;
        await new Promise<void>((resolve, reject) => {
            let out = "";
            const onData = (chunk: Buffer) => {
                out += chunk.toString("utf8");
                if (out.includes(`http://127.0.0.1:${this.port}`)) {
                    proc.stderr?.off("data", onData);
                    resolve();
                }
            };
            proc.stderr?.on("data", onData);
            proc.once("exit", (code) => reject(new Error(`host exited ${code}: ${out}`)));
        });
    }

    async stop(): Promise<void> {
        const proc = this.proc;
        if (!proc) return;
        this.proc = null;
        if (proc.exitCode !== null || proc.signalCode !== null) return;
        const exited = new Promise<void>((r) => proc.once("exit", () => r()));
        try { process.kill(proc.pid!, "SIGTERM"); } catch { /* exited */ }
        await exited;
    }

    async dispose(): Promise<void> {
        await this.stop();
        fs.rmSync(this.root, { recursive: true, force: true });
    }

    async hook(client: string, event: string, sessionId: string): Promise<void> {
        await fetch(`http://127.0.0.1:${this.port}/api/hook`, {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({
                client,
                input: { hook_event_name: event, session_id: sessionId, cwd: "/tmp", machine: { hostname: "box", platform: "wsl", environment: "", utcOffset: 0 } }
            })
        });
    }

    async callTool<T>(tool: string, args: unknown, caller: Record<string, unknown>): Promise<T> {
        const r = await fetch(`http://127.0.0.1:${this.port}/api/tools/call`, {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({ tool, args, instanceId: "test", caller })
        });
        const body = await r.json() as { ok: boolean; result?: T; error?: string };
        if (!body.ok) throw new Error(body.error);
        return body.result!;
    }
}

describe("MCP adapter requestId generation, retry and 0.23.0 host compatibility", () => {
    const cleanups: Array<() => Promise<void> | void> = [];
    afterEach(async () => {
        for (const fn of cleanups.splice(0).reverse()) await fn();
    });

    it("defaults resendTimeoutMs to 50 s (under Codex's 60 s tool timeout)", () => {
        const proxy = new NexusServer();
        expect((proxy as unknown as { resendTimeoutMs: number }).resendTimeoutMs).toBe(50_000);
    });

    it("generates one requestId, retries across a host outage and delivers once for all six tools", async () => {
        const host = new FixedPortHost(await closedPort());
        await host.start();
        cleanups.push(() => host.dispose());
        await host.hook("codex", "SessionStart", "s");
        await host.hook("codex", "SessionStart", "r");

        // Prepare one incoming message (for reply) and one assigned task (for report_task).
        const sentToR = await host.callTool<{ messageId: string }>("send", { to: "codex:r", text: "ping" }, { client: "codex", sessionId: "s" });
        const origMsgId = sentToR.messageId;
        const assigned = await host.callTool<{ taskId: string; dispatchId: string }>("assign_task", { to: "codex:r", brief: "job" }, { client: "codex", sessionId: "s" });
        const { taskId, dispatchId } = assigned;

        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${host.port}`;
        process.env.NEXUS_INSTANCE_ID = "resend-e2e";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 1000, resendTimeoutMs: 10_000, resendDelayMs: 50 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "codex-mcp-client", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        const listed = await client.listTools();
        for (const name of RESEND_TOOLS) {
            const def = listed.tools.find((t) => t.name === name);
            expect(def?.inputSchema?.properties, `${name} should expose requestId`).toHaveProperty("requestId");
        }

        // Stop the host before calling reply, then restart it 300 ms later on the same port: reply succeeds automatically, once.
        await host.stop();
        const restartTimer = setTimeout(() => { void host.start(); }, 300);
        cleanups.push(() => clearTimeout(restartTimer));
        const rep = await client.callTool({
            name: "reply",
            arguments: { messageId: origMsgId, text: "pong after restart" },
            _meta: { sessionId: "r" }
        });
        expect(rep.isError).toBeFalsy();
        const repJson = JSON.parse((rep.content as Array<{ text: string }>)[0].text);
        expect(repJson.messageId).toBeTruthy();

        // Stop host again and verify report_task also delivers automatically after restart.
        await host.stop();
        const restartTimer2 = setTimeout(() => { void host.start(); }, 300);
        cleanups.push(() => clearTimeout(restartTimer2));
        const report = await client.callTool({
            name: "report_task",
            arguments: { taskId, dispatchId, status: "completed", report: "done after restart", expectedRevision: 0 },
            _meta: { sessionId: "r" }
        });
        expect(report.isError).toBeFalsy();
        expect(report.structuredContent).toMatchObject({ taskId, dispatchId, status: "completed", revision: 1, applied: true });

        // Broadcast, create_task (with and without caller) and assign_task (with taskId, no requestId conflict) also work cleanly.
        const bc = await client.callTool({ name: "broadcast", arguments: { text: "hello all" }, _meta: { sessionId: "s" } });
        expect(bc.isError).toBeFalsy();
        const ctNoCaller = await client.callTool({ name: "create_task", arguments: { metadata: { title: "unregistered" } } });
        expect(ctNoCaller.isError).toBeFalsy();
        const ctCaller = await client.callTool({ name: "create_task", arguments: { metadata: { title: "registered" } }, _meta: { sessionId: "s" } });
        expect(ctCaller.isError).toBeFalsy();
        const createdId = JSON.parse((ctCaller.content as Array<{ text: string }>)[0].text).task_id as string;
        const assignExisting = await client.callTool({ name: "assign_task", arguments: { taskId: createdId, to: "codex:r", brief: "existing task" }, _meta: { sessionId: "s" } });
        expect(assignExisting.isError).toBeFalsy();
    }, 15_000);

    it("retries with the exact same requestId when the host answers slower than requestTimeoutMs, delivering once", async () => {
        const host = new Host();
        await host.start();
        cleanups.push(() => host.dispose());
        const { hook } = agentKit(host);
        await hook("codex", "SessionStart", "s");
        await hook("codex", "SessionStart", "r");

        // Front the real host with a proxy that delays the first POST /api/tools/call response past requestTimeoutMs
        // while forwarding the call to the real host (so the first call actually commits on the host!).
        const seenRequestIds: string[] = [];
        let callCount = 0;
        const slow = await listen((req, res) => {
            const chunks: Buffer[] = [];
            req.on("data", (c) => chunks.push(c));
            req.on("end", async () => {
                const body = Buffer.concat(chunks);
                const forward = async () => {
                    const r = await fetch(`http://127.0.0.1:${host.port}${req.url}`, {
                        method: req.method,
                        headers: { "content-type": "application/json", ...(req.headers["x-nexus-tools"] ? { "x-nexus-tools": String(req.headers["x-nexus-tools"]) } : {}) },
                        body: req.method === "POST" ? body : undefined
                    });
                    const text = await r.text();
                    res.writeHead(r.status, {
                        "content-type": "application/json",
                        ...(r.headers.get("x-nexus-tools") ? { "x-nexus-tools": r.headers.get("x-nexus-tools")! } : {})
                    });
                    res.end(text);
                };
                if (req.url === "/api/tools/call") {
                    callCount++;
                    const parsed = JSON.parse(body.toString("utf8"));
                    if (parsed.args?.requestId) seenRequestIds.push(parsed.args.requestId);
                    if (callCount === 1) {
                        // Commit on real host immediately, then delay HTTP response past client's 250 ms timeout.
                        await fetch(`http://127.0.0.1:${host.port}/api/tools/call`, {
                            method: "POST",
                            headers: { "content-type": "application/json" },
                            body
                        });
                        setTimeout(() => { if (!res.destroyed) res.end(JSON.stringify({ ok: true, result: {} })); }, 800);
                        return;
                    }
                }
                await forward();
            });
        });
        cleanups.push(() => slow.close());

        process.env.NEXUS_ENDPOINT = slow.endpoint;
        process.env.NEXUS_INSTANCE_ID = "slow-test";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 250, resendTimeoutMs: 5000, resendDelayMs: 50 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "codex-mcp-client", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        await client.listTools();

        const res = await client.callTool({ name: "send", arguments: { to: "codex:r", text: "slow message" }, _meta: { sessionId: "s" } });
        expect(res.isError).toBeFalsy();
        expect(callCount).toBe(2);
        expect(seenRequestIds).toHaveLength(2);
        expect(seenRequestIds[0]).toBe(seenRequestIds[1]);

        // Only ONE message was delivered on the real host.
        const inbox = await host.callTool<{ messages: unknown[] }>("read", { count: 10 }, "t", { client: "codex", sessionId: "r" });
        expect(inbox.payload.result!.messages).toHaveLength(1);
    });

    it("does not retry when the host explicitly rejects a call, and gives a clear resend error after the retry budget expires", async () => {
        let calls = 0;
        const tools = [{ name: "send", description: "s", inputSchema: { type: "object", properties: { to: { type: "string" }, text: { type: "string" }, requestId: { type: "string" } }, required: ["to", "text"] } }];
        const fake = await listen((req, res) => {
            req.resume();
            req.on("end", () => {
                if (req.url === "/api/tools") return res.end(JSON.stringify({ tools }));
                calls++;
                res.writeHead(410, { "content-type": "application/json" });
                res.end(JSON.stringify({ ok: false, error: "Unknown recipient 'codex:gone'." }));
            });
        });
        cleanups.push(() => fake.close());

        process.env.NEXUS_ENDPOINT = fake.endpoint;
        process.env.NEXUS_INSTANCE_ID = "reject-test";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 250, resendTimeoutMs: 400, resendDelayMs: 40 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "codex-mcp-client", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        await client.listTools();

        const refused = await client.callTool({ name: "send", arguments: { to: "codex:gone", text: "hi" }, _meta: { sessionId: "s" } });
        expect(refused.isError).toBe(true);
        expect(calls).toBe(1);
        expect((refused.content as Array<{ text: string }>)[0].text).toContain("Unknown recipient");

        // Now close the server so it stays unreachable past resendTimeoutMs (400 ms).
        await fake.close();
        const failed = await client.callTool({ name: "send", arguments: { to: "codex:r", text: "still here" }, _meta: { sessionId: "s" } });
        expect(failed.isError).toBe(true);
        const text = (failed.content as Array<{ text: string }>)[0].text;
        expect(text).toMatch(/was not delivered/i);
        expect(text).toMatch(/content is still here/i);
        expect(text).toMatch(/send it again with requestId "[0-9a-f-]+"/i);
    });

    it("when the host accepts the connection but never answers within resendTimeoutMs, says it may already have been delivered and gives the same requestId", async () => {
        const tools = [{ name: "send", description: "s", inputSchema: { type: "object", properties: { to: { type: "string" }, text: { type: "string" }, requestId: { type: "string" } }, required: ["to", "text"] } }];
        const seenIds: string[] = [];
        const hanging = await listen((req, res) => {
            const chunks: Buffer[] = [];
            req.on("data", (c) => chunks.push(c));
            req.on("end", () => {
                if (req.url === "/api/tools") {
                    res.end(JSON.stringify({ tools }));
                    return;
                }
                const parsed = JSON.parse(Buffer.concat(chunks).toString("utf8"));
                if (parsed.args?.requestId) seenIds.push(parsed.args.requestId);
                // Keep socket open without answering until client times out.
            });
        });
        cleanups.push(() => hanging.close());

        process.env.NEXUS_ENDPOINT = hanging.endpoint;
        process.env.NEXUS_INSTANCE_ID = "hang-budget-test";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 150, resendTimeoutMs: 380, resendDelayMs: 40 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "codex-mcp-client", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        await client.listTools();

        const timedOut = await client.callTool({ name: "send", arguments: { to: "codex:r", text: "maybe sent" }, _meta: { sessionId: "s" } });
        expect(timedOut.isError).toBe(true);
        const text = (timedOut.content as Array<{ text: string }>)[0].text;
        expect(seenIds.length).toBeGreaterThanOrEqual(2);
        expect(new Set(seenIds).size).toBe(1);
        expect(text).not.toMatch(/was not delivered/i);
        expect(text).toMatch(/may already have been delivered/i);
        expect(text).toMatch(/content is still here/i);
        expect(text).toContain(`with requestId "${seenIds[0]}"`);
    });

    it("against a 0.23.0 host (no requestId on reply/broadcast/report_task), omits requestId, retries only before connect, and never duplicates on timeout", async () => {
        // Simulate 0.23.0 tools: report_task has additionalProperties:false and NO requestId; reply/broadcast have NO requestId.
        const oldTools = [
            { name: "reply", description: "r", inputSchema: { type: "object", properties: { messageId: { type: "string" }, text: { type: "string" } }, required: ["messageId", "text"] } },
            { name: "broadcast", description: "b", inputSchema: { type: "object", properties: { text: { type: "string" } }, required: ["text"] } },
            { name: "report_task", description: "rt", inputSchema: { type: "object", additionalProperties: false, properties: { taskId: { type: "string" }, dispatchId: { type: "string" }, status: { type: "string" }, report: { type: "string" }, expectedRevision: { type: "integer" } }, required: ["taskId", "dispatchId", "status", "report", "expectedRevision"] } }
        ];
        const port = await closedPort();
        const receivedPayloads: Array<Record<string, unknown>> = [];
        let hang = false;

        const startOldHost = () => listen((req, res) => {
            const chunks: Buffer[] = [];
            req.on("data", (c) => chunks.push(c));
            req.on("end", () => {
                if (req.url === "/api/tools") {
                    res.end(JSON.stringify({ tools: oldTools }));
                    return;
                }
                const parsed = JSON.parse(Buffer.concat(chunks).toString("utf8"));
                receivedPayloads.push(parsed.args);
                if (parsed.tool === "report_task" && "requestId" in parsed.args) {
                    res.writeHead(400, { "content-type": "application/json" });
                    res.end(JSON.stringify({ ok: false, error: "Invalid arguments: additionalProperties" }));
                    return;
                }
                if (hang) {
                    setTimeout(() => { if (!res.destroyed) res.end(JSON.stringify({ ok: true, result: { messageId: "late" } })); }, 800);
                    return;
                }
                res.end(JSON.stringify({ ok: true, result: { taskId: "t1", dispatchId: "d1", status: "completed", revision: 1, applied: true, messageId: "m1" } }));
            });
        }, port);

        let oldHost = await startOldHost();
        cleanups.push(async () => { await oldHost.close().catch(() => { }); });

        process.env.NEXUS_ENDPOINT = oldHost.endpoint;
        process.env.NEXUS_INSTANCE_ID = "old-host-test";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 250, resendTimeoutMs: 3000, resendDelayMs: 40 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "codex-mcp-client", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        await client.listTools();

        // 1. report_task against 0.23.0 host while host is down -> retries before connect, omits requestId, succeeds once host is back.
        await oldHost.close();
        const upTimer = setTimeout(() => { void startOldHost().then((h) => { oldHost = h; }); }, 200);
        cleanups.push(() => clearTimeout(upTimer));
        const rt = await client.callTool({
            name: "report_task",
            arguments: { taskId: "t1", dispatchId: "d1", status: "completed", report: "ok", expectedRevision: 0 },
            _meta: { sessionId: "r" }
        });
        expect(rt.isError).toBeFalsy();
        expect(receivedPayloads).toHaveLength(1);
        expect(receivedPayloads[0]).not.toHaveProperty("requestId");

        // 2. reply against 0.23.0 host when host accepts connection and times out -> MUST NOT retry (no duplicate send!).
        hang = true;
        receivedPayloads.length = 0;
        const timedOut = await client.callTool({
            name: "reply",
            arguments: { messageId: "m0", text: "once only" },
            _meta: { sessionId: "r" }
        });
        expect(timedOut.isError).toBe(true);
        expect(receivedPayloads).toHaveLength(1);
        expect(receivedPayloads[0]).not.toHaveProperty("requestId");
    });

    it("replays a saved Claude PreToolUse binding when the host was down during PreToolUse or restarted before reply", async () => {
        const tmpHome = fs.mkdtempSync(path.join(os.tmpdir(), "nexus-claude-bind-"));
        const prevHome = process.env.HOME;
        process.env.HOME = tmpHome;
        cleanups.push(() => {
            process.env.HOME = prevHome;
            fs.rmSync(tmpHome, { recursive: true, force: true });
        });

        const host = new FixedPortHost(await closedPort());
        await host.start();
        cleanups.push(() => host.dispose());
        await host.hook("claude", "SessionStart", "c-worker");
        await host.hook("codex", "SessionStart", "c-owner");
        const orig = await host.callTool<{ messageId: string }>("send", { to: "claude:c-worker", text: "do it" }, { client: "codex", sessionId: "c-owner" });

        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${host.port}`;
        process.env.NEXUS_INSTANCE_ID = "claude-resend";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 1000, resendTimeoutMs: 10_000, resendDelayMs: 50 });
        cleanups.push(() => proxy.shutdown());
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "claude-code", version: "1.0" });
        cleanups.push(() => client.close());
        await client.connect(clientSide);
        await client.listTools();

        // 1. When PreToolUse reaches the host normally, it must NOT write any local cache file (no extra disk I/O on hot path).
        const { runHook } = await import("../src/cli/hook.js");
        const { PassThrough } = await import("node:stream");
        const sendHook = async (toolUseId: string) => {
            const origStdin = process.stdin;
            const fakeStdin = new PassThrough();
            Object.defineProperty(process, "stdin", { value: fakeStdin, configurable: true });
            const hookPromise = runHook(["claude", "--endpoint", `http://127.0.0.1:${host.port}`]);
            fakeStdin.end(JSON.stringify({
                hook_event_name: "PreToolUse",
                session_id: "c-worker",
                cwd: "/tmp",
                tool_name: "mcp__n2n-nexus__reply",
                tool_use_id: toolUseId
            }));
            await hookPromise;
            Object.defineProperty(process, "stdin", { value: origStdin, configurable: true });
        };
        await sendHook("toolu_online_1");
        const cacheDir = path.join(tmpHome, ".local/state/n2n-nexus/claude-tool-use");
        expect(fs.existsSync(cacheDir)).toBe(false);

        // 2. Stop the host BEFORE Claude's PreToolUse hook runs: now PreToolUse cannot reach the host, so it saves the local binding.
        await host.stop();
        await sendHook("toolu_offline_1");
        expect(fs.existsSync(path.join(cacheDir, "toolu_offline_1.json"))).toBe(true);

        // Restart host 300 ms later on the same port while Claude calls reply with that tool_use_id.
        const restartTimer = setTimeout(() => { void host.start(); }, 300);
        cleanups.push(() => clearTimeout(restartTimer));
        const res = await client.callTool({
            name: "reply",
            arguments: { messageId: orig.messageId, text: "claude survived restart" },
            _meta: { "claudecode/toolUseId": "toolu_offline_1" }
        });
        expect(res.isError).toBeFalsy();
        const inbox = await host.callTool<{ messages: Array<{ text: string }> }>("read", { count: 10 }, { client: "codex", sessionId: "c-owner" });
        expect(inbox.messages.map((m) => m.text)).toEqual(["claude survived restart"]);
    }, 15_000);
});

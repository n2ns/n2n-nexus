import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { png } from "./conformance/attachments.js";
import { openLink } from "./conformance/link.js";
import { PassThrough } from "node:stream";

import { SKILLS } from "../src/cli/skills.js";
import { NexusServer } from "../src/server/nexus.js";
import { NexusClient, NexusToolError, NexusTransportError } from "../src/client/nexus-client.js";
import { agentKit, type Profile } from "./conformance/agents.js";
import { Host, until } from "./conformance/harness.js";
import { closedPort, listen } from "./helpers/http.js";

/** A real n2n-nexus-host (the test build from tests/setup/go-host.ts) on a fresh temporary root. */
async function startHost(): Promise<Host> {
    const host = new Host();
    await host.start();
    return host;
}

describe("NexusClient error classification", () => {
    let daemon: Host;
    beforeEach(async () => { daemon = await startHost(); });
    afterEach(async () => { await daemon.dispose(); });

    it("reports a failed tool call as NexusToolError", async () => {
        const client = new NexusClient({ endpoint: `http://127.0.0.1:${daemon.port}` });
        await expect(client.callTool("get_task", { taskId: "nope" }, "t")).rejects.toBeInstanceOf(NexusToolError);
        await expect(client.callTool("no_such_tool", {}, "t")).rejects.toMatchObject({ name: "NexusToolError", status: 404 });
    });

    it("reports an unreachable daemon as NexusTransportError", async () => {
        const port = daemon.port;
        await daemon.stop();
        const client = new NexusClient({ endpoint: `http://127.0.0.1:${port}`, timeoutMs: 500 });
        await expect(client.fetchTools()).rejects.toBeInstanceOf(NexusTransportError);
        await expect(client.callTool("get_task", { taskId: "x" }, "t")).rejects.toBeInstanceOf(NexusTransportError);
    });
});

// The adapter serves both protocol eras: 2025-era clients open with `initialize`,
// 2026-07-28 clients probe with `server/discover` and send a `_meta` envelope per request.
const ERAS = {
    "2025-11-25 (initialize)": undefined,
    "2026-07-28 (stateless)": { mode: { pin: "2026-07-28" } }
} as const;

describe.each(Object.entries(ERAS))("MCP proxy, %s client", (_era, versionNegotiation) => {
    let daemon: Host;
    const proxies: NexusServer[] = [];
    beforeEach(async () => { daemon = await startHost(); });
    afterEach(async () => {
        await Promise.all(proxies.splice(0).map((proxy) => proxy.shutdown()));
        await daemon.dispose();
    });

    const newClient = (name: string) => new Client({ name, version: "1.0" }, versionNegotiation ? { versionNegotiation } : {});

    async function connectProxy(name = "test-ide", retryIntervalMs?: number) {
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${daemon.port}`;
        process.env.NEXUS_INSTANCE_ID = "proxy-test";
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer({ retryIntervalMs });
        proxies.push(proxy);
        await proxy.run({ transport: serverSide });
        const client = newClient(name);
        await client.connect(clientSide);
        return { proxy, client };
    }

    it("reads the first session snapshot even before initial daemon discovery finishes", async () => {
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${daemon.port}`;
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        proxies.push(proxy);
        void proxy.run({ transport: serverSide });
        const client = newClient("test-ide");
        await client.connect(clientSide);
        const { contents } = await client.readResource({ uri: "nexus://sessions" });
        expect(JSON.parse(contents[0].text as string)).toEqual({ peers: [] });
        await client.close();
    });

    it("shares one live session resource, refreshes after link loss and keeps peers caller-specific", async () => {
        const links: WebSocket[] = [];
        vi.stubGlobal("WebSocket", class extends WebSocket {
            constructor(url: string | URL) {
                super(url);
                links.push(this);
            }
        });
        try {
            const { hook } = agentKit(daemon);
            await hook("codex", "SessionStart", "first");
            await hook("claude", "SessionStart", "second");
            const { client } = await connectProxy("codex-mcp-client", 200);
            const uri = "nexus://sessions";
            expect((await client.listResources()).resources).toMatchObject([{ uri, mimeType: "application/json" }]);
            expect(links).toHaveLength(0);
            const read = async () => {
                const { contents } = await client.readResource({ uri });
                return (JSON.parse(contents[0].text as string) as { peers: Profile[] }).peers;
            };
            let changes = 0;
            client.setNotificationHandler("notifications/resources/updated", ({ params }) => {
                if (params.uri === uri) changes++;
            });
            const subscribe = async () => {
                if (versionNegotiation) return client.listen({ resourceSubscriptions: [uri] });
                await client.subscribeResource({ uri });
                return { close: () => client.unsubscribeResource({ uri }) };
            };
            const sub = await subscribe();
            await until(() => changes === 1);
            expect((await read()).map((p) => p.id).sort()).toEqual(["claude:second", "codex:first"]);
            const second = await subscribe();
            if (versionNegotiation) await second.close();
            await hook("claude", "UserPromptSubmit", "second");
            await until(() => changes === 2);
            expect((await read()).find((p) => p.id === "claude:second")).toMatchObject({ status: "working" });
            expect(links).toHaveLength(1);
            const result = await client.callTool({ name: "peers", arguments: {}, _meta: { sessionId: "first" } });
            expect(result.structuredContent).toMatchObject({
                self: { id: "codex:first" }, peers: [{ id: "claude:second", tasks: [], pendingApprovals: 0 }]
            });
            await hook("claude", "SessionEnd", "second");
            await until(() => changes === 3);
            expect(await read()).toMatchObject([{ id: "codex:first" }]);

            links[0].close();
            await until(() => changes === 4);
            await expect(read()).rejects.toThrow(/unavailable/i);
            await hook("codex", "SessionEnd", "first");
            await hook("pi", "SessionStart", "third");
            await until(() => changes === 5);
            expect(await read()).toMatchObject([{ id: "pi:third" }]);
            await sub.close();
            await until(() => links[1].readyState === WebSocket.CLOSED);
            await hook("antigravity", "SessionStart", "fourth");
            expect((await read()).map((p) => p.id).sort()).toEqual(["antigravity:fourth", "pi:third"]);
            await until(() => links[2].readyState === WebSocket.CLOSED);
            expect(changes).toBe(5);
            await client.close();
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it("sends an image and a file from MCP paths to a separate link without exposing the paths", async () => {
        const { client } = await connectProxy("codex-mcp-client");
        const { hook } = agentKit(daemon);
        await hook("codex", "SessionStart", "sender");
        const receiver = await openLink(daemon);
        const module = "nexus-attachments";
        try {
            await receiver.ask({ data: { module, op: "watch", key: "meta/" } });
            const listed = (await client.listTools()).tools;
            const name = "send_file";
            for (const [filename, bytes] of [
                ["截图.png", png],
                ["document.pdf", Buffer.from("%PDF-1.7\nexample")]
            ] as const) {
                const path = join(daemon.root, filename);
                await writeFile(path, bytes);
                expect(listed.find(t => t.name === name)?.inputSchema.required).toEqual(["path"]);
                const result = await client.callTool({ name, arguments: { path, text: "说明" }, _meta: { sessionId: "sender" } });
                expect(result.isError, JSON.stringify(result.content)).toBeFalsy();
                const item = result.structuredContent!;
                expect(item).toMatchObject({ filename, session: "codex:sender", text: "说明", size: bytes.length });
                expect(JSON.stringify(item)).not.toContain(daemon.root);
                const key = "meta/" + item.attachmentId;
                await until(() => receiver.frames.some(f => (f.changed as { key: string })?.key === key));
                expect(receiver.frames.at(-1)?.changed).toEqual({ module, key, value: { ...item, type: "file", way: "media" } });
                const get = { module, op: "get", key: "file/" + item.attachmentId + "/0" };
                expect((await receiver.ask({ data: get })).body).toEqual({ found: true, value: bytes.toString("base64") });
            }
        } finally {
            await receiver.close();
            await client.close();
        }
    });

    it("keeps the tool list when a tool call fails", async () => {
        const { client } = await connectProxy();
        const before = await client.listTools();
        expect(before.tools.length).toBeGreaterThan(0);
        const del = before.tools.find((t) => t.name === "host_delete_project");
        expect(del?.annotations).toMatchObject({ destructiveHint: true, readOnlyHint: false });
        expect(del?.title).toBe("Delete Project");

        const failed = await client.callTool({ name: "get_task", arguments: { taskId: "nope" } });
        expect(failed.isError).toBe(true);
        expect(JSON.stringify(failed.content)).toContain("not found");

        const after = await client.listTools();
        expect(after.tools.length).toBe(before.tools.length);
        await client.close();
    });

    it("tells the client how to find and message other AI sessions", async () => {
        const { client } = await connectProxy();
        const instructions = client.getInstructions() ?? "";
        for (const tool of ["peers", "send", "read", "reply", "go_offline"]) expect(instructions).toContain(tool);
        // The procedures are in the skills install copies.
        for (const skill of SKILLS) expect(instructions).toContain(skill);
        // pi shows only the start of the instructions, which must still name how to hand work over and how to ask.
        for (const tool of ["assign_task", "send"]) expect(instructions.slice(0, 240)).toContain(tool);
        await client.close();
    });

    it("answers an unknown tool with a JSON-RPC InvalidParams error", async () => {
        const { client } = await connectProxy();
        await expect(client.callTool({ name: "no_such_tool", arguments: {} }))
            .rejects.toMatchObject({ code: -32602, message: expect.stringContaining("Unknown tool: no_such_tool") });
        // The connection and tool list are unaffected.
        expect((await client.listTools()).tools.length).toBeGreaterThan(0);
        await client.close();
    });

    it("forwards successful calls and returns the daemon result", async () => {
        const { client } = await connectProxy();
        const result = await client.callTool({ name: "send_message", arguments: { message: "hi" } });
        expect(result.isError).toBeFalsy();
        const text = (result.content as Array<{ type: string; text: string }>)[0].text;
        expect(JSON.parse(text)).toMatchObject({ ok: true, sentTo: "global" });
        await client.close();
    });

    it("derives the instance id from the IDE name when none is pinned", async () => {
        delete process.env.NEXUS_INSTANCE_ID;
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${daemon.port}`;
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        proxies.push(proxy);
        await proxy.run({ transport: serverSide });
        const client = newClient("Fancy IDE");
        await client.connect(clientSide);
        await client.callTool({ name: "send_message", arguments: { message: "from ide" } });
        const recent = await daemon.callTool<{ messages: { from: string }[] }>("read_messages", { count: 5 }, "observer");
        expect(recent.payload.result?.messages[0].from).toMatch(/^mcp-.+-[0-9a-f]{8}-fancy-ide$/);
        await client.close();
    });
});

describe.each(Object.entries(ERAS))("MCP proxy tool list changes, %s client", (_era, versionNegotiation) => {
    it("tells the client when the daemon comes up and when it goes away", async () => {
        const port = await closedPort();
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${port}`;
        process.env.NEXUS_INSTANCE_ID = "changes-test";
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 500 });
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        await proxy.run({ transport: serverSide, input: new PassThrough(), onExit: () => { } });
        const client = new Client({ name: "ide", version: "1" }, versionNegotiation ? { versionNegotiation } : {});
        let changed = 0;
        client.setNotificationHandler("notifications/tools/list_changed", () => { changed++; });
        await client.connect(clientSide);
        // A 2025-era connection gets list_changed unsolicited; a 2026-07-28 one only on a subscription it opened.
        if (versionNegotiation) await client.listen({ toolsListChanged: true });
        try {
            expect((await client.listTools()).tools).toEqual([]);
            expect(changed).toBe(0);

            const daemon = await listen((req, res) => {
                req.resume();
                req.on("end", () => res.end(JSON.stringify({ tools: [{ name: "ping", description: "p", inputSchema: { type: "object", properties: {} } }] })));
            }, port);
            await until(() => changed === 1);
            expect((await client.listTools()).tools.map((t) => t.name)).toEqual(["ping"]);

            daemon.server.closeAllConnections();
            await daemon.close();
            const failed = await client.callTool({ name: "ping", arguments: {} });
            expect(failed.isError).toBe(true);
            await until(() => changed === 2);
            expect((await client.listTools()).tools).toEqual([]);
        } finally {
            await client.close();
            await proxy.shutdown();
        }
    });
});

describe("MCP proxy lifecycle", () => {
    it("shuts down and exits when its input ends, even while waiting for the daemon", async () => {
        process.env.NEXUS_ENDPOINT = "http://127.0.0.1:1"; // nothing listens here
        process.env.NEXUS_INSTANCE_ID = "lifecycle-test";
        const [, serverSide] = InMemoryTransport.createLinkedPair();
        const input = new PassThrough();
        let exited = false;
        const proxy = new NexusServer();
        await proxy.run({ transport: serverSide, input, onExit: () => { exited = true; } });
        expect((proxy as unknown as { retryTimer: unknown }).retryTimer).not.toBeNull();
        // Unless a test shortens it, the adapter asks an unreachable daemon again every 3 s.
        expect((proxy as unknown as { retryIntervalMs: number }).retryIntervalMs).toBe(3000);

        input.resume(); // the stdio transport keeps stdin flowing; mimic that so "end" fires
        input.end();
        await until(() => exited);
        expect((proxy as unknown as { retryTimer: unknown }).retryTimer).toBeNull();
    });
});

describe("MCP proxy instance id on 2026-07-28 connections", () => {
    let daemon: Host;
    let proxy: NexusServer | undefined;
    beforeEach(async () => { daemon = await startHost(); });
    afterEach(async () => { await proxy?.shutdown(); await daemon.dispose(); });

    it("keeps one instance id when later requests omit clientInfo", async () => {
        delete process.env.NEXUS_INSTANCE_ID;
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${daemon.port}`;
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        proxy = new NexusServer();
        await proxy.run({ transport: serverSide });

        const responses = new Map<number, unknown>();
        clientSide.onmessage = (m) => { const msg = m as { id?: number }; if (msg.id !== undefined) responses.set(msg.id, msg); };
        await clientSide.start();
        const meta = (withInfo: boolean) => ({
            "io.modelcontextprotocol/protocolVersion": "2026-07-28",
            "io.modelcontextprotocol/clientCapabilities": {},
            ...(withInfo ? { "io.modelcontextprotocol/clientInfo": { name: "Fancy IDE", version: "1" } } : {})
        });
        const call = async (id: number, text: string, withInfo: boolean) => {
            await clientSide.send({ jsonrpc: "2.0", id, method: "tools/call", params: { name: "send_message", arguments: { message: text }, _meta: meta(withInfo) } });
            for (let i = 0; i < 100 && !responses.has(id); i++) await new Promise((r) => setTimeout(r, 10));
        };
        await call(1, "with info", true);
        await call(2, "without info", false);

        const read = await daemon.callTool<{ messages: { from: string }[] }>("read_messages", { count: 5 }, "observer");
        const senders = new Set(read.payload.result?.messages.map((m) => m.from));
        expect(read.payload.result?.messages).toHaveLength(2);
        expect([...senders]).toHaveLength(1);
        expect([...senders][0]).toMatch(/-fancy-ide$/);
        await clientSide.close();
        await proxy.shutdown();
    });
});

describe("MCP proxy with a daemon that accepts connections but never answers", () => {
    it("still answers the client promptly and exits as soon as input ends", async () => {
        const net = await import("node:net");
        const sockets: import("node:net").Socket[] = [];
        const hung = net.createServer((sock) => { sockets.push(sock); });
        await new Promise<void>((r) => hung.listen(0, "127.0.0.1", () => r()));
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${(hung.address() as import("node:net").AddressInfo).port}`;
        process.env.NEXUS_INSTANCE_ID = "hung-test";

        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const input = new PassThrough();
        let exitedAt = 0;
        const proxy = new NexusServer();
        void proxy.run({ transport: serverSide, input, onExit: () => { exitedAt = Date.now(); } });

        const client = new Client({ name: "ide", version: "1" }, { versionNegotiation: { mode: { pin: "2026-07-28" } } });
        await client.connect(clientSide);
        // The first tools/list waits 1 s for the startup fetch (which hangs here for its 5 s timeout), no longer.
        const asked = Date.now();
        const list = await client.listTools();
        const waited = Date.now() - asked;
        expect(list.tools).toEqual([]);
        expect(waited).toBeGreaterThanOrEqual(900);
        expect(waited).toBeLessThan(1900);

        const endAt = Date.now();
        input.resume();
        input.end();
        for (let i = 0; i < 50 && !exitedAt; i++) await new Promise((r) => setTimeout(r, 10));
        expect(exitedAt).toBeGreaterThan(0);
        expect(exitedAt - endAt).toBeLessThan(500);

        sockets.forEach((s) => s.destroy());
        await new Promise((r) => hung.close(r));
    });
});

describe("MCP proxy with a daemon that answers the startup fetch after the client's first tools/list", () => {
    it("holds that first tools/list until the fetch is done, so the list is complete", async () => {
        const fake = await listen((req, res) => {
            req.resume();
            req.on("end", () => setTimeout(() => res.end(JSON.stringify({ tools: [{ name: "ping", description: "p", inputSchema: { type: "object", properties: {} } }] })), 500));
        });
        process.env.NEXUS_ENDPOINT = fake.endpoint;
        process.env.NEXUS_INSTANCE_ID = "first-list-test";

        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        void proxy.run({ transport: serverSide, input: new PassThrough(), onExit: () => { } });
        const client = new Client({ name: "ide", version: "1" });
        await client.connect(clientSide);
        try {
            expect((proxy as unknown as { connected: boolean }).connected).toBe(false);   // the list is asked for while the fetch is under way
            expect((await client.listTools()).tools.map((t) => t.name)).toEqual(["ping"]);
        } finally {
            await client.close();
            await proxy.shutdown();
            await fake.close();
        }
    });
});

describe("MCP proxy when the daemon changes tools", () => {
    it("finds new tools when the IDE requests the list again between calls", async () => {
        let names = ["first"];
        const fake = await listen((req, res) => {
            req.resume();
            res.end(JSON.stringify({ tools: names.map(name => ({ name, inputSchema: { type: "object" } })) }));
        });
        process.env.NEXUS_ENDPOINT = fake.endpoint;
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        const client = new Client({ name: "ide", version: "1" });
        try {
            await proxy.run({ transport: serverSide });
            await client.connect(clientSide);
            expect((await client.listTools()).tools.map(t => t.name)).toEqual(names);
            names = ["first", "new_tool"];
            expect((await client.listTools()).tools.map(t => t.name)).toEqual(names);
        } finally {
            await client.close();
            await proxy.shutdown();
            await fake.close();
        }
    });


    it("refreshes changed schemas before executing a call after an upgrade", async () => {
        let revision = "first", writes = 0, changed = 0;
        const fake = await listen((req, res) => {
            req.resume();
            if (req.url === "/api/tools") {
                res.setHeader("X-Nexus-Tools", revision);
                res.end(JSON.stringify({ tools: [{ name: "save", inputSchema: { type: "object" },
                    outputSchema: { type: "object", additionalProperties: false, properties: { [revision]: { type: "boolean" } } } }] }));
            } else if (req.headers["x-nexus-tools"] !== revision) {
                res.writeHead(412);
                res.end(JSON.stringify({ ok: false, error: "Tool definitions changed" }));
            } else {
                writes++;
                res.end(JSON.stringify({ ok: true, result: { [revision]: true } }));
            }
        });
        process.env.NEXUS_ENDPOINT = fake.endpoint;
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        const client = new Client({ name: "ide", version: "1" });
        client.setNotificationHandler("notifications/tools/list_changed", () => { changed++; });
        try {
            await proxy.run({ transport: serverSide });
            await client.connect(clientSide);
            await client.listTools();
            revision = "second";
            expect((await client.callTool({ name: "save", arguments: {} })).isError).toBe(true);
            expect(writes).toBe(0);
            await until(() => changed === 1);
            // A client may not have processed the notification yet.
            expect((await client.callTool({ name: "save", arguments: {} })).isError).toBe(true);
            expect(writes).toBe(0);
            expect((await client.listTools()).tools[0].outputSchema?.properties).toHaveProperty("second");
            expect((await client.callTool({ name: "save", arguments: {} })).structuredContent).toEqual({ second: true });
            expect(writes).toBe(1);
        } finally {
            await client.close();
            await proxy.shutdown();
            await fake.close();
        }
    });

    it("re-syncs its tool list and notifies the client", async () => {
        const tool = (name: string) => ({ name, description: name, inputSchema: { type: "object", properties: {} } });
        let tools = [tool("old_tool"), tool("kept_tool")];
        const fake = await listen((req, res) => {
            const send = (status: number, body: unknown) => { res.writeHead(status, { "Content-Type": "application/json" }); res.end(JSON.stringify(body)); };
            if (req.url === "/api/tools") return send(200, { tools });
            req.resume();
            req.on("end", () => send(404, { ok: false, error: "Unknown tool: 'old_tool'" }));
        });
        process.env.NEXUS_ENDPOINT = fake.endpoint;
        process.env.NEXUS_INSTANCE_ID = "drop-test";

        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const proxy = new NexusServer();
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "ide", version: "1" });
        let changed = 0;
        client.setNotificationHandler("notifications/tools/list_changed", () => { changed++; });
        await client.connect(clientSide);
        expect((await client.listTools()).tools.map((t) => t.name)).toEqual(["old_tool", "kept_tool"]);

        tools = [tool("kept_tool")]; // daemon upgraded without the proxy noticing
        await expect(client.callTool({ name: "old_tool", arguments: {} })).rejects.toMatchObject({ code: -32602 });
        expect((await client.listTools()).tools.map((t) => t.name)).toEqual(["kept_tool"]);
        expect(changed).toBeGreaterThan(0);

        await client.close();
        await proxy.shutdown();
        await fake.close();
    });
});

describe("MCP proxy with a daemon whose tool list is not a list", () => {
    it("treats it as no host: an empty list and a 'not available' call error, not a half-connected state", async () => {
        const fake = await listen((req, res) => {
            req.resume();
            req.on("end", () => { res.writeHead(200, { "Content-Type": "application/json" }); res.end("{}"); });
        });
        process.env.NEXUS_ENDPOINT = fake.endpoint;
        process.env.NEXUS_INSTANCE_ID = "no-list-test";

        const proxy = new NexusServer({ retryIntervalMs: 50 });
        const internals = proxy as unknown as { connected: boolean; cachedTools: unknown };
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        await proxy.run({ transport: serverSide });
        const client = new Client({ name: "ide", version: "1" });
        await client.connect(clientSide);

        expect((await client.listTools()).tools).toEqual([]);
        const call = await client.callTool({ name: "peers", arguments: {} });
        expect(call.isError).toBe(true);
        expect(JSON.stringify(call.content)).toContain("n2n-nexus-host is not available");
        expect(internals.connected).toBe(false);
        expect(internals.cachedTools).toEqual([]);

        await client.close();
        await proxy.shutdown();
        await fake.close();
    });
});

describe("MCP proxy reconnect loop", () => {
    it("never has more than one daemon request in flight while the daemon hangs", async () => {
        const net = await import("node:net");
        const open = new Set<import("node:net").Socket>();
        let maxConcurrent = 0;
        let total = 0;
        const hung = net.createServer((sock) => {
            sock.resume(); // read the request so the client's FIN is seen and "close" fires
            open.add(sock); total++;
            maxConcurrent = Math.max(maxConcurrent, open.size);
            sock.on("close", () => open.delete(sock));
        });
        await new Promise<void>((r) => hung.listen(0, "127.0.0.1", () => r()));
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${(hung.address() as import("node:net").AddressInfo).port}`;
        process.env.NEXUS_INSTANCE_ID = "retry-test";

        // Attempt (200 ms timeout) outlasts the interval (50 ms): setInterval would stack attempts.
        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 200 });
        const [, serverSide] = InMemoryTransport.createLinkedPair();
        const input = new PassThrough();
        let exited = false;
        void proxy.run({ transport: serverSide, input, onExit: () => { exited = true; } });
        await until(() => total >= 3, 5000);          // the startup attempt and two retries, each ended by its timeout
        expect(maxConcurrent).toBe(1);

        input.resume(); input.end();
        await until(() => exited);
        open.forEach((s) => s.destroy());
        await new Promise((r) => hung.close(r));
    });
});

describe("MCP proxy reconnect race", () => {
    it("keeps reconnecting if the daemon drops again while a successful attempt is still finishing", async () => {
        const http = await import("node:http");
        let drop = true;
        const tools = [{ name: "ping", description: "p", inputSchema: { type: "object", properties: {} } }];
        const fake = http.createServer((req, res) => {
            if (req.url === "/api/tools") { res.end(JSON.stringify({ tools })); return; }
            if (drop) { req.socket.destroy(); return; }
            req.resume();
            req.on("end", () => res.end(JSON.stringify({ ok: true, result: { pong: true } })));
        });
        // Reserve a port, keep it closed so the daemon starts "down".
        const port = await closedPort();
        process.env.NEXUS_ENDPOINT = `http://127.0.0.1:${port}`;
        process.env.NEXUS_INSTANCE_ID = "race";

        const proxy = new NexusServer({ retryIntervalMs: 50, requestTimeoutMs: 500 });
        const internals = proxy as unknown as { connected: boolean; notifyToolsChanged: () => Promise<void> };
        // Widen the window between "connected" and the end of the attempt (the client notification).
        const notify = internals.notifyToolsChanged.bind(proxy);
        internals.notifyToolsChanged = async () => { if (internals.connected) await new Promise((r) => setTimeout(r, 300)); await notify(); };

        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        const input = new PassThrough();
        await proxy.run({ transport: serverSide, input, onExit: () => { } });
        const client = new Client({ name: "ide", version: "1" });
        await client.connect(clientSide);

        await new Promise<void>((r) => fake.listen(port, "127.0.0.1", () => r()));
        for (let i = 0; i < 100 && !internals.connected; i++) await new Promise((r) => setTimeout(r, 10));
        const during = await client.callTool({ name: "ping", arguments: {} });   // transport error inside the window
        expect(JSON.stringify(during.content)).toContain("n2n-nexus-host unavailable");

        drop = false;
        await until(() => internals.connected, 5000);  // that call lost the connection; the loop went on and connected again
        const after = await client.callTool({ name: "ping", arguments: {} });
        expect(after.isError).toBeFalsy();

        input.resume(); input.end();
        await client.close();
        await proxy.shutdown();
        await new Promise((r) => fake.close(r));
    });
});

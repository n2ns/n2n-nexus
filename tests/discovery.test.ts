import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { spawnSync } from "node:child_process";
import dgram from "node:dgram";
import fs from "node:fs";
import http from "node:http";
import net, { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";

// The developer's own host may listen at the default endpoint: it is closed to this file's tests and (NODE_OPTIONS in runHook) to the CLIs they run.
import { DEFAULT_ENDPOINT_PORT, REFUSAL, importOption } from "./helpers/block-default-endpoint.mjs";
import { DISCOVER_ENDPOINT, LOCAL_ENDPOINT, NOT_CHOSEN, chooseHost, chosenHost, findHosts, resolveEndpoint } from "../src/client/discovery.js";
import { NexusServer } from "../src/server/nexus.js";
import { HOOK, Host } from "./conformance/harness.js";
import { NexusClient } from "../src/client/nexus-client.js";
import { waitForWake } from "../src/cli/hook.js";
import { REPO, cliEnv, runCli } from "./helpers/cli.js";
import { listen } from "./helpers/http.js";

// The hook cases run the built CLI (built by the globalSetup).
const TMP = path.join(REPO, "tests", "tmp", "discovery");
const HOME = path.join(TMP, "home");
const CHOICE = path.join(HOME, ".n2n-nexus", "chosen-host.json");

const saved = { HOME: process.env.HOME, USERPROFILE: process.env.USERPROFILE, NEXUS_DISCOVERY_PORT: process.env.NEXUS_DISCOVERY_PORT, NEXUS_ENDPOINT: process.env.NEXUS_ENDPOINT };
let udpPort = 0;
const sockets: dgram.Socket[] = [];

/** A UDP port that was free a moment ago. */
async function freeUdpPort(): Promise<number> {
    const socket = dgram.createSocket("udp4");
    await new Promise<void>((resolve) => socket.bind(0, () => resolve()));
    const { port } = socket.address();
    await new Promise<void>((resolve) => socket.close(() => resolve()));
    return port;
}

/** The discovery datagram as the contract defines it, independent of the client's own constant. */
const DATAGRAM = HOOK.discoveryQuery.padEnd(HOOK.discoveryQueryBytes, " ");

/**
 * A stand-in for the discovery responder of n2n-nexus-host bound to `host`: answers
 * the contract's discovery datagram on the test's UDP port with the host's reply.
 */
async function responder(httpPort: number, host = "0.0.0.0", hostId = "a", name = `pc-${hostId}`): Promise<dgram.Socket> {
    const socket = dgram.createSocket({ type: "udp4", reuseAddr: true });
    const reply = Buffer.from(JSON.stringify({ service: "n2n-nexus", version: "test", host, port: httpPort, hostId, name }));
    socket.on("message", (msg, rinfo) => {
        if (msg.toString("utf8") === DATAGRAM) socket.send(reply, rinfo.port, rinfo.address, () => { });
    });
    await new Promise<void>((resolve) => socket.bind(udpPort, () => resolve()));
    sockets.push(socket);
    return socket;
}

/** The endpoint of the first host that answers, or null. */
const discoverEndpoint = async (port: number, waitMs = 300) => (await findHosts(undefined, port, waitMs))[0]?.endpoint ?? null;

/** The user chose host "a" when it was at `endpoint`. */
const chosen = (endpoint: string) => chooseHost({ id: "a", name: "pc-a", endpoint });

beforeEach(async () => {
    fs.rmSync(TMP, { recursive: true, force: true });
    fs.mkdirSync(HOME, { recursive: true });
    udpPort = await freeUdpPort();
    process.env.HOME = HOME;
    process.env.USERPROFILE = HOME;
    process.env.NEXUS_DISCOVERY_PORT = String(udpPort);
});

afterEach(async () => {
    vi.restoreAllMocks();
    for (const socket of sockets.splice(0)) socket.close();
    for (const [key, value] of Object.entries(saved)) {
        if (value === undefined) delete process.env[key];
        else process.env[key] = value;
    }
});

afterAll(() => {
    fs.rmSync(TMP, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
});

/** NODE_OPTIONS for a CLI these tests run: the runner's own, plus the module that closes the default endpoint. */
const guarded = () => [process.env.NODE_OPTIONS, importOption].filter(Boolean).join(" ");

describe("the default endpoint", () => {
    // A bare TCP connection, nothing sent: were the guard missing, a host listening there would see no request.
    const probe = `require("node:net").connect(${DEFAULT_ENDPOINT_PORT}, "127.0.0.1").on("error", (e) => console.log(e.message)).on("connect", function () { this.destroy(); console.log("connected"); })`;

    it("is closed to these tests and to the CLIs they run, whatever listens there", async () => {
        expect(LOCAL_ENDPOINT).toBe(`http://127.0.0.1:${DEFAULT_ENDPOINT_PORT}`);
        const refusal = await new Promise<string>((resolve) => {
            const socket = net.connect(DEFAULT_ENDPOINT_PORT, "127.0.0.1");
            socket.on("error", (error) => resolve(error.message));
            socket.on("connect", () => { socket.destroy(); resolve("connected"); });
        });
        expect(refusal).toContain(REFUSAL);
        await expect(new NexusClient({ endpoint: LOCAL_ENDPOINT }).fetchTools()).rejects.toMatchObject({ code: "ECONNREFUSED", message: expect.stringContaining(REFUSAL) });

        const child = spawnSync(process.execPath, ["-e", probe], { env: cliEnv({ NODE_OPTIONS: guarded() }), encoding: "utf8" });
        expect(child.stdout).toContain(REFUSAL);
    });
});

describe("findHosts", () => {
    it("finds a responder and builds the endpoint from its address and HTTP port", async () => {
        await responder(4321);
        expect(await findHosts(undefined, udpPort, 300)).toEqual([{ id: "a", name: "pc-a", endpoint: "http://127.0.0.1:4321", version: "test", local: true }]);
    });

    it("lists every host that answers, each once, and stops at the one it looks for", async () => {
        await responder(4321);
        await responder(4322, "0.0.0.0", "b");
        await responder(4323, "0.0.0.0", "");
        expect((await findHosts(undefined, udpPort, 300)).map((host) => host.id).sort()).toEqual(["", "a", "b"]);
        const before = Date.now();
        expect((await findHosts("b", udpPort, 5000)).map((host) => host.endpoint)).toEqual(["http://127.0.0.1:4322"]);
        expect(Date.now() - before).toBeLessThan(2000);
    });

    it("also asks each address of the network, whose answers a firewall lets in, but not on every lookup of a host", async () => {
        const lan = { family: "IPv4", internal: false, mac: "", cidr: null };
        vi.spyOn(os, "networkInterfaces").mockReturnValue({
            lan: [{ ...lan, address: "192.0.2.7", netmask: "255.255.255.0" }], vpn: [{ ...lan, address: "198.51.100.9", netmask: "255.255.255.255" }]
        } as ReturnType<typeof os.networkInterfaces>);
        const asked: string[] = [];
        const createSocket = dgram.createSocket;
        vi.spyOn(dgram, "createSocket").mockImplementation((...args: Parameters<typeof dgram.createSocket>) => {
            const socket = createSocket(...args);
            socket.send = ((_query: Buffer, _port: number, target: string) => { asked.push(target); }) as typeof socket.send;
            return socket;
        });
        await findHosts(undefined, udpPort, 20);
        expect(asked).toHaveLength(4 + 254);
        expect(asked).toEqual(expect.arrayContaining(["192.0.2.255", "192.0.2.1", "192.0.2.254", "198.51.100.9"]));
        asked.length = 0;
        await findHosts("a", udpPort, 20);
        expect(asked.sort()).toEqual(["127.0.0.1", "192.0.2.255", "198.51.100.9", "255.255.255.255"]);
    });

    it("uses the bound address of a daemon on this machine that listens on one interface only", async () => {
        await responder(4321, "192.0.2.10");
        expect(await discoverEndpoint(udpPort)).toBe("http://192.0.2.10:4321");
    });

    it("uses loopback for a daemon on this machine that listens on all interfaces", async () => {
        await responder(4321);
        expect(await discoverEndpoint(udpPort)).toBe("http://127.0.0.1:4321");
    });

    it("connects to an IPv6-only host discovered on this machine", async (context) => {
        const server = http.createServer((_req, res) => res.end(JSON.stringify({ tools: [] })));
        try {
            await new Promise<void>((resolve, reject) => {
                server.once("error", reject);
                server.listen({ host: "::", port: 0, ipv6Only: true }, resolve);
            });
        } catch (error) {
            if (["EAFNOSUPPORT", "EADDRNOTAVAIL"].includes((error as NodeJS.ErrnoException).code ?? "")) {
                context.skip("IPv6 is unavailable on this host");
                return;
            }
            throw error;
        }
        try {
            const port = (server.address() as AddressInfo).port;
            await responder(port, "::");
            const endpoint = await discoverEndpoint(udpPort);
            expect(endpoint).toBe(`http://[::1]:${port}`);
            await expect(new NexusClient({ endpoint: endpoint! }).fetchTools()).resolves.toEqual([]);
        } finally {
            await new Promise<void>((resolve) => server.close(() => resolve()));
        }
    });

    it("keeps a remote host's concrete IPv6 address instead of its IPv4 discovery source", async () => {
        await responder(4321, "2001:db8::10");
        const createSocket = dgram.createSocket;
        vi.spyOn(dgram, "createSocket").mockImplementation((...args: Parameters<typeof dgram.createSocket>) => {
            const socket = createSocket(...args);
            socket.on("message", (_msg, source) => { source.address = "192.0.2.20"; });
            return socket;
        });
        expect(await discoverEndpoint(udpPort)).toBe("http://[2001:db8::10]:4321");
    });

    it("ignores a remote IPv6 wildcard that cannot be mapped to a reachable address", async () => {
        await responder(4321, "::");
        const createSocket = dgram.createSocket;
        vi.spyOn(dgram, "createSocket").mockImplementation((...args: Parameters<typeof dgram.createSocket>) => {
            const socket = createSocket(...args);
            socket.on("message", (_msg, source) => { source.address = "192.0.2.20"; });
            return socket;
        });
        expect(await discoverEndpoint(udpPort, 100)).toBeNull();
    });

    it("ignores out-of-range ports and remote replies advertising loopback or IPv4-mapped IPv6", async () => {
        await responder(70000);
        expect(await discoverEndpoint(udpPort, 100)).toBeNull();
        for (const socket of sockets.splice(0)) socket.close();

        for (const badHost of ["::1", "::ffff:0.0.0.0", "::ffff:127.0.0.1", "::ffff:192.0.2.99"]) {
            await responder(4321, badHost);
            const createSocket = dgram.createSocket;
            vi.spyOn(dgram, "createSocket").mockImplementation((...args: Parameters<typeof dgram.createSocket>) => {
                const socket = createSocket(...args);
                socket.on("message", (_msg, source) => { source.address = "192.0.2.20"; });
                return socket;
            });
            expect(await discoverEndpoint(udpPort, 80), badHost).toBeNull();
            vi.restoreAllMocks();
            for (const socket of sockets.splice(0)) socket.close();
        }
    });

    it("preserves a valid hostname bound by a daemon on this machine while rejecting malformed hosts", async () => {
        await responder(4321, "devbox.local");
        expect(await discoverEndpoint(udpPort)).toBe("http://devbox.local:4321");
        for (const socket of sockets.splice(0)) socket.close();

        await responder(4321, "bad host/evil");
        expect(await discoverEndpoint(udpPort)).toBe("http://127.0.0.1:4321");
    });

    it("gives up with null when nothing answers", async () => {
        const before = Date.now();
        expect(await discoverEndpoint(udpPort, 300)).toBeNull();
        expect(Date.now() - before).toBeLessThan(1_000);
    });
});

describe("resolveEndpoint", () => {
    it("lets doctor find the chosen host at its new address, and says when none is chosen", async () => {
        const daemon = new Host({ bindHost: "0.0.0.0", discoveryPort: udpPort });
        await daemon.start();
        try {
            const env = { HOME, USERPROFILE: HOME, PATH: process.env.PATH, SystemRoot: process.env.SystemRoot,
                NEXUS_ENDPOINT: DISCOVER_ENDPOINT, NEXUS_DISCOVERY_PORT: String(udpPort), NODE_OPTIONS: guarded() };
            const none = await runCli(["doctor"], { env });
            expect(none.stdout).toContain(NOT_CHOSEN);
            expect(none.code).toBe(1);

            const [found] = await findHosts();
            chooseHost({ ...found, endpoint: "http://127.0.0.1:1" });
            const result = await runCli(["doctor"], { env });
            expect(result.stdout).toContain(`host http://127.0.0.1:${daemon.port} (discover: ${found.name})`);
            expect(result.code).toBe(0);
            expect(chosenHost()?.endpoint).toBe(`http://127.0.0.1:${daemon.port}`);
        } finally {
            await daemon.dispose();
        }
    }, 30_000);

    it("finds the chosen host again when a background wait loses it", async () => {
        const server = await listen((req, res) => {
            req.resume();
            req.on("end", () => res.end(JSON.stringify({ output: { wake: "after restart", dispatchId: "new-host" } })));
        });
        try {
            await responder(server.port);
            chosen("http://127.0.0.1:1");
            // A lookup gives up after a second and the pause doubles: 5 s had room for one late answer only.
            await expect(waitForWake("codex", "s", DISCOVER_ENDPOINT, 30_000)).resolves.toEqual({
                text: "after restart", dispatchId: "new-host", endpoint: server.endpoint
            });
            expect(chosenHost()?.endpoint).toBe(server.endpoint);
        } finally {
            await server.close();
        }
    }, 40_000);

    it("passes any other endpoint through without a lookup", async () => {
        expect(await resolveEndpoint("http://10.0.0.5:5688")).toBe("http://10.0.0.5:5688");
        expect(fs.existsSync(CHOICE)).toBe(false);
    });

    it("throws while no host is chosen, also when one answers", async () => {
        await responder(4321);
        await expect(resolveEndpoint(DISCOVER_ENDPOINT)).rejects.toThrow(NOT_CHOSEN);
        await expect(resolveEndpoint(DISCOVER_ENDPOINT, { fresh: true })).rejects.toThrow(NOT_CHOSEN);
        fs.mkdirSync(path.dirname(CHOICE), { recursive: true });
        fs.writeFileSync(CHOICE, "{");
        await expect(resolveEndpoint(DISCOVER_ENDPOINT)).rejects.toThrow(NOT_CHOSEN);
    });

    it("takes only the chosen host, follows it to a new address and stays with it while it is off", async () => {
        chosen("http://127.0.0.1:4000");
        await responder(4322, "0.0.0.0", "b");
        const own = await responder(4321);
        expect(await resolveEndpoint(DISCOVER_ENDPOINT)).toBe("http://127.0.0.1:4000");      // no lookup until it fails there
        expect(await resolveEndpoint(DISCOVER_ENDPOINT, { fresh: true })).toBe("http://127.0.0.1:4321");
        expect(await resolveEndpoint(DISCOVER_ENDPOINT)).toBe("http://127.0.0.1:4321");
        expect(fs.readdirSync(path.dirname(CHOICE))).toEqual(["chosen-host.json"]);

        own.close();
        sockets.splice(sockets.indexOf(own), 1);
        expect(await resolveEndpoint(DISCOVER_ENDPOINT, { fresh: true })).toBe("http://127.0.0.1:4321");
    });
});

describe("n2n-nexus discover", () => {
    const run = (args: string[]) => runCli(["discover", ...args], { env: cliEnv({ NODE_OPTIONS: guarded() }), stdin: "" });

    it("lists the hosts and chooses the one named", async () => {
        const empty = await run([]);
        expect(empty.stdout).toContain("No n2n-nexus-host answers");
        expect(empty.code).toBe(1);

        await responder(4321);
        await responder(4322, "0.0.0.0", "b");
        await responder(4323, "0.0.0.0", "c", "pc-b");
        const listed = await run([]);
        expect(listed.code).toBe(0);
        expect(listed.stdout).toMatch(/pc-a at http:\/\/127\.0\.0\.1:4321 \(test, this computer, ID a\)/);
        expect(chosenHost()).toBeNull();

        const twice = await run(["pc-b"]);
        expect(twice.stderr).toContain("give the ID");
        expect(twice.code).toBe(1);
        expect((await run(["pc-a"])).code).toBe(0);
        expect(chosenHost()).toEqual({ id: "a", name: "pc-a", endpoint: "http://127.0.0.1:4321" });
        expect((await run(["c"])).code).toBe(0);
        expect(chosenHost()?.id).toBe("c");
    }, 30_000);

    it("is needed before install --endpoint discover, which installs nothing without it", async () => {
        await responder(4321);
        const result = await runCli(["install", "claude", "--endpoint", DISCOVER_ENDPOINT], { env: cliEnv({ NODE_OPTIONS: guarded(), CLAUDE_CONFIG_DIR: path.join(HOME, ".claude") }), stdin: "" });
        expect(result.stdout).toContain("n2n-nexus discover <ID or name>");
        expect(result.stderr).toContain("Nothing was installed");
        expect(result.code).toBe(1);
        expect(fs.existsSync(path.join(HOME, ".claude"))).toBe(false);
    }, 30_000);
});

describe("hook with --endpoint discover", () => {
    type Fake = { port: number; hits: number; close: () => Promise<void> };
    /** A host with this ID, which refuses what is meant for another one. */
    async function fakeDaemon(id = "a"): Promise<Fake> {
        const fake = { hits: 0 } as Fake;
        const server = await listen((req, res) => {
            req.resume();
            req.on("end", () => {
                if (req.headers["x-nexus-host"] !== id) {
                    res.statusCode = 421;
                    res.end(JSON.stringify({ ok: false, error: "This is another n2n-nexus-host." }));
                    return;
                }
                fake.hits++;
                res.setHeader("Content-Type", "application/json");
                res.end(JSON.stringify({ output: { hookSpecificOutput: { hookEventName: "PostToolUse", additionalContext: "hi" } } }));
            });
        });
        fake.port = server.port;
        fake.close = server.close;
        return fake;
    }

    async function runHook(event = "PostToolUse"): Promise<string> {
        const result = await runCli(["hook", "claude", "--endpoint", DISCOVER_ENDPOINT], {
            env: cliEnv({ NEXUS_ENDPOINT: "", NODE_OPTIONS: guarded() }),
            stdin: JSON.stringify({ hook_event_name: event, session_id: "s" })
        });
        return result.stdout;
    }

    it("sends to the chosen host only, wherever it is, and to no other while it is off", async () => {
        const fake = await fakeDaemon();
        const other = await fakeDaemon("b");
        try {
            await responder(other.port, "0.0.0.0", "b");
            const own = await responder(fake.port);
            expect(await runHook()).toBe("");                                      // none is chosen
            expect(fake.hits + other.hits).toBe(0);

            chosen(`http://127.0.0.1:${fake.port}`);
            expect(await runHook()).toContain("hi");
            chosen("http://127.0.0.2:1");                                          // it is gone from there
            expect(await runHook()).toContain("hi");
            chosen(`http://127.0.0.1:${other.port}`);                             // the other one has its old address
            expect(await runHook()).toContain("hi");
            expect(chosenHost()?.endpoint).toBe(`http://127.0.0.1:${fake.port}`);
            expect(fake.hits).toBe(3);

            own.close();
            sockets.splice(sockets.indexOf(own), 1);
            await fake.close();
            expect(await runHook("Stop")).toBe("");
            chosen(`http://127.0.0.1:${other.port}`);
            expect(await runHook("Stop")).toBe("");
            expect(other.hits).toBe(0);
        } finally {
            await other.close();
        }
    }, 30_000);

    it("does not look again after a SessionEnd times out, so it ends within Codex's 3 s limit", async () => {
        const fake = await fakeDaemon();
        // The address of the chosen host accepts the request and never answers.
        const hung = await listen(() => { /* never answers */ });
        try {
            await responder(fake.port);
            chosen(hung.endpoint);
            const started = Date.now();
            expect(await runHook("SessionEnd")).toBe("");
            expect(Date.now() - started).toBeLessThan(3000);
            expect(fake.hits).toBe(0);

            chosen(hung.endpoint);                                                 // other events still look again
            expect(await runHook()).toContain("hi");
            expect(fake.hits).toBe(1);
        } finally {
            hung.server.closeAllConnections();
            await hung.close();
            await fake.close();
        }
    }, 20_000);
});

describe("MCP adapter with NEXUS_ENDPOINT=discover", () => {
    it("connects to the chosen host once one is chosen, and follows the choice", async () => {
        const daemon = new Host();
        await daemon.start();
        try {
            process.env.NEXUS_ENDPOINT = DISCOVER_ENDPOINT;
            const adapter = new NexusServer({ retryIntervalMs: 100 });
            const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
            await adapter.run({ transport: serverSide });
            const client = new Client({ name: "test-ide", version: "1.0" });
            await client.connect(clientSide);
            expect(JSON.stringify(await client.callTool({ name: "peers", arguments: {} }))).toContain("n2n-nexus discover");

            const { hostId } = await new NexusClient({ endpoint: `http://127.0.0.1:${daemon.port}` }).health() as { hostId: string };
            await responder(daemon.port, "0.0.0.0", hostId);
            chooseHost({ id: hostId, name: "pc", endpoint: "http://127.0.0.1:1" });
            await vi.waitFor(async () => expect((await client.listTools()).tools.some((t) => t.name === "peers")).toBe(true), 5000);

            // The user chose another host: the next tool call follows,
            // so the conversation's hooks and tool calls reach the same daemon.
            let calls = 0;
            let revision: string | string[] | undefined;
            const other = await listen((req, res) => {
                req.resume();
                req.on("end", () => {
                    if (req.url === "/api/tools/call") {
                        calls++;
                        revision = req.headers["x-nexus-tools"];
                    }
                    res.setHeader("Content-Type", "application/json");
                    res.end(JSON.stringify(req.url === "/api/tools" ? { tools: [] } : { ok: true, result: { ok: true } }));
                });
            });
            try {
                chosen(other.endpoint);
                await client.callTool({ name: "send_message", arguments: { message: "hi" } });
                expect(calls).toBe(1);
                expect(revision).toBeTruthy();
            } finally {
                await other.close();
            }
            await client.close();
            await adapter.shutdown();
        } finally {
            await daemon.dispose();
        }
    }, 15_000);
});

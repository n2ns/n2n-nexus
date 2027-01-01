import { createHash } from "node:crypto";
import { createConnection, createServer, type Server } from "node:net";
import { lstatSync, unlinkSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { NexusClient } from "../client/nexus-client.js";
import { HOOK_REQUEST_TIMEOUT_MS, SESSION_PULSE_MS, isHookClient, type HookClient } from "../contract.js";
import { processAlive } from "./client-process.js";
import { SUCCESSOR_MS, codexSuccessor } from "./codex-daemon.js";
import { machineInfo } from "./machine.js";
import { processStamps } from "./process-stamp.js";
import { capabilities, claudeInterrupted, daemonState, endedCommands, perform, type Action, type Capabilities } from "./stall-actions.js";
import { UsageReader } from "./usage.js";

/** `daemon`: the file that names the Codex daemon, when the process is one (codex-daemon.ts). */
export type Watch = { client: HookClient; session: string; token: string; pid: number; stamp?: string; daemon?: string; tmux?: string };
type Entry = Watch & { active: boolean; shared: boolean; next: number; pending: boolean; goneAt?: number; restarted?: boolean; can?: Capabilities; listTerminals?: boolean; check?: Array<{ id: string; command: string }> };

/** How often the record files are looked at, and how long to wait when the host does not take the reports. */
const USAGE_MS = 30_000;
const USAGE_RETRY_MS = 10 * 60_000;
const USAGE_BATCH = 500;
/** Antigravity writes a response when it is over, with the time at which it began. */
const USAGE_LATE_MS = 10 * 60_000;

// Each worker has one fixed destination. A local registration cannot redirect its requests.
function address(endpoint: string): string {
    const key = createHash("sha256").update(JSON.stringify([os.homedir(), import.meta.url, endpoint])).digest("hex").slice(0, 24);
    if (process.platform === "win32") return "\\\\.\\pipe\\n2n-nexus-" + key;
    if (process.platform === "linux") return "\0n2n-nexus-" + key;
    return path.join(os.tmpdir(), "nx-" + key);
}

async function connectWorker(endpoint: string, watch: Watch): Promise<"ok" | "refused" | "unavailable"> {
    return new Promise(resolve => {
        const socket = createConnection(address(endpoint));
        socket.setTimeout(1200, () => socket.destroy());
        socket.on("error", (err: NodeJS.ErrnoException) => {
            if (err.code === "ECONNREFUSED") resolve("refused");
            socket.destroy();
        });
        socket.once("connect", () => socket.write(JSON.stringify(watch) + "\n"));
        socket.once("data", data => { resolve(data.toString() === "ok" ? "ok" : "unavailable"); socket.destroy(); });
        socket.once("close", () => resolve("unavailable"));
    });
}

export async function registerWatch(endpoint: string, watch: Watch): Promise<boolean> {
    return await connectWorker(endpoint, watch) === "ok";
}

function listen(server: Server, name: string): Promise<void> {
    return new Promise((resolve, reject) => {
        server.once("error", reject);
        server.listen(name, () => { server.off("error", reject); resolve(); });
    });
}

/** A single detached worker per installation and host. Registrations and timers are memory-only. */
export async function monitorSession(endpoint: string, first: Watch): Promise<void> {
    const host = new NexusClient({ endpoint });
    const entries = new Map<string, Entry>();
    let connections = 0;
    function add(w: Watch): void {
        if (entries.has(w.token)) return;
        let shared = false;
        for (const other of entries.values()) {
            if (other.pid !== w.pid || (other.stamp && w.stamp && other.stamp !== w.stamp)) continue;
            if (other.client === w.client && other.session === w.session) continue;
            shared = other.shared = true;
            other.next = 0;
        }
        entries.set(w.token, { ...w, next: 0, active: false, shared, pending: false });
    }
    const server = createServer(socket => {
        connections++;
        socket.setTimeout(1500, () => socket.destroy());
        socket.on("error", () => socket.destroy());
        socket.on("close", () => { connections--; });
        let data = "";
        socket.setEncoding("utf8");
        socket.on("data", chunk => {
            data += chunk;
            if (data.length > 16384) return socket.destroy();
            if (!data.includes("\n")) return;
            socket.pause();
            try {
                const w = JSON.parse(data);
                if (!isHookClient(w.client) || typeof w.session !== "string" || typeof w.token !== "string"
                    || !Number.isSafeInteger(w.pid) || w.pid <= 0 || w.pid > 0x7fffffff
                    || (w.stamp !== undefined && typeof w.stamp !== "string")
                    || (w.daemon !== undefined && typeof w.daemon !== "string")
                    || (w.tmux !== undefined && typeof w.tmux !== "string")) return socket.destroy();
                add(w);
                socket.end("ok");
                void tick();
            } catch { socket.destroy(); }
        });
    });
    const name = address(endpoint);
    for (let attempt = 0; ; attempt++) {
        try {
            await listen(server, name);
            break;
        } catch (err) {
            if ((err as NodeJS.ErrnoException).code !== "EADDRINUSE" || attempt >= 3) throw err;
            const old = process.platform === "darwin" ? lstatSync(name, { throwIfNoEntry: false }) : undefined;
            const result = await connectWorker(endpoint, first);
            if (result === "ok") return;
            // A killed macOS worker can leave an inode. Never unlink a slow worker or its replacement.
            if (result === "refused" && old?.isSocket() && old.uid === process.getuid?.()) {
                const file = lstatSync(name, { throwIfNoEntry: false });
                if (file?.ino === old.ino && file.dev === old.dev) unlinkSync(name);
            }
        }
    }

    /** Carry out what the host asks for a stalled session, then report how it went. */
    async function act(w: Entry, actions: Action[]): Promise<void> {
        const results: Array<{ id: string; ok: boolean; error?: string }> = [];
        for (const action of actions) {
            try {
                await perform(w, action);
                results.push({ id: action.id, ok: true });
            } catch (error) {
                results.push({ id: action.id, ok: false, error: (error as Error).message });
            }
        }
        // Its own request: the session may be gone by now, and its entry with it.
        try {
            const { output } = await host.hook({ client: w.client, input: { hook_event_name: "SessionPulse", session_id: w.session, monitor_id: w.token, results, can: w.can } }, HOOK_REQUEST_TIMEOUT_MS);
            if (Array.isArray(output?.actions)) await act(w, output.actions as Action[]);
        } catch { /* The host asks again when the session stays silent. */ }
    }

    async function report(w: Entry, exited: boolean): Promise<void> {
        w.pending = true;
        try {
            if (!exited) w.can = capabilities(w);
            // The host takes what is not said for impossible.
            const can = !exited && w.can && Object.values(w.can).some(Boolean) ? { can: w.can } : {};
            let daemon;
            try {
                if (!exited && w.listTerminals) daemon = await daemonState(w.session);
            } catch { /* The daemon may be restarting. */ }
            const ended = !exited && w.check ? endedCommands(w.pid, w.check) : [];
            const input = { hook_event_name: "SessionPulse", session_id: w.session, monitor_id: w.token, exited,
                ...(!exited && w.client === "claude" && claudeInterrupted(w.session) ? { interrupted: true } : {}),
                ...can, ...daemon, ...(ended.length ? { ended } : {}),
                ...(w.active ? { resume: true } : {}), ...(w.shared ? { shared: true } : {}),
                ...(w.restarted ? { restarted: true } : {}) };
            const { output } = await host.hook({ client: w.client, input }, HOOK_REQUEST_TIMEOUT_MS);
            w.restarted = false;
            w.listTerminals = output?.listTerminals === true;
            w.check = Array.isArray(output?.checkCommands) ? output.checkCommands as Entry["check"] : undefined;
            if (Array.isArray(output?.actions)) void act(w, output.actions as Action[]);
            if (!entries.has(w.token)) return;
            if (output?.active === true) {
                w.active = true;
                // Only retire a previous registration. A delayed response cannot revoke a newer one.
                for (const other of entries.values()) {
                    if (other === w) break;
                    if (other.client === w.client && other.session === w.session) entries.delete(other.token);
                }
            } else if (!output?.retry) entries.delete(w.token);
        } catch { /* The owner may outlive a network outage. Retry while it is alive. */ }
        finally {
            if (exited) entries.delete(w.token);
            w.pending = false;
            w.next = performance.now() + SESSION_PULSE_MS;
        }
    }

    const reader = new UsageReader();
    let usageNext = 0;
    let usagePass: Promise<void> | undefined;
    /** What the models used on this computer since the host last heard of it. */
    async function reportUsage(): Promise<void> {
        const send = async (usage: unknown[]) => {
            const { output } = await host.hook({ client: first.client, input: { hook_event_name: "UsageReport", machine: machineInfo(), usage } }, HOOK_REQUEST_TIMEOUT_MS);
            return typeof output?.after === "number" ? output.after : undefined;
        };
        try {
            const after = await send([]);
            usageNext = performance.now() + (after === undefined ? USAGE_RETRY_MS : USAGE_MS);
            if (after === undefined) return;
            const { usage, done } = await reader.read(after - USAGE_LATE_MS);
            for (let i = 0; i < usage.length; i += USAGE_BATCH) await send(usage.slice(i, i + USAGE_BATCH));
            done();
        } catch { usageNext = performance.now() + USAGE_MS; }
    }

    let checking = false;
    async function tick(): Promise<void> {
        if (checking) return;
        checking = true;
        try {
            const now = performance.now();
            if (!usagePass && usageNext <= now) usagePass = reportUsage().finally(() => { usagePass = undefined; });
            const ready = [...entries.values()].filter(w => !w.pending);
            const stamps = await processStamps(ready.filter(w => w.next <= now).map(w => w.pid));
            for (const w of ready) {
                if (!entries.has(w.token)) continue;
                const stamp = stamps.get(w.pid);
                const exited = stamp === "exited" || !processAlive(w.pid) || !!(stamp && w.stamp && w.stamp !== stamp);
                w.stamp ??= stamp;
                if (exited && w.daemon) {
                    const successor = codexSuccessor(w.daemon, w.pid);
                    if (successor !== undefined) {
                        Object.assign(w, { pid: successor, stamp: undefined, goneAt: undefined, restarted: true });
                        void report(w, false);
                        continue;
                    }
                    w.goneAt ??= now;
                    if (now - w.goneAt < SUCCESSOR_MS) continue;
                }
                if (exited || w.next <= now) void report(w, exited);
            }
        } finally {
            checking = false;
            if (!entries.size && !connections) {
                clearInterval(timer);
                server.close();
            }
        }
    }
    add(first);
    const timer = setInterval(() => void tick(), 2000);
    const closed = new Promise<void>(resolve => server.once("close", resolve));
    await tick();
    await closed;
    // The last session may have ended since the last report.
    await usagePass;
    await reportUsage();
}

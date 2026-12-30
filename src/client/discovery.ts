/**
 * LAN discovery of a host, query side. An n2n-nexus-host bound to a
 * non-loopback address answers UDP queries on the discovery port. The user
 * chooses one of those that answer (`n2n-nexus discover`), and a client
 * configured with the endpoint `discover` uses that host only: the choice in
 * `~/.n2n-nexus/chosen-host.json` has its ID, by which it is found again when
 * its address changes. While it is away nothing takes its place, neither another
 * host nor one on this machine.
 *
 * Node built-ins only (and contract.ts): the hook command imports this on every client event.
 */
import dgram from "node:dgram";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { isIPv4, isIPv6 } from "node:net";

import { DISCOVERY_QUERY, noDaemonHint } from "../contract.js";

/** Endpoint value that turns discovery on (NEXUS_ENDPOINT or --endpoint). */
export const DISCOVER_ENDPOINT = "discover";
export const LOCAL_ENDPOINT = "http://127.0.0.1:5688";
export const DEFAULT_DISCOVERY_PORT = 5688;
const DISCOVERY_WAIT_MS = 1000;
/** A process that looks for a host that is off asks each address of the network only this often. */
const NEIGHBOURS_INTERVAL_MS = 60_000;
let neighboursAskedAt = 0;

/** `host` is the host's bind address: a client on the same machine needs it unless it covers all interfaces. */
type DiscoveryReply = { service: "n2n-nexus"; version: string; host: string; port: number; hostId: string; name: string };
/** A host that answered. One before discovery had IDs has the `id` "" and cannot be chosen. */
export type FoundHost = { id: string; name: string; endpoint: string; version: string; local: boolean };
const ALL_INTERFACES = new Set(["0.0.0.0", "::", ""]);

/** UDP port of discovery queries (NEXUS_DISCOVERY_PORT, default 5688). */
function discoveryPort(): number {
    const parsed = parseInt(process.env.NEXUS_DISCOVERY_PORT || "", 10);
    return parsed > 0 ? parsed : DEFAULT_DISCOVERY_PORT;
}

/** The endpoint to use: `value` (e.g. `--endpoint`) when set, else NEXUS_ENDPOINT, else LOCAL_ENDPOINT. */
export function configuredEndpoint(value?: string): string {
    return value || process.env.NEXUS_ENDPOINT || LOCAL_ENDPOINT;
}

/** IPv4 LAN interfaces of this machine. */
function lanInterfaces(): os.NetworkInterfaceInfoIPv4[] {
    return Object.values(os.networkInterfaces()).flatMap((addresses) => addresses ?? [])
        .filter((a): a is os.NetworkInterfaceInfoIPv4 => a.family === "IPv4" && !a.internal);
}

/**
 * Directed broadcast address of every IPv4 LAN interface, plus the limited broadcast and loopback.
 * With `neighbours` also each address of these networks, at most the 254 around our own: a firewall
 * that lets in only answers of an address we wrote to, as that of WSL does, drops those to a broadcast.
 */
function queryTargets(neighbours: boolean): string[] {
    const targets = new Set(["255.255.255.255", "127.0.0.1"]);
    for (const a of lanInterfaces()) {
        const ip = a.address.split(".").map(Number);
        const mask = a.netmask.split(".").map(Number);
        targets.add(ip.map((octet, i) => (octet | (~mask[i] & 255))).join("."));
        const first = ip[3] & mask[3];
        const last = first | (~mask[3] & 255);
        for (let n = first + 1; neighbours && n < last; n++) targets.add([...ip.slice(0, 3), n].join("."));
    }
    return [...targets];
}

const HOSTNAME_RE = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*$/;
function isValidLocalHost(h: string): boolean {
    if (isIPv4(h)) return true;
    if (!HOSTNAME_RE.test(h)) return false;
    try {
        return new URL(`http://${h}`).hostname.toLowerCase() === h.toLowerCase();
    } catch {
        return false;
    }
}

/** Broadcast a query and return the hosts that answer in time, each once; with `id` only that one, as soon as it answers. */
export function findHosts(id?: string, udpPort = discoveryPort(), waitMs = DISCOVERY_WAIT_MS): Promise<FoundHost[]> {
    // A daemon on this machine answers from loopback or one of its own addresses: use loopback when it
    // listens on all interfaces, else the one address it is bound to.
    const own = new Set(lanInterfaces().map((a) => a.address));
    const isLocal = (rinfo: dgram.RemoteInfo) => own.has(rinfo.address) || rinfo.address.startsWith("127.");
    const address = (rinfo: dgram.RemoteInfo, reply: Partial<DiscoveryReply>) => {
        const local = isLocal(rinfo);
        if (typeof reply.host === "string" && isIPv6(reply.host)) {
            const host = new URL(`http://[${reply.host}]`).hostname;
            // The IPv4 discovery source cannot identify an IPv6-only listener on another machine,
            // and a remote reply must not redirect this machine to its own loopback or a forged IPv4 target.
            if (host === "[::]") return local ? "[::1]" : null;
            if (host === "[::ffff:0:0]") return local ? "127.0.0.1" : null;
            if (!local && (host === "[::1]" || host.startsWith("[::ffff:"))) return null;
            return host;
        }
        if (!local) return rinfo.address;
        return typeof reply.host === "string" && !ALL_INTERFACES.has(reply.host) && isValidLocalHost(reply.host) ? reply.host : "127.0.0.1";
    };
    return new Promise((resolve) => {
        const socket = dgram.createSocket("udp4");
        let done = false;
        const found: FoundHost[] = [];
        const finish = () => {
            if (done) return;
            done = true;
            clearTimeout(timer);
            socket.close();
            resolve(found);
        };
        const timer = setTimeout(finish, waitMs);
        socket.on("error", finish);
        socket.on("message", (msg, rinfo) => {
            try {
                const reply = JSON.parse(msg.toString("utf8")) as Partial<DiscoveryReply>;
                if (reply.service === "n2n-nexus" && Number.isInteger(reply.port) && reply.port! >= 1 && reply.port! <= 65535) {
                    const host = address(rinfo, reply);
                    if (host === null) return;
                    const text = (value: unknown) => typeof value === "string" ? value : "";
                    const one: FoundHost = { id: text(reply.hostId), name: text(reply.name), endpoint: `http://${host}:${reply.port}`, version: text(reply.version), local: isLocal(rinfo) };
                    if (id !== undefined && one.id !== id) return;
                    // It answers once for each network it shares with this machine.
                    if (!found.some((other) => one.id ? other.id === one.id : other.endpoint === one.endpoint)) found.push(one);
                    if (id !== undefined) finish();
                }
            } catch { /* not a discovery reply */ }
        });
        socket.bind(0, () => {
            socket.setBroadcast(true);
            const query = Buffer.from(DISCOVERY_QUERY);
            const neighbours = id === undefined || Date.now() - neighboursAskedAt >= NEIGHBOURS_INTERVAL_MS;
            if (neighbours) neighboursAskedAt = Date.now();
            for (const target of queryTargets(neighbours)) socket.send(query, udpPort, target, () => { });
        });
    });
}

/** The host the user chose, and where it was last found. */
export type HostChoice = { id: string; name: string; endpoint: string };

const choiceFile = () => path.join(os.homedir(), ".n2n-nexus", "chosen-host.json");

/** The chosen host, or null when none is chosen. */
export function chosenHost(): HostChoice | null {
    try {
        const { id, name, endpoint } = JSON.parse(fs.readFileSync(choiceFile(), "utf8")) as Partial<HostChoice>;
        if (typeof id !== "string" || !id || typeof endpoint !== "string" || !/^https?:$/.test(new URL(endpoint).protocol)) return null;
        return { id, name: typeof name === "string" ? name : "", endpoint };
    } catch {
        return null;
    }
}

/** Written next to the file and renamed over it: a hook reading it at the same time never sees a part. */
export function chooseHost({ id, name, endpoint }: HostChoice): void {
    const target = choiceFile();
    fs.mkdirSync(path.dirname(target), { recursive: true });
    const tmp = `${target}.${process.pid}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify({ id, name, endpoint }) + "\n");
    try {
        fs.renameSync(tmp, target);
    } catch (e) {
        fs.rmSync(tmp, { force: true });
        throw e;
    }
}

export const NOT_CHOSEN = `No n2n-nexus-host is chosen on this computer. Run "n2n-nexus discover" to list those in the network and choose one.`;

/** The endpoints this process got from the choice, with the host each stands for. */
const chosenAt = new Map<string, HostChoice>();

/** The ID of the host that has to answer at `endpoint`: only the chosen one may, another can have its old address. */
export const expectedHost = (endpoint: string): string | undefined => chosenAt.get(endpoint)?.id;

/** What to do when nothing answers at `endpoint`. */
export function unavailableHint(endpoint: string): string {
    const host = chosenAt.get(endpoint);
    if (!host) return noDaemonHint(endpoint);
    return `The host chosen on this computer, "${host.name}", is not reachable, and no other is used instead. Start n2n-nexus-host there with LAN access on, or choose another one with "n2n-nexus discover".`;
}

/** An endpoint as it is requested: `http` when the configured value names no scheme. */
export const withScheme = (endpoint: string): string => /^https?:\/\//i.test(endpoint) ? endpoint : `http://${endpoint}`;

const unreachableFile = () => path.join(os.homedir(), ".n2n-nexus", "unreachable-endpoint");

/** Remember that nothing answered at `endpoint` just now. */
export function markUnreachable(endpoint: string): void {
    try {
        fs.mkdirSync(path.dirname(unreachableFile()), { recursive: true });
        fs.writeFileSync(unreachableFile(), withScheme(endpoint) + "\n");
    } catch { /* best effort, as the cache above */ }
}

/** How long ago `endpoint` was found not to answer, or undefined when it has answered since. */
export function unreachableFor(endpoint: string): number | undefined {
    try {
        if (withScheme(fs.readFileSync(unreachableFile(), "utf8").trim()) !== withScheme(endpoint)) return undefined;
        return Math.max(0, Date.now() - fs.statSync(unreachableFile()).mtimeMs);
    } catch {
        return undefined;
    }
}

/** `endpoint` has just answered: the hooks of tool calls are sent there again. */
export function clearUnreachable(endpoint: string): void {
    if (unreachableFor(endpoint) === undefined) return;
    try {
        fs.rmSync(unreachableFile(), { force: true });
    } catch { /* best effort, as the cache above */ }
}

/**
 * The endpoint to use for a configured value: anything but `discover` as is.
 * For `discover`: where the chosen host was last found; with `fresh`, after a
 * client failed to reach it there, where it answers now. It throws when none is chosen.
 */
export async function resolveEndpoint(configured: string, options: { fresh?: boolean } = {}): Promise<string> {
    if (configured !== DISCOVER_ENDPOINT) return configured;
    let host = chosenHost();
    if (!host) throw new Error(NOT_CHOSEN);
    if (options.fresh) {
        const [found] = await findHosts(host.id);
        if (!found) {
            markUnreachable(host.endpoint);      // else each hook of a tool call would look for it
        } else if (found.endpoint !== host.endpoint) {
            host = found;
            try {
                if (chosenHost()?.id === found.id) chooseHost(found);      // not over what the user chose meanwhile
            } catch { /* best effort: it is looked for again */ }
        }
    }
    chosenAt.set(host.endpoint, host);
    return host.endpoint;
}

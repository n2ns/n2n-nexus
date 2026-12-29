import {
    isJSONRPCNotification, ResourceNotFoundError, SUBSCRIPTION_ID_META_KEY,
    type RequestId, type Server, type SubscriptionsAcknowledgedNotificationParams, type Transport
} from "@modelcontextprotocol/server";

const RESOURCE = {
    uri: "nexus://sessions",
    name: "Online Nexus sessions",
    description: "All online sessions, including your own. Use peers for your identity, tasks and pending approvals.",
    mimeType: "application/json"
};
const BEAT_MS = 15_000;
const SILENCE_MS = 45_000;

type Peer = { id: string };

function profiles(value: unknown): value is Peer[] {
    return Array.isArray(value) && value.every(p => typeof p?.id === "string" && p.id.length > 0);
}

function checkUri(uri: string) {
    if (uri !== RESOURCE.uri) throw new ResourceNotFoundError(uri);
}

/** One caller-independent view per adapter, only while subscribed or serving a read. */
export class SessionResource {
    private server?: Server;
    private readonly subscriptions = new Set<RequestId | symbol>();
    private readonly legacy = Symbol();
    private url?: URL;
    private socket?: WebSocket;
    private retry?: NodeJS.Timeout;
    private heartbeat?: NodeJS.Timeout;
    private deadline?: NodeJS.Timeout;
    private peers?: Map<string, Peer>;
    private readonly readers = new Set<(text?: string) => void>();

    constructor(private readonly timeoutMs: number, private readonly retryMs: number) { }

    register(server: Server, initialFetch: () => Promise<boolean> | null) {
        this.server = server;
        server.setRequestHandler("resources/list", () => ({ resources: [RESOURCE] }));
        server.setRequestHandler("resources/templates/list", () => ({ resourceTemplates: [] }));
        server.setRequestHandler("resources/read", async ({ params: { uri } }) => {
            checkUri(uri);
            if (!this.url) await initialFetch();
            const text = await this.read();
            if (!text) throw new Error("Nexus session list unavailable. Retry when the host link reconnects.");
            return { contents: [{ uri, mimeType: RESOURCE.mimeType, text }] };
        });
        server.setRequestHandler("resources/subscribe", ({ params: { uri } }) => {
            checkUri(uri);
            this.subscribe(this.legacy);
            return {};
        });
        server.setRequestHandler("resources/unsubscribe", ({ params: { uri } }) => {
            checkUri(uri);
            this.cancel(this.legacy);
            return {};
        });
    }

    // serveStdio handles modern subscriptions before the Server sees them. Observe
    // only accepted filters and cancellations. The SDK routes and stamps updates.
    observeSubscriptions(transport: Transport) {
        const send = transport.send.bind(transport);
        transport.send = (message, options) => {
            if (isJSONRPCNotification(message) && message.method === "notifications/subscriptions/acknowledged") {
                const params = message.params as SubscriptionsAcknowledgedNotificationParams;
                const id = params._meta?.[SUBSCRIPTION_ID_META_KEY];
                if ((typeof id === "number" || typeof id === "string") && params.notifications.resourceSubscriptions?.includes(RESOURCE.uri)) {
                    this.subscribe(id);
                }
            }
            return send(message, options);
        };
        const receive = transport.onmessage;
        transport.onmessage = (message, extra) => {
            if (isJSONRPCNotification(message) && message.method === "notifications/cancelled") {
                const id = message.params?.requestId;
                if (typeof id === "number" || typeof id === "string") this.cancel(id);
            }
            receive?.(message, extra);
        };
    }

    private subscribe(id: RequestId | symbol) {
        this.subscriptions.add(id);
        this.open();
    }

    private cancel(id: RequestId | symbol) {
        if (this.subscriptions.delete(id) && !this.subscriptions.size && !this.readers.size) this.close();
    }

    setEndpoint(url?: URL) {
        if (this.url?.href === url?.href) return;
        this.close();
        this.url = url;
        this.open();
    }

    private read() {
        if (this.peers) return this.snapshot();
        if (!this.url || this.retry) return undefined;
        return new Promise<string | undefined>(resolve => {
            this.readers.add(resolve);
            this.open();
        });
    }

    private snapshot() {
        return JSON.stringify({ peers: [...this.peers!.values()] });
    }

    private changed() {
        if (this.subscriptions.size) void this.server?.sendResourceUpdated({ uri: RESOURCE.uri }).catch(() => { });
    }

    private open() {
        if (!this.url || this.socket || this.retry || (!this.subscriptions.size && !this.readers.size)) return;
        const ws = this.socket = new WebSocket(this.url);
        const lost = () => {
            if (this.socket !== ws) return;
            this.close();
            if (this.subscriptions.size) {
                this.retry = setTimeout(() => {
                    this.retry = undefined;
                    this.open();
                }, this.retryMs);
            }
        };
        this.deadline = setTimeout(lost, this.timeoutMs);
        ws.onclose = ws.onerror = lost;
        ws.onopen = () => {
            if (this.socket !== ws) return;
            ws.send(JSON.stringify({ id: 1, watchPeers: {} }));
            this.heartbeat = setInterval(() => ws.send(JSON.stringify({ beat: true })), BEAT_MS);
        };
        ws.onmessage = event => {
            if (this.socket !== ws) return;
            try {
                const frame = JSON.parse(String(event.data));
                if (!this.peers && (frame.hostname || frame.beat)) return;
                clearTimeout(this.deadline);
                this.deadline = setTimeout(lost, SILENCE_MS);
                if (frame.beat) return;
                if (this.peers) {
                    const { removed, upsert } = frame.peerDelta;
                    if (!profiles(upsert) || !Array.isArray(removed) || !removed.every(id => typeof id === "string")) return lost();
                    for (const id of removed) this.peers.delete(id);
                    for (const peer of upsert) this.peers.set(peer.id, peer);
                } else {
                    if (frame.id !== 1 || frame.status !== 200 || !profiles(frame.body?.peers)) return lost();
                    this.peers = new Map(frame.body.peers.map((peer: Peer) => [peer.id, peer]));
                    if (this.readers.size) {
                        const text = this.snapshot();
                        for (const resolve of this.readers) resolve(text);
                        this.readers.clear();
                    }
                    if (!this.subscriptions.size) return this.close();
                }
                this.changed();
            } catch {
                lost();
            }
        };
    }

    private close() {
        clearTimeout(this.retry);
        this.retry = undefined;
        clearTimeout(this.deadline);
        clearInterval(this.heartbeat);
        const socket = this.socket;
        this.socket = undefined;
        socket?.close();
        for (const resolve of this.readers) resolve();
        this.readers.clear();
        if (this.peers) {
            this.peers = undefined;
            this.changed();
        }
    }
}

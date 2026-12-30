import { randomUUID } from "node:crypto";
import { basename, isAbsolute } from "node:path";
import {
    CLIENT_INFO_META_KEY,
    ProtocolError,
    ProtocolErrorCode,
    Server,
} from "@modelcontextprotocol/server";
import type { Tool, Transport } from "@modelcontextprotocol/server";
import { serveStdio, StdioServerTransport, type StdioServerHandle } from "@modelcontextprotocol/server/stdio";

import { NexusClient, NexusToolError, NexusTransportError, REQUEST_TIMEOUT_CODE } from "../client/nexus-client.js";
import { DISCOVER_ENDPOINT, LOCAL_ENDPOINT, NOT_CHOSEN, chosenHost, configuredEndpoint, resolveEndpoint, unavailableHint } from "../client/discovery.js";
import { pkg } from "../config/index.js";
import { ANTIGRAVITY_CONVERSATION_META_KEY, ANTIGRAVITY_ROOT_CONVERSATION_META_KEY, CLAUDE_TOOL_USE_META_KEY, CLIENT_INFO_NAMES, CODEX_SESSION_META_KEY, CODEX_THREAD_META_KEY, type Caller } from "../contract.js";
import { loadClaudeToolUse, removeClaudeToolUse } from "../cli/claude-tool-use.js";
import { ancestorPids } from "../cli/client-process.js";
import { machineInfo } from "../cli/machine.js";
import { SessionResource } from "./session-resource.js";
import { resolveInstanceId } from "./instance-id.js";

const RETRY_INTERVAL_MS = 3000;
/** How long the first tools/list waits for the startup daemon fetch before answering with what it has. */
const INITIAL_LIST_WAIT_MS = 1000;
/** Tools that carry a requestId so the adapter can retry across a host outage or slow answer. */
const RESEND_TOOLS = new Set(["send", "reply", "broadcast", "create_task", "assign_task", "report_task"]);
/** Total retry budget for RESEND_TOOLS: stays under Codex's 60 s tool timeout. */
const RESEND_TIMEOUT_MS = 50_000;
const RESEND_DELAY_MS = 500;
const RESEND_MAX_DELAY_MS = 2000;
const isPlainObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

/** Only this adapter sees the local path. Direct clients upload bytes and pass an attachment ID. */
function mcpTool(tool: Tool): Tool {
    if (tool.name !== "send_file") return tool;
    return {
        ...tool,
        inputSchema: {
            type: "object",
            properties: {
                path: { type: "string", description: "Absolute path of the file on this computer." },
                text: tool.inputSchema.properties!.text,
                retryAttachmentId: {
                    type: "string", format: "uuid",
                    description: "Only for an unconfirmed send. Reuse the ID from the error to publish the same upload."
                }
            },
            required: ["path"]
        }
    };
}

const SERVICE_NAME = "n2n-nexus";
/** Sent to the client on connect so the model knows it can talk to other AI sessions. */
const INSTRUCTIONS =
    "n2n-nexus connects this conversation with your user's other AI sessions. Hand independent work to one with " +
    "assign_task({to, brief}); ask or tell one something with send; peers lists them (your client's own agent list, " +
    "such as ListAgents, does not). Use reply to answer a message you received and read for the messages a " +
    "notification cut or did not show. What a message may ask of you is set by your user's own instructions. Do not " +
    "poll for answers: the hooks deliver them. notifyWhenIdle tells you when the recipient finishes its turn. " +
    "To wait for a message, end your turn: you need no wait or sleep tool, an idle conversation is woken when one arrives. " +
    "Every message wakes the recipient, except a notice with expectsReply " +
    "false to the conversation that assigned you an unfinished task: set expectsReply false on one that needs no " +
    "answer. Direct messaging needs the n2n-nexus hooks. Separately, send_message and read_messages are the shared " +
    "global chat and meetings, not direct messages. Before you start or join a meeting, or when a notification shows " +
    "meeting messages, read the nexus-meeting skill. When your user makes you the orchestrator (负责人, the lead) of " +
    "work, read the nexus-launch-worker skill first: it says which work to do yourself and which to hand out, how to " +
    "start new sessions with n2n-nexus launch, and how to accept and merge what the others did. (n2n-nexus install adds both skills.) " +
    "Projects, global docs, the strategy document and tasks are shared through the other tools. When your user asks " +
    "you to go offline, call go_offline.";

type RunOptions = {
    /** MCP transport; defaults to stdio. */
    transport?: Transport;
    /** Stream whose end means the client is gone; defaults to process.stdin when using stdio. */
    input?: NodeJS.ReadableStream;
    /** Called after shutdown triggered by `input` ending; defaults to process.exit(0). */
    onExit?: () => void;
};

type ClientInfo = { name?: string };

type NexusServerOptions = {
    /** Pause between reconnect attempts, measured from the end of the previous attempt. */
    retryIntervalMs?: number;
    /** Per-request timeout towards the daemon. */
    requestTimeoutMs?: number;
    /** Total retry budget for messaging/task write tools when the daemon is down or slow. */
    resendTimeoutMs?: number;
    /** Initial backoff between retries of messaging/task write tools. */
    resendDelayMs?: number;
};

/**
 * MCP adapter in front of the daemon. It holds no session of its own: each
 * tool call carries the caller the client named in the request's `_meta`
 * (see contract.ts), so one adapter can serve several conversations.
 *
 * Served through the v2 SDK's serveStdio entry, which answers both
 * protocol eras on one connection: 2026-07-28 clients (per-request `_meta`
 * envelope, `server/discover`, `subscriptions/listen`) and 2025-era clients
 * (`initialize` handshake).
 */
export class NexusServer {
    private server: Server | null = null;
    private handle: StdioServerHandle | null = null;
    private readonly client: NexusClient;
    private readonly sessions: SessionResource;
    private readonly requestTimeoutMs: number;
    private readonly resendTimeoutMs: number;
    private readonly resendDelayMs: number;
    private readonly sleepers = new Set<() => void>();
    private cachedTools: Tool[] = [];
    private retryTimer: NodeJS.Timeout | null = null;
    /** True while a reconnect loop is active (waiting or attempting). */
    private retrying = false;
    private readonly retryIntervalMs: number;
    /** Daemon in use; with NEXUS_ENDPOINT=discover it changes when a lookup finds another one. */
    private endpoint: string;
    private readonly discover: boolean;
    /** A lookup ran already, so the next one ignores the cache that led here. */
    private looked = false;
    private instanceId: string | undefined;
    private readonly workspace = process.cwd();
    private shutdownPromise: Promise<void> | null = null;
    private connected = false;
    private stopped = false;
    /**
     * First client name seen on this stdio connection. clientInfo is only a
     * SHOULD per request under 2026-07-28, so a request without it must not
     * fall back to a different instance id than its siblings.
     */
    private clientName: string | undefined;
    /** The pi caller, worked out on the first call from pi: the processes above this adapter do not change. */
    private piCaller: Caller | undefined;
    /** The first daemon fetch, started once serving has begun. */
    private initialFetch: Promise<boolean> | null = null;

    constructor(options: NexusServerOptions = {}) {
        const configured = configuredEndpoint();
        this.discover = configured === DISCOVER_ENDPOINT;
        this.endpoint = this.discover ? LOCAL_ENDPOINT : configured;
        this.retryIntervalMs = options.retryIntervalMs ?? RETRY_INTERVAL_MS;
        this.requestTimeoutMs = options.requestTimeoutMs ?? 5000;
        this.resendTimeoutMs = options.resendTimeoutMs ?? RESEND_TIMEOUT_MS;
        this.resendDelayMs = options.resendDelayMs ?? RESEND_DELAY_MS;
        this.sessions = new SessionResource(this.requestTimeoutMs, this.retryIntervalMs);
        this.client = new NexusClient({ endpoint: this.endpoint, timeoutMs: this.requestTimeoutMs });
    }

    /** Builds the MCP server instance serveStdio pins for the connection. */
    private buildServer(): Server {
        const server = new Server(
            { name: SERVICE_NAME, version: pkg.version },
            { capabilities: { tools: { listChanged: true }, resources: { subscribe: true } }, instructions: INSTRUCTIONS }
        );

        this.sessions.register(server, () => this.initialFetch);

        // The IDE can still be validating against its previous list while
        // notifications/tools/list_changed is in flight.
        let listedTools: Tool[] | undefined;
        server.setRequestHandler("tools/list", async (_request, ctx) => {
            this.identifyClient(ctx.mcpReq.envelope, server);
            // Give a local daemon a moment so the first list is complete; never block on a hung one.
            if (!this.connected && this.initialFetch) {
                await Promise.race([this.initialFetch, new Promise((r) => setTimeout(r, INITIAL_LIST_WAIT_MS))]);
            } else if (this.connected && listedTools === this.cachedTools) {
                // An explicit re-list can discover additions before the next call.
                // Startup, reconnect and list_changed already have a fresh list.
                await this.refreshTools();
            }
            listedTools = this.cachedTools;
            return { tools: listedTools.map(mcpTool) };
        });

        server.setRequestHandler("tools/call", async (request, ctx) => {
            this.identifyClient(ctx.mcpReq.envelope, server);
            const name = request.params.name;
            const resendable = RESEND_TOOLS.has(name);
            const chosen = this.discover ? chosenHost() : null;
            if (this.discover && !chosen) return { content: [{ type: "text", text: NOT_CHOSEN }], isError: true };
            if (!this.connected && !resendable) {
                return {
                    content: [{ type: "text", text: `n2n-nexus-host is not available at ${this.endpoint}. ${unavailableHint(this.endpoint)} Then retry.` }],
                    isError: true
                };
            }

            // Unknown tool is a protocol error (JSON-RPC -32602), not a tool execution error.
            const unknownTool = () => new ProtocolError(ProtocolErrorCode.InvalidParams, `Unknown tool: ${name}`);
            const definition = () => this.cachedTools.find((t) => t.name === name);
            const original = (listedTools ?? this.cachedTools).find((t) => t.name === name);
            if (!original && this.connected) throw unknownTool();

            let callingTool = false;
            try {
                if (this.stopped) throw new NexusTransportError("MCP connection is closed");
                callingTool = true;
                // A hook may have found the chosen host at another address, or the user has chosen
                // another one: this conversation's hooks and tool calls reach the same host.
                if (chosen && chosen.endpoint !== this.endpoint) this.useEndpoint(await resolveEndpoint(DISCOVER_ENDPOINT));
                const caller = this.callerOf(request.params._meta);
                const ensureSchema = (): Tool => {
                    const current = definition();
                    if (!current) throw unknownTool();
                    if (original && original !== current && JSON.stringify(original) !== JSON.stringify(current)) {
                        throw new Error("Tool definition changed. Refresh the tool list and try again. The tool was not run.");
                    }
                    return current;
                };
                let result: unknown;
                if (resendable || name === "send_file") {
                    const signal = name === "send_file" ? ctx.mcpReq.signal : undefined;
                    let args: unknown = request.params.arguments;
                    if (signal) {
                        ensureSchema();
                        args = await this.prepareFile(args, signal);
                    }
                    const outcome = await this.callResendable(name, args, caller, ensureSchema, signal);
                    if (!outcome.ok) return outcome.errorResponse;
                    result = outcome.result;
                } else {
                    const call = () => {
                        ensureSchema();
                        return this.client.callTool(name, request.params.arguments, this.instanceId, caller);
                    };
                    let replayedBinding = false;
                    try {
                        result = await call();
                    } catch (e) {
                        // Both failures precede execution. Never replay a call under a changed definition.
                        if (e instanceof NexusToolError && e.status === 412) {
                            if (!await this.refreshTools()) throw e;
                        } else if (e instanceof NexusTransportError && e.code === "ECONNREFUSED") {
                            if (!await this.connect(true)) throw e;
                        } else if (!replayedBinding && e instanceof NexusToolError && this.canReplayClaudeBinding(caller, e)) {
                            replayedBinding = true;
                            if (!await this.replayClaudeToolUse(caller, this.requestTimeoutMs)) throw e;
                        } else throw e;
                        result = await call();
                    }
                }
                if (caller?.client === "claude" && caller.toolUseId) removeClaudeToolUse(caller.toolUseId);
                // Every daemon result is a JSON object, so it goes out as structuredContent
                // (data tools also publish an outputSchema for it; write tools do not). The
                // JSON text keeps clients that only read content working (the spec's
                // backwards-compatibility advice).
                return {
                    content: [{ type: "text", text: JSON.stringify(result, null, 2) }],
                    structuredContent: result as Record<string, unknown>
                };
            } catch (e) {
                if (e instanceof ProtocolError) throw e;
                const message = e instanceof Error ? e.message : String(e);
                // The daemon dropped the tool since the list was fetched: resync so tools/list stops offering it.
                if (callingTool && e instanceof NexusToolError && e.status === 404) {
                    await this.refreshTools();
                    throw unknownTool();
                }
                if (!(e instanceof NexusTransportError)) {
                    // The daemon answered; the tool itself failed. Keep the tool list.
                    return { content: [{ type: "text", text: message }], isError: true };
                }
                if (e.code === REQUEST_TIMEOUT_CODE) {
                    // The daemon is up but slow: it may still finish the call, so it is neither
                    // treated as gone nor retried (a write tool would run twice).
                    return {
                        content: [{ type: "text", text: `n2n-nexus-host at ${this.endpoint} did not answer in time (${this.requestTimeoutMs} ms); the call may still complete there. Check its effect before calling ${name} again.` }],
                        isError: true
                    };
                }
                // Daemon went away — drop the tool list and start the retry loop
                await this.daemonUnavailable();
                const hint = e.code === "ECONNREFUSED" ? ` ${unavailableHint(this.endpoint)}` : "";
                return {
                    content: [{ type: "text", text: `n2n-nexus-host unavailable: ${message}.${hint} Reconnecting...` }],
                    isError: true
                };
            }
        });

        this.server = server;
        return server;
    }

    private identifyClient(meta: unknown, server: Server): void {
        if (this.instanceId) return;
        const envelope = meta as Record<string, unknown> | undefined;
        this.clientName = (envelope?.[CLIENT_INFO_META_KEY] as ClientInfo | undefined)?.name
            ?? server.getClientVersion()?.name;
        this.instanceId = resolveInstanceId(process.env, process.argv, this.workspace, this.clientName);
    }

    /**
     * The conversation behind a tool call, from the `_meta` its client attaches (verified for Claude Code, Codex and Antigravity);
     * pi attaches none, so the adapter names the processes above it (one is the pi process) and its machine.
     */
    private callerOf(meta: unknown): Caller | undefined {
        const fields = meta as Record<string, unknown> | undefined;
        if (this.clientName === CLIENT_INFO_NAMES.pi) return this.piCaller ??= piCaller();
        if (this.clientName === CLIENT_INFO_NAMES.claude) {
            const toolUseId = fields?.[CLAUDE_TOOL_USE_META_KEY];
            return typeof toolUseId === "string" && toolUseId ? { client: "claude", toolUseId } : undefined;
        }
        if (this.clientName === CLIENT_INFO_NAMES.codex) {
            const sessionId = fields?.[CODEX_SESSION_META_KEY];
            if (typeof sessionId !== "string" || !sessionId) return undefined;
            // The thread making the call: the session's own, or a sub-agent's (which carries its parent's session id).
            const threadId = fields?.[CODEX_THREAD_META_KEY];
            return typeof threadId === "string" && threadId ? { client: "codex", sessionId, threadId } : { client: "codex", sessionId };
        }
        if (this.clientName === CLIENT_INFO_NAMES.antigravity) {
            // The calling conversation; a sub-conversation (a sub-agent) also names its root conversation.
            const sessionId = fields?.[ANTIGRAVITY_CONVERSATION_META_KEY];
            if (typeof sessionId !== "string" || !sessionId) return undefined;
            const rootSessionId = fields?.[ANTIGRAVITY_ROOT_CONVERSATION_META_KEY];
            return typeof rootSessionId === "string" && rootSessionId && rootSessionId !== sessionId
                ? { client: "antigravity", sessionId, rootSessionId }
                : { client: "antigravity", sessionId };
        }
        return undefined;
    }

    private async daemonUnavailable(): Promise<void> {
        if (this.connected) {
            this.connected = false;
            this.sessions.setEndpoint(undefined);
            this.cachedTools = [];
            await this.notifyToolsChanged();
        }
        this.scheduleRetry();
    }

    /** Delivered unsolicited on 2025-era connections and via subscriptions/listen on 2026-07-28 ones. */
    private async notifyToolsChanged(): Promise<void> {
        await this.server?.sendToolListChanged().catch(() => { });
    }

    /** Upload once. A retry of publication needs only the original receipt. */
    private async prepareFile(args: unknown, signal: AbortSignal) {
        if (!isPlainObject(args) || typeof args.path !== "string" || !isAbsolute(args.path)) throw new Error("Provide an absolute file path.");
        if (args.text !== undefined && (typeof args.text !== "string" || [...args.text].length > 2000)) {
            throw new Error("The caption must be a string of at most 2000 characters.");
        }
        // A timestamp in a Mac or Linux file name can include colons.
        const filename = basename(args.path).replace(/[\\:]/g, "_");
        if (!filename.trim() || filename === "." || filename === ".." || /\p{Cc}/u.test(filename) || [...filename].length > 255) {
            throw new Error("Choose a file with a nonempty name of at most 255 characters and no control characters.");
        }
        if (args.retryAttachmentId !== undefined) {
            if (typeof args.retryAttachmentId !== "string" || !/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/.test(args.retryAttachmentId)) {
                throw new Error("Use the retryAttachmentId returned by the unconfirmed send.");
            }
            return { attachmentId: args.retryAttachmentId, filename, text: args.text };
        }
        try {
            const attachmentId = await this.client.uploadAttachment(args.path, signal);
            return { attachmentId, filename, text: args.text };
        } catch (error) {
            signal.throwIfAborted();
            if (error instanceof NexusTransportError) {
                if (error.code !== REQUEST_TIMEOUT_CODE) await this.daemonUnavailable();
                throw new Error(`Upload failed before publication. No file was published. ${error.message}`, { cause: error });
            }
            throw error;
        }
    }

    /** Attach a generated requestId when the model omitted one. */
    private prepareResendArgs(
        name: string,
        rawArgs: unknown,
        caller: Caller | undefined,
        generatedId: string,
        omitGeneratedForCreateTask: boolean
    ): { args: unknown; generatedRequestId: boolean; requestId: string | undefined; safeToRetryAfterConnect: boolean } {
        const asIs = { args: rawArgs, generatedRequestId: false, requestId: undefined };
        if (!isPlainObject(rawArgs)) return { ...asIs, safeToRetryAfterConnect: false };
        if (name === "send_file") return { ...asIs, safeToRetryAfterConnect: true };
        if (typeof rawArgs.requestId === "string" && rawArgs.requestId.length > 0) {
            return { ...asIs, requestId: rawArgs.requestId, safeToRetryAfterConnect: true };
        }
        // The host recognises a repeated assignment by its taskId.
        if (name === "assign_task" && typeof rawArgs.taskId === "string" && rawArgs.taskId.length > 0) return { ...asIs, safeToRetryAfterConnect: true };
        if (name === "create_task" && (!caller || omitGeneratedForCreateTask)) return { ...asIs, safeToRetryAfterConnect: false };
        return { args: { ...rawArgs, requestId: generatedId }, generatedRequestId: true, requestId: generatedId, safeToRetryAfterConnect: true };
    }

    private canReplayClaudeBinding(caller: Caller | undefined, error: NexusToolError): boolean {
        return caller?.client === "claude" && Boolean(caller.toolUseId) && error.message.includes("carries no agent session");
    }

    private async replayClaudeToolUse(caller: Caller | undefined, timeoutMs: number): Promise<boolean> {
        if (caller?.client !== "claude" || !caller.toolUseId) return false;
        const input = loadClaudeToolUse(caller.toolUseId);
        if (!input) return false;
        await this.client.hook({ client: "claude", input }, timeoutMs);
        return true;
    }

    private sleep(ms: number): Promise<void> {
        if (ms <= 0 || this.stopped) return Promise.resolve();
        return new Promise((resolve) => {
            const finish = () => {
                clearTimeout(timer);
                this.sleepers.delete(finish);
                resolve();
            };
            const timer = setTimeout(finish, ms);
            this.sleepers.add(finish);
        });
    }

    /**
     * Retry a publication by attachment ID or a message by requestId across outages or
     * slow answers up to `resendTimeoutMs` (default 50 s). Explicit host refusals are never retried; a call
     * the host could not recognise as a repeat is retried only when the connection never succeeded.
     */
    private async callResendable(
        name: string,
        rawArgs: unknown,
        caller: Caller | undefined,
        ensureSchema: () => Tool,
        signal?: AbortSignal
    ): Promise<{ ok: true; result: unknown } | { ok: false; errorResponse: { content: Array<{ type: "text"; text: string }>; isError: true } }> {
        const deadline = Date.now() + this.resendTimeoutMs;
        const generatedId = randomUUID();
        let delay = this.resendDelayMs;
        let needReconnect = !this.connected;
        let everConnected = false;
        let refreshedFor412 = false;
        let replayedBinding = false;
        let omitGeneratedForCreateTask = false;
        let lastError: NexusTransportError | undefined;
        let lastUsedRequestId: string | undefined;

        while (!this.stopped) {
            signal?.throwIfAborted();
            const remaining = deadline - Date.now();
            if (remaining <= 0) break;
            const attemptTimeout = Math.max(1, Math.min(this.requestTimeoutMs, remaining));

            if (needReconnect || !this.connected) {
                const ok = await this.connect(false, attemptTimeout);
                if (this.stopped) throw new NexusTransportError("MCP connection is closed");
                if (!ok) {
                    lastError = new NexusTransportError(`No connection to ${this.endpoint}`, "ECONNREFUSED", true);
                    const wait = Math.min(delay, Math.max(0, deadline - Date.now()));
                    if (wait <= 0) break;
                    await this.sleep(wait);
                    delay = Math.min(delay * 2, RESEND_MAX_DELAY_MS);
                    continue;
                }
                needReconnect = false;
            }

            signal?.throwIfAborted();
            ensureSchema();
            const prepared = this.prepareResendArgs(name, rawArgs, caller, generatedId, omitGeneratedForCreateTask);
            if (prepared.requestId) lastUsedRequestId = prepared.requestId;

            try {
                const result = await this.client.callTool(name, prepared.args, this.instanceId, caller, attemptTimeout, signal);
                return { ok: true, result };
            } catch (e) {
                signal?.throwIfAborted();
                if (e instanceof ProtocolError) throw e;
                let transportErr: NexusTransportError | undefined;
                if (e instanceof NexusToolError) {
                    if (e.status === 412 && !refreshedFor412) {
                        refreshedFor412 = true;
                        if (!await this.refreshTools(attemptTimeout)) throw e;
                        continue;
                    }
                    if (prepared.generatedRequestId && name === "create_task" && !omitGeneratedForCreateTask && e.message.includes("requestId needs a conversation")) {
                        omitGeneratedForCreateTask = true;
                        continue;
                    }
                    if (!replayedBinding && this.canReplayClaudeBinding(caller, e)) {
                        try {
                            const replayed = await this.replayClaudeToolUse(caller, attemptTimeout);
                            replayedBinding = true;
                            if (replayed) continue;
                        } catch (replayErr) {
                            if (replayErr instanceof NexusTransportError) transportErr = replayErr;
                            else throw e;
                        }
                    }
                    if (!transportErr) throw e;
                } else if (e instanceof NexusTransportError) {
                    transportErr = e;
                } else {
                    throw e;
                }

                lastError = transportErr;
                if (!transportErr.beforeConnect) everConnected = true;
                if (!transportErr.beforeConnect && !prepared.safeToRetryAfterConnect) throw transportErr;
                if (transportErr.beforeConnect || transportErr.code !== REQUEST_TIMEOUT_CODE) {
                    needReconnect = true;
                    replayedBinding = false;
                }
                const wait = Math.min(delay, Math.max(0, deadline - Date.now()));
                if (wait <= 0) break;
                await this.sleep(wait);
                delay = Math.min(delay * 2, RESEND_MAX_DELAY_MS);
            }
        }

        if (this.stopped) throw new NexusTransportError("MCP connection is closed");
        if (!everConnected || lastError?.code !== REQUEST_TIMEOUT_CODE) {
            await this.daemonUnavailable();
        }
        const waitedSec = Math.max(1, Math.round(this.resendTimeoutMs / 1000));
        const reqHint = name === "send_file" && isPlainObject(rawArgs)
            ? ` with the same path, caption and retryAttachmentId "${rawArgs.attachmentId}"`
            : lastUsedRequestId ? ` with requestId "${lastUsedRequestId}"` : "";
        const hint = lastError?.code === "ECONNREFUSED" ? ` ${unavailableHint(this.endpoint)}` : "";
        const text = everConnected
            ? `This ${name} was not confirmed: n2n-nexus-host at ${this.endpoint} accepted the connection but did not answer within ${waitedSec} s, so it may already have been delivered. Your content is still here — once n2n-nexus-host is responsive, call ${name} again${reqHint} so it is not sent twice.${hint}`
            : `This ${name} was not delivered: n2n-nexus-host at ${this.endpoint} could not be reached within ${waitedSec} s. Your content is still here — please send it again${reqHint} once n2n-nexus-host is back.${hint}`;
        return {
            ok: false,
            errorResponse: {
                content: [{ type: "text", text }],
                isError: true
            }
        };
    }

    /** Re-fetch the daemon's tool list; notify the client if it changed. */
    private async refreshTools(timeoutMs?: number): Promise<boolean> {
        try {
            const tools = await this.client.fetchTools(timeoutMs) as unknown as Tool[];
            const before = JSON.stringify(this.cachedTools);
            this.cachedTools = tools;
            if (JSON.stringify(tools) !== before) await this.notifyToolsChanged();
            return true;
        } catch {
            // Transport trouble is handled by the next call; keep the current list.
            return false;
        }
    }

    /**
     * Connect (with NEXUS_ENDPOINT=discover, to the chosen host).
     * `refused` skips the attempt when the caller has just seen ECONNREFUSED
     * from the same endpoint.
     */
    private async connect(refused = false, timeoutMs?: number): Promise<boolean> {
        if (this.discover) {
            if (!chosenHost()) return false;
            // First where it was last; on every later attempt (that failed) a new lookup.
            const endpoint = await resolveEndpoint(DISCOVER_ENDPOINT, { fresh: this.looked });
            this.looked = true;
            if (this.stopped) return false;
            if (endpoint !== this.endpoint) {
                this.useEndpoint(endpoint);
                refused = false;                  // the refusal was from the previous endpoint
            }
        }
        return !refused && await this.tryConnect(timeoutMs);
    }

    private useEndpoint(endpoint: string): void {
        console.error(`[n2n-nexus] Using daemon at ${endpoint}`);
        this.endpoint = endpoint;
        this.client.useEndpoint(endpoint);
        if (this.connected) this.sessions.setEndpoint(this.client.linkURL);
    }

    private async tryConnect(timeoutMs?: number): Promise<boolean> {
        try {
            const tools = await this.client.fetchTools(timeoutMs);
            if (this.stopped) return false;
            // JSON Schema produced by the daemon; the SDK models it as JSON values.
            this.cachedTools = tools as unknown as Tool[];
            this.connected = true;
            this.sessions.setEndpoint(this.client.linkURL);
            console.error(`[n2n-nexus] Connected to daemon. ${tools.length} tools loaded.`);
            await this.notifyToolsChanged();
            return true;
        } catch {
            return false;
        }
    }

    private stopRetry() {
        this.retrying = false;
        if (this.retryTimer) {
            clearTimeout(this.retryTimer);
            this.retryTimer = null;
        }
    }

    /** Stop reconnecting and close the MCP connection. Safe to call more than once. */
    shutdown(): Promise<void> {
        if (this.shutdownPromise) return this.shutdownPromise;
        this.stopped = true;
        for (const wake of [...this.sleepers]) wake();
        this.sessions.setEndpoint(undefined);
        this.stopRetry();
        this.shutdownPromise = (async () => {
            await this.handle?.close().catch(() => { });
        })();
        return this.shutdownPromise;
    }

    /**
     * Reconnect loop. Each attempt is scheduled only after the previous one
     * finished, so a daemon that hangs (attempt longer than the interval)
     * never accumulates concurrent requests.
     */
    private scheduleRetry() {
        if (this.retrying || this.stopped) return;
        this.retrying = true;
        const next = () => {
            this.retryTimer = setTimeout(async () => {
                console.error(`[n2n-nexus] Waiting for daemon at ${this.endpoint}...`);
                const ok = await this.connect();
                if (!this.retrying) return;           // stopped while the attempt was in flight
                // A tools/call may have lost the daemon again while this attempt was still
                // notifying the client; only stop if the connection is still up.
                if (ok && this.connected) this.stopRetry();
                else next();
            }, this.retryIntervalMs);
        };
        next();
    }

    /**
     * Serve MCP. Per the stdio transport spec the server should exit when its
     * input closes; without that the reconnect timer would keep the adapter
     * alive after the IDE went away.
     */
    async run(options: RunOptions = {}) {
        const stdio = !options.transport;
        const input: NodeJS.ReadableStream | undefined = options.input ?? (stdio ? process.stdin : undefined);
        const onExit = options.onExit ?? (() => process.exit(0));

        if (input) {
            const exit = () => { void this.shutdown().then(onExit); };
            input.once("end", exit);
            input.once("close", exit);
        }

        // Serve first so discover/initialize are answered even when the daemon hangs;
        // tools/list briefly waits for this fetch (2026-07-28 clients only hear
        // list_changed if they subscribe).
        const transport = options.transport ?? new StdioServerTransport();
        this.handle = serveStdio(() => this.buildServer(), {
            transport,
            onerror: (err) => console.error("[n2n-nexus] MCP transport error:", err.message)
        });
        this.sessions.observeSubscriptions(transport);
        const onclose = transport.onclose;
        transport.onclose = () => {
            onclose?.();
            void this.shutdown();
        };

        this.initialFetch = this.connect();
        const ok = await this.initialFetch;
        if (!ok && !this.stopped) {
            const why = this.discover && !chosenHost() ? NOT_CHOSEN : `n2n-nexus-host not available at ${this.endpoint}. ${unavailableHint(this.endpoint)}`;
            console.error(`[n2n-nexus] ${why} Retrying every ${this.retryIntervalMs / 1000}s...`);
            this.scheduleRetry();
        }
    }
}

/** A tool call from pi: the processes above this adapter, nearest first, and this machine. */
function piCaller(): Caller {
    const { hostname, platform, environment } = machineInfo();
    return { client: "pi", clientPids: ancestorPids(), machine: { hostname, platform, environment } };
}

import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { stat } from "node:fs/promises";
import http from "node:http";
import https from "node:https";
import { URL } from "node:url";

import type { Caller, HookRequest, HookResponse } from "../contract.js";
import { clearUnreachable, configuredEndpoint, expectedHost, withScheme } from "./discovery.js";

type ToolDefinition = {
    name: string;
    description: string;
    inputSchema: {
        type: "object";
        properties: Record<string, unknown>;
        required?: string[];
    };
    annotations?: Record<string, unknown>;
};

type NexusClientOptions = {
    endpoint?: string;
    timeoutMs?: number;
};

/** The daemon could not be reached or answered with something that is not JSON. */
export class NexusTransportError extends Error {
    /** System error code when the connection itself failed, e.g. "ECONNREFUSED". */
    constructor(message: string, public readonly code?: string, public readonly beforeConnect = false) {
        super(message);
        this.name = "NexusTransportError";
    }
}

/** NexusTransportError code when the daemon did not answer within the request timeout. */
export const REQUEST_TIMEOUT_CODE = "EREQUESTTIMEOUT";

/** The daemon answered, but the tool call itself failed (unknown tool, validation, not found, ...). */
export class NexusToolError extends Error {
    constructor(message: string, public readonly status: number) {
        super(message);
        this.name = "NexusToolError";
    }
}

function normalizeEndpoint(endpoint?: string): string {
    return withScheme(configuredEndpoint(endpoint));
}

/** Stream the file outside the JSON tool call and verify the host stored the same bytes. */
class Upload {
    readonly hash = createHash("sha256");

    constructor(readonly path: string, readonly size: number) {}

    pipe(req: http.ClientRequest, reject: (e: Error) => void): void {
        if (req.destroyed) return;
        const file = createReadStream(this.path, { end: this.size - 1 });
        const fail = (e: Error) => {
            reject(e);
            req.destroy();
        };
        file.on("error", fail);
        file.on("data", chunk => this.hash.update(chunk));
        file.on("end", () => {
            if (file.bytesRead !== this.size) fail(new Error("File changed during upload."));
        });
        req.on("close", () => file.destroy());
        file.pipe(req);
    }
}

export class NexusClient {
    private endpoint: string;
    private timeoutMs: number;
    private toolsRevision?: string;

    constructor(options: NexusClientOptions = {}) {
        this.endpoint = normalizeEndpoint(options.endpoint);
        this.timeoutMs = options.timeoutMs ?? 5000;
    }

    /** Follow a new discovery address with the revision of the list the adapter still has. */
    useEndpoint(endpoint: string): void {
        this.endpoint = normalizeEndpoint(endpoint);
    }

    get linkURL(): URL {
        const url = new URL("/api/link", this.endpoint);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        return url;
    }

    private request<T>(method: string, path: string, body?: unknown, timeoutMs = this.timeoutMs, connectTimeoutMs = timeoutMs, signal?: AbortSignal): Promise<T> {
        const url = new URL(path, this.endpoint);
        const payload = body instanceof Upload || body === undefined ? body : JSON.stringify(body);
        const hostId = expectedHost(this.endpoint);
        const transport = url.protocol === "https:" ? https : http;

        return new Promise((resolve, reject) => {
            const req = transport.request(
                url,
                {
                    method, signal,
                    headers: {
                        "Content-Type": payload instanceof Upload ? "application/octet-stream" : "application/json",
                        ...(hostId ? { "X-Nexus-Host": hostId } : {}),
                        ...(path === "/api/tools/call" && this.toolsRevision ? { "X-Nexus-Tools": this.toolsRevision } : {}),
                        ...(payload ? { "Content-Length": payload instanceof Upload ? payload.size : Buffer.byteLength(payload) } : {})
                    },
                    timeout: timeoutMs
                },
                (res) => {
                    let data = "";
                    res.setEncoding("utf8");
                    const interrupted = () => reject(new NexusTransportError("Response from n2n-nexus-host ended before completion", "ECONNRESET"));
                    res.on("aborted", interrupted);
                    res.on("error", (error) => reject(new NexusTransportError(error.message)));
                    res.on("close", () => { if (!res.complete) interrupted(); });
                    res.on("data", chunk => { data += chunk; });
                    res.on("end", () => {
                        let parsed: unknown;
                        try {
                            parsed = data ? JSON.parse(data) : {};
                        } catch {
                            reject(new NexusTransportError(`Invalid JSON response from n2n-nexus-host: ${data.slice(0, 200)}`));
                            return;
                        }
                        const status = res.statusCode ?? 0;
                        if (status === 421 && hostId) {
                            // Another host has this address now and did nothing: as if nobody listened there.
                            reject(new NexusTransportError(`Another n2n-nexus-host answers at ${this.endpoint}`, "ECONNREFUSED", true));
                        } else if (status >= 400) {
                            // The body may be any JSON value (null, a number, ...): only an object carries an error text.
                            const error = typeof parsed === "object" && parsed !== null ? (parsed as { error?: unknown }).error : undefined;
                            reject(new NexusToolError(typeof error === "string" && error ? error : `HTTP ${status}`, status));
                        } else {
                            if (path === "/api/tools" && Array.isArray((parsed as { tools?: unknown } | null)?.tools)) {
                                this.toolsRevision = res.headers["x-nexus-tools"]?.toString();
                            }
                            resolve(parsed as T);
                        }
                    });
                }
            );

            // An address that nothing answers at is told apart from a host that takes long.
            let didConnect = false;
            const silent = () => req.destroy(new NexusTransportError(`No connection to ${this.endpoint}`, "ETIMEDOUT", true));
            const connecting = setTimeout(silent, connectTimeoutMs);
            const connected = () => {
                didConnect = true;
                clearTimeout(connecting);
                clearUnreachable(this.endpoint);
            };
            req.on("socket", (socket) => socket.connecting ? socket.once("connect", connected) : connected());
            req.on("close", () => clearTimeout(connecting));
            req.on("error", (e: NodeJS.ErrnoException) => reject(e instanceof NexusTransportError ? e : new NexusTransportError(e.message, e.code, !didConnect)));
            req.on("timeout", () => req.socket?.connecting ? silent() : req.destroy(new NexusTransportError(`Request to ${this.endpoint} timed out after ${timeoutMs} ms`, REQUEST_TIMEOUT_CODE)));
            if (payload instanceof Upload) payload.pipe(req, reject);
            else req.end(payload);
        });
    }

    /** GET /health: n2n-nexus-host answers `{ ok, service: "n2n-nexus", version, contractVersion, sessions: { online } }`. */
    async health(): Promise<{ ok?: unknown; service?: unknown; version?: unknown; contractVersion?: unknown }> {
        return this.request("GET", "/health");
    }

    async fetchTools(timeoutMs?: number): Promise<ToolDefinition[]> {
        const res = await this.request<{ tools?: unknown }>("GET", "/api/tools", undefined, timeoutMs);
        if (typeof res !== "object" || res === null || !Array.isArray(res.tools)) throw new NexusTransportError("Invalid tools response from n2n-nexus-host");
        return res.tools as ToolDefinition[];
    }

    /** Forward a client hook event; `timeoutMs` overrides the client timeout (a background wait takes long), `connectTimeoutMs` limits the connection alone. */
    async hook(request: HookRequest, timeoutMs?: number, connectTimeoutMs?: number): Promise<HookResponse> {
        return this.request<HookResponse>("POST", "/api/hook", request, timeoutMs, connectTimeoutMs);
    }

    async uploadAttachment(path: string, signal: AbortSignal): Promise<string> {
        const file = await stat(path);
        if (!file.isFile() || !file.size || file.size > 128 * 1024 * 1024) {
            throw new Error("Choose a regular file between 1 byte and 128 MiB.");
        }
        signal.throwIfAborted();
        const upload = new Upload(path, file.size);
        const receipt = await this.request<{ attachmentId: string; size: number; sha256: string }>("POST", "/api/attachments", upload, undefined, undefined, signal);
        if (typeof receipt?.attachmentId !== "string" || receipt.attachmentId.length !== 36 ||
            receipt.size !== file.size || receipt.sha256 !== upload.hash.digest("hex")) {
            throw new Error("Could not verify the uploaded attachment. Nothing was published.");
        }
        return receipt.attachmentId;
    }

    async callTool(name: string, args: unknown, instanceId?: string, caller?: Caller, timeoutMs?: number, signal?: AbortSignal): Promise<unknown> {
        const res = await this.request<{ ok: boolean; result: unknown; error?: string }>(
            "POST", "/api/tools/call",
            { tool: name, args: args || {}, ...(instanceId ? { instanceId } : {}), ...(caller ? { caller } : {}) },
            timeoutMs, undefined, signal
        );
        if (!res || typeof res !== "object") throw new NexusTransportError("Invalid tool call response from n2n-nexus-host");
        if (!res.ok) throw new NexusToolError(res.error || "Tool call failed", 200);
        return res.result;
    }
}

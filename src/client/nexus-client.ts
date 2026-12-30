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

    private request<T>(method: string, path: string, body?: unknown, timeoutMs = this.timeoutMs, connectTimeoutMs = timeoutMs): Promise<T> {
        const url = new URL(path, this.endpoint);
        const payload = body !== undefined ? JSON.stringify(body) : undefined;
        const hostId = expectedHost(this.endpoint);
        const transport = url.protocol === "https:" ? https : http;

        return new Promise((resolve, reject) => {
            const req = transport.request(
                url,
                {
                    method,
                    headers: {
                        "Content-Type": "application/json",
                        ...(hostId ? { "X-Nexus-Host": hostId } : {}),
                        ...(path === "/api/tools/call" && this.toolsRevision ? { "X-Nexus-Tools": this.toolsRevision } : {}),
                        ...(payload ? { "Content-Length": Buffer.byteLength(payload) } : {})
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
                                // Older hosts omit the header. A later upgrade must still invalidate their list.
                                this.toolsRevision = res.headers["x-nexus-tools"]?.toString() || "legacy";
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
            if (payload) req.write(payload);
            req.end();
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

    async callTool(name: string, args: unknown, instanceId?: string, caller?: Caller, timeoutMs?: number): Promise<unknown> {
        const res = await this.request<{ ok: boolean; result: unknown; error?: string }>(
            "POST", "/api/tools/call",
            { tool: name, args: args || {}, ...(instanceId ? { instanceId } : {}), ...(caller ? { caller } : {}) },
            timeoutMs
        );
        if (!res || typeof res !== "object") throw new NexusTransportError("Invalid tool call response from n2n-nexus-host");
        if (!res.ok) throw new NexusToolError(res.error || "Tool call failed", 200);
        return res.result;
    }
}

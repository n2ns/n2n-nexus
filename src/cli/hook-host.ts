/** Hook transport, rediscovery and long polling. A wake is acknowledged to the host that sent it. */
import {
    MCP_SERVER_NAME, BACKGROUND_WAIT_EVENT, WAKE_RESULT_EVENT, HOOK_REQUEST_TIMEOUT_MS, WAIT_REQUEST_TIMEOUT_MS,
    SESSION_END_REQUEST_TIMEOUT_MS, WAIT_HOOK_TIMEOUT_SEC, WAKE_RETRY_FIRST_DELAY_MS,
    type HookClient, type HookRequest, type HookResponse
} from "../contract.js";
import { NexusClient, NexusTransportError, REQUEST_TIMEOUT_CODE } from "../client/nexus-client.js";
import { DISCOVER_ENDPOINT, markUnreachable, resolveEndpoint, unavailableHint, unreachableFor } from "../client/discovery.js";
import { saveClaudeToolUse } from "./claude-tool-use.js";
import { isPlainObject } from "./hook-io.js";

/** Errors after which the chosen host of `discover` is looked up again: it was never reached, so resending is safe. */
const UNREACHABLE_CODES = new Set(["ECONNREFUSED", "EHOSTUNREACH", "ENETUNREACH", "ETIMEDOUT", "EADDRNOTAVAIL"]);
/** Errors that take seconds to show: the address does not answer at all. */
const SILENT_CODES = new Set(["ETIMEDOUT", "EHOSTUNREACH"]);
/** How long the hooks of tool calls leave an address alone that did not answer. */
const UNREACHABLE_TTL_MS = 60_000;
/** How long a connection to such an address may take when it is tried again. */
const RETRY_CONNECT_MS = 1000;
const TOOL_EVENTS = new Set(["PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PostToolBatch"]);

/** The background wait ends before the client's hook timeout would kill it during a request. */
export const WAIT_DEADLINE_MS = (WAIT_HOOK_TIMEOUT_SEC - 10) * 1000;
/** The longest pause before a wait asks a host again that it could not reach: an idle conversation is back online that soon. */
const RECONNECT_MAX_DELAY_MS = 30_000;
const WAIT_RETRY_CODES = new Set([...UNREACHABLE_CODES, "ECONNRESET", "EPIPE", "ENOTFOUND", "EAI_AGAIN", REQUEST_TIMEOUT_CODE]);

/** Send one event, waiting for a decision on an approval and returning the responding host for monitor registration. */
export async function sendHook(configured: string, { client, input }: HookRequest): Promise<{ answer: unknown } | { endpoint: string } & HookResponse> {
    const event = input.hook_event_name;
    // These must finish within Codex's 3 s hook limit (discovery included): a short budget and a single attempt.
    const single = event === "SessionEnd" || (client === "codex" && event === "Interrupt");
    // The host holds the request until the user has answered.
    const asks = event === "PermissionRequest" && input.approval !== undefined;
    const timeoutMs = single ? SESSION_END_REQUEST_TIMEOUT_MS : asks ? WAIT_REQUEST_TIMEOUT_MS : HOOK_REQUEST_TIMEOUT_MS;
    const ownCall = event === "PreToolUse" && typeof input.tool_name === "string" && input.tool_name.startsWith(`mcp__${MCP_SERVER_NAME}__`);

    /** Send to `endpoint`; nothing listening there is reported with what to do about it. */
    const send = async (endpoint: string): Promise<HookResponse> => {
        // A computer that is off or in another network answers nothing, and each of the hooks around a tool
        // call would wait for it. What begins or ends a turn is still tried, so the host is used once it is back,
        // and so is what comes before a call of our own tools: the host knows the calling session by it.
        const silentMs = unreachableFor(endpoint);
        if (silentMs !== undefined && silentMs < UNREACHABLE_TTL_MS && typeof event === "string" && TOOL_EVENTS.has(event) && !ownCall) {
            throw new Error(`${endpoint} did not answer ${Math.round(silentMs / 1000)} s ago; ${event} was not sent.`);
        }
        try {
            return await new NexusClient({ endpoint }).hook({ client, input }, timeoutMs, silentMs !== undefined ? RETRY_CONNECT_MS : asks ? HOOK_REQUEST_TIMEOUT_MS : undefined);
        } catch (error) {
            if (asks && error instanceof NexusTransportError && !error.beforeConnect && WAIT_RETRY_CODES.has(error.code ?? "")) return { output: { timeout: true } };
            if (error instanceof NexusTransportError && SILENT_CODES.has(error.code ?? "")) markUnreachable(endpoint);
            if (!(error instanceof NexusTransportError && error.code === "ECONNREFUSED")) throw error;
            throw new NexusTransportError(`No n2n-nexus-host at ${endpoint}. ${unavailableHint(endpoint)}`, error.code);
        }
    };

    let target = await resolveEndpoint(configured);
    let response: HookResponse;
    try {
        try {
            response = await send(target);
        } catch (error) {
            // The chosen host is gone from there: look for it again.
            const code = error instanceof NexusTransportError ? error.code ?? "" : "";
            const unreachable = UNREACHABLE_CODES.has(code) || code === REQUEST_TIMEOUT_CODE;
            if (configured !== DISCOVER_ENDPOINT || !unreachable || single) throw error;
            const found = await resolveEndpoint(configured, { fresh: true });
            if (found === target) throw error;
            target = found;
            response = await send(target);
        }
    } catch (error) {
        // Save Claude Code's PreToolUse binding only when it could not reach the host,
        // avoiding any local disk I/O on normal tool calls.
        if (client === "claude" && ownCall) saveClaudeToolUse(input);
        throw error;
    }

    if (!isPlainObject(response) || !("output" in response)) throw new Error("invalid response from n2n-nexus-host");
    if (asks) return { answer: await approvalAnswer(configured, target, input, response.output) };
    return { endpoint: target, output: response.output };
}

/** How long an approval waits for a host that is gone, such as during its upgrade. */
const APPROVAL_OUTAGE_MS = 120_000;

/** Ask the host again until the user has answered the approval in `input`; undefined when it needs no answer any more. */
async function approvalAnswer(configured: string, endpoint: string, input: Record<string, unknown>, output: HookResponse["output"]): Promise<unknown> {
    const deadline = Date.now() + WAIT_DEADLINE_MS;
    let delay = WAKE_RETRY_FIRST_DELAY_MS;
    let lostAt: number | undefined;
    while (output?.timeout === true) {
        const remaining = deadline - Date.now();
        if (remaining <= 0) return undefined;
        try {
            output = (await new NexusClient({ endpoint }).hook({ client: "claude", input }, Math.min(WAIT_REQUEST_TIMEOUT_MS, remaining), HOOK_REQUEST_TIMEOUT_MS)).output;
            lostAt = undefined;
            delay = WAKE_RETRY_FIRST_DELAY_MS;
        } catch (error) {
            if (!(error instanceof NexusTransportError) || !WAIT_RETRY_CODES.has(error.code ?? "")) throw error;
            lostAt ??= Date.now();
            if (Date.now() - lostAt > APPROVAL_OUTAGE_MS) throw error;
            await new Promise((resolve) => setTimeout(resolve, delay));
            delay = Math.min(delay * 2, RECONNECT_MAX_DELAY_MS);
            endpoint = await resolveEndpoint(configured, { fresh: true });
        }
    }
    return output?.approval;
}

/** A wake from the host: the notification text and the id its delivery is reported under. */
export type Wake = { text: string; dispatchId: string; endpoint: string };

/** waitForWake's answer when the host says the session has ended (SessionEnd or go_offline). */
export const OFFLINE = "offline";

/**
 * Ask the daemon until something arrives for the session (the wake), the
 * session becomes active again, the deadline passes or, checked before each
 * request, `stop` says the client is gone (null), or the host says the
 * session has ended (OFFLINE). `about` goes with each request: what the wait
 * belongs to. The wait of a SessionStart (`session_start`) runs beside the hook
 * that reports the event, and the host has it asked again until it knows the
 * session; once it has held the wait, it is one like any other.
 */
export async function waitForWake(client: HookClient, sessionId: string, configured: string, deadlineMs = WAIT_DEADLINE_MS, stop: () => boolean | Promise<boolean> = () => false, about: Record<string, unknown> = {}): Promise<Wake | typeof OFFLINE | null> {
    const deadline = Date.now() + deadlineMs;
    let endpoint = await resolveEndpoint(configured);
    let delay = WAKE_RETRY_FIRST_DELAY_MS;
    let fresh = false;
    const pause = async () => {
        await new Promise((resolve) => setTimeout(resolve, delay));
        delay = Math.min(delay * 2, RECONNECT_MAX_DELAY_MS);
    };
    while (Date.now() < deadline) {
        if (fresh) endpoint = await resolveEndpoint(configured, { fresh: true });
        const remaining = deadline - Date.now();
        if (remaining <= 0 || await stop()) return null;
        let response: HookResponse;
        try {
            response = await new NexusClient({ endpoint }).hook({ client, input: { hook_event_name: BACKGROUND_WAIT_EVENT, session_id: sessionId, ...about } }, Math.min(WAIT_REQUEST_TIMEOUT_MS, remaining), Math.min(HOOK_REQUEST_TIMEOUT_MS, remaining));
        } catch (error) {
            if (!(error instanceof NexusTransportError) || !WAIT_RETRY_CODES.has(error.code ?? "")) throw error;
            if (Date.now() + delay >= deadline) return null;
            await pause();
            fresh = true;
            continue;
        }
        fresh = false;
        const output = isPlainObject(response) ? response.output : null;
        if (!isPlainObject(output)) return null;
        if (output.retry === true) {
            if (Date.now() + delay >= deadline) return null;
            await pause();
            continue;
        }
        delay = WAKE_RETRY_FIRST_DELAY_MS;
        if (typeof output.wake === "string" && typeof output.dispatchId === "string") return { text: output.wake, dispatchId: output.dispatchId, endpoint };
        if (output.offline === true) return OFFLINE;
        if (output.timeout !== true) return null;
        const { session_start: _, ...rest } = about;
        about = rest;
    }
    return null;
}

/** False means the host did not acknowledge delivery, so the sender cannot safely retry. */
export async function reportWake(client: HookClient, sessionId: string, wake: Wake, ok: boolean): Promise<boolean> {
    return new NexusClient({ endpoint: wake.endpoint })
        .hook({ client, input: { hook_event_name: WAKE_RESULT_EVENT, session_id: sessionId, dispatch_id: wake.dispatchId, ok } }, HOOK_REQUEST_TIMEOUT_MS)
        .then(() => true, () => false);
}

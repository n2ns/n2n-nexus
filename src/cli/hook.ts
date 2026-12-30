/**
 * `n2n-nexus hook <claude|codex|pi> [--endpoint <url>] [--wait]`,
 * `n2n-nexus hook claude --wake` (Claude Code's FileChanged hook, claude-wake.ts) and
 * `n2n-nexus hook antigravity <Event>|--wait [--endpoint <url>]`: forward one client
 * hook event to the daemon and print its output, or with `--wait` run the
 * background wait that wakes an idle conversation. Runs on every tool call, so
 * it loads only node built-ins (no MCP SDK or zod; node:sqlite only to read a
 * Codex conversation's title, see title.ts), and every failure
 * is silent: exit 0 with nothing on stdout (a Claude SessionStart or CwdChanged
 * still names the file to watch), so the client carries on unaffected.
 */
import { spawn, spawnSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { entryScript } from "./entry.js";

import {
    MCP_SERVER_NAME, BACKGROUND_WAIT_EVENT, WAKE_RESULT_EVENT, HOOK_INPUT_FIELDS, HOOK_REQUEST_TIMEOUT_MS, WAIT_REQUEST_TIMEOUT_MS, SESSION_END_REQUEST_TIMEOUT_MS, WAIT_HOOK_TIMEOUT_SEC, WAKE_RETRY_FIRST_DELAY_MS, WAKE_RETRY_MAX_DELAY_MS, noDaemonHint,
    isHookClient, type HookClient, type HookResponse
} from "../contract.js";
import { NexusClient, NexusTransportError, REQUEST_TIMEOUT_CODE } from "../client/nexus-client.js";
import { DISCOVER_ENDPOINT, configuredEndpoint, markUnreachable, resolveEndpoint, unreachableFor } from "../client/discovery.js";
import { claudeApproval, claudeDecision, codexAnswered, codexApproval } from "./approval.js";
import { deliverWake, removeWakeFile, takeWake, watchPaths } from "./claude-wake.js";
import { saveClaudeToolUse } from "./claude-tool-use.js";
import { SHELL_NAMES, hookClientPid, parsePid, processAlive } from "./client-process.js";
import { machineInfo } from "./machine.js";
import { cleanTitle, readTitle } from "./title.js";
import { lastAnswer } from "./turn-text.js";

/** Errors after which a discovered daemon is looked up again: it was never reached, so resending is safe. */
const UNREACHABLE_CODES = new Set(["ECONNREFUSED", "EHOSTUNREACH", "ENETUNREACH", "ETIMEDOUT", "EADDRNOTAVAIL"]);
/** Errors that take seconds to show: the address does not answer at all. */
const SILENT_CODES = new Set(["ETIMEDOUT", "EHOSTUNREACH"]);
/** How long the hooks of tool calls leave an address alone that did not answer. */
const UNREACHABLE_TTL_MS = 60_000;
/** How long a connection to such an address may take when it is tried again. */
const RETRY_CONNECT_MS = 1000;
const TOOL_EVENTS = new Set(["PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PostToolBatch"]);
/** Events whose forwarded input carries the conversation's title. */
const TITLE_EVENTS = new Set(["SessionStart", "UserPromptSubmit", "Stop"]);

function isPlainObject(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

async function readStdin(): Promise<string> {
    const chunks: Buffer[] = [];
    for await (const chunk of process.stdin) chunks.push(chunk as Buffer);
    return Buffer.concat(chunks).toString("utf8");
}

function argValue(argv: string[], name: string): string | undefined {
    const i = argv.indexOf(name);
    return i !== -1 ? argv[i + 1] : undefined;
}

/** One line on stderr about a failure, which never fails the client's own work. */
function note(source: string, error: unknown): void {
    const message = error instanceof Error ? error.message : String(error);
    process.stderr.write(`[n2n-nexus] ${source}: ${message.replace(/\s+/g, " ").slice(0, 300)}\n`);
}

/** The client named by `<client> [--endpoint <url>]` and the configured endpoint; throws on an unknown client. */
function clientAndEndpoint(argv: string[]): { client: HookClient; configured: string } {
    const client = argv[0];
    if (!isHookClient(client)) throw new Error(`unknown client "${client ?? ""}" (expected claude, codex, pi or antigravity)`);
    return { client, configured: configuredEndpoint(argValue(argv, "--endpoint")) };
}

/**
 * An Antigravity hook's input (camelCase, `n2n-nexus hook antigravity <Event>`) as the
 * fields the host reads, or undefined for an event the host has nothing to do with.
 * The event is the registered argument, else the input's `hookEventName`.
 * PreInvocation starts each model call: the first of a turn (`invocationNum` 0) is
 * its prompt, later ones are mid-turn like a tool result. A Stop that continues a
 * Stop's continuation has `executionNum` above 0.
 */
export function antigravityInput(argv: string[], stdin: Record<string, unknown>): Record<string, unknown> | undefined {
    const event = argv[1] && !argv[1].startsWith("--") ? argv[1] : stdin.hookEventName;
    // A sub-agent is a sub-conversation whose rootConversationId names another conversation, its root:
    // it is not a session of its own, and its events are not the conversation's, so none is forwarded.
    if (typeof stdin.rootConversationId === "string" && stdin.rootConversationId && stdin.rootConversationId !== stdin.conversationId) return undefined;
    const input: Record<string, unknown> = {};
    if (typeof stdin.conversationId === "string") input.session_id = stdin.conversationId;
    const workspace = Array.isArray(stdin.workspacePaths) ? stdin.workspacePaths.find((p): p is string => typeof p === "string" && p !== "") : undefined;
    const cwd = workspace ?? (typeof stdin.cwd === "string" && stdin.cwd ? stdin.cwd : undefined);
    if (cwd !== undefined) input.cwd = cwd;
    switch (event) {
        case "SessionStart": {
            input.hook_event_name = "SessionStart";
            const title = cleanTitle(stdin.lastUserInput);
            if (title !== undefined) input.title = title;
            return input;
        }
        case "PreInvocation":
            input.hook_event_name = typeof stdin.invocationNum === "number" && stdin.invocationNum > 0 ? "PostToolUse" : "UserPromptSubmit";
            return input;
        case "Stop":
            input.hook_event_name = "Stop";
            input.stop_hook_active = typeof stdin.executionNum === "number" && stdin.executionNum > 0;
            return input;
    }
    return undefined;
}

// Claude omits tool_use_id on permission requests. Sort object keys at every
// level so a change in field order does not change the local fingerprint.
function canonicalInput(value: unknown): string {
    if (Array.isArray(value)) return "[" + value.map(canonicalInput).join(",") + "]";
    if (isPlainObject(value)) {
        return "{" + Object.keys(value).sort().map(key => JSON.stringify(key) + ":" + canonicalInput(value[key])).join(",") + "}";
    }
    return JSON.stringify(value);
}

/** Forward the event and add what this client answers itself: the file a Claude conversation watches, also when no host answers. */
async function forward(argv: string[]): Promise<string> {
    const { client, configured } = clientAndEndpoint(argv);
    const stdin: unknown = JSON.parse(await readStdin());
    if (!isPlainObject(stdin)) throw new Error("hook input is not a JSON object");
    const event = stdin.hook_event_name;
    if (client !== "claude" || (event !== "SessionStart" && event !== "CwdChanged")) {
        if (client === "claude" && event === "SessionEnd") removeWakeFile(stdin.session_id);
        return forwardEvent(argv, client, configured, stdin);
    }
    let text = "";
    // The host has nothing to do with a directory change; the next event carries the new directory.
    if (event === "SessionStart") {
        try {
            text = await forwardEvent(argv, client, configured, stdin);
        } catch (error) {
            note("hook", error);
        }
    }
    const paths = watchPaths(stdin.session_id);
    if (!paths) return text;
    const output = text ? JSON.parse(text) as Record<string, unknown> : {};
    const specific = isPlainObject(output.hookSpecificOutput) ? output.hookSpecificOutput : {};
    return JSON.stringify({ ...output, hookSpecificOutput: { hookEventName: event, ...specific, watchPaths: paths } }) + "\n";
}

/** Returns the text to print on stdout ("" for nothing); throws on any failure. */
async function forwardEvent(argv: string[], client: HookClient, configured: string, stdin: Record<string, unknown>): Promise<string> {
    // Antigravity reads `{}` as "nothing to add".
    const nothing = client === "antigravity" ? "{}\n" : "";
    if (client === "codex" && stdin.hook_event_name === "SessionEnd" && typeof stdin.session_id === "string" && !argv.includes("--ended")) {
        const { codexDaemonFile } = await import("./codex-daemon.js");
        const pid = hookClientPid();
        if (pid !== undefined && codexDaemonFile(pid)) {
            // Perhaps the daemon only restarts: a detached copy sees whether the conversation comes back.
            await startDetached(process.execPath, [entryScript(), "hook", client, "--ended", stdin.session_id, "--endpoint", configured], () => pid);
            return nothing;
        }
    }
    let input: Record<string, unknown> = {};
    if (client === "antigravity") {
        const mapped = antigravityInput(argv, stdin);
        if (!mapped) return nothing;
        input = mapped;
        if (input.hook_event_name === "Stop") {
            const answer = await lastAnswer(stdin.transcriptPath);
            if (answer !== undefined) input.last_assistant_message = answer;
        }
    } else {
        for (const field of HOOK_INPUT_FIELDS) {
            if (Object.prototype.hasOwnProperty.call(stdin, field)) input[field] = stdin[field];
        }
        // Codex names the turn of an event where Claude Code names the prompt.
        if (client === "codex" && typeof stdin.turn_id === "string") input.prompt_id = stdin.turn_id;
        if (client === "claude" && (input.hook_event_name === "PreToolUse" || input.hook_event_name === "PermissionRequest")
            && isPlainObject(stdin.tool_input)) {
            try {
                input.tool_input_digest = createHash("sha256").update(canonicalInput(stdin.tool_input)).digest("hex");
            } catch { /* Deeply nested input must not prevent delivery of the event itself. */ }
        }
        const approval = client === "claude" ? claudeApproval(stdin) : client === "codex" ? codexApproval(stdin) : undefined;
        if (approval) input.approval = approval;
        // The hook names its request itself, so that it can go on after the connection broke.
        if (approval && client === "claude") input.approval_id = randomUUID();
        if (client === "codex" && input.hook_event_name === "UserPromptSubmit") {
            const answered = codexAnswered(stdin.prompt);
            if (answered.length > 0) input.answered_questions = answered;
        }
        // The title is read only where the host updates it, not on the frequent tool events.
        if (typeof stdin.hook_event_name === "string" && TITLE_EVENTS.has(stdin.hook_event_name)) {
            const title = await readTitle(client, stdin);
            if (title !== undefined) input.title = title;
        }
    }
    const event = input.hook_event_name;
    if (event === "SessionStart") {
        try {
            const { shouldCheckClient } = await import("./startup-update.js");
            if (shouldCheckClient()) await startDetached(process.execPath, [entryScript(), "auto-update", "startup"]);
        } catch { /* A failed update launch must not prevent forwarding the event. */ }
    }
    // Every event says where the conversation runs; the host refuses one without it.
    input.machine = machineInfo();
    // A pi process names itself (--client-pid, its extension passes it): tool calls from it find the session.
    if (client === "pi") {
        const pid = parsePid(argValue(argv, "--client-pid"));
        if (pid !== undefined) input.client_pid = pid;
    }
    // These must finish within Codex's 3 s hook limit (discovery included): a short budget and a single attempt.
    const single = event === "SessionEnd" || (client === "codex" && event === "Interrupt");
    const offer = (event === "SessionStart" || event === "UserPromptSubmit") && !input.agent_id && input.session_id;
    if (offer) input.monitor_id = randomUUID();
    // The host holds the request until the user has answered.
    const asks = event === "PermissionRequest" && input.approval !== undefined;
    const timeoutMs = single ? SESSION_END_REQUEST_TIMEOUT_MS : asks ? WAIT_REQUEST_TIMEOUT_MS : HOOK_REQUEST_TIMEOUT_MS;

    /** Send to `endpoint`; nothing listening there is reported with what to do about it. */
    const send = async (endpoint: string): Promise<HookResponse> => {
        // A computer that is off or in another network answers nothing, and each of the hooks around a tool
        // call would wait for it. What begins or ends a turn is still tried, so the host is used once it is back,
        // and so is what comes before a call of our own tools: the host knows the calling session by it.
        const silentMs = unreachableFor(endpoint);
        const ownCall = event === "PreToolUse" && typeof input.tool_name === "string" && input.tool_name.startsWith(`mcp__${MCP_SERVER_NAME}__`);
        if (silentMs !== undefined && silentMs < UNREACHABLE_TTL_MS && typeof event === "string" && TOOL_EVENTS.has(event) && !ownCall) {
            throw new Error(`${endpoint} did not answer ${Math.round(silentMs / 1000)} s ago; ${event} was not sent.`);
        }
        try {
            return await new NexusClient({ endpoint }).hook({ client, input }, timeoutMs, silentMs !== undefined ? RETRY_CONNECT_MS : asks ? HOOK_REQUEST_TIMEOUT_MS : undefined);
        } catch (error) {
            if (asks && error instanceof NexusTransportError && !error.beforeConnect && WAIT_RETRY_CODES.has(error.code ?? "")) return { output: { timeout: true } };
            if (error instanceof NexusTransportError && SILENT_CODES.has(error.code ?? "")) markUnreachable(endpoint);
            if (!(error instanceof NexusTransportError && error.code === "ECONNREFUSED")) throw error;
            throw new NexusTransportError(`No n2n-nexus-host at ${endpoint}. ${noDaemonHint(endpoint)}`, error.code);
        }
    };

    let target = await resolveEndpoint(configured);
    let response: HookResponse;
    try {
        try {
            response = await send(target);
        } catch (error) {
            // The cached daemon is gone: look again, and fall back to the local endpoint if none answers.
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
        if (client === "claude" && event === "PreToolUse" && typeof input.tool_name === "string" && input.tool_name.startsWith(`mcp__${MCP_SERVER_NAME}__`)) {
            saveClaudeToolUse(input);
        }
        throw error;
    }

    if (!isPlainObject(response) || !("output" in response)) throw new Error("invalid response from n2n-nexus-host");
    // A conversation `n2n-nexus launch` started (its worktree is the cwd): tell launch the session id, now that the host knows the session.
    if (event === "SessionStart") {
        try {
            const { writeLaunchReceipt } = await import("./launch-files.js");
            writeLaunchReceipt(client, input);
        } catch { /* ignored like any hook failure: the event has been forwarded */ }
    }
    if (asks) return claudeDecision(await approvalAnswer(configured, target, input, response.output), stdin);
    const { output } = response;
    if (output?.nexusMonitor === true && typeof input.monitor_id === "string" && typeof input.session_id === "string") {
        delete output.nexusMonitor;
        try {
            const { hookOwner, processStamps } = await import("./process-stamp.js");
            const { registerWatch } = await import("./session-monitor.js");
            const pid = client === "pi" ? parsePid(argValue(argv, "--client-pid"))
                : client === "claude" ? parsePid(process.env.CLAUDE_PID) : undefined;
            const owner = pid ? { pid, stamp: (await processStamps([pid])).get(pid) }
                : client === "pi" ? undefined : await hookOwner();
            if (owner) {
                const { codexDaemonFile } = await import("./codex-daemon.js");
                const daemon = client === "codex" ? codexDaemonFile(owner.pid) : undefined;
                const watch = { client, session: input.session_id, token: input.monitor_id, ...owner, ...(daemon ? { daemon } : {}) };
                if (!await registerWatch(target, watch)) {
                    const args = [entryScript(), "hook", client, "--monitor", watch.token, "--session", watch.session,
                        "--endpoint", target, "--client-pid", String(owner.pid)];
                    if (owner.stamp) args.push("--stamp", owner.stamp);
                    if (daemon) args.push("--daemon", daemon);
                    await startDetached(process.execPath, args);
                }
            }
        } catch { /* Without a first pulse the host retains its ordinary expiry policy. */ }
        if (!Object.keys(output).length) return nothing;
    }
    if (output === null) return nothing;
    if (!isPlainObject(output)) throw new Error("invalid output from n2n-nexus-host");
    return JSON.stringify(output) + "\n";
}

/** The background wait ends before the client's hook timeout would kill it during a request. */
const WAIT_DEADLINE_MS = (WAIT_HOOK_TIMEOUT_SEC - 10) * 1000;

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
type Wake = { text: string; dispatchId: string; endpoint: string };

/** The longest pause before a wait asks a host again that it could not reach: an idle conversation is back online that soon. */
const RECONNECT_MAX_DELAY_MS = 30_000;
const WAIT_RETRY_CODES = new Set([...UNREACHABLE_CODES, "ECONNRESET", "EPIPE", "ENOTFOUND", "EAI_AGAIN", REQUEST_TIMEOUT_CODE]);

/** waitForWake's answer when the host says the session has ended (SessionEnd or go_offline). */
export const OFFLINE = "offline";
/** How long the Antigravity waiter waits before it asks again about a conversation that has ended. */
export const OFFLINE_RECHECK_MS = 60_000;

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
        if (isPlainObject(output) && output.retry === true) {
            if (Date.now() + delay >= deadline) return null;
            await pause();
            continue;
        }
        delay = WAKE_RETRY_FIRST_DELAY_MS;
        if (isPlainObject(output) && typeof output.wake === "string" && typeof output.dispatchId === "string") return { text: output.wake, dispatchId: output.dispatchId, endpoint };
        if (isPlainObject(output) && output.offline === true) return OFFLINE;
        if (!(isPlainObject(output) && output.timeout === true)) return null;
        const { session_start: _, ...rest } = about;
        about = rest;
    }
    return null;
}

/**
 * The delay before the Codex wait tries again after the failed `codex queue`
 * it waited `delay` before (the first failure waits WAKE_RETRY_FIRST_DELAY_MS),
 * doubled each time, or null once it would reach WAKE_RETRY_MAX_DELAY_MS
 * (about 8.5 minutes of failures): Codex does not have the conversation loaded
 * (its terminal was closed, the app restarted), so the wait ends, and the
 * messages, undone by the failure report, wait for the user's next prompt there.
 */
export function nextQueueRetry(delay: number): number | null {
    const next = delay * 2;
    return next >= WAKE_RETRY_MAX_DELAY_MS ? null : next;
}

/**
 * `--wait`, started by a Stop hook when a turn ends. Claude runs it as an
 * asyncRewake hook: exit code 2 with the notification on stderr wakes the
 * conversation. Its SessionStart hook runs it too: a conversation that was
 * opened, resumed or cleared has no Stop until its first prompt. Codex has no such hook, so its Stop hook, and its Interrupt hook for a turn that the user stopped, starts a detached copy
 * (`--session <id>`) and returns at once; the copy hands the notification (one
 * line; the started turn's UserPromptSubmit hook brings the texts) to
 * `codex queue` (NEXUS_CODEX_COMMAND, default `codex`), which starts a turn,
 * and reports to the host whether it did (WAKE_RESULT_EVENT): after a failed
 * queue the host undoes the wake and the copy waits again after a delay that
 * doubles on each failure, so the same messages wake the session on a later
 * try without retrying a broken `codex` in a loop; once the delay reaches its
 * maximum the copy ends, and the messages wait for the user's next prompt.
 *
 * Claude's UserPromptSubmit hook starts a detached copy too (`--turn-wait`), the
 * standby wait for a turn that an interrupt or an API error ends without a Stop.
 * It hands its wake over through the session's wake file (claude-wake.ts) and
 * reports and retries like the Codex copy.
 *
 * The wait ends when the client it would wake is gone (Claude Code's
 * CLAUDE_PID, or the Codex process the Stop hook passes as `--client-pid`),
 * checked before each request, so a client that was killed is not kept
 * listening. A Codex daemon that restarted is not gone: the wait goes on with
 * its successor (codex-daemon.ts). A wake that arrives after it is gone is reported as not delivered.
 * A request is never cut short for it: the host may already have handed over a
 * wake on it, which only a report can undo.
 */
async function runWait(argv: string[]): Promise<number> {
    const { client, configured } = clientAndEndpoint(argv);
    if (client === "antigravity") return runAntigravityWait(configured);
    // claude -p (unattended) waits for this hook before it exits, and nobody would see a woken turn.
    if (client === "claude" && process.env.CLAUDE_CODE_SESSION_ATTENDED === "0") return 0;
    let turnWait = argv.includes("--turn-wait");
    let promptId = argValue(argv, "--prompt-id");
    const about: Record<string, unknown> = {};
    let sessionId = argValue(argv, "--session");
    if (!sessionId) {
        const stdin: unknown = JSON.parse(await readStdin());
        if (!isPlainObject(stdin) || typeof stdin.session_id !== "string" || !stdin.session_id) return 0;
        sessionId = stdin.session_id;
        if (typeof stdin.prompt_id === "string") promptId = stdin.prompt_id;
        turnWait = client === "claude" && stdin.hook_event_name === "UserPromptSubmit";
        if (client === "claude" && stdin.hook_event_name === "SessionStart") {
            // A compaction goes on in the conversation: whatever waits for it still does.
            if (stdin.source === "compact") return 0;
            about.session_start = true;
        }
        if (client === "claude" && typeof stdin.stop_hook_active === "boolean") about.stop_hook_active = stdin.stop_hook_active;
        if (client === "codex" || turnWait) {
            const args = [entryScript(), "hook", client, "--wait", "--session", sessionId, ...(turnWait ? ["--turn-wait"] : []), ...(promptId ? ["--prompt-id", promptId] : []), ...(argValue(argv, "--endpoint") ? ["--endpoint", configured] : [])];
            // A Claude copy reads CLAUDE_PID from the environment it inherits.
            await startDetached(process.execPath, args, client === "codex" ? hookClientPid : undefined);
            return 0;
        }
    }
    if (promptId) about.prompt_id = promptId;
    if (turnWait) about.turn_wait = true;
    let clientPid = parsePid(client === "claude" ? process.env.CLAUDE_PID : argValue(argv, "--client-pid"));
    const { awaitCodexSuccessor, codexDaemonFile } = await import("./codex-daemon.js");
    const daemon = client === "codex" && clientPid !== undefined ? codexDaemonFile(clientPid) : undefined;
    const clientGone = async () => {
        if (clientPid === undefined || processAlive(clientPid)) return false;
        const successor = daemon && await awaitCodexSuccessor(daemon, clientPid);
        if (!successor) return true;
        clientPid = successor;
        return false;
    };
    // Load what a wake needs before waiting: the wait lasts up to a day, and an
    // upgrade or a cleared npx cache may remove the package's files meanwhile.
    const { spawnClientSync } = client === "codex" ? await import("./client-command.js") : { spawnClientSync: undefined };
    const report = (wake: Wake, ok: boolean) => new NexusClient({ endpoint: wake.endpoint })
        .hook({ client, input: { hook_event_name: WAKE_RESULT_EVENT, session_id: sessionId, dispatch_id: wake.dispatchId, ok } }, HOOK_REQUEST_TIMEOUT_MS)
        .then(() => true, () => false);
    const deadline = Date.now() + WAIT_DEADLINE_MS;
    for (let delay: number | null = WAKE_RETRY_FIRST_DELAY_MS; ; delay = nextQueueRetry(delay)) {
        const wake = await waitForWake(client, sessionId, configured, deadline - Date.now(), clientGone, about);
        if (wake === null || wake === OFFLINE) return 0;
        if (await clientGone()) {
            await report(wake, false);
            return 0;
        }
        if (!spawnClientSync && !turnWait) {
            await new Promise<void>((resolve) => process.stderr.write(wake.text + "\n", () => resolve()));
            return 2;
        }
        let ok: boolean;
        if (spawnClientSync) {
            // Never through cmd.exe: the text comes from another session and spans several lines.
            const queued = spawnClientSync(process.env.NEXUS_CODEX_COMMAND || "codex", ["queue", "--thread", sessionId, "--message", wake.text], { stdio: "ignore", windowsHide: true });
            ok = !queued.error && queued.status === 0;
        } else {
            ok = await deliverWake(sessionId, wake.text);
        }
        const reported = await report(wake, ok);
        // Unknown result (no report): the host keeps the wake, and waiting again would deliver nothing.
        if (ok || !reported || delay === null || Date.now() + delay >= deadline) return 0;
        await new Promise((resolve) => setTimeout(resolve, delay));
    }
}

/** What the Antigravity waiter needs, which Antigravity gives the commands its model runs (not its hooks). */
export const ANTIGRAVITY_WAIT_ENV = ["ANTIGRAVITY_CONVERSATION_ID", "ANTIGRAVITY_AGENTAPI_EXE", "ANTIGRAVITY_LS_ADDRESS", "ANTIGRAVITY_CSRF_TOKEN"] as const;

/**
 * The program that runs `agentapi` for ANTIGRAVITY_AGENTAPI_EXE: the file itself, or for a
 * `.bat` / `.cmd` wrapper the executable its `"<exe>" agentapi %*` line names (never through
 * cmd.exe); null when a wrapper names none.
 */
export function agentapiProgram(file: string): string | null {
    const ext = path.extname(file).toLowerCase();
    if (ext !== ".bat" && ext !== ".cmd") return file;
    const exe = /"([^"]+)"\s+agentapi\s+%\*/i.exec(fs.readFileSync(file, "utf8"))?.[1];
    if (!exe) return null;
    const relative = /^%~?dp0%?\\?/i;
    return relative.test(exe) ? path.join(path.dirname(file), exe.replace(relative, "")) : exe;
}

/**
 * `n2n-nexus hook antigravity --wait`, which the model of an Antigravity conversation starts
 * as a background command (the n2n-nexus rule says how) and never stops: Antigravity starts a
 * turn when it ends. When the host answers that the conversation has ended (SessionEnd, go_offline)
 * it does not exit (that would start a turn) but asks again after OFFLINE_RECHECK_MS. It asks the host for a wake for the conversation again and again; a null
 * answer (the session is not known to this host yet) and a host that cannot be reached or
 * refuses are retried after a delay that doubles from WAKE_RETRY_FIRST_DELAY_MS up to
 * WAKE_RETRY_MAX_DELAY_MS. A wake is handed to `agentapi send-message <conversation> <text>`,
 * which starts a turn, and reported (WAKE_RESULT_EVENT) to the host that sent it; after a failed
 * send the same delay comes first. An accepted send is never repeated: it says Antigravity took
 * the message, not that the model answered. The credentials in the environment go to agentapi
 * only, never to the host, and are never printed. Missing variables: exit 1.
 */
async function runAntigravityWait(configured: string): Promise<number> {
    const missing = ANTIGRAVITY_WAIT_ENV.filter((name) => !process.env[name]);
    if (missing.length > 0) {
        process.stderr.write(`[n2n-nexus] hook --wait: ${missing.join(", ")} not set. Start this command as a background command of the Antigravity conversation, as the n2n-nexus rule says.\n`);
        return 1;
    }
    const conversationId = process.env.ANTIGRAVITY_CONVERSATION_ID!;
    const agentapi = agentapiProgram(process.env.ANTIGRAVITY_AGENTAPI_EXE!);
    if (!agentapi) {
        process.stderr.write("[n2n-nexus] hook --wait: ANTIGRAVITY_AGENTAPI_EXE names a wrapper without an agentapi command line.\n");
        return 1;
    }
    const note = (message: string) => process.stderr.write(`[n2n-nexus] hook --wait: ${message.replace(/\s+/g, " ").slice(0, 300)}\n`);
    let delay = WAKE_RETRY_FIRST_DELAY_MS;
    let sendFailed = false;
    const pause = async () => {
        await new Promise((resolve) => setTimeout(resolve, delay));
        delay = Math.min(delay * 2, WAKE_RETRY_MAX_DELAY_MS);
    };
    for (;;) {
        let wake: Wake | typeof OFFLINE | null;
        try {
            wake = await waitForWake("antigravity", conversationId, configured, Infinity);
        } catch (error) {
            note(error instanceof Error ? error.message : String(error));
            wake = null;
        }
        // The conversation ended (SessionEnd, go_offline, or end of a launched worker). The waiter keeps
        // running and asks again later: Antigravity starts a new turn when a background command ends, which
        // would bring the conversation straight back online. Once it is back, the waiter waits as usual.
        if (wake === OFFLINE) {
            await new Promise((resolve) => setTimeout(resolve, OFFLINE_RECHECK_MS));
            continue;
        }
        if (wake === null) {
            await pause();
            continue;
        }
        if (!sendFailed) delay = WAKE_RETRY_FIRST_DELAY_MS;
        // Never through a shell: the text comes from another session and spans several lines.
        const sent = spawnSync(agentapi, ["agentapi", "send-message", conversationId, wake.text], { stdio: "ignore", windowsHide: true });
        const ok = !sent.error && sent.status === 0;
        await new NexusClient({ endpoint: wake.endpoint })
            .hook({ client: "antigravity", input: { hook_event_name: WAKE_RESULT_EVENT, session_id: conversationId, dispatch_id: wake.dispatchId, ok } }, HOOK_REQUEST_TIMEOUT_MS)
            .catch(() => undefined);
        if (ok) {
            sendFailed = false;
            delay = WAKE_RETRY_FIRST_DELAY_MS;
        } else {
            sendFailed = true;
            note(`agentapi send-message failed (${sent.error ? (sent.error as NodeJS.ErrnoException).code ?? sent.error.message : `exit code ${sent.status}`}); waiting again`);
            await pause();
        }
    }
}

/**
 * Start a program that outlives this hook, with no stdio. On Windows it is
 * started by PowerShell's Start-Process (ShellExecute), which passes no handles
 * on: a process Node spawns inherits every inheritable handle of this one, and
 * when Codex runs the hook through PowerShell (`commandWindows`) those include
 * the pipes Codex reads the hook's output from. Codex then waits for the pipes
 * until the hook's timeout and ends the wait copy with the hook. The copy gets
 * the client process as `--client-pid`: from `clientPid` on Linux and macOS,
 * found by the launching PowerShell itself on Windows.
 */
async function startDetached(file: string, args: string[], clientPid?: () => number | undefined): Promise<void> {
    if (process.platform !== "win32") {
        const pid = clientPid?.();
        const child = spawn(file, [...args, ...(pid !== undefined ? ["--client-pid", String(pid)] : [])], { detached: true, stdio: "ignore", windowsHide: true });
        await new Promise<void>((resolve, reject) => { child.once("spawn", resolve); child.once("error", reject); });
        child.unref();
        return;
    }
    const literal = (s: string) => `'${s.replace(/['‘’‚‛]/g, "$&$&")}'`;
    // Start-Process joins -ArgumentList with spaces, so each argument is quoted for the command line itself.
    const quoted = (s: string) => `"${s.replace(/(\\*)"/g, '$1$1\\"').replace(/(\\+)$/, "$1$1")}"`;
    // The client process (--client-pid) is found here, in the PowerShell that starts the copy anyway, not
    // in one of its own: the nearest ancestor of this hook that is not a shell (Codex runs commandWindows
    // through PowerShell). Not found: the copy runs without it.
    const shells = SHELL_NAMES.map(literal).join(",");
    const command = `$a = @(${args.map((a) => literal(quoted(a))).join(",")}); `
        + (clientPid ? `try { $c = ${process.ppid}; for ($i = 0; $i -lt 4; $i++) { $p = Get-CimInstance Win32_Process -Filter ('ProcessId=' + $c); if (-not $p) { break }; `
        + `if (@(${shells}) -notcontains ($p.Name -replace '[.]exe$', '').ToLower()) { $a += ${literal(quoted("--client-pid"))}, ('"' + $c + '"'); break }; $c = $p.ParentProcessId } } catch { }; ` : "")
        + `Start-Process -WindowStyle Hidden -FilePath ${literal(file)} -ArgumentList $a`;
    const powershell = path.join(process.env.SystemRoot || "C:\\Windows", "System32", "WindowsPowerShell", "v1.0", "powershell.exe");
    await new Promise<void>((resolve, reject) => {
        const launcher = spawn(powershell, ["-NoProfile", "-NonInteractive", "-Command", command], { stdio: "ignore", windowsHide: true });
        launcher.on("error", reject);
        launcher.on("exit", (code) => (code === 0 ? resolve() : reject(new Error(`Start-Process exited with ${code}`))));
    });
}

/** `hook claude --wake`, the FileChanged hook: exit code 2 with the text of the wake that waits for the session, if any. */
async function runWake(): Promise<number> {
    const stdin: unknown = JSON.parse(await readStdin());
    const text = isPlainObject(stdin) ? takeWake(stdin.session_id) : undefined;
    if (text === undefined) return 0;
    await new Promise<void>((resolve) => process.stderr.write(text + "\n", () => resolve()));
    return 2;
}

/** `hook codex --ended <session>`: report the SessionEnd of a conversation that its daemon has not loaded again. */
async function runEnded(argv: string[], session: string): Promise<void> {
    const { client, configured } = clientAndEndpoint(argv);
    const { codexReloaded } = await import("./codex-daemon.js");
    const pid = parsePid(argValue(argv, "--client-pid"));
    if (pid === undefined || !await codexReloaded(session, pid)) await forwardEvent(argv, client, configured, { hook_event_name: "SessionEnd", session_id: session });
}

/** Run the hook command; resolves to exit code 0, or 2 when a background wait or its wake file wakes a Claude conversation. */
export async function runHook(argv: string[]): Promise<number> {
    process.stdout.on("error", () => { /* the client stopped reading: nothing left to do */ });
    process.stderr.on("error", () => { /* the client closed stderr: never crash on EPIPE */ });
    const monitor = argValue(argv, "--monitor");
    if (monitor) {
        const pid = parsePid(argValue(argv, "--client-pid"));
        const session = argValue(argv, "--session");
        if (!pid || !session) return 0;
        const { client, configured } = clientAndEndpoint(argv);
        const { monitorSession } = await import("./session-monitor.js");
        await monitorSession(configured, { client, session, token: monitor, pid, stamp: argValue(argv, "--stamp"), daemon: argValue(argv, "--daemon") });
        return 0;
    }
    const ended = argValue(argv, "--ended");
    if (ended) {
        try {
            await runEnded(argv, ended);
        } catch (error) {
            note("hook --ended", error);
        }
        return 0;
    }
    if (argv.includes("--wait")) {
        try {
            return await runWait(argv);
        } catch (error) {
            note("hook --wait", error);
            return 0;
        }
    }
    if (argv.includes("--wake")) {
        try {
            return await runWake();
        } catch (error) {
            note("hook --wake", error);
            return 0;
        }
    }
    let text = "";
    try {
        text = await forward(argv);
    } catch (error) {
        note("hook", error);
    }
    if (text) {
        await new Promise<void>((resolve) => process.stdout.write(text, () => resolve()));
    }
    return 0;
}

import { spawn, type ChildProcess, type ChildProcessByStdio, type ChildProcessWithoutNullStreams } from "node:child_process";
import { randomUUID } from "node:crypto";
import type { Readable } from "node:stream";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

// The installer supplies these bindings in the installed extension.
declare const NODE: string;
declare const ENTRY: string;
declare const ENDPOINT: string | null;
const CUSTOM_TYPE = "n2n-nexus";
/** Longest a hook may hold a pi step. */
const HOOK_TIMEOUT_MS = 15000;
/** The session end must finish before pi exits. */
const SESSION_END_TIMEOUT_MS = 1500;
/** How long the session end waits for a Stop still under way, which must reach the host first. */
const STOP_GRACE_MS = 1000;

type Result = { code: number | null; stdout: string; stderr: string };

function run(args: string[], input: Record<string, unknown> | undefined, timeoutMs?: number, started?: (child: ChildProcess) => void): Promise<Result> {
    return new Promise((resolve) => {
        let child: ChildProcessWithoutNullStreams;
        try {
            child = spawn(NODE, [ENTRY, ...args], { stdio: ["pipe", "pipe", "pipe"], windowsHide: true });
        } catch {
            resolve({ code: null, stdout: "", stderr: "" });
            return;
        }
        started?.(child);
        let stdout = "";
        let stderr = "";
        const timer = timeoutMs === undefined ? undefined : setTimeout(() => child.kill(), timeoutMs);
        child.stdout.on("data", (chunk) => (stdout += chunk));
        child.stderr.on("data", (chunk) => (stderr += chunk));
        child.on("error", () => resolve({ code: null, stdout, stderr }));
        child.on("exit", (code) => {
            if (timer) clearTimeout(timer);
            resolve({ code, stdout, stderr });
        });
        child.stdin.on("error", () => { /* the hook exited before reading its input */ });
        if (input !== undefined) child.stdin.end(JSON.stringify(input));
        else child.stdin.end();
    });
}

/** The hook command: this client, the pi process, and the endpoint install was given. */
function hookArgs(...extra: string[]): string[] {
    return ["hook", "pi", "--client-pid", String(process.pid), ...(ENDPOINT ? ["--endpoint", ENDPOINT] : []), ...extra];
}

/** The text a hook adds to the conversation (its hookSpecificOutput.additionalContext), or "". */
function contextOf(result: Result): string {
    try {
        const out = JSON.parse(result.stdout.trim() || "null");
        const text = out?.hookSpecificOutput?.additionalContext;
        return typeof text === "string" ? text : "";
    } catch {
        return "";
    }
}

export default function (pi: ExtensionAPI) {
    let sessionId = "";
    let cwd = "";
    let alive = true;
    let wait: ChildProcess | undefined;
    /** A later turn ended while the previous wait was still finishing or retrying. */
    let restartWait = false;
    /** The Stop hook under way, if any: the session end waits for it, or ends it. */
    let stopping: { child?: ChildProcess; done: Promise<unknown> } | undefined;
    /**
     * The run under way was continued by the Stop hook: it is the same turn, so its start is no
     * prompt of the user's (that would reset the automatic-turn count), and its Stop says so
     * (stop_hook_active), as Claude Code's does.
     */
    let continued = false;
    let epoch = 0;
    let promptId = "";
    /** What the assistant said last in the run under way; pi can end the agent more than once before the run settles. */
    let answer = "";

    const event = (name: string, extra: Record<string, unknown> = {}) => ({ hook_event_name: name, session_id: sessionId, cwd, ...extra });

    function stopPendingStop(): void {
        const pending = stopping;
        stopping = undefined;
        pending?.child?.kill();
    }

    /** Start the background wait for this session, whenever pi goes to its prompt; a wake it prints is sent to pi as the next user message. */
    function startWait(): void {
        if (wait) {
            restartWait = true;
            return;
        }
        restartWait = false;
        let child: ChildProcessByStdio<null, null, Readable>;
        try {
            child = spawn(NODE, [ENTRY, ...hookArgs("--wait", "--session", sessionId, "--prompt-id", promptId)], { stdio: ["ignore", "ignore", "pipe"], windowsHide: true });
        } catch {
            return;
        }
        let stderr = "";
        child.stderr.on("data", (chunk) => (stderr += chunk));
        child.on("error", () => { if (wait === child) wait = undefined; });
        child.on("close", (code) => {
            if (wait !== child) return;
            wait = undefined;
            // Exit code 2: the wait handed over a wake (its text is on stderr); anything else is nothing to deliver.
            if (code === 2 && stderr.trim()) pi.sendUserMessage(stderr.replace(/\s+$/, ""), { deliverAs: "followUp" });
            if (restartWait) startWait();
        });
        wait = child;
    }

    function stopWait(): void {
        restartWait = false;
        const child = wait;
        wait = undefined;
        child?.kill();
    }

    /** After a run ends: the Stop hook continues the run when messages wait for this session; otherwise the wait starts. */
    async function settle(): Promise<void> {
        const myEpoch = ++epoch;
        const targetSession = sessionId;
        const current: { child?: ChildProcess; done: Promise<unknown> } = { done: Promise.resolve() };
        const done = run(hookArgs(), event("Stop", { stop_hook_active: continued, last_assistant_message: answer }), HOOK_TIMEOUT_MS, (child) => (current.child = child));
        continued = false;
        current.done = done;
        stopping = current;
        const result = await done;
        if (stopping === current) stopping = undefined;
        if (!alive || epoch !== myEpoch || sessionId !== targetSession) return;
        let reason = "";
        try {
            const out = JSON.parse(result.stdout.trim() || "null");
            if (out?.decision === "block" && typeof out.reason === "string") reason = out.reason;
        } catch {
            // no output: nothing waits for this session
        }
        if (reason) {
            continued = true;
            pi.sendUserMessage(reason, { deliverAs: "followUp" });
        } else {
            startWait();
        }
    }

    pi.on("session_start", async (startEvent, ctx) => {
        epoch++;
        stopWait();
        stopPendingStop();
        promptId = "";
        sessionId = ctx.sessionManager.getSessionId() ?? "";
        cwd = ctx.cwd;
        alive = true;
        continued = false;
        if (!sessionId) return;
        const myEpoch = epoch;
        const result = await run(hookArgs(), event("SessionStart", { source: startEvent.reason }), HOOK_TIMEOUT_MS);
        const text = contextOf(result);
        if (text) pi.sendMessage({ customType: CUSTOM_TYPE, content: text, display: false }, { deliverAs: "nextTurn" });
        // pi is at its prompt, at the start and after /reload: a message can wake it from here on.
        if (alive && epoch === myEpoch) startWait();
    });

    pi.on("before_agent_start", async (startEvent) => {
        if (!sessionId || startEvent.messageType !== "user") return;
        answer = "";
        // The host ends a pending wait on this hook. A wake already in its pipe must
        // finish delivery, even if this run ends before the pipe closes.
        restartWait = false;
        if (continued) return;
        epoch++;
        stopPendingStop();
        promptId = randomUUID();
        const result = await run(hookArgs(), event("UserPromptSubmit", { prompt_id: promptId, prompt: startEvent.prompt }), HOOK_TIMEOUT_MS);
        const text = contextOf(result);
        if (text) return { message: { customType: CUSTOM_TYPE, content: text, display: false } };
    });

    pi.on("tool_result", async (toolEvent) => {
        // A call another tool made (codemode running an MCP tool, pi's default for them) is skipped: its result
        // reaches the model only as far as the script returns it, so the announcement goes with the result of
        // the call the model made, which follows.
        if (!sessionId || toolEvent.isError || toolEvent.parentToolCallId) return;
        const result = await run(hookArgs(), event("PostToolUse", { tool_name: toolEvent.toolName, tool_use_id: toolEvent.toolCallId }), HOOK_TIMEOUT_MS);
        const text = contextOf(result);
        if (text) return { content: [...toolEvent.content, { type: "text", text }] };
    });

    pi.on("agent_end", ({ messages }) => {
        for (const message of messages) {
            if (message.role !== "assistant") continue;
            const text = message.content.flatMap((part) => part.type === "text" ? [part.text] : []).join("\n").trim();
            if (text) answer = text;
        }
    });

    pi.on("agent_settled", (settled) => {
        if (!sessionId) return;
        if (settled.aborted) {
            // Report the interrupted turn without a Stop that could continue it. The host keeps what waited
            // for the user's next prompt and says so, so the wait after it wakes pi only for what comes later.
            // Without that answer the host may not know of the interrupt, and a wait would begin a turn with what waited.
            continued = false;
            const myEpoch = ++epoch;
            void run(hookArgs(), event("Interrupt", { prompt_id: promptId }), HOOK_TIMEOUT_MS).then(({ stdout }) => {
                if (alive && epoch === myEpoch && stdout.includes('"holds":true')) startWait();
            });
            return;
        }
        void settle();
    });

    pi.on("session_shutdown", async (shutdown) => {
        alive = false;
        stopWait();
        const pending = stopping;
        // /reload goes on with the same session: the reloaded extension reports it at its session_start. A Stop
        // still holding is ended (its answer would reach no one), so the host keeps what it would have announced.
        if (shutdown.reason === "reload") {
            pending?.child?.kill();
            return;
        }
        // pi often ends right after a run (pi -p): the Stop of that run must not reach the host after the session end.
        if (pending) {
            await Promise.race([pending.done, new Promise((resolve) => setTimeout(resolve, STOP_GRACE_MS))]);
            pending.child?.kill();
        }
        if (!sessionId) return;
        await run(hookArgs(), event("SessionEnd", { reason: shutdown.reason }), SESSION_END_TIMEOUT_MS);
        sessionId = "";
    });
}

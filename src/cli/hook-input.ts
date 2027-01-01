/** Map a client's hook input to the fields that the host expects. */
import { createHash, randomUUID } from "node:crypto";
import { HOOK_INPUT_FIELDS, NOTICE_PREFIX, type HookClient } from "../contract.js";
import { claudeApproval, codexAnswered, codexApproval } from "./approval.js";
import { parsePid } from "./client-process.js";
import { argValue, isPlainObject } from "./hook-io.js";
import { machineInfo } from "./machine.js";
import { repositoryName } from "./repository.js";
import { cleanTitle, readTitle } from "./title.js";
import { antigravityQuota } from "./quota.js";
import { launchPrompted } from "./launch-files.js";
import { lastAnswer, lastPrompt, promptBegins } from "./turn-text.js";

/** Events whose forwarded input carries the conversation's title. */
const TITLE_EVENTS = new Set(["SessionStart", "UserPromptSubmit", "Stop"]);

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
            if (stdin.terminationReason === "ERROR") input.ended_by = "error";
            if (stdin.terminationReason === "USER_CANCELED") input.ended_by = "user";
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

function claudeFields(input: Record<string, unknown>, stdin: Record<string, unknown>): void {
    if ((input.hook_event_name === "PreToolUse" || input.hook_event_name === "PermissionRequest") && isPlainObject(stdin.tool_input)) {
        try {
            input.tool_input_digest = createHash("sha256").update(canonicalInput(stdin.tool_input)).digest("hex");
        } catch { /* Deeply nested input must not prevent delivery of the event itself. */ }
    }
    // The host names a command that runs too long, and calls the user when the quota is used up.
    const tool = stdin.tool_input;
    if (input.hook_event_name === "PreToolUse" && (stdin.tool_name === "Bash" || stdin.tool_name === "PowerShell")
        && isPlainObject(tool) && typeof tool.command === "string") {
        input.command = tool.command.slice(0, 1000);
    }
    // The call returned, and the command goes on in the background.
    if (input.hook_event_name === "PostToolUse" && isPlainObject(stdin.tool_response) && typeof stdin.tool_response.backgroundTaskId === "string") {
        input.background = true;
    }
    // A session that waits for these has not finished its work. An older Claude Code does not list them.
    if (input.hook_event_name === "Stop" && Array.isArray(stdin.background_tasks)) {
        const wakeups = Array.isArray(stdin.session_crons) ? stdin.session_crons.filter(cron => isPlainObject(cron) && cron.recurring === false) : [];
        input.running = [...stdin.background_tasks, ...wakeups]
            .map(task => isPlainObject(task) && task.type === "shell" && typeof task.command === "string" ? task.command.slice(0, 1000) : "");
    }
    if (input.hook_event_name === "StopFailure" && typeof stdin.error === "string") input.error = stdin.error;
    const approval = claudeApproval(stdin);
    if (approval) {
        input.approval = approval;
        // The hook names its request itself, so that it can go on after the connection broke.
        input.approval_id = randomUUID();
    }
}

function codexFields(input: Record<string, unknown>, stdin: Record<string, unknown>): void {
    // Codex names the turn of an event where Claude Code names the prompt.
    if (typeof stdin.turn_id === "string") input.prompt_id = stdin.turn_id;
    const approval = codexApproval(stdin);
    if (approval) input.approval = approval;
    if (input.hook_event_name === "UserPromptSubmit") {
        const answered = codexAnswered(stdin.prompt);
        if (answered.length > 0) input.answered_questions = answered;
    }
}

/** Only the allowlisted fields and client-derived metadata leave this machine. */
export async function hookInput(client: HookClient, argv: string[], stdin: Record<string, unknown>): Promise<Record<string, unknown> | undefined> {
    let input: Record<string, unknown> = {};
    if (client === "antigravity") {
        const mapped = antigravityInput(argv, stdin);
        if (!mapped) return undefined;
        input = mapped;
        if (input.hook_event_name === "Stop") {
            const failed = input.ended_by === "error";
            const [answer, resetsAt] = await Promise.all([lastAnswer(stdin.transcriptPath, failed), failed ? antigravityQuota(stdin.error, stdin.modelName) : undefined]);
            if (answer !== undefined) input.last_assistant_message = answer;
            if (resetsAt) input.quota_resets_at = resetsAt.toISOString();
        }
    } else {
        for (const field of HOOK_INPUT_FIELDS) {
            if (Object.prototype.hasOwnProperty.call(stdin, field)) input[field] = stdin[field];
        }
        if (client === "claude") claudeFields(input, stdin);
        if (client === "codex") codexFields(input, stdin);
        // The title is read only where the host updates it, not on the frequent tool events.
        if (typeof stdin.hook_event_name === "string" && TITLE_EVENTS.has(stdin.hook_event_name)) {
            const title = await readTitle(client, stdin);
            if (title !== undefined) input.title = title;
        }
    }
    const event = input.hook_event_name;
    // Automatic follow-ups can enter the client through its ordinary prompt event. Claude Code wraps a wake and the
    // end of a background command in <task-notification>.
    // Never copy tool payloads or structured answers into the user's chat.
    if (event === "UserPromptSubmit" && !input.agent_id && !input.answered_questions) {
        const prompt = client === "antigravity" ? stdin.lastUserInput ?? await lastPrompt(stdin.transcriptPath) : stdin.prompt;
        // The host tells its own wake from the end of background work. Antigravity names the user's last words with
        // every turn, whatever began it. What the host or launch typed is not the user's either.
        const automatic = client === "antigravity" ? await promptBegins(stdin.transcriptPath, stdin.initialNumSteps) === false
            : typeof prompt === "string" && /^\s*<task-notification\b/.test(prompt);
        if (automatic || typeof prompt === "string" && (prompt.trimStart().startsWith(NOTICE_PREFIX) || launchPrompted(input.cwd, prompt))) input.background_prompt = true;
        else if (typeof prompt === "string" && prompt.trim()
            && !/^\s*<(?:hook_prompt|send_user_message_question_reply)\b/.test(prompt)) {
            input.user_prompt = prompt;
        }
    }
    // Every event says where the conversation runs; the host refuses one without it.
    input.machine = machineInfo();
    // A pi process names itself (--client-pid, its extension passes it): tool calls from it find the session.
    if (client === "pi") {
        const pid = parsePid(argValue(argv, "--client-pid"));
        if (pid !== undefined) input.client_pid = pid;
    }
    if (event === "SessionStart" && typeof input.cwd === "string" && input.cwd) {
        const project = repositoryName(input.cwd);
        if (project !== undefined) input.project = project;
    }
    const offer = (event === "SessionStart" || event === "UserPromptSubmit") && !input.agent_id && input.session_id;
    if (offer) input.monitor_id = randomUUID();
    return input;
}

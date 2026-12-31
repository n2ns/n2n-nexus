/** Background wait and wake delivery for each hook client. */
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { WAKE_RETRY_FIRST_DELAY_MS, WAKE_RETRY_MAX_DELAY_MS, type HookClient } from "../contract.js";
import { deliverWake } from "./claude-wake.js";
import { hookClientPid, parsePid, processAlive } from "./client-process.js";
import { OFFLINE, WAIT_DEADLINE_MS, reportWake, waitForWake, type Wake } from "./hook-host.js";
import { argValue, isPlainObject, note, printWake, readStdin } from "./hook-io.js";
import { startDetached } from "./hook-process.js";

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
export async function runWait(argv: string[], client: HookClient, configured: string): Promise<number> {
    if (client === "antigravity") return runAntigravityWait(configured);
    // claude -p (unattended) waits for this hook before it exits, and nobody would see a woken turn.
    if (client === "claude" && process.env.CLAUDE_CODE_SESSION_ATTENDED === "0") return 0;
    let turnWait = argv.includes("--turn-wait");
    let promptId = argValue(argv, "--prompt-id");
    const about: Record<string, unknown> = {};
    let sessionId = argValue(argv, "--session");
    if (!sessionId) {
        const stdin = await readStdin();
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
            const args = ["hook", client, "--wait", "--session", sessionId, ...(turnWait ? ["--turn-wait"] : []), ...(promptId ? ["--prompt-id", promptId] : []), ...(argValue(argv, "--endpoint") ? ["--endpoint", configured] : [])];
            // A Claude copy reads CLAUDE_PID from the environment it inherits.
            await startDetached(args, client === "codex" ? hookClientPid : undefined);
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
    const deadline = Date.now() + WAIT_DEADLINE_MS;
    for (let delay: number | null = WAKE_RETRY_FIRST_DELAY_MS; ; delay = nextQueueRetry(delay)) {
        const wake = await waitForWake(client, sessionId, configured, deadline - Date.now(), clientGone, about);
        if (wake === null || wake === OFFLINE) return 0;
        if (await clientGone()) {
            await reportWake(client, sessionId, wake, false);
            return 0;
        }
        if (!spawnClientSync && !turnWait) return printWake(wake.text);
        let ok: boolean;
        if (spawnClientSync) {
            // Never through cmd.exe: the text comes from another session and spans several lines.
            const queued = spawnClientSync(process.env.NEXUS_CODEX_COMMAND || "codex", ["queue", "--thread", sessionId, "--message", wake.text], { stdio: "ignore", windowsHide: true });
            ok = !queued.error && queued.status === 0;
        } else {
            ok = await deliverWake(sessionId, wake.text);
        }
        const reported = await reportWake(client, sessionId, wake, ok);
        // Unknown result (no report): the host keeps the wake, and waiting again would deliver nothing.
        if (ok || !reported || delay === null || Date.now() + delay >= deadline) return 0;
        await new Promise((resolve) => setTimeout(resolve, delay));
    }
}

/** How long the Antigravity waiter waits before it asks again about a conversation that has ended. */
export const OFFLINE_RECHECK_MS = 60_000;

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
            note("hook --wait", error);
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
        await reportWake("antigravity", conversationId, wake, ok);
        if (ok) {
            sendFailed = false;
            delay = WAKE_RETRY_FIRST_DELAY_MS;
        } else {
            sendFailed = true;
            note("hook --wait", `agentapi send-message failed (${sent.error ? (sent.error as NodeJS.ErrnoException).code ?? sent.error.message : `exit code ${sent.status}`}); waiting again`);
            await pause();
        }
    }
}

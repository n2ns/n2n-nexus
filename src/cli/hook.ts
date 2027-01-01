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
import { isHookClient, type HookClient } from "../contract.js";
import { configuredEndpoint } from "../client/discovery.js";
import { claudeDecision } from "./approval.js";
import { removeWakeFile, takeWake, watchPaths } from "./claude-wake.js";
import { parsePid } from "./client-process.js";
import { sendHook } from "./hook-host.js";
import { hookInput } from "./hook-input.js";
import { argValue, isPlainObject, note, printWake, readStdin } from "./hook-io.js";
import { checkStartupUpdate, deferCodexEnd, watchSession } from "./hook-process.js";
import { runWait } from "./hook-wait.js";

export { OFFLINE, waitForWake } from "./hook-host.js";
export { antigravityInput } from "./hook-input.js";
export { ANTIGRAVITY_WAIT_ENV, OFFLINE_RECHECK_MS, agentapiProgram, nextQueueRetry } from "./hook-wait.js";

/** The client named by `<client> [--endpoint <url>]` and the configured endpoint; throws on an unknown client. */
function clientAndEndpoint(argv: string[]): { client: HookClient; configured: string } {
    const client = argv[0];
    if (!isHookClient(client)) throw new Error(`unknown client "${client ?? ""}" (expected claude, codex, pi or antigravity)`);
    return { client, configured: configuredEndpoint(argValue(argv, "--endpoint")) };
}

/** Forward the event and add what this client answers itself: the file a Claude conversation watches, also when no host answers. */
async function forward(argv: string[]): Promise<string> {
    const { client, configured } = clientAndEndpoint(argv);
    const stdin = await readStdin();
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
    if (client === "codex" && stdin.hook_event_name === "SessionEnd" && typeof stdin.session_id === "string"
        && !argv.includes("--ended") && await deferCodexEnd(stdin.session_id, configured)) return nothing;

    const input = await hookInput(client, argv, stdin);
    if (!input) return nothing;
    const event = input.hook_event_name;
    if (event === "SessionStart") await checkStartupUpdate();
    if (event === "Stop" && typeof input.last_assistant_message === "string" && input.last_assistant_message.includes("](")) {
        const { turnImages } = await import("./turn-images.js");
        const images = await turnImages(configured, input.last_assistant_message, typeof input.cwd === "string" ? input.cwd : process.cwd());
        if (images.length) input.images = images;
    }
    const response = await sendHook(configured, { client, input });
    if ("answer" in response) return claudeDecision(response.answer, stdin);
    const { endpoint, output } = response;
    // A conversation `n2n-nexus launch` started (its worktree is the cwd): tell launch the session id, now that the host knows the session.
    if (event === "SessionStart") {
        try {
            const { writeLaunchReceipt } = await import("./launch-files.js");
            writeLaunchReceipt(client, input);
        } catch { /* ignored like any hook failure: the event has been forwarded */ }
    }
    if (output?.nexusMonitor === true && typeof input.monitor_id === "string" && typeof input.session_id === "string") {
        delete output.nexusMonitor;
        await watchSession(client, endpoint, input.session_id, input.monitor_id, typeof input.client_pid === "number" ? input.client_pid : undefined);
        if (!Object.keys(output).length) return nothing;
    }
    if (output === null) return nothing;
    if (!isPlainObject(output)) throw new Error("invalid output from n2n-nexus-host");
    return JSON.stringify(output) + "\n";
}

/** `hook claude --wake`, the FileChanged hook: exit code 2 with the text of the wake that waits for the session, if any. */
async function runWake(): Promise<number> {
    const stdin = await readStdin();
    const text = isPlainObject(stdin) ? takeWake(stdin.session_id) : undefined;
    return text === undefined ? 0 : printWake(text);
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
        await monitorSession(configured, { client, session, token: monitor, pid, stamp: argValue(argv, "--stamp"), daemon: argValue(argv, "--daemon"), tmux: argValue(argv, "--tmux") });
        return 0;
    }
    let source = "hook";
    try {
        const ended = argValue(argv, "--ended");
        if (ended) {
            source = "hook --ended";
            await runEnded(argv, ended);
            return 0;
        }
        if (argv.includes("--wait")) {
            source = "hook --wait";
            const { client, configured } = clientAndEndpoint(argv);
            return await runWait(argv, client, configured);
        }
        if (argv.includes("--wake")) {
            source = "hook --wake";
            return await runWake();
        }
        const text = await forward(argv);
        if (text) await new Promise<void>((resolve) => process.stdout.write(text, () => resolve()));
    } catch (error) {
        note(source, error);
    }
    return 0;
}

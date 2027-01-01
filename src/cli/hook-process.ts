/** Start the detached processes a hook needs without keeping the caller's pipes open. */
import { spawn } from "node:child_process";
import path from "node:path";
import type { HookClient } from "../contract.js";
import { SHELL_NAMES, hookClientPid, parsePid } from "./client-process.js";
import { entryScript } from "./entry.js";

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
export async function startDetached(commandArgs: string[], clientPid?: () => number | undefined): Promise<void> {
    const file = process.execPath;
    const args = [entryScript(), ...commandArgs];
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

/** Defer a daemon's SessionEnd while a successor may still reload the conversation. */
export async function deferCodexEnd(session: string, configured: string): Promise<boolean> {
    const { codexDaemonFile } = await import("./codex-daemon.js");
    const pid = hookClientPid();
    if (pid === undefined || !codexDaemonFile(pid)) return false;
    await startDetached(["hook", "codex", "--ended", session, "--endpoint", configured], () => pid);
    return true;
}

export async function checkStartupUpdate(): Promise<void> {
    try {
        const { shouldCheckClient } = await import("./startup-update.js");
        if (shouldCheckClient()) await startDetached(["auto-update", "startup"]);
    } catch { /* A failed update launch must not prevent forwarding the event. */ }
}

/** Register the conversation with the existing monitor when possible. */
export async function watchSession(client: HookClient, endpoint: string, session: string, token: string, clientPid?: number): Promise<void> {
    try {
        const { hookOwner, processStamps } = await import("./process-stamp.js");
        const { registerWatch } = await import("./session-monitor.js");
        const pid = client === "pi" ? clientPid : client === "claude" ? parsePid(process.env.CLAUDE_PID) : undefined;
        const owner = pid ? { pid, stamp: (await processStamps([pid])).get(pid) }
            : client === "pi" ? undefined : await hookOwner();
        if (!owner) return;
        const { codexDaemonFile } = await import("./codex-daemon.js");
        const daemon = client === "codex" ? codexDaemonFile(owner.pid) : undefined;
        // The hook runs in the client's terminal: its tmux pane is how a stalled conversation is reached.
        const { TMUX, TMUX_PANE } = process.env;
        const tmux = client === "claude" && TMUX && TMUX_PANE ? `${TMUX.split(",")[0]},${TMUX_PANE}` : undefined;
        const watch = { client, session, token, ...owner, ...(daemon ? { daemon } : {}), ...(tmux ? { tmux } : {}) };
        if (await registerWatch(endpoint, watch)) return;
        const args = ["hook", client, "--monitor", token, "--session", session, "--endpoint", endpoint, "--client-pid", String(owner.pid)];
        if (owner.stamp) args.push("--stamp", owner.stamp);
        if (daemon) args.push("--daemon", daemon);
        if (tmux) args.push("--tmux", tmux);
        await startDetached(args);
    } catch { /* Without a first pulse the host retains its ordinary expiry policy. */ }
}

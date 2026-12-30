/**
 * The background server of Codex ("codex app-server daemon"), which runs the hooks of the terminal
 * sessions and outlives their windows. It restarts by itself after an upgrade: once the turns in progress
 * have ended, a new process takes over and loads the same conversations again. So what follows such a
 * process goes on with its successor instead of taking the conversations for ended.
 *
 * SessionEnd says little here (Codex 0.180.0): it runs when a conversation is unloaded, which the restart
 * does to each of them, and once more when the window connects to the new process. Closing a window or /new
 * does not run it. A conversation has its lock file exactly while it is loaded.
 */
import fs from "node:fs";
import path from "node:path";
import { codexHome } from "./client-dirs.js";
import { processAlive } from "./client-process.js";

/** How long a successor may take to appear. Shorter than sessionExpiryMs, so the session stays online meanwhile. */
export const SUCCESSOR_MS = 30_000;

function recorded(file: string): number | undefined {
    try {
        const { pid } = JSON.parse(fs.readFileSync(file, "utf8")) as { pid?: unknown };
        return Number.isSafeInteger(pid) && (pid as number) > 0 ? pid as number : undefined;
    } catch {
        return undefined; // No daemon, or the file is just being written.
    }
}

const daemonFile = () => path.join(codexHome(), "app-server-daemon", "daemon.pid");

/** The file that names the daemon, if `pid` is the daemon now; undefined for a Codex that runs without one. */
export function codexDaemonFile(pid: number): string | undefined {
    const file = daemonFile();
    return recorded(file) === pid ? file : undefined;
}

/** The daemon that runs now in place of `gone`, if any. */
export function codexSuccessor(file: string, gone: number): number | undefined {
    const pid = recorded(file);
    return pid !== undefined && pid !== gone && processAlive(pid) ? pid : undefined;
}

/** How long after its SessionEnd a conversation may take to be loaded again. A restart takes about two seconds. */
export const RELOAD_MS = 10_000;

/** Wait up to SUCCESSOR_MS for the daemon that takes the place of `gone`. */
export async function awaitCodexSuccessor(file: string, gone: number): Promise<number | undefined> {
    for (const end = Date.now() + SUCCESSOR_MS; ;) {
        const pid = codexSuccessor(file, gone);
        if (pid !== undefined || Date.now() >= end) return pid;
        await new Promise((resolve) => setTimeout(resolve, 500));
    }
}

/** Whether the conversation is loaded again after the SessionEnd it got from the daemon `pid`. */
export async function codexReloaded(session: string, pid: number): Promise<boolean> {
    const lock = path.join(codexHome(), "thread-writer-locks", `${path.basename(session)}.lock`);
    const reloaded = async () => {
        await new Promise((resolve) => setTimeout(resolve, RELOAD_MS));
        return fs.existsSync(lock);
    };
    if (await reloaded()) return true;
    return !processAlive(pid) && await awaitCodexSuccessor(daemonFile(), pid) !== undefined && reloaded();
}

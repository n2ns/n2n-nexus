/**
 * The files of `n2n-nexus launch` and `n2n-nexus end` in `~/.n2n-nexus/launches/`
 * (mode 0700): per launch name a record and a receipt. The SessionStart hook
 * writes the receipt, so this module loads only node built-ins.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

/** The environment variable that tells the SessionStart hook which launch it belongs to: its name. */
export const LAUNCH_ENV = "NEXUS_LAUNCH";

export const launchDir = (): string => path.join(os.homedir(), ".n2n-nexus", "launches");
export const recordFile = (name: string): string => path.join(launchDir(), `${name}.json`);
export const receiptFile = (name: string): string => path.join(launchDir(), `${name}.session.json`);

export type LaunchRecord = {
    name: string;
    taskId: string;
    client: string;
    repo: string;
    base: string;
    branch: string;
    worktree: string;
    tmuxSession: string;
    createdAt: string;
};

/** The record of `name`, or undefined when there is none. */
export function readRecord(name: string): LaunchRecord | undefined {
    try {
        return JSON.parse(fs.readFileSync(recordFile(name), "utf8")) as LaunchRecord;
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
        throw error;
    }
}

/** The session id in the receipt of `name`, or undefined when there is none yet. */
export function readReceipt(name: string): string | undefined {
    try {
        const { sessionId } = JSON.parse(fs.readFileSync(receiptFile(name), "utf8")) as { sessionId?: unknown };
        return typeof sessionId === "string" ? sessionId : undefined;
    } catch {
        return undefined;
    }
}

/** Write `value` as JSON (mode 0600) through a temporary file in the same directory and a rename. */
export function writeJsonAtomic(file: string, value: unknown): void {
    fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
    const tmp = `${file}.${process.pid}.tmp`;
    try {
        fs.writeFileSync(tmp, JSON.stringify(value, null, 2) + "\n", { mode: 0o600 });
        fs.renameSync(tmp, file);
    } catch (error) {
        fs.rmSync(tmp, { force: true });
        throw error;
    }
}

/**
 * The SessionStart hook's part (src/cli/hook.ts), once the host has answered:
 * for the launch `name` (NEXUS_LAUNCH) that has a record, write the receipt with
 * the session id the host keys the conversation by, `<client>:<session_id>`.
 */
export function writeLaunchReceipt(name: string, client: string, input: Record<string, unknown>): void {
    const sessionId = input.session_id;
    if (typeof sessionId !== "string" || !sessionId || !fs.existsSync(recordFile(name))) return;
    writeJsonAtomic(receiptFile(name), { sessionId: `${client}:${sessionId}` });
}

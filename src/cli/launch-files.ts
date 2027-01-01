/**
 * The files of `n2n-nexus launch` and `n2n-nexus end` in `~/.n2n-nexus/launches/`
 * (mode 0700): per launch name a record and a receipt. The SessionStart hook
 * writes the receipt, so this module loads only node built-ins.
 */
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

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
    /** SHA-256 of the first prompt, which the one who launched it wrote. */
    promptDigest?: string;
};

export const promptDigest = (prompt: string): string => createHash("sha256").update(prompt.trim()).digest("hex");

/** Whether `prompt` is the one with which launch started the conversation in `cwd`. */
export function launchPrompted(cwd: unknown, prompt: string): boolean {
    if (typeof cwd !== "string" || !cwd) return false;
    try {
        const record = readRecord(path.basename(cwd));
        return record?.promptDigest !== undefined && record.promptDigest === promptDigest(prompt);
    } catch {
        return false;
    }
}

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
 * when a launch record's worktree is the conversation's `cwd` (real paths),
 * write that launch's receipt with the session id the host keys the
 * conversation by, `<client>:<session_id>`. Matched by directory, not by an
 * environment variable: Codex runs its hooks in its shared app server, whose
 * environment is not the one launch started the client with.
 */
export function writeLaunchReceipt(client: string, input: Record<string, unknown>): void {
    const { session_id: sessionId, cwd } = input;
    if (typeof sessionId !== "string" || !sessionId || typeof cwd !== "string" || !cwd) return;
    let names: string[];
    try {
        names = fs.readdirSync(launchDir()).filter((file) => file.endsWith(".json") && !file.endsWith(".session.json")).map((file) => file.slice(0, -".json".length));
    } catch {
        return;
    }
    const here = fs.realpathSync(cwd);
    for (const name of names) {
        let worktree: unknown;
        try {
            worktree = readRecord(name)?.worktree;
            if (typeof worktree !== "string" || fs.realpathSync(worktree) !== here) continue;
        } catch {
            continue;
        }
        writeJsonAtomic(receiptFile(name), { sessionId: `${client}:${sessionId}` });
        return;
    }
}

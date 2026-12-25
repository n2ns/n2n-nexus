/**
 * Waking a Claude Code conversation through a file. Claude Code ignores
 * `asyncRewake` on Interrupt, and in a conversation that used a voice call it
 * waits for an `asyncRewake` hook on UserPromptSubmit before it answers, so the
 * standby wait of a turn runs detached from Claude Code. It hands a wake over in
 * two files of the session: the text, and then the wake file, which the
 * conversation watches (`watchPaths`, returned on SessionStart and, because a
 * directory change drops the watch list, on CwdChanged). The change runs the
 * FileChanged hook (`hook claude --wake`), which takes the text and exits 2.
 *
 * Whoever renames the text file has it: the hook to show it, or the wait to take
 * it back when no hook came for it, so a wake is never both shown and undone.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

/** How long a wake may stay untaken: Claude Code reports a change after about 0.6 s, then the hook starts. */
export const WAKE_TAKE_TIMEOUT_MS = 10_000;
const POLL_MS = 100;

const wakeDir = () => path.join(os.homedir(), ".local/state/n2n-nexus/claude-wake");

/** The file the conversation watches; undefined for a session id that is not a plain file name. */
export function wakeFile(sessionId: unknown): string | undefined {
    return typeof sessionId === "string" && /^[A-Za-z0-9_-]+$/.test(sessionId) ? path.join(wakeDir(), sessionId) : undefined;
}

const textFile = (file: string) => `${file}.text`;

/** Take the text of the wake that waits in `file`; undefined when there is none or another process took it. */
function take(file: string): string | undefined {
    const taken = `${textFile(file)}.${process.pid}`;
    try {
        fs.renameSync(textFile(file), taken);
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
        throw error;
    }
    try {
        return fs.readFileSync(taken, "utf8");
    } finally {
        fs.rmSync(taken, { force: true });
    }
}

/** Create the session's wake file and return the paths to watch: none in an unattended session (`claude -p`), which has no standby wait. */
export function watchPaths(sessionId: unknown): string[] | undefined {
    const file = wakeFile(sessionId);
    if (!file || process.env.CLAUDE_CODE_SESSION_ATTENDED === "0") return undefined;
    fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
    fs.closeSync(fs.openSync(file, "a", 0o600));
    return [file];
}

/** The session ended: its wake file goes. A text still in it stays for the wait to take back. */
export function removeWakeFile(sessionId: unknown): void {
    const file = wakeFile(sessionId);
    if (file) fs.rmSync(file, { force: true });
}

/** The FileChanged hook: the text to wake the conversation with, if one waits. */
export function takeWake(sessionId: unknown): string | undefined {
    const file = wakeFile(sessionId);
    return file ? take(file) : undefined;
}

/** Hand `text` to the conversation; false when no hook took it in time, and then none will. */
export async function deliverWake(sessionId: string, text: string, timeoutMs = WAKE_TAKE_TIMEOUT_MS): Promise<boolean> {
    const file = wakeFile(sessionId);
    if (!file) return false;
    try {
        fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
        const tmp = `${textFile(file)}.${process.pid}.tmp`;
        fs.writeFileSync(tmp, text, { mode: 0o600 });
        fs.renameSync(tmp, textFile(file));
        fs.writeFileSync(file, `${Date.now()}\n`, { mode: 0o600 });
    } catch {
        // Not written, or written but not announced: nothing will take it.
        fs.rmSync(textFile(file), { force: true });
        return false;
    }
    const deadline = Date.now() + timeoutMs;
    while (fs.existsSync(textFile(file))) {
        if (Date.now() >= deadline) return take(file) === undefined;
        await new Promise((resolve) => setTimeout(resolve, POLL_MS));
    }
    return true;
}

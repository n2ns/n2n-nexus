/**
 * The last answer of an Antigravity conversation, whose Stop hook names only its
 * transcript: JSON lines, where a PLANNER_RESPONSE holds one model call (its
 * `content` is the text, missing when it only called tools) and a USER_INPUT
 * the user's prompt. It is read backwards from the end, no further than the
 * last prompt. `transcript.jsonl`, which the hook names, cuts long answers;
 * `transcript_full.jsonl` beside it has them whole. The format is not
 * documented: any failure yields undefined. What wakes a conversation is a
 * SYSTEM_MESSAGE of the source SYSTEM, what a hook adds one of SYSTEM_SDK. A
 * request to the model that failed leaves a step_index without an entry.
 */
import { open } from "node:fs/promises";
import path from "node:path";

const FIRST_CHUNK_BYTES = 256 * 1024;
/** Longer turns without an answer in this much of the transcript's end have none. */
const MAX_CHUNK_BYTES = 16 * 1024 * 1024;

/** `failed`: the turn ended with an error, so its text can be missing and an earlier turn's is not taken for it. */
export async function lastAnswer(transcriptPath: unknown, failed = false): Promise<string | undefined> {
    return lastText(transcriptPath, failed ? "partial" : "answer");
}

/**
 * Whether the user's words began the turn whose first model call comes after
 * `steps` steps; otherwise a wake or the end of background work did, whose
 * entry is not written yet. Undefined when the transcript does not say.
 */
export async function promptBegins(transcriptPath: unknown, steps: unknown): Promise<boolean | undefined> {
    if (typeof transcriptPath !== "string" || !transcriptPath || typeof steps !== "number") return undefined;
    try {
        const file = await open(transcriptPath, "r");
        try {
            const { size } = await file.stat();
            const start = Math.max(0, size - FIRST_CHUNK_BYTES);
            const buffer = Buffer.alloc(size - start);
            const { bytesRead } = await file.read(buffer, 0, buffer.length, start);
            const lines = buffer.toString("utf8", 0, bytesRead).split("\n");
            if (start > 0) lines.shift();
            let next = steps - 1;
            let known = false;
            for (const line of lines.reverse()) {
                if (!line.trim()) continue;
                const { type, source, step_index: index } = JSON.parse(line) as { type?: unknown; source?: unknown; step_index?: unknown };
                if (typeof index !== "number") return undefined;
                known = true;
                if (index > next) continue;             // added by the hooks of this turn
                if (index < next) return false;         // a step that left no entry
                if (type === "USER_INPUT") return true;
                if (type !== "SYSTEM_MESSAGE" || source !== "SYSTEM_SDK") return false;
                next--;
            }
            return known && start === 0 ? false : undefined;
        } finally {
            await file.close();
        }
    } catch {
        return undefined;
    }
}

export async function lastPrompt(transcriptPath: unknown): Promise<string | undefined> {
    return lastText(transcriptPath, "prompt");
}

type Kind = "answer" | "partial" | "prompt";

async function lastText(transcriptPath: unknown, kind: Kind): Promise<string | undefined> {
    if (typeof transcriptPath !== "string" || !transcriptPath) return undefined;
    return await textIn(path.join(path.dirname(transcriptPath), "transcript_full.jsonl"), kind) ?? await textIn(transcriptPath, kind);
}

async function textIn(transcript: string, kind: Kind): Promise<string | undefined> {
    try {
        const file = await open(transcript, "r");
        try {
            const { size } = await file.stat();
            for (let length = FIRST_CHUNK_BYTES; ; length *= 4) {
                const start = Math.max(0, size - length);
                const buffer = Buffer.alloc(size - start);
                const { bytesRead } = await file.read(buffer, 0, buffer.length, start);
                const lines = buffer.toString("utf8", 0, bytesRead).split("\n");
                if (start > 0) lines.shift();       // cut off
                for (const line of lines.reverse()) {
                    if (!/USER_INPUT|PLANNER_RESPONSE|SYSTEM_MESSAGE/.test(line)) continue;
                    const { type, source, content } = JSON.parse(line) as { type?: unknown; source?: unknown; content?: unknown };
                    if (kind === "partial" && type === "SYSTEM_MESSAGE" && source === "SYSTEM") return undefined;
                    if (type === "USER_INPUT") return kind === "prompt" && typeof content === "string" ? content : undefined;
                    if (kind === "prompt" && type === "PLANNER_RESPONSE") return undefined;
                    if (type === "PLANNER_RESPONSE" && typeof content === "string" && content.trim()) return content;
                }
                if (start === 0 || length >= MAX_CHUNK_BYTES) return undefined;
            }
        } finally {
            await file.close();
        }
    } catch {
        return undefined;
    }
}

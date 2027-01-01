/**
 * The last answer of an Antigravity conversation, whose Stop hook names only its
 * transcript: JSON lines, where a PLANNER_RESPONSE holds one model call (its
 * `content` is the text, missing when it only called tools) and a USER_INPUT
 * the user's prompt. It is read backwards from the end, no further than the
 * last prompt. `transcript.jsonl`, which the hook names, cuts long answers;
 * `transcript_full.jsonl` beside it has them whole. The format is not
 * documented: any failure yields undefined.
 */
import { open } from "node:fs/promises";
import path from "node:path";

const FIRST_CHUNK_BYTES = 256 * 1024;
/** Longer turns without an answer in this much of the transcript's end have none. */
const MAX_CHUNK_BYTES = 16 * 1024 * 1024;

export async function lastAnswer(transcriptPath: unknown): Promise<string | undefined> {
    return lastText(transcriptPath, "answer");
}

export async function lastPrompt(transcriptPath: unknown): Promise<string | undefined> {
    return lastText(transcriptPath, "prompt");
}

async function lastText(transcriptPath: unknown, kind: "answer" | "prompt"): Promise<string | undefined> {
    if (typeof transcriptPath !== "string" || !transcriptPath) return undefined;
    return await textIn(path.join(path.dirname(transcriptPath), "transcript_full.jsonl"), kind) ?? await textIn(transcriptPath, kind);
}

async function textIn(transcript: string, kind: "answer" | "prompt"): Promise<string | undefined> {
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
                    if (!line.includes("USER_INPUT") && !line.includes("PLANNER_RESPONSE")) continue;
                    const { type, content } = JSON.parse(line) as { type?: unknown; content?: unknown };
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

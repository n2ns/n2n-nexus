/**
 * What the responses of the models used, read from the records that Claude Code, Codex, pi and Antigravity keep
 * of their conversations on this computer, for all of them at once: sub-agents and ended sessions count too.
 * Only usage, model, directory and times are taken, never what was said. None of the formats is documented:
 * a line that does not look as expected is passed over.
 */
import { createReadStream } from "node:fs";
import { readdir, realpath, stat } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import type { HookClient } from "../contract.js";
import { claudeConfigDir, codexHome, geminiDir, piAgentDir } from "./client-dirs.js";
import { repositoryName } from "./repository.js";
import { loadSqlite } from "./title.js";

export type Usage = {
    id: string; client: HookClient; session: string; model: string; fast?: boolean; project?: string; began: number; at: number;
    input: number; cacheRead: number; cacheWrite: number; cacheWriteLong: number; output: number;
};
/** What is known of a record file up to `offset`. */
type RecordFile = {
    client: HookClient; offset: number;
    /** The conversation of the file, and the one its work belongs to: the parent's for a sub-agent. */
    own: string; session: string; agent: boolean; cwd?: string;
    /** When the model last got something to answer, and whether that was the result of a tool. */
    given?: number; tool?: boolean;
    /** The end of the last response. */
    answered?: number;
};
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Line = Record<string, any>;

const count = (value: unknown): number => typeof value === "number" && value > 0 ? Math.round(value) : 0;
const AGENT_FILE = /[\\/]subagents[\\/]/;

/** A sub-agent never waits for the user: the tools it runs are its work as well. */
function began(file: RecordFile, at: number): number {
    const from = file.agent && file.tool ? file.answered ?? file.given : file.given;
    return Math.min(from ?? at, at);
}

function claudeLine(file: RecordFile, text: string): Usage | undefined {
    if (!/"type":\s*"(?:user|assistant)"/.test(text)) return undefined;
    const line = JSON.parse(text) as Line;
    const at = Date.parse(line.timestamp);
    if (!at) return undefined;
    if (line.type === "user") {
        const content = line.message?.content;
        // After a compaction it writes an earlier message again, with its own time.
        if (file.given !== undefined && at < file.given) return undefined;
        file.given = at;
        file.tool = Array.isArray(content) && content.some(block => block?.type === "tool_result");
        return undefined;
    }
    const { id, model, usage } = line.message ?? {};
    if (line.type !== "assistant" || !usage || typeof id !== "string" || model === "<synthetic>") return undefined;
    const long = count(usage.cache_creation?.ephemeral_1h_input_tokens);
    const record = {
        id, client: file.client, session: typeof line.sessionId === "string" ? line.sessionId : file.session, model: String(model),
        ...(usage.speed === "fast" ? { fast: true } : {}), began: began(file, at), at,
        input: count(usage.input_tokens), cacheRead: count(usage.cache_read_input_tokens),
        cacheWrite: Math.max(0, count(usage.cache_creation_input_tokens) - long), cacheWriteLong: long, output: count(usage.output_tokens)
    };
    file.cwd = typeof line.cwd === "string" ? line.cwd : file.cwd;
    file.answered = at;
    return record;
}

function codexLine(file: RecordFile, text: string): Usage | undefined {
    const kind = /"type":\s*"(session_meta|turn_context|token_usage_record|task_started|[a-z_]*_output)"/.exec(text.slice(0, 400))?.[1];
    if (!kind) return undefined;
    const { timestamp, type, payload } = JSON.parse(text) as Line;
    const at = Date.parse(timestamp);
    if (!at || !payload) return undefined;
    if (type === "session_meta" || type === "turn_context") {
        if (typeof payload.cwd === "string") file.cwd = payload.cwd;
        if (type === "session_meta") {
            file.session = payload.session_id ?? payload.id ?? file.session;
            file.agent = !!payload.parent_thread_id || payload.thread_source === "subagent";
        }
        return undefined;
    }
    if (type !== "token_usage_record") {
        file.given = at;
        file.tool = kind !== "task_started";
        return undefined;
    }
    const usage = payload.usage;
    if (!usage || typeof payload.response_id !== "string") return undefined;
    const cacheRead = count(usage.cached_input_tokens), cacheWrite = count(usage.cache_write_input_tokens);
    const record = {
        id: payload.response_id, client: file.client, session: payload.session_id ?? file.session, model: String(payload.model ?? ""), began: began(file, at), at,
        input: Math.max(0, count(usage.input_tokens) - cacheRead - cacheWrite), cacheRead, cacheWrite, cacheWriteLong: 0, output: count(usage.output_tokens)
    };
    file.answered = at;
    return record;
}

function piLine(file: RecordFile, text: string): Usage | undefined {
    const line = JSON.parse(text) as Line;
    if (line.type === "session") {
        file.session = line.id ?? file.session;
        file.cwd = line.cwd;
    }
    const usage = line.message?.usage, at = Date.parse(line.timestamp);
    if (line.message?.role !== "assistant" || !usage || !at) return undefined;
    return {
        id: `${file.session}:${line.id}`, client: file.client, session: file.session, model: String(line.message.model ?? ""),
        began: at - count(line.message.durationMs), at, input: count(usage.input), cacheRead: count(usage.cacheRead),
        cacheWrite: count(usage.cacheWrite), cacheWriteLong: 0, output: count(usage.output)
    };
}

function antigravityLine(file: RecordFile, text: string): Usage | undefined {
    const line = JSON.parse(text) as Line;
    // The time at which a step began. It is written when it is over.
    const at = Date.parse(line.created_at);
    if (!at) return undefined;
    if (line.input_tokens === undefined && line.output_tokens === undefined) {
        file.given = at;
        file.tool = line.type !== "USER_INPUT";
        return undefined;
    }
    const record = {
        id: `${file.own}:${line.step_index}`, client: file.client, session: file.session, model: String(line.model ?? ""), began: began(file, at), at,
        input: count(line.input_tokens), cacheRead: count(line.cache_read_tokens), cacheWrite: 0, cacheWriteLong: 0, output: count(line.output_tokens)
    };
    file.answered = at;
    return record;
}

const READ: Record<HookClient, (file: RecordFile, text: string) => Usage | undefined> = { claude: claudeLine, codex: codexLine, pi: piLine, antigravity: antigravityLine };

async function filesBelow(dir: string, depth: number): Promise<string[]> {
    const entries = await readdir(dir, { withFileTypes: true }).catch(() => []);
    const lists = await Promise.all(entries.map(async entry => {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) return depth > 0 ? filesBelow(full, depth - 1) : [];
        return entry.name.endsWith(".jsonl") ? [full] : [];
    }));
    return lists.flat();
}

async function recordFiles(): Promise<Array<{ client: HookClient; file: string; session: string }>> {
    const brains = ["antigravity-cli", "antigravity"].map(name => path.join(geminiDir(), name, "brain"));
    const [claude, codex, pi, ...antigravity] = await Promise.all([
        filesBelow(path.join(claudeConfigDir(), "projects"), 5), filesBelow(path.join(codexHome(), "sessions"), 3), filesBelow(path.join(piAgentDir(), "sessions"), 3),
        ...brains.map(async brain => (await readdir(brain).catch(() => [])).map(id => path.join(brain, id, ".system_generated", "logs", "transcript_full.jsonl")))
    ]);
    const name = (file: string) => path.basename(file, ".jsonl");
    return [
        ...claude.map(file => ({ client: "claude" as const, file, session: name(file) })),
        ...codex.map(file => ({ client: "codex" as const, file, session: name(file).slice(-36) })),
        ...pi.map(file => ({ client: "pi" as const, file, session: name(file).slice(-36) })),
        ...antigravity.flat().map(file => ({ client: "antigravity" as const, file, session: path.basename(path.resolve(file, "../../..")) }))
    ];
}

/** Antigravity keeps the directory and the parent of a conversation in a database. */
async function antigravityConversation(file: string, session: string): Promise<{ cwd?: string; parent?: string }> {
    try {
        const { DatabaseSync } = await loadSqlite();
        const db = new DatabaseSync(path.resolve(file, "../../../../..", "conversation_summaries.db"), { readOnly: true });
        try {
            const row = db.prepare("SELECT workspace_uris AS uris, parent_conversation_id AS parent FROM conversation_summaries WHERE conversation_id = ?").get(session) as { uris?: string; parent?: string } | undefined;
            const uri = JSON.parse(row?.uris || "[]")[0];
            return { cwd: typeof uri === "string" && uri.startsWith("file:") ? fileURLToPath(uri) : undefined, parent: row?.parent || undefined };
        } finally { db.close(); }
    } catch { return {}; }
}

/** Reads what is new in the record files since the last time. */
export class UsageReader {
    private readonly files = new Map<string, RecordFile>();
    private readonly names = new Map<string, string>();

    private project(cwd: string | undefined): string | undefined {
        if (cwd === undefined) return undefined;
        // A worktree can be deleted later: its name stays known.
        const name = repositoryName(cwd) ?? this.names.get(cwd) ?? "";
        this.names.set(cwd, name);
        return name;
    }

    /** The responses since `after`, oldest first, without those of an earlier call, and what to call once they have arrived. */
    async read(after: number): Promise<{ usage: Usage[]; done: () => void }> {
        const found = new Map<string, Usage>();
        const read = new Map<string, RecordFile>();
        for (const { client, file, session } of await recordFiles()) {
            const info = await stat(file).catch(() => undefined);
            const key = await realpath(file).catch(() => file);
            const known = this.files.get(key);
            if (!info || (known ? info.size <= known.offset : info.mtimeMs < after)) continue;
            const state: RecordFile = known ? { ...known } : { client, offset: 0, own: session, session, agent: AGENT_FILE.test(file) };
            if (client === "antigravity" && state.cwd === undefined) {
                const { cwd, parent } = await antigravityConversation(file, session);
                state.cwd = cwd;
                state.agent = parent !== undefined;
                state.session = parent ?? session;
            }
            let rest = Buffer.alloc(0);
            try {
                for await (const chunk of createReadStream(file, { start: state.offset, end: info.size - 1, highWaterMark: 1 << 20 })) {
                    let data = rest.length ? Buffer.concat([rest, chunk as Buffer]) : chunk as Buffer;
                    for (let end: number; (end = data.indexOf(10)) >= 0; data = data.subarray(end + 1)) {
                        state.offset += end + 1;
                        let usage: Usage | undefined;
                        try { usage = READ[client](state, data.toString("utf8", 0, end)); } catch { continue; }
                        if (!usage || (!known && usage.at < after)) continue;
                        const project = this.project(state.cwd);
                        const id = `${client}:${usage.id}`, before = found.get(id);
                        // Claude Code writes a response once per block of its content.
                        found.set(id, { ...usage, ...(project === undefined ? {} : { project }), began: Math.min(before?.began ?? usage.began, usage.began) });
                    }
                    rest = Buffer.from(data);
                }
            } catch { continue; }
            read.set(key, state);
        }
        return {
            usage: [...found.values()].sort((a, b) => a.at - b.at),
            done: () => { for (const [key, state] of read) this.files.set(key, state); }
        };
    }
}

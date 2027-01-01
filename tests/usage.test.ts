import { appendFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll, beforeAll, expect, it, vi } from "vitest";

import { UsageReader } from "../src/cli/usage.js";

const home = mkdtempSync(path.join(tmpdir(), "nexus-usage-"));
const repo = path.join(home, "shop");
const at = (second: number) => new Date(Date.UTC(2026, 11, 1, 8, 0, second)).toISOString();
const ms = (second: number) => Date.parse(at(second));

function write(file: string, lines: unknown[]): string {
    const full = path.join(home, file);
    mkdirSync(path.dirname(full), { recursive: true });
    writeFileSync(full, lines.map(line => JSON.stringify(line) + "\n").join(""));
    return full;
}

const answer = (id: string, second: number, more = {}) => ({
    type: "assistant", timestamp: at(second), sessionId: "s", cwd: repo,
    message: { id, model: "claude-opus-5-6", content: [{ type: "text", text: "private" }], usage: { input_tokens: 2, cache_read_input_tokens: 100, cache_creation_input_tokens: 30, cache_creation: { ephemeral_5m_input_tokens: 10, ephemeral_1h_input_tokens: 20 }, output_tokens: 7, ...more } }
});

beforeAll(() => {
    mkdirSync(path.join(repo, ".git"), { recursive: true });
    vi.stubEnv("HOME", home);
    vi.stubEnv("USERPROFILE", home);
    vi.stubEnv("CLAUDE_CONFIG_DIR", path.join(home, ".claude"));
    vi.stubEnv("CODEX_HOME", path.join(home, ".codex"));
    vi.stubEnv("PI_CODING_AGENT_DIR", path.join(home, ".pi", "agent"));
});
afterAll(() => {
    vi.unstubAllEnvs();
    rmSync(home, { recursive: true, force: true });
});

it("reads what each response used from the records of all clients, each once", async () => {
    const main = write(".claude/projects/shop/s.jsonl", [
        answer("old", 1), { type: "user", timestamp: at(10), message: { content: "private" } },
        // After a compaction Claude Code writes an earlier message again, with its own time.
        { type: "user", timestamp: at(3), message: { content: "private" } },
        answer("m1", 14), answer("m1", 15), { ...answer("none", 16), message: { model: "<synthetic>", id: "x", usage: {} } }
    ]);
    write(".claude/projects/shop/s/subagents/agent-1.jsonl", [
        { type: "user", timestamp: at(20), message: { content: "private" } }, answer("sub1", 22),
        { type: "user", timestamp: at(30), message: { content: [{ type: "tool_result" }] } }, answer("sub2", 33, { speed: "fast" })
    ]);
    write(".codex/sessions/2026/12/01/rollout-c.jsonl", [
        { timestamp: at(10), type: "session_meta", payload: { id: "child", session_id: "root", thread_source: "subagent", cwd: home } },
        { timestamp: at(11), type: "event_msg", payload: { type: "task_started" } }, { timestamp: at(11), type: "turn_context", payload: { cwd: repo } },
        { timestamp: at(40), type: "token_usage_record", payload: { response_id: "r1", session_id: "root", model: "gpt-6.3-astra", usage: { input_tokens: 100, cached_input_tokens: 60, cache_write_input_tokens: 10, output_tokens: 5 } } }
    ]);
    write(".pi/agent/sessions/shop/p.jsonl", [
        { type: "session", id: "p", timestamp: at(41), cwd: repo },
        { type: "message", id: "1", timestamp: at(45), message: { role: "assistant", model: "deepseek-flash", durationMs: 2000, usage: { input: 4, output: 3, cacheRead: 2, cacheWrite: 0 } } }
    ]);
    write(".gemini/antigravity-cli/brain/g/.system_generated/logs/transcript_full.jsonl", [
        { step_index: 0, type: "USER_INPUT", created_at: at(50) }, { step_index: 1, type: "PLANNER_RESPONSE", created_at: at(51), model: "gemini-4-neon-xhigh", input_tokens: 9, cache_read_tokens: 8, output_tokens: 1 }
    ]);
    const claude = { client: "claude", session: "s", model: "claude-opus-5-6", project: "shop", input: 2, cacheRead: 100, cacheWrite: 10, cacheWriteLong: 20, output: 7 };
    const reader = new UsageReader();
    const first = await reader.read(ms(5));
    expect(first.usage).toEqual([
        { ...claude, id: "m1", began: ms(10), at: ms(15) },
        { ...claude, id: "sub1", began: ms(20), at: ms(22) },
        { ...claude, id: "sub2", fast: true, began: ms(22), at: ms(33) },
        { client: "codex", id: "r1", session: "root", model: "gpt-6.3-astra", project: "shop", began: ms(11), at: ms(40), input: 30, cacheRead: 60, cacheWrite: 10, cacheWriteLong: 0, output: 5 },
        { client: "pi", id: "p:1", session: "p", model: "deepseek-flash", project: "shop", began: ms(43), at: ms(45), input: 4, cacheRead: 2, cacheWrite: 0, cacheWriteLong: 0, output: 3 },
        { client: "antigravity", id: "g:1", session: "g", model: "gemini-4-neon-xhigh", began: ms(50), at: ms(51), input: 9, cacheRead: 8, cacheWrite: 0, cacheWriteLong: 0, output: 1 }
    ]);
    // What did not arrive comes again, and then only what is new, without half a line.
    expect((await reader.read(ms(5))).usage).toHaveLength(6);
    first.done();
    const next = JSON.stringify(answer("m2", 60));
    appendFileSync(main, next.slice(0, 50));
    expect((await reader.read(ms(5))).usage).toEqual([]);
    appendFileSync(main, next.slice(50) + "\n");
    expect((await reader.read(ms(5))).usage.map(use => use.id)).toEqual(["m2"]);
});

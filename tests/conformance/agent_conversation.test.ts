// The whole way of a message between two busy and idle sessions of different clients on different machines.
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { BACKGROUND_WAIT_EVENT, WAKE_RESULT_EVENT, agentKit, context, ids, type HookOutput } from "./agents.js";

describe("a conversation between two sessions on different machines", () => {
    const host = useHost({ listenWaitMs: 10_000, rateLimit: 0 });
    const { hook, openHook, claudeTool, codexTool, status, endSessions } = agentKit(host);
    afterEach(() => endSessions());

    it("reaches the busy one after its next tool call and wakes the idle one, each message once", async () => {
        const s = ids();
        const claude = s("claude");
        const codex = s("codex");
        await hook("claude", "SessionStart", claude, { cwd: "/home/me/app", machine: { hostname: "linux-box", platform: "linux", environment: "", utcOffset: 0 } });
        await hook("codex", "SessionStart", codex, { cwd: "C:\\work\\app", machine: { hostname: "WIN-PC", platform: "win32", environment: "", utcOffset: 480 } });

        /** Everything the hooks and waits gave each session. */
        const got: Record<"claude" | "codex", string[]> = { claude: [], codex: [] };
        const seen = (who: "claude" | "codex", out: HookOutput) => { got[who].push(context(out) + (out?.reason ?? "") + (out?.wake ?? "")); };
        const count = (who: "claude" | "codex", text: string) => got[who].filter((t) => t.includes(text)).length;
        /** The idle session's wait answers with the message, and the client reports that it was typed in. */
        const woken = async (client: "claude" | "codex", id: string, wait: ReturnType<typeof openHook>) => {
            const out = (await wait.response).payload.output;
            seen(client, out);
            await hook(client, WAKE_RESULT_EVENT, id, { dispatch_id: out!.dispatchId, ok: true });
            seen(client, await hook(client, "UserPromptSubmit", id, { prompt: out!.wake }));
        };

        // Claude is in the middle of a turn. Codex asks it something and ends its own turn to wait for the answer.
        seen("claude", await hook("claude", "UserPromptSubmit", claude, { prompt_id: "p1" }));
        await hook("claude", "PreToolUse", claude, { prompt_id: "p1", tool_use_id: s("u1"), tool_name: "Bash" });
        await hook("codex", "UserPromptSubmit", codex);
        const question = await codexTool<{ messageId: string }>(codex, "send", { to: `claude:${claude}`, text: "question from codex" });
        expect(question.status, question.body).toBe(200);
        seen("codex", await hook("codex", "Stop", codex));
        const codexWait = openHook("codex", BACKGROUND_WAIT_EVENT, codex);
        await until(async () => await status(`codex:${codex}`) === "listening");
        expect(count("claude", "question from codex")).toBe(0);

        seen("claude", await hook("claude", "PostToolUse", claude, { prompt_id: "p1", tool_use_id: s("u1"), tool_name: "Bash" }));
        expect(got.claude.at(-1)).toContain("question from codex");
        expect(got.claude.at(-1)).toContain("WIN-PC");

        // The answer wakes Codex, which was idle.
        const answer = await claudeTool(claude, "reply", { messageId: question.payload.result!.messageId, text: "answer from claude" });
        expect(answer.status, answer.body).toBe(200);
        await woken("codex", codex, codexWait);
        expect(got.codex.join()).toContain("answer from claude");
        expect(got.codex.join()).toContain("linux-box");

        // Now Claude is idle and Codex works: the next message wakes Claude.
        seen("claude", await hook("claude", "PostToolUse", claude, { prompt_id: "p1", tool_use_id: s("u2"), tool_name: "Bash" }));
        seen("claude", await hook("claude", "Stop", claude, { prompt_id: "p1" }));
        const claudeWait = openHook("claude", BACKGROUND_WAIT_EVENT, claude);
        await until(async () => await status(`claude:${claude}`) === "listening");
        expect((await codexTool(codex, "send", { to: `claude:${claude}`, text: "one more thing" })).status).toBe(200);
        await woken("claude", claude, claudeWait);

        // Both finish: nothing is left and nothing came twice.
        for (const [client, id] of [["claude", claude], ["codex", codex]] as const) {
            seen(client, await hook(client, "PostToolUse", id, { tool_use_id: s(`${client}-last`), tool_name: "Bash" }));
            seen(client, await hook(client, "Stop", id));
        }
        expect(count("claude", "question from codex")).toBe(1);
        expect(count("claude", "one more thing")).toBe(1);
        expect(count("codex", "answer from claude")).toBe(1);
        for (const [tool, id] of [[claudeTool, claude], [codexTool, codex]] as const) {
            expect((await tool<{ messages: unknown[] }>(id, "read")).payload.result!.messages).toEqual([]);
        }
    });
});

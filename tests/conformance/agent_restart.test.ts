import { afterEach, describe, expect, it } from "vitest";
import { HOOK, until, useHost } from "./harness.js";
import { BACKGROUND_WAIT_EVENT, TEST_MACHINE, agentKit, context, ids, type Profile } from "./agents.js";

describe("session activity across host restarts", () => {
    const host = useHost({ listenWaitMs: 10_000, rateLimit: 0 });
    const { hook, openHook, claudeTool, send, sessions, status, endSessions } = agentKit(host);
    afterEach(() => endSessions());

    it("forgets current sessions, Claude tool bindings and pi processes but keeps profiles and unread mail", async () => {
        const s = ids();
        const claude = s("claude");
        const pi = s("pi");
        const toolUseId = s("call");
        const claudePeers = () => host.callTool<{ self: Profile }>("peers", {}, null, { client: "claude", toolUseId });
        const piPeers = (pid: number) => host.callTool<{ self: Profile }>("peers", {}, null, {
            client: "pi", clientPids: [pid], machine: TEST_MACHINE
        });
        await hook("claude", "UserPromptSubmit", claude);
        expect((await claudeTool(claude, "set_profile", { note: "reviewer" })).status).toBe(200);
        await hook("claude", "PreToolUse", claude, { tool_name: "mcp__n2n-nexus__peers", tool_use_id: toolUseId });
        await hook("pi", "SessionStart", pi, { client_pid: 4242 });
        expect((await claudePeers()).payload.result?.self.id).toBe(`claude:${claude}`);
        expect((await piPeers(4242)).payload.result?.self.id).toBe(`pi:${pi}`);
        await hook("codex", "SessionStart", s("sender"));
        const messageId = await send(s("sender"), `claude:${claude}`, "keep this message");
        expect(await sessions()).toHaveLength(3);

        await host.restart();
        const health = await host.request<{ sessions: { online: number } }>("GET", "/health");
        expect(health.payload.sessions.online).toBe(0);
        expect(await sessions()).toEqual([]);
        expect((await claudePeers()).status).toBe(400);
        expect((await piPeers(4242)).status).toBe(400);

        // Even after the same sessions return, their old bindings must not work.
        await hook("claude", "SessionStart", claude);
        await hook("pi", "SessionStart", pi, { client_pid: 4243 });
        expect((await claudePeers()).status).toBe(400);
        expect((await piPeers(4242)).status).toBe(400);
        expect((await piPeers(4243)).payload.result?.self.id).toBe(`pi:${pi}`);
        const peers = await claudeTool<{ self: Profile }>(claude, "peers");
        expect(peers.payload.result?.self).toMatchObject({ id: `claude:${claude}`, note: "reviewer" });
        const inbox = await claudeTool<{ messages: { messageId: string }[] }>(claude, "read");
        expect(inbox.payload.result?.messages.map(m => m.messageId)).toEqual([messageId]);
    });

    it("keeps silent sessions offline until surviving clients reconnect", async () => {
        const s = ids();
        await host.setClock(Date.now() - HOOK.timing.staleSessionMs - 60_000);
        for (const id of ["a", "b", "gone", "ended"]) {
            await hook("codex", "SessionStart", s(id));
        }
        await hook("claude", "UserPromptSubmit", s("working-gone"));
        await hook("codex", "SessionEnd", s("ended"));
        await hook("codex", "Stop", s("a"));
        await hook("codex", "Stop", s("b"));

        // The running host still distinguishes SessionEnd from expiry while working.
        await host.setClock(null);
        expect(await status(`claude:${s("working-gone")}`)).toBe("offline");
        expect(await hook("codex", BACKGROUND_WAIT_EVENT, s("ended"))).toEqual({ offline: true });
        expect(await hook("claude", BACKGROUND_WAIT_EVENT, s("working-gone"))).toBeNull();

        // Restart on the same database with the real clock, after the stale limit.
        await host.restart();
        const health = await host.request<{ sessions: { online: number } }>("GET", "/health");
        expect(health.status).toBe(200);
        expect(health.payload.sessions.online).toBe(0);
        expect(await sessions()).toEqual([]);

        const first = openHook("codex", BACKGROUND_WAIT_EVENT, s("a"));
        await until(async () => await status(`codex:${s("a")}`) === "listening");
        // Only a fresh wait restores reachability after the next restart.
        await host.restart();
        expect((await first.response).payload.output).toEqual({ timeout: true });
        expect(await sessions()).toEqual([]);
        const second = openHook("codex", BACKGROUND_WAIT_EVENT, s("b"));
        await until(async () => await status(`codex:${s("b")}`) === "listening");
        await hook("codex", "SessionStart", s("sender"));
        await send(s("sender"), `codex:${s("b")}`, "delivered after restart");
        expect((await second.response).payload.output?.dispatchId).toBeTruthy();
        expect(context(await hook("codex", "UserPromptSubmit", s("b")))).toContain("delivered after restart");

        expect(await status(`codex:${s("gone")}`)).toBe("offline");
        expect(await status(`codex:${s("ended")}`)).toBe("offline");
        expect(await status(`claude:${s("working-gone")}`)).toBe("offline");
    });
});

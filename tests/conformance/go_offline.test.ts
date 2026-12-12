// go_offline: the conversation leaves peers at the end of its turn, its background wait is told it
// went offline, and any later activity brings it back.
import { describe, expect, it } from "vitest";
import { useHost } from "./harness.js";
import { TEST_MACHINE } from "./agents.js";

const host = useHost({ rateLimit: 0 });

const hook = (input: Record<string, unknown>) => host.request<{ output: unknown }>("POST", "/api/hook", { client: "codex", input: { cwd: "/work", machine: TEST_MACHINE, ...input } });
const listed = async () => {
    const res = await host.callTool<{ peers: { id: string }[] }>("peers", {}, "go-offline", { client: "codex", sessionId: "watcher" });
    return res.payload.result!.peers.map((p) => p.id);
};

describe("go_offline", () => {
    it("ends the session at its Stop, tells its background wait, and the next prompt brings it back", async () => {
        for (const session of ["watcher", "g"]) expect((await hook({ hook_event_name: "SessionStart", session_id: session })).status).toBe(200);
        await hook({ hook_event_name: "UserPromptSubmit", session_id: "g" });
        const res = await host.callTool("go_offline", {}, "go-offline", { client: "codex", sessionId: "g" });
        expect(res.payload).toEqual({ ok: true, result: { offlineAtTurnEnd: true } });
        await hook({ hook_event_name: "PostToolUse", session_id: "g" });
        expect(await listed()).toContain("codex:g");

        const stop = await hook({ hook_event_name: "Stop", session_id: "g", stop_hook_active: false });
        expect(stop.payload).toEqual({ output: null });
        expect(await listed()).not.toContain("codex:g");
        const wait = await host.request("POST", "/api/hook", { client: "codex", input: { hook_event_name: "BackgroundWait", session_id: "g" } });
        expect(wait.payload).toEqual({ output: { offline: true } });

        await hook({ hook_event_name: "UserPromptSubmit", session_id: "g" });
        expect(await listed()).toContain("codex:g");
    });
});

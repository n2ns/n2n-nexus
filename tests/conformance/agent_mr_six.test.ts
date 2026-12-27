// Mr Six calls the host itself, without the adapter and its hooks: it registers and stays online
// with hook events, names its session in the caller of its tool calls, and hands out tasks.
import { afterEach, describe, expect, it } from "vitest";
import { useHost } from "./harness.js";
import { agentKit, ids } from "./agents.js";

const host = useHost({ rateLimit: 0 });
const { hook, hookRaw, codexTool, profile, status, endSessions } = agentKit(host);
afterEach(() => endSessions());

describe("Mr Six", () => {
    it("is listening while it runs, assigns a task, gets the report and leaves", async () => {
        const s = ids();
        const [six, one] = [s("six"), s("one")];
        const call = <T>(tool: string, args: Record<string, unknown> = {}) => host.callTool<T>(tool, args, undefined, { client: "mr-six", sessionId: six });
        expect((await call("peers")).status).toBe(400);

        const run = { monitor_id: "run-1", title: "老六", cwd: "" };
        expect(await hook("mr-six", "SessionStart", six, run)).toMatchObject({ nexusMonitor: true });
        expect(await hook("mr-six", "SessionPulse", six, run)).toEqual({ active: true });
        expect(await profile(`mr-six:${six}`)).toMatchObject({ client: "mr-six", title: "老六", status: "listening" });

        await hook("codex", "SessionStart", one, { title: "一号" });
        const listed = await call<{ self: unknown; peers: unknown[] }>("peers");
        expect(listed.status, listed.body).toBe(200);
        expect(listed.payload.result!.self).toMatchObject({ id: `mr-six:${six}`, title: "老六" });
        expect(listed.payload.result!.peers).toContainEqual(expect.objectContaining({ id: `codex:${one}`, title: "一号" }));

        const assigned = await call<{ taskId: string; dispatchId: string }>("assign_task", { to: `codex:${one}`, brief: "look it up" });
        expect(assigned.status, assigned.body).toBe(200);
        const { taskId, dispatchId } = assigned.payload.result!;
        expect((await codexTool(one, "report_task", { taskId, dispatchId, expectedRevision: 0, status: "completed", report: "found it" })).status).toBe(200);
        const task = await call<{ status: string; dispatch: { report: string } }>("get_task", { taskId });
        expect(task.payload.result).toMatchObject({ status: "completed", dispatch: { report: "found it" } });
        const read = await call<{ messages: { text: string }[] }>("read");
        expect(read.payload.result!.messages[0].text).toContain("found it");

        // Only the one who assigned a task can cancel it.
        const second = await call<{ taskId: string }>("assign_task", { to: `codex:${one}`, brief: "and this" });
        const open = second.payload.result!.taskId;
        expect((await codexTool(one, "cancel_task", { taskId: open })).status).toBe(400);
        expect((await call("cancel_task", { taskId: open })).status).toBe(200);

        await hook("mr-six", "SessionEnd", six, run);
        expect(await status(`mr-six:${six}`)).toBe("offline");
        expect(await hook("mr-six", "SessionPulse", six, run)).toEqual({ active: false });
    });

    it("needs a session id in the caller, and other unknown clients stay refused", async () => {
        expect((await host.callTool("peers", {}, undefined, { client: "mr-six", sessionId: "" })).status).toBe(400);
        expect((await hookRaw("other" as "mr-six", "SessionStart", "x")).status).toBe(400);
    });
});

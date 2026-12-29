// Mr Six calls the host itself, without the adapter and its hooks: it registers and stays online
// with hook events, names its session in the caller of its tool calls, and hands out tasks.
// A task of its built-in worker is a session too, with the hooks and the adapter that
// `n2n-nexus install mr-six` sets up: it has turns like any conversation, and no pulse.
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { BACKGROUND_WAIT_EVENT, agentKit, context, ids } from "./agents.js";

const host = useHost({ rateLimit: 0 });
const { hook, hookRaw, openHook, codexTool, send, profile, status, endSessions } = agentKit(host);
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

    it("has a session for each task of its worker, which works, waits and is woken like a conversation, beside the program's own", async () => {
        const s = ids();
        const [six, task, one] = [s("six"), s("task"), s("one")];
        const run = { monitor_id: "run-1", title: "老六", cwd: "" };
        await hook("mr-six", "SessionStart", six, run);
        await hook("mr-six", "SessionPulse", six, run);
        await hook("codex", "SessionStart", one);

        // No monitor is offered, so the host asks for no pulse and never takes one for the task's presence.
        const started = await hook("mr-six", "SessionStart", task, { source: "startup" });
        expect(started).not.toHaveProperty("nexusMonitor");
        expect(context(started)).toContain(`(mr-six:${task})`);
        expect(await status(`mr-six:${task}`)).toBe("idle");
        await hook("mr-six", "UserPromptSubmit", task, { title: "查天气" });
        expect(await profile(`mr-six:${task}`)).toMatchObject({ status: "working", title: "查天气" });
        const self = await host.callTool<{ self: { id: string } }>("peers", {}, undefined, { client: "mr-six", sessionId: task });
        expect(self.payload.result!.self.id).toBe(`mr-six:${task}`);

        // A message during the work comes with the next tool result, one at the end holds the Stop once.
        await send(one, `mr-six:${task}`, "first");
        expect(context(await hook("mr-six", "PostToolUse", task, { tool_name: "mcp__mail__send", tool_use_id: "1" }))).toContain("first");
        expect(await hook("mr-six", "Stop", task, { stop_hook_active: false })).toMatchObject({ decision: "block" });
        expect(await hook("mr-six", "Stop", task, { stop_hook_active: true })).toBeNull();
        expect(await status(`mr-six:${task}`)).toBe("idle");

        // The wait of its Stop hook makes it listening; a message wakes that wait, and the program's session gets none of it.
        const wait = openHook("mr-six", BACKGROUND_WAIT_EVENT, task);
        await until(async () => (await status(`mr-six:${task}`)) === "listening");
        const second = await send(one, `mr-six:${task}`, "second");
        expect((await wait.response).payload.output).toMatchObject({ wake: expect.stringContaining("second"), messageIds: [second] });
        expect(await status(`mr-six:${task}`)).toBe("working");
        const read = await host.callTool<{ messages: unknown[] }>("read", {}, undefined, { client: "mr-six", sessionId: six });
        expect(read.payload.result!.messages).toEqual([]);

        await hook("mr-six", "SessionEnd", task, { reason: "other" });
        expect(await status(`mr-six:${task}`)).toBe("offline");
        expect(await status(`mr-six:${six}`)).toBe("listening");
    });

    it("needs a session id in the caller, and other unknown clients stay refused", async () => {
        expect((await host.callTool("peers", {}, undefined, { client: "mr-six", sessionId: "" })).status).toBe(400);
        expect((await hookRaw("other" as "mr-six", "SessionStart", "x")).status).toBe(400);
    });
});

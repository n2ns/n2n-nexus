// A program the host has never heard of calls it itself, without hooks and the npm adapter: one
// link (GET /api/link) under a client name of its own, as docs/TOOLS_REFERENCE.md describes it.
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { closeLinks, openLink } from "./link.js";
import { BACKGROUND_WAIT_EVENT, TEST_MACHINE, WAKE_RESULT_EVENT, agentKit, context, ids, type HookOutput } from "./agents.js";

const host = useHost({ rateLimit: 0 });
const { hook, hookRaw, codexTool, send, profile, status, endSessions } = agentKit(host);
afterEach(async () => {
    closeLinks();
    await endSessions();
});

type Item = { id: string; text: string; report?: object; assignment?: { taskId: string; dispatchId: string; revision: number; brief: string } };
type Answer = { output?: HookOutput & { messageIds?: string[]; messages?: Item[] }; result?: Record<string, unknown> };

async function connect(client: string, sessionId: string) {
    const link = await openLink(host);
    const event = async (name: string, extra: object = {}) =>
        (await link.ask<Answer>({ hook: { client, input: { hook_event_name: name, session_id: sessionId, cwd: "", machine: TEST_MACHINE, ...extra } } })).body.output;
    return {
        event, close: link.close,
        call: (tool: string, args: object = {}) => link.ask<Answer>({ call: { tool, args, caller: { client, sessionId } } }),
        /** Wait for the next wake, confirm it and return it. */
        next: async () => {
            const wake = (await event(BACKGROUND_WAIT_EVENT))!;
            await event(WAKE_RESULT_EVENT, { dispatch_id: wake.dispatchId, ok: true });
            return wake;
        },
        done: () => event("Stop", { stop_hook_active: true })
    };
}

describe("a direct client", () => {
    it("registers, listens, exchanges messages, assigns work and takes work", async () => {
        const s = ids();
        const [main, one] = [s("main"), s("one")];
        const app = await connect("acme-bot", main);
        expect((await app.call("peers")).status).toBe(400);
        await hook("codex", "SessionStart", one, { title: "One" });
        expect(context((await app.event("SessionStart", { title: "Acme" }))!)).toContain(`(acme-bot:${main})`);
        expect(await profile(`acme-bot:${main}`)).toMatchObject({ client: "acme-bot", title: "Acme", status: "idle" });

        // It listens while its wait is open, and a message wakes that wait.
        let wake = app.next();
        await until(async () => (await status(`acme-bot:${main}`)) === "listening");
        const question = await send(one, `acme-bot:${main}`, "are you there?");
        expect(await wake).toMatchObject({ wake: expect.stringContaining("are you there?"), messageIds: [question] });
        expect(await status(`acme-bot:${main}`)).toBe("working");
        expect((await app.call("reply", { messageId: question, text: "yes", expectsReply: false })).status).toBe(200);
        expect(JSON.stringify((await codexTool<object>(one, "read")).payload.result)).toContain("yes");
        await app.done();

        // It takes a task and reports its result.
        wake = app.next();
        const { taskId, dispatchId } = (await codexTool<{ taskId: string; dispatchId: string }>(one, "assign_task", { to: `acme-bot:${main}`, brief: "count the files" })).payload.result!;
        expect((await wake).messages![0].assignment).toEqual({ taskId, dispatchId, revision: 0, brief: "count the files" });
        const mine = (await app.call("list_tasks", { assigneeId: `acme-bot:${main}`, status: "pending" })).body.result as { tasks: { id: string }[] };
        expect(mine.tasks.map((task) => task.id)).toEqual([taskId]);
        expect((await app.call("report_task", { taskId, dispatchId, expectedRevision: 0, status: "accepted", report: "started" })).status).toBe(200);
        expect((await app.call("report_task", { taskId, dispatchId, expectedRevision: 1, status: "completed", report: "42" })).status).toBe(200);
        expect((await codexTool(one, "get_task", { taskId })).payload.result).toMatchObject({ status: "completed", dispatch: { report: "42" } });
        await app.done();

        // It assigns a task and is woken with the report.
        wake = app.next();
        const given = (await app.call("assign_task", { to: `codex:${one}`, brief: "look it up" })).body.result as { taskId: string; dispatchId: string };
        expect((await codexTool(one, "report_task", { taskId: given.taskId, dispatchId: given.dispatchId, expectedRevision: 0, status: "completed", report: "found it" })).status).toBe(200);
        expect((await wake).messages![0].report).toEqual({ taskId: given.taskId, dispatchId: given.dispatchId, status: "completed", text: "found it", resultUri: "" });

        await app.event("SessionEnd");
        expect(await status(`acme-bot:${main}`)).toBe("offline");
    });

    it("has a minute to come back after its link, also while it works", async () => {
        const main = ids()("main");
        const app = await connect("acme-bot", main);
        await app.event("SessionStart");
        await app.event("UserPromptSubmit");
        const now = Date.now();
        await host.setClock(now);
        try {
            await app.close();
            await host.setClock(now + 50_000);
            expect(await status(`acme-bot:${main}`)).toBe("working");
            await host.setClock(now + 61_000);
            expect(await status(`acme-bot:${main}`)).toBe("offline");
        } finally {
            await host.setClock(null);
        }
    });

    it("needs a well-formed name of its own", async () => {
        const main = ids()("main");
        expect((await hookRaw("Acme Bot", "SessionStart", main)).status).toBe(400);
        const link = await openLink(host);
        const input = { hook_event_name: "SessionStart", session_id: main, cwd: "", machine: TEST_MACHINE };
        expect(await link.ask({ hook: { client: "codex", input } })).toMatchObject({ status: 400, body: { error: expect.stringContaining("a client name of its own") } });
        expect((await link.ask({ call: { tool: "peers", args: {}, caller: { client: "codex", sessionId: main } } })).status).toBe(400);
    });
});

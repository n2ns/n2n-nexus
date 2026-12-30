// Task tools: create, get, list, cancel, update_task (Go), and TTL expiry at host start.
import { describe, expect, it } from "vitest";
import { HOOK, sleep, until, useHost } from "./harness.js";
import { agentKit, BACKGROUND_WAIT_EVENT, TEST_MACHINE, WAKE_RESULT_EVENT } from "./agents.js";
import { closeLinks, openLink } from "./link.js";

type Task = {
    id: string; status: string; progress: number; source_meeting_id: string | null; metadata: Record<string, unknown>;
    result_uri: string | null; error_message: string | null; created_at: string; updated_at: string; ttl: number | null;
};

const host = useHost({ listenWaitMs: 60_000, rateLimit: 0 });
const create = async (args: Record<string, unknown> = {}) => {
    const res = await host.callTool<{ task_id: string; status: string; task: Task }>("create_task", args);
    expect(res.status, res.body).toBe(200);
    return res.payload.result!;
};
const get = async (taskId: string) => (await host.callTool<Task>("get_task", { taskId })).payload.result;

describe("task tools", () => {
    it("creates pending tasks with metadata and lists them", async () => {
        const meetingId = (await host.callTool<{ meetingId: string }>("start_meeting", { topic: "Tasks", seat: "none" }, "ide-a")).payload.result!.meetingId;
        const created = await create({ metadata: { kind: "demo" }, source_meeting_id: meetingId, ttl: 60_000 });
        await host.endMeeting({ meetingId }, "ide-a");
        expect(created).toMatchObject({ status: "pending", message: "Task created." });
        expect(created.task).toMatchObject({
            id: created.task_id, status: "pending", progress: 0, source_meeting_id: meetingId, metadata: { kind: "demo" },
            result_uri: null, error_message: null, ttl: 60_000
        });
        expect(await get(created.task_id)).toEqual(created.task);

        const pending = await host.callTool<{ count: number; tasks: Task[] }>("list_tasks", { status: "pending" });
        expect(pending.payload.result?.tasks.map((t) => t.id)).toContain(created.task_id);
        const missing = await host.callTool("get_task", { taskId: "missing" });
        expect(missing.status).toBe(400);
        expect(missing.payload.error).toContain("not found");
    });

    it("cancels only pending or running tasks", async () => {
        const task = await create({ metadata: { kind: "demo" } });
        expect((await host.callTool("cancel_task", { taskId: task.task_id })).status).toBe(200);
        expect((await get(task.task_id))?.status).toBe("cancelled");
        expect((await host.callTool("cancel_task", { taskId: task.task_id })).status).toBe(400);
        expect((await host.callTool("cancel_task", { taskId: "missing" })).status).toBe(400);
    });

    it("marks tasks past their TTL as failed when the host starts", async () => {
        const overdue = await create({ ttl: 1000 });
        const fresh = await create({ ttl: 60 * 60 * 1000 });
        const noTtl = await create();
        await sleep(1100);
        await host.restart();
        expect(await get(overdue.task_id)).toMatchObject({ status: "failed", error_message: "TTL expired" });
        expect((await get(fresh.task_id))?.status).toBe("pending");
        expect((await get(noTtl.task_id))?.status).toBe("pending");
    });

    it("update_task changes status, progress, result_uri, error_message and metadata and returns the task", async () => {
        const task = await create({ metadata: { kind: "demo" } });
        const running = await host.callTool<Task>("update_task", { taskId: task.task_id, status: "running", progress: 0.25 });
        expect(running.status, running.body).toBe(200);
        expect(running.payload.result).toMatchObject({ id: task.task_id, status: "running", progress: 0.25, metadata: { kind: "demo" } });

        const done = await host.callTool<Task>("update_task", {
            taskId: task.task_id, status: "completed", progress: 1, result_uri: "file:///out.txt", metadata: { kind: "done" }
        });
        expect(done.payload.result).toMatchObject({ status: "completed", progress: 1, result_uri: "file:///out.txt", metadata: { kind: "done" } });
        expect(await get(task.task_id)).toEqual(done.payload.result);

        const failed = await create();
        const err = await host.callTool<Task>("update_task", { taskId: failed.task_id, status: "failed", error_message: "boom" });
        expect(err.payload.result).toMatchObject({ status: "failed", error_message: "boom" });
    });

    it("update_task validates progress 0..1 and refuses unknown tasks", async () => {
        const task = await create();
        for (const progress of [-0.1, 1.5, 7]) {
            const res = await host.callTool("update_task", { taskId: task.task_id, progress });
            expect(res.status, String(progress)).toBe(400);
        }
        expect((await host.callTool("update_task", { taskId: task.task_id, status: "done" })).status).toBe(400);
        expect((await host.callTool("update_task", { progress: 0.5 })).status).toBe(400);
        const missing = await host.callTool("update_task", { taskId: "missing", progress: 0.5 });
        expect(missing.status).toBe(400);
        expect(missing.payload.error).toContain("not found");
        expect((await get(task.task_id))?.progress).toBe(0);
    });

    it("creates one task for a requestId, however often and wherever the conversation sends it", async () => {
        const { hook, codexTool, endSessions } = agentKit(host);
        try {
            for (const id of ["request-sender", "request-other", "request-assignee"]) await hook("codex", "SessionStart", id);
            const args = { to: "codex:request-assignee", brief: "Open the folder", project: "requests", requestId: "4f7c" };
            type Assignment = { taskId: string; dispatchId: string; messageId: string };
            const assign = async (session: string, extra: object = {}) => {
                const res = await codexTool<Assignment>(session, "assign_task", { ...args, ...extra });
                expect(res.status, res.body).toBe(200);
                return res.payload.result!;
            };
            const together = await Promise.all(Array.from({ length: 8 }, () => assign("request-sender")));
            for (const receipt of together) expect(receipt).toEqual(together[0]);
            await host.restart();
            expect(await assign("request-sender")).toMatchObject({ taskId: together[0].taskId, dispatchId: together[0].dispatchId, messageId: together[0].messageId });
            expect((await codexTool("request-sender", "list_tasks", { project: "requests" })).payload.result).toMatchObject({ count: 1 });

            const others = [await assign("request-sender", { requestId: "4f7d" }), await assign("request-other")];
            expect(new Set([together[0], ...others].map((r) => r.taskId)).size).toBe(3);
            expect((await codexTool("request-sender", "assign_task", { ...args, taskId: together[0].taskId })).status).toBe(400);

            // A direct client sends it over HTTP or its link.
            await hook("acme-bot", "SessionStart", "request-bot");
            const caller = { client: "acme-bot", sessionId: "request-bot" } as const;
            const posted = await host.callTool<Assignment>("assign_task", args, "bot", caller);
            const link = await openLink(host);
            const linked = await link.ask<{ result: Assignment }>({ call: { tool: "assign_task", args, caller } });
            expect(linked.body.result.taskId).toBe(posted.payload.result!.taskId);
        } finally {
            closeLinks();
            await endSessions();
        }
    });

    it("hands off work across clients, tracks a reassignment and sends only current reports", async () => {
        const { hook, openHook, status, codexTool, claudeTool, endSessions } = agentKit(host);
        const sender = "task-sender";
        const assignee = "task-assignee";
        const replacement = "task-replacement";
        const assigneeId = `claude:${assignee}`;
        const replacementId = `codex:${replacement}`;
        try {
            await hook("codex", "SessionStart", sender);
            await hook("codex", "SessionStart", replacement, { machine: { ...TEST_MACHINE, hostname: "remote" } });
            await hook("claude", "SessionStart", assignee);
            await hook("claude", "Stop", assignee, { stop_hook_active: false });
            const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, assignee);
            await until(async () => await status(assigneeId) === "listening");

            const { task_id: taskId } = await create({ project: "evisaflow" });
            const args = { taskId, to: assigneeId, brief: "Check the App dropdown and record the evidence" };
            type Assignment = { dispatchId: string; messageId: string };
            const first = await codexTool<Assignment>(sender, "assign_task", args);
            expect(first.status, first.body).toBe(200);
            const { dispatchId } = first.payload.result!;
            const assigned = (await waiting.response).payload.output?.wake;
            expect(assigned).toContain(args.brief);
            expect(assigned).toContain(dispatchId);
            // The assignment says how to report it, not that it needs no reply.
            expect(assigned).toContain(`dispatch ${dispatchId}, revision 0.`);
            expect(assigned).toContain(HOOK.texts.taskAssignmentNote);
            expect(assigned).not.toContain(HOOK.texts.noReplyMark);
            // The receipt names the recipient as it was then: listening, so no note.
            expect(first.payload.result).toMatchObject({ to: { id: assigneeId, status: "listening" } });
            expect(first.payload.result).not.toHaveProperty("note");
            const { to: _to, ...firstIds } = first.payload.result as Assignment & { to: unknown };
            expect((await codexTool<Assignment>(sender, "assign_task", args)).payload.result).toMatchObject(firstIds);

            const report = (stage: string, text: string, expectedRevision: number) => ({ taskId, dispatchId, status: stage, report: text, expectedRevision });
            expect((await codexTool(replacement, "report_task", report("completed", "Not mine", 0))).status).toBe(400);
            expect((await claudeTool(assignee, "report_task", report("accepted", "Checking", 0))).payload.result).toMatchObject({ applied: true });
            const blockedReport = report("blocked", "Waiting for a device", 1);
            expect((await claudeTool(assignee, "report_task", blockedReport)).payload.result).toMatchObject({ applied: true });
            const blocked = await codexTool(sender, "list_tasks", { project: "evisaflow", assigneeId, dispatchStatus: "blocked" });
            expect(blocked.payload.result).toMatchObject({ count: 1, tasks: [
                { id: taskId, status: "running", dispatch: { id: dispatchId, report: "Waiting for a device" } }
            ] });
            expect((await codexTool(sender, "list_tasks", { project: "other", assigneeId })).payload.result).toEqual({ count: 0, tasks: [] });
            expect((await claudeTool(assignee, "report_task", report("accepted", "Device available", 2))).payload.result).toMatchObject({ applied: true });
            expect((await codexTool(sender, "list_tasks", { project: "evisaflow", dispatchStatus: "blocked" })).payload.result).toEqual({ count: 0, tasks: [] });
            expect((await claudeTool(assignee, "report_task", blockedReport)).status).toBe(400);

            const reassign = { ...args, to: replacementId, expectedDispatchId: dispatchId };
            expect((await codexTool(replacement, "assign_task", { ...reassign, to: assigneeId })).status).toBe(400);
            const second = await codexTool<Assignment>(sender, "assign_task", reassign);
            expect(second.status, second.body).toBe(200);
            const secondID = second.payload.result!.dispatchId;
            expect(secondID).not.toBe(dispatchId);
            expect((await codexTool<Assignment>(sender, "assign_task", reassign)).payload.result).toMatchObject({ dispatchId: secondID });
            expect((await codexTool(sender, "assign_task", { ...args, expectedDispatchId: dispatchId })).status).toBe(400);
            expect((await codexTool(sender, "update_task", { taskId, status: "completed" })).status).toBe(400);
            expect((await codexTool(replacement, "cancel_task", { taskId })).status).toBe(400);

            expect((await claudeTool(assignee, "report_task", report("completed", "Late result", 3))).payload.result).toMatchObject({ applied: false });
            expect(await get(taskId)).toMatchObject({ status: "pending", dispatch: { id: secondID, assigneeId: replacementId } });
            const completed = { ...report("completed", "Verified on the device", 0), dispatchId: secondID, result_uri: "file:///checks/app.md" };
            const result = await codexTool(replacement, "report_task", completed);
            expect(result.status, result.body).toBe(200);
            expect(result.payload.result).toMatchObject({ applied: true });
            expect((await codexTool(replacement, "report_task", completed)).payload.result).toEqual(result.payload.result);
            const taskResult = await get(taskId);
            expect(taskResult).toMatchObject({
                status: "completed", progress: 1, result_uri: completed.result_uri,
                dispatch: { id: secondID, status: "completed", report: completed.report },
                dispatches: [{ id: secondID }, { id: dispatchId, status: "completed", report: "Late result" }]
            });
            const inbox = await codexTool<{ messages: { text: string }[] }>(sender, "read");
            const texts = inbox.payload.result!.messages.map(({ text }) => text);
            // Accepting only updates the task: the owner gets the blocked and final reports.
            expect(texts).toHaveLength(2);
            expect(texts[0]).toContain("Waiting for a device");
            expect(texts[1]).toContain(completed.result_uri);

            await host.restart();
            expect(await get(taskId)).toEqual(taskResult);
        } finally {
            await endSessions();
        }
    });

    it("expires unstarted assignments and preserves receipts for reports finished before the deadline", async () => {
        const { hook, codexTool, endSessions } = agentKit(host);
        const now = Date.now();
        try {
            await host.setClock(now);
            await hook("codex", "SessionStart", "expired-owner");
            await hook("codex", "SessionStart", "expired-assignee");
            const { task_id: taskId } = await create({ ttl: 100, project: "expiring" });
            const sent = await codexTool("expired-owner", "assign_task", { taskId, to: "codex:expired-assignee", brief: "Expired brief" });
            expect(sent.status, sent.body).toBe(200);
            const done = await create({ ttl: 100, project: "expiring" });
            const dispatched = await codexTool<{ dispatchId: string }>("expired-owner", "assign_task", {
                taskId: done.task_id, to: "codex:expired-assignee", brief: "Finish before expiry"
            });
            expect(dispatched.status, dispatched.body).toBe(200);
            const report = {
                taskId: done.task_id, dispatchId: dispatched.payload.result!.dispatchId, expectedRevision: 0, status: "completed", report: "Finished in time"
            };
            const original = await codexTool("expired-assignee", "report_task", report);
            expect(original.payload.result).toMatchObject({ applied: true, revision: 1 });
            await host.setClock(now + 100);
            const reads = await codexTool("expired-assignee", "read");
            expect(reads.payload.result).toMatchObject({ messages: [] });
            expect(await get(taskId)).toMatchObject({ status: "failed", error_message: "TTL expired" });
            const expired = await host.callTool("list_tasks", { project: "expiring", status: "failed" });
            expect(expired.payload.result).toMatchObject({ count: 1, tasks: [{ id: taskId, status: "failed" }] });
            expect((await codexTool("expired-assignee", "report_task", report)).payload.result).toEqual(original.payload.result);
            const cleanup = await host.callTool("host_maintenance", { action: "cleanup", dryRun: true });
            expect(cleanup.payload.result).toMatchObject({ cleanup: { counts: { tasksExpired: 1 } } });
        } finally {
            await host.setClock(null);
            await endSessions();
        }
    });

    it.each(["cancel", "reassign"])("keeps a revoked assignment out of the inbox after a failed wake (%s)", async (action) => {
        const { hook, openHook, status, codexTool, antigravityTool, endSessions } = agentKit(host);
        const agent = `recipient-${action}`;
        const owner = `owner-${action}`;
        try {
            await hook("codex", "SessionStart", owner);
            await hook("antigravity", "SessionStart", agent);
            const waiting = openHook("antigravity", BACKGROUND_WAIT_EVENT, agent);
            await until(async () => await status(`antigravity:${agent}`) === "listening");
            const { task_id: taskId } = await create();
            const args = { taskId, to: `antigravity:${agent}`, brief: "Check the form" };
            const sent = await codexTool<{ dispatchId: string }>(owner, "assign_task", args);
            expect(sent.status).toBe(200);
            const wake = (await waiting.response).payload.output;
            expect(wake?.wake).toContain(args.brief);
            if (action === "cancel") {
                expect((await codexTool(owner, "cancel_task", { taskId })).status).toBe(200);
            } else {
                await hook("codex", "SessionStart", "replacement");
                expect((await codexTool(owner, "assign_task", {
                    ...args, to: "codex:replacement", expectedDispatchId: sent.payload.result!.dispatchId
                })).status).toBe(200);
            }
            await hook("antigravity", WAKE_RESULT_EVENT, agent, { dispatch_id: wake!.dispatchId, ok: false });
            expect((await antigravityTool(agent, "read")).payload.result).toMatchObject({ messages: [] });
        } finally {
            await endSessions();
        }
    });

    it("lets the creating conversation make the first assignment", async () => {
        const { hook, codexTool, endSessions } = agentKit(host);
        try {
            await hook("codex", "SessionStart", "creator");
            await hook("codex", "SessionStart", "other");
            const created = await codexTool<{ task_id: string }>("creator", "create_task", { project: "owned" });
            expect(created.status, created.body).toBe(200);
            const args = { taskId: created.payload.result!.task_id, brief: "Run the check" };
            expect((await codexTool("other", "assign_task", { ...args, to: "codex:creator" })).status).toBe(400);
            expect((await codexTool("creator", "assign_task", { ...args, to: "codex:other" })).status).toBe(200);
            expect((await codexTool("creator", "cancel_task", { taskId: args.taskId })).status).toBe(200);
            expect((await codexTool("other", "read")).payload.result).toMatchObject({ messages: [] });
        } finally {
            await endSessions();
        }
    });
});

// Every tool's result satisfies its output schema in contract/tools.json.
import Ajv from "ajv";
import { describe, expect, it } from "vitest";
import { TOOLS_CONTRACT, useHost } from "./harness.js";
import { TEST_MACHINE } from "./agents.js";
import { png, upload } from "./attachments.js";

const host = useHost({ rateLimit: 0 });
const ajv = new Ajv({ allErrors: true });
const validators = Object.fromEntries(TOOLS_CONTRACT.tools.map((t) => [t.name, ajv.compile(t.outputSchema)]));

const manifest = (id: string, relations: { targetId: string; type: string }[] = []) => ({
    id, name: id, description: "d", techStack: ["ts"], relations,
    repositoryUrl: "", localPath: "/tmp/x", endpoints: [], apiSpec: []
});

describe("tool results", () => {
    it("match each tool's output schema", async () => {
        for (const [client, session] of [["codex", "me"], ["codex", "peer"], ["antigravity", "ag"]]) {
            const hook = await host.request("POST", "/api/hook", { client, input: { hook_event_name: "SessionStart", session_id: session, cwd: "/work", machine: TEST_MACHINE } });
            expect(hook.status).toBe(200);
        }

        const called = new Set<string>();
        // A Codex client: direct-message tools resolve the caller from its session id.
        const call = async (name: string, args: Record<string, unknown> = {}, sessionId = "me") => {
            const res = await host.callTool<Record<string, unknown>>(name, args, "structured", { client: "codex", sessionId });
            expect(res.status, `${name}: ${res.body}`).toBe(200);
            expect(res.payload.ok).toBe(true);
            const result = res.payload.result!;
            const validate = validators[name];
            expect(validate(result), `${name}: ${ajv.errorsText(validate.errors)}\n${JSON.stringify(result)}`).toBe(true);
            expect(result.refused, `${name} refused: ${JSON.stringify(result)}`).toBeUndefined();
            called.add(name);
            return result;
        };
        // A call refused for unread meeting messages: its result is valid too.
        const refused = async (name: string, args: Record<string, unknown>, sessionId: string) => {
            const res = await host.callTool<Record<string, unknown>>(name, args, "structured", { client: "codex", sessionId });
            const result = res.payload.result!;
            const validate = validators[name];
            expect(validate(result), `${name}: ${ajv.errorsText(validate.errors)}\n${JSON.stringify(result)}`).toBe(true);
            expect(result).toMatchObject({ ok: false, refused: true });
        };

        await call("sync_project_assets", { manifest: manifest("web_b"), internalDocs: "# b" });
        await call("sync_project_assets", { manifest: manifest("web_a", [{ targetId: "web_b", type: "dependency" }]), internalDocs: "# a" });
        await call("update_project", { projectId: "web_a", patch: { description: "new" } });
        await call("search_projects", { query: "web" });
        await call("get_global_topology", {});
        await call("get_global_topology", { projectId: "web_a" });
        await call("get_project", { projectId: "web_a" });
        await call("get_project", { projectId: "web_a", includeDocs: false });
        await call("send_file", { attachmentId: (await upload(host, png)).attachmentId, filename: "shot.png" });
        await call("send_message", { message: "global hi", category: "UPDATE" });
        await call("read_messages", { count: 5 });
        await call("read_messages", { latest: true, count: 5 });
        await call("peers");
        await call("peers", {});
        await call("set_profile", { name: "contract-test", note: "checking contracts", title: "Contract test" });
        // An Antigravity session in peers.self, peers.peers[] and set_profile.profile.
        for (const [name, args] of [["peers", {}], ["set_profile", { note: "antigravity" }]] as const) {
            const res = await host.callTool<Record<string, unknown>>(name, args, "structured-ag", { client: "antigravity", sessionId: "ag" });
            expect(res.status, `${name}: ${res.body}`).toBe(200);
            const validate = validators[name];
            expect(validate(res.payload.result), `${name}: ${ajv.errorsText(validate.errors)}`).toBe(true);
        }
        const listed = await call("peers") as { peers: { id: string; client: string }[] };
        expect(listed.peers).toContainEqual(expect.objectContaining({ id: "antigravity:ag", client: "antigravity" }));
        await call("go_offline", {}, "peer");
        await call("send", { to: "codex:peer", text: "direct hi", notifyWhenIdle: true });
        const inbox = await call("read", {}, "peer") as { messages: { messageId: string }[] };
        await call("reply", { messageId: inbox.messages[0].messageId, text: "direct reply" }, "peer");
        await call("broadcast", { text: "to everyone online" });
        await call("read", {});
        const meeting = await call("start_meeting", { topic: "Plan", seat: "none" });
        await call("send_message", { message: "global while a meeting is active", global: true });
        await call("send_message", { message: "in meeting", category: "DECISION" });
        await call("read_messages", { meetingId: meeting.meetingId, count: 5 });
        await call("host_maintenance", { action: "export", meetingId: meeting.meetingId });
        await call("read_messages", { meetingId: meeting.meetingId, afterId: 0 }, "peer");
        await call("join_meeting", { meetingId: meeting.meetingId, mode: "async", since: "beginning" }, "peer");
        const draft = await call("send_message", { meetingId: meeting.meetingId, message: "the plan", draft: true });
        await refused("send_message", { meetingId: meeting.meetingId, message: "unread" }, "peer");
        await call("send_message", { meetingId: meeting.meetingId, message: "goes through" }, "peer");
        await call("read_messages", { meetingId: meeting.meetingId });
        await call("send_message", { meetingId: meeting.meetingId, message: "more" });
        await refused("stance", { meetingId: meeting.meetingId, messageId: draft.currentProposalId, stance: "object", note: "not yet, see #1" }, "peer");
        await call("stance", { meetingId: meeting.meetingId, messageId: draft.currentProposalId, stance: "object", note: "not yet, see #1" }, "peer");
        await call("read_messages", { meetingId: meeting.meetingId });
        await call("stance", { meetingId: meeting.meetingId, messageId: draft.currentProposalId, stance: "endorse" });
        await call("list_meetings", {});
        // The user's seat: its approval of the draft, a proposed end by another, its end.
        const seated = await call("start_meeting", { topic: "Seated", seat: "user" });
        await call("join_meeting", { meetingId: seated.meetingId, since: "beginning" }, "peer");
        await call("read_messages", { meetingId: seated.meetingId }, "peer");
        const seatDraft = await call("send_message", { meetingId: seated.meetingId, message: "point", draft: true }, "peer");
        await call("read_messages", { meetingId: seated.meetingId });
        const view = await call("list_meetings", { meetingId: seated.meetingId });
        expect(view.meetings).toMatchObject([{ proposal: { text: "point" }, agenda: [{ status: "current" }] }]);
        const decision = {
            meetingId: seated.meetingId, messageId: seatDraft.currentProposalId, expectedSeat: "codex:me",
            stance: "endorse", note: "yes", requestId: "confirmed"
        };
        expect(await call("decide_draft", { ...decision, expectedSeat: "codex:peer" })).toMatchObject({ ok: false, seat: "codex:me" });
        expect(await call("decide_draft", decision)).toMatchObject({ ok: true, resultId: expect.any(Number) });
        await call("list_meetings", {});
        await refused("end_meeting", { meetingId: seated.meetingId, summary: "done" }, "peer");
        const seatedEnd = await call("end_meeting", { meetingId: seated.meetingId });
        expect(seatedEnd).toMatchObject({ ok: false, status: "active", confirmationId: expect.any(String) });
        await call("end_meeting", { meetingId: seated.meetingId, summary: "done", confirmationId: seatedEnd.confirmationId });
        await call("leave_meeting", { meetingId: meeting.meetingId }, "peer");
        const meetingEnd = await call("end_meeting", { meetingId: meeting.meetingId });
        expect(meetingEnd).toMatchObject({ ok: false, status: "active", confirmationId: expect.any(String) });
        await call("end_meeting", { meetingId: meeting.meetingId, summary: "done", confirmationId: meetingEnd.confirmationId });
        await call("archive_meeting", { meetingId: meeting.meetingId });
        await call("reopen_meeting", { meetingId: meeting.meetingId });
        await call("update_global_strategy", { content: "# S" });
        await call("get_global_strategy", {});
        await call("sync_global_doc", { docId: "d1", title: "D1", content: "# d" });
        await call("list_global_docs", {});
        await call("get_global_doc", { docId: "d1" });
        const task = await call("create_task", { metadata: { k: "v" }, ttl: 60000 });
        await call("get_task", { taskId: task.task_id });
        await call("list_tasks", {});
        await call("update_task", { taskId: task.task_id, status: "running", progress: 0.5, result_uri: "file:///r", metadata: { k: "w" } });
        await call("cancel_task", { taskId: task.task_id });
        const sharedTask = await call("create_task", { project: "web_a" });
        const assignment = await call("assign_task", { taskId: sharedTask.task_id, to: "codex:peer", brief: "Check the form" });
        await call("report_task", { taskId: sharedTask.task_id, dispatchId: assignment.dispatchId, expectedRevision: 0, status: "completed", report: "Checked." }, "peer");
        await call("get_task", { taskId: sharedTask.task_id });
        await call("list_tasks", { project: "web_a", assigneeId: "codex:peer", dispatchStatus: "completed" });
        await call("assign_task", { to: "codex:peer", brief: "Check the price list", title: "Price list", project: "web_a", writes: ["prices"] });
        const related = await call("assign_task", { to: "codex:peer", brief: "Check the whole site", project: "web_a" });
        expect(related.related).toMatchObject([{ title: "Price list", writes: ["prices"] }]);
        const handoff = await call("save_handoff", { project: "web_a", topic: "Login form", content: "Next: the button." });
        expect((await call("read_handoff", { project: "web_a" }, "peer")).handoffs).toMatchObject([{ content: "Next: the button.", status: "open" }]);
        await call("save_handoff", { handoffId: handoff.handoffId, status: "taken" }, "peer");
        await call("read_handoff", { handoffId: handoff.handoffId });
        expect((await call("call_user", { whenDone: true })).status).toBe("registered");
        expect((await call("call_user", { question: "Keep the old form?", options: ["Keep it", "Drop it"] })).status).toBe("sent");
        expect((await call("call_user", { check: true })).said).toMatchObject([{ type: "file", text: "shot.png", state: "sent", answered: false }]);
        await call("list_events", { limit: 50 });
        await call("rename_project", { oldId: "web_b", newId: "web_c" });
        await call("host_maintenance", { action: "prune", count: 1 });
        await call("host_maintenance", { action: "clear" });
        await call("host_maintenance", { action: "cleanup", dryRun: true });
        await call("host_maintenance", { action: "cleanup" });
        await call("host_delete_project", { projectId: "web_c" });

        const expected = TOOLS_CONTRACT.tools.map((t) => t.name);
        expect([...called].sort()).toEqual(expected.sort());
    });
});

// POST /api/hook with a short listening wait (LISTEN_MS): session naming, introductions,
// notifications, background waits and listen mode where a wait runs out.
// Waits that must not run out are in agent_listen.test.ts; time travel in agent_clock.test.ts.
import { afterEach, describe, expect, it } from "vitest";
import { HOOK, until, useHost, type ToolReply } from "./harness.js";
import {
    nameOf, BACKGROUND_WAIT_EVENT, COLLABORATION_RULES, MESSAGE_CUT, MESSAGE_END, MESSAGE_TRUST_NOTE, NOTICE_PREFIX, NOTIFY_CLOSING, NO_AGENT_SESSION_ERROR, READ_REST, REPLY_INSTRUCTION, REPLY_TOOL, SESSION_START_CLOSING, STATUS_NOTE, STOP_CLOSING,
    agentKit, context, ids
} from "./agents.js";

const LISTEN_MS = 300;
const PREVIEW_CHARS = HOOK.limits.previewChars;
const NOTIFY_TEXT_CHARS = HOOK.limits.notifyTextChars;

const host = useHost({ listenWaitMs: LISTEN_MS, rateLimit: 0 });
const { hook, openHook, claudeTool, codexTool, send, sessions, profile, status, endSessions } = agentKit(host);
afterEach(() => endSessions());

describe("POST /api/hook: sessions and names", () => {
    it.each(["PostToolUse", "PostToolUseFailure", "PostToolBatch", "Stop", "Interrupt", "StopFailure"])(
        "shows a pending Claude approval in peers until %s", async event => {
            const id = ids()("approval");
            const session = `claude:${id}`;
            await hook("claude", "UserPromptSubmit", id);
            expect(await profile(session)).not.toHaveProperty("waitingForApproval");
            const request = { tool_name: "Bash", tool_input_digest: "a".repeat(64) };
            const tool = { ...request, tool_use_id: "call" };
            await hook("claude", "PreToolUse", id, tool);
            await hook("claude", "PermissionRequest", id, request);
            expect(await profile(session)).toMatchObject({ status: "working", waitingForApproval: true, pendingApprovals: 1 });
            await hook("claude", event, id, event.startsWith("PostToolUse") ? { tool_name: "Bash", tool_use_id: "call" } : {});
            expect((await profile(session))?.pendingApprovals).toBe(0);
            expect(await profile(session)).not.toHaveProperty("waitingForApproval");
        }
    );

    it.each(["Interrupt", "StopFailure"])("ignores late %s from older prompts across compaction", async event => {
        const id = ids()("turn");
        const session = `claude:${id}`;
        const request = { tool_name: "Bash", tool_input_digest: "b".repeat(64) };
        for (const prompt_id of ["a", "b", "c"]) {
            await hook("claude", "UserPromptSubmit", id, { prompt_id });
        }
        await hook("claude", "PreToolUse", id, { ...request, tool_use_id: "call" });
        await hook("claude", "PermissionRequest", id, request);
        await hook("claude", "SessionStart", id, { source: "compact" });
        for (const prompt_id of ["a", "b"]) {
            await hook("claude", event, id, { prompt_id });
            expect(await profile(session)).toMatchObject({ status: "working", pendingApprovals: 1, waitingForApproval: true });
        }
        await hook("claude", event, id, { prompt_id: "c" });
        expect(await profile(session)).toMatchObject({ status: "idle", pendingApprovals: 0 });
    });

    it("tracks approvals across compaction during a working turn", async () => {
        const id = ids()("compact");
        const session = `claude:${id}`;
        const request = { tool_name: "Bash", tool_input_digest: "a".repeat(64) };
        await hook("claude", "UserPromptSubmit", id);
        await hook("claude", "SessionStart", id, { source: "compact" });
        await hook("claude", "PreToolUse", id, { ...request, tool_use_id: "call" });
        await hook("claude", "PermissionRequest", id, request);
        expect(await profile(session)).toMatchObject({ status: "working", pendingApprovals: 1 });
        await hook("claude", "SessionStart", id, { source: "compact" });
        expect(await profile(session)).toMatchObject({ status: "working", pendingApprovals: 1 });
        await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id: "call" });
        expect((await profile(session))?.pendingApprovals).toBe(0);
    });

    it("matches the last in-flight call if its identical sibling already finished", async () => {
        const id = ids()("remaining");
        const session = `claude:${id}`;
        const request = { tool_name: "Bash", tool_input_digest: "b".repeat(64) };
        await hook("claude", "UserPromptSubmit", id);
        for (const tool_use_id of ["first", "second"]) await hook("claude", "PreToolUse", id, { ...request, tool_use_id });
        await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id: "first" });
        await hook("claude", "PermissionRequest", id, request);
        expect((await profile(session))?.pendingApprovals).toBe(1);
        await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id: "second" });
        expect((await profile(session))?.pendingApprovals).toBe(0);
    });

    it("keeps two approvals when one identical start was missed", async () => {
        const id = ids()("missing");
        const session = `claude:${id}`;
        const request = { tool_name: "Bash", tool_input_digest: "c".repeat(64) };
        await hook("claude", "UserPromptSubmit", id);
        await hook("claude", "PreToolUse", id, { ...request, tool_use_id: "one" });
        await hook("claude", "PermissionRequest", id, request);
        await hook("claude", "PermissionRequest", id, request);
        await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id: "one" });
        expect((await profile(session))?.pendingApprovals).toBe(2);
        await hook("claude", "PostToolBatch", id);
        expect((await profile(session))?.pendingApprovals).toBe(0);
    });

    it("counts parallel approvals and resolves only their original tool calls", async () => {
        const id = ids()("parallel");
        const session = `claude:${id}`;
        const request = (key: string) => ({ tool_name: "Bash", tool_input_digest: key.repeat(64) });
        const result = (key: string) => ({ tool_name: "Bash", tool_use_id: key });
        await hook("claude", "UserPromptSubmit", id);
        for (const key of ["a", "b", "c"]) {
            await hook("claude", "PreToolUse", id, { ...request(key), ...result(key) });
        }
        for (const key of ["b", "a"]) await hook("claude", "PermissionRequest", id, request(key));
        await hook("claude", "PostToolUse", id, result("c"));
        expect(await profile(session)).toMatchObject({ pendingApprovals: 2, waitingForApproval: true });
        await hook("claude", "PostToolUseFailure", id, result("a"));
        await hook("claude", "PostToolUse", id, result("a"));
        expect(await profile(session)).toMatchObject({ pendingApprovals: 1, waitingForApproval: true });
        await hook("claude", "PostToolUse", id, result("b"));
        expect((await profile(session))?.pendingApprovals).toBe(0);
        expect(await profile(session)).not.toHaveProperty("waitingForApproval");
    });

    it("keeps identical calls pending until the batch ends, without binding non-Nexus tools", async () => {
        const id = ids()("ambiguous");
        const session = `claude:${id}`;
        const request = { tool_name: "Bash", tool_input_digest: "e".repeat(64) };
        await hook("claude", "UserPromptSubmit", id);
        for (const tool_use_id of ["left", "right"]) await hook("claude", "PreToolUse", id, { ...request, tool_use_id });
        expect((await host.callTool("peers", {}, null, { client: "claude", toolUseId: "left" })).status).toBe(400);
        await hook("claude", "PermissionRequest", id, request);
        for (const tool_use_id of ["right", "left"]) {
            await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id });
            expect((await profile(session))?.pendingApprovals).toBe(1);
        }
        await hook("claude", "PostToolBatch", id);
        expect((await profile(session))?.pendingApprovals).toBe(0);
        await hook("claude", "PreToolUse", id, { ...request, tool_use_id: "fresh" });
        await hook("claude", "PermissionRequest", id, request);
        await hook("claude", "PostToolUse", id, { tool_name: "Bash", tool_use_id: "fresh" });
        expect((await profile(session))?.pendingApprovals).toBe(0);
    });

    it("names a session <client>@<cwd basename>#<the end of its id>, longer when another recorded session has that name", async () => {
        const s = ids();
        await hook("claude", "SessionStart", s("a"));
        await hook("claude", "UserPromptSubmit", s("b"));                       // any event creates the session
        expect(await profile(`claude:${s("a")}`)).toMatchObject({ client: "claude", name: nameOf("claude", "proj", s("a")), cwd: "/work/proj", status: "idle", note: "" });
        expect(await profile(`claude:${s("b")}`)).toMatchObject({ name: nameOf("claude", "proj", s("b")), status: "working" });

        // No cwd: the directory part is "session", cwd is "".
        await hook("codex", "SessionStart", s("x"), { cwd: undefined });
        expect(await profile(`codex:${s("x")}`)).toMatchObject({ name: nameOf("codex", "session", s("x")), cwd: "" });

        // An offline session keeps its name; a new session whose id ends the same takes more of its id.
        const first = `${s("e")}-0000-aaaa1234`, second = `${s("e")}-0000-bbbb1234`;
        await hook("claude", "SessionStart", first);
        await hook("claude", "SessionEnd", first);
        await hook("claude", "SessionStart", second);
        expect((await profile(`claude:${second}`))?.name).toBe(nameOf("claude", "proj", second, 5));
        await hook("claude", "SessionStart", first, { source: "resume" });
        expect((await profile(`claude:${first}`))?.name).toBe(nameOf("claude", "proj", first));
    });

    it("ignores input without a session id, rejects malformed requests and leaves PreToolUse and unknown events without output", async () => {
        const s = ids();
        const before = (await sessions()).map((p) => p.id).sort();
        for (const input of [{ hook_event_name: "SessionStart" }, { hook_event_name: "SessionStart", session_id: "" }, { hook_event_name: "Stop", session_id: 7 }]) {
            const res = await host.request<{ output: unknown }>("POST", "/api/hook", { client: "claude", input });
            expect(res.status).toBe(200);
            expect(res.payload).toEqual({ output: null });
        }
        expect((await sessions()).map((p) => p.id).sort()).toEqual(before);      // no session was created

        const cursor = await host.request<{ ok: boolean; error: string }>("POST", "/api/hook", { client: "cursor", input: { session_id: "a" } });
        expect(cursor.status).toBe(400);
        expect(cursor.payload).toEqual({ ok: false, error: expect.any(String) });
        expect((await host.request("POST", "/api/hook", { client: "claude" })).status).toBe(400);
        expect((await host.request("POST", "/api/hook", { input: { session_id: "a" } })).status).toBe(400);

        await hook("claude", "SessionStart", s("a"));
        expect(await hook("claude", "PreToolUse", s("a"), { tool_name: "mcp__n2n-nexus__peers", tool_use_id: `toolu_x_${s("a")}` })).toBeNull();
        expect(await status(`claude:${s("a")}`)).toBe("idle");                   // PreToolUse does not change the status
        expect(await hook("claude", "UnknownEvent", s("a"))).toBeNull();
    });

    it("takes the conversation title from SessionStart, UserPromptSubmit and Stop, cut to maxTitleChars", async () => {
        const s = ids();
        await hook("claude", "SessionStart", s("a"));
        expect((await profile(`claude:${s("a")}`))?.title).toBe("");
        await hook("claude", "SessionStart", s("a"), { title: "Plan the release" });
        expect((await profile(`claude:${s("a")}`))?.title).toBe("Plan the release");
        await hook("claude", "UserPromptSubmit", s("a"), { title: "Release 2.0" });
        expect((await profile(`claude:${s("a")}`))?.title).toBe("Release 2.0");
        await hook("claude", "Stop", s("a"), { title: "Release 2.1", stop_hook_active: false });
        expect((await profile(`claude:${s("a")}`))?.title).toBe("Release 2.1");

        // Tool-call hooks and empty titles leave it alone.
        await hook("claude", "PostToolUse", s("a"), { title: "from a tool call" });
        await hook("claude", "PreToolUse", s("a"), { title: "from a tool call", tool_name: "mcp__n2n-nexus__peers", tool_use_id: `toolu_t_${s("a")}` });
        await hook("claude", "UserPromptSubmit", s("a"), { title: "" });
        expect((await profile(`claude:${s("a")}`))?.title).toBe("Release 2.1");

        // Cut to maxTitleChars characters (code points), as the client and set_profile count.
        const max = HOOK.limits.maxTitleChars;
        await hook("claude", "UserPromptSubmit", s("a"), { title: `${"t".repeat(max - 1)}\u{1F600}rest` });
        expect((await profile(`claude:${s("a")}`))?.title).toBe(`${"t".repeat(max - 1)}\u{1F600}`);
    });

    it("SessionEnd sets offline and prints nothing", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("a"));
        expect((await codexTool(s("a"), "listen", { on: true })).payload.result).toEqual({ listening: true });
        expect(await hook("codex", "SessionEnd", s("a"), { reason: "exit" })).toBeNull();
        expect(await status(`codex:${s("a")}`)).toBe("offline");
    });
});

describe("POST /api/hook: SessionStart introduction", () => {
    it("tells a new session who it is and which sessions are online, at most five individually", async () => {
        const s = ids();
        const alone = context(await hook("claude", "SessionStart", s("a")));
        expect(alone.startsWith(`${NOTICE_PREFIX} This conversation is ${nameOf("claude", "proj", s("a"))} (claude:${s("a")}) on n2n-nexus`)).toBe(true);
        expect(alone).toContain("No other AI sessions are online.");
        expect(alone).toContain(SESSION_START_CLOSING);

        await hook("codex", "SessionStart", s("b"));
        await codexTool(s("b"), "set_profile", { note: "fixing login" });
        for (const id of ["c", "d", "e", "f", "g"]) await hook("codex", "SessionStart", s(id));
        await hook("codex", "SessionEnd", s("g"));                               // offline sessions are not listed

        const text = context(await hook("claude", "SessionStart", s("h")));
        expect(text).toContain("6 other AI sessions are online:");
        expect(text).toContain(`- ${nameOf("codex", "proj", s("b"))} (box · Linux) (codex:${s("b")}), codex, idle, /work/proj: fixing login`);
        expect(text).not.toContain(`(codex:${s("g")})`);
        expect(text).toContain(`This conversation is ${nameOf("claude", "proj", s("h"))} (claude:${s("h")})`);
        expect(text).not.toContain(`- ${nameOf("claude", "proj", s("h"))} (`);      // not listed among the others
        expect(text).toContain("...and 1 more");
        expect(text.endsWith(`${SESSION_START_CLOSING}\n${COLLABORATION_RULES}`)).toBe(true);
        expect(text).toContain(STATUS_NOTE);
        expect(await status(`claude:${s("h")}`)).toBe("idle");
    });

    it("shows the title of a listed session and of a message's sender after its name", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("a"), { title: "Fix login" });
        const text = context(await hook("claude", "SessionStart", s("b")));
        expect(text).toContain(`- ${nameOf("codex", "proj", s("a"))} (box · Linux) "Fix login" (codex:${s("a")}), codex, idle, /work/proj`);
        await send(s("a"), `claude:${s("b")}`, "hello");
        expect(context(await hook("claude", "UserPromptSubmit", s("b")))).toContain(` from ${nameOf("codex", "proj", s("a"))} (box · Linux) "Fix login" (codex:${s("a")}) at `);
    });

    it("shows the machine a session runs on, as its hooks report it, in peers, the introduction and notifications", async () => {
        const s = ids();
        const machine = { hostname: "mac-host", platform: "darwin", environment: "", utcOffset: 480 };
        await hook("claude", "SessionStart", s("mac"), { machine });
        await hook("codex", "SessionStart", s("win"), { machine: { hostname: "DESKTOP-1", platform: "win32", environment: "", utcOffset: 480 } });
        expect(await profile(`claude:${s("mac")}`)).toMatchObject({ hostname: "mac-host", platform: "darwin", utcOffset: 480, label: "" });

        expect(context(await hook("codex", "SessionStart", s("win")))).toContain(`- ${nameOf("claude", "proj", s("mac"))} (mac-host · macOS) (claude:${s("mac")}), claude, `);
        await claudeTool(s("mac"), "send", { to: `codex:${s("win")}`, text: "hi" });
        expect(context(await hook("codex", "UserPromptSubmit", s("win")))).toContain(` from ${nameOf("claude", "proj", s("mac"))} (mac-host · macOS) (claude:${s("mac")}) at `);

        // A label replaces the hostname wherever the machine is shown.
        const set = await claudeTool<{ profile: { label: string } }>(s("mac"), "set_profile", { label: "mac-air" });
        expect(set.payload.result?.profile.label).toBe("mac-air");
        await claudeTool(s("mac"), "send", { to: `codex:${s("win")}`, text: "again" });
        expect(context(await hook("codex", "UserPromptSubmit", s("win")))).toContain(` from ${nameOf("claude", "proj", s("mac"))} (mac-air · macOS) (claude:${s("mac")}) at `);
    });

    it("refuses a hook event without a valid machine and creates no session for it", async () => {
        const s = ids();
        for (const machine of [undefined, { hostname: "box", platform: "plan9", environment: "", utcOffset: 0 }, { hostname: "box", platform: "linux", environment: "", utcOffset: 5000 }, { hostname: "box", platform: "linux", utcOffset: 0 }, { hostname: "", platform: "linux", environment: "", utcOffset: 0 }]) {
            const res = await host.request<{ error?: string }>("POST", "/api/hook", { client: "codex", input: { hook_event_name: "SessionStart", session_id: s("x"), cwd: "/w", machine } });
            expect(res.status, res.body).toBe(400);
            expect(res.payload.error).toContain("input.machine");
        }
        expect(await profile(`codex:${s("x")}`)).toBeUndefined();
    });
});

describe("POST /api/hook: notifications", () => {
    it("UserPromptSubmit shows unread messages whole, at most five, and keeps them unread", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("sender"));
        await hook("claude", "SessionStart", s("rcv"));
        expect(await hook("claude", "UserPromptSubmit", s("rcv"))).toBeNull();  // nothing to tell

        const long = `${"x".repeat(PREVIEW_CHARS + 50)}\nsecond line`;
        const first = await send(s("sender"), `claude:${s("rcv")}`, long);
        for (let i = 2; i <= 7; i++) await send(s("sender"), `claude:${s("rcv")}`, `message ${i}`);

        const out = await hook("claude", "UserPromptSubmit", s("rcv"));
        expect(out?.hookSpecificOutput?.hookEventName).toBe("UserPromptSubmit");
        const text = context(out);
        expect(text.startsWith(`${NOTICE_PREFIX} 7 unread direct messages:`)).toBe(true);
        expect(text).toContain(`--- Message ${first} from ${nameOf("codex", "proj", s("sender"))} (box · Linux) (codex:${s("sender")}) at `);
        expect(text).toContain(` ---\n${long}\n${MESSAGE_END.replace("%s", first)}\n${REPLY_INSTRUCTION.replace("%s", first)}\n`);
        expect(text).toContain("\nmessage 5\n");
        expect(text).not.toContain("\nmessage 6\n");
        expect(text).toContain("...and 2 more");
        expect(text).toContain(`${MESSAGE_TRUST_NOTE} ${NOTIFY_CLOSING}\n${REPLY_TOOL.replace("%s", "mcp__n2n-nexus__reply")}\n${READ_REST}`);
        expect(await status(`claude:${s("rcv")}`)).toBe("working");

        // Every unread message was marked notified, so a tool call adds nothing.
        expect(await hook("claude", "PostToolUse", s("rcv"))).toBeNull();
        // The next prompt only counts them while they are unread: each was announced in full once.
        const again = context(await hook("claude", "UserPromptSubmit", s("rcv")));
        expect(again).toContain("7 earlier direct message(s) still unread");
        expect(again).not.toContain("\nmessage 2\n");
    });

    it("lists notices alone without the message note", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("watcher"));
        await hook("codex", "SessionStart", s("target"));
        await send(s("watcher"), `codex:${s("target")}`, "ping", true);
        await codexTool(s("target"), "read");
        await hook("codex", "Stop", s("target"));

        const text = context(await hook("codex", "UserPromptSubmit", s("watcher")));
        expect(text).toBe(`${NOTICE_PREFIX} Notices:\n- ${nameOf("codex", "proj", s("target"))} (codex:${s("target")}) finished its turn.`);
        expect(await hook("codex", "UserPromptSubmit", s("watcher"))).toBeNull(); // notices are delivered once
    });

    it("PostToolUse reports only what was not notified yet", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        await send(s("s"), `claude:${s("r")}`, "msg-one");
        const first = await hook("claude", "PostToolUse", s("r"), { tool_use_id: "t1", tool_name: "Bash" });
        expect(first?.hookSpecificOutput?.hookEventName).toBe("PostToolUse");
        expect(context(first)).toContain(`${NOTICE_PREFIX} 1 new direct message:`);
        expect(context(first)).toContain("msg-one");
        expect(await status(`claude:${s("r")}`)).toBe("working");

        expect(await hook("claude", "PostToolUse", s("r"))).toBeNull();

        await send(s("s"), `claude:${s("r")}`, "msg-two");
        const second = context(await hook("claude", "PostToolUse", s("r")));
        expect(second).toContain("msg-two");
        expect(second).not.toContain("msg-one");
    });

    it("Stop blocks once while anything is unread, then lets the turn end", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: false })).toBeNull();
        expect(await status(`claude:${s("r")}`)).toBe("idle");

        await send(s("s"), `claude:${s("r")}`, "please look");
        await hook("claude", "UserPromptSubmit", s("r"));                       // already announced: Stop still blocks, counting it
        const blocked = await hook("claude", "Stop", s("r"), { stop_hook_active: false });
        expect(blocked?.decision).toBe("block");
        expect(blocked?.reason?.startsWith(`${NOTICE_PREFIX} 1 earlier direct message(s) still unread`)).toBe(true);
        expect(blocked?.reason).not.toContain("please look");
        // Continuing a turn that was about to end asks for read and reply, not just a look.
        expect(blocked?.reason).toContain(`${MESSAGE_TRUST_NOTE} ${STOP_CLOSING}`);
        expect(blocked?.reason).not.toContain("Automatic turn");                // no limit by default, so no count
        expect(await status(`claude:${s("r")}`)).toBe("working");

        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: true })).toBeNull();
        expect(await status(`claude:${s("r")}`)).toBe("idle");
    });

    it("Stop shows a message whole and marks it read", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        const sent = await codexTool<{ messageId: string }>(s("s"), "send", { to: `claude:${s("r")}`, text: "deploy it\nthen report" });
        const id = sent.payload.result!.messageId;

        const blocked = await hook("claude", "Stop", s("r"), { stop_hook_active: false });
        expect(blocked?.decision).toBe("block");
        expect(blocked?.reason).toContain(` ---\ndeploy it\nthen report\n${MESSAGE_END.replace("%s", id)}\n${REPLY_INSTRUCTION.replace("%s", id)}`);
        expect(blocked?.reason).toContain(`${MESSAGE_TRUST_NOTE} ${STOP_CLOSING}`);
        expect(blocked?.reason).not.toContain(READ_REST);
        expect((await claudeTool<{ messages: unknown[] }>(s("r"), "read")).payload.result?.messages).toEqual([]);
    });

    it("a message shown after a tool call stays unread until reply answers it; a no-reply one is read when a prompt shows it", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        await hook("claude", "UserPromptSubmit", s("r"));
        const id = await send(s("s"), `claude:${s("r")}`, "check the logs");
        await codexTool(s("s"), "send", { to: `claude:${s("r")}`, text: "fyi deployed", expectsReply: false });
        expect(context(await hook("claude", "PostToolUse", s("r")))).toContain("check the logs");

        expect((await claudeTool(s("r"), "reply", { messageId: id, text: "logs are clean", expectsReply: false })).status).toBe(200);
        // The answered message no longer holds the turn; the no-reply one shown after the tool call
        // (maybe to a sub-agent) is still unread, so Stop holds the turn once and read returns it.
        const blocked = await hook("claude", "Stop", s("r"), { stop_hook_active: false });
        expect(blocked?.decision).toBe("block");
        expect(blocked?.reason).toContain("1 earlier direct message(s) still unread");
        expect(blocked?.reason).not.toContain("check the logs");
        expect((await claudeTool<{ messages: { text: string }[] }>(s("r"), "read")).payload.result?.messages.map((m) => m.text)).toEqual(["fyi deployed"]);
        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: true })).toBeNull();
        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: false })).toBeNull();

        await codexTool(s("s"), "send", { to: `claude:${s("r")}`, text: "fyi tested", expectsReply: false });
        expect(context(await hook("claude", "UserPromptSubmit", s("r")))).toContain("fyi tested");
        expect((await claudeTool<{ messages: unknown[] }>(s("r"), "read")).payload.result?.messages).toEqual([]);
    });

    it("cuts the message texts of one notification to notifyTextChars and keeps a cut message unread", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        const big = `${"y".repeat(NOTIFY_TEXT_CHARS)}tail`;
        const id = await send(s("s"), `claude:${s("r")}`, big);

        const reason = (await hook("claude", "Stop", s("r"), { stop_hook_active: false }))?.reason;
        expect(reason).toContain(` ---\n${"y".repeat(NOTIFY_TEXT_CHARS)}\n${MESSAGE_CUT.replace("%d", String(NOTIFY_TEXT_CHARS)).replace("%d", String(NOTIFY_TEXT_CHARS + 4))}\n${MESSAGE_END.replace("%s", id)}`);
        expect(reason).toContain(READ_REST);
        const read = await claudeTool<{ messages: { text: string }[] }>(s("r"), "read");
        expect(read.payload.result?.messages.map((m) => m.text)).toEqual([big]);
    });
});

describe("POST /api/hook: background wait", () => {
    it("ends without output when the session becomes active, times out or the client goes away", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("claude", "SessionStart", s("r"));
        await hook("claude", "Stop", s("r"));

        const cancelled = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        await until(async () => (await status(r)) === "listening");
        await hook("claude", "UserPromptSubmit", s("r"));
        expect((await cancelled.response).payload.output).toBeNull();
        expect(await status(r)).toBe("working");

        await hook("claude", "Stop", s("r"));
        const timedOut = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        expect((await timedOut.response).payload.output).toEqual({ timeout: true });
        expect(await status(r)).toBe("idle");

        const gone = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        gone.response.catch(() => undefined);
        await until(async () => (await status(r)) === "listening");
        gone.cancel();
        await until(async () => (await status(r)) === "idle");
    });

    it("leaves delivery to a listening Stop hook while it waits, and takes over when that wait ends", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "UserPromptSubmit", s("r"));
        await claudeTool(s("r"), "listen", { on: true });
        const background = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));   // registered first
        expect(await status(r)).toBe("working");                                // a working session shows no sign of its wait: these requests give it time to arrive
        const listening = openHook("claude", "Stop", s("r"), { stop_hook_active: false });
        await until(async () => (await status(r)) === "listening");
        await send(s("s"), r, "for the listening stop");
        const stop = (await listening.response).payload.output;
        expect(stop?.decision).toBe("block");
        expect(stop?.reason).toContain("for the listening stop");

        expect((await background.response).payload.output).toEqual({ timeout: true });   // it did not take the message

        // The next listening Stop times out (LISTEN_MS); the client's next background wait delivers what arrives then.
        await hook("claude", "Stop", s("r"), { stop_hook_active: true });
        const again = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        await until(async () => (await status(r)) === "listening");
        await send(s("s"), r, "for the background wait");
        const { payload } = await again.response;
        expect(payload.output?.wake).toContain("for the background wait");
        expect(payload.output?.wake).not.toContain("for the listening stop");
    });

    it("with listen on, leaves listening once neither a background wait nor a listening Stop is pending", async () => {
        const s = ids();
        const r = `codex:${s("r")}`;
        await hook("codex", "SessionStart", s("r"));
        await codexTool(s("r"), "listen", { on: true });
        expect(await hook("codex", "Stop", s("r"), { stop_hook_active: true })).toBeNull();   // listening Stop times out
        expect(await status(r)).toBe("idle");
        const background = openHook("codex", BACKGROUND_WAIT_EVENT, s("r"));
        await until(async () => (await status(r)) === "listening");
        expect((await background.response).payload.output).toEqual({ timeout: true });
        expect(await status(r)).toBe("idle");                                   // the client asks no more: it can go stale
    });

    it("never runs for an unknown session", async () => {
        expect(await hook("claude", BACKGROUND_WAIT_EVENT, ids()("nobody"))).toBeNull();
    });
});

describe("POST /api/hook: listen mode", () => {
    it("times out to idle, and messages already notified do not wake it", async () => {
        const s = ids();
        const r = `codex:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("codex", "SessionStart", s("r"));
        await codexTool(s("r"), "listen", { on: true });

        expect(await hook("codex", "Stop", s("r"))).toBeNull();
        expect(await status(r)).toBe("idle");

        await send(s("s"), r, "old news");
        await hook("codex", "UserPromptSubmit", s("r"));
        const startedAt = Date.now();
        expect(await hook("codex", "Stop", s("r"), { stop_hook_active: true })).toBeNull();
        expect(Date.now() - startedAt).toBeGreaterThanOrEqual(LISTEN_MS - 20);
        expect(await status(r)).toBe("idle");
    });

    it("returns immediately with what arrived but was not notified before the wait began", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        await claudeTool(s("r"), "listen", { on: true });
        await send(s("s"), `claude:${s("r")}`, "during continuation");
        const out = await hook("claude", "Stop", s("r"), { stop_hook_active: true });
        expect(out?.reason).toContain("during continuation");
        expect(await status(`claude:${s("r")}`)).toBe("working");
    });
});

describe("POST /api/hook: idle subscriptions", () => {
    it("notifies a subscriber once when the target ends its turn, starts listening or goes offline", async () => {
        const s = ids();
        const t = `claude:${s("t")}`;
        await hook("codex", "SessionStart", s("w"));
        await hook("claude", "SessionStart", s("t"));

        await send(s("w"), t, "task", true);
        await claudeTool(s("t"), "read");
        await hook("claude", "Stop", s("t"));
        expect(context(await hook("codex", "UserPromptSubmit", s("w")))).toContain(`${nameOf("claude", "proj", s("t"))} (${t}) finished its turn.`);
        await hook("claude", "Stop", s("t"));                                    // the subscription was one-shot
        expect(await hook("codex", "UserPromptSubmit", s("w"))).toBeNull();

        // Entering listen mode counts as finishing the turn.
        await send(s("w"), t, "task 2", true);
        await claudeTool(s("t"), "read");
        await claudeTool(s("t"), "listen", { on: true });
        expect(await hook("claude", "Stop", s("t"))).toBeNull();                 // waits LISTEN_MS, then idle
        expect(context(await hook("codex", "UserPromptSubmit", s("w")))).toContain("finished its turn.");

        await send(s("w"), t, "task 3", true);
        await hook("claude", "SessionEnd", s("t"));
        expect(context(await hook("codex", "UserPromptSubmit", s("w")))).toContain(`${nameOf("claude", "proj", s("t"))} (${t}) went offline.`);
    });
});

describe("POST /api/hook: Claude tool-use bindings", () => {
    it("resolves a Claude tool call through the PreToolUse binding; an unbound toolUseId names no session", async () => {
        const s = ids();
        await hook("claude", "SessionStart", s("a"));
        const toolUseId = `toolu_1_${s("a")}`;
        expect(await hook("claude", "PreToolUse", s("a"), { tool_name: "mcp__n2n-nexus__peers", tool_use_id: toolUseId })).toBeNull();
        const call = (id: string) => host.callTool<{ self: { id: string } }>("peers", {}, null, { client: "claude", toolUseId: id });
        expect((await call(toolUseId)).payload.result?.self.id).toBe(`claude:${s("a")}`);
        const unknown = await call(`toolu_unknown_${s("a")}`);
        expect(unknown.status).toBe(400);
        expect(unknown.payload).toEqual({ ok: false, error: NO_AGENT_SESSION_ERROR } satisfies ToolReply<never>);

        // A PreToolUse without tool_use_id binds nothing and prints nothing.
        expect(await hook("claude", "PreToolUse", s("a"))).toBeNull();
    });
});

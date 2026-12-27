// POST /api/hook with a background wait far longer than any test: whatever ends a
// wait here is the event under test, never the timeout. The last test stops the host.
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { BACKGROUND_WAIT_EVENT, BRIEF_HOLD, BRIEF_MESSAGES, BRIEF_NOTICES, BRIEF_WAKE, NOTICE_PREFIX, WAKE_RESULT_EVENT, agentKit, context, format, ids, nameOf } from "./agents.js";

const host = useHost({ listenWaitMs: 60_000, rateLimit: 0 });
const { hook, openHook, codexTool, send, status, endSessions } = agentKit(host);
afterEach(async () => { if (host.running) await endSessions(); });

describe("POST /api/hook: background wait", () => {
    it("shows the session as listening and returns a new message as soon as it arrives", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "SessionStart", s("r"));
        await hook("claude", "Stop", s("r"), { stop_hook_active: false });
        const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        await until(async () => (await status(r)) === "listening");
        await send(s("s"), r, "wake up");
        const { payload } = await waiting.response;
        expect(payload.output?.wake).toContain(`${NOTICE_PREFIX} 1 new direct message:`);
        expect(payload.output?.wake).toContain("wake up");
        expect(await status(r)).toBe("working");
        expect(await hook("claude", "UserPromptSubmit", s("r"))).toBeNull();      // the woken turn's prompt does not repeat the wake
    });

    it("waits while the turn is still ending, and Stop keeps the session listening", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "UserPromptSubmit", s("r"));
        await send(s("s"), r, "before the turn ended");
        const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));      // started alongside Stop
        await new Promise((resolve) => setTimeout(resolve, 100));
        expect(await status(r)).toBe("working");

        // Stop announces the unread message itself; the wait must not repeat it.
        expect((await hook("claude", "Stop", s("r"), { stop_hook_active: false }))?.decision).toBe("block");
        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: true })).toBeNull();
        expect(await status(r)).toBe("listening");
        await send(s("s"), r, "after");
        const { payload } = await waiting.response;
        expect(payload.output?.wake).toContain("after");
        expect(payload.output?.wake).not.toContain("before the turn ended");
    });

    it("wakes again with the same message and notice after the client reports a failed delivery", async () => {
        const s = ids();
        const r = `codex:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("codex", "SessionStart", s("r"));
        await hook("codex", "SessionStart", s("x"));
        await send(s("r"), `codex:${s("x")}`, "tell me when you are done", true);
        await hook("codex", "Stop", s("r"), { stop_hook_active: true });
        await hook("codex", "Stop", s("x"), { stop_hook_active: true });           // idle: a notice for r
        await send(s("s"), r, "please answer");

        const first = (await openHook("codex", BACKGROUND_WAIT_EVENT, s("r")).response).payload.output;
        expect(first?.wake).toBe(`${NOTICE_PREFIX} ${format(BRIEF_WAKE, `${format(BRIEF_MESSAGES, 1, nameOf("codex", "proj", s("s")))}; ${format(BRIEF_NOTICES, 1)}`)}`);
        expect(first?.dispatchId).toBeTruthy();
        expect(await status(r)).toBe("working");

        // codex queue failed: the wake is undone.
        expect(await hook("codex", WAKE_RESULT_EVENT, s("r"), { dispatch_id: first?.dispatchId, ok: false })).toBeNull();
        expect(await status(r)).toBe("idle");
        const again = (await openHook("codex", BACKGROUND_WAIT_EVENT, s("r")).response).payload.output;
        expect(again?.wake).toBe(first?.wake);
        expect(again?.dispatchId).toBeTruthy();
        expect(again?.dispatchId).not.toBe(first?.dispatchId);

        // Delivered this time: a late failure report changes nothing.
        expect(await hook("codex", WAKE_RESULT_EVENT, s("r"), { dispatch_id: again?.dispatchId, ok: true })).toBeNull();
        expect(await hook("codex", WAKE_RESULT_EVENT, s("r"), { dispatch_id: again?.dispatchId, ok: false })).toBeNull();
        expect(await status(r)).toBe("working");
        // The prompt the wake becomes brings the texts, in the hook context Codex does not show.
        const text = context(await hook("codex", "UserPromptSubmit", s("r")));
        expect(text).toContain("please answer");
        expect(text).toContain("Notices:");
    });

    it("leaves listening when the waiting client disconnects", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("claude", "SessionStart", s("r"));
        await hook("claude", "Stop", s("r"), { stop_hook_active: false });
        const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        waiting.response.catch(() => undefined);
        await until(async () => (await status(r)) === "listening");
        waiting.cancel();
        await until(async () => (await status(r)) === "idle");
    });
});

describe("POST /api/hook: Stop", () => {
    it("ends the turn at once, and a later message wakes the session through its background wait", async () => {
        const s = ids();
        const r = `claude:${s("r")}`;
        await hook("codex", "SessionStart", s("s"));
        await hook("claude", "UserPromptSubmit", s("r"));
        const startedAt = Date.now();
        expect(await hook("claude", "Stop", s("r"), { stop_hook_active: false })).toBeNull();
        expect(Date.now() - startedAt).toBeLessThan(2000);
        const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, s("r"));
        await until(async () => (await status(r)) === "listening");
        await send(s("s"), r, "after the turn");
        expect((await waiting.response).payload.output?.wake).toContain("after the turn");
    });

    it("Codex: a held Stop says only what is new, and read returns the text", async () => {
        const s = ids();
        await hook("codex", "SessionStart", s("s"));
        await hook("codex", "UserPromptSubmit", s("r"));
        await send(s("s"), `codex:${s("r")}`, "not shown in the chat");
        const out = await hook("codex", "Stop", s("r"), { stop_hook_active: false });
        expect(out?.reason).toBe(`${NOTICE_PREFIX} ${format(BRIEF_HOLD, format(BRIEF_MESSAGES, 1, nameOf("codex", "proj", s("s"))))}`);
        const read = await codexTool<{ messages: { text: string }[] }>(s("r"), "read");
        expect(read.payload.result?.messages.map((m) => m.text)).toEqual(["not shown in the chat"]);
    });

    it("lets the host shut down without waiting for a background wait (stops the host)", async () => {
        const s = ids();
        await hook("claude", "SessionStart", s("sd"));
        await hook("claude", "Stop", s("sd"));
        const waiting = openHook("claude", BACKGROUND_WAIT_EVENT, s("sd"));
        await until(async () => (await status(`claude:${s("sd")}`)) === "listening");
        const started = Date.now();
        await host.stop("SIGTERM");
        expect(Date.now() - started).toBeLessThan(4000);                        // stop() kills after 5 s
        expect((await waiting.response).payload).toEqual({ output: { timeout: true } });
    });
});

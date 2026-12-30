// Conversations on AI web sites: the Chrome extension carries their hook events, tool calls
// and background waits on one WebSocket, GET /api/link.
import { afterEach, describe, expect, it } from "vitest";
import { HOOK, until, useHost } from "./harness.js";
import { closeLinks, openLink as open } from "./link.js";
import { BACKGROUND_WAIT_EVENT, TEST_MACHINE, WAKE_RESULT_EVENT, agentKit, context, ids, type HookOutput } from "./agents.js";

const host = useHost({ rateLimit: 0 });
const { hook, codexTool, send, profile, status, endSessions } = agentKit(host);
const EXTENSION = `chrome-extension://${HOOK.webExtensionId}`;

type Answer = { output?: HookOutput & { messageIds?: string[] }; result?: Record<string, unknown>; tools?: unknown[] };

/** A link as the extension opens it. */
async function openLink(origin = EXTENSION) {
    const link = await open(host, origin);
    const ask = (body: object) => link.ask<Answer>(body);
    return {
        ...link, ask,
        event: (event: string, session_id: string, extra: object = {}) => ask({ hook: { client: "web", input: { hook_event_name: event, session_id, cwd: "https://chatgpt.com", machine: TEST_MACHINE, ...extra } } }),
        call: (tool: string, sessionId: string, args: object = {}) => ask({ call: { tool, args, caller: { client: "web", sessionId } } }),
    };
}

afterEach(async () => {
    closeLinks();
    await endSessions();
});

describe("the link of the Chrome extension", () => {
    it("is refused to web pages and other extensions, which HTTP refuses as well", async () => {
        await expect(openLink("https://chatgpt.com")).rejects.toThrow("refused");
        await expect(openLink("chrome-extension://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")).rejects.toThrow("refused");
        expect((await host.request("GET", "/api/tools", undefined, { Origin: EXTENSION })).status).toBe(403);
    });

    it("answers beats, lists the tools and reports errors by request", async () => {
        const link = await openLink();
        link.ws.send(JSON.stringify({ beat: true }));
        await until(() => link.frames.length === 2);
        expect(link.frames).toEqual([{ contractVersion: expect.any(Number), hostname: expect.any(String) }, { beat: true }]);
        expect((await link.ask({ tools: true })).body.tools!.length).toBeGreaterThan(30);
        expect(await link.ask({})).toMatchObject({ status: 400 });
        expect(await link.call("no_such_tool", "x")).toMatchObject({ status: 404, body: { error: expect.stringContaining("no_such_tool") } });
        expect(await link.call("peers", "chatgpt/unknown")).toMatchObject({ status: 400 });
    });

    it("makes a web conversation a session that sends, is woken and leaves", async () => {
        const s = ids();
        const [web, one] = [`chatgpt/${s("web")}`, s("one")];
        const link = await openLink();
        await hook("codex", "SessionStart", one);
        const started = await link.event("SessionStart", web, { title: "调研" });
        expect(context(started.body.output!)).toContain(`(web:${web})`);
        expect(await profile(`web:${web}`)).toMatchObject({ client: "web", title: "调研", name: expect.stringContaining("web@chatgpt.com#") });

        // What arrives during a turn is not announced to a prompt that is already sent: it wakes the conversation afterwards.
        await link.event("UserPromptSubmit", web);
        const first = await send(one, `web:${web}`, "first");
        expect((await link.event("UserPromptSubmit", web)).body.output).toBeNull();
        expect((await link.event("PostToolUse", web)).body.output).toBeNull();
        await link.event("Stop", web, { stop_hook_active: true });
        const woken = (await link.event(BACKGROUND_WAIT_EVENT, web)).body.output!;
        expect(woken.wake).toContain("first");
        expect(woken.messageIds).toEqual([first]);
        await link.event(WAKE_RESULT_EVENT, web, { dispatch_id: woken.dispatchId, ok: true });
        await link.event("UserPromptSubmit", web);
        expect(await status(`web:${web}`)).toBe("working");

        expect((await link.call("reply", web, { messageId: first, text: "done", expectsReply: false })).status).toBe(200);
        const read = await codexTool<{ messages: { text: string }[] }>(one, "read");
        expect(read.payload.result!.messages[0].text).toBe("done");

        await link.event("Stop", web, { stop_hook_active: true });
        const wait = link.event(BACKGROUND_WAIT_EVENT, web);
        await until(async () => await status(`web:${web}`) === "listening");
        await link.event("SessionEnd", web);
        await wait;
        expect(await status(`web:${web}`)).toBe("offline");
    });

    it("delivers a wake again when the link ends before its receipt, and not after", async () => {
        const s = ids();
        const [web, one] = [`deepseek/${s("web")}`, s("one")];
        await hook("codex", "SessionStart", one);
        let link = await openLink();
        await link.event("SessionStart", web);
        await send(one, `web:${web}`, "keep me");
        const lost = (await link.event(BACKGROUND_WAIT_EVENT, web)).body.output!;
        expect(lost.wake).toContain("keep me");
        link.ws.close();
        await until(async () => await status(`web:${web}`) !== "working");

        link = await openLink();
        await link.event("SessionStart", web, { source: "resume" });
        const again = (await link.event(BACKGROUND_WAIT_EVENT, web)).body.output!;
        expect(again.messageIds).toEqual(lost.messageIds);
        await link.event(WAKE_RESULT_EVENT, web, { dispatch_id: again.dispatchId, ok: true });
        link.ws.close();
        await until(() => link.ws.readyState === WebSocket.CLOSED);

        link = await openLink();
        await link.event("SessionStart", web, { source: "resume" });
        const wait = link.event(BACKGROUND_WAIT_EVENT, web);
        await until(async () => await status(`web:${web}`) === "listening");
        await send(one, `web:${web}`, "next");
        expect((await wait).body.output!.wake).not.toContain("keep me");
        await link.event("SessionEnd", web);
    });

    it("sets its sessions offline a minute after it ends, unless they come back", async () => {
        const s = ids();
        const [gone, back] = [`chatgpt/${s("gone")}`, `chatgpt/${s("back")}`];
        const now = Date.now();
        await host.setClock(now);
        try {
            let link = await openLink();
            for (const id of [gone, back]) await link.event("SessionStart", id);
            await link.event("UserPromptSubmit", gone);
            link.ws.close();
            await until(() => link.ws.readyState === WebSocket.CLOSED);
            link = await openLink();
            await link.event("SessionStart", back, { source: "resume" });
            await host.setClock(now + 61_000);
            expect(await status(`web:${gone}`)).toBe("offline");
            expect(await status(`web:${back}`)).toBe("idle");
            await link.event("SessionEnd", back);
        } finally {
            await host.setClock(null);
        }
    });

    it("leaves a session alone that has moved to a newer link", async () => {
        const s = ids();
        const [web, one] = [`chatgpt/${s("web")}`, s("one")];
        await hook("codex", "SessionStart", one);
        const now = Date.now();
        await host.setClock(now);
        try {
            const old = await openLink();
            await old.event("SessionStart", web);
            const link = await openLink();
            await link.event("SessionStart", web, { source: "resume" });
            await send(one, `web:${web}`, "once");
            const woken = (await link.event(BACKGROUND_WAIT_EVENT, web)).body.output!;
            old.ws.close();
            await until(() => old.ws.readyState === WebSocket.CLOSED);
            await link.event(WAKE_RESULT_EVENT, web, { dispatch_id: woken.dispatchId, ok: true });
            await host.setClock(now + 61_000);
            expect(await status(`web:${web}`)).not.toBe("offline");
            await link.event("SessionEnd", web);
        } finally {
            await host.setClock(null);
        }
    });

    it("ends with the host, which stops at once", async () => {
        const web = `chatgpt/${ids()("web")}`;
        const link = await openLink();
        await link.event("SessionStart", web);
        const closed = new Promise<void>((resolve) => { link.ws.onclose = () => resolve(); });
        void link.event(BACKGROUND_WAIT_EVENT, web);
        const before = Date.now();
        await host.restart();
        await closed;
        expect(Date.now() - before).toBeLessThan(4000);
    });
});

// The pi extension under an automatic-turn limit: a run Stop continues is the same turn, not a
// prompt of the user's, so it does not reset the count of automatic turns.
import { describe, expect, it } from "vitest";

import { useHost, until } from "./conformance/harness.js";
import { agentKit, ids } from "./conformance/agents.js";
import { closeLinks, openLink } from "./conformance/link.js";
import { ctxOf, piKit } from "./helpers/pi.js";

const host = useHost({ listenWaitMs: 300, rateLimit: 0, maxAutoTurns: 3 });
const kit = agentKit(host);
const { started } = piKit(host, () => kit.endSessions(), "pi-extension-turns");

describe("pi extension, automatic turns", () => {
    it("counts the turns Stop continues and the wake after them, without a reset in between", async () => {
        const s = ids()("turns");
        const sender = ids()("sender");
        const pi = await started(s);
        await kit.hook("codex", "SessionStart", sender);
        const to = (await kit.profile(`pi:${s}`))!.name;

        await pi.emit("before_agent_start", { messageType: "user", prompt: "hi" }, ctxOf(s));
        await kit.send(sender, to, "one");
        await pi.emit("agent_settled", { aborted: false }, ctxOf(s));
        await until(() => pi.userMessages.length === 1);
        expect(pi.userMessages[0].text).toContain("Automatic turn 1 of 3");

        // pi starts the continued run with the message the extension sent.
        await pi.emit("before_agent_start", { messageType: "user", prompt: pi.userMessages[0].text }, ctxOf(s));
        await kit.send(sender, to, "two");
        await pi.emit("agent_settled", { aborted: false }, ctxOf(s));
        await until(() => pi.userMessages.length === 2, 5000);
        expect(pi.userMessages[1].text).toContain("two");
        expect(pi.userMessages[1].text).toContain("Automatic turn 2 of 3");
    });

    it("reports what the assistant said last once the run has settled", async () => {
        const s = ids()("last-text");
        const pi = await started(s);
        const link = await openLink(host);
        await link.ask({ watchTurns: {} });
        try {
            await pi.emit("before_agent_start", { messageType: "user", prompt: "hi" }, ctxOf(s));
            const assistant = (...content: object[]) => ({ role: "assistant", content });
            await pi.emit("agent_end", { messages: [assistant({ type: "text", text: "first" })] }, ctxOf(s));
            await pi.emit("agent_end", { messages: [
                assistant({ type: "thinking", thinking: "hm" }, { type: "text", text: "Done.\nGo on?" }), assistant({ type: "toolCall" })
            ] }, ctxOf(s));
            await pi.emit("agent_settled", { aborted: false }, ctxOf(s));
            const deltas = () => link.frames.filter((f) => f.turnDelta);
            await until(() => deltas().length > 0);
            expect(deltas()).toMatchObject([{ turnDelta: { turn: { session: `pi:${s}`, outcome: "stopped", text: "Done.\nGo on?" } } }]);
        } finally {
            closeLinks();
        }
    });

    it("treats the prompt after an aborted continued run as the user's own", async () => {
        const s = ids()("abort-continued");
        const sender = ids()("sender");
        const pi = await started(s);
        await kit.hook("codex", "SessionStart", sender);
        const to = (await kit.profile(`pi:${s}`))!.name;
        await pi.emit("before_agent_start", { messageType: "user", prompt: "hi" }, ctxOf(s));
        await kit.send(sender, to, "one");
        await pi.emit("agent_settled", { aborted: false }, ctxOf(s));
        await until(() => pi.userMessages.length === 1);
        await pi.emit("before_agent_start", { messageType: "user", prompt: pi.userMessages[0].text }, ctxOf(s));
        await pi.emit("agent_settled", { aborted: true }, ctxOf(s));

        // The user's next prompt is announced what arrived meanwhile.
        await kit.send(sender, to, "after the abort");
        const prompt = await pi.emit("before_agent_start", { messageType: "user", prompt: "next" }, ctxOf(s)) as { message?: { content: string } } | undefined;
        expect(prompt?.message?.content).toContain("after the abort");
    });

    it("cancels the background wait when switching sessions so messages do not leak into the new session", async () => {
        const a = ids()("switch-a");
        const b = ids()("switch-b");
        const sender = ids()("sender");
        const pi = await started(a);
        await kit.hook("codex", "SessionStart", sender);
        await pi.emit("before_agent_start", { messageType: "user", prompt: "hi" }, ctxOf(a));
        await pi.emit("agent_settled", { aborted: false }, ctxOf(a));
        await until(async () => (await kit.status(`pi:${a}`)) === "listening");

        // Switch to session b while a's background wait is still open.
        await pi.emit("session_start", { reason: "new" }, ctxOf(b));
        await kit.send(sender, `pi:${a}`, "only for a");
        await new Promise((resolve) => setTimeout(resolve, 150));
        expect(pi.userMessages).toEqual([]);
    });
});

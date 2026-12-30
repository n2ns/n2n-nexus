import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Conversation, type Link, type Saved, type Store } from "../src/conversation";
import type { Answer, HookOutput, State } from "../src/protocol";
import type { Site } from "../src/sites/site";

/** A chat page: a textarea, a send button, a stop button while answering, and answers. */
class Page implements Site {
    id = "test";
    prompts: string[] = [];
    accepts = true;
    constructor() { document.body.innerHTML = "<main></main><textarea></textarea><button id=send></button>"; document.querySelector<HTMLElement>("#send")!.onclick = () => this.take(); }
    conversation = (url: URL) => url.pathname.match(/\/c\/(\w+)/)?.[1] ?? null;
    title = () => "Title";
    input = () => document.querySelector("textarea");
    sendButton = () => (this.accepts && this.input()!.value ? document.querySelector<HTMLElement>("#send") : null);
    stopButton = () => document.querySelector<HTMLElement>("#stop");
    lastAnswer = () => [...document.querySelectorAll("main > div")].at(-1) ?? null;
    readCode = (element: Element) => (element.tagName === "PRE" ? { element, language: element.className, text: element.textContent! } : undefined);
    /** The user or the extension sends what is in the box. */
    take(text = this.input()!.value) {
        this.prompts.push(text);
        this.input()!.value = "";
        document.body.insertAdjacentHTML("beforeend", "<button id=stop></button>");
    }
    answer(html: string) {
        document.querySelector("main")!.insertAdjacentHTML("beforeend", `<div>${html}</div>`);
        this.stopButton()?.remove();
    }
}

const nexus = (...calls: object[]) => calls.map((c) => `<pre class="nexus">${JSON.stringify(c)}</pre>`).join("");
const output = (o: HookOutput): Answer => ({ status: 200, body: { output: o } });

let page: Page;
let conversation: Conversation;
let saved: Map<string, Saved>;
let asked: [string, unknown][];
/** What was confirmed or given back, by dispatch. */
let reports: Record<string, unknown>;
let states: [State, string][];
let wake: ((o: HookOutput) => void) | undefined;
let calls: (tool: string, args: unknown) => Answer;

function open() {
    const link: Link = {
        async ask(ask) {
            if ("tools" in ask) return { status: 200, body: { tools: [{ name: "peers", description: "Lists. More.", inputSchema: {} }] } };
            if ("call" in ask) { asked.push([ask.call.tool, ask.call.args]); if (ask.call.confirm) asked.push(["confirm", ask.call.tool]); return calls(ask.call.tool, ask.call.args); }
            const event = ask.hook.input.hook_event_name;
            asked.push([event, event === "WakeResult" ? ask.hook.input.ok : event === "SessionStart" ? ask.hook.input.source : ask.hook.input.session_id]);
            if (event === "WakeResult") reports[String(ask.hook.input.dispatch_id)] = ask.hook.input.ok;
            if (event === "SessionStart") return output({ hookSpecificOutput: { additionalContext: "[n2n-nexus] hello" } });
            if (event === "BackgroundWait") return new Promise((resolve) => { wake = (o) => resolve(output(o)); });
            return output(null);
        },
        after: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
        own: () => { /* the worker's */ },
        show: (state, note = "") => states.push([state, note]),
        frame: () => { /* the page is visible */ },
    };
    const store: Store = { get: async (s) => structuredClone(saved.get(s)), set: async (s, v) => { if (v) saved.set(s, structuredClone(v)); else saved.delete(s); } };
    conversation = new Conversation(page, link, store);
    conversation.look();
}
/** Time passes and the page is looked at, as the observer and the ticks do. */
async function pass(ms = 3000) {
    for (let t = 0; t < ms; t += 250) {
        conversation.look();
        await vi.advanceTimersByTimeAsync(250);
    }
}
const events = () => asked.map(([name]) => name);

/** A connected conversation that has answered the introduction and waits. */
async function connected() {
    history.replaceState(null, "", "/c/one");
    open();
    await conversation.toggle();
    await conversation.linkChanged(true);
    await pass();
    page.answer("<p>ready</p>");
    await pass();
    expect(events()).toEqual(["SessionStart", "UserPromptSubmit", "Stop", "BackgroundWait"]);
    asked = [];
}

beforeEach(() => {
    vi.useFakeTimers({ now: 1_000_000 });
    page = new Page();
    saved = new Map();
    asked = [];
    reports = {};
    states = [];
    wake = undefined;
    calls = () => ({ status: 200, body: { result: {} } });
});
afterEach(() => { vi.useRealTimers(); });

describe("a connected conversation", () => {
    it("is introduced once and then waits", async () => {
        await connected();
        expect(page.prompts).toEqual(["[n2n-nexus] hello"]);
        expect(saved.get("test/one")).toMatchObject({ introduced: true });
        expect(states.at(-1)).toEqual(["on", ""]);
    });

    it("leaves a page alone that nobody connected", async () => {
        history.replaceState(null, "", "/c/other");
        open();
        await conversation.linkChanged(true);
        page.take("mine");
        await pass();
        page.answer(nexus({ tool: "peers" }));
        await pass();
        expect(asked).toEqual([]);
        expect(page.prompts).toEqual(["mine"]);
    });

    it("connects a new chat when its first message gives it an address", async () => {
        history.replaceState(null, "", "/");
        open();
        await conversation.toggle();
        expect(states.at(-1)![0]).toBe("armed");
        page.take("question");
        history.replaceState(null, "", "/c/new");
        await pass();
        await conversation.linkChanged(true);
        page.answer("<p>answer</p>");
        await pass();
        expect(page.prompts).toEqual(["question", "[n2n-nexus] hello"]);
    });

    it("does not connect an older chat that the user opens instead", async () => {
        history.replaceState(null, "", "/");
        open();
        await conversation.toggle();
        history.replaceState(null, "", "/c/old");
        page.answer("<p>an old answer</p>");
        await pass();
        expect(saved.size).toBe(0);
        expect(states.at(-1)![0]).toBe("off");
    });

    it("gets a message typed in, runs the blocks of its answer and types the results", async () => {
        await connected();
        wake!({ wake: "[n2n-nexus] do it", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        expect(page.prompts.at(-1)).toBe("[n2n-nexus] do it");
        expect(asked).toContainEqual(["WakeResult", true]);
        asked = [];
        calls = (tool) => (tool === "peers" ? { status: 200, body: { result: { peers: [] } } } : { status: 200, body: { result: { messageId: "x" } } });
        page.answer(`<h1>Report</h1><p>All of it.</p>${nexus({ tool: "reply", args: { messageId: "m1" }, answer: true }, { tool: "peers" })}`);
        await pass();
        expect(asked.slice(0, 2)).toEqual([["reply", { messageId: "m1", text: "# Report\n\nAll of it." }], ["peers", {}]]);
        expect(page.prompts.at(-1)).toBe('[n2n-nexus] Tool results\n\npeers:\n{"peers":[]}');
        page.answer("<p>done</p>");
        await pass();
        expect(events().slice(-2)).toEqual(["Stop", "BackgroundWait"]);
    });

    it("confirms the messages it has read once they are typed, and types them only once", async () => {
        await connected();
        calls = () => ({ status: 200, body: { result: { messages: [{ messageId: "m1", text: "news" }], remaining: 0, dispatchId: "r1" } } });
        page.take("read them");
        await pass(500);
        page.answer(nexus({ tool: "read" }));
        page.input()!.value = "my draft";
        await pass();
        expect(asked).toContainEqual(["confirm", "read"]);
        expect(reports).toEqual({});
        // The link ends before they are typed: the host brings them again.
        await conversation.linkChanged(false);
        void conversation.linkChanged(true);
        page.input()!.value = "";
        await pass();
        expect(page.prompts.at(-1)).toBe('[n2n-nexus] Tool results\n\nread:\n{"messages":[{"messageId":"m1","text":"news"}],"remaining":0}');
        expect(reports).toEqual({ r1: true });
        page.answer("<p>ok</p>");
        await pass();
        wake!({ wake: "news", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        expect(reports).toEqual({ r1: true, d1: true });
        expect(page.prompts.at(-1)).not.toBe("news");
    });

    it("needs no new turn for a message that was sent", async () => {
        await connected();
        page.take("tell them");
        await pass();
        page.answer(nexus({ tool: "send", args: { to: "a", text: "b" } }));
        await pass();
        expect(events()).toEqual(["UserPromptSubmit", "send", "Stop", "BackgroundWait"]);
        expect(page.prompts).toHaveLength(2);
    });

    it("types nothing while the user writes, and gives the message back when the user sends first", async () => {
        await connected();
        page.input()!.value = "my dra";
        wake!({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        expect(states.at(-1)![0]).toBe("waiting");
        page.input()!.value = "";
        conversation.key({ isTrusted: true });
        await pass(9000);
        expect(page.prompts).toHaveLength(1);
        page.take("mine");
        await pass();
        expect(asked.slice(-2)).toEqual([["WakeResult", false], ["UserPromptSubmit", "test/one"]]);
        expect(page.prompts).toEqual(["[n2n-nexus] hello", "mine"]);
    });

    it("types the message 10 seconds after the last key", async () => {
        await connected();
        conversation.key({ isTrusted: true });
        wake!({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass(9000);
        expect(page.prompts).toHaveLength(1);
        await pass(3000);
        expect(page.prompts.at(-1)).toBe("message");
    });

    it("does not type a message twice when the host did not hear that it arrived", async () => {
        await connected();
        wake!({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        page.answer("<p>ok</p>");
        await pass();
        asked = [];
        wake!({ wake: "message", dispatchId: "d2", messageIds: ["m1"] });
        await pass();
        expect(asked).toEqual([["WakeResult", true], ["Stop", "test/one"], ["BackgroundWait", "test/one"]]);
        expect(page.prompts.filter((p) => p === "message")).toHaveLength(1);
    });

    it("stops and says so when the page does not take the message", async () => {
        await connected();
        page.accepts = false;
        wake!({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass(12_000);
        expect(asked.at(-1)).toEqual(["WakeResult", false]);
        expect(states.at(-1)![0]).toBe("stuck");
        expect(page.input()!.value).toBe("");
        page.accepts = true;
        page.take("mine");
        await pass();
        page.answer("<p>ok</p>");
        await pass();
        expect(events().slice(-2)).toEqual(["Stop", "BackgroundWait"]);
        wake!({ wake: "message", dispatchId: "d2", messageIds: ["m1"] });
        await pass();
        expect(page.prompts.at(-1)).toBe("message");
    });

    it("runs the last answer once across a reload", async () => {
        await connected();
        page.take("go");
        await pass(500);
        page.answer(nexus({ tool: "send", args: { to: "a", text: "b" } }));
        open(); // before the blocks ran
        await vi.advanceTimersByTimeAsync(0);
        void conversation.linkChanged(true);
        await pass();
        expect(asked.filter(([name]) => name === "send")).toHaveLength(1);
        expect(asked).toContainEqual(["SessionStart", "resume"]);
        open();
        await vi.advanceTimersByTimeAsync(0);
        void conversation.linkChanged(true);
        await pass();
        expect(asked.filter(([name]) => name === "send")).toHaveLength(1);
        expect(page.prompts).toEqual(["[n2n-nexus] hello", "go"]);
    });

    it("runs nothing of an answer the user stopped", async () => {
        await connected();
        page.take("go");
        await pass(500);
        conversation.clicked({ isTrusted: true, target: page.stopButton() } as unknown as Event);
        page.answer(nexus({ tool: "send", args: { to: "a", text: "b" } }));
        await pass();
        expect(events()).toEqual(["UserPromptSubmit", "Stop", "BackgroundWait"]);
    });

    it("returns errors, and stops after three in a row", async () => {
        await connected();
        page.take("go");
        for (let i = 0; i < 3; i++) {
            await pass();
            page.answer('<pre class="nexus">{"tool"</pre>');
        }
        await pass();
        expect(page.prompts).toHaveLength(4);
        expect(page.prompts.at(-1)).toContain("not valid JSON");
        expect(states.at(-1)![0]).toBe("stuck");
    });

    it("goes on after many messages whose answers use tool results", async () => {
        await connected();
        for (let i = 0; i < 30; i++) {
            wake!({ wake: `message ${i}`, dispatchId: `d${i}`, messageIds: [`m${i}`] });
            await pass();
            page.answer(nexus({ tool: "peers" }));
            await pass();
            page.answer("<p>done</p>");
            await pass();
            expect(states.at(-1)).toEqual(["on", ""]);
        }
        expect(page.prompts.filter((p) => p.startsWith("message "))).toHaveLength(30);
        // One message is still not answered in rounds without end.
        wake!({ wake: "last", dispatchId: "d", messageIds: ["m"] });
        for (let i = 0; i < 27; i++) {
            await pass();
            page.answer(nexus({ tool: "peers" }));
        }
        await pass();
        expect(states.at(-1)![0]).toBe("stuck");
    });

    /** The host goes and comes back while the message `m1` waits for the user to stop typing. */
    async function restarted() {
        await connected();
        page.input()!.value = "my dra";
        wake!({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        await conversation.linkChanged(false);
        await pass();
        void conversation.linkChanged(true);
        await pass();
    }

    it("keeps the message that waits to be typed when the host restarts and no longer has it", async () => {
        await restarted();
        expect(states.at(-1)![0]).toBe("waiting");
        page.input()!.value = "";
        await pass();
        expect(page.prompts.at(-1)).toBe("message");
        page.answer("<p>ok</p>");
        await pass();
        // The host has it after all.
        wake!({ wake: "message", dispatchId: "d2", messageIds: ["m1"] });
        await pass();
        expect(page.prompts.filter((p) => p === "message")).toHaveLength(1);
        wake!({ wake: "another", dispatchId: "d3", messageIds: ["m2"] });
        await pass();
        expect(page.prompts.at(-1)).toBe("another");
    });

    it("types it once when the host delivers it again, with one that came meanwhile", async () => {
        await restarted();
        wake!({ wake: "message and another", dispatchId: "d2", messageIds: ["m1", "m2"] });
        await pass();
        page.input()!.value = "";
        await pass();
        page.answer("<p>ok</p>");
        await pass(9000);
        expect(page.prompts).toEqual(["[n2n-nexus] hello", "message and another"]);
    });

    it("types it after the turn of a user who sends first", async () => {
        await restarted();
        page.take("mine");
        await pass();
        page.answer("<p>ok</p>");
        await pass(6000);
        expect(page.prompts).toEqual(["[n2n-nexus] hello", "mine", "message"]);
    });

    it("types it together with a message that comes while it still waits", async () => {
        await restarted();
        wake!({ wake: "another", dispatchId: "d2", messageIds: ["m2"] });
        await pass();
        page.input()!.value = "";
        await pass();
        expect(page.prompts.slice(1)).toEqual(["message\n\nanother"]);
        expect(asked).toContainEqual(["WakeResult", true]);
    });

    it("keeps it when the page does not take it, and gives back only what came on the present link", async () => {
        await restarted();
        wake!({ wake: "another", dispatchId: "d2", messageIds: ["m2"] });
        await pass();
        page.accepts = false;
        page.input()!.value = "";
        await pass(15_000);
        expect(states.at(-1)![0]).toBe("stuck");
        // The host does not know the earlier dispatch any more: it would not bring that message again.
        expect(reports).toEqual({ d2: false });
        page.accepts = true;
        page.take("solved it");
        await pass(500);
        page.answer("<p>good</p>");
        await pass(2500);
        wake!({ wake: "another", dispatchId: "d3", messageIds: ["m2"] });
        await pass(6000);
        page.answer("<p>done</p>");
        await pass(6000);
        const typed = page.prompts.slice(2).join("\n");
        expect(typed.split("message")).toHaveLength(2);
        expect(typed.split("another")).toHaveLength(2);
    });

    it("keeps it across a reload of the page", async () => {
        await restarted();
        page.input()!.value = "";
        open();
        await pass(500);
        void conversation.linkChanged(true);
        await pass(6000);
        expect(page.prompts.slice(1)).toEqual(["message"]);
        expect(saved.get("test/one")!.kept).toEqual([]);
    });

    it("goes on from what an earlier version of the extension saved", async () => {
        await restarted();
        const { kept: _, ...earlier } = saved.get("test/one")!;
        saved.set("test/one", earlier as Saved);
        open();
        await pass(500);
        void conversation.linkChanged(true);
        page.input()!.value = "";
        await pass(6000);
        wake!({ wake: "message", dispatchId: "d2", messageIds: ["m1"] });
        await pass();
        expect(page.prompts.slice(1)).toEqual(["message"]);
    });

    /** A wake that shows the message `m1` cut, as the host says. */
    const cut = (dispatchId: string) => ({ wake: "beginning [cut]", dispatchId, messageIds: ["m1"], messages: [{ id: "m1", cut: true }] });
    const whole = (dispatchId: string) => ({ wake: "beginning and end", dispatchId, messageIds: ["m1"], messages: [{ id: "m1", cut: false }] });

    it("types a message whole that a wake showed cut, when the link ends while the model reads it", async () => {
        await connected();
        wake!(cut("d1"));
        await pass();
        calls = () => ({ status: 0, body: { error: "The link to the Nexus host ended." } });
        page.answer(nexus({ tool: "read" }));
        await pass();
        await conversation.linkChanged(false);
        void conversation.linkChanged(true);
        await pass();
        page.answer("<p>I will wait.</p>");
        await pass();
        wake!(whole("d2"));
        await pass();
        expect(page.prompts.at(-1)).toBe("beginning and end");
        page.answer("<p>ok</p>");
        await pass();
        // Now it has been typed whole: neither form comes again.
        wake!(cut("d3"));
        await pass();
        expect(page.prompts.at(-1)).toBe("beginning and end");
        expect(reports).toEqual({ d1: true, d2: true, d3: true });
    });

    it("does not type a cut message twice either when the host did not hear that it arrived", async () => {
        await connected();
        wake!(cut("d1"));
        await pass();
        page.answer("<p>ok</p>");
        await pass();
        wake!(cut("d2"));
        await pass();
        expect(page.prompts.filter((p) => p === "beginning [cut]")).toHaveLength(1);
    });

    it("types a meeting message whole that a wake showed cut", async () => {
        await connected();
        const news = (wake: string, dispatchId: string, cut: boolean) => ({ wake, dispatchId, messageIds: ["m/1"], messages: [], meetings: [{ messages: [{ id: "m/1", cut }] }] });
        wake!(news("beginning [cut]", "d1", true));
        await pass();
        page.answer("<p>ok</p>");
        await pass();
        wake!(news("beginning and end", "d2", false));
        await pass();
        expect(page.prompts.at(-1)).toBe("beginning and end");
    });

    it("confirms what the chat and meeting tools bring once it is typed", async () => {
        await connected();
        const answers: Record<string, unknown> = {
            read_messages: { source: "meeting", meetingId: "m", messages: [{ id: 1, text: "one" }], dispatchId: "r1" },
            send_message: { ok: false, refused: true, meetingId: "m", unread: [{ id: 2, text: "two", cut: false }, { id: 3, text: "thr", cut: true }], dispatchId: "r2" },
            stance: { ok: false, refused: true, meetingId: "m", unread: [{ id: 4, text: "four", cut: false }], dispatchId: "r3" },
        };
        page.take("go on");
        await pass(500);
        for (const [tool, result] of Object.entries(answers)) {
            calls = () => ({ status: 200, body: { result } });
            page.answer(nexus({ tool }));
            await pass();
            expect(asked).toContainEqual(["confirm", tool]);
            expect(page.prompts.at(-1)).toContain(`${tool}:`);
            expect(page.prompts.at(-1)).not.toContain("dispatchId");
        }
        expect(reports).toEqual({ r1: true, r2: true, r3: true });
        page.answer("<p>ok</p>");
        await pass();
        const news = (wake: string, dispatchId: string, ids: number[]) => ({ wake, dispatchId, messageIds: ids.map((n) => `m/${n}`), messages: [], meetings: [{ messages: ids.map((n) => ({ id: `m/${n}`, cut: false })) }] });
        wake!(news("again", "d1", [1, 2, 4]));
        await pass();
        expect(page.prompts.at(-1)).not.toBe("again");
        wake!(news("three", "d2", [3]));
        await pass();
        expect(page.prompts.at(-1)).toBe("three");
    });

    it("does not lose a message that arrives as the user sends", async () => {
        await connected();
        const deliver = wake!;
        page.take("mine");
        conversation.look();
        deliver({ wake: "message", dispatchId: "d1", messageIds: ["m1"] });
        await pass();
        page.answer("<p>ok</p>");
        await pass(6000);
        expect(page.prompts).toEqual(["[n2n-nexus] hello", "mine", "message"]);
    });

    it("goes offline at another click", async () => {
        await connected();
        await conversation.toggle();
        expect(saved.size).toBe(0);
        expect(states.at(-1)![0]).toBe("off");
        page.take("mine");
        await pass();
        expect(asked).toEqual([]);
    });
});

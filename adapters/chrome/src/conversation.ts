// One chat page as a session of Nexus: when a turn begins and ends, what a finished
// answer calls, and when a message may go into the input box. Only a conversation the
// user connected is ever read or written.
import { clear, draft, fill } from "./box";
import { CONFIRMED, QUIET, parseCall, withAnswer } from "./calls";
import { codeBlocks, toMarkdown } from "./markdown";
import type { Answer, Ask, HookOutput, State } from "./protocol";
import type { Site } from "./sites/site";

/** The background worker as a page sees it. */
export interface Link {
    ask(ask: Ask): Promise<Answer>;
    /** A timer that also runs on time while the page is in the background. */
    after(ms: number): Promise<void>;
    own(session: string | null, ended?: boolean): void;
    show(state: State, note?: string): void;
    /** Let a hidden page draw (frames.ts). */
    frame(): void;
}

/** What is kept of a connected conversation across reloads. */
export type Saved = {
    introduced: boolean;
    /** The nexus blocks that ran last, by answer: one found after a reload does not run twice. */
    ran: string[];
    /** The messages typed into the page last: one the host did not hear about does not arrive twice. */
    delivered: string[];
    /** Messages the host handed over that were not typed when the link or the wait went away. The host may deliver them again or not. */
    kept: Wake[];
};
export interface Store {
    get(session: string): Promise<Saved | undefined>;
    set(session: string, saved: Saved | undefined): Promise<void>;
}

const QUIET_KEYS_MS = 10_000;   // the user may be about to type on
const SETTLE_MS = 1500;         // an answer without a stop button for this long is complete
const SEND_MS = 10_000;         // until the page takes the text
const FRAME_MS = 50;
const BEGIN_MS = 60_000;        // until it begins to answer
const KEEP_ALIVE_MS = 600_000;  // the host takes a turn that is silent for 30 minutes for dead
const MAX_ROUNDS = 25;          // turns begun by tool results since the last message
const MAX_MALFORMED = 3;
const MAX_RESULT_CHARS = 30_000;
const DELIVERED_KEPT = 100;
const RAN_KEPT = 20;
const LOAD_MS = 10_000;         // until a page that was opened again shows its answers
const REDELIVERY_MS = 2000;     // until the host has delivered again what it still had

/** What the host has delivered once it is confirmed, and what it brings: a message that the text shows cut has the key `cut <id>`. */
type Receipt = { dispatchId: string; keys: string[] };
type Wake = Receipt & { text: string };
/** What read, read_messages, send_message and stance return of messages (contract/tools.json). */
type Confirmed = { dispatchId?: string; meetingId?: string; messages?: { messageId?: string; id?: number }[]; unread?: { id: number; cut: boolean }[] };

function toWake(out: NonNullable<HookOutput> & { wake: string }): Wake {
    const cut = new Set([...(out.messages ?? []), ...(out.meetings ?? []).flatMap((m) => m.messages)].filter((m) => m.cut).map((m) => m.id));
    return { text: out.wake, dispatchId: out.dispatchId!, keys: [...(out.messageIds ?? []).map((id) => (cut.has(id) ? `cut ${id}` : id)), ...(out.noticeIds ?? []).map((n) => `notice ${n}`)] };
}
/** The keys of the messages in the result of a tool that is confirmed. */
function keysOf(result: Confirmed): string[] {
    const inMeeting = (m: { id?: number }) => `${result.meetingId ?? "global"}/${m.id}`;
    return [...(result.messages ?? []).map((m) => m.messageId ?? inMeeting(m)), ...(result.unread ?? []).map((m) => (m.cut ? `cut ${inMeeting(m)}` : inMeeting(m)))];
}
/** Whether `keys` bring all of `wanted`: a whole message also stands for its cut form, not the other way round. */
const bring = (keys: string[], wanted: string[]) => wanted.length > 0 && wanted.every((k) => keys.includes(k) || keys.includes(k.replace(/^cut /, "")));

export class Conversation {
    private conversation: string | null = null;
    private session: string | null = null;
    private saved: Saved = { introduced: false, ran: [], delivered: [], kept: [] };
    private armed = false;
    private linked = false;
    private stuck = "";

    private turn = false;
    private finishing = false;
    private loading = false;
    private settling = false;
    private drawing = false;
    /** The last answer when the turn began: still the last one at its end, the new one is not on the page. */
    private before: { answer: Element | null; text: string } | null = null;
    /** The user pressed stop: what the answer holds so far is not complete and does not run. */
    private stopped = false;
    private sending = false;
    /** The turn that begins next is ours. */
    private ours = false;

    /** Text for the page that did not come from a background wait: the introduction, tool results. */
    private outbox = "";
    /** The messages that the tool results in the outbox bring. */
    private receipts: Receipt[] = [];
    private wake: Wake | null = null;
    /** When the present background wait was opened; the host delivers again at once what it still has. */
    private waitingSince = Infinity;
    /** Counts the background waits; the answer to an earlier one is not acted on. */
    private waits = 0;
    private rounds = 0;
    private malformed = 0;
    private keyAt = -Infinity;
    private composing = false;
    private aliveAt = 0;

    constructor(private readonly site: Site, private readonly link: Link, private readonly store: Store) { }

    // ------------------------------------------------------------ connecting

    /** The icon was clicked. */
    async toggle(): Promise<void> {
        if (this.session) return this.disconnect();
        this.armed = !this.armed;
        const id = this.site.conversation(new URL(location.href));
        if (this.armed && id) await this.attach(id);
        else this.show();
    }

    private async attach(id: string): Promise<void> {
        const session = `${this.site.id}/${id}`;
        this.armed = false;
        this.session = session;
        const saved = await this.store.get(session);
        if (this.session !== session) return;
        // Up to 0.23.0 nothing was saved as kept.
        this.saved = saved ? { ...saved, kept: saved.kept ?? [] } : { introduced: false, ran: [this.blocksKey()], delivered: [], kept: [] };
        if (!saved) await this.save();
        this.link.own(session);
        this.show();
    }

    private async disconnect(): Promise<void> {
        const session = this.session;
        this.release(true);
        if (session) await this.store.set(session, undefined);
    }

    /** The page no longer speaks for its session. */
    private release(ended: boolean): void {
        this.session = null;
        this.waits++;
        this.turn = this.linked = this.ours = this.finishing = false;
        this.outbox = this.stuck = "";
        this.receipts = [];
        this.wake = null;
        this.saved = { ...this.saved, kept: [] };
        this.link.own(null, ended);
        this.show();
    }

    refused(session: string): void {
        if (session !== this.session) return;
        this.release(false);
        this.link.show("off", "这个对话已经在另一个标签页接入");
    }

    /** The link to the host is up (and this session's page known), or went down. */
    async linkChanged(up: boolean): Promise<void> {
        this.linked = up && this.session !== null;
        this.waits++;
        this.waitingSince = Infinity;
        this.keep();
        this.show();
        if (this.linked) await this.register();
    }

    private async register(): Promise<void> {
        const session = this.session;
        const started = await this.link.ask({ hook: { client: "web", input: this.event("SessionStart", { source: this.saved.introduced ? "resume" : "startup" }) } });
        if (this.session !== session || started.status === 0) return;
        if (started.status !== 200) return this.halt(`Host 没有接受这个会话：${started.body.error ?? started.status}`);
        if (!this.saved.introduced) this.outbox = started.body.output?.hookSpecificOutput?.additionalContext ?? "";
        if (this.saved.introduced && !this.turn) {
            this.loading = true;
            await this.until(() => this.site.lastAnswer(), LOAD_MS);
            this.loading = false;
        }
        if (this.session !== session || !this.linked) return;
        const key = this.blocksKey();
        if (this.turn) {
            await this.hook("UserPromptSubmit");
        } else if (this.site.stopButton()) {
            await this.begin();
        } else if (key && !this.saved.ran.includes(key)) {
            // The page was loaded again before the blocks of its last answer ran.
            await this.begin();
            this.before = null;
            this.look();
        } else if (!this.sending) {
            await this.rest();
        }
    }

    // ------------------------------------------------------------ what the page shows

    /** Something on the page changed, or time went by. */
    look(): void {
        const id = this.site.conversation(new URL(location.href));
        if (id !== this.conversation) {
            this.conversation = id;
            void this.moved(id);
            return;
        }
        if (!this.session || !this.linked) return;
        void this.draw();
        if (this.site.stopButton()) {
            if (!this.turn && !this.finishing) void this.begin();
        } else if (this.turn && !this.settling) {
            void this.settle();
        } else {
            void this.flush();
        }
    }

    private async draw(): Promise<void> {
        if (this.drawing) return;
        this.drawing = true;
        while (document.hidden && this.session && (this.turn || this.sending || this.loading)) {
            this.link.frame();
            await this.link.after(FRAME_MS);
        }
        this.drawing = false;
    }

    private snapshot() {
        const answer = this.site.lastAnswer();
        return { answer, text: answer?.textContent ?? "" };
    }

    tick(): void {
        if (this.session && this.turn && Date.now() - this.aliveAt > KEEP_ALIVE_MS) {
            this.aliveAt = Date.now();
            void this.hook("PostToolUse");
        }
        this.look();
    }

    private async moved(id: string | null): Promise<void> {
        if (this.session && this.session !== `${this.site.id}/${id}`) this.release(false);
        if (!id || this.session) return;
        // A new chat gets its address while the first answer is written; anything else is another chat.
        if (this.armed && !this.site.stopButton()) {
            this.armed = false;
            this.show();
        }
        if (this.armed || await this.store.get(`${this.site.id}/${id}`)) {
            if (this.conversation === id && !this.session) await this.attach(id);
        }
    }

    key(event: { isTrusted: boolean }): void {
        if (event.isTrusted) this.keyAt = Date.now();
    }

    compose(composing: boolean): void {
        this.composing = composing;
    }

    clicked(event: Event): void {
        if (event.isTrusted && this.turn && this.site.stopButton()?.contains(event.target as Node)) this.stopped = true;
    }

    // ------------------------------------------------------------ a turn

    private async begin(): Promise<void> {
        this.turn = true;
        if (!this.sending) this.before = this.snapshot();
        this.stopped = false;
        this.stuck = "";
        this.waits++;
        this.waitingSince = Infinity;
        this.aliveAt = Date.now();
        if (this.ours) {
            this.ours = false;
            this.keep();
        } else {
            // The user went first: the host keeps the message for the end of this turn.
            this.rounds = this.malformed = 0;
            const wake = this.wake;
            this.wake = null;
            if (wake) await this.giveBack(wake);
        }
        this.show();
        await this.hook("UserPromptSubmit");
    }

    private async settle(): Promise<void> {
        this.settling = true;
        const text = this.site.lastAnswer()?.textContent;
        await this.link.after(SETTLE_MS);
        this.settling = false;
        if (!this.turn) return;
        if (this.site.stopButton() || this.site.lastAnswer()?.textContent !== text) return this.look();
        this.turn = false;
        this.finishing = true;
        try {
            await this.finish();
        } finally {
            this.finishing = false;
        }
        if (this.session && this.linked) await this.rest();
    }

    /** The answer is complete: run its nexus blocks. What they return goes into the outbox. */
    private async finish(): Promise<void> {
        const session = this.session;
        const { answer, text: said } = this.snapshot();
        const key = this.blocksKey();
        if (this.stopped) return;
        if (!answer || (answer === this.before?.answer && said === this.before.text)) return this.halt("看不到这次的回答，请把页面滚到最下面。你发一条消息就继续。");
        if (key === "") return;
        const calls = this.blocks(answer).map(parseCall);
        // Before they run: a block may run once or, if the page goes away now, not at all, but never twice.
        this.saved.ran = [...this.saved.ran, key].slice(-RAN_KEPT);
        await this.save();
        const results: string[] = [];
        const receipts: Receipt[] = [];
        let failed = false;
        for (const call of calls) {
            if ("error" in call) {
                failed = true;
                results.push(call.error);
                continue;
            }
            const text = call.answer ? toMarkdown(answer, (el) => this.site.readCode(el), (code) => code.language !== "nexus") : "";
            const out = call.tool === "help" ? await this.help(call.args.tool) : await this.link.ask({ call: { tool: call.tool, args: withAnswer(call, text), caller: { client: "web", sessionId: this.session! }, ...(CONFIRMED.has(call.tool) ? { confirm: true as const } : {}) } });
            if (this.session !== session) return;
            if (out.status !== 200) {
                failed = true;
                results.push(`${call.tool} failed: ${out.body.error ?? `status ${out.status}`}`);
            } else if (call.tool === "go_offline") {
                return this.disconnect();
            } else if (!QUIET.has(call.tool)) {
                if (CONFIRMED.has(call.tool)) {
                    const { dispatchId, ...result } = out.body.result as Confirmed;
                    if (dispatchId) receipts.push({ dispatchId, keys: keysOf(result) });
                    out.body.result = result;
                }
                results.push(`${call.tool}:\n${typeof out.body.result === "string" ? out.body.result : JSON.stringify(out.body.result)}`);
            }
        }
        this.malformed = failed ? this.malformed + 1 : 0;
        if (!results.length) return;
        const why = this.malformed >= MAX_MALFORMED ? "工具调用连续 3 次出错，已停下。你发一条消息就继续。"
            : ++this.rounds > MAX_ROUNDS ? `连续调用工具 ${MAX_ROUNDS} 轮，已停下。你发一条消息就继续。` : "";
        if (why) {
            for (const receipt of receipts) await this.report(receipt, false);
            return this.halt(why);
        }
        const text = results.join("\n\n");
        // What the user kept from being typed goes first.
        this.receipts.push(...receipts);
        this.outbox = `${this.outbox && `${this.outbox}\n\n`}[n2n-nexus] Tool results\n\n${text.length > MAX_RESULT_CHARS ? `${text.slice(0, MAX_RESULT_CHARS)}\n[Cut at ${MAX_RESULT_CHARS} of ${text.length} characters.]` : text}`;
    }

    private async help(tool: unknown): Promise<Answer> {
        const out = await this.link.ask({ tools: true });
        if (out.status !== 200) return out;
        const tools = out.body.tools!;
        if (tool === undefined) return { status: 200, body: { result: tools.map((t) => `- ${t.name}: ${t.description.split(/(?<=\.)\s/)[0]}`).join("\n") } };
        const found = tools.find((t) => t.name === tool);
        return found ? { status: 200, body: { result: { name: found.name, description: found.description, arguments: found.inputSchema } } }
            : { status: 404, body: { error: `there is no tool "${String(tool)}"` } };
    }

    /** The turn is over: type what is waiting, or wait for a message. */
    private async rest(): Promise<void> {
        this.show();
        if (this.outbox && !this.stuck) return this.flush();
        await this.hook("Stop", { stop_hook_active: true });
        if (!this.turn && !this.stuck) await this.wait();
    }

    private async wait(): Promise<void> {
        const wait = ++this.waits;
        const session = this.session;
        this.waitingSince = Date.now();
        for (;;) {
            const answer = await this.link.ask({ hook: { client: "web", input: { hook_event_name: "BackgroundWait", session_id: this.session! } } });
            if (answer.status === 0) return;
            const out: HookOutput = answer.body.output ?? null;
            const wake = out?.wake ? toWake({ ...out, wake: out.wake }) : null;
            if (wait !== this.waits) {
                // It came as a turn began or the link went away.
                if (wake && this.session === session) this.retain(wake);
                return;
            }
            if (wake) return this.woken(wake);
            if (out?.offline) return this.disconnect();
            if (!out?.timeout) {
                // The host no longer counts the session as online, or refused: come back.
                await this.link.after(5000);
                if (wait === this.waits) return this.register();
                return;
            }
        }
    }

    private async woken(wake: Wake): Promise<void> {
        if (this.delivered(wake)) {
            await this.report(wake, true);
            return this.rest();
        }
        this.saved.kept = this.saved.kept.filter((k) => !bring(wake.keys, k.keys));
        this.wake = wake;
        await this.flush();
    }

    private delivered(wake: Wake): boolean {
        return bring(this.saved.delivered, wake.keys);
    }

    /** The message that waits to be typed stays here, also when the host has no more of it. */
    private keep(): void {
        if (this.wake) this.retain(this.wake);
        this.wake = null;
    }

    private retain(wake: Wake): void {
        this.saved.kept.push(wake);
        void this.save();
    }

    /** Tell the host that the message was not typed; it stays here when the host does not hear it. */
    private async giveBack(wake: Wake): Promise<void> {
        const session = this.session;
        const { status } = await this.report(wake, false);
        if (status === 0 && this.session === session) this.retain(wake);
    }

    private report(receipt: Receipt, ok: boolean): Promise<Answer> {
        return this.link.ask({ hook: { client: "web", input: { hook_event_name: "WakeResult", session_id: this.session!, dispatch_id: receipt.dispatchId, ok } } });
    }

    // ------------------------------------------------------------ typing

    /** Type what is waiting, unless the user is using the box. */
    private async flush(): Promise<void> {
        this.saved.kept = this.saved.kept.filter((k) => !this.delivered(k));
        const wake = this.outbox ? null : this.wake;
        const kept = !this.outbox && (wake || Date.now() - this.waitingSince >= REDELIVERY_MS) ? this.saved.kept : [];
        const waiting = wake ? [...kept, wake] : kept;
        const text = this.outbox || waiting.map((w) => w.text).join("\n\n");
        if (!text || !this.session || !this.linked || this.turn || this.finishing || this.sending || this.stuck) return;
        const box = this.site.input();
        if (!box || draft(box) || this.composing || Date.now() - this.keyAt < QUIET_KEYS_MS) return this.link.show("waiting", box ? "" : "页面上没有输入框");
        this.sending = true;
        try {
            const introduction = !this.saved.introduced;
            const receipts = this.outbox ? this.receipts : [];
            this.receipts = [];
            if (waiting.length) {
                this.wake = null;
                // The limits are for the answers to one message.
                this.rounds = this.malformed = 0;
            }
            const before = this.saved;
            this.saved = { ...before, kept: waiting.length ? [] : before.kept, introduced: true, delivered: [...before.delivered, ...[...receipts, ...waiting].flatMap((r) => r.keys)].slice(-DELIVERED_KEPT) };
            await this.save();
            const session = this.session;
            const sent = await this.submit(box, text);
            if (this.session !== session) return;
            if (!sent) {
                this.saved = { ...before, kept: [...kept, ...this.saved.kept] };
                await this.save();
                // The page will not show these results any more: the host brings their messages again.
                for (const receipt of receipts) await this.report(receipt, false);
                // It brings the message of this wait again too, but may no longer have those kept from an earlier one.
                if (wake) await this.giveBack(wake);
                if (!introduction) this.outbox = "";
                return this.halt("消息没有发出去，请看一下页面（登录、用量限制或人机验证）。你发一条消息就继续。");
            }
            this.outbox = "";
            for (const receipt of [...receipts, ...waiting]) await this.report(receipt, true);
            this.show();
        } finally {
            this.sending = false;
        }
        this.look();
    }

    /** Send the text; true once the page answers it. */
    private async submit(box: HTMLElement, text: string): Promise<boolean> {
        this.before = this.snapshot();
        this.ours = true;
        fill(box, text);
        const button = await this.until(() => this.site.sendButton(), SEND_MS);
        if (!button) {
            this.ours = false;
            clear(box);
            return false;
        }
        button.click();
        // A turn so short that its stop button was never seen shows as a new answer.
        const begun = await this.until(() => this.turn || (this.site.lastAnswer() !== this.before?.answer && !this.site.stopButton()), BEGIN_MS);
        if (begun && !this.turn) await this.begin();
        this.ours = false;
        return !!begun;
    }

    private async until<T>(probe: () => T, ms: number): Promise<T | undefined> {
        for (let left = ms; ; left -= 250) {
            this.look();
            const value = probe();
            if (value || left <= 0 || !this.session) return value || undefined;
            await this.link.after(250);
        }
    }

    // ------------------------------------------------------------ helpers

    private blocks(answer: Element): string[] {
        return codeBlocks(answer, (el) => this.site.readCode(el)).filter((b) => b.language === "nexus").map((b) => b.text);
    }

    private blocksKey(): string {
        const answer = this.site.lastAnswer();
        return answer ? this.blocks(answer).join("\n") : "";
    }

    private halt(why: string): void {
        this.stuck = why;
        this.show();
    }

    private show(): void {
        if (!this.session) this.link.show(this.armed ? "armed" : "off");
        else if (this.stuck) this.link.show("stuck", this.stuck);
        else if (!this.linked) this.link.show("stuck", "连不上 Nexus Host，正在重试");
        else this.link.show("on");
    }

    private event(name: string, extra: Record<string, unknown> = {}) {
        return { hook_event_name: name, session_id: this.session!, cwd: location.origin, title: this.site.title(), ...extra };
    }

    private hook(name: string, extra: Record<string, unknown> = {}): Promise<Answer> {
        return this.link.ask({ hook: { client: "web", input: this.event(name, extra) } });
    }

    private save(): Promise<void> {
        return this.store.set(this.session!, this.saved);
    }
}

// The background worker: one link to the host for every connected page. It holds no
// state of a conversation, so Chrome may end it at any time: the pages open their
// ports again and say what they speak for.
import { contractVersion } from "../../../contract/hook.json";
import { DEFAULT_SETTINGS, type Answer, type FromPage, type Settings, type State, type ToPage } from "./protocol";

const BEAT_MS = 15_000;
const SILENCE_MS = 45_000;
/** A page that reloads speaks for its session again within this time. */
const RELOAD_GRACE_MS = 10_000;

type Page = { port: chrome.runtime.Port; tab: number; session: string | null; shown?: [State, string] };
const pages = new Set<Page>();
const post = (page: Page, message: ToPage) => { try { page.port.postMessage(message); } catch { /* the page is gone */ } };

// ---------------------------------------------------------------- the link

let socket: WebSocket | null = null;
let ready = false;
let heardAt = 0;
let hostname = "";
let platform = "";
/** What to update when the host speaks another version of the protocol, "" when it is the same. */
let outdated = "";
let lastId = 0;
const waiting = new Map<number, (answer: Answer) => void>();

const settings = async (): Promise<Settings> => ({ ...DEFAULT_SETTINGS, ...(await chrome.storage.local.get("settings")).settings as Partial<Settings> | undefined });
const wanted = () => [...pages].some((p) => p.session !== null);

async function open() {
    if (socket || !wanted()) return;
    const { host, computer } = await settings();
    if (socket) return;
    const ws = socket = new WebSocket(`ws://${host}/api/link`);
    if (!platform) {
        const { os } = await chrome.runtime.getPlatformInfo();
        platform = os === "win" ? "win32" : os === "mac" ? "darwin" : "linux";
    }
    hostname = computer || "browser";
    ws.onmessage = (event) => {
        heardAt = Date.now();
        const frame = JSON.parse(String(event.data)) as Partial<Answer> & { id?: number; hostname?: string; contractVersion?: number };
        if (frame.hostname && !computer) hostname = frame.hostname;
        if (frame.contractVersion !== undefined) {
            outdated = frame.contractVersion === contractVersion ? ""
                : `扩展和 Nexus Host 的协议版本不同（扩展 ${contractVersion}，Host ${frame.contractVersion}），请更新${frame.contractVersion < contractVersion ? " Nexus Host" : "扩展"}`;
            for (const page of pages) if (page.shown) void show(page.tab, ...page.shown);
        }
        if (frame.id === undefined) return;
        const done = waiting.get(frame.id);
        waiting.delete(frame.id);
        done?.({ status: frame.status!, body: frame.body! });
    };
    const opened = () => {
        if (socket !== ws || ready) return;
        ready = true;
        heardAt = Date.now();
        for (const page of pages) post(page, { link: true });
    };
    ws.onopen = () => { ws.send(JSON.stringify({ beat: true })); opened(); };
    ws.onclose = () => { if (socket === ws) dropped(); };
}

function dropped() {
    socket?.close();
    socket = null;
    ready = false;
    for (const done of [...waiting.values()]) done({ status: 0, body: { error: "The link to the Nexus host ended." } });
    waiting.clear();
    for (const page of pages) post(page, { link: false });
}

function ask(body: object): Promise<Answer> {
    if (!socket || !ready) return Promise.resolve({ status: 0, body: { error: "The Nexus host is not reachable." } });
    const id = ++lastId;
    return new Promise((resolve) => {
        waiting.set(id, resolve);
        socket!.send(JSON.stringify({ id, ...body }));
    });
}

function beat() {
    if (ready && Date.now() - heardAt > SILENCE_MS) dropped();
    if (ready && !wanted() && !leaving.size) { dropped(); return; }
    if (ready) socket!.send(JSON.stringify({ beat: true }));
    else void open();
    for (const page of pages) if (page.session) post(page, { tick: true });
}
setInterval(beat, BEAT_MS);
// The interval ends with the worker; while the host is away nothing else keeps it up.
void chrome.alarms.create("beat", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener(beat);
chrome.storage.onChanged.addListener((changes) => { if (changes.settings) { dropped(); void open(); } });

// ---------------------------------------------------------------- the pages

const leaving = new Map<string, ReturnType<typeof setTimeout>>();

/** The session is over: at once when the user disconnected it, after a while when its page went away. */
function leave(session: string, afterMs: number) {
    clearTimeout(leaving.get(session));
    leaving.set(session, setTimeout(() => {
        void ask({ hook: { client: "web", input: input({ hook_event_name: "SessionEnd", session_id: session }) } }).then(() => leaving.delete(session));
    }, afterMs));
}

const input = (event: object) => ({ ...event, machine: { hostname, platform, environment: "Chrome", utcOffset: -new Date().getTimezoneOffset() } });

chrome.runtime.onConnect.addListener((port) => {
    const page: Page = { port, tab: port.sender!.tab!.id!, session: null };
    pages.add(page);
    port.onDisconnect.addListener(() => {
        pages.delete(page);
        if (page.session) leave(page.session, RELOAD_GRACE_MS);
    });
    port.onMessage.addListener((message: FromPage) => {
        if ("ask" in message) {
            const body = "hook" in message.ask ? { hook: { ...message.ask.hook, input: input(message.ask.hook.input) } } : message.ask;
            void ask(body).then((answer) => post(page, { id: message.id, answer }));
        } else if ("own" in message) {
            own(page, message.own, message.ended === true);
        } else if ("state" in message) {
            page.shown = [message.state, message.note];
            void show(page.tab, message.state, message.note);
        } else {
            setTimeout(() => post(page, { timer: message.timer }), message.ms);
        }
    });
});

function own(page: Page, session: string | null, ended: boolean) {
    if (session && [...pages].some((p) => p !== page && p.session === session)) {
        post(page, { refused: session });
        return;
    }
    if (page.session && page.session !== session) leave(page.session, ended ? 0 : RELOAD_GRACE_MS);
    page.session = session;
    // Chrome must not unload a tab that others can write to.
    chrome.tabs.update(page.tab, { autoDiscardable: session === null }).catch(() => { /* the tab is closed */ });
    if (!session) return;
    void chrome.scripting.executeScript({ target: { tabId: page.tab }, world: "MAIN", files: ["frames.js"] }).catch(() => { /* the tab is closed */ });
    clearTimeout(leaving.get(session));
    leaving.delete(session);
    if (ready) post(page, { link: true });
    else void open();
}

chrome.action.onClicked.addListener((tab) => {
    const page = [...pages].find((p) => p.tab === tab.id);
    if (page) post(page, { toggle: true });
    else if (tab.id !== undefined) void show(tab.id, "off", "这个页面不能接入。如果扩展刚更新过，请刷新页面。");
});

const BADGES: Record<State, [text: string, color: string, title: string]> = {
    off: ["", "#888888", "接入 Nexus"],
    armed: ["…", "#888888", "发出第一条消息后接入 Nexus，再点一次取消"],
    on: ["ON", "#1a7f37", "已接入 Nexus，再点一次断开"],
    waiting: ["1", "#9a6700", "有消息在等：输入框清空并停止打字 10 秒后送入"],
    stuck: ["!", "#cf222e", "需要你看一下"],
};
async function show(tabId: number, state: State, note: string) {
    if (state === "on" && outdated) [state, note] = ["stuck", outdated];
    const [text, color, title] = BADGES[state];
    try {
        await chrome.action.setBadgeText({ tabId, text });
        await chrome.action.setBadgeBackgroundColor({ tabId, color });
        await chrome.action.setTitle({ tabId, title: note ? `${title}\n${note}` : title });
    } catch { /* the tab is closed */ }
}

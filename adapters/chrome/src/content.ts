// The page script: connects one Conversation to the page's events and to the background worker.
import { Conversation, type Link, type Saved, type Store } from "./conversation";
import type { Answer, FromPage, ToPage } from "./protocol";
import { siteOf } from "./sites";

const site = siteOf(location.hostname);
if (site) {
    let port: chrome.runtime.Port;
    let lastId = 0;
    let owned: string | null = null;
    let shown = "off ";
    const answers = new Map<number, (answer: Answer) => void>();
    const timers = new Map<number, () => void>();
    const post = (message: FromPage) => { try { port.postMessage(message); } catch { /* reconnected below */ } };

    const link: Link = {
        ask: (ask) => new Promise((resolve) => {
            answers.set(++lastId, resolve);
            post({ id: lastId, ask });
        }),
        after: (ms) => new Promise((resolve) => {
            const timer = ++lastId;
            timers.set(timer, resolve);
            post({ timer, ms });
        }),
        own: (session, ended) => { owned = session; post({ own: session, ended }); },
        show: (state, note = "") => {
            if (shown === `${state} ${note}`) return;
            shown = `${state} ${note}`;
            post({ state, note });
        },
        frame: () => { document.dispatchEvent(new Event("nexus-frame")); },
    };
    const name = (session: string) => `conversation:${session}`;
    const store: Store = {
        get: async (session) => (await chrome.storage.local.get(name(session)))[name(session)] as Saved | undefined,
        set: (session, saved) => (saved ? chrome.storage.local.set({ [name(session)]: saved }) : chrome.storage.local.remove(name(session))),
    };
    const conversation = new Conversation(site, link, store);

    const open = () => {
        port = chrome.runtime.connect();
        port.onMessage.addListener((message: ToPage) => {
            if ("answer" in message) {
                answers.get(message.id)?.(message.answer);
                answers.delete(message.id);
            } else if ("timer" in message) {
                timers.get(message.timer)?.();
                timers.delete(message.timer);
            } else if ("link" in message) void conversation.linkChanged(message.link);
            else if ("refused" in message) conversation.refused(message.refused);
            else if ("toggle" in message) void conversation.toggle();
            else conversation.tick();
        });
        port.onDisconnect.addListener(() => {
            // Chrome ended the worker, or the extension was updated: then this script has no worker any more.
            for (const done of [...answers.values()]) done({ status: 0, body: { error: "The extension restarted." } });
            answers.clear();
            void conversation.linkChanged(false);
            if (!chrome.runtime?.id) { observer.disconnect(); return; }
            open();
            for (const done of [...timers.values()]) done();
            timers.clear();
            if (owned) post({ own: owned });
        });
    };

    let looking = false;
    const look = () => {
        if (looking) return;
        looking = true;
        queueMicrotask(() => { looking = false; conversation.look(); });
    };
    const observer = new MutationObserver(look);
    open();
    observer.observe(document.documentElement, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ["data-testid", "disabled", "aria-disabled", "class"] });
    document.addEventListener("keydown", (e) => conversation.key(e), true);
    document.addEventListener("compositionstart", () => conversation.compose(true), true);
    document.addEventListener("compositionend", () => conversation.compose(false), true);
    document.addEventListener("click", (e) => conversation.clicked(e), true);
    conversation.look();
}

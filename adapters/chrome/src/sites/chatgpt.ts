import type { Site } from "./site";

// The page as it was on 2026-12-29. Its labels are translated; the data attributes are not.
const primary = () => document.querySelector<HTMLButtonElement>("button[data-composer-primary-action]");

export const chatgpt: Site = {
    id: "chatgpt",
    // /c/<id>, and /g/<gpt or project>/c/<id>; a new chat has /c/local-chatgpt:<id> for a moment first
    conversation: (url) => url.pathname.match(/\/c\/([0-9a-f-]{16,})/)?.[1] ?? null,
    title: () => (document.title === "ChatGPT" ? "" : document.title),
    input: () => document.querySelector<HTMLElement>("[data-composer-markdown][contenteditable=true]"),
    sendButton() {
        const button = primary();
        return button?.type === "submit" && !button.disabled ? button : null;
    },
    // The same button starts the voice mode while the box is empty.
    stopButton() {
        const button = primary();
        return button?.type === "button" && !("composerVoiceStart" in button.dataset) ? button : null;
    },
    lastAnswer: () => [...document.querySelectorAll("[data-chatgpt-assistant-response] [data-response-body]")].at(-1) ?? null,
    readCode(element) {
        if (!element.matches("[data-client-defined-widget=code_block]")) return undefined;
        const block = element.querySelector<HTMLElement>("[data-language]");
        // A language the page can edit is shown in an editor that holds only the visible lines.
        const text = element.querySelector<HTMLElement>("[data-chatgpt-copy-code]")?.dataset.chatgptCopyCode
            ?? element.querySelector("[data-code-block-source] code")?.textContent
            ?? [...element.querySelectorAll(".cm-line")].map((line) => line.textContent).join("\n");
        return { element, language: block?.dataset.language ?? "", text };
    },
};

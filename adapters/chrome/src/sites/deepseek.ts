import type { Site } from "./site";

// The round button beside the box sends, spins or stops; only its icon tells which (seen 2026-12-29).
const SEND_ICON = "M8.3125 0.98";
const STOP_ICON = "M2 4.88";

function roundButton(): { button: HTMLElement; icon: string; spins: boolean } | null {
    const button = [...document.querySelectorAll<HTMLElement>(".ds-button--circle.ds-button--primary.ds-button--filled")].at(-1);
    return button ? { button, icon: button.querySelector("path")?.getAttribute("d") ?? "", spins: button.querySelector("rect") !== null } : null;
}

export const deepseek: Site = {
    id: "deepseek",
    conversation: (url) => url.pathname.match(/\/chat\/s\/([0-9a-f-]{16,})/)?.[1] ?? null,
    title: () => document.title.match(/^(.*) - DeepSeek$/)?.[1] ?? "",
    input: () => document.querySelector("textarea"),
    sendButton() {
        const round = roundButton();
        return round?.icon.startsWith(SEND_ICON) && !round.button.classList.contains("ds-button--disabled") ? round.button : null;
    },
    stopButton() {
        const round = roundButton();
        return round && (round.spins || round.icon.startsWith(STOP_ICON)) ? round.button : null;
    },
    lastAnswer: () => [...document.querySelectorAll(".ds-assistant-message-main-content")].at(-1) ?? null,
    readCode(element) {
        if (!element.classList.contains("md-code-block")) return undefined;
        return {
            element,
            language: element.querySelector(".md-code-block-banner span")?.textContent?.trim() ?? "",
            text: element.querySelector("pre")?.textContent ?? "",
        };
    },
};

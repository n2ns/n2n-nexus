import type { CodeBlock } from "../markdown";

/** What the extension must know about one chat site. Everything else is shared. */
export interface Site {
    /** First part of the session ID: <id>/<conversation>. */
    readonly id: string;
    /** The conversation the address names; null on a new chat that has none yet. */
    conversation(url: URL): string | null;
    /** The conversation's title, or "" while it has none. */
    title(): string;
    /** The box the user types in; null when the page shows none (signed out, a limit, a changed page). */
    input(): HTMLTextAreaElement | HTMLElement | null;
    /** The button that sends the box's content, when it can be pressed. */
    sendButton(): HTMLElement | null;
    /** The button that stops an answer: shown exactly while one is being written. */
    stopButton(): HTMLElement | null;
    /** The last answer on the page, without the model's reasoning. */
    lastAnswer(): Element | null;
    /** Reads a code block of an answer; undefined when the element is none. */
    readCode(element: Element): CodeBlock | undefined;
}

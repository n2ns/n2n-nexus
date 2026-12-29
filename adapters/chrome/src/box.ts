// The box the user types in: a textarea or a rich-text editor.

type Box = HTMLTextAreaElement | HTMLElement;

export function draft(box: Box): string {
    if ("value" in box) return box.value.trim();
    // Without what the page shows there but the user did not write, such as a suggested question.
    const written = box.cloneNode(true) as HTMLElement;
    for (const hint of written.querySelectorAll('[aria-hidden="true"]')) hint.remove();
    return (written.textContent ?? "").trim();
}

/** Puts the text into the empty box the way a paste does, so that the page's own code sees it. */
export function fill(box: Box, text: string): void {
    box.focus();
    if (box instanceof HTMLTextAreaElement) {
        // The page's framework replaces the property on the element: use the one of the prototype.
        Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, text);
        box.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertFromPaste", data: text }));
        return;
    }
    const data = new DataTransfer();
    data.setData("text/plain", text);
    box.dispatchEvent(new ClipboardEvent("paste", { bubbles: true, cancelable: true, clipboardData: data }));
}

export function clear(box: Box): void {
    if (box instanceof HTMLTextAreaElement) return fill(box, "");
    box.focus();
    document.getSelection()?.selectAllChildren(box);
    document.execCommand("delete");
}

// Runs in the page itself, once the user connected it. Chrome gives a hidden page no
// animation frames, and the sites draw an answer with them: it would stay half written.
// While the extension works in a hidden page it calls for frames with an event; at all
// other times the page's frames are Chrome's own.
{
    const FRAME = "nexus-frame";
    const page = window as unknown as Record<string, unknown>;
    if (!page[FRAME]) {
        Object.defineProperty(window, FRAME, { value: true });
        const request = window.requestAnimationFrame.bind(window);
        const cancel = window.cancelAnimationFrame.bind(window);
        const pending = new Map<number, FrameRequestCallback>();
        window.requestAnimationFrame = (callback) => {
            const id = request((time) => { pending.delete(id); callback(time); });
            pending.set(id, callback);
            return id;
        };
        window.cancelAnimationFrame = (id) => { pending.delete(id); cancel(id); };
        document.addEventListener(FRAME, () => {
            if (!document.hidden) return;
            const due = [...pending];
            pending.clear();
            for (const [id, callback] of due) {
                cancel(id);
                try { callback(performance.now()); } catch (error) { reportError(error); }
            }
        });
    }
}
export {};

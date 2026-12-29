/** A link (GET /api/link) as a program that keeps running opens it. */
import { until, type Host } from "./harness.js";

export type LinkAnswer<T> = { status: number; body: T & { error?: string } };

const links: WebSocket[] = [];

/** Close every link the test opened. */
export function closeLinks() {
    for (const ws of links.splice(0)) ws.close();
}

export async function openLink(host: Host, origin?: string) {
    // Node's WebSocket takes headers; a browser sets Origin itself.
    const ws = new WebSocket(`ws://127.0.0.1:${host.port}/api/link`, { headers: origin ? { Origin: origin } : {} } as unknown as string[]);
    const pending = new Map<number, (a: LinkAnswer<never>) => void>();
    /** The frames that answer no request, in their order. */
    const frames: Record<string, unknown>[] = [];
    let id = 0;
    ws.onmessage = (event) => {
        const frame = JSON.parse(String(event.data)) as LinkAnswer<never> & { id?: number };
        if (frame.id === undefined) frames.push(frame as unknown as Record<string, unknown>);
        else pending.get(frame.id)?.(frame);
    };
    await new Promise<void>((resolve, reject) => {
        ws.onopen = () => resolve();
        ws.onerror = () => reject(new Error("link refused"));
    });
    links.push(ws);
    const ask = <T>(body: object) => new Promise<LinkAnswer<T>>((resolve) => {
        pending.set(++id, resolve as (a: LinkAnswer<never>) => void);
        ws.send(JSON.stringify({ id, ...body }));
    });
    const close = async () => {
        ws.close();
        await until(() => ws.readyState === WebSocket.CLOSED);
    };
    return { ws, frames, ask, close };
}

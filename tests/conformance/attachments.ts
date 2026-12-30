import { expect } from "vitest";
import type { Host } from "./harness.js";

export const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=", "base64");

export async function upload(host: Host, body: Buffer) {
    const response = await fetch(`http://127.0.0.1:${host.port}/api/attachments`, {
        method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: new Uint8Array(body)
    });
    expect(response.status).toBe(200);
    return await response.json() as { attachmentId: string; size: number; sha256: string };
}

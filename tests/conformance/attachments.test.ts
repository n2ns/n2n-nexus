import { createHash } from "node:crypto";
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { closeLinks, openLink } from "./link.js";
import { png, upload } from "./attachments.js";

const host = useHost({ rateLimit: 0 });
afterEach(closeLinks);
const data = (op: string, key: string) => ({ data: { module: "nexus-attachments", op, key } });
const watch = data("watch", "meta/");
const get = (id: string, n: number) => data("get", `file/${id}/${n}`);

describe("attachments", () => {
    it("publishes a validated image once and restores the original after a restart", async () => {
        const phone = await openLink(host);
        expect((await phone.ask(watch)).body).toEqual({ items: [] });
        const info = await upload(host, png);
        const id = info.attachmentId;
        expect((await phone.ask(get(id, 0))).body).toEqual({ found: false });
        const send = { attachmentId: id, filename: "截图.png", text: "首页" };
        const result = await host.callTool("send_file", send);
        expect(result.status, result.body).toBe(200);
        const item = result.payload.result;
        expect(item).toMatchObject({ ...info, ...send, mimeType: "image/png", width: 1, height: 1, session: "conformance" });
        expect((await host.callTool("send_file", send)).payload.result).toEqual(item);
        await until(() => phone.frames.some(f => f.changed));
        const key = "meta/" + id;
        const value = { ...(item as object), type: "file", way: "media" };
        expect(phone.frames.filter(f => f.changed)).toEqual([{ changed: { module: "nexus-attachments", key, value } }]);
        expect((await phone.ask(data("delete", key))).status).toBe(400);
        await phone.close();
        await host.restart();
        const again = await openLink(host);
        expect((await again.ask(watch)).body).toEqual({ items: [{ key, value }] });
        expect((await again.ask(get(id, 0))).body).toEqual({ found: true, value: png.toString("base64") });
    });

    it("keeps non-images out of previews and downloads a file sent while offline in chunks", async () => {
        const file = Buffer.alloc(1024 * 1024 + 3, 0xfe);
        const info = await upload(host, file);
        expect(info.sha256).toBe(createHash("sha256").update(file).digest("hex"));
        const args = { attachmentId: info.attachmentId, filename: "raw.bin" };
        expect((await host.callTool("send_file", { ...args, filename: "../bad" })).status).toBe(400);
        const result = await host.callTool("send_file", args);
        expect(result.payload.result).toMatchObject({ ...info, filename: "raw.bin", chunkSize: 1024 * 1024 });
        expect(result.payload.result).not.toHaveProperty("width");
        const phone = await openLink(host);
        expect((await phone.ask(watch)).body).toMatchObject({ items: expect.arrayContaining([expect.objectContaining({ value: { ...(result.payload.result as object), type: "file", way: "media" } })]) });
        const chunks = [];
        for (const index of [0, 1]) {
            const { body } = await phone.ask<{ value: string }>(get(info.attachmentId, index));
            chunks.push(Buffer.from(body.value, "base64"));
        }
        expect(Buffer.concat(chunks).equals(file)).toBe(true);
        expect((await phone.ask(get(info.attachmentId, 2))).body).toEqual({ found: false });
    });

    it("checks binary content type, origin, chosen Host and empty uploads", async () => {
        const post = (headers: Record<string, string>) => fetch(`http://127.0.0.1:${host.port}/api/attachments`, {
            method: "POST", headers: { "Content-Type": "application/octet-stream", ...headers }
        });
        expect((await post({ "Content-Type": "application/json" })).status).toBe(415);
        expect((await post({ Origin: "https://example.org" })).status).toBe(403);
        expect((await post({ "X-Nexus-Host": "other-host" })).status).toBe(421);
        expect((await post({})).status).toBe(400);
    });
});

import { createHash, randomUUID } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";
import { expect, it, vi } from "vitest";

import { NexusServer } from "../src/server/nexus.js";
import { TOOLS_CONTRACT } from "./conformance/harness.js";
import { listen } from "./helpers/http.js";

it("streams local files, publishes verified uploads once and keeps paths out of the host call", async () => {
    const directory = await mkdtemp(join(tmpdir(), "nexus-attachments-"));
    const filename = "图 1.png";
    const path = join(directory, filename);
    const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=", "base64");
    const uploads: { data: Buffer; type?: string; size?: string }[] = [];
    const calls: unknown[] = [];
    const attachmentId = randomUUID();
    let digest = createHash("sha256").update(bytes).digest("hex");
    const result = {
        attachmentId, filename, size: bytes.length, sha256: digest, chunkSize: 1024, session: "codex:a",
        name: "codex", text: "预览", sentAt: new Date().toISOString(), mimeType: "image/png", width: 1, height: 1
    };
    const tools = TOOLS_CONTRACT.tools.filter(t => ["send_image", "send_file"].includes(t.name));
    const host = await listen((req, res) => {
        if (req.url === "/api/tools") return res.end(JSON.stringify({ tools }));
        const chunks: Buffer[] = [];
        req.on("data", b => chunks.push(b));
        req.on("end", () => {
            const data = Buffer.concat(chunks);
            if (req.url === "/api/attachments") {
                uploads.push({ data, type: req.headers["content-type"], size: req.headers["content-length"] });
                res.end(JSON.stringify({ attachmentId, size: data.length, sha256: digest }));
            } else {
                calls.push(JSON.parse(data.toString()));
                // Refresh the tool list and retry the call with the same upload.
                if (calls.length === 1) res.writeHead(412);
                res.end(JSON.stringify({ ok: true, result }));
            }
        });
    });
    vi.stubEnv("NEXUS_ENDPOINT", host.endpoint);
    vi.stubEnv("NEXUS_INSTANCE_ID", "attachment-test");
    const proxy = new NexusServer();
    const client = new Client({ name: "codex-mcp-client", version: "1" });
    try {
        await writeFile(path, bytes);
        const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
        await proxy.run({ transport: serverSide });
        await client.connect(clientSide);
        const listed = (await client.listTools()).tools;
        expect(listed.map(t => t.name)).toEqual(["send_image", "send_file"]);
        for (const tool of listed) {
            expect(Object.keys(tool.inputSchema.properties!).sort()).toEqual(["path", "text"]);
            expect(tool.inputSchema.required).toEqual(["path"]);
            const sent = await client.callTool({
                name: tool.name, arguments: { path, text: "预览" }, _meta: { sessionId: "a" }
            });
            expect(sent.structuredContent).toEqual(result);
            expect(calls.at(-1)).toMatchObject({
                tool: tool.name, caller: { client: "codex", sessionId: "a" }, args: { attachmentId, filename, text: "预览" }
            });
        }
        expect(calls[0]).toEqual(calls[1]);
        expect(JSON.stringify(calls)).not.toContain("path");
        expect(uploads).toEqual(Array(2).fill({ data: bytes, type: "application/octet-stream", size: String(bytes.length) }));

        for (const invalid of [directory, filename]) {
            expect((await client.callTool({ name: "send_file", arguments: { path: invalid } })).isError).toBe(true);
        }
        expect(uploads).toHaveLength(2);
        digest = "0".repeat(64);
        expect((await client.callTool({ name: "send_file", arguments: { path } })).isError).toBe(true);
        expect(uploads).toHaveLength(3);
        expect(calls).toHaveLength(3);
    } finally {
        await client.close();
        await proxy.shutdown();
        await host.close();
        vi.unstubAllEnvs();
        await rm(directory, { recursive: true, force: true });
    }
});

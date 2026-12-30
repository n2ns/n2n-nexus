// Project tools: sync, update, rename and delete.
import { describe, expect, it } from "vitest";
import { localTime, useHost } from "./harness.js";

type Manifest = { id: string; name: string; description: string };

const host = useHost();
const project = (projectId: string, includeDocs = true) =>
    host.callTool<{ manifest: Manifest; internalDocs?: string }>("get_project", { projectId, includeDocs }, "ide-a");

describe("project tools", () => {
    it("sync_project_assets -> update_project -> rename_project -> host_delete_project: one source of truth", async () => {
        const manifestA = {
            id: "proj-demo",
            name: "Demo Project",
            description: "Original",
            techStack: ["node"],
            relations: [],
            lastUpdated: localTime(Date.now()),
            repositoryUrl: "https://example.com/demo",
            localPath: "/tmp/demo",
            endpoints: [{ name: "api", url: "http://localhost:3000", description: "main" }],
            apiSpec: [{ method: "GET", path: "/health", summary: "health" }]
        };
        const sync = await host.callTool<{ ok: boolean; projectId: string }>("sync_project_assets", { manifest: manifestA, internalDocs: "# Internal Notes" }, "ide-a");
        expect(sync.status).toBe(200);
        expect(sync.payload.result).toMatchObject({ ok: true, projectId: "proj-demo" });

        const synced = await project("proj-demo");
        expect(synced.payload.result?.manifest).toMatchObject({ id: "proj-demo", name: "Demo Project", description: "Original", techStack: ["node"] });
        expect(synced.payload.result?.internalDocs).toContain("Internal Notes");
        expect((await project("proj-demo", false)).payload.result).not.toHaveProperty("internalDocs");

        const update = await host.callTool("update_project", { projectId: "proj-demo", patch: { description: "Updated" } }, "ide-a");
        expect(update.status).toBe(200);
        expect((await project("proj-demo")).payload.result?.manifest.description).toBe("Updated");

        const rename = await host.callTool<{ ok: boolean; newId: string }>("rename_project", { oldId: "proj-demo", newId: "proj-demo-renamed" }, "ide-a");
        expect(rename.status).toBe(200);
        expect(rename.payload.result?.newId).toBe("proj-demo-renamed");
        const old = await project("proj-demo");
        expect(old.status).toBe(400);
        expect(old.payload.error).toContain("not found");
        const renamed = await project("proj-demo-renamed");
        expect(renamed.payload.result?.manifest).toMatchObject({ id: "proj-demo-renamed", description: "Updated" });
        expect(renamed.payload.result?.internalDocs).toContain("Internal Notes");   // the docs moved with it

        const remove = await host.callTool("host_delete_project", { projectId: "proj-demo-renamed" }, "ide-a");
        expect(remove.status).toBe(200);
        expect((await project("proj-demo-renamed")).status).toBe(400);
        const search = await host.callTool<{ count: number }>("search_projects", { query: "proj-demo" });
        expect(search.payload.result?.count).toBe(0);
        expect((await host.callTool("host_delete_project", { projectId: "proj-demo-renamed" }, "ide-a")).status).toBe(400);
    });
});

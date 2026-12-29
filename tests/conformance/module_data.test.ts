// The data of modules, on GET /api/link: any JSON under the module's keys, and word of every change.
import { afterEach, describe, expect, it } from "vitest";
import { until, useHost } from "./harness.js";
import { closeLinks, openLink } from "./link.js";

const host = useHost();
afterEach(closeLinks);

type Body = { found?: boolean; value?: unknown; items?: { key: string; value: unknown }[] };
async function link() {
    const { frames, ask, ...rest } = await openLink(host);
    return {
        ...rest,
        data: (module: string, op: string, key?: string, value?: unknown) => ask<Body>({ data: { module, op, key, value } }),
        changes: () => frames.filter((f) => "changed" in f).map((f) => f.changed),
    };
}

describe("module data", () => {
    it("keeps any JSON per module and key, across a restart", async () => {
        let one = await link();
        expect((await one.data("memory", "get", "a")).body).toEqual({ found: false });
        for (const [key, value] of [["a", { x: [1, "二"] }], ["b/1", null], ["b/2", 0], ["b%", "x"]] as const) expect((await one.data("memory", "put", key, value)).status).toBe(200);
        await one.data("reminder", "put", "a", "other");
        await one.data("memory", "put", "b/2", 2);
        await host.restart();
        one = await link();
        expect((await one.data("memory", "get", "a")).body).toEqual({ found: true, value: { x: [1, "二"] } });
        expect((await one.data("memory", "list", "b/")).body.items).toEqual([{ key: "b/1", value: null }, { key: "b/2", value: 2 }]);
        expect((await one.data("memory", "list")).body.items!.map((i) => i.key)).toEqual(["a", "b%", "b/1", "b/2"]);
        await one.data("memory", "delete", "a");
        expect((await one.data("memory", "get", "a")).body).toEqual({ found: false });
    });

    it("answers a watch with the values and then tells every change in order, to the writer as well", async () => {
        const [one, two] = [await link(), await link()];
        await one.data("todo", "put", "list/1", 1);
        expect((await two.data("todo", "watch", "list/")).body.items).toEqual([{ key: "list/1", value: 1 }]);
        await one.data("todo", "watch", "");
        await two.data("todo", "put", "list/1", 2);
        await one.data("todo", "put", "other", 1);
        await one.data("other", "put", "list/1", 1);
        await one.data("todo", "delete", "list/1");
        await one.data("todo", "delete", "list/1");
        const [changed, deleted] = [{ module: "todo", key: "list/1", value: 2 }, { module: "todo", key: "list/1", deleted: true }];
        await until(() => two.changes().length === 2);
        expect(two.changes()).toEqual([changed, deleted]);
        expect(one.changes()).toEqual([changed, { module: "todo", key: "other", value: 1 }, deleted]);
        await two.close();
        expect((await one.data("todo", "put", "list/1", 3)).status).toBe(200);
    });

    it.each([["Memory", "get", "a"], ["memory", "take", "a"], ["memory", "put", "a"], ["memory", "get", ""], ["memory", "get", "k".repeat(301)]])("refuses %s %s", async (module, op, key) => {
        expect(await (await link()).data(module, op, key)).toMatchObject({ status: 400, body: { error: expect.stringContaining("data:") } });
    });
});

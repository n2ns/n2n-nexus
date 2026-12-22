import { describe, expect, it } from "vitest";
import { hookOwner, processStamps } from "../src/cli/process-stamp.js";

describe("monitor process identity", () => {
    it("ignores invalid PIDs without querying the process group", async () => {
        expect(await processStamps([0, -1, NaN, Infinity, 1.1, 2 ** 32])).toEqual(new Map());
    });

    it("returns stable process start stamps in a mixed batch", async () => {
        const first = await processStamps([process.pid, process.pid, process.ppid, -1]);
        expect(first.get(process.pid)).toBeTruthy();
        expect(first.has(-1)).toBe(false);
        const next = await processStamps([process.pid]);
        expect(next.get(process.pid)).toBe(first.get(process.pid));
    }, 15000);

    it("matches the hook owner's birth time to a subsequent batch", async () => {
        const owner = await hookOwner();
        expect(owner?.pid).toBeGreaterThan(1);
        expect(owner?.stamp).toBeTruthy();
        if (owner) expect((await processStamps([owner.pid])).get(owner.pid)).toBe(owner.stamp);
    }, 15000);
});

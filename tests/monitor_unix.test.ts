import { EventEmitter } from "node:events";
import { afterEach, expect, it, vi } from "vitest";
import { monitorSession } from "../src/cli/session-monitor.js";
import { processStamps } from "../src/cli/process-stamp.js";

const io = vi.hoisted(() => ({
    read: vi.fn(), stat: vi.fn(), unlink: vi.fn(), connect: vi.fn(), server: vi.fn()
}));
vi.mock("node:fs/promises", async importOriginal => ({ ...await importOriginal<typeof import("node:fs/promises")>(), readFile: io.read }));
vi.mock("node:fs", async importOriginal => ({ ...await importOriginal<typeof import("node:fs")>(), lstatSync: io.stat, unlinkSync: io.unlink }));
vi.mock("node:net", async importOriginal => ({ ...await importOriginal<typeof import("node:net")>(), createServer: io.server, createConnection: io.connect }));

const platform = Object.getOwnPropertyDescriptor(process, "platform")!;
afterEach(() => {
    Object.defineProperty(process, "platform", platform);
    vi.resetAllMocks();
});

it("distinguishes an unreaped Linux zombie from an unreadable process", async () => {
    Object.defineProperty(process, "platform", { value: "linux" });
    io.read.mockResolvedValueOnce("12 (a ) b) Z 1").mockRejectedValueOnce(new Error("gone"));
    expect(await processStamps([12, 13])).toEqual(new Map([[12, "exited"]]));
});

it.each(["timeout", "replaced", "stale"])("handles a macOS socket collision: %s", async scenario => {
    Object.defineProperty(process, "platform", { value: "darwin" });
    const inode = { ino: 11, dev: 1, isSocket: () => true, uid: process.getuid?.() };
    io.stat.mockReturnValueOnce(inode).mockReturnValue({ ...inode, ino: scenario === "replaced" ? 12 : 11 });
    const server = Object.assign(new EventEmitter(), { listen: vi.fn() });
    server.listen.mockImplementationOnce(() => server.emit("error", Object.assign(new Error(), { code: "EADDRINUSE" })))
        .mockImplementationOnce(() => server.emit("error", new Error("end test")));
    io.server.mockReturnValue(server);
    const socket = Object.assign(new EventEmitter(), { setTimeout: vi.fn(), destroy: () => socket.emit("close") });
    io.connect.mockImplementation(() => {
        queueMicrotask(() => {
            if (scenario === "timeout") socket.setTimeout.mock.calls[0][1]();
            else socket.emit("error", { code: "ECONNREFUSED" });
        });
        return socket;
    });
    await expect(monitorSession("http://127.0.0.1:1", { client: "pi", pid: 12, session: "a", token: "t" })).rejects.toThrow("end test");
    expect(io.unlink).toHaveBeenCalledTimes(scenario === "stale" ? 1 : 0);
});

import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { afterEach, expect, it, vi } from "vitest";
import { spawnSync } from "node:child_process";
import { updateGlobalClient } from "../src/cli/auto-update.js";
import { localHostCommand, runUpdate } from "../src/cli/update.js";

vi.mock("node:child_process", async (original) => ({ ...(await original<typeof import("node:child_process")>()), spawnSync: vi.fn() }));
vi.mock("../src/cli/auto-update.js", () => ({ updateGlobalClient: vi.fn(), NotGlobalClientError: class extends Error {} }));

function statusResult(text: string, status = 0) {
    return { status, signal: null, output: [], pid: 42, stdout: Buffer.from(text), stderr: Buffer.alloc(0) };
}

afterEach(() => {
    vi.restoreAllMocks();
    vi.resetAllMocks();
    vi.unstubAllEnvs();
});

it("updates both installations through the one command and reports a host failure even if the client succeeds", async () => {
    const dir = path.resolve("example-host-dir");
    vi.stubEnv("PATH", dir);
    const binary = path.join(dir, process.platform === "win32" ? "n2n-nexus-host.exe" : "n2n-nexus-host");
    vi.spyOn(fs, "statSync").mockImplementation(file => {
        if (file !== binary) throw Object.assign(new Error("missing"), { code: "ENOENT" });
        return { isFile: () => true } as fs.Stats;
    });
    vi.mocked(spawnSync).mockReturnValueOnce(statusResult("N2N Nexus Host dev"))
        .mockReturnValueOnce(statusResult("", 1));
    expect(await runUpdate([])).toBe(1);
    expect(spawnSync).toHaveBeenCalledWith(binary, ["auto-update", "run"], expect.anything());
    expect(updateGlobalClient).toHaveBeenCalledOnce();
});

it("updates the local client when the host runs on another machine", async () => {
    vi.spyOn(fs, "statSync").mockImplementation(() => { throw Object.assign(new Error("missing"), { code: "ENOENT" }); });
    expect(await runUpdate([])).toBe(0);
    expect(spawnSync).not.toHaveBeenCalled();
    expect(updateGlobalClient).toHaveBeenCalledOnce();
});

it("never executes a scheduler script from the user profile through the manual command", async () => {
    vi.spyOn(fs, "statSync").mockImplementation(file => {
        if (/[\\/]updates[\\/]host\.(sh|ps1)$/.test(String(file))) return { isFile: () => true } as fs.Stats;
        throw Object.assign(new Error("missing"), { code: "ENOENT" });
    });
    expect(await runUpdate([])).toBe(0);
    expect(spawnSync).not.toHaveBeenCalled();
});

it("prefers the branded Windows installation even with the old default on PATH", () => {
    const local = path.resolve("Local");
    const old = path.join(local, "Programs", "n2n-nexus-host");
    const next = path.join(local, "Programs", "N2N Nexus", "n2n-nexus-host.exe");
    vi.stubEnv("LOCALAPPDATA", local);
    vi.stubEnv("PATH", old);
    const legacy = path.join(old, "n2n-nexus-host.exe");
    const files = new Set([next, legacy]);
    vi.spyOn(fs, "statSync").mockImplementation(file => ({ isFile: () => files.has(String(file)) }) as fs.Stats);
    vi.mocked(spawnSync).mockReturnValue(statusResult("N2N Nexus Host dev"));
    const original = process.platform;
    try {
        Object.defineProperty(process, "platform", { value: "win32" });
        expect(localHostCommand()?.exe).toBe(next);
        vi.stubEnv("PATH", "");
        expect(localHostCommand()?.exe).toBe(next);
        const pending = path.join(path.dirname(next), ".n2n-nexus-host-migration-pending");
        files.add(pending);
        expect(localHostCommand()?.exe).toBe(legacy);
        files.delete(pending);
        files.delete(next);
        expect(localHostCommand()?.exe).toBe(legacy);
        const custom = path.resolve("custom");
        files.add(path.join(custom, "n2n-nexus-host.exe"));
        vi.stubEnv("PATH", custom);
        expect(localHostCommand()?.exe).toBe(path.join(custom, "n2n-nexus-host.exe"));
    } finally {
        Object.defineProperty(process, "platform", { value: original });
    }
});

it("uses Homebrew paths on macOS without probing Windows program directories", () => {
    vi.stubEnv("PATH", "");
    vi.stubEnv("LOCALAPPDATA", path.resolve("Local"));
    const stat = vi.spyOn(fs, "statSync").mockImplementation(file => ({
        isFile: () => file === path.join("/usr/local/bin", "n2n-nexus-host"),
    }) as fs.Stats);
    vi.mocked(spawnSync).mockReturnValue(statusResult("N2N Nexus Host dev"));
    const original = process.platform;
    try {
        Object.defineProperty(process, "platform", { value: "darwin" });
        expect(localHostCommand()?.exe).toBe(path.join("/usr/local/bin", "n2n-nexus-host"));
        expect(stat.mock.calls.map(([file]) => file)).toEqual([
            path.join("/opt/homebrew/bin", "n2n-nexus-host"),
            path.join("/usr/local/bin", "n2n-nexus-host"),
        ]);
    } finally {
        Object.defineProperty(process, "platform", { value: original });
    }
});

it.each(["win32", "darwin"])("finds the host in its install folder on %s when PATH has an incompatible host", platform => {
    const local = path.resolve("Local");
    const other = path.resolve("other");
    const name = platform === "win32" ? "n2n-nexus-host.exe" : "n2n-nexus-host";
    const programs = platform === "win32" ? path.join(local, "Programs") : path.join(os.homedir(), "Applications");
    const installed = path.join(programs, "N2N Nexus", name);
    const custom = path.join(other, name);
    vi.stubEnv("LOCALAPPDATA", local);
    vi.stubEnv("PATH", other);
    vi.spyOn(fs, "statSync").mockImplementation(file => ({ isFile: () => file === installed || file === custom }) as fs.Stats);
    vi.mocked(spawnSync).mockImplementation(file => file === custom ? statusResult("Another Host") : statusResult("N2N Nexus Host 1.2.3"));
    const original = process.platform;
    try {
        Object.defineProperty(process, "platform", { value: platform });
        expect(localHostCommand()).toEqual({ exe: installed, args: ["auto-update", "run"] });
        expect(spawnSync).toHaveBeenCalledWith(installed, ["auto-update", "status"], expect.anything());
    } finally {
        Object.defineProperty(process, "platform", { value: original });
    }
});

it("does not run a host updater that lacks status, and still upgrades the client", async () => {
    vi.stubEnv("PATH", path.resolve("legacy"));
    vi.spyOn(fs, "statSync").mockImplementation(() => ({ isFile: () => true }) as fs.Stats);
    vi.mocked(spawnSync).mockReturnValue(statusResult("", 2));
    expect(await runUpdate([])).toBe(0);
    expect(spawnSync).not.toHaveBeenCalledWith(expect.anything(), ["auto-update", "run"], expect.anything());
    expect(updateGlobalClient).toHaveBeenCalledOnce();
});

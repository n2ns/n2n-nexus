import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { runInstall } from "../src/cli/install.js";
import * as entryModule from "../src/cli/entry.js";
import { antigravityHookCommand, cmdHookProblem, hookCommand, isOurCodexHook, isOurs, parseAntigravityHookCommand, parseHookCommand } from "../src/cli/hook-command.js";

// install launches claude / codex through spawnClientSync; these tests never run the real clients.
vi.mock("../src/cli/client-command.js", () => ({ spawnClientSync: vi.fn(() => ({ status: 0, stdout: "", stderr: "" })) }));

let dir: string;
let entry: string;
const endpoint = "http://127.0.0.1:5688/?label=$nexus&quote='";

beforeEach(() => {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), "n2n-nexus $user's-"));
    entry = path.join(dir, "entry \u2018O\u2019Connor script.cjs");
    fs.writeFileSync(entry, "process.stdout.write(JSON.stringify({ args: process.argv.slice(2), input: require('node:fs').readFileSync(0, 'utf8') }));");
    vi.stubEnv("CODEX_HOME", dir);
    vi.stubEnv("CLAUDE_CONFIG_DIR", dir);
    vi.stubEnv("HOME", dir);
    vi.stubEnv("USERPROFILE", dir);
});

afterEach(() => {
    vi.unstubAllEnvs();
    fs.rmSync(dir, { recursive: true, force: true });
});

type Entry = { command: string; commandWindows?: string };
function install(client: "codex" | "claude"): Entry[] {
    expect(runInstall({ action: "install", client, node: process.execPath, entry, endpoint })).toBe(0);
    const file = path.join(dir, client === "codex" ? "hooks.json" : "settings.json");
    const config = JSON.parse(fs.readFileSync(file, "utf8")) as { hooks: Record<string, Array<{ hooks: Entry[] }>> };
    return Object.values(config.hooks).flatMap((groups) => groups.flatMap((group) => group.hooks));
}

it("reinstalls and removes hooks from a checkout whose path omits the package name", () => {
    entry = "/tmp/worker's copy/build/index.js";
    const mock = vi.spyOn(entryModule, "entryScript").mockReturnValue(entry);
    try {
        for (const client of ["claude", "codex"] as const) {
            const first = install(client);
            expect(install(client)).toEqual(first);
            if (client === "codex") expect(first.every((h) => isOurCodexHook(h.command) && isOurCodexHook(h.commandWindows!))).toBe(true);
            // A fixed Node path: the macOS CI runs Node from a folder named after the package.
            expect(isOurs({ command: hookCommand("/usr/bin/node", "/tmp/other/build/index.js", client) }, client)).toBe(false);
            expect(runInstall({ action: "uninstall", client })).toBe(0);
            const file = path.join(dir, client === "codex" ? "hooks.json" : "settings.json");
            expect(JSON.parse(fs.readFileSync(file, "utf8")).hooks).toEqual({});
        }
        for (const platform of ["win32", "linux"] as const) {
            const command = antigravityHookCommand(process.execPath, entry, "Stop", undefined, platform);
            expect(parseAntigravityHookCommand(command)?.entry).toBe(entry);
        }
    } finally {
        mock.mockRestore();
    }
});

describe("Codex Windows hooks", () => {
    it("writes a PowerShell command for every Codex lifecycle event", () => {
        const entries = install("codex");
        expect(entries).toHaveLength(6);
        for (const hook of entries) {
            expect(hook.commandWindows).toMatch(/^& '/);
            expect(hook.commandWindows).toContain("$user''s-");
            expect(hook.commandWindows).toContain("'hook' 'codex' '--endpoint' 'http://127.0.0.1:5688/?label=$nexus&quote='''");
            expect(hook.command.replace(/ --wait$/, "")).toBe(hookCommand(process.execPath, entry, "codex", endpoint));
        }
    });

    it("refuses to install from an npx cache given as a Windows path", () => {
        const npx = String.raw`C:\Users\u\AppData\Local\npm-cache\_npx\0123abcd\node_modules\n2n-nexus\build\index.js`;
        const stderr = vi.spyOn(process.stderr, "write").mockImplementation(() => true);
        try {
            expect(runInstall({ action: "install", client: "claude", node: process.execPath, entry: npx })).toBe(1);
            expect(String(stderr.mock.calls[0]?.[0])).toContain("npx cache");
        } finally {
            stderr.mockRestore();
        }
        expect(fs.existsSync(path.join(dir, "settings.json"))).toBe(false);
    });

    it("leaves Claude hook commands unchanged", () => {
        for (const hook of install("claude")) expect(hook.commandWindows).toBeUndefined();
    });

    it.runIf(process.platform === "win32")("executes the installed command in Windows PowerShell with literal arguments and stdin", () => {
        const hook = install("codex")[0];
        const script = path.join(dir, "hook.ps1");
        fs.writeFileSync(script, "\uFEFF" + hook.commandWindows!);
        const input = JSON.stringify({ hook_event_name: "SessionStart", session_id: "installation-test" });
        const result = spawnSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script], { encoding: "utf8", input });
        expect(result.status, result.stderr).toBe(0);
        expect(JSON.parse(result.stdout)).toEqual({ args: ["hook", "codex", "--endpoint", endpoint], input });
    }, 30_000); // Windows PowerShell can take seconds to start on a CI runner
});

describe("Antigravity Windows hooks", () => {
    it("encodes every argument, quotes and cmd metacharacters included, so that it reads back unchanged", () => {
        const trickyEntry = path.join(dir, "entry \u2018O\u2019\u201a\u201bConnor script.cjs");
        const trickyEndpoint = "http://127.0.0.1:5688/?label=$nexus&quote='\u201a\u201b";
        for (const event of ["SessionStart", "PreInvocation", "Stop"]) {
            const command = antigravityHookCommand(process.execPath, trickyEntry, event, trickyEndpoint, "win32");
            const encoded = /^powershell -NoProfile -NonInteractive -EncodedCommand ([A-Za-z0-9+/=]+)$/.exec(command)?.[1];
            expect(encoded).toBeDefined();
            // PowerShell 5.1 treats U+201A (‚) and U+201B (‛) as single-quote delimiters too: both must be doubled.
            expect(Buffer.from(encoded!, "base64").toString("utf16le")).toContain("\u201a\u201a\u201b\u201b");
            expect(parseAntigravityHookCommand(command)).toEqual({ node: process.execPath, entry: trickyEntry, event, endpoint: trickyEndpoint });
        }
    });

    it.runIf(process.platform !== "win32")("quotes Unix hook commands so sh -c preserves $, quotes and & without variable expansion", async () => {
        const { hookCommand, parseHookCommand, hookEndpoint } = await import("../src/cli/hook-command.js");
        const cmd = hookCommand(process.execPath, entry, "codex", endpoint);
        expect(parseHookCommand(cmd)).toEqual({ node: process.execPath, entry });
        expect(hookEndpoint(cmd)).toBe(endpoint);
        const input = JSON.stringify({ hook_event_name: "SessionStart", session_id: "unix-shell-test" });
        const result = spawnSync("sh", ["-c", cmd], { encoding: "utf8", input });
        expect(result.status, result.stderr).toBe(0);
        expect(JSON.parse(result.stdout)).toEqual({ args: ["hook", "codex", "--endpoint", endpoint], input });

        for (const shellSensitive of ["http://[::1]:5688", "http://127.0.0.1:5688/?q=1", "#comment-like", "~/local"]) {
            const c = hookCommand(process.execPath, entry, "codex", shellSensitive);
            expect(c, shellSensitive).toContain(`--endpoint '${shellSensitive}'`);
            expect(hookEndpoint(c)).toBe(shellSensitive);
            const agy = antigravityHookCommand(process.execPath, entry, "Stop", shellSensitive, "linux");
            expect(agy, shellSensitive).toContain(`--endpoint '${shellSensitive}'`);
            expect(parseAntigravityHookCommand(agy)?.endpoint).toBe(shellSensitive);
        }
    });

    it.runIf(process.platform === "win32")("runs the installed command through cmd /c, as Antigravity does, with literal arguments and stdin", () => {
        expect(runInstall({ action: "install", client: "antigravity", node: process.execPath, entry, endpoint })).toBe(0);
        const hooks = JSON.parse(fs.readFileSync(path.join(dir, ".gemini", "config", "hooks.json"), "utf8")) as Record<string, Record<string, Array<{ command: string }>>>;
        const command = hooks["n2n-nexus"].Stop[0].command;
        const input = JSON.stringify({ hookEventName: "Stop", conversationId: "installation-test" });
        const result = spawnSync(process.env.comspec || "cmd.exe", ["/d", "/c", command], { encoding: "utf8", input, windowsVerbatimArguments: true });
        expect(result.status, result.stderr).toBe(0);
        expect(JSON.parse(result.stdout)).toEqual({ args: ["hook", "antigravity", "Stop", "--endpoint", endpoint], input });
    }, 30_000);
});

it("accepts for Mr Six on Windows only a hook command that cmd.exe passes on as it is written", () => {
    const node = String.raw`C:\Program Files\nodejs\node.exe`;
    const script = String.raw`C:\Users\O'Connor & Co (x86)\AppData\Roaming\npm\node_modules\n2n-nexus\build\index.js`;
    expect(cmdHookProblem(node, script, "http://127.0.0.1:5688")).toBeUndefined();
    expect(cmdHookProblem(node, script, "discover")).toBeUndefined();
    // Such a command is the same text for cmd.exe and for sh, and reads back to the same paths.
    const command = hookCommand(node, script, "mr-six", "http://127.0.0.1:5688");
    expect(command).toBe(`"${node}" "${script}" hook mr-six --endpoint http://127.0.0.1:5688`);
    expect(parseHookCommand(command)).toEqual({ node, entry: script });

    for (const bad of [String.raw`C:\Users\%USERNAME%\node.exe`, String.raw`\\server\share\node.exe`, String.raw`C:\a$b\node.exe`, "C:\\a`b\\node.exe", "C:\\nodejs\\"]) {
        expect(cmdHookProblem(bad, script), bad).toContain("Node path");
        expect(cmdHookProblem(node, bad), bad).toContain("path of n2n-nexus");
    }
    for (const endpoint of ["http://127.0.0.1:5688/?a=1&b=2", "http://host/a b", "http://host/%41", "http://host/'x'"]) {
        expect(cmdHookProblem(node, script, endpoint), endpoint).toContain("endpoint");
    }
});

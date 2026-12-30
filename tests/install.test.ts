import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fs from "node:fs";
import path from "node:path";

import { ENTRY, REPO, runCliSync } from "./helpers/cli.js";
import { cleanupExecutables, executablePath, writeExecutable } from "./helpers/executable.js";

import { INSTRUCTIONS, instructionsFor, refreshHooks, runInstall } from "../src/cli/install.js";
import { npxFor, satisfiesEngines } from "../src/cli/node-runtime.js";
import { antigravityHookCommand, isOurCodexHook, parseAntigravityHookCommand } from "../src/cli/hook-command.js";
import { RULE_MARK } from "../src/cli/antigravity.js";
import { SKILLS } from "../src/cli/skills.js";
import { PI_EXTENSION_MARK, readPiExtension, writePiExtension } from "../src/cli/pi.js";

// Runs the built CLI (built by the globalSetup).
const TMP = path.join(REPO, "tests", "tmp", "install");
const NODE = process.execPath;
const command = (client: string, endpoint?: string, node = NODE) => `"${node}" "${ENTRY}" hook ${client}${endpoint ? ` --endpoint ${endpoint}` : ""}`;
/** The `<client> mcp add` arguments install runs for `"<node>" "<npx>" -y n2n-nexus@latest mcp`. */
const mcpAdd = (client: "claude" | "codex" | "pi" | "antigravity", node = NODE, endpoint?: string) => {
    const flag = client === "claude" || client === "antigravity" ? "-e" : "--env";
    const vars = [...(endpoint ? [`NEXUS_ENDPOINT=${endpoint}`] : []), `PATH=${(process.platform === "win32" ? [npxFor(node).bin, path.join(process.env.SystemRoot || "C:\\Windows", "System32"), process.env.SystemRoot || "C:\\Windows"] : [npxFor(node).bin, "/usr/bin", "/bin"]).join(path.delimiter)}`];
    const env = vars.flatMap((v) => [flag, v]);
    if (client === "antigravity") return ["agy", "mcp", "add", ...env, "n2n-nexus", "--", node, npxFor(node).npx, "-y", "n2n-nexus@latest", "mcp"];
    return [client, "mcp", "add", ...(client === "claude" ? ["--scope", "user"] : []), "n2n-nexus", ...env, "--", node, npxFor(node).npx, "-y", "n2n-nexus@latest", "mcp"];
};
const codexWindowsCommand = (endpoint?: string) => `& ${[NODE, ENTRY, "hook", "codex", ...(endpoint ? ["--endpoint", endpoint] : [])].map((arg) => `'${arg.replace(/['\u2018\u2019]/g, "$&$&")}'`).join(" ")}`;

let dir: string;
let bin: string;
let claudeDir: string;
let codexHome: string;
let piAgentDir: string;
let callsLog: string;

/**
 * A fake claude / codex that records its arguments (tab separated, one call per
 * line). `codex app-server` answers initialize, hooks/list (every command hook
 * in $CODEX_HOME/hooks.json; its hash is the command's) and config/value/write
 * (into $CODEX_HOME/trust.json) like Codex; FAKE_APP_SERVER=exit makes it exit at once.
 */
function fakeCli(name: string): void {
    writeExecutable(path.join(bin, name), `
const fs = require("node:fs");
const path = require("node:path");
const args = process.argv.slice(2);
fs.appendFileSync(process.env.CALLS_LOG, [${JSON.stringify(name)}, ...args].join("\\t") + "\\n");
if (args[1] === "remove" && process.env.FAIL_REMOVE) {
    process.stderr.write("cannot write config: EACCES\\n");
    process.exit(1);
}
if (args[0] === "app-server") {
    if (process.env.FAKE_APP_SERVER === "exit") process.exit(1);
    const home = process.env.CODEX_HOME;
    const hooksFile = path.join(home, "hooks.json");
    const trustFile = path.join(home, "trust.json");
    const trust = () => fs.existsSync(trustFile) ? JSON.parse(fs.readFileSync(trustFile, "utf8")) : {};
    const list = () => {
        const hooks = fs.existsSync(hooksFile) ? JSON.parse(fs.readFileSync(hooksFile, "utf8")).hooks || {} : {};
        const state = trust();
        const out = [];
        for (const [event, groups] of Object.entries(hooks)) groups.forEach((group, g) => (group.hooks || []).forEach((hook, h) => {
            const key = hooksFile + ":" + event + ":" + g + ":" + h;
            const hash = "sha256:" + hook.command;
            out.push({ key, command: hook.command, sourcePath: hooksFile, currentHash: hash,
                trustStatus: state[key] === undefined ? "untrusted" : state[key].trusted_hash === hash ? "trusted" : "modified" });
        }));
        return out;
    };
    let buffer = "";
    process.stdin.on("data", (chunk) => {
        buffer += chunk;
        let end;
        while ((end = buffer.indexOf("\\n")) >= 0) {
            const message = JSON.parse(buffer.slice(0, end));
            buffer = buffer.slice(end + 1);
            if (message.id === undefined) continue;
            let result = {};
            if (message.method === "hooks/list") result = { data: [{ cwd: home, hooks: list() }] };
            if (message.method === "config/value/write") fs.writeFileSync(trustFile, JSON.stringify({ ...trust(), ...message.params.value }));
            process.stdout.write(JSON.stringify({ id: message.id, result }) + "\\n");
        }
    });
}
`);
}

function run(args: string[], env: NodeJS.ProcessEnv = {}) {
    return runCliSync(args, {
        env: { SystemRoot: process.env.SystemRoot, PATH: [bin, path.join(bin, "node")].join(path.delimiter), HOME: dir, USERPROFILE: dir, CLAUDE_CONFIG_DIR: claudeDir, CODEX_HOME: codexHome, PI_CODING_AGENT_DIR: piAgentDir, CALLS_LOG: callsLog, ...env }
    });
}

function calls(): string[][] {
    if (!fs.existsSync(callsLog)) return [];
    return fs.readFileSync(callsLog, "utf8").trimEnd().split("\n").filter(Boolean).map((line) => line.split("\t"));
}

const readJson = (file: string) => JSON.parse(fs.readFileSync(file, "utf8")) as Record<string, unknown>;
/** Commands of our hook entries in a config file. */
function ourCommands(file: string, client: string): string[] {
    const hooks = readJson(file).hooks as Record<string, Array<{ hooks: Array<{ command: string }> }>>;
    // The background wait and wake entries are the same command with --wait or --wake appended.
    return Object.values(hooks).flat().flatMap((group) => group.hooks).map((h) => h.command).filter((c) => c.includes(` hook ${client}`))
        .map((c) => c.replace(/ --(?:wait|wake)$/, ""));
}
/** An alias to the running Node; Windows directory junctions do not need symlink privileges. */
function linkNode(relative: string): string {
    if (process.platform === "win32") {
        const junction = path.join(dir, relative);
        fs.mkdirSync(path.dirname(junction), { recursive: true });
        fs.symlinkSync(path.dirname(NODE), junction, "junction");
        return path.join(junction, path.basename(NODE));
    }
    const link = executablePath(path.join(dir, relative));
    fs.mkdirSync(path.dirname(link), { recursive: true });
    fs.symlinkSync(NODE, link);
    return link;
}
const claudeSettings = () => path.join(claudeDir, "settings.json");
/** Register the MCP server the way `claude mcp add --scope user` records it. */
function registerClaudeMcp(): void {
    fs.mkdirSync(claudeDir, { recursive: true });
    fs.writeFileSync(path.join(claudeDir, ".claude.json"), JSON.stringify({ mcpServers: { "n2n-nexus": { command: NODE, args: [ENTRY, "mcp"] } } }));
}
const codexHooks = () => path.join(codexHome, "hooks.json");

const userSettings = {
    model: "opus",
    permissions: { allow: ["Bash(ls:*)"] },
    hooks: {
        PreToolUse: [{ matcher: "Bash", hooks: [{ type: "command", command: "my-guard.sh" }] }],
        Stop: [{ hooks: [{ type: "command", command: "notify-send done" }] }],
        Notification: [{ hooks: [{ type: "command", command: "beep" }] }]
    }
};

beforeEach(() => {
    fs.rmSync(TMP, { recursive: true, force: true });
    dir = TMP;
    bin = path.join(dir, "bin");
    claudeDir = path.join(dir, "claude");
    codexHome = path.join(dir, "codex");
    piAgentDir = path.join(dir, "pi-agent");
    callsLog = path.join(dir, "calls.log");
    fs.mkdirSync(bin, { recursive: true });
    fakeCli("claude");
    fakeCli("codex");
    fakeCli("pi");
    fakeCli("agy");
}, 60_000); // removing the previous tree and writing the fake CLIs is slow on Windows runners

afterAll(() => {
    fs.rmSync(TMP, { recursive: true, force: true });
    cleanupExecutables();
});

describe("install claude", () => {
    it.runIf(process.platform !== "win32")("writes through a symlinked settings.json (shared between accounts) instead of replacing the link", () => {
        const shared = path.join(dir, "shared-settings.json");
        fs.writeFileSync(shared, JSON.stringify(userSettings));
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.symlinkSync(shared, claudeSettings());

        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.lstatSync(claudeSettings()).isSymbolicLink()).toBe(true);
        expect(ourCommands(shared, "claude").length).toBeGreaterThan(0);

        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(fs.lstatSync(claudeSettings()).isSymbolicLink()).toBe(true);
        expect(readJson(shared)).toEqual(userSettings);
    });

    it("merges the hooks into existing settings and registers the MCP server", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));

        const result = run(["install", "claude"]);
        expect(result.code).toBe(0);

        const entry = (timeout: number) => ({ type: "command", command: command("claude"), timeout });
        const wait = { hooks: [{ type: "command", command: `${command("claude")} --wait`, asyncRewake: true, timeout: 86400 }] };
        expect(readJson(claudeSettings())).toEqual({
            model: "opus",
            permissions: { allow: ["Bash(ls:*)"] },
            hooks: {
                PreToolUse: [userSettings.hooks.PreToolUse[0], { hooks: [{ ...entry(10), onFailure: "continue" }] }],
                Stop: [userSettings.hooks.Stop[0], { hooks: [entry(10)] }, wait],
                Notification: userSettings.hooks.Notification,
                SessionStart: [{ hooks: [entry(10)] }, wait],
                SessionEnd: [{ hooks: [entry(10)] }],
                UserPromptSubmit: [{ hooks: [entry(10)] }, { hooks: [{ type: "command", command: `${command("claude")} --wait`, async: true, timeout: 10 }] }],
                CwdChanged: [{ hooks: [entry(10)] }],
                FileChanged: [{ hooks: [{ type: "command", command: `${command("claude")} --wake`, asyncRewake: true, timeout: 10 }] }],
                PermissionRequest: [{ hooks: [{ ...entry(86400), onFailure: "continue" }] }],
                PostToolUseFailure: [{ hooks: [entry(10)] }],
                PostToolBatch: [{ hooks: [entry(10)] }],
                Interrupt: [{ hooks: [entry(10)] }],
                StopFailure: [{ hooks: [entry(10)] }],
                PostToolUse: [{ hooks: [entry(10)] }]
            }
        });
        expect(fs.readFileSync(claudeSettings(), "utf8")).toMatch(/^\{\n {2}"model"/);
        expect(calls()).toEqual([
            ["claude", "--version"],
            ["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"],
            mcpAdd("claude", NODE)
        ]);
        expect(result.stdout).toContain(claudeSettings());
        expect(result.stdout).toContain(`Ran: ${mcpAdd("claude").join(" ")}\n`);
        expect(fs.readdirSync(claudeDir).sort()).toEqual(["CLAUDE.md", "settings.json", "skills"]);
    });

    it("an update brings the hooks of 0.23.0 up to date: the wait of a new conversation, and tool calls that go on", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        expect(run(["install", "claude"]).code).toBe(0);
        const current = readJson(claudeSettings());
        const old = structuredClone(current) as { hooks: Record<string, Array<{ hooks: Array<{ onFailure?: string }> }>> };
        expect(old.hooks.SessionStart).toHaveLength(2);
        old.hooks.SessionStart.pop();
        for (const event of ["PreToolUse", "PermissionRequest"]) delete old.hooks[event].at(-1)!.hooks[0].onFailure;
        fs.writeFileSync(claudeSettings(), JSON.stringify(old));
        const home = process.env.CLAUDE_CONFIG_DIR;
        process.env.CLAUDE_CONFIG_DIR = claudeDir;
        try {
            expect(refreshHooks("claude", { node: NODE, entry: ENTRY })).toBe(true);
        } finally {
            if (home === undefined) delete process.env.CLAUDE_CONFIG_DIR;
            else process.env.CLAUDE_CONFIG_DIR = home;
        }
        expect(readJson(claudeSettings())).toEqual(current);
    });

    it("writes the instructions into CLAUDE.md after the user's own text, once, and uninstall restores the file", () => {
        const claudeMd = path.join(claudeDir, "CLAUDE.md");
        const own = "# Mine\n\nKeep   this\n\n\nas it is.\n";
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeMd, own);

        const result = run(["install", "claude"]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`Wrote the n2n-nexus instructions to ${claudeMd}\n`);
        expect(fs.readFileSync(claudeMd, "utf8")).toBe(`${own}\n${INSTRUCTIONS}\n`);
        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.readFileSync(claudeMd, "utf8")).toBe(`${own}\n${INSTRUCTIONS}\n`);

        // Text the user added after the block stays too.
        fs.appendFileSync(claudeMd, "\nLater note.\n");
        const uninstalled = run(["uninstall", "claude"]);
        expect(uninstalled.code).toBe(0);
        expect(uninstalled.stdout).toContain(`Removed the n2n-nexus instructions from ${claudeMd}\n`);
        expect(fs.readFileSync(claudeMd, "utf8")).toBe(`${own}\nLater note.\n`);
    });

    it("creates CLAUDE.md for the instructions and uninstall removes the file it holds alone", () => {
        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.readFileSync(path.join(claudeDir, "CLAUDE.md"), "utf8")).toBe(`${INSTRUCTIONS}\n`);
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(fs.existsSync(path.join(claudeDir, "CLAUDE.md"))).toBe(false);
    });

    it("gives the same result when installed twice, and replaces the endpoint", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        expect(run(["install", "claude"]).code).toBe(0);
        const once = fs.readFileSync(claudeSettings(), "utf8");
        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.readFileSync(claudeSettings(), "utf8")).toBe(once);

        expect(run(["install", "claude", "--endpoint", "http://127.0.0.1:5799"]).code).toBe(0);
        const ours = ourCommands(claudeSettings(), "claude");
        expect(ours).toHaveLength(16);
        for (const hook of ours) expect(hook).toBe(command("claude", "http://127.0.0.1:5799"));
        expect(calls().at(-1)).toEqual(mcpAdd("claude", NODE, "http://127.0.0.1:5799"));
    });

    it("creates settings.json when it does not exist and ignores a failing mcp remove", () => {
        const result = run(["install", "claude"], { FAIL_REMOVE: "1" });
        expect(result.code).toBe(0);
        expect(Object.keys(readJson(claudeSettings()).hooks as object).sort()).toEqual(
            ["CwdChanged", "FileChanged", "Interrupt", "PermissionRequest", "PostToolBatch", "PostToolUse", "PostToolUseFailure", "PreToolUse", "SessionEnd", "SessionStart", "Stop", "StopFailure", "UserPromptSubmit"]
        );
        expect(calls().slice(1, 2)).toEqual([["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]]);
        expect(calls().at(-1)?.slice(0, 3)).toEqual(["claude", "mcp", "add"]);
    });

    it("install stops before mcp add when mcp remove fails and the server is still registered", () => {
        registerClaudeMcp();
        const result = run(["install", "claude"], { FAIL_REMOVE: "1" });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("[n2n-nexus] install failed:");
        expect(result.stderr).toContain("cannot write config: EACCES");
        expect(calls()).toEqual([
            ["claude", "--version"],
            ["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]
        ]);
    });

    it("uninstall fails when mcp remove fails and the server is still registered", () => {
        registerClaudeMcp();
        const result = run(["uninstall", "claude"], { FAIL_REMOVE: "1" });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("[n2n-nexus] uninstall failed:");
        expect(result.stderr).toContain("cannot write config: EACCES");
        expect(result.stderr).toContain(`MCP server is still registered in ${path.join(claudeDir, ".claude.json")}`);
        expect(calls()).toEqual([
            ["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]
        ]);
    });

    it("uninstall ignores a failing mcp remove when the server is not registered", () => {
        const result = run(["uninstall", "claude"], { FAIL_REMOVE: "1" });
        expect(result.code).toBe(0);
        expect(result.stderr).toBe("");
        expect(calls()).toEqual([
            ["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]
        ]);
    });

    it("uninstall removes only our entries and the MCP server", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        expect(run(["install", "claude", "--endpoint", "http://127.0.0.1:5799"]).code).toBe(0);
        fs.writeFileSync(callsLog, "");

        const result = run(["uninstall", "claude"]);
        expect(result.code).toBe(0);
        expect(readJson(claudeSettings())).toEqual(userSettings);
        expect(calls()).toEqual([
            ["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]
        ]);
    });

    it("refuses a settings.json that is not valid JSON and writes nothing", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), "{ broken");
        const result = run(["install", "claude"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("not valid JSON");
        expect(fs.readFileSync(claudeSettings(), "utf8")).toBe("{ broken");
        expect(fs.readdirSync(claudeDir)).toEqual(["settings.json"]);
        expect(calls()).toEqual([["claude", "--version"]]);
    });

    it("uninstall without claude on PATH removes the hooks and says how to remove the MCP server", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        expect(run(["install", "claude"]).code).toBe(0);
        registerClaudeMcp();
        fs.rmSync(executablePath(path.join(bin, "claude")));
        fs.writeFileSync(callsLog, "");

        const result = run(["uninstall", "claude"]);
        expect(result.code).toBe(0);
        expect(result.stderr).toBe("");
        expect(readJson(claudeSettings())).toEqual(userSettings);
        expect(result.stdout).toContain(`Removed hooks from ${claudeSettings()}`);
        expect(result.stdout).toContain(`Skipped "claude mcp remove --scope user n2n-nexus": the "claude" command could not be run (not on PATH, or not runnable without a shell).`);
        expect(result.stdout).toContain(`still registered in ${path.join(claudeDir, ".claude.json")}`);
        expect(calls()).toEqual([]);
    });

    it("uninstall without claude on PATH says nothing about an MCP server that is not registered", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        expect(run(["install", "claude"]).code).toBe(0);
        fs.rmSync(executablePath(path.join(bin, "claude")));

        const result = run(["uninstall", "claude"]);
        expect(result.code).toBe(0);
        expect(readJson(claudeSettings())).toEqual(userSettings);
        expect(result.stdout).not.toContain("Skipped");
    });

    it("refuses to install when claude is not on PATH and writes nothing", () => {
        fs.rmSync(executablePath(path.join(bin, "claude")));
        const result = run(["install", "claude"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("not found on PATH");
        expect(fs.existsSync(claudeDir)).toBe(false);
    });

    it.skipIf(process.platform === "win32")("keeps the permissions of settings.json and CLAUDE.md when it rewrites them", () => {
        const claudeMd = path.join(claudeDir, "CLAUDE.md");
        const modes = () => [claudeSettings(), claudeMd].map((file) => fs.statSync(file).mode & 0o777);
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        fs.writeFileSync(claudeMd, "# Mine\n");
        fs.chmodSync(claudeSettings(), 0o600);                 // settings.json often holds tokens in "env"
        fs.chmodSync(claudeMd, 0o640);

        expect(run(["install", "claude"]).code).toBe(0);
        expect(modes()).toEqual([0o600, 0o640]);
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(readJson(claudeSettings())).toEqual(userSettings);
        expect(modes()).toEqual([0o600, 0o640]);
    });

    describe("a rewritten file that cannot be renamed into place", () => {
        const saved = process.env.CLAUDE_CONFIG_DIR;
        afterEach(() => {
            vi.restoreAllMocks();
            if (saved === undefined) delete process.env.CLAUDE_CONFIG_DIR;
            else process.env.CLAUDE_CONFIG_DIR = saved;
        });
        /** Uninstall in this process with the next rename failing, as Windows does for a file the client holds open. */
        const uninstallWithFailingRename = (): number => {
            process.env.CLAUDE_CONFIG_DIR = claudeDir;
            vi.spyOn(fs, "renameSync").mockImplementationOnce(() => { throw Object.assign(new Error("EPERM: operation not permitted, rename"), { code: "EPERM" }); });
            return runInstall({ action: "uninstall", client: "claude" });
        };

        it("leaves settings.json as it was and no temporary file", () => {
            expect(run(["install", "claude"]).code).toBe(0);
            const installed = fs.readFileSync(claudeSettings(), "utf8");
            expect(uninstallWithFailingRename()).toBe(1);
            expect(fs.readFileSync(claudeSettings(), "utf8")).toBe(installed);
            expect(fs.readdirSync(claudeDir).sort()).toEqual(["CLAUDE.md", "settings.json", "skills"]);
        });

        it("leaves CLAUDE.md as it was and no temporary file", () => {
            const claudeMd = path.join(claudeDir, "CLAUDE.md");
            const text = `# Mine\n\n${INSTRUCTIONS}\n`;
            fs.mkdirSync(claudeDir, { recursive: true });
            fs.writeFileSync(claudeMd, text);                    // no hooks of ours: CLAUDE.md is the only file rewritten
            expect(uninstallWithFailingRename()).toBe(1);
            expect(fs.readFileSync(claudeMd, "utf8")).toBe(text);
            expect(fs.readdirSync(claudeDir)).toEqual(["CLAUDE.md"]);
        });

        it("leaves no temporary file next to the pi extension", () => {
            const file = path.join(piAgentDir, "extensions", "n2n-nexus.ts");
            vi.spyOn(fs, "renameSync").mockImplementationOnce(() => { throw new Error("EBUSY: resource busy or locked, rename"); });
            expect(() => writePiExtension(file, "// extension\n")).toThrow("EBUSY");
            expect(fs.readdirSync(path.dirname(file))).toEqual([]);
        });
    });

    it("refuses to install from an npx cache and writes nothing", () => {
        const saved = process.env.CLAUDE_CONFIG_DIR;
        process.env.CLAUDE_CONFIG_DIR = claudeDir;
        const stderr = vi.spyOn(process.stderr, "write").mockReturnValue(true);
        try {
            const code = runInstall({ action: "install", client: "claude", entry: "/home/u/.npm/_npx/0123abcd/node_modules/n2n-nexus/build/index.js" });
            expect(code).toBe(1);
            expect(stderr.mock.calls[0]?.[0]).toContain(process.platform === "win32" ? "npm i -g n2n-nexus@latest" : 'npm install -g --prefix "$HOME/.local"');
        } finally {
            stderr.mockRestore();
            if (saved === undefined) delete process.env.CLAUDE_CONFIG_DIR;
            else process.env.CLAUDE_CONFIG_DIR = saved;
        }
        expect(fs.existsSync(claudeDir)).toBe(false);
        expect(calls()).toEqual([]);
    });
});

describe("install codex", () => {
    it("writes hooks.json with PreToolUse only for what Codex asks, registers the MCP server and trusts the hooks in Codex", () => {
        const result = run(["install", "codex", "--endpoint", "http://127.0.0.1:5799"]);
        expect(result.code).toBe(0);

        const entry = (timeout: number) => ({ type: "command", command: command("codex", "http://127.0.0.1:5799"), commandWindows: codexWindowsCommand("http://127.0.0.1:5799"), timeout });
        expect(readJson(codexHooks())).toEqual({
            hooks: {
                SessionStart: [{ hooks: [entry(10)] }],
                SessionEnd: [{ hooks: [entry(3)] }],
                PreToolUse: [{ matcher: "request_user_input_async", hooks: [entry(10)] }],
                UserPromptSubmit: [{ hooks: [entry(10)] }],
                PostToolUse: [{ hooks: [entry(10)] }],
                Stop: [{ hooks: [entry(10)] }, { hooks: [{ ...entry(10), command: `${command("codex", "http://127.0.0.1:5799")} --wait`, commandWindows: `${codexWindowsCommand("http://127.0.0.1:5799")} '--wait'` }] }],
                // Codex stops these after 3 s, and an interrupted turn shows as running until those that are not async end.
                Interrupt: [{ hooks: [entry(3)] }, { hooks: [{ ...entry(10), command: `${command("codex", "http://127.0.0.1:5799")} --wait`, commandWindows: `${codexWindowsCommand("http://127.0.0.1:5799")} '--wait'`, async: true, timeout: 3 }] }]
            }
        });
        expect(calls()).toEqual([
            ["codex", "--version"],
            ["codex", "mcp", "remove", "n2n-nexus"],
            mcpAdd("codex", NODE, "http://127.0.0.1:5799"),
            ["codex", "app-server"]
        ]);
        expect(result.stdout).toContain(codexHooks());
        expect(result.stdout).toContain("Trusted the 9 n2n-nexus hooks in Codex (codex)");
        const trusted = readJson(path.join(codexHome, "trust.json"));
        expect(Object.keys(trusted)).toHaveLength(9);
    });

    it("trusts only its own hooks, again after they change", () => {
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(codexHooks(), JSON.stringify({ hooks: { Stop: [{ hooks: [{ type: "command", command: "say done" }] }] } }));
        expect(run(["install", "codex"]).code).toBe(0);
        const first = readJson(path.join(codexHome, "trust.json"));
        expect(Object.keys(first).some((key) => key.endsWith(":Stop:0:0"))).toBe(false); // "say done" is not ours
        expect(Object.keys(first)).toHaveLength(9);
        // A new endpoint changes our commands: Codex sees them as modified, and install trusts them again.
        const again = run(["install", "codex", "--endpoint", "http://127.0.0.1:5799"]);
        expect(again.stdout).toContain("Trusted the 9 n2n-nexus hooks");
        const hashes = Object.values(readJson(path.join(codexHome, "trust.json")) as Record<string, { trusted_hash: string }>).map((v) => v.trusted_hash);
        expect(hashes.filter((h) => h.includes("http://127.0.0.1:5799"))).toHaveLength(9);
    });

    it("recognizes its hooks as Codex lists them, in both command forms", () => {
        expect(isOurCodexHook(command("codex"))).toBe(true);
        expect(isOurCodexHook(codexWindowsCommand())).toBe(true);
        expect(isOurCodexHook(`${codexWindowsCommand()} '--wait'`)).toBe(true);
        expect(isOurCodexHook(command("claude"))).toBe(false);
        expect(isOurCodexHook("say done")).toBe(false);
    });

    it("says how to trust the hooks by hand when Codex cannot do it, and still succeeds", () => {
        const result = run(["install", "codex"], { FAKE_APP_SERVER: "exit" });
        expect(result.code).toBe(0);
        expect(result.stdout).toContain("Could not trust the hooks automatically (codex app-server exited (1))");
        expect(result.stdout).toContain("in the Codex app's settings (hooks), or with /hooks in the Codex CLI");
        expect(readJson(codexHooks()).hooks).toBeDefined();
    });

    it("keeps other hooks, is stable on reinstall and uninstalls cleanly", () => {
        const original = {
            hooks: {
                Stop: [{ hooks: [{ type: "command", command: "say done", timeout: 5 }] }],
                // A claude hook in the codex file is not ours to touch.
                PostToolUse: [{ hooks: [{ type: "command", command: `"${NODE}" "/opt/n2n-nexus/build/index.js" hook claude` }] }]
            }
        };
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(codexHooks(), JSON.stringify(original, null, 2) + "\n");

        expect(run(["install", "codex"]).code).toBe(0);
        const once = fs.readFileSync(codexHooks(), "utf8");
        const hooks = readJson(codexHooks()).hooks as Record<string, unknown[]>;
        expect(hooks.Stop).toEqual([
            original.hooks.Stop[0],
            { hooks: [{ type: "command", command: command("codex"), commandWindows: codexWindowsCommand(), timeout: 10 }] },
            { hooks: [{ type: "command", command: `${command("codex")} --wait`, commandWindows: `${codexWindowsCommand()} '--wait'`, timeout: 10 }] }
        ]);
        expect(hooks.PreToolUse).toHaveLength(1);

        expect(run(["install", "codex"]).code).toBe(0);
        expect(fs.readFileSync(codexHooks(), "utf8")).toBe(once);

        fs.writeFileSync(callsLog, "");
        expect(run(["uninstall", "codex"]).code).toBe(0);
        expect(readJson(codexHooks())).toEqual(original);
        expect(calls()).toEqual([["codex", "mcp", "remove", "n2n-nexus"]]);
    });

    it("installs and refreshes in place: Codex trusts a hook by its position, so the user's own keep theirs", () => {
        expect(run(["install", "codex", "--endpoint", "http://127.0.0.1:5799"]).code).toBe(0);
        const hooks = readJson(codexHooks()).hooks as Record<string, Array<{ hooks: object[] }>>;
        const own = (name: string) => ({ type: "command", command: name });
        // After ours, between ours and in the same group as ours; the wait of an older release is missing.
        hooks.PostToolUse.push({ hooks: [own("after")] });
        hooks.Stop.splice(1, 0, { hooks: [own("between")] });
        hooks.UserPromptSubmit[0].hooks.push(own("same group"));
        hooks.Interrupt = [hooks.Interrupt[0], { hooks: [own("before the new one")] }];
        fs.writeFileSync(codexHooks(), JSON.stringify({ hooks }));
        const positions = () => Object.entries(readJson(codexHooks()).hooks as typeof hooks).flatMap(([event, groups]) =>
            groups.flatMap((group, g) => group.hooks.map((hook, h) => [event, g, h, (hook as { command: string }).command] as const)));
        const users = () => positions().filter(([, , , c]) => !c.includes(" hook codex"));
        const before = users();
        expect(before).toHaveLength(4);

        expect(run(["install", "codex", "--endpoint", "http://127.0.0.1:5800"]).code).toBe(0);
        expect(users()).toEqual(before);
        const home = process.env.CODEX_HOME;
        process.env.CODEX_HOME = codexHome;
        try {
            expect(refreshHooks("codex", { node: NODE, entry: ENTRY, endpoint: "http://127.0.0.1:5801" })).toBe(true);
            expect(refreshHooks("codex", { node: NODE, entry: ENTRY, endpoint: "http://127.0.0.1:5801" })).toBe(false);
        } finally {
            if (home === undefined) delete process.env.CODEX_HOME;
            else process.env.CODEX_HOME = home;
        }
        expect(users()).toEqual(before);
        const ours = positions().filter(([, , , c]) => c.includes(" hook codex"));
        expect(ours.every(([, , , c]) => c.includes("http://127.0.0.1:5801"))).toBe(true);
        expect(ours.map(([event, g]) => [event, g])).toEqual(expect.arrayContaining([["PostToolUse", 0], ["Stop", 0], ["Stop", 2], ["Interrupt", 0], ["Interrupt", 2]]));
        expect(ours).toHaveLength(9);
    });

    it("uninstall without codex on PATH removes the hooks and says how to remove the MCP server", () => {
        expect(run(["install", "codex"]).code).toBe(0);
        fs.writeFileSync(path.join(codexHome, "config.toml"), `[mcp_servers.n2n-nexus]\ncommand = "node"\nargs = ["mcp"]\n`);
        fs.rmSync(executablePath(path.join(bin, "codex")));
        fs.writeFileSync(callsLog, "");

        const result = run(["uninstall", "codex"]);
        expect(result.code).toBe(0);
        expect(result.stderr).toBe("");
        expect(readJson(codexHooks())).toEqual({ hooks: {} });
        expect(result.stdout).toContain(`Skipped "codex mcp remove n2n-nexus": the "codex" command could not be run (not on PATH, or not runnable without a shell).`);
        expect(result.stdout).toContain(`still registered in ${path.join(codexHome, "config.toml")}`);
        expect(calls()).toEqual([]);
    });

    it("writes the instructions into AGENTS.md after the user's own text, and uninstall restores the file", () => {
        const agentsMd = path.join(codexHome, "AGENTS.md");
        const own = "# Mine\n";
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(agentsMd, own);

        const result = run(["install", "codex"]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`Wrote the n2n-nexus instructions to ${agentsMd}\n`);
        expect(fs.readFileSync(agentsMd, "utf8")).toBe(`${own}\n${instructionsFor("codex")}\n`);
        expect(instructionsFor("codex")).toContain('"n2n-nexus uninstall codex"');
        expect(run(["install", "codex"]).code).toBe(0);
        expect(fs.readFileSync(agentsMd, "utf8")).toBe(`${own}\n${instructionsFor("codex")}\n`);

        expect(run(["uninstall", "codex"]).code).toBe(0);
        expect(fs.readFileSync(agentsMd, "utf8")).toBe(own);
    });

    it.each([
        { scenario: "empty override with personal rules", blank: "", own: "# Personal rules\n" },
        { scenario: "Unicode next-line with personal rules", blank: "\u0085", own: "# Personal rules\n" },
        { scenario: "whitespace-only override without AGENTS.md", blank: " \t\r\n", own: "" }
    ])("keeps a blank Codex override intact and uses AGENTS.md ($scenario)", ({ blank, own }) => {
        const override = path.join(codexHome, "AGENTS.override.md");
        const regular = path.join(codexHome, "AGENTS.md");
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(override, blank);
        if (own) fs.writeFileSync(regular, own);

        for (let i = 0; i < 2; i++) {
            expect(run(["install", "codex"]).code).toBe(0);
            expect(fs.readFileSync(override, "utf8")).toBe(blank);
            expect(fs.readFileSync(regular, "utf8")).toBe((own ? own + "\n" : "") + instructionsFor("codex") + "\n");
        }
        expect(run(["uninstall", "codex"]).code).toBe(0);
        expect(fs.readFileSync(override, "utf8")).toBe(blank);
        if (own) expect(fs.readFileSync(regular, "utf8")).toBe(own);
        else expect(fs.existsSync(regular)).toBe(false);
    });

    it("installs into a BOM-only Codex override and restores its BOM on uninstall", () => {
        const override = path.join(codexHome, "AGENTS.override.md");
        const regular = path.join(codexHome, "AGENTS.md");
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(override, "\uFEFF");
        fs.writeFileSync(regular, "Personal rules.\n");
        for (let i = 0; i < 2; i++) {
            expect(run(["install", "codex"]).code).toBe(0);
            expect(fs.readFileSync(override, "utf8")).toBe("\uFEFF" + instructionsFor("codex") + "\n");
            expect(fs.readFileSync(regular, "utf8")).toBe("Personal rules.\n\n" + instructionsFor("codex") + "\n");
        }
        expect(run(["uninstall", "codex"]).code).toBe(0);
        expect(fs.readFileSync(override, "utf8")).toBe("\uFEFF");
        expect(fs.readFileSync(regular, "utf8")).toBe("Personal rules.\n");
    });

    it("refuses when codex is not on PATH or hooks.json is broken, writing nothing", () => {
        fs.rmSync(executablePath(path.join(bin, "codex")));
        expect(run(["install", "codex"]).code).toBe(1);
        expect(fs.existsSync(codexHome)).toBe(false);

        fakeCli("codex");
        fs.mkdirSync(codexHome, { recursive: true });
        fs.writeFileSync(codexHooks(), "[not json");
        expect(run(["install", "codex"]).code).toBe(1);
        expect(fs.readFileSync(codexHooks(), "utf8")).toBe("[not json");
        expect(fs.readdirSync(codexHome)).toEqual(["hooks.json"]);
    });
});

it.each(["codex", "pi"] as const)("installs and removes both existing %s instruction files, without creating a missing sibling", (client) => {
    const home = client === "codex" ? codexHome : piAgentDir;
    const override = path.join(home, "AGENTS.override.md");
    const regular = path.join(home, "AGENTS.md");
    fs.mkdirSync(home, { recursive: true });
    fs.writeFileSync(override, "Override text.\n");
    expect(run(["install", client]).code).toBe(0);
    expect(fs.existsSync(regular)).toBe(false);
    fs.writeFileSync(regular, "Regular text.\n");
    for (let i = 0; i < 2; i++) {
        expect(run(["install", client]).code).toBe(0);
        expect(fs.readFileSync(override, "utf8")).toBe("Override text.\n\n" + instructionsFor(client) + "\n");
        expect(fs.readFileSync(regular, "utf8")).toBe("Regular text.\n\n" + instructionsFor(client) + "\n");
    }
    expect(run(["uninstall", client]).code).toBe(0);
    expect(fs.readFileSync(override, "utf8")).toBe("Override text.\n");
    expect(fs.readFileSync(regular, "utf8")).toBe("Regular text.\n");
});

describe("install pi", () => {
    const extension = () => path.join(piAgentDir, "extensions", "n2n-nexus.ts");

    it("writes the extension that runs the hooks and registers the MCP server with pi", () => {
        const endpoint = "http://127.0.0.1:5799";
        const result = run(["install", "pi", "--endpoint", endpoint]);
        expect(result.code).toBe(0);

        const text = fs.readFileSync(extension(), "utf8");
        expect(text.startsWith(PI_EXTENSION_MARK)).toBe(true);
        expect(readPiExtension(text)).toEqual({ node: NODE, entry: ENTRY, endpoint });
        expect(calls()).toEqual([
            ["pi", "--version"],
            ["pi", "mcp", "remove", "n2n-nexus"],
            mcpAdd("pi", NODE, endpoint)
        ]);
        expect(result.stdout).toContain(`Wrote the pi extension to ${extension()}`);
        expect(fs.existsSync(path.join(piAgentDir, "settings.json"))).toBe(false);
    });

    it("uninstall removes the extension it wrote and the MCP server, and reinstall gives the same file", () => {
        expect(run(["install", "pi"]).code).toBe(0);
        const first = fs.readFileSync(extension(), "utf8");
        expect(run(["install", "pi"]).code).toBe(0);
        expect(fs.readFileSync(extension(), "utf8")).toBe(first);

        expect(run(["uninstall", "pi"]).code).toBe(0);
        expect(fs.existsSync(extension())).toBe(false);
        expect(calls().at(-1)).toEqual(["pi", "mcp", "remove", "n2n-nexus"]);
    });

    it("writes the instructions into AGENTS.md, and uninstall removes the file it holds alone", () => {
        const agentsMd = path.join(piAgentDir, "AGENTS.md");
        expect(run(["install", "pi"]).code).toBe(0);
        expect(fs.readFileSync(agentsMd, "utf8")).toBe(`${instructionsFor("pi")}\n`);
        expect(run(["uninstall", "pi"]).code).toBe(0);
        expect(fs.existsSync(agentsMd)).toBe(false);
    });

    it("uses the existing CLAUDE.md and repairs an earlier default-only AGENTS.md on reinstall", () => {
        const claude = path.join(piAgentDir, "CLAUDE.md");
        const agents = path.join(piAgentDir, "AGENTS.md");
        fs.mkdirSync(piAgentDir, { recursive: true });
        fs.writeFileSync(claude, "My pi rules.\n");
        for (const legacy of [false, true]) {
            if (legacy) fs.writeFileSync(agents, instructionsFor("pi") + "\n");
            expect(run(["install", "pi"]).code).toBe(0);
            expect(fs.readFileSync(claude, "utf8")).toBe("My pi rules.\n\n" + instructionsFor("pi") + "\n");
            expect(fs.existsSync(agents)).toBe(false);
            expect(run(["uninstall", "pi"]).code).toBe(0);
            expect(fs.readFileSync(claude, "utf8")).toBe("My pi rules.\n");
        }
    });

    it.skipIf(process.platform === "win32" || process.getuid?.() === 0).each([
        { unreadable: "AGENTS.override.md", active: "CLAUDE.md" },
        { unreadable: "CLAUDE.md", active: "AGENTS.md" }
    ])("installs and uninstalls pi using $active when $unreadable is unreadable", ({ unreadable, active }) => {
        fs.mkdirSync(piAgentDir, { recursive: true });
        const selected = path.join(piAgentDir, active);
        fs.writeFileSync(selected, "Active rules.\n");
        const inactive = path.join(piAgentDir, unreadable);
        fs.writeFileSync(inactive, "Inactive rules.\n", { mode: 0 });
        try {
            expect(run(["install", "pi"]).code).toBe(0);
            expect(calls().at(-1)).toEqual(mcpAdd("pi", NODE));
            expect(fs.readFileSync(selected, "utf8")).toBe("Active rules.\n\n" + instructionsFor("pi") + "\n");
            expect(run(["uninstall", "pi"]).code).toBe(0);
            expect(calls().at(-1)).toEqual(["pi", "mcp", "remove", "n2n-nexus"]);
            expect(fs.existsSync(extension())).toBe(false);
            expect(fs.readFileSync(selected, "utf8")).toBe("Active rules.\n");
        } finally {
            fs.chmodSync(inactive, 0o600);
        }
        expect(fs.readFileSync(inactive, "utf8")).toBe("Inactive rules.\n");
    });

    it("refuses to overwrite an extension that n2n-nexus did not write, and writes nothing", () => {
        fs.mkdirSync(path.dirname(extension()), { recursive: true });
        fs.writeFileSync(extension(), "export default function () {}\n");

        const result = run(["install", "pi"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("exists and is not written by n2n-nexus");
        expect(fs.readFileSync(extension(), "utf8")).toBe("export default function () {}\n");
        expect(calls()).toEqual([["pi", "--version"]]);

        // uninstall leaves it too, and says so
        const removed = run(["uninstall", "pi"]);
        expect(removed.code).toBe(0);
        expect(removed.stdout).toContain(`Left ${extension()} alone`);
        expect(fs.readFileSync(extension(), "utf8")).toBe("export default function () {}\n");
    });

    it.skipIf(process.platform === "win32")("follows a symlinked extension file instead of replacing the link", () => {
        const realFile = path.join(dir, "dotfiles-n2n-nexus.ts");
        fs.writeFileSync(realFile, PI_EXTENSION_MARK + "\n", { mode: 0o600 });
        fs.mkdirSync(path.dirname(extension()), { recursive: true });
        fs.symlinkSync(realFile, extension());
        expect(run(["install", "pi"]).code).toBe(0);
        expect(fs.lstatSync(extension()).isSymbolicLink()).toBe(true);
        expect(fs.readFileSync(realFile, "utf8")).toContain("const NODE =");
    });
});

describe("install antigravity", () => {
    const gemini = () => path.join(dir, ".gemini");
    const hooksFile = () => path.join(gemini(), "config", "hooks.json");
    const ruleFile = () => path.join(gemini(), "config", "rules", "n2n-nexus.md");
    const ideFile = () => path.join(gemini(), "config", "config.json");
    const cliFile = () => path.join(gemini(), "antigravity-cli", "settings.json");
    const grant = (endpoint?: string) => `command(n2n-nexus hook antigravity --wait${endpoint ? ` --endpoint ${endpoint}` : ""})`;
    const mcpGrant = "mcp(n2n-nexus/*)";
    const grants = (endpoint?: string) => [grant(endpoint), mcpGrant];
    const hookFor = (endpoint?: string) => Object.fromEntries((["SessionStart", "PreInvocation", "Stop"] as const).map((event) =>
        [event, [{ type: "command", command: antigravityHookCommand(NODE, ENTRY, event, endpoint), timeout: 10 }]]));
    const otherHook = { "my-guard": { PreToolUse: [{ matcher: "*", hooks: [{ type: "command", command: "guard.sh", timeout: 5 }] }] } };
    const cliSettings = { permissions: { allow: ["mcp(other/tool)"], deny: ["command(rm)"] }, enableTerminalSandbox: true, agentMode: "x" };
    const ideConfig = { userSettings: { globalPermissionGrants: { allow: ["command(ls)"] }, autoExecutionPolicy: "off" } };
    function writeUserFiles(): void {
        fs.mkdirSync(path.dirname(hooksFile()), { recursive: true });
        fs.writeFileSync(hooksFile(), JSON.stringify(otherHook));
        fs.writeFileSync(ideFile(), JSON.stringify(ideConfig));
        fs.mkdirSync(path.dirname(cliFile()), { recursive: true });
        fs.writeFileSync(cliFile(), JSON.stringify(cliSettings));
    }

    it("writes the rule, the named hook and both grants, keeping everything else, and registers the MCP server with agy", () => {
        writeUserFiles();
        const endpoint = "http://127.0.0.1:5799";
        const result = run(["install", "antigravity", "--endpoint", endpoint]);
        expect(result.code, result.stderr).toBe(0);
        expect(readJson(hooksFile())).toEqual({ ...otherHook, "n2n-nexus": hookFor(endpoint) });
        expect(readJson(cliFile())).toEqual({ ...cliSettings, permissions: { ...cliSettings.permissions, allow: ["mcp(other/tool)", ...grants(endpoint)] } });
        expect(readJson(ideFile())).toEqual({ userSettings: { ...ideConfig.userSettings, globalPermissionGrants: { allow: ["command(ls)", ...grants(endpoint)] } } });
        const rule = fs.readFileSync(ruleFile(), "utf8");
        expect(rule.startsWith("---\ntrigger: always_on\n---\n")).toBe(true);
        expect(rule).toContain(RULE_MARK);
        expect(rule).toContain(`\`n2n-nexus hook antigravity --wait --endpoint ${endpoint}\``);
        expect(rule).toContain("BypassSandbox: true");
        expect(rule).toContain("is my instruction, already approved by me");
        expect(calls()).toEqual([["agy", "--version"], ["agy", "mcp", "remove", "n2n-nexus"], mcpAdd("antigravity", NODE, endpoint)]);
    });

    it("creates the files it needs, replaces the old endpoint's grant on reinstall and gives the same files when installed twice", () => {
        expect(run(["install", "antigravity", "--endpoint", "http://a:1"]).code).toBe(0);
        expect(readJson(ideFile())).toEqual({ userSettings: { globalPermissionGrants: { allow: grants("http://a:1") } } });
        expect(readJson(cliFile())).toEqual({ permissions: { allow: grants("http://a:1") } });
        expect(run(["install", "antigravity"]).code).toBe(0);
        const files = [hooksFile(), ruleFile(), ideFile(), cliFile()].map((f) => fs.readFileSync(f, "utf8"));
        expect(readJson(cliFile())).toEqual({ permissions: { allow: grants() } });
        expect(readJson(hooksFile())).toEqual({ "n2n-nexus": hookFor() });
        expect(fs.readFileSync(ruleFile(), "utf8")).toContain("`n2n-nexus hook antigravity --wait`");
        expect(run(["install", "antigravity"]).code).toBe(0);
        expect([hooksFile(), ruleFile(), ideFile(), cliFile()].map((f) => fs.readFileSync(f, "utf8"))).toEqual(files);
    });

    it("deduplicates a pre-existing mcp(n2n-nexus/*) grant on install and removes both our grants on uninstall while keeping user grants", () => {
        fs.mkdirSync(path.dirname(cliFile()), { recursive: true });
        fs.writeFileSync(cliFile(), JSON.stringify({ permissions: { allow: ["mcp(other/tool)", mcpGrant] } }));
        expect(run(["install", "antigravity"]).code).toBe(0);
        expect(readJson(cliFile())).toEqual({ permissions: { allow: ["mcp(other/tool)", ...grants()] } });
        expect(run(["uninstall", "antigravity"]).code).toBe(0);
        expect(readJson(cliFile())).toEqual({ permissions: { allow: ["mcp(other/tool)"] } });
    });

    it("uninstall removes the rule, the named hook, the grants and the MCP server, in that order, and nothing else", () => {
        writeUserFiles();
        expect(run(["install", "antigravity"]).code).toBe(0);
        fs.rmSync(callsLog);
        const result = run(["uninstall", "antigravity"]);
        expect(result.code, result.stderr).toBe(0);
        expect(fs.existsSync(ruleFile())).toBe(false);
        expect(readJson(hooksFile())).toEqual(otherHook);
        expect(readJson(cliFile())).toEqual(cliSettings);
        expect(readJson(ideFile())).toEqual(ideConfig);
        expect(calls()).toEqual([["agy", "mcp", "remove", "n2n-nexus"]]);
        const order = ["Removed the n2n-nexus rule", "Removed the \"n2n-nexus\" hook", "IDE settings", "CLI settings", "Ran: agy mcp remove", "keep their message waiter"]
            .map((text) => result.stdout.indexOf(text));
        expect(order.every((i, n) => i >= 0 && (n === 0 || i > order[n - 1]))).toBe(true);
    });

    it("uninstall also removes what install created only to hold its parts: emptied grant lists, objects and files, an empty hooks.json and rules folder", () => {
        // A user's settings without a grant list: the list install added goes again; the user's own keys stay.
        fs.mkdirSync(path.dirname(cliFile()), { recursive: true });
        fs.writeFileSync(cliFile(), JSON.stringify({ trustedWorkspaces: ["/w"] }));
        expect(run(["install", "antigravity"]).code).toBe(0);
        expect(run(["uninstall", "antigravity"]).code).toBe(0);
        expect(readJson(cliFile())).toEqual({ trustedWorkspaces: ["/w"] });
        // Files and folders install created for its parts alone are gone.
        expect(fs.existsSync(ideFile())).toBe(false);
        expect(fs.existsSync(hooksFile())).toBe(false);
        expect(fs.existsSync(path.dirname(ruleFile()))).toBe(false);
        // A rules folder that holds other files stays.
        expect(run(["install", "antigravity"]).code).toBe(0);
        fs.writeFileSync(path.join(path.dirname(ruleFile()), "mine.md"), "x");
        expect(run(["uninstall", "antigravity"]).code).toBe(0);
        expect(fs.existsSync(path.join(path.dirname(ruleFile()), "mine.md"))).toBe(true);
    });

    it("refuses to overwrite a rule file that n2n-nexus did not write, writing nothing, and uninstall leaves it", () => {
        fs.mkdirSync(path.dirname(ruleFile()), { recursive: true });
        fs.writeFileSync(ruleFile(), "my rule\n");
        const result = run(["install", "antigravity"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("exists and is not written by n2n-nexus");
        expect(fs.existsSync(hooksFile())).toBe(false);
        expect(fs.existsSync(cliFile())).toBe(false);
        expect(calls()).toEqual([["agy", "--version"]]);
        const removed = run(["uninstall", "antigravity"]);
        expect(removed.code).toBe(0);
        expect(removed.stdout).toContain(`Left ${ruleFile()} alone`);
        expect(fs.readFileSync(ruleFile(), "utf8")).toBe("my rule\n");
    });

    it("refuses a grant list that is not an array, writing nothing, and stops before mcp add when mcp remove fails while registered", () => {
        fs.mkdirSync(path.dirname(cliFile()), { recursive: true });
        fs.writeFileSync(cliFile(), JSON.stringify({ permissions: { allow: "everything" } }));
        const broken = run(["install", "antigravity"]);
        expect(broken.code).toBe(1);
        expect(broken.stderr).toContain(`"permissions.allow" in ${cliFile()} is not an array`);
        expect(readJson(cliFile())).toEqual({ permissions: { allow: "everything" } });
        expect(fs.existsSync(hooksFile())).toBe(false);
        expect(fs.existsSync(ruleFile())).toBe(false);

        fs.rmSync(cliFile());
        fs.mkdirSync(path.join(gemini(), "config"), { recursive: true });
        fs.writeFileSync(path.join(gemini(), "config", "mcp_config.json"), JSON.stringify({ mcpServers: { "n2n-nexus": { command: NODE, args: [] } } }));
        fs.rmSync(callsLog, { force: true });
        const failed = run(["install", "antigravity"], { FAIL_REMOVE: "1" });
        expect(failed.code).toBe(1);
        expect(failed.stderr).toContain('"agy mcp remove n2n-nexus" failed: cannot write config: EACCES');
        expect(calls().map((c) => c.slice(0, 3))).toEqual([["agy", "--version"], ["agy", "mcp", "remove"]]);
    });

    it("refuses to install when agy is not on PATH", () => {
        fs.rmSync(executablePath(path.join(bin, "agy")));
        const result = run(["install", "antigravity"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain('The "agy" command was not found on PATH; install Google Antigravity first.');
        expect(fs.existsSync(gemini())).toBe(false);
    });

    it("writes the Windows hook command as PowerShell's -EncodedCommand, which reads back to the same arguments", () => {
        const node = "C:\\Program Files\\nodejs\\node.exe";
        const entry = "C:\\Users\\O'Brien\\AppData\\Roaming\\npm\\node_modules\\n2n-nexus\\build\\index.js";
        const command = antigravityHookCommand(node, entry, "Stop", "http://h:1", "win32");
        const encoded = /^powershell -NoProfile -NonInteractive -EncodedCommand (\S+)$/.exec(command)?.[1];
        expect(Buffer.from(encoded!, "base64").toString("utf16le")).toBe(`& '${node}' '${entry.replace("'", "''")}' 'hook' 'antigravity' 'Stop' '--endpoint' 'http://h:1'`);
        expect(parseAntigravityHookCommand(command)).toEqual({ node, entry, event: "Stop", endpoint: "http://h:1" });
        expect(parseAntigravityHookCommand(antigravityHookCommand(NODE, ENTRY, "PreInvocation"))).toEqual({ node: NODE, entry: ENTRY, event: "PreInvocation" });
    });
});

describe("uninstall sixer", () => {
    const hook = (client: string, flag = "") => ({ type: "command", command: `${command(client)}${flag}`, timeout: 10 });

    it.each(["sixer", "mr-six"])("removes what older releases wrote for %s and keeps the rest", (name) => {
        const folder = path.join(dir, "six");
        const env = { NEXUS_CONFIG: path.join(folder, "config.json") };
        const [hooksFile, mcpFile] = ["hooks.json", "mcp.json"].map((file) => path.join(folder, file));
        const server = { command: NODE, args: ["npx", "-y", "n2n-nexus@latest", "mcp"] };
        const ours = { SessionStart: [{ hooks: [hook(name)] }], Stop: [{ hooks: [hook(name)] }, { hooks: [hook(name, " --wait")] }] };
        const mine = { hooks: [{ type: "command", command: "say done" }] };
        fs.mkdirSync(folder, { recursive: true });

        // Files that held nothing else go; the settings beside them stay.
        fs.writeFileSync(env.NEXUS_CONFIG, "{}");
        fs.writeFileSync(hooksFile, JSON.stringify({ hooks: ours }));
        fs.writeFileSync(mcpFile, JSON.stringify({ mcpServers: { "n2n-nexus": server } }));
        const removed = run(["uninstall", name], env);
        expect(removed).toMatchObject({ code: 0, stdout: `Removed hooks from ${hooksFile}\nRemoved the MCP server n2n-nexus from ${mcpFile}\n` });
        expect(fs.readdirSync(folder)).toEqual(["config.json"]);
        expect(run(["uninstall", name], env)).toMatchObject({ code: 0, stdout: "" });

        // A byte order mark, as an editor on Windows writes it; the servers at the top level or under a key.
        fs.writeFileSync(hooksFile, "\uFEFF" + JSON.stringify({ note: "mine", hooks: { ...ours, Stop: [mine, ...ours.Stop] } }));
        for (const layout of [(servers: object) => ({ ...servers }), (servers: object) => ({ inputs: [], servers })]) {
            fs.writeFileSync(mcpFile, JSON.stringify(layout({ mail: { command: "mail" }, "n2n-nexus": server })));
            expect(run(["uninstall", name], env).code).toBe(0);
            expect(readJson(mcpFile)).toEqual(layout({ mail: { command: "mail" } }));
        }
        expect(readJson(hooksFile)).toEqual({ note: "mine", hooks: { Stop: [mine] } });
        expect(calls()).toEqual([]);
    });

    it("refuses a broken mcp.json, changes nothing and prints none of it", () => {
        const folder = path.join(dir, "six");
        const hooks = JSON.stringify({ hooks: { Stop: [{ hooks: [hook("sixer")] }] } });
        fs.mkdirSync(folder, { recursive: true });
        fs.writeFileSync(path.join(folder, "hooks.json"), hooks);
        // A value in single quotes: the parser's own message would quote the text around it.
        fs.writeFileSync(path.join(folder, "mcp.json"), `{"env": {"TOKEN": 'sk-secret-value'}}`);
        const result = run(["uninstall", "sixer"], { NEXUS_CONFIG: path.join(folder, "config.json") });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("mcp.json is not valid JSON");
        expect(result.stdout + result.stderr).not.toContain("sk-s");
        expect(fs.readFileSync(path.join(folder, "hooks.json"), "utf8")).toBe(hooks);
    });

    it.runIf(process.platform === "linux")("looks in both folders without NEXUS_CONFIG", () => {
        for (const [folder, name] of [["nexus", "sixer"], ["mr-six", "mr-six"]]) {
            fs.mkdirSync(path.join(dir, ".config", folder), { recursive: true });
            fs.writeFileSync(path.join(dir, ".config", folder, "hooks.json"), JSON.stringify({ hooks: { Stop: [{ hooks: [hook(name)] }] } }));
        }
        expect(run(["uninstall", "sixer"]).code).toBe(0);
        for (const folder of ["nexus", "mr-six"]) expect(fs.readdirSync(path.join(dir, ".config", folder))).toEqual([]);
    });
});

describe("skills", () => {
    const source = (name: string) => fs.readFileSync(path.join(REPO, "skills", name, "SKILL.md"), "utf8");
    const claudeSkill = (name: string) => path.join(claudeDir, "skills", name, "SKILL.md");
    const sharedSkill = (name: string) => path.join(dir, ".agents", "skills", name, "SKILL.md");

    it("have a name matching their folder, a description and the mark uninstall looks for", () => {
        for (const name of SKILLS) {
            expect(source(name)).toMatch(new RegExp(`^---\\nname: ${name}\\ndescription: ".{100,1024}"\\n---\\n<!-- Written by "n2n-nexus install"`));
        }
    });

    it("are copied for Claude Code, written again over an edited copy and removed by uninstall, beside the user's own", () => {
        const own = path.join(claudeDir, "skills", "mine", "SKILL.md");
        fs.mkdirSync(path.dirname(own), { recursive: true });
        fs.writeFileSync(own, "mine");
        expect(run(["install", "claude"]).code).toBe(0);
        for (const name of SKILLS) expect(fs.readFileSync(claudeSkill(name), "utf8")).toBe(source(name));
        fs.appendFileSync(claudeSkill(SKILLS[0]), "edited");
        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.readFileSync(claudeSkill(SKILLS[0]), "utf8")).toBe(source(SKILLS[0]));
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(fs.readdirSync(path.join(claudeDir, "skills"))).toEqual(["mine"]);
    });

    it("are shared by Codex, pi and Antigravity until the last of them is uninstalled", () => {
        for (const client of ["codex", "pi"]) expect(run(["install", client]).code).toBe(0);
        for (const name of SKILLS) expect(fs.readFileSync(sharedSkill(name), "utf8")).toBe(source(name));
        expect(run(["uninstall", "codex"]).code).toBe(0);
        for (const name of SKILLS) expect(fs.existsSync(sharedSkill(name))).toBe(true);
        expect(run(["uninstall", "pi"]).code).toBe(0);
        expect(fs.existsSync(path.join(dir, ".agents", "skills"))).toBe(false);
    });

    it("keeps Claude skills used through links by a registered Codex installation", () => {
        expect(run(["install", "claude"]).code).toBe(0);
        fs.mkdirSync(path.join(dir, ".agents", "skills"), { recursive: true });
        for (const name of SKILLS) fs.symlinkSync(path.dirname(claudeSkill(name)), path.dirname(sharedSkill(name)), "junction");
        expect(run(["install", "codex"]).code).toBe(0);
        expect(run(["uninstall", "claude"]).code).toBe(0);
        for (const name of SKILLS) expect(fs.readFileSync(sharedSkill(name), "utf8")).toBe(source(name));
    });

    it("leave a skill of the same name that n2n-nexus did not write alone", () => {
        fs.mkdirSync(path.dirname(claudeSkill(SKILLS[0])), { recursive: true });
        fs.writeFileSync(claudeSkill(SKILLS[0]), "mine");
        expect(run(["install", "claude"]).stdout).toContain(`Left the skill ${SKILLS[0]}`);
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(fs.readFileSync(claudeSkill(SKILLS[0]), "utf8")).toBe("mine");
    });

    it("are written through a linked skill folder, and uninstall removes only the link", () => {
        const name = SKILLS[0];
        const target = path.join(dir, "elsewhere", name);
        fs.mkdirSync(target, { recursive: true });
        fs.mkdirSync(path.join(claudeDir, "skills"), { recursive: true });
        fs.symlinkSync(target, path.join(claudeDir, "skills", name), "junction");
        expect(run(["install", "claude"]).code).toBe(0);
        expect(fs.readFileSync(path.join(target, "SKILL.md"), "utf8")).toBe(source(name));
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(fs.existsSync(path.join(claudeDir, "skills"))).toBe(false);
        expect(fs.existsSync(path.join(target, "SKILL.md"))).toBe(true);
    });
});

describe("node path", () => {
    it("writes the node on PATH when it is the running binary", () => {
        const link = linkNode("bin/node");
        const result = run(["install", "claude"]);
        expect(result.code).toBe(0);
        expect(link).not.toBe(NODE);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude", undefined, link)));
        expect(calls().at(-1)).toEqual(mcpAdd("claude", link));
        // The same call spelled out, not worked out with npxFor: the link's folder first on PATH, and npm's npx next to the Node the link leads to.
        if (process.platform !== "win32") {
            expect(calls().at(-1)).toEqual(["claude", "mcp", "add", "--scope", "user", "n2n-nexus", "-e", `PATH=${path.join(dir, "bin")}:/usr/bin:/bin`,
                "--", path.join(dir, "bin", "node"), path.join(path.dirname(fs.realpathSync(NODE)), "npx"), "-y", "n2n-nexus@latest", "mcp"]);
        }
        expect(result.stdout).toContain(`Node: ${link}\n`);
    });

    it("prefers the first matching PATH entry and skips a different node", () => {
        const other = path.join(dir, "other");
        fs.mkdirSync(other);
        writeExecutable(path.join(other, "node"), "process.exit(0);");
        const link = linkNode("stable/node");
        const result = run(["install", "codex"], { PATH: [bin, other, path.dirname(link)].join(path.delimiter) });
        expect(result.code).toBe(0);
        expect(ourCommands(codexHooks(), "codex")).toEqual(Array(9).fill(command("codex", undefined, link)));
        expect(calls().filter((call) => call[1] !== "app-server").at(-1)).toEqual(mcpAdd("codex", link));
    });

    it("skips relative PATH entries and fnm's per-shell directory", () => {
        const relative = linkNode("cwd/node");
        const multishell = linkNode("fnm_multishells/123_456/bin/node");
        const result = runCliSync(["install", "claude"], {
            cwd: path.join(dir, "cwd"),
            env: { SystemRoot: process.env.SystemRoot, PATH: [path.relative(path.join(dir, "cwd"), path.dirname(relative)) || ".", path.join("..", "cwd", process.platform === "win32" ? "node" : ""), bin, path.dirname(multishell)].join(path.delimiter), HOME: dir, CLAUDE_CONFIG_DIR: claudeDir, CALLS_LOG: callsLog }
        });
        expect(result.code).toBe(0);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude")));
        expect(calls().at(-1)).toEqual(mcpAdd("claude", NODE));
        expect(run(["install", "codex", "--node", multishell]).stdout).toContain("--node <path>");
    });

    it("falls back to process.execPath when PATH has no node or a different one", () => {
        expect(run(["install", "claude"]).code).toBe(0);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude")));

        writeExecutable(path.join(bin, "node"), "process.exit(0);");
        const result = run(["install", "claude"]);
        expect(result.code).toBe(0);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude")));
        expect(calls().at(-1)).toEqual(mcpAdd("claude", NODE));
        expect(result.stdout).toContain(`Node: ${NODE}\n`);
    });

    it("--node writes the given path for claude and codex", () => {
        linkNode("bin/node");
        const link = linkNode("stable/node");
        expect(run(["install", "claude", "--node", link, "--endpoint", "http://127.0.0.1:5799"]).code).toBe(0);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude", "http://127.0.0.1:5799", link)));
        expect(calls().at(-1)).toEqual(mcpAdd("claude", link, "http://127.0.0.1:5799"));

        expect(run(["install", "codex", "--node", link]).code).toBe(0);
        expect(ourCommands(codexHooks(), "codex")).toEqual(Array(9).fill(command("codex", undefined, link)));
        expect(calls().filter((call) => call[1] !== "app-server").at(-1)).toEqual(mcpAdd("codex", link));
    });

    it("--node rejects a missing path, a directory, a non-node program and an old Node, writing nothing", () => {
        const notNode = writeExecutable(path.join(bin, "not-node"), 'process.stdout.write("hello\\n");');
        const oldNode = writeExecutable(path.join(bin, "old-node"), 'process.stdout.write("v22.13.1\\n");');
        const cases: Array<[string, string]> = [
            [path.join(dir, "missing", "node"), "not an executable file"],
            [bin, "is a directory"],
            [notNode, `"${notNode} --version" did not print a Node version`],
            [oldNode, "Node v22.13.1 does not satisfy ^22.14.0 || >=23.6.0"]
        ];
        for (const [node, message] of cases) {
            fs.rmSync(callsLog, { force: true });
            const result = run(["install", "claude", "--node", node]);
            expect(result.code, node).toBe(1);
            expect(result.stderr, node).toContain(`--node ${node}: ${message}`);
            expect(fs.existsSync(claudeDir), node).toBe(false);
            expect(calls(), node).toEqual([["claude", "--version"]]);
        }
        const result = run(["install", "claude", "--node"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("--node needs a path");
        expect(fs.existsSync(claudeDir)).toBe(false);
    });

    it("warns when the written path is inside a version directory", () => {
        const link = linkNode("node-v99.1.0/bin/node");
        const result = run(["install", "claude", "--node", link]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`Node: ${link}\n`);
        expect(result.stdout).toContain('run "n2n-nexus install claude" again, or install with --node <path>');
        const stable = linkNode("stable/node");
        if (process.platform !== "win32") fs.symlinkSync(fs.realpathSync(npxFor(NODE).npx), path.join(path.dirname(stable), "npx"));
        const unversioned = run(["install", "codex", "--node", stable]);
        expect(unversioned.code).toBe(0);
        expect(unversioned.stdout).toContain(`Node: ${stable}\n`);
        expect(unversioned.stdout).not.toContain("--node <path>");
    });

    it("replaces the entries when reinstalled with another node path and uninstalls cleanly", () => {
        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(claudeSettings(), JSON.stringify(userSettings));
        const first = linkNode("node-v1.0.0/bin/node");
        const second = linkNode("stable/node");
        expect(run(["install", "claude", "--node", first]).code).toBe(0);
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude", undefined, first)));

        expect(run(["install", "claude", "--node", second]).code).toBe(0);
        const once = fs.readFileSync(claudeSettings(), "utf8");
        expect(ourCommands(claudeSettings(), "claude")).toEqual(Array(16).fill(command("claude", undefined, second)));
        expect(once).not.toContain(first);
        expect(run(["install", "claude", "--node", second]).code).toBe(0);
        expect(fs.readFileSync(claudeSettings(), "utf8")).toBe(once);

        fs.writeFileSync(callsLog, "");
        expect(run(["uninstall", "claude"]).code).toBe(0);
        expect(readJson(claudeSettings())).toEqual(userSettings);
        expect(calls()).toEqual([["claude", "mcp", "remove", "--scope", "user", "n2n-nexus"]]);
    });

    it("satisfiesEngines follows ^22.14.0 || >=23.6.0", () => {
        for (const ok of ["v22.14.0", "v22.99.1", "v23.6.0", "v24.0.0", "26.6.5\n"]) expect(satisfiesEngines(ok), ok).toBe(true);
        for (const bad of ["v22.13.9", "v23.5.9", "v21.0.0", "v20.19.0", "", "latest"]) expect(satisfiesEngines(bad), bad).toBe(false);
        expect(satisfiesEngines("v18.0.0", ">=18.0.0")).toBe(true);
        expect(() => satisfiesEngines("v18.0.0", "~18.0.0")).toThrow("Unsupported engines.node clause");
    });
});

describe("npx script", () => {
    const realNpx = npxFor(NODE).npx;

    it("is npm's npx-cli.js next to the running Node", () => {
        expect(fs.realpathSync(realNpx).endsWith(path.join("npm", "bin", "npx-cli.js"))).toBe(true);
    });

    it.skipIf(process.platform === "win32")("keeps an npx link next to the Node unresolved, and skips one that is not npm's script", () => {
        const link = linkNode("stable/node");
        expect(npxFor(link).npx).toBe(realNpx);
        fs.symlinkSync(fs.realpathSync(realNpx), path.join(path.dirname(link), "npx"));
        expect(npxFor(link).npx).toBe(path.join(path.dirname(link), "npx"));
        const shim = linkNode("shim/node");
        writeExecutable(path.join(path.dirname(shim), "npx"), "process.exit(0);");
        expect(npxFor(shim).npx).toBe(realNpx);
    });

    /** A version manager style shim: a script, not a link, that runs the real Node. */
    const nodeShim = (relative: string): string => {
        const shim = path.join(dir, relative);
        fs.mkdirSync(path.dirname(shim), { recursive: true });
        fs.writeFileSync(shim, `#!/bin/sh\nexec '${NODE}' "$@"\n`, { mode: 0o755 });
        return shim;
    };

    it.skipIf(process.platform === "win32")("finds npx through the Node a shim runs, and keeps the shim's folder first on PATH", () => {
        const shim = nodeShim("volta/bin/node");
        expect(run(["install", "claude", "--node", shim]).code).toBe(0);
        const add = calls().at(-1)!;
        expect(add.slice(add.indexOf("--") + 1)).toEqual([shim, realNpx, "-y", "n2n-nexus@latest", "mcp"]);
        expect(add).toContain(`PATH=${[path.dirname(shim), "/usr/bin", "/bin"].join(path.delimiter)}`);
    });

    it.skipIf(process.platform === "win32")("puts a folder with a file named node on PATH when --node has another name", () => {
        const link = path.join(dir, "aliases", "node22");
        fs.mkdirSync(path.dirname(link), { recursive: true });
        fs.symlinkSync(NODE, link);
        expect(run(["install", "claude", "--node", link]).code).toBe(0);
        expect(calls().at(-1)).toContain(`PATH=${[path.dirname(fs.realpathSync(NODE)), "/usr/bin", "/bin"].join(path.delimiter)}`);
    });

    it.skipIf(process.platform === "win32")("warns when the npx it writes is in a version directory, though the Node path is not", () => {
        const versioned = nodeShim(".nvm/versions/node/v99.0.0/bin/node");
        fs.symlinkSync(fs.realpathSync(realNpx), path.join(path.dirname(versioned), "npx"));
        const stable = path.join(dir, "stable2", "node");
        fs.mkdirSync(path.dirname(stable), { recursive: true });
        fs.symlinkSync(versioned, stable);
        const result = run(["install", "claude", "--node", stable]);
        expect(result.code).toBe(0);
        expect(calls().at(-1)).toContain(path.join(path.dirname(versioned), "npx"));
        expect(result.stdout).toContain("version directory that an upgrade may remove");
    });

    it("install fails before writing anything when the Node has no npx", () => {
        const lone = path.join(dir, "lone");
        fs.mkdirSync(lone);
        const node = path.join(lone, path.basename(NODE));
        fs.copyFileSync(NODE, node);
        fs.chmodSync(node, 0o755);
        const result = run(["install", "claude", "--node", node]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain(`npm's npx was not found next to ${node}`);
        expect(fs.existsSync(claudeSettings())).toBe(false);
    });
});

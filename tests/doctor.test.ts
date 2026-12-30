import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import fs from "node:fs";
import path from "node:path";

import { ENTRY, REPO, runCli } from "./helpers/cli.js";
import { cleanupExecutables, executablePath, writeExecutable } from "./helpers/executable.js";
import { closedPort, listen } from "./helpers/http.js";
import { HOOK, Host } from "./conformance/harness.js";

import { CLAUDE_EVENTS, CODEX_EVENTS } from "../src/cli/hook-command.js";
import { DIRECT_MESSAGE_RULE, instructionsFor } from "../src/cli/install.js";
import { npxFor } from "../src/cli/node-runtime.js";
import { antigravityHook, renderRule, waiterGrant } from "../src/cli/antigravity.js";
import { readMcpCommand } from "../src/cli/mcp-config.js";
import { runDoctor } from "../src/cli/doctor.js";
import { renderPiExtension } from "../src/cli/pi.js";
import { NexusClient, NexusTransportError } from "../src/client/nexus-client.js";
import { LOCAL_ENDPOINT } from "../src/client/discovery.js";

// Runs the built CLI (built by the globalSetup).
const TMP = path.join(REPO, "tests", "tmp", "doctor");
const NODE = process.execPath;
const NPX = npxFor(NODE).npx;
/** The MCP server arguments install writes after the Node path. */
const MCP_ARGS = [NPX, "-y", "n2n-nexus@latest", "mcp"];

let dir: string;
let claudeDir: string;
let codexHome: string;
let piAgentDir: string;
/** A real n2n-nexus-host (the test build); doctor checks it through NEXUS_ENDPOINT unless a test says otherwise. */
const host = new Host();
let hostEndpoint: string;
let hostVersion: string;
/** The Codex doctor asks about hook trust: none by default (it cannot be run), so the checks never ask a real Codex. */
let codexCommand: string;

async function run(args: string[], endpoint = hostEndpoint, PATH = process.env.PATH): Promise<{ code: number | null; stdout: string; stderr: string }> {
    const { code, stdout, stderr } = await runCli(["doctor", ...args], {
        env: { SystemRoot: process.env.SystemRoot, PATH, HOME: dir, USERPROFILE: dir, CLAUDE_CONFIG_DIR: claudeDir, CODEX_HOME: codexHome, PI_CODING_AGENT_DIR: piAgentDir, NEXUS_CONFIG: path.join(dir, "six", "config.json"), NEXUS_ENDPOINT: endpoint, NEXUS_CODEX_COMMAND: codexCommand }
    });
    return { code, stdout, stderr };
}

/** The report line doctor prints for a host that passes. */
const hostOk = (endpoint = hostEndpoint) => `host ${endpoint}\n  ok   n2n-nexus-host ${hostVersion}, contract version ${HOOK.contractVersion}\n`;

/** An HTTP server that answers GET /health with `health`. */
function fakeHealth(health: Record<string, unknown>): Promise<{ endpoint: string; close: () => Promise<void> }> {
    return listen((req, res) => {
        req.resume();
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify(req.url === "/health" ? health : { ok: false, error: "not found" }));
    });
}

const hookCommand = (client: string, node = NODE, entry = ENTRY) => `"${node}" "${entry}" hook ${client}`;

/** waitTimeout: the timeout of the background wait hook, null for none. */
function writeClaude(command: string, mcp?: { command: string; args: string[]; env?: Record<string, string> }, waitTimeout: number | null = HOOK.timing.waitHookTimeoutSec): void {
    fs.mkdirSync(claudeDir, { recursive: true });
    const wait = waitTimeout === null ? [] : [{ hooks: [{ type: "command", command: `${command} --wait`, asyncRewake: true, timeout: waitTimeout }] }];
    const hooks: Record<string, unknown[]> = Object.fromEntries(CLAUDE_EVENTS.map(event => [
        event, [{ hooks: [{ type: "command", command, timeout: 10 }] }]
    ]));
    hooks.Stop.unshift({ hooks: [{ type: "command", command: "notify-send done" }] });
    hooks.Stop.push(...wait);
    hooks.UserPromptSubmit.push({ hooks: [{ type: "command", command: `${command} --wait`, async: true, timeout: 10 }] });
    hooks.FileChanged = [{ hooks: [{ type: "command", command: `${command} --wake`, asyncRewake: true, timeout: 10 }] }];
    fs.writeFileSync(path.join(claudeDir, "settings.json"), JSON.stringify({ hooks }));
    fs.writeFileSync(path.join(claudeDir, "CLAUDE.md"), `${instructionsFor("claude")}\n`);
    if (mcp) {
        fs.writeFileSync(path.join(claudeDir, ".claude.json"), JSON.stringify({ mcpServers: { other: { command: "x" }, "n2n-nexus": { type: "stdio", ...mcp } } }));
    }
}

function writeCodex(command: string, mcp?: { command: string; args: string[]; env?: Record<string, string> }): void {
    fs.mkdirSync(codexHome, { recursive: true });
    const hooks: Record<string, unknown[]> = Object.fromEntries(CODEX_EVENTS.map((event) => [event, [{ hooks: [{ type: "command", command, timeout: 10 }] }]]));
    for (const event of ["Stop", "Interrupt"]) hooks[event].push({ hooks: [{ type: "command", command: `${command} --wait`, timeout: 10 }] });
    fs.writeFileSync(path.join(codexHome, "hooks.json"), JSON.stringify({ hooks }));
    fs.writeFileSync(path.join(codexHome, "AGENTS.md"), `${instructionsFor("codex")}\n`);
    if (mcp) {
        fs.writeFileSync(path.join(codexHome, "config.toml"), [
            'model = "gpt-5"',
            "",
            "[mcp_servers.other]",
            'command = "x"',
            "",
            '[mcp_servers."n2n-nexus"]',
            `command = ${JSON.stringify(mcp.command)}`,
            `args = [${mcp.args.map((a) => JSON.stringify(a)).join(", ")}]`,
            ...(mcp.env ? ['[mcp_servers."n2n-nexus".env]', ...Object.entries(mcp.env).map(([key, value]) => `${key} = ${JSON.stringify(value)}`)] : []),
            "",
            "[projects]",
            'command = "not-ours"',
            ""
        ].join("\n"));
    }
}

beforeAll(async () => {
    await host.start();
    hostEndpoint = `http://127.0.0.1:${host.port}`;
    hostVersion = (await host.request<{ version: string }>("GET", "/health")).payload.version;
}, 120_000);

beforeEach(() => {
    fs.rmSync(TMP, { recursive: true, force: true });
    dir = TMP;
    claudeDir = path.join(dir, "claude");
    codexHome = path.join(dir, "codex");
    piAgentDir = path.join(dir, "pi-agent");
    vi.stubEnv("PI_CODING_AGENT_DIR", piAgentDir);
    codexCommand = path.join(dir, "no-codex");
    fs.mkdirSync(dir, { recursive: true });
});

afterAll(async () => {
    await host.dispose();
    fs.rmSync(TMP, { recursive: true, force: true });
    cleanupExecutables();
});

/** A fake `codex app-server` that lists every hook in $CODEX_HOME/hooks.json with the trust status FAKE_TRUST. */
function fakeCodex(status: string): string {
    return writeExecutable(path.join(dir, "fake-codex"), `
const fs = require("node:fs");
const path = require("node:path");
const file = path.join(process.env.CODEX_HOME, "hooks.json");
let buffer = "";
process.stdin.on("data", (chunk) => {
    buffer += chunk;
    let end;
    while ((end = buffer.indexOf("\\n")) >= 0) {
        const message = JSON.parse(buffer.slice(0, end));
        buffer = buffer.slice(end + 1);
        if (message.id === undefined) continue;
        let result = {};
        if (message.method === "hooks/list") {
            const hooks = [];
            for (const [event, groups] of Object.entries(JSON.parse(fs.readFileSync(file, "utf8")).hooks)) groups.forEach((group, g) => group.hooks.forEach((hook, h) =>
                ${JSON.stringify(status)} !== "none" && hooks.push({ key: event + ":" + g + ":" + h, command: hook.command, sourcePath: file, currentHash: "sha256:x", trustStatus: ${JSON.stringify(status)} })));
            result = { data: [{ hooks }] };
        }
        process.stdout.write(JSON.stringify({ id: message.id, result }) + "\\n");
    }
});
`);
}

describe("doctor", () => {
    it("tells a Codex installation from before the Interrupt hook to install again", async () => {
        writeCodex(hookCommand("codex"), { command: NODE, args: MCP_ARGS });
        expect((await run(["codex"])).stdout).toContain(`ok   Codex hooks in ${path.join(codexHome, "hooks.json")}: all events`);
        const file = path.join(codexHome, "hooks.json");
        const { Interrupt: _, ...hooks } = JSON.parse(fs.readFileSync(file, "utf8")).hooks;
        fs.writeFileSync(file, JSON.stringify({ hooks }));
        const result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain("missing or restricted: Interrupt, Interrupt background wait");
        expect(result.stdout).toContain('fix: run "n2n-nexus install codex" again');
    });

    it("checks with Codex that it trusts the hooks", async () => {
        writeCodex(hookCommand("codex"), { command: NODE, args: MCP_ARGS });
        codexCommand = fakeCodex("trusted");
        let result = await run(["codex"]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`ok   hook trust (${codexCommand}): 8 hooks trusted`);
        codexCommand = fakeCodex("modified");
        result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL hook trust (${codexCommand}): not trusted: SessionStart:0:0,`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install codex" again, or trust the n2n-nexus hooks by hand');
        // A Codex that lists none of them (its hooks feature turned off) is told what to check.
        codexCommand = fakeCodex("none");
        result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain("Codex does not list the n2n-nexus hooks: check that hooks are on in Codex's config.toml ([features] hooks)");
        // A Codex that cannot be run is only noted.
        codexCommand = path.join(dir, "no-codex");
        result = await run(["codex"]);
        expect(result.stdout).toContain("note: hook trust not checked");
    });

    it("passes when the hook and MCP commands use a Node that exists and runs", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        writeCodex(hookCommand("codex"), { command: NODE, args: MCP_ARGS });
        const result = await run([]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`ok   hook Node ${NODE}: v${process.versions.node}`);
        expect(result.stdout).toContain(`ok   MCP Node ${NODE}: v${process.versions.node}`);
        expect(result.stdout).toContain(`ok   hook entry ${ENTRY}: ok`);
        expect(result.stdout).toContain(`ok   MCP npx ${NPX}: ok`);
        expect(result.stdout).not.toContain("FAIL");
        expect(result.stdout).not.toContain("fix:");
        // Claude: the hook command, the background wait command and the wake command; Codex: the hook command and the background wait command.
        expect(result.stdout.match(/hook Node/g)).toHaveLength(5);
        expect(result.stdout.endsWith(hostOk())).toBe(true);
    });

    it("reports a background wait hook that an older install left with another timeout, or none", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        let result = await run(["claude"]);
        expect(result.stdout).toContain(`ok   Stop background wait hook in ${path.join(claudeDir, "settings.json")}: timeout ${HOOK.timing.waitHookTimeoutSec} s`);
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS }, 3600);
        result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL Stop background wait hook in ${path.join(claudeDir, "settings.json")}: timeout 3600 s, this client needs ${HOOK.timing.waitHookTimeoutSec} s`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install claude" again');
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS }, null);
        result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL Stop background wait hook in ${path.join(claudeDir, "settings.json")}: missing`);
    });

    it("reports a missing Node in the hooks and the MCP command and says how to fix it", async () => {
        const gone = path.join(dir, "node-v22.0.0", "bin", "node");
        writeClaude(hookCommand("claude", gone), { command: gone, args: MCP_ARGS });
        const result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL hook Node ${gone}: missing`);
        expect(result.stdout).toContain(`FAIL MCP Node ${gone}: missing`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install claude" again (add --node <path>');
    });

    it("reports a Node that does not run, an old Node, a missing entry script and warns about version directories", async () => {
        const bin = path.join(dir, "bin");
        fs.mkdirSync(bin);
        const broken = writeExecutable(path.join(bin, "broken"), "process.exit(3);");
        const old = writeExecutable(path.join(bin, "old"), 'process.stdout.write("v20.1.0\\n");');
        fs.writeFileSync(path.join(bin, "noexec"), "", { mode: 0o644 });
        const versioned = executablePath(path.join(dir, ".nvm", "versions", "node", "v99.0.0", "bin", "node"));
        if (process.platform === "win32") {
            fs.mkdirSync(path.dirname(path.dirname(versioned)), { recursive: true });
            fs.symlinkSync(path.dirname(NODE), path.dirname(versioned), "junction");
        } else {
            fs.mkdirSync(path.dirname(versioned), { recursive: true });
            fs.symlinkSync(NODE, versioned);
        }

        writeCodex(hookCommand("codex", broken, "/nowhere/n2n-nexus/build/index.js"), { command: old, args: ["/nowhere/npx-cli.js", "-y", "n2n-nexus@latest", "mcp"] });
        let result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL hook Node ${broken}: does not run`);
        expect(result.stdout).toContain("FAIL hook entry /nowhere/n2n-nexus/build/index.js: missing");
        expect(result.stdout).toContain(`FAIL MCP Node ${old}: v20.1.0 does not satisfy ^22.14.0 || >=23.6.0`);
        expect(result.stdout).toContain("FAIL MCP npx /nowhere/npx-cli.js: missing");
        expect(result.stdout).toContain('fix: run "n2n-nexus install codex" again');

        writeCodex(hookCommand("codex", path.join(bin, "noexec")), { command: versioned, args: MCP_ARGS });
        result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL hook Node ${path.join(bin, "noexec")}: ${process.platform === "win32" ? "does not run" : "not executable"}`);
        expect(result.stdout).toContain(`ok   MCP Node ${versioned}: v${process.versions.node}, in a version directory that an upgrade may remove`);
        expect(result.stdout).not.toContain("note: after upgrading Node");

        writeCodex(hookCommand("codex", versioned), { command: versioned, args: MCP_ARGS });
        result = await run(["codex"]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain('note: after upgrading Node, run "n2n-nexus install codex" again, or install with --node <path>');
    });

    it("reports an MCP command not in the npx form", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: [ENTRY, "mcp"] });
        const result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL MCP command in ${path.join(claudeDir, ".claude.json")}: not in the form "<node>" "<npx>" -y n2n-nexus@latest mcp`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install claude" again');
    });

    it("ignores malformed and unrelated groups alongside a complete installation", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        const file = path.join(claudeDir, "settings.json");
        const config = JSON.parse(fs.readFileSync(file, "utf8"));
        config.hooks.Stop.unshift(null, { hooks: "oops" });
        config.hooks.PreToolUse.unshift({ matcher: "Bash", hooks: [{ type: "command", command: "notify-send running" }] });
        fs.writeFileSync(file, JSON.stringify(config));
        expect((await run(["claude"])).code).toBe(0);
    });

    it("detects incomplete Claude event coverage even when the same commands exist elsewhere", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        const file = path.join(claudeDir, "settings.json");
        const config = JSON.parse(fs.readFileSync(file, "utf8"));
        const hooks = config.hooks;
        hooks.PreToolUse[0].matcher = "mcp__n2n-nexus__.*";
        hooks.PreToolUse.push({ hooks: [{ type: "command", command: "notify-send running" }] });
        hooks.UserPromptSubmit.shift(); // Only the standby waiter remains.
        hooks.Stop.splice(1, 1); // A user hook and the wait command cannot replace the regular hook.
        for (const event of ["PermissionRequest", "PostToolUseFailure", "PostToolBatch", "Interrupt", "StopFailure"]) delete hooks[event];
        fs.writeFileSync(file, JSON.stringify(config));
        const result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain("missing or restricted: UserPromptSubmit, PreToolUse, PermissionRequest, PostToolUseFailure, PostToolBatch, Stop, Interrupt, StopFailure");
        expect(result.stdout).toContain('fix: run "n2n-nexus install claude" again');
    });

    it.each([
        ["UserPromptSubmit background wait hook", "missing"],
        ["UserPromptSubmit background wait hook", "an asyncRewake hook, which can hold up the prompt"],
        ["FileChanged wake hook", "missing"],
        ["FileChanged wake hook", "not an asyncRewake hook"],
        ["FileChanged wake hook", "timeout 5 s"]
    ])("detects a defective %s: %s", async (label, problem) => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        const file = path.join(claudeDir, "settings.json");
        const config = JSON.parse(fs.readFileSync(file, "utf8"));
        const groups = config.hooks[label.split(" ")[0]];
        const entry = groups.at(-1).hooks[0];
        if (problem === "missing") groups.pop();
        else if (problem === "timeout 5 s") entry.timeout = 5;
        else entry.asyncRewake = !entry.asyncRewake;
        fs.writeFileSync(file, JSON.stringify(config));
        const result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL ${label} in ${file}: ${problem}`);
        expect(result.stdout).toContain("ok   Stop background wait hook");
    });

    it("reports an instructions file without the n2n-nexus block, in the file install writes to", async () => {
        const missing = "missing: sessions may not carry out the tasks that other sessions send them";
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS });
        const claudeMd = path.join(claudeDir, "CLAUDE.md");
        fs.writeFileSync(claudeMd, `# Mine\n\n${instructionsFor("claude")}\n\nMore of mine.\n`);
        let result = await run(["claude"]);
        expect(result.code).toBe(0);
        expect(result.stdout).toContain(`ok   n2n-nexus instructions in ${claudeMd}: ok`);
        // A file with the user's own text only, and no file at all.
        for (const text of ["# Mine\n", undefined]) {
            if (text === undefined) fs.rmSync(claudeMd);
            else fs.writeFileSync(claudeMd, text);
            result = await run(["claude"]);
            expect(result.code).toBe(1);
            expect(result.stdout).toContain(`FAIL n2n-nexus instructions in ${claudeMd}: ${missing}`);
            expect(result.stdout).toContain('fix: run "n2n-nexus install claude" again');
        }

        // Codex reads a non-empty AGENTS.override.md first: install writes to both, so both are checked.
        writeCodex(hookCommand("codex"), { command: NODE, args: MCP_ARGS });
        const override = path.join(codexHome, "AGENTS.override.md");
        fs.writeFileSync(override, "# Override\n");
        result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL n2n-nexus instructions in ${override}: ${missing}`);
        expect(result.stdout).toContain(`ok   n2n-nexus instructions in ${path.join(codexHome, "AGENTS.md")}: ok`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install codex" again');
        // An empty override is not used by Codex, and not written to by install.
        fs.writeFileSync(override, "\n");
        result = await run(["codex"]);
        expect(result.code).toBe(0);
        expect(result.stdout).not.toContain(override);

        // pi: checked when its extension is installed.
        const extension = path.join(piAgentDir, "extensions", "n2n-nexus.ts");
        fs.mkdirSync(path.dirname(extension), { recursive: true });
        fs.writeFileSync(extension, renderPiExtension({ node: NODE, entry: ENTRY }));
        fs.writeFileSync(path.join(piAgentDir, "mcp.json"), JSON.stringify({ mcpServers: { "n2n-nexus": { command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: hostEndpoint } } } }));
        result = await run(["pi"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL n2n-nexus instructions in ${path.join(piAgentDir, "AGENTS.md")}: ${missing}`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install pi" again');
    });

    it("checks the pi extension (its Node path and entry script) and the pi MCP registration", async () => {
        const extension = path.join(piAgentDir, "extensions", "n2n-nexus.ts");
        const mcpFile = path.join(piAgentDir, "mcp.json");
        const written = (node: string) => {
            fs.mkdirSync(path.dirname(extension), { recursive: true });
            fs.writeFileSync(extension, renderPiExtension({ node, entry: ENTRY }));
            fs.mkdirSync(piAgentDir, { recursive: true });
            fs.writeFileSync(mcpFile, JSON.stringify({ mcpServers: { "n2n-nexus": { command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: hostEndpoint } } } }));
            fs.writeFileSync(path.join(piAgentDir, "AGENTS.md"), `${instructionsFor("pi")}\n`);
        };
        written(NODE);
        const good = await run(["pi"]);
        expect(good.code).toBe(0);
        expect(good.stdout).toContain(`  ok   extension Node ${NODE}`);
        expect(good.stdout).toContain(`  ok   extension entry ${ENTRY}`);
        expect(good.stdout).toContain("  ok   MCP npx");

        written(path.join(dir, "missing-node"));
        const broken = await run(["pi"]);
        expect(broken.code).toBe(1);
        expect(broken.stdout).toContain("FAIL extension Node");
        expect(broken.stdout).toContain('fix: run "n2n-nexus install pi" again');

        fs.writeFileSync(extension, "export default function () {}\n");
        const foreign = await run(["pi"]);
        expect(foreign.stdout).toContain("FAIL extension");
        expect(foreign.stdout).toContain("not written by n2n-nexus");
    });

    it("checks Antigravity's named hook, rule, grants, waiter command and MCP server, and reports each missing one", async () => {
        const endpoint = hostEndpoint;
        const bin = path.join(dir, "bin");
        writeExecutable(path.join(bin, "n2n-nexus"), "process.exit(0);");
        const config = path.join(dir, ".gemini", "config");
        const cli = path.join(dir, ".gemini", "antigravity-cli", "settings.json");
        const hooksFile = path.join(config, "hooks.json");
        const ruleFile = path.join(config, "rules", "n2n-nexus.md");
        fs.mkdirSync(path.join(config, "rules"), { recursive: true });
        fs.mkdirSync(path.dirname(cli), { recursive: true });
        fs.writeFileSync(hooksFile, JSON.stringify({ other: {}, "n2n-nexus": antigravityHook(NODE, ENTRY, endpoint) }));
        fs.writeFileSync(ruleFile, renderRule(endpoint, DIRECT_MESSAGE_RULE));
        fs.writeFileSync(path.join(config, "config.json"), JSON.stringify({ userSettings: { globalPermissionGrants: { allow: [waiterGrant(endpoint)] } } }));
        fs.writeFileSync(cli, JSON.stringify({ permissions: { allow: ["command(ls)", waiterGrant(endpoint)] } }));
        fs.writeFileSync(path.join(config, "mcp_config.json"), JSON.stringify({ mcpServers: { "n2n-nexus": { command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: endpoint } } } }));

        const passed = await run(["antigravity"], "http://127.0.0.2:1", bin);
        expect(passed.stdout).toContain(`ok   hook Node ${NODE}`);
        expect(passed.stdout).toContain(`ok   hook entry ${ENTRY}`);
        expect(passed.stdout).toContain(`ok   rule ${ruleFile}: ok`);
        expect(passed.stdout).toContain(`ok   CLI grant in ${cli}: ${waiterGrant(endpoint)}`);
        expect(passed.stdout).toContain("ok   waiter command n2n-nexus on PATH");
        expect(passed.stdout).toContain(`ok   MCP npx ${NPX}`);
        expect(passed.stdout).toContain(hostOk(endpoint));          // the endpoint the hooks name, not NEXUS_ENDPOINT
        expect(passed.code, passed.stdout).toBe(0);

        // Each part missing or out of step is reported.
        fs.writeFileSync(cli, JSON.stringify({ permissions: { allow: [waiterGrant()] } }));
        fs.writeFileSync(ruleFile, renderRule(undefined, DIRECT_MESSAGE_RULE));
        const hooks = antigravityHook(NODE, ENTRY, endpoint);
        delete hooks.Stop;
        fs.writeFileSync(hooksFile, JSON.stringify({ "n2n-nexus": hooks }));
        const failed = await run(["antigravity"], endpoint, path.join(dir, "empty"));
        expect(failed.code).toBe(1);
        expect(failed.stdout).toContain(`FAIL hook "n2n-nexus" Stop in ${hooksFile}: missing`);
        expect(failed.stdout).toContain(`FAIL rule ${ruleFile}: does not name the waiter command n2n-nexus hook antigravity --wait --endpoint ${endpoint}`);
        expect(failed.stdout).toContain(`FAIL CLI grant in ${cli}: ${waiterGrant(endpoint)} missing`);
        expect(failed.stdout).toContain("FAIL waiter command n2n-nexus on PATH: not found");
        expect(failed.stdout).toContain(process.platform === "win32" ? "npm i -g n2n-nexus@latest" : 'npm install -g --prefix "$HOME/.local"');
        expect(failed.stdout).toContain('fix: run "n2n-nexus install antigravity" again');

        fs.writeFileSync(ruleFile, "my own rule\n");
        fs.rmSync(path.join(config, "mcp_config.json"));
        fs.writeFileSync(hooksFile, "{}");
        const missing = await run(["antigravity"], endpoint, bin);
        expect(missing.stdout).toContain(`FAIL hook "n2n-nexus" in ${hooksFile}: not installed`);
        expect(missing.stdout).toContain(`FAIL rule ${ruleFile}: not written by n2n-nexus`);
        expect(missing.stdout).toContain("FAIL MCP server n2n-nexus in");
    });

    it("notes an Antigravity file it cannot parse without failing a check of every client, and fails a check of Antigravity", async () => {
        const config = path.join(dir, ".gemini", "config");
        fs.mkdirSync(config, { recursive: true });
        fs.writeFileSync(path.join(config, "hooks.json"), "{ // not JSON");
        const all = await run([]);
        expect(all.code, all.stdout + all.stderr).toBe(0);
        expect(all.stdout).toContain(`antigravity\n  note: not checked: ${path.join(config, "hooks.json")} is not valid JSON`);
        const named = await run(["antigravity"]);
        expect(named.code).toBe(1);
        expect(named.stderr).toContain("doctor failed");

        const { registeredHooks } = await import("../src/cli/registered-hooks.js");
        vi.stubEnv("HOME", dir);
        vi.stubEnv("USERPROFILE", dir);
        vi.stubEnv("CLAUDE_CONFIG_DIR", claudeDir);
        vi.stubEnv("CODEX_HOME", codexHome);
        vi.stubEnv("PI_CODING_AGENT_DIR", path.join(dir, ".pi", "agent"));
        try {
            writeClaude(hookCommand("claude"));
            const found = registeredHooks(ENTRY);
            expect([...found.keys()]).toEqual(["claude"]);
        } finally {
            vi.unstubAllEnvs();
        }
    });

    it("checks the hooks of Sixer, the hook that wakes a waiting task and the MCP server beside its settings file", async () => {
        const sixDir = path.join(dir, "six");
        const command = `${hookCommand("sixer")} --endpoint ${hostEndpoint}`;
        const write = (wait: Record<string, unknown>, env: Record<string, string>) => {
            fs.mkdirSync(sixDir, { recursive: true });
            const entry = { type: "command", command, timeout: 10 };
            fs.writeFileSync(path.join(sixDir, "hooks.json"), JSON.stringify({ hooks: { SessionStart: [{ hooks: [entry] }], Stop: [{ hooks: [entry] }, { hooks: [{ type: "command", command: `${command} --wait`, ...wait }] }] } }));
            fs.writeFileSync(path.join(sixDir, "mcp.json"), JSON.stringify({ mcpServers: { other: { command: "x" }, "n2n-nexus": { command: NODE, args: MCP_ARGS, env } } }));
        };
        const wait = { asyncRewake: true, timeout: HOOK.timing.waitHookTimeoutSec };
        // Sixer has taken the values of the server's environment out of the file: the endpoint is the hooks' one,
        // and no other host is asked (NEXUS_ENDPOINT names one that does not answer).
        write(wait, { NEXUS_ENDPOINT: "", PATH: "" });
        const closed = `http://127.0.0.1:${await closedPort()}`;
        let result = await run(["sixer"], closed);
        expect(result).toMatchObject({ code: 0, stderr: "" });
        expect(result.stdout).toContain(`sixer\n  ok   hook Node ${NODE}: v${process.versions.node}`);
        expect(result.stdout).toContain(`ok   hook entry ${ENTRY}: ok`);
        expect(result.stdout).toContain(`ok   Stop background wait hook in ${path.join(sixDir, "hooks.json")}: timeout ${HOOK.timing.waitHookTimeoutSec} s`);
        expect(result.stdout).toContain(`ok   MCP npx ${NPX}: ok`);
        expect(result.stdout).not.toContain("instructions");
        expect(result.stdout.endsWith(hostOk())).toBe(true);
        expect(result.stdout).not.toContain(closed);

        // As install wrote it, before Sixer has read the file: the endpoint is there.
        write(wait, { NEXUS_ENDPOINT: hostEndpoint, PATH: "/bin" });
        expect(await run(["sixer"], closed)).toMatchObject({ code: 0 });

        write({ timeout: 10 }, {});
        result = await run(["sixer"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL Stop background wait hook in ${path.join(sixDir, "hooks.json")}: not an asyncRewake hook`);
        expect(result.stdout).toContain('fix: run "n2n-nexus install sixer" again');
    });

    it("notes a file of Sixer it cannot parse without failing a check of every client or printing any of it, and fails a check of Sixer", async () => {
        const sixDir = path.join(dir, "six");
        fs.mkdirSync(sixDir, { recursive: true });
        // Sixer carries on without a hooks.json it cannot read, so the user may not know of it.
        for (const [name, other] of [["hooks.json", "mcp.json"], ["mcp.json", "hooks.json"]]) {
            fs.rmSync(path.join(sixDir, other), { force: true });
            fs.writeFileSync(path.join(sixDir, name), `{"hooks": {}, "env": {"TOKEN": 'sk-secret-value'}}`);
            const all = await run([]);
            expect(all.code, all.stdout + all.stderr).toBe(0);
            expect(all.stdout).toContain(`sixer\n  note: not checked: ${path.join(sixDir, name)} is not valid JSON`);
            expect(all.stdout.endsWith(hostOk())).toBe(true);
            const named = await run(["sixer"]);
            expect(named.code).toBe(1);
            expect(named.stderr).toContain("doctor failed");
            for (const result of [all, named]) expect(result.stdout + result.stderr).not.toContain("sk-s");
        }

        // A broken file that names n2n-nexus was installed and no longer works: that fails every check.
        fs.writeFileSync(path.join(sixDir, "mcp.json"), `{"mcpServers": {"n2n-nexus": {"command": 'node'}}}`);
        const broken = await run([]);
        expect(broken.code).toBe(1);
        expect(broken.stderr).toContain(`doctor failed: ${path.join(sixDir, "mcp.json")} is not valid JSON`);
        fs.rmSync(path.join(sixDir, "mcp.json"));

        // The updater reads every client's hooks: a broken hooks.json of Sixer that holds none of ours is not in its way.
        const { registeredHooks } = await import("../src/cli/registered-hooks.js");
        vi.stubEnv("HOME", dir);
        vi.stubEnv("USERPROFILE", dir);
        vi.stubEnv("CLAUDE_CONFIG_DIR", claudeDir);
        vi.stubEnv("CODEX_HOME", codexHome);
        vi.stubEnv("PI_CODING_AGENT_DIR", path.join(dir, ".pi", "agent"));
        vi.stubEnv("NEXUS_CONFIG", path.join(sixDir, "config.json"));
        try {
            writeClaude(hookCommand("claude"));
            for (const text of ["", "{ // not JSON", '{"hooks": []}']) {
                fs.writeFileSync(path.join(sixDir, "hooks.json"), text);
                expect([...registeredHooks(ENTRY).keys()], text).toEqual(["claude"]);
            }
            fs.writeFileSync(path.join(sixDir, "hooks.json"), `{ // not JSON "${hookCommand("sixer")}"`);
            expect(() => registeredHooks(ENTRY)).toThrow("not valid JSON");
        } finally {
            vi.unstubAllEnvs();
        }
    });

    it("reports what is not installed: only for a named client, and the missing half of a partial install", async () => {
        expect(await run([])).toEqual({ code: 0, stdout: `claude\n  not installed\ncodex\n  not installed\npi\n  not installed\nantigravity\n  not installed\nsixer\n  not installed\n${hostOk()}`, stderr: "" });
        const named = await run(["codex"]);
        expect(named.code).toBe(1);
        expect(named.stdout).toContain('FAIL nothing installed: run "n2n-nexus install codex".');

        writeClaude(hookCommand("claude"));
        let result = await run([]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL MCP server n2n-nexus in ${path.join(claudeDir, ".claude.json")}: not registered`);
        expect(result.stdout).toContain("codex\n  not installed");

        fs.rmSync(claudeDir, { recursive: true });
        writeCodex('"/x/node" "/x/index.js" hook claude', { command: NODE, args: MCP_ARGS });
        result = await run(["codex"]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`FAIL hooks in ${path.join(codexHome, "hooks.json")}: not installed`);
        expect(result.stdout).toContain(`ok   MCP Node ${NODE}`);
    });

    it("rejects an unknown client and a broken settings file", async () => {
        const usage = await run(["cursor"]);
        expect(usage.code).toBe(1);
        expect(usage.stderr).toContain("Usage: n2n-nexus doctor [claude|codex|pi|antigravity|sixer]");

        fs.mkdirSync(claudeDir, { recursive: true });
        fs.writeFileSync(path.join(claudeDir, "settings.json"), "{ broken");
        const result = await run(["claude"]);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("doctor failed");
        expect(result.stderr).toContain("not valid JSON");
    });

    it("checks the host each hook command talks to: --endpoint, else NEXUS_ENDPOINT", async () => {
        const other = await fakeHealth({ ok: true, service: "n2n-nexus", version: "9.9.9", contractVersion: HOOK.contractVersion });
        try {
            writeClaude(`${hookCommand("claude")} --endpoint ${other.endpoint}`, { command: NODE, args: MCP_ARGS });
            writeCodex(hookCommand("codex"), { command: NODE, args: MCP_ARGS });
            const result = await run([]);
            expect(result.code).toBe(0);
            expect(result.stdout).toContain(`host ${other.endpoint}\n  ok   n2n-nexus-host 9.9.9, contract version ${HOOK.contractVersion}\n`);
            expect(result.stdout).toContain(hostOk());
        } finally {
            await other.close();
        }
    });

    it("fails when no host answers, and says how to start one", async () => {
        const closed = `http://127.0.0.1:${await closedPort()}`;

        const result = await run([], closed);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(`host ${closed}\n  FAIL not reachable`);
        expect(result.stdout).toContain("Install n2n-nexus-host (https://github.com/n2ns/n2n-nexus/releases)");
        expect(result.stdout).toContain("n2n-nexus-host serve");
    });

    it.each(["claude", "codex"] as const)("checks %s's MCP endpoint independently of healthy hooks", async (client) => {
        const closed = `http://127.0.0.1:${await closedPort()}`;
        const write = client === "claude" ? writeClaude : writeCodex;
        write(`${hookCommand(client)} --endpoint ${hostEndpoint}`, {
            command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: closed }
        });
        const result = await run([client]);
        expect(result.code).toBe(1);
        expect(result.stdout).toContain(hostOk());
        expect(result.stdout).toContain(`host ${closed}\n  FAIL not reachable`);

        write(hookCommand(client), { command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: hostEndpoint } });
        expect((await run([client])).code).toBe(0);
    });

    it("checks the local endpoint when the MCP registration explicitly clears the inherited endpoint", async () => {
        writeClaude(hookCommand("claude"), { command: NODE, args: MCP_ARGS, env: { NEXUS_ENDPOINT: "" } });
        vi.stubEnv("CLAUDE_CONFIG_DIR", claudeDir);
        vi.stubEnv("NEXUS_ENDPOINT", hostEndpoint);
        // No request reaches the user's default host; only endpoint selection is under test.
        vi.spyOn(NexusClient.prototype, "health")
            .mockResolvedValueOnce({ service: "n2n-nexus", version: hostVersion, contractVersion: HOOK.contractVersion })
            .mockRejectedValueOnce(new NexusTransportError("offline", "ECONNREFUSED"));
        const stdout = vi.spyOn(process.stdout, "write").mockReturnValue(true);
        try {
            expect(await runDoctor(["claude"])).toBe(1);
            expect(stdout.mock.calls.map(([text]) => text).join("")).toContain(`host ${LOCAL_ENDPOINT}\n  FAIL not reachable`);
        } finally {
            vi.restoreAllMocks();
            vi.unstubAllEnvs();
        }
    });

    it("fails when the endpoint is not an n2n-nexus host or speaks another contract version", async () => {
        const stranger = await fakeHealth({ ok: true, service: "something-else", version: "1.0.0" });
        const newer = await fakeHealth({ ok: true, service: "n2n-nexus", version: "2.0.0", contractVersion: HOOK.contractVersion + 1 });
        try {
            let result = await run([], stranger.endpoint);
            expect(result.code).toBe(1);
            expect(result.stdout).toContain(`host ${stranger.endpoint}\n  FAIL answers, but is not an n2n-nexus host`);

            result = await run([], newer.endpoint);
            expect(result.code).toBe(1);
            expect(result.stdout).toContain(`FAIL n2n-nexus-host 2.0.0 speaks contract version ${HOOK.contractVersion + 1}, this client ${HOOK.contractVersion}`);
        } finally {
            await stranger.close();
            await newer.close();
        }
    });

    it("readMcpCommand parses the Claude JSON and the Codex TOML forms", async () => {
        const toml = path.join(dir, "config.toml");
        fs.writeFileSync(toml, '[mcp_servers.n2n-nexus]\ncommand = "/a b/node"\nargs = ["/a b/index.js", "mcp"]\nenv = { NEXUS_ENDPOINT = "http://127.0.0.1:5799" }\n');
        expect(readMcpCommand("codex", toml)).toEqual({ command: "/a b/node", args: ["/a b/index.js", "mcp"], endpoint: "http://127.0.0.1:5799" });
        fs.writeFileSync(toml, '[mcp_servers.other]\ncommand = "/x"\n');
        expect(readMcpCommand("codex", toml)).toBeUndefined();
        expect(readMcpCommand("codex", path.join(dir, "none.toml"))).toBeUndefined();

        const json = path.join(dir, ".claude.json");
        fs.writeFileSync(json, JSON.stringify({ mcpServers: { "n2n-nexus": { command: "/n", args: ["/e", "mcp"] } } }));
        expect(readMcpCommand("claude", json)).toEqual({ command: "/n", args: ["/e", "mcp"] });
        fs.writeFileSync(json, JSON.stringify({ mcpServers: {} }));
        expect(readMcpCommand("claude", json)).toBeUndefined();
        fs.writeFileSync(json, "nope");
        expect(() => readMcpCommand("claude", json)).toThrow("not valid JSON");
    });
});

describe("checkHost", () => {
    it("reports a host that answers with an HTTP error as answering, without the start-it hint", async () => {
        const { checkHost } = await import("../src/cli/doctor.js");
        const server = await listen((req, res) => {
            req.resume();
            res.writeHead(403, { "Content-Type": "application/json" });
            res.end(JSON.stringify({ ok: false, error: "Host 'mybox.lan' is not allowed" }));
        });
        try {
            const check = await checkHost(server.endpoint);
            expect(check.ok).toBe(false);
            expect(check.text).toContain("answers with HTTP 403: Host 'mybox.lan' is not allowed");
            expect(check.text).not.toContain("n2n-nexus-host serve");
        } finally {
            await server.close();
        }
    });
});

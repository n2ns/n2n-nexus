/**
 * `n2n-nexus doctor [claude|codex|pi|antigravity|sixer]`: check that the Node path and the entry
 * script in the hook commands (for pi, in its extension file), and the Node path and npm's npx script in the
 * MCP server command (`"<node>" "<npx>" -y n2n-nexus@latest mcp`), that
 * `install` wrote still exist and run, that the host those commands talk to answers
 * GET /health as n2n-nexus-host with this client's contract version, that
 * Codex trusts the Codex hooks (asked through codex-trust.ts), that the instructions
 * files of Claude Code, Codex and pi hold the n2n-nexus block, that Antigravity has
 * the n2n-nexus rule, the waiter's grants and the waiter command on PATH, that Sixer
 * has the hook that wakes a waiting task, and say
 * how to fix what does not. Without a client all are checked; a client with
 * nothing installed is only reported when it was named. Exit code 1 when a
 * check failed.
 */
import { lastClientUpdateFailure } from "./startup-update.js";
import { entryScript } from "./entry.js";
import { currentUpdatePermissionIssue, installHint, updatePermissionIssue } from "./update-permissions.js";
import fs from "node:fs";

import { CONTRACT_VERSION, HOOK_CLIENTS, HOOK_TIMEOUT_SEC, MCP_SERVER_NAME, WAIT_HOOK_TIMEOUT_SEC, isHookClient, noDaemonHint, type HookClient } from "../contract.js";
import { NexusClient, NexusToolError } from "../client/nexus-client.js";
import { DISCOVER_ENDPOINT, LOCAL_ENDPOINT, cachedEndpoint, configuredEndpoint, resolveEndpoint } from "../client/discovery.js";
import { pkg } from "../config/index.js";
import {
    ANTIGRAVITY_EVENTS, ANTIGRAVITY_HOOK_NAME, RULE_MARK, antigravityGrantFiles, antigravityHookCommands, antigravityHooksFile, antigravityRuleFile, grantsIn, waiterCommand, waiterGrant
} from "./antigravity.js";
import { onPath } from "./client-command.js";
import { CLAUDE_EVENTS, CODEX_EVENTS, hookEndpoint, isOurs, ourCommands, parseAntigravityHookCommand, parseHookCommand } from "./hook-command.js";
import { type InstructionClient, hasInstructions, instructionFilesStatus } from "./install.js";
import { MCP_PACKAGE, VERSIONED_NODE_DIR, probeNode } from "./node-runtime.js";
import { configFile, readConfig, readJsonObject } from "./hook-config.js";
import { mcpConfigFile, readMcpCommand } from "./mcp-config.js";
import { mentionsUs } from "./registered-hooks.js";
import { PI_EXTENSION_MARK, piExtensionFile, readPiExtension, readPiExtensionFile } from "./pi.js";

type Check = { ok: boolean; text: string; unreachable?: boolean };

const ok = (text: string): Check => ({ ok: true, text });
const bad = (text: string): Check => ({ ok: false, text });
const VERSIONED_NOTE = "in a version directory that an upgrade may remove";

function checkNode(node: string): Check {
    if (!fs.existsSync(node)) return bad("missing");
    const probe = probeNode(node);
    if (probe.error === "not executable") return bad("not executable");
    if (probe.error === "directory" || probe.error === "no version") return bad("does not run");
    if (probe.error === "unsupported") return bad(`${probe.version} does not satisfy ${pkg.engines.node}`);
    return ok(`${probe.version}${VERSIONED_NODE_DIR.test(node) ? `, ${VERSIONED_NOTE}` : ""}`);
}

function checkEntry(entry: string): Check {
    if (!fs.existsSync(entry)) return bad("missing");
    // An existing hook may still start a different global installation after migration.
    const issue = entry !== entryScript() && updatePermissionIssue(entry);
    return issue ? bad(issue) : ok("ok");
}

/** Ask the host at `endpoint` for GET /health: it must be n2n-nexus-host speaking this client's contract version. */
export async function checkHost(endpoint: string): Promise<Check> {
    let health: { service?: unknown; version?: unknown; contractVersion?: unknown };
    try {
        health = await new NexusClient({ endpoint, timeoutMs: 3000 }).health();
    } catch (error) {
        // It answered but refused (e.g. 403 for a Host name not in its allowedHosts): running, not missing.
        if (error instanceof NexusToolError) return bad(`answers with HTTP ${error.status}: ${error.message}`);
        return { ...bad(`not reachable (${(error as Error).message}). ${noDaemonHint(endpoint)}`), unreachable: true };
    }
    if (health.service !== "n2n-nexus") return bad("answers, but is not an n2n-nexus host");
    const version = typeof health.version === "string" ? health.version : "unknown version";
    if (health.contractVersion !== CONTRACT_VERSION) {
        return bad(`n2n-nexus-host ${version} speaks contract version ${String(health.contractVersion)}, this client ${CONTRACT_VERSION}: upgrade the older of n2n-nexus-host and n2n-nexus`);
    }
    return ok(`n2n-nexus-host ${version}, contract version ${CONTRACT_VERSION}`);
}

type ClaudeEntry = { command: string; asyncRewake?: boolean; timeout?: number };

/** Only an unrestricted Nexus command covers every occurrence of the event. The hooks.json of Codex and Sixer has the form of Claude Code's hooks. */
function claudeEntries(config: { hooks?: Record<string, unknown> }, event: string, client: "claude" | "codex" | "sixer" = "claude"): ClaudeEntry[] {
    const groups = config.hooks?.[event];
    if (!Array.isArray(groups)) return [];
    const entries: ClaudeEntry[] = [];
    for (const group of groups) {
        if (!Array.isArray(group?.hooks) || ![undefined, "", "*", ".*"].includes(group.matcher)) continue;
        for (const entry of group.hooks) {
            if (entry?.type === "command" && isOurs(entry, client)) entries.push(entry);
        }
    }
    return entries;
}

const hasFlag = (entry: ClaudeEntry, flag: string) => entry.command.split(/\s+/).includes(flag);
const isWait = (entry: ClaudeEntry) => hasFlag(entry, "--wait");

/** The hooks that wake a Claude conversation: the wait after a turn, the start of a turn's detached standby wait, and what takes its wake. */
const CLAUDE_WAKE_HOOKS = [
    { event: "Stop", flag: "--wait", label: "Stop background wait hook", rewake: true, timeout: WAIT_HOOK_TIMEOUT_SEC },
    { event: "UserPromptSubmit", flag: "--wait", label: "UserPromptSubmit background wait hook", rewake: false, timeout: HOOK_TIMEOUT_SEC },
    { event: "FileChanged", flag: "--wake", label: "FileChanged wake hook", rewake: true, timeout: HOOK_TIMEOUT_SEC }
];

function checkClaudeWake(entries: ClaudeEntry[], { flag, rewake, timeout }: typeof CLAUDE_WAKE_HOOKS[number]): Check {
    const entry = entries.find(found => hasFlag(found, flag));
    if (!entry) return bad("missing");
    if ((entry.asyncRewake === true) !== rewake) return bad(rewake ? "not an asyncRewake hook" : "an asyncRewake hook, which can hold up the prompt");
    if (entry.timeout !== timeout) return bad(`timeout ${String(entry.timeout)} s, this client needs ${timeout} s`);
    return ok(`timeout ${timeout} s`);
}

/** The block `install` writes into the client's instructions files: without it a session treats a direct message as not its user's. */
function doctorInstructions(client: InstructionClient, report: (label: string, check: Check) => void): void {
    for (const { file, present } of instructionFilesStatus(client)) {
        report(`n2n-nexus instructions in ${file}`, present ? ok("ok") : bad("missing: sessions may not carry out the tasks that other sessions send them"));
    }
}

/** Check the host at each endpoint; prints the report and returns whether all passed. */
async function doctorHosts(endpoints: Set<string>): Promise<boolean> {
    let passed = true;
    for (const configured of endpoints) {
        const cached = configured === DISCOVER_ENDPOINT && cachedEndpoint();
        let endpoint = await resolveEndpoint(configured);
        let check = await checkHost(endpoint);
        if (check.unreachable && cached && cached.endpoint === endpoint) {
            const fresh = await resolveEndpoint(configured, { fresh: true });
            if (fresh !== endpoint) {
                endpoint = fresh;
                check = await checkHost(endpoint);
            }
        }
        if (!check.ok) passed = false;
        const label = endpoint === configured ? endpoint : `${endpoint} (${configured})`;
        process.stdout.write(`host ${label}\n  ${check.ok ? "ok  " : "FAIL"} ${check.text}\n`);
    }
    return passed;
}

/** The MCP server registration of `client`: whether there is one (reported), and the endpoints it names. */
function doctorMcp(client: HookClient, endpoints: Set<string>, defaultEndpoint: string, report: (label: string, check: Check) => void, mcp: ReturnType<typeof readMcpCommand>): void {
    const mcpFile = mcpConfigFile(client);
    if (!mcp) {
        report(`MCP server ${MCP_SERVER_NAME} in ${mcpFile}`, bad("not registered"));
        return;
    }
    // An endpoint the file does not show is the one install wrote into the hooks, which is checked already.
    if (!mcp.endpointHidden) endpoints.add(mcp.endpoint === undefined ? defaultEndpoint : mcp.endpoint || LOCAL_ENDPOINT);
    report(`MCP Node ${mcp.command}`, checkNode(mcp.command));
    const [npx, ...rest] = mcp.args;
    if (npx && rest.join(" ") === `-y ${MCP_PACKAGE} mcp`) report(`MCP npx ${npx}`, checkEntry(npx));
    else report(`MCP command in ${mcpFile}`, bad(`not in the form "<node>" "<npx>" -y ${MCP_PACKAGE} mcp`));
}

/** pi: the extension file that carries the hooks, and the MCP server. */
function doctorPi(endpoints: Set<string>, defaultEndpoint: string): boolean | undefined {
    const file = piExtensionFile();
    const mcp = readMcpCommand("pi", mcpConfigFile("pi"));
    const text = readPiExtensionFile(file);
    if (text === undefined && !mcp) return undefined;
    const lines: string[] = [];
    let failed = false;
    let versioned = false;
    const report = (label: string, check: Check) => {
        lines.push(`  ${check.ok ? "ok  " : "FAIL"} ${label}: ${check.text}`);
        if (!check.ok) failed = true;
        if (check.text.includes(VERSIONED_NOTE)) versioned = true;
    };
    lines.push("pi");
    if (text === undefined) {
        report(`extension in ${file}`, bad("not installed"));
    } else if (!text.startsWith(PI_EXTENSION_MARK)) {
        report(`extension in ${file}`, bad("not written by n2n-nexus"));
    } else {
        const command = readPiExtension(text);
        if (!command) {
            report(`extension in ${file}`, bad("its Node path and entry script cannot be read"));
        } else {
            if (command.endpoint) endpoints.add(command.endpoint);
            else endpoints.add(defaultEndpoint);
            report(`extension Node ${command.node}`, checkNode(command.node));
            report(`extension entry ${command.entry}`, checkEntry(command.entry));
        }
        doctorInstructions("pi", report);
    }
    doctorMcp("pi", endpoints, defaultEndpoint, report, mcp);
    if (failed) {
        lines.push(`  fix: run "n2n-nexus install pi" again (add --node <path> to use a stable Node path such as /usr/local/bin/node).`);
    } else if (versioned) {
        lines.push(`  note: after upgrading Node, run "n2n-nexus install pi" again, or install with --node <path> pointing at a stable entry such as /usr/local/bin/node.`);
    }
    process.stdout.write(lines.join("\n") + "\n");
    return !failed;
}

/** Antigravity: the named hook, the rule file, the waiter's grants and command, and the MCP server. */
function doctorAntigravity(endpoints: Set<string>, defaultEndpoint: string): boolean | undefined {
    const hooksFile = antigravityHooksFile();
    const ruleFile = antigravityRuleFile();
    const commands = antigravityHookCommands(readJsonObject(hooksFile));
    const mcp = readMcpCommand("antigravity", mcpConfigFile("antigravity"));
    let rule: string | undefined;
    try {
        rule = fs.readFileSync(ruleFile, "utf8");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    }
    if (commands.size === 0 && !mcp && rule === undefined) return undefined;
    const lines: string[] = ["antigravity"];
    let failed = false;
    let versioned = false;
    const report = (label: string, check: Check) => {
        lines.push(`  ${check.ok ? "ok  " : "FAIL"} ${label}: ${check.text}`);
        if (!check.ok) failed = true;
        if (check.text.includes(VERSIONED_NOTE)) versioned = true;
    };

    // The endpoint the hooks were installed with: the waiter command, its grants and the rule name it too.
    let endpoint: string | undefined;
    if (commands.size === 0) report(`hook "${ANTIGRAVITY_HOOK_NAME}" in ${hooksFile}`, bad("not installed"));
    else {
        const seen = new Set<string>();
        for (const event of Object.keys(ANTIGRAVITY_EVENTS)) {
            const list = commands.get(event) ?? [];
            const parsed = list.map(parseAntigravityHookCommand).find((p) => p?.event === event);
            if (!parsed) {
                report(`hook "${ANTIGRAVITY_HOOK_NAME}" ${event} in ${hooksFile}`, bad(list.length ? "not an n2n-nexus hook command" : "missing"));
                continue;
            }
            endpoint ??= parsed.endpoint;
            endpoints.add(parsed.endpoint ?? defaultEndpoint);
            for (const [what, file, check] of [["Node", parsed.node, checkNode], ["entry", parsed.entry, checkEntry]] as const) {
                if (seen.has(`${what}\n${file}`)) continue;
                seen.add(`${what}\n${file}`);
                report(`hook ${what} ${file}`, check(file));
            }
        }
    }
    const command = waiterCommand(endpoint);
    if (rule === undefined) report(`rule ${ruleFile}`, bad("missing"));
    else if (!rule.includes(RULE_MARK)) report(`rule ${ruleFile}`, bad("not written by n2n-nexus"));
    else report(`rule ${ruleFile}`, rule.includes(`\`${command}\``) ? ok("ok") : bad(`does not name the waiter command ${command}`));
    for (const { label, file, keys } of antigravityGrantFiles()) {
        report(`${label} grant in ${file}`, grantsIn(readJsonObject(file), keys).includes(waiterGrant(endpoint)) ? ok(waiterGrant(endpoint)) : bad(`${waiterGrant(endpoint)} missing`));
    }
    report("waiter command n2n-nexus on PATH", onPath("n2n-nexus") ? ok("ok") : bad(`not found: install the client with ${installHint}`));
    doctorMcp("antigravity", endpoints, defaultEndpoint, report, mcp);
    if (failed) {
        lines.push(`  fix: run "n2n-nexus install antigravity" again (add --node <path> to use a stable Node path such as /usr/local/bin/node).`);
    } else if (versioned) {
        lines.push(`  note: after upgrading Node, run "n2n-nexus install antigravity" again, or install with --node <path> pointing at a stable entry such as /usr/local/bin/node.`);
    }
    process.stdout.write(lines.join("\n") + "\n");
    return !failed;
}

/**
 * Check one client; prints the report and returns whether everything passed, or undefined when nothing is installed.
 * Adds the endpoints its hook and MCP commands use to `endpoints`, falling back to defaultEndpoint.
 */
function doctorClient(client: HookClient, endpoints: Set<string>, defaultEndpoint: string, named: boolean): boolean | undefined {
    if (client === "pi") return doctorPi(endpoints, defaultEndpoint);
    if (client === "antigravity" || client === "sixer") {
        try {
            return client === "antigravity" ? doctorAntigravity(endpoints, defaultEndpoint) : doctorHooks(client, endpoints, defaultEndpoint);
        } catch (error) {
            // Antigravity writes these files itself, and Sixer carries on without a hooks.json it cannot read:
            // one that cannot be parsed fails only a check of that client, unless a file of Sixer names n2n-nexus,
            // which was installed there and no longer works.
            if (named || (client === "sixer" && [configFile(client), mcpConfigFile(client)].some(mentionsUs))) throw error;
            process.stdout.write(`${client}\n  note: not checked: ${(error as Error).message}\n`);
            return true;
        }
    }
    return doctorHooks(client, endpoints, defaultEndpoint);
}

/** A client whose hooks are entries in a hooks configuration: Claude Code, Codex and Sixer. */
function doctorHooks(client: Exclude<HookClient, "pi" | "antigravity">, endpoints: Set<string>, defaultEndpoint: string): boolean | undefined {
    const hooksFile = configFile(client);
    const mcpFile = mcpConfigFile(client);
    const lines: string[] = [];
    let failed = false;
    let versioned = false;
    const report = (label: string, check: Check) => {
        lines.push(`  ${check.ok ? "ok  " : "FAIL"} ${label}: ${check.text}`);
        if (!check.ok) failed = true;
        if (check.text.includes(VERSIONED_NOTE)) versioned = true;
    };

    const config = readConfig(hooksFile);
    const commands = ourCommands(config, client);
    const mcp = readMcpCommand(client, mcpFile);
    if (commands.size === 0 && !mcp) return undefined;

    for (const command of commands) endpoints.add(hookEndpoint(command) ?? defaultEndpoint);
    lines.push(`${client}`);
    if (commands.size === 0) report(`hooks in ${hooksFile}`, bad("not installed"));
    for (const command of commands) {
        const parsed = parseHookCommand(command);
        if (!parsed) {
            report(`hook command ${command}`, bad("not in the form \"<node>\" \"<entry>\" hook ..."));
            continue;
        }
        report(`hook Node ${parsed.node}`, checkNode(parsed.node));
        report(`hook entry ${parsed.entry}`, checkEntry(parsed.entry));
    }
    if (client === "claude" && commands.size > 0) {
        const missing = CLAUDE_EVENTS.filter(event => !claudeEntries(config, event).some(entry => !isWait(entry)));
        report(`Claude hooks in ${hooksFile}`, missing.length ? bad(`missing or restricted: ${missing.join(", ")}`) : ok("all events"));
        for (const hook of CLAUDE_WAKE_HOOKS) {
            report(`${hook.label} in ${hooksFile}`, checkClaudeWake(claudeEntries(config, hook.event), hook));
        }
    }
    if (client === "codex" && commands.size > 0) {
        const missing = CODEX_EVENTS.filter(event => !claudeEntries(config, event, client).some(entry => !isWait(entry)));
        // The waits that Stop and Interrupt start are what wakes the conversation.
        for (const event of ["Stop", "Interrupt"]) if (!claudeEntries(config, event, client).some(isWait)) missing.push(`${event} background wait`);
        report(`Codex hooks in ${hooksFile}`, missing.length ? bad(`missing or restricted: ${missing.join(", ")}`) : ok("all events"));
    }
    if (client === "sixer" && commands.size > 0) {
        // Without it a task that waits for another session's answer is never woken.
        const wake = CLAUDE_WAKE_HOOKS[0];
        report(`${wake.label} in ${hooksFile}`, checkClaudeWake(claudeEntries(config, wake.event, client), wake));
    }
    if (commands.size > 0 && hasInstructions(client)) doctorInstructions(client, report);
    doctorMcp(client, endpoints, defaultEndpoint, report, mcp);
    if (failed) {
        lines.push(`  fix: run "n2n-nexus install ${client}" again (add --node <path> to use a stable Node path such as /usr/local/bin/node).`);
    } else if (versioned) {
        lines.push(`  note: after upgrading Node, run "n2n-nexus install ${client}" again, or install with --node <path> pointing at a stable entry such as /usr/local/bin/node.`);
    }
    process.stdout.write(lines.join("\n") + "\n");
    return !failed;
}

/**
 * Whether Codex trusts our hooks (it runs untrusted or modified ones not at
 * all); prints the result. A Codex that cannot be asked is only noted.
 */
async function doctorCodexTrust(): Promise<boolean> {
    const { MANUAL_TRUST, NOT_LISTED, codexHookTrust, codexProgram } = await import("./codex-trust.js");
    const program = codexProgram();
    if (!program) {
        process.stdout.write(`  note: hook trust not checked: the "codex" command could not be run.\n`);
        return true;
    }
    let state;
    try {
        state = await codexHookTrust(program, configFile("codex"), false);
    } catch (error) {
        process.stdout.write(`  note: hook trust not checked with ${program.label}: ${(error as Error).message}\n`);
        return true;
    }
    if (state.ours === 0) {
        process.stdout.write(`  FAIL hook trust (${program.label}): ${NOT_LISTED}, then run "n2n-nexus install codex" again.\n`);
        return false;
    }
    if (state.untrusted.length === 0) {
        process.stdout.write(`  ok   hook trust (${program.label}): ${state.ours} hooks trusted\n`);
        return true;
    }
    process.stdout.write(`  FAIL hook trust (${program.label}): not trusted: ${state.untrusted.join(", ")}\n`
        + `  fix: run "n2n-nexus install codex" again, or ${MANUAL_TRUST}.\n`);
    return false;
}

/** Parse `[claude|codex|pi|antigravity|sixer]`, run the checks and return the exit code. */
export async function runDoctor(argv: string[]): Promise<number> {
    const client = argv[0];
    if (client !== undefined && !isHookClient(client)) {
        process.stderr.write("Usage: n2n-nexus doctor [claude|codex|pi|antigravity|sixer]\n");
        return 1;
    }
    try {
        const permission = await currentUpdatePermissionIssue();
        const updateFailure = await lastClientUpdateFailure().catch(() => "Could not read the last client update result.");
        let failed = Boolean(permission || updateFailure);
        if (permission) process.stdout.write(`client update\n  FAIL ${permission}\n`);
        if (updateFailure) process.stdout.write(`client update\n  FAIL ${updateFailure}\n`);
        const defaultEndpoint = configuredEndpoint();
        const endpoints = new Set<string>();
        for (const c of client ? [client] : HOOK_CLIENTS) {
            const result = doctorClient(c, endpoints, defaultEndpoint, client !== undefined);
            if (result === undefined) {
                if (client) {
                    process.stdout.write(`${c}\n  FAIL nothing installed: run "n2n-nexus install ${c}".\n`);
                    failed = true;
                } else {
                    process.stdout.write(`${c}\n  not installed\n`);
                }
            } else if (!result) {
                failed = true;
            }
            if (c === "codex" && result !== undefined && !await doctorCodexTrust()) failed = true;
        }
        if (endpoints.size === 0) endpoints.add(defaultEndpoint);
        if (!await doctorHosts(endpoints)) failed = true;
        return failed ? 1 : 0;
    } catch (error) {
        process.stderr.write(`[n2n-nexus] doctor failed: ${(error as Error).message}\n`);
        return 1;
    }
}

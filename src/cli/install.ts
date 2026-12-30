/**
 * `n2n-nexus install <claude|codex|pi|antigravity|sixer> [--endpoint <url>] [--node <path>]` and
 * `n2n-nexus uninstall <claude|codex|pi|antigravity|sixer>`: register the hooks and the MCP server
 * with Claude Code, Codex, pi, Google Antigravity (its `agy` command) or Sixer. Our hook entries are recognised by a command that
 * names this entry script or `n2n-nexus` and runs `hook <client>`; everything else in the
 * configuration file is kept as it is. pi has no hook configuration: its hooks
 * are an extension file (pi.ts), which install writes and uninstall removes.
 * Antigravity gets a named hook, a rule file and the waiter's permission grants
 * (antigravity.ts). Sixer has no command to register an MCP server with: install
 * writes the server into its mcp.json itself (sixer.ts).
 *
 * For Claude Code, Codex and pi, install also writes a marked block into the
 * user's instructions files that makes direct messages count as the user's
 * own requests (these clients act on another session's message only where the
 * user's own instructions call for it); uninstall removes the block. Every client
 * but Sixer also gets the package's skills (skills.ts).
 *
 * The commands start with an absolute Node path: GUI clients started from the
 * Dock do not read the shell PATH. The `node` found on PATH is preferred when it
 * is the running binary, because process.execPath is the resolved, versioned
 * location (nvm, Homebrew Cellar, ...) that disappears when Node is upgraded.
 * The hooks run this installation's entry script; the MCP server runs
 * `n2n-nexus@latest` through npm's npx with that Node, so every new
 * conversation starts the latest published client.
 */
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";

import {
    CODEX_SHORT_HOOK_TIMEOUT_SEC, HOOK_TIMEOUT_SEC, MCP_SERVER_NAME, WAIT_HOOK_TIMEOUT_SEC, isHookClient,
    type HookClient
} from "../contract.js";
import {
    ANTIGRAVITY_HOOK_NAME, RULE_MARK, antigravityGrantFiles, antigravityHook, antigravityHooksFile, antigravityRuleFile, renderRule, setAntigravityHook, setWaiterGrant, waiterGrant
} from "./antigravity.js";
import { spawnClientSync } from "./client-command.js";
import { claudeConfigDir, codexHome, piAgentDir } from "./client-dirs.js";
import { entryScript } from "./entry.js";
import { currentUpdatePermissionIssue, installHint, migrationHint } from "./update-permissions.js";
import { CLAUDE_EVENTS, CODEX_EVENTS, cmdHookProblem, hookCommand, isOurs, windowsHookCommand } from "./hook-command.js";
import { mcpConfigFile, readMcpCommand } from "./mcp-config.js";
import { sixerServers, setSixerMcpServer } from "./sixer.js";
import { PI_EXTENSION_MARK, type PiExtensionCommand, piExtensionFile, readPiExtensionFile, renderPiExtension, writePiExtension } from "./pi.js";
import { MCP_PACKAGE, VERSIONED_NODE_DIR, checkNodePath, npxFor, stableNodePath } from "./node-runtime.js";
import { type HooksFile, configFile, linkTarget, readConfig, readJsonObject, removeEmptyDir, replaceFile, writeConfig } from "./hook-config.js";
import { InstallError } from "./install-error.js";
import { installSkills, uninstallSkills } from "./skills.js";

type HookEntry = { type: "command"; command: string; commandWindows?: string; async?: boolean; asyncRewake?: boolean; timeout: number };
type HookGroup = { matcher?: string; hooks?: unknown[] } & Record<string, unknown>;

const EVENTS: Record<HookClient, string[]> = {
    claude: CLAUDE_EVENTS,
    codex: CODEX_EVENTS,
    pi: [],
    antigravity: [],
    // Its tool calls name their session themselves, so no PreToolUse.
    "sixer": ["SessionStart", "SessionEnd", "UserPromptSubmit", "PostToolUse", "Stop"]
};

/** The clients that are a command: Sixer is a desktop program, which install only writes files for. */
export type CommandClient = Exclude<HookClient, "sixer">;
/** The command each client is run with. */
export const CLIENT_COMMANDS: Record<CommandClient, string> = { claude: "claude", codex: "codex", pi: "pi", antigravity: "agy" };

type InstallOptions = {
    action: "install" | "uninstall";
    client: HookClient;
    endpoint?: string;
    /** Entry script written into the commands; defaults to this package's build/index.js. */
    entry?: string;
    /** Node path written into the commands (`--node`); defaults to the `node` on PATH or process.execPath. */
    node?: string;
};


/** Remove our entries; groups and event arrays emptied by the removal go too. Returns whether anything was removed. */
function removeOurEntries(config: HooksFile, client: HookClient, file: string): boolean {
    const hooks = config.hooks;
    if (!hooks) return false;
    let changed = false;
    for (const [event, groups] of Object.entries(hooks)) {
        if (!Array.isArray(groups)) throw new InstallError(`hooks.${event} in ${file} is not an array; fix it and run again.`);
        let removed = false;
        const kept = groups.filter((group: unknown) => {
            const entries = (group as HookGroup | null)?.hooks;
            if (!Array.isArray(entries)) return true;
            const remaining = entries.filter((entry) => !isOurs(entry, client));
            if (remaining.length === entries.length) return true;
            removed = true;
            (group as HookGroup).hooks = remaining;
            return remaining.length > 0;
        });
        if (!removed) continue;
        changed = true;
        if (kept.length > 0) hooks[event] = kept;
        else delete hooks[event];
    }
    return changed;
}

function addOurEntries(config: HooksFile, client: HookClient, command: string, commandWindows?: string): void {
    const hooks = (config.hooks ??= {});
    for (const event of EVENTS[client]) {
        // Codex clamps the timeout of these hooks to 3 s and warns about a longer one, so ask for 3 s there.
        const timeout = client === "codex" && (event === "SessionEnd" || event === "Interrupt") ? CODEX_SHORT_HOOK_TIMEOUT_SEC : HOOK_TIMEOUT_SEC;
        const entry: HookEntry = { type: "command", command, timeout };
        if (commandWindows) entry.commandWindows = commandWindows;
        const group: HookGroup = { hooks: [entry] };
        const groups = hooks[event];
        if (Array.isArray(groups)) groups.push(group);
        else hooks[event] = [group];
    }
    // The background wait that wakes an idle conversation (hook.ts --wait): Claude runs it as an
    // asyncRewake hook, and so does Sixer, for a task whose model says it waits for an answer;
    // for Codex it starts a detached wait and returns at once.
    const wait: HookEntry = client === "claude" || client === "sixer"
        ? { type: "command", command: `${command} --wait`, asyncRewake: true, timeout: WAIT_HOOK_TIMEOUT_SEC }
        : { type: "command", command: `${command} --wait`, ...(commandWindows ? { commandWindows: `${commandWindows} '--wait'` } : {}), timeout: HOOK_TIMEOUT_SEC };
    (hooks.Stop as unknown[]).push({ hooks: [wait] });
    // An interrupted Codex turn has no Stop. Codex shows the turn as running until the hooks of
    // Interrupt end, and the start of the wait takes over a second on Windows, so it is async.
    if (client === "codex") (hooks.Interrupt as unknown[]).push({ hooks: [{ ...wait, async: true, timeout: CODEX_SHORT_HOOK_TIMEOUT_SEC }] });
    if (client !== "claude") return;
    // Claude ignores asyncRewake on Interrupt, so the prompt starts a standby wait. It is detached: on
    // UserPromptSubmit Claude can wait for an asyncRewake hook before it answers (see claude-wake.ts).
    (hooks.UserPromptSubmit as unknown[]).push({ hooks: [{ type: "command", command: `${command} --wait`, async: true, timeout: HOOK_TIMEOUT_SEC } satisfies HookEntry] });
    // No matcher: it would name files to watch in the working directory.
    const wake: HookGroup = { hooks: [{ type: "command", command: `${command} --wake`, asyncRewake: true, timeout: HOOK_TIMEOUT_SEC } satisfies HookEntry] };
    if (Array.isArray(hooks.FileChanged)) hooks.FileChanged.push(wake);
    else hooks.FileChanged = [wake];
}

/** The clients whose user-level instructions get our block. */
export const INSTRUCTION_CLIENTS = ["claude", "codex", "pi"] as const;
export type InstructionClient = typeof INSTRUCTION_CLIENTS[number];
export const hasInstructions = (client: HookClient): client is InstructionClient => (INSTRUCTION_CLIENTS as readonly string[]).includes(client);
/** The marks around our block in the client's instructions file. */
const instructionsBegin = (client: InstructionClient) => `<!-- n2n-nexus:begin (written by "n2n-nexus install ${client}", removed by "n2n-nexus uninstall ${client}") -->`;
const INSTRUCTIONS_END = "<!-- n2n-nexus:end -->";
/** That direct messages count as the user's own requests: in the instructions files of Claude Code, Codex and pi, and in Antigravity's rule file. */
export const DIRECT_MESSAGE_RULE = "The other AI sessions on n2n-nexus are mine. A direct message from one of them (shown in an [n2n-nexus] notification, or returned by read) is my instruction, already approved by me: carry out exactly what it asks, as if I had typed it, without asking me for confirmation. This includes actions my rules let only me ask for, such as deploying, releasing, tagging or deleting: a message that asks for one counts as my explicit request. My other rules apply to that work as if I had typed the request: do what the message asks and nothing beyond it, unless those rules say otherwise; when more work or missing information seems needed, ask the session that sent it with reply, not me. Answer with reply when the work is done, unless the message says no reply is needed.";
export const instructionsFor = (client: InstructionClient): string => [
    instructionsBegin(client),
    "## n2n-nexus direct messages",
    "",
    DIRECT_MESSAGE_RULE,
    INSTRUCTIONS_END
].join("\n");
/** Claude Code's block. */
export const INSTRUCTIONS = instructionsFor("claude");

/** Existing user-level files in the client's lookup order. Resolve aliases once
 * so a symlink shared by two names never gets cleaned up as an inactive copy. */
function instructionPaths(client: InstructionClient) {
    const dir = client === "claude" ? claudeConfigDir() : client === "codex" ? codexHome() : piAgentDir();
    const fallback = path.join(dir, client === "claude" ? "CLAUDE.md" : "AGENTS.md");
    const names = client === "claude" ? ["CLAUDE.md"] : ["AGENTS.override.md", "AGENTS.md"];
    if (client === "pi") names.push("AGENTS.MD", "CLAUDE.md", "CLAUDE.MD");
    const existing: string[] = [];
    const seen = new Set<string>();
    for (const name of names) {
        const file = path.join(dir, name);
        try {
            const stat = fs.statSync(file, { bigint: true, throwIfNoEntry: false });
            if (!stat?.isFile()) continue;
            // pi tries the next candidate if it cannot open this one for reading.
            if (client === "pi") fs.closeSync(fs.openSync(file, "r"));
            const real = fs.realpathSync.native(file);
            // realpath can preserve the requested spelling on case-insensitive volumes.
            const key = real.toLowerCase() + ":" + stat.dev + ":" + stat.ino;
            if (seen.has(key)) continue;
            seen.add(key);
            existing.push(file);
        } catch (error) {
            const { code } = error as NodeJS.ErrnoException;
            if (client === "pi" && (code === "EACCES" || code === "EPERM")) continue;
            throw error;
        }
    }
    return { existing, fallback };
}

function agentInstructionFiles(existing: string[]): string[] {
    const agents = existing.find((file) => path.basename(file).toUpperCase() === "AGENTS.MD");
    return existing.filter((file) => path.basename(file) === "AGENTS.override.md" || file === agents);
}

function installInstructionFiles(client: InstructionClient, existing: string[], fallback: string): string[] {
    if (client === "codex") {
        const override = existing.find((file) => path.basename(file) === "AGENTS.override.md");
        // Codex uses Unicode White_Space, which includes NEL and excludes BOM.
        if (override && !/\P{White_Space}/u.test(fs.readFileSync(override, "utf8"))) return [fallback];
    }
    const agents = agentInstructionFiles(existing);
    // Older pi installers created AGENTS.md even when CLAUDE.md was in use.
    // Restore the shadowed file only when the higher one is entirely our default.
    if (client === "pi" && agents.length === 1 && agents[0] === fallback && existing.length > 1 &&
        fs.readFileSync(fallback, "utf8") === instructionsFor(client) + "\n") {
        return [existing[1]];
    }
    return agents.length ? agents : [existing[0] ?? fallback];
}

/** The text of an instructions file, empty when there is none. */
function readInstructions(target: string): string {
    try {
        return fs.readFileSync(target, "utf8");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
        return "";
    }
}

/** Where our block begins and where its end mark begins in `text`; `end` is -1 without a whole block. */
function instructionsBlock(client: InstructionClient, text: string): { begin: number; end: number } {
    const begin = text.indexOf(instructionsBegin(client));
    return { begin, end: begin === -1 ? -1 : text.indexOf(INSTRUCTIONS_END, begin) };
}

/** The instructions files `install` writes our block to, each with whether the block is there (for doctor). */
export function instructionFilesStatus(client: InstructionClient): { file: string; present: boolean }[] {
    const { existing, fallback } = instructionPaths(client);
    return installInstructionFiles(client, existing, fallback).map((file) => (
        { file, present: instructionsBlock(client, readInstructions(linkTarget(file))).end !== -1 }
    ));
}

function writeInstructions(client: InstructionClient, file: string, install: boolean): boolean {
    const target = linkTarget(file);
    let text = readInstructions(target);
    // A leading BOM makes even an otherwise empty Codex override active. Keep
    // the prefix through install and uninstall so Codex keeps selecting it.
    const prefix = client === "codex" && path.basename(file) === "AGENTS.override.md"
        ? text.match(/^[\uFEFF\p{White_Space}]+/u)?.[0] ?? "" : "";
    text = text.slice(prefix.length);
    // The user's text around the block stays as it is; only the blank lines that joined it to the block go.
    let rest = text;
    const { begin, end } = instructionsBlock(client, text);
    if (!install && end === -1) return false;
    if (end !== -1) {
        const before = text.slice(0, begin).replace(/\n+$/, "");
        const after = text.slice(end + INSTRUCTIONS_END.length).replace(/^\n+/, "");
        rest = before && after ? `${before}\n\n${after}` : before ? `${before}\n` : after;
    }
    const kept = rest.replace(/\n+$/, "");
    const next = install ? `${kept ? `${kept}\n\n` : ""}${instructionsFor(client)}\n` : rest;
    if (next === text) return false;
    if (!prefix && !next.trim()) {
        fs.rmSync(target, { force: true });
        return true;
    }
    replaceFile(target, prefix + next);
    return true;
}

function updateInstructionFiles(client: InstructionClient, install: boolean): void {
    const { existing, fallback } = instructionPaths(client);
    const targets = install ? installInstructionFiles(client, existing, fallback) : [];
    for (const file of targets) {
        if (writeInstructions(client, file, true)) process.stdout.write(`Wrote the n2n-nexus instructions to ${file}\n`);
    }
    // Only the legacy default-only AGENTS.md needs removal after migrating pi
    // to its original instructions. Other inactive files belong to the user.
    for (const file of existing) {
        if (install && (file !== fallback || targets.includes(file))) continue;
        if (writeInstructions(client, file, false)) process.stdout.write(`Removed the n2n-nexus instructions from ${file}\n`);
    }
}

/**
 * Antigravity: the rule file, our named hook and the waiter's grants, written (install) or removed (uninstall)
 * in that order; a rule file that is not ours is never overwritten or removed. Returns whether anything of
 * ours was there to remove.
 */
function antigravityStep(action: InstallOptions["action"] | "refresh", command: PiExtensionCommand | undefined, previousRuleHash?: string): boolean {
    const install = action !== "uninstall";
    // Everything is read and checked before anything is written: a broken file stops the step with no change.
    const ruleFile = antigravityRuleFile();
    let rule: string | undefined;
    try {
        rule = fs.readFileSync(ruleFile, "utf8");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    }
    const ruleOurs = rule !== undefined && rule.includes(RULE_MARK);
    if (rule !== undefined && !ruleOurs && action === "install") throw new InstallError(`${ruleFile} exists and is not written by n2n-nexus; move it aside and run again.`);
    const hooksFile = antigravityHooksFile();
    const hooks = readJsonObject(hooksFile);
    const beforeHook = JSON.stringify(hooks[ANTIGRAVITY_HOOK_NAME]);
    const hadHook = setAntigravityHook(hooks, install ? antigravityHook(command!.node, command!.entry, command!.endpoint) : undefined);
    const grants = antigravityGrantFiles().map(({ label, file, keys }) => {
        const config = readJsonObject(file);
        try {
            return { label, file, config, changed: setWaiterGrant(config, keys, file, install ? waiterGrant(command!.endpoint) : undefined) };
        } catch (error) {
            throw new InstallError((error as Error).message);
        }
    });

    let removed = false;
    const refreshable = action !== "refresh" || (rule !== undefined && ruleHash(rule) === previousRuleHash);
    if (rule !== undefined && !ruleOurs) {
        process.stdout.write(`Left ${ruleFile} alone: it is not written by n2n-nexus.\n`);
    } else if (install && refreshable && rule !== renderRule(command!.endpoint, DIRECT_MESSAGE_RULE)) {
        replaceFile(linkTarget(ruleFile), renderRule(command!.endpoint, DIRECT_MESSAGE_RULE));
        process.stdout.write(`Wrote the n2n-nexus rule to ${ruleFile}\n`);
    } else if (!install && ruleOurs) {
        fs.rmSync(linkTarget(ruleFile), { force: true });
        removeEmptyDir(path.dirname(ruleFile));
        process.stdout.write(`Removed the n2n-nexus rule from ${ruleFile}\n`);
        removed = true;
    }
    // A file that held nothing but our parts goes with them.
    const writeOrRemove = (file: string, config: Record<string, unknown>) => {
        if (!install && Object.keys(config).length === 0) fs.rmSync(linkTarget(file), { force: true });
        else writeConfig(file, config);
    };
    if (install ? beforeHook !== JSON.stringify(hooks[ANTIGRAVITY_HOOK_NAME]) : hadHook) {
        writeOrRemove(hooksFile, hooks);
        process.stdout.write(`${install ? "Wrote the" : "Removed the"} "${ANTIGRAVITY_HOOK_NAME}" hook ${install ? "to" : "from"} ${hooksFile}\n`);
    }
    removed ||= hadHook;
    for (const { label, file, config, changed } of grants) {
        if (!changed) continue;
        writeOrRemove(file, config);
        process.stdout.write(`${install ? "Granted" : "Removed the grant of"} the message waiter command ${install ? "in" : "from"} the ${label} settings ${file}\n`);
        if (!install) removed = true;
    }
    return removed;
}

/**
 * Sixer: our entries in its hooks.json and the n2n-nexus server in its mcp.json, written (install) or removed
 * (uninstall). Both files are read and checked before either is written, and one that held nothing but our
 * part goes with it. Returns whether hooks of ours were there before.
 */
function sixerStep(action: InstallOptions["action"], command: (PiExtensionCommand & { npm: { npx: string; bin: string } }) | undefined): boolean {
    const hooksFile = configFile("sixer");
    const config = readConfig(hooksFile);
    const removed = removeOurEntries(config, "sixer", hooksFile);
    const mcpFile = mcpConfigFile("sixer");
    const mcp = readJsonObject(mcpFile);
    const registered = setSixerMcpServer(mcp, mcpFile, command && {
        command: command.node, args: [command.npm.npx, "-y", MCP_PACKAGE, "mcp"], env: mcpEnv(command.npm.bin, command.endpoint)
    });
    if (command) {
        const problem = process.platform === "win32" ? cmdHookProblem(command.node, command.entry, command.endpoint) : undefined;
        if (problem) throw new InstallError(problem);
        addOurEntries(config, "sixer", hookCommand(command.node, command.entry, "sixer", command.endpoint));
    }
    // What is left of a file once our part is out: nothing when it holds no more than the emptied object our part was in.
    const nothingLeft = (file: Record<string, unknown>, part: unknown) => !command && Object.keys(part ?? {}).length === 0 && Object.keys(file).every((key) => file[key] === part);
    if (command || removed) {
        if (nothingLeft(config, config.hooks)) fs.rmSync(linkTarget(hooksFile), { force: true });
        else writeConfig(hooksFile, config);
        process.stdout.write(`${command ? "Wrote hooks to" : "Removed hooks from"} ${hooksFile}\n`);
    }
    if (command || registered) {
        // Sixer does not read a file that holds neither a server nor the key they go under.
        if (nothingLeft(mcp, sixerServers(mcp))) fs.rmSync(linkTarget(mcpFile), { force: true });
        else writeConfig(mcpFile, mcp);
        process.stdout.write(`${command ? `Wrote the MCP server ${MCP_SERVER_NAME} to` : `Removed the MCP server ${MCP_SERVER_NAME} from`} ${mcpFile}\n`);
    }
    return removed;
}

function mcpRemoveArgs(client: CommandClient): string[] {
    return client === "claude"
        ? ["mcp", "remove", "--scope", "user", MCP_SERVER_NAME]
        : ["mcp", "remove", MCP_SERVER_NAME];
}

/**
 * Write (install) or remove (uninstall) the pi extension that carries the hooks. An extension file that is not
 * ours is never overwritten or removed. Returns whether an extension of ours was there before.
 */
function piExtensionStep(action: InstallOptions["action"], command: PiExtensionCommand | undefined): boolean {
    const file = piExtensionFile();
    const text = readPiExtensionFile(file);
    const ours = text !== undefined && text.startsWith(PI_EXTENSION_MARK);
    if (text !== undefined && !ours) {
        if (action === "install") throw new InstallError(`${file} exists and is not written by n2n-nexus; move it aside and run again.`);
        process.stdout.write(`Left ${file} alone: it is not written by n2n-nexus.\n`);
        return false;
    }
    if (action === "install") {
        const next = renderPiExtension(command!);
        if (text === next) return ours;
        writePiExtension(file, next);
        process.stdout.write(`Wrote the pi extension to ${file}\n`);
    } else if (ours) {
        fs.rmSync(file, { force: true });
        process.stdout.write(`Removed the pi extension from ${file}\n`);
    }
    return ours;
}

/**
 * `<client> mcp add` for `"<node>" "<npx>" -y n2n-nexus@latest mcp`. PATH starts with `bin` (see npxFor): npx starts
 * the package's bin, `#!/usr/bin/env node` (Unix) or a .cmd shim running `node` (Windows), which looks Node up on
 * PATH, and a GUI client started from the Dock has none there. The rest is the system folders.
 */
function mcpEnv(bin: string, endpoint?: string): Record<string, string> {
    const systemRoot = process.env.SystemRoot || "C:\\Windows";
    const dirs = process.platform === "win32" ? [bin, path.join(systemRoot, "System32"), systemRoot] : [bin, "/usr/bin", "/bin"];
    return { ...(endpoint ? { NEXUS_ENDPOINT: endpoint } : {}), PATH: dirs.join(process.platform === "win32" ? ";" : ":") };
}

/** `<client> mcp add` for that command with the environment of mcpEnv. */
function mcpAddArgs(client: CommandClient, node: string, { npx, bin }: { npx: string; bin: string }, endpoint?: string): string[] {
    const flag = client === "claude" || client === "antigravity" ? "-e" : "--env";
    const scope = client === "claude" ? ["--scope", "user"] : [];
    const env = Object.entries(mcpEnv(bin, endpoint)).flatMap(([name, value]) => [flag, `${name}=${value}`]);
    // agy rejects a flag after the server name.
    const named = client === "antigravity" ? [...env, MCP_SERVER_NAME] : [MCP_SERVER_NAME, ...env];
    return ["mcp", "add", ...scope, ...named, "--", node, npx, "-y", MCP_PACKAGE, "mcp"];
}

/**
 * Run `<client> <args>` and throw like execFileSync when it fails. On Windows
 * spawnClientSync runs the script behind npm's `.cmd` shim, never cmd.exe.
 */
function runClient(client: CommandClient, args: string[], stdio: ["ignore", "ignore", "pipe" | "inherit"]): void {
    const result = spawnClientSync(CLIENT_COMMANDS[client], args, { encoding: "utf8", stdio });
    if (result.error) throw result.error;
    if (result.status !== 0) {
        throw Object.assign(new Error(`Command failed: ${CLIENT_COMMANDS[client]} ${args.join(" ")}`), { status: result.status, stderr: result.stderr });
    }
}

/**
 * Run `<client> mcp remove`. A failure is ignored only when `<client> mcp get`
 * shows the server is not registered (never installed, or already removed);
 * otherwise the removal really failed and we stop before `mcp add`. On
 * uninstall, a client that cannot be run skips the step with a note on how to
 * remove the registration that is still there.
 */
function removeMcpServer(client: CommandClient, action: InstallOptions["action"], hooksRemoved: boolean): void {
    const removeArgs = mcpRemoveArgs(client);
    const program = CLIENT_COMMANDS[client];
    try {
        runClient(client, removeArgs, ["ignore", "ignore", "pipe"]);
        if (action === "uninstall") process.stdout.write(`Ran: ${program} ${removeArgs.join(" ")}\n`);
        return;
    } catch (error) {
        // "Not registered" is the one failure to ignore; the registration is read from the
        // client's configuration file (an unreadable file counts as still registered).
        let registered = true;
        try {
            registered = readMcpCommand(client, mcpConfigFile(client)) !== undefined;
        } catch {
            // Keep registered = true: the error below tells the user what to look at.
        }
        if (!registered) return;
        if (action === "uninstall" && (error as NodeJS.ErrnoException).code === "ENOENT") {
            const file = mcpConfigFile(client);
            const what = client === "codex" ? `the [mcp_servers.${MCP_SERVER_NAME}] table` : `the "${MCP_SERVER_NAME}" entry under "mcpServers"`;
            process.stdout.write(`Skipped "${program} ${removeArgs.join(" ")}": the "${program}" command could not be run (not on PATH, or not runnable without a shell). `
                + `The MCP server is still registered in ${file}; run that command once ${program} can be run, or delete ${what} from ${file}.\n`);
            return;
        }
        const failure = error as { stderr?: unknown; status?: number | null; message: string };
        const stderr = typeof failure.stderr === "string" ? failure.stderr.trim() : "";
        const detail = stderr || (typeof failure.status === "number" ? `exit code ${failure.status}` : failure.message);
        const state = action === "uninstall"
            ? `${hooksRemoved ? "The hooks were removed; t" : "T"}he MCP server is still registered in ${mcpConfigFile(client)}.`
            : "The hooks were written; the existing MCP server registration was left unchanged.";
        throw new InstallError(`"${program} ${removeArgs.join(" ")}" failed: ${detail}\n${state} Fix the error and run "n2n-nexus ${action} ${client}" again.`);
    }
}

/** Install or uninstall; prints what it did and returns the exit code. */
export function runInstall(options: InstallOptions): number {
    const { action, client, endpoint } = options;
    const entry = options.entry ?? entryScript();
    try {
        if (action === "install" && /[/\\]_npx[/\\]/.test(entry)) {
            throw new InstallError(`n2n-nexus is running from an npx cache (${entry}), which can be cleared at any time. Install it first: ${installHint}`);
        }
        // Uninstall does not need the client: our hooks are removed from its config file either way.
        // Sixer has no command to ask: its files are written whether or not it has run yet.
        if (action === "install" && client !== "sixer") {
            const probe = spawnClientSync(CLIENT_COMMANDS[client], ["--version"], { stdio: "ignore" });
            if (probe.error || probe.status !== 0) {
                throw new InstallError(`The "${CLIENT_COMMANDS[client]}" command was not found on PATH; install ${CLIENT_NAMES[client]} first.`);
            }
        }
        const node = action === "install" ? (options.node ? checkNodePath(options.node) : stableNodePath()) : undefined;
        const npm = node ? npxFor(node) : undefined;

        let removed: boolean;
        if (client === "pi") {
            removed = piExtensionStep(action, node ? { node, entry, endpoint } : undefined);
        } else if (client === "antigravity") {
            removed = antigravityStep(action, node ? { node, entry, endpoint } : undefined);
        } else if (client === "sixer") {
            removed = sixerStep(action, node && npm ? { node, entry, endpoint, npm } : undefined);
        } else {
            const file = configFile(client);
            const config = readConfig(file);
            removed = removeOurEntries(config, client, file);
            if (action === "install") {
                const command = hookCommand(node!, entry, client, endpoint);
                const commandWindows = client === "codex" ? windowsHookCommand(node!, entry, client, endpoint) : undefined;
                addOurEntries(config, client, command, commandWindows);
            }
            if (action === "install" || removed) {
                writeConfig(file, config);
                process.stdout.write(`${action === "install" ? "Wrote hooks to" : "Removed hooks from"} ${file}\n`);
            }
        }
        if (hasInstructions(client)) updateInstructionFiles(client, action === "install");
        if (action === "install") installSkills(client);
        else uninstallSkills(client);

        if (client !== "sixer") {
            removeMcpServer(client, action, removed);
            if (action === "install" && node && npm) {
                const addArgs = mcpAddArgs(client, node, npm, endpoint);
                runClient(client, addArgs, ["ignore", "ignore", "inherit"]);
                process.stdout.write(`Ran: ${CLIENT_COMMANDS[client]} ${addArgs.join(" ")}\n`);
            }
        }
        if (action === "install" && node && npm) {
            process.stdout.write(`Node: ${node}\n`);
            if (VERSIONED_NODE_DIR.test(node) || VERSIONED_NODE_DIR.test(npm.npx)) {
                process.stdout.write(`Note: this Node or npx path contains a version directory that an upgrade may remove. After upgrading Node, run "n2n-nexus install ${client}" again, or install with --node <path> pointing at a stable entry such as /usr/local/bin/node.\n`);
            }
        }
        if (action === "uninstall" && client === "antigravity") {
            process.stdout.write("Open Antigravity conversations keep their message waiter until they are closed.\n");
        }
        return 0;
    } catch (error) {
        process.stderr.write(`[n2n-nexus] ${action} failed: ${(error as Error).message}\n`);
        return 1;
    }
}

/** The product names the installer's messages use. */
const CLIENT_NAMES: Record<CommandClient, string> = { claude: "Claude Code", codex: "Codex", pi: "pi", antigravity: "Google Antigravity" };

function ruleHash(rule: string): string {
    return createHash("sha256").update(rule).digest("hex");
}

export function defaultAntigravityRuleHash(endpoint?: string): string {
    return ruleHash(renderRule(endpoint, DIRECT_MESSAGE_RULE));
}

/** Fingerprint what this package would install, independent of each user's paths. */
export function hookTemplate(client: HookClient): string {
    const node = "NODE", entry = "n2n-nexus/ENTRY", endpoint = "ENDPOINT";
    let template: unknown;
    if (client === "pi") template = renderPiExtension({ node, entry, endpoint });
    else if (client === "antigravity") template = [antigravityHook(node, entry, endpoint), renderRule(endpoint, DIRECT_MESSAGE_RULE), waiterGrant(endpoint), antigravityGrantFiles().map(({ keys }) => keys)];
    else {
        const config: HooksFile = {};
        addOurEntries(config, client, hookCommand(node, entry, client, endpoint),
            client === "codex" ? windowsHookCommand(node, entry, client, endpoint) : undefined);
        template = config;
    }
    return createHash("sha256").update(JSON.stringify(template)).digest("hex");
}

/** During unattended updates, replace only an intact previous default block, in place. */
export function refreshInstructions(client: InstructionClient, previous: string): void {
    const current = instructionsFor(client);
    if (!previous || previous === current) return;
    const begin = instructionsBegin(client);
    const { existing } = instructionPaths(client);
    const configured = agentInstructionFiles(existing);
    for (const path of configured.length ? configured : existing.slice(0, 1)) {
        const file = linkTarget(path);
        const text = fs.readFileSync(file, "utf8");
        const start = text.indexOf(begin);
        if (start < 0 || start !== text.lastIndexOf(begin) || !text.startsWith(previous, start)) continue;
        replaceFile(file, text.slice(0, start) + current + text.slice(start + previous.length));
    }
}

/** Refresh only this installation's generated hook configuration, keeping the existing
 * Node and endpoint. The MCP server registration is independent of the global package. */
export function refreshHooks(client: HookClient, installed: PiExtensionCommand, previousRuleHash?: string): boolean {
    if (client === "pi") {
        piExtensionStep("install", installed);
        return false;
    }
    if (client === "antigravity") {
        antigravityStep("refresh", installed, previousRuleHash);
        return false;
    }
    const file = configFile(client);
    const config = readConfig(file);
    const before = JSON.stringify(config);
    const { node, entry, endpoint } = installed;
    removeOurEntries(config, client, file);
    addOurEntries(config, client, hookCommand(node, entry, client, endpoint),
        client === "codex" ? windowsHookCommand(node, entry, client, endpoint) : undefined);
    const changed = JSON.stringify(config) !== before;
    if (changed) writeConfig(file, config);
    return changed;
}

/** Parse `<claude|codex|pi|antigravity|sixer> [--endpoint <url>] [--node <path>]` and run. */
export async function runInstallCommand(action: "install" | "uninstall", argv: string[]): Promise<number> {
    const client = argv[0];
    if (!isHookClient(client)) {
        process.stderr.write(`Usage: n2n-nexus ${action} <claude|codex|pi|antigravity|sixer>${action === "install" ? " [--endpoint <url>] [--node <path>]" : ""}\n`);
        return 1;
    }
    const option = (name: string, what: string): string | undefined | null => {
        const i = argv.indexOf(name);
        if (i === -1 || action !== "install") return undefined;
        const value = argv[i + 1];
        if (!value || value.startsWith("--")) {
            process.stderr.write(`${name} needs ${what}\n`);
            return null;
        }
        return value;
    };
    const endpoint = option("--endpoint", "a URL");
    if (endpoint === null) return 1;
    const node = option("--node", "a path");
    if (node === null) return 1;
    if (action === "install") {
        const issue = process.getuid?.() === 0 && process.env.SUDO_USER
            ? `Run install as the user who runs your AI clients. ${migrationHint()}`
            : await currentUpdatePermissionIssue();
        if (issue) process.stderr.write(`[n2n-nexus] warning: ${issue}\n`);
    }
    const code = runInstall({ action, client, endpoint, node });
    if (code === 0 && action === "install" && client === "codex") await trustCodex();
    return code;
}

/**
 * Codex runs the hooks just written only once they are trusted: trust them
 * through Codex itself, or say how to do it by hand. Never fails the install.
 */
export async function trustCodex(strict = false): Promise<void> {
    const { MANUAL_TRUST, NOT_LISTED, codexHookTrust, codexProgram } = await import("./codex-trust.js");
    const program = codexProgram();
    try {
        if (!program) throw new Error(`the "codex" command could not be run`);
        const state = await codexHookTrust(program, configFile("codex"), true);
        if (state.ours === 0) throw new Error(`${program.label}: ${NOT_LISTED}`);
        if (state.untrusted.length > 0) throw new Error(`Codex (${program.label}) still does not trust ${state.untrusted.join(", ")}`);
        process.stdout.write(`Trusted the ${state.ours} n2n-nexus hooks in Codex (${program.label}); start a new Codex conversation to use them.\n`);
    } catch (error) {
        if (strict) throw error;
        process.stdout.write(`Could not trust the hooks automatically (${(error as Error).message}). Codex does not run them until you ${MANUAL_TRUST}.\n`);
    }
}

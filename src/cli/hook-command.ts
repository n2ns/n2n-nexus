/**
 * Our hook command as install writes it into the client configuration, and how
 * install, doctor and the Codex trust check recognise and read it again:
 * `"<node>" "<entry>" hook <client>[ --endpoint <url>]`, and for Codex on
 * Windows also a PowerShell form (`commandWindows`) of the same arguments.
 * Antigravity's commands name their event (`hook antigravity <Event>`); on
 * Windows, where Antigravity runs a hook through `cmd /c`, it is the PowerShell
 * form passed as `-EncodedCommand`, which cmd.exe does not parse. Sixer runs
 * a hook through `sh -c`, and on Windows through `cmd /D /S /C "<command>"`,
 * which takes the command as written (cmdHookProblem).
 */
import { entryScript } from "./entry.js";
import type { HookClient } from "../contract.js";

export const CLAUDE_EVENTS = ["SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PostToolBatch", "Stop", "Interrupt", "StopFailure", "CwdChanged"];
export const CODEX_EVENTS = ["SessionStart", "SessionEnd", "UserPromptSubmit", "PostToolUse", "Stop", "Interrupt"];

const SAFE_BARE_ENDPOINT = /^[A-Za-z0-9._:/@+-]+$/;
const escapeShDouble = (s: string) => s.replace(/\\(?=[\\"$`])|["$`]/g, "\\$&").replace(/\\$/, "\\\\");
const unescapeShDouble = (s: string) => s.replace(/\\([\\"$`])/g, "$1");
const formatShEndpoint = (endpoint: string) => SAFE_BARE_ENDPOINT.test(endpoint) ? endpoint : `'${endpoint.replace(/'/g, "'\\''")}'`;
const parseShEndpoint = (raw: string | undefined): string | undefined => {
    if (!raw) return undefined;
    if (raw.startsWith("'") && raw.endsWith("'")) return raw.slice(1, -1).replace(/'\\''/g, "'");
    return raw;
};

/** The hook command: `"<node>" "<entry>" hook <client>[ --endpoint <url>]`. */
export function hookCommand(node: string, entry: string, client: HookClient, endpoint?: string): string {
    return `"${escapeShDouble(node)}" "${escapeShDouble(entry)}" hook ${client}${endpoint ? ` --endpoint ${formatShEndpoint(endpoint)}` : ""}`;
}

/**
 * Why cmd.exe would not run our hook command as written, or undefined when it does. Sixer on Windows
 * hands the command to `cmd /D /S /C "<command>"`, which knows none of sh's escapes: it expands
 * `%NAME%` inside the quotes too, and only an endpoint written without quotes passes it unchanged.
 */
export function cmdHookProblem(node: string, entry: string, endpoint?: string): string | undefined {
    for (const [what, value] of [["Node path", node], ["path of n2n-nexus", entry]]) {
        if (/["%]/.test(value) || escapeShDouble(value) !== value) {
            return `The ${what} ${value} holds characters that cmd.exe, which runs the hooks of Sixer, does not pass on as they are ("%$\` or a doubled or trailing backslash); use one without them${what === "Node path" ? " (--node <path>)" : ""}.`;
        }
    }
    if (endpoint !== undefined && !SAFE_BARE_ENDPOINT.test(endpoint)) {
        return `The endpoint ${endpoint} holds characters that cmd.exe, which runs the hooks of Sixer, does not pass on as they are; use one of letters, digits and ._:/@+- only.`;
    }
    return undefined;
}

/** The PowerShell form Codex runs on Windows (`commandWindows`): `& '<node>' '<entry>' 'hook' '<client>' ...`. */
export function windowsHookCommand(node: string, entry: string, client: HookClient, endpoint?: string): string {
    return psArgs([node, entry, "hook", client, ...(endpoint ? ["--endpoint", endpoint] : [])]);
}

const psQuote = (arg: string) => `'${arg.replace(/['‘’‚‛]/g, "$&$&")}'`;
const psArgs = (args: string[]) => `& ${args.map(psQuote).join(" ")}`;
// Source checkouts can have any directory name. Keep recognising package paths
// from older installations even when their entry script has since moved.
const ourEntry = (entry: string) => entry === entryScript() || entry.includes("n2n-nexus");
const ENCODED = /^powershell -NoProfile -NonInteractive -EncodedCommand ([A-Za-z0-9+/=]+)$/;

/** Antigravity's hook command for `event`: the Unix form, or on Windows `powershell ... -EncodedCommand <UTF-16LE base64 of the PowerShell form>`. */
export function antigravityHookCommand(node: string, entry: string, event: string, endpoint?: string, platform: NodeJS.Platform = process.platform): string {
    const extra = endpoint ? ["--endpoint", endpoint] : [];
    if (platform !== "win32") return `"${escapeShDouble(node)}" "${escapeShDouble(entry)}" hook antigravity ${event}${endpoint ? ` --endpoint ${formatShEndpoint(endpoint)}` : ""}`;
    const script = psArgs([node, entry, "hook", "antigravity", event, ...extra]);
    return `powershell -NoProfile -NonInteractive -EncodedCommand ${Buffer.from(script, "utf16le").toString("base64")}`;
}

/** The arguments of an Antigravity hook command in either form, or undefined when it is not one of ours. */
export function parseAntigravityHookCommand(command: string): { node: string; entry: string; event: string; endpoint?: string } | undefined {
    const encoded = ENCODED.exec(command)?.[1];
    if (encoded) {
        const script = Buffer.from(encoded, "base64").toString("utf16le");
        if (!script.startsWith("& ")) return undefined;
        const args = [...script.slice(2).matchAll(/'((?:[^'‘’‚‛]|['‘’‚‛]{2})*)'/g)].map((m) => m[1].replace(/(['‘’‚‛])\1/g, "$1"));
        const [node, entry, hook, client, event, ...rest] = args;
        if (hook !== "hook" || client !== "antigravity" || !entry || !ourEntry(entry) || !event) return undefined;
        const endpoint = rest[0] === "--endpoint" ? rest[1] : undefined;
        return { node, entry, event, ...(endpoint ? { endpoint } : {}) };
    }
    const m = /^"((?:[^"\\]|\\.)*)" "((?:[^"\\]|\\.)*)" hook antigravity ([^\s]+)(?: --endpoint ('(?:[^']|'\\'')*'|\S+))?$/.exec(command);
    if (!m) return undefined;
    const node = unescapeShDouble(m[1]);
    const entry = unescapeShDouble(m[2]);
    if (!ourEntry(entry)) return undefined;
    const endpoint = parseShEndpoint(m[4]);
    return { node, entry, event: m[3], ...(endpoint ? { endpoint } : {}) };
}

/** Whether a hook entry from the client configuration is one of ours for `client`. */
export function isOurs(entry: unknown, client: HookClient): boolean {
    if (typeof entry !== "object" || entry === null) return false;
    const command = (entry as { command?: unknown }).command;
    return typeof command === "string" && command.includes(` hook ${client}`) &&
        (command.includes("n2n-nexus") || parseHookCommand(command)?.entry === entryScript());
}

/**
 * Whether a command Codex lists is one of our hooks. Codex on Windows lists
 * the PowerShell form install writes as `commandWindows` (`... 'hook' 'codex'`).
 */
export function isOurCodexHook(command: string): boolean {
    if (isOurs({ command }, "codex")) return true;
    return command.includes("'hook' 'codex'") &&
        (command.includes("n2n-nexus") || command.includes(`${psQuote(entryScript())} 'hook' 'codex'`));
}

/** The commands of our entries for `client` in a hooks configuration (`hooks.<event>[].hooks[]`); malformed parts are skipped. */
export function ourCommands(config: { hooks?: Record<string, unknown> }, client: HookClient): Set<string> {
    const commands = new Set<string>();
    for (const groups of Object.values(config.hooks ?? {})) {
        if (!Array.isArray(groups)) continue;
        for (const group of groups as Array<{ hooks?: unknown } | null>) {
            const entries = group?.hooks;
            if (!Array.isArray(entries)) continue;
            for (const entry of entries) {
                if (isOurs(entry, client)) commands.add((entry as { command: string }).command);
            }
        }
    }
    return commands;
}

/** The Node path and the entry script of one of our hook commands, `"<node>" "<entry>" hook <client> ...`. */
export function parseHookCommand(command: string): { node: string; entry: string } | undefined {
    const m = /^"((?:[^"\\]|\\.)*)" "((?:[^"\\]|\\.)*)" hook /.exec(command);
    return m ? { node: unescapeShDouble(m[1]), entry: unescapeShDouble(m[2]) } : undefined;
}

/** The `--endpoint` a hook command was installed with, if any. */
export const hookEndpoint = (command: string): string | undefined =>
    parseShEndpoint(/ --endpoint ('(?:[^']|'\\'')*'|\S+)/.exec(command)?.[1]);

/**
 * Mr Six, a voice companion whose built-in worker runs every task as a session of its own. It reads
 * `hooks.json` (the `hooks` of Claude Code's settings.json) and `mcp.json` beside its settings file
 * and has no command that registers an MCP server, so install writes the n2n-nexus server into
 * `mcp.json` itself and keeps everything else in the file. Both files can hold keys of the user:
 * nothing of their content is ever printed.
 */
import { MCP_SERVER_NAME } from "../contract.js";
import { InstallError } from "./install-error.js";

/** The keys under which `mcp.json` can hold its servers; a file with neither holds them at its top level. */
const WRAPPERS = ["mcpServers", "servers"];

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

/** The servers of a parsed `mcp.json` by name, found as Mr Six finds them; undefined when it holds none. */
export function mrSixServers(root: unknown): Record<string, unknown> | undefined {
    if (!isObject(root)) return undefined;
    const wrapper = WRAPPERS.find((key) => Object.hasOwn(root, key));
    const servers = wrapper === undefined ? root : root[wrapper];
    return isObject(servers) ? servers : undefined;
}

/** The n2n-nexus server as `mcp.json` holds it. */
export type McpServerEntry = { command: string; args: string[]; env: Record<string, string> };

/**
 * Put the n2n-nexus server into the parsed `mcp.json` `root`, or with no `entry` take it out; the other
 * servers and fields stay. Returns whether it was there before.
 */
export function setMrSixMcpServer(root: Record<string, unknown>, file: string, entry: McpServerEntry | undefined): boolean {
    const wrapper = WRAPPERS.find((key) => Object.hasOwn(root, key));
    const found = wrapper === undefined ? root : root[wrapper];
    if (!isObject(found)) throw new InstallError(`"${wrapper}" in ${file} is not an object; fix it and run again.`);
    let servers = found;
    // A file with nothing in it gets the usual layout: Mr Six does not read a bare {}.
    if (entry && wrapper === undefined && Object.keys(root).length === 0) servers = root[WRAPPERS[0]] = {};
    const had = Object.hasOwn(servers, MCP_SERVER_NAME);
    if (entry) servers[MCP_SERVER_NAME] = entry;
    else delete servers[MCP_SERVER_NAME];
    return had;
}

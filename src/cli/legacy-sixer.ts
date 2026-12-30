/**
 * `n2n-nexus uninstall <sixer|mr-six>`: releases up to 0.23 could install hooks and an MCP server into
 * Sixer (called Mr Six before). It connects to the host itself now, so only the removal of what they
 * wrote is left: the hook entries in `hooks.json` and the n2n-nexus server in `mcp.json`, which lie
 * beside its settings file. Both files can hold keys of the user: nothing of their content is printed.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { MCP_SERVER_NAME } from "../contract.js";
import { type HooksFile, linkTarget, readConfig, readJsonObject, writeConfig } from "./hook-config.js";
import { InstallError } from "./install-error.js";
import { removeOurEntries } from "./install.js";

const NAMES = ["sixer", "mr-six"];

export const isLegacySixer = (client: string | undefined): boolean => client !== undefined && NAMES.includes(client);

/** The folders its settings can be in, under its present name and its former one. */
function settingsDirs(): string[] {
    const named = [process.env.NEXUS_CONFIG, process.env.MR_SIX_CONFIG].filter((file) => file !== undefined && file !== "");
    if (named.length > 0) return named.map((file) => path.dirname(path.resolve(file!)));
    const xdg = process.env.XDG_CONFIG_HOME;
    const base = process.platform === "win32" ? process.env.APPDATA || path.join(os.homedir(), "AppData", "Roaming")
        : process.platform === "darwin" ? path.join(os.homedir(), "Library", "Application Support")
            : xdg && path.isAbsolute(xdg) ? xdg : path.join(os.homedir(), ".config");
    return [path.join(base, "nexus"), path.join(base, "mr-six")];
}

/** Write what is left of a file, or remove it when that is no more than the emptied object our part was in. */
function writeRest(file: string, rest: Record<string, unknown>, part: unknown): void {
    const empty = Object.keys(part ?? {}).length === 0 && Object.values(rest).every((value) => value === part);
    if (empty) fs.rmSync(linkTarget(file), { force: true });
    else writeConfig(file, rest);
}

function clean(dir: string): void {
    const hooksFile = path.join(dir, "hooks.json");
    const mcpFile = path.join(dir, "mcp.json");
    // Both files are read before either is written: a broken one stops the step with no change.
    const config: HooksFile = fs.existsSync(hooksFile) ? readConfig(hooksFile) : {};
    const mcp = readJsonObject(mcpFile);
    // Its servers are under one of these keys, or at the top level of the file.
    const wrapper = ["mcpServers", "servers"].find((key) => Object.hasOwn(mcp, key));
    const servers = (wrapper === undefined ? mcp : mcp[wrapper]) as Record<string, unknown> | null;
    if (typeof servers !== "object" || servers === null || Array.isArray(servers)) {
        throw new InstallError(`"${wrapper}" in ${mcpFile} is not an object; fix it and run again.`);
    }
    const removed = NAMES.filter((name) => removeOurEntries(config, name, hooksFile));
    if (removed.length > 0) {
        writeRest(hooksFile, config, config.hooks);
        process.stdout.write(`Removed hooks from ${hooksFile}\n`);
    }
    if (Object.hasOwn(servers, MCP_SERVER_NAME)) {
        delete servers[MCP_SERVER_NAME];
        writeRest(mcpFile, mcp, servers);
        process.stdout.write(`Removed the MCP server ${MCP_SERVER_NAME} from ${mcpFile}\n`);
    }
}

/** Remove what was installed; prints what it did and returns the exit code. */
export function uninstallLegacySixer(): number {
    try {
        settingsDirs().forEach(clean);
        return 0;
    } catch (error) {
        process.stderr.write(`[n2n-nexus] uninstall failed: ${(error as Error).message}\n`);
        return 1;
    }
}

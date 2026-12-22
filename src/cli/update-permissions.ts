import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { entryScript } from "./entry.js";
import { MCP_PACKAGE } from "./node-runtime.js";
import { looksInstalled, packagePrefix } from "./startup-update.js";

export const installHint = process.platform === "win32" ? `npm i -g ${MCP_PACKAGE}`
    : `npm install -g --prefix "$HOME/.local" ${MCP_PACKAGE} and put "$HOME/.local/bin" first on PATH`;

function cannotWrite(dir: string, mode = fs.constants.W_OK | fs.constants.X_OK): boolean {
    try {
        fs.accessSync(dir, mode);
        return false;
    } catch (error) {
        const code = (error as NodeJS.ErrnoException).code;
        // npm creates missing directories, so check their nearest existing parent.
        if (code === "ENOENT" && path.dirname(dir) !== dir) return cannotWrite(path.dirname(dir));
        return code === "EACCES" || code === "EPERM" || code === "EROFS";
    }
}

// The state directory holds the SQLite journal as well as the lock and pending refresh.
// Check it before opening the database, even when npm has a writable prefix elsewhere.
export function updateStatePermissionIssue(stateDir: string): string | undefined {
    if (process.platform === "win32") return;
    const lock = path.join(stateDir, "lock.db");
    if (cannotWrite(stateDir) || cannotWrite(lock, fs.constants.R_OK | fs.constants.W_OK)) {
        return `Cannot write client update state in ${stateDir}. Check ownership and permissions on the directory, its parents and lock.db, then retry n2n-nexus auto-update run.`;
    }
}

export function migrationHint(): string {
    const local = path.join(os.homedir(), ".local");
    if (cannotWrite(path.join(local, "lib", "node_modules")) || cannotWrite(path.join(local, "bin"))) {
        return 'Check ownership and permissions under "$HOME/.local", including symlink targets, or choose another writable npm prefix. '
            + 'If you move the client, rerun install for each configured client with the original --node and --endpoint options. Then run n2n-nexus doctor.';
    }
    return `As your regular user, run ${installHint}. `
        + 'Rerun "$HOME/.local/bin/n2n-nexus" install for each configured client with the original --node and --endpoint options. '
        + 'Then run n2n-nexus doctor.';
}

// Node resolves symlinks before loading the CLI. When lib points outside the prefix,
// use the updater's verified npm location to find the command directory.
export async function currentUpdatePermissionIssue(): Promise<string | undefined> {
    const entry = entryScript();
    if (process.platform === "win32" || !looksInstalled(entry)) return;
    const { clientUpdateLocation, NotGlobalClientError } = await import("./auto-update.js");
    let prefix: string | undefined;
    try {
        const location = clientUpdateLocation();
        const issue = updateStatePermissionIssue(location.stateDir);
        if (issue) return issue;
        prefix = location.prefix;
    } catch (error) {
        if (error instanceof NotGlobalClientError) return;
        // If npm itself is unavailable, only check a matching global command.
    }
    return updatePermissionIssue(entry, prefix);
}

/** A one-off npm install -g --prefix is not necessarily in a new session's npm configuration.
 * Its global bin link identifies it separately from a project dependency's node_modules/.bin. */
export function prefixFromGlobalBin(entry: string): string | undefined {
    const windows = process.platform === "win32";
    const prefix = packagePrefix(entry);
    if (!prefix) return undefined;
    try {
        if (windows) {
            const shim = fs.readFileSync(path.join(prefix, "n2n-nexus.cmd"), "utf8");
            if (shim.includes("%dp0%\\node_modules\\n2n-nexus\\build\\index.js")) return prefix;
        } else if (fs.realpathSync(path.join(prefix, "bin", "n2n-nexus")) === fs.realpathSync(entry)) {
            return prefix;
        }
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    }
    return undefined;
}

// npm replaces the package and its command by renaming entries in their parent directories.
export function updatePermissionIssue(entry: string, prefix?: string): string | undefined {
    if (process.platform === "win32" || !looksInstalled(entry)) return;
    // A hook from another installation must have its own global command.
    if (!prefix) {
        try {
            prefix = prefixFromGlobalBin(entry);
            if (!prefix) return;
        } catch {
            return;
        }
    }
    const dir = [path.resolve(entry, "../../.."), path.join(prefix, "bin")].find(dir => cannotWrite(dir));
    if (dir) return `Automatic updates cannot write to ${dir}. ${migrationHint()}`;
}

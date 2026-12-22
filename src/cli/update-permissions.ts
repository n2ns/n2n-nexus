import fs from "node:fs";
import path from "node:path";
import { entryScript } from "./entry.js";
import { MCP_PACKAGE } from "./node-runtime.js";
import { looksInstalled, packagePrefix } from "./startup-update.js";

export const installHint = process.platform === "win32" ? `npm i -g ${MCP_PACKAGE}`
    : `npm install -g --prefix "$HOME/.local" ${MCP_PACKAGE} and put "$HOME/.local/bin" first on PATH`;

export const migrationHint = `As your regular user, run ${installHint}. `
    + 'Rerun "$HOME/.local/bin/n2n-nexus" install for each configured client with the original --node and --endpoint options. '
    + 'Then run n2n-nexus doctor.';

// Node resolves symlinks before loading the CLI. When lib points outside the prefix,
// use the updater's verified npm location to find the command directory.
export async function currentUpdatePermissionIssue(): Promise<string | undefined> {
    const entry = entryScript();
    if (process.platform === "win32" || !looksInstalled(entry)) return;
    let prefix: string | undefined;
    try {
        const { clientUpdateLocation } = await import("./auto-update.js");
        // A matching global bin link already confirms the path-derived prefix.
        prefix = clientUpdateLocation().verified?.prefix;
    } catch {
        // Even if npm cannot resolve this installation, check the paths we have.
    }
    return updatePermissionIssue(entry, prefix);
}

// npm replaces the package and its command by renaming entries in their parent directories.
// A symlinked lib can resolve outside the prefix, so check the actual package parent too.
export function updatePermissionIssue(entry: string, prefix = packagePrefix(entry)): string | undefined {
    if (process.platform === "win32" || !looksInstalled(entry)) return;
    const dirs = [path.resolve(entry, "../../..")];
    if (prefix) dirs.push(path.join(prefix, "bin"));
    for (const dir of dirs) {
        try {
            fs.accessSync(dir, fs.constants.W_OK | fs.constants.X_OK);
        } catch (error) {
            if (["EACCES", "EPERM", "EROFS"].includes((error as NodeJS.ErrnoException).code ?? "")) {
                return `Automatic updates cannot write to ${dir}. ${migrationHint}`;
            }
        }
    }
}

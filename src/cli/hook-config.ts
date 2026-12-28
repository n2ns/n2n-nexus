import fs from "node:fs";
import path from "node:path";

import type { HookClient } from "../contract.js";
import { antigravityHooksFile } from "./antigravity.js";
import { claudeConfigDir, codexHome, mrSixConfigDir } from "./client-dirs.js";
import { piExtensionFile } from "./pi.js";
import { InstallError, jsonErrorPlace } from "./install-error.js";

export type HooksFile = { hooks?: Record<string, unknown> } & Record<string, unknown>;

export function configFile(client: HookClient): string {
    if (client === "pi") return piExtensionFile();
    if (client === "antigravity") return antigravityHooksFile();
    if (client === "mr-six") return path.join(mrSixConfigDir(), "hooks.json");
    return client === "claude" ? path.join(claudeConfigDir(), "settings.json") : path.join(codexHome(), "hooks.json");
}

/** A JSON object file: {} when it is missing (or empty); an error when it holds anything else. */
export function readJsonObject(file: string): Record<string, unknown> {
    return readObject(file, true);
}

function readObject(file: string, allowEmpty: boolean): Record<string, unknown> {
    let text: string;
    try {
        text = fs.readFileSync(file, "utf8");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return {};
        throw error;
    }
    // A byte order mark, which editors on Windows write and Mr Six reads past, is not part of the JSON.
    text = text.replace(/^\uFEFF/, "");
    if (allowEmpty && !text.trim()) return {};
    let parsed: unknown;
    try {
        parsed = JSON.parse(text);
    } catch (error) {
        throw new InstallError(`${file} is not valid JSON (${jsonErrorPlace(error)}); fix it and run again.`);
    }
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
        throw new InstallError(`${file} does not contain a JSON object; fix it and run again.`);
    }
    return parsed as Record<string, unknown>;
}

export function readConfig(file: string): HooksFile {
    const config = readObject(file, false) as HooksFile;
    if (config.hooks !== undefined && (typeof config.hooks !== "object" || config.hooks === null || Array.isArray(config.hooks))) {
        throw new InstallError(`"hooks" in ${file} is not an object; fix it and run again.`);
    }
    return config;
}

/**
 * The file a config path really names: the target of a symlink (account
 * switchers share one settings.json between config directories through a link,
 * which a rename onto the link would replace), followed through every level.
 */
export function linkTarget(file: string): string {
    for (let target = file, hops = 0; hops < 40; hops++) {
        let stat: fs.Stats;
        try {
            stat = fs.lstatSync(target);
        } catch {
            return target;                  // missing (or a dangling link's target): written as is
        }
        if (!stat.isSymbolicLink()) return target;
        target = path.resolve(path.dirname(target), fs.readlinkSync(target));
    }
    return file;
}

/**
 * Replace `target` with `text`: written next to it and renamed over it, with the
 * permissions the file had (a settings.json that holds tokens is often private).
 * A rename that fails (on Windows, a file that is read-only or held open) leaves
 * no temporary file behind.
 */
export function replaceFile(target: string, text: string): void {
    fs.mkdirSync(path.dirname(target), { recursive: true });
    let mode: number | undefined;
    try {
        mode = fs.statSync(target).mode & 0o7777;
    } catch {
        // a new file gets the default permissions
    }
    const tmp = `${target}.${process.pid}.tmp`;
    try {
        fs.writeFileSync(tmp, text, mode === undefined ? {} : { mode });
        if (mode !== undefined) fs.chmodSync(tmp, mode);   // the mode given at creation is cut by the umask
        fs.renameSync(tmp, target);
    } catch (error) {
        fs.rmSync(tmp, { force: true });
        throw error;
    }
}

export function writeConfig(file: string, config: Record<string, unknown>): void {
    replaceFile(linkTarget(file), JSON.stringify(config, null, 2) + "\n");
}

/** Remove a directory that nothing is left in. */
export function removeEmptyDir(dir: string): void {
    try {
        if (fs.readdirSync(dir).length === 0) fs.rmdirSync(dir);
    } catch {
        // already gone, or not readable: leave it
    }
}

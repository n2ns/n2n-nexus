import fs from "node:fs";

import { HOOK_CLIENTS, type HookClient } from "../contract.js";
import { antigravityHookCommands } from "./antigravity.js";
import { ourCommands, parseHookCommand, hookEndpoint, parseAntigravityHookCommand } from "./hook-command.js";
import { configFile, readConfig, readJsonObject } from "./hook-config.js";
import { PI_EXTENSION_MARK, readPiExtension, readPiExtensionFile, type PiExtensionCommand } from "./pi.js";

/** Whether the text of a file that cannot be parsed names n2n-nexus: only then it may hold hooks of ours. */
export function mentionsUs(file: string): boolean {
    try {
        return fs.readFileSync(file, "utf8").includes("n2n-nexus");
    } catch {
        return false;
    }
}

function commands(client: HookClient): PiExtensionCommand[] {
    const file = configFile(client);
    if (client === "pi") {
        const text = readPiExtensionFile(file);
        if (!text?.startsWith(PI_EXTENSION_MARK)) return [];
        const parsed = readPiExtension(text);
        if (!parsed) throw new Error(`Cannot read the installed pi hook in ${file}`);
        return [parsed];
    }
    if (client === "antigravity") {
        let obj: Record<string, unknown>;
        try {
            obj = readJsonObject(file);
        } catch (error) {
            // Antigravity writes hooks.json itself (possibly with JSONC comments); skip it unless it mentions n2n-nexus.
            if (!mentionsUs(file)) return [];
            throw error;
        }
        const found = [...antigravityHookCommands(obj).values()].flat();
        return found.map((command) => {
            const parsed = parseAntigravityHookCommand(command);
            if (!parsed) throw new Error(`Cannot read the installed Antigravity hook in ${file}`);
            return parsed;
        });
    }
    let config: ReturnType<typeof readConfig>;
    try {
        config = readConfig(file);
    } catch (error) {
        // Mr Six carries on without a hooks.json it cannot read, so the user may not know of one: skip it unless it mentions n2n-nexus.
        if (client === "mr-six" && !mentionsUs(file)) return [];
        throw error;
    }
    return [...ourCommands(config, client)].map((command) => {
        const parsed = parseHookCommand(command);
        if (!parsed) throw new Error(`Cannot read the installed ${client} hook in ${file}`);
        return { ...parsed, endpoint: hookEndpoint(command) };
    });
}

/** Whether any n2n-nexus installation has hooks in this client; a file that cannot be read counts as one. */
export function hasRegistration(client: HookClient): boolean {
    try {
        return commands(client).length > 0;
    } catch {
        return true;
    }
}

/** Only registrations pointing at this global package belong to its updater. */
export function registeredHooks(entry: string): Map<HookClient, PiExtensionCommand> {
    const result = new Map<HookClient, PiExtensionCommand>();
    const canonical = fs.realpathSync(entry);
    for (const client of HOOK_CLIENTS) {
        const all = commands(client);
        const ours = all.filter((command) => fs.existsSync(command.entry) && fs.realpathSync(command.entry) === canonical);
        if (!ours.length) continue;
        const first = ours[0];
        if (ours.length !== all.length || ours.some((c) => c.node !== first.node || c.endpoint !== first.endpoint || c.entry !== first.entry)) {
            throw new Error(`Conflicting ${client} hook registrations in ${configFile(client)}; update manually.`);
        }
        result.set(client, first);
    }
    return result;
}

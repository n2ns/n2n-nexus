/**
 * The skills `install` copies for the client from this package's `skills/`:
 * procedures a conversation reads only when it needs them. Claude Code reads
 * `skills/` in its configuration directory; Codex, pi and Antigravity share
 * `~/.agents/skills`, so uninstalling one of them leaves the copies while another
 * is still installed. A skill of the same name that n2n-nexus did not write is
 * never changed. Mr Six gets none: its built-in worker has no command line for
 * what they describe, and names every skill it has to its model with every task.
 */
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import type { HookClient } from "../contract.js";
import { claudeConfigDir } from "./client-dirs.js";
import { linkTarget, removeEmptyDir, replaceFile } from "./hook-config.js";
import { hasRegistration } from "./registered-hooks.js";

export const SKILLS = ["nexus-meeting", "nexus-launch-worker"] as const;
/** In every skill file install writes. */
const SKILL_MARK = `<!-- Written by "n2n-nexus install"`;
const SHARED_CLIENTS: HookClient[] = ["codex", "pi", "antigravity"];

const skillsDir = (client: HookClient): string =>
    client === "claude" ? path.join(claudeConfigDir(), "skills") : path.join(os.homedir(), ".agents", "skills");
const packagedSkill = (name: string): string => fs.readFileSync(new URL(`../../skills/${name}/SKILL.md`, import.meta.url), "utf8");
const hash = (text: string): string => createHash("sha256").update(text).digest("hex");

/** Fingerprints of this package's skills, recorded before an update replaces it. */
export const skillHashes = (): Record<string, string> => Object.fromEntries(SKILLS.map((name) => [name, hash(packagedSkill(name))]));

function readSkill(file: string): string | undefined {
    try {
        return fs.readFileSync(file, "utf8");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
        throw error;
    }
}

function writeSkills(client: HookClient, replaceable: (name: string, text: string | undefined) => boolean): void {
    for (const name of SKILLS) {
        // The skill's directory, or its SKILL.md, can be a link shared between accounts or clients.
        const file = linkTarget(path.join(linkTarget(path.join(skillsDir(client), name)), "SKILL.md"));
        const text = readSkill(file);
        const current = packagedSkill(name);
        if (text === current || !replaceable(name, text)) continue;
        replaceFile(file, current);
        process.stdout.write(`Wrote the skill ${name} to ${file}\n`);
    }
}

export function installSkills(client: HookClient): void {
    if (client === "mr-six") return;
    writeSkills(client, (name, text) => {
        if (text === undefined || text.includes(SKILL_MARK)) return true;
        process.stdout.write(`Left the skill ${name} in ${skillsDir(client)} alone: it is not written by n2n-nexus.\n`);
        return false;
    });
}

/**
 * During unattended updates: replace only an intact copy of the previous release's skill.
 * A missing one was removed by the user, unless the previous release did not have it.
 */
export function refreshSkills(client: HookClient, previous: Record<string, string> | undefined): void {
    if (client === "mr-six") return;
    writeSkills(client, (name, text) => text === undefined ? previous?.[name] === undefined : hash(text) === previous?.[name]);
}

/** Called after the client's hooks are removed. */
export function uninstallSkills(client: HookClient): void {
    if (client === "mr-six") return;
    if (client !== "claude" && SHARED_CLIENTS.some((other) => other !== client && hasRegistration(other))) return;
    const root = skillsDir(client);
    const otherRoot = client === "claude" ? skillsDir("codex") : skillsDir("claude");
    const otherInstalled = client === "claude" ? SHARED_CLIENTS.some(hasRegistration) : hasRegistration("claude");
    for (const name of SKILLS) {
        const dir = path.join(root, name);
        const file = path.join(dir, "SKILL.md");
        if (!readSkill(file)?.includes(SKILL_MARK)) continue;
        const otherFile = path.join(otherRoot, name, "SKILL.md");
        if (otherInstalled && fs.existsSync(otherFile) && fs.realpathSync(file) === fs.realpathSync(otherFile)) continue;
        if (fs.lstatSync(dir).isSymbolicLink()) fs.unlinkSync(dir);   // the copy it points at belongs to another directory
        else {
            fs.rmSync(file);
            removeEmptyDir(dir);
        }
        process.stdout.write(`Removed the skill ${name} from ${root}\n`);
    }
    removeEmptyDir(root);
}

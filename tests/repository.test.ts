import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";

import { hookInput } from "../src/cli/hook-input.js";
import { repositoryName, repositoryRoot } from "../src/cli/repository.js";

let dir: string;
beforeEach(() => { dir = fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), "nexus-repository-"))); });
afterEach(() => { fs.rmSync(dir, { recursive: true, force: true }); });

it("names the main checkout from a subdirectory and a linked worktree, and nothing outside a repository", async () => {
    const main = path.join(dir, "shop");
    const linked = path.join(dir, "shop-wt-login");
    const git = (...args: string[]) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { stdio: "ignore" });
    git("init", main);
    git("-C", main, "commit", "--no-verify", "--allow-empty", "-m", "x");
    git("-C", main, "worktree", "add", linked);
    for (const at of [main, linked]) {
        fs.mkdirSync(path.join(at, "src", "deep"), { recursive: true });
        expect(repositoryRoot(path.join(at, "src", "deep"))).toBe(main);
        expect(repositoryName(path.join(at, "src", "deep"))).toBe("shop");
    }
    expect(repositoryName(dir)).toBeUndefined();

    const input = (event: string, cwd: string) => hookInput("codex", [], { hook_event_name: event, session_id: "s", cwd });
    expect(await input("SessionStart", linked)).toMatchObject({ project: "shop" });
    expect(await input("SessionStart", dir)).not.toHaveProperty("project");
    expect(await input("PostToolUse", linked)).not.toHaveProperty("project");
});

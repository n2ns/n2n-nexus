/**
 * n2n-nexus end (src/cli/session-launch.ts): real git and tmux, the test host
 * and stand-in clients launched by n2n-nexus launch (tests/helpers/launch.ts).
 */
import fs from "node:fs";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { useHost } from "./conformance/harness.js";
import { runCli } from "./helpers/cli.js";
import { type Client, type Env, end, git, gitCommit, killServers, launch, makeEnv, nothingLeft, sessions, stubLog } from "./helpers/launch.js";

const host = useHost();
const posix = process.platform !== "win32";

let envs: Env[] = [];
afterEach(() => {
    for (const e of envs) killServers(e);
    envs = [];
});

/** A launched stand-in of `client` for a task titled `title`; returns its environment, name and worktree. */
async function launched(client: Client, title: string, extra: NodeJS.ProcessEnv = {}): Promise<{ e: Env; name: string; worktree: string }> {
    const e = makeEnv(`http://127.0.0.1:${host.port}`);
    envs.push(e);
    const res = await host.callTool<{ task_id: string }>("create_task", { metadata: { title } });
    const result = await launch(e, client, res.payload.result!.task_id, extra);
    if (result.code !== 0) throw new Error(result.stderr);
    const { name, worktree } = JSON.parse(result.stdout);
    return { e, name, worktree };
}

function commitIn(worktree: string, file: string): string {
    fs.writeFileSync(path.join(worktree, file), "x\n");
    git(worktree, ["add", file]);
    gitCommit(worktree, `add ${file}`);
    return git(worktree, ["log", "--oneline", "-1"]);
}

describe.runIf(!posix)("n2n-nexus end on native Windows", () => {
    it("refuses: there is no tmux", async () => {
        const result = await runCli(["end", "--name", "x"], { env: process.env });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("native Windows");
    });
});

describe.runIf(posix)("n2n-nexus end", () => {
    it("refuses an unmerged branch, a modified file and an untracked file, changing nothing", async () => {
        const { e, name, worktree } = await launched("claude", "Unmerged");
        const commit = commitIn(worktree, "a.txt");
        let result = await end(e, name);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("wt/unmerged is not merged into main");
        expect(result.stderr).toContain(commit);

        git(e.repo, ["merge", "-q", "--ff-only", "wt/unmerged"]);
        fs.writeFileSync(path.join(worktree, "a.txt"), "changed\n");
        result = await end(e, name);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("M a.txt");

        git(worktree, ["checkout", "--", "a.txt"]);
        fs.writeFileSync(path.join(worktree, "new.txt"), "x\n");
        result = await end(e, name);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("?? new.txt");

        expect(fs.existsSync(worktree)).toBe(true);
        expect(git(e.repo, ["rev-parse", "--verify", "refs/heads/wt/unmerged"])).not.toBe("");
        expect(sessions(e)).toEqual(["nexus-repo-unmerged/nexus-repo-unmerged"]);
        expect(stubLog(e).filter((entry) => entry.line)).toEqual([]);
    });

    it.each([
        ["claude", "/exit"], ["codex", "/exit"], ["antigravity", "/exit"], ["pi", "EOF"]
    ] as const)("after a fast-forward merge, ends %s with its exit keys and removes everything", async (client, received) => {
        const { e, name, worktree } = await launched(client, "Merged");
        commitIn(worktree, "a.txt");
        git(e.repo, ["merge", "-q", "--ff-only", "wt/merged"]);
        git(e.repo, ["checkout", "-q", "-b", "elsewhere"]);
        fs.mkdirSync(path.join(worktree, "ignored"));
        fs.writeFileSync(path.join(worktree, "ignored", "build.out"), "x\n");
        const result = await end(e, name);
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout)).toEqual({ name, ended: true });
        expect(stubLog(e).filter((entry) => entry.line).map((entry) => entry.line)).toEqual([received]);
        git(e.repo, ["checkout", "-q", "main"]);
        git(e.repo, ["branch", "-D", "elsewhere"]);
        nothingLeft(e);
    });

    it("closes the tmux server of a client that ignores its exit keys after 10 s", async () => {
        const { e, name, worktree } = await launched("claude", "Stubborn", { STUB_MODE: "ignore-exit" });
        const started = Date.now();
        const result = await end(e, name);
        expect(result.code).toBe(0);
        expect(Date.now() - started).toBeGreaterThanOrEqual(10_000);
        expect(stubLog(e).filter((entry) => entry.line).map((entry) => entry.line)).toEqual(["/exit"]);
        expect(fs.existsSync(worktree)).toBe(false);
        nothingLeft(e);
    }, 40_000);

    it("with --discard removes an unmerged branch with a modified and an untracked file and lists them", async () => {
        const { e, name, worktree } = await launched("claude", "Discarded");
        const commit = commitIn(worktree, "a.txt");
        fs.writeFileSync(path.join(worktree, "a.txt"), "changed\n");
        fs.writeFileSync(path.join(worktree, "new.txt"), "x\n");
        const result = await end(e, name, true);
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout)).toEqual({ name, ended: true, discardedCommits: [commit], discardedFiles: [" M a.txt", "?? new.txt"] });
        nothingLeft(e);
    });

    it("refuses a name with no launch", async () => {
        const e = makeEnv(`http://127.0.0.1:${host.port}`);
        envs.push(e);
        const result = await end(e, "nothing-here");
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("there is no launch named nothing-here");
    });
});

/**
 * n2n-nexus end (src/cli/session-launch.ts): real git and tmux, the test host
 * and stand-in clients launched by n2n-nexus launch (tests/helpers/launch.ts).
 */
import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { agentKit } from "./conformance/agents.js";
import { useHost } from "./conformance/harness.js";
import { ENTRY, runCli } from "./helpers/cli.js";
import { closedPort } from "./helpers/http.js";
import { type Client, type Env, end, git, gitCommit, killServers, launch, makeEnv, nothingLeft, sessions, stubLog } from "./helpers/launch.js";

const host = useHost();
const { status } = agentKit(host);
const posix = process.platform !== "win32";

let envs: Env[] = [];
afterEach(() => {
    for (const e of envs) killServers(e);
    envs = [];
});

/** A launched stand-in of `client` for a task titled `title`; returns its environment, name and worktree. */
async function launched(client: Client, title: string, extra: NodeJS.ProcessEnv = {}): Promise<{ e: Env; name: string; worktree: string; sessionId: string }> {
    const e = makeEnv(`http://127.0.0.1:${host.port}`);
    envs.push(e);
    const res = await host.callTool<{ task_id: string }>("create_task", { metadata: { title } });
    const result = await launch(e, client, res.payload.result!.task_id, extra);
    if (result.code !== 0) throw new Error(result.stderr);
    const { name, worktree, sessionId } = JSON.parse(result.stdout);
    return { e, name, worktree, sessionId };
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
        expect(stubLog(e).filter((entry) => entry.key)).toEqual([]);
    });

    it.each([
        ["claude", 2], ["codex", 1], ["antigravity", 2], ["pi", 1]
    ] as const)("after a fast-forward merge, ends %s with Ctrl-D (twice when it asks), sends its SessionEnd and removes everything", async (client, presses) => {
        const { e, name, worktree, sessionId } = await launched(client, "Merged");
        commitIn(worktree, "a.txt");
        git(e.repo, ["merge", "-q", "--ff-only", "wt/merged"]);
        git(e.repo, ["checkout", "-q", "-b", "elsewhere"]);
        fs.mkdirSync(path.join(worktree, "ignored"));
        fs.writeFileSync(path.join(worktree, "ignored", "build.out"), "x\n");
        // Other clients on this shared host can go offline as their monitors notice an exit.
        expect(await status(sessionId)).not.toBe("offline");
        const result = await end(e, name);
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout)).toEqual({ name, ended: true });
        expect(stubLog(e).filter((entry) => entry.key)).toHaveLength(presses);
        // The stand-ins send no SessionEnd themselves: end sends it, so the session is offline at once.
        expect(await status(sessionId)).toBe("offline");
        git(e.repo, ["checkout", "-q", "main"]);
        git(e.repo, ["branch", "-D", "elsewhere"]);
        nothingLeft(e);
    });

    it("closes the tmux server of a client that ignores Ctrl-D after 10 s", async () => {
        const { e, name, worktree } = await launched("claude", "Stubborn", { STUB_MODE: "ignore-exit" });
        const started = Date.now();
        const result = await end(e, name);
        expect(result.code).toBe(0);
        expect(Date.now() - started).toBeGreaterThanOrEqual(10_000);
        expect(stubLog(e).filter((entry) => entry.key)).toHaveLength(2);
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

    it("refuses a worktree on a detached HEAD, and with --discard lists the commits on that HEAD", async () => {
        const { e, name, worktree } = await launched("claude", "Detached");
        git(worktree, ["switch", "-q", "--detach"]);
        const commit = commitIn(worktree, "lost.txt");
        const result = await end(e, name);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("does not have wt/detached checked out");
        expect(fs.existsSync(worktree)).toBe(true);
        const discarded = await end(e, name, true);
        expect(discarded.stderr).toBe("");
        expect(JSON.parse(discarded.stdout).discardedCommits).toEqual([commit]);
        nothingLeft(e);
    });

    it("writes a long list to a pipe in full", async () => {
        const { e, name, worktree } = await launched("claude", "Many files");
        fs.mkdirSync(path.join(worktree, "many"));
        for (let i = 0; i < 3000; i++) fs.writeFileSync(path.join(worktree, "many", `a-file-with-a-name-long-enough-to-make-the-list-several-pipe-buffers-long-${i}.txt`), "");
        // A slow reader: nothing is read from the pipe for the first 2 s.
        const child = spawn(process.execPath, [ENTRY, "end", "--name", name, "--discard"], { env: e.env, stdio: ["ignore", "pipe", "inherit"] });
        child.stdout.pause();
        await new Promise((resolve) => setTimeout(resolve, 2000));
        let out = "";
        child.stdout.setEncoding("utf8").on("data", (chunk: string) => { out += chunk; }).resume();
        await new Promise((resolve) => child.once("close", resolve));
        expect(out.length).toBeGreaterThan(4 * 65536);
        expect(JSON.parse(out).discardedFiles).toHaveLength(3000);
    }, 30_000);

    it("ends a merged launch when the main checkout has a directory named like the base branch", async () => {
        const { e, name, worktree } = await launched("claude", "Same name dir");
        commitIn(worktree, "a.txt");
        git(e.repo, ["merge", "-q", "--ff-only", "wt/same-name-dir"]);
        fs.mkdirSync(path.join(e.repo, "main"));
        fs.writeFileSync(path.join(e.repo, "main", "x.txt"), "x\n");
        const result = await end(e, name);
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout)).toEqual({ name, ended: true });
    });

    it("warns, naming the session, when the host does not confirm its SessionEnd", async () => {
        const { e, name } = await launched("claude", "Unconfirmed");
        const sessionId = JSON.parse(fs.readFileSync(path.join(e.home, ".n2n-nexus", "launches", `${name}.session.json`), "utf8")).sessionId;
        const result = await runCli(["end", "--name", name, "--discard"], { env: { ...e.env, NEXUS_ENDPOINT: `http://127.0.0.1:${await closedPort()}` } });
        expect(result.code).toBe(0);
        expect(result.stderr).toContain(`the host did not confirm that session ${sessionId} ended`);
        expect(result.stderr).toContain("it may stay online in peers");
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

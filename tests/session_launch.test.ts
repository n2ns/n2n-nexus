/**
 * n2n-nexus launch (src/cli/session-launch.ts) and the SessionStart launch
 * receipt (src/cli/launch-files.ts, src/cli/hook.ts): real git and tmux (in the
 * test's own TMUX_TMPDIR), the test host, stand-in clients (tests/helpers/launch.ts).
 */
import { spawnSync } from "node:child_process";
import dgram from "node:dgram";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { DISCOVERY_QUERY } from "../src/contract.js";
import { candidates, nameFromTask } from "../src/cli/session-launch.js";
import { useHost } from "./conformance/harness.js";
import { cliEnv, runCli } from "./helpers/cli.js";
import { closedPort } from "./helpers/http.js";
import { type Env, git, killServers, launch, launchDir, makeEnv, nothingLeft, readJson, sessions, stubLog } from "./helpers/launch.js";

const host = useHost();
const endpoint = () => `http://127.0.0.1:${host.port}`;
const posix = process.platform !== "win32";

async function createTask(title?: unknown): Promise<string> {
    const res = await host.callTool<{ task_id: string }>("create_task", title === undefined ? {} : { metadata: { title } });
    if (!res.payload.ok) throw new Error(res.payload.error);
    return res.payload.result!.task_id;
}

let envs: Env[] = [];
const env = (...args: Parameters<typeof makeEnv>) => {
    const e = makeEnv(...args);
    envs.push(e);
    return e;
};
afterEach(() => {
    for (const e of envs) killServers(e);
    envs = [];
});

const worktreeOf = (e: Env, name: string) => path.join(path.dirname(fs.realpathSync(e.repo)), "repo.worktrees", name);
const recordOf = (e: Env, name: string) => readJson(path.join(launchDir(e), `${name}.json`));

describe("help", () => {
    it("prints the usage of launch and of end, and starts nothing", async () => {
        for (const command of ["launch", "end"]) {
            for (const flag of ["--help", "-h"]) {
                const result = await runCli([command, flag], { env: cliEnv() });
                expect(result.code, `${command} ${flag}`).toBe(0);
                expect(result.stdout, `${command} ${flag}`).toMatch(new RegExp(`^Usage: n2n-nexus ${command} `));
                expect(result.stderr, `${command} ${flag}`).toBe("");
            }
        }
    });
});

describe("names from tasks", () => {
    it("turns the title into lowercase letters, digits and dashes, at most 40, else uses the task ID", () => {
        expect(nameFromTask("task_20261211213649_oy7c", "Add pi support!")).toBe("add-pi-support");
        expect(nameFromTask("task_20261211213649_oy7c", "  --Fix: the [WSL] path--  ")).toBe("fix-the-wsl-path");
        expect(nameFromTask("task_x", "a".repeat(39) + " bcd")).toBe("a".repeat(39));
        expect(nameFromTask("task_20261211213649_oy7c", "检查测试服务器连接")).toBe("task-20261211213649-oy7c");
        expect(nameFromTask("task_20261211213649_oy7c", undefined)).toBe("task-20261211213649-oy7c");
        expect(nameFromTask("task_20261211213649_oy7c", 42)).toBe("task-20261211213649-oy7c");
    });

    it("tries <name>-2 to <name>-99, cut to stay within 40 characters", () => {
        const list = candidates("add-pi-support");
        expect(list.slice(0, 3)).toEqual(["add-pi-support", "add-pi-support-2", "add-pi-support-3"]);
        expect(list).toHaveLength(99);
        const forty = "abcdefghij-abcdefghij-abcdefghij-abcdefg";
        expect(candidates(forty)[1]).toBe("abcdefghij-abcdefghij-abcdefghij-abcde-2");
        expect(candidates(forty)[98]).toBe("abcdefghij-abcdefghij-abcdefghij-abcd-99");
        expect(candidates("abcdefghij-abcdefghij-abcdefghij-abcd-fg")[1]).toBe("abcdefghij-abcdefghij-abcdefghij-abcd-2");
        for (const name of list.concat(candidates(forty))) expect(name.length).toBeLessThanOrEqual(40);
    });
});

describe.runIf(!posix)("n2n-nexus launch on native Windows", () => {
    it("refuses: there is no tmux", async () => {
        const result = await runCli(["launch", "--repo", ".", "--base", "main", "--client", "claude", "--task", "t", "--prompt", "p"], { env: process.env });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("native Windows");
    });
});

describe.runIf(posix)("n2n-nexus launch", () => {
    it("starts the client in its worktree and tmux session, records the launch and prints the session id from its SessionStart hook", async () => {
        const e = env(endpoint());
        const taskId = await createTask("Add pi support!");
        const result = await launch(e, "claude", taskId);
        expect(result.stderr).toBe("");
        expect(result.code).toBe(0);
        const out = JSON.parse(result.stdout);
        const repo = fs.realpathSync(e.repo);
        const worktree = worktreeOf(e, "add-pi-support");
        expect(out).toEqual({ name: "add-pi-support", taskId, sessionId: expect.stringMatching(/^claude:stub-\d+$/), branch: "wt/add-pi-support", worktree, tmuxSession: "nexus-repo-add-pi-support" });
        expect(git(e.repo, ["rev-parse", "refs/heads/wt/add-pi-support"])).toBe(git(e.repo, ["rev-parse", "refs/heads/main"]));
        expect(git(worktree, ["symbolic-ref", "HEAD"])).toBe("refs/heads/wt/add-pi-support");
        expect(spawnSync("git", ["-C", e.repo, "config", "--get", "branch.wt/add-pi-support.remote"]).status).toBe(1);
        expect(recordOf(e, "add-pi-support")).toEqual({
            name: "add-pi-support", taskId, client: "claude", repo, base: "main", branch: "wt/add-pi-support", worktree,
            tmuxSession: "nexus-repo-add-pi-support", createdAt: expect.any(String), promptDigest: expect.stringMatching(/^[0-9a-f]{64}$/)
        });
        expect(readJson(path.join(launchDir(e), "add-pi-support.session.json"))).toEqual({ sessionId: out.sessionId });
        expect(fs.statSync(launchDir(e)).mode & 0o777).toBe(0o700);
        const [started] = stubLog(e);
        expect(started).toMatchObject({ client: "claude", cwd: worktree });
        expect(started.argv).toEqual(["--permission-mode", "bypassPermissions", "--allowedTools", "mcp__n2n-nexus__*", "--", "do the task"]);
        expect(sessions(e)).toEqual(["nexus-repo-add-pi-support/nexus-repo-add-pi-support"]);
    });

    it.each([
        ["codex", ["--dangerously-bypass-approvals-and-sandbox", "--", "do the task"]],
        ["pi", ["--approve", "--", "do the task"]]
    ] as const)("starts %s with its arguments", async (client, argv) => {
        const e = env(endpoint());
        const result = await launch(e, client, await createTask("Per client"));
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout).sessionId).toMatch(new RegExp(`^${client}:stub-\\d+$`));
        expect(stubLog(e)[0].argv).toEqual(argv);
    });

    it("starts Antigravity with its trusted workspaces for this run and the prompt as -i", async () => {
        const e = env(endpoint());
        const result = await launch(e, "antigravity", await createTask("Per client"));
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout).sessionId).toMatch(/^antigravity:stub-\d+$/);
        expect(stubLog(e)[0].argv).toEqual(["--settings", JSON.stringify({ trustedWorkspaces: [worktreeOf(e, "per-client"), fs.realpathSync(e.repo)] }), "--dangerously-skip-permissions", "-i", "do the task"]);
    });

    it("names the session after the project as tmux keeps it", async () => {
        const e = env(endpoint());
        const dotted = path.join(path.dirname(e.repo), "web.site");
        fs.renameSync(e.repo, dotted);
        const result = await runCli(["launch", "--repo", dotted, "--base", "main", "--client", "claude", "--task", await createTask("Fix nav"), "--prompt", "p"], { env: e.env });
        expect(result.stderr).toBe("");
        expect(JSON.parse(result.stdout).tmuxSession).toBe("nexus-web_site-fix-nav");
        expect(sessions(e)).toEqual(["nexus-web_site-fix-nav/nexus-web_site-fix-nav"]);
    });

    it("gives each client the environment of its own launch without the client session variables", async () => {
        const e = env(endpoint());
        const session = { CLAUDECODE: "1", CLAUDE_PID: "12345", ANTIGRAVITY_CSRF_TOKEN: "x" };
        expect((await launch(e, "claude", await createTask("First"), { ...session, STUB_OTHER: "one" })).code).toBe(0);
        expect((await launch(e, "claude", await createTask("Second"), session)).code).toBe(0);
        const starts = stubLog(e).filter((entry) => entry.argv);
        expect(starts.map((entry) => entry.env)).toEqual([
            { CLAUDECODE: null, CLAUDE_PID: null, ANTIGRAVITY_CSRF_TOKEN: null, STUB_OTHER: "one" },
            { CLAUDECODE: null, CLAUDE_PID: null, ANTIGRAVITY_CSRF_TOKEN: null, STUB_OTHER: null }
        ]);
        expect(sessions(e)).toEqual(["nexus-repo-first/nexus-repo-first", "nexus-repo-second/nexus-repo-second"]);
    });

    it("takes <name>-2 when another project's launch already has the tmux session name, and leaves that session alone", async () => {
        const e = env(endpoint());
        const webApp = path.join(path.dirname(e.repo), "web-app");
        const web = path.join(path.dirname(e.repo), "web");
        fs.renameSync(e.repo, webApp);
        fs.cpSync(webApp, web, { recursive: true });
        const run = async (repo: string, title: string) => runCli(["launch", "--repo", repo, "--base", "main", "--client", "claude", "--task", await createTask(title), "--prompt", "p"], { env: e.env });
        const first = await run(webApp, "Fix");
        expect(JSON.parse(first.stdout).tmuxSession).toBe("nexus-web-app-fix");
        const second = await run(web, "App fix");
        expect(second.stderr).toBe("");
        expect(JSON.parse(second.stdout)).toMatchObject({ name: "app-fix-2", tmuxSession: "nexus-web-app-fix-2" });
        expect(sessions(e)).toEqual(["nexus-web-app-fix-2/nexus-web-app-fix-2", "nexus-web-app-fix/nexus-web-app-fix"]);
    });

    it("names the branch from the task ID when the title gives no name", async () => {
        for (const title of ["检查测试服务器连接", undefined, 7]) {
            const e = env(endpoint());
            const taskId = await createTask(title);
            const result = await launch(e, "claude", taskId);
            expect(result.code).toBe(0);
            const name = taskId.toLowerCase().replace(/_/g, "-");
            expect(JSON.parse(result.stdout)).toMatchObject({ name, branch: `wt/${name}`, taskId });
            expect(recordOf(e, name).taskId).toBe(taskId);
        }
    });

    it("takes <name>-2 when the branch, the worktree path or the record of the name exists, and refuses when -2 to -99 are taken too", async () => {
        const setups: Array<[string, (e: Env) => void]> = [
            ["branch", (e) => git(e.repo, ["branch", "wt/taken"])],
            ["worktree path", (e) => fs.mkdirSync(path.join(path.dirname(e.repo), "repo.worktrees", "taken"), { recursive: true })],
            ["record", (e) => { fs.mkdirSync(launchDir(e), { recursive: true }); fs.writeFileSync(path.join(launchDir(e), "taken.json"), "{}"); }]
        ];
        for (const [what, setup] of setups) {
            const e = env(endpoint());
            setup(e);
            const result = await launch(e, "claude", await createTask("Taken"));
            expect(result.stderr, what).toBe("");
            expect(JSON.parse(result.stdout).name, what).toBe("taken-2");
        }
        let e = env(endpoint());
        git(e.repo, ["branch", "wt/abcdefghij-abcdefghij-abcdefghij-abcdefg"]);
        const long = await launch(e, "claude", await createTask("abcdefghij abcdefghij abcdefghij abcdefg"));
        expect(JSON.parse(long.stdout).name).toBe("abcdefghij-abcdefghij-abcdefghij-abcde-2");

        e = env(endpoint());
        spawnSync("git", ["-C", e.repo, "update-ref", "--stdin"], { input: candidates("full").map((name) => `create refs/heads/wt/${name} HEAD\n`).join("") });
        const full = await launch(e, "claude", await createTask("Full"));
        expect(full.code).toBe(1);
        expect(full.stderr).toContain("full and full-2 to -99 are all in use");
        expect(fs.existsSync(launchDir(e))).toBe(false);
    }, 60_000);

    it("refuses, creating nothing: not a checkout's top directory, a base that is no local branch, an unknown task, an unreachable host", async () => {
        const taskId = await createTask("Refused");
        const refuses = async (e: Env, args: string[], text: string | RegExp) => {
            const result = await runCli(["launch", ...args, "--client", "claude", "--task", taskId, "--prompt", "p"], { env: e.env });
            expect(result.code).toBe(1);
            expect(result.stdout).toBe("");
            expect(result.stderr).toMatch(text);
            nothingLeft(e);
            expect(stubLog(e)).toEqual([]);
        };
        let e = env(endpoint());
        fs.mkdirSync(path.join(e.repo, "sub"));
        await refuses(e, ["--repo", path.join(e.repo, "sub"), "--base", "main"], "is not the top directory of a git checkout");
        git(e.repo, ["tag", "release"]);
        await refuses(e, ["--repo", e.repo, "--base", "release"], "release is not a local branch");
        git(e.repo, ["update-ref", "refs/remotes/origin/feature", "HEAD"]);
        await refuses(e, ["--repo", e.repo, "--base", "origin/feature"], "origin/feature is not a local branch");
        await runCli(["launch", "--repo", e.repo, "--base", "main", "--client", "claude", "--task", "task_19700101000000_zzzz", "--prompt", "p"], { env: e.env }).then((result) => {
            expect(result.code).toBe(1);
            expect(result.stderr).toMatch(/cannot read task task_19700101000000_zzzz: .+/);
        });
        nothingLeft(e);
        e = env(`http://127.0.0.1:${await closedPort()}`);
        await refuses(e, ["--repo", e.repo, "--base", "main"], /cannot read task .*: .+/);
    });

    it("reads the task from the host in the hook command's --endpoint, from NEXUS_ENDPOINT, or at the chosen host", async () => {
        const elsewhere = `http://127.0.0.1:${await closedPort()}`;
        for (const client of ["claude", "codex", "pi", "antigravity"] as const) {
            const e = env(elsewhere, endpoint());
            const result = await launch(e, client, await createTask("Hook endpoint"));
            expect(result.stderr, client).toBe("");
        }
        expect((await launch(env(endpoint()), "claude", await createTask("Env endpoint"))).code).toBe(0);

        const { hostId } = await (await fetch(`${endpoint()}/health`)).json() as { hostId: string };
        const udp = dgram.createSocket({ type: "udp4", reuseAddr: true });
        await new Promise<void>((resolve) => udp.bind(0, () => resolve()));
        const reply = Buffer.from(JSON.stringify({ service: "n2n-nexus", version: "test", host: "0.0.0.0", port: host.port, hostId, name: "pc" }));
        udp.on("message", (msg, rinfo) => { if (msg.toString("utf8") === DISCOVERY_QUERY) udp.send(reply, rinfo.port, rinfo.address); });
        try {
            const e = env(undefined, "discover");
            fs.mkdirSync(path.join(e.home, ".n2n-nexus"), { recursive: true });
            fs.writeFileSync(path.join(e.home, ".n2n-nexus", "chosen-host.json"), JSON.stringify({ id: hostId, name: "pc", endpoint: endpoint() }));
            const result = await launch(e, "claude", await createTask("Discovered"), { NEXUS_DISCOVERY_PORT: String(udp.address().port) });
            expect(result.stderr).toBe("");
            expect(result.code).toBe(0);
        } finally {
            udp.close();
        }
    }, 60_000);
});

describe.runIf(posix)("n2n-nexus launch: trust", () => {
    it("records Claude Code's trust keeping every other key and the file's mode, also under CLAUDE_CONFIG_DIR", async () => {
        const e = env(endpoint());
        expect((await launch(e, "claude", await createTask("One"))).code).toBe(0);
        const file = path.join(e.home, ".claude.json");
        expect(readJson(file)).toEqual({ numStartups: 3, projects: { "/other": { allowedTools: [] }, [worktreeOf(e, "one")]: { hasTrustDialogAccepted: true } } });
        expect(fs.statSync(file).mode & 0o777).toBe(0o640);

        const e2 = env(endpoint());
        const dir = path.join(e2.home, "claude-config");
        fs.mkdirSync(dir);
        fs.renameSync(path.join(e2.home, ".claude", "settings.json"), path.join(dir, "settings.json"));
        fs.writeFileSync(path.join(dir, ".claude.json"), JSON.stringify({ kept: true }));
        expect((await launch(e2, "claude", await createTask("Config dir"), { CLAUDE_CONFIG_DIR: dir })).code).toBe(0);
        expect(readJson(path.join(dir, ".claude.json"))).toEqual({ kept: true, projects: { [worktreeOf(e2, "config-dir")]: { hasTrustDialogAccepted: true } } });
    });

    it("records Codex's project trust through its app server, keeping its other settings, and changes no pi or Antigravity file", async () => {
        const e = env(endpoint());
        const state = path.join(e.home, ".codex", "stub-config.json");
        fs.writeFileSync(state, JSON.stringify({ model: "kept", projects: { "/other": { trust_level: "untrusted" } } }));
        expect((await launch(e, "codex", await createTask("Codex trust"))).code).toBe(0);
        expect(readJson(state)).toEqual({ model: "kept", projects: { "/other": { trust_level: "untrusted" }, [fs.realpathSync(e.repo)]: { trust_level: "trusted" } } });

        for (const client of ["pi", "antigravity"] as const) {
            const e2 = env(endpoint());
            const files = [path.join(e2.home, ".pi", "agent", "trust.json"), path.join(e2.home, ".gemini", "antigravity-cli", "settings.json"), path.join(e2.home, ".claude.json")];
            const before = files.map((file) => fs.readFileSync(file));
            expect((await launch(e2, client, await createTask("No trust file"))).code).toBe(0);
            files.forEach((file, i) => expect(fs.readFileSync(file).equals(before[i]), file).toBe(true));
        }
    });
});

describe.runIf(posix)("the SessionStart launch receipt", () => {
    const sessionStart = (e: Env, cwd: string, sessionId: string, extraEnv: NodeJS.ProcessEnv = {}) =>
        runCli(["hook", "claude"], { env: { ...e.env, ...extraEnv }, stdin: JSON.stringify({ hook_event_name: "SessionStart", source: "startup", session_id: sessionId, cwd }) });

    it("is written for the launch whose worktree is the conversation's cwd, once the host has answered", async () => {
        const e = env(endpoint());
        const worktree = path.join(e.dir, "wt");
        const other = path.join(e.dir, "other");
        fs.mkdirSync(worktree);
        fs.mkdirSync(other);
        const link = path.join(e.dir, "link");
        fs.symlinkSync(worktree, link);
        const receipt = path.join(launchDir(e), "one.session.json");
        await sessionStart(e, worktree, "s");                  // no launch directory yet
        fs.mkdirSync(launchDir(e), { recursive: true });
        fs.writeFileSync(path.join(launchDir(e), "one.json"), JSON.stringify({ name: "one", worktree }));
        fs.writeFileSync(path.join(launchDir(e), "two.json"), JSON.stringify({ name: "two", worktree: other }));
        await sessionStart(e, e.dir, "s");
        await sessionStart(e, worktree, "");
        await sessionStart(e, worktree, "s", { NEXUS_ENDPOINT: `http://127.0.0.1:${await closedPort()}` });
        const failing = http.createServer((_req, res) => { res.writeHead(500, { "Content-Type": "application/json" }); res.end(JSON.stringify({ error: "boom" })); });
        await new Promise<void>((resolve) => failing.listen(0, "127.0.0.1", () => resolve()));
        try {
            await sessionStart(e, worktree, "s", { NEXUS_ENDPOINT: `http://127.0.0.1:${(failing.address() as { port: number }).port}` });
        } finally {
            failing.close();
        }
        expect(fs.readdirSync(launchDir(e)).sort()).toEqual(["one.json", "two.json"]);
        await sessionStart(e, link, "s");
        expect(readJson(receipt)).toEqual({ sessionId: "claude:s" });
        await sessionStart(e, worktree, "s2");
        expect(readJson(receipt)).toEqual({ sessionId: "claude:s2" });
        expect(fs.existsSync(path.join(launchDir(e), "two.session.json"))).toBe(false);
    });
});

describe.runIf(posix)("n2n-nexus launch: failures", () => {
    it("a client that exits at once or never reports leaves nothing, and the output holds no prompt", async () => {
        const prompt = "PROMPT-TEXT-42";
        let e = env(endpoint());
        let result = await launch(e, "claude", await createTask("Exits"), { STUB_MODE: "exit" }, prompt);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain("the client exited");
        expect(result.stderr).not.toContain(prompt);
        nothingLeft(e);

        e = env(endpoint());
        result = await launch(e, "claude", await createTask("Silent"), { STUB_MODE: "nohook", NEXUS_LAUNCH_TEST_WAIT_MS: "2000" }, prompt);
        expect(result.code).toBe(1);
        expect(result.stderr).toContain('no SessionStart hook reported within 2 s: run "n2n-nexus doctor claude"');
        expect(result.stderr).not.toContain(prompt);
        nothingLeft(e);
    }, 60_000);

    it("ends on the host the session of a client whose SessionStart hook ran before it exited", async () => {
        const e = env(endpoint());
        const online = async () => (await host.request<{ sessions: { online: number } }>("GET", "/health")).payload.sessions.online;
        const before = await online();
        // launch looks only after 3 s, when the stand-in has reported and exited.
        const result = await launch(e, "claude", await createTask("Reported"), { STUB_MODE: "hook-exit", NEXUS_LAUNCH_TEST_FIRST_POLL_MS: "3000" });
        expect(result.code).toBe(1);
        expect(stubLog(e).some((entry) => entry.hook)).toBe(true);
        expect(await online()).toBe(before);
        nothingLeft(e);
    });

    it("keeps the worktree, branch and record when the client committed before it exited", async () => {
        const e = env(endpoint());
        const result = await launch(e, "claude", await createTask("Committed"), { STUB_MODE: "commit-exit" });
        expect(result.code).toBe(1);
        expect(result.stderr).toContain('finish with "n2n-nexus end --name committed"');
        expect(git(e.repo, ["log", "--format=%s", "-1", "refs/heads/wt/committed"])).toBe("work");
        expect(fs.existsSync(worktreeOf(e, "committed"))).toBe(true);
        expect(recordOf(e, "committed").name).toBe("committed");
        expect(sessions(e)).toEqual([]);
    });
});

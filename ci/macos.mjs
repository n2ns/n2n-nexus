// Installed outside the checkout. Only CI push runs for this repository's main are eligible.
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { pathToFileURL } from "node:url";

const repo = "n2ns/n2n-nexus";
const api = (...args) => execFileSync("gh", ["api", ...args], { encoding: "utf8", timeout: 60000, maxBuffer: 8388608 });

export function nextRun(last, page) {
    let next;
    for (let i = 1; ; i++) {
        const runs = page(i);
        for (const run of runs) {
            if (run.event !== "push" || run.head_branch !== "main" || run.head_repository?.full_name !== repo) continue;
            if (!Number.isSafeInteger(run.run_number) || typeof run.head_sha !== "string" || !/^[a-f0-9]{40}$/.test(run.head_sha)) throw Error("Invalid CI run");
            if (last !== null && run.run_number <= last) continue;
            if (!next || (last === null ? run.run_number > next.run_number : run.run_number < next.run_number)) next = run;
        }
        if (last === null || runs.length < 10 || runs.some(r => r.run_number <= last)) return next;
    }
}

function report(sha, state, description) {
    api("repos/" + repo + "/statuses/" + sha, "-f", "state=" + state, "-f", "context=CI / macOS (M1 Pro)", "-f", "description=" + description, "--silent");
}

const steps = [
    ["npm", "ci"],
    ["go", "vet", "./..."],
    ["go", "test", "./host/..."],
    ["npm", "run", "lint"],
    ["npm", "run", "build"],
    ["npm", "test"],
    ["npm", "run", "host:build-test"],
    ["npm", "run", "test:conformance"],
];

function check(sha, dir, log) {
    const cwd = path.join(dir, "repo");
    fs.mkdirSync(cwd);
    const env = { ...process.env, CI: "true", TMPDIR: dir, GIT_TERMINAL_PROMPT: "0" };
    let phase = "checkout";
    try {
        const run = (program, ...args) => {
            fs.writeSync(log, "\n$ " + [program, ...args].join(" ") + "\n");
            execFileSync(program, args, { cwd, env, stdio: ["ignore", log, log], timeout: 1200000 });
        };
        run("git", "init", "-q");
        run("git", "fetch", "--depth=1", "--no-tags", "https://github.com/" + repo + ".git", sha);
        run("git", "checkout", "--detach", sha);
        for (const [cmd, ...args] of steps) {
            phase = [cmd, ...args].join(" ");
            run(cmd, ...args);
        }
        return ["success", "Go, lint, build, client and conformance tests passed"];
    } catch (error) {
        fs.writeSync(log, error.message + "\n");
        return ["failure", "Failed: " + phase];
    }
}

function poll() {
    const state = path.join(import.meta.dirname, "last-run");
    const last = fs.existsSync(state) ? Number(fs.readFileSync(state, "utf8")) : null;
    if (last !== null && !Number.isSafeInteger(last)) throw Error("Invalid CI cursor");
    const run = nextRun(last, page => JSON.parse(api(
        "repos/" + repo + "/actions/workflows/host.yml/runs?branch=main&event=push&per_page=10&page=" + page
    )).workflow_runs);
    if (!run) return;
    const dir = path.join(os.tmpdir(), "n2n-nexus-test");
    try {
        fs.mkdirSync(dir, { mode: 0o700 });
    } catch (error) {
        if (error.code === "EEXIST") {
            console.error("Waiting for the fixed test directory to be released:", dir);
            return;
        }
        throw error;
    }
    try {
        const sha = run.head_sha;
        report(sha, "pending", "Running on M1 Pro");
        const log = fs.openSync(path.join(import.meta.dirname, "latest.log"), "w", 0o600);
        try {
            fs.writeSync(log, sha + "\n");
            report(sha, ...check(sha, dir, log));
        } finally {
            fs.closeSync(log);
        }
        fs.writeFileSync(state + ".tmp", String(run.run_number));
        fs.renameSync(state + ".tmp", state);
        return true;
    } finally {
        fs.rmSync(dir, { recursive: true });
    }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
    while (poll()) {
        // Pick up pushes that arrived during the previous test before the Mac sleeps.
    }
}

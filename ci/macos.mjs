import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { pathToFileURL } from "node:url";

const repo = "n2ns/n2n-nexus";
const api = (...args) => execFileSync("gh", ["api", ...args], { encoding: "utf8", timeout: 60000, maxBuffer: 8388608 });

export function mainSha(read = api) {
    const { ref, object } = JSON.parse(read("repos/" + repo + "/git/ref/heads/main"));
    if (ref !== "refs/heads/main" || object?.type !== "commit" ||
        typeof object.sha !== "string" || !/^[a-f0-9]{40}$/.test(object.sha)) {
        throw Error("Expected a main branch commit");
    }
    return object.sha;
}

function report(sha, state, description) {
    api("repos/" + repo + "/statuses/" + sha, "-f", "state=" + state, "-f", "context=CI / macOS", "-f", "description=" + description, "--silent");
}

const steps = [
    ["npm", "ci"],
    ["npm", "ci", "--prefix", "adapters/chrome"],
    ["npm", "run", "build", "--prefix", "adapters/chrome"],
    ["npm", "test", "--prefix", "adapters/chrome"],
    ["go", "vet", "./..."],
    ["go", "test", "./..."],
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

function runManual() {
    const sha = mainSha();
    const dir = path.join(os.tmpdir(), "n2n-nexus-test");
    fs.mkdirSync(dir, { mode: 0o700 }); // Never reuse or remove another test's workspace.
    try {
        const log = fs.openSync(path.join(import.meta.dirname, "latest.log"), "w", 0o600);
        try {
            fs.writeSync(log, sha + "\n");
            report(sha, "pending", "Running macOS checks");
            const [state, description] = check(sha, dir, log);
            report(sha, state, description);
            if (state !== "success") process.exitCode = 1;
        } finally {
            fs.closeSync(log);
        }
    } finally {
        fs.rmSync(dir, { recursive: true });
    }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) runManual();

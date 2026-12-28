import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const script = fileURLToPath(new URL("same-code.mjs", import.meta.url));

test("a release commit holds the same code, a dependency or source change does not", (t) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "same-code-"));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    const git = (...args) => execFileSync("git", args, { cwd: dir, encoding: "utf8" }).trim();
    const write = (file, text) => {
        fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
        fs.writeFileSync(path.join(dir, file), text);
    };
    const pkg = (version, dep) => JSON.stringify({ name: "x", version, dependencies: { a: dep } }, null, 2);
    const lock = (version, dep) => JSON.stringify({ name: "x", version, packages: { "": { name: "x", version }, "node_modules/a": { version: dep } } }, null, 2);
    const commit = (message) => {
        git("add", "-A");
        git("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-q", "-m", message);
        return git("rev-parse", "HEAD");
    };
    const same = (base, head) => {
        try {
            execFileSync("node", [script, base, head], { cwd: dir, encoding: "utf8" });
            return [];
        } catch (error) {
            assert.equal(error.status, 1, error.stderr);
            return error.stdout.trim().split("\n");
        }
    };

    git("init", "-q", "-b", "main");
    write("package.json", pkg("1.0.0", "1.0.0"));
    write("package-lock.json", lock("1.0.0", "1.0.0"));
    write("src/a.ts", "1\n");
    write("CHANGELOG.md", "one\n");
    const tested = commit("code");

    write("package.json", pkg("1.0.1", "1.0.0"));
    write("package-lock.json", lock("1.0.1", "1.0.0"));
    write("CHANGELOG.md", "two\n");
    write("docs/guide.txt", "text\n");
    const release = commit("release");
    assert.deepEqual(same(tested, release), []);

    write("package-lock.json", lock("1.0.1", "1.0.1"));
    const dependency = commit("dependency");
    assert.deepEqual(same(release, dependency), ["package-lock.json"]);

    write("src/a.ts", "2\n");
    const source = commit("source");
    assert.deepEqual(same(dependency, source), ["src/a.ts"]);
    assert.deepEqual(same(tested, source), ["package-lock.json", "src/a.ts"]);
});

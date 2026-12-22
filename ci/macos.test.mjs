import test from "node:test";
import assert from "node:assert/strict";
import { nextRun } from "./macos.mjs";

const run = n => ({
    run_number: n, event: "push", head_branch: "main",
    head_repository: { full_name: "n2ns/n2n-nexus" }, head_sha: "a".repeat(40)
});

test("rejects PRs, forks and other branches even when the API returns them", () => {
    const head = run(5);
    assert.equal(nextRun(1, () => [
        { ...head, event: "pull_request" }, { ...head, event: "pull_request_target" },
        { ...head, head_branch: "feature" }, { ...head, head_repository: { full_name: "fork/n2n-nexus" } }
    ]), undefined);
});

test("bootstraps at the newest push and never repeats a processed run", () => {
    const page = () => [run(6), run(4)];
    assert.equal(nextRun(null, page).run_number, 6);
    assert.equal(nextRun(6, page), undefined);
});

test("catches up oldest first across pages and gaps from PRs", () => {
    const page = i => i === 1 ? Array.from({ length: 10 }, (_, j) => run(20 - j)) : [run(8), run(3)];
    assert.equal(nextRun(3, page).run_number, 8);
    assert.equal(nextRun(8, page).run_number, 11);
    assert.throws(() => nextRun(8, () => [{ ...run(9), head_sha: "main" }]));
});

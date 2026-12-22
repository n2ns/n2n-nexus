import test from "node:test";
import assert from "node:assert/strict";
import { mainSha } from "./macos.mjs";

const sha = "a".repeat(40);
const ref = { ref: "refs/heads/main", object: { type: "commit", sha } };

test("each manual run reads the latest main, including a rerun of the same commit", () => {
    const read = endpoint => {
        assert.equal(endpoint, "repos/n2ns/n2n-nexus/git/ref/heads/main");
        return JSON.stringify(ref);
    };
    assert.equal(mainSha(read), sha);
    assert.equal(mainSha(read), sha);
    assert.equal(mainSha(() => JSON.stringify({ ...ref, object: { type: "commit", sha: "b".repeat(40) } })), "b".repeat(40));
});

test("rejects other refs, pull requests, tags and malformed commit IDs", () => {
    for (const other of ["refs/heads/topic", "refs/pull/1/head", "refs/tags/main"]) {
        assert.throws(() => mainSha(() => JSON.stringify({ ...ref, ref: other })));
    }
    for (const object of [{ type: "tag", sha }, { type: "commit", sha: "main" }, null]) {
        assert.throws(() => mainSha(() => JSON.stringify({ ...ref, object })));
    }
});

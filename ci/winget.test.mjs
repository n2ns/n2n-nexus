import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import test from "node:test";
import { submit } from "../host/release/winget.mjs";

const upstream = "repos/microsoft/winget-pkgs";
const fork = "repos/publisher/winget-pkgs";
const branch = "n2n-nexus-host-1.2.3";
const release = {
    version: "1.2.3", url: "https://example.org/release",
    tree: [{ path: "manifest.yaml", content: "abc" }]
};

function fixture(catalog = null) {
    const writes = [];
    const responses = {
        [upstream + "/contents/manifests/n/N2NS/n2n-nexus-host"]: catalog,
        user: { login: "publisher" },
        [upstream + "/pulls?state=all&head=publisher:" + branch]: [],
        [fork]: { parent: { full_name: "microsoft/winget-pkgs" }, permissions: { push: true }, size: 100 },
        [upstream]: { default_branch: "master" },
        [fork + "/git/ref/heads/" + branch]: null,
        [upstream + "/branches/master"]: { commit: { sha: "latest", commit: { tree: { sha: "base" } } } },
        [fork + "/git/trees"]: { sha: "tree" },
        [fork + "/git/commits"]: { sha: "commit" },
        [fork + "/git/refs"]: {},
    };
    function api(endpoint, data) {
        if (data) writes.push([endpoint, data]);
        if (endpoint.startsWith("search/issues?")) return { items: [] };
        if (endpoint === upstream + "/pulls") {
            responses[upstream + "/pulls/1"] = data;
            return { number: 1, html_url: "https://example.org/pr" };
        }
        assert.ok(endpoint in responses, endpoint);
        return responses[endpoint];
    }
    return { api, responses, writes };
}

test("first submission starts at current upstream and creates a PR from the publisher fork", async () => {
    const { api, writes, responses } = fixture();
    responses[upstream + "/forks"] = {};
    let missing = true;
    const result = await submit((endpoint, ...args) => {
        if (endpoint === fork && missing) {
            missing = false;
            return null;
        }
        return api(endpoint, ...args);
    }, release, false);
    assert.match(result, /Submitted.*example.org\/pr/);
    assert.deepEqual(writes.map(([path]) => path), [
        upstream + "/forks", fork + "/git/trees", fork + "/git/commits", fork + "/git/refs", upstream + "/pulls"
    ]);
    assert.deepEqual(writes[1][1], { base_tree: "base", tree: release.tree });
    assert.deepEqual(writes[2][1].parents, ["latest"]);
    assert.deepEqual(writes[3][1], { ref: "refs/heads/" + branch, sha: "commit" });
    const pr = writes[4][1];
    assert.equal(pr.title, "New package: N2NS.n2n-nexus-host version 1.2.3");
    assert.equal(pr.head, "publisher:" + branch);
    assert.equal(pr.base, "master");
    assert.ok(pr.body.includes(release.url));
});

test("retry an update after branch creation without overwriting files", async () => {
    const { api, responses, writes } = fixture([{ name: "1.2.2" }]);
    responses[fork + "/git/ref/heads/" + branch] = { object: { sha: "saved" } };
    const file = { filename: "manifest.yaml", status: "added", sha: "different" };
    responses[fork + "/commits/saved"] = { files: [file] };
    await assert.rejects(submit(api, release, false), /branch differs/);
    assert.equal(writes.length, 0);
    file.sha = createHash("sha1").update("blob 3\0abc").digest("hex");
    await submit(api, release, false);
    assert.equal(writes.length, 1);
    assert.equal(writes[0][1].title, "Update: N2NS.n2n-nexus-host to 1.2.3");
});

test("dry run, existing version and previous PRs make no writes", async () => {
    const catalog = [];
    const { api, responses, writes } = fixture(catalog);
    assert.match(await submit(api, release, true), /Dry run/);
    catalog.push({ name: release.version });
    assert.match(await submit(api, release, false), /already/);
    catalog.pop();
    const pr = { state: "open", html_url: "https://example.org/pr" };
    responses[upstream + "/pulls?state=all&head=publisher:" + branch].push(pr);
    assert.match(await submit(api, release, false), /Existing WinGet PR/);
    pr.state = "closed";
    await assert.rejects(submit(api, release, false), /Closed without merge/);
    assert.equal(writes.length, 0);
});

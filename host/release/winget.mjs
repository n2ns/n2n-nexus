// Submit a stable Host release from the release machine's authenticated gh session.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";

const upstream = "repos/microsoft/winget-pkgs";
const id = "N2NS.n2n-nexus-host";
const dir = "manifests/n/N2NS/n2n-nexus-host";
const run = (command, ...args) => execFileSync(command, args, { encoding: "utf8", stdio: "pipe" });

function github(tmp) {
    return (endpoint, data, optional = false) => {
        const args = ["api", endpoint];
        if (data) {
            const file = join(tmp, "request.json");
            writeFileSync(file, JSON.stringify(data));
            args.push("--method", "POST", "--input", file);
        }
        try {
            return JSON.parse(run("gh", ...args));
        } catch (error) {
            if (optional && error.stderr?.includes("(HTTP 404)")) return null;
            throw error;
        }
    };
}

function manifests(api, tmp, version) {
    const tag = "host-v" + version;
    const release = api("repos/{owner}/{repo}/releases/tags/" + tag);
    if (release.draft || release.prerelease || release.tag_name !== tag) throw Error("Expected a published stable " + tag);
    const zip = join(tmp, "winget-manifests.zip");
    run("gh", "release", "download", tag, "--pattern", "winget-manifests.zip", "--output", zip);
    const asset = name => release.assets.find(a => a.name === name);
    if ("sha256:" + createHash("sha256").update(readFileSync(zip)).digest("hex") !== asset("winget-manifests.zip")?.digest)
        throw Error("WinGet archive checksum mismatch");

    const tree = ["", ".locale.en-US", ".installer"].map(suffix => {
        const name = id + suffix + ".yaml";
        const content = run("unzip", "-p", zip, "winget/" + name);
        if (!content.includes(`\nPackageIdentifier: ${id}\nPackageVersion: ${version}\n`)) throw Error("Wrong package in " + name);
        if (suffix === ".installer") {
            for (const [arch, cpu] of [["x64", "amd64"], ["arm64", "arm64"]]) {
                const archive = asset(`n2n-nexus-host_${version}_windows_${cpu}.zip`);
                if (!/^sha256:[a-f0-9]{64}$/.test(archive?.digest) ||
                    !content.includes(`- Architecture: ${arch}\n  InstallerUrl: ${archive.browser_download_url}\n  InstallerSha256: ${archive.digest.slice(7).toUpperCase()}\n`))
                    throw Error("Windows installer URL or checksum mismatch for " + arch);
            }
        }
        return { path: `${dir}/${version}/${name}`, mode: "100644", type: "blob", content };
    });
    return { version, tree, url: release.html_url };
}

async function ensureFork(api, fork) {
    let repo = api(fork, null, true);
    if (!repo) {
        api(upstream + "/forks", { default_branch_only: true });
        for (let i = 0; i < 15; i++) {
            await delay(2000);
            repo = api(fork, null, true);
            if (repo?.permissions?.push && repo.size) break;
        }
    }
    if (repo?.parent?.full_name !== "microsoft/winget-pkgs" || !repo.permissions?.push)
        throw Error("Expected a writable fork of microsoft/winget-pkgs");
}

export async function submit(api, { version, tree, url }, dryRun) {
    const catalog = api(upstream + "/contents/" + dir, null, true);
    if (catalog?.some(entry => entry.name === version)) return `${id} ${version} is already in WinGet`;

    const login = api("user").login;
    const branch = "n2n-nexus-host-" + version;
    const head = login + ":" + branch;
    const [previous] = api(upstream + "/pulls?state=all&head=" + head);
    if (previous) {
        if (previous.state !== "open" && !previous.merged_at) throw Error("Closed without merge: " + previous.html_url);
        return "Existing WinGet PR " + previous.html_url;
    }
    const query = `repo:microsoft/winget-pkgs is:pr is:open in:title "${id}" "${version}"`;
    const matches = api("search/issues?q=" + encodeURIComponent(query));
    if (matches.incomplete_results) throw Error("Incomplete WinGet PR search");
    const other = matches.items.find(pr => pr.title.includes(id) && pr.title.split(/\s+/).includes(version));
    if (other) throw Error("Check another open WinGet submission: " + other.html_url);

    const title = catalog ? `Update: ${id} to ${version}` : `New package: ${id} version ${version}`;
    if (dryRun) return "Dry run, would submit " + title;

    const fork = "repos/" + login + "/winget-pkgs";
    await ensureFork(api, fork);
    const base = api(upstream).default_branch;
    const ref = api(fork + "/git/ref/heads/" + branch, null, true);
    if (ref) {
        // A previous run may have pushed the manifests and stopped before opening the PR.
        const { files } = api(fork + "/commits/" + ref.object.sha);
        if (files.length !== tree.length || !tree.every(({ path, content }) => {
            const file = files.find(f => f.filename === path);
            const blob = createHash("sha1").update("blob " + Buffer.byteLength(content) + "\0").update(content).digest("hex");
            return file?.status === "added" && file.sha === blob;
        })) throw Error("Existing WinGet branch differs from the release: " + branch);
    } else {
        const { commit } = api(upstream + "/branches/" + base);
        const snapshot = api(fork + "/git/trees", { base_tree: commit.commit.tree.sha, tree });
        const change = api(fork + "/git/commits", { message: title, tree: snapshot.sha, parents: [commit.sha] });
        api(fork + "/git/refs", { ref: "refs/heads/" + branch, sha: change.sha });
    }
    const body = `Submit ${id} ${version} for Windows x64 and ARM64.\n\n[Host release](${url})`;
    const pr = api(upstream + "/pulls", { base, head, title, body });
    const published = api(upstream + "/pulls/" + pr.number);
    if (published.body !== body || published.title !== title) throw Error("Check published WinGet PR text: " + pr.html_url);
    return "Submitted for WinGet review " + pr.html_url;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const [version, flag] = process.argv.slice(2);
    if (!/^\d+\.\d+\.\d+$/.test(version) || process.argv.length > 4 || (flag !== undefined && flag !== "--dry-run")) {
        console.error("usage: node host/release/winget.mjs X.Y.Z [--dry-run]");
        process.exit(2);
    }
    const tmp = mkdtempSync(join(tmpdir(), "nexus-winget-"));
    try {
        const api = github(tmp);
        console.log(await submit(api, manifests(api, tmp, version), flag === "--dry-run"));
    } catch (error) {
        console.error("WinGet:", error.message);
        process.exitCode = 1;
    } finally {
        rmSync(tmp, { recursive: true, force: true });
    }
}

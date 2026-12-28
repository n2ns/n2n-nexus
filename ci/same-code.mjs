// Exit 0 when two commits hold the same code, so that the tests of one hold for the other:
// they differ only in documents and in the version number of the npm package.
// Exit 1 and name the files when anything else differs.
//
//   node ci/same-code.mjs <base> <head>
//
// The lefthook pre-push hook and the release script use it. Keep the documents equal to
// paths-ignore in .github/workflows/host.yml.
import { execFileSync } from "node:child_process";

const documents = ["docs", "assets", "skills", ".agents", "*.md", "llms.txt"];
const versioned = ["package.json", "package-lock.json"];

/** A package file as JSON text without the version number of the package itself. */
function withoutVersion(text) {
    const json = JSON.parse(text);
    delete json.version;
    if (json.packages?.[""]) delete json.packages[""].version;
    return JSON.stringify(json);
}

const git = (...args) => execFileSync("git", args, { encoding: "utf8", maxBuffer: 67108864 });

/** The files outside the documents that differ between the two commits in more than the package version. */
function changedCode(base, head) {
    const files = git("diff", "--name-only", base, head, "--", ".", ...documents.map((path) => ":!" + path)).split("\n").filter(Boolean);
    return files.filter((file) => {
        if (!versioned.includes(file)) return true;
        try {
            return withoutVersion(git("show", base + ":" + file)) !== withoutVersion(git("show", head + ":" + file));
        } catch {
            return true;
        }
    });
}

const [base, head] = process.argv.slice(2);
if (!base || !head) {
    console.error("usage: node ci/same-code.mjs <base> <head>");
    process.exit(2);
}
let files;
try {
    files = changedCode(base, head);
} catch (error) {
    console.error(error.message);
    process.exit(2);
}
if (files.length) {
    console.log(files.join("\n"));
    process.exit(1);
}

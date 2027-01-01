import fs from "node:fs";

const file = (name) => new URL(name, import.meta.url);
const read = (name) => fs.readFileSync(file(name), "utf8");
const models = JSON.parse(read("tool-source/models.json"));
const groups = ["projects", "conversations", "messages", "documents", "meetings", "tasks", "handoffs", "maintenance"];

// Inline shared models so each tool keeps an independently usable public schema.
function expandModel(_key, value) {
    const ref = value?.$ref;
    if (typeof ref !== "string" || !ref.startsWith("models.json#/")) return value;
    const model = ref.slice("models.json#/".length);
    if (!Object.hasOwn(models, model) || Object.keys(value).length !== 1) {
        throw new Error(`Invalid shared model reference: ${ref}`);
    }
    return models[model];
}

const tools = groups.flatMap((group) => JSON.parse(read(`tool-source/${group}.json`), expandModel));
const { contractVersion } = JSON.parse(read("hook.json"));
const text = JSON.stringify({ contractVersion, tools }, null, 2) + "\n";
if (process.argv.includes("--check")) {
    if (read("tools.json").replaceAll("\r\n", "\n") !== text) {
        throw new Error("contract/tools.json is stale. Run node contract/build-tools.mjs.");
    }
} else {
    fs.writeFileSync(file("tools.json"), text);
}

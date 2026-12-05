import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import { pkg } from "../config/index.js";
import { InstallError } from "./install-error.js";

/** Path segments of Node installs that are replaced on upgrade. */
export const VERSIONED_NODE_DIR = /[/\\]Cellar[/\\]|[/\\]\.nvm[/\\]versions[/\\]|[/\\]node-v\d|[/\\]fnm[/\\]|[/\\]fnm_multishells[/\\]|[/\\]\.volta[/\\]|[/\\]\.asdf[/\\]installs[/\\]/;
/** The package the MCP server command starts through npx. */
export const MCP_PACKAGE = `${pkg.name}@latest`;
/** fnm puts a per-shell symlink directory first on PATH; it is gone when the shell ends. */
const PER_SHELL_NODE_DIR = /[/\\]fnm_multishells[/\\]/;

function sameFile(a: string, b: string): boolean {
    try {
        return fs.realpathSync(a) === fs.realpathSync(b);
    } catch {
        return false;
    }
}

/**
 * The `node` on PATH when it is the running binary (its stable entry), else
 * process.execPath. Relative PATH entries and fnm's per-shell directory are
 * skipped: the commands must work from any directory and after the shell ends.
 */
export function stableNodePath(env: NodeJS.ProcessEnv = process.env): string {
    for (const dir of (env.PATH ?? "").split(path.delimiter)) {
        if (!path.isAbsolute(dir) || PER_SHELL_NODE_DIR.test(dir)) continue;
        const candidate = path.join(dir, process.platform === "win32" ? "node.exe" : "node");
        if (sameFile(candidate, process.execPath)) return candidate;
    }
    return process.execPath;
}

/**
 * What the MCP server command needs from `node`: npm's npx script, run as `"<node>" "<npx>"`, and `bin`, a folder
 * whose `node` (`node.exe`) is that Node, put first on the server's PATH. npx is the `npx` link next to the Node
 * (Unix; kept unresolved, like the Node path, when it leads to npx-cli.js) or `node_modules/npm/bin/npx-cli.js` next
 * to it (Windows), else the same next to the resolved Node, else next to the binary the Node runs (a version
 * manager's shim reports it as process.execPath).
 */
export function npxFor(node: string): { npx: string; bin: string } {
    const nearby = (file: string): string | undefined => {
        const dir = path.dirname(file);
        const candidate = process.platform === "win32" ? path.join(dir, "node_modules", "npm", "bin", "npx-cli.js") : path.join(dir, "npx");
        try {
            return fs.realpathSync(candidate).endsWith(".js") ? candidate : undefined;
        } catch {
            return undefined;
        }
    };
    const named = (file: string): boolean => /^node(\.exe)?$/i.test(path.basename(file));
    let resolved = node;
    try {
        resolved = fs.realpathSync(node);
    } catch {
        // checkNodePath / stableNodePath already made sure the Node exists
    }
    let npx = nearby(node) ?? nearby(resolved);
    let bin = [node, resolved].find(named);
    if (!npx || !bin) {
        const probe = spawnSync(node, ["-p", "process.execPath"], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
        const runs = probe.status === 0 ? probe.stdout.trim() : "";
        if (runs) {
            npx ??= nearby(runs);
            if (named(runs)) bin ??= runs;
        }
    }
    if (!npx) throw new InstallError(`npm's npx was not found next to ${node}; install with --node <path> pointing at a Node.js that includes npm.`);
    if (!bin) throw new InstallError(`No file named node runs ${node}, so the package npx starts would not find it; install with --node <path> pointing at a file named node.`);
    return { npx, bin: path.dirname(bin) };
}

type Version = [number, number, number];

function parseVersion(text: string): Version | undefined {
    const m = /^v?(\d+)\.(\d+)\.(\d+)/.exec(text.trim());
    return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : undefined;
}

const atLeast = (v: Version, min: Version) =>
    v[0] !== min[0] ? v[0] > min[0] : v[1] !== min[1] ? v[1] > min[1] : v[2] >= min[2];

/** Whether `version` satisfies the package's engines.node range (`^a.b.c` and `>=a.b.c` clauses joined by `||`). */
export function satisfiesEngines(version: string, range: string = pkg.engines.node): boolean {
    const v = parseVersion(version);
    if (!v) return false;
    return range.split("||").some((clause) => {
        const m = /^\s*(\^|>=)\s*v?(\d+\.\d+\.\d+)\s*$/.exec(clause);
        const min = m && parseVersion(m[2]);
        if (!m || !min) throw new Error(`Unsupported engines.node clause: ${clause.trim()}`);
        return atLeast(v, min) && (m[1] === ">=" || v[0] === min[0]);
    });
}

/** probeNode's result: the version a usable Node printed, or why it is not usable (`unsupported` with the version). */
type NodeProbe = { version: string; error?: undefined } | { version?: string; error: "not executable" | "directory" | "no version" | "unsupported" };

/** Run `<node> --version`: the version it printed when it is executable and satisfies engines.node, else why not. */
export function probeNode(node: string): NodeProbe {
    try {
        fs.accessSync(node, fs.constants.X_OK);
    } catch {
        return { error: "not executable" };
    }
    if (fs.statSync(node).isDirectory()) return { error: "directory" };
    const probe = spawnSync(node, ["--version"], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
    if (probe.status !== 0 || !parseVersion(probe.stdout)) return { error: "no version" };
    const version = probe.stdout.trim();
    return satisfiesEngines(version) ? { version } : { version, error: "unsupported" };
}

/** Check a `--node` path: it must exist, run, and satisfy engines.node. Returns the absolute path. */
export function checkNodePath(given: string): string {
    const node = path.resolve(given);
    const probe = probeNode(node);
    if (probe.error === "not executable") throw new InstallError(`--node ${given}: not an executable file.`);
    if (probe.error === "directory") throw new InstallError(`--node ${given}: is a directory, not the node executable.`);
    if (probe.error === "no version") throw new InstallError(`--node ${given}: "${node} --version" did not print a Node version.`);
    if (probe.error === "unsupported") throw new InstallError(`--node ${given}: Node ${probe.version} does not satisfy ${pkg.engines.node}.`);
    return node;
}

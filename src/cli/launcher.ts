/** Foreground listener for the computer that owns a project's checkout. */
import fs from "node:fs";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { configuredEndpoint, resolveEndpoint } from "../client/discovery.js";
import { NexusClient } from "../client/nexus-client.js";
import { isHookClient } from "../contract.js";
import { onPath } from "./client-command.js";
import { CLIENT_COMMANDS } from "./install.js";
import { machineInfo } from "./machine.js";
import { repositoryRoot } from "./repository.js";
import { workerEnv } from "./session-launch.js";
import { startDetachedClient } from "./stall-actions.js";

type Launch = { id: string; project: string; directories: string[]; client: string; prompt: string };

function start(job: Launch, endpoint: string): string | undefined {
    if (!/^[a-f0-9-]{36}$/.test(job.id) || job.prompt !== "Receive the Nexus task assigned to this session. Launch ID: " + job.id) return "start_failed";
    if (process.platform === "win32") return "windows_unsupported";
    if (!isHookClient(job.client) || !onPath(CLIENT_COMMANDS[job.client])) return "client_missing";
    if (!onPath("tmux")) return "tmux_missing";
    for (const dir of job.directories) {
        if (!path.isAbsolute(dir)) continue;
        const root = repositoryRoot(dir);
        if (!root || path.basename(root) !== job.project || !fs.statSync(path.join(root, ".git"), { throwIfNoEntry: false })?.isDirectory()) continue;
        const command = CLIENT_COMMANDS[job.client];
        const args = [command, job.client === "antigravity" ? "-i" : "--", job.prompt];
        const env = workerEnv();
        env.NEXUS_ENDPOINT = endpoint;
        // Experimental Code Mode needs a confirmation at each interactive startup.
        if (job.client === "claude") env.CLAUDE_CODE_EXPERIMENTAL_CODE_MODE = "0";
        startDetachedClient("nexus-phone-" + job.id, root, args, env);
        return;
    }
    return "project_missing";
}

async function listen(endpoint: string): Promise<void> {
    const { hostname, platform, environment } = machineInfo();
    const ws = new WebSocket(new NexusClient({ endpoint }).linkURL);
    let last = Date.now();
    let id = 1;
    const beat = setInterval(() => {
        if (Date.now() - last >= 45_000) ws.close();
        else if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ beat: true }));
    }, 15_000);
    try {
        await new Promise<void>(resolve => {
            ws.onclose = () => resolve();
            ws.onerror = () => ws.close();
            ws.onopen = () => ws.send(JSON.stringify({ id, launcher: { hostname, platform, environment } }));
            ws.onmessage = event => {
                last = Date.now();
                try {
                    const frame = JSON.parse(String(event.data));
                    if (frame.id === 1) {
                        if (!frame.body?.computerId) ws.close();
                        else process.stderr.write("Listening for Nexus project launches.\n");
                    }
                    if (!frame.launch) return;
                    let reason;
                    try { reason = start(frame.launch, endpoint); }
                    catch { reason = "start_failed"; }
                    if (reason) ws.send(JSON.stringify({ id: ++id, launchFailed: { id: frame.launch.id, reason } }));
                } catch { ws.close(); }
            };
        });
    } finally {
        clearInterval(beat);
    }
}

export async function runLauncher(argv: string[]): Promise<number> {
    if (argv.length && (argv.length !== 2 || argv[0] !== "--endpoint" || !argv[1])) {
        process.stderr.write("Usage: n2n-nexus launcher [--endpoint <url>]\n");
        return argv[0] === "--help" ? 0 : 2;
    }
    const configured = configuredEndpoint(argv[1]);
    for (;;) {
        try { await listen(await resolveEndpoint(configured, { fresh: true })); }
        catch { /* Rediscover the host on the next attempt. */ }
        process.stderr.write("Project launcher disconnected. Retrying in 5 seconds.\n");
        await delay(5000);
    }
}

import { spawn } from "node:child_process";
import { once } from "node:events";
import { expect, it } from "vitest";

import { HOOK_CLIENTS } from "../src/contract.js";
import { agentKit } from "./conformance/agents.js";
import { sleep, until, useHost } from "./conformance/harness.js";
import { cliEnv, ENTRY } from "./helpers/cli.js";

const host = useHost({ rateLimit: 0 });
const kit = agentKit(host);

// A real parent process invokes the built hook just like a CLI, then stays
// alive until killed. No Stop or SessionEnd can help the monitor here.
const parent = `
    const { spawnSync } = require("node:child_process");
    const [entry, client, endpoint, session] = process.argv.slice(1);
    const args = [entry, "hook", client];
    let event = { hook_event_name: "UserPromptSubmit", session_id: session };
    if (client === "antigravity") {
        args.push("PreInvocation");
        event = { conversationId: session, invocationNum: 0 };
    }
    if (client === "pi") args.push("--client-pid", String(process.pid));
    if (client === "claude") process.env.CLAUDE_PID = String(process.pid);
    const hook = spawnSync(process.execPath, [...args, "--endpoint", endpoint], {
        input: JSON.stringify(event), encoding: "utf8", timeout: 12000
    });
    if (hook.status !== 0 || hook.stderr || hook.stdout.includes("nexusMonitor")) process.exit(1);
    console.log("ready");
    setTimeout(() => {}, 20000);
`;

// Not Mr Six: a task of its worker has no process monitor (the host takes a pulse of that client for its
// program, which listens), so a task whose Mr Six was killed expires like any session without one.
it.each(HOOK_CLIENTS.filter((client) => client !== "mr-six"))("reclaims a killed %s process during a turn", async client => {
    const session = "monitor-" + client;
    const id = client + ":" + session;
    const child = spawn(process.execPath, ["-e", parent, ENTRY, client, "http://127.0.0.1:" + host.port, session], {
        env: cliEnv({ CODEX_HOME: host.root }), stdio: ["ignore", "pipe", "ignore"]
    });
    const exited = once(child, "exit");
    try {
        const ready = await Promise.race([once(child.stdout, "data"), exited]);
        expect(String(ready[0]).trim()).toBe("ready");
        await sleep(300);
        expect(await kit.status(id)).toBe("working");
    } finally {
        child.kill("SIGKILL");
        await exited;
    }
    await until(async () => {
        await sleep(100);
        return await kit.status(id) === "offline";
    }, 8000);
}, 30000);

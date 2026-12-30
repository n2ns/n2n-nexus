// The pi extension against a host of before 0.24, which forgets what waited when the user stopped
// a run: its background wait would hand that over at once and begin the turn the user just ended.
import { afterAll, beforeAll, expect, it } from "vitest";
import type http from "node:http";
import { until } from "./conformance/harness.js";
import type { Host } from "./conformance/harness.js";
import { listen } from "./helpers/http.js";
import { ctxOf, piKit } from "./helpers/pi.js";

const host = { port: 0 } as Host;
const events: string[] = [];
const waits: http.ServerResponse[] = [];
let server: http.Server;
beforeAll(async () => {
    const fake = await listen((req, res) => {
        let raw = "";
        req.on("data", (chunk) => { raw += chunk; });
        req.on("end", () => {
            const event = JSON.parse(raw).input.hook_event_name as string;
            events.push(event);
            if (event === "BackgroundWait") return void waits.push(res);
            for (const wait of waits.splice(0)) wait.end('{"output":null}');
            res.end('{"output":null}');
        });
    });
    server = fake.server;
    host.port = Number(new URL(fake.endpoint).port);
});
const { started, hooks } = piKit(host, async () => { }, "pi-old-host");
afterAll(() => { server.close(); });

it("opens no wait after the user stopped a run, as an older host would wake pi at once", async () => {
    const pi = await started("old");
    await until(() => waits.length === 1);
    await pi.emit("before_agent_start", { messageType: "user", prompt: "hi" }, ctxOf("old"));
    await until(() => hooks.waiting() === 0);
    await pi.emit("agent_settled", { aborted: true }, ctxOf("old"));
    await until(() => events.at(-1) === "Interrupt" && hooks.runningHooks() === 0);
    await new Promise((resolve) => setTimeout(resolve, 1000));
    expect(hooks.waiting()).toBe(0);
    expect(events.filter((e) => e === "BackgroundWait")).toHaveLength(1);
});

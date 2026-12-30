// What a phone does over its connection to the Host, for lab-host. Usage:
//   link.mjs say <session ID> <text>          send a sentence, print the message ID and the turn it leads to
//   link.mjs approvals                        print what waits for an approval, until it is stopped
//   link.mjs approve <ID|last> <JSON>         answer one, for example {"allow":true}
// Through a relay when NEXUS_LAB_RELAY is its address; the pairing link then comes from standard input.
import { randomUUID } from "node:crypto";
import fs from "node:fs";

const [action, target, text] = process.argv.slice(2);
const relay = process.env.NEXUS_LAB_RELAY;
let ws;
if (relay) {
    const pairing = new URL(fs.readFileSync(0, "utf8").trim()).searchParams;
    if (!pairing.get("token")) throw new Error("The pairing link has no token: the Host is not connected to a relay");
    ws = new WebSocket(`${relay}/api/link?host=${encodeURIComponent(pairing.get("id"))}`, { headers: { Authorization: `Bearer ${pairing.get("token")}` } });
} else {
    ws = new WebSocket(`ws://${process.env.NEXUS_LAB_HOST}/api/link`);
}
const at = () => new Date().toTimeString().slice(0, 8);
const pending = new Map();
let id = 0, onTurn = () => {}, onApproval = () => {};
const ask = async (body) => {
    const answer = await new Promise((done) => { pending.set(++id, done); ws.send(JSON.stringify({ id, ...body })); });
    if (answer.status !== 200) throw new Error(`${answer.status} ${JSON.stringify(answer.body)}`);
    return answer.body;
};
ws.onmessage = ({ data }) => {
    const frame = JSON.parse(data);
    if (frame.id !== undefined) pending.get(frame.id)?.(frame);
    else if (frame.turnDelta) onTurn(frame.turnDelta);
    else if (frame.approvalDelta) onApproval(frame.approvalDelta);
};
await new Promise((ok, no) => { ws.onopen = ok; ws.onerror = () => no(new Error("Cannot connect")); });
ws.onclose = () => { console.log("The connection was closed"); process.exit(1); };
setInterval(() => ws.send('{"beat":true}'), 15000);

if (action === "say") {
    const caller = { client: "sixer", sessionId: `lab-${randomUUID().slice(0, 8)}` };
    const machine = { hostname: "lab-phone", platform: "linux", environment: "", utcOffset: -new Date().getTimezoneOffset() };
    const hook = (input) => ask({ hook: { client: caller.client, input: { session_id: caller.sessionId, machine, ...input } } });
    await hook({ hook_event_name: "SessionStart", source: "startup" });
    try {
        const turn = new Promise((done) => { onTurn = (delta) => { if (delta.turn?.session === target) done(delta.turn); }; });
        await ask({ watchTurns: {} });
        const sent = await ask({ call: { tool: "send", args: { to: target, text, expectsReply: false, requestId: randomUUID() }, caller } });
        console.log(at(), "sent", JSON.stringify(sent));
        const ended = await Promise.race([turn, new Promise((done) => setTimeout(done, 150000))]);
        console.log(at(), ended ? `turn ${JSON.stringify(ended)}` : "no turn within 150 seconds: look at the window of the session");
        if (!ended) process.exitCode = 1;
    } finally {
        await hook({ hook_event_name: "SessionEnd" });
    }
} else if (action === "approvals") {
    onApproval = (delta) => console.log(at(), JSON.stringify(delta));
    console.log(at(), "now", JSON.stringify((await ask({ watchApprovals: {} })).approvals));
    await new Promise(() => {});
} else if (action === "approve") {
    const { approvals } = await ask({ watchApprovals: {} });
    const approval = target === "last" ? approvals.at(-1)?.id : target;
    if (!approval) throw new Error("Nothing waits for an approval");
    console.log(at(), JSON.stringify(await ask({ approve: { approval, ...JSON.parse(text) } })));
}
process.exit();

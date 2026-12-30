/**
 * `n2n-nexus discover`: list the hosts that answer in the network and choose the
 * one that `--endpoint discover` stands for (client/discovery.ts).
 */
import { createInterface } from "node:readline/promises";

import { type FoundHost, type HostChoice, chooseHost, chosenHost, findHosts } from "../client/discovery.js";

const say = (text: string) => process.stdout.write(text + "\n");
const called = ({ name, endpoint }: HostChoice) => `${name || "(no name)"} at ${endpoint}`;

function choose(host: HostChoice): number {
    chooseHost(host);
    say(`Chosen: ${called(host)}. Clients installed with "--endpoint discover" on this computer use this host only.`);
    return 0;
}

function list(hosts: FoundHost[], chosen: HostChoice | null): void {
    say(hosts.length > 0 ? "Hosts that answer in this network:" : "No n2n-nexus-host answers in this network. Turn on LAN access where it runs (tray: Allow LAN access) and allow its TCP and UDP port in the firewall there.");
    hosts.forEach((host, i) => {
        const notes = [host.version, host.local && "this computer", host.id ? `ID ${host.id}` : "too old to be chosen: upgrade it", host.id && host.id === chosen?.id && "chosen now"].filter(Boolean);
        say(`  ${i + 1}. ${called(host)} (${notes.join(", ")})`);
    });
    if (chosen && !hosts.some((host) => host.id === chosen.id)) say(`The host chosen now does not answer: ${called(chosen)} (ID ${chosen.id})`);
}

/** The line the user types, or "" when there is none. */
async function ask(question: string): Promise<string> {
    const terminal = createInterface({ input: process.stdin, output: process.stdout });
    try {
        return await Promise.race([terminal.question(question), new Promise<string>((resolve) => terminal.once("close", () => resolve("")))]);
    } finally {
        terminal.close();
    }
}

/** `n2n-nexus discover [<ID or name>]`; resolves to the exit code. Without a terminal and without an argument it only lists. */
export async function runDiscover(argv: string[]): Promise<number> {
    const wanted = argv[0];
    if (argv.length > 1 || wanted?.startsWith("-")) {
        process.stderr.write("Usage: n2n-nexus discover [<host ID or name>]\n");
        return 2;
    }
    const hosts = await findHosts();
    if (wanted !== undefined) {
        const matches = hosts.filter((host) => host.id && (host.id === wanted || host.name === wanted));
        if (matches.length === 1) return choose(matches[0]);
        process.stderr.write(matches.length > 1 ? `Several hosts are called "${wanted}": give the ID.\n` : `No host "${wanted}" that can be chosen answers.\n`);
        list(hosts, chosenHost());
        return 1;
    }
    list(hosts, chosenHost());
    if (!hosts.some((host) => host.id)) return 1;
    if (!process.stdin.isTTY || !process.stdout.isTTY) {
        say("Choose one with: n2n-nexus discover <ID or name>");
        return 0;
    }
    for (;;) {
        const answer = (await ask("Number of the host to use (Enter: leave it as it is): ")).trim();
        if (!answer) return chosenHost() ? 0 : 1;
        const host = hosts[Number(answer) - 1];
        if (host?.id) return choose(host);
    }
}

/** For `install --endpoint discover`: true once a host is chosen. */
export async function ensureChosen(): Promise<boolean> {
    const chosen = chosenHost();
    if (chosen) {
        say(`Uses the host chosen on this computer: ${called(chosen)}. Choose another one with: n2n-nexus discover`);
        return true;
    }
    await runDiscover([]);
    if (chosenHost()) return true;
    process.stderr.write("Nothing was installed: --endpoint discover needs a chosen host.\n");
    return false;
}

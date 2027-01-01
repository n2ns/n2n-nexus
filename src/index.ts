#!/usr/bin/env node
import { DEFAULT_DISCOVERY_PORT, LOCAL_ENDPOINT } from "./client/discovery.js";
import { pkg } from "./config/index.js";
import { HOST_RELEASES_URL } from "./contract.js";

const command = process.argv[2] || "mcp";

if (command === "--version" || command === "-v") {
    process.stdout.write(pkg.version + "\n");
    process.exit(0);
}

if (command === "--help" || command === "-h") {
    process.stdout.write(`
n2n-nexus v${pkg.version} — Multi-AI assistant coordination hub

USAGE:
  n2n-nexus mcp      Start the MCP proxy (launched by IDE automatically)
  n2n-nexus install <claude|codex|pi|antigravity> [--endpoint <url>] [--node <path>]
                     Register the hooks and the MCP server with Claude Code, Codex, pi or
                     Google Antigravity (agy)
  n2n-nexus uninstall <claude|codex|pi|antigravity>
                     Remove the hooks and the MCP server installed by install
  n2n-nexus discover [<host ID or name>]
                     List the hosts that answer on the LAN and choose the one that
                     "--endpoint discover" uses
  n2n-nexus update    Upgrade the installed client and host on this machine
  n2n-nexus auto-update check|run|on|off|status
                     Check for or install a global client update, or manage session-start updates (on by default)
  n2n-nexus doctor [claude|codex|pi|antigravity]
                     Check that the Node path and entry script in the installed hooks and
                     the Node path and npx in the MCP command exist and run, and that the
                     host answers with the same contract version; exit 1 and say how to
                     fix them when not. Also reports the last client update failure.
  n2n-nexus launcher [--endpoint <url>]  Accept project launches on this computer
  n2n-nexus launch --repo <path> --base <branch> --client <claude|codex|pi|antigravity>
                   --task <taskId> --prompt <text>
                     Start a worker conversation for a task in its own git worktree (branch
                     wt/<name>, named from the task's title) and tmux server; print its session id
  n2n-nexus end --name <name> [--discard]
                     End a launched worker and remove its worktree and branch; refused while the
                     branch is unmerged or the worktree has changes, unless --discard (which lists them)
  n2n-nexus hook <claude|codex|pi> [--endpoint <url>] [--wait]
  n2n-nexus hook claude --wake
  n2n-nexus hook antigravity <Event>|--wait [--endpoint <url>]
                     Forward a client hook event to the host (run by the hooks)

The host is a separate program, n2n-nexus-host:
  ${HOST_RELEASES_URL}

OPTIONS:
  --id <id>          Instance ID for MCP proxy (default: mcp-<hostname>-<cwd hash>-<IDE name>)
  --endpoint <url>   Host URL for hook (default: NEXUS_ENDPOINT, then ${LOCAL_ENDPOINT}),
                     or "discover" for the host on the LAN chosen with n2n-nexus discover;
                     install writes it into the hook and MCP commands
  --node <path>      Node executable written into the hook and MCP commands by install
                     (default: the node on PATH when it is the running one, else its real path)
  --version, -v      Show version
  --help, -h         Show this help

ENVIRONMENT:
  NEXUS_ENDPOINT     Host URL for MCP proxy, hook and doctor (default: ${LOCAL_ENDPOINT}), or "discover"
  NEXUS_DISCOVERY_PORT  UDP port of LAN discovery (default: ${DEFAULT_DISCOVERY_PORT})
  NEXUS_INSTANCE_ID  Override --id for MCP proxy
`);
    process.exit(0);
}

async function main() {
    if (command === "hook") {
        const { runHook } = await import("./cli/hook.js");
        process.exit(await runHook(process.argv.slice(3)));
    }

    if (command === "install" || command === "uninstall") {
        const { runInstallCommand } = await import("./cli/install.js");
        process.exit(await runInstallCommand(command, process.argv.slice(3)));
    }

    if (command === "discover") {
        const { runDiscover } = await import("./cli/discover.js");
        process.exit(await runDiscover(process.argv.slice(3)));
    }

    if (command === "update") {
        const { runUpdate } = await import("./cli/update.js");
        process.exit(await runUpdate(process.argv.slice(3)));
    }

    if (command === "auto-update") {
        const [action, ...extra] = process.argv.slice(3);
        if (extra.length === 0) {
            if (action === "on" || action === "off") {
                const { setClientStartupUpdates } = await import("./cli/startup-update.js");
                await setClientStartupUpdates(action);
                return;
            }
            if (action === "check" || action === "status" || action === "run" || action === "startup") {
                if (action === "startup" && !(await import("./cli/startup-update.js")).shouldCheckClient()) return;
                const { checkGlobalClient, updateGlobalClient, UpdateFailure, NotGlobalClientError } = await import("./cli/auto-update.js");
                try {
                    if (action === "check" || action === "status") checkGlobalClient(action);
                    else await updateGlobalClient();
                } catch (error) {
                    if (!(error instanceof UpdateFailure || error instanceof NotGlobalClientError)) throw error;
                    console.error("[n2n-nexus] Client update failed:", error.message);
                    process.exitCode = 1;
                }
                return;
            }
        }
        process.stderr.write("Usage: n2n-nexus auto-update check|run|on|off|status\n");
        process.exit(2);
    }

    if (command === "doctor") {
        const { runDoctor } = await import("./cli/doctor.js");
        process.exit(await runDoctor(process.argv.slice(3)));
    }

    if (command === "launcher") {
        const { runLauncher } = await import("./cli/launcher.js");
        process.exitCode = await runLauncher(process.argv.slice(3));
        return;
    }

    if (command === "launch") {
        const { runLaunch } = await import("./cli/session-launch.js");
        // Not process.exit: a long output to a slow pipe must be written out first.
        process.exitCode = await runLaunch(process.argv.slice(3));
        return;
    }

    if (command === "end") {
        const { runEnd } = await import("./cli/session-launch.js");
        process.exitCode = await runEnd(process.argv.slice(3));
        return;
    }

    // Default: mcp
    const { NexusServer } = await import("./server/nexus.js");
    const server = new NexusServer();
    await server.run();
}

main().catch(err => {
    console.error("[n2n-nexus] Fatal error:", err);
    process.exit(1);
});

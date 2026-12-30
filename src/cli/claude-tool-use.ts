/**
 * Local short-lived cache of Claude Code's PreToolUse binding for our own MCP tools.
 *
 * Written only when PreToolUse could not reach the host (unreachable, timed out, or
 * skipped after a recent silence), so normal tool calls do no local disk I/O. Once
 * the host comes back, the MCP adapter replays the saved payload so the retrying
 * tool call still identifies its Claude conversation.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const TOOL_USE_TTL_MS = 10 * 60_000;
const toolUseDir = () => path.join(os.homedir(), ".local/state/n2n-nexus/claude-tool-use");

function bindingFile(toolUseId: unknown): string | undefined {
    return typeof toolUseId === "string" && /^[A-Za-z0-9_-]+$/.test(toolUseId)
        ? path.join(toolUseDir(), `${toolUseId}.json`)
        : undefined;
}

/** Save the minimal PreToolUse hook payload for an n2n-nexus MCP call, best-effort. */
export function saveClaudeToolUse(input: Record<string, unknown>): void {
    const file = bindingFile(input.tool_use_id);
    if (!file || input.hook_event_name !== "PreToolUse" || typeof input.session_id !== "string" || !input.session_id) return;
    const payload: Record<string, unknown> = {
        hook_event_name: "PreToolUse",
        session_id: input.session_id,
        tool_name: input.tool_name,
        tool_use_id: input.tool_use_id,
        machine: input.machine
    };
    if (typeof input.agent_id === "string" && input.agent_id) payload.agent_id = input.agent_id;
    if (typeof input.cwd === "string" && input.cwd) payload.cwd = input.cwd;
    try {
        const dir = path.dirname(file);
        fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
        fs.writeFileSync(file, JSON.stringify(payload), { mode: 0o600 });
        // Prune expired entries opportunistically so old tool_use_ids never accumulate.
        const cutoff = Date.now() - TOOL_USE_TTL_MS;
        for (const name of fs.readdirSync(dir)) {
            if (!name.endsWith(".json")) continue;
            const entry = path.join(dir, name);
            try {
                if (fs.statSync(entry).mtimeMs < cutoff) fs.rmSync(entry, { force: true });
            } catch { /* ignore concurrent removal */ }
        }
    } catch { /* never let local state I/O break a hook */ }
}

/** Load a still-fresh saved PreToolUse payload for `toolUseId`, or undefined when absent/expired. */
export function loadClaudeToolUse(toolUseId: string): Record<string, unknown> | undefined {
    const file = bindingFile(toolUseId);
    if (!file) return undefined;
    try {
        const stat = fs.statSync(file);
        if (Date.now() - stat.mtimeMs > TOOL_USE_TTL_MS) {
            fs.rmSync(file, { force: true });
            return undefined;
        }
        const parsed: unknown = JSON.parse(fs.readFileSync(file, "utf8"));
        return typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)
            ? parsed as Record<string, unknown>
            : undefined;
    } catch {
        return undefined;
    }
}

/** Remove the saved PreToolUse payload once the tool call finishes. */
export function removeClaudeToolUse(toolUseId: string): void {
    const file = bindingFile(toolUseId);
    if (!file) return;
    try { fs.rmSync(file, { force: true }); } catch { /* ignore */ }
}

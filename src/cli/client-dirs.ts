/**
 * Where Claude Code, Codex, pi, Antigravity and Mr Six keep their configuration. Node built-ins only:
 * the hook command uses this to read a Codex conversation's title.
 */
import os from "node:os";
import path from "node:path";

/** Claude Code's settings.json and CLAUDE.md: CLAUDE_CONFIG_DIR, else ~/.claude. */
export const claudeConfigDir = (): string => process.env.CLAUDE_CONFIG_DIR || path.join(os.homedir(), ".claude");

/** Claude Code's .claude.json (user-scope MCP servers): CLAUDE_CONFIG_DIR, else the home directory itself. */
export const claudeJsonDir = (): string => process.env.CLAUDE_CONFIG_DIR || os.homedir();

/** Codex's hooks.json, config.toml, user instructions and state databases: CODEX_HOME, else ~/.codex. */
export const codexHome = (): string => process.env.CODEX_HOME || path.join(os.homedir(), ".codex");

/** pi's agent directory (extensions, mcp.json, settings.json, user instructions): PI_CODING_AGENT_DIR, else ~/.pi/agent. */
export const piAgentDir = (): string => process.env.PI_CODING_AGENT_DIR || path.join(os.homedir(), ".pi", "agent");

/** Antigravity's configuration (config/ for the IDE and the CLI, antigravity-cli/ for the CLI's own settings): ~/.gemini. */
export const geminiDir = (): string => path.join(os.homedir(), ".gemini");

/**
 * Mr Six's hooks.json and mcp.json, which lie beside its settings file: the directory of the file MR_SIX_CONFIG names,
 * else `mr-six` in the system's configuration directory (%APPDATA% on Windows, ~/Library/Application Support on macOS,
 * elsewhere XDG_CONFIG_HOME when it is an absolute path, else ~/.config).
 */
export function mrSixConfigDir(): string {
    const settings = process.env.MR_SIX_CONFIG;
    if (settings) return path.dirname(path.resolve(settings));
    if (process.platform === "win32") return path.join(process.env.APPDATA || path.join(os.homedir(), "AppData", "Roaming"), "mr-six");
    if (process.platform === "darwin") return path.join(os.homedir(), "Library", "Application Support", "mr-six");
    const xdg = process.env.XDG_CONFIG_HOME;
    return path.join(xdg && path.isAbsolute(xdg) ? xdg : path.join(os.homedir(), ".config"), "mr-six");
}

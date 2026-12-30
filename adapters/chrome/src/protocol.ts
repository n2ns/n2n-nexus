// What the page script and the background worker send each other over a port,
// and what the worker and the host send each other over /api/link.

/** One request to the host (host/internal/api/link.go). */
export type Ask =
    | { hook: { client: "web"; input: HookInput } }
    | { call: { tool: string; args: unknown; caller: { client: "web"; sessionId: string }; confirm?: true } }
    | { tools: true };
export type HookInput = { hook_event_name: string; session_id: string } & Record<string, unknown>;

export type Answer = { status: number; body: { output?: HookOutput; result?: unknown; tools?: ToolDefinition[]; error?: string } };
export type HookOutput = {
    hookSpecificOutput?: { additionalContext: string };
    wake?: string; dispatchId?: string; messageIds?: string[] | null; noticeIds?: number[] | null;
    /** The messages of the wake; cut: `wake` does not show it whole. A host up to 0.23.0 gives none. */
    messages?: { id: string; cut: boolean }[] | null;
    meetings?: { messages: { id: string; cut: boolean }[] }[] | null;
    timeout?: boolean; offline?: boolean;
} | null;
export type ToolDefinition = { name: string; description: string; inputSchema: unknown };

/** off: not connected; armed: connects at the first message; on; waiting: a message waits for the input box; stuck: the user has to look. */
export type State = "off" | "armed" | "on" | "waiting" | "stuck";

export type FromPage =
    | { id: number; ask: Ask }
    /** This page speaks for the session, or no longer does. */
    | { own: string | null; ended?: boolean }
    | { state: State; note: string }
    /** Answer with { timer } after so long: a page in the background has slow timers. */
    | { timer: number; ms: number };

export type ToPage =
    | { id: number; answer: Answer }
    | { link: boolean }
    /** Another tab speaks for the session. */
    | { refused: string }
    | { toggle: true }
    | { tick: true }
    | { timer: number };

export type Settings = { host: string; computer: string };
export const DEFAULT_SETTINGS: Settings = { host: "127.0.0.1:5688", computer: "" };

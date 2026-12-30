// The tool calls a model writes in its answer: fenced code blocks of the language "nexus".

export type Call = { tool: string; args: Record<string, unknown>; answer: boolean };

/** Tools that return nothing the model needs when they succeed: no new turn for them. */
export const QUIET = new Set(["send", "reply", "broadcast", "assign_task", "report_task", "set_profile", "go_offline"]);

/** Tools whose messages count as read only once they are typed. */
export const CONFIRMED = new Set(["read", "read_messages", "send_message", "stance"]);

/** The argument that "answer": true fills with the whole answer. */
const ANSWER_ARGUMENT: Record<string, string> = { send: "text", reply: "text", broadcast: "text", assign_task: "brief" };

export function parseCall(text: string): Call | { error: string } {
    let value: unknown;
    try {
        value = JSON.parse(text);
    } catch (e) {
        return { error: `The nexus block is not valid JSON (${(e as Error).message}). It holds one JSON object; line breaks inside a string are written as \\n.` };
    }
    const call = value as { tool?: unknown; args?: unknown; answer?: unknown } | null;
    if (!call || typeof call !== "object" || typeof call.tool !== "string") return { error: 'A nexus block holds one object: {"tool": "<name>", "args": {…}}.' };
    if (call.args !== undefined && (call.args === null || typeof call.args !== "object" || Array.isArray(call.args))) return { error: `${call.tool}: args must be an object.` };
    // Models also write it beside args.
    const { answer = call.answer, ...args } = (call.args ?? {}) as Record<string, unknown>;
    if (answer === true && !ANSWER_ARGUMENT[call.tool]) return { error: `${call.tool} does not take "answer": true; only ${Object.keys(ANSWER_ARGUMENT).join(", ")} do.` };
    return { tool: call.tool, args, answer: answer === true };
}

export const withAnswer = (call: Call, answer: string): Record<string, unknown> =>
    call.answer ? { ...call.args, [ANSWER_ARGUMENT[call.tool]]: answer } : call.args;

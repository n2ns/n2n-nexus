/**
 * What a conversation asks its user, for the phone: Claude Code's permission
 * requests, plans and questions, which its PermissionRequest hook answers, and
 * the questions of Codex, which are answered with a message. The fields are
 * those of `schemas.approval` in contract/hook.json.
 */

import { basename } from "node:path";
import { MCP_SERVER_NAME } from "../contract.js";

/** The Codex tool that asks and goes on without the answer. */
export const CODEX_QUESTION_TOOL = "request_user_input_async";

type Fields = Record<string, unknown>;
type Question = { question: string; header: string; options: Array<{ label: string; description: string }>; multiSelect: boolean };

const isFields = (value: unknown): value is Fields => typeof value === "object" && value !== null && !Array.isArray(value);
const text = (value: unknown): string => typeof value === "string" ? value : "";

/** The questions of a tool call. Codex has the question in `title`, and only labels as options. */
function questionsOf(input: Fields): Question[] {
    if (!Array.isArray(input.questions)) return [];
    return input.questions.filter(isFields).map((q) => ({
        question: text(q.question) || text(q.title),
        header: text(q.header),
        options: (Array.isArray(q.options) ? q.options as unknown[] : []).map((option) => isFields(option)
            ? { label: text(option.label), description: text(option.description) }
            : { label: text(option), description: "" }),
        multiSelect: q.multiSelect === true
    }));
}

function approvalOf(kind: "permission" | "plan" | "question", via: "approve" | "say", tool: string, input: Fields): Fields {
    return { kind, via, tool, input, truncated: false, ...(kind === "question" ? { questions: questionsOf(input) } : {}) };
}

/** What a PermissionRequest of Claude Code asks; undefined where nobody is there to be asked (claude -p). */
export function claudeApproval(stdin: Fields): Fields | undefined {
    if (stdin.hook_event_name !== "PermissionRequest" || typeof stdin.tool_name !== "string" || !stdin.tool_name) return undefined;
    if (process.env.CLAUDE_CODE_SESSION_ATTENDED === "0") return undefined;
    const kind = stdin.tool_name === "AskUserQuestion" ? "question" : stdin.tool_name === "ExitPlanMode" ? "plan" : "permission";
    const input = isFields(stdin.tool_input) ? stdin.tool_input : {};
    if (stdin.tool_name === `mcp__${MCP_SERVER_NAME}__send_file` && typeof input.path === "string") {
        // Only the approval display changes. The local file and the binding digest use the full path.
        return approvalOf(kind, "approve", stdin.tool_name, { ...input, path: basename(input.path) });
    }
    return approvalOf(kind, "approve", stdin.tool_name, input);
}

/** What the PermissionRequest hook prints for the answer the host gave; "" leaves it to the dialog. */
export function claudeDecision(answer: unknown, stdin: Fields): string {
    if (!isFields(answer) || typeof answer.allow !== "boolean") return "";
    // Claude Code keeps the dialog of a plan or a question open unless the decision has its input.
    const asks = stdin.tool_name === "ExitPlanMode" || stdin.tool_name === "AskUserQuestion";
    const decision = !answer.allow ? { behavior: "deny", message: text(answer.message) }
        : asks ? { behavior: "allow", updatedInput: { ...(isFields(stdin.tool_input) ? stdin.tool_input : {}), ...(isFields(answer.answers) ? { answers: answer.answers } : {}) } }
            : { behavior: "allow" };
    return JSON.stringify({ hookSpecificOutput: { hookEventName: "PermissionRequest", decision } }) + "\n";
}

/** What a Codex tool call asks the user. */
export function codexApproval(stdin: Fields): Fields | undefined {
    if (stdin.hook_event_name !== "PreToolUse" || stdin.tool_name !== CODEX_QUESTION_TOOL || !isFields(stdin.tool_input)) return undefined;
    const approval = approvalOf("question", "say", CODEX_QUESTION_TOOL, stdin.tool_input);
    return (approval.questions as Question[]).length > 0 ? approval : undefined;
}

/**
 * The questions that a Codex prompt answers. Codex sends an answer given at the
 * computer as a prompt with a JSON array in a tag; the `questionItemId` of each
 * is JSON again: the tool, the tool_use_id of the call and the question's number.
 */
export function codexAnswered(prompt: unknown): Array<{ tool_use_id: string; question: number }> {
    const answered: Array<{ tool_use_id: string; question: number }> = [];
    if (typeof prompt !== "string") return answered;
    for (const [, body] of prompt.matchAll(/<send_user_message_question_reply>([\s\S]*?)<\/send_user_message_question_reply>/g)) {
        try {
            for (const { questionItemId } of JSON.parse(body) as Array<{ questionItemId: string }>) {
                const [tool, tool_use_id, question] = JSON.parse(questionItemId) as [string, string, number];
                if (tool === CODEX_QUESTION_TOOL) answered.push({ tool_use_id, question });
            }
        } catch { /* a form this version does not know: the question stays open on the phone */ }
    }
    return answered;
}

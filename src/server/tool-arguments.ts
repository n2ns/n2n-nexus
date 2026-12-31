import { randomUUID } from "node:crypto";
import { basename, isAbsolute } from "node:path";
import type { Tool } from "@modelcontextprotocol/server";
import type { Caller } from "../contract.js";
import type { NexusClient } from "../client/nexus-client.js";

/** These calls can start while disconnected. File publication first needs a verified upload. */
const RESEND_TOOLS = new Set(["send", "reply", "broadcast", "create_task", "assign_task", "report_task"]);
export function canStartOffline(name: string): boolean {
    return RESEND_TOOLS.has(name);
}

export type PreparedCall = {
    args: unknown;
    retry: "none" | "beforeConnect" | "deduplicated";
    requestId?: string;
    attachmentId?: string;
    signal?: AbortSignal;
    /** A create_task with a caller the host could not resolve must omit our generated ID. */
    anonymousArgs?: Record<string, unknown>;
};

const isPlainObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

/** Only this adapter sees the local path. Direct clients upload bytes and pass an attachment ID. */
export function mcpTool(tool: Tool): Tool {
    if (tool.name !== "send_file") return tool;
    return {
        ...tool,
        inputSchema: {
            type: "object",
            properties: {
                path: { type: "string", description: "Absolute path of the file on this computer." },
                text: tool.inputSchema.properties!.text,
                retryAttachmentId: {
                    type: "string", format: "uuid",
                    description: "Only for an unconfirmed send. Reuse the ID from the error to publish the same upload."
                }
            },
            required: ["path"]
        }
    };
}

/** Prepare one stable payload for every attempt, including after a host restart. */
export function prepareArguments(name: string, args: unknown, caller: Caller | undefined): PreparedCall {
    if (!RESEND_TOOLS.has(name)) return { args, retry: "none" };
    if (!isPlainObject(args)) return { args, retry: "beforeConnect" };
    if (typeof args.requestId === "string" && args.requestId.length > 0) {
        return { args, retry: "deduplicated", requestId: args.requestId };
    }
    // The host recognises a repeated assignment by its taskId.
    if (name === "assign_task" && typeof args.taskId === "string" && args.taskId.length > 0) {
        return { args, retry: "deduplicated" };
    }
    if (name === "create_task" && !caller) return { args, retry: "beforeConnect" };
    const requestId = randomUUID();
    return {
        args: { ...args, requestId }, retry: "deduplicated", requestId,
        anonymousArgs: name === "create_task" ? args : undefined
    };
}

/** Upload once. A retry of publication needs only the original receipt. */
export async function prepareFile(client: NexusClient, args: unknown, signal: AbortSignal): Promise<PreparedCall> {
    if (!isPlainObject(args) || typeof args.path !== "string" || !isAbsolute(args.path)) throw new Error("Provide an absolute file path.");
    if (args.text !== undefined && (typeof args.text !== "string" || [...args.text].length > 2000)) {
        throw new Error("The caption must be a string of at most 2000 characters.");
    }
    // A timestamp in a Mac or Linux file name can include colons.
    const filename = basename(args.path).replace(/[\\:]/g, "_");
    if (!filename.trim() || filename === "." || filename === ".." || /\p{Cc}/u.test(filename) || [...filename].length > 255) {
        throw new Error("Choose a file with a nonempty name of at most 255 characters and no control characters.");
    }
    if (args.retryAttachmentId !== undefined &&
        (typeof args.retryAttachmentId !== "string" || !/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/.test(args.retryAttachmentId))) {
        throw new Error("Use the retryAttachmentId returned by the unconfirmed send.");
    }
    const attachmentId = args.retryAttachmentId ?? await client.uploadAttachment(args.path, signal);
    return {
        args: { attachmentId, filename, text: args.text }, retry: "deduplicated", signal, attachmentId
    };
}

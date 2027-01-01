/** The local pictures that the last answer of a turn links to: uploaded with its Stop, since a phone cannot open a path of this machine. */
import { stat } from "node:fs/promises";
import { homedir } from "node:os";
import { basename, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { resolveEndpoint } from "../client/discovery.js";
import { NexusClient } from "../client/nexus-client.js";
import { note } from "./hook-io.js";

export type TurnImage = { name: string; filename: string; attachmentId?: string };

/** The Host keeps this many unpublished uploads (maxUploads in store.go). */
const MAX_IMAGES = 8;
const MAX_IMAGE_BYTES = 20 * 1024 * 1024;
/** All uploads together. The Stop after them takes up to 5 s, and clients end a hook after 10 s. */
const UPLOAD_MS = 4000;
const LINK = /\[([^[\]\n]*)\]\((<[^<>\n]+>|[^()\s]*(?:\([^()\s]*\)[^()\s]*)*)(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'))?\)/g;
const CODE = /^[ \t]*(```|~~~)[^]*?^[ \t]*\1/gm;
const IMAGE = /\.(?:png|jpe?g|gif|webp)$/i;

/** The file a link target names on this machine, or undefined for the address of something else. */
function localPath(target: string, cwd: string): string | undefined {
    if (target.startsWith("<")) target = target.slice(1, -1);
    try {
        if (/^file:/i.test(target)) return fileURLToPath(target);
        if (/^[a-z][a-z0-9+.-]+:/i.test(target) || target.startsWith("//")) return undefined;
        target = decodeURIComponent(target);
    } catch { /* a percent sign of the file's own name, or a file URL of another machine */ }
    if (/^file:/i.test(target)) return undefined;
    if (target.startsWith("~/")) return join(homedir(), target.slice(2));
    if (process.platform === "win32") target = target.replace(/^\/(?=[a-z]:)/i, "");
    return resolve(cwd, target);
}

/** The linked pictures in the order of the text, each file once. */
export function linkedImages(text: string, cwd: string): { name: string; path: string }[] {
    const found = new Map<string, string>();
    for (const [, label, target] of text.replace(CODE, "").matchAll(LINK)) {
        const path = localPath(target, cwd);
        if (path !== undefined && IMAGE.test(path) && !found.has(path)) found.set(path, label.trim() || basename(path));
    }
    return [...found].slice(0, MAX_IMAGES).map(([path, name]) => ({ name, path }));
}

/** Upload them. One without `attachmentId` could not be sent, and the phone says so. */
export async function turnImages(configured: string, text: string, cwd: string): Promise<TurnImage[]> {
    const images = linkedImages(text, cwd);
    if (!images.length) return [];
    const signal = AbortSignal.timeout(UPLOAD_MS);
    const endpoint = resolveEndpoint(configured);
    return Promise.all(images.map(async ({ name, path }) => {
        const image: TurnImage = { name, filename: basename(path).replace(/[:\\]/g, "_") };
        try {
            if ((await stat(path)).size > MAX_IMAGE_BYTES) throw new Error(`${path} is larger than 20 MiB`);
            image.attachmentId = await new NexusClient({ endpoint: await endpoint }).uploadAttachment(path, signal);
        } catch (error) {
            note("hook", error);
        }
        return image;
    }));
}

/** Used up quota of Antigravity, whose Stop hook names only the error that ended the turn. */
import { execFile } from "node:child_process";

import { onPath } from "./client-command.js";

/** A shorter limit passes by itself: the user has nothing to do about it. */
const MIN_WAIT_MS = 5 * 60_000;
/** Requests are refused before the last of it is used: 0.0055 of a limit was left (agy 1.6.7). */
const USED_UP_FRACTION = 0.01;
const USAGE_TIMEOUT_MS = 6000;

type Bucket = { remaining_fraction?: unknown; reset_time?: unknown };
type Usage = { command?: { data?: { groups?: Array<{ name?: unknown; buckets?: Bucket[] }> } } };

/** `agy usage --json` sends no request to a model. Nothing of its output may be logged: it can name the account. */
function usage(): Promise<Usage | undefined> {
    if (!onPath("agy")) return Promise.resolve(undefined);
    return new Promise(resolve => {
        execFile("agy", ["usage", "--json"], { timeout: USAGE_TIMEOUT_MS, windowsHide: true, maxBuffer: 1024 * 1024 }, (error, stdout) => {
            try { resolve(error ? undefined : JSON.parse(stdout) as Usage); } catch { resolve(undefined); }
        });
    });
}

/** When the used up quota comes back, or undefined when `error` is not about one that the user has to know of. */
export async function antigravityQuota(error: unknown, model: unknown, now = Date.now(), read = usage): Promise<Date | undefined> {
    if (typeof error !== "string" || !/RESOURCE_EXHAUSTED|\b429\b|quota/i.test(error)) return undefined;
    const named = /quota reached.*?Resets in (?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?/is.exec(error);
    const [days, hours, minutes, seconds] = (named?.slice(1) ?? []).map(n => Number(n ?? 0));
    let at = named ? now + (((days * 24 + hours) * 60 + minutes) * 60 + seconds) * 1000 : now;
    if (at === now) {
        // The error does not say: a limit that is really used up shows in the usage of the model's group.
        const gemini = typeof model === "string" && /^gemini/i.test(model);
        const groups = (await read())?.command?.data?.groups ?? [];
        for (const { name, buckets } of groups) {
            if (/gemini/i.test(String(name)) !== gemini) continue;
            for (const { remaining_fraction: left, reset_time: reset } of buckets ?? []) {
                if (typeof left === "number" && left < USED_UP_FRACTION && typeof reset === "string") at = Math.max(at, Date.parse(reset) || 0);
            }
        }
    }
    return at - now >= MIN_WAIT_MS ? new Date(at) : undefined;
}

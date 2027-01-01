import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { afterEach, describe, expect, it, vi } from "vitest";

import { hookInput } from "../src/cli/hook-input.js";
import { promptDigest, recordFile, writeJsonAtomic } from "../src/cli/launch-files.js";
import { antigravityQuota } from "../src/cli/quota.js";

const now = Date.parse("2027-01-01T10:00:00Z");
const usage = (left: number, reset: string) => async () => ({
    command: { data: { groups: [
        { name: "Gemini models", buckets: [{ remaining_fraction: left, reset_time: reset }, { remaining_fraction: 0.5, reset_time: "2027-01-06T00:00:00Z" }] },
        { name: "Claude models", buckets: [{ remaining_fraction: 0.9, reset_time: "2027-01-01T20:00:00Z" }] }
    ] } }
});

describe("used up quota of Antigravity", () => {
    it("asks for the usage when the error does not say when the quota comes back", async () => {
        const at = (error: string, model: string, left: number) => antigravityQuota(error, model, now, usage(left, "2027-01-01T14:00:00Z"));
        expect(await at("HTTP 429 RESOURCE_EXHAUSTED", "gemini-3-pro", 0.0055)).toEqual(new Date("2027-01-01T14:00:00Z"));
        // A short limit, with quota left; another group; an error that is not about quota.
        expect(await at("HTTP 429 RESOURCE_EXHAUSTED", "gemini-3-pro", 0.4)).toBeUndefined();
        expect(await at("HTTP 429 RESOURCE_EXHAUSTED", "claude-opus", 0.0055)).toBeUndefined();
        expect(await at("HTTP 500 internal error", "gemini-3-pro", 0.0055)).toBeUndefined();
    });
});

describe("prompts the user did not type", () => {
    afterEach(() => vi.restoreAllMocks());

    it("knows what the host typed and the first prompt of launch", async () => {
        const home = fs.mkdtempSync(path.join(os.tmpdir(), "nexus-home-"));
        vi.spyOn(os, "homedir").mockReturnValue(home);
        const cwd = path.join(home, "work", "fix-it-1");
        fs.mkdirSync(cwd, { recursive: true });
        try {
            writeJsonAtomic(recordFile("fix-it-1"), { promptDigest: promptDigest("You are a worker.\n") });
            const input = (prompt: string) => hookInput("codex", [], { hook_event_name: "UserPromptSubmit", session_id: "s", cwd, prompt });
            for (const prompt of ["You are a worker.", "[n2n-nexus] This conversation has shown no activity"]) {
                const made = await input(prompt);
                expect(made).toMatchObject({ background_prompt: true });
                expect(made).not.toHaveProperty("user_prompt");
            }
            expect(await input("Go on")).toMatchObject({ user_prompt: "Go on" });
        } finally {
            fs.rmSync(home, { recursive: true, force: true });
        }
    });
});

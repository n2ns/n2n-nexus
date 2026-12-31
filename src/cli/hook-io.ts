/** Command-line arguments and JSON streams shared by the hook and its background workers. */
export function isPlainObject(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

export async function readStdin(): Promise<unknown> {
    const chunks: Buffer[] = [];
    for await (const chunk of process.stdin) chunks.push(chunk as Buffer);
    return JSON.parse(Buffer.concat(chunks).toString("utf8"));
}

export function argValue(argv: string[], name: string): string | undefined {
    const i = argv.indexOf(name);
    return i !== -1 ? argv[i + 1] : undefined;
}

/** One line on stderr about a failure, which never fails the client's own work. */
export function note(source: string, error: unknown): void {
    const message = error instanceof Error ? error.message : String(error);
    process.stderr.write(`[n2n-nexus] ${source}: ${message.replace(/\s+/g, " ").slice(0, 300)}\n`);
}

/** A waiting hook wakes the client with the notification on stderr and exit code 2. */
export async function printWake(text: string): Promise<number> {
    await new Promise<void>((resolve) => process.stderr.write(text + "\n", () => resolve()));
    return 2;
}

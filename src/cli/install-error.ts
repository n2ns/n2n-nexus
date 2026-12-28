export class InstallError extends Error {}

/**
 * Where JSON.parse stopped, read from its error. Its own message can quote the text around that place,
 * and a configuration file can hold keys, so the message itself is never shown.
 */
export function jsonErrorPlace(error: unknown): string {
    const message = error instanceof Error ? error.message : "";
    const place = /\bposition (\d+)(?: \(line (\d+) column (\d+)\))?/.exec(message);
    if (place) return place[2] ? `line ${place[2]} column ${place[3]}` : `position ${place[1]}`;
    return /end of JSON input/.test(message) ? "it ends too early" : "an unexpected character";
}

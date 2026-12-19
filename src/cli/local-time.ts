/** A time as n2n-nexus shows every time: in the local time zone with its offset, never UTC "Z" (2026-12-20T01:51:12.829+07:00). */
export function localTimestamp(date: Date = new Date()): string {
    const pad = (n: number, width = 2) => String(n).padStart(width, "0");
    const offset = -date.getTimezoneOffset();
    const abs = Math.abs(offset);
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`
        + `${offset < 0 ? "-" : "+"}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

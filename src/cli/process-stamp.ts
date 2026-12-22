import { execFile } from "node:child_process";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { hookClientPid, parsePid, SHELL_NAMES } from "./client-process.js";

const run = promisify(execFile);
const powershell = path.join(process.env.SystemRoot || "C:\\Windows", "System32", "WindowsPowerShell", "v1.0", "powershell.exe");
const stamp = "[System.Diagnostics.Process]::GetProcessById($c).StartTime.ToUniversalTime().Ticks";

async function windows(script: string): Promise<string> {
    const { stdout } = await run(powershell, ["-NoProfile", "-NonInteractive", "-Command", script],
        { encoding: "utf8", windowsHide: true, timeout: 5000 });
    return stdout.trim();
}

/** A missing stamp means unknown. Only a different known birth time proves PID reuse. */
export async function processStamps(pids: number[]): Promise<Map<number, string>> {
    const wanted = new Set(pids.filter(pid => Number.isInteger(pid) && pid > 0 && pid <= 0x7fffffff));
    const result = new Map<number, string>();
    if (!wanted.size) return result;
    if (process.platform === "linux") {
        await Promise.all([...wanted].map(async pid => {
            try {
                const stat = await readFile(`/proc/${pid}/stat`, "utf8");
                // Field 22 is starttime. The parenthesized comm can contain spaces and parentheses.
                const close = stat.lastIndexOf(")");
                if (close < 0) return;
                const fields = stat.slice(close + 2).split(" ");
                if (["Z", "X"].includes(fields[0])) result.set(pid, "exited");
                else if (/\d+$/.test(fields[19])) result.set(pid, fields[19]);
            } catch { /* Exited or inaccessible. */ }
        }));
        return result;
    }
    const list = [...wanted].join(",");
    try {
        if (process.platform === "win32") {
            const output = await windows(`foreach ($c in @(${list})) { try { $t = ${stamp}; if ($t) { "$c $t" } } catch {} }`);
            for (const line of output.split(/\r?\n/)) {
                const match = /^(\d+) (\d+)$/.exec(line);
                if (match && wanted.has(Number(match[1]))) result.set(Number(match[1]), match[2]);
            }
        } else if (process.platform === "darwin") {
            const { stdout } = await run("/bin/ps", ["-p", list, "-o", "pid=,state=,lstart="],
                { encoding: "utf8", timeout: 5000, env: { ...process.env, LC_ALL: "C", TZ: "UTC0" } });
            for (const line of stdout.split("\n")) {
                const match = /^\s*(\d+)\s+(\S+)\s+(\w{3} \w{3} +\d{1,2} \d\d:\d\d:\d\d \d{4})\s*$/.exec(line);
                if (match && wanted.has(Number(match[1]))) result.set(Number(match[1]), match[2].startsWith("Z") ? "exited" : match[3]);
            }
        }
    } catch { /* The monitor can still check PID liveness when the query fails. */ }
    return result;
}

/** Resolve the CLI while the hook still has its original parent chain. */
export async function hookOwner(): Promise<{ pid: number; stamp?: string } | undefined> {
    if (process.platform !== "win32") {
        const pid = hookClientPid();
        if (!pid || pid <= 1) return undefined;
        return { pid, stamp: (await processStamps([pid])).get(pid) };
    }
    const shells = SHELL_NAMES.map(name => `'${name}'`).join(",");
    const script = `$c = ${process.ppid}; $child = [System.Diagnostics.Process]::GetProcessById(${process.pid}).StartTime; `
        + `for ($i = 0; $i -lt 4 -and $c -gt 0; $i++) { `
        + `$p = Get-CimInstance Win32_Process -Filter ('ProcessId=' + $c); if (-not $p -or $p.CreationDate -gt $child) { break }; `
        + `if (@(${shells}) -notcontains ($p.Name -replace '[.]exe$', '')) { `
        + `$t = $null; try { $t = ${stamp} } catch {}; "$c $t"; break }; `
        + `$child = $p.CreationDate; $c = [int]$p.ParentProcessId }`;
    try {
        const [id, birth] = (await windows(script)).split(" ");
        const pid = parsePid(id);
        if (pid) return { pid, stamp: birth && /^\d+$/.test(birth) ? birth : undefined };
    } catch { /* The parent may already have exited. */ }
    return undefined;
}

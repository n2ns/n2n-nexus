/** The repository a directory belongs to, as the project key of its handoffs. */
import fs from "node:fs";
import path from "node:path";

/**
 * The name of the main checkout's folder, also from a subdirectory or a linked worktree
 * (whose `.git` is a file naming `<main checkout>/.git/worktrees/<name>`); undefined outside a repository.
 */
export function repositoryName(cwd: string): string | undefined {
    for (let dir = path.resolve(cwd); ; dir = path.dirname(dir)) {
        const git = path.join(dir, ".git");
        try {
            let root = dir;
            if (!fs.statSync(git).isDirectory()) {
                const link = /^gitdir: (.+)$/m.exec(fs.readFileSync(git, "utf8"))?.[1].trim();
                const main = link && /^(.+)[\\/]\.git[\\/]worktrees[\\/][^\\/]+$/.exec(path.resolve(dir, link))?.[1];
                if (main) root = main;
            }
            return path.basename(root) || undefined;
        } catch { /* no .git here that can be read */ }
        if (path.dirname(dir) === dir) return undefined;
    }
}

// Builds the unpacked extension into dist/: manifest.json, the bundled scripts, the options page and the icons.
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";
import { build } from "esbuild";

const here = path.dirname(fileURLToPath(import.meta.url));
const dist = path.join(here, "dist");
rmSync(dist, { recursive: true, force: true });
mkdirSync(dist);
await build({
    absWorkingDir: here,
    entryPoints: ["src/background.ts", "src/content.ts", "src/frames.ts", "src/options.ts"],
    bundle: true, format: "iife", target: "chrome120", charset: "utf8", outdir: "dist",
});
cpSync(path.join(here, "src/options.html"), path.join(dist, "options.html"));
cpSync(path.join(here, "../../assets/n2n-nexus-logo.png"), path.join(dist, "icon.png"));
writeFileSync(path.join(dist, "manifest.json"), readFileSync(path.join(here, "manifest.json")));

// The text of a rendered answer, as the Markdown the model wrote.

export type CodeBlock = { element: Element; language: string; text: string };
/** Reads a code block of the site; undefined when the element is none. */
export type ReadCode = (element: Element) => CodeBlock | undefined;

const SKIP = new Set(["BUTTON", "SVG", "STYLE", "SCRIPT", "TEXTAREA", "INPUT"]);

export function toMarkdown(root: Element, readCode: ReadCode, keep: (block: CodeBlock) => boolean = () => true): string {
    const children = (node: Node): string => [...node.childNodes].map(render).join("");
    const block = (text: string) => `\n\n${text.trim()}\n\n`;

    function render(node: Node): string {
        if (node.nodeType === 3) return node.textContent!.replace(/[ \t]*\n[ \t]*/g, " ");
        if (node.nodeType !== 1) return "";
        const el = node as Element;
        const tag = el.tagName.toUpperCase();
        if (SKIP.has(tag) || el.getAttribute("aria-hidden") === "true") return "";
        const tex = el.matches(".katex-display, .katex") ? el.querySelector('annotation[encoding="application/x-tex"]')?.textContent : undefined;
        if (tex) return el.matches(".katex-display") ? block(`$$\n${tex.trim()}\n$$`) : `$${tex.trim()}$`;
        const code = readCode(el);
        if (code) return keep(code) ? block(fenced(code)) : "\n\n";
        switch (tag) {
            case "H1": case "H2": case "H3": case "H4": case "H5": case "H6": return block(`${"#".repeat(Number(tag[1]))} ${children(el).trim()}`);
            case "P": return block(children(el));
            case "BR": return "\n";
            case "HR": return block("---");
            case "STRONG": case "B": return wrap(children(el), "**");
            case "EM": case "I": return wrap(children(el), "*");
            case "DEL": case "S": return wrap(children(el), "~~");
            case "CODE": return `\`${el.textContent}\``;
            case "A": {
                const text = children(el).trim();
                const href = el.getAttribute("href") ?? "";
                return /^https?:/.test(href) ? `[${text || href}](${href})` : text;
            }
            case "BLOCKQUOTE": return block(tidy(children(el)).split("\n").map((l) => `> ${l}`.trimEnd()).join("\n"));
            case "UL": case "OL": {
                const first = Number(el.getAttribute("start") ?? 1);
                const items = [...el.children].filter((c) => c.tagName === "LI").map((li, i) => {
                    const mark = tag === "OL" ? `${first + i}. ` : "- ";
                    return mark + tidy(children(li)).replace(/\n\n(?=\s*(?:-|\d+\.) )/g, "\n").replace(/\n(?=.)/g, `\n${" ".repeat(mark.length)}`);
                });
                return block(items.join("\n"));
            }
            case "TABLE": {
                const rows = [...el.querySelectorAll("tr")].map((tr) => [...tr.children].map((c) => tidy(children(c)).replace(/\n+/g, " ").replace(/\|/g, "\\|")));
                if (!rows.length) return "";
                const line = (cells: string[]) => `| ${cells.join(" | ")} |`;
                return block([line(rows[0]), line(rows[0].map(() => "---")), ...rows.slice(1).map(line)].join("\n"));
            }
            case "DIV": case "SECTION": case "ARTICLE": return `\n\n${children(el)}\n\n`;
            default: return children(el);
        }
    }
    return tidy(render(root));
}

export function codeBlocks(root: Element, readCode: ReadCode): CodeBlock[] {
    const found: CodeBlock[] = [];
    const visit = (el: Element) => {
        const code = readCode(el);
        if (code) found.push(code);
        else for (const child of el.children) visit(child);
    };
    visit(root);
    return found;
}

function fenced({ language, text }: CodeBlock): string {
    const fence = "`".repeat(Math.max(3, ...[...text.matchAll(/`{3,}/g)].map((m) => m[0].length + 1)));
    return `${fence}${language}\n${text.replace(/\n$/, "")}\n${fence}`;
}
const wrap = (text: string, mark: string) => (text.trim() ? text.replace(/^(\s*)([\s\S]*?)(\s*)$/, (_, a: string, b: string, c: string) => a + mark + b + mark + c) : text);
const tidy = (text: string) => text.replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim();

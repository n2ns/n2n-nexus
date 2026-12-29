import { describe, expect, it } from "vitest";
import { parseCall, withAnswer } from "../src/calls";
import { codeBlocks, toMarkdown, type ReadCode } from "../src/markdown";

const readCode: ReadCode = (element) => (element.tagName === "PRE" ? { element, language: element.querySelector("code")!.className.replace("language-", ""), text: element.textContent! } : undefined);
const page = (html: string) => Object.assign(document.createElement("div"), { innerHTML: html });

describe("a rendered answer", () => {
    it("is turned back into Markdown without its nexus blocks", () => {
        const root = page(`<h2>Result</h2><p>Use <strong>two</strong> <a href="https://a.example/x">links</a> and <code>x</code>.</p>
            <ul><li><p>one</p></li><li>two<ul><li>deep</li></ul></li></ul><ol start="3"><li>c</li></ol>
            <table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>1|2</td><td>3</td></tr></tbody></table>
            <pre><button>Copy</button><code class="language-go">a := 1
b</code></pre><pre><code class="language-nexus">{}</code></pre><blockquote><p>q1</p><p>q2</p></blockquote>
            <p><span class="katex"><math><annotation encoding="application/x-tex">x^2</annotation></math><span aria-hidden="true">x2</span></span></p>`);
        root.querySelector("button")!.remove();
        expect(toMarkdown(root, readCode, (b) => b.language !== "nexus")).toBe([
            "## Result", "Use **two** [links](https://a.example/x) and `x`.", "- one\n- two\n  - deep", "3. c",
            "| a | b |\n| --- | --- |\n| 1\\|2 | 3 |", "```go\na := 1\nb\n```", "> q1\n>\n> q2", "$x^2$",
        ].join("\n\n"));
        expect(codeBlocks(root, readCode).map((b) => b.language)).toEqual(["go", "nexus"]);
    });
});

describe("a nexus block", () => {
    it("is one call, whose text can be the whole answer", () => {
        expect(parseCall('{"tool":"peers"}')).toEqual({ tool: "peers", args: {}, answer: false });
        for (const text of ['{"tool":"send","args":{"to":"a","text":"see above","answer":true}}', '{"tool":"send","args":{"to":"a"},"answer":true}']) {
            const call = parseCall(text);
            if ("error" in call) throw new Error(call.error);
            expect(withAnswer(call, "long")).toEqual({ to: "a", text: "long" });
        }
    });

    it.each(['{"tool":', "[]", '{"args":{}}', '{"tool":"send","args":[]}', '{"tool":"peers","answer":true}'])("says what is wrong with %s", (text) => {
        expect(parseCall(text)).toEqual({ error: expect.any(String) });
    });
});

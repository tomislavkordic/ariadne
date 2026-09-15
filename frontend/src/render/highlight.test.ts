import { describe, it, expect } from "vitest";
import { highlight, langFor } from "./highlight";

// find the class the tokenizer assigned to a given substring on a line
const clsOf = (toks: { text: string; cls: string }[], text: string) =>
  toks.find((t) => t.text === text)?.cls;
// full reconstructed text of a line (tokens must always round-trip the source)
const textOf = (toks: { text: string; cls: string }[]) => toks.map((t) => t.text).join("");

describe("langFor", () => {
  it("maps common extensions to a lexer and prose to plain", () => {
    expect(langFor("internal/run/engine.go")).not.toBeNull();
    expect(langFor("src/app.tsx")).not.toBeNull();
    expect(langFor("main.py")).not.toBeNull();
    expect(langFor("README.md")).toBeNull(); // prose → rendered verbatim
    expect(langFor("NOTES.txt")).toBeNull();
    expect(langFor("Makefile")).not.toBeNull(); // basename-mapped (shell-style)
  });

  it("maps well-known extensionless basenames past GENERIC's // hazard", () => {
    // Under GENERIC, "//" would comment out the https:// in a RUN curl line.
    const [line] = highlight(
      "RUN curl https://example.com/install.sh",
      langFor("docker/Dockerfile"),
    );
    expect(line.some((t) => t.cls === "com")).toBe(false);
    // .gitignore: # comments at a boundary, but a mid-pattern # is literal.
    const rows = highlight("# build output\ndist#old", langFor(".gitignore"));
    expect(rows[0][0].cls).toBe("com");
    expect(rows[1].some((t) => t.cls === "com")).toBe(false);
  });

  it("maps suffixed variants of the basename families too", () => {
    for (const path of ["Dockerfile.dev", "build/app.dockerfile"]) {
      const [line] = highlight("RUN curl https://x.dev/i.sh", langFor(path));
      expect(line.some((t) => t.cls === "com")).toBe(false);
    }
    const [env] = highlight("API_URL=https://x.dev # local", langFor(".env.local"));
    expect(env.some((t) => t.cls === "com" && t.text.includes("//x.dev"))).toBe(false);
    expect(env.some((t) => t.cls === "com" && t.text.includes("# local"))).toBe(true);
  });
});

describe("highlight", () => {
  it("classifies keywords, types, numbers, strings, and line comments", () => {
    const [line] = highlight('const n = 42 // note', langFor("x.ts"));
    expect(clsOf(line, "const")).toBe("kw");
    expect(clsOf(line, "42")).toBe("num");
    expect(clsOf(line, "// note")).toBe("com");
  });

  it("keeps a single-line string whole, including its quotes and spaces", () => {
    const [line] = highlight('x := "a b c"', langFor("x.go"));
    expect(clsOf(line, '"a b c"')).toBe("str");
  });

  it("does not treat // inside a string as a comment", () => {
    const [line] = highlight('url = "http://x"', langFor("x.go"));
    expect(clsOf(line, '"http://x"')).toBe("str");
    expect(line.some((t) => t.cls === "com")).toBe(false);
  });

  it("carries a block comment across lines (the virtualization-critical case)", () => {
    const rows = highlight("code /* open\nstill comment\nclose */ after", langFor("x.go"));
    expect(clsOf(rows[0], "/* open")).toBe("com");
    // whole middle line is one comment token — state carried in
    expect(rows[1]).toEqual([{ text: "still comment", cls: "com" }]);
    // the close is comment, the trailing code is not
    expect(clsOf(rows[2], "close */")).toBe("com");
    expect(clsOf(rows[2], " after")).toBe("");
  });

  it("carries a multi-line backtick string across lines", () => {
    const rows = highlight("s := `line one\nline two`", langFor("x.go"));
    expect(clsOf(rows[0], "`line one")).toBe("str");
    expect(rows[1]).toEqual([{ text: "line two`", cls: "str" }]);
  });

  it("carries a Python triple-quoted string across lines", () => {
    const rows = highlight('x = """doc\nmore"""', langFor("m.py"));
    expect(clsOf(rows[0], '"""doc')).toBe("str");
    expect(clsOf(rows[1], 'more"""')).toBe("str");
  });

  it("gives CSS and markup their own lexer so # and // are not comments", () => {
    // The generic fallback treats # and // as line comments, which would color
    // CSS hex (#fff) and http:// inside url() as comments — these lexers prevent that.
    const [css] = highlight("a { color: #fff; background: url(http://x) }", langFor("t.css"));
    expect(css.some((t) => t.cls === "com")).toBe(false);
    const [html] = highlight('<a href="#top">x</a> <!-- c -->', langFor("i.html"));
    expect(html.some((t) => t.cls === "com" && t.text.includes("#top"))).toBe(false);
    expect(html.some((t) => t.cls === "com" && t.text.includes("<!--"))).toBe(true); // real comment
  });

  it("emits one plain token per line for prose (null lang) and round-trips", () => {
    const rows = highlight("# Title\n\nsome prose", null);
    expect(rows).toEqual([
      [{ text: "# Title", cls: "" }],
      [{ text: "", cls: "" }],
      [{ text: "some prose", cls: "" }],
    ]);
  });

  it("always round-trips the source text token-by-token", () => {
    const src = 'func f() { return "x" } // c\n\tv := 1.5e3';
    const rows = highlight(src, langFor("x.go"));
    expect(rows.map(textOf).join("\n")).toBe(src);
  });

  // Round-trip is the one invariant the viewer's correctness rests on (it renders
  // each token's text verbatim), and the fragile spots are the string/comment
  // loops. Pin them with a corpus of adversarial lines across every lexer family.
  it("round-trips a corpus of adversarial lines across every lexer", () => {
    const src = [
      "const s = \"a\\", // trailing backslash escape at EOL (j+=2 overrun)
      'x := "unterminated string', // unterminated single-line string
      "a//b c", // line-comment prefix mid-line
      "\t\tif (x) {", // leading tabs
      "/* open with no close", // unterminated block comment (carries)
      "still inside the block", // ...continuation line
      "done */ then code()", // block close then real code (state-leak probe)
      '"""partial triple quote', // unterminated triple quote
      "emoji 😀 mid /* line", // astral surrogate pair + a block-open-looking token
      "s := `backtick start", // unterminated multi-line string (carries)
      "end` after", // ...its close then code
      "", // empty line
      "color: #fff; url(http://x)", // hash + protocol-relative-ish (CSS/generic)
      "trailing tab\t",
    ].join("\n");
    for (const path of ["x.go", "x.ts", "m.py", "x.rs", "T.java", "a.css", "i.html", "s.sh", "x.php", "Makefile", ".gitignore", "R.md"]) {
      const rows = highlight(src, langFor(path));
      expect(rows.map(textOf).join("\n")).toBe(src);
    }
  });

  // Rust lifetimes: 'a is not the start of a char literal — without the
  // lookahead, the string scanner would run to the NEXT apostrophe and paint
  // half of a generic signature as one string.
  it("treats Rust lifetimes as lifetimes and char literals as strings", () => {
    const [line] = highlight("fn f<'a>(x: &'a str) -> &'static str {", langFor("x.rs"));
    expect(clsOf(line, "'a")).toBe("typ");
    expect(clsOf(line, "'static")).toBe("typ");
    expect(line.some((t) => t.cls === "str")).toBe(false);
    const [lit] = highlight("let c = 'x'; let n = '\\n';", langFor("x.rs"));
    expect(clsOf(lit, "'x'")).toBe("str");
    expect(clsOf(lit, "'\\n'")).toBe("str");
  });

  it("highlights PHP keywords, variables, and both comment styles", () => {
    const [line] = highlight('public function handle($this) // run', langFor("app/Job.php"));
    expect(clsOf(line, "public")).toBe("kw");
    expect(clsOf(line, "function")).toBe("kw");
    expect(clsOf(line, "$this")).toBe("typ");
    expect(clsOf(line, "// run")).toBe("com");
    const [hash] = highlight("# legacy comment", langFor("x.php"));
    expect(hash[0].cls).toBe("com");
  });

  // PHP 8 attributes: #[ opens an attribute, not a comment — a lexer that
  // comments the line paints every Route/ORM annotation wrong.
  it("does not comment a PHP #[ attribute line", () => {
    const [attr] = highlight('#[Route("/api", methods: ["GET"])]', langFor("C.php"));
    expect(attr.some((t) => t.cls === "com")).toBe(false);
    expect(clsOf(attr, '"/api"')).toBe("str");
    // A bare # comment right after still comments.
    const [still] = highlight("#[x] # trailing", langFor("C.php"));
    expect(clsOf(still, "# trailing")).toBe("com");
  });

  // Boundary-only # comments: shell parameter expansion and YAML values keep
  // their mid-word hashes; a hash after whitespace still comments.
  it("does not comment mid-word # in shell or YAML", () => {
    const [sh] = highlight('echo ${#arr[@]} # count', langFor("run.sh"));
    expect(sh.some((t) => t.cls === "com" && t.text.includes("#arr"))).toBe(false);
    expect(clsOf(sh, "# count")).toBe("com");
    const [yml] = highlight("url: http://x#frag # note", langFor("c.yaml"));
    expect(yml.some((t) => t.cls === "com" && t.text.includes("#frag"))).toBe(false);
    expect(clsOf(yml, "# note")).toBe("com");
  });

  // Shell single quotes have no backslash escapes: 'C:\' ends at the second
  // quote — a universal \x skip would swallow it and string the rest of the line.
  it("ends a shell single-quoted string at an apparent escape", () => {
    const [line] = highlight("echo 'C:\\' after", langFor("s.sh"));
    expect(clsOf(line, "'C:\\'")).toBe("str");
    expect(clsOf(line, " after")).toBe("");
    // Double quotes (and other languages' single quotes) still escape.
    const [dq] = highlight('echo "a\\"b" x', langFor("s.sh"));
    expect(clsOf(dq, '"a\\"b"')).toBe("str");
    const [js] = highlight("const s = 'a\\'b';", langFor("x.ts"));
    expect(clsOf(js, "'a\\'b'")).toBe("str");
    // ANSI-C quoting is the exception back: $'…' DOES process escapes.
    const [ansi] = highlight("echo $'a\\'b' rest", langFor("s.sh"));
    expect(clsOf(ansi, "'a\\'b'")).toBe("str");
    expect(clsOf(ansi, " rest")).toBe("");
  });
});

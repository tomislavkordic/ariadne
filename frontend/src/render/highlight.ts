// A tiny, dependency-free syntax highlighter for the read-only source viewer.
//
// Two properties matter here and drive the design:
//  1. It is *stateful across lines* — a block comment or a multi-line string
//     that opens on one line and closes on another is coloured correctly,
//     because the lexer carries its state (in-block / in-multiline-string)
//     from each line to the next.
//  2. It returns tokens *partitioned by line* (Tok[] per line). That is exactly
//     what lets the viewer virtualize: any visible line can be rendered on its
//     own from precomputed tokens, with no need to re-lex the whole file.
//
// It is deliberately modest — comments, strings, numbers, and keywords/types
// for the languages common in real repos, with a generic fallback — not a full
// grammar. Right for orienting a reader on a peek; swap in lowlight/hljs later
// if richer fidelity is ever wanted. Pure (no DOM), so it unit-tests directly.

export type Tok = { text: string; cls: string }; // cls: "" | com | str | num | kw | typ

// All delimiter strings (line / block / multi) MUST be non-empty: the scanner
// matches by startsWith and advances past the match, so an empty delimiter would
// match at every position and never advance the cursor (a stall). The lexers
// below are hand-authored — keep every delimiter non-empty. (`line: []` — an
// empty *array*, i.e. no line comments — is fine; it's empty *strings* that are
// forbidden.)
type Lang = {
  line: string[]; // line-comment prefixes, e.g. ["//"]
  // A line comment starts only at a word boundary (line start or after
  // whitespace). Shell's ${#arr[@]} and YAML's foo#bar are literals, not
  // comments — unlike Python/TOML, where # comments anywhere outside a string.
  lineBoundary?: boolean;
  block?: [string, string]; // block comment open/close (may span lines)
  quotes: string; // single-line string delimiter chars, e.g. "\"'"
  // Quote chars WITHOUT backslash escapes: in shell single quotes a backslash
  // is a literal, so 'C:\' ends at the second quote — the universal \x skip
  // would swallow it and string the rest of the line.
  noEscape?: string;
  multi: string[]; // multi-line string delimiters, e.g. ["`"] or ['"""', "'''"]
  // Rust: an apostrophe opening an identifier with no closing quote right
  // after it is a LIFETIME ('a, 'static), not a char literal — without this
  // the string scanner runs to the NEXT apostrophe and paints half of
  // `fn f<'a>(x: &'a str)` as a string.
  lifetimes?: boolean;
  // PHP: `#[` opens an ATTRIBUTE (#[Route("/api")]), not a comment — modern
  // framework code heads nearly every class and method with one, so painting
  // the line as a comment is wrong coloring on common input, not a rare miss.
  attributeHash?: boolean;
  keywords: Set<string>;
  types: Set<string>;
};

type State = { block: boolean; multi: string | null };

const set = (s: string) => new Set(s.split(/\s+/).filter(Boolean));

const GO: Lang = {
  line: ["//"],
  block: ["/*", "*/"],
  quotes: "\"'",
  multi: ["`"],
  keywords: set(
    "break default func interface select case defer go map struct chan else goto package switch const fallthrough if range type continue for import return var",
  ),
  types: set(
    "bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr any true false nil iota",
  ),
};

const JS: Lang = {
  line: ["//"],
  block: ["/*", "*/"],
  quotes: "\"'",
  multi: ["`"],
  keywords: set(
    "break case catch class const continue debugger default delete do else export extends finally for function if import in instanceof let new return super switch this throw try typeof var void while with yield async await static get set of as from interface type enum implements namespace declare public private protected readonly abstract satisfies keyof infer",
  ),
  types: set(
    "true false null undefined void number string boolean any unknown never object symbol bigint NaN Infinity",
  ),
};

const PY: Lang = {
  line: ["#"],
  quotes: "\"'",
  multi: ['"""', "'''"],
  keywords: set(
    "and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case",
  ),
  types: set("True False None self cls int float str bytes bool list dict tuple set frozenset object type"),
};

const RUST: Lang = {
  line: ["//"],
  block: ["/*", "*/"],
  quotes: "\"'",
  multi: [],
  lifetimes: true,
  keywords: set(
    "as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait type unsafe use where while",
  ),
  types: set(
    "bool char f32 f64 i8 i16 i32 i64 i128 isize str u8 u16 u32 u64 u128 usize String Vec Option Result Box true false Some None Ok Err",
  ),
};

const CFAM: Lang = {
  line: ["//"],
  block: ["/*", "*/"],
  quotes: "\"'",
  multi: [],
  keywords: set(
    "abstract assert auto break case catch char class const continue default delete do double else enum extends final finally float for goto if implements import instanceof int interface long namespace native new operator package private protected public register return short signed sizeof static struct super switch synchronized template this throw throws transient try typedef typename union unsigned using virtual void volatile while fun val var when where is as in out object companion suspend func guard let protocol extension",
  ),
  types: set(
    "bool boolean byte char double float int long short string String var val true false null nil None nullptr size_t Integer Boolean Double Float Long Object",
  ),
};

const PHP: Lang = {
  line: ["//", "#"],
  attributeHash: true,
  block: ["/*", "*/"],
  quotes: "\"'",
  multi: [], // heredocs stay plain — rare enough not to special-case
  keywords: set(
    "abstract and array as break callable case catch class clone const continue declare default do echo else elseif empty enum extends final finally fn for foreach function global goto if implements include include_once instanceof insteadof interface isset list match namespace new or print private protected public readonly require require_once return static switch throw trait try unset use var while xor yield",
  ),
  types: set(
    "true false null int float string bool object void mixed never iterable self parent $this",
  ),
};

const SH: Lang = {
  line: ["#"],
  lineBoundary: true,
  quotes: "\"'",
  noEscape: "'",
  multi: [],
  keywords: set(
    "if then elif else fi for while until do done case esac in function select return break continue local export readonly declare unset shift eval exec source set trap",
  ),
  types: set("true false"),
};

const JSONL: Lang = { line: [], quotes: '"', multi: [], keywords: set("true false null"), types: set("") };
const TOML: Lang = { line: ["#"], quotes: "\"'", multi: ['"""', "'''"], keywords: set("true false"), types: set("") };
const YAML: Lang = { line: ["#"], lineBoundary: true, quotes: "\"'", multi: [], keywords: set("true false null yes no on off"), types: set("") };
// Plain #-comment config files (.gitignore, .env): boundary-only like YAML —
// a mid-word # is part of a pattern or value, not a comment.
const CONF: Lang = { line: ["#"], lineBoundary: true, quotes: "\"'", multi: [], keywords: set(""), types: set("") };
const GENERIC: Lang = { line: ["//", "#"], block: ["/*", "*/"], quotes: "\"'", multi: ["`"], keywords: set(""), types: set("") };
// CSS-family gets its own lexer specifically to AVOID the generic fallback's
// false positives: `#` (would color hex like #fff as a comment) and `//` (would
// eat `http://` inside url()). Block comments only.
const CSS: Lang = { line: [], block: ["/*", "*/"], quotes: "\"'", multi: [], keywords: set(""), types: set("") };
// Markup uses HTML/XML comments; attribute values are strings. No `#` (would eat
// `href="#anchor"` fragments / hex) — same reason as CSS.
const MARKUP: Lang = { line: [], block: ["<!--", "-->"], quotes: "\"'", multi: [], keywords: set(""), types: set("") };

// langFor maps a file path to a lexer — by well-known BASENAME first (the
// extensionless files every repo has), then by extension. Returns null for
// formats best shown as plain text (Markdown, plain text), so the viewer
// renders them verbatim rather than guessing.
export function langFor(path: string): Lang | null {
  const base = (path.split("/").pop() || "").toLowerCase();
  switch (base) {
    // Recipes / RUN lines are shell, and # comments — under GENERIC (whose
    // extension is the whole basename), its "//" line comment would eat the
    // https:// in a Dockerfile's curl.
    case "makefile":
    case "gnumakefile":
    case "dockerfile":
    case "containerfile":
      return SH;
    case ".gitignore":
    case ".gitattributes":
    case ".dockerignore":
    case ".env":
      return CONF;
  }
  // Suffixed variants of the same families: Dockerfile.dev, app.dockerfile,
  // .env.local / .env.production — all common, all otherwise falling back to
  // GENERIC's "//"-hazard lexer.
  if (base.startsWith("dockerfile.") || base.endsWith(".dockerfile")) return SH;
  if (base.startsWith(".env.")) return CONF;
  const ext = (base.split(".").pop() || "").toLowerCase();
  switch (ext) {
    case "go":
      return GO;
    case "js":
    case "jsx":
    case "mjs":
    case "cjs":
    case "ts":
    case "tsx":
    case "mts":
    case "cts":
      return JS;
    case "py":
    case "pyi":
      return PY;
    case "rs":
      return RUST;
    case "c":
    case "h":
    case "cc":
    case "cpp":
    case "cxx":
    case "hpp":
    case "hh":
    case "java":
    case "cs":
    case "kt":
    case "kts":
    case "swift":
    case "scala":
    case "m":
    case "mm":
      return CFAM;
    case "php":
    case "phtml":
      return PHP;
    case "sh":
    case "bash":
    case "zsh":
    case "fish":
      return SH;
    case "json":
      return JSONL;
    case "toml":
      return TOML;
    case "yaml":
    case "yml":
      return YAML;
    case "css":
    case "scss":
    case "sass":
    case "less":
      return CSS;
    case "html":
    case "htm":
    case "xhtml":
    case "xml":
    case "svg":
    case "vue":
      return MARKUP;
    case "md":
    case "markdown":
    case "txt":
    case "text":
      return null; // prose — render plain
    default:
      return GENERIC;
  }
}

const isWord = (ch: string) => /[A-Za-z0-9_$]/.test(ch);
const isWordStart = (ch: string) => /[A-Za-z_$]/.test(ch);
const isDigit = (ch: string) => ch >= "0" && ch <= "9";

function tokenizeLine(line: string, lang: Lang, st: State): { toks: Tok[]; state: State } {
  const toks: Tok[] = [];
  let plain = "";
  const flush = () => {
    if (plain) {
      toks.push({ text: plain, cls: "" });
      plain = "";
    }
  };
  const push = (text: string, cls: string) => {
    if (!text) return;
    flush();
    toks.push({ text, cls });
  };

  const n = line.length;
  let i = 0;

  // Continue a comment/string carried over from the previous line.
  if (st.block && lang.block) {
    const close = line.indexOf(lang.block[1]);
    if (close === -1) return { toks: [{ text: line, cls: "com" }], state: st };
    push(line.slice(0, close + lang.block[1].length), "com");
    i = close + lang.block[1].length;
    st = { ...st, block: false };
  } else if (st.multi) {
    const close = line.indexOf(st.multi);
    if (close === -1) return { toks: [{ text: line, cls: "str" }], state: st };
    push(line.slice(0, close + st.multi.length), "str");
    i = close + st.multi.length;
    st = { ...st, multi: null };
  }

  while (i < n) {
    const rest = line.slice(i);
    const ch = line[i];

    // line comment — to end of line (boundary-only languages require line
    // start or preceding whitespace; see Lang.lineBoundary)
    if (
      lang.line.some(
        (p) =>
          rest.startsWith(p) &&
          !(lang.attributeHash && p === "#" && line[i + p.length] === "["),
      ) &&
      (!lang.lineBoundary || i === 0 || /\s/.test(line[i - 1]))
    ) {
      push(line.slice(i), "com");
      break;
    }
    // block comment — may not close on this line
    if (lang.block && rest.startsWith(lang.block[0])) {
      const close = line.indexOf(lang.block[1], i + lang.block[0].length);
      if (close === -1) {
        push(line.slice(i), "com");
        st = { ...st, block: true };
        break;
      }
      push(line.slice(i, close + lang.block[1].length), "com");
      i = close + lang.block[1].length;
      continue;
    }
    // multi-line string open (checked before single quotes so """ beats ")
    const md = lang.multi.find((d) => rest.startsWith(d));
    if (md) {
      const close = line.indexOf(md, i + md.length);
      if (close === -1) {
        push(line.slice(i), "str");
        st = { ...st, multi: md };
        break;
      }
      push(line.slice(i, close + md.length), "str");
      i = close + md.length;
      continue;
    }
    // Rust lifetime — 'a, 'static: an apostrophe opening an identifier with
    // no closing quote right after it. A char literal ('x', '\n') falls
    // through to the string branch below, whose close sits within a char or
    // two of the open.
    if (lang.lifetimes && ch === "'" && isWordStart(line[i + 1] || "")) {
      let j = i + 2;
      while (j < n && isWord(line[j])) j++;
      if (line[j] !== "'") {
        push(line.slice(i, j), "typ");
        i = j;
        continue;
      }
    }
    // single-line string; backslash escapes unless this quote is in noEscape.
    // Exception to the exception: shell's $'…' ANSI-C quoting DOES process
    // escapes, so a $-prefixed no-escape quote gets them back — otherwise
    // $'It\'s' ends at the escaped quote and strings the rest of the line.
    if (lang.quotes.includes(ch)) {
      const esc = !lang.noEscape?.includes(ch) || (i > 0 && line[i - 1] === "$");
      let j = i + 1;
      while (j < n) {
        if (esc && line[j] === "\\") {
          j += 2;
          continue;
        }
        if (line[j] === ch) {
          j++;
          break;
        }
        j++;
      }
      push(line.slice(i, j), "str");
      i = j;
      continue;
    }
    // number
    if (isDigit(ch) || (ch === "." && isDigit(line[i + 1] || ""))) {
      let j = i + 1;
      while (j < n && /[0-9a-fA-FxXoObB._]/.test(line[j])) j++;
      push(line.slice(i, j), "num");
      i = j;
      continue;
    }
    // identifier → keyword / type / plain
    if (isWordStart(ch)) {
      let j = i + 1;
      while (j < n && isWord(line[j])) j++;
      const word = line.slice(i, j);
      const cls = lang.keywords.has(word) ? "kw" : lang.types.has(word) ? "typ" : "";
      if (cls) push(word, cls);
      else plain += word;
      i = j;
      continue;
    }
    // anything else — accumulate as plain
    plain += ch;
    i++;
  }
  flush();
  return { toks, state: st };
}

// highlight lexes code into one Tok[] per line. A null lang (or plain formats)
// yields a single plain token per line. Every line gets at least one token so
// empty lines still render as a row.
export function highlight(code: string, lang: Lang | null): Tok[][] {
  const lines = code.split("\n");
  if (!lang) return lines.map((l) => [{ text: l, cls: "" }]);
  const out: Tok[][] = [];
  let st: State = { block: false, multi: null };
  for (const line of lines) {
    const r = tokenizeLine(line, lang, st);
    out.push(r.toks.length ? r.toks : [{ text: "", cls: "" }]);
    st = r.state;
  }
  return out;
}

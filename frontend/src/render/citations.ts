// A repo-relative path, a colon, and a line number (optionally a range):
// decode.go:143, internal/api/api.go:20, x.go:33-42, Makefile:12,
// docker/Dockerfile:3. The path is one of two shapes:
//   - a path WITH an extension, so times (3:42) and versions (1.19) do not
//     match; it may begin with a single dot so dot-directories resolve
//     (.github/workflows/ci.yml:12), and its first char is otherwise a word
//     char (not / or -) — which is why the pattern cannot lead with \b, which
//     would drop the leading dot of .github paths;
//   - an extensionless well-known file name (Makefile, Dockerfile, CODEOWNERS,
//     …), optionally under directories, with a word boundary before the name
//     so myMakefile:3 is not a citation of Makefile.
// IDENTICAL to internal/report/citation.go's pattern — the two must stay
// character-for-character the same, or a citation clickable in one place is
// dead in the other.
//
// The capture groups are the contract consumers key on: [1] the path (either
// shape — the alternation is non-capturing), [2] the START line — a range's
// end is deliberately not captured, so x.go:33-42 resolves to line 33, the
// same rule the linkifier (Markdown.tsx) and the Go extractor apply.
//
// Pure (no React/mermaid imports) so the pattern is unit-testable without the
// render stack's side effects.
export const CITATION =
  /((?:\.?[\w][\w.\-/]*\.[a-zA-Z][a-zA-Z0-9]{0,9})|(?:(?:[\w.\-]+\/)*\b(?:Makefile|GNUmakefile|Dockerfile|Containerfile|Justfile|justfile|Procfile|Gemfile|Rakefile|Vagrantfile|Jenkinsfile|CODEOWNERS))):(\d+)(?:-\d+)?\b/g;

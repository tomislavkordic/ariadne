import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";

// Deliberately narrow: the React Hooks rules, which catch real
// stale-closure / conditional-hook bugs in a heavily stateful UI, plus ONE
// type-aware rule — not a style/formatting layer (gofmt-style bikeshedding
// isn't the goal, and the frontend has no prettier).
//
// NOTE on the severities below: `npm run lint` passes --max-warnings 0, so a
// warning fails the gate exactly like an error — the levels here are only about
// how a violation reads locally, not whether it is tolerated. The effects that
// intentionally omit deps pass because they carry an inline
// eslint-disable-next-line with a reason, NOT because exhaustive-deps is a warn.
//
// no-floating-promises is the type-aware rule (projectService loads the
// tsconfig; the pass adds well under a second to the lint). Every bridge call
// returns a promise, and a rejection nobody handles is a failure nobody sees
// — the shell's rule is that every failure reaches the log, a notice or the
// banner. A call whose callee already handles its own rejection is marked
// `void` with a comment naming why.
export default tseslint.config(
  { ignores: ["dist/**", "wailsjs/**", "node_modules/**"] },
  {
    files: ["src/**/*.{ts,tsx}"],
    plugins: { "react-hooks": reactHooks, "@typescript-eslint": tseslint.plugin },
    languageOptions: {
      parser: tseslint.parser,
      parserOptions: { ecmaFeatures: { jsx: true }, projectService: true, tsconfigRootDir: import.meta.dirname },
    },
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      "@typescript-eslint/no-floating-promises": "error",
    },
  },
);

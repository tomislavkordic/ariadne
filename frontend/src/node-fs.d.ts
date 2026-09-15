// The project ships no @types/node (dependency budget: dev deps are vitest,
// eslint, typescript-eslint, eslint-plugin-react-hooks). style.test.ts reads
// the stylesheet off disk because vitest replaces CSS imports — `?raw`
// included — with empty modules; this declares the one call it uses.
declare module "node:fs" {
  export function readFileSync(path: string | URL, encoding: "utf8"): string;
}

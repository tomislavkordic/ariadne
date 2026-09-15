// The one pretty-printer for a json-kind report, shared by the in-app renderer
// (render/Json.tsx) and the exports (render/exportHtml.ts), so the pane and the
// exported page can never disagree on how the same document reads. Pure and
// tested: the store never saves an invalid document (module.Validate), so the
// raw fallback can only ever meet a hand-edited file — and it must not throw.
export interface PrettyJson {
  text: string;
  /** false when the body did not parse and `text` is the raw source. */
  parsed: boolean;
}

export function prettyJson(source: string): PrettyJson {
  try {
    return { text: JSON.stringify(JSON.parse(source), null, 2), parsed: true };
  } catch {
    return { text: source, parsed: false };
  }
}

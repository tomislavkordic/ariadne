// The frontend half of the engine's real-mermaid validation: the backend
// emits `mermaid:check` {id, source}, useEngineEvents.ts answers `mermaid:verdict`
// {id, ok, error} using the SAME mermaid the report pane renders with — the
// parser whose rejection is the failure being prevented. The verdict shaping
// is a pure function so the one behavior that matters (a rejection carries
// the parser's own message, the retry prompt's feedback) is unit-testable
// without a DOM; mermaid.parse itself only runs in the webview.

export type MermaidParse = (source: string) => Promise<unknown>;

export interface MermaidVerdict {
  ok: boolean;
  /** The parser's own message when ok is false; "" when it parsed. */
  error: string;
}

export async function mermaidVerdict(
  parse: MermaidParse,
  source: string,
): Promise<MermaidVerdict> {
  try {
    await parse(source);
    return { ok: true, error: "" };
  } catch (e) {
    // Backstop for a parser that rejects without a message: the backend
    // appends this text to the retry prompt, and an empty rejection would
    // tell the agent "invalid" with no fix to make.
    const msg = e instanceof Error ? e.message : String(e);
    return { ok: false, error: msg.trim() || "the mermaid parser rejected the diagram without a message" };
  }
}

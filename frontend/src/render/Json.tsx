import { useMemo } from "react";
import { prettyJson } from "./prettyJson";

// A json-kind report: the document pretty-printed (prettyJson.ts, shared with
// the exports), as a text node — there is no HTML boundary to cross. Memoized
// on the source: ReportView re-renders once a second while a run is in flight,
// and a large document must not be parsed and re-serialised each tick. Lines
// WRAP (pre.json in style.css): the reading pane clips sideways, so an
// unbroken 600-character string value would otherwise lose its tail.
//
// Citations inside string values are deliberately not linkified: rewriting
// inside a JSON document would change the document.
export function Json({ source }: { source: string }) {
  const { text, parsed } = useMemo(() => prettyJson(source), [source]);
  return (
    <>
      {!parsed && (
        <p className="muted small-text">
          This body is not valid JSON, so it is shown as stored. The store never
          saves an invalid document, so the file was changed after it was written.
        </p>
      )}
      <pre className="prose mono json">{text}</pre>
    </>
  );
}

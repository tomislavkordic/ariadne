// Ranking for the file picker's filter (FilePickDialog). Extracted pure
// because the top match is what Enter runs — a paid action — so the order is
// worth pinning (fileMatch.test.ts).
//
// Three tiers, original order within each: basename starts with the query,
// basename contains it, only the directory part contains it. A plain substring
// filter put a license file whose DIRECTORY matched above the source file the
// query named.

/** A path with its lowercase forms precomputed, so a large repository is
 * lowercased once per load rather than once per keystroke. */
export interface IndexedFile {
  path: string;
  lower: string;
  base: string;
}

export function indexFiles(files: readonly string[]): IndexedFile[] {
  return files.map((f) => {
    const lower = f.toLowerCase();
    return { path: f, lower, base: lower.slice(lower.lastIndexOf("/") + 1) };
  });
}

/** Ranked matches over a prepared index (what the picker calls per keystroke). */
export function matchIndexed(index: readonly IndexedFile[], query: string): string[] {
  const q = query.trim().toLowerCase();
  if (!q) return index.map((f) => f.path);
  const tiers: string[][] = [[], [], []];
  for (const f of index) {
    if (!f.lower.includes(q)) continue;
    if (f.base.startsWith(q)) tiers[0].push(f.path);
    else if (f.base.includes(q)) tiers[1].push(f.path);
    else tiers[2].push(f.path);
  }
  return tiers.flat();
}

/** Ranked matches over plain paths (indexes on the fly; the tests' entry point). */
export function matchFiles(files: readonly string[], query: string): string[] {
  return matchIndexed(indexFiles(files), query);
}

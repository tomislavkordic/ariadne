// mapLimit runs `fn` over `items` with at most `limit` in flight, preserving
// order in the result. The handbook export uses it for its per-commit
// freshness calls: each is a git subprocess on the Go side, and a plain
// Promise.all over a full handbook's distinct commits spawned all of them at
// once — the same fan-out invariant 08 bounds inside the engine, driven here
// from the frontend. Rejections are the caller's to handle per item (pass a fn
// that catches), so one failure cannot abort the rest.
export async function mapLimit<T, R>(
  items: readonly T[],
  limit: number,
  fn: (item: T, index: number) => Promise<R>,
): Promise<R[]> {
  const n = Math.max(1, Math.floor(limit));
  const out: R[] = new Array(items.length);
  let next = 0;
  const worker = async () => {
    while (next < items.length) {
      const i = next++;
      out[i] = await fn(items[i], i);
    }
  };
  await Promise.all(Array.from({ length: Math.min(n, items.length) }, worker));
  return out;
}

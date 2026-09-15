// Composer drafts per Q&A thread, kept for the session. The two docks share
// one JSX slot and are keyed per thread, so opening "Ask the codebase" over a
// report dock UNMOUNTS the report dock — and with the draft in component state,
// a half-typed question was gone. Session-only on purpose: a draft is not
// knowledge worth a file, it just must survive a dock swap or an Escape-close.
// Unbounded by design: one user-typed string per thread the user has opened
// this session — a few hundred bytes each at most, gone at relaunch.
const drafts = new Map<string, string>();

/** The saved draft for thread `key` ("" is the codebase-wide thread). */
export const draftFor = (key: string): string => drafts.get(key) ?? "";

/** Remember `text` for `key`; an empty text forgets the entry. */
export function setDraft(key: string, text: string): void {
  if (text) drafts.set(key, text);
  else drafts.delete(key);
}

/** For tests: forget everything. */
export const clearDrafts = (): void => drafts.clear();

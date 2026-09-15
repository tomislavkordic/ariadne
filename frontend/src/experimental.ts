// What this build marks EXPERIMENTAL, in one place so every surface that names
// an agent or a platform says the same thing (Settings → Agents and About, the
// Generate with… picker, the dry run's agent row, README and CLAUDE.md).
//
// Codex: the adapter ships and is tested, but has been exercised far less than
// Claude Code, has no turn ceiling (bounded by the wall clock and spend cap
// only) and reports tokens without dollars. Linux: hand-verified on one
// machine (Fedora, aarch64). Windows: the code cross-compiles and vets against the real
// syscall surface, but no Windows build has been run.

const EXPERIMENTAL_AGENTS: ReadonlySet<string> = new Set(["codex"]);

export const isExperimentalAgent = (id: string): boolean =>
  EXPERIMENTAL_AGENTS.has(id);

/** The platform's experimental label for a user-agent string, or null on
 *  macOS — the primary platform. Windows is named before Linux because a
 *  Windows UA also says "Linux" in some WebView2 builds only when spoofing;
 *  "Windows" itself never appears in a Linux UA. */
export function experimentalPlatform(ua: string): "Windows" | "Linux" | null {
  if (/Mac OS X|Macintosh/i.test(ua)) return null;
  if (/Windows/i.test(ua)) return "Windows";
  if (/Linux|X11/i.test(ua)) return "Linux";
  return null;
}

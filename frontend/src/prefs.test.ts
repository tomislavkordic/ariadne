import { describe, it, expect, beforeEach } from "vitest";
import { PROJECT_PREF_KEYS, forgetProjectPrefs, load, pick, remove, save } from "./prefs";

// vitest runs in the node env (no jsdom), so stand up a minimal localStorage.
const store = new Map<string, string>();
beforeEach(() => {
  store.clear();
  (globalThis as { localStorage?: unknown }).localStorage = {
    getItem: (k: string) => (store.has(k) ? store.get(k)! : null),
    setItem: (k: string, v: string) => void store.set(k, v),
    removeItem: (k: string) => void store.delete(k),
  };
});

describe("load/save", () => {
  it("namespaces every key under clew. and falls back to the default", () => {
    expect(load("mode", "dark")).toBe("dark"); // absent → default
    save("mode", "light");
    expect(store.get("clew.mode")).toBe("light"); // prefix applied on write
    expect(load("mode", "dark")).toBe("light");
  });
});

describe("forgetProjectPrefs", () => {
  it("drops exactly the removed project's per-project prefs", () => {
    for (const k of PROJECT_PREF_KEYS) store.set(`clew.${k}.proj-a`, "1");
    forgetProjectPrefs("proj-a");
    for (const k of PROJECT_PREF_KEYS)
      expect(store.has(`clew.${k}.proj-a`)).toBe(false);
  });

  // The reason the key list is explicit rather than a suffix/prefix match: a
  // sloppy "delete anything containing the project id" would take the shared
  // per-module params and the singleton current-project key with it.
  it("never touches per-module params, the clew.project singleton, or another project", () => {
    store.set("clew.params.deep-dive", '{"topic":"x"}'); // shared across projects
    store.set("clew.project", "proj-a"); // singleton, not project-keyed
    store.set("clew.read.proj-b", "keep-me"); // a different project
    store.set("clew.read.proj-a", "drop-me");

    forgetProjectPrefs("proj-a");

    expect(store.get("clew.params.deep-dive")).toBe('{"topic":"x"}');
    expect(store.get("clew.project")).toBe("proj-a");
    expect(store.get("clew.read.proj-b")).toBe("keep-me");
    expect(store.has("clew.read.proj-a")).toBe(false);
  });

  it("remove drops exactly the named key and is silent when it is absent", () => {
    save("staledismiss.p1", "abc");
    save("staledismiss.p2", "def");
    remove("staledismiss.p1");
    expect(load("staledismiss.p1", "none")).toBe("none");
    expect(load("staledismiss.p2", "none")).toBe("def");
    expect(() => remove("staledismiss.p1")).not.toThrow();
  });

  it("is a no-op for a project with nothing stored", () => {
    store.set("clew.read.other", "1");
    forgetProjectPrefs("never-seen");
    expect(store.size).toBe(1);
  });
});

describe("pick", () => {
  it("accepts a known value and falls back to the default for anything else", () => {
    const tabs = ["modules", "reports", "repository"] as const;
    expect(pick("reports", tabs, "modules")).toBe("reports");
    expect(pick("bogus", tabs, "modules")).toBe("modules");
    expect(pick("", tabs, "modules")).toBe("modules");
  });
});

describe("storage failures", () => {
  it("load falls back, and save and remove are silent, when localStorage throws", () => {
    const thrower = {
      getItem: () => {
        throw new Error("blocked");
      },
      setItem: () => {
        throw new Error("quota");
      },
      removeItem: () => {
        throw new Error("blocked");
      },
    };
    const prev = (globalThis as { localStorage?: unknown }).localStorage;
    (globalThis as { localStorage?: unknown }).localStorage = thrower;
    try {
      expect(load("mode", "dark")).toBe("dark");
      expect(() => save("mode", "light")).not.toThrow();
      expect(() => remove("mode")).not.toThrow();
      expect(() => forgetProjectPrefs("p")).not.toThrow();
    } finally {
      (globalThis as { localStorage?: unknown }).localStorage = prev;
    }
  });
});

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { setTheme } from "./theme";

describe("theme", () => {
  const store = new Map<string, string>();
  const attrs = new Map<string, string>();
  const g = globalThis as Record<string, unknown>;

  beforeEach(() => {
    store.clear();
    attrs.clear();
    g.localStorage = {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => store.set(k, v),
      removeItem: (k: string) => store.delete(k),
    };
    g.document = {
      documentElement: {
        setAttribute: (k: string, v: string) => attrs.set(k, v),
        removeAttribute: (k: string) => attrs.delete(k),
      },
    };
  });
  afterEach(() => {
    delete g.localStorage;
    delete g.document;
  });

  it("saves the choice and applies it to the page", () => {
    setTheme("dark");
    expect(store.get("tk-theme")).toBe("dark");
    expect(attrs.get("data-theme")).toBe("dark");
    setTheme("light");
    expect(attrs.get("data-theme")).toBe("light");
  });

  it("follows the system again when asked", () => {
    setTheme("dark");
    setTheme("system");
    expect(store.has("tk-theme")).toBe(false);
    expect(attrs.has("data-theme")).toBe(false);
  });

  it("still applies the theme when storage is blocked", () => {
    g.localStorage = {
      getItem: () => {
        throw new Error("blocked");
      },
      setItem: () => {
        throw new Error("blocked");
      },
      removeItem: () => {
        throw new Error("blocked");
      },
    };
    expect(() => setTheme("dark")).not.toThrow();
    expect(attrs.get("data-theme")).toBe("dark");
  });
});

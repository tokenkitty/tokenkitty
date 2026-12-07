import { useCallback, useSyncExternalStore } from "react";

// Light, dark, or the system's choice. The choice is kept in this browser
// only; public/theme.js applies it before the first paint.

export type Theme = "system" | "light" | "dark";

const key = "tk-theme";
const listeners = new Set<() => void>();

function read(): Theme {
  try {
    const t = localStorage.getItem(key);
    return t === "light" || t === "dark" ? t : "system";
  } catch {
    return "system";
  }
}

function systemDark(): boolean {
  return typeof window !== "undefined" && window.matchMedia?.("(prefers-color-scheme: dark)").matches === true;
}

/** Sets the theme: saved, applied to the page, and announced to every hook. */
export function setTheme(t: Theme): void {
  try {
    if (t === "system") localStorage.removeItem(key);
    else localStorage.setItem(key, t);
  } catch {
    // storage blocked: the choice lasts until the page reloads
  }
  if (t === "system") document.documentElement.removeAttribute("data-theme");
  else document.documentElement.setAttribute("data-theme", t);
  current = t;
  for (const fn of listeners) fn();
}

let current: Theme | null = null;

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  const media = typeof window !== "undefined" ? window.matchMedia?.("(prefers-color-scheme: dark)") : undefined;
  media?.addEventListener("change", fn);
  return () => {
    listeners.delete(fn);
    media?.removeEventListener("change", fn);
  };
}

function snapshot(): string {
  if (current === null) current = read();
  return `${current}:${current === "dark" || (current === "system" && systemDark()) ? "dark" : "light"}`;
}

/** The chosen theme, whether the page is dark right now, and a setter. */
export function useTheme(): { theme: Theme; dark: boolean; setTheme: (t: Theme) => void } {
  const snap = useSyncExternalStore(subscribe, snapshot, () => "system:light");
  const [theme, mode] = snap.split(":") as [Theme, string];
  return { theme, dark: mode === "dark", setTheme: useCallback((t: Theme) => setTheme(t), []) };
}

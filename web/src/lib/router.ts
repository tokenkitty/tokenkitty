import { useSyncExternalStore } from "react";

// A tiny router over the History API: the dashboard has a handful of pages, and
// the server already serves index.html for every app route.

const listeners = new Set<() => void>();

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  window.addEventListener("popstate", fn);
  return () => {
    listeners.delete(fn);
    window.removeEventListener("popstate", fn);
  };
}

function snapshot(): string {
  return window.location.pathname + window.location.search;
}

function serverSnapshot(): string {
  return "/";
}

/** The current path and query string, e.g. "/people?from=2026-11-01". */
export function useLocation(): { path: string; search: string } {
  const loc = useSyncExternalStore(subscribe, snapshot, serverSnapshot);
  const i = loc.indexOf("?");
  return i < 0 ? { path: loc, search: "" } : { path: loc.slice(0, i), search: loc.slice(i) };
}

export function navigate(to: string, { replace = false } = {}): void {
  if (to === snapshot()) return;
  if (replace) {
    window.history.replaceState(null, "", to);
  } else {
    window.history.pushState(null, "", to);
  }
  for (const fn of listeners) fn();
}

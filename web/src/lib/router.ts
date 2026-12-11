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

/** What the Manage page marks itself with in the page switch. It has no "/", so no URL can equal it. */
export const MANAGE_PAGE = "manage";

/** The Manage tab a path points at ("/manage/people" gives "people"): only for admins, and only for a real tab. */
export function manageTabOf<T extends string>(path: string, isAdmin: boolean, tabs: readonly T[]): T | null {
  if (!isAdmin || !path.startsWith("/manage/")) return null;
  const tab = path.slice("/manage/".length);
  return tabs.find((t) => t === tab) ?? null;
}

/** The page to show: the Manage page, nothing for a page a developer may not see, or the path itself. */
export function pageKey(path: string, managing: boolean, hidden: boolean): string {
  return managing ? MANAGE_PAGE : hidden ? "" : path;
}

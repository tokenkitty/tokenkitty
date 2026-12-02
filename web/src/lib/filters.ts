// Report filters live in the URL query string, so a view can be bookmarked,
// shared, and kept when moving between pages.

export const listKeys = ["tool", "team_id", "person_id", "repo", "model", "billing_mode"] as const;
export type ListKey = (typeof listKeys)[number];

export interface Filters {
  /** Inclusive dates (YYYY-MM-DD) in the org's reporting time zone. Unset: the last 30 days. */
  from?: string;
  to?: string;
  lists: Record<ListKey, string[]>;
}

export function emptyLists(): Record<ListKey, string[]> {
  return { tool: [], team_id: [], person_id: [], repo: [], model: [], billing_mode: [] };
}

const dateRe = /^\d{4}-\d{2}-\d{2}$/;

export function parseFilters(search: string): Filters {
  const q = new URLSearchParams(search);
  const lists = emptyLists();
  for (const k of listKeys) {
    lists[k] = q.getAll(k).filter((v) => v !== "");
  }
  const from = q.get("from") ?? "";
  const to = q.get("to") ?? "";
  return { from: dateRe.test(from) ? from : undefined, to: dateRe.test(to) ? to : undefined, lists };
}

/** Returns the query string for filters ("" or "?…"), with extra parameters first. */
export function toSearch(f: Filters, extra: Record<string, string> = {}): string {
  const q = new URLSearchParams(extra);
  if (f.from) q.set("from", f.from);
  if (f.to) q.set("to", f.to);
  for (const k of listKeys) {
    for (const v of f.lists[k]) q.append(k, v);
  }
  const s = q.toString();
  return s ? `?${s}` : "";
}

export function withList(f: Filters, key: ListKey, values: string[]): Filters {
  return { ...f, lists: { ...f.lists, [key]: values } };
}

export function hasListFilters(f: Filters): boolean {
  return listKeys.some((k) => f.lists[k].length > 0);
}

/** Today's date in a time zone, as YYYY-MM-DD. */
export function todayIn(tz: string, now: Date = new Date()): string {
  try {
    return new Intl.DateTimeFormat("en-CA", { timeZone: tz, year: "numeric", month: "2-digit", day: "2-digit" }).format(now);
  } catch {
    return now.toISOString().slice(0, 10);
  }
}

export function addDays(date: string, n: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}

/** Days from `from` to `to`, both included. */
export function daysBetween(from: string, to: string): number {
  return Math.round((Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86_400_000) + 1;
}

export const presets = [
  { id: "7d", label: "Last 7 days" },
  { id: "30d", label: "Last 30 days" },
  { id: "90d", label: "Last 90 days" },
  { id: "mtd", label: "Month to date" },
] as const;
export type PresetId = (typeof presets)[number]["id"];

export function presetRange(id: PresetId, tz: string, now: Date = new Date()): { from: string; to: string } {
  const to = todayIn(tz, now);
  switch (id) {
    case "7d":
      return { from: addDays(to, -6), to };
    case "30d":
      return { from: addDays(to, -29), to };
    case "90d":
      return { from: addDays(to, -89), to };
    case "mtd":
      return { from: `${to.slice(0, 8)}01`, to };
  }
}

/** The preset a filter's dates match, or "custom". No dates means the server default, 30 days. */
export function activePreset(f: Filters, tz: string, now: Date = new Date()): PresetId | "custom" {
  if (!f.from && !f.to) return "30d";
  for (const p of presets) {
    const r = presetRange(p.id, tz, now);
    if (r.from === f.from && r.to === f.to) return p.id;
  }
  return "custom";
}

/** The range a filter covers: its dates, or the server's default of the last 30 days. */
export function effectiveRange(f: Filters, tz: string, now: Date = new Date()): { from: string; to: string } {
  const to = f.to ?? todayIn(tz, now);
  return { from: f.from ?? addDays(to, -29), to };
}

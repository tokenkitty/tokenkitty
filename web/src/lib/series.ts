import type { Point } from "./api";
import { addDays } from "./filters";

// Each tool keeps its color slot whatever is on screen (color follows the
// entity, never its rank). Tools beyond the slots fold into "other".
export const seriesOrder = ["claude_code", "codex", "antigravity", "opencode", "cursor", "copilot", "gemini_cli"] as const;
export const OTHER = "other";

export function seriesColor(key: string): string {
  const i = (seriesOrder as readonly string[]).indexOf(key);
  return i >= 0 ? `var(--series-${i + 1})` : "var(--series-other)";
}

export type Measure = "real" | "api_equivalent";

export interface ChartRow {
  period: string;
  [series: string]: number | string;
}

/**
 * Turns report points into one row per period with a number per series,
 * filling periods with no usage with zeros so gaps show as gaps.
 */
export function pivot(points: Point[], measure: Measure, from: string, to: string, interval: "day" | "week"): { rows: ChartRow[]; series: string[] } {
  const known = new Set<string>(seriesOrder);
  const byPeriod = new Map<string, Record<string, number>>();
  const present = new Set<string>();
  for (const p of points) {
    const key = known.has(p.key) ? p.key : OTHER;
    const value = Number(measure === "real" ? p.cost_real_usd : p.cost_api_equivalent_usd);
    if (!Number.isFinite(value)) continue;
    const row = byPeriod.get(p.period) ?? {};
    row[key] = (row[key] ?? 0) + value;
    byPeriod.set(p.period, row);
    if (value !== 0) present.add(key);
  }
  const series = [...seriesOrder.filter((k) => present.has(k)), ...(present.has(OTHER) ? [OTHER] : [])];

  const rows: ChartRow[] = [];
  for (const period of periods(from, to, interval)) {
    const values = byPeriod.get(period) ?? {};
    const row: ChartRow = { period };
    for (const s of series) row[s] = round(values[s] ?? 0);
    rows.push(row);
  }
  return { rows, series };
}

/** The periods of a range: every day, or the Monday of every ISO week. */
export function periods(from: string, to: string, interval: "day" | "week"): string[] {
  let start = from;
  if (interval === "week") {
    const dow = (new Date(`${from}T00:00:00Z`).getUTCDay() + 6) % 7; // Monday = 0
    start = addDays(from, -dow);
  }
  const step = interval === "week" ? 7 : 1;
  const out: string[] = [];
  for (let d = start; d <= to && out.length < 800; d = addDays(d, step)) out.push(d);
  return out;
}

function round(n: number): number {
  return Math.round(n * 1e6) / 1e6;
}

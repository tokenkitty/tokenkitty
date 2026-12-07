// Client for the Tokenkitty API. Money values are decimal strings with six
// places, exactly as the server sends them.

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

/** Calls the API on the same origin, with the session cookie. */
export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (init.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  const res = await fetch(path, { credentials: "same-origin", ...init, headers });
  if (!res.ok) {
    let code = `http_${res.status}`;
    let message = res.statusText || "request failed";
    try {
      const body = (await res.json()) as { error?: { code?: string; message?: string } };
      code = body.error?.code ?? code;
      message = body.error?.message ?? message;
    } catch {
      // not a JSON error body
    }
    throw new ApiError(res.status, code, message);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

export type Role = "admin" | "viewer" | "self";

export interface Me {
  user: { id: string; email: string; role: Role; person_id: string | null };
  org?: { name: string; reporting_tz: string };
}

export interface Tokens {
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
  reasoning: number;
}

/** Fields every report response repeats. */
export interface ReportRange {
  from: string;
  to: string;
  reporting_tz: string;
  boundary_warning: boolean;
}

export interface Summary extends ReportRange {
  cost_real_usd: string;
  cost_api_equivalent_usd: string;
  cost_estimated_share: number | null;
  tokens: Tokens;
  sessions: number;
  active_people: number;
  unpriced_events: number;
  /** The part of cost_real_usd that is subscription or seat plan fees. */
  cost_plan_fees_usd: string;
  /** Plans used in the range with no known price; their fees are missing. */
  unpriced_plans: string[];
  previous: {
    from: string;
    to: string;
    cost_real_usd: string;
    cost_api_equivalent_usd: string;
    tokens: Tokens;
    sessions: number;
    active_people: number;
  };
}

export type Dimension = "person" | "team" | "repo" | "model" | "tool";

export interface Point {
  period: string;
  key: string;
  label: string;
  cost_real_usd: string;
  cost_api_equivalent_usd: string;
  tokens: Tokens;
}

export interface Timeseries extends ReportRange {
  interval: "day" | "week";
  group_by: Dimension | "";
  points: Point[];
}

export interface BreakdownRow {
  key: string;
  label: string;
  cost_real_usd: string;
  cost_api_equivalent_usd: string;
  share: number;
  tokens: Tokens;
  sessions: number;
  /** Parts of cost_real_usd: estimated from list prices, and plan fees. The rest was billed by the vendor. */
  cost_estimated_usd: string;
  cost_plan_fees_usd: string;
}

export interface Breakdown extends ReportRange {
  dimension: Dimension;
  rows: BreakdownRow[];
  total: { cost_real_usd: string; cost_api_equivalent_usd: string };
}

/** A repo's spend and merged PRs; per-PR figures only from min_merged_prs on (D60). */
export interface RepoEfficiency {
  repo: string;
  merged_prs: number;
  cost_real_usd: string;
  cost_api_equivalent_usd: string;
  cost_real_per_pr_usd: string | null;
  cost_api_equivalent_per_pr_usd: string | null;
}

export interface Efficiency extends ReportRange {
  min_merged_prs: number;
  merged_prs: number;
  repos: RepoEfficiency[];
}

/** One session's metadata. Its cost is before reconciliation with vendor billing: rank by it, never add it up (D16). */
export interface Session {
  source: string;
  session_id: string;
  tool: string;
  repo: string;
  person_key: string;
  person: string;
  models: string[];
  started_at: string;
  last_seen_at: string;
  duration_seconds: number;
  events: number;
  tokens: number;
  cost_before_reconciliation_usd: string;
}

export interface Sessions extends ReportRange {
  sessions: Session[];
}

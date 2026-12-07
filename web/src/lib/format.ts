// Display formatting. Values are rounded for reading only; sums are done by the server.

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 2 });
const usdSmall = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 4, maximumFractionDigits: 4 });
const compact = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
const whole = new Intl.NumberFormat("en-US");

/** Formats a money string such as "1234.500000" as "$1,234.50"; amounts under a cent keep 4 places. */
export function formatUSD(amount: string | number): string {
  const n = typeof amount === "number" ? amount : Number(amount);
  if (!Number.isFinite(n)) return "–";
  if (n !== 0 && Math.abs(n) < 0.01) return usdSmall.format(n);
  return usd.format(n);
}

/** Compact axis labels: $0, $12, $1.2K. */
export function formatUSDAxis(n: number): string {
  if (Math.abs(n) >= 1000) return `$${compact.format(n)}`;
  return `$${Number.isInteger(n) ? n : n.toFixed(2)}`;
}

export function formatCount(n: number): string {
  return Math.abs(n) >= 10_000 ? compact.format(n) : whole.format(n);
}

export function formatPercent(share: number): string {
  const p = share * 100;
  if (p > 0 && p < 0.1) return "<0.1%";
  return `${p >= 10 || p === 0 ? Math.round(p) : p.toFixed(1)}%`;
}

/** Change from `prev` to `cur`, e.g. "+12%" or "−8%"; null when there was nothing before. */
export function formatChange(cur: number, prev: number): string | null {
  if (prev === 0) return null;
  const pct = ((cur - prev) / prev) * 100;
  if (Math.abs(pct) < 0.5) return "±0%";
  const r = Math.abs(pct) >= 10 ? Math.round(pct) : Number(pct.toFixed(1));
  return r > 0 ? `+${r}%` : `−${Math.abs(r)}%`;
}

const shortDate = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
const longDate = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });

/** "2026-11-02" → "Nov 2". */
export function formatDay(date: string): string {
  return shortDate.format(new Date(`${date}T00:00:00Z`));
}

/** "2026-11-02" → "Nov 2, 2026". */
export function formatDate(date: string): string {
  return longDate.format(new Date(`${date}T00:00:00Z`));
}

/** "Nov 1 – Nov 30, 2026". */
export function formatRange(from: string, to: string): string {
  const a = new Date(`${from}T00:00:00Z`);
  const b = new Date(`${to}T00:00:00Z`);
  const first = a.getUTCFullYear() === b.getUTCFullYear() ? shortDate.format(a) : longDate.format(a);
  return `${first} – ${longDate.format(b)}`;
}

const toolNames: Record<string, string> = {
  claude_code: "Claude Code",
  codex: "Codex",
  antigravity: "Antigravity",
  opencode: "OpenCode",
  cursor: "Cursor",
  copilot: "GitHub Copilot",
  gemini_cli: "Gemini CLI",
};

export function toolName(key: string): string {
  return toolNames[key] ?? key;
}

const planWords: Record<string, string> = { chatgpt: "ChatGPT", claude: "Claude" };

/** "claude_max_5x" → "Claude Max 5x", "chatgpt_plus" → "ChatGPT Plus". */
export function planName(plan: string): string {
  return plan
    .split("_")
    .filter(Boolean)
    .map((w) => planWords[w] ?? (/^\d/.test(w) ? w : w[0].toUpperCase() + w.slice(1)))
    .join(" ");
}

const actorKinds: Record<string, string> = {
  device: "device",
  email: "email",
  vendor_user: "vendor user",
  api_key: "API key",
  github_login: "GitHub login",
  unknown: "source",
};

/** The label a breakdown or series row is shown with. */
export function rowLabel(dimension: string, key: string, label: string): string {
  if (dimension === "tool") return toolName(key);
  if (dimension === "model" && key.startsWith("plan:")) return `${planName(key.slice(5))} plan fee`;
  if (key === "") {
    return { repo: "No repo", team: "No team", model: "No model", person: "Unknown" }[dimension] ?? "None";
  }
  if (dimension === "repo" && key.startsWith("local/")) return `Local repo ${key.slice(6)}`;
  // the server names people-less actors "Unassigned <kind> <value>"
  const m = dimension === "person" ? /^Unassigned (\w+) (.*)$/.exec(label) : null;
  if (m && actorKinds[m[1]]) return `Unassigned ${actorKinds[m[1]]}: ${m[2]}`;
  return label || key;
}

const relative = new Intl.RelativeTimeFormat("en-US", { numeric: "auto" });
const fullTime = new Intl.DateTimeFormat("en-US", { dateStyle: "medium", timeStyle: "short" });

/** "just now", "5 minutes ago", "yesterday", "3 days ago"; older than a week shows the date. */
export function formatAgo(iso: string, now: Date = new Date()): string {
  const t = new Date(iso);
  const s = Math.round((t.getTime() - now.getTime()) / 1000);
  const a = Math.abs(s);
  if (a < 45) return "just now";
  if (a < 3600) return relative.format(Math.round(s / 60), "minute");
  if (a < 86_400) return relative.format(Math.round(s / 3600), "hour");
  if (a < 7 * 86_400) return relative.format(Math.round(s / 86_400), "day");
  return formatDate(t.toISOString().slice(0, 10));
}

/** "Dec 7, 2026, 10:59 AM" in the viewer's time zone. */
export function formatTime(iso: string): string {
  return fullTime.format(new Date(iso));
}

/** "45 s", "12 min", "1 h 30 min", "2 d 3 h". */
export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d} d ${h % 24} h` : `${d} d`;
}

export interface CostBasis {
  tone: "ok" | "warn" | "accent" | "neutral";
  label: string;
  title: string;
}

/** Where most of a row's cost comes from, for its badge; null when there is no cost. */
export function costBasis(row: { cost_real_usd: string; cost_api_equivalent_usd: string; cost_estimated_usd?: string; cost_plan_fees_usd?: string }): CostBasis | null {
  const real = Number(row.cost_real_usd);
  const equiv = Number(row.cost_api_equivalent_usd);
  if (!(real > 0)) {
    return equiv > 0 ? { tone: "neutral", label: "Plan usage", title: "Covered by a subscription or seat: valued at API list prices, not money spent." } : null;
  }
  if (Number(row.cost_plan_fees_usd ?? 0) / real >= 0.5) {
    return { tone: "accent", label: "Plan fees", title: "Mostly subscription or seat fees." };
  }
  if (Number(row.cost_estimated_usd ?? 0) / real >= 0.5) {
    return { tone: "warn", label: "Estimated", title: "Mostly estimated from list prices, because no vendor reported a cost." };
  }
  return { tone: "ok", label: "Billed", title: "Mostly billed or reported by the vendor." };
}

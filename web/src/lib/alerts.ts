import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { daysBetween } from "./filters";
import type { Tone } from "../components/ui";

// Budgets, notification channels, the runaway-session rule and the alert
// history (M4.1). Budget spend is real cost only (D55).

export type Scope = "org" | "team" | "person" | "repo";
export type Period = "day" | "week" | "month";

export interface Budget {
  id: string;
  scope: Scope;
  scope_id: string | null;
  scope_label: string | null;
  period: Period;
  amount_usd: string;
  thresholds: number[];
  channels: string[];
  status: { period_key: string; from: string; to: string; spent_usd: string; percent: number } | null;
}

export interface BudgetChange {
  scope?: Scope;
  scope_id?: string;
  period?: Period;
  amount_usd?: string;
  thresholds?: number[];
  channels?: string[];
}

export type ChannelKind = "slack" | "webhook" | "email";

export interface Channel {
  id: string;
  kind: ChannelKind;
  name: string;
  hint: string;
  created_at: string;
}

export interface ChannelInput {
  kind?: ChannelKind;
  name?: string;
  url?: string;
  secret?: string;
  to?: string;
}

export interface Alert {
  id: string;
  kind: "budget_threshold" | "runaway_session";
  ref_id: string;
  period_key: string;
  threshold: number;
  title: string;
  text: string;
  data: Record<string, unknown>;
  status: "pending" | "sent" | "failed" | "no_channels" | "superseded";
  attempts: number;
  last_error: string | null;
  created_at: string;
  sent_at: string | null;
}

export interface RunawayRule {
  max_session_usd: string | null;
  max_tokens_per_hour: number | null;
  channels: string[];
  updated_at: string | null;
}

const json = (method: string, body?: unknown): RequestInit => ({ method, body: body === undefined ? undefined : JSON.stringify(body) });

export function useBudgets() {
  return useQuery({ queryKey: ["budgets"], queryFn: () => api<{ budgets: Budget[] }>("/api/v1/budgets").then((r) => r.budgets) });
}

function useInvalidating<A, R>(keys: string[][], fn: (args: A) => Promise<R>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => {
      for (const queryKey of keys) void client.invalidateQueries({ queryKey });
    },
  });
}

export function useCreateBudget() {
  return useInvalidating([["budgets"]], (b: BudgetChange) => api<{ budget: Budget }>("/api/v1/budgets", json("POST", b)));
}

export function useUpdateBudget() {
  return useInvalidating([["budgets"]], ({ id, change }: { id: string; change: BudgetChange }) =>
    api<{ budget: Budget }>(`/api/v1/budgets/${id}`, json("PATCH", change)),
  );
}

export function useDeleteBudget() {
  return useInvalidating([["budgets"]], (id: string) => api<void>(`/api/v1/budgets/${id}`, json("DELETE")));
}

export function useChannels(enabled = true) {
  return useQuery({
    queryKey: ["admin", "channels"],
    queryFn: () => api<{ channels: Channel[]; secret_key_set: boolean; email_enabled: boolean }>("/api/v1/channels"),
    enabled,
  });
}

// deleting a channel also takes it off budgets and the runaway rule
const channelKeys = [["admin", "channels"], ["budgets"], ["alerts", "runaway"]];

export function useCreateChannel() {
  return useInvalidating(channelKeys, (c: ChannelInput) => api<{ channel: Channel }>("/api/v1/channels", json("POST", c)));
}

export function useDeleteChannel() {
  return useInvalidating(channelKeys, (id: string) => api<void>(`/api/v1/channels/${id}`, json("DELETE")));
}

export function useTestChannel() {
  return useMutation({ mutationFn: (id: string) => api<{ ok: boolean; message?: string }>(`/api/v1/channels/${id}/test`, json("POST")) });
}

export function useAlertHistory() {
  return useQuery({ queryKey: ["alerts", "history"], queryFn: () => api<{ alerts: Alert[] }>("/api/v1/alerts").then((r) => r.alerts) });
}

export function useRunawayRule() {
  return useQuery({ queryKey: ["alerts", "runaway"], queryFn: () => api<{ rule: RunawayRule }>("/api/v1/alerts/runaway").then((r) => r.rule) });
}

export function useSetRunawayRule() {
  return useInvalidating([["alerts", "runaway"]], (r: { max_session_usd: string | null; max_tokens_per_hour: number | null; channels: string[] }) =>
    api<{ rule: RunawayRule }>("/api/v1/alerts/runaway", json("PUT", r)),
  );
}

/** "50, 80,100" → [50, 80, 100]; null if any part is not a whole percentage from 1 to 1000. */
export function parseThresholds(text: string): number[] | null {
  const parts = text
    .split(/[\s,]+/)
    .map((p) => p.replace(/%$/, ""))
    .filter(Boolean);
  if (parts.length === 0 || parts.length > 10) return null;
  const nums = parts.map(Number);
  if (nums.some((n) => !Number.isInteger(n) || n < 1 || n > 1000)) return null;
  const sorted = [...new Set(nums)].sort((a, b) => a - b);
  return sorted.length === nums.length ? sorted : null;
}

const periodWords: Record<Period, string> = { day: "Daily", week: "Weekly", month: "Monthly" };

export function periodName(p: Period): string {
  return periodWords[p] ?? p;
}

/** Who a budget is for: the org's name, a team, a person or a repo. */
export function budgetLabel(b: Pick<Budget, "scope" | "scope_label" | "scope_id">, orgName: string): string {
  if (b.scope === "org") return orgName;
  return b.scope_label || b.scope_id || "Unknown";
}

const scopeWords: Record<Scope, string> = { org: "Organization", team: "Team", person: "Person", repo: "Repo" };

export function scopeName(s: Scope): string {
  return scopeWords[s] ?? s;
}

const statusWords: Record<Alert["status"], string> = {
  pending: "Sending",
  sent: "Sent",
  failed: "Failed",
  no_channels: "History only",
  superseded: "Skipped",
};

export function alertStatus(s: Alert["status"]): string {
  return statusWords[s] ?? s;
}

const kindWords: Record<ChannelKind, string> = { slack: "Slack", webhook: "Webhook", email: "Email" };

export function channelKind(k: ChannelKind): string {
  return kindWords[k] ?? k;
}

export interface Pace {
  /** Days in the period after today. */
  daysLeft: number;
  /** Spend at the end of the period if it continues at the same daily rate; null on the last day or before the period. */
  projectedUSD: number | null;
}

/** Where a budget's spend is heading, from its period and today's date in the reporting time zone. */
export function pace(status: NonNullable<Budget["status"]>, today: string): Pace {
  const total = daysBetween(status.from, status.to);
  if (today < status.from) return { daysLeft: total, projectedUSD: null };
  if (today >= status.to) return { daysLeft: 0, projectedUSD: null };
  const elapsed = daysBetween(status.from, today);
  return { daysLeft: total - elapsed, projectedUSD: (Number(status.spent_usd) / elapsed) * total };
}

/** A budget's state for its pill: over, past a threshold, heading over, or on track. */
export function budgetState(b: Budget, p: Pace | null): { tone: Tone; label: string } {
  const pct = b.status?.percent ?? 0;
  if (!b.status) return { tone: "neutral", label: "No data" };
  if (pct >= 100) return { tone: "error", label: pct > 100 ? "Over budget" : "Budget used" };
  const crossed = b.thresholds.filter((t) => pct >= t && t < 100);
  if (crossed.length > 0) return { tone: "warn", label: `Past ${Math.max(...crossed)}%` };
  if (p?.projectedUSD != null && p.projectedUSD > Number(b.amount_usd)) return { tone: "warn", label: "Heading over" };
  return { tone: "ok", label: "On track" };
}

export function alertTone(s: Alert["status"]): Tone {
  return ({ pending: "accent", sent: "ok", failed: "error", no_channels: "warn", superseded: "neutral" } as const)[s] ?? "neutral";
}

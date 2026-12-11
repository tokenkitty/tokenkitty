import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";

// People, teams and actors (admins only). Changes apply to past reports at
// once, so every change also refreshes the cached reports.

export interface Person {
  id: string;
  display_name: string;
  primary_email: string | null;
  team_id: string | null;
  team_name: string | null;
  active: boolean;
  actors: number;
}

export interface Team {
  id: string;
  name: string;
  cost_center: string | null;
  people: number;
}

export interface Actor {
  id: string;
  kind: "device" | "email" | "vendor_user" | "api_key" | "github_login" | "unknown";
  value: string;
  person_id: string | null;
  person_name: string | null;
  device_os: string | null;
  first_seen_at: string;
  last_used_on: string | null;
  possible_double_count: boolean;
}

export type PersonChange = Partial<{ display_name: string; primary_email: string | null; team_id: string | null; active: boolean }>;
export type TeamChange = Partial<{ name: string; cost_center: string | null }>;

export function usePeople() {
  return useQuery({ queryKey: ["admin", "people"], queryFn: () => api<{ people: Person[] }>("/api/v1/people").then((r) => r.people) });
}

export function useTeams() {
  return useQuery({ queryKey: ["admin", "teams"], queryFn: () => api<{ teams: Team[] }>("/api/v1/teams").then((r) => r.teams) });
}

export function useActors(unassigned: boolean) {
  return useQuery({
    queryKey: ["admin", "actors", unassigned],
    queryFn: () => api<{ actors: Actor[] }>(`/api/v1/actors${unassigned ? "?unassigned=true" : ""}`).then((r) => r.actors),
  });
}

/** A mutation that refreshes admin lists and reports when it succeeds. */
function useAdminMutation<A, R>(fn: (args: A) => Promise<R>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["admin"] });
      void client.invalidateQueries({ queryKey: ["report"] });
    },
  });
}

const json = (method: string, body?: unknown): RequestInit => ({ method, body: body === undefined ? undefined : JSON.stringify(body) });

export function useCreatePerson() {
  return useAdminMutation((p: PersonChange & { display_name: string }) => api<{ person: Person }>("/api/v1/people", json("POST", p)));
}

export function useUpdatePerson() {
  return useAdminMutation(({ id, change }: { id: string; change: PersonChange }) =>
    api<{ person: Person }>(`/api/v1/people/${id}`, json("PATCH", change)),
  );
}

export function useDeletePerson() {
  return useAdminMutation((id: string) => api<void>(`/api/v1/people/${id}`, json("DELETE")));
}

/** What an erase removed (counts only). */
export type EraseResult = {
  events: number;
  sessions: number;
  daily_rows: number;
  actors: number;
  devices_revoked: number;
  alerts: number;
  budgets: number;
  pull_requests: number;
  removed_totals: boolean;
};

/** Erase a person's data. `confirmName` must be their exact name. */
export function useErasePerson() {
  return useAdminMutation(({ id, confirmName, removeTotals }: { id: string; confirmName: string; removeTotals: boolean }) =>
    api<{ erased: EraseResult }>(`/api/v1/people/${id}/erase`, json("POST", { confirm_name: confirmName, remove_totals: removeTotals })).then((r) => r.erased),
  );
}

export function useCreateTeam() {
  return useAdminMutation((t: TeamChange & { name: string }) => api<{ team: Team }>("/api/v1/teams", json("POST", t)));
}

export function useUpdateTeam() {
  return useAdminMutation(({ id, change }: { id: string; change: TeamChange }) => api<{ team: Team }>(`/api/v1/teams/${id}`, json("PATCH", change)));
}

export function useDeleteTeam() {
  return useAdminMutation((id: string) => api<void>(`/api/v1/teams/${id}`, json("DELETE")));
}

export function useMapActor() {
  return useAdminMutation(({ id, personId }: { id: string; personId: string | null }) =>
    api<{ actor: Actor }>(`/api/v1/actors/${id}`, json("PATCH", { person_id: personId })),
  );
}

/** "api_key" → "API key"; a device shows its OS. */
export function actorKind(a: Pick<Actor, "kind" | "device_os">): string {
  const names: Record<Actor["kind"], string> = {
    device: "Device",
    email: "Email",
    vendor_user: "Vendor user",
    api_key: "API key",
    github_login: "GitHub login",
    unknown: "Unknown",
  };
  const name = names[a.kind] ?? a.kind;
  return a.kind === "device" && a.device_os ? `${name} (${a.device_os})` : name;
}

/** A display name suggested for a new person from an actor: the part of an email before "@". */
export function suggestName(a: Pick<Actor, "kind" | "value">): string {
  if (a.kind === "email" && a.value.includes("@")) return a.value.split("@")[0];
  if (a.kind === "github_login") return a.value.replace(/^github:/, "");
  return "";
}

export interface Org {
  name: string;
  reporting_tz: string;
  /** Days before this keep the boundaries of the previous time zone. */
  rollup_rebuilt_from: string | null;
}

export interface Rebuild {
  changed: boolean;
  rebuilt_from: string | null;
  rows: number;
}

export function useOrg() {
  return useQuery({ queryKey: ["admin", "org"], queryFn: () => api<{ org: Org }>("/api/v1/org").then((r) => r.org) });
}

export function useSetTimeZone() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (tz: string) => api<{ org: Org; rebuild: Rebuild }>("/api/v1/org", json("PATCH", { reporting_tz: tz })),
    onSuccess: () => {
      // days, presets and every report move to the new zone
      void client.invalidateQueries({ queryKey: ["admin"] });
      void client.invalidateQueries({ queryKey: ["report"] });
      void client.invalidateQueries({ queryKey: ["me"] });
    },
  });
}

/** The IANA time zones this browser knows, with the current one first if it is missing. */
export function timeZones(current: string): string[] {
  let zones: string[];
  try {
    zones = (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf?.("timeZone") ?? [];
  } catch {
    zones = [];
  }
  if (!zones.includes("UTC")) zones = ["UTC", ...zones];
  if (current && !zones.includes(current)) zones = [current, ...zones];
  return zones;
}

export interface IntegrationField {
  name: string;
  label: string;
  secret: boolean;
  required: boolean;
  help?: string;
}

export interface Integration {
  name: string;
  label: string;
  fields: IntegrationField[];
  configured: boolean;
  credentials_set: string[];
  enabled: boolean;
  imported_until: string | null;
  last_run_at: string | null;
  last_success_at: string | null;
  last_error: string | null;
  last_imported: number;
  running: boolean;
}

export interface RunResult {
  from: string;
  to: string;
  fetched: number;
  accepted: number;
  duplicates: number;
  rejected: number;
  error?: string;
}

export function useIntegrations() {
  return useQuery({
    queryKey: ["admin", "integrations"],
    queryFn: () => api<{ integrations: Integration[]; secret_key_set: boolean }>("/api/v1/integrations"),
  });
}

export function useSaveIntegration() {
  return useAdminMutation(({ name, enabled, credentials }: { name: string; enabled?: boolean; credentials?: Record<string, string> }) =>
    api<{ integration: Integration }>(`/api/v1/integrations/${name}`, json("PUT", { enabled, credentials })),
  );
}

export function useRemoveIntegration() {
  return useAdminMutation((name: string) => api<void>(`/api/v1/integrations/${name}`, json("DELETE")));
}

export function useTestIntegration() {
  return useMutation({
    mutationFn: ({ name, credentials }: { name: string; credentials: Record<string, string> }) =>
      api<{ ok: boolean; message?: string }>(`/api/v1/integrations/${name}/test`, json("POST", { credentials })),
  });
}

export function useRunIntegration() {
  // a vendor failure mid-run answers 502 with the counts; show it as a result, not a crash
  return useAdminMutation(async (name: string) => {
    const res = await fetch(`/api/v1/integrations/${name}/run`, { method: "POST", credentials: "same-origin", headers: { Accept: "application/json" } });
    const body = (await res.json().catch(() => ({}))) as { error?: string | { message?: string } };
    if (res.ok || res.status === 502) return body as RunResult;
    const message = typeof body.error === "object" ? body.error.message : body.error;
    throw new Error(message || `run failed (${res.status})`);
  });
}

/** Only the fields that were typed in: empty inputs keep the saved values. */
export function typedValues(values: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(values).filter(([, v]) => v.trim() !== "").map(([k, v]) => [k, v.trim()]));
}

export interface AuditEntry {
  id: number;
  at: string;
  /** null: the server's command line or first start, or nobody signed in */
  user: string | null;
  /** a user did it whose account has since been deleted */
  user_deleted: boolean;
  action: string;
  details: Record<string, unknown>;
}

interface AuditPage {
  entries: AuditEntry[];
  next_before: number | null;
}

/** The audit log, newest first, a page at a time. */
export function useAudit() {
  return useInfiniteQuery({
    queryKey: ["admin", "audit"],
    queryFn: ({ pageParam }) => api<AuditPage>(`/api/v1/audit?limit=100${pageParam ? `&before=${pageParam}` : ""}`),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next_before ?? undefined,
  });
}

const auditActions: Record<string, string> = {
  "auth.login": "Signed in",
  "auth.login_failed": "Failed sign-in",
  "user.create": "Created an account",
  "user.password_reset": "Reset a password",
  "enroll_code.create": "Created an enrollment code",
  "enroll_code.revoke": "Revoked an enrollment code",
  "device.revoke": "Revoked a device",
  "person.create": "Added a person",
  "person.update": "Changed a person",
  "person.delete": "Deleted a person",
  "person.erase": "Erased a person's data",
  "team.create": "Added a team",
  "team.update": "Changed a team",
  "team.delete": "Deleted a team",
  "actor.map": "Linked a device or key",
  "org.reporting_tz": "Changed the reporting time zone",
  "integration.save": "Saved an integration",
  "integration.delete": "Removed an integration",
  "budget.create": "Added a budget",
  "budget.update": "Changed a budget",
  "budget.delete": "Deleted a budget",
  "channel.create": "Added an alert channel",
  "channel.update": "Changed an alert channel",
  "channel.delete": "Deleted an alert channel",
  "runaway_rule.update": "Changed the runaway session rule",
};

/** "budget.create" → "Added a budget"; unknown actions are shown as they are. */
export function auditAction(action: string): string {
  return auditActions[action] ?? action;
}

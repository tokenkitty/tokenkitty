import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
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

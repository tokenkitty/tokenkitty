import { type FormEvent, useState } from "react";
import { Dialog, useAsk } from "../components/dialog";
import { PlusIcon } from "../components/icons";
import { Menu, Tabs } from "../components/menu";
import { useToast } from "../components/toast";
import { Button, Card, Empty, ErrorText, Field, inputClass, Loading, Notice, PageHeader, Pill, Segmented, Select, table } from "../components/ui";
import {
  type Actor,
  actorKind,
  type Person,
  suggestName,
  type Team,
  timeZones,
  auditAction,
  useActors,
  useAudit,
  useCreatePerson,
  useCreateTeam,
  useDeletePerson,
  useDeleteTeam,
  useErasePerson,
  useMapActor,
  useOrg,
  usePeople,
  useSetTimeZone,
  useTeams,
  useUpdatePerson,
  useUpdateTeam,
} from "../lib/admin";
import { formatAgo, formatDate, formatDay, formatTime } from "../lib/format";
import IntegrationsTab from "./Integrations";

export type ManageTab = "people" | "teams" | "unassigned" | "integrations" | "organization" | "audit";

const tabs: { id: ManageTab; label: string }[] = [
  { id: "people", label: "People" },
  { id: "teams", label: "Teams" },
  { id: "unassigned", label: "Unassigned" },
  { id: "integrations", label: "Integrations" },
  { id: "organization", label: "Organization" },
  { id: "audit", label: "Audit log" },
];

/** People, teams, unassigned actors, integrations and organization settings (admins only). */
export default function Manage({ tab, onTab }: { tab: ManageTab; onTab: (t: ManageTab) => void }) {
  return (
    <div className="space-y-5">
      <PageHeader title="Manage" description="Who is who, how usage is attributed, and where it comes from. Changes apply to past reports at once." />
      <Tabs label="Manage" tabs={tabs} value={tab} onChange={onTab} />
      <div role="tabpanel" aria-label={tabs.find((t) => t.id === tab)?.label}>
        {tab === "people" && <PeopleTab />}
        {tab === "teams" && <TeamsTab />}
        {tab === "unassigned" && <UnassignedTab />}
        {tab === "integrations" && <IntegrationsTab />}
        {tab === "organization" && <OrganizationTab />}
        {tab === "audit" && <AuditTab />}
      </div>
    </div>
  );
}

function message(err: unknown): string {
  return err instanceof Error ? err.message : "The change failed.";
}

function FormError({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <p role="alert" className="text-sm text-(--error-ink)">
      {message(error)}
    </p>
  );
}

function TeamSelect({
  teams,
  value,
  onChange,
  label,
  className = "",
}: {
  teams: Team[];
  value: string;
  onChange: (v: string) => void;
  label: string;
  className?: string;
}) {
  return (
    <Select aria-label={label} className={className} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">No team</option>
      {teams.map((t) => (
        <option key={t.id} value={t.id}>
          {t.name}
        </option>
      ))}
    </Select>
  );
}

function PersonDialog({ person, teams, open, onClose }: { person?: Person; teams: Team[]; open: boolean; onClose: () => void }) {
  const create = useCreatePerson();
  const update = useUpdatePerson();
  const toast = useToast();
  const [name, setName] = useState(person?.display_name ?? "");
  const [email, setEmail] = useState(person?.primary_email ?? "");
  const [team, setTeam] = useState(person?.team_id ?? "");

  function submit(e: FormEvent) {
    e.preventDefault();
    const change = { display_name: name.trim(), primary_email: email.trim() || null, team_id: team || null };
    const done = () => {
      toast(person ? `${change.display_name} saved` : `${change.display_name} added`);
      onClose();
    };
    if (person) update.mutate({ id: person.id, change }, { onSuccess: done });
    else create.mutate(change, { onSuccess: done });
  }

  const pending = create.isPending || update.isPending;
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={person ? `Edit ${person.display_name}` : "Add a person"}
      description={person ? undefined : "Devices that enroll with this email link to the person automatically."}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="person-form" disabled={pending}>
            {pending ? "Saving…" : person ? "Save" : "Add person"}
          </Button>
        </>
      }
    >
      <form id="person-form" onSubmit={submit} className="space-y-4">
        <Field label="Name">
          <input required maxLength={200} className={`${inputClass} w-full`} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Email" hint="Optional. Used to match devices, vendor accounts and GitHub.">
          <input type="email" className={`${inputClass} w-full`} value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label="Team">
          <TeamSelect teams={teams} value={team} onChange={setTeam} label="Team" className="w-full" />
        </Field>
        <FormError error={create.error ?? update.error} />
      </form>
    </Dialog>
  );
}

function PeopleTab() {
  const people = usePeople();
  const teams = useTeams();
  const [adding, setAdding] = useState(false);

  return (
    <Card
      flush
      title="People"
      description="Everyone whose usage is reported. Moving someone to another team moves their history with them."
      action={
        <Button variant="primary" onClick={() => setAdding(true)}>
          <PlusIcon />
          Add person
        </Button>
      }
    >
      {adding && <PersonDialog teams={teams.data ?? []} open onClose={() => setAdding(false)} />}
      {people.isPending ? (
        <div className="px-5 pb-4">
          <Loading />
        </div>
      ) : people.isError ? (
        <div className="px-5 pb-4">
          <ErrorText error={people.error} />
        </div>
      ) : people.data.length === 0 ? (
        <Empty title="No people yet">Enrolling a device adds its owner automatically, or add someone here.</Empty>
      ) : (
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[640px]`}>
            <thead>
              <tr className={table.headRow}>
                <th className={table.th}>Name</th>
                <th className={table.th}>Team</th>
                <th className={`${table.th} ${table.num}`} title="Devices, emails and keys linked to this person">
                  Linked
                </th>
                <th className={table.th}>Status</th>
                <th className={`${table.th} w-12`}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {people.data.map((p) => (
                <PersonRow key={p.id} person={p} teams={teams.data ?? []} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

/** Erasing a person's data: deliberate, so their exact name has to be typed (D73). */
function EraseDialog({ person, onClose }: { person: Person; onClose: () => void }) {
  const erase = useErasePerson();
  const toast = useToast();
  const [typed, setTyped] = useState("");
  const [removeTotals, setRemoveTotals] = useState(false);
  const matches = typed.trim() === person.display_name;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!matches) return;
    erase.mutate(
      { id: person.id, confirmName: typed, removeTotals },
      {
        onSuccess: (r) => {
          toast(`${person.display_name}'s data erased: ${r.events.toLocaleString("en-US")} events, ${r.sessions.toLocaleString("en-US")} sessions`);
          onClose();
        },
      },
    );
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Erase ${person.display_name}'s data?`}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" type="submit" form="erase-form" disabled={!matches || erase.isPending}>
            {erase.isPending ? "Erasing…" : "Erase data"}
          </Button>
        </>
      }
    >
      <form id="erase-form" onSubmit={submit} className="space-y-4 text-sm">
        <Notice tone="error">This cannot be undone.</Notice>
        <p className="text-(--ink-2)">
          It deletes their usage events, sessions and alerts about them, every device, email, key and GitHub login linked to them, any budget set for them, and the person.
          Their devices stop being accepted.
        </p>
        <label className="flex cursor-pointer items-start gap-2.5">
          <input type="checkbox" className="mt-0.5 accent-(--accent)" checked={removeTotals} onChange={(e) => setRemoveTotals(e.target.checked)} />
          <span>
            <span className="font-medium">Also remove their cost from the totals</span>
            <span className="block text-(--muted)">
              Off: their daily cost stays under &ldquo;Unassigned&rdquo;, so past totals still add up. On: totals drop by what they cost.
            </span>
          </span>
        </label>
        <Field label={`Type “${person.display_name}” to confirm`}>
          <input
            className={`${inputClass} w-full`}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            data-autofocus
          />
        </Field>
        <FormError error={erase.error} />
      </form>
    </Dialog>
  );
}

function PersonRow({ person, teams }: { person: Person; teams: Team[] }) {
  const update = useUpdatePerson();
  const remove = useDeletePerson();
  const { confirm } = useAsk();
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  const [erasing, setErasing] = useState(false);
  const fail = (e: unknown) => toast(message(e), "error");

  return (
    <tr className={table.row}>
      <td className={table.td}>
        <p className="font-medium">{person.display_name}</p>
        <p className="text-xs text-(--muted)">{person.primary_email ?? "No email"}</p>
        {editing && <PersonDialog person={person} teams={teams} open onClose={() => setEditing(false)} />}
        {erasing && <EraseDialog person={person} onClose={() => setErasing(false)} />}
      </td>
      <td className={table.td}>
        <TeamSelect
          teams={teams}
          value={person.team_id ?? ""}
          label={`Team of ${person.display_name}`}
          onChange={(v) => update.mutate({ id: person.id, change: { team_id: v || null } }, { onError: fail })}
        />
      </td>
      <td className={`${table.td} ${table.num} text-(--ink-2)`}>{person.actors}</td>
      <td className={table.td}>
        <Pill tone={person.active ? "ok" : "neutral"}>{person.active ? "Active" : "Inactive"}</Pill>
      </td>
      <td className={`${table.td} text-right`}>
        <Menu
          label={`Actions for ${person.display_name}`}
          items={[
            { label: "Edit", onSelect: () => setEditing(true) },
            {
              label: person.active ? "Mark inactive" : "Mark active",
              onSelect: () => update.mutate({ id: person.id, change: { active: !person.active } }, { onError: fail }),
            },
            {
              label: "Delete",
              danger: true,
              onSelect: async () => {
                const ok = await confirm({
                  title: `Delete ${person.display_name}?`,
                  body: "Their devices, emails and keys become unassigned. No usage is lost.",
                  confirmLabel: "Delete",
                  danger: true,
                });
                if (ok) remove.mutate(person.id, { onSuccess: () => toast(`${person.display_name} deleted`), onError: fail });
              },
            },
            { label: "Erase data…", danger: true, onSelect: () => setErasing(true) },
          ]}
        />
      </td>
    </tr>
  );
}

function TeamDialog({ team, open, onClose }: { team?: Team; open: boolean; onClose: () => void }) {
  const create = useCreateTeam();
  const update = useUpdateTeam();
  const toast = useToast();
  const [name, setName] = useState(team?.name ?? "");
  const [costCenter, setCostCenter] = useState(team?.cost_center ?? "");

  function submit(e: FormEvent) {
    e.preventDefault();
    const change = { name: name.trim(), cost_center: costCenter.trim() || null };
    const done = () => {
      toast(team ? `${change.name} saved` : `${change.name} added`);
      onClose();
    };
    if (team) update.mutate({ id: team.id, change }, { onSuccess: done });
    else create.mutate(change, { onSuccess: done });
  }

  const pending = create.isPending || update.isPending;
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={team ? `Edit ${team.name}` : "Add a team"}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="team-form" disabled={pending}>
            {pending ? "Saving…" : team ? "Save" : "Add team"}
          </Button>
        </>
      }
    >
      <form id="team-form" onSubmit={submit} className="space-y-4">
        <Field label="Team name">
          <input required maxLength={200} className={`${inputClass} w-full`} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Cost center" hint="Optional. Shown in exports for finance.">
          <input className={`${inputClass} w-full`} value={costCenter} onChange={(e) => setCostCenter(e.target.value)} />
        </Field>
        <FormError error={create.error ?? update.error} />
      </form>
    </Dialog>
  );
}

function TeamsTab() {
  const teams = useTeams();
  const [adding, setAdding] = useState(false);
  return (
    <Card
      flush
      title="Teams"
      description="Teams group people in reports and budgets."
      action={
        <Button variant="primary" onClick={() => setAdding(true)}>
          <PlusIcon />
          Add team
        </Button>
      }
    >
      {adding && <TeamDialog open onClose={() => setAdding(false)} />}
      {teams.isPending ? (
        <div className="px-5 pb-4">
          <Loading />
        </div>
      ) : teams.isError ? (
        <div className="px-5 pb-4">
          <ErrorText error={teams.error} />
        </div>
      ) : teams.data.length === 0 ? (
        <Empty title="No teams yet">Add a team, then pick it for people on the People tab.</Empty>
      ) : (
        <div className={table.wrap}>
          <table className={table.table}>
            <thead>
              <tr className={table.headRow}>
                <th className={table.th}>Team</th>
                <th className={table.th}>Cost center</th>
                <th className={`${table.th} ${table.num}`}>People</th>
                <th className={`${table.th} w-12`}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {teams.data.map((t) => (
                <TeamRow key={t.id} team={t} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function TeamRow({ team }: { team: Team }) {
  const remove = useDeleteTeam();
  const { confirm } = useAsk();
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  return (
    <tr className={table.row}>
      <td className={`${table.td} font-medium`}>
        {team.name}
        {editing && <TeamDialog team={team} open onClose={() => setEditing(false)} />}
      </td>
      <td className={`${table.td} text-(--ink-2)`}>{team.cost_center ?? "–"}</td>
      <td className={`${table.td} ${table.num} text-(--ink-2)`}>{team.people}</td>
      <td className={`${table.td} text-right`}>
        <Menu
          label={`Actions for ${team.name}`}
          items={[
            { label: "Edit", onSelect: () => setEditing(true) },
            {
              label: "Delete",
              danger: true,
              onSelect: async () => {
                const ok = await confirm({
                  title: `Delete the team ${team.name}?`,
                  body: "Its people stay, with no team.",
                  confirmLabel: "Delete",
                  danger: true,
                });
                if (ok) remove.mutate(team.id, { onSuccess: () => toast(`${team.name} deleted`), onError: (e) => toast(message(e), "error") });
              },
            },
          ]}
        />
      </td>
    </tr>
  );
}

function UnassignedTab() {
  const [show, setShow] = useState<"unassigned" | "all">("unassigned");
  const all = show === "all";
  const actors = useActors(!all);
  const people = usePeople();
  const flagged = actors.data?.filter((a) => a.possible_double_count && !a.person_id).length ?? 0;

  return (
    <Card
      flush
      title={all ? "All devices, emails and keys" : "Unassigned devices, emails and keys"}
      description="Usage from an unassigned item counts in totals but under no person. Linking it moves its whole history to that person at once."
      action={
        <Segmented
          label="Show"
          size="xs"
          value={show}
          onChange={setShow}
          options={[
            ["unassigned", "Unassigned"],
            ["all", "All"],
          ]}
        />
      }
    >
      {flagged > 0 && (
        <div className="px-4 pb-3 sm:px-5">
          <Notice>{`${flagged} ${flagged === 1 ? "item has" : "items have"} vendor API spend on the same tool and day as someone's local usage. It may be counted twice until linked to that person.`}</Notice>
        </div>
      )}
      {actors.isPending ? (
        <div className="px-5 pb-4">
          <Loading />
        </div>
      ) : actors.isError ? (
        <div className="px-5 pb-4">
          <ErrorText error={actors.error} />
        </div>
      ) : actors.data.length === 0 ? (
        <Empty title={all ? "Nothing seen yet" : "All linked"}>
          {all ? "Devices, emails and keys appear here once they report usage." : "Everything is linked to a person."}
        </Empty>
      ) : (
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[640px]`}>
            <thead>
              <tr className={table.headRow}>
                <th className={table.th}>Identifier</th>
                <th className={table.th}>Last used</th>
                <th className={table.th}>Person</th>
              </tr>
            </thead>
            <tbody>
              {actors.data.map((a) => (
                <ActorRow key={a.id} actor={a} people={people.data ?? []} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function ActorRow({ actor, people }: { actor: Actor; people: Person[] }) {
  const map = useMapActor();
  const create = useCreatePerson();
  const { prompt } = useAsk();
  const toast = useToast();
  const fail = (e: unknown) => toast(message(e), "error");

  async function newPerson() {
    const name = await prompt({
      title: "New person",
      body: `Create a person and link ${actor.value} to them.`,
      label: "Name",
      initial: suggestName(actor),
      confirmLabel: "Create and link",
    });
    if (!name) return;
    create.mutate(
      { display_name: name, primary_email: actor.kind === "email" ? actor.value : null },
      {
        onSuccess: (r) => map.mutate({ id: actor.id, personId: r.person.id }, { onSuccess: () => toast(`Linked to ${name}`), onError: fail }),
        onError: fail,
      },
    );
  }

  return (
    <tr className={table.row}>
      <td className={`${table.td} max-w-96`}>
        <p className="truncate font-medium" title={actor.value}>
          {actor.value}
        </p>
        <p className="flex flex-wrap items-center gap-2 text-xs text-(--muted)">
          {actorKind(actor)}
          {actor.possible_double_count && !actor.person_id && <Pill tone="warn">Possible double count</Pill>}
        </p>
      </td>
      <td className={`${table.td} whitespace-nowrap text-(--ink-2)`}>{actor.last_used_on ? formatDay(actor.last_used_on) : "Never"}</td>
      <td className={table.td}>
        <span className="flex flex-wrap items-center gap-2">
          <Select
            aria-label={`Person for ${actor.value}`}
            value={actor.person_id ?? ""}
            disabled={map.isPending}
            onChange={(e) => {
              const id = e.target.value || null;
              const who = people.find((p) => p.id === id)?.display_name;
              map.mutate({ id: actor.id, personId: id }, { onSuccess: () => toast(who ? `Linked to ${who}` : "Unlinked"), onError: fail });
            }}
          >
            <option value="">Unassigned</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.display_name}
              </option>
            ))}
          </Select>
          {!actor.person_id && (
            <button type="button" className="text-sm font-medium text-(--accent) hover:underline" onClick={() => void newPerson()}>
              New person
            </button>
          )}
        </span>
      </td>
    </tr>
  );
}

function OrganizationTab() {
  const org = useOrg();
  const change = useSetTimeZone();
  const { confirm } = useAsk();
  const toast = useToast();
  const [zone, setZone] = useState<string | null>(null);

  if (org.isPending) return <Loading />;
  if (org.isError) return <ErrorText error={org.error} />;
  const current = org.data.reporting_tz;
  const chosen = zone ?? current;

  async function save(e: FormEvent) {
    e.preventDefault();
    if (chosen === current) return;
    const ok = await confirm({
      title: `Count days in ${chosen}?`,
      body: `Daily totals are rebuilt from the raw usage still kept (90 days by default), counted in ${chosen} instead of ${current}. Older days keep their current boundaries, and reports that include them say so.`,
      confirmLabel: "Change time zone",
    });
    if (ok)
      change.mutate(chosen, {
        onSuccess: () => {
          setZone(null);
          toast(`Reports now count days in ${chosen}`);
        },
      });
  }

  const rebuild = change.data?.rebuild;
  return (
    <Card title="Organization" description="Settings that apply to every report and budget.">
      <dl className="mb-5 grid grid-cols-[max-content_1fr] gap-x-8 gap-y-2 text-sm">
        <dt className="text-(--muted)">Name</dt>
        <dd className="font-medium">{org.data.name}</dd>
        <dt className="text-(--muted)">Reporting time zone</dt>
        <dd className="font-medium">{current}</dd>
      </dl>
      <form onSubmit={(e) => void save(e)} className="space-y-3" aria-label="Change the reporting time zone">
        <Field
          label="Reporting time zone"
          hint="Days, ISO weeks and months in every report and budget are counted in this time zone, for everyone, whatever their own time zone is."
        >
          <span className="flex flex-wrap items-center gap-2">
            <Select aria-label="Reporting time zone" value={chosen} onChange={(e) => setZone(e.target.value)}>
              {timeZones(current).map((z) => (
                <option key={z} value={z}>
                  {z}
                </option>
              ))}
            </Select>
            <Button type="submit" variant="primary" disabled={chosen === current || change.isPending}>
              {change.isPending ? "Rebuilding…" : "Change time zone"}
            </Button>
          </span>
        </Field>
        <FormError error={change.error} />
      </form>
      {rebuild?.changed && (
        <p role="status" className="mt-4 text-sm text-(--ink-2)">
          {rebuild.rebuilt_from
            ? `Done: ${rebuild.rows} daily rows rebuilt, counted in the new time zone from ${formatDate(rebuild.rebuilt_from)} on.`
            : "Done. There was no usage to rebuild."}
        </p>
      )}
      {org.data.rollup_rebuilt_from && (
        <div className="mt-4">
          <Notice tone="info">{`Days before ${formatDate(org.data.rollup_rebuilt_from)} keep the boundaries of an earlier time zone; reports that include them say so.`}</Notice>
        </div>
      )}
    </Card>
  );
}

/** Details as short "key: value" text, without nested objects. */
function auditDetails(details: Record<string, unknown>): string {
  return Object.entries(details)
    .filter(([, v]) => v !== null && v !== undefined && typeof v !== "object")
    .map(([k, v]) => `${k.replaceAll("_", " ")}: ${String(v)}`)
    .join(" · ");
}

function AuditTab() {
  const audit = useAudit();
  const entries = audit.data?.pages.flatMap((p) => p.entries) ?? [];
  return (
    <Card
      flush
      title="Audit log"
      description="Every change to people, teams, budgets, alerts, integrations and settings, plus sign-ins, accounts and devices. Newest first."
    >
      {audit.isPending ? (
        <div className="px-5 pb-4">
          <Loading rows={6} />
        </div>
      ) : audit.isError ? (
        <div className="px-5 pb-4">
          <ErrorText error={audit.error} />
        </div>
      ) : entries.length === 0 ? (
        <Empty title="Nothing yet">Changes and sign-ins appear here as they happen.</Empty>
      ) : (
        <>
          <div className={table.wrap}>
            <table className={`${table.table} min-w-[720px]`}>
              <thead>
                <tr className={table.headRow}>
                  <th className={table.th}>When</th>
                  <th className={table.th}>Who</th>
                  <th className={table.th}>What</th>
                  <th className={table.th}>Details</th>
                </tr>
              </thead>
              <tbody>
                {entries.map((e) => (
                  <tr key={e.id} className={table.row}>
                    <td className={`${table.td} whitespace-nowrap text-(--ink-2)`} title={formatTime(e.at)}>
                      {formatAgo(e.at)}
                    </td>
                    <td className={`${table.td} max-w-56 truncate`} title={e.user ?? undefined}>
                      {e.user ?? <span className="text-(--muted)">{e.user_deleted ? "Deleted account" : "Server"}</span>}
                    </td>
                    <td className={`${table.td} whitespace-nowrap`}>
                      {e.action === "auth.login_failed" ? <Pill tone="warn">{auditAction(e.action)}</Pill> : auditAction(e.action)}
                    </td>
                    <td className={`${table.td} max-w-96 truncate text-xs text-(--muted)`} title={auditDetails(e.details)}>
                      {auditDetails(e.details) || "–"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {audit.hasNextPage && (
            <div className="border-t border-(--border) px-5 py-3">
              <Button onClick={() => void audit.fetchNextPage()} disabled={audit.isFetchingNextPage}>
                {audit.isFetchingNextPage ? "Loading…" : "Load older"}
              </Button>
            </div>
          )}
        </>
      )}
    </Card>
  );
}

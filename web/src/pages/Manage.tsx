import { type FormEvent, useState } from "react";
import { buttonClass, Card, Empty, ErrorText, inputClass, Loading } from "../components/ui";
import {
  type Actor,
  actorKind,
  type Person,
  suggestName,
  type Team,
  useActors,
  useCreatePerson,
  useCreateTeam,
  useDeletePerson,
  useDeleteTeam,
  timeZones,
  useMapActor,
  useOrg,
  useSetTimeZone,
  usePeople,
  useTeams,
  useUpdatePerson,
  useUpdateTeam,
} from "../lib/admin";
import { formatDate, formatDay } from "../lib/format";
import IntegrationsTab from "./Integrations";

export type ManageTab = "people" | "teams" | "unassigned" | "integrations" | "organization";

const tabs: { id: ManageTab; label: string }[] = [
  { id: "people", label: "People" },
  { id: "teams", label: "Teams" },
  { id: "unassigned", label: "Unassigned" },
  { id: "integrations", label: "Integrations" },
  { id: "organization", label: "Organization" },
];

/** People, teams and unassigned actors (admins only). */
export default function Manage({ tab, onTab }: { tab: ManageTab; onTab: (t: ManageTab) => void }) {
  return (
    <div className="space-y-4">
      <div role="tablist" aria-label="Manage" className="flex gap-1">
        {tabs.map((t) => (
          <button
            key={t.id}
            role="tab"
            type="button"
            aria-selected={tab === t.id}
            onClick={() => onTab(t.id)}
            className={`rounded-md px-3 py-1.5 text-sm ${tab === t.id ? "bg-(--surface-2) font-medium" : "text-(--ink-2) hover:text-(--ink)"}`}
          >
            {t.label}
          </button>
        ))}
      </div>
      {tab === "people" && <PeopleTab />}
      {tab === "teams" && <TeamsTab />}
      {tab === "unassigned" && <UnassignedTab />}
      {tab === "integrations" && <IntegrationsTab />}
      {tab === "organization" && <OrganizationTab />}
    </div>
  );
}

function MutationError({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <p role="alert" className="text-sm text-(--error-ink)">
      {error instanceof Error ? error.message : "The change failed."}
    </p>
  );
}

function TeamSelect({ teams, value, onChange, label }: { teams: Team[]; value: string; onChange: (v: string) => void; label: string }) {
  return (
    <select aria-label={label} className={inputClass} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">No team</option>
      {teams.map((t) => (
        <option key={t.id} value={t.id}>
          {t.name}
        </option>
      ))}
    </select>
  );
}

function PeopleTab() {
  const people = usePeople();
  const teams = useTeams();
  const create = useCreatePerson();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [team, setTeam] = useState("");

  function add(e: FormEvent) {
    e.preventDefault();
    create.mutate(
      { display_name: name, primary_email: email || null, team_id: team || null },
      {
        onSuccess: () => {
          setName("");
          setEmail("");
        },
      },
    );
  }

  return (
    <Card title="People">
      <form onSubmit={add} className="mb-4 flex flex-wrap items-center gap-2" aria-label="Add a person">
        <input aria-label="Name" required placeholder="Name" className={inputClass} value={name} onChange={(e) => setName(e.target.value)} />
        <input aria-label="Email" type="email" placeholder="Email (optional)" className={inputClass} value={email} onChange={(e) => setEmail(e.target.value)} />
        <TeamSelect teams={teams.data ?? []} value={team} onChange={setTeam} label="Team" />
        <button type="submit" className={buttonClass} disabled={create.isPending}>
          Add person
        </button>
        <MutationError error={create.error} />
      </form>
      {people.isPending ? (
        <Loading />
      ) : people.isError ? (
        <ErrorText error={people.error} />
      ) : people.data.length === 0 ? (
        <Empty>No people yet. Enrolling a device adds its owner automatically.</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] text-sm">
            <thead>
              <tr className="border-b border-(--border) text-left text-xs text-(--muted)">
                <th className="py-2 pr-3 font-medium">Name</th>
                <th className="py-2 pr-3 font-medium">Email</th>
                <th className="py-2 pr-3 font-medium">Team</th>
                <th className="py-2 pr-3 text-right font-medium">Linked</th>
                <th className="py-2 pr-3 font-medium">Active</th>
                <th className="py-2 font-medium" />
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

function PersonRow({ person, teams }: { person: Person; teams: Team[] }) {
  const update = useUpdatePerson();
  const remove = useDeletePerson();
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState(person.display_name);
  const [email, setEmail] = useState(person.primary_email ?? "");

  function save(e: FormEvent) {
    e.preventDefault();
    update.mutate({ id: person.id, change: { display_name: name, primary_email: email || null } }, { onSuccess: () => setEditing(false) });
  }

  return (
    <tr className="border-b border-(--border) align-top last:border-0">
      {editing ? (
        <td colSpan={2} className="py-2 pr-3">
          <form onSubmit={save} className="flex flex-wrap gap-2" aria-label={`Edit ${person.display_name}`}>
            <input aria-label="Name" required className={inputClass} value={name} onChange={(e) => setName(e.target.value)} />
            <input aria-label="Email" type="email" className={inputClass} value={email} onChange={(e) => setEmail(e.target.value)} />
            <button type="submit" className={buttonClass} disabled={update.isPending}>
              Save
            </button>
            <button type="button" className={buttonClass} onClick={() => setEditing(false)}>
              Cancel
            </button>
          </form>
        </td>
      ) : (
        <>
          <td className="py-2 pr-3">{person.display_name}</td>
          <td className="py-2 pr-3 text-(--ink-2)">{person.primary_email ?? "–"}</td>
        </>
      )}
      <td className="py-2 pr-3">
        <TeamSelect
          teams={teams}
          value={person.team_id ?? ""}
          label={`Team of ${person.display_name}`}
          onChange={(v) => update.mutate({ id: person.id, change: { team_id: v || null } })}
        />
      </td>
      <td className="py-2 pr-3 text-right text-(--ink-2)" title="Devices, emails and keys linked to this person">
        {person.actors}
      </td>
      <td className="py-2 pr-3">
        <input
          type="checkbox"
          aria-label={`${person.display_name} is active`}
          checked={person.active}
          onChange={(e) => update.mutate({ id: person.id, change: { active: e.target.checked } })}
        />
      </td>
      <td className="py-2 text-right whitespace-nowrap">
        {!editing && (
          <button type="button" className="mr-3 text-(--accent) hover:underline" onClick={() => setEditing(true)}>
            Edit
          </button>
        )}
        <button
          type="button"
          className="text-(--error-ink) hover:underline"
          onClick={() => {
            if (window.confirm(`Delete ${person.display_name}? Their devices and keys become unassigned; no usage is lost.`)) remove.mutate(person.id);
          }}
        >
          Delete
        </button>
        <MutationError error={update.error ?? remove.error} />
      </td>
    </tr>
  );
}

function TeamsTab() {
  const teams = useTeams();
  const create = useCreateTeam();
  const [name, setName] = useState("");
  const [costCenter, setCostCenter] = useState("");

  function add(e: FormEvent) {
    e.preventDefault();
    create.mutate(
      { name, cost_center: costCenter || null },
      {
        onSuccess: () => {
          setName("");
          setCostCenter("");
        },
      },
    );
  }

  return (
    <Card title="Teams">
      <form onSubmit={add} className="mb-4 flex flex-wrap items-center gap-2" aria-label="Add a team">
        <input aria-label="Team name" required placeholder="Team name" className={inputClass} value={name} onChange={(e) => setName(e.target.value)} />
        <input
          aria-label="Cost center"
          placeholder="Cost center (optional)"
          className={inputClass}
          value={costCenter}
          onChange={(e) => setCostCenter(e.target.value)}
        />
        <button type="submit" className={buttonClass} disabled={create.isPending}>
          Add team
        </button>
        <MutationError error={create.error} />
      </form>
      {teams.isPending ? (
        <Loading />
      ) : teams.isError ? (
        <ErrorText error={teams.error} />
      ) : teams.data.length === 0 ? (
        <Empty>No teams yet. Teams group people in reports; people keep their history when they move.</Empty>
      ) : (
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-(--border) text-left text-xs text-(--muted)">
              <th className="py-2 pr-3 font-medium">Team</th>
              <th className="py-2 pr-3 font-medium">Cost center</th>
              <th className="py-2 pr-3 text-right font-medium">People</th>
              <th className="py-2 font-medium" />
            </tr>
          </thead>
          <tbody>
            {teams.data.map((t) => (
              <TeamRow key={t.id} team={t} />
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

function TeamRow({ team }: { team: Team }) {
  const update = useUpdateTeam();
  const remove = useDeleteTeam();
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState(team.name);
  const [costCenter, setCostCenter] = useState(team.cost_center ?? "");

  return (
    <tr className="border-b border-(--border) last:border-0">
      {editing ? (
        <td colSpan={2} className="py-2 pr-3">
          <form
            className="flex flex-wrap gap-2"
            aria-label={`Edit ${team.name}`}
            onSubmit={(e) => {
              e.preventDefault();
              update.mutate({ id: team.id, change: { name, cost_center: costCenter || null } }, { onSuccess: () => setEditing(false) });
            }}
          >
            <input aria-label="Team name" required className={inputClass} value={name} onChange={(e) => setName(e.target.value)} />
            <input aria-label="Cost center" className={inputClass} value={costCenter} onChange={(e) => setCostCenter(e.target.value)} />
            <button type="submit" className={buttonClass}>
              Save
            </button>
            <button type="button" className={buttonClass} onClick={() => setEditing(false)}>
              Cancel
            </button>
          </form>
        </td>
      ) : (
        <>
          <td className="py-2 pr-3">{team.name}</td>
          <td className="py-2 pr-3 text-(--ink-2)">{team.cost_center ?? "–"}</td>
        </>
      )}
      <td className="py-2 pr-3 text-right text-(--ink-2)">{team.people}</td>
      <td className="py-2 text-right whitespace-nowrap">
        {!editing && (
          <button type="button" className="mr-3 text-(--accent) hover:underline" onClick={() => setEditing(true)}>
            Edit
          </button>
        )}
        <button
          type="button"
          className="text-(--error-ink) hover:underline"
          onClick={() => {
            if (window.confirm(`Delete the team ${team.name}? Its people stay, with no team.`)) remove.mutate(team.id);
          }}
        >
          Delete
        </button>
        <MutationError error={update.error ?? remove.error} />
      </td>
    </tr>
  );
}

function UnassignedTab() {
  const [all, setAll] = useState(false);
  const actors = useActors(!all);
  const people = usePeople();
  const flagged = actors.data?.filter((a) => a.possible_double_count && !a.person_id).length ?? 0;

  return (
    <Card
      title={all ? "All devices, emails and keys" : "Unassigned devices, emails and keys"}
      action={
        <label className="flex items-center gap-2 text-sm text-(--ink-2)">
          <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} />
          Show linked ones too
        </label>
      }
    >
      <p className="mb-3 text-sm text-(--muted)">
        Usage from an unassigned item counts in totals but under no person. Linking it moves its whole history to that person at once.
      </p>
      {flagged > 0 && (
        <p role="status" className="mb-3 rounded-md bg-(--warn-bg) px-3 py-2 text-sm text-(--warn-ink)">
          <span aria-hidden="true">⚠ </span>
          {`${flagged} ${flagged === 1 ? "item has" : "items have"} vendor API spend on the same tool and day as someone's local usage. It may be counted twice until linked to that person.`}
        </p>
      )}
      {actors.isPending ? (
        <Loading />
      ) : actors.isError ? (
        <ErrorText error={actors.error} />
      ) : actors.data.length === 0 ? (
        <Empty>{all ? "Nothing has been seen yet." : "Everything is linked to a person."}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] text-sm">
            <thead>
              <tr className="border-b border-(--border) text-left text-xs text-(--muted)">
                <th className="py-2 pr-3 font-medium">Kind</th>
                <th className="py-2 pr-3 font-medium">Identifier</th>
                <th className="py-2 pr-3 font-medium">Last used</th>
                <th className="py-2 font-medium">Person</th>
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
  const suggested = suggestName(actor);

  function newPerson() {
    const name = window.prompt("Name of the new person", suggested);
    if (!name) return;
    create.mutate(
      { display_name: name, primary_email: actor.kind === "email" ? actor.value : null },
      { onSuccess: (r) => map.mutate({ id: actor.id, personId: r.person.id }) },
    );
  }

  return (
    <tr className="border-b border-(--border) align-top last:border-0">
      <td className="py-2 pr-3 whitespace-nowrap">{actorKind(actor)}</td>
      <td className="max-w-80 py-2 pr-3">
        <span className="block truncate" title={actor.value}>
          {actor.value}
        </span>
        {actor.possible_double_count && !actor.person_id && (
          <span className="mt-1 inline-block rounded bg-(--warn-bg) px-1.5 py-0.5 text-xs text-(--warn-ink)">Possible double count</span>
        )}
      </td>
      <td className="py-2 pr-3 whitespace-nowrap text-(--ink-2)">{actor.last_used_on ? formatDay(actor.last_used_on) : "Never"}</td>
      <td className="py-2">
        <span className="flex flex-wrap items-center gap-2">
          <select
            aria-label={`Person for ${actor.value}`}
            className={inputClass}
            value={actor.person_id ?? ""}
            disabled={map.isPending}
            onChange={(e) => map.mutate({ id: actor.id, personId: e.target.value || null })}
          >
            <option value="">Unassigned</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.display_name}
              </option>
            ))}
          </select>
          {!actor.person_id && (
            <button type="button" className="text-sm text-(--accent) hover:underline" onClick={newPerson}>
              New person
            </button>
          )}
        </span>
        <MutationError error={map.error ?? create.error} />
      </td>
    </tr>
  );
}

function OrganizationTab() {
  const org = useOrg();
  const change = useSetTimeZone();
  const [zone, setZone] = useState<string | null>(null);

  if (org.isPending) return <Loading />;
  if (org.isError) return <ErrorText error={org.error} />;
  const current = org.data.reporting_tz;
  const chosen = zone ?? current;

  function save(e: FormEvent) {
    e.preventDefault();
    if (chosen === current) return;
    const ok = window.confirm(
      `Count days, weeks and months in ${chosen} instead of ${current}? ` +
        "Daily totals are rebuilt from the raw usage still kept (90 days by default). Older days keep their current boundaries and the dashboard marks them.",
    );
    if (ok) change.mutate(chosen, { onSuccess: () => setZone(null) });
  }

  const rebuild = change.data?.rebuild;
  return (
    <Card title="Organization">
      <dl className="mb-4 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
        <dt className="text-(--muted)">Name</dt>
        <dd>{org.data.name}</dd>
        <dt className="text-(--muted)">Reporting time zone</dt>
        <dd>{current}</dd>
      </dl>
      <form onSubmit={save} className="flex flex-wrap items-center gap-2" aria-label="Change the reporting time zone">
        <select aria-label="Reporting time zone" className={inputClass} value={chosen} onChange={(e) => setZone(e.target.value)}>
          {timeZones(current).map((z) => (
            <option key={z} value={z}>
              {z}
            </option>
          ))}
        </select>
        <button type="submit" className={buttonClass} disabled={chosen === current || change.isPending}>
          {change.isPending ? "Rebuilding…" : "Change time zone"}
        </button>
        <MutationError error={change.error} />
      </form>
      <p className="mt-3 text-sm text-(--muted)">
        Days, ISO weeks and months in every report and budget are counted in this time zone, for everyone, whatever their own time zone is.
      </p>
      {rebuild?.changed && (
        <p role="status" className="mt-3 text-sm text-(--ink-2)">
          {rebuild.rebuilt_from
            ? `Done: ${rebuild.rows} daily rows rebuilt, counted in the new time zone from ${formatDate(rebuild.rebuilt_from)} on.`
            : "Done. There was no usage to rebuild."}
        </p>
      )}
      {org.data.rollup_rebuilt_from && (
        <p className="mt-3 text-sm text-(--muted)">
          {`Days before ${formatDate(org.data.rollup_rebuilt_from)} keep the boundaries of an earlier time zone; reports that include them say so.`}
        </p>
      )}
    </Card>
  );
}

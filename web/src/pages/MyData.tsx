import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Card, Empty, ErrorText, Loading, PageHeader, Segmented, buttonClass, table } from "../components/ui";
import { actorKind } from "../lib/admin";
import { api, type MyData as MyDataResponse, type StoredEvent } from "../lib/api";
import { formatCount, formatDay, formatTime, formatUSD, toolName } from "../lib/format";

/** What each stored column means, in the order they are shown. */
const fields: { key: keyof StoredEvent; meaning: string }[] = [
  { key: "event_id", meaning: "A fingerprint of the event, so sending it twice never counts twice" },
  { key: "source", meaning: "Where it was read: an agent's local logs, or a vendor's admin API" },
  { key: "tool", meaning: "The coding agent" },
  { key: "origin", meaning: "local (your machine) or api (the vendor)" },
  { key: "granularity", meaning: "One turn, a session, an hour or a day" },
  { key: "occurred_at", meaning: "When it happened" },
  { key: "session_id", meaning: "The agent's own session ID, an opaque string" },
  { key: "repo", meaning: "The git remote (host/owner/repo), or a hash when there is none; never a path" },
  { key: "model", meaning: "The model ID" },
  { key: "provider", meaning: "The model's vendor" },
  { key: "actor", meaning: "What the event is attributed to: a device, an email or a vendor account" },
  { key: "input_tokens", meaning: "Tokens sent to the model" },
  { key: "output_tokens", meaning: "Tokens the model produced, reasoning included" },
  { key: "cache_read_tokens", meaning: "Tokens read from the prompt cache" },
  { key: "cache_write_tokens", meaning: "Tokens written to the prompt cache" },
  { key: "cache_write_1h_tokens", meaning: "The part of the cache writes kept for an hour" },
  { key: "reasoning_tokens", meaning: "The part of the output used for reasoning" },
  { key: "requests", meaning: "Model requests" },
  { key: "cost_reported_usd", meaning: "The cost the vendor reported, if any" },
  { key: "cost_estimated_usd", meaning: "Our estimate from list prices, when no cost was reported" },
  { key: "pricing_version", meaning: "The price list used for the estimate" },
  { key: "billing_mode", meaning: "api, subscription, seat or unknown" },
  { key: "plan", meaning: "Your subscription or seat plan, if known" },
  { key: "collector_version", meaning: "The Tokenkitty collector that sent it" },
  { key: "source_version", meaning: "The agent's version" },
  { key: "ingested_at", meaning: "When the server received it" },
];

const never = [
  "Prompts, model responses, system prompts or instructions",
  "File contents, diffs or code",
  "File paths or local directory names",
  "Shell commands, tool inputs or tool outputs",
  "Environment variables, API keys or secrets",
  "Browser data, keystrokes, screenshots or network traffic",
];

function show(v: StoredEvent[keyof StoredEvent]): string {
  if (v === null || v === "") return "–";
  return String(v);
}

/** Everything stored about the signed-in user, field by field (M4.4). */
export default function MyData() {
  const data = useQuery({ queryKey: ["me", "data"], queryFn: () => api<MyDataResponse>("/api/v1/me/data") });
  const header = (
    <PageHeader
      title="My data"
      description="Everything this server stores about your AI coding usage, exactly as it is stored. Nobody else sees this page."
      action={
        data.data?.linked ? (
          <a href="/api/v1/me/data" download="my-tokenkitty-data.json" className={buttonClass}>
            Download as JSON
          </a>
        ) : undefined
      }
    />
  );
  if (data.isPending)
    return (
      <div className="space-y-5">
        {header}
        <Loading rows={6} />
      </div>
    );
  if (data.isError)
    return (
      <div className="space-y-5">
        {header}
        <ErrorText error={data.error} />
      </div>
    );
  const d = data.data;
  return (
    <div className="space-y-5">
      {header}
      {!d.linked ? (
        <Card>
          <Empty title="Nothing is linked to your account">
            No usage is attributed to you yet. Enroll a device with this account's email address, or ask an admin to link your devices and keys to you.
          </Empty>
        </Card>
      ) : (
        <>
          <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_380px]">
            <Card title="Linked to you" description="Usage from these counts as yours. Only an admin can change the links.">
              <dl className="mb-4 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5 text-sm">
                <dt className="text-(--muted)">Name</dt>
                <dd className="font-medium">{d.person.display_name}</dd>
                <dt className="text-(--muted)">Email</dt>
                <dd>{d.person.primary_email ?? "–"}</dd>
                <dt className="text-(--muted)">Team</dt>
                <dd>{d.person.team ?? "No team"}</dd>
                <dt className="text-(--muted)">Usage events</dt>
                <dd>
                  {d.events.count === 0
                    ? "None yet"
                    : `${formatCount(d.events.count)}, from ${formatDay(d.events.first_at!.slice(0, 10))} to ${formatDay(d.events.last_at!.slice(0, 10))}`}
                </dd>
              </dl>
              {d.identities.length > 0 && (
                <ul className="divide-y divide-(--border) border-t border-(--border) text-sm">
                  {d.identities.map((i) => (
                    <li key={`${i.kind}:${i.value}`} className="flex flex-wrap items-baseline justify-between gap-x-4 py-2">
                      <span className="min-w-0">
                        <span className="block truncate font-medium" title={i.value}>
                          {i.value}
                        </span>
                        <span className="text-xs text-(--muted)">{actorKind(i)}</span>
                      </span>
                      <span className="text-xs text-(--muted)">
                        {i.last_used_on ? `Last used ${formatDay(i.last_used_on)}` : `Linked ${formatDay(i.first_seen_at.slice(0, 10))}`}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
            <Card title="Never collected" description="The collector does not read these, and the server has nowhere to store them.">
              <ul className="space-y-2 text-sm">
                {never.map((n) => (
                  <li key={n} className="flex gap-2">
                    <span aria-hidden="true" className="mt-0.5 text-(--muted)">
                      ✕
                    </span>
                    <span>{n}</span>
                  </li>
                ))}
              </ul>
            </Card>
          </div>
          <StoredEvents events={d.recent_events} />
        </>
      )}
    </div>
  );
}

function StoredEvents({ events }: { events: StoredEvent[] }) {
  const [view, setView] = useState<"fields" | "list">("fields");
  if (events.length === 0) {
    return (
      <Card title="What is stored per event">
        <Empty title="No usage events yet">They appear here once your collector or a vendor import reports usage.</Empty>
      </Card>
    );
  }
  const latest = events[0];
  return (
    <Card
      flush
      title="What is stored per event"
      description={view === "fields" ? "Your latest event, every field as stored." : `Your ${events.length} latest events.`}
      action={
        <Segmented
          label="View"
          size="xs"
          value={view}
          onChange={setView}
          options={[
            ["fields", "Every field"],
            ["list", "Latest events"],
          ]}
        />
      }
    >
      {view === "fields" ? (
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[640px]`}>
            <thead>
              <tr className={table.headRow}>
                <th className={table.th}>Field</th>
                <th className={table.th}>Value</th>
                <th className={table.th}>What it is</th>
              </tr>
            </thead>
            <tbody>
              {fields.map((f) => (
                <tr key={f.key} className={table.row}>
                  <td className={`${table.td} font-mono text-xs whitespace-nowrap`}>{f.key}</td>
                  <td className={`${table.td} max-w-72 truncate font-mono text-xs`} title={show(latest[f.key])}>
                    {show(latest[f.key])}
                  </td>
                  <td className={`${table.td} text-(--muted)`}>{f.meaning}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[720px]`}>
            <thead>
              <tr className={table.headRow}>
                <th className={table.th}>When</th>
                <th className={table.th}>Tool</th>
                <th className={table.th}>Model</th>
                <th className={table.th}>Repo</th>
                <th className={`${table.th} ${table.num}`}>Tokens in / out</th>
                <th className={`${table.th} ${table.num}`}>Cost</th>
              </tr>
            </thead>
            <tbody>
              {events.map((e) => (
                <tr key={e.event_id} className={table.row}>
                  <td className={`${table.td} whitespace-nowrap text-(--ink-2)`}>{formatTime(e.occurred_at)}</td>
                  <td className={`${table.td} whitespace-nowrap`}>{toolName(e.tool)}</td>
                  <td className={`${table.td} whitespace-nowrap text-(--ink-2)`}>{e.model || "–"}</td>
                  <td className={`${table.td} max-w-56 truncate text-(--ink-2)`}>{e.repo || "–"}</td>
                  <td className={`${table.td} ${table.num} text-(--ink-2)`}>{`${formatCount(e.input_tokens)} / ${formatCount(e.output_tokens)}`}</td>
                  <td className={`${table.td} ${table.num}`}>
                    {e.cost_reported_usd ? formatUSD(e.cost_reported_usd) : e.cost_estimated_usd ? `≈ ${formatUSD(e.cost_estimated_usd)}` : "–"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

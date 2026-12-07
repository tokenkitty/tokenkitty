import { useState } from "react";
import type { Breakdown } from "../lib/api";
import {
  activePreset,
  effectiveRange,
  emptyLists,
  type Filters,
  hasListFilters,
  type ListKey,
  presetRange,
  presets,
  type PresetId,
  withList,
} from "../lib/filters";
import { formatRange, rowLabel, toolName } from "../lib/format";
import { useReport } from "../lib/queries";
import { ghostButtonClass, inputClass, Select } from "./ui";

const billingModes = [
  { id: "api", label: "API billing" },
  { id: "subscription", label: "Subscription" },
  { id: "seat", label: "Seat" },
  { id: "unknown", label: "Unknown billing" },
];

interface Props {
  filters: Filters;
  tz: string;
  onChange: (f: Filters) => void;
  /** Leave out the team filter: a developer sees only their own usage. */
  noTeam?: boolean;
  /** Leave out the billing filter, for reports it does not apply to (sessions). */
  noBilling?: boolean;
}

/** One row of filters above every report: date range, tool, team, billing, and chips for click-through filters. */
export default function FilterBar({ filters, tz, onChange, noBilling = false, noTeam = false }: Props) {
  const preset = activePreset(filters, tz);
  const [custom, setCustom] = useState(preset === "custom");
  const range = effectiveRange(filters, tz);

  // options for the selects come from the date range alone, so choosing one never hides the others
  const dates: Filters = { from: filters.from, to: filters.to, lists: emptyLists() };
  const tools = useReport<Breakdown>("breakdown", dates, { dimension: "tool", limit: "500" });
  const teams = useReport<Breakdown>("breakdown", dates, { dimension: "team", limit: "500" });
  const people = useReport<Breakdown>("breakdown", dates, { dimension: "person", limit: "500" }, filters.lists.person_id.length > 0);
  const teamRows = (teams.data?.rows ?? []).filter((r) => r.key !== "");

  function setPreset(id: string) {
    if (id === "custom") {
      setCustom(true);
      onChange({ ...filters, ...range });
      return;
    }
    setCustom(false);
    // the 30-day default needs no dates in the URL
    onChange(id === "30d" ? { ...filters, from: undefined, to: undefined } : { ...filters, ...presetRange(id as PresetId, tz) });
  }

  function single(key: ListKey, value: string) {
    onChange(withList(filters, key, value ? [value] : []));
  }

  const chips: { key: ListKey; value: string; label: string }[] = [];
  for (const v of filters.lists.person_id) {
    const row = people.data?.rows.find((r) => r.key === v);
    chips.push({ key: "person_id", value: v, label: `Person: ${row ? rowLabel("person", row.key, row.label) : "…"}` });
  }
  for (const v of filters.lists.repo) chips.push({ key: "repo", value: v, label: `Repo: ${rowLabel("repo", v, v)}` });
  for (const v of filters.lists.model) chips.push({ key: "model", value: v, label: `Model: ${rowLabel("model", v, v)}` });

  return (
    <div role="toolbar" aria-label="Filters" className="flex flex-wrap items-center gap-2">
      <Select aria-label="Date range" value={custom ? "custom" : preset} onChange={(e) => setPreset(e.target.value)}>
        {presets.map((p) => (
          <option key={p.id} value={p.id}>
            {p.label}
          </option>
        ))}
        <option value="custom">Custom range</option>
      </Select>
      {custom ? (
        <>
          <input
            aria-label="From"
            type="date"
            className={inputClass}
            value={range.from}
            max={range.to}
            onChange={(e) => e.target.value && onChange({ ...filters, from: e.target.value, to: range.to })}
          />
          <span className="text-sm text-(--muted)">to</span>
          <input
            aria-label="To"
            type="date"
            className={inputClass}
            value={range.to}
            min={range.from}
            onChange={(e) => e.target.value && onChange({ ...filters, from: range.from, to: e.target.value })}
          />
        </>
      ) : (
        <span className="px-1 text-sm text-(--muted)">{formatRange(range.from, range.to)}</span>
      )}

      <Select aria-label="Tool" value={filters.lists.tool[0] ?? ""} onChange={(e) => single("tool", e.target.value)}>
        <option value="">All tools</option>
        {(tools.data?.rows ?? []).map((r) => (
          <option key={r.key} value={r.key}>
            {toolName(r.key)}
          </option>
        ))}
        {filters.lists.tool
          .filter((t) => !tools.data?.rows.some((r) => r.key === t))
          .map((t) => (
            <option key={t} value={t}>
              {toolName(t)}
            </option>
          ))}
      </Select>

      {!noTeam && teamRows.length > 0 && (
        <Select aria-label="Team" value={filters.lists.team_id[0] ?? ""} onChange={(e) => single("team_id", e.target.value)}>
          <option value="">All teams</option>
          {teamRows.map((r) => (
            <option key={r.key} value={r.key}>
              {r.label}
            </option>
          ))}
        </Select>
      )}

      {!noBilling && (
        <Select aria-label="Billing" value={filters.lists.billing_mode[0] ?? ""} onChange={(e) => single("billing_mode", e.target.value)}>
          <option value="">All billing</option>
          {billingModes.map((b) => (
            <option key={b.id} value={b.id}>
              {b.label}
            </option>
          ))}
        </Select>
      )}

      {chips.map((c) => (
        <span
          key={`${c.key}:${c.value}`}
          className="inline-flex items-center gap-1 rounded-full border border-(--accent)/30 bg-(--accent-bg) py-1 pr-1 pl-3 text-sm text-(--ink)"
        >
          {c.label}
          <button
            type="button"
            aria-label={`Remove ${c.label}`}
            className="rounded-full px-1.5 text-(--muted) hover:text-(--ink)"
            onClick={() =>
              onChange(
                withList(
                  filters,
                  c.key,
                  filters.lists[c.key].filter((v) => v !== c.value),
                ),
              )
            }
          >
            ×
          </button>
        </span>
      ))}

      {hasListFilters(filters) && (
        <button type="button" className={ghostButtonClass} onClick={() => onChange({ ...filters, lists: emptyLists() })}>
          Clear filters
        </button>
      )}
    </div>
  );
}

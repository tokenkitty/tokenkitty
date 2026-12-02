import { useState } from "react";
import BreakdownTable from "../components/BreakdownTable";
import TrendChart from "../components/TrendChart";
import { Card, ErrorText, Loading, Notice } from "../components/ui";
import type { Breakdown, Summary, Timeseries } from "../lib/api";
import { daysBetween, effectiveRange, type Filters, withList } from "../lib/filters";
import { formatChange, formatCount, formatPercent, formatRange, formatUSD, planName } from "../lib/format";
import { useReport } from "../lib/queries";
import type { Measure } from "../lib/series";

interface Props {
  filters: Filters;
  tz: string;
  onChange: (f: Filters) => void;
}

/** Weekly bars past two months keep the chart readable. */
export function intervalFor(from: string, to: string): "day" | "week" {
  return daysBetween(from, to) > 62 ? "week" : "day";
}

export default function Overview({ filters, tz, onChange }: Props) {
  const range = effectiveRange(filters, tz);
  const interval = intervalFor(range.from, range.to);
  const [measure, setMeasure] = useState<Measure>("real");
  const summary = useReport<Summary>("summary", filters);
  const series = useReport<Timeseries>("timeseries", filters, { group_by: "tool", interval });
  const byTool = useReport<Breakdown>("breakdown", filters, { dimension: "tool" });

  return (
    <div className="space-y-4">
      {summary.isPending ? <Loading /> : summary.isError ? <ErrorText error={summary.error} /> : <Headline s={summary.data} />}

      <Card
        title={measure === "real" ? "Real cost by tool" : "API-equivalent cost by tool"}
        action={
          <div role="group" aria-label="Measure" className="inline-flex rounded-md border border-(--border) p-0.5 text-sm">
            {(
              [
                ["real", "Real cost"],
                ["api_equivalent", "API-equivalent"],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                aria-pressed={measure === id}
                onClick={() => setMeasure(id)}
                className={`rounded px-2.5 py-1 ${measure === id ? "bg-(--surface-2) text-(--ink)" : "text-(--muted) hover:text-(--ink)"}`}
              >
                {label}
              </button>
            ))}
          </div>
        }
      >
        {series.isPending ? (
          <Loading />
        ) : series.isError ? (
          <ErrorText error={series.error} />
        ) : (
          <TrendChart points={series.data.points} from={series.data.from} to={series.data.to} interval={series.data.interval} measure={measure} />
        )}
      </Card>

      <Card title="By tool">
        {byTool.isPending ? (
          <Loading />
        ) : byTool.isError ? (
          <ErrorText error={byTool.error} />
        ) : (
          <BreakdownTable dimension="tool" name="Tool" rows={byTool.data.rows} onSelect={(r) => onChange(withList(filters, "tool", [r.key]))} />
        )}
      </Card>
    </div>
  );
}

function Headline({ s }: { s: Summary }) {
  const real = Number(s.cost_real_usd);
  const equiv = Number(s.cost_api_equivalent_usd);
  const prevLabel = `vs ${formatRange(s.previous.from, s.previous.to)}`;
  const tokens = s.tokens.input + s.tokens.output;
  return (
    <div className="space-y-3">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-5">
        <Stat
          label="Real cost"
          value={formatUSD(s.cost_real_usd)}
          change={formatChange(real, Number(s.previous.cost_real_usd))}
          note={Number(s.cost_plan_fees_usd) > 0 ? `${prevLabel}; includes ${formatUSD(s.cost_plan_fees_usd)} plan fees` : prevLabel}
          hero
        />
        <Stat
          label="API-equivalent"
          value={formatUSD(s.cost_api_equivalent_usd)}
          change={formatChange(equiv, Number(s.previous.cost_api_equivalent_usd))}
          note="Plan usage valued at API list prices"
        />
        <Stat label="Sessions" value={formatCount(s.sessions)} change={formatChange(s.sessions, s.previous.sessions)} note={prevLabel} />
        <Stat
          label="Active people"
          value={formatCount(s.active_people)}
          change={formatChange(s.active_people, s.previous.active_people)}
          note={prevLabel}
        />
        <Stat
          label="Tokens"
          value={formatCount(tokens)}
          change={formatChange(tokens, s.previous.tokens.input + s.previous.tokens.output)}
          note={`Input + output; ${formatCount(s.tokens.cache_read)} cache reads`}
        />
      </div>
      {s.cost_estimated_share !== null && s.cost_estimated_share > 0 && (
        <p className="text-sm text-(--muted)">
          {formatPercent(s.cost_estimated_share)} of real cost is estimated from list prices; the rest was reported by the vendor.
        </p>
      )}
      {s.unpriced_events > 0 && (
        <Notice>
          {formatCount(s.unpriced_events)} {s.unpriced_events === 1 ? "event uses a model" : "events use models"} with no known price, so{" "}
          {s.unpriced_events === 1 ? "its" : "their"} cost is missing from these totals.
        </Notice>
      )}
      {s.unpriced_plans.length > 0 && (
        <Notice>
          {`No price is known for ${s.unpriced_plans.map(planName).join(", ")}, so ${s.unpriced_plans.length === 1 ? "its" : "their"} fees are missing from real cost.`}
        </Notice>
      )}
      {s.boundary_warning && (
        <Notice>This range includes days from before the reporting time zone was changed; those days keep their old boundaries.</Notice>
      )}
    </div>
  );
}

function Stat({ label, value, change, note, hero }: { label: string; value: string; change: string | null; note: string; hero?: boolean }) {
  return (
    <div className="rounded-lg border border-(--border) bg-(--surface) p-4">
      <p className="text-sm text-(--ink-2)">{label}</p>
      <p className={`mt-1 font-semibold ${hero ? "text-3xl" : "text-2xl"}`}>{value}</p>
      <p className="mt-1 text-xs text-(--muted)">
        {change && <span className="mr-1 font-medium text-(--ink-2)">{change}</span>}
        {note}
      </p>
    </div>
  );
}

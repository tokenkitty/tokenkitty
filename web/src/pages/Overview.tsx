import { useState } from "react";
import BreakdownTable from "../components/BreakdownTable";
import TrendChart from "../components/TrendChart";
import { Card, ErrorText, Loading, Notice, Segmented, Skeleton } from "../components/ui";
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
      {summary.isPending ? <HeadlineSkeleton /> : summary.isError ? <ErrorText error={summary.error} /> : <Headline s={summary.data} />}

      <Card
        title={measure === "real" ? "Real cost by tool" : "API-equivalent cost by tool"}
        description={
          measure === "real"
            ? "Money actually spent: vendor bills, plan fees and usage paid at API prices."
            : "Subscription and seat usage, valued at API list prices."
        }
        action={
          <Segmented
            label="Measure"
            value={measure}
            onChange={setMeasure}
            options={[
              ["real", "Real cost"],
              ["api_equivalent", "API-equivalent"],
            ]}
          />
        }
      >
        {series.isPending ? (
          <Skeleton className="h-64 w-full" />
        ) : series.isError ? (
          <ErrorText error={series.error} />
        ) : (
          <TrendChart points={series.data.points} from={series.data.from} to={series.data.to} interval={series.data.interval} measure={measure} />
        )}
      </Card>

      <Card title="By tool" description="Choose a tool to filter every report by it." flush>
        {byTool.isPending ? (
          <div className="px-4 pb-4 sm:px-5">
            <Loading />
          </div>
        ) : byTool.isError ? (
          <div className="px-4 pb-4 sm:px-5">
            <ErrorText error={byTool.error} />
          </div>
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
    <div
      className={`rounded-xl border bg-(--surface) p-4 shadow-(--shadow-sm) ${hero ? "border-(--accent)/40 col-span-2 lg:col-span-1" : "border-(--border)"}`}
    >
      <p className="text-xs font-medium text-(--muted)">{label}</p>
      <p className={`mt-1 font-semibold tracking-tight ${hero ? "text-3xl" : "text-2xl"}`}>{value}</p>
      <p className="mt-1.5 flex flex-wrap items-center gap-x-1.5 text-xs text-(--muted)">
        {change && <span className="rounded bg-(--surface-2) px-1 py-px font-medium text-(--ink)">{change}</span>}
        <span>{note}</span>
      </p>
    </div>
  );
}

function HeadlineSkeleton() {
  return (
    <div role="status" className="grid grid-cols-2 gap-3 lg:grid-cols-5">
      <span className="sr-only">Loading…</span>
      {Array.from({ length: 5 }, (_, i) => (
        <div key={i} className={`space-y-2 rounded-xl border border-(--border) bg-(--surface) p-4 ${i === 0 ? "col-span-2 lg:col-span-1" : ""}`}>
          <Skeleton className="h-3 w-20" />
          <Skeleton className="h-7 w-28" />
          <Skeleton className="h-3 w-32" />
        </div>
      ))}
    </div>
  );
}

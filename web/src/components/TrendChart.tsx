import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import type { Point } from "../lib/api";
import { formatDay, formatUSD, formatUSDAxis, toolName } from "../lib/format";
import { type Measure, OTHER, pivot, seriesColor } from "../lib/series";
import { Empty } from "./ui";

interface Props {
  points: Point[];
  from: string;
  to: string;
  interval: "day" | "week";
  measure: Measure;
}

function seriesName(key: string): string {
  return key === OTHER ? "Other tools" : toolName(key);
}

/** Cost per day or week, stacked by tool. */
export default function TrendChart({ points, from, to, interval, measure }: Props) {
  const { rows, series } = pivot(points, measure, from, to, interval);
  if (series.length === 0) {
    return <Empty>{measure === "real" ? "No real cost in this range." : "No subscription usage in this range."}</Empty>;
  }
  return (
    <div>
      {series.length > 1 && (
        <ul className="mb-2 flex flex-wrap gap-x-4 gap-y-1 text-sm text-(--ink-2)" aria-label="Legend">
          {series.map((s) => (
            <li key={s} className="inline-flex items-center gap-1.5">
              <span aria-hidden="true" className="inline-block size-2.5 rounded-sm" style={{ background: seriesColor(s) }} />
              {seriesName(s)}
            </li>
          ))}
        </ul>
      )}
      <div className="h-64" role="img" aria-label={`${measure === "real" ? "Real cost" : "API-equivalent cost"} per ${interval}, by tool`}>
        <ResponsiveContainer width="100%" height="100%">
          <BarChart data={rows} margin={{ top: 8, right: 8, bottom: 0, left: 0 }} barCategoryGap={rows.length > 40 ? 1 : "20%"}>
            <CartesianGrid vertical={false} stroke="var(--grid)" />
            <XAxis
              dataKey="period"
              tickFormatter={(d: string) => formatDay(d)}
              tick={{ fill: "var(--muted)", fontSize: 12 }}
              axisLine={{ stroke: "var(--axis)" }}
              tickLine={false}
              minTickGap={24}
            />
            <YAxis tickFormatter={formatUSDAxis} tick={{ fill: "var(--muted)", fontSize: 12 }} axisLine={false} tickLine={false} width={56} />
            <Tooltip
              cursor={{ fill: "var(--surface-2)" }}
              content={({ active, label, payload }) => {
                if (!active || !payload?.length) return null;
                const items = payload.filter((p) => Number(p.value) > 0).reverse();
                const total = items.reduce((sum, p) => sum + Number(p.value), 0);
                return (
                  <div className="rounded-md border border-(--border) bg-(--surface) px-3 py-2 text-sm shadow-md">
                    <p className="mb-1 font-medium text-(--ink)">
                      {interval === "week" ? `Week of ${formatDay(String(label))}` : formatDay(String(label))}
                    </p>
                    {items.map((p) => (
                      <p key={String(p.dataKey)} className="flex items-center gap-2 text-(--ink-2)">
                        <span aria-hidden="true" className="inline-block size-2.5 rounded-sm" style={{ background: seriesColor(String(p.dataKey)) }} />
                        <span className="flex-1">{seriesName(String(p.dataKey))}</span>
                        <span className="text-(--ink)">{formatUSD(Number(p.value))}</span>
                      </p>
                    ))}
                    {items.length > 1 && <p className="mt-1 border-t border-(--border) pt-1 text-right text-(--ink)">{formatUSD(total)}</p>}
                    {items.length === 0 && <p className="text-(--muted)">No cost</p>}
                  </div>
                );
              }}
            />
            {series.map((s, i) => (
              <Bar
                key={s}
                dataKey={s}
                stackId="cost"
                fill={seriesColor(s)}
                stroke="var(--surface)"
                strokeWidth={1}
                radius={i === series.length - 1 ? [4, 4, 0, 0] : 0}
                isAnimationActive={false}
              />
            ))}
          </BarChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

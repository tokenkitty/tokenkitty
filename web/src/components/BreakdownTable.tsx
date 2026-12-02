import type { BreakdownRow, Dimension } from "../lib/api";
import { formatCount, formatPercent, formatUSD, rowLabel } from "../lib/format";
import { seriesColor } from "../lib/series";
import { Empty } from "./ui";

interface Props {
  dimension: Dimension;
  rows: BreakdownRow[];
  /** Name of the first column. */
  name: string;
  /** Called when a row is chosen, to filter by it. */
  onSelect?: (row: BreakdownRow) => void;
}

/** Ranked cost per group, with each row's share of the total. */
export default function BreakdownTable({ dimension, rows, name, onSelect }: Props) {
  if (rows.length === 0) {
    return <Empty>No usage in this range.</Empty>;
  }
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[640px] text-sm">
        <thead>
          <tr className="border-b border-(--border) text-left text-xs font-medium text-(--muted)">
            <th className="py-2 pr-3 font-medium">{name}</th>
            <th className="py-2 pr-3 text-right font-medium">Real cost</th>
            <th className="py-2 pr-3 text-right font-medium" title="Subscription and seat plan usage, valued at API list prices">
              API-equivalent
            </th>
            <th className="w-40 py-2 pr-3 font-medium">Share</th>
            <th className="py-2 pr-3 text-right font-medium" title="Input + output tokens">
              Tokens
            </th>
            <th className="py-2 text-right font-medium">Sessions</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const label = rowLabel(dimension, r.key, r.label);
            const tokens = r.tokens.input + r.tokens.output;
            return (
              <tr key={r.key} className="border-b border-(--border) last:border-0">
                <td className="max-w-80 truncate py-2 pr-3">
                  <span className="inline-flex items-center gap-2">
                    {dimension === "tool" && (
                      <span aria-hidden="true" className="inline-block size-2.5 shrink-0 rounded-sm" style={{ background: seriesColor(r.key) }} />
                    )}
                    {onSelect ? (
                      <button
                        type="button"
                        className="truncate text-left text-(--accent) hover:underline"
                        title={`Show only ${label}`}
                        onClick={() => onSelect(r)}
                      >
                        {label}
                      </button>
                    ) : (
                      <span className="truncate" title={label}>
                        {label}
                      </span>
                    )}
                  </span>
                </td>
                <td className="py-2 pr-3 text-right">{formatUSD(r.cost_real_usd)}</td>
                <td className="py-2 pr-3 text-right text-(--ink-2)">{formatUSD(r.cost_api_equivalent_usd)}</td>
                <td className="py-2 pr-3">
                  <span className="flex items-center gap-2">
                    <span className="h-1.5 flex-1 rounded-full bg-(--surface-2)">
                      <span className="block h-1.5 rounded-full bg-(--accent)" style={{ width: `${Math.min(100, r.share * 100)}%` }} />
                    </span>
                    <span className="w-12 text-right text-(--ink-2)">{formatPercent(r.share)}</span>
                  </span>
                </td>
                <td
                  className="py-2 pr-3 text-right text-(--ink-2)"
                  title={`Input ${r.tokens.input.toLocaleString()}, output ${r.tokens.output.toLocaleString()}, cache read ${r.tokens.cache_read.toLocaleString()}, cache write ${r.tokens.cache_write.toLocaleString()}`}
                >
                  {formatCount(tokens)}
                </td>
                <td className="py-2 text-right text-(--ink-2)">{formatCount(r.sessions)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

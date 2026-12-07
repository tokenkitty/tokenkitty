import type { BreakdownRow, Dimension } from "../lib/api";
import { formatCount, formatPercent, formatUSD, rowLabel } from "../lib/format";
import { seriesColor } from "../lib/series";
import { Empty, table } from "./ui";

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
    return <Empty title="No usage in this range">Try a longer date range, or clear the filters.</Empty>;
  }
  return (
    <div className={table.wrap}>
      <table className={`${table.table} min-w-[680px]`}>
        <thead>
          <tr className={table.headRow}>
            <th className={table.th}>{name}</th>
            <th className={`${table.th} ${table.num}`}>Real cost</th>
            <th className={`${table.th} ${table.num}`} title="Subscription and seat plan usage, valued at API list prices">
              API-equivalent
            </th>
            <th className={`${table.th} w-44`} title="Share of real plus API-equivalent cost">
              Share
            </th>
            <th className={`${table.th} ${table.num}`} title="Input + output tokens">
              Tokens
            </th>
            <th className={`${table.th} ${table.num}`}>Sessions</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const label = rowLabel(dimension, r.key, r.label);
            const tokens = r.tokens.input + r.tokens.output;
            return (
              <tr key={r.key} className={table.row}>
                <td className={`${table.td} max-w-80 truncate`}>
                  <span className="inline-flex items-center gap-2">
                    {dimension === "tool" && (
                      <span aria-hidden="true" className="inline-block size-2.5 shrink-0 rounded-sm" style={{ background: seriesColor(r.key) }} />
                    )}
                    {onSelect ? (
                      <button
                        type="button"
                        className="truncate text-left font-medium text-(--ink) hover:text-(--accent) hover:underline"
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
                <td className={`${table.td} ${table.num} font-medium`}>{formatUSD(r.cost_real_usd)}</td>
                <td className={`${table.td} ${table.num} text-(--ink-2)`}>{formatUSD(r.cost_api_equivalent_usd)}</td>
                <td className={table.td}>
                  <span className="flex items-center gap-2">
                    <span className="h-1.5 flex-1 rounded-full bg-(--surface-2)">
                      <span className="block h-1.5 rounded-full bg-(--accent)" style={{ width: `${Math.min(100, r.share * 100)}%` }} />
                    </span>
                    <span className="w-12 text-right text-(--ink-2)">{formatPercent(r.share)}</span>
                  </span>
                </td>
                <td
                  className={`${table.td} ${table.num} text-(--ink-2)`}
                  title={`Input ${r.tokens.input.toLocaleString()}, output ${r.tokens.output.toLocaleString()}, cache read ${r.tokens.cache_read.toLocaleString()}, cache write ${r.tokens.cache_write.toLocaleString()}`}
                >
                  {formatCount(tokens)}
                </td>
                <td className={`${table.td} ${table.num} text-(--ink-2)`}>{formatCount(r.sessions)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

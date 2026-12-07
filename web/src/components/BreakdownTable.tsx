import type { BreakdownRow, Dimension, RepoEfficiency } from "../lib/api";
import { costBasis, formatCount, formatPercent, formatUSD, rowLabel } from "../lib/format";
import { seriesColor } from "../lib/series";
import { Empty, Pill, table } from "./ui";

interface Props {
  dimension: Dimension;
  rows: BreakdownRow[];
  /** Name of the first column. */
  name: string;
  /** Called when a row is chosen, to filter by it. */
  onSelect?: (row: BreakdownRow) => void;
  /** Merged PRs per repo, to add the cost per merged PR columns (repos only). */
  prs?: { byRepo: Map<string, RepoEfficiency>; min: number };
}

/** Ranked cost per group, with each row's share of the total. */
export default function BreakdownTable({ dimension, rows, name, onSelect, prs }: Props) {
  if (rows.length === 0) {
    return <Empty title="No usage in this range">Try a longer date range, or clear the filters.</Empty>;
  }
  return (
    <div className={table.wrap}>
      <table className={`${table.table} ${prs ? "min-w-[940px]" : "min-w-[760px]"}`}>
        <thead>
          <tr className={table.headRow}>
            <th className={table.th}>{name}</th>
            <th className={`${table.th} ${table.num}`}>Real cost</th>
            <th className={table.th} title="Where most of the cost comes from">
              Basis
            </th>
            <th className={`${table.th} ${table.num}`} title="Subscription and seat plan usage, valued at API list prices">
              API-equivalent
            </th>
            {prs && (
              <>
                <th className={`${table.th} ${table.num}`}>Merged PRs</th>
                <th className={`${table.th} ${table.num}`} title="All spend in the repo over the range, divided by the PRs merged in it">
                  Per merged PR
                </th>
              </>
            )}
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
                <td className={table.td}>
                  <BasisPill row={r} />
                </td>
                <td className={`${table.td} ${table.num} text-(--ink-2)`}>{formatUSD(r.cost_api_equivalent_usd)}</td>
                {prs && <PRCells e={prs.byRepo.get(r.key)} min={prs.min} />}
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

/** Merged PRs and cost per merged PR: real cost, with the API-equivalent value of plan usage under it. */
function PRCells({ e, min }: { e: RepoEfficiency | undefined; min: number }) {
  const merged = e?.merged_prs ?? 0;
  const real = e?.cost_real_per_pr_usd;
  const equiv = e?.cost_api_equivalent_per_pr_usd;
  return (
    <>
      <td className={`${table.td} ${table.num} text-(--ink-2)`}>{merged > 0 ? formatCount(merged) : "–"}</td>
      <td className={`${table.td} ${table.num}`}>
        {real == null || equiv == null ? (
          <span className="text-(--muted)" title={merged > 0 ? `Shown from ${min} merged PRs` : "No merged PRs in this range"}>
            –
          </span>
        ) : (
          <span className="inline-flex flex-col items-end leading-tight">
            <span className="font-medium">{formatUSD(real)}</span>
            {Number(equiv) > 0 && <span className="text-xs text-(--muted)">{`${formatUSD(equiv)} API-eq.`}</span>}
          </span>
        )}
      </td>
    </>
  );
}

function BasisPill({ row }: { row: BreakdownRow }) {
  const b = costBasis(row);
  if (!b) return <span className="text-(--muted)">–</span>;
  return (
    <Pill tone={b.tone} title={b.title}>
      {b.label}
    </Pill>
  );
}

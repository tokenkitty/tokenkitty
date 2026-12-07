import BreakdownTable from "../components/BreakdownTable";
import { buttonClass, Card, ErrorText, Loading } from "../components/ui";
import type { Breakdown, BreakdownRow, Dimension } from "../lib/api";
import { type Filters, type ListKey, toSearch, withList } from "../lib/filters";
import { formatCount, formatUSD } from "../lib/format";
import { useReport } from "../lib/queries";

interface Props {
  dimension: Dimension;
  /** Header of the first column. */
  name: string;
  /** The filter a row sets when chosen. */
  filterKey: ListKey;
  filters: Filters;
  /** Called with the new filters when a row is chosen: open the overview for it. */
  onSelect: (f: Filters) => void;
}

const plurals: Record<string, string> = { Person: "people" };

/** A ranked table of spend per person or repo, with a CSV export. */
export default function BreakdownPage({ dimension, name, filterKey, filters, onSelect }: Props) {
  const report = useReport<Breakdown>("breakdown", filters, { dimension, limit: "500" });
  const csv = `/api/v1/export.csv${toSearch(filters, { dimension, limit: "500" })}`;

  function select(r: BreakdownRow) {
    onSelect(withList(filters, filterKey, [r.key]));
  }

  const rows = report.data?.rows ?? [];
  return (
    <Card
      flush
      title={report.data ? `${formatCount(rows.length)} ${rows.length === 1 ? name.toLowerCase() : (plurals[name] ?? `${name.toLowerCase()}s`)}` : name}
      description={
        report.data && rows.length > 0
          ? `${formatUSD(report.data.total.cost_real_usd)} real cost, ${formatUSD(report.data.total.cost_api_equivalent_usd)} API-equivalent. A session counts once in each row it touches.`
          : undefined
      }
      action={
        <a href={csv} download className={`${buttonClass} py-1 text-xs`}>
          <svg viewBox="0 0 16 16" className="h-3.5 w-3.5" fill="none" stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M8 2.5v8M4.5 7 8 10.5 11.5 7M3 13.5h10" />
          </svg>
          Download CSV
        </a>
      }
    >
      {report.isPending ? (
        <div className="px-4 pb-4 sm:px-5">
          <Loading rows={6} />
        </div>
      ) : report.isError ? (
        <div className="px-4 pb-4 sm:px-5">
          <ErrorText error={report.error} />
        </div>
      ) : (
        <BreakdownTable dimension={dimension} name={name} rows={rows} onSelect={select} />
      )}
    </Card>
  );
}

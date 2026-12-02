import BreakdownTable from "../components/BreakdownTable";
import { Card, ErrorText, Loading } from "../components/ui";
import type { Breakdown, BreakdownRow, Dimension } from "../lib/api";
import { type Filters, type ListKey, toSearch, withList } from "../lib/filters";
import { formatUSD } from "../lib/format";
import { useReport } from "../lib/queries";

interface Props {
  dimension: Dimension;
  title: string;
  /** Header of the first column. */
  name: string;
  /** The filter a row sets when chosen. */
  filterKey: ListKey;
  filters: Filters;
  /** Called with the new filters when a row is chosen: open the overview for it. */
  onSelect: (f: Filters) => void;
}

export default function BreakdownPage({ dimension, title, name, filterKey, filters, onSelect }: Props) {
  const report = useReport<Breakdown>("breakdown", filters, { dimension, limit: "500" });
  const csv = `/api/v1/export.csv${toSearch(filters, { dimension, limit: "500" })}`;

  function select(r: BreakdownRow) {
    onSelect(withList(filters, filterKey, [r.key]));
  }

  return (
    <Card
      title={title}
      action={
        <a href={csv} download className="text-sm text-(--accent) hover:underline">
          Download CSV
        </a>
      }
    >
      {report.isPending ? (
        <Loading />
      ) : report.isError ? (
        <ErrorText error={report.error} />
      ) : (
        <>
          <BreakdownTable dimension={dimension} name={name} rows={report.data.rows} onSelect={select} />
          {report.data.rows.length > 0 && (
            <p className="mt-3 text-xs text-(--muted)">
              Total: {formatUSD(report.data.total.cost_real_usd)} real, {formatUSD(report.data.total.cost_api_equivalent_usd)} API-equivalent.
              Sessions are counted once per row they touch.
            </p>
          )}
        </>
      )}
    </Card>
  );
}

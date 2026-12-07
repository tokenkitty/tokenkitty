import { FlameIcon } from "../components/icons";
import { Card, Empty, ErrorText, Loading, Notice, table } from "../components/ui";
import type { Sessions } from "../lib/api";
import { type Filters, withList } from "../lib/filters";
import { formatCount, formatDuration, formatTime, formatUSD, rowLabel, toolName } from "../lib/format";
import { useReport } from "../lib/queries";
import { seriesColor } from "../lib/series";

const costLabel = "Session cost (before reconciliation with vendor billing)";
const costHelp =
  "What the session's own usage costs at reported or list prices. Vendor bills are matched to usage per day, not per session, so these are for ranking and are never added up into totals.";

/** The most expensive sessions in the range: metadata only (D16). */
export default function SessionsPage({ filters, onSelect }: { filters: Filters; onSelect: (f: Filters) => void }) {
  const report = useReport<Sessions>("sessions", filters, { limit: "100" });
  const sessions = report.data?.sessions ?? [];
  return (
    <div className="space-y-4">
      <Notice tone="info">
        Session costs are before reconciliation with vendor billing, which is matched to usage per day, not per session. Use them to find the sessions
        that cost the most. They are never added up; totals are on the Overview.
      </Notice>
      <Card flush title="Most expensive sessions" description="Up to 100, by session cost. Only metadata is kept: no prompts, responses, files or commands.">
        {report.isPending ? (
          <div className="px-4 pb-4 sm:px-5">
            <Loading rows={6} />
          </div>
        ) : report.isError ? (
          <div className="px-4 pb-4 sm:px-5">
            <ErrorText error={report.error} />
          </div>
        ) : sessions.length === 0 ? (
          <Empty title="No sessions in this range" icon={<FlameIcon className="h-6 w-6" />}>
            Sessions appear when a collector reports usage. Vendor imports have no sessions.
          </Empty>
        ) : (
          <div className={table.wrap}>
            <table className={`${table.table} min-w-[880px]`}>
              <thead>
                <tr className={table.headRow}>
                  <th className={table.th}>Session</th>
                  <th className={table.th}>Repo</th>
                  <th className={table.th}>Models</th>
                  <th className={table.th}>Started</th>
                  <th className={`${table.th} ${table.num}`}>Duration</th>
                  <th className={`${table.th} ${table.num}`} title="Input and output tokens">
                    Tokens
                  </th>
                  <th className={`${table.th} ${table.num}`} title={`${costLabel}. ${costHelp}`}>
                    <span className="underline decoration-dotted underline-offset-2">Session cost</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {sessions.map((s) => (
                  <tr key={`${s.source}:${s.session_id}`} className={table.row}>
                    <td className={`${table.td} max-w-64`}>
                      <span className="flex items-center gap-2">
                        <span aria-hidden="true" className="inline-block size-2.5 shrink-0 rounded-sm" style={{ background: seriesColor(s.tool) }} />
                        <span className="min-w-0">
                          <span className="block truncate font-medium">{toolName(s.tool)}</span>
                          <button
                            type="button"
                            className="block max-w-full truncate text-left text-xs text-(--muted) hover:text-(--accent) hover:underline"
                            title={`Show the overview for ${rowLabel("person", s.person_key, s.person)}`}
                            onClick={() => onSelect(withList(filters, "person_id", [s.person_key]))}
                          >
                            {rowLabel("person", s.person_key, s.person)}
                          </button>
                        </span>
                      </span>
                    </td>
                    <td className={`${table.td} max-w-56 truncate text-(--ink-2)`} title={s.repo}>
                      {s.repo ? rowLabel("repo", s.repo, s.repo) : "No repo"}
                    </td>
                    <td className={`${table.td} max-w-48 truncate text-(--ink-2)`} title={s.models.join(", ")}>
                      {s.models.length ? s.models.join(", ") : "–"}
                    </td>
                    <td className={`${table.td} whitespace-nowrap text-(--ink-2)`}>{formatTime(s.started_at)}</td>
                    <td className={`${table.td} ${table.num} text-(--ink-2)`}>{formatDuration(s.duration_seconds)}</td>
                    <td className={`${table.td} ${table.num} text-(--ink-2)`}>{formatCount(s.tokens)}</td>
                    <td className={`${table.td} ${table.num} font-medium`}>{formatUSD(s.cost_before_reconciliation_usd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

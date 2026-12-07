import { type FormEvent, useState } from "react";
import { Dialog, useAsk } from "../components/dialog";
import { PlusIcon, WalletIcon } from "../components/icons";
import { Menu } from "../components/menu";
import { useToast } from "../components/toast";
import { Button, ErrorText, Field, inputClass, PageHeader, Pill, Select, Skeleton } from "../components/ui";
import { usePeople, useTeams } from "../lib/admin";
import {
  type Budget,
  type BudgetChange,
  budgetLabel,
  budgetState,
  type Channel,
  pace,
  parseThresholds,
  type Period,
  periodName,
  type Scope,
  scopeName,
  useBudgets,
  useChannels,
  useCreateBudget,
  useDeleteBudget,
  useUpdateBudget,
} from "../lib/alerts";
import { todayIn } from "../lib/filters";
import { formatRange, formatUSD } from "../lib/format";

interface Props {
  orgName: string;
  tz: string;
  isAdmin: boolean;
}

/** Budgets and their spend this period. Admins create, change and delete them. */
export default function Budgets({ orgName, tz, isAdmin }: Props) {
  const budgets = useBudgets();
  const channels = useChannels(isAdmin);
  const [adding, setAdding] = useState(false);
  const today = todayIn(tz);
  const channelList = channels.data?.channels ?? [];

  const header = (
    <PageHeader
      title="Budgets"
      description="Budgets count real cost: vendor bills, plan fees and usage paid at API prices. Usage covered by a subscription or seat is not money spent, so it does not count. Each threshold alerts once per period."
      action={
        isAdmin ? (
          <Button variant="primary" onClick={() => setAdding(true)}>
            <PlusIcon />
            New budget
          </Button>
        ) : undefined
      }
    />
  );

  if (budgets.isPending) {
    return (
      <div className="space-y-5">
        {header}
        <div role="status" className="grid gap-4 lg:grid-cols-2">
          <span className="sr-only">Loading…</span>
          {[0, 1].map((i) => (
            <div key={i} className="space-y-3 rounded-xl border border-(--border) bg-(--surface) p-5">
              <Skeleton className="h-3 w-24" />
              <Skeleton className="h-5 w-40" />
              <Skeleton className="h-7 w-32" />
              <Skeleton className="h-2 w-full" />
            </div>
          ))}
        </div>
      </div>
    );
  }
  if (budgets.isError) return <ErrorText error={budgets.error} />;
  const list = budgets.data;

  return (
    <div className="space-y-5">
      {header}
      {adding && <BudgetDialog channels={channelList} onClose={() => setAdding(false)} />}
      {list.length > 0 && <Summary budgets={list} />}
      {list.length === 0 ? (
        <EmptyBudgets isAdmin={isAdmin} onAdd={() => setAdding(true)} />
      ) : (
        <div className="grid gap-4 lg:grid-cols-2">
          {list.map((b) => (
            <BudgetCard key={b.id} budget={b} orgName={orgName} today={today} isAdmin={isAdmin} channels={channelList} />
          ))}
        </div>
      )}
    </div>
  );
}

function Summary({ budgets }: { budgets: Budget[] }) {
  const over = budgets.filter((b) => (b.status?.percent ?? 0) >= 100).length;
  const warned = budgets.filter((b) => {
    const pct = b.status?.percent ?? 0;
    return pct < 100 && b.thresholds.some((t) => t < 100 && pct >= t);
  }).length;
  const tile = (label: string, value: number, tone: string) => (
    <div className="rounded-xl border border-(--border) bg-(--surface) px-4 py-3 shadow-(--shadow-sm)">
      <div className="text-xs font-medium text-(--muted)">{label}</div>
      <div className={`mt-0.5 text-2xl font-semibold ${tone}`}>{value}</div>
    </div>
  );
  return (
    <div className="grid grid-cols-3 gap-3 sm:max-w-xl">
      {tile("Budgets", budgets.length, "")}
      {tile("Past a threshold", warned, warned > 0 ? "text-(--warn-ink)" : "")}
      {tile("At or over budget", over, over > 0 ? "text-(--error-ink)" : "")}
    </div>
  );
}

function EmptyBudgets({ isAdmin, onAdd }: { isAdmin: boolean; onAdd: () => void }) {
  return (
    <div className="flex flex-col items-center rounded-xl border border-dashed border-(--axis) bg-(--surface) px-6 py-14 text-center">
      <span className="rounded-full bg-(--accent-bg) p-3 text-(--accent)">
        <WalletIcon className="h-6 w-6" />
      </span>
      <h2 className="mt-3 font-semibold">No budgets yet</h2>
      <p className="mt-1 max-w-md text-sm text-(--muted)">
        {isAdmin
          ? "Set a monthly, weekly or daily budget for the organization, a team, a person or a repo, and get an alert at 50%, 80% and 100%."
          : "An admin can set budgets for the organization, teams, people or repos."}
      </p>
      {isAdmin && (
        <Button variant="primary" className="mt-5" onClick={onAdd}>
          Add your first budget
        </Button>
      )}
    </div>
  );
}

function BudgetCard({
  budget: b,
  orgName,
  today,
  isAdmin,
  channels,
}: {
  budget: Budget;
  orgName: string;
  today: string;
  isAdmin: boolean;
  channels: Channel[];
}) {
  const [editing, setEditing] = useState(false);
  const remove = useDeleteBudget();
  const { confirm } = useAsk();
  const toast = useToast();
  const label = budgetLabel(b, orgName);
  const p = b.status ? pace(b.status, today) : null;
  const state = budgetState(b, p);
  const names = b.channels.map((id) => channels.find((c) => c.id === id)?.name).filter((n): n is string => Boolean(n));

  async function del() {
    const ok = await confirm({
      title: `Delete the ${periodName(b.period).toLowerCase()} budget for ${label}?`,
      body: "Alerts it already sent stay in the history.",
      confirmLabel: "Delete budget",
      danger: true,
    });
    if (ok)
      remove.mutate(b.id, {
        onSuccess: () => toast("Budget deleted"),
        onError: (e) => toast(e.message, "error"),
      });
  }

  return (
    <section
      aria-label={`${label}, ${periodName(b.period).toLowerCase()} budget`}
      className="flex flex-col rounded-xl border border-(--border) bg-(--surface) p-5 shadow-(--shadow-sm)"
    >
      {editing && <BudgetDialog budget={b} channels={channels} onClose={() => setEditing(false)} />}
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-1.5 text-xs text-(--muted)">
            <span>{scopeName(b.scope)}</span>
            <span aria-hidden="true">·</span>
            <span>{periodName(b.period)}</span>
          </div>
          <h2 className="truncate font-semibold" title={label}>
            {label}
          </h2>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Pill tone={state.tone}>{state.label}</Pill>
          {isAdmin && (
            <Menu
              label={`Actions for the ${label} budget`}
              items={[
                { label: "Edit", onSelect: () => setEditing(true) },
                {
                  label: "Delete",
                  danger: true,
                  disabled: remove.isPending,
                  onSelect: () => void del(),
                },
              ]}
            />
          )}
        </div>
      </div>

      {b.status ? (
        <>
          <div className="mt-3 flex items-baseline justify-between gap-3">
            <p>
              <span className="text-2xl font-semibold tracking-tight">{formatUSD(b.status.spent_usd)}</span>
              <span className="text-sm text-(--ink-2)">{` of ${formatUSD(b.amount_usd)}`}</span>
            </p>
            <span
              className={`text-sm font-medium ${state.tone === "error" ? "text-(--error-ink)" : "text-(--ink-2)"}`}
            >{`${Number(b.status.percent.toFixed(1))}%`}</span>
          </div>
          <Meter budget={b} label={label} />
          <p className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-(--muted)">
            <span>{formatRange(b.status.from, b.status.to)}</span>
            {p && p.daysLeft > 0 && <span>{p.daysLeft === 1 ? "1 day left" : `${p.daysLeft} days left`}</span>}
            {p?.projectedUSD != null && (
              <span>
                {"At this pace "}
                <span className={p.projectedUSD > Number(b.amount_usd) ? "font-medium text-(--warn-ink)" : "text-(--ink-2)"}>
                  {formatUSD(p.projectedUSD)}
                </span>
                {" by the end"}
              </span>
            )}
          </p>
        </>
      ) : (
        <p className="mt-3 text-sm text-(--muted)">Spend is not available right now.</p>
      )}

      {isAdmin && (
        <p className="mt-4 border-t border-(--border) pt-3 text-xs text-(--muted)">
          {names.length > 0 ? `Alerts to ${names.join(", ")}` : "No channels: alerts are kept in the history only"}
        </p>
      )}
    </section>
  );
}

/** Spend as a bar, with a labelled mark at each threshold. */
function Meter({ budget: b, label }: { budget: Budget; label: string }) {
  const st = b.status!;
  const scale = Math.max(100, ...b.thresholds);
  const at = (pct: number) => `${(Math.min(pct, scale) / scale) * 100}%`;
  const fill = st.percent >= 100 ? "bg-(--error-ink)" : b.thresholds.some((t) => st.percent >= t) ? "bg-(--series-4)" : "bg-(--accent)";
  return (
    <div className="mt-2">
      <div
        role="meter"
        aria-label={`${label}, spent`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(st.percent)}
        aria-valuetext={`${formatUSD(st.spent_usd)} of ${formatUSD(b.amount_usd)}`}
        className="relative h-2 rounded-full bg-(--surface-2)"
      >
        <div className={`h-full rounded-full transition-[width] duration-500 ${fill}`} style={{ width: at(st.percent) }} />
        {b.thresholds.map((t) => (
          <span
            key={t}
            aria-hidden="true"
            className={`absolute -top-1 h-4 w-0.5 rounded-full ${st.percent >= t ? "bg-(--ink)" : "bg-(--axis)"}`}
            style={{ left: `calc(${at(t)} - 1px)` }}
          />
        ))}
      </div>
      <div aria-hidden="true" className="relative mt-1 h-4 text-[11px] text-(--muted)">
        {b.thresholds.map((t) => (
          <span key={t} className="absolute -translate-x-1/2 last:-translate-x-full" style={{ left: at(t) }}>
            {`${t}%`}
          </span>
        ))}
      </div>
    </div>
  );
}

function BudgetDialog({ budget, channels, onClose }: { budget?: Budget; channels: Channel[]; onClose: () => void }) {
  const toast = useToast();
  const people = usePeople();
  const teams = useTeams();
  const create = useCreateBudget();
  const update = useUpdateBudget();
  const [scope, setScope] = useState<Scope>(budget?.scope ?? "org");
  const [scopeId, setScopeId] = useState(budget?.scope_id ?? "");
  const [period, setPeriod] = useState<Period>(budget?.period ?? "month");
  const [amount, setAmount] = useState(budget?.amount_usd ?? "");
  const [thresholds, setThresholds] = useState((budget?.thresholds ?? [50, 80, 100]).join(", "));
  const [picked, setPicked] = useState<string[]>(budget?.channels ?? []);
  const [problem, setProblem] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const t = parseThresholds(thresholds);
    if (!t) {
      setProblem("Thresholds must be 1 to 10 different whole percentages from 1 to 1000, such as 50, 80, 100.");
      return;
    }
    if (scope !== "org" && scopeId.trim() === "") {
      setProblem(`Pick a ${scopeName(scope).toLowerCase()}.`);
      return;
    }
    setProblem("");
    const change: BudgetChange = {
      scope,
      period,
      amount_usd: amount.trim(),
      thresholds: t,
      channels: picked,
    };
    if (scope !== "org") change.scope_id = scopeId.trim();
    const done = () => {
      toast(budget ? "Budget saved" : "Budget added");
      onClose();
    };
    if (budget) update.mutate({ id: budget.id, change }, { onSuccess: done });
    else create.mutate(change, { onSuccess: done });
  }

  const error = create.error ?? update.error;
  const pending = create.isPending || update.isPending;
  return (
    <Dialog
      open
      onClose={onClose}
      size="lg"
      title={budget ? "Edit budget" : "New budget"}
      description="Real cost only. Each threshold alerts once per period."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="budget-form" disabled={pending}>
            {pending ? "Saving…" : budget ? "Save changes" : "Add budget"}
          </Button>
        </>
      }
    >
      <form id="budget-form" onSubmit={submit} className="space-y-5" aria-label={budget ? "Edit budget" : "New budget"}>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="For">
            <Select
              className="w-full"
              value={scope}
              onChange={(e) => {
                setScope(e.target.value as Scope);
                setScopeId("");
              }}
            >
              <option value="org">The whole organization</option>
              <option value="team">A team</option>
              <option value="person">A person</option>
              <option value="repo">A repo</option>
            </Select>
          </Field>
          {scope === "team" && (
            <Field label="Team">
              <Select className="w-full" value={scopeId} onChange={(e) => setScopeId(e.target.value)}>
                <option value="">Pick a team</option>
                {(teams.data ?? []).map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          {scope === "person" && (
            <Field label="Person">
              <Select className="w-full" value={scopeId} onChange={(e) => setScopeId(e.target.value)}>
                <option value="">Pick a person</option>
                {(people.data ?? [])
                  .filter((p) => p.active || p.id === scopeId)
                  .map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.display_name}
                    </option>
                  ))}
              </Select>
            </Field>
          )}
          {scope === "repo" && (
            <Field label="Repo">
              <input
                className={`${inputClass} w-full`}
                placeholder="github.com/acme/api"
                value={scopeId}
                onChange={(e) => setScopeId(e.target.value)}
              />
            </Field>
          )}
          <Field label="Amount">
            <div className="relative">
              <span className="pointer-events-none absolute inset-y-0 left-2.5 flex items-center text-sm text-(--muted)">$</span>
              <input
                className={`${inputClass} w-full pl-6`}
                inputMode="decimal"
                required
                placeholder="500"
                aria-label="Amount in US dollars"
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
              />
            </div>
          </Field>
          <Field label="Period" hint="Days, weeks and months follow the organization's reporting time zone.">
            <Select className="w-full" value={period} onChange={(e) => setPeriod(e.target.value as Period)}>
              <option value="month">Monthly</option>
              <option value="week">Weekly (Monday to Sunday)</option>
              <option value="day">Daily</option>
            </Select>
          </Field>
          <Field label="Alert at" hint="Percentages, separated by commas. Above 100 warns of overspend.">
            <input className={`${inputClass} w-full`} value={thresholds} onChange={(e) => setThresholds(e.target.value)} />
          </Field>
        </div>
        <ChannelPicker channels={channels} picked={picked} onChange={setPicked} />
        {(problem || error) && (
          <p role="alert" className="text-sm text-(--error-ink)">
            {problem || error?.message}
          </p>
        )}
      </form>
    </Dialog>
  );
}

export function ChannelPicker({ channels, picked, onChange }: { channels: Channel[]; picked: string[]; onChange: (ids: string[]) => void }) {
  return (
    <fieldset className="space-y-1.5 text-sm">
      <legend className="font-medium text-(--ink-2)">Send alerts to</legend>
      {channels.length === 0 ? (
        <p className="text-(--muted)">No channels yet. Add one on the Alerts page; until then alerts are kept in the history only.</p>
      ) : (
        <div className="flex flex-wrap gap-2">
          {channels.map((c) => {
            const on = picked.includes(c.id);
            return (
              <label
                key={c.id}
                className={`flex cursor-pointer items-center gap-2 rounded-md border px-2.5 py-1.5 ${on ? "border-(--accent) bg-(--accent-bg)" : "border-(--border) hover:bg-(--surface-2)"}`}
              >
                <input
                  type="checkbox"
                  className="accent-(--accent)"
                  checked={on}
                  onChange={(e) => onChange(e.target.checked ? [...picked, c.id] : picked.filter((id) => id !== c.id))}
                />
                {c.name}
              </label>
            );
          })}
        </div>
      )}
    </fieldset>
  );
}

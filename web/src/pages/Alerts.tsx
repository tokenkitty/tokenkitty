import { type FormEvent, useState } from "react";
import { BellIcon, ChatIcon, FlameIcon, MailIcon, PlusIcon, WalletIcon, WebhookIcon } from "../components/icons";
import {
  buttonClass,
  Card,
  dangerLinkClass,
  ErrorText,
  Field,
  inputClass,
  Loading,
  Notice,
  PageHeader,
  Pill,
  primaryButtonClass,
} from "../components/ui";
import {
  type Alert,
  alertStatus,
  alertTone,
  type Channel,
  channelKind,
  type ChannelKind,
  type RunawayRule,
  useAlertHistory,
  useChannels,
  useCreateChannel,
  useDeleteChannel,
  useRunawayRule,
  useSetRunawayRule,
  useTestChannel,
} from "../lib/alerts";
import { formatAgo, formatCount, formatTime, formatUSD } from "../lib/format";
import { ChannelPicker } from "./Budgets";

/** Alert history, the runaway-session rule and, for admins, where alerts go. */
export default function Alerts({ isAdmin }: { isAdmin: boolean }) {
  return (
    <div className="space-y-5">
      <PageHeader
        title="Alerts"
        description="Alerts go out when a budget crosses a threshold or a session runs away. Each one is sent once, and kept here."
      />
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_380px]">
        <History />
        <div className="space-y-4">
          <RunawayCard isAdmin={isAdmin} />
          {isAdmin && <ChannelsCard />}
        </div>
      </div>
    </div>
  );
}

type Show = "all" | "budget_threshold" | "runaway_session";

function History() {
  const history = useAlertHistory();
  const [show, setShow] = useState<Show>("all");
  const filters: [Show, string][] = [
    ["all", "All"],
    ["budget_threshold", "Budgets"],
    ["runaway_session", "Sessions"],
  ];
  return (
    <Card
      title="History"
      action={
        <div role="group" aria-label="Show" className="inline-flex rounded-md border border-(--border) p-0.5 text-xs">
          {filters.map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-pressed={show === id}
              onClick={() => setShow(id)}
              className={`rounded px-2.5 py-1 ${show === id ? "bg-(--surface-2) font-medium text-(--ink)" : "text-(--muted) hover:text-(--ink)"}`}
            >
              {label}
            </button>
          ))}
        </div>
      }
    >
      {history.isPending ? (
        <Loading />
      ) : history.isError ? (
        <ErrorText error={history.error} />
      ) : (
        <HistoryList alerts={history.data.filter((a) => show === "all" || a.kind === show)} />
      )}
    </Card>
  );
}

function HistoryList({ alerts }: { alerts: Alert[] }) {
  if (alerts.length === 0) {
    return (
      <div className="flex flex-col items-center py-10 text-center">
        <span className="rounded-full bg-(--surface-2) p-3 text-(--muted)">
          <BellIcon className="h-6 w-6" />
        </span>
        <p className="mt-3 text-sm font-medium">No alerts yet</p>
        <p className="mt-1 max-w-sm text-sm text-(--muted)">They appear here when a budget crosses a threshold or a session runs away.</p>
      </div>
    );
  }
  return (
    <ol className="-mx-4 divide-y divide-(--border)">
      {alerts.map((a) => (
        <li key={a.id} className={`flex gap-3 px-4 py-3 ${a.status === "superseded" ? "opacity-70" : ""}`}>
          <span
            className={`mt-0.5 h-fit shrink-0 rounded-full p-2 ${a.kind === "runaway_session" ? "bg-(--warn-bg) text-(--warn-ink)" : "bg-(--accent-bg) text-(--accent)"}`}
          >
            {a.kind === "runaway_session" ? <FlameIcon /> : <WalletIcon />}
          </span>
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
              <p className="font-medium">{a.title}</p>
              <time dateTime={a.created_at} title={formatTime(a.created_at)} className="shrink-0 text-xs text-(--muted)">
                {formatAgo(a.created_at)}
              </time>
            </div>
            {a.text && <p className="text-sm text-(--ink-2)">{a.text}</p>}
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Pill tone={alertTone(a.status)}>{alertStatus(a.status)}</Pill>
              <span className="text-(--muted)">{statusDetail(a)}</span>
            </div>
          </div>
        </li>
      ))}
    </ol>
  );
}

function statusDetail(a: Alert): string {
  switch (a.status) {
    case "sent":
      return a.sent_at ? `Delivered ${formatAgo(a.sent_at)}` : "";
    case "failed": {
      const tries = a.attempts === 1 ? "once" : `${a.attempts} times`;
      return `${a.last_error ?? "Delivery failed"} (tried ${tries})`;
    }
    case "no_channels":
      return "No channels were set for it";
    case "superseded":
      return "A higher threshold was sent instead";
    default:
      return "";
  }
}

function RunawayCard({ isAdmin }: { isAdmin: boolean }) {
  const rule = useRunawayRule();
  const channels = useChannels(isAdmin);
  const on = Boolean(rule.data && (rule.data.max_session_usd || rule.data.max_tokens_per_hour));
  return (
    <Card title="Runaway sessions" action={rule.data ? <Pill tone={on ? "ok" : "neutral"}>{on ? "On" : "Off"}</Pill> : undefined}>
      <p className="mb-4 text-sm text-(--muted)">
        One alert per session whose cost, or tokens per hour, reach a limit. Session cost is before reconciliation with vendor billing.
      </p>
      {rule.isPending ? (
        <Loading />
      ) : rule.isError ? (
        <ErrorText error={rule.error} />
      ) : isAdmin ? (
        <RunawayForm key={rule.data.updated_at ?? "new"} rule={rule.data} channels={channels.data?.channels ?? []} />
      ) : (
        <RunawaySummary rule={rule.data} />
      )}
    </Card>
  );
}

function RunawaySummary({ rule }: { rule: RunawayRule }) {
  if (!rule.max_session_usd && !rule.max_tokens_per_hour) return <p className="text-sm text-(--ink-2)">No limits are set.</p>;
  const parts = [];
  if (rule.max_session_usd) parts.push(`a session costs ${formatUSD(rule.max_session_usd)} or more`);
  if (rule.max_tokens_per_hour) parts.push(`a session uses ${formatCount(rule.max_tokens_per_hour)} tokens per hour or more`);
  return <p className="text-sm text-(--ink-2)">{`Alerts when ${parts.join(", or when ")}.`}</p>;
}

function RunawayForm({ rule, channels }: { rule: RunawayRule; channels: Channel[] }) {
  const save = useSetRunawayRule();
  const [usd, setUsd] = useState(rule.max_session_usd ?? "");
  const [rate, setRate] = useState(rule.max_tokens_per_hour ? String(rule.max_tokens_per_hour) : "");
  const [picked, setPicked] = useState<string[]>(rule.channels);
  const [problem, setProblem] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const r = rate.replace(/[,_\s]/g, "");
    if (r !== "" && !/^\d+$/.test(r)) {
      setProblem("Tokens per hour must be a whole number.");
      return;
    }
    setProblem("");
    save.mutate({ max_session_usd: usd.trim() || null, max_tokens_per_hour: r ? Number(r) : null, channels: picked });
  }

  return (
    <form onSubmit={submit} className="space-y-4" aria-label="Runaway session rule">
      <div className="grid grid-cols-2 gap-3">
        <Field label="Cost per session">
          <div className="relative">
            <span className="pointer-events-none absolute inset-y-0 left-2.5 flex items-center text-sm text-(--muted)">$</span>
            <input
              className={`${inputClass} w-full pl-6`}
              inputMode="decimal"
              placeholder="No limit"
              aria-label="Cost per session in US dollars"
              value={usd}
              onChange={(e) => setUsd(e.target.value)}
            />
          </div>
        </Field>
        <Field label="Tokens per hour">
          <input className={`${inputClass} w-full`} inputMode="numeric" placeholder="No limit" value={rate} onChange={(e) => setRate(e.target.value)} />
        </Field>
      </div>
      <ChannelPicker channels={channels} picked={picked} onChange={setPicked} />
      {(problem || save.error) && (
        <p role="alert" className="text-sm text-(--error-ink)">
          {problem || save.error?.message}
        </p>
      )}
      <div className="flex items-center gap-3">
        <button type="submit" className={primaryButtonClass} disabled={save.isPending}>
          {save.isPending ? "Saving…" : "Save rule"}
        </button>
        {save.isSuccess && (
          <span role="status" className="text-sm text-(--ok-ink)">
            Saved
          </span>
        )}
      </div>
    </form>
  );
}

const kindIcon: Record<ChannelKind, typeof ChatIcon> = { slack: ChatIcon, webhook: WebhookIcon, email: MailIcon };

function ChannelsCard() {
  const list = useChannels();
  const [adding, setAdding] = useState(false);
  return (
    <Card
      title="Channels"
      action={
        list.data?.secret_key_set && !adding ? (
          <button type="button" className={`${buttonClass} inline-flex items-center gap-1 py-1 text-xs`} onClick={() => setAdding(true)}>
            <PlusIcon className="h-3.5 w-3.5" />
            Add
          </button>
        ) : undefined
      }
    >
      <p className="mb-3 text-sm text-(--muted)">Slack, a webhook of your own, or email. Addresses and secrets are stored encrypted and never shown again.</p>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorText error={list.error} />
      ) : (
        <div className="space-y-3">
          {!list.data.secret_key_set && (
            <Notice>Set TOKENKITTY_SECRET_KEY on the server (at least 32 characters) to store channels. Their addresses are encrypted with it.</Notice>
          )}
          {list.data.channels.length === 0 && !adding ? (
            <p className="rounded-md bg-(--surface-2) px-3 py-4 text-center text-sm text-(--muted)">No channels yet. Alerts are kept in the history only.</p>
          ) : (
            <ul className="-mx-4 divide-y divide-(--border)">
              {list.data.channels.map((c) => (
                <ChannelRow key={c.id} channel={c} />
              ))}
            </ul>
          )}
          {adding && <NewChannel emailEnabled={list.data.email_enabled} onDone={() => setAdding(false)} />}
        </div>
      )}
    </Card>
  );
}

function ChannelRow({ channel: c }: { channel: Channel }) {
  const test = useTestChannel();
  const remove = useDeleteChannel();
  const Icon = kindIcon[c.kind] ?? WebhookIcon;
  return (
    <li className="px-4 py-2.5">
      <div className="flex items-center gap-3">
        <span className="shrink-0 rounded-md bg-(--surface-2) p-1.5 text-(--ink-2)" title={channelKind(c.kind)}>
          <Icon />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-medium">{c.name}</p>
          <p className="truncate text-xs text-(--muted)">{`${channelKind(c.kind)} · ${c.hint}`}</p>
        </div>
        <button type="button" className={`${buttonClass} py-1 text-xs`} disabled={test.isPending} onClick={() => test.mutate(c.id)}>
          {test.isPending ? "Sending…" : "Test"}
        </button>
        <button
          type="button"
          className={`${dangerLinkClass} text-xs`}
          disabled={remove.isPending}
          aria-label={`Delete ${c.name}`}
          onClick={() => {
            if (window.confirm(`Delete ${c.name}? Budgets and the runaway rule stop sending to it.`)) remove.mutate(c.id);
          }}
        >
          Delete
        </button>
      </div>
      {test.data && (
        <p role="status" className={`mt-1.5 text-xs ${test.data.ok ? "text-(--ok-ink)" : "text-(--error-ink)"}`}>
          {test.data.ok ? "Test alert sent. Check that it arrived." : `The test failed: ${test.data.message ?? "no details"}`}
        </p>
      )}
      {(test.error ?? remove.error) && (
        <p role="alert" className="mt-1.5 text-xs text-(--error-ink)">
          {(test.error ?? remove.error)?.message}
        </p>
      )}
    </li>
  );
}

function NewChannel({ emailEnabled, onDone }: { emailEnabled: boolean; onDone: () => void }) {
  const create = useCreateChannel();
  const [kind, setKind] = useState<ChannelKind>("slack");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [secret, setSecret] = useState("");
  const [to, setTo] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const target = kind === "email" ? { to: to.trim() } : kind === "webhook" && secret ? { url: url.trim(), secret } : { url: url.trim() };
    create.mutate({ kind, name: name.trim(), ...target }, { onSuccess: onDone });
  }

  const kinds: [ChannelKind, string][] = [
    ["slack", "Slack"],
    ["webhook", "Webhook"],
    ["email", "Email"],
  ];
  return (
    <form onSubmit={submit} className="space-y-3 rounded-md border border-(--border) bg-(--page) p-3" aria-label="New channel">
      <div role="radiogroup" aria-label="Kind" className="grid grid-cols-3 gap-1 rounded-md bg-(--surface-2) p-1 text-sm">
        {kinds.map(([id, label]) => {
          const Icon = kindIcon[id];
          const disabled = id === "email" && !emailEnabled;
          return (
            <button
              key={id}
              type="button"
              role="radio"
              aria-checked={kind === id}
              disabled={disabled}
              title={disabled ? "Set TOKENKITTY_SMTP_ADDR and TOKENKITTY_SMTP_FROM on the server first" : undefined}
              onClick={() => setKind(id)}
              className={`inline-flex items-center justify-center gap-1.5 rounded px-2 py-1.5 disabled:opacity-40 ${kind === id ? "bg-(--surface) font-medium shadow-sm" : "text-(--ink-2) hover:text-(--ink)"}`}
            >
              <Icon className="h-3.5 w-3.5" />
              {label}
            </button>
          );
        })}
      </div>
      <Field label="Name">
        <input className={`${inputClass} w-full`} required maxLength={100} placeholder="Engineering leads" value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      {kind === "email" ? (
        <Field label="Recipients" hint="Up to 20 addresses, separated by commas.">
          <input className={`${inputClass} w-full`} required placeholder="lead@example.com, cfo@example.com" value={to} onChange={(e) => setTo(e.target.value)} />
        </Field>
      ) : (
        <Field
          label={kind === "slack" ? "Incoming webhook URL" : "URL"}
          hint={kind === "slack" ? "In Slack: Apps, Incoming Webhooks, Add to Slack, then copy the URL." : "An https URL. Each alert is a JSON POST."}
        >
          <input
            className={`${inputClass} w-full`}
            type="password"
            autoComplete="off"
            required
            placeholder={kind === "slack" ? "https://hooks.slack.com/services/…" : "https://example.com/hooks/tokenkitty"}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
        </Field>
      )}
      {kind === "webhook" && (
        <Field label="Signing secret (optional)" hint="Signs each request: X-Tokenkitty-Signature is sha256= and the HMAC-SHA256 of the body.">
          <input className={`${inputClass} w-full`} type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
      )}
      {!emailEnabled && kind !== "email" && (
        <p className="text-xs text-(--muted)">Email needs TOKENKITTY_SMTP_ADDR and TOKENKITTY_SMTP_FROM on the server.</p>
      )}
      {create.error && (
        <p role="alert" className="text-sm text-(--error-ink)">
          {create.error.message}
        </p>
      )}
      <div className="flex items-center gap-2">
        <button type="submit" className={primaryButtonClass} disabled={create.isPending}>
          {create.isPending ? "Adding…" : "Add channel"}
        </button>
        <button type="button" className={buttonClass} onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}

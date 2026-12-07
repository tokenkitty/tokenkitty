import { type FormEvent, useState } from "react";
import { Dialog, useAsk } from "../components/dialog";
import { BellIcon, ChatIcon, FlameIcon, MailIcon, PlusIcon, WalletIcon, WebhookIcon } from "../components/icons";
import { Menu } from "../components/menu";
import { useToast } from "../components/toast";
import { Button, Card, ErrorText, Field, inputClass, Loading, Notice, PageHeader, Pill, Segmented } from "../components/ui";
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
  const filters: (readonly [Show, string])[] = [
    ["all", "All"],
    ["budget_threshold", "Budgets"],
    ["runaway_session", "Sessions"],
  ];
  return (
    <Card title="History" flush action={<Segmented label="Show" size="xs" value={show} onChange={setShow} options={filters} />}>
      {history.isPending ? (
        <div className="px-5 pb-4">
          <Loading rows={5} />
        </div>
      ) : history.isError ? (
        <div className="px-5 pb-4">
          <ErrorText error={history.error} />
        </div>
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
    <ol className="divide-y divide-(--border) border-t border-(--border)">
      {alerts.map((a) => (
        <li key={a.id} className={`flex gap-3 px-4 py-3.5 sm:px-5 ${a.status === "superseded" ? "opacity-70" : ""}`}>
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
  const toast = useToast();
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
    save.mutate(
      { max_session_usd: usd.trim() || null, max_tokens_per_hour: r ? Number(r) : null, channels: picked },
      { onSuccess: (res) => toast(res.rule.max_session_usd || res.rule.max_tokens_per_hour ? "Runaway rule saved" : "Runaway alerts turned off") },
    );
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
          <input
            className={`${inputClass} w-full`}
            inputMode="numeric"
            placeholder="No limit"
            value={rate}
            onChange={(e) => setRate(e.target.value)}
          />
        </Field>
      </div>
      <ChannelPicker channels={channels} picked={picked} onChange={setPicked} />
      {(problem || save.error) && (
        <p role="alert" className="text-sm text-(--error-ink)">
          {problem || save.error?.message}
        </p>
      )}
      <Button type="submit" variant="primary" disabled={save.isPending}>
        {save.isPending ? "Saving…" : "Save rule"}
      </Button>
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
        list.data?.secret_key_set ? (
          <Button className="py-1 text-xs" onClick={() => setAdding(true)}>
            <PlusIcon className="h-3.5 w-3.5" />
            Add
          </Button>
        ) : undefined
      }
    >
      <p className="mb-3 text-sm text-(--muted)">
        Slack, a webhook of your own, or email. Addresses and secrets are stored encrypted and never shown again.
      </p>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorText error={list.error} />
      ) : (
        <div className="space-y-3">
          {!list.data.secret_key_set && (
            <Notice>
              Set TOKENKITTY_SECRET_KEY on the server (at least 32 characters) to store channels. Their addresses are encrypted with it.
            </Notice>
          )}
          {list.data.channels.length === 0 ? (
            <p className="rounded-md bg-(--surface-2) px-3 py-4 text-center text-sm text-(--muted)">
              No channels yet. Alerts are kept in the history only.
            </p>
          ) : (
            <ul className="-mx-4 divide-y divide-(--border)">
              {list.data.channels.map((c) => (
                <ChannelRow key={c.id} channel={c} />
              ))}
            </ul>
          )}
          {adding && <NewChannel emailEnabled={list.data.email_enabled} onClose={() => setAdding(false)} />}
        </div>
      )}
    </Card>
  );
}

function ChannelRow({ channel: c }: { channel: Channel }) {
  const test = useTestChannel();
  const remove = useDeleteChannel();
  const { confirm } = useAsk();
  const toast = useToast();
  const Icon = kindIcon[c.kind] ?? WebhookIcon;

  function sendTest() {
    test.mutate(c.id, {
      onSuccess: (r) =>
        r.ok ? toast(`Test alert sent to ${c.name}. Check that it arrived.`) : toast(`Test failed: ${r.message ?? "no details"}`, "error"),
      onError: (e) => toast(e.message, "error"),
    });
  }

  async function del() {
    const ok = await confirm({
      title: `Delete ${c.name}?`,
      body: "Budgets and the runaway rule stop sending to it.",
      confirmLabel: "Delete channel",
      danger: true,
    });
    if (ok) remove.mutate(c.id, { onSuccess: () => toast(`${c.name} deleted`), onError: (e) => toast(e.message, "error") });
  }

  return (
    <li className="flex items-center gap-3 px-4 py-2.5">
      <span className="shrink-0 rounded-lg bg-(--surface-2) p-1.5 text-(--ink-2)" title={channelKind(c.kind)}>
        <Icon />
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{c.name}</p>
        <p className="truncate text-xs text-(--muted)">{`${channelKind(c.kind)} · ${c.hint}`}</p>
      </div>
      <Button className="py-1 text-xs" disabled={test.isPending} onClick={sendTest}>
        {test.isPending ? "Sending…" : "Test"}
      </Button>
      <Menu label={`Actions for ${c.name}`} items={[{ label: "Delete", danger: true, disabled: remove.isPending, onSelect: () => void del() }]} />
    </li>
  );
}

function NewChannel({ emailEnabled, onClose }: { emailEnabled: boolean; onClose: () => void }) {
  const create = useCreateChannel();
  const toast = useToast();
  const [kind, setKind] = useState<ChannelKind>("slack");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [secret, setSecret] = useState("");
  const [to, setTo] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const target = kind === "email" ? { to: to.trim() } : kind === "webhook" && secret ? { url: url.trim(), secret } : { url: url.trim() };
    create.mutate(
      { kind, name: name.trim(), ...target },
      {
        onSuccess: () => {
          toast(`${name.trim()} added. Send a test to check it.`);
          onClose();
        },
      },
    );
  }

  const kinds: [ChannelKind, string][] = [
    ["slack", "Slack"],
    ["webhook", "Webhook"],
    ["email", "Email"],
  ];
  return (
    <Dialog
      open
      onClose={onClose}
      title="Add a channel"
      description="Where alerts are sent. The address is stored encrypted and never shown again."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="channel-form" disabled={create.isPending}>
            {create.isPending ? "Adding…" : "Add channel"}
          </Button>
        </>
      }
    >
      <form id="channel-form" onSubmit={submit} className="space-y-4" aria-label="New channel">
        <div role="radiogroup" aria-label="Kind" className="grid grid-cols-3 gap-1 rounded-lg bg-(--surface-2) p-1 text-sm">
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
                className={`inline-flex items-center justify-center gap-1.5 rounded px-2 py-1.5 disabled:opacity-40 ${kind === id ? "bg-(--surface) font-medium shadow-(--shadow-sm)" : "text-(--ink-2) hover:text-(--ink)"}`}
              >
                <Icon className="h-3.5 w-3.5" />
                {label}
              </button>
            );
          })}
        </div>
        <Field label="Name">
          <input
            className={`${inputClass} w-full`}
            required
            maxLength={100}
            placeholder="Engineering leads"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {kind === "email" ? (
          <Field label="Recipients" hint="Up to 20 addresses, separated by commas.">
            <input
              className={`${inputClass} w-full`}
              required
              placeholder="lead@example.com, cfo@example.com"
              value={to}
              onChange={(e) => setTo(e.target.value)}
            />
          </Field>
        ) : (
          <Field
            label={kind === "slack" ? "Incoming webhook URL" : "URL"}
            hint={
              kind === "slack" ? "In Slack: Apps, Incoming Webhooks, Add to Slack, then copy the URL." : "An https URL. Each alert is a JSON POST."
            }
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
      </form>
    </Dialog>
  );
}

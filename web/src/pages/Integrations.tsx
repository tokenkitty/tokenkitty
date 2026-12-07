import { type FormEvent, useState } from "react";
import { useAsk } from "../components/dialog";
import { useToast } from "../components/toast";
import { Button, Card, Empty, ErrorText, Field, inputClass, Loading, Notice, Pill } from "../components/ui";
import {
  type Integration,
  typedValues,
  useIntegrations,
  useRemoveIntegration,
  useRunIntegration,
  useSaveIntegration,
  useTestIntegration,
} from "../lib/admin";
import { formatCount } from "../lib/format";

const when = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

function formatWhen(iso: string | null): string {
  return iso ? when.format(new Date(iso)) : "never";
}

/** Vendor admin APIs that bring in usage the collector cannot see (admins only). */
export default function IntegrationsTab() {
  const list = useIntegrations();
  if (list.isPending) return <Loading />;
  if (list.isError) return <ErrorText error={list.error} />;
  const { integrations, secret_key_set } = list.data;
  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-sm text-(--muted)">
        Integrations import usage and cost from vendors' admin APIs every hour, and re-read the last two days because vendors finalize late. Where the
        same person's usage also comes from their machine, it is counted once, at the vendor's price. GitHub brings in merged pull requests (numbers,
        authors and merge times only) for the cost per merged PR on the Repos page.
      </p>
      {!secret_key_set && (
        <Notice>
          Set TOKENKITTY_SECRET_KEY on the server (at least 32 characters, for example the output of openssl rand -hex 32) to store API keys. Keys are
          stored encrypted with it.
        </Notice>
      )}
      {integrations.length === 0 ? (
        <Empty>This server offers no integrations.</Empty>
      ) : (
        integrations.map((i) => <IntegrationCard key={i.name} integration={i} canStore={secret_key_set} />)
      )}
    </div>
  );
}

function IntegrationCard({ integration: i, canStore }: { integration: Integration; canStore: boolean }) {
  const save = useSaveIntegration();
  const remove = useRemoveIntegration();
  const test = useTestIntegration();
  const run = useRunIntegration();
  const [values, setValues] = useState<Record<string, string>>({});
  const { confirm } = useAsk();
  const toast = useToast();

  const typed = typedValues(values);
  const missing = i.fields.filter((f) => f.required && !typed[f.name] && !i.credentials_set.includes(f.name));

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate(
      { name: i.name, credentials: typed },
      {
        onSuccess: () => {
          setValues({});
          toast(`${i.label} saved`);
        },
      },
    );
  }

  const status = !i.configured ? "Not set up" : i.enabled ? "On" : "Off";
  const error = save.error ?? remove.error ?? run.error;
  return (
    <Card
      title={i.label}
      action={<Pill tone={i.running ? "accent" : i.enabled ? (i.last_error ? "error" : "ok") : "neutral"}>{i.running ? "Running…" : status}</Pill>}
    >
      {i.configured && (
        <dl className="mb-4 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
          <dt className="text-(--muted)">Last run</dt>
          <dd>{formatWhen(i.last_run_at)}</dd>
          <dt className="text-(--muted)">Imported up to</dt>
          <dd>{formatWhen(i.imported_until)}</dd>
          {i.last_success_at && (
            <>
              <dt className="text-(--muted)">Last import</dt>
              <dd>{`${formatCount(i.last_imported)} rows`}</dd>
            </>
          )}
          {i.last_error && (
            <>
              <dt className="text-(--muted)">Last error</dt>
              <dd className="text-(--error-ink)">{i.last_error}</dd>
            </>
          )}
        </dl>
      )}

      <form onSubmit={submit} className="space-y-3" aria-label={`${i.label} settings`}>
        {i.fields.map((f) => (
          <Field key={f.name} label={`${f.label}${f.required ? "" : " (optional)"}`} hint={f.help}>
            <input
              className={`${inputClass} w-full max-w-lg`}
              type={f.secret ? "password" : "text"}
              autoComplete="off"
              placeholder={i.credentials_set.includes(f.name) ? "Saved. Type to replace it." : ""}
              value={values[f.name] ?? ""}
              onChange={(e) => setValues({ ...values, [f.name]: e.target.value })}
            />
          </Field>
        ))}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" variant="primary" disabled={!canStore || Object.keys(typed).length === 0 || save.isPending}>
            Save
          </Button>
          <Button disabled={missing.length > 0 || test.isPending} onClick={() => test.mutate({ name: i.name, credentials: typed })}>
            {test.isPending ? "Testing…" : "Test"}
          </Button>
          {i.configured && (
            <>
              <Button
                disabled={save.isPending || (!i.enabled && missing.length > 0)}
                onClick={() => save.mutate({ name: i.name, enabled: !i.enabled })}
              >
                {i.enabled ? "Turn off" : "Turn on"}
              </Button>
              <Button disabled={run.isPending || i.running} onClick={() => run.mutate(i.name)}>
                {run.isPending ? "Importing…" : "Run now"}
              </Button>
              <Button
                variant="ghost"
                className="text-(--error-ink)"
                onClick={async () => {
                  const ok = await confirm({
                    title: `Remove ${i.label}?`,
                    body: "Its stored key is deleted. Usage it already imported stays.",
                    confirmLabel: "Remove",
                    danger: true,
                  });
                  if (ok) remove.mutate(i.name, { onSuccess: () => toast(`${i.label} removed`) });
                }}
              >
                Remove
              </Button>
            </>
          )}
        </div>
        {test.data && (
          <p role="status" className={`text-sm ${test.data.ok ? "text-(--ink-2)" : "text-(--error-ink)"}`}>
            {test.data.ok ? "The key works." : `The key does not work: ${test.data.message ?? "no details"}`}
          </p>
        )}
        {run.data && (
          <p role="status" className={`text-sm ${run.data.error ? "text-(--error-ink)" : "text-(--ink-2)"}`}>
            {run.data.error
              ? `The import failed: ${run.data.error}`
              : `Imported ${formatCount(run.data.fetched)} rows: ${formatCount(run.data.accepted)} new or changed, ${formatCount(run.data.duplicates)} already known.`}
          </p>
        )}
        {error && (
          <p role="alert" className="text-sm text-(--error-ink)">
            {error instanceof Error ? error.message : "The change failed."}
          </p>
        )}
      </form>
    </Card>
  );
}

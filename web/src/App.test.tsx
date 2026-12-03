import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToString } from "react-dom/server";
import { describe, expect, it } from "vitest";
import App from "./App";
import type { Breakdown, Me, Summary, Timeseries } from "./lib/api";
import { emptyLists, type Filters } from "./lib/filters";
import { reportKey } from "./lib/queries";
import BreakdownPage from "./pages/BreakdownPage";
import Integrations from "./pages/Integrations";
import Manage from "./pages/Manage";
import Overview from "./pages/Overview";

const tokens = { input: 1200, output: 300, cache_read: 50_000, cache_write: 100, reasoning: 20 };
const range = { from: "2026-11-01", to: "2026-11-30", reporting_tz: "UTC", boundary_warning: false };
const filters: Filters = { from: "2026-11-01", to: "2026-11-30", lists: emptyLists() };

function seeded(): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const summary: Summary = {
    ...range,
    cost_real_usd: "13.000000",
    cost_api_equivalent_usd: "2.000000",
    cost_estimated_share: 0.6923,
    tokens,
    sessions: 2,
    active_people: 3,
    unpriced_events: 1,
    cost_plan_fees_usd: "20.000000",
    unpriced_plans: ["chatgpt_pro"],
    previous: { from: "2026-10-02", to: "2026-10-31", cost_real_usd: "10.000000", cost_api_equivalent_usd: "0.000000", tokens, sessions: 1, active_people: 1 },
  };
  const series: Timeseries = { ...range, interval: "day", group_by: "tool", points: [] };
  const rows = (dimension: Breakdown["dimension"]): Breakdown => ({
    ...range,
    dimension,
    total: { cost_real_usd: "13.000000", cost_api_equivalent_usd: "2.000000" },
    rows: [
      { key: "claude_code", label: "claude_code", cost_real_usd: "12.000000", cost_api_equivalent_usd: "2.000000", share: 0.9333, tokens, sessions: 1 },
      { key: "", label: "", cost_real_usd: "1.000000", cost_api_equivalent_usd: "0.000000", share: 0.0667, tokens, sessions: 1 },
    ],
  });
  client.setQueryData(reportKey("summary", filters), summary);
  client.setQueryData(reportKey("timeseries", filters, { group_by: "tool", interval: "day" }), series);
  client.setQueryData(reportKey("breakdown", filters, { dimension: "tool" }), rows("tool"));
  client.setQueryData(reportKey("breakdown", filters, { dimension: "repo", limit: "500" }), rows("repo"));
  return client;
}

describe("App", () => {
  it("shows a loading state before it knows who is signed in", () => {
    expect(renderToString(<App />)).toContain("Loading");
  });

  it("shows the dashboard for a signed-in user", () => {
    const client = seeded();
    const me: Me = { user: { id: "u1", email: "admin@example.com", role: "admin", person_id: null }, org: { name: "Acme", reporting_tz: "UTC" } };
    client.setQueryData(["me"], me);
    const html = renderToString(<App client={client} />);
    expect(html).toContain("Acme");
    expect(html).toContain("admin@example.com");
    expect(html).toContain("Sign out");
  });
});

describe("Overview", () => {
  it("shows the headline figures and notices", () => {
    const html = renderToString(
      <QueryClientProvider client={seeded()}>
        <Overview filters={filters} tz="UTC" onChange={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("$13.00");
    expect(html).toContain("$2.00");
    expect(html).toContain("+30%"); // 13 vs 10
    expect(html).toContain("69%</span>".replace("</span>", "")); // estimated share
    expect(html).toContain("no known price");
    expect(html).toContain("includes $20.00 plan fees");
    expect(html).toContain("No price is known for ChatGPT Pro");
    expect(html).toContain("Claude Code");
    expect(html).toContain("No real cost in this range.");
  });
});

describe("BreakdownPage", () => {
  it("lists rows, names empty keys and links the CSV with the filters", () => {
    const html = renderToString(
      <QueryClientProvider client={seeded()}>
        <BreakdownPage dimension="repo" title="Repos" name="Repo" filterKey="repo" filters={filters} onSelect={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("No repo");
    expect(html).toContain("$12.00");
    expect(html).toContain("/api/v1/export.csv?dimension=repo&amp;limit=500&amp;from=2026-11-01&amp;to=2026-11-30");
  });
});

describe("Manage", () => {
  function admin(): QueryClient {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    client.setQueryData(["admin", "people"], [
      { id: "p1", display_name: "Ana", primary_email: "ana@example.com", team_id: "t1", team_name: "Platform", active: true, actors: 2 },
    ]);
    client.setQueryData(["admin", "teams"], [{ id: "t1", name: "Platform", cost_center: "CC-1", people: 1 }]);
    client.setQueryData(["admin", "actors", true], [
      {
        id: "a1",
        kind: "api_key",
        value: "key-7",
        person_id: null,
        person_name: null,
        device_os: null,
        first_seen_at: "2026-06-01T00:00:00Z",
        last_used_on: "2026-06-02",
        possible_double_count: true,
      },
    ]);
    return client;
  }

  it("lists people with their team", () => {
    const html = renderToString(
      <QueryClientProvider client={admin()}>
        <Manage tab="people" onTab={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Ana");
    expect(html).toContain("ana@example.com");
    expect(html).toContain("Platform");
    expect(html).toContain("Add person");
  });

  it("lists teams", () => {
    const html = renderToString(
      <QueryClientProvider client={admin()}>
        <Manage tab="teams" onTab={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("CC-1");
    expect(html).toContain("Add team");
  });

  it("flags unassigned keys that may double count", () => {
    const html = renderToString(
      <QueryClientProvider client={admin()}>
        <Manage tab="unassigned" onTab={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("API key");
    expect(html).toContain("key-7");
    expect(html).toContain("Possible double count");
    expect(html).toContain("1 item has vendor API spend");
    expect(html).toContain("New person");
  });

  it("shows the reporting time zone and where a rebuild started", () => {
    const client = admin();
    client.setQueryData(["admin", "org"], { name: "Acme", reporting_tz: "Africa/Addis_Ababa", rollup_rebuilt_from: "2026-06-05" });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <Manage tab="organization" onTab={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Africa/Addis_Ababa");
    expect(html).toContain("Change time zone");
    expect(html).toContain("Days before Jun 5, 2026 keep the boundaries of an earlier time zone");
  });

  it("is only in the navigation for admins", () => {
    const client = seeded();
    const viewer: Me = { user: { id: "u2", email: "v@example.com", role: "viewer", person_id: null }, org: { name: "Acme", reporting_tz: "UTC" } };
    client.setQueryData(["me"], viewer);
    expect(renderToString(<App client={client} />)).not.toContain("Manage");
    const adminClient = seeded();
    adminClient.setQueryData(["me"], { ...viewer, user: { ...viewer.user, role: "admin" } });
    expect(renderToString(<App client={adminClient} />)).toContain("Manage");
  });
});

describe("Integrations", () => {
  function client(secretKeySet: boolean): QueryClient {
    const c = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    c.setQueryData(["admin", "integrations"], {
      secret_key_set: secretKeySet,
      integrations: [
        {
          name: "anthropic",
          label: "Anthropic (Claude Console or Claude Enterprise)",
          fields: [{ name: "api_key", label: "Admin API key", secret: true, required: true, help: "Only an organization admin can create one." }],
          configured: true,
          credentials_set: ["api_key"],
          enabled: true,
          imported_until: "2026-12-03T12:00:00Z",
          last_run_at: "2026-12-03T12:00:00Z",
          last_success_at: "2026-12-03T11:00:00Z",
          last_error: "Anthropic API error 503: overloaded_error: try later",
          last_imported: 1234,
          running: false,
        },
        {
          name: "openai",
          label: "OpenAI API",
          fields: [{ name: "admin_key", label: "Admin API key", secret: true, required: true }],
          configured: false,
          credentials_set: [],
          enabled: false,
          imported_until: null,
          last_run_at: null,
          last_success_at: null,
          last_error: null,
          last_imported: 0,
          running: false,
        },
      ],
    });
    return c;
  }

  it("shows each integration's state, without any stored key", () => {
    const html = renderToString(
      <QueryClientProvider client={client(true)}>
        <Integrations />
      </QueryClientProvider>,
    );
    expect(html).toContain("Anthropic (Claude Console or Claude Enterprise)");
    expect(html).toContain("Saved. Type to replace it.");
    expect(html).toContain("overloaded_error");
    expect(html).toContain("1,234 rows");
    expect(html).toContain("Turn off");
    expect(html).toContain("Not set up");
    expect(html).not.toContain("TOKENKITTY_SECRET_KEY");
  });

  it("explains the secret key when it is missing", () => {
    const html = renderToString(
      <QueryClientProvider client={client(false)}>
        <Integrations />
      </QueryClientProvider>,
    );
    expect(html).toContain("Set TOKENKITTY_SECRET_KEY on the server");
  });
});

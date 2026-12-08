import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToString } from "react-dom/server";
import { describe, expect, it } from "vitest";
import App from "./App";
import type { Breakdown, Me, Summary, Timeseries } from "./lib/api";
import { emptyLists, type Filters } from "./lib/filters";
import { reportKey } from "./lib/queries";
import Alerts from "./pages/Alerts";
import BreakdownPage from "./pages/BreakdownPage";
import Budgets from "./pages/Budgets";
import Integrations from "./pages/Integrations";
import Login, { ssoMessage } from "./pages/Login";
import Manage from "./pages/Manage";
import MyData from "./pages/MyData";
import Overview from "./pages/Overview";
import SessionsPage from "./pages/SessionsPage";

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
      {
        key: "claude_code",
        label: "claude_code",
        cost_real_usd: "12.000000",
        cost_api_equivalent_usd: "2.000000",
        share: 0.9333,
        tokens,
        sessions: 1,
        cost_estimated_usd: "9.000000",
        cost_plan_fees_usd: "0.000000",
      },
      {
        key: "",
        label: "",
        cost_real_usd: "1.000000",
        cost_api_equivalent_usd: "0.000000",
        share: 0.0667,
        tokens,
        sessions: 1,
        cost_estimated_usd: "0.000000",
        cost_plan_fees_usd: "0.000000",
      },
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
    expect(html).toContain('aria-label="Account: admin@example.com"');
    expect(html).toContain('aria-label="Open menu"');
    expect(html).toContain('aria-label="Switch to night mode"');
    expect(html).toContain("<h1");
    expect(html).toContain("Overview");
  });
});

describe("Login", () => {
  it("offers only a password when the server has no identity provider", () => {
    const client = new QueryClient();
    client.setQueryData(["auth-methods"], { password: true, oidc: null });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <Login ssoError="" />
      </QueryClientProvider>,
    );
    expect(html).not.toContain("Continue with");
    expect(html).toContain("Sign in");
  });

  it("offers the identity provider first and explains a failed attempt", () => {
    const client = new QueryClient();
    client.setQueryData(["auth-methods"], { password: true, oidc: { name: "Okta", start: "/api/v1/auth/oidc/start" } });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <Login ssoError="no_account" />
      </QueryClientProvider>,
    );
    expect(html).toContain('href="/api/v1/auth/oidc/start"');
    expect(html).toContain("Continue with <!-- -->Okta");
    expect(html.indexOf("Continue with")).toBeLessThan(html.indexOf('type="password"'));
    expect(html).toContain('role="alert"');
    expect(html).toContain("no Tokenkitty account for your email");
  });

  it("explains every way a sign-in through the provider ends", () => {
    expect(ssoMessage("", "Okta")).toBe("");
    for (const code of ["denied", "expired", "unverified", "no_account", "unavailable", "failed", "something-new"]) {
      expect(ssoMessage(code, "Okta")).not.toBe("");
    }
    expect(ssoMessage("denied", "Okta")).toContain("Okta");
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
        <BreakdownPage dimension="repo" name="Repo" filterKey="repo" filters={filters} onSelect={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("No repo");
    expect(html).toContain("$12.00");
    expect(html).toContain("/api/v1/export.csv?dimension=repo&amp;limit=500&amp;from=2026-11-01&amp;to=2026-11-30");
  });
});

describe("Repos", () => {
  it("adds merged PRs and the cost per merged PR", () => {
    const client = seeded();
    client.setQueryData(reportKey("efficiency", filters), {
      ...range,
      min_merged_prs: 3,
      merged_prs: 7,
      repos: [
        {
          repo: "claude_code",
          merged_prs: 6,
          cost_real_usd: "12.000000",
          cost_api_equivalent_usd: "2.000000",
          cost_real_per_pr_usd: "2.000000",
          cost_api_equivalent_per_pr_usd: "0.333333",
        },
        { repo: "", merged_prs: 1, cost_real_usd: "1.000000", cost_api_equivalent_usd: "0.000000", cost_real_per_pr_usd: null, cost_api_equivalent_per_pr_usd: null },
      ],
    });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <BreakdownPage dimension="repo" name="Repo" filterKey="repo" filters={filters} onSelect={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Merged PRs");
    expect(html).toContain("Per merged PR");
    expect(html).toContain("$2.00");
    expect(html).toContain("$0.33 API-eq.");
    expect(html).toContain('title="Shown from 3 merged PRs"');
    expect(html).toContain("Cost per merged PR is attributed by repo");
  });

  it("tells admins to connect GitHub when no PR merged", () => {
    const client = seeded();
    client.setQueryData(reportKey("efficiency", filters), { ...range, min_merged_prs: 3, merged_prs: 0, repos: [] });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <BreakdownPage dimension="repo" name="Repo" filterKey="repo" filters={filters} onSelect={() => {}} isAdmin />
      </QueryClientProvider>,
    );
    expect(html).toContain("Connect GitHub under Manage, Integrations");
  });
});

describe("Sessions", () => {
  it("ranks sessions by their cost before reconciliation, with no total", () => {
    const client = seeded();
    client.setQueryData(reportKey("sessions", filters, { limit: "100" }), {
      ...range,
      sessions: [
        {
          source: "claude_code_local",
          session_id: "s1",
          tool: "claude_code",
          repo: "github.com/acme/api",
          person_key: "p1",
          person: "Ana",
          models: ["claude-sonnet-5-5"],
          started_at: "2026-11-02T10:00:00Z",
          last_seen_at: "2026-11-02T11:30:00Z",
          duration_seconds: 5400,
          events: 12,
          tokens: 4_200_000,
          cost_before_reconciliation_usd: "31.400000",
        },
      ],
    });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <SessionsPage filters={filters} onSelect={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Claude Code");
    expect(html).toContain("Ana");
    expect(html).toContain("1 h 30 min");
    expect(html).toContain("4.2M");
    expect(html).toContain("$31.40");
    expect(html).toContain("Session cost (before reconciliation with vendor billing)");
    expect(html).toContain("They are never added up");
    expect(html.toLowerCase()).not.toContain("total:");
  });

  it("shows the cost basis of each breakdown row", () => {
    const html = renderToString(
      <QueryClientProvider client={seeded()}>
        <BreakdownPage dimension="repo" name="Repo" filterKey="repo" filters={filters} onSelect={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain(">Basis<");
    expect(html).toContain(">Estimated<"); // 9 of 12 estimated
    expect(html).toContain(">Billed<");
  });
});

describe("My data", () => {
  const event = {
    event_id: "9f2c1e",
    source: "claude_code_local",
    tool: "claude_code",
    origin: "local",
    granularity: "turn",
    occurred_at: "2026-12-05T10:00:00Z",
    session_id: "sess-1",
    repo: "github.com/acme/api",
    model: "claude-sonnet-5-5",
    provider: "anthropic",
    actor: "device d1",
    input_tokens: 1200,
    output_tokens: 300,
    cache_read_tokens: 50_000,
    cache_write_tokens: 0,
    cache_write_1h_tokens: 0,
    reasoning_tokens: 0,
    requests: 1,
    cost_reported_usd: null,
    cost_estimated_usd: "0.012300",
    pricing_version: "2026-12-02",
    billing_mode: "api",
    plan: null,
    collector_version: "0.9.0",
    source_version: "2.4.1",
    ingested_at: "2026-12-05T10:01:00Z",
  };

  function render(data: unknown): string {
    const c = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    c.setQueryData(["me", "data"], data);
    return renderToString(
      <QueryClientProvider client={c}>
        <MyData />
      </QueryClientProvider>,
    );
  }

  it("shows every stored field of the latest event, and what is never collected", () => {
    const html = render({
      linked: true,
      person: { display_name: "Dev", primary_email: "dev@example.com", team: "Platform" },
      identities: [{ kind: "device", value: "d1", device_os: "windows", first_seen_at: "2026-11-01T00:00:00Z", last_used_on: "2026-12-05" }],
      events: { count: 2, first_at: "2026-11-01T09:00:00Z", last_at: "2026-12-05T10:00:00Z" },
      recent_events: [event],
    });
    for (const field of ["event_id", "session_id", "cache_write_1h_tokens", "cost_reported_usd", "collector_version", "ingested_at"]) {
      expect(html).toContain(`>${field}<`);
    }
    expect(html).toContain("claude-sonnet-5-5");
    expect(html).toContain("0.012300");
    expect(html).toContain("Device (windows)");
    expect(html).toContain("Prompts, model responses, system prompts or instructions");
    expect(html).toContain("File paths or local directory names");
    expect(html).toContain("Download as JSON");
    expect(html).toContain("Platform");
  });

  it("explains when nothing is linked", () => {
    const html = render({ linked: false });
    expect(html).toContain("Nothing is linked to your account");
    expect(html).not.toContain("Download as JSON");
  });

  it("gives developers their own navigation", () => {
    const c = seeded();
    c.setQueryData(["me"], { user: { id: "u2", email: "dev@example.com", role: "self", person_id: "p2" }, org: { name: "Acme", reporting_tz: "UTC" } });
    const html = renderToString(<App client={c} />);
    expect(html).toContain(">My data<");
    expect(html).toContain(">Sessions<");
    expect(html).not.toContain(">People<");
    expect(html).not.toContain(">Teams<");
    expect(html).not.toContain(">Budgets<");
    expect(html).toContain("See exactly what is stored about you");
    expect(html).not.toContain('aria-label="Team"');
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
    expect(html).toContain('role="tablist"');
    expect(html).toContain('aria-selected="true"');
    expect(html).toContain('aria-label="Actions for Ana"');
    expect(html).toContain("Active");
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

  it("shows the audit log with readable actions", () => {
    const client = admin();
    client.setQueryData(["admin", "audit"], {
      pageParams: [0],
      pages: [
        {
          next_before: 7,
          entries: [
            { id: 9, at: "2026-12-07T10:00:00Z", user: "admin@example.com", user_deleted: false, action: "budget.create", details: { budget_id: "b1" } },
            { id: 8, at: "2026-12-07T09:00:00Z", user: null, user_deleted: false, action: "auth.login_failed", details: { email: "x@example.com" } },
            { id: 7, at: "2026-12-07T08:00:00Z", user: null, user_deleted: true, action: "some.future_action", details: {} },
          ],
        },
      ],
    });
    const html = renderToString(
      <QueryClientProvider client={client}>
        <Manage tab="audit" onTab={() => {}} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Added a budget");
    expect(html).toContain("Failed sign-in");
    expect(html).toContain("email: x@example.com");
    expect(html).toContain("budget id: b1");
    expect(html).toContain(">Server<");
    expect(html).toContain(">Deleted account<");
    expect(html).toContain("some.future_action");
    expect(html).toContain("Load older");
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

describe("Budgets and alerts", () => {
  function client(): QueryClient {
    const c = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    c.setQueryData(["budgets"], [
      {
        id: "b1",
        scope: "team",
        scope_id: "t1",
        scope_label: "Platform",
        period: "month",
        amount_usd: "500.00",
        thresholds: [50, 80, 100],
        channels: ["c1"],
        status: { period_key: "2026-12", from: "2026-12-01", to: "2026-12-31", spent_usd: "412.500000", percent: 82.5 },
      },
      { id: "b2", scope: "org", scope_id: null, scope_label: null, period: "day", amount_usd: "20.00", thresholds: [100], channels: [], status: null },
    ]);
    c.setQueryData(["admin", "channels"], {
      secret_key_set: true,
      email_enabled: false,
      channels: [{ id: "c1", kind: "slack", name: "Leads", hint: "hooks.slack.com…abcd", created_at: "2026-12-01T00:00:00Z" }],
    });
    c.setQueryData(["admin", "people"], []);
    c.setQueryData(["admin", "teams"], []);
    c.setQueryData(["alerts", "history"], [
      {
        id: "a1",
        kind: "budget_threshold",
        ref_id: "b1",
        period_key: "2026-12",
        threshold: 80,
        title: "Platform reached 80% of its monthly budget",
        text: "$412.50 of $500.00 spent in 2026-12 (82.5%).",
        data: {},
        status: "failed",
        attempts: 2,
        last_error: "Leads: the receiver answered 503",
        created_at: "2026-12-05T12:00:00Z",
        sent_at: null,
      },
    ]);
    c.setQueryData(["alerts", "runaway"], { max_session_usd: "50.00", max_tokens_per_hour: null, channels: [], updated_at: null });
    return c;
  }

  it("shows each budget's spend against its thresholds", () => {
    const html = renderToString(
      <QueryClientProvider client={client()}>
        <Budgets orgName="Acme" tz="UTC" isAdmin={true} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Platform");
    expect(html).toContain("Monthly");
    expect(html).toContain("$412.50");
    expect(html).toContain(" of $500.00");
    expect(html).toContain("82.5%");
    expect(html).toContain("Past 80%");
    expect(html).toContain("Dec 1 – Dec 31, 2026");
    expect(html).toContain("Alerts to Leads");
    expect(html).toContain("Acme");
    expect(html).toContain("Spend is not available right now.");
    expect(html).toContain("No channels: alerts are kept in the history only");
    expect(html).toContain("New budget");
    expect(html).toContain("Past a threshold");
  });

  it("is read-only for viewers", () => {
    const html = renderToString(
      <QueryClientProvider client={client()}>
        <Budgets orgName="Acme" tz="UTC" isAdmin={false} />
      </QueryClientProvider>,
    );
    expect(html).not.toContain("New budget");
    expect(html).not.toContain("Delete");
    expect(html).not.toContain("Leads");
  });

  it("explains budgets when there are none", () => {
    const c = client();
    c.setQueryData(["budgets"], []);
    const html = renderToString(
      <QueryClientProvider client={c}>
        <Budgets orgName="Acme" tz="UTC" isAdmin={true} />
      </QueryClientProvider>,
    );
    expect(html).toContain("No budgets yet");
    expect(html).toContain("Add your first budget");
  });

  it("shows the alert history, the runaway rule and the channels", () => {
    const html = renderToString(
      <QueryClientProvider client={client()}>
        <Alerts isAdmin={true} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Platform reached 80% of its monthly budget");
    expect(html).toContain("Failed");
    expect(html).toContain("Leads: the receiver answered 503 (tried 2 times)");
    expect(html).toContain('value="50.00"');
    expect(html).toContain(">On<");
    expect(html).toContain("Slack · hooks.slack.com…abcd");
    expect(html).toContain(">Test<");
    expect(html).not.toContain("TOKENKITTY_SECRET_KEY");
  });

  it("shows viewers the rule without channels", () => {
    const html = renderToString(
      <QueryClientProvider client={client()}>
        <Alerts isAdmin={false} />
      </QueryClientProvider>,
    );
    expect(html).toContain("Alerts when a session costs $50.00 or more.");
    expect(html).not.toContain("Channels");
  });

  it("is in the navigation for admins and viewers, not for developers", () => {
    const c = seeded();
    const viewer: Me = { user: { id: "u2", email: "v@example.com", role: "viewer", person_id: null }, org: { name: "Acme", reporting_tz: "UTC" } };
    c.setQueryData(["me"], viewer);
    const viewerHtml = renderToString(<App client={c} />);
    expect(viewerHtml).toContain("Budgets");
    expect(viewerHtml).toContain(">Sessions<");
    expect(viewerHtml).toContain(">Models<");
    expect(viewerHtml).toContain(">Teams<");
    const self = seeded();
    self.setQueryData(["me"], { ...viewer, user: { ...viewer.user, role: "self" } });
    expect(renderToString(<App client={self} />)).not.toContain("Budgets");
  });
});

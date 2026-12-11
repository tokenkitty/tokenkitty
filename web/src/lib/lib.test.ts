import { describe, expect, it } from "vitest";
import { actorKind, auditAction, suggestName, timeZones, typedValues } from "./admin";
import { alertStatus, budgetLabel, budgetState, pace, parseThresholds } from "./alerts";
import type { Point } from "./api";
import { activePreset, addDays, daysBetween, effectiveRange, emptyLists, parseFilters, presetRange, todayIn, toSearch, withList } from "./filters";
import { costBasis, formatAgo, formatChange, formatDuration, formatCount, formatPercent, formatRange, formatUSD, planName, rowLabel } from "./format";
import { MANAGE_PAGE, manageTabOf, pageKey } from "./router";
import { periods, pivot, seriesColor } from "./series";

// 2026-12-01 23:30 in Addis Ababa (UTC+3) is 20:30 UTC
const now = new Date("2026-12-01T20:30:00Z");

describe("filters", () => {
  it("round-trips through the query string", () => {
    const f = parseFilters("?from=2026-11-01&to=2026-11-30&tool=codex&tool=claude_code&person_id=actor:x&repo=github.com/a/b&junk=1");
    expect(f.from).toBe("2026-11-01");
    expect(f.lists.tool).toEqual(["codex", "claude_code"]);
    expect(f.lists.person_id).toEqual(["actor:x"]);
    expect(toSearch(f)).toBe("?from=2026-11-01&to=2026-11-30&tool=codex&tool=claude_code&person_id=actor%3Ax&repo=github.com%2Fa%2Fb");
    expect(parseFilters(toSearch(f))).toEqual(f);
  });

  it("ignores malformed dates and empty values", () => {
    const f = parseFilters("?from=yesterday&to=2026-11-30&model=");
    expect(f.from).toBeUndefined();
    expect(f.to).toBe("2026-11-30");
    expect(f.lists.model).toEqual([]);
  });

  it("puts extra parameters first and leaves out empty filters", () => {
    expect(toSearch({ lists: emptyLists() })).toBe("");
    expect(toSearch(withList({ lists: emptyLists() }, "billing_mode", ["api"]), { dimension: "repo" })).toBe("?dimension=repo&billing_mode=api");
  });

  it("counts days in the reporting time zone", () => {
    expect(todayIn("Africa/Addis_Ababa", now)).toBe("2026-12-01");
    expect(todayIn("America/Los_Angeles", now)).toBe("2026-12-01");
    expect(todayIn("Pacific/Kiritimati", now)).toBe("2026-12-02");
    expect(todayIn("Not/AZone", now)).toBe("2026-12-01");
  });

  it("computes presets", () => {
    expect(presetRange("7d", "UTC", now)).toEqual({ from: "2026-11-25", to: "2026-12-01" });
    expect(presetRange("30d", "UTC", now)).toEqual({ from: "2026-11-02", to: "2026-12-01" });
    expect(presetRange("90d", "UTC", now)).toEqual({ from: "2026-09-03", to: "2026-12-01" });
    expect(presetRange("mtd", "UTC", now)).toEqual({ from: "2026-12-01", to: "2026-12-01" });
    expect(activePreset({ lists: emptyLists() }, "UTC", now)).toBe("30d");
    expect(activePreset({ from: "2026-11-25", to: "2026-12-01", lists: emptyLists() }, "UTC", now)).toBe("7d");
    expect(activePreset({ from: "2026-11-01", to: "2026-11-15", lists: emptyLists() }, "UTC", now)).toBe("custom");
    expect(effectiveRange({ lists: emptyLists() }, "UTC", now)).toEqual({ from: "2026-11-02", to: "2026-12-01" });
  });

  it("does date arithmetic across months and years", () => {
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
    expect(addDays("2026-03-01", -1)).toBe("2026-02-28");
    expect(daysBetween("2026-11-01", "2026-11-30")).toBe(30);
  });
});

describe("format", () => {
  it("formats money from decimal strings", () => {
    expect(formatUSD("1234.500000")).toBe("$1,234.50");
    expect(formatUSD("0.000000")).toBe("$0.00");
    expect(formatUSD("0.004200")).toBe("$0.0042");
    expect(formatUSD("x")).toBe("–");
  });

  it("formats counts, shares and changes", () => {
    expect(formatCount(9_999)).toBe("9,999");
    expect(formatCount(1_250_000)).toBe("1.3M");
    expect(formatPercent(0.6923)).toBe("69%");
    expect(formatPercent(0.0512)).toBe("5.1%");
    expect(formatPercent(0.0004)).toBe("<0.1%");
    expect(formatChange(120, 100)).toBe("+20%");
    expect(formatChange(95, 100)).toBe("−5%");
    expect(formatChange(100, 100)).toBe("±0%");
    expect(formatChange(5, 0)).toBeNull();
  });

  it("formats ranges", () => {
    expect(formatRange("2026-11-01", "2026-11-30")).toBe("Nov 1 – Nov 30, 2026");
    expect(formatRange("2025-12-15", "2026-01-14")).toBe("Dec 15, 2025 – Jan 14, 2026");
  });

  it("names rows that have no key", () => {
    expect(rowLabel("repo", "", "")).toBe("No repo");
    expect(rowLabel("team", "", "")).toBe("No team");
    expect(rowLabel("repo", "local/bf066771cd88", "local/bf066771cd88")).toBe("Local repo bf066771cd88");
    expect(rowLabel("tool", "claude_code", "claude_code")).toBe("Claude Code");
    expect(rowLabel("person", "p1", "Ana")).toBe("Ana");
    expect(rowLabel("model", "plan:claude_pro", "plan:claude_pro")).toBe("Claude Pro plan fee");
  });

  it("names plans", () => {
    expect(planName("claude_max_5x")).toBe("Claude Max 5x");
    expect(planName("chatgpt_plus")).toBe("ChatGPT Plus");
    expect(planName("claude_team_premium")).toBe("Claude Team Premium");
  });
});

describe("series", () => {
  const point = (period: string, key: string, real: string, equiv = "0.000000"): Point => ({
    period,
    key,
    label: key,
    cost_real_usd: real,
    cost_api_equivalent_usd: equiv,
    tokens: { input: 0, output: 0, cache_read: 0, cache_write: 0, reasoning: 0 },
  });

  it("fills missing days and keeps series in their fixed order", () => {
    const { rows, series } = pivot(
      [point("2026-11-02", "codex", "1.000000"), point("2026-11-04", "claude_code", "2.500000"), point("2026-11-04", "some_new_tool", "0.500000")],
      "real",
      "2026-11-01",
      "2026-11-04",
      "day",
    );
    expect(series).toEqual(["claude_code", "codex", "other"]);
    expect(rows).toEqual([
      { period: "2026-11-01", claude_code: 0, codex: 0, other: 0 },
      { period: "2026-11-02", claude_code: 0, codex: 1, other: 0 },
      { period: "2026-11-03", claude_code: 0, codex: 0, other: 0 },
      { period: "2026-11-04", claude_code: 2.5, codex: 0, other: 0.5 },
    ]);
  });

  it("leaves out series with nothing to show for the measure", () => {
    const { series } = pivot([point("2026-11-02", "codex", "1.000000", "0.000000")], "api_equivalent", "2026-11-02", "2026-11-02", "day");
    expect(series).toEqual([]);
  });

  it("starts weeks on Monday", () => {
    expect(periods("2026-11-04", "2026-11-20", "week")).toEqual(["2026-11-02", "2026-11-09", "2026-11-16"]);
  });

  it("gives each tool the same color whatever else is shown", () => {
    expect(seriesColor("codex")).toBe("var(--series-2)");
    expect(seriesColor("brand_new")).toBe("var(--series-other)");
  });
});

describe("admin", () => {
  it("names actor kinds", () => {
    expect(actorKind({ kind: "api_key", device_os: null })).toBe("API key");
    expect(actorKind({ kind: "device", device_os: "windows" })).toBe("Device (windows)");
  });

  it("suggests a name for a new person", () => {
    expect(suggestName({ kind: "email", value: "ana.b@example.com" })).toBe("ana.b");
    expect(suggestName({ kind: "github_login", value: "github:octocat" })).toBe("octocat");
    expect(suggestName({ kind: "api_key", value: "key-7" })).toBe("");
  });

  it("sends only the credential fields that were typed", () => {
    expect(typedValues({ api_key: " sk-1 ", org: "", codex_keys: "  " })).toEqual({ api_key: "sk-1" });
  });

  it("names audit actions, and shows an unknown one as it is", () => {
    expect(auditAction("person.erase")).toBe("Erased a person's data");
    expect(auditAction("person.delete")).toBe("Deleted a person");
    expect(auditAction("something.new")).toBe("something.new");
  });

  it("lists time zones with UTC and the current one", () => {
    const zones = timeZones("Etc/Some_Old_Name");
    expect(zones).toContain("UTC");
    expect(zones[0]).toBe("Etc/Some_Old_Name");
    expect(timeZones("UTC").filter((z) => z === "UTC")).toHaveLength(1);
  });
});

describe("routing", () => {
  const tabs = ["people", "teams", "audit"] as const;

  it("points a path at a Manage tab only for an admin and a real tab", () => {
    expect(manageTabOf("/manage/people", true, tabs)).toBe("people");
    expect(manageTabOf("/manage/audit", true, tabs)).toBe("audit");
    expect(manageTabOf("/manage/people", false, tabs)).toBeNull(); // a viewer
    expect(manageTabOf("/manage/nope", true, tabs)).toBeNull();
    expect(manageTabOf("/manage", true, tabs)).toBeNull(); // no tab: not a page
    expect(manageTabOf("/manage/", true, tabs)).toBeNull();
    expect(manageTabOf("/people", true, tabs)).toBeNull();
  });

  it("never takes a URL for the Manage page", () => {
    // "/manage" used to be both the marker and a real path, so typing it showed an empty Manage page
    expect(pageKey("/manage", false, false)).not.toBe(MANAGE_PAGE);
    expect(pageKey("/manage", false, false)).toBe("/manage");
    expect(pageKey("/manage/people", true, false)).toBe(MANAGE_PAGE);
    expect(pageKey("/people", false, true)).toBe(""); // a developer may not see it
    expect(pageKey("/people", false, false)).toBe("/people");
  });
});

describe("alerts", () => {
  it("parses thresholds", () => {
    expect(parseThresholds("50, 80,100")).toEqual([50, 80, 100]);
    expect(parseThresholds("100% 50%")).toEqual([50, 100]);
    expect(parseThresholds("")).toBeNull();
    expect(parseThresholds("50, 50")).toBeNull();
    expect(parseThresholds("0")).toBeNull();
    expect(parseThresholds("12.5")).toBeNull();
    expect(parseThresholds("1001")).toBeNull();
    expect(parseThresholds("1 2 3 4 5 6 7 8 9 10 11")).toBeNull();
  });

  it("names budgets and statuses", () => {
    expect(budgetLabel({ scope: "org", scope_label: null, scope_id: null }, "Acme")).toBe("Acme");
    expect(budgetLabel({ scope: "repo", scope_label: "github.com/acme/api", scope_id: "github.com/acme/api" }, "Acme")).toBe("github.com/acme/api");
    expect(alertStatus("superseded")).toBe("Skipped");
  });

  it("projects spend to the end of the period", () => {
    const st = { period_key: "2026-12", from: "2026-12-01", to: "2026-12-31", spent_usd: "100.000000", percent: 50 };
    expect(pace(st, "2026-12-10")).toEqual({ daysLeft: 21, projectedUSD: 310 });
    expect(pace(st, "2026-12-31")).toEqual({ daysLeft: 0, projectedUSD: null });
    expect(pace(st, "2026-11-30")).toEqual({ daysLeft: 31, projectedUSD: null });
  });

  it("names a budget's state", () => {
    const b = {
      id: "b",
      scope: "org" as const,
      scope_id: null,
      scope_label: null,
      period: "month" as const,
      amount_usd: "200.00",
      thresholds: [50, 80, 100],
      channels: [],
      status: { period_key: "2026-12", from: "2026-12-01", to: "2026-12-31", spent_usd: "100", percent: 50 },
    };
    expect(budgetState({ ...b, status: { ...b.status, percent: 40 } }, { daysLeft: 20, projectedUSD: 150 })).toEqual({ tone: "ok", label: "On track" });
    expect(budgetState({ ...b, status: { ...b.status, percent: 40 } }, { daysLeft: 20, projectedUSD: 250 })).toEqual({ tone: "warn", label: "Heading over" });
    expect(budgetState({ ...b, status: { ...b.status, percent: 85 } }, null)).toEqual({ tone: "warn", label: "Past 80%" });
    expect(budgetState({ ...b, status: { ...b.status, percent: 100 } }, null)).toEqual({ tone: "error", label: "Budget used" });
    expect(budgetState({ ...b, status: { ...b.status, percent: 130 } }, null)).toEqual({ tone: "error", label: "Over budget" });
    expect(budgetState({ ...b, status: null }, null).label).toBe("No data");
  });

  it("formats how long ago", () => {
    const now = new Date("2026-12-07T12:00:00Z");
    expect(formatAgo("2026-12-07T11:59:40Z", now)).toBe("just now");
    expect(formatAgo("2026-12-07T11:55:00Z", now)).toBe("5 minutes ago");
    expect(formatAgo("2026-12-07T09:00:00Z", now)).toBe("3 hours ago");
    expect(formatAgo("2026-12-06T12:00:00Z", now)).toBe("yesterday");
    expect(formatAgo("2026-11-01T12:00:00Z", now)).toBe("Nov 1, 2026");
  });

  it("names unassigned people by their kind", () => {
    expect(rowLabel("person", "a1", "Unassigned api_key anthropic:key-ci-7")).toBe("Unassigned API key: anthropic:key-ci-7");
    expect(rowLabel("person", "a2", "Ana Silva")).toBe("Ana Silva");
  });

  it("formats durations", () => {
    expect(formatDuration(42)).toBe("42 s");
    expect(formatDuration(12 * 60)).toBe("12 min");
    expect(formatDuration(90 * 60)).toBe("1 h 30 min");
    expect(formatDuration(3 * 3600)).toBe("3 h");
    expect(formatDuration(51 * 3600)).toBe("2 d 3 h");
  });

  it("names where a row's cost comes from", () => {
    const row = (real: string, equiv: string, est: string, plan: string) => ({
      cost_real_usd: real,
      cost_api_equivalent_usd: equiv,
      cost_estimated_usd: est,
      cost_plan_fees_usd: plan,
    });
    expect(costBasis(row("10", "0", "2", "0"))?.label).toBe("Billed");
    expect(costBasis(row("10", "0", "6", "0"))?.label).toBe("Estimated");
    expect(costBasis(row("20", "5", "0", "20"))?.label).toBe("Plan fees");
    expect(costBasis(row("0", "50", "0", "0"))?.label).toBe("Plan usage");
    expect(costBasis(row("0", "0", "0", "0"))).toBeNull();
  });
});

import { QueryClientProvider, useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { type MouseEvent, useState } from "react";
import { AskProvider } from "./components/dialog";
import FilterBar from "./components/FilterBar";
import { MoonIcon, SunIcon } from "./components/icons";
import { Menu } from "./components/menu";
import { ToastProvider } from "./components/toast";
import { ErrorText, Loading, PageHeader } from "./components/ui";
import { api, ApiError, type Me } from "./lib/api";
import { type Filters, parseFilters, toSearch } from "./lib/filters";
import { createQueryClient } from "./lib/queries";
import { navigate, useLocation } from "./lib/router";
import { useTheme } from "./lib/theme";
import Alerts from "./pages/Alerts";
import BreakdownPage from "./pages/BreakdownPage";
import Budgets from "./pages/Budgets";
import Login from "./pages/Login";
import Manage, { type ManageTab } from "./pages/Manage";
import MyData from "./pages/MyData";
import Overview from "./pages/Overview";
import SessionsPage from "./pages/SessionsPage";

export default function App({ client }: { client?: QueryClient }) {
  const [queryClient] = useState(() => client ?? createQueryClient());
  return (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <AskProvider>
          <Shell />
        </AskProvider>
      </ToastProvider>
    </QueryClientProvider>
  );
}

function Shell() {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api<Me>("/api/v1/me"), retry: false });
  if (me.isPending) {
    return (
      <main className="mx-auto max-w-md p-8">
        <Loading />
      </main>
    );
  }
  if (me.isError) {
    if (me.error instanceof ApiError && me.error.status === 401) return <Login />;
    return (
      <main className="mx-auto max-w-xl p-8">
        <ErrorText error={me.error} />
      </main>
    );
  }
  return <Dashboard me={me.data} />;
}

interface NavItem {
  path: string;
  label: string;
  /** Report pages keep the filters in the URL when you move between them. */
  report?: boolean;
}

/** Title and description of each report page. */
const reportPages: Record<string, { title: string; description: string }> = {
  "/": { title: "Overview", description: "What AI coding agents cost, by tool and over time." },
  "/people": { title: "People", description: "Spend per person. Choose a person to see their overview." },
  "/teams": { title: "Teams", description: "Spend per team, by each person's current team. Choose a team to see its overview." },
  "/repos": { title: "Repos", description: "Spend and cost per merged PR, per repository. Choose a repo to see its overview." },
  "/models": { title: "Models", description: "Spend per model, including subscription and seat fees. Choose a model to see its overview." },
  "/sessions": { title: "Sessions", description: "The sessions that cost the most, with what they ran on. Choose a person to see their overview." },
};

const manageTabs: ManageTab[] = ["people", "teams", "unassigned", "integrations", "organization", "audit"];

export function Dashboard({ me }: { me: Me }) {
  const { path, search } = useLocation();
  const filters = parseFilters(search);
  const tz = me.org?.reporting_tz ?? "UTC";
  const client = useQueryClient();
  const [menuOpen, setMenuOpen] = useState(false);
  const { theme, dark, setTheme } = useTheme();
  const logout = useMutation({
    mutationFn: () => api<void>("/api/v1/auth/logout", { method: "POST" }),
    onSettled: () => {
      client.clear();
      void client.invalidateQueries({ queryKey: ["me"] });
    },
  });

  const go = (to: string, f: Filters = filters) => navigate(to + toSearch(f));
  const setFilters = (f: Filters) => navigate(path + toSearch(f), { replace: true });

  const isAdmin = me.user.role === "admin";
  const isSelf = me.user.role === "self";
  const manageTab = path.startsWith("/manage/") ? (path.slice("/manage/".length) as ManageTab) : null;
  const managing = isAdmin && manageTab !== null && manageTabs.includes(manageTab);
  // a developer sees only their own usage: people and team pages would show one row
  const nav: NavItem[] = isSelf
    ? [
        { path: "/", label: "Overview", report: true },
        { path: "/repos", label: "Repos", report: true },
        { path: "/models", label: "Models", report: true },
        { path: "/sessions", label: "Sessions", report: true },
        { path: "/me", label: "My data" },
      ]
    : [
        { path: "/", label: "Overview", report: true },
        { path: "/people", label: "People", report: true },
        { path: "/teams", label: "Teams", report: true },
        { path: "/repos", label: "Repos", report: true },
        { path: "/models", label: "Models", report: true },
        { path: "/sessions", label: "Sessions", report: true },
        { path: "/budgets", label: "Budgets" },
        { path: "/alerts", label: "Alerts" },
        ...(isAdmin ? [{ path: "/manage/people", label: "Manage" }] : []),
      ];
  const isCurrent = (p: NavItem) => (p.path.startsWith("/manage") ? managing : path === p.path);
  const hrefOf = (p: NavItem) => (p.report ? p.path + search : p.path);
  const follow = (p: NavItem) => (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    setMenuOpen(false);
    navigate(hrefOf(p));
  };

  const hidden = isSelf && ["/budgets", "/alerts", "/people", "/teams"].includes(path);
  const report = hidden ? undefined : reportPages[path];
  let page;
  switch (managing ? "/manage" : hidden ? "" : path) {
    case "/me":
      page = <MyData />;
      break;
    case "/budgets":
      page = <Budgets orgName={me.org?.name ?? "The organization"} tz={tz} isAdmin={isAdmin} />;
      break;
    case "/alerts":
      page = <Alerts isAdmin={isAdmin} />;
      break;
    case "/manage":
      page = <Manage tab={manageTab as ManageTab} onTab={(t) => navigate(`/manage/${t}`)} />;
      break;
    case "/":
      page = <Overview filters={filters} tz={tz} onChange={setFilters} />;
      break;
    case "/people":
      page = <BreakdownPage dimension="person" name="Person" filterKey="person_id" filters={filters} onSelect={(f) => go("/", f)} />;
      break;
    case "/teams":
      page = <BreakdownPage dimension="team" name="Team" filterKey="team_id" filters={filters} onSelect={(f) => go("/", f)} />;
      break;
    case "/models":
      page = <BreakdownPage dimension="model" name="Model" filterKey="model" filters={filters} onSelect={(f) => go("/", f)} />;
      break;
    case "/sessions":
      page = <SessionsPage filters={filters} onSelect={(f) => go("/", f)} />;
      break;
    case "/repos":
      page = <BreakdownPage dimension="repo" name="Repo" filterKey="repo" filters={filters} onSelect={(f) => go("/", f)} isAdmin={isAdmin} />;
      break;
    default:
      page = (
        <div className="py-16 text-center">
          <p className="text-base font-semibold">No such page</p>
          <p className="mt-1 text-sm text-(--muted)">The link may be old, or the page needs another role.</p>
          <button type="button" className="mt-4 text-sm font-medium text-(--accent) hover:underline" onClick={() => go("/")}>
            Go to the overview
          </button>
        </div>
      );
  }

  const initial = (me.user.email[0] ?? "?").toUpperCase();
  return (
    <div className="min-h-screen">
      <header className="sticky top-0 z-20 border-b border-(--border) bg-(--surface)/85 backdrop-blur-md">
        <div className="mx-auto flex h-14 max-w-7xl items-center gap-4 px-4 sm:px-6">
          <button
            type="button"
            className="-ml-1.5 rounded-md p-1.5 text-(--ink-2) hover:bg-(--surface-2) lg:hidden"
            aria-label={menuOpen ? "Close menu" : "Open menu"}
            aria-expanded={menuOpen}
            aria-controls="mobile-nav"
            onClick={() => setMenuOpen((o) => !o)}
          >
            <svg
              viewBox="0 0 20 20"
              className="h-5 w-5"
              fill="none"
              stroke="currentColor"
              strokeWidth={1.75}
              strokeLinecap="round"
              aria-hidden="true"
            >
              {menuOpen ? <path d="m5 5 10 10M15 5 5 15" /> : <path d="M3.5 6h13M3.5 10h13M3.5 14h13" />}
            </svg>
          </button>
          <a href="/" onClick={follow(nav[0])} className="flex min-w-0 items-center gap-2.5 rounded-md">
            <img src="/favicon.svg" alt="" width={26} height={26} />
            <span className="truncate font-semibold">{me.org?.name ?? "Tokenkitty"}</span>
          </a>
          <nav aria-label="Pages" className="hidden items-center gap-0.5 lg:flex">
            {nav.map((p) => (
              <a
                key={p.path}
                href={hrefOf(p)}
                aria-current={isCurrent(p) ? "page" : undefined}
                onClick={follow(p)}
                className={`rounded-lg px-3 py-1.5 text-sm transition-colors ${isCurrent(p) ? "bg-(--surface-2) font-medium text-(--ink)" : "text-(--ink-2) hover:bg-(--surface-2) hover:text-(--ink)"}`}
              >
                {p.label}
              </a>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-1">
            <button
              type="button"
              onClick={() => setTheme(dark ? "light" : "dark")}
              aria-label={dark ? "Switch to light mode" : "Switch to night mode"}
              title={dark ? "Light mode" : "Night mode"}
              className="rounded-lg p-2 text-(--ink-2) hover:bg-(--surface-2) hover:text-(--ink)"
            >
              {dark ? <SunIcon /> : <MoonIcon />}
            </button>
            <Menu
              label={`Account: ${me.user.email}`}
              trigger={
                <span className="flex h-8 w-8 items-center justify-center rounded-full bg-(--accent-bg) text-sm font-semibold text-(--accent) hover:brightness-95">
                  {initial}
                </span>
              }
              header={
                <div className="max-w-56">
                  <p className="truncate text-sm font-medium" title={me.user.email}>
                    {me.user.email}
                  </p>
                  <p className="text-xs text-(--muted)">{{ admin: "Admin", viewer: "Viewer", self: "Developer" }[me.user.role]}</p>
                </div>
              }
              items={[
                { label: "Light", group: "Appearance", checked: theme === "light", onSelect: () => setTheme("light") },
                { label: "Night", checked: theme === "dark", onSelect: () => setTheme("dark") },
                { label: "Match system", checked: theme === "system", onSelect: () => setTheme("system") },
                { label: "My data", group: "Account", onSelect: () => navigate("/me") },
                { label: logout.isPending ? "Signing out…" : "Sign out", onSelect: () => logout.mutate(), disabled: logout.isPending },
              ]}
            />
          </div>
        </div>
        {menuOpen && (
          <nav id="mobile-nav" aria-label="Pages" className="tk-fade border-t border-(--border) px-2 py-2 lg:hidden">
            {nav.map((p) => (
              <a
                key={p.path}
                href={hrefOf(p)}
                aria-current={isCurrent(p) ? "page" : undefined}
                onClick={follow(p)}
                className={`block rounded-lg px-3 py-2.5 text-sm ${isCurrent(p) ? "bg-(--surface-2) font-medium text-(--ink)" : "text-(--ink-2)"}`}
              >
                {p.label}
              </a>
            ))}
          </nav>
        )}
      </header>
      <main className="mx-auto max-w-7xl space-y-5 px-4 py-6 sm:px-6">
        {isSelf && report && (
          <p className="rounded-lg bg-(--accent-bg) px-3 py-2.5 text-sm text-(--ink-2)">
            {me.user.person_id ? (
              <>
                {"You are seeing your own usage. "}
                <a
                  href="/me"
                  className="font-medium text-(--accent) hover:underline"
                  onClick={(e) => {
                    e.preventDefault();
                    navigate("/me");
                  }}
                >
                  See exactly what is stored about you
                </a>
              </>
            ) : (
              "No usage is linked to your account yet. Enroll a device with this email address."
            )}
          </p>
        )}
        {report && !managing && (
          <>
            <PageHeader title={report.title} description={report.description} />
            <FilterBar filters={filters} tz={tz} onChange={setFilters} noBilling={path === "/sessions"} noTeam={isSelf} />
          </>
        )}
        {page}
      </main>
    </div>
  );
}

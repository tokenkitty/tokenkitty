import { QueryClientProvider, useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useState } from "react";
import FilterBar from "./components/FilterBar";
import { buttonClass, ErrorText, Loading } from "./components/ui";
import { api, ApiError, type Me } from "./lib/api";
import { type Filters, parseFilters, toSearch } from "./lib/filters";
import { createQueryClient } from "./lib/queries";
import { navigate, useLocation } from "./lib/router";
import Alerts from "./pages/Alerts";
import BreakdownPage from "./pages/BreakdownPage";
import Budgets from "./pages/Budgets";
import Login from "./pages/Login";
import Manage, { type ManageTab } from "./pages/Manage";
import Overview from "./pages/Overview";

export default function App({ client }: { client?: QueryClient }) {
  const [queryClient] = useState(() => client ?? createQueryClient());
  return (
    <QueryClientProvider client={queryClient}>
      <Shell />
    </QueryClientProvider>
  );
}

function Shell() {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api<Me>("/api/v1/me"), retry: false });
  if (me.isPending) return <Loading />;
  if (me.isError) {
    if (me.error instanceof ApiError && me.error.status === 401) return <Login />;
    return (
      <main className="p-6">
        <ErrorText error={me.error} />
      </main>
    );
  }
  return <Dashboard me={me.data} />;
}

const pages = [
  { path: "/", label: "Overview" },
  { path: "/people", label: "People" },
  { path: "/repos", label: "Repos" },
];

export function Dashboard({ me }: { me: Me }) {
  const { path, search } = useLocation();
  const filters = parseFilters(search);
  const tz = me.org?.reporting_tz ?? "UTC";
  const client = useQueryClient();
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
  const manageTab = path.startsWith("/manage/") ? (path.slice("/manage/".length) as ManageTab) : null;
  const managing = isAdmin && manageTab !== null && ["people", "teams", "unassigned", "integrations", "organization"].includes(manageTab);
  const canSeeAlerts = me.user.role !== "self";
  const alertPages = canSeeAlerts ? [{ path: "/budgets", label: "Budgets" }, { path: "/alerts", label: "Alerts" }] : [];
  const nav = [...pages, ...alertPages, ...(isAdmin ? [{ path: "/manage/people", label: "Manage" }] : [])];
  const unfiltered = managing || (canSeeAlerts && (path === "/budgets" || path === "/alerts"));

  const hidden = !canSeeAlerts && (path === "/budgets" || path === "/alerts");
  let page;
  switch (managing ? "/manage" : hidden ? "" : path) {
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
      page = (
        <BreakdownPage
          dimension="person"
          title="People"
          name="Person"
          filterKey="person_id"
          filters={filters}
          onSelect={(f) => go("/", f)}
        />
      );
      break;
    case "/repos":
      page = <BreakdownPage dimension="repo" title="Repos" name="Repo" filterKey="repo" filters={filters} onSelect={(f) => go("/", f)} />;
      break;
    default:
      page = (
        <p className="py-8 text-center text-sm text-(--muted)">
          No such page.{" "}
          <button type="button" className="text-(--accent) hover:underline" onClick={() => go("/")}>
            Go to the overview
          </button>
        </p>
      );
  }

  return (
    <div className="min-h-screen">
      <header className="border-b border-(--border) bg-(--surface)">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <div className="flex items-center gap-2">
            <img src="/favicon.svg" alt="" width={28} height={28} />
            <span className="font-semibold">{me.org?.name ?? "Tokenkitty"}</span>
          </div>
          <nav aria-label="Pages" className="-mx-1 flex w-full gap-1 overflow-x-auto px-1 [scrollbar-width:none] sm:w-auto">
            {nav.map((p) => {
              const current = p.path.startsWith("/manage") ? managing : path === p.path;
              return (
                <a
                  key={p.path}
                  href={p.path.startsWith("/manage") || alertPages.some((a) => a.path === p.path) ? p.path : p.path + search}
                  aria-current={current ? "page" : undefined}
                  onClick={(e) => {
                    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                    e.preventDefault();
                    if (p.path.startsWith("/manage") || alertPages.some((a) => a.path === p.path)) navigate(p.path);
                    else go(p.path);
                  }}
                  className={`shrink-0 rounded-md px-3 py-1.5 text-sm whitespace-nowrap ${current ? "bg-(--surface-2) font-medium text-(--ink)" : "text-(--ink-2) hover:text-(--ink)"}`}
                >
                  {p.label}
                </a>
              );
            })}
          </nav>
          <div className="ml-auto flex items-center gap-3 text-sm">
            <span className="text-(--ink-2)" title={`Role: ${me.user.role}`}>
              {me.user.email}
            </span>
            <button type="button" className={buttonClass} onClick={() => logout.mutate()} disabled={logout.isPending}>
              Sign out
            </button>
          </div>
        </div>
      </header>
      <main className="mx-auto max-w-7xl space-y-4 px-4 py-4">
        {me.user.role === "self" && (
          <p className="text-sm text-(--muted)">
            {me.user.person_id ? "You are seeing your own usage." : "No usage is linked to your account yet. Enroll a device with this email address."}
          </p>
        )}
        {!unfiltered && <FilterBar filters={filters} tz={tz} onChange={setFilters} />}
        {page}
      </main>
    </div>
  );
}

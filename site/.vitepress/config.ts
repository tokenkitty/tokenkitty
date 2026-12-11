import { defineConfig } from "vitepress";

const repo = "https://github.com/tokenkitty/tokenkitty";
const title = "Tokenkitty";
const description = "Open-source, self-hosted dashboard for what your team spends on AI coding agents.";

// The public address, once the site is hosted: SITE_URL=https://docs.example.com task site:build.
// It turns on absolute social-preview links and a sitemap; without it neither is emitted.
const siteUrl = (process.env.SITE_URL ?? "").replace(/\/+$/, "");
// A site served under a path (https://tokenkitty.github.io/tokenkitty) needs that path as its
// base; one at the root of a host name needs none. SITE_URL says which, so one setting is enough.
const base = siteUrl ? new URL(siteUrl).pathname.replace(/\/*$/, "/") : "/";

export default defineConfig({
  title,
  description,
  lang: "en-US",
  base,
  cleanUrls: true,
  lastUpdated: false,
  // the trailing slash keeps the base path when page links are added to the host name
  sitemap: siteUrl ? { hostname: `${siteUrl}/` } : undefined,
  // site/README.md is a note for people working on the site, not a page of it
  srcExclude: ["README.md"],
  vite: {
    // On Windows, a shell whose working directory has a lowercase drive letter ("d:\...")
    // made VitePress fail to match pages to their bundles. Keeping paths as given avoids it.
    resolve: { preserveSymlinks: true },
  },
  markdown: {
    config(md) {
      // Tables with three or more columns turn into stacked cards on phones. Each cell
      // gets its column's name in data-label, which the CSS shows above the value
      // (the theme renders <table> itself, so the CSS matches on the cells, not on a class).
      md.core.ruler.push("table_labels", (state) => {
        const t = state.tokens;
        for (let i = 0; i < t.length; i++) {
          if (t[i].type !== "table_open") continue;
          let end = i;
          const labels: string[] = [];
          for (; end < t.length && t[end].type !== "table_close"; end++) {
            if (t[end].type === "th_open") labels.push((t[end + 1]?.content ?? "").replace(/`/g, ""));
          }
          if (labels.length >= 3) {
            let col = 0;
            for (let k = i; k < end; k++) {
              if (t[k].type === "tr_open") col = 0;
              else if (t[k].type === "td_open") t[k].attrSet("data-label", labels[col++] ?? "");
            }
          }
          i = end;
        }
      });
    },
  },
  head: [
    ["link", { rel: "icon", type: "image/svg+xml", href: `${base}favicon.svg` }],
    ["meta", { name: "theme-color", content: "#2a78d6" }],
    ["meta", { property: "og:type", content: "website" }],
    ["meta", { property: "og:site_name", content: title }],
    ["meta", { property: "og:title", content: `${title}: what your AI coding agents cost, in one place` }],
    ["meta", { property: "og:description", content: description }],
    ["meta", { name: "twitter:card", content: siteUrl ? "summary_large_image" : "summary" }],
    ...(siteUrl
      ? ([
          ["meta", { property: "og:url", content: siteUrl }],
          ["meta", { property: "og:image", content: `${siteUrl}/og.png` }],
          ["meta", { name: "twitter:image", content: `${siteUrl}/og.png` }],
        ] as [string, Record<string, string>][])
      : []),
  ],
  themeConfig: {
    logo: "/favicon.svg",
    siteTitle: "Tokenkitty",
    nav: [
      { text: "Quickstart", link: "/quickstart/", activeMatch: "/quickstart/" },
      { text: "What we collect", link: "/what-we-collect" },
      { text: "Sources", link: "/sources/", activeMatch: "/sources/" },
      { text: "Importers", link: "/importers/", activeMatch: "/importers/" },
      { text: "Cost rules", link: "/cost" },
      { text: "Security", link: "/threat-model" },
      { text: "FAQ", link: "/faq" },
    ],
    sidebar: [
      {
        text: "Get started",
        items: [
          { text: "Quickstart", link: "/quickstart/" },
          { text: "Run the server", link: "/quickstart/server" },
          { text: "Connect machines", link: "/quickstart/collectors" },
        ],
      },
      {
        text: "Trust",
        items: [
          { text: "What we collect", link: "/what-we-collect" },
          { text: "Threat model", link: "/threat-model" },
        ],
      },
      {
        text: "Developer machines",
        items: [
          { text: "Overview", link: "/sources/" },
          { text: "Claude Code", link: "/sources/claude-code" },
          { text: "Codex", link: "/sources/codex" },
          { text: "OpenCode", link: "/sources/opencode" },
          { text: "Antigravity", link: "/sources/antigravity" },
        ],
      },
      {
        text: "Vendor importers",
        items: [
          { text: "Overview", link: "/importers/" },
          { text: "Anthropic", link: "/importers/anthropic" },
          { text: "OpenAI", link: "/importers/openai" },
          { text: "Cursor", link: "/importers/cursor" },
          { text: "GitHub Copilot", link: "/importers/copilot" },
          { text: "GitHub pull requests", link: "/importers/github" },
        ],
      },
      {
        text: "Reference",
        items: [
          { text: "How cost is counted", link: "/cost" },
          { text: "FAQ", link: "/faq" },
        ],
      },
    ],
    socialLinks: [{ icon: "github", link: repo }],
    search: { provider: "local" },
    editLink: { pattern: `${repo}/edit/main/site/:path`, text: "Suggest a change to this page" },
    footer: {
      message: 'Released under the Apache-2.0 license. Demo hosting kindly provided by <a href="https://bashrack.com" target="_blank" rel="noopener">Bashrack</a> (bashrack.com).',
      copyright: "Tokenkitty contributors",
    },
    outline: { level: [2, 3], label: "On this page" },
  },
});

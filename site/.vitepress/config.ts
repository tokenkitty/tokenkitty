import { defineConfig } from "vitepress";

const repo = "https://github.com/tokenkitty/tokenkitty";

export default defineConfig({
  title: "Tokenkitty",
  description: "Open-source, self-hosted dashboard for what your team spends on AI coding agents.",
  lang: "en-US",
  cleanUrls: true,
  lastUpdated: false,
  vite: {
    // On Windows, a shell whose working directory has a lowercase drive letter ("d:\...")
    // made VitePress fail to match pages to their bundles. Keeping paths as given avoids it.
    resolve: { preserveSymlinks: true },
  },
  head: [
    ["link", { rel: "icon", type: "image/svg+xml", href: "/favicon.svg" }],
    ["meta", { name: "theme-color", content: "#2a78d6" }],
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
      message: "Released under the Apache-2.0 license.",
      copyright: "Tokenkitty contributors",
    },
    outline: { level: [2, 3], label: "On this page" },
  },
});

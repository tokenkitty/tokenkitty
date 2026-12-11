---
layout: home
title: Tokenkitty
titleTemplate: What your AI coding agents cost, in one place

hero:
  name: Tokenkitty
  text: What your AI coding agents cost, in one place.
  tagline: An open-source, self-hosted dashboard. Claude Code, Codex, Cursor and Copilot are four bills and four dashboards; Tokenkitty shows who, which repo and which model is spending.
  image:
    src: /logo.svg
    alt: Tokenkitty logo, a one-eyed pirate cat over crossed bones with gold coins
  actions:
    - theme: brand
      text: Get started
      link: /quickstart/
    - theme: alt
      text: Live demo
      link: https://tokenkitty-demo.duckdns.org
    - theme: alt
      text: What we collect
      link: /what-we-collect

features:
  - icon: { src: /icons/shield.svg, width: 26, height: 26 }
    title: Your data stays yours
    details: You host it. Usage lands in your own Postgres, and the project sends no telemetry.
    link: /threat-model
    linkText: The threat model
  - icon: { src: /icons/eye-off.svg, width: 26, height: 26 }
    title: Never your code
    details: Token counts, models and timestamps only. Prompts, responses, file contents, paths and commands are never read, and every parser has a test that proves it.
    link: /what-we-collect
    linkText: See a real payload
  - icon: { src: /icons/layers.svg, width: 26, height: 26 }
    title: Every tool, one view
    details: A small collector reads Claude Code, Codex, OpenCode and Antigravity on each machine. The server also imports Anthropic, OpenAI, Cursor and GitHub Copilot from their admin APIs.
    link: /sources/
    linkText: Supported sources
  - icon: { src: /icons/receipt.svg, width: 26, height: 26 }
    title: Costs that don't double count
    details: Vendor billing wins over local estimates, subscriptions show as plan fees plus an API-equivalent figure, and every number says where it came from.
    link: /cost
    linkText: How cost is counted
  - icon: { src: /icons/bell.svg, width: 26, height: 26 }
    title: Budgets and alerts
    details: Monthly budgets with thresholds, a runaway-session rule, and alerts to Slack, email or a webhook.
  - icon: { src: /icons/merge.svg, width: 26, height: 26 }
    title: Cost per merged PR
    details: Connect GitHub and see what the agents cost for each pull request that actually merged.
    link: /importers/github
    linkText: GitHub pull requests
---

<HomeTrust />

## Try it in a minute

Install the collector and print a report of what your own agents cost. It runs offline and sends nothing anywhere.

::: code-group

```powershell [Windows]
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
tokenkitty local --since 7d
```

```sh [macOS]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty local --since 7d
```

```sh [Linux]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty local --since 7d
```

:::

Then [run the server and connect your team](/quickstart/). It takes about ten minutes.

::: info Alpha
The collectors and the dashboard work, but the vendor importers haven't yet been run against live admin accounts, and things may change before 1.0. The [FAQ](/faq#is-it-ready-for-production) has the details.
:::

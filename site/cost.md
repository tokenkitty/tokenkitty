# How cost is counted

Cost sounds simple until the same work shows up in three places: a laptop's logs, a vendor's bill, and a monthly subscription. This page explains what the numbers in the dashboard mean, where each one comes from, and the rules that keep anything from being counted twice.

## Two numbers: real and API-equivalent

Every report shows two kinds of cost, kept apart on purpose.

**Real cost** is money you actually spend:

- usage billed by the token, such as an API key, Cursor's per-request charges or Copilot's AI credits, and
- **plan fees**: the monthly price of a subscription or seat plan, such as Claude Pro or ChatGPT Plus.

**API-equivalent cost** is what usage covered by a subscription or seat would have cost at the vendor's API list prices. It isn't money spent. It tells you how much value a flat-rate plan is giving, and what moving to the API would cost. A developer on a $20 plan who runs through $400 of tokens shows $20 real and $400 API-equivalent.

The two are never added together. The Overview's headline is real cost, and a switch above the chart flips between the two.

## Where a figure comes from

Each row in a table carries a badge saying where most of its cost came from.

| Badge | Meaning |
| --- | --- |
| **Billed** | Mostly reported or billed by the vendor, from an [importer](./importers/). The most trustworthy figure. |
| **Estimated** | Mostly worked out by Tokenkitty from tokens and list prices, because no vendor reported a cost. |
| **Plan fees** | Mostly subscription or seat fees. |
| **Plan usage** | Covered by a subscription or seat. Valued at API list prices, not money spent. |

## How tokens become dollars

The collector sends tokens, not money. The server prices them with a table of per-model prices (`pricing/pricing.yaml` in the repository). Every price in it is copied from the vendor's official pricing page, with the page and the date it was checked, and never guessed. Cache reads, cache writes (5-minute and 1-hour) and long-context requests have their own prices.

An estimate is a list price, not a bill. Discounts, batch and fast modes, regional pricing and negotiated rates all make a real bill differ. When a vendor reports a cost, that cost is used instead.

If an event uses a model the table has no price for, its cost is missing from the totals and the Overview says so, with the number of events, instead of quietly showing a lower total.

## No double counting

The same Claude Code session can be in a developer's local logs **and** in Anthropic's usage report. Tokenkitty doesn't add them up. For each person, tool and day:

- If the vendor reported a cost, that cost is used. The local events only decide how it is **split** across repositories and models, in proportion to their tokens.
- If no vendor cost exists, the local estimate is used.

So connecting an importer never inflates your totals. It replaces estimates with billed numbers, and keeps the repository and model breakdown that only the local logs have.

For this to work, imported usage is labelled with the tool it belongs to. Anthropic's Claude Code rows count as Claude Code, and OpenAI keys you list as Codex's count as Codex. See [importers](./importers/).

## Plan fees

When the collector can tell that usage ran on a plan, Tokenkitty charges the plan's monthly price once for each person, tool, plan and month that has usage:

- The fee is spread evenly over the days of the month.
- Two devices belonging to one person pay one fee.
- A free plan adds nothing.
- The whole month is charged even if the plan began part-way through it.
- Plans are priced from official pages, in USD, billed monthly and before tax. Claude Pro and ChatGPT Plus are $20, Claude Max is $100 (5x), ChatGPT Business is $25, and so on. The full list is in `pricing.yaml`.

Plans whose price can't be known from their name are left unpriced on purpose, for example ChatGPT Pro (which has several tiers) and Enterprise plans, which are negotiated. The Overview lists them with a warning that their fees are missing from real cost.

How the plan is detected is on each [source](./sources/) page: Claude Code reads it from its settings file, and Codex records it in each session. When it can't be told (the billing mode is `unknown`), the usage counts as real cost, estimated at list prices. So a developer on a plan the collector can't detect looks more expensive than they are, until it can.

## Session cost

The Sessions page ranks the most expensive sessions. A session's cost is labelled **"Session cost (before reconciliation with vendor billing)"**, because it uses the reported cost where there is one and the estimate otherwise, without the rules above. Session costs are for ranking and for runaway alerts only. They are never added up into a total.

## Days, weeks and months

Days, ISO weeks (starting on Monday) and months are counted in your organization's **reporting time zone**, not each viewer's, so everyone sees the same totals. Set it on first start with `TOKENKITTY_REPORTING_TZ`. If you change it later, days before the change keep their old boundaries, and the Overview shows a notice when a range includes them.

## Cost per merged PR

With the [GitHub importer](./importers/github), the Repos page divides each repository's spend by the pull requests merged in it, as real and as API-equivalent cost. Only usage-based spend counts: flat seat and plan fees are not tied to a repository, so they are left out instead of being divided by the PR count. It is hidden for repositories with fewer than three merged pull requests, and with only a few it can move a lot from one range to the next.

## Exactness

Money is stored with six decimal places and added as integers, never as floating-point numbers, so totals don't drift.

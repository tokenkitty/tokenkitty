# GitHub Copilot

Imports Copilot usage from GitHub's billing API.

::: warning Not yet checked against a live organization
Written against GitHub's documentation of 2026-12-03 (REST API version 2026-03-10). See [Vendor importers](./).
:::

## What you need

Your **organization's login** (for example `acme`), and an **access token** of an organization owner or billing manager that can read Copilot seats (`read:org` or `manage_billing:copilot`) and the organization's billing usage. Enter them in **Manage, Integrations, GitHub Copilot**.

## What it reads

Since June 1, 2026, Copilot is billed by usage in AI credits, at one cent each. The importer reads two things:

- who holds a Copilot seat in the organization
- the AI credit usage report for each day, one seat holder at a time, because GitHub gives per-user figures only that way

So it makes one request per seat holder for each day that has usage.

## How it is counted

- Everything is the tool `copilot`, with a daily cost per user, product and model.
- Usage that the individual reports don't cover, such as a person who has since left, is kept under a catch-all account, so the organization's total is still right.
- A seat holder is matched to a person by the email on the seat when GitHub provides one. Otherwise they are known by their GitHub login, and wait on the **Unassigned** page in **Manage** until an admin maps them.

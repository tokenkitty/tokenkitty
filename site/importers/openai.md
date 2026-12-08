# OpenAI

Imports API cost and tokens from OpenAI's organization Costs API.

::: warning Not yet checked against a live organization
Written against OpenAI's API reference of 2026-12-03. See [Vendor importers](./).
:::

## What you need

An **Admin API key** (it starts with `sk-admin-`). Only an organization owner can create one.

Optionally, the **API key IDs that Codex uses**, as a comma-separated list (`key_…`). Enter them in **Manage, Integrations, OpenAI**.

## What it reads

- The organization's users, so that people can be matched by email.
- Daily cost grouped by user, API key and line item. The line items also carry token types and quantities, so tokens come from the same report.

## Why the Codex key IDs

OpenAI's API can't tell Codex traffic from other API traffic. If you list the keys Codex uses, their costs are counted as the tool `codex`, so they line up with the Codex usage read on developers' machines instead of being added to it. Every other cost is the tool `other`. Without the list, everything is `other`: nothing is double counted, but nothing is reconciled either.

Costs are daily, so the dashboard shows them by day, and the local Codex events split each day by repository and model. ([How cost is counted](../cost))

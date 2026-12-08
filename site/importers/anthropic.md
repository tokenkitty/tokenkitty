# Anthropic

Imports Claude usage and cost from Anthropic's Usage and Cost Analytics API (a beta API).

::: warning Not yet checked against a live organization
Written against Anthropic's documentation of 2026-12-03. See [Vendor importers](./).
:::

## What you need

An **Admin API key** for your Claude Console organization (it starts with `sk-ant-admin01-`), or, for Claude Enterprise, a key with the `read:analytics` scope. Only an organization admin can create one.

Enter it in **Manage, Integrations, Anthropic**.

## What it reads

Two reports, grouped by user, product and model in one-hour buckets:

- usage: tokens and requests
- cost: US dollars

They are joined into one event per hour, user, product and model.

## How it is counted

- Rows for the **Claude Code** product become events for the tool `claude_code`, with origin `api`. Where Anthropic reports a cost for a person and day, that cost replaces the local estimate and the local logs only split it by repository and model. ([How cost is counted](../cost))
- Every other product becomes the tool `other`, so it can't override Claude Code usage read on a laptop.
- Users are matched to people by email.
- Hourly buckets land on the right day in your reporting time zone, unlike a vendor's day in UTC.

Anthropic's older Usage and Cost API is legacy, and this importer doesn't use it.

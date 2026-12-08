# Cursor

Imports usage from the Cursor team Admin API, one row per request.

::: warning Not yet checked against a live team
Written against Cursor's documentation of 2026-12-03, which has moved to docs.grok.com. See [Vendor importers](./).
:::

## What you need

A **team Admin API key**. A team admin creates it in the team dashboard settings. Enter it in **Manage, Integrations, Cursor**.

## What it reads

Every request the team made, with the member's email, the model, the tokens, and the amount Cursor charged for it, which is the figure that matches the team's spend. It asks for the history in windows of up to seven days at a time, as Cursor's documentation advises.

Everything is counted as the tool `cursor`.

## Individual Cursor accounts

Cursor keeps usage for individual accounts on its servers, so a developer machine has nothing for the collector to read. Only teams on the Admin API are supported.

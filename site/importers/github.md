# GitHub pull requests

Syncs merged pull requests, so the dashboard can show what the agents cost for each pull request that actually merged.

::: warning Not yet checked against a live organization
Written against GitHub's documentation of 2026-12-07. See [Vendor importers](./).
:::

## What you need

- **Repositories**, as a comma-separated list: `acme/api, acme/web`. `acme/*` means every repository of `acme`.
- An **access token**: a fine-grained token with read access to **Pull requests** and **Metadata** on those repositories.

Enter them in **Manage, Integrations, GitHub**.

## What it stores

Only the repository, the pull request number, the author's login, whether the author is a bot, and when it merged. Never titles, descriptions, comments or code.

## Cost per merged PR

The dashboard's Repos page shows the cost per merged PR for each repository. The figure is the repository's spend over the period divided by the pull requests merged in it, given both as real cost and as API-equivalent cost ([how cost is counted](../cost)). It is hidden when fewer than three were merged, because an average of one or two says little.

Spend is attributed to a repository from the events' `repo` field, so it covers work the collector saw on developer machines. Usage imported from a vendor API usually has no repository.

## Linking authors to people

Each author's GitHub login becomes an account that can be mapped to a person. Tokenkitty links one automatically only when GitHub returns a **verified** email for the login that equals the person's email. GitHub shows other people's verified emails only to owners of Enterprise Cloud organizations that have verified domains. For everyone else, authors wait on the **Unassigned** page in **Manage** until an admin maps them. The public email on a profile is not used, because it isn't verified.

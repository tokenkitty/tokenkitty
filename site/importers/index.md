# Vendor importers

Some usage never touches a developer machine: a team's Cursor seats, Copilot, API keys used from servers. The Tokenkitty server imports those from the vendors' admin APIs, so the numbers match what the vendor bills.

| Importer | What it imports | Credential |
| --- | --- | --- |
| [Anthropic](./anthropic) | Claude usage and cost, hourly, per user, product and model | An Admin API key |
| [OpenAI](./openai) | API cost and tokens, daily, per user, key and model | An Admin API key |
| [Cursor](./cursor) | Every request, per team member | A team Admin API key |
| [GitHub Copilot](./copilot) | Copilot AI credit usage, daily, per user and model | A token of an organization owner or billing manager |
| [GitHub pull requests](./github) | Merged pull requests, for cost per merged PR | A fine-grained read-only token |

::: warning Built from documentation, not yet checked against live accounts
Each importer follows the vendor's current API documentation and is tested against recorded responses in those shapes. None has been run against a live admin account yet, because the project's maintainers use personal plans, which have no admin APIs. If you have an account, try **Test** and **Run now** first, and tell us what you see.
:::

## Set one up

You need `TOKENKITTY_SECRET_KEY` set on the server first ([Run the server](../quickstart/server#keys-for-vendor-apis)), and an admin account. Then in the dashboard:

1. Go to **Manage, Integrations** and open the vendor.
2. Enter the credential. Keys are encrypted before they are stored, and the page never shows them again.
3. Press **Test**. It checks the credential with the vendor, without importing anything, and tells you whether it works.
4. Press **Save**, then **Turn on**.
5. Press **Run now** to import straight away instead of waiting.

An importer runs once an hour after that. The first run imports the last 30 days. Every later run re-reads the last 48 hours as well, because vendors finalize their numbers late. Re-reading changes nothing that is already right, since every imported event has a stable ID.

**Turn off** stops the schedule, and **Remove** deletes the stored credential. Usage already imported stays.

## How imported usage fits with local usage

The same work can show up twice: Claude Code on a laptop is in the local logs, and in Anthropic's bill. Tokenkitty doesn't add them. Where a vendor reports a cost for a person, tool and day, that figure is the cost, and the local events only split it by repository and model. [How cost is counted](../cost) has the details.

For that to work, imported events are labelled with the tool they belong to. Anthropic's Claude Code rows count as `claude_code`, and OpenAI keys you mark as Codex's count as `codex`. Cursor and Copilot usage is `cursor` and `copilot`. Any Anthropic or OpenAI usage that can't be tied to a coding tool is `other`, so it never overrides what the local collector saw.

## What they store

Vendor user IDs and emails, API key IDs (never the keys), models, token counts and costs. Never prompts or responses, which the admin APIs don't provide. See [What we collect](../what-we-collect).

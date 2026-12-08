# FAQ

## Is Tokenkitty reading my prompts or my code?

No. It reads token counts, model names and timestamps from the files your agents already write, and each reader decodes only those fields. There is no field in the data it sends that could hold your text, and the server rejects anything it doesn't recognize. [What we collect](./what-we-collect) shows a real payload and every field in it, and `tokenkitty scan --dry-run` prints exactly what would be sent from your machine.

## Is this a way to monitor developers?

It does show spend per person, so it can be used that way, and your team should know it's there. Two things help: every developer can sign in with the `self` role and see exactly the data held about them, field by field, and nothing it collects says what anyone worked on beyond which repository they used which model in. Tell your team what you collect before you roll it out, and show them [What we collect](./what-we-collect).

## Does it send anything to you, the project?

No. There is no telemetry and no phone-home. The collector talks only to the server you enroll it with. The installers download from GitHub, once, when you run them.

## Which tools does it support?

On developer machines: Claude Code, Codex, OpenCode and Antigravity. From vendor admin APIs, for teams: Anthropic, OpenAI, Cursor and GitHub Copilot, plus GitHub pull requests for cost per merged PR. See [Developer machines](./sources/) and [Vendor importers](./importers/). Gemini CLI, Windsurf, Amp, Kiro and JetBrains AI aren't supported yet.

## Does it work on Windows?

Yes. Windows is a first-class target: the collector, the installer and the background service all run there, and the log readers were verified against real logs on Windows 11 first. macOS and Linux are supported too, with their locations checked by tests but not yet against real machines. See the [note on sources](./sources/).

## I'm on a subscription. Why does the dashboard show real cost?

Real cost for a plan is its monthly fee, for example $20 for Claude Pro, and the tokens you use on it are shown separately as **API-equivalent**: what they would have cost at API prices. If the collector can't tell which plan you're on, the usage counts as real cost at list prices until it can. [How cost is counted](./cost) explains each case.

## Why doesn't my total match the vendor's dashboard?

Usually one of these:

- **Estimates.** Local usage is priced from list prices, and a bill can differ because of discounts, batch or fast modes and regional pricing. Connect the vendor's [importer](./importers/) and its billed numbers replace the estimate.
- **Time zones.** Tokenkitty counts days in your organization's reporting time zone. Many vendors count days in UTC.
- **Late numbers.** Vendors finalize their usage late. Importers re-read the last 48 hours on every run for that reason.
- **Plan fees.** Tokenkitty adds the monthly fee of subscription and seat plans, which a usage report doesn't show.
- **Calls other tools skip.** For example, Codex records a few billed responses that tools adding up its running total don't count.

## Why doesn't it match ccusage exactly?

Where ccusage supports the agent, the totals were checked against it: Claude Code matched exactly, Codex within 0.03%, and OpenCode exactly except for reasoning tokens, which Tokenkitty counts and ccusage leaves out. The [source pages](./sources/) explain each difference. ccusage is a good tool, and was used only as a reference.

## What if the server is down, or the laptop is offline?

The collector keeps events in a local buffer, up to 50 MB with the oldest dropped first, and sends them when the server is reachable again. Sending the same event twice is harmless. `tokenkitty status` shows what is waiting.

## What happens when an agent changes its log format?

Those formats are undocumented and can change in any release. When one changes, that source reports an error in `tokenkitty status`, and the other sources keep working. Please [open an issue](https://github.com/tokenkitty/tokenkitty/issues) with the agent's version.

## Can I run it without Docker?

Yes. Each [release](https://github.com/tokenkitty/tokenkitty/releases) includes `tokenkitty-server` binaries with the dashboard built in. Run one with `DATABASE_URL` pointing at a PostgreSQL 16 database, and the settings from [Run the server](./quickstart/server#all-settings) as environment variables. It applies its own database migrations on start.

## How do I remove it?

Run `tokenkitty uninstall-service`, then delete the program and its folders. [Connect machines](./quickstart/collectors#uninstalling) lists them for each system. An admin can revoke the machine on the server too.

## Is it ready for production?

It is **alpha**. The collectors and the dashboard are tested, but the vendor importers haven't yet been run against live admin accounts, and things may change before 1.0. It is safe to try on your own usage, and the collector sends nothing until you enroll it.

## What is the license?

Apache-2.0, for everything in the repository.

## Where do I report a bug or a security problem?

Bugs and ideas go to [GitHub issues](https://github.com/tokenkitty/tokenkitty/issues). For a security problem, please don't open a public issue: use [private reporting](https://github.com/tokenkitty/tokenkitty/security), as the [threat model](./threat-model#reporting-a-problem) explains.

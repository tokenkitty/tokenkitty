<p align="center">
  <img src="assets/brand/tokenkitty-logo.svg" width="128" height="128" alt="Tokenkitty logo: a one-eyed pirate cat over crossed bones with gold coins">
</p>

# Tokenkitty

**Open-source, self-hosted dashboard for what your team spends on AI coding agents.**

Your team runs Claude Code, Codex, Cursor and Copilot: four bills, four dashboards. Tokenkitty shows who, which repo and which model is spending, and the cost per merged PR, in one place you host yourself.

> **Status: pre-alpha.** The server and dashboard don't exist yet. You can already try the offline report for Claude Code.

## Try it

With [Go](https://go.dev/dl/) 1.26 or newer installed:

```sh
git clone https://github.com/tokenkitty/tokenkitty.git
cd tokenkitty
go run ./cmd/tokenkitty local --since 7d
```

It reads Claude Code's local logs and prints your usage by day, model and repo, with an estimated cost at API list prices. It runs offline and sends nothing anywhere. Use `--since 30d`, `--since 24h` or `--since 2026-11-01` for other periods, and `--pricing my-prices.yaml` to use your own price table.

## How it works

- A small **collector** runs on each developer machine (Windows, macOS, Linux). It reads the usage numbers coding agents already write locally: token counts, models and timestamps. It never reads prompts, responses or code.
- The **server** also imports usage from vendor admin APIs (Anthropic, Cursor, GitHub Copilot, OpenAI).
- The **dashboard** shows spend by developer, team, repo, model and tool, with budgets and Slack, email or webhook alerts.

You run it with `docker compose up`. Nothing leaves your infrastructure.

## Planned sources

| Tool | How |
|---|---|
| Claude Code | local logs |
| Codex CLI | local logs |
| Antigravity | the running app's local API |
| Gemini CLI | local logs |
| OpenCode | local database (read-only) |
| Anthropic | Admin API |
| Cursor (Teams) | Admin API |
| GitHub Copilot | GitHub API |
| OpenAI | Usage and Costs API |

## Privacy

Tokenkitty collects usage metadata only: token counts, model, timestamps, the repo name from the git remote, and who ran it. It never collects prompt text, model output, file contents, file paths or shell commands. The collector will have a `--dry-run` mode that prints exactly what it would send.

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first. Every commit needs a DCO sign-off (`git commit -s`).

To report a security issue, follow [SECURITY.md](SECURITY.md). Please don't open a public issue.

## Acknowledgements

[ccusage](https://github.com/ryoppippi/ccusage) is used as a reference for checking token totals. Tokenkitty has its own parsers and shares no code with it.

## License

[Apache-2.0](LICENSE)

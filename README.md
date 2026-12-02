<p align="center">
  <img src="assets/brand/tokenkitty-logo.svg" width="128" height="128" alt="Tokenkitty logo: a one-eyed pirate cat over crossed bones with gold coins">
</p>

# Tokenkitty

**Open-source, self-hosted dashboard for what your team spends on AI coding agents.**

Your team runs Claude Code, Codex, Cursor and Copilot: four bills, four dashboards. Tokenkitty shows who, which repo and which model is spending, and the cost per merged PR, in one place you host yourself.

> **Status: pre-alpha.** The server, a first dashboard and collectors for Claude Code, Codex, Antigravity and OpenCode work. Vendor API importers, budgets and alerts are next. Expect breaking changes.

## Try it

With [Go](https://go.dev/dl/) 1.26 or newer installed:

```sh
git clone https://github.com/tokenkitty/tokenkitty.git
cd tokenkitty
go run ./cmd/tokenkitty local --since 7d
```

It reads Claude Code's local logs and prints your usage by day, model and repo, with an estimated cost at API list prices. It runs offline and sends nothing anywhere. Use `--since 30d`, `--since 24h` or `--since 2026-11-01` for other periods, and `--pricing my-prices.yaml` to use your own price table.

## Run the server

With [Docker](https://docs.docker.com/get-docker/) installed:

```sh
cp deploy/.env.example deploy/.env
# edit deploy/.env: set POSTGRES_PASSWORD, TOKENKITTY_ADMIN_EMAIL and TOKENKITTY_ADMIN_PASSWORD
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

Open http://localhost:8080 and sign in with the admin email and password. To connect a developer machine, create an enrollment code on the server and enroll the machine with it:

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server /tokenkitty-server admin create-enroll-code
go run ./cmd/tokenkitty enroll --server http://localhost:8080 --code ENR-… --email you@example.com
go run ./cmd/tokenkitty scan
```

`tokenkitty install-service` keeps sending new usage in the background. Add dashboard accounts with `tokenkitty-server admin create-user --email … --role viewer` (roles: `admin`, `viewer`, and `self` for people who should see only their own usage).

The server listens on 127.0.0.1 only. Put it behind a reverse proxy with HTTPS before other machines use it.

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

Tokenkitty collects usage metadata only: token counts, model, timestamps, the repo name from the git remote, and who ran it. It never collects prompt text, model output, file contents, file paths or shell commands. `tokenkitty scan --dry-run` prints exactly what it would send, without sending it.

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first. Every commit needs a DCO sign-off (`git commit -s`).

To report a security issue, follow [SECURITY.md](SECURITY.md). Please don't open a public issue.

## Acknowledgements

[ccusage](https://github.com/ryoppippi/ccusage) is used as a reference for checking token totals. Tokenkitty has its own parsers and shares no code with it.

## License

[Apache-2.0](LICENSE)

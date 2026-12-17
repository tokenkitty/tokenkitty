<p align="center">
  <img src="assets/brand/tokenkitty-logo.svg" width="128" height="128" alt="Tokenkitty logo: a one-eyed pirate cat over crossed bones with gold coins">
</p>

# Tokenkitty

**Open-source, self-hosted dashboard for what your team spends on AI coding agents.**

[![Release](https://img.shields.io/github/v/release/tokenkitty/tokenkitty)](https://github.com/tokenkitty/tokenkitty/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

Your team runs Claude Code, Codex, Cursor and Copilot: four bills, four dashboards. Tokenkitty shows who, which repo and which model is spending, and the cost per merged PR, in one place you host yourself.

It reads token counts and metadata only. Prompts, responses, code, file paths and commands never leave the machine: see [what it collects](https://tokenkitty.github.io/tokenkitty/what-we-collect).

**Live demo:** https://tokenkitty-demo.duckdns.org. Sign in as `viewer@acme.example` with the password `tokenkitty-demo-2026`. It is read-only, shows invented data, and starts over every night at 04:00 UTC.

<p align="center">
  <img src="assets/demo/tokenkitty-demo.gif" width="720" alt="A 10-second tour of the Tokenkitty dashboard: the People page lists a demo team, then one developer's page rolls four tools (Claude Code, Cursor, Codex and Antigravity) into one total, each with its cost and where the cost came from.">
</p>

<sub>The demo is a made-up company of 12 invented developers. You can fill your own server with the same data to look around: see "Run the server" below. Demo hosting kindly provided by <a href="https://bashrack.com">Bashrack</a>.</sub>

> **Status: alpha.** Collectors for Claude Code, Codex, Antigravity and OpenCode, the vendor importers (Anthropic, OpenAI, Cursor, GitHub Copilot), budgets and alerts, and cost per merged PR work. The vendor importers follow the vendors' documentation but have not yet been checked against live admin accounts. Expect breaking changes before 1.0.

## Try it on your machine

Install the collector, then see what your agents cost. It runs offline and sends nothing anywhere.

```sh
# macOS or Linux
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
```

```sh
tokenkitty local --since 7d
```

It reads your agents' local logs and prints usage by day, model and repo, with an estimated cost at API list prices. Use `--since 30d`, `--since 24h` or `--since 2026-11-01` for other periods. The installers download from the latest [release](https://github.com/tokenkitty/tokenkitty/releases) and check its SHA-256 checksum first; [install/README.md](install/README.md) covers options, updates and uninstalling.

## Run the server

With [Docker](https://docs.docker.com/get-docker/) installed:

```sh
git clone https://github.com/tokenkitty/tokenkitty.git && cd tokenkitty
cp deploy/.env.example deploy/.env
# edit deploy/.env: set POSTGRES_PASSWORD, TOKENKITTY_ADMIN_EMAIL and TOKENKITTY_ADMIN_PASSWORD
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

Open http://localhost:8080 and sign in with the admin email and password. Releases also publish the server image as `ghcr.io/tokenkitty/tokenkitty-server`.

To see a populated dashboard before connecting anyone, fill a new server with invented data (12 developers, 3 teams, 60 days, a made-up company): `docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server /tokenkitty-server admin seed-demo --yes`. It refuses a server that already has people, teams or devices.

## Connect developer machines

Create an enrollment code on the server:

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server /tokenkitty-server admin create-enroll-code --uses 0 --expires 30d
```

Then, on each developer machine, two commands: install, and enroll. Enrolling also starts a background service (a Scheduled Task on Windows, a launchd agent on macOS, a systemd user unit on Linux) that sends new usage every few minutes.

```sh
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh   # or install.ps1 on Windows
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

`tokenkitty status` shows what it found and when it last sent. To roll it out with Intune, Jamf or Kandji, see [install/README.md](install/README.md#device-management-mdm). Add dashboard accounts with `tokenkitty-server admin create-user --email … --role viewer` (roles: `admin`, `viewer`, and `self` for people who should see only their own usage).

The server listens on 127.0.0.1 only, and refuses plain HTTP from other machines. Put it behind a reverse proxy with HTTPS (it trusts `X-Forwarded-Proto: https`) and set `TOKENKITTY_BASE_URL` to its address.

To sign in with Okta, Microsoft Entra ID, Google Workspace or any OpenID Connect provider, register `<TOKENKITTY_BASE_URL>/api/v1/auth/oidc/callback` as a redirect URI and set `TOKENKITTY_OIDC_ISSUER`, `TOKENKITTY_OIDC_CLIENT_ID` and `TOKENKITTY_OIDC_CLIENT_SECRET`. People still need an account (`create-user --sso` makes one without a password); the first sign-in links it by the email the provider has verified.

## Documentation

The docs cover the quickstart for each system, exactly what the collector sends (with a real payload), the sources and importers, how cost is counted, the threat model and an FAQ. The source is in [site/](site/): run `task site:dev` to read it locally.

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

Demo hosting kindly provided by [Bashrack](https://bashrack.com) (bashrack.com).

## License

[Apache-2.0](LICENSE)

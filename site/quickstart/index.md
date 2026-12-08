# Quickstart

You can see what your own agents cost in a minute, with nothing leaving your machine. Running the server and connecting your team takes about ten more.

## 1. Try it on your machine

The collector is one small program, `tokenkitty`. Install it, then print a report. This runs offline and sends nothing anywhere.

::: code-group

```powershell [Windows]
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
tokenkitty local --since 7d
```

```sh [macOS]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty local --since 7d
```

```sh [Linux]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty local --since 7d
```

:::

It reads your agents' local logs and prints usage by day, model and repo, with an estimated cost at API list prices. Use `--since 30d`, `--since 24h` or `--since 2026-11-01` for other periods.

The installers download the build for your system from the latest [release](https://github.com/tokenkitty/tokenkitty/releases) and check its SHA-256 checksum before installing. They need no administrator rights: the program goes in `~/.local/bin` on macOS and Linux, and in `%LOCALAPPDATA%\Programs\tokenkitty` on Windows. On macOS you can also use Homebrew: `brew install --cask tokenkitty/tap/tokenkitty`.

## 2. Run the server

You need [Docker](https://docs.docker.com/get-docker/). The server and its Postgres database run from one Compose file.

```sh
git clone https://github.com/tokenkitty/tokenkitty.git && cd tokenkitty
cp deploy/.env.example deploy/.env
```

Edit `deploy/.env` and set at least `POSTGRES_PASSWORD`, `TOKENKITTY_ADMIN_EMAIL` and `TOKENKITTY_ADMIN_PASSWORD` (12 characters or more). Then start it:

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

Open `http://localhost:8080` and sign in with the admin email and password. The server image is also published, as `ghcr.io/tokenkitty/tokenkitty-server`.

::: tip Want to look around first?
On a new server with nothing connected yet, you can fill it with invented data for a made-up company: 12 developers in 3 teams, 60 days of usage across all the tools, vendor billing, merged pull requests, budgets and an alert.

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server \
  /tokenkitty-server admin seed-demo --yes
```

It only works on an **empty** server (no people, teams or devices), so it can't mix invented data into real data. Every person uses the reserved domain `acme.example`. To start over, run `docker compose -f deploy/docker-compose.yml --env-file deploy/.env down -v`, which also deletes the database.
:::

::: warning Before other people use it
The server listens on `127.0.0.1` only, and it refuses plain HTTP from other machines. To let your team reach it, put it behind a reverse proxy with HTTPS. [Run the server](./server) shows how.
:::

## 3. Connect developer machines

Create an enrollment code on the server. This one works for any number of machines for 30 days:

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server \
  /tokenkitty-server admin create-enroll-code --uses 0 --expires 30d
```

Then, on each developer machine, run the two commands: install, and enroll.

::: code-group

```powershell [Windows]
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

```sh [macOS]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

```sh [Linux]
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

:::

Enrolling saves the server address and a device token, then starts a background service that sends new usage every 10 minutes. The service starts when you sign in:

| System | The service is |
| --- | --- |
| Windows | a Task Scheduler task named "Tokenkitty Collector" |
| macOS | a launchd agent, `dev.tokenkitty.collector` |
| Linux | a systemd user unit, `tokenkitty-collector.service` |

None of them needs administrator rights. Add `--no-service` to enroll without one.

Check the machine with `tokenkitty status`. Its usage appears in the dashboard within about ten minutes, after the first scan.

## Next

- [Run the server](./server) for HTTPS, single sign-on, budgets by email and the full settings list.
- [Connect machines](./collectors) for rolling it out with Intune, Jamf or Kandji, updating and uninstalling.
- [What we collect](../what-we-collect), before you ask your team to install it.

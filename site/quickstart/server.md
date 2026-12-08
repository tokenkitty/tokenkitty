# Run the server

The [quickstart](./) got the server running on your own machine. This page is for running it for a team: HTTPS, accounts, single sign-on, email alerts and every setting.

The server is one program with the dashboard built in, plus a Postgres 16 database. The Compose file in `deploy/` runs both. Settings are environment variables, which Compose reads from `deploy/.env`.

::: tip In short
Run the Compose file, put a reverse proxy with HTTPS in front of it, set `TOKENKITTY_BASE_URL`, and create accounts. Everything else on this page is optional.
:::

## Put it behind HTTPS

The server refuses plain HTTP from any machine but its own: a request over HTTP from the network gets `403 https_required`. Passwords, session cookies and device tokens must not cross a network unencrypted.

Run a reverse proxy in front of it that terminates TLS and forwards to `127.0.0.1:8080`. The server trusts the `X-Forwarded-Proto: https` header the proxy adds. [Caddy](https://caddyserver.com) gets a certificate for you:

```text
tokenkitty.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

With nginx, forward the protocol yourself:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

Then set `TOKENKITTY_BASE_URL=https://tokenkitty.example.com` in `deploy/.env`. Alert messages link to it, and single sign-on needs it. With HTTPS the server also sends `Strict-Transport-Security`, and the dashboard gets a strict Content-Security-Policy.

::: tip Test setups
On a private network with no proxy, `TOKENKITTY_INSECURE_DEV=1` turns the check off. Use it only for tests: passwords and tokens would cross the network in the clear.
:::

## Accounts and roles

The first admin comes from `TOKENKITTY_ADMIN_EMAIL` and `TOKENKITTY_ADMIN_PASSWORD`. They are used once, on a first start with no accounts, and ignored afterwards. Create other accounts from the command line:

```sh
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec server \
  /tokenkitty-server admin create-user --email ana@example.com --role viewer
```

It prints a generated password once. There are three roles:

| Role | Can |
| --- | --- |
| `admin` | Everything, including settings, integrations, budgets and the audit log. |
| `viewer` | Every report, with no settings. |
| `self` | Only their own usage, and exactly the fields stored about them (the "My data" page). |

`admin reset-password --email …` sets a new password and signs the account out everywhere. `admin list-users` lists accounts.

## Single sign-on

Tokenkitty signs people in through any OpenID Connect provider, such as Okta, Microsoft Entra ID, Google Workspace or Keycloak. Register `<TOKENKITTY_BASE_URL>/api/v1/auth/oidc/callback` as a redirect URI with the provider, then set:

| Setting | Meaning |
| --- | --- |
| `TOKENKITTY_OIDC_ISSUER` | The provider's issuer URL. It must be `https`. |
| `TOKENKITTY_OIDC_CLIENT_ID` | The client registered for Tokenkitty. |
| `TOKENKITTY_OIDC_CLIENT_SECRET` | Its secret. Leave it empty for a public client. |
| `TOKENKITTY_OIDC_NAME` | The name on the sign-in button. Defaults to "single sign-on". |

Signing in never creates an account: an admin creates it first, and `create-user --sso` makes one with no password. The first sign-in links the account with the same email, and only when the provider says that email is verified. After that the account is matched by the provider's own subject identifier, so a changed email still works. A password sign-in stays available alongside it.

## Email alerts

Slack and webhook alerts need no server settings. For email, set `TOKENKITTY_SMTP_ADDR` (`host:port`, with STARTTLS when the server offers it), `TOKENKITTY_SMTP_USER`, `TOKENKITTY_SMTP_PASSWORD` and `TOKENKITTY_SMTP_FROM`.

## Keys for vendor APIs

To import from Anthropic, OpenAI, Cursor or GitHub (see [importers](../importers/)), set `TOKENKITTY_SECRET_KEY` to at least 32 random characters, for example the output of `openssl rand -hex 32`. It encrypts the vendor keys you enter in the dashboard before they are stored.

::: warning Keep it safe
Without that key, stored vendor keys cannot be read, and you have to enter them again. And because the server needs the key to use them, anyone who controls the running server can read them too. Use vendor keys with the narrowest permissions the importer pages list. See the [threat model](../threat-model).
:::

## All settings

| Setting | Default | Meaning |
| --- | --- | --- |
| `DATABASE_URL` | none, required | Postgres connection string. Compose builds it from `POSTGRES_PASSWORD`. |
| `TOKENKITTY_LISTEN_ADDR` | `:8080` | Where the server listens. |
| `TOKENKITTY_BIND`, `TOKENKITTY_PORT` | `127.0.0.1`, `8080` | Compose only: the address and port published on the host. |
| `TOKENKITTY_ORG_NAME` | `Tokenkitty` | Your organization's name, set on first start. |
| `TOKENKITTY_REPORTING_TZ` | `UTC` | Time zone that days, weeks and months are counted in, as an IANA name such as `Europe/Berlin`. Used on first start; change it later in the dashboard settings. |
| `TOKENKITTY_BASE_URL` | empty | The dashboard's public address. Alerts link to it, and single sign-on needs it. |
| `TOKENKITTY_RAW_RETENTION_DAYS` | `90` | How long raw usage events are kept, from 35 to 3650. Daily totals are kept. |
| `TOKENKITTY_SECRET_KEY` | empty | Encrypts stored vendor keys. At least 32 characters. |
| `TOKENKITTY_SMTP_ADDR`, `_USER`, `_PASSWORD`, `_FROM` | empty | Email for alerts. |
| `TOKENKITTY_OIDC_*` | empty | Single sign-on, above. |
| `TOKENKITTY_INSECURE_DEV` | off | `1` serves plain HTTP to other machines. Tests only. |
| `TOKENKITTY_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |

The server reports every invalid setting at once when it starts, and refuses to start until they are fixed.

## Retention

Raw usage events are deleted after `TOKENKITTY_RAW_RETENTION_DAYS` days, by a job that runs at start-up and then daily. The daily totals that the dashboard reports from are kept, so history and budgets don't change. Events older than the window are refused when a collector or importer sends them, so a late backlog can never be counted twice.

## The audit log

Admins see what happened in **Manage, Audit log**: sign-ins and failed sign-ins (with the email that was tried, never the password), accounts created, password resets, enrollment codes created and revoked, devices revoked, and changes to mappings, budgets and integrations. The server never deletes audit entries.

## Updating and backups

Pull the new version and rebuild. The server applies database migrations when it starts.

```sh
git pull
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

All state is in Postgres, in the `pgdata` volume. Back it up with `pg_dump` like any database. The vendor keys inside it are encrypted, so keep a copy of `TOKENKITTY_SECRET_KEY` apart from the backup.

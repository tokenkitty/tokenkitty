# Threat model

This page says what Tokenkitty protects, from whom, and where the protection stops. It is written to be checked: if a statement here doesn't match what you see, please [report it](#reporting-a-problem).

::: tip In short
Tokenkitty holds little: usage metadata, never content. A stolen device token can only add false events for one device. What is most worth protecting is your vendor API keys, and anyone who controls the running server can read them. Passwords and tokens are stored only as hashes.
:::

## What is at stake

Tokenkitty deliberately holds **little**. It never collects prompts, responses, code, file paths or commands ([What we collect](./what-we-collect)), so there is nothing like that to steal. What it does hold:

- **Usage metadata:** who (an email), which tool, model and repository, when, and how many tokens. This is still personal data about people's work, and a leak would be unwelcome even though it contains no content.
- **Vendor API keys**, if you set up [importers](./importers/). These are the most valuable thing on the server, because they have admin read access at the vendor.
- **Dashboard accounts:** password hashes, session tokens and device tokens, all stored only as hashes.
- **An audit log** of sign-ins and admin changes.

## Summary

| If this is compromised | The attacker can | The attacker cannot |
| --- | --- | --- |
| A device token | Submit usage events as that one device. Read that device's own record. | Read any usage data, act as another device or person, or sign in to the dashboard. |
| An enrollment code | Enroll devices under any email, until it expires or is revoked. | Read any data. |
| A developer machine | Use that machine's token and read its settings and buffered events. Send false numbers. | Reach other machines, or see anyone else's data. |
| A dashboard account | See what its role sees: everything for `admin` and `viewer`, only their own for `self`. Admins can also change settings. | Read prompts or code, which don't exist. |
| The database alone (a leaked backup, say) | Read usage metadata, emails and audit entries. | Sign in with a stolen hash, use a device token, or read vendor keys, which are encrypted. |
| The running server | Everything above, and the vendor keys, because the server holds the key that decrypts them. | Read prompts or code, which don't exist. |
| The network path | Nothing useful, when HTTPS is in place. | |

Details follow.

## A stolen device token

A device token is a random 256-bit secret, shown to the collector once and stored on the server only as a SHA-256 hash. The server reads the device and the person from the **token**, never from the request, and rejects a request that tries to say otherwise. So a stolen token can submit usage events for that one device, and nothing else: it can't be used to read reports, to impersonate another device, or to reach the dashboard.

What a thief *can* do is add false events under that device, which would skew its numbers. Each token is limited to 60 requests a minute, 1,000 events a request and 2 MB a request. An admin revokes a device with `tokenkitty-server admin revoke-device`, and the token stops working immediately.

## A stolen enrollment code

A code only lets a machine join. The email a machine enrolls with is taken as typed, so someone holding a valid code can register a device under **any** email, and usage they send would show against that person. They still can't read anything. Limit the damage: give codes a short life, use `--uses 1` for single machines, keep multi-use codes (for device management rollouts) to a few weeks and revoke them afterwards. Codes are 100 random bits, stored hashed, and enrollment is limited to 30 attempts a minute per address, so guessing one is not realistic.

## A developer machine

The collector runs as the developer, not as an administrator. It keeps its settings, including the device token, in `config.json` in the user's configuration folder, readable only by that user (mode `0600` in a `0700` folder). It also keeps a local buffer of events waiting to be sent, which holds the same fields as the payload and nothing more.

Anyone who controls that account can use the token, as above. And because the collector reads files the user owns, **it is not a trust boundary**: a developer who wants to can edit their logs or send invented events from their own machine. Treat local numbers as good for visibility and attribution, and rely on [vendor billing](./cost#no-double-counting) for money. That is what the importers are for.

The collector never reads the agents' credential files (`.credentials.json`, `auth.json`) or any content, so a bug in it can't leak those.

## Dashboard accounts

- **Passwords** use argon2id, with the parameters OWASP recommends as a minimum, and need at least 12 characters. Ten failed sign-ins for one email in 15 minutes are answered with `429` until the window ends. A wrong email and a wrong password look the same and take the same time.
- **Sessions** are random tokens stored as hashes and last at most 14 days. The cookie is HttpOnly and SameSite=Lax, and Secure whenever HTTPS is used. A new password ends all of that account's sessions.
- **Cross-site requests:** state-changing requests that a browser sends from another site are refused.
- **Single sign-on** through OpenID Connect is available, with PKCE and checks of the token's signature, issuer, audience, expiry and nonce. Signing in never creates an account, and an account is linked only by an email the provider has verified.
- **Roles** limit what an account can do. A `self` account sees only its own person's data, and a test walks every admin and viewer route as a `self` user to make sure each one refuses.
- **The audit log** records sign-ins, failed attempts, and admin changes, and the server never deletes entries.

## The database and the server

If only the database leaks, the attacker gets metadata and emails. Passwords and tokens are hashes, and vendor keys are encrypted with AES-GCM using a key derived from `TOKENKITTY_SECRET_KEY`, which isn't in the database.

If the **running server** is compromised, that no longer holds. The server has to decrypt the vendor keys to use them, so someone who controls it can read them, and can also create dashboard sessions or enroll devices. This is true of any system that calls APIs on your behalf. Three things reduce the damage:

- Give each importer the narrowest key the [importer page](./importers/) allows: admin **read** access, not more.
- Keep `TOKENKITTY_SECRET_KEY` out of the database host and out of backups.
- Rotate vendor keys if the server was ever exposed.

Tokenkitty does not encrypt the database's disk. Use disk or volume encryption where your host offers it, and protect backups.

## The network

The server refuses plain HTTP from other machines, and sends HSTS over HTTPS, so passwords, session cookies and device tokens only cross the network inside TLS. It trusts the `X-Forwarded-Proto` header from your reverse proxy, which means the proxy must be the only way to reach it, and the server listens on `127.0.0.1` by default for that reason. It does not trust `X-Forwarded-For`, so rate limits can't be dodged by sending that header.

The dashboard is served with a strict Content-Security-Policy (no inline scripts, no framing), and API responses are marked `no-store`.

## Supply chain

- Releases are built by GitHub Actions from a tagged commit, with a SHA-256 checksum file and a build provenance attestation that ties each file to that run. The installers check the checksum before installing anything.
- Every pull request is checked for known vulnerabilities and unwanted licenses in new dependencies, and scanned with CodeQL and `govulncheck`. Actions are pinned to exact commits, and commits to the main branch are signed.
- The macOS build is **not notarized** yet.

## What Tokenkitty does not protect against

- A compromised server host, as described above.
- A developer who falsifies their own numbers, as described above.
- Someone with legitimate admin access using the data in ways you didn't intend. Per-developer spend can be sensitive: tell your team what you collect, show them [this page](./what-we-collect), and let them see their own data with the `self` role.
- Rate limits and sign-in lockouts are kept in the server's memory, so they reset when it restarts and aren't shared between several server processes.
- A hostname hash isn't a secret: it identifies a machine without naming it, but a common hostname could be guessed and checked against it.

## Reporting a problem

Please don't open a public issue for a vulnerability. Use [GitHub's private reporting](https://github.com/tokenkitty/tokenkitty/security) and choose **Report a vulnerability**. You will get an acknowledgement within 3 working days. Especially welcome are any way the collector could read or send content, a device token acting as another device or person, reading someone else's data with the `self` role, and leaks of stored vendor credentials.

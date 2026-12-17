---
name: review-security
description: "Security review of a Tokenkitty change or area: device and session auth, roles, ingest limits, the HTTPS and CSRF guards, secrets at rest, outbound webhooks and importers, the web dashboard, and the collector on developer machines. Use when asked for a security review, when a change touches server/internal/api, auth, store, notify or importers, or before a release."
---

# Security review

Read `AGENTS.md` and `site/threat-model.md` first. The threat model says what each part is trusted with. A finding is something that breaks one of its promises, or a promise it should make and doesn't.

## 1. Scope

- A PR: `gh pr diff <n>`. A branch: `git diff main...<branch>`. Local work: `git diff`.
- A whole area or a release: start from `server/internal/api/api.go`, which mounts every route with its auth wrapper and rate limit, and work outward.

Read the code around each change, not just the diff. Most bugs here are a missing wrapper or a check in the wrong place.

## 2. Identity and access

- **Device auth** (`requireDevice` in `api/enroll.go`): the device and its person come only from the bearer token's hash. A new ingest field that names a device, actor, person or org is a finding.
- **Dashboard auth** (`requireUser` in `api/session.go`): every new `/api/v1/` route outside sign-in has `requireUser`, with roles no broader than its neighbours. Admin-only actions pass `store.RoleAdmin`.
- **The `self` role**: report queries go through `parseReport`, which pins the person filter for `self`. A new report endpoint that builds its own filter, or a store query that ignores `Filter.People`, leaks other people's data. Extend `TestSelfRoleAccess` and `TestSelfUserSeesOnlyThemselves` for new routes.
- **Secrets**: device tokens, session tokens and enrollment codes are stored only as `auth.Hash`. Passwords use `auth.HashPassword` (argon2id). Compare secrets with `subtle.ConstantTimeCompare`, never `==`.
- **OIDC** (`api/oidc.go`): state, nonce and PKCE stay checked; an account is linked only by a verified email; sign-in never creates an account.

## 3. Input

- Request bodies go through `decodeStrict` (size limit, unknown fields refused) or an equivalent with `http.MaxBytesReader`. Gzip bodies keep the unzipped limit (`limitedReader`).
- Lists and strings from the query string have length and count caps, like `parseFilter`.
- SQL uses parameters (`$1`, `$2`). String-built SQL with any request value is a finding, even when the value "looks" validated.
- Error messages and `rejectReason` never echo the submitted values back. They may contain content.

## 4. Guards that must stay on

- `httpsOnly`, `securityHeaders` (CSP, nosniff, frame denial, HSTS over HTTPS) and `crossOrigin` (CSRF) wrap the whole mux in `NewHandler`. A route registered outside them, or a relaxed CSP, is a finding.
- Rate limits: enrollment per IP, ingest per device, sign-in per email. A new endpoint that does expensive work for an unauthenticated caller needs one.
- Cookies stay HttpOnly, SameSite=Lax, and Secure over HTTPS.

## 5. Data at rest and in logs

- Vendor keys and webhook secrets are sealed with `auth.Box` (AES-256-GCM). Never store them in plain text, return them from the API, or log them. Webhook URLs are secrets too: errors report the host only.
- `slog` calls never log tokens, passwords, emails in bulk, URLs with secrets, request bodies or event content.
- The audit log is append-only. A change that updates or deletes audit rows is a finding.

## 6. Outbound requests

- Webhooks and Slack (`notify/notify.go`): URL validation stays strict (https only, Slack host check). Look for redirects being followed to a different host, response bodies read without a limit, and missing timeouts.
- Importers (`importers/*`): requests go only to the vendor's fixed host. Response sizes are limited and pagination has an upper bound. Tests use recorded fixtures, never live calls.

## 7. The web dashboard

- No `dangerouslySetInnerHTML`, `innerHTML` or `eval`. Values from the API are rendered as text.
- Links built from data (repo names, URLs) only allow `https:`.
- CSV export keeps `csvCell` on every text column (spreadsheet formula injection).

## 8. The collector

- It reads only the named usage fields and never the agents' credential files (`.credentials.json`, `auth.json`).
- Its config holding the device token is written `0600` in a `0700` folder; service files contain no token.
- Installers check the release's SHA-256 before running anything.

## 9. Dependencies and supply chain

- New Go or npm dependencies are justified in the PR and are maintained projects with a compatible license.
- GitHub Actions are pinned to full commit SHAs. Docker base images are pinned by digest, and the Go version inside `deploy/Dockerfile` is current. CI's `govulncheck` uses the latest Go, so it does not catch an old toolchain in the image; compare the image's Go version with the latest patch release.

## 10. Run

```sh
task lint
task test
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
cd web && npm audit --omit=dev
```

If the local Go is older than CI's, `govulncheck` reports standard-library issues that CI won't. Say which Go version you used.

## 11. Report

Most severe first. For each finding:

- file and line,
- who can exploit it (anonymous, device token holder, `self`, viewer, admin, someone on the network) and what they gain,
- a concrete case ("a `self` user calling `/api/v1/x?person_id=<other>` gets that person's spend"),
- the fix.

Rate by who can exploit it and what they gain, not by how bad the code looks. An issue only an admin can trigger is usually low. Anything that lets one person see another's data, or anyone unauthenticated reach data, is high. Don't report the accepted risks listed in `site/threat-model.md` under "What Tokenkitty does not protect against". Never report findings in a public issue: say they belong in a private report, as `SECURITY.md` describes.

# AGENTS.md

Instructions for AI coding agents working in this repository, whether they write a change or review one. People should read [CONTRIBUTING.md](CONTRIBUTING.md); this file covers the same rules in the form an agent needs.

## What this is

Tokenkitty is a self-hosted dashboard for what a team spends on AI coding agents.

- The **collector** (`cmd/tokenkitty`, `collector/`) runs on developer machines. It reads the usage records that agents such as Claude Code and Codex already write to disk, and sends only token counts and metadata.
- The **server** (`cmd/tokenkitty-server`, `server/`) takes those events, imports usage from vendor admin APIs, stores everything in Postgres and serves the dashboard (`web/`).

## Layout

```
cmd/tokenkitty/            collector CLI
cmd/tokenkitty-server/     server
pkg/event/                 the UsageEvent wire type, event_id, strict JSON decoding
collector/sources/<tool>/  one adapter per local source; all implement collector/sources/source.go
server/internal/           api, store, importers, alerts, notify, auth
server/migrations/         SQL migrations (golang-migrate), never edited once released
web/                       React 19 + TypeScript dashboard, embedded in the server binary
pricing/pricing.yaml       model prices
fixtures/<source>/         anonymized sample files for tests
site/                      the public docs site
```

## Commands

```sh
task test      # Go and web tests (database tests skipped)
task test:db   # Go tests including Postgres ones (starts Postgres in Docker)
task lint      # golangci-lint, eslint, tsc
task build     # collector and server binaries
task fixtures  # regenerate golden files; only when the output is meant to change
```

Run `task test` and `task lint` before you say a change is done. If you could not run something, say so.

## Hard rules

These rules are enforced in review. A change that breaks one is not merged, however small.

1. **Privacy.** Never collect, store, log or send prompt text, model responses, file contents, file paths or command text. Parsers decode only named usage fields into typed structs; never decode a whole record into a map. Every parser has a `TestPrivacyCanary` that plants content in the fixtures and fails if it reaches an event. See [site/what-we-collect.md](site/what-we-collect.md).
2. **No guessed formats.** Local log formats are undocumented and change between versions. Never invent a field name. A parser is written against real files, with anonymized fixtures committed under `fixtures/<source>/`.
3. **One interface.** Every local source implements `collector/sources/source.go` and emits only `pkg/event.UsageEvent`.
4. **Idempotency.** `event_id` is deterministic from the source's own IDs. Reading the same file twice, or sending the same batch twice, never adds anything.
5. **Device and person come from the token.** The ingest payload has no `device_id` and no actor. The server takes both from the device token. Do not add them to the payload.
6. **Attribution through actors.** Events and rollups store `actor_id`. Person and team are resolved at query time, so remapping an actor changes history without a rebuild.
7. **Two costs, never mixed.** `cost_reported_usd` comes from the vendor; `cost_estimated_usd` is computed from tokens and `pricing.yaml`. Keep both; never overwrite one with the other.
8. **No double counting.** Every cost a user sees reads from the `cost_daily_effective` view, which reconciles local and vendor-API data. Session costs are for ranking and runaway alerts only and are never summed into totals.
9. **Money is never a float.** Postgres uses `numeric(14,6)`. Go uses integer micro-dollars (`int64`) or a decimal type.
10. **Cross-platform.** Use `filepath`, `os.UserHomeDir` and `os.UserConfigDir`. No hard-coded `/` paths. CI runs on Windows, macOS and Linux.
11. **Tests never touch the real home directory.** Use fixtures and `t.TempDir()`. No live network calls in tests; importers use recorded HTTP fixtures.
12. **Time.** Store UTC. Days, ISO weeks and months are counted in the org's reporting time zone, never the viewer's.

## Conventions

- Go: `internal/` packages, errors wrapped with `fmt.Errorf("...: %w", err)`, logging with `log/slog`, a `context.Context` passed through. Table-driven tests.
- IDs: UUIDv7 for rows; `event_id` is a hex SHA-256 string.
- Web: functional components, server state through TanStack Query, no global state library, Tailwind. Check light and dark mode and a phone width for any UI change.
- New dependencies need a reason in the PR description. Prefer the standard library.

## Ask a maintainer first

Open an issue before you change the event schema (`pkg/event`), add a data source, add telemetry of any kind, or touch the license.

## Commits and pull requests

- Small commits, [Conventional Commit](https://www.conventionalcommits.org) subjects such as `fix(codex): skip empty token events`.
- Every commit is signed off (`git commit -s`, DCO). Use the author's own name and email, never an invented one.
- One topic per PR. Fill in the PR template, including what was verified by hand. Do not claim a check you did not run.

## Reviewing a change

When asked to review a pull request, check it against the hard rules above, in this order:

1. **Privacy.** Does any new field, log line, error message or metric carry content, a path or a command? Is a record decoded into a map or `any`? Does the touched parser still have a passing `TestPrivacyCanary`?
2. **Counting.** Can the change create duplicates (a non-deterministic `event_id`, a new upsert key) or count spend twice (a cost read from anything other than `cost_daily_effective`, a sum over sessions)?
3. **Trust.** Is anything taken from the request body that must come from the token or the session? Are role checks present on new endpoints? Is input size-limited and decoded strictly?
4. **Money and time.** Any `float64` in a sum? Any day bucketed in UTC or local time instead of the reporting time zone?
5. **Portability.** Any hard-coded path separator, home directory or OS-specific call without a fallback?
6. **Tests.** New parsers, endpoints and aggregation queries have table-driven tests; golden files changed only on purpose.
7. **Housekeeping.** Docs in `site/` updated when behavior changes, new dependencies explained, commits signed off.

Report findings with a file and line, the concrete failure ("an event with X produces Y"), and a suggested fix. Leave out style preferences the linters do not enforce.

---
name: review-pr
description: Review a Tokenkitty pull request or local diff against the project's hard rules (privacy, no double counting, idempotent ingest, token-derived identity, money and time handling, cross-platform paths). Use when asked to review a PR, a branch or uncommitted changes in this repository.
---

# Review a Tokenkitty change

Read `AGENTS.md` first. Its hard rules and review checklist are what this review checks.

## 1. Get the change

- A PR number: `gh pr view <n>` for the description, `gh pr diff <n>` for the diff, `gh pr checks <n>` for CI.
- A branch: `git diff main...<branch>`.
- Local work: `git diff` and `git diff --staged`.

Read the PR description. Note what it says was verified by hand. Missing or vague verification for a parser or importer change is itself a finding.

## 2. Read around the diff

A diff alone hides the bugs that matter here. For each touched file, open the surrounding code:

- A parser in `collector/sources/<tool>/`: the whole adapter, its `README.md` (the list of forbidden content fields), its tests and its fixtures.
- An endpoint in `server/internal/api/`: how it is mounted in `api.go` (which `requireUser` roles, which rate limit) and the store method it calls.
- A query in `server/internal/store/`: whether costs come from `cost_daily_effective` and how days are bucketed.
- A migration: whether it edits an already-released file (never allowed) and whether `down` undoes `up`.

## 3. Check, in this order

1. **Privacy.** New struct fields, log attributes, error strings, audit details or metrics that could carry prompt text, output, file contents, paths or commands. Decoding into `map[string]any`, `any` or `json.RawMessage` that is later stored. A parser change without a passing `TestPrivacyCanary`.
2. **Counting.** `event_id` built from anything non-deterministic (time of reading, file order, random values). A new upsert key. A user-facing cost read from `usage_daily` or `usage_events` directly instead of `cost_daily_effective`. Session costs added into a total.
3. **Trust.** Device, actor or person taken from a request body. A new endpoint without a role check, or with a broader role than its neighbours. Request bodies without `decodeStrict` or a size limit. User input placed in SQL with string building instead of parameters.
4. **Money and time.** `float64` in a sum or a stored amount. A day computed in UTC or the server's local zone instead of the org's reporting time zone.
5. **Portability.** `/` joined into paths, `$HOME` read directly, Windows-only or Unix-only calls without the other side.
6. **Tests.** Table-driven tests for every new parser, endpoint and aggregation query. Golden files under `fixtures/` changed without the PR saying why. Tests that read the real home directory or call the network.
7. **Housekeeping.** `site/` docs updated when behavior changes. New dependencies justified in the description. Every commit signed off (`gh pr view <n> --json commits`). A Conventional Commit PR title.

## 4. Run what you can

`task lint` and `task test` on the branch. For store changes, `task test:db` if Docker is available. Say which ones you ran and which you could not.

## 5. Report

One list, most serious first. For each finding:

- file and line,
- what goes wrong, as a concrete case ("an event whose `cwd` is set ends up in the `repo` column"),
- the fix you suggest.

Leave out style points the linters do not enforce. If nothing is wrong, say so plainly and list what you checked.

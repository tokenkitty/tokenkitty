---
name: add-source
description: Add or change a local usage source (a parser for an AI coding tool's on-disk logs) in collector/sources/. Use when asked to support a new agent, fix a parser, or update one for a new log format.
---

# Add or change a local source

Read `AGENTS.md` first, especially the privacy and "no guessed formats" rules. A new source needs a maintainer's agreement in an issue before any code is written.

## 1. Verify the format first

Never write a parser from memory or from a blog post. Formats are undocumented and change.

1. Work from real files the person gives you, from 2–3 real sessions with different models and at least one cache hit.
2. Find where the tool stores usage on Windows, macOS and Linux, and how its location can be overridden (environment variables, config). Resolve paths with `filepath` from `Env.Home` and `Env.Getenv`, never from the real environment.
3. Name the exact fields for the timestamp, session ID, turn or message ID, model and each token count (input, output, cache read, cache write, reasoning if present).
4. List every field that holds content: prompts, responses, tool input and output, file paths, commands, working directory. They go in the source's `README.md` as forbidden fields.
5. Record the tool version the files came from.

If you cannot see real files, stop and ask for them. Do not fill gaps with likely field names.

## 2. Fixtures

- Copy 2–3 real files into `fixtures/<source>/` and replace the real content in every content field.
- Put a unique canary in each content field, such as `CANARY_PROMPT` or `CANARY_TOOL_INPUT`. `TestPrivacyCanary` collects every `CANARY_[A-Za-z_]+` string from the fixtures and fails if one reaches an event (see `collector/sources/claudecode/claudecode_test.go`).
- Check the fixtures contain no real names, emails, paths or repository names.

## 3. The adapter

Create `collector/sources/<tool>/` implementing `collector/sources/source.go`:

- `Name`, `Detect`, `Read` (incremental from the cursor, complete lines only) and `Dedupe`.
- Decode only the named usage fields into a typed struct. Never decode a record into a map or `any`.
- `event_id` comes from the tool's own stable IDs, so a re-read yields the same events.
- Emit only `pkg/event.UsageEvent`. Do not add fields to it; a schema change needs an issue first.
- A `README.md` with the paths per OS, the tested version, the fields read and the forbidden fields.

## 4. Tests

Follow an existing source's test file:

- `TestGolden` against a golden file (`task fixtures` regenerates it; only run that when the output is meant to change),
- `TestPrivacyCanary`,
- incremental reading from a cursor,
- `Detect` with a fake `Env` and `t.TempDir()`, including the Windows layout,
- dedupe of copies of one turn.

## 5. Check totals

Compare token totals for the real files with a reference tool where one exists (for example `ccusage`). The PR states the result, the OS and the tool version.

## 6. Docs

Add `site/sources/<tool>.md` and link it from `site/sources/index.md`. Run `task lint` and `task test`.

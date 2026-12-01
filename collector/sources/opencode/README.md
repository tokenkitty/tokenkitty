# OpenCode source

Reads [OpenCode](https://opencode.ai) usage from its local database.

**Tested with:** OpenCode 1.1.65 to 1.17.9 (sessions written by each) on Windows 11, 13 sessions with usage and 1,117 billed calls across 9 models. Input, cache-read and cache-write totals match [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 (`ccusage opencode daily`) exactly. Output is higher by exactly the reasoning tokens that OpenCode stores apart from output, which ccusage leaves out (see "Rules"). ccusage was used only as a reference; this parser shares no code with it.

## Where it reads

| OS | Location |
|---|---|
| Windows | `%USERPROFILE%\.local\share\opencode\` (OpenCode uses the XDG layout on Windows too) |
| macOS, Linux | `~/.local/share/opencode/` |
| Any | `$XDG_DATA_HOME/opencode/` if `XDG_DATA_HOME` is set |

In that folder:

- **`opencode.db`**: the database of released builds. Other build channels use `opencode-<channel>.db`, and `OPENCODE_DB` can name another file (relative to the folder). All of them are read. Each is opened **read-only** and is never written to. It is not opened as `immutable`, because OpenCode keeps recent writes in the WAL file.
- **`storage/message/<session>/<message>.json`**: one file per message, written by older versions. Newer versions copy these into the database, so the same message can be found in both and is counted once.

## What it reads

| Field (`message.data`, or the message file) | Used for |
|---|---|
| `role` | only `assistant` messages carry usage |
| `modelID`, `providerID` | `model`, `provider` |
| `time.created` (Unix ms) | `occurred_at` |
| `tokens.input`, `tokens.output`, `tokens.reasoning`, `tokens.cache.read`, `tokens.cache.write`, `tokens.total` | token counts |
| `path.cwd`, else `session.directory` | resolved on the machine to the git remote or a hash; the path is never sent |
| `session.version` | `source_version` |
| message `id`, `session_id` (`id`, `sessionID` in files) | `event_id`, `session_id` |

In the database, these fields are extracted with `json_extract` inside SQLite, so the rest of `message.data` is never loaded.

Token mapping:

| OpenCode | Event |
|---|---|
| `tokens.input` (excludes cache reads and writes) | `tokens.input` |
| `tokens.cache.read` | `tokens.cache_read` |
| `tokens.cache.write` | `tokens.cache_write` |
| `tokens.output`, plus `tokens.reasoning` when it is stored separately | `tokens.output` |
| `tokens.reasoning` | `tokens.reasoning` (part of `output`) |

## Forbidden fields (never read)

The `part` table and `storage/part/` (message text, reasoning text, tool calls with their input and output, file contents and patches), `session.title`, `session.slug`, `session.summary_diffs`, `session.share_url`, `session.permission`, `session_input.prompt`, `todo.content`, `message.data` fields `system`, `summary`, `error`, `path.root` and `model`, and the `project`, `account`, `credential`, `control_account` and `session_share` tables, as well as `auth.json`. A canary test plants markers in these fields of a fixture database and fails if one reaches an event.

## Rules

- **Reasoning.** Current OpenCode stores visible output and reasoning separately, and prices them together. Versions up to 1.3 stored the provider's output count, which already includes reasoning for most providers; their `total` then equals `input + output + cache` without reasoning. So reasoning is added to output unless `total` shows it is already included (and output is at least as large as reasoning). In the verified data this added 21,911 tokens (5.5% of output).
- **One event per assistant message**, `event_id = LocalID(opencode_local, session_id, message_id)`. A message without usage (still streaming, or failed before any) is skipped; a message that failed after usage was recorded is counted.
- **Cost.** `cost_reported_usd` is left empty. OpenCode's `cost` is the provider's reported charge for some endpoints and its own catalog estimate for others, and the stored data does not say which, so the server prices the tokens instead.
- **Provider.** From `providerID` for direct providers (`anthropic`, `openai`, `google`, `github-copilot`, …). Gateways (OpenCode Zen as `opencode`, OpenRouter, Ollama, …) are attributed by model name where it is recognizable, else `other`.
- **Billing mode** is `unknown`: whether a provider uses an API key or a plan login is only in `auth.json`, which holds credentials and is never read. An admin can set a per-person default.
- **Incremental reads.** A database's cursor is the newest `message.time_updated` read. Messages updated at or after it are read again (a message gets its usage when it finishes, and a write in the same millisecond may land after a read); nothing is returned unless at least one message is newer. Their `event_id` is unchanged, so the server's upsert ignores repeats. A message file's cursor is its size.

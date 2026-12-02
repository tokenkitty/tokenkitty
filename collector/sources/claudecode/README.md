# Claude Code source

Reads Claude Code usage from the session logs it writes locally.

**Tested with:** Claude Code 2.1.247 on Windows 11. Totals matched [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 (`ccusage claude daily`) exactly on 18,012 events. ccusage was used only as a reference; this parser shares no code with it.

## Where it reads

| OS | Location |
|---|---|
| Windows | `%USERPROFILE%\.claude\projects\**\*.jsonl` |
| macOS, Linux | `~/.claude/projects/**/*.jsonl` and `~/.config/claude/projects/**/*.jsonl` |
| Any | If `CLAUDE_CONFIG_DIR` is set (comma-separated list allowed), `<dir>/projects/**/*.jsonl` for each entry instead |

Each session is one JSONL file. Subagent sessions live in `<project>/<session-id>/subagents/agent-<id>.jsonl` and are read too.

How the signed-in account pays comes from Claude Code's settings file: `~/.claude.json` (`%USERPROFILE%\.claude.json` on Windows), or `<dir>/.claude.json` for each `CLAUDE_CONFIG_DIR` entry. The login credentials file, `.credentials.json`, is never read.

## What it reads

Only records with `"type": "assistant"`, and only these fields:

| Field | Used for |
|---|---|
| `message.id`, `requestId` | `event_id` |
| `timestamp` | `occurred_at` |
| `sessionId` | `session_id` |
| `message.model` | `model` (lowercased) |
| `message.usage.input_tokens` | `tokens.input` |
| `message.usage.output_tokens` | `tokens.output` |
| `message.usage.cache_creation_input_tokens` | `tokens.cache_write` |
| `message.usage.cache_creation.ephemeral_1h_input_tokens` | `tokens.cache_write_1h` (the 1-hour part of `cache_write`, capped at it) |
| `message.usage.cache_read_input_tokens` | `tokens.cache_read` |
| `message.usage.output_tokens_details.thinking_tokens` | `tokens.reasoning` (already included in `output`) |
| `version` | `source_version` |
| `cwd` | resolved on the machine to the git remote (`host/owner/repo`) or a hash; the path itself is never sent |

From `.claude.json`, only these fields of `oauthAccount`:

| Field | Used for |
|---|---|
| `billingType` | a value containing `subscription` means a paid plan (verified: `stripe_subscription`) |
| `organizationType` | the plan name: `claude_pro` (verified), `claude_max`, `claude_team`, `claude_enterprise` |
| `organizationRateLimitTier` | the Max size, from a value ending in `max_5x` or `max_20x` |
| `seatTier` | the Team or Enterprise seat type |
| `subscriptionCreatedAt` | when the plan started; earlier usage keeps billing `unknown` |

## Forbidden fields (never read)

`message.content` (text, thinking, signatures, tool calls and their input), `toolUseResult`, every `user` record, `gitBranch`, `slug`, `ai-title`, `custom-title`, `last-prompt`, `api-request`, `api-request-blob`, `api-request-shape`, `file-history-*`, `attachment` and every other record type. The parser decodes lines into a struct that has no field for any of these. A canary test plants a marker string in each of them and fails if one reaches an event.

In `.claude.json`, everything else is never read either: the account's email, names and IDs, the organization's name, project history, settings, and an API key if one is stored there. The file is decoded into a struct that has only the five fields above, and a canary test checks that none of the others reach an event.

## Rules

- **Duplicates.** Claude Code writes one line per content block of a response, with the same usage repeated and output counts that grow while streaming. Forked and resumed sessions copy earlier messages into a new file under a new session ID. So there is one event per (`message.id`, `requestId`), never per line or per session. Repeats keep the counts of the copy with the most output tokens, and the time, session and repo of the earliest copy.
- **Skipped records.** `model: "<synthetic>"` records are API error messages with empty usage.
- **Cost.** `cost_reported_usd` is left empty. Claude Code's own `costUSD` is a client-side estimate, not billing data, so the server prices the tokens instead.
- **Billing mode and plan.** With a Pro or Max plan: `subscription`, plan `claude_pro`, `claude_max_5x` or `claude_max_20x`. With a Team or Enterprise seat: `seat`, plan `claude_team` or `claude_enterprise` plus the seat tier. Usage from before `subscriptionCreatedAt`, and usage with no `oauthAccount` (an API key, Bedrock or Vertex), is `unknown`. The settings file holds the account as it is now, so a plan change applies to later scans only. A session run with an `ANTHROPIC_API_KEY` while also signed in to a plan cannot be told apart and counts as the plan. Max, Team and Enterprise values are inferred from the field names, not yet seen in a real file.
- **Re-scan.** `tokenkitty scan --rescan` sends everything again, so events sent before the plan was known get it. A copy that knows the billing always beats one that does not, so nothing is counted twice and nothing is downgraded.
- **Incremental reads.** Only complete lines are read. A line still being written is picked up next time, and a file that shrinks is read again from the start.

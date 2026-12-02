# Codex source

Reads OpenAI Codex usage from the session logs it writes locally.

**Tested with:** Codex 0.115 to 0.169 (VS Code extension) on Windows 11, 41 real sessions across nine models. Totals match [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 (`ccusage codex daily`) within 0.03%; the difference is calls that ccusage does not count (see "Rules"). ccusage was used only as a reference; this parser shares no code with it.

## Where it reads

| OS | Location |
|---|---|
| Windows | `%USERPROFILE%\.codex\sessions\YYYY\MM\DD\rollout-*.jsonl` and `*.jsonl.zst` |
| macOS, Linux | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` and `*.jsonl.zst` |
| Any | If `CODEX_HOME` is set (comma-separated list allowed), each entry instead: its `sessions` folder, or the folder itself if it has none |

Recent sessions are plain JSONL. Older ones are compressed with Zstandard (`.jsonl.zst`) and are read the same way.

## What it reads

| Record | Fields | Used for |
|---|---|---|
| `session_meta` | `payload.id`, `payload.cli_version`, `payload.cwd` | `session_id`, `source_version`, repo |
| `turn_context` | `payload.model`, `payload.cwd` | `model`, repo |
| `token_usage_record` | `payload.response_id`, `payload.session_id`, `payload.usage.*` | one event per model response |
| `event_msg` / `token_count` | `payload.info.total_token_usage.*`, `payload.rate_limits.plan_type` | running totals (older logs), billing mode |

Token mapping, per OpenAI's conventions (`total_tokens = input_tokens + output_tokens` in every log checked):

| Codex | Event |
|---|---|
| `input_tokens − cached_input_tokens` | `tokens.input` |
| `cached_input_tokens` | `tokens.cache_read` |
| `cache_write_input_tokens` | `tokens.cache_write` (always 0 in the logs checked) |
| `output_tokens` | `tokens.output` |
| `reasoning_output_tokens` | `tokens.reasoning` (already included in `output`) |

`cwd` is resolved on the machine to the git remote (`host/owner/repo`) or a hash; the path itself is never sent.

## Forbidden fields (never read)

Every `response_item` (messages, reasoning, tool calls and their output), `world_state`, `event_msg` other than `token_count` (including `task_complete.last_agent_message`), `base_instructions`, `developer_instructions`, permission profiles and their paths, `runtime_workspace_roots`, `git.branch`, `git.commit_hash`, `git.repository_url`, `creator_account_id`, `creator_user_id`. The parser decodes lines into a struct with no field for any of these, and a canary test fails if one reaches an event.

## Rules

- **Two log generations.** Newer Codex (0.154 and later in testing) writes a `token_usage_record` per model response, always before the matching `token_count`. A file with any of them is read record by record: `event_id = LocalID(codex_local, session_id, response_id)`. Older logs only have `token_count` running totals; each change in the total becomes one event (`event_id` from the session and the running total itself, which only grows), and repeated totals are skipped.
- **Records count more than the running total.** In real logs a few responses per long session (2,000–5,000 output tokens right after tool output, consistent with context compaction) have a record but no running-total update. They are billed calls, so they are counted. Tools that sum the running total miss them.
- **No copies between files.** No `response_id` appeared in two session files, so a repeat only comes from reading a file twice.
- **Billing mode and plan.** When `token_count.rate_limits.plan_type` names a ChatGPT plan, the plan is `chatgpt_<plan_type>` (verified: `free`, `plus`) and the billing mode is `subscription`, or `seat` for `team`, `business`, `enterprise` and `edu`. Otherwise `unknown`. The plan is read per session file, so plan changes over time are kept.
- **Incremental reads.** A plain `.jsonl` file is parsed from the start (later lines need the model and running total from earlier ones), but only events after the cursor are returned. A `.jsonl.zst` archive is read once; its cursor is the file size.

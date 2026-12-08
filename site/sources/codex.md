# Codex

<div class="badges">

<Badge type="tip" text="Codex 0.115 to 0.169" />
<Badge type="info" text="Windows 11" />
<Badge type="info" text="Within 0.03% of ccusage" />
<Badge type="warning" text="macOS and Linux not yet confirmed on real machines" />

</div>

Reads OpenAI Codex usage from the session logs it writes locally.

**Tested with** Codex 0.115 to 0.169 (the VS Code extension) on Windows 11: 41 real sessions across nine models. Totals match [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 within 0.03%. The difference is a few billed calls that ccusage doesn't count, explained below. ccusage was only a reference: this parser shares no code with it.

## Where it reads

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.codex\sessions\YYYY\MM\DD\rollout-*.jsonl` and `*.jsonl.zst` |
| macOS, Linux | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` and `*.jsonl.zst` |
| Any | If `CODEX_HOME` is set (a comma-separated list is allowed), each entry instead |

Recent sessions are plain JSONL. Older ones are compressed with Zstandard (`.jsonl.zst`) and are read the same way.

## What it reads

The session's ID, the Codex version and working directory (resolved to the git remote on your machine; the path is never sent), the model, and the token counts of each model response. The plan type from the rate-limit record is read to tell a ChatGPT plan from an API key.

| Codex | Event |
| --- | --- |
| `input_tokens − cached_input_tokens` | `tokens.input` |
| `cached_input_tokens` | `tokens.cache_read` |
| `output_tokens` | `tokens.output` |
| `reasoning_output_tokens` | `tokens.reasoning`, which is already part of `output` |

## What it never reads

Every message, reasoning and tool-call record and its output, the instructions, the final message of a task, permission profiles and their paths, the git branch, commit and repository URL, and account IDs. The parser decodes lines into a structure that has no field for any of these, and a test fails if one reaches an event.

## Rules worth knowing

- **Two log generations.** Newer Codex (0.154 and later, in our testing) writes a usage record for every model response, and the collector reads those. Older logs only have running totals, so each change in the total becomes one event.
- **Why it can differ from other tools.** In real logs, a few responses per long session (2,000 to 5,000 output tokens right after tool output, consistent with context compaction) have a record but no update of the running total. They are billed calls, so they are counted. Tools that add up the running total miss them. That is where the 0.03% difference comes from.
- **Subscription or API key.** When the log names a ChatGPT plan, the plan is recorded as `chatgpt_<plan>`, for example `chatgpt_plus`, and the usage is `subscription`, or `seat` for Team, Business, Enterprise and Edu plans. Otherwise it is `unknown`. The plan is read per session file, so a plan change over time is kept. `free` and `plus` have been seen in real logs.
- **Cost.** The collector sends tokens, and the server prices them.

# Claude Code

<div class="badges">

<Badge type="tip" text="Claude Code 2.1.247" />
<Badge type="info" text="Windows 11" />
<Badge type="info" text="Matches ccusage exactly" />
<Badge type="warning" text="macOS and Linux not yet confirmed on real machines" />

</div>

Reads Claude Code usage from the session logs it writes locally.

**Tested with** Claude Code 2.1.247 on Windows 11. Totals matched [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 exactly on 18,012 events. ccusage was only a reference: this parser shares no code with it.

## Where it reads

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.claude\projects\**\*.jsonl` |
| macOS, Linux | `~/.claude/projects/**/*.jsonl` and `~/.config/claude/projects/**/*.jsonl` |
| Any | If `CLAUDE_CONFIG_DIR` is set (a comma-separated list is allowed), `<dir>/projects/**/*.jsonl` for each entry instead |

Each session is one JSONL file. Subagent sessions are read too.

How the signed-in account pays comes from Claude Code's settings file: `~/.claude.json` (`%USERPROFILE%\.claude.json` on Windows), or `<dir>/.claude.json` for each `CLAUDE_CONFIG_DIR` entry. The login credentials file, `.credentials.json`, is never opened.

## What it reads

Only the assistant's records, and in them only the usage numbers: the message and request IDs, the timestamp, the session ID, the model, the five token counts, the Claude Code version, and the working directory, which is resolved to the git remote on your machine (the path itself is never sent).

From `.claude.json`, only five billing fields of `oauthAccount`: `billingType`, `organizationType`, `organizationRateLimitTier`, `seatTier` and `subscriptionCreatedAt`.

## What it never reads

The message content (text, thinking, tool calls and their inputs), tool results, every record of the user's own messages, the git branch, session titles and last prompt, file history and attachments. The parser decodes each line into a structure that has no field for any of these. A test plants a marker in each of them and fails if one reaches an event.

In `.claude.json` it never reads the account's email, names or IDs, the organization's name, your project history, your settings, or an API key if one is stored there.

## Rules worth knowing

- **Duplicates.** Claude Code writes one line per content block of a response, repeating the usage, and forked or resumed sessions copy earlier messages into a new file. So there is one event per message and request, never per line or per session.
- **Cost.** The collector does not send a cost. Claude Code's own `costUSD` is a client-side estimate, not billing data, so the server prices the tokens instead.
- **Subscription or API key.** With a Pro or Max plan, usage is `subscription` with a plan such as `claude_pro`, `claude_max_5x` or `claude_max_20x`. With a Team or Enterprise seat it is `seat`. Usage with no signed-in plan (an API key, Bedrock or Vertex) is `unknown`, which the server counts as real cost at list prices. The settings file holds the account as it is now, so a plan change applies to later scans. A session run with `ANTHROPIC_API_KEY` while also signed in to a plan can't be told apart and counts as the plan. The Max, Team and Enterprise values are inferred from the field names; only Pro has been seen in a real file.
- **Re-scan.** `tokenkitty scan --rescan` sends everything again, so events sent before the plan was known get it. Nothing is counted twice.
- **Reading as it writes.** Only complete lines are read. A line still being written is picked up next time.

# OpenCode

<div class="badges">

<Badge type="tip" text="OpenCode 1.1.65 to 1.17.9" />
<Badge type="info" text="Windows 11" />
<Badge type="info" text="Matches ccusage except reasoning tokens" />
<Badge type="warning" text="macOS and Linux not yet confirmed on real machines" />

</div>

Reads [OpenCode](https://opencode.ai) usage from its local database.

**Tested with** OpenCode 1.1.65 to 1.17.9 (sessions written by each) on Windows 11: 13 sessions with usage and 1,117 billed calls across nine models. Input, cache-read and cache-write totals match [ccusage](https://github.com/ryoppippi/ccusage) 20.1.2 exactly. Output is higher by exactly the reasoning tokens that OpenCode stores apart from output and that ccusage leaves out. ccusage was only a reference: this parser shares no code with it.

## Where it reads

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.local\share\opencode\` (OpenCode uses this layout on Windows too) |
| macOS, Linux | `~/.local/share/opencode/` |
| Any | `$XDG_DATA_HOME/opencode/` if `XDG_DATA_HOME` is set |

In that folder it reads `opencode.db` (other build channels use `opencode-<channel>.db`, and `OPENCODE_DB` can name another file), and the older `storage/message/` files from earlier versions. The database is opened **read-only** and is never written to. It is not opened as "immutable", because OpenCode keeps its latest writes in a write-ahead log that mode would miss.

## What it reads

For each assistant message: its ID and session, the model and provider, the time, the token counts, OpenCode's version, and the working directory (resolved to the git remote on your machine; the path is never sent). Inside the database, only those fields are extracted by SQLite itself, so the rest of the message is never loaded.

## What it never reads

The message parts (text, reasoning, tool calls with their input and output, file contents and patches), session titles and summaries, share URLs, permissions, to-do items, the account and credential tables, and `auth.json`. A test plants markers in these fields of a sample database and fails if one reaches an event.

## Rules worth knowing

- **Reasoning.** Current OpenCode stores visible output and reasoning separately and prices them together, so reasoning is added to output. Versions up to 1.3 stored an output count that already included reasoning, which the collector detects from the stored total. In the data we verified, this added 21,911 tokens, 5.5% of output.
- **Cost.** The collector sends tokens. OpenCode's own `cost` is the provider's charge for some endpoints and a catalog estimate for others, and the stored data does not say which, so the server prices the tokens.
- **Provider.** Taken from OpenCode's provider for direct providers such as Anthropic, OpenAI and Google. For gateways (OpenCode Zen, OpenRouter, Ollama and similar) it is worked out from the model name when that is recognizable, and `other` otherwise.
- **Subscription or API key.** It is `unknown`. Which of the two a provider uses is only recorded in `auth.json`, which holds credentials and is never read. The server counts `unknown` usage as real cost at list prices.
- **Reading as it writes.** A message gets its usage when it finishes, so recently updated messages are read again. They keep their event ID, so nothing is counted twice.

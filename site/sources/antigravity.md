# Antigravity

<div class="badges">

<Badge type="tip" text="Antigravity IDE, December 2026" />
<Badge type="info" text="Windows 11" />
<Badge type="info" text="Checked against a second implementation" />
<Badge type="warning" text="Needs the app to be running" />

</div>

Reads Google Antigravity usage from the running app.

**Tested with** Antigravity IDE (December 2026) on Windows 11: 108 real conversations from November 2025 to December 2026, across Gemini and Claude models. Two separate implementations of the rules below, this parser and a throwaway script, produced the same totals: 8,603 calls, with identical token counts in every column. No reference tool reads this version of the app, so there was nothing else to compare with.

::: warning It needs the app to be running
Antigravity encrypts its saved conversations, so they can't be parsed from disk. While the app is open, the collector asks its local language server for the usage. If the app isn't running, those conversations are skipped without error and read on a later scan, so usage appears once you next open Antigravity.
:::

## How it reads

1. **Find the server.** The app writes small daemon files with the port of its local server and a token. The files of servers that have exited stay behind, so each is tried with a heartbeat call, newest first.
2. **List the conversations.** Each conversation is a file named with its ID. The file's content is never read; its size tells the collector whether the conversation has grown.
3. **Ask for usage.** One call per conversation, to `127.0.0.1` only. The app's token is sent only there.
4. **Find the repository.** From the workspace the conversation was opened in, which the app records in a small database that is opened read-only, and resolved to the git remote on your machine. The path is never sent.

## Where it looks

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.gemini\antigravity\` and `%USERPROFILE%\.gemini\antigravity-ide\` |
| macOS, Linux | `~/.gemini/antigravity/` and `~/.gemini/antigravity-ide/` (the same layout, not yet verified on those systems) |

## What it reads

For each billed call: the model, the time, the token counts (input, cache read, cache write, output and thinking), the provider, and the response or message ID that makes the event unique.

## What it never reads

The app's reply also carries the system prompt, the rules and skills with their content, tool names and schemas, the planner's configuration and trace IDs, and the summary database's titles and previews. The parser decodes the reply into a structure with no field for any of these. The reply is held in memory only while it is decoded and is never written to disk. A test fails if any of it reaches an event.

## Rules worth knowing

- **Retries.** A call can be retried. Failed attempts have no usage and are skipped; each attempt that returned usage is a separate billed call.
- **Models.** The app sometimes names a model with an internal placeholder instead of its real name. Placeholders that have always appeared next to one real model are mapped to it. One never seen that way is kept as it is and is unpriced.
- **Subscription.** Usage is recorded as `subscription`, because Antigravity runs on a Google account plan, not an API key.
- **A growing conversation is fetched again in full.** The calls keep their event IDs, so the server ignores the ones it has.
- **The interface is undocumented** and may change with any Antigravity update. A failing call is shown as an error for that conversation in `tokenkitty status`, and the collector tries again next time.

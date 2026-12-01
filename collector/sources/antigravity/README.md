# Antigravity source

Reads Google Antigravity usage from the running app.

**Tested with:** Antigravity IDE (December 2026) on Windows 11, 108 real conversations from November 2025 to December 2026, across Gemini and Claude models. Two separate implementations of the rules below (this parser and a throwaway script) produced the same totals: 8,603 calls, the same token counts in every column. No reference tool reads this version of the app, so there was nothing else to compare with. [tokscale](https://github.com/junhoyeo/tokscale)'s Antigravity support showed which RPC to call; this parser shares no code with it.

## How it reads

Antigravity encrypts its saved conversations (`conversations/<id>.pb`), so they cannot be parsed. Instead, while the app is open, its local language server answers RPC calls on `127.0.0.1`:

1. **Find the server.** The app writes daemon files (`daemon/hub_<port>.json`, `daemon/ls_<id>.json`) with an `httpPort` and a `csrfToken`. Files of exited servers stay behind, so each is tried with a `Heartbeat` call, newest first.
2. **List conversations.** Every `conversations/<id>.pb` file name is a conversation id. Its content is never read; its size is the cursor, so an unchanged conversation is not fetched again.
3. **Fetch usage.** `POST /exa.language_server_pb.LanguageServerService/GetCascadeTrajectoryGeneratorMetadata` with `{"cascadeId": "<id>"}`, header `X-Codeium-Csrf-Token`. The server loads any saved conversation on request, so the full history is available, not only open ones.
4. **Find the repo.** `workspace_uris` of the conversation in the app's `conversation_summaries.db` (opened read-only), resolved on the machine to the git remote or a hash. The path itself is never sent.

If the app is not running, the conversation is skipped without error and read on a later scan.

| OS | Location |
|---|---|
| Windows | `%USERPROFILE%\.gemini\antigravity\` and `%USERPROFILE%\.gemini\antigravity-ide\` |
| macOS, Linux | `~/.gemini/antigravity/` and `~/.gemini/antigravity-ide/` (same layout; not yet verified on those systems) |

## What it reads

| Field (in `generatorMetadata[].chatModel`) | Used for |
|---|---|
| `responseModel`, else `usage.model` | `model` (see "Rules") |
| `chatStartMetadata.createdAt` | `occurred_at` |
| `usage` and `retryInfos[].usage`: `inputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `outputTokens`, `thinkingOutputTokens`, `apiProvider`, `responseId`, `messageId` | one event per billed call |
| `stepIndices[0]` | a stable call id when there is no response or message id |

Token mapping (counts are JSON strings):

| Antigravity | Event |
|---|---|
| `inputTokens` (excludes cache reads, as with Anthropic) | `tokens.input` |
| `cacheReadTokens` | `tokens.cache_read` |
| `cacheWriteTokens` | `tokens.cache_write` (absent in every call checked) |
| `outputTokens` (equals `responseOutputTokens + thinkingOutputTokens` in every call checked) | `tokens.output` |
| `thinkingOutputTokens` | `tokens.reasoning` (already included in `output`) |

## Forbidden fields (never read)

The RPC response also carries the system prompt, `promptSections` (rules, skills and their content), tool names, descriptions and schemas, `plannerConfig`, `customMetadata`, `tokenBreakdown` entries (named after rule and skill files), trace and execution ids, and `providerAssignedMessageId`. In the summary database: `title`, `preview` and every other column. The parser decodes the response into a struct with no field for any of these, selects only `workspace_uris` from the database, and a canary test fails if one reaches an event. The response is held in memory only while it is decoded and is never written to disk.

## Rules

- **Retries.** A call can have several `retryInfos`. Failed attempts have no usage and are skipped. Each attempt that returned usage is a separate billed call with its own `responseId`; the top-level `usage` is then their sum (124 of 136 cases) or the last attempt, so it is not counted again. When no attempt has usage, the top-level `usage` is the call.
- **Event id.** `LocalID(antigravity_local, conversation_id, responseId)`, falling back to `message:<messageId>` and then to the call's step position (`step:<n>` or `step:<n>:retry:<i>`). Steps are only appended, so the position is stable.
- **Model.** `responseModel` when present. Otherwise `usage.model` is an internal enum (`MODEL_PLACEHOLDER_M18`, …). Each enum that ever appeared next to a `responseModel` always appeared next to the same one, and is mapped to it; an enum never seen that way (such as `MODEL_PLACEHOLDER_M8`) is kept as its lowercased name and is unpriced.
- **Provider.** From `apiProvider` (`API_PROVIDER_GOOGLE_GEMINI` → `google`, `API_PROVIDER_ANTHROPIC_VERTEX` → `anthropic`), else from the model name.
- **Billing mode.** `subscription`: Antigravity runs on a Google account plan, not an API key.
- **A growing conversation is fetched again in full.** The cursor holds only the file size, so all of the conversation's calls are sent again; they keep their `event_id`, and the server's upsert ignores the ones it has.
- **No copies between conversations.** No `responseId` appeared in two conversations. The `antigravity-ide` folder holds copies of the main folder's conversations and is only read for ids the main folder lacks.
- **The RPC is undocumented** and may change with any Antigravity update. A failing call is reported as an error for that conversation, and the cursor does not move.

# What Tokenkitty collects

Tokenkitty counts what your AI coding agents use. It does not look at what you ask them or what they answer. This page says exactly what leaves a developer's machine, and what never does, so you can check it before you install anything.

## The short version

**Sent:** token counts, request counts, the model, timestamps, opaque session IDs, the repository's name, your email, and a few facts about the machine and the agent's version.

**Never sent, never read:** prompts, model responses, system prompts, file contents, diffs, code, file paths, directory names, shell commands, tool inputs and outputs, environment variables, API keys and secrets.

## A real payload

This is the first event of a real run of the collector on a sample Claude Code log. You can produce the same on your own machine, without sending anything, with `tokenkitty scan --dry-run`.

```json
{
  "event_id": "86ed69ed0a19e4e378f2612c0f0822d3b4558415ce0cadd2d0539aa31c20e99f",
  "source": "claude_code_local",
  "tool": "claude_code",
  "origin": "local",
  "granularity": "turn",
  "occurred_at": "2026-11-27T08:00:05Z",
  "session_id": "1b2c3d4e-0000-4000-8000-000000000001",
  "repo": "local/2189a95e06a1",
  "model": "claude-opus-5-5",
  "provider": "anthropic",
  "tokens": {
    "input": 3,
    "output": 150,
    "cache_read": 10000,
    "cache_write": 2000,
    "cache_write_1h": 2000,
    "reasoning": 40
  },
  "requests": 1,
  "billing_mode": "unknown",
  "collector_version": "dev",
  "source_version": "2.1.247"
}
```

There is no field in it that could hold text you typed or text a model wrote. That is by design, and the server enforces it too: it rejects any event with a field it does not know.

| Field | What it is |
| --- | --- |
| `event_id` | A hash of the source, session and message IDs. Sending the same event twice changes nothing. |
| `source`, `tool`, `origin` | Which agent the usage came from, and that it was read on this machine. |
| `granularity` | `turn`: one model response. |
| `occurred_at` | When the response happened. |
| `session_id` | The agent's own opaque session ID. |
| `repo` | `host/owner/repo` from the git remote, for example `github.com/acme/api`. With no remote it is a hash like the one above. The folder's path is never sent. |
| `model`, `provider` | The model's ID and who serves it. |
| `tokens` | Counts of input, output, cache reads, cache writes and reasoning tokens. Cache writes and reasoning are broken out because they are priced differently. |
| `requests` | How many model calls the event covers. |
| `cost_reported_usd` | A cost the source itself states. The collector's local sources never set it, because an agent's own cost figure is an estimate, not billing data. The server prices the tokens instead. Only [vendor API imports](./importers/) carry a reported cost. |
| `billing_mode`, `plan` | How the usage is paid for: `api`, `subscription`, `seat` or `unknown`, and a plan name such as `claude_pro`. |
| `collector_version`, `source_version` | The versions of Tokenkitty and of the agent. |

The event has no device and no person in it. The server takes both from the device token the request carries, so a payload can't claim to be someone else.

## Everything else the collector sends

**When a machine enrolls**, once: the enrollment code, the developer's email, the operating system, the collector's version, and a hash of the computer's name. The hostname is hashed with SHA-256 and a fixed prefix, so the server can tell two machines apart without learning what they are called.

**From the vendor admin APIs**, the server itself imports vendor user IDs and emails, API key IDs (never the keys), and, for [GitHub](./importers/github), pull request numbers, authors' logins, whether the author is a bot, and merge times. Never titles, descriptions or code.

## What the collector reads on a machine

Each source reads only named fields. The parsers decode log lines into small typed structures that have no place for anything else, so content is skipped by the decoder and never held, rather than read and then thrown away. See [Developer machines](./sources/) for the exact fields and the forbidden fields of each source.

Two sources need a note:

- **Claude Code** also reads five billing fields from its settings file `.claude.json` (the plan type and tier, and when the plan started) to tell a subscription from an API key. The email, names, IDs, project history and any stored API key in that file are skipped. The login credentials file, `.credentials.json`, is never opened.
- **Antigravity** keeps its conversations encrypted, so the collector asks the running app, over the loopback address `127.0.0.1` only, for usage. The app's reply includes content next to the usage. The collector decodes it straight into the allowed fields in memory and never stores it.

## How this is enforced

1. **Allow-lists.** Parsers decode only named usage fields. Nothing passes through as a raw object.
2. **A privacy test for every source.** It runs the parser on a log in which a marker string is planted in every content field, serializes what comes out, and fails if a marker appears anywhere.
3. **Strict decoding on the server.** Unknown fields are rejected, and the event schema has no free-text field.
4. **You can look.** `tokenkitty scan --dry-run` prints exactly what would be sent.
5. **Every developer can look too.** Anyone with the `self` role signs in to the dashboard and sees what is stored about them, field by field, on the **My data** page, and can download it as JSON.
6. **No phone-home.** Tokenkitty sends no telemetry. The collector talks only to the server you enroll it with, and, for Antigravity, to the app on your own machine.

## What the server keeps

Usage events are stored for 90 days by default and then deleted, which you can change. The daily totals the dashboard reports from are kept, and they hold counts per device or vendor account, tool, model and repository, never content. Which person an account belongs to is worked out when you ask for a report.

**Deleting** a person in **Manage** removes their name and email, and unlinks their devices and accounts. Their usage stays in the totals as "Unassigned", and their raw events are deleted when they age out.

**Erasing** a person's data goes further, for when someone asks. In **Manage**, open the actions for that person, choose **Erase data…** and type their name to confirm. It deletes their usage events, their sessions and the alerts about them, every device, email, key and GitHub login linked to them, any budget set for them, and the person. Their devices are revoked, so a collector that keeps sending is refused, and their name and email are cleared from pull requests. It cannot be undone.

What happens to the money is your choice. By default their daily cost stays, under one anonymous "Unassigned" entry that nothing links back to them, so past totals still add up. Tick **Also remove their cost from the totals** and those rows are deleted too, so the totals drop by what they cost. The audit log records that an erase happened, with counts and the person's internal ID, and no name or email.

Two things an erase cannot do. It cannot recall alerts that were already sent to Slack, email or a webhook. And if you do not remove the tool from their machine, or a vendor import still lists them, new usage arrives later as "Unassigned".

See [Run the server](./quickstart/server#retention), and the [threat model](./threat-model) for what someone who breaks into the server could see.

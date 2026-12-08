# Developer machines

The collector reads the usage that each agent records on the machine it runs on. There is one adapter per agent, and each one reads only the usage fields of that agent's files. See [What we collect](../what-we-collect) for the rules they all follow.

| Agent | Where it reads | Tested with |
| --- | --- | --- |
| [Claude Code](./claude-code) | `~/.claude/projects/**/*.jsonl` | Claude Code 2.1.247 |
| [Codex](./codex) | `~/.codex/sessions/**` | Codex 0.115 to 0.169 |
| [OpenCode](./opencode) | `~/.local/share/opencode/` | OpenCode 1.1.65 to 1.17.9 |
| [Antigravity](./antigravity) | The running app, on `127.0.0.1` | Antigravity IDE, December 2026 |

::: warning What "tested" means
Every version above was checked against real logs on **Windows 11**, and the totals were compared with [ccusage](https://github.com/ryoppippi/ccusage) where it supports the agent: Claude Code matched exactly, Codex within 0.03%, and OpenCode exactly except for reasoning tokens, which ccusage leaves out. Antigravity has no reference tool, so two separate implementations of the rules were compared instead. The macOS and Linux locations follow each agent's documented layout, and the path handling is tested on all three systems with sample files, but it has not yet been confirmed against real macOS or Linux machines. If something is not found on yours, `tokenkitty status` shows what was scanned, and a [GitHub issue](https://github.com/tokenkitty/tokenkitty/issues) helps.
:::

The log formats are undocumented by the agents and can change in any release. When one does, the affected source reports an error in `tokenkitty status` and the others keep working.

## Not supported yet

- **Gemini CLI.** Google ended Gemini CLI for personal Google logins and points people to Antigravity. It still works with an API key or Vertex AI, but on the machine we checked, its logs held no token counts, so there was nothing to read. We will revisit it with a machine that uses an API key.
- **Cursor, on one person's machine.** Cursor keeps usage on its servers. For a team, use the [Cursor importer](../importers/cursor), which reads the team admin API.
- **Windsurf, Amp, Kiro, Copilot CLI and JetBrains AI** are on the list for later.

## Where the repository comes from

Every event carries the name of the repository, so spend can be split by repo. The collector finds it on your machine: it takes the working directory the agent recorded, asks git for the remote, and sends only `host/owner/repo`, such as `github.com/acme/api`. With no remote it sends a hash. The directory's path never leaves the machine.

## How the cost is set

Local sources send tokens, not money. The server turns tokens into a cost with its price table, and where a vendor's own billing data exists, that wins. [How cost is counted](../cost) explains the rules.

# m9m plugin for Claude Code

**n8n-compatible workflows from Claude/Codex, local or m9m-cloud.** Paste or point at an n8n
workflow export, and Claude imports it (`workflow_import` reports anything unsupported), runs it, and
debugs it. It can also author new n8n workflow JSON from scratch.

```
> Import ~/Downloads/lead-routing.json from n8n, run it with a sample lead, and fix whatever fails.
```

This plugin gives Claude Code:

- **The `m9m` MCP server** (`.mcp.json` runs `m9m mcp` over stdio). It has tools such as `workflow_import`, `workflow_create`,
  `execution_run`, `execution_logs_get`, `node_search`, `plugin_create_js`, `traces_query` and `auth_status`.
- **Skills** under `skills/`. `m9m-system-orchestrator` routes to discovery, the workflow factory
  (n8n JSON authoring), execution ops, debugging, plugin node building, CLI agent orchestration
  and lifecycle management.
- **Slash commands**: `/m9m-login`, `/m9m-logout`, `/m9m-whoami`, `/m9m-use <profile>`, `/m9m-status`.

m9m works with no account. It defaults to the `local` profile, which uses the embedded engine and
`~/.m9m`. Logging in only adds the `cloud` profile.

## Install

From the Neul Labs marketplace:

```bash
claude plugin marketplace add neul-labs/claude-plugins
claude plugin install m9m@neul-labs
```

Or load it from a checkout for one session, without installing it:

```bash
claude --plugin-dir integrations/claude-code
```

The plugin needs the `m9m` binary on `PATH`:

```bash
curl -fsSL https://raw.githubusercontent.com/neul-labs/m9m/main/install.sh | bash
```

### MCP server only (no plugin)

```bash
m9m setup claude            # prints the command it would run
m9m setup claude --write    # runs: claude mcp add --scope user m9m -- m9m mcp
```

### No binary on PATH

Point the server at the npm launcher instead. It downloads the release binary:

```json
{"mcpServers": {"m9m": {"command": "npx", "args": ["-y", "@neul-labs/m9m-cli", "mcp"]}}}
```

or: `claude mcp add --scope user m9m -- npx -y @neul-labs/m9m-cli mcp`.

## Profiles

`m9m mcp` resolves the profile the same way the CLI does: `--profile`, then `M9M_PROFILE`, then
`NEUL_PROFILE`, then `current` in `~/.config/neul/credentials.json`, then `local`. After
`/m9m-use cloud`, the MCP server follows with no config edit. To pin a profile for one project,
set `"env": {"M9M_PROFILE": "cloud"}` on the server in that project's `.mcp.json`.

## Optional: trace Claude Code into a local LMStore

Claude Code can export OpenTelemetry. Point it at a local LMStore (OTLP gRPC on 4317) to see
the agent's spans next to m9m's execution traces, which `traces_query` reads:

```bash
export CLAUDE_CODE_ENABLE_TELEMETRY=1
export OTEL_METRICS_EXPORTER=otlp
export OTEL_LOGS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_PROTOCOL=grpc
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317
claude
```

Run the MCP server with `--trace` (`"args": ["mcp", "--trace"]`) to emit m9m spans as well.

## Layout

```
.claude-plugin/plugin.json   manifest
.mcp.json                    m9m MCP server (m9m mcp)
skills/<name>/SKILL.md       copies of ../../.claude/skills (do not edit here)
commands/m9m-*.md            slash commands
```

The skills are copied from `.claude/skills`, the source of truth. After editing a skill there, run
`integrations/scripts/sync-skills.sh`. `go test ./integrations/` fails while the copies differ.
Check the plugin with `claude plugin validate integrations/claude-code`.

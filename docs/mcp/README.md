# MCP Integration: n8n-compatible workflows from Claude Code and Codex

`m9m mcp` is a Model Context Protocol server built into the main `m9m` binary. It gives Claude Code, Codex and any other MCP client n8n-compatible workflows, local or on m9m-cloud: import an n8n export, run it, debug it, or author new workflows in n8n JSON.

- **Local by default.** No account and no network. It uses the embedded engine and `~/.m9m/data` (the same database as `m9m serve`). If the `m9m service` daemon is running, it uses the daemon's current workspace instead, so the CLI, daemon and MCP share state.
- **Cloud optional.** After `m9m login` and `m9m use cloud`, the same tools target `https://m9m-cloud.neullabs.com` through the REST API. For CI, set `M9M_API_URL` and `M9M_API_KEY`.
- **Protocol** `2025-06-18` (older clients negotiate down). Tools are named `<noun>_<verb>`, carry `readOnlyHint`/`destructiveHint` annotations, and return `structuredContent` plus text. The server also offers `prompts/list` (`build_workflow`, `debug_execution`) and `m9m://` resources.

## Install

```bash
# Claude Code (plugin, includes the skills)
claude plugin install m9m@neul-labs
# ...or just the MCP server
claude mcp add --scope user m9m -- m9m mcp

# Codex: prints the [mcp_servers.m9m] snippet; --write adds it to ~/.codex/config.toml
m9m setup codex
```

No `m9m` on PATH? Use `npx -y @neul-labs/m9m-cli mcp` as the command.

## Flags

| Flag | Description | Default |
|------|-------------|---------|
| `--tools` | `default` (curated set of 25 or fewer), `all`, or a comma-separated list of tool names | `default` |
| `--read-only` | Expose only read-only tools | off |
| `--profile` | Profile (`local`, `cloud`, or a self-hosted profile); overrides `M9M_PROFILE`/`NEUL_PROFILE`/`current` | resolved |
| `--trace` | Export OTLP traces to a local LMStore on `localhost:4317` | off |
| `--data` | Data directory (`M9M_DATA_DIR`) | `~/.m9m/data` |
| `--db` | SQLite database path | `{data}/m9m.db` |
| `--postgres` | PostgreSQL URL (`M9M_DB_POSTGRES_URL`) | - |
| `--plugins` | Plugin directory | `{data}/plugins` |
| `--no-daemon` | Ignore the running daemon's workspace | off |
| `--api-url` | Remote m9m API (credential from `M9M_API_KEY`) | - |

The global `--workspace NAME` flag points the server at a named workspace's database.

`cmd/mcp-server` remains as a deprecated shim with the old flags. It defaults to `--tools all`.

## Default tool set

`workflow_import`, `workflow_list`, `workflow_get`, `workflow_create`, `workflow_update`, `workflow_delete`, `workflow_validate`, `workflow_activate`, `workflow_deactivate`, `execution_run`, `execution_run_async`, `execution_get`, `execution_list`, `execution_wait`, `execution_cancel`, `execution_logs_get`, `node_list`, `node_get`, `node_search`, `plugin_list`, `plugin_create_js`, `auth_status`, `traces_query`.

Run `--tools all` to get every tool below. The old names (`node_list`, `execution_logs_get`, `slack_send`, `openai_chat`, ...) still work as hidden aliases.

### Importing n8n workflows

`workflow_import` takes the JSON n8n produces ("Download", or `n8n export:workflow`), either one workflow or an array. It reports:
- node types this engine does not have (see `node_list` for the registered set),
- non-`main` connections, such as LangChain sub-nodes, which m9m doesn't run,
- credential references you need to recreate in m9m.

With `dryRun: true` it only checks. It won't save an incompatible workflow unless you pass `force: true`.

## Available Tools

### 1. Node Discovery (4 tools)

Explore available node types and their capabilities.

| Tool | Description |
|------|-------------|
| `node_list` | List all available node types grouped by category |
| `node_get` | Get detailed schema for a specific node type |
| `node_category_list` | List all node categories |
| `node_search` | Search nodes by name or description |

**Example:**
```
You: "What nodes are available for sending messages?"
Claude: [Uses node_search to find messaging nodes like Slack, Discord, Email]
```

### 2. Quick Actions (6 tools)

Execute single operations without creating a full workflow.

| Tool | Description |
|------|-------------|
| `http_request` | Make HTTP requests (GET, POST, PUT, DELETE) |
| `slack_send` | Send messages to Slack channels |
| `discord_send` | Send messages to Discord channels |
| `openai_chat` | Get completions from OpenAI models |
| `anthropic_chat` | Get completions from Anthropic models |
| `data_transform` | Transform data using expressions |

**Example:**
```
You: "Fetch the latest weather from api.weather.com"
Claude: [Uses http_request to GET the weather API]
```

### 3. Workflow Management (9 tools)

Full CRUD operations for workflows.

| Tool | Description |
|------|-------------|
| `workflow_list` | List workflows with filters |
| `workflow_get` | Get workflow by ID |
| `workflow_create` | Create new workflow |
| `workflow_update` | Update existing workflow |
| `workflow_delete` | Delete a workflow |
| `workflow_activate` | Activate a workflow |
| `workflow_deactivate` | Deactivate a workflow |
| `workflow_duplicate` | Duplicate a workflow |
| `workflow_validate` | Validate workflow structure |

**Example:**
```
You: "Create a workflow that fetches user data from our API and sends a summary to Slack"
Claude: [Uses workflow_create with HTTP Request and Slack nodes]
```

### 4. Execution (7 tools)

Run and monitor workflow executions.

| Tool | Description |
|------|-------------|
| `execution_run` | Execute workflow synchronously |
| `execution_run_async` | Execute asynchronously, return execution ID |
| `execution_get` | Get execution details |
| `execution_list` | List executions with filters |
| `execution_cancel` | Cancel running execution |
| `execution_retry` | Retry failed execution |
| `execution_wait` | Wait for execution to complete |

**Example:**
```
You: "Run my data-sync workflow and wait for it to complete"
Claude: [Uses execution_run_async, then execution_wait to monitor progress]
```

### 5. Debugging (5 tools)

Investigate execution issues and performance.

| Tool | Description |
|------|-------------|
| `execution_logs_get` | Get detailed execution logs |
| `execution_node_output_get` | Get output from a specific node |
| `execution_event_list` | List audit events |
| `execution_performance_get` | Get performance metrics |
| `execution_status_get` | Get real-time execution status |

**Log Detail Levels:**
- `summary` - High-level execution flow
- `detailed` - Node inputs/outputs
- `verbose` - Full data + expression evaluations

**Example:**
```
You: "My workflow failed, show me what went wrong"
Claude: [Uses execution_logs_get with level="detailed" to find the error]
```

### 6. Plugin Management (6 tools)

Create and manage custom nodes.

| Tool | Description |
|------|-------------|
| `plugin_create_js` | Create JavaScript plugin node (Goja runtime) |
| `plugin_create_rest` | Create REST API wrapper node |
| `plugin_list` | List installed plugins |
| `plugin_get` | Get plugin details and source |
| `plugin_reload` | Hot-reload a plugin |
| `plugin_delete` | Delete a plugin |

**Example:**
```
You: "Create a custom node that formats phone numbers"
Claude: [Uses plugin_create_js with formatting logic]
```

## Resources

Besides tools, the server exposes read-only MCP resources. They return JSON (`application/json`) from the same storage the workflow and execution tools use.

| URI | Content |
|-----|---------|
| `m9m://workflows` | Summaries of up to 100 workflows (`id`, `name`, `description`, `active`, `nodeCount`, `tags`, timestamps) and `total` |
| `m9m://workflows/{id}` | The full workflow definition |
| `m9m://executions` | Up to 50 recent executions and `total` |
| `m9m://executions/{id}` | A single execution |
| `m9m://executions/{id}/logs` | Execution logs, as `execution_logs_get` returns them with `level: "detailed"` |

`resources/list` returns the two concrete resources (`m9m://workflows`, `m9m://executions`); `resources/templates/list` returns all five templates. Reading an unknown ID returns a resource-not-found error (code `-32006`). For filtering and paging, use the `workflow_list` and `execution_list` tools.

## Custom Node Development

### JavaScript Plugins

Create custom nodes using JavaScript (Goja runtime):

```javascript
module.exports = {
  description: {
    name: "Phone Formatter",
    description: "Formats phone numbers to E.164 format",
    category: "transform"
  },
  execute: function(inputData, params) {
    return inputData.map(item => ({
      json: {
        ...item.json,
        phone: formatE164(item.json[params.field])
      }
    }));
  }
};
```

**Available in JavaScript context:**
- `console.log()` - Logging
- `$json` - Current item's JSON data
- `$node` - Node information
- `$parameter` - Access to node parameters

### REST Wrapper Plugins

Wrap external REST APIs as reusable nodes:

```yaml
name: weather-api
description: Get weather data from WeatherAPI
category: integration
endpoint: https://api.weatherapi.com/v1/current.json
method: GET
headers:
  Content-Type: application/json
timeout: 10s
authType: apiKey
```

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                     Claude Code                              │
│                    (MCP Client)                              │
└─────────────────────────┬───────────────────────────────────┘
                          │ JSON-RPC over stdio
┌─────────────────────────▼───────────────────────────────────┐
│                   MCP Server                                 │
│              (m9m mcp)                                       │
├─────────────────────────────────────────────────────────────┤
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────────────┐  │
│  │ Tool        │  │ Transport   │  │ Mode Selection      │  │
│  │ Registry    │  │ (stdio)     │  │ Local / Cloud       │  │
│  └─────────────┘  └─────────────┘  └─────────────────────┘  │
└─────────────────────────┬───────────────────────────────────┘
                          │
         ┌────────────────┴────────────────┐
         │                                 │
┌────────▼────────┐              ┌────────▼────────┐
│   Local Mode    │              │   Cloud Mode    │
├─────────────────┤              ├─────────────────┤
│ SQLite/Postgres │              │  HTTP Client    │
│ Embedded Engine │              │  Remote API     │
│ Plugin Registry │              │                 │
└─────────────────┘              └─────────────────┘
```

## Example Workflows

### 1. API Health Check with Alerting

```
You: "Create a workflow that checks our API at https://api.example.com/health
      every 5 minutes. If it returns anything other than 200, send an alert
      to #ops-alerts on Slack."

Claude: I'll create a workflow with the following structure:
1. Cron trigger (every 5 minutes)
2. HTTP Request to your health endpoint
3. IF node to check status code
4. Slack node for alerts

[Creates workflow with workflow_create]
[Activates with workflow_activate]

Your health check workflow is now active and will alert #ops-alerts
if the API returns a non-200 status.
```

### 2. Data Pipeline with Transformation

```
You: "Build a workflow that fetches user data from our API, filters for
      active users, and sends a daily summary to the team Slack channel."

Claude: [Creates multi-node workflow]
- Start node (manual or scheduled trigger)
- HTTP Request to fetch users
- Filter node for active users
- Set node to format the summary
- Slack node to post the message
```

### 3. Custom Integration

```
You: "We use an internal API at internal.example.com/api/tickets.
      Create a custom node that can create tickets with title and description."

Claude: [Uses plugin_create_rest]
Created 'internal-tickets' node. You can now use it in workflows to
create tickets. Parameters: title (required), description (optional).
```

## Troubleshooting

### MCP Server Not Connecting

1. Verify the path in `claude_desktop_config.json` is absolute
2. Ensure the binary has execute permissions: `m9m mcp --help` runs (the binary is on PATH)
3. Check logs: `m9m mcp 2>&1 | head -20`

### Database Errors

```bash
# Reset SQLite database
rm ./data/m9m.db
m9m mcp  # Creates fresh database

# Test PostgreSQL connection
psql "postgres://user:pass@localhost/m9m" -c "SELECT 1"
```

### Cloud Mode Connection Issues

```bash
# Test API connectivity
curl https://m9m.example.com/health

# Verify authentication if required
curl -H "Authorization: Bearer TOKEN" https://m9m.example.com/api/v1/workflows
```

## Security Considerations

- **Local Mode**: Data stored in SQLite/Postgres on your machine
- **Cloud Mode**: All data handled by remote m9m server
- **Credentials**: Managed through m9m's credential system, never exposed in MCP responses
- **Plugins**: JavaScript runs in sandboxed Goja runtime

## See Also

- [Plugin System](../PLUGIN_SYSTEM.md) - Detailed plugin development guide
- [API Reference](../api/API_COMPATIBILITY.md) - REST API documentation
- [Deployment Guide](../deployment/DEPLOYMENT_GUIDE.md) - Production setup

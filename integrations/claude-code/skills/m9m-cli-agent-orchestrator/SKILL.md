---
name: m9m-cli-agent-orchestrator
description: Run command-line tools and coding agents (claude, codex, aider, scripts) as steps in an m9m workflow, using the sandboxed executeCommand node. Use when a workflow must shell out, chain CLI agents, or run untrusted commands with isolation, timeouts and memory limits. Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m CLI Agent Orchestrator

The `n8n-nodes-base.executeCommand` node (alias `n8n-nodes-base.cliExecute`) runs a
command, sandboxed with bubblewrap on Linux by default, and returns
`{stdout, stderr, exitCode, killed, killReason, duration}` per item.

## Parameters (internal/nodes/cli/execute.go)

| Param | Default | Values |
|---|---|---|
| `command` | (required) | Binary or script. Obviously dangerous patterns (`rm -rf /`, `curl \| sh` and so on) are rejected. |
| `args` | `[]` | Argument list. Prefer this to `shell`. |
| `shell` | `false` | Runs `command` through a shell. Avoid with interpolated data. |
| `env` | `{}` | Extra environment variables. |
| `workDir` | | Working directory. |
| `sandboxEnabled` | `true` | Keep this on. |
| `isolationLevel` | `standard` | `none`, `minimal`, `standard`, `strict`, `paranoid` |
| `networkAccess` | `host` | `host`, `isolated`, `loopback` |
| `timeout` | `60` | Seconds. |
| `maxMemoryMB` | `512` | |
| `inputFromPrevious` | `false` | Pipe the item JSON to stdin. |
| `outputFormat` | `text` | `text`, `json` (parses stdout), `lines` |
| `additionalMounts` | | Extra paths to expose inside the sandbox. |
| `allowUnsafeFallback` | `false` | Run unsandboxed if bwrap is missing. Only with explicit user consent. |

## Example: a coding agent reviews a repo, then the result is posted to a Slack webhook

```json
{"name": "Agent review",
 "nodes": [
  {"id": "s", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [0,0], "parameters": {}},
  {"id": "a", "name": "Claude Review", "type": "n8n-nodes-base.executeCommand", "typeVersion": 1, "position": [200,0],
   "parameters": {
     "command": "claude",
     "args": ["-p", "Review the diff on this branch and list risky changes as JSON", "--output-format", "json"],
     "workDir": "/srv/checkouts/app",
     "isolationLevel": "standard",
     "networkAccess": "host",
     "timeout": 600,
     "maxMemoryMB": 2048,
     "outputFormat": "json"
   }},
  {"id": "ok", "name": "Succeeded", "type": "n8n-nodes-base.if", "typeVersion": 1, "position": [400,0],
   "parameters": {"conditions": [{"leftValue": "$json.exitCode", "operator": "equals", "rightValue": 0}]}},
  {"id": "n", "name": "Notify", "type": "n8n-nodes-base.httpRequest", "typeVersion": 1, "position": [600,0],
   "parameters": {"method": "POST", "url": "https://hooks.slack.com/services/T000/B000/XXXX",
     "body": {"text": "{{ 'Review finished in ' + $json.duration + ' ms' }}"}}}
 ],
 "connections": {
  "Start":         {"main": [[{"node": "Claude Review", "type": "main", "index": 0}]]},
  "Claude Review": {"main": [[{"node": "Succeeded", "type": "main", "index": 0}]]},
  "Succeeded":     {"main": [[{"node": "Notify", "type": "main", "index": 0}]]}
 }}
```

## Example: a local script with data piped in, and no network

```json
{"id": "py", "name": "Score", "type": "n8n-nodes-base.executeCommand", "typeVersion": 1, "position": [200,0],
 "parameters": {"command": "python3", "args": ["/opt/jobs/score.py"],
   "inputFromPrevious": true, "outputFormat": "json",
   "isolationLevel": "strict", "networkAccess": "isolated", "timeout": 30}}
```

## Running agent workflows

- Agent steps are slow. Use `execution_run_async`, then `execution_wait {"timeoutMs": 900000}`. See `m9m-execution-ops`.
- Fan out several agents by connecting one node to several targets in the same `main[0]` list, then join them with `merge` (`mode: append`).
- Check `exitCode` and `killed` in an `if` node. If `killReason` reports a timeout, raise `timeout` before you retry.
- To loop an agent until done, use `loop` or `executeWorkflow` with a bounded counter. Never loop without a limit.

## Guardrails

- Use `args`, not `shell: true`, whenever a value comes from `{{ $json... }}`. Arguments are escaped, but shell strings are a source of injection.
- Prefer `networkAccess: isolated` for anything that does not need the internet.
- Never set `sandboxEnabled: false` or `allowUnsafeFallback: true` without the user's explicit OK.
- Agent CLIs need their own credentials (for example `ANTHROPIC_API_KEY`) through `env`. Do not hard-code keys in the workflow JSON.

---
name: m9m-capability-discovery
description: Inventory what an m9m instance can do before building anything. Use when you need to know which node types, plugins, workflows or auth profile are available, or to find the right node for a task (for example "is there a Postgres node?" or "what workflows exist?"). Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m Capability Discovery

Discover first, then build. Node types, plugins and workflows differ between
installs (plugins are loaded at runtime), so do not assume them.

## Order of calls

1. `auth_status` tells you which profile you are on (`local`, `cloud` or self-hosted) and whether you are logged in. It never returns tokens.
2. `node_category_list`, then `node_list {"category": "transform"}` gives the node catalog.
3. `node_search {"query": "postgres"}` finds a node by name or description.
4. `node_get {"nodeType": "n8n-nodes-base.httpRequest"}` returns the parameters of one node.
5. `plugin_list` lists the custom JS/REST/gRPC nodes loaded on this instance.
6. `workflow_list {"search": "invoice", "active": true}` shows what already exists. Reuse an existing workflow before creating a new one.

## CLI equivalents

```bash
m9m node categories
m9m node list --category transform
m9m node list --search slack
m9m node info n8n-nodes-base.httpRequest
m9m list --search invoice --output json
m9m whoami        # profile, org, token expiry
```

## Built-in node types (registered in internal/nodes/registry.go)

| Area | Types (`n8n-nodes-base.*` unless noted) |
|---|---|
| Core | `start`, `noOp`, `wait`, `executeWorkflow` |
| Transform | `set`, `filter`, `if`, `switch`, `merge`, `code`, `function`, `json`, `itemLists`, `splitInBatches`, `loop` |
| HTTP / triggers | `httpRequest`, `webhook`, `cron`, `errorTrigger` |
| Code / CLI | `pythonCode`, `executeCommand` (alias `cliExecute`) |
| Files | `readBinaryFile`, `writeBinaryFile` |
| Databases | `postgres`, `mySql`, `sqlite`, `redis`, `mongoDb`, `elasticsearch` |
| Messaging / email | `slack`, `discord`, `microsoftTeams`, `twilio`, `emailSend`, `sendGrid` |
| AI | `@n8n/n8n-nodes-langchain.openAi`, `@n8n/n8n-nodes-langchain.anthropic` (old aliases `n8n-nodes-base.openAi` / `.anthropic`) |
| Cloud | `s3`, `awsLambda`, `azureBlobStorage`, `gcpCloudStorage` |
| SaaS | `github`, `gitlab`, `googleSheets`, `notion`, `stripe` |

Plugin nodes register as `n8n-nodes-base.<pluginName>`.

## Example: answer "can m9m post to Slack when a webhook fires?"

```
node_search {"query": "slack"}        -> n8n-nodes-base.slack
node_search {"query": "webhook"}      -> n8n-nodes-base.webhook
node_get    {"nodeType": "n8n-nodes-base.slack"}   -> check the required params
```

Then hand off to `m9m-workflow-factory` with the node types and their parameters.

## Gaps to report rather than work around

- If a node exists in n8n but `node_search` cannot find it, say so. Offer a plugin (`m9m-plugin-node-builder`) or an `httpRequest` node instead.
- Do not invent node types. `workflow_validate` rejects unknown types, and the engine fails at run time.

---
name: m9m-reuse-lifecycle
description: Manage m9m workflows over their life. Duplicate or fork them, tag them, promote them from local to cloud, activate or deactivate them, compose sub-workflows, and clean up. Use when the user wants to reuse a workflow as a template, roll out a change safely, organise workflows, or retire old ones. Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m Reuse and Lifecycle

## Stages

```
draft (inactive, tag "draft") -> tested (an execution completed) -> active (tag "prod") -> deactivated -> deleted
```

## Fork, then change: never edit prod in place

```
workflow_duplicate {"id": "wf_prod", "newName": "Lead scoring v2"}    -> wf_v2 (inactive)
workflow_update    {"id": "wf_v2", "nodes": [...], "connections": {...}, "tags": ["draft", "leads"]}
workflow_validate  {...}
execution_run      {"workflowId": "wf_v2", "inputData": [{"email": "a@b.co", "employees": 120}]}
```

When the v2 output looks right:

```
workflow_deactivate {"id": "wf_prod"}          # destructive, so confirm with the user
workflow_activate   {"id": "wf_v2"}
workflow_update     {"id": "wf_v2", "tags": ["prod", "leads"]}
```

Keep the old workflow deactivated (not deleted) until v2 has completed real executions.
Roll back by reversing the activate and deactivate calls.

## Tags and discovery

- Use tags for stage (`draft`, `prod`), owner or team, and domain (`leads`, `billing`).
- `workflow_list {"tags": ["prod"]}` and `workflow_list {"active": true, "search": "lead"}`.

## Compose with sub-workflows

Factor out shared steps and call them with `executeWorkflow`:

```json
{"id": "sub", "name": "Enrich Lead", "type": "n8n-nodes-base.executeWorkflow", "typeVersion": 1,
 "position": [400, 300],
 "parameters": {"source": "localFile", "workflowPath": "/srv/m9m/workflows/enrich-lead.json", "maxDepth": 10}}
```

The sub-workflow receives the current items, and its final output becomes this node's output.
Change the sub-workflow file once, and every caller picks up the change.
Today m9m supports only `source: "localFile"`. n8n's `source: "database"` (calling by workflow id) is
rejected. Export the sub-workflow with `m9m get <name> --output json > file.json`.

## Promote local to cloud

Workflows are plain JSON, so promotion is export, then import:

```bash
m9m use local && m9m get "Lead scoring v2" --output json > lead-scoring.json
m9m use cloud && m9m create --from lead-scoring.json
```

Over MCP: on the `local` profile, run `workflow_get`. Then switch (`m9m use cloud`, which `m9m mcp`
picks up with no config edit; confirm with `auth_status`) and run `workflow_create` with the same nodes and connections.
Credentials do **not** travel with workflows. Recreate them on the target.

## Clean up

```
execution_list {"workflowId": "wf_old"}   # check nothing ran recently
workflow_deactivate {"id": "wf_old"}
workflow_delete     {"id": "wf_old"}      # destructive, needs explicit user confirmation
```

Also remove plugins that nothing uses any more (`plugin_list`, then `plugin_delete`). Check with
`workflow_list` and `workflow_get` that no workflow still references `n8n-nodes-base.<plugin>`.

## Guardrails

- Never delete or deactivate a workflow tagged `prod` without explicit confirmation.
- Record every id you touched (old, new, sub-workflows) in your final answer.

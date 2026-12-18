---
name: m9m-workflow-factory
description: Import, author, validate, create, update and activate n8n-compatible workflows from Claude/Codex, local or m9m-cloud. Use when the user has an n8n workflow export to bring over, wants to build a new automation as n8n workflow JSON (nodes, connections, expressions such as {{ $json.field }}), or wants to change an existing workflow.
---

# m9m Workflow Factory

m9m runs n8n workflow JSON unchanged, either locally or on m9m-cloud. A workflow is `name` + `nodes[]` + `connections{}`.

## Start here: import an n8n export

If the user has an n8n workflow (from n8n's **Download**, `n8n export:workflow`, or pasted JSON), import it as it is.
Do not hand-rewrite it.

```
workflow_import {"workflow": <raw n8n export JSON: an object, an array, or a string>, "dryRun": true}
  -> the compatibility report: unsupported node types, non-main (LangChain) connections, credential references
workflow_import {"workflow": <same JSON>}            -> saved; returns the workflowId
execution_run   {"workflowId": "...", "inputData": [{...}]}
```

When the dry run reports problems:
- **Unsupported node type.** Find an equivalent with `node_search`. Often an `httpRequest` call to the
  service's API works, or a plugin (`m9m-plugin-node-builder`). Swap it in, then import again. `force: true` saves anyway.
- **Credentials.** References come across by name only. Recreate them on the target (local or cloud).
- **Parameter shape.** Newer n8n node versions nest parameters (for example Set v3
  `assignments.assignments[]`, or IF v2 `conditions.conditions[]` with `operator: {type, operation}`).
  Compare them with `node_get` and the cheat sheet below, and flatten them if `workflow_validate` or the first run complains.
- Then run it, and if it fails, debug it with `m9m-debug-reliability`.

CLI: `m9m validate export.json --check-nodes`, then `m9m create --from export.json`, or `m9m exec export.json` to run it straight away.

## Anatomy

```json
{
  "name": "Paid order totals",
  "nodes": [
    {"id": "start", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [100, 300], "parameters": {}},
    {"id": "paid", "name": "Only Paid", "type": "n8n-nodes-base.filter", "typeVersion": 1, "position": [300, 300],
     "parameters": {"conditions": [
       {"leftValue": "$json.status", "operator": "equals", "rightValue": "paid"},
       {"leftValue": "$json.quantity", "operator": "greaterThan", "rightValue": 0}
     ], "combiner": "and"}},
    {"id": "calc", "name": "Calculate Total", "type": "n8n-nodes-base.set", "typeVersion": 1, "position": [500, 300],
     "parameters": {"assignments": [
       {"name": "total",   "value": "{{ $json.price * $json.quantity }}"},
       {"name": "product", "value": "{{ $json.name }}"}
     ]}}
  ],
  "connections": {
    "Start":     {"main": [[{"node": "Only Paid", "type": "main", "index": 0}]]},
    "Only Paid": {"main": [[{"node": "Calculate Total", "type": "main", "index": 0}]]}
  }
}
```

Rules:
- `connections` is keyed by the source node **name**, not its id. `main[i]` is output *i*, and each output holds a list of targets.
- Node names must be unique. Renaming a node means updating every connection key and target.
- Each item is `{ "json": {...} }`. The nodes process every input item.
- Numbers computed by expressions are integers when whole. Today `filter` and `if` only compare `float64`, so
  `greaterThan` on a computed whole number never matches. Until that is fixed, use `switch` (`greater`) or a `code` node for those comparisons.

## Expressions

- `"{{ $json.field }}"`: a whole-string expression, evaluated by the Goja JS engine. `"=..."` is the n8n-style equivalent.
- `$json.a.b`, `$input.first().json`, `$input.all()`, `$node["Other Node"].json.x`.
- In `filter` / `if` conditions, `leftValue: "$json.path"` is a path lookup (no braces). Any other string is a literal.
- Only some nodes evaluate `{{ }}` in their parameters: `set`, `code`, `function`, `json`, `switch`, `merge`,
  `httpRequest`, file, SQL, SMTP email and cloud storage nodes. Others, such as `slack`, `discord`, `if` and `filter`, take
  literal values. Build dynamic text in a `set` node first, or post through `httpRequest`.

## Node parameter cheat sheet (checked against internal/nodes)

| Type | Key parameters |
|---|---|
| `set` | `assignments: [{name, value}]` |
| `filter`, `if` | `conditions: [{leftValue, operator, rightValue}]`, `combiner: and\|or`. Operators: `equals notEquals contains notContains startsWith endsWith regex greaterThan lessThan greaterThanOrEqual lessThanOrEqual between exists notExists empty notEmpty` |
| `switch` | `rules: [{field: "$json.x", operation: equal\|notEqual\|contains\|greater\|smaller\|isEmpty…, value}]`. Rule *i* routes to `main[i]`. Also `fallbackToLast`. |
| `code` | `mode: runOnceForAllItems\|runOnceForEachItem`, `language: javascript`, `code`. The last expression is the result: an array means items, an object means one item. |
| `function` | `jsCode` |
| `json` | `operation: parse\|…`, `jsonPath: "$json.raw"` |
| `httpRequest` | `url`, `method`, `headers{}`, `body`. Requests to internal IPs are blocked unless `allowInternalRequests: true`. |
| `merge` | `mode: append\|merge\|combine\|chooseBranch` |
| `wait` | `amount`, `unit: milliseconds\|seconds\|minutes` |
| `webhook` | `path`, `httpMethod`, `authentication: none\|basicAuth\|headerAuth` |
| `cron` | `cronExpression: "0 9 * * 1-5"` |

Use `node_get {"nodeType": ...}` for anything not listed.

## Example: HTTP call, then reshape the result

```json
{"name": "Fetch user",
 "nodes": [
  {"id": "s", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [0,0], "parameters": {}},
  {"id": "h", "name": "Get User", "type": "n8n-nodes-base.httpRequest", "typeVersion": 1, "position": [200,0],
   "parameters": {"url": "https://jsonplaceholder.typicode.com/users/{{ $json.userId }}", "method": "GET"}},
  {"id": "c", "name": "Shape", "type": "n8n-nodes-base.code", "typeVersion": 1, "position": [400,0],
   "parameters": {"mode": "runOnceForAllItems", "language": "javascript",
     "code": "$input.all().map(function (r) { return { name: r.json.name, email: r.json.email }; })"}}
 ],
 "connections": {
  "Start":    {"main": [[{"node": "Get User", "type": "main", "index": 0}]]},
  "Get User": {"main": [[{"node": "Shape", "type": "main", "index": 0}]]}
 }}
```

`httpRequest` outputs `{statusCode, headers, body, json}`, where `json` is the parsed body when the response is JSON.

**Code node in m9m (differs from n8n):** `$input.all()` and `$json` give the items' plain JSON, without
`.json` wrappers, and you return plain objects: an array means one item per element. Returning
`{json: {...}}` double-wraps the result. An imported n8n Code node that uses `item.json.x` or returns
`[{json: ...}]` needs adjusting.

## Lifecycle

1. `workflow_validate {"name", "nodes", "connections"}` (or `m9m validate wf.json --check-nodes`). Fix every error before going on.
2. `workflow_create {"name", "nodes", "connections", "tags": [...]}` and record the returned `workflowId`.
3. Test it once with `execution_run {"workflowId", "inputData": [{"status": "paid", "price": 20, "quantity": 4, "name": "Widget"}]}`. See `m9m-execution-ops`.
4. `workflow_update {"id", "nodes", "connections"}` sends the full node list, not a diff.
5. `workflow_activate {"id"}` only for trigger workflows (`webhook`, `cron`) that should run on their own.

To try a file locally without saving it, run `m9m exec wf.json --input '{"status":"paid","price":20,"quantity":4,"name":"Widget"}' --pretty`.

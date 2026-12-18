---
name: m9m-workflow-factory
description: Author, validate, create, update and activate m9m workflows written as n8n workflow JSON (nodes, connections, expressions such as {{ $json.field }}). Use when the user wants to build a new automation, change an existing workflow, or import an n8n workflow.
---

# m9m Workflow Factory

m9m runs n8n workflow JSON. A workflow is `name` + `nodes[]` + `connections{}`.

## Anatomy

```json
{
  "name": "Order total filter",
  "nodes": [
    {"id": "start", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [100, 300], "parameters": {}},
    {"id": "calc", "name": "Calculate Total", "type": "n8n-nodes-base.set", "typeVersion": 1, "position": [300, 300],
     "parameters": {"assignments": [
       {"name": "total",   "value": "{{ $json.price * $json.quantity }}"},
       {"name": "product", "value": "{{ $json.name }}"}
     ]}},
    {"id": "big", "name": "High Value", "type": "n8n-nodes-base.filter", "typeVersion": 1, "position": [500, 300],
     "parameters": {"conditions": [
       {"leftValue": "$json.total", "operator": "greaterThan", "rightValue": 50}
     ]}}
  ],
  "connections": {
    "Start":           {"main": [[{"node": "Calculate Total", "type": "main", "index": 0}]]},
    "Calculate Total": {"main": [[{"node": "High Value", "type": "main", "index": 0}]]}
  }
}
```

Rules:
- `connections` is keyed by the source node **name**, not its id. `main[i]` is output *i*, and each output holds a list of targets.
- Node names must be unique. Renaming a node means updating every connection key and target.
- Each item is `{ "json": {...} }`. The nodes process every input item.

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
     "code": "$input.all().map(function (i) { return { json: { name: i.json.json.name, email: i.json.json.email } }; })"}}
 ],
 "connections": {
  "Start":    {"main": [[{"node": "Get User", "type": "main", "index": 0}]]},
  "Get User": {"main": [[{"node": "Shape", "type": "main", "index": 0}]]}
 }}
```

The `httpRequest` node puts a parsed JSON body under `json.json`.

## Lifecycle

1. `workflow_validate {"name", "nodes", "connections"}` (or `m9m validate wf.json --check-nodes`). Fix every error before going on.
2. `workflow_create {"name", "nodes", "connections", "tags": [...]}` and record the returned `workflowId`.
3. Test it once with `execution_run {"workflowId", "inputData": [{"price": 20, "quantity": 4, "name": "Widget"}]}`. See `m9m-execution-ops`.
4. `workflow_update {"id", "nodes", "connections"}` sends the full node list, not a diff.
5. `workflow_activate {"id"}` only for trigger workflows (`webhook`, `cron`) that should run on their own.

To try a file locally without saving it, run `m9m exec wf.json --input '{"price":20,"quantity":4}' --pretty`.

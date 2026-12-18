---
name: m9m-debug-reliability
description: Diagnose and fix a failed or slow m9m execution. Find the failing node, read its input and output, fix the workflow, and re-run. Use when an execution (including a freshly imported n8n workflow) has status failed, returns wrong or empty data, hangs, or got slower. Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m Debug and Reliability

## Triage loop

1. **Find the failure.**
   `execution_get {"executionId"}` returns the status, the error message and the failing node.
   Without an id, use `execution_list {"workflowId", "status": "failed"}` and take the newest.
2. **Read the logs.**
   `execution_logs_get {"executionId", "level": "detailed"}`. The levels are `summary`, `detailed` (node inputs and outputs) and `verbose` (adds expression evaluations). Add `"nodeFilter": "Node Name"` to narrow it down.
3. **Inspect data at the boundary.**
   `execution_node_output_get {"executionId", "nodeName": "Calculate Total"}` for the last good node *and* the failing one.
4. **Check the definition.**
   `workflow_get {"id"}`, then `workflow_validate` on the definition.
5. **Fix, re-validate, `workflow_update`, then `execution_retry {"executionId"}`.** Confirm the new execution reaches `completed`.
6. **Timeline and history.**
   `execution_event_list {"workflowId", "eventType": "execution.failed", "since": "2026-12-01T00:00:00Z"}` shows how often it fails.
   `traces_query` returns span timings when tracing is on (`m9m mcp --trace`).

Locally: `m9m exec wf.json --debug --input @in.json` prints step-by-step output, and `M9M_LOG_LEVEL=debug` turns on engine logs.

## Common failures, and their fixes

| Symptom | Cause | Fix |
|---|---|---|
| `failed to evaluate expression '{{ $json.total }}'` | The field is missing upstream, or a typo. | Check the upstream node output. Use `{{ $json.a ?? 0 }}`. |
| Filter / IF drops every item | `leftValue: "total"` is a literal string, not a lookup. | Use `"leftValue": "$json.total"`. |
| `filter` / `if` with `greaterThan` drops items whose total looks right | The computed value is an integer (int64). These nodes only compare floats (a known engine gap). | Use `switch` (`operation: greater`) or a `code` node. |
| Code node outputs `{"json": {...}}` items, or `x of undefined` | m9m's Code node works on plain JSON, not `{json}` wrappers. | Read `r.field`, not `r.json.field`, and return plain objects. |
| Downstream node never runs | The `connections` key uses the node id, or a renamed node name. | Connection keys and targets must be exact node **names**. |
| Switch routes everything to one branch | Rule order: rule *i* goes to `main[i]`. | Reorder the rules or outputs. Set `fallbackToLast`. |
| `unknown node type` | Not registered, or a plugin is not loaded. | `node_search`. Check `plugin_list`. The type is `n8n-nodes-base.<name>`. |
| httpRequest blocked | Internal or private IP (SSRF guard). | Set `"allowInternalRequests": true` only for trusted hosts. |
| Data is at `$json.json.x` | httpRequest outputs `{statusCode, headers, body, json}`. | Reference `$json.json.field`, or reshape with `set`. |
| CLI node killed | Timeout or memory limit. | Raise `timeout` or `maxMemoryMB` (see `m9m-cli-agent-orchestrator`). |

## Example: fix an empty filter

Failing node (from `workflow_get`):

```json
{"name": "Only Paid", "type": "n8n-nodes-base.filter",
 "parameters": {"conditions": [{"leftValue": "status", "operator": "equals", "rightValue": "paid"}]}}
```

`execution_node_output_get` on "Start" shows `{"status": "paid", ...}`, but "Only Paid" outputs `[]`.
The node compares the literal string `"status"` with `"paid"`. Change it to `"leftValue": "$json.status"`, then
run `workflow_update` and `execution_retry`.

## Hardening

- Set `"continueOnFail": true` on a node that may fail without stopping the run, then branch on `{{ $json.error }}` with `if`.
- Add a separate workflow that starts with `n8n-nodes-base.errorTrigger` to alert (Slack or email) when a run fails.
- Use `wait` with retries for rate limits, and `splitInBatches` for large inputs.
- Performance: compare durations in `execution_list`, and use `traces_query` for the slowest spans. Look for N+1 HTTP calls that could be one batched request.

Always report the root cause, the change you made, and the new `executionId` that proves the fix.

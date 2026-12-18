---
name: m9m-execution-ops
description: Run m9m workflows and manage their executions, both synchronous and async: run, wait, poll status, cancel, retry, list. Use when the user wants to execute a workflow, pass input data, check whether a run finished, or stop or re-run one. Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m Execution Ops

Always report the `workflowId` and `executionId` you used.

## Choose a mode

| Expected duration | Tool | Notes |
|---|---|---|
| Under ~30 s (transforms, single HTTP calls) | `execution_run` | Returns the output items directly. |
| Long running (LLM calls, CLI agents, waits, batches) | `execution_run_async` then `execution_wait` | Returns an `executionId` straight away. |
| Ad-hoc file, nothing saved | CLI `m9m exec wf.json` | No workflow record is created. |

## Sync run

```json
execution_run {
  "workflowId": "wf_123",
  "inputData": [{"price": 20, "quantity": 4, "name": "Widget"}]
}
```

`inputData` is a list of plain objects. Each becomes one item (`{"json": {...}}`) fed to the start node.

## Async run

```
execution_run_async {"workflowId": "wf_123", "inputData": [{"repo": "neul-labs/m9m"}]}
  -> {"executionId": "exec_456", "status": "running"}
execution_wait {"executionId": "exec_456", "timeoutMs": 300000, "pollMs": 1000}
  -> status completed | failed | cancelled, plus the output data
```

While a run is in progress, `execution_status_get {"executionId"}` shows the current node and progress.
If `execution_wait` times out, the execution is **still running**. Wait again, or cancel it.

## Inspect, cancel, retry

```
execution_get    {"executionId": "exec_456"}                         # status, error, data
execution_list   {"workflowId": "wf_123", "status": "failed"}        # running|completed|failed|cancelled
execution_cancel {"executionId": "exec_456"}                         # destructive
execution_retry  {"executionId": "exec_456"}                         # new execution, same input
```

`execution_retry` gives a new `executionId`. Track the new one. Retry only after you fix the
cause (see `m9m-debug-reliability`) or when the failure is plainly transient (a timeout or a 5xx).

## CLI equivalents

```bash
m9m run "Order total filter" --input '{"price":20,"quantity":4}'
m9m exec wf.json --input @input.json --pretty       # run a file directly
echo '{"x":1}' | m9m exec wf.json --stdin --quiet    # only the result data
m9m exec wf.json --dry-run                           # validate and show the plan
m9m execution list --workflow wf_123 --limit 10
m9m execution get exec_456 --output json
m9m execution watch
```

`m9m exec` prints `{"success": true, "data": [...], "duration": "...", "nodeCount": N}`.

## Profiles

`m9m mcp` and the CLI resolve the same profile (`--profile`, `M9M_PROFILE`, `NEUL_PROFILE`, then
`current` in `~/.config/neul/credentials.json`, then `local`). `local` runs on the embedded engine,
and `cloud` runs on m9m-cloud. Call `auth_status` if a run "disappears": you may be looking at the other profile.

## Guardrails

- Do not run workflows with side effects (email, Slack, payments, DB writes) only to "test" them. Ask first, or test a copy that has those nodes swapped for `noOp`.
- Do not cancel executions you did not start unless the user asks.

# Migration and deployment preview

`m9m migrate` reads workflow definitions. It never signs in to a source account,
copies its credentials, disables the old workflow, or activates a new one on import.
Use a sanitised n8n JSON export (single workflow, array or `data` page) or
[Classic Zap JSON](https://help.zapier.com/hc/en-us/articles/8496308481933)
(`zaps` array or a single Zap). Zapier restricts JSON export to eligible plans.
An execution history file alone cannot reconstruct a workflow.

## Reproduce the examples

Build the full CLI with `make build`, or use `make build-migrate` and replace
`./m9m migrate` with `./m9m-migrate`. Both use the same code. Run from the repo
root in a shell with UTF-8 redirection (PowerShell 7 or Bash).

```sh
./m9m migrate scan examples/migration/n8n.json
./m9m migrate convert examples/migration/n8n.json --index 1 > lead.json
./m9m migrate verify lead.json --cases examples/migration/cases.json
./m9m migrate convert examples/migration/zapier.json > notification.json
./m9m migrate verify notification.json --cases examples/migration/cases.json
```

Scan reports each workflow's source, steps, issues and, if supported, inactive
package. Select one with the 1-based index. Scan output, packages and cases
can contain sensitive names, literal values and personal data. Remove secrets
before scanning. Keep these files out of Git and logs. There is no automatic
secret detection guarantee.

Use `run lead.json --input event.json` to inspect one JSON object locally.
Capture independent examples of the original trigger's **output** (including a
`body` wrapper if present) and the original final output or outbound request
body. Supply 1–100 `{"input":{...},"expected":{...}}` pairs in a JSON array.
Verify compares complete objects, outputs 1-based failing case numbers and
exits nonzero for a mismatch. A match only covers the examples provided.
The engine registers Start, NoOp and a scalar field mapper for this path.
It cannot evaluate imported JavaScript, contact the original endpoint or
perform external actions. No request responses are compared.

## Supported operations

| Source | Conversion |
| --- | --- |
| n8n | Manual Trigger, Start, plain POST Webhook, NoOp, manual Set / Edit Fields (legacy values or assignments), final JSON HTTP POST with body fields, final plain Slack channel post |
| Classic Zap | `WebHookAPI` Catch Hook, final JSON POST or `SlackAPI` plain channel message using parent IDs |
| Fields | Scalar literals and whole-field dotted references such as `={{ $json.body.name }}` or `{{1__body__name}}`. Use simple field names. Values retain JSON types; no implicit coercion. |

Limits: 8 MiB requests, 1,000 workflows per export, 128 nodes per workflow,
128 fields per mapper, one input item. Use exact JSON numbers within JavaScript's
safe integer range. Check source defaults, field types and versions manually.
These are conservative mappings tested on synthetic exports. Unrecognised
operations, code, subworkflows, branching and nontrivial trigger or delivery
settings require manual work. The full runtime supports more operations than
this migration path. A delivery package represents **payload construction**;
the target binds a replacement JSON endpoint or Slack incoming webhook.

## Stage and cut over

Configure `M9M_PLATFORM_URL` (HTTPS, or `http://127.0.0.1:8787` for local use)
and `M9M_PLATFORM_TOKEN` through the operator environment. Each deployment name
identifies a stable authenticated route. Confirm its destination with the operator.

```sh
./m9m migrate apply lead.json --cases examples/migration/cases.json --slot leads
./m9m migrate status --slot leads
./m9m migrate promote --slot leads --release "$STAGED_ID"
./m9m migrate rollback --slot leads --release "$ACTIVE_ID"
```

Use `staged` from apply and `active` from status for the corresponding IDs.
Apply replays locally, then sends the package and cases to Platform for its own
check. Reapplying the same package to the same slot reuses its release ID.
Promotion is a separate explicit action. To cut over:

1. Confirm test coverage and new bindings. Save the original routing and active ID.
2. Stop or quiesce old triggers, drain pending events and record the last event ID.
3. Promote and route new events to `POST /v1/deployments/leads/run` with JSON,
   a separate invocation bearer token and a unique `Idempotency-Key` per event.
4. Check `status`, reconcile delivery and replay only confirmed missing events.
5. `rollback` restores the previous active route or disables the first release.
   `pause` with the active ID disables the route. To return to the source,
   pause Platform before resuming the old trigger. Neither action undoes sent events.

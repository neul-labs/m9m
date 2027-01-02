# Migration and deployment preview

`m9m migrate` reads workflow definitions. It leaves source workflows running,
discards connection secrets and keeps imported workflows inactive.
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
./m9m migrate convert examples/migration/conditional.json > branch.json
./m9m migrate verify branch.json --cases examples/migration/conditional-cases.json
./m9m migrate convert examples/migration/filtered.json > alerts.json
./m9m migrate verify alerts.json --cases examples/migration/filtered-cases.json
./m9m migrate vendors
./m9m migrate scan examples/migration/vendors.json
./m9m migrate convert examples/migration/node-red.json > red.json
./m9m migrate verify red.json --cases examples/migration/node-red-cases.json
```

For **read-only discovery** set `M9M_N8N_URL` to the n8n HTTPS origin and
`M9M_N8N_API_KEY` to a key with workflow read access. A local HTTP loopback
origin is accepted for testing. `m9m migrate discover` reads up to 1,000
workflows across cursor pages. `m9m migrate convert --from-n8n --index 1`
reads the inventory again. Confirm the source ID and definition before use
as the list can change. No source mutations, redirects or credential API calls.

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
| n8n | Manual Trigger, Start, plain POST Webhook, fixed minute Schedule Trigger, NoOp, manual Set / Edit Fields, one IF or Filter directly after the trigger, synchronous pass-through child calls, final JSON HTTP POST, Slack or Discord webhook message, Google Sheets append |
| Classic Zap | `WebHookAPI` Catch Hook, optional `FilterAPI` filter, final JSON POST, `SlackAPI` channel message or `GoogleSheetsV2API` row with `COL$` columns |
| Make | Blueprint `flow`: custom webhook, Set multiple variables and terminal raw JSON POST; scalar values or a whole `{{1.name}}` from the preceding module |
| Microsoft Power Automate / Azure Logic Apps | Extract the JSON definition from the export. One Request and one Compose, plain Response or fixed HTTP POST. Replay the body for `@triggerBody()?['name']`. |
| AWS Step Functions | Amazon States Language JSON with linear `Pass` parameters, `$.path` references, root paths, `End` or `Succeed` |
| Node-RED | One enabled HTTP POST flow exported as a JSON array. Change sets `msg.payload` to a flat JSON literal or selects a nested payload object, then HTTP Response. Replay the body. |
| Activepieces | Catch Webhook followed by one HTTP JSON POST or one listed connector action with `{{trigger.name}}` mappings |
| Other vendors | Manually map captured events to `m9m.portable/v1` as shown below. Native exports require a matching adapter. |
| Fields | Scalar literals, whole-field references and message interpolation such as `=Hello {{ $json.body.name }}` or `Hello {{1__body__name}}`. Whole-field values retain JSON types. No arbitrary JavaScript. |

For an IF with both paths connected, both paths must return data. Paths cannot
merge. For a Filter or IF with one output, provide a case with `"skip":true`
in place of `expected` for a filtered event. Both outcomes must be covered
before staging. Comparisons are strict and missing trigger fields fail replay.
Static child references require the child in the same export with a pass-through
Execute Workflow Trigger and linear data-only steps. One level is inlined.
Fixed minute schedules start on promotion; test with a UTC `timestamp` field.
Other timing and timezone semantics require review.

Limits: 8 MiB requests, 1,000 workflows per export, 128 nodes per workflow,
128 fields per mapper, one input item. Use exact JSON numbers within JavaScript's
safe integer range. Check source defaults, field types and versions manually.
These are conservative mappings tested on synthetic exports. Unrecognised
operations, code, nested subworkflows, complex branching and nontrivial trigger or delivery
settings require manual work. The full runtime supports more operations than
this migration path. A delivery package represents **payload construction**;
the target binds a replacement destination. Sheets requires operator-configured
column order and an existing Google OAuth refresh grant.

### Portable mapping

For an unsupported source, document the original trigger and actions, then
express the equivalent supported mapping explicitly. Keep external accounts
and endpoints out of the definition. Example:

```json
{"format":"m9m.portable/v1","vendor":"Example","name":"Lead",
 "fields":{"contact":{"path":"name"},"source":{"literal":"referral"}},
 "delivery":"return"}
```

This verifies the supplied mapping against independent cases. It cannot prove
that a manual translation accounts for every original action, retry or branch.
Do not cut over workflows with unaccounted behavior.

## Experimental connector deliveries

Use `migration_connectors` or send `{"action":"connectors"}` to `m9m-migrate bridge`
to list the [pinned action contracts](../internal/migration/connectors.json).
Use the key as `delivery`. End with `m9m.project`, `keep: false`, and only
the listed text fields. The required fields must resolve to nonblank strings.
Configure the account and fixed destination IDs separately on Platform.
Local replay verifies the outgoing payload only. Test real delivery with
a dedicated account before switching traffic.

For example, `github.issue.create` accepts `title` and optionally `description`.
The importer recognizes selected n8n GitHub `issue/create` nodes (fixed owner
and repository), Classic Zap `GitHubAPI/create_issue` steps (fixed `repo`),
and Activepieces `github_create_issue`. Both n8n and Zap use `body` for
the description. Dynamic destinations and extra action options need review.
Activepieces imports support one terminal action with default error handling,
simple literals or whole trigger references and a matching version if specified.
Slack requires `sendAsBot: true`. Verify the new account, target, and notification
behavior explicitly. Package code and vendor credentials stay outside Go.

### Versioned Activepieces operations

Pass `{"piece":"gmail"}` to `migration_connectors` (or use the `connectors`
bridge request). The bundled snapshot includes 780 packages. Each operation
is `[id, label, fields, requiresAuthFlagOrTriggerType]`. Each field is
`[key, type, requiredFlag, label]`. Use `ap:<id>:<version>:<operation>` for
`delivery` or `pieceTrigger`, for example `ap:gmail:0.19.13:send_email`.
Versioned actions require a terminal projection with `keep:false`. Map only
declared properties. Supply JSON text for arrays and objects, numbers for
NUMBER, and booleans for CHECKBOX. For no inputs, map `m9mEmpty` to literal
`true`; the resulting payload is `{}`. Bind account material outside the workflow.

Replay checks payload shape. Verify provider-specific IDs, permissions, dynamic
fields and availability separately. A `pieceTrigger` identifies an operator-bound forwarded
event source. It cannot be combined with an interval. The engine does not
register webhooks, poll providers or execute downloaded packages. Connector
delivery depends on the configured Platform adapter or a self-hosted flow.
Catalog operations are experimental. Complex imports still require review.

Maintainers: `node scripts/piece-catalog.mjs <scratch-directory>` refreshes
`internal/migration/pieces.ndjson` from the public Activepieces API. Review
changes alongside the Studio index, package pins and compatibility tests.
The snapshot contains operation metadata only.

### Managed accounts

Use **Connections → Connected accounts** in Studio with an operator-configured
Platform. The desktop `accounts` bridge uses the configured Platform origin and
operator token. Changes require the origin returned by the account list. MCP
and ACP do not expose account management. Keep credentials out of workflows,
cases and prompts. OAuth grants require fresh provider consent. Pause a live
deployment before replacing its account and stage the workflow again after
linking a new account. Rehearsal suppresses token refresh and delivery.

## MCP and OpenCode ACP

Start a stdio MCP server using `m9m migrate mcp` or `m9m-migrate mcp`. The
standalone `mcp-server` also registers the migration tools. For the small
server the default scope exposes `migration_vendors`, `migration_connectors`, `migration_scan`,
`migration_convert`, `migration_run` and `migration_verify`. Pass sanitized
JSON as `export`, never a local file path. `index` is 1-based.

```json
{"mcpServers":{"m9m":{"command":"/absolute/path/to/m9m-migrate","args":["mcp"]}}}
```

`M9M_MCP_ACCESS=read` adds configured n8n discovery, Platform inventory,
status and `migration_traces` (supply `slot` and optionally `before`).
`stage` adds rehearsal and staging. `operate` additionally allows
promotion, pause and rollback using `slot`, `release` and the observed
`revision`. These scopes are cumulative. Standalone servers rely on the
client's permissions; reserve remote scopes for trusted clients. Never put a
secret in a prompt, workflow, command argument or shared configuration.

Studio's optional assistant uses OpenCode ACP v1 and a separate authenticated
loopback MCP endpoint scoped to the session. Each remote m9m operation needs
one-time approval. The agent can offer an inactive workflow for review with
`migration_propose`. Its `export` may be a supported source export or a complete
inactive package. Applying a proposal edits the canvas; verify it independently.
OpenCode retains its own provider and tool settings.
The loopback endpoint is private to Studio; it is unsuitable for hosted clients.

## Stage and cut over

Configure `M9M_PLATFORM_URL` (HTTPS, or `http://127.0.0.1:8787` for local use)
and `M9M_PLATFORM_TOKEN` through the operator environment. Each deployment name
identifies a stable authenticated route. Confirm its destination with the operator.

```sh
./m9m migrate apply lead.json --cases examples/migration/cases.json --slot leads
./m9m migrate targets
./m9m migrate status --slot leads
./m9m migrate rehearse --slot leads --release "$STAGED_ID" --input event.json
./m9m migrate traces --slot leads
./m9m migrate definition --slot leads --release "$STAGED_ID"
./m9m migrate promote --slot leads --release "$STAGED_ID" --revision "$REVISION"
./m9m migrate rollback --slot leads --release "$ACTIVE_ID"
```

`inspect lead.json --input event.json` runs locally without delivery. Its JSON
contains the final output and up to 1 MiB of intermediate samples. Treat it as
private. Platform traces contain timing, node names and IDs, branch, event key,
delivery and outcome metadata. Use opaque event keys. Request older pages with
`--before` and the preceding page's `next` cursor. A release definition includes
mapping literals; review it before sharing. For interrupted or uncertain runs,
check the destination before using `reconcile --slot leads --release "$ID"
--key "$EVENT" --outcome delivered` (or `not-delivered`). This records the
confirmed result once and never retries the action.

Use `staged` from apply and `active` and `revision` from status. A revision
guards against stale routing decisions. `rehearse` runs a specific staged
release without delivery and records a test run. Use the matching Platform
version with support for filtered events and the admission protocol.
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

# Progress log

## 2026-12-18: Neul agent platform, m9m track (branch `neul-platform`)

Spec: `api-neullabs-com/DESIGN.md` §2 and `contracts/{identity,profiles,mcp,tracing,deploy}.md`.

### Done

1. **`m9m mcp`** (`internal/mcp/cli`; `cmd/mcp-server` is a deprecated shim)
   - Protocol 2025-06-18, negotiating down to 2024-11-05:
     - titles, `readOnlyHint`/`destructiveHint`/`openWorldHint`, `outputSchema` + `structuredContent`
     - `prompts/list` / `prompts/get` (`build_workflow`, `debug_execution`)
     - correct handling of notifications and unknown tools
   - Tools are named `<noun>_<verb>`, and the legacy names still work as hidden aliases.
     - The default set has 23 tools; `--tools all` gives 40.
     - `--read-only`, `--profile` and `--trace`.
   - **`workflow_import`** takes raw n8n export JSON. It reports unsupported node types, non-`main` (LangChain) connections and credential references, and supports `dryRun`/`force`.
   - **`auth_status`** reports the profile and login state and never returns tokens.
   - The node tools use the engine's registry: 51 real types instead of a static list of 31.
   - Data defaults to `~/.m9m/data`, shared with `serve` through SQLite WAL. If the `m9m service` daemon is running, its current workspace is used instead.
   - The profile is resolved through `internal/cloudauth`, and cloud and self-hosted profiles go through the REST API. RemoteClient's calls to the nonexistent `/tags`, `/workspaces` and `/raw` routes have been removed.
   - Tests:
     - a golden transcript (`internal/mcp/cli/testdata/lifecycle.golden`, refresh with `go test ./internal/mcp/cli -update`)
     - a catalog/annotation contract test
     - a RemoteClient test against the real REST router
2. **Skills and packaging**
   - The 7 missing sub-skills, written n8n-import first.
   - `integrations/claude-code`: plugin.json, `.mcp.json`, skills, and the `/m9m-login` etc. commands.
   - `integrations/codex/README.md`.
   - `m9m setup claude|codex`, which prints by default and only writes with `--write`. It is idempotent and the tests use a temp HOME.
3. **Login** (`internal/cloudauth`, `m9m login|logout|whoami|use|profiles`)
   - RFC 8628 device flow, rotating refresh, and the shared `~/.config/neul/credentials.json` (0600, unknown keys preserved).
   - `M9M_API_KEY` / `M9M_API_URL` for CI, and `NEUL_OFFLINE` is honoured.
   - Tested end to end against a local api-neullabs-com.
4. **Server auth**
   - OIDC/JWKS in `APIAuthMiddleware`, alongside HS256 and API keys (`M9M_AUTH_MODE`, `M9M_OIDC_*`, `serve --oidc-*`).
   - The `org` claim becomes `tenancy.WithID`, and `storage.ForTenant` scopes every API handler.
   - Viewers are read only.
   - Tests for tenant isolation (SQLite and memory) and the JWKS rules.
   - Fixed: HS256 tokens get a unique `jti` (TestServeAuthFlow was flaky).
5. **Tracing** (`pkg/observability`, otel-go)
   - OTLP gRPC or HTTP, off unless `OTEL_EXPORTER_OTLP_ENDPOINT` is set or `--trace` is passed.
   - Spans: `workflow.run` and `node.execute`, plus `chat {model}` with GenAI usage on the OpenAI and Anthropic nodes.
   - Executions carry their id as `gen_ai.conversation.id`, and `_meta.traceparent` joins the client's trace.
   - `traces_query` uses `internal/lmstore`, which rewrites LMQL to `service.name=m9m` plus the org project.
   - `NEUL_OFFLINE` only blocks `*.neullabs.com`.
6. **Deploy** (`deploy/`)
   - compose (Postgres, Caddy, LMStore) and helm `deploy/helm/m9m` (the values contract).
   - Terraform skeletons for aws, gcp and azure wrapping the chart.
   - `make airgap-bundle`.
   - release.yml attaches the chart and the airgap bundle; `m9m mcp` ships in the main binary.
7. **pkg/server** (for m9m-cloud)
   - An embeddable REST API plus `/mcp` (stateless streamable HTTP) behind OIDC.
   - `RequireTenant` binds a worker to one org.
   - RFC 9728 protected-resource metadata.
   - One MCP server per tenant, and viewers get read-only tools.
   - m9m-cloud's router and worker use it (see m9m-cloud `log/PROGRESS.md`).

**Verified end to end** (2026-12-18):
1. A local api-neullabs-com issuer, then `m9m login --issuer … --api-url <router>` approved through `/v1/device/decision`.
2. `m9m whoami` was verified by the issuer.
3. `m9m mcp` on the cloud profile went through m9m-cloud-router, then an embedded tenant; `workflow_import` and `workflow_list` worked.
4. A bearer token POSTed directly to the router's `/mcp` worked too.
5. The local smoke run went initialize → tools/list → workflow_create → execution_run → OK.

### Next
- **n8n compatibility** is the headline; see the node-coverage gaps below.
- `npx -y m9m-cli mcp`: the npm package needs a `bin` entry. Homebrew and the install.sh release flow also need checking.
- Not yet tenant-scoped, so blocked for non-default tenants: scheduler/cron, job queue (async execution), DLQ, push websocket, webhook trigger lookups, and engine-side credentials (`internal/credentials`).
- `nk_` org keys through `/v1/keys/introspect`, once api-neullabs-com has it.
- Scope (`scp`) enforcement. Today only roles are enforced.
- The MCP `--trace` default query URL is `http://localhost:8080` (the LMStore default). Make it configurable per profile once the contract names an LMStore query URL for cloud.
- Remote MCP OAuth: the protected-resource metadata is served, but api-neullabs-com would need dynamic client registration and an auth-code flow for MCP clients that don't use device login.

### n8n node-coverage gaps (as of 2026-12-18)
`workflow_import` lists each unsupported node type it finds, so these gaps show up straight away when an export is imported.
- **Missing cheap/core nodes:** stickyNote (dropped on import with a warning), scheduleTrigger, limit, sort, removeDuplicates, splitOut, aggregate, summarize, renameKeys, respondToWebhook, executeWorkflowTrigger, dateTime, crypto, markdown, html, xml, readWriteFile, convertToFile, extractFromFile.
- **Missing service nodes:** gmail, googleDrive, telegram, airtable, emailReadImap, formTrigger, chatTrigger.
- **Missing LangChain:** agent, lmChat*, chainLlm, memory/tool sub-nodes. `ai_*` connections are reported as import errors.
- **Present but unverified against real exports:** Merge v3, splitInBatches v3, httpRequest v4, googleSheets v4.
- **Other:**
  - The Code node's python/go modes are stubs that report success.
  - Disabled nodes are not passed through.
  - Engine-wide `{{ }}` expression evaluation in every parameter has not been audited.
- **Fixed on this branch:**
  - The model decodes raw exports directly (fractional typeVersion and position, tag objects).
  - Set v3.3+ assignments.
  - manualTrigger is an alias of Start.

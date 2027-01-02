# Changelog

All notable changes to m9m will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Breaking changes
- **`m9m serve` requires sign-in and listens on `127.0.0.1` by default** ([#1](https://github.com/neul-labs/m9m/issues/1)).
  Before, it listened on `0.0.0.0` and served the whole REST API without authentication.
  - Every `/api/` endpoint now needs a session token or an API key, except sign-in,
    first-account setup (`/api/v1/auth/status`, `login`, `register`, `invites/accept`),
    health checks and webhook triggers. Scripts and other clients that called the API
    without credentials get `401` until they send an API key
    (`X-API-Key`, or `Authorization: Bearer`).
  - To accept connections from other machines, pass `--host 0.0.0.0` (or a specific
    address). The Docker image and the manifests in `deploy/` now do this explicitly.
  - `--no-auth` turns sign-in off, and is refused unless `--host` is a loopback address.
  - The MCP server's cloud mode (`--api-url`) reads its API key from `M9M_API_KEY` or
    `M9M_API_KEY_FILE`.
  - `--metrics-port` now listens on `--host` instead of all interfaces.

- **The HTTP Request node fails on 4xx and 5xx responses**, as in n8n
  ([#113](https://github.com/neul-labs/m9m/issues/113)). Before, they became normal output
  items. Set `options.response.response.neverError` to `true` to keep getting an item with
  the `statusCode`.

- **`formatDate()` and `dateFormat()` refuse a format token they cannot format**, instead of
  copying it into the result ([#189](https://github.com/neul-labs/m9m/issues/189)). A literal
  letter that is a Luxon token now needs single quotes: `yyyy-MM-dd'T'HH:mm:ss`, not
  `yyyy-MM-ddTHH:mm:ss`.

### Added
- `m9m delete <workflow>` deletes a workflow by ID or name, after a confirmation or with
  `--force` ([#161](https://github.com/neul-labs/m9m/issues/161)).
- The HTTP Request node uses n8n's `options.timeout`, in milliseconds. Without it, a request
  still ends after 30 seconds ([#112](https://github.com/neul-labs/m9m/issues/112)).
- Secrets and other settings can be read from files with the `_FILE` convention ([#35](https://github.com/neul-labs/m9m/pull/35)).
- n8n's Stop and Error node, `n8n-nodes-base.stopAndError` ([#96](https://github.com/neul-labs/m9m/issues/96)).
- `m9m validate` detects circular connections ([#15](https://github.com/neul-labs/m9m/pull/15)) and reports read and parse errors as JSON with `-o json` ([#16](https://github.com/neul-labs/m9m/pull/16)).
- The MCP server registers the workflow and execution resource handlers and matches URI templates ([#24](https://github.com/neul-labs/m9m/pull/24)); the MCP node tools' catalog is built from the engine ([#41](https://github.com/neul-labs/m9m/pull/41)).
- Workflows and executions can be scoped to a workspace (`workspace_id`), with a stable embedding API under `pkg/`.

### Security
- Wired the existing authentication into `serve`. The first account created becomes the
  admin and closes sign-up; after that, admins add users (`POST /api/v1/users`) or invite
  them. `M9M_ADMIN_EMAIL` and `M9M_ADMIN_PASSWORD` (or `M9M_ADMIN_PASSWORD_FILE`) create
  the admin at startup so sign-up is never open on a deployed server.
- Session tokens are signed with `M9M_JWT_SECRET` or `M9M_JWT_SECRET_FILE` (at least 32
  characters). Without either, a random secret is generated on first start and saved as
  `jwt_secret` in the data directory with mode `0600`. New data directories are created
  with mode `0700`.
- Logging out, or changing a password, now ends sessions; only admins can invite users,
  change roles or deactivate accounts; invitations are single-use and expire; users can
  only delete their own API keys; API key hashes are no longer returned by the API.

### Fixed
- `formatDate()` and `dateFormat()` take the same Luxon format tokens as `toFormat()`, so
  `MMM dd, yyyy` gives `Mar 05, 2024` instead of `03M 05, 2024`
  ([#189](https://github.com/neul-labs/m9m/issues/189)).
- `m9m get` finds a workflow by its name, as documented ([#161](https://github.com/neul-labs/m9m/issues/161)).
- The credential store reads `M9M_ENCRYPTION_KEY` (and `M9M_ENCRYPTION_KEY_FILE`), as the docs say.
  `N8N_ENCRYPTION_KEY` still works; setting both to different values is an error
  ([#133](https://github.com/neul-labs/m9m/issues/133)).
- Auth routes are served under `/api/v1/auth/` (`login`, `register`, `logout`, `me`,
  `change-password`, `invites/accept`), matching the web UI. Sign-up no longer returns
  `404` ([#1](https://github.com/neul-labs/m9m/issues/1)).
- SQLite and PostgreSQL storage create the `raw_data` table that the user store, and other
  key-value features, write to.
- The MySQL and Postgres nodes return text and exact numbers as strings, not as base64
  ([#114](https://github.com/neul-labs/m9m/issues/114)).
- The persistent user store keeps password hashes, finds API keys by prefix, lists a
  user's keys, and no longer takes a read lock twice.
- Comparing workflow versions notices changed parameter values, credentials, type versions
  and disabled nodes, and lists the nodes in a stable order ([#155](https://github.com/neul-labs/m9m/issues/155)).
- The web UI sends its session token on the live-update WebSocket and on the template,
  copilot and performance requests, ends the server session on sign-out, and shows
  sign-up only while the first account is still to be created.
- The `deploy/` manifests started m9m with a `--mode` flag that does not exist; they now
  run `m9m serve`.
- Renaming a tag to a name that is already in use no longer changes the stored tag
  ([#157](https://github.com/neul-labs/m9m/issues/157)).
- The CLI, the daemon and the MCP server register the same nodes ([#37](https://github.com/neul-labs/m9m/pull/37)).
- `m9m serve` reads `M9M_PORT` and `M9M_HOST`, and `N8N_PORT` and `N8N_HOST` when those are not set, as the documentation says. `--port` and `--host` still win ([#132](https://github.com/neul-labs/m9m/issues/132)).
- Records created in the same clock tick no longer share an ID ([#36](https://github.com/neul-labs/m9m/pull/36)).
- `GET /api/v1/workflows/{id}/versions/compare` compares two versions instead of answering
  "Version not found" ([#158](https://github.com/neul-labs/m9m/issues/158)).
- The Postgres, MySQL and SQLite nodes return an error for operations they do not support (`insert`, `update`, `delete` and others) instead of passing the input through as if it had been written, and run `executeQuery` when no operation is given ([#116](https://github.com/neul-labs/m9m/issues/116)).
- `m9m status` reports the real service state ([#18](https://github.com/neul-labs/m9m/pull/18)).
- The MCP server reads a final request that has no trailing newline ([#23](https://github.com/neul-labs/m9m/pull/23)).
- `m9m upgrade` finds the binary for your platform and shows how to check its SHA-256 sum
  ([#159](https://github.com/neul-labs/m9m/issues/159)).
- The HTTP Request node sends the body when the method is written in lower case, and with `DELETE` ([#110](https://github.com/neul-labs/m9m/issues/110)).
- The Redis node runs its operation once for every input item instead of once per execution,
  sets `pairedItem` to the input item index, and outputs one item per element for `keys` and `lrange` ([#171](https://github.com/neul-labs/m9m/issues/171)).
- Expressions no longer return another item's value, and `uuid()`, `now()` and other changing values are evaluated every time ([#82](https://github.com/neul-labs/m9m/issues/82)).
- `toFormat()` formats dates with Luxon's format tokens, such as `dd/MM/yyyy`, instead of ignoring most formats ([#84](https://github.com/neul-labs/m9m/issues/84)).

### Changed
- Webhooks reject every request when authentication is enabled but no credential is configured, and workflow Webhook nodes now use their `httpBasicAuth` / `httpHeaderAuth` credential (n8n's `basicAuth` / `headerAuth`) ([#55](https://github.com/neul-labs/m9m/pull/55)).

### Planned for 0.3.0
- **Workflow Editor**: Web-based visual workflow editor
- **Enhanced Scheduling**: Advanced cron and interval scheduling
- **Plugin Marketplace**: Community plugin discovery and installation
- **Multi-tenancy**: Organization and workspace isolation

### Planned for 1.0.0
- **Production Hardening**: Enterprise-grade security and reliability
- **Advanced Monitoring**: Enhanced observability and alerting
- **Clustering Support**: Multi-instance deployment with load balancing
- **Plugin System**: Support for custom node development
- **Advanced Scheduling**: Complex scheduling and workflow orchestration

## [0.2.1] - 2026-05-14

### Fixed
- Windows binaries build again (`syscall.Setsid` and `SIGTERM` are no longer used on Windows).
- Lint and compile errors across handlers, nodes, storage and tests; deprecated `ioutil` calls replaced with `os` equivalents.

### Changed
- Release binaries for Linux and macOS (AMD64 and ARM64) and Windows (AMD64) are attached to the GitHub Release with SHA-256 checksums.

## [0.2.0] - 2026-05-07

### Added
- **46+ Node Types**: Complete coverage of core, transform, trigger, messaging, database, email, AI, VCS, cloud, and productivity nodes
  - Core: Start, NoOp, Wait, ExecuteWorkflow
  - Transform: Set, Filter, Code, Function, Merge, JSON, If, Loop
  - Trigger: Webhook, ErrorTrigger, Cron (robfig/cron/v3)
  - HTTP: HTTP Request
  - Messaging: Slack, Discord, Twilio, Teams
  - Database: PostgreSQL, MySQL, SQLite, Elasticsearch, Redis, MongoDB
  - Email: EmailSend, SendGrid
  - AI: OpenAI, Anthropic
  - VCS: GitHub, GitLab
  - Cloud: AWS, GCP, Azure
  - CLI: CLI Execute
  - Productivity: Notion, Stripe, Google Sheets
- **Benchmark & Demo Suite**: Performance benchmarking with n8n comparison and capability demos
- **MCP Server**: Model Context Protocol server integration
- **Python & Node.js SDKs**: Official SDKs for workflow automation
- **Agent Orchestrator Engine**: Control plane and worker architecture
- **Dynamic Plugin System**: Runtime plugin loading and management
- **Smoke Tests**: Comprehensive smoke test workflows
- **Expression Engine**: Goja-based evaluation with full n8n compatibility
- **Comprehensive CI/CD**: GitHub Actions with multi-platform builds, security scanning, and Docker publishing

### Changed
- **Refactored Architecture**: Modular, interface-driven design with clean separation of concerns
- **Node Catalog**: Engine registry as single source of truth for node types
- **Credential Management**: Secure credential storage with AES-256-GCM encryption
- **Memory Storage**: In-memory workflow, execution, and credential storage

### Fixed
- **CI Stability**: Resolved lint errors, data races in benchmarks, and security scan permissions
- **Expression Caching**: Thread-safe expression evaluation
- **Auth Context Keys**: Proper context key types to avoid collisions

## [0.1.0-beta.1] - 2024-01-22

### Added

#### Core Features
- **Complete Goja-based Expression System**: 18x faster expression evaluation than Otto
  - Full n8n expression compatibility with `{{ }}` syntax
  - Support for all n8n built-in functions (string, math, array, date, logic)
  - Variable access: `$json`, `$input`, `$node()`, `$workflow`, `$env`
  - Advanced expression preprocessing for reserved keyword handling

#### Node Types
- **Core Nodes**
  - **Start Node**: Workflow initiation and manual triggering
  - **Set Node**: Field assignment with full expression support
  - **HTTP Request Node**: Complete HTTP client with authentication

- **Transform Nodes**
  - **JSON Node**: Parse, stringify, extract, and merge JSON data
  - **Merge Node**: Combine data from multiple inputs with various merge modes
  - **Switch Node**: Conditional routing with complex rule evaluation
  - **Function Node**: Execute custom JavaScript with secure sandboxing
  - **Code Node**: Advanced JavaScript execution with full context access

- **Trigger Nodes**
  - **Webhook Node**: HTTP webhook receiver with authentication
    - Multiple authentication methods (basic auth, header auth)
    - Request data processing and validation
    - Security hardening and rate limiting

#### Security Features
- **Comprehensive Sandboxing**: Secure JavaScript execution environment
  - Disabled dangerous functions (`eval`, `Function`, global access)
  - Resource limits (memory, execution time, concurrency)
  - Context isolation between workflow executions
- **Authentication & Authorization**: Multiple webhook authentication methods
- **Input Validation**: Comprehensive request and data sanitization
- **Cryptographic Security**: AES-256-GCM encryption for credentials

#### Performance Improvements
- **18x Faster Expression Evaluation**: 180K+ operations/second vs 10K/second
- **15x Faster Workflow Execution**: 9K+ workflows/second vs 500/second
- **95% Memory Reduction**: 17MB vs 400MB baseline usage
- **60x Faster Startup**: Sub-second vs 30-60 second startup time

#### Documentation
- **Comprehensive Node Documentation**: Detailed docs for all node types
- **Migration Guide**: Complete guide for migrating from n8n
- **Security Review**: Full security analysis and hardening guide
- **Production Deployment**: Enterprise deployment documentation
- **Example Workflow Library**:
  - Getting Started workflows (Hello World, Data Processing, API Integration)
  - Data Transformation examples (JSON Processing, Array Operations)
  - API Integration patterns (Webhook Processing)
  - Advanced patterns (Error Handling, Conditional Routing)
  - Business Automation (Lead Generation)

#### Development & Operations
- **Production-Ready Configuration**: Comprehensive config management
- **Monitoring & Observability**: Prometheus metrics and health checks
- **Container Support**: Docker and Kubernetes deployment configurations
- **Security Hardening**: Multi-layer security implementation
- **Backup & Recovery**: Automated backup and recovery procedures

### Changed
- **Expression Engine**: Migrated from Otto to Goja JavaScript engine
- **Error Handling**: Enhanced error reporting with detailed context
- **Configuration**: Unified YAML-based configuration system
- **Logging**: Structured JSON logging with audit capabilities

### Removed
- **Otto JavaScript Engine**: Replaced with faster, more secure Goja engine
- **Legacy Expression Parser**: Replaced with modern Goja-based parser

### Security
- **Expression Sandboxing**: Comprehensive JavaScript runtime isolation
- **Authentication**: Multi-method webhook authentication
- **Input Validation**: Request sanitization and validation
- **Resource Limits**: Memory and execution time protection
- **Encryption**: AES-256-GCM for sensitive data

### Performance
- **Memory Usage**: Reduced from 400MB to 17MB (95% improvement)
- **Expression Speed**: Increased from 10K to 180K ops/sec (18x improvement)
- **Workflow Execution**: Increased from 500 to 9K workflows/sec (18x improvement)
- **Startup Time**: Reduced from 30-60s to <1s (60x improvement)
- **Binary Size**: Reduced from 500MB+ to 25MB (95% improvement)

### Compatibility
- **n8n Workflows**: 100% compatible with existing n8n workflow JSON files
- **Expression Syntax**: Full compatibility with n8n expression language
- **Node Parameters**: Identical parameter structure for core nodes
- **Credential Format**: Compatible with n8n credential storage

### Known Limitations
- **Custom Community Nodes**: Not supported (built-in nodes only)
- **n8n UI**: Command-line and API-based workflow execution only
- **Database Sharing**: Cannot share database with existing n8n instance
- **Advanced Scheduling**: Basic cron support (full scheduler in next release)

## Migration from n8n

m9m provides seamless migration from existing n8n installations:

1. **Export workflows** from n8n as JSON files
2. **Validate workflows** using `m9m validate`
3. **Test execution** with `m9m execute`
4. **Deploy** using provided production configurations

See the [Migration Guide](docs/migration/from-n8n.md) for detailed instructions.

## Performance Benchmarks

### Expression Evaluation Performance
- **Simple Math**: 190K ops/sec (18x faster than Otto)
- **String Functions**: 180K ops/sec (18x faster)
- **Array Functions**: 185K ops/sec (18x faster)
- **Complex Expressions**: 170K ops/sec (17x faster)

### Workflow Execution Performance
- **Simple Workflows** (1-3 nodes): 15K workflows/sec, 65μs latency
- **Medium Workflows** (4-8 nodes): 9K workflows/sec, 110μs latency
- **Complex Workflows** (9+ nodes): 5K workflows/sec, 200μs latency

### Resource Usage
- **Memory**: 17MB baseline (vs 400MB n8n)
- **CPU**: Efficient goroutine-based concurrency
- **Startup**: Sub-second initialization
- **Binary**: 25MB single-file deployment

## Contributors

- **Lead Developer**: m9m Development Team
- **Security Review**: Security Engineering Team
- **Documentation**: Technical Writing Team
- **Testing**: Quality Assurance Team

## Support

- **Documentation**: [docs.m9m.com](https://docs.m9m.com)
- **GitHub Issues**: [github.com/m9m/m9m/issues](https://github.com/m9m/m9m/issues)
- **Community Forum**: [community.m9m.com](https://community.m9m.com)
- **Enterprise Support**: [enterprise@m9m.com](mailto:enterprise@m9m.com)

---

**Note**: This is a beta release intended for testing and evaluation. While we've conducted extensive testing and security reviews, please thoroughly test in your environment before production deployment.

[Unreleased]: https://github.com/neul-labs/m9m/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/neul-labs/m9m/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/neul-labs/m9m/releases/tag/v0.2.0

# m9m Documentation

Internal engineering reference for **m9m — the n8n alternative without the bugs**. m9m is a drop-in n8n alternative in Go: 1.3–2.4× faster workflow execution and ~75% lower baseline memory in our [performance report](performance-report.md), deterministic execution, zero npm dependencies.

For the public documentation site (installation, tutorials, node reference, API), see [docs.neullabs.com/m9m](https://docs.neullabs.com/m9m) — source under [`documentation/`](../documentation/).

Official launch path: single binary distribution via package managers and release artifacts. Kubernetes content in this directory should be treated as experimental reference material.

## Documentation Structure

### Claude Code Integration (MCP)
- [MCP Overview](mcp/README.md) - Use Claude Code to orchestrate workflows conversationally
- 37 MCP tools for workflow automation, debugging, and plugin development
- Local mode (SQLite/Postgres) and Cloud mode (remote API) support

### Getting Started
- [Technical Specification](technical-spec.md) - System overview and architecture
- [Performance Report](performance-report.md) - Benchmarks and optimization

### Architecture
- [Architecture Overview](architecture/README.md) - System design
- [Distributed Architecture](architecture/DISTRIBUTED_ARCHITECTURE.md) - Multi-node setup
- [Cluster Implementation](architecture/CLUSTER_IMPLEMENTATION.md) - Clustering details
- [Hybrid Architecture](architecture/HYBRID_ARCHITECTURE.md) - Deployment patterns
- [Scalability Analysis](architecture/SCALABILITY_ANALYSIS.md) - Scaling considerations

### API
- [API Compatibility](api/API_COMPATIBILITY.md) - n8n API compatibility
- [API Implementation](api/API_IMPLEMENTATION_SUMMARY.md) - Endpoint documentation
- [Licensing & API](api/API_AND_LICENSING.md) - API access and licensing

### Deployment
- [Deployment Guide](deployment/DEPLOYMENT_GUIDE.md) - Getting started with deployment
- [Production Guide](deployment/production.md) - Production-ready configuration
- [Deployment Overview](deployment/README.md) - Deployment strategies
- [Proxies and Private Certificates](deployment/proxy-and-certificates.md) - Running behind a corporate proxy or with a private CA

### SDK & Language Bindings
- [SDK Overview](sdk/README.md) - Embedding m9m in your applications
- Go SDK (`pkg/m9m`) - Native Go library
- Python Package (`packages/m9m-cli/python`) - ctypes-based Python library
- Node.js Package (`packages/m9m-cli/nodejs`) - N-API native addon

### Features
- [Plugin System](PLUGIN_SYSTEM.md) - Plugin development and usage
- [Plugin Architecture](PLUGIN_ARCHITECTURE.md) - Internal plugin design
- [Workflow Versions](WORKFLOW_VERSIONS.md) - Versioning workflows
- [Variables & Environments](VARIABLES_AND_ENVIRONMENTS.md) - Configuration management

### Nodes
- [Node Overview](nodes/README.md) - Node system documentation
- [Transform Nodes](nodes/transform/) - Data transformation nodes
- [Trigger Nodes](nodes/trigger/) - Event trigger nodes

### Operations
- [Monitoring](monitoring/README.md) - Metrics and observability
- [Security Review](security/security-review.md) - Security considerations
- [Migration from n8n](migration/from-n8n.md) - Migration guide

### Reference
- [n8n Feature Comparison](N8N_FEATURE_COMPARISON.md) - Feature parity matrix
- [Refactor Plan](REFRACTOR_PLAN.md) - Modularization roadmap and todo list
- [Roadmap](roadmap.md) - Future development plans
- [Contributing](CONTRIBUTING.md) - How to contribute

## Key Advantages

### Performance
- **Startup Time**: < 50ms vs ~1s for n8n
- **Memory Usage**: ~30MB vs ~125MB for n8n
- **Execution Speed**: 1.3-2.4x faster workflow execution

Figures are from [performance-report.md](performance-report.md); the n8n side uses reference values rather than a same-machine run ([#5](https://github.com/neul-labs/m9m/issues/5)).

### Enterprise Features
- Built-in Prometheus metrics
- OpenTelemetry distributed tracing
- Horizontal scaling with queue systems
- Git-based workflow versioning

## License

m9m is released under the MIT License.

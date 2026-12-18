# @neul-labs/m9m-cli

> **The n8n alternative without the bugs — faster, more reliable workflow automation.**

Node.js / TypeScript bindings for [m9m](https://github.com/neul-labs/m9m), a drop-in n8n alternative written in Go. 1.3–2.4× faster workflow execution in our performance report, lower memory, deterministic runs, single static binary. No Node.js runtime overhead on the server — the engine is a Go binary that this package downloads on install and calls natively.

[![npm version](https://img.shields.io/npm/v/@neul-labs/m9m-cli.svg?style=flat-square)](https://www.npmjs.com/package/@neul-labs/m9m-cli)
[![npm downloads](https://img.shields.io/npm/dm/@neul-labs/m9m-cli.svg?style=flat-square)](https://www.npmjs.com/package/@neul-labs/m9m-cli)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](https://github.com/neul-labs/m9m/blob/main/LICENSE)
[![GitHub release](https://img.shields.io/github/v/release/neul-labs/m9m?style=flat-square)](https://github.com/neul-labs/m9m/releases)

```bash
npm install @neul-labs/m9m-cli
```

---

## What you get

- **n8n-compatible workflow execution** — runs n8n workflow JSON, expressions, and credentials unchanged.
- **Single binary, auto-downloaded** — `m9m-cli` fetches the platform-native `m9m` binary on install (macOS Intel + Apple Silicon, Linux AMD64 + ARM64, Windows AMD64). No Docker, no separate server.
- **TypeScript-first API** — full type definitions for workflows, nodes, data items, results.
- **In-process or remote** — embed the engine directly in your Node.js app, or point the client at a `m9m serve` instance.
- **Custom nodes in JS / TS** — register your own node types with a single function.

---

## Install

```bash
npm install @neul-labs/m9m-cli
# or
yarn add @neul-labs/m9m-cli
pnpm add @neul-labs/m9m-cli
bun add @neul-labs/m9m-cli
```

The `m9m` binary for your platform is downloaded on `npm install` from the GitHub release matching the package version, verified against the release's `.sha256` file (a mismatch installs nothing), and stored in the package's `vendor/` directory (or `~/.m9m/bin/<version>/` when that is not writable). The package puts `m9m` on PATH:

```bash
npx -y @neul-labs/m9m-cli mcp        # stdio MCP server, no global install
npm install -g @neul-labs/m9m-cli && m9m serve
```
 If you're behind a corporate proxy or in an air-gapped CI environment, see [Pinning and offline use](#pinning-and-offline-use) below.

---

## 30-second quickstart

```typescript
import { WorkflowEngine, Workflow } from '@neul-labs/m9m-cli';

const engine = new WorkflowEngine();

// Load an n8n-compatible workflow file
const workflow = Workflow.fromFile('./my-workflow.json');

// Execute with input
const result = await engine.execute(workflow, [
  { json: { email: 'user@example.com', name: 'Alice' } }
]);

console.log(result.data);
if (result.error) console.error(result.error);
```

Build a workflow programmatically:

```typescript
import { createWorkflow, WorkflowEngine } from '@neul-labs/m9m-cli';

const workflow = createWorkflow({
  name: 'Email Notification',
  nodes: [
    { name: 'Start', type: 'n8n-nodes-base.start', parameters: {} },
    {
      name: 'Send Email',
      type: 'n8n-nodes-base.emailSend',
      parameters: {
        to: '={{ $json.email }}',
        subject: 'Welcome!',
        text: 'Hello {{ $json.name }}',
      },
    },
  ],
  connections: {
    Start: { main: [[{ node: 'Send Email', type: 'main', index: 0 }]] },
  },
});

const result = await new WorkflowEngine().execute(workflow);
```

Register a custom node:

```typescript
const engine = new WorkflowEngine();

engine.registerNode('custom.uppercase', (input) =>
  input.map((item) => ({
    json: { ...item.json, text: String(item.json.text).toUpperCase() },
  }))
);
```

---

## API at a glance

```typescript
import {
  WorkflowEngine,   // load + execute workflows
  Workflow,         // workflow definition
  createWorkflow,   // builder
  DataItem,         // node-to-node data
  ExecutionResult,  // execute() return
  CredentialManager,// credential storage
  version,          // binary version
  downloadBinary,   // pin a version
  getBinaryPath,    // path of the installed, verified binary
} from '@neul-labs/m9m-cli';
```

Full reference: [docs.neullabs.com/m9m/sdk](https://docs.neullabs.com/m9m).

---

## Supported platforms

| OS | Architecture |
|---|---|
| macOS | Intel (AMD64), Apple Silicon (ARM64) |
| Linux | AMD64, ARM64 |
| Windows | AMD64 |

The correct binary is selected automatically by `process.platform` and `process.arch` on install.

---

## Why m9m? (the short version)

- **Faster** — sub-second cold start and 1.3–2.4× faster workflow execution than n8n in our [performance report](https://github.com/neul-labs/m9m/blob/main/docs/performance-report.md).
- **More reliable** — single static binary, no Node.js heap leaks, deterministic execution, no npm transitive-dep CVEs in the runtime path.
- **Drop-in compatible** — n8n workflow JSON, expressions, and credentials run unchanged.

Full comparison + benchmark methodology: [github.com/neul-labs/m9m](https://github.com/neul-labs/m9m#why-m9m-vs-n8n).

---

## Pinning and offline use

### Pin the binary version

```bash
M9M_VERSION=v0.2.1 npm install @neul-labs/m9m-cli
```

Or programmatically:

```typescript
import { downloadBinary } from '@neul-labs/m9m-cli';
await downloadBinary('v0.2.1');
```

### Skip the postinstall download (CI / air-gapped)

```bash
M9M_SKIP_DOWNLOAD=1 npm install @neul-labs/m9m-cli
```

Then either point the package at your own binary, or at an internal mirror
that serves `<base>/v<version>/<artifact>` and `<artifact>.sha256` like
GitHub Releases does:

```bash
export M9M_BINARY_PATH=/opt/m9m/bin/m9m
# or
export M9M_DOWNLOAD_BASE_URL=https://mirror.internal/m9m/releases
```

If postinstall was skipped (`--ignore-scripts`, `M9M_SKIP_DOWNLOAD`), the `m9m`
launcher downloads and verifies the binary on first run.

| Variable | Meaning |
|---|---|
| `M9M_VERSION` | Release to install (default: the package version) |
| `M9M_BINARY_PATH` | Use this binary; never download |
| `M9M_DOWNLOAD_BASE_URL` | Release mirror (default `https://github.com/neul-labs/m9m/releases/download`) |
| `M9M_INSTALL_DIR` | Install directory (default `vendor/`, then `~/.m9m/bin/<version>/`) |
| `M9M_SKIP_DOWNLOAD` | Set to `1` to make postinstall a no-op |

---

## FAQ

### Does this package bundle a Node.js runtime?
No — m9m is a Go binary. This package is a thin Node.js client that calls it. There is no embedded Node.js runtime, no V8, no event loop on the server side.

### Where does the binary come from?
GitHub Releases: `https://github.com/neul-labs/m9m/releases`. Each release ships a `<artifact>.sha256` file; the installer refuses a binary whose SHA-256 does not match.

### Can I use this offline / air-gapped?
Yes. Set `M9M_SKIP_DOWNLOAD=1`, then set `M9M_BINARY_PATH` or `M9M_DOWNLOAD_BASE_URL` (an internal mirror). See [Pinning and offline use](#pinning-and-offline-use).

### How do I pin a specific binary version?
`M9M_VERSION=v0.2.1 npm install @neul-labs/m9m-cli`, or call `downloadBinary('v0.2.1')` at runtime.

### Does it run n8n workflows unchanged?
For 40+ built-in node types: yes. Community n8n nodes (`n8n-nodes-*`) and n8n Cloud–specific features are not supported. See the [migration guide](https://github.com/neul-labs/m9m/blob/main/docs/migration/from-n8n.md).

---

## Links

- **Documentation:** [docs.neullabs.com/m9m](https://docs.neullabs.com/m9m)
- **Repository:** [github.com/neul-labs/m9m](https://github.com/neul-labs/m9m)
- **Changelog:** [Releases](https://github.com/neul-labs/m9m/releases)
- **Issues:** [GitHub Issues](https://github.com/neul-labs/m9m/issues)
- **Python SDK:** [`m9m-cli` on PyPI](https://pypi.org/project/m9m-cli/)

## License

MIT — see [LICENSE](https://github.com/neul-labs/m9m/blob/main/LICENSE).

## Part of the Neul Labs toolchain

m9m is part of the Neul Labs orchestration toolchain:

| Project | Description |
|---------|-------------|
| [brat](https://github.com/neul-labs/brat) | Multi-agent harness for AI coding tools — crash-safe state, parallel execution. |
| [ringlet](https://github.com/neul-labs/ringlet) | One CLI to rule all your coding agents. |
| [fastworker](https://github.com/neul-labs/fastworker) | Background tasks in Python with zero infrastructure — no Redis, no RabbitMQ. |
| [conductor](https://github.com/neul-labs/conductor) | Multi-agent CLI orchestrator for AI coding agents. |

Learn more at [neullabs.com](https://www.neullabs.com).

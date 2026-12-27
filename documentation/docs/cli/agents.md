---
title: "Agent and Showcase Commands"
description: "Executing workflows directly for agents, plus compare, benchmark and demo commands."
---

# Agent and Showcase Commands

## `m9m exec`

Execute a workflow file directly without a running server. Built for agents and scripts.

```bash
m9m exec workflow.json
m9m exec workflow.json --input '{"x": 1}'
m9m exec workflow.json --stdin --quiet --pretty
```

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--input` | `-i` | | Input data as JSON or `@file.json` |
| `--stdin` | | `false` | Read input data from stdin |
| `--quiet` | `-q` | `false` | Output only the result data (no metadata) |
| `--pretty` | `-p` | `false` | Pretty-print JSON output |
| `--dry-run` | | `false` | Validate and show execution plan without running |
| `--debug` | | `false` | Show step-by-step execution output |

## `m9m compare`

Show the feature parity comparison between m9m and n8n.

```bash
m9m compare
m9m compare --section nodes
m9m compare --json
```

| Flag | Default | Description |
|------|---------|-------------|
| `--section` | | One of `nodes`, `features`, `architecture`, `expressions` |
| `--json` | `false` | Output as JSON |

## `m9m benchmark`

Run live performance benchmarks for comparison with n8n.

```bash
m9m benchmark --quick
m9m benchmark --category expressions
```

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output results as JSON |
| `--quick` | `false` | Run with reduced iterations (faster) |
| `--category` | | One of `expressions`, `workflows`, `concurrency`, `memory`, `startup` |

## `m9m demo`

Run curated demo workflows.

```bash
m9m demo --list
m9m demo --category business
```

| Flag | Default | Description |
|------|---------|-------------|
| `--category` | | `transform`, `business`, `expressions`, `enterprise`, or `all` |
| `--list` | `false` | List available demos without running them |
| `--verbose` | `false` | Show full output data for each demo |
| `--json` | `false` | Output results as JSON |

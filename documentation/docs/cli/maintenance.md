---
title: "Maintenance Commands"
description: "Health checks, status, upgrades, background service, logs and configuration validation in the m9m CLI."
---

# Maintenance Commands

These commands keep an m9m installation healthy and inspect what it is doing.

## `m9m health`

Check the system health of a running server.

```bash
m9m health
m9m health --json
```

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

## `m9m status`

Show the current workspace and service status (no flags).

```bash
m9m status
```

## `m9m upgrade`

Check for updates and install them.

```bash
m9m upgrade
m9m upgrade --check
```

| Flag | Default | Description |
|------|---------|-------------|
| `--check` | `false` | Only check for updates, do not install |

## `m9m service`

Manage the background service.

| Subcommand | Description |
|------------|-------------|
| `m9m service start` | Start the background service |
| `m9m service stop` | Stop the background service |
| `m9m service status` | Check service status |
| `m9m service restart` | Restart the background service |

`start` accepts:

| Flag | Default | Description |
|------|---------|-------------|
| `--background` | `false` | Run in background (daemon mode) |
| `--idle-timeout` | `300` | Idle timeout in seconds before auto-exit |

## `m9m logs`

View recent execution history.

```bash
m9m logs
m9m logs --workflow my-workflow --limit 50
```

| Flag | Default | Description |
|------|---------|-------------|
| `--workflow` | | Filter by workflow name |
| `--status` | | Filter by status (`success`, `failed`) |
| `--limit` | `20` | Number of entries to show |

## `m9m config`

Configuration management. `m9m config validate` validates the configuration file.

```bash
m9m config validate
```

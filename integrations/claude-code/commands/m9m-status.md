---
description: Check that m9m is installed, which profile is active, and whether the MCP server is reachable
allowed-tools: Bash(m9m version:*), Bash(m9m whoami:*), Bash(m9m status:*), Bash(m9m health:*), Bash(which m9m)
---

## Context

- Binary: !`which m9m || echo "m9m not on PATH"`
- Version: !`m9m version 2>&1 || true`
- Profile: !`m9m whoami 2>&1 || true`
- Status: !`m9m status 2>&1 || true`

## Task

Summarise the context above in a few lines: installed version, active profile and login state,
and whether a local m9m server is running. If the `m9m` MCP tools are available in this session,
also call `auth_status` and confirm that it agrees with `m9m whoami`.

If something is missing, give the single next step: install m9m, run `/m9m-login`, or run
`m9m setup claude`.

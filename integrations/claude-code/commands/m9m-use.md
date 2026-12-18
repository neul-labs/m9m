---
description: Switch the active m9m profile (local, cloud, or a self-hosted profile)
argument-hint: "<profile>"
allowed-tools: Bash(m9m use:*), Bash(m9m profiles:*), Bash(m9m whoami:*)
---

If no profile was given (`$ARGUMENTS` is empty), run `m9m profiles`, list them, and ask which to use.

Otherwise run `m9m use $ARGUMENTS`, then `m9m whoami` to confirm. The `m9m` MCP server picks
up the new profile on its next call, with no config edit. Workflows and executions are separate
per profile, so ids from the old profile will not resolve on the new one.

---
description: Log out of m9m (removes that profile's tokens from ~/.config/neul/credentials.json)
argument-hint: "[--profile cloud]"
allowed-tools: Bash(m9m logout:*), Bash(m9m whoami:*)
---

Run `m9m logout $ARGUMENTS` and report what it removed. Then run `m9m whoami` to show the
profile that is now active. Local mode keeps working without an account.

The login is shared by all Neul Labs products (m9m, agentmatic, onto, dornick, agentlib), so
logging out of a profile signs every one of them out of it. Mention this.

---
description: Log in to Neul Labs cloud (or a self-hosted m9m) so m9m and its MCP server use your account
argument-hint: "[--profile cloud] [--issuer URL] [--no-browser]"
allowed-tools: Bash(m9m login:*), Bash(m9m whoami:*)
---

Log the user in to m9m with the device flow.

1. Run `m9m login --no-browser $ARGUMENTS`. It prints a verification URL and a user code.
   Show both to the user, clearly, and tell them to open the URL and enter the code. The command
   waits until they approve, so do not run it again while it is waiting.
2. When it finishes, run `m9m whoami` and report the profile, org and token expiry.
3. Remind the user that the `m9m` MCP server follows the active profile, so no config change is needed.
   If the MCP server was already running, `/mcp` lets them reconnect it.

Never print or repeat tokens. If `m9m` is not found, tell the user to install it
(`curl -fsSL https://raw.githubusercontent.com/neul-labs/m9m/main/install.sh | bash`).

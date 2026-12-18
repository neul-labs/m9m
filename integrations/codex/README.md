# m9m for OpenAI Codex

**n8n-compatible workflows from Claude/Codex, local or m9m-cloud.** Once this is set up, Codex can import
an n8n workflow export (`workflow_import`), run it, debug it, and author new n8n workflow JSON.
Codex uses the same `m9m mcp` server and the same skills as Claude Code.

## 1. MCP server

Add this to `~/.codex/config.toml`:

```toml
[mcp_servers.m9m]
command = "m9m"
args = ["mcp"]
```

Or let m9m do it. The command is idempotent. It replaces an existing `[mcp_servers.m9m]` table in place
and leaves the rest of the file byte-for-byte unchanged:

```bash
m9m setup codex                         # print the snippet and the target path
m9m setup codex --write                 # merge it into ~/.codex/config.toml
m9m setup codex --write --with-skills   # also install the skills into ~/.codex/skills
```

If `m9m` is not on `PATH`, use the npm launcher:

```toml
[mcp_servers.m9m]
command = "npx"
args = ["-y", "@neul-labs/m9m-cli", "mcp"]
```

To pin a profile, add `env = { M9M_PROFILE = "cloud" }`. Otherwise the server follows `m9m use <profile>`.

## 2. Skills

The skills are plain `SKILL.md` files with YAML frontmatter, shared with Claude Code. They live in
[`../claude-code/skills`](../claude-code/skills). Pick one of these:

- **Install them for Codex** (on Codex versions that load `~/.codex/skills`):

  ```bash
  m9m setup codex --write --with-skills
  # or by hand, from a checkout:
  mkdir -p ~/.codex/skills && cp -R integrations/claude-code/skills/m9m-* ~/.codex/skills/
  ```

- **Point AGENTS.md at them** (works with any Codex version). Add this to the project's `AGENTS.md`:

  ```markdown
  ## m9m
  This project automates with m9m (n8n-compatible workflows) through the `m9m` MCP server.
  Before m9m work, read the matching skill:
  - ~/.codex/skills/m9m-system-orchestrator/SKILL.md (start here; it routes to the others)
  - ~/.codex/skills/m9m-workflow-factory/SKILL.md (importing n8n exports and authoring n8n workflow JSON)
  - ~/.codex/skills/m9m-debug-reliability/SKILL.md (failed executions)
  ```

## 3. Log in (optional)

```bash
m9m login        # device flow; sets the current profile to cloud
m9m whoami
m9m use local    # switch back; Codex follows with no config change
```

// Package integrations embeds the agent integration assets (the Claude Code
// plugin and its skills) so that `m9m setup` can install them without the
// source tree.
package integrations

import (
	"embed"
	"io/fs"
)

//go:embed claude-code/skills
var skillsFS embed.FS

// SkillsDir is the directory inside the plugin that holds the skills.
const SkillsDir = "claude-code/skills"

// Skills returns the m9m skills, one directory per skill, each holding a
// SKILL.md. The paths are relative to the skills directory, for example
// "m9m-workflow-factory/SKILL.md".
func Skills() fs.FS {
	sub, err := fs.Sub(skillsFS, SkillsDir)
	if err != nil {
		// The embed directive guarantees the directory exists.
		panic(err)
	}
	return sub
}

// MCPServerName is the server key used in every client config.
const MCPServerName = "m9m"

// MCPCommand and MCPArgs start the stdio MCP server (contracts/mcp.md).
const MCPCommand = "m9m"

// MCPArgs are the arguments passed to MCPCommand.
var MCPArgs = []string{"mcp"}

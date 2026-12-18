package commands

import (
	"log"
	"os"

	"github.com/spf13/cobra"

	"github.com/neul-labs/m9m/internal/mcp/cli"
	"github.com/neul-labs/m9m/internal/workspace"
)

var mcpOpts cli.Options

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run the m9m MCP server over stdio (for Claude Code, Codex and other MCP clients)",
	Long: `Run m9m as a Model Context Protocol server on stdin/stdout.

Local by default: the embedded engine and ~/.m9m/data (shared with
'm9m serve'; if the 'm9m service' daemon is running, its current workspace).
After 'm9m login' and 'm9m use cloud' the same tools target m9m-cloud.

  Claude Code:  claude mcp add --scope user m9m -- m9m mcp
  Codex:        m9m setup codex`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		opts := mcpOpts
		opts.Version = version
		opts.Logger = log.New(os.Stderr, "[m9m-mcp] ", log.LstdFlags)
		if workspaceFlag != "" && opts.DBPath == "" {
			mgr, err := workspace.NewManager()
			if err != nil {
				return err
			}
			p, err := mgr.GetStoragePath(workspaceFlag)
			if err != nil {
				return err
			}
			opts.DBPath = p
		}
		cmd.SilenceUsage = true
		return cli.Run(cmd.Context(), opts, os.Stdin, os.Stdout)
	},
}

func init() {
	f := mcpCmd.Flags()
	f.StringVar(&mcpOpts.Profile, "profile", "", "Profile to use (default: M9M_PROFILE, NEUL_PROFILE, current, local)")
	f.StringVar(&mcpOpts.Tools, "tools", "default", "Tool set: default, all, or a comma-separated list of tool names")
	f.BoolVar(&mcpOpts.ReadOnly, "read-only", false, "Expose only read-only tools")
	f.BoolVar(&mcpOpts.Trace, "trace", false, "Export OTLP traces to a local LMStore on localhost:4317")
	f.StringVar(&mcpOpts.DataDir, "data", "", "Data directory (default ~/.m9m/data, or M9M_DATA_DIR)")
	f.StringVar(&mcpOpts.DBPath, "db", "", "SQLite database path (default {data}/m9m.db)")
	f.StringVar(&mcpOpts.PostgresURL, "postgres", "", "PostgreSQL URL (or M9M_DB_POSTGRES_URL)")
	f.StringVar(&mcpOpts.PluginDir, "plugins", "", "Plugin directory (default {data}/plugins)")
	f.BoolVar(&mcpOpts.NoDaemon, "no-daemon", false, "Do not use the running m9m service daemon's workspace")
	f.StringVar(&mcpOpts.APIURL, "api-url", "", "Use a remote m9m API instead of a profile (credential from M9M_API_KEY)")
	rootCmd.AddCommand(mcpCmd)
}

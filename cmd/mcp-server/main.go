// Command mcp-server is a compatibility shim for `m9m mcp`.
//
// Deprecated: use `m9m mcp`, which ships in every m9m release. This binary
// keeps the old flags working for existing configs.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/neul-labs/m9m/internal/mcp/cli"
)

var version = "dev"

func main() {
	var opts cli.Options
	flag.StringVar(&opts.DBPath, "db", "", "Path to SQLite database (local mode)")
	flag.StringVar(&opts.PostgresURL, "postgres", "", "PostgreSQL connection URL (local mode)")
	flag.StringVar(&opts.APIURL, "api-url", "", "m9m API URL for cloud mode; set M9M_API_KEY or M9M_API_KEY_FILE to authenticate")
	flag.StringVar(&opts.DataDir, "data", "", "Data directory (default ~/.m9m/data)")
	flag.StringVar(&opts.PluginDir, "plugins", "", "Plugin directory (defaults to {data}/plugins)")
	flag.StringVar(&opts.Profile, "profile", "", "Profile to use")
	flag.StringVar(&opts.Tools, "tools", "all", "Tool set: default, all, or a comma-separated list")
	flag.BoolVar(&opts.ReadOnly, "read-only", false, "Expose only read-only tools")
	flag.BoolVar(&opts.Trace, "trace", false, "Export OTLP traces to localhost:4317")
	showVersion := flag.Bool("version", false, "Show version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("m9m-mcp-server (shim for `m9m mcp`) version %s\n", version)
		return
	}
	opts.Version = version
	opts.Logger = log.New(os.Stderr, "[m9m-mcp] ", log.LstdFlags)
	opts.Logger.Println("mcp-server is deprecated; use `m9m mcp`")
	if err := cli.Run(context.Background(), opts, os.Stdin, os.Stdout); err != nil {
		opts.Logger.Fatal(err)
	}
}

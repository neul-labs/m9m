package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neul-labs/m9m/integrations"
)

var (
	setupWrite      bool
	setupWithSkills bool
	setupNPX        bool
)

// setupRunExternal runs an external command and returns its combined output.
// Tests replace it so that they never invoke the real `claude` CLI.
var setupRunExternal = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// setupLookPath finds an executable on PATH. Tests replace it.
var setupLookPath = exec.LookPath

var setupCmd = &cobra.Command{
	Use:   "setup claude|codex",
	Short: "Connect Claude Code or Codex to the m9m MCP server",
	Long: `Connect Claude Code or Codex to m9m so they can build, run and debug
n8n-compatible workflows, locally or on m9m-cloud, through the m9m MCP server
(m9m mcp).

Without --write, setup only prints the configuration and where it would go.
With --write it applies it, and running it again changes nothing.

  claude   Registers the server at user scope with
           "claude mcp add --scope user m9m -- m9m mcp".
           For the skills and slash commands as well, install the plugin:
           claude plugin install m9m@neul-labs
  codex    Merges an [mcp_servers.m9m] table into ~/.codex/config.toml
           ($CODEX_HOME/config.toml if set) and leaves the rest of the file unchanged.

--with-skills copies the m9m skills into ~/.claude/skills or ~/.codex/skills.`,
	Example: `  m9m setup codex
  m9m setup codex --write --with-skills
  m9m setup claude --write
  m9m setup claude --npx       # use "npx -y @neul-labs/m9m-cli mcp" when m9m is not on PATH`,
	Args:      cobra.ExactArgs(1),
	ValidArgs: []string{"claude", "codex"},
	RunE: func(cmd *cobra.Command, args []string) error {
		out := cmd.OutOrStdout()
		switch args[0] {
		case "claude":
			return setupClaude(out, setupWrite, setupWithSkills, setupNPX)
		case "codex":
			return setupCodex(out, setupWrite, setupWithSkills, setupNPX)
		default:
			return fmt.Errorf("unknown target %q: use claude or codex", args[0])
		}
	},
}

func init() {
	setupCmd.Flags().BoolVar(&setupWrite, "write", false, "Apply the configuration (default: only print it)")
	setupCmd.Flags().BoolVar(&setupWithSkills, "with-skills", false, "Also install the m9m skills for the agent")
	setupCmd.Flags().BoolVar(&setupNPX, "npx", false, `Launch the server with "npx -y @neul-labs/m9m-cli mcp" instead of the m9m binary`)
	rootCmd.AddCommand(setupCmd)
}

// setupServerCommand returns the command and arguments that start the MCP server.
func setupServerCommand(npx bool) (string, []string) {
	if npx {
		return "npx", []string{"-y", "@neul-labs/m9m-cli", "mcp"}
	}
	return integrations.MCPCommand, append([]string(nil), integrations.MCPArgs...)
}

// ---------------------------------------------------------------- claude

func setupClaude(out io.Writer, write, withSkills, npx bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("cannot find home directory: %w", err)
	}
	command, args := setupServerCommand(npx)
	addArgs := append([]string{"mcp", "add", "--scope", "user", integrations.MCPServerName, "--", command}, args...)
	configPath := filepath.Join(home, ".claude.json")
	skillsDir := filepath.Join(home, ".claude", "skills")

	if !write {
		fmt.Fprintf(out, "Target: user-scoped MCP server %q in %s\n\n", integrations.MCPServerName, configPath)
		fmt.Fprintf(out, "Run:\n  claude %s\n\n", strings.Join(addArgs, " "))
		fmt.Fprintf(out, "Or install the plugin (MCP server, skills and /m9m-login commands):\n")
		fmt.Fprintf(out, "  claude plugin marketplace add neul-labs/claude-plugins\n  claude plugin install m9m@neul-labs\n\n")
		if withSkills {
			fmt.Fprintf(out, "Skills would be copied to %s\n\n", skillsDir)
		}
		fmt.Fprintf(out, "Re-run with --write to apply.\n")
		return nil
	}

	state, err := claudeServerState(configPath, command, args)
	if err != nil {
		return err
	}
	if state == serverMatches {
		fmt.Fprintf(out, "unchanged: MCP server %q is already configured in %s\n", integrations.MCPServerName, configPath)
	} else {
		if _, err := setupLookPath("claude"); err != nil {
			return fmt.Errorf("the claude CLI is not on PATH; install Claude Code, or run by hand: claude %s", strings.Join(addArgs, " "))
		}
		if state == serverDiffers {
			if output, err := setupRunExternal("claude", "mcp", "remove", "--scope", "user", integrations.MCPServerName); err != nil {
				return fmt.Errorf("claude mcp remove failed: %v\n%s", err, output)
			}
			fmt.Fprintf(out, "removed: the old %q MCP server entry (it used a different command)\n", integrations.MCPServerName)
		}
		if output, err := setupRunExternal("claude", addArgs...); err != nil {
			return fmt.Errorf("claude mcp add failed: %v\n%s", err, output)
		}
		fmt.Fprintf(out, "added: MCP server %q (claude %s)\n", integrations.MCPServerName, strings.Join(addArgs, " "))
	}

	if withSkills {
		return setupInstallSkills(out, skillsDir)
	}
	return nil
}

type claudeState int

const (
	serverMissing claudeState = iota
	serverMatches
	serverDiffers
)

// claudeServerState reads (never writes) ~/.claude.json to see whether the
// user-scoped m9m server is already registered with the wanted command.
// Claude Code's docs say to change that file only through `claude mcp`.
func claudeServerState(path, command string, args []string) (claudeState, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return serverMissing, nil
	}
	if err != nil {
		return serverMissing, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		// Let the claude CLI deal with a file we cannot parse.
		return serverMissing, nil
	}
	server, ok := cfg.MCPServers[integrations.MCPServerName]
	if !ok {
		return serverMissing, nil
	}
	if server.Command == command && strings.Join(server.Args, "\x00") == strings.Join(args, "\x00") {
		return serverMatches, nil
	}
	return serverDiffers, nil
}

// ---------------------------------------------------------------- codex

func codexHome() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find home directory: %w", err)
	}
	return filepath.Join(home, ".codex"), nil
}

func codexTOMLBlock(command string, args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = tomlQuote(a)
	}
	return fmt.Sprintf("[mcp_servers.%s]\ncommand = %s\nargs = [%s]\n",
		integrations.MCPServerName, tomlQuote(command), strings.Join(quoted, ", "))
}

// tomlQuote quotes s as a TOML basic string. JSON string escaping is valid
// TOML escaping for the plain command names used here.
func tomlQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func setupCodex(out io.Writer, write, withSkills, npx bool) error {
	dir, err := codexHome()
	if err != nil {
		return err
	}
	configPath := filepath.Join(dir, "config.toml")
	skillsDir := filepath.Join(dir, "skills")
	command, args := setupServerCommand(npx)
	block := codexTOMLBlock(command, args)

	if !write {
		fmt.Fprintf(out, "Target: %s\n\n%s\n", configPath, block)
		if withSkills {
			fmt.Fprintf(out, "Skills would be copied to %s\n\n", skillsDir)
		}
		fmt.Fprintf(out, "Re-run with --write to apply.\n")
		return nil
	}

	existing, err := os.ReadFile(configPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", configPath, err)
	}
	merged, action, err := mergeTOMLTable(string(existing), "mcp_servers."+integrations.MCPServerName, block)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	if action == "unchanged" {
		fmt.Fprintf(out, "unchanged: %s already has [mcp_servers.%s]\n", configPath, integrations.MCPServerName)
	} else {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := setupWriteFileAtomic(configPath, []byte(merged), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: [mcp_servers.%s] in %s\n", action, integrations.MCPServerName, configPath)
	}

	if withSkills {
		return setupInstallSkills(out, skillsDir)
	}
	return nil
}

// tomlHeaderRe matches a table header line such as [a.b] or [[a.b]], with an
// optional trailing comment.
var tomlHeaderRe = regexp.MustCompile(`^\s*\[\[?\s*([A-Za-z0-9_.\-"' ]+?)\s*\]\]?\s*(#.*)?$`)

// normalizeTOMLKey turns `mcp_servers."m9m"` into `mcp_servers.m9m`.
func normalizeTOMLKey(key string) string {
	parts := strings.Split(key, ".")
	for i, p := range parts {
		parts[i] = strings.Trim(strings.TrimSpace(p), `"'`)
	}
	return strings.Join(parts, ".")
}

// mergeTOMLTable puts block (a complete table, header included) into content.
// An existing table with the same name is replaced in place, together with
// its key/value lines up to the next header. Blank lines before the next
// header and every other byte of the file are kept. Otherwise the block is
// appended. Sub-tables such as [mcp_servers.m9m.env] are left alone.
//
// It returns the new content and "added", "updated" or "unchanged".
func mergeTOMLTable(content, table, block string) (string, string, error) {
	lines := strings.SplitAfter(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	parent, child := "", table
	if i := strings.LastIndex(table, "."); i >= 0 {
		parent, child = table[:i], table[i+1:]
	}
	inlineKeyRe := regexp.MustCompile(`^\s*["']?` + regexp.QuoteMeta(child) + `["']?\s*[.=]`)
	dottedKeyRe := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(parent) + `\s*\.\s*["']?` + regexp.QuoteMeta(child) + `["']?\s*[.=]`)

	start, end := -1, len(lines)
	current := ""
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r\n")
		if m := tomlHeaderRe.FindStringSubmatch(line); m != nil {
			if start >= 0 {
				end = i
				break
			}
			current = normalizeTOMLKey(m[1])
			if current == table && !strings.HasPrefix(strings.TrimSpace(line), "[[") {
				start = i
			}
			continue
		}
		if start >= 0 {
			continue
		}
		if (current == parent && inlineKeyRe.MatchString(line)) ||
			(current == "" && parent != "" && dottedKeyRe.MatchString(line)) {
			return "", "", fmt.Errorf("line %d already defines %s as a key, not as a [%s] table; edit it by hand", i+1, table, table)
		}
	}

	if start < 0 {
		var b strings.Builder
		b.WriteString(content)
		if content != "" {
			if !strings.HasSuffix(content, "\n") {
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
		b.WriteString(block)
		return b.String(), "added", nil
	}

	// Keep the blank lines that separate this table from the next one.
	last := end
	for last > start+1 && strings.TrimSpace(lines[last-1]) == "" {
		last--
	}
	var b strings.Builder
	for _, l := range lines[:start] {
		b.WriteString(l)
	}
	b.WriteString(block)
	for _, l := range lines[last:] {
		b.WriteString(l)
	}
	merged := b.String()
	if merged == content {
		return content, "unchanged", nil
	}
	return merged, "updated", nil
}

// ---------------------------------------------------------------- shared

// setupInstallSkills copies the embedded skills into dir, one sub-directory
// per skill. Only files whose content differs are written.
func setupInstallSkills(out io.Writer, dir string) error {
	skills := integrations.Skills()
	var files []string
	err := fs.WalkDir(skills, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)

	changed := 0
	for _, rel := range files {
		data, err := fs.ReadFile(skills, rel)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(rel))
		old, readErr := os.ReadFile(target)
		if readErr == nil && bytes.Equal(old, data) {
			continue
		}
		action := "added"
		if readErr == nil {
			action = "updated"
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := setupWriteFileAtomic(target, data, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %s\n", action, target)
		changed++
	}
	if changed == 0 {
		fmt.Fprintf(out, "unchanged: skills in %s are up to date\n", dir)
	}
	return nil
}

// setupWriteFileAtomic writes data to a temp file next to path and renames it
// into place. An existing file keeps its permissions.
func setupWriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // a no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

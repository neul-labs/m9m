package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupTestHome points HOME at a temp dir so no test touches the real
// ~/.codex, ~/.claude or ~/.claude.json, and stubs the claude CLI.
func setupTestHome(t *testing.T) (string, *[][]string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")

	var calls [][]string
	oldRun, oldLook := setupRunExternal, setupLookPath
	setupRunExternal = func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return nil, nil
	}
	setupLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }
	t.Cleanup(func() { setupRunExternal, setupLookPath = oldRun, oldLook })
	return home, &calls
}

const wantCodexBlock = "[mcp_servers.m9m]\ncommand = \"m9m\"\nargs = [\"mcp\"]\n"

func TestSetupCodexPrintOnly(t *testing.T) {
	home, _ := setupTestHome(t)
	var out bytes.Buffer
	if err := setupCodex(&out, false, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), wantCodexBlock) {
		t.Errorf("snippet missing from output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), filepath.Join(home, ".codex", "config.toml")) {
		t.Errorf("target path missing from output:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("print-only mode created ~/.codex")
	}
}

func TestSetupCodexWriteIsIdempotent(t *testing.T) {
	home, _ := setupTestHome(t)
	path := filepath.Join(home, ".codex", "config.toml")

	var out bytes.Buffer
	if err := setupCodex(&out, true, false, false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != wantCodexBlock {
		t.Fatalf("config.toml = %q, want %q", got, wantCodexBlock)
	}
	if !strings.Contains(out.String(), "added") {
		t.Errorf("want an 'added' report, got %q", out.String())
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("new config mode = %v, want 0600", info.Mode().Perm())
	}

	out.Reset()
	if err := setupCodex(&out, true, false, false); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(path)
	if !bytes.Equal(got, again) {
		t.Errorf("second run changed the file:\n%s", again)
	}
	if !strings.HasPrefix(out.String(), "unchanged") {
		t.Errorf("want 'unchanged', got %q", out.String())
	}
}

func TestSetupCodexReplacesTableInPlace(t *testing.T) {
	home, _ := setupTestHome(t)
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	before := "model = \"o3\" # keep me\n\n" +
		"[mcp_servers.other]\ncommand = \"other\"\n\n" +
		"[mcp_servers.m9m]\ncommand = \"/old/m9m\"\nargs = [\"mcp-server\"]\nenv = { A = \"1\" }\n\n\n" +
		"[mcp_servers.m9m.env]\nB = \"2\"\n" +
		"[profiles.x]\nmodel = \"y\""
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := setupCodex(&out, true, false, false); err != nil {
		t.Fatal(err)
	}
	want := "model = \"o3\" # keep me\n\n" +
		"[mcp_servers.other]\ncommand = \"other\"\n\n" +
		wantCodexBlock + "\n\n" +
		"[mcp_servers.m9m.env]\nB = \"2\"\n" +
		"[profiles.x]\nmodel = \"y\""
	got, _ := os.ReadFile(path)
	if string(got) != want {
		t.Errorf("merged config:\n%s\nwant:\n%s", got, want)
	}
	if !strings.HasPrefix(out.String(), "updated") {
		t.Errorf("want 'updated', got %q", out.String())
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o644 {
		t.Errorf("mode changed to %v", info.Mode().Perm())
	}
}

func TestSetupCodexAppendsWithoutTrailingNewline(t *testing.T) {
	got, action, err := mergeTOMLTable("model = \"o3\"", "mcp_servers.m9m", wantCodexBlock)
	if err != nil {
		t.Fatal(err)
	}
	if want := "model = \"o3\"\n\n" + wantCodexBlock; got != want || action != "added" {
		t.Errorf("got %q (%s), want %q", got, action, want)
	}
}

func TestSetupCodexQuotedHeaderAndCRLF(t *testing.T) {
	in := "[mcp_servers.\"m9m\"]\r\ncommand = \"x\"\r\n\r\n[other]\r\nk = 1\r\n"
	got, action, err := mergeTOMLTable(in, "mcp_servers.m9m", wantCodexBlock)
	if err != nil {
		t.Fatal(err)
	}
	if want := wantCodexBlock + "\r\n[other]\r\nk = 1\r\n"; got != want || action != "updated" {
		t.Errorf("got %q (%s), want %q", got, action, want)
	}
}

func TestSetupCodexRejectsInlineDefinition(t *testing.T) {
	for _, in := range []string{
		"[mcp_servers]\nm9m = { command = \"m9m\" }\n",
		"mcp_servers.m9m.command = \"m9m\"\n",
	} {
		if _, _, err := mergeTOMLTable(in, "mcp_servers.m9m", wantCodexBlock); err == nil {
			t.Errorf("expected an error for %q", in)
		}
	}
	// A similarly named key is not a conflict.
	if _, action, err := mergeTOMLTable("[mcp_servers]\nm9mx = 1\n", "mcp_servers.m9m", wantCodexBlock); err != nil || action != "added" {
		t.Errorf("m9mx: action=%s err=%v", action, err)
	}
}

func TestSetupCodexWithSkills(t *testing.T) {
	home, _ := setupTestHome(t)
	var out bytes.Buffer
	if err := setupCodex(&out, true, true, false); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(home, ".codex", "skills", "m9m-workflow-factory", "SKILL.md")
	if _, err := os.Stat(skill); err != nil {
		t.Fatalf("skill not installed: %v", err)
	}
	out.Reset()
	if err := setupCodex(&out, true, true, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "added:") || strings.Contains(out.String(), "updated:") {
		t.Errorf("second run rewrote files:\n%s", out.String())
	}
}

func TestSetupCodexHonoursCodexHome(t *testing.T) {
	setupTestHome(t)
	dir := filepath.Join(t.TempDir(), "codex")
	t.Setenv("CODEX_HOME", dir)
	if err := setupCodex(&bytes.Buffer{}, true, false, true); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	if want := "[mcp_servers.m9m]\ncommand = \"npx\"\nargs = [\"-y\", \"@neul-labs/m9m-cli\", \"mcp\"]\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSetupClaudePrintOnly(t *testing.T) {
	home, calls := setupTestHome(t)
	var out bytes.Buffer
	if err := setupClaude(&out, false, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "claude mcp add --scope user m9m -- m9m mcp") {
		t.Errorf("command missing from output:\n%s", out.String())
	}
	if len(*calls) != 0 {
		t.Errorf("print-only mode ran %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("print-only mode created ~/.claude.json")
	}
}

func TestSetupClaudeWriteAddsServer(t *testing.T) {
	_, calls := setupTestHome(t)
	var out bytes.Buffer
	if err := setupClaude(&out, true, false, false); err != nil {
		t.Fatal(err)
	}
	want := "claude mcp add --scope user m9m -- m9m mcp"
	if len(*calls) != 1 || strings.Join((*calls)[0], " ") != want {
		t.Errorf("calls = %v, want [%s]", *calls, want)
	}
}

func TestSetupClaudeWriteIsIdempotent(t *testing.T) {
	home, calls := setupTestHome(t)
	cfg := `{"numStartups": 3, "mcpServers": {"m9m": {"type": "stdio", "command": "m9m", "args": ["mcp"]}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := setupClaude(&out, true, false, false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Errorf("ran %v although the server was configured", *calls)
	}
	if !strings.HasPrefix(out.String(), "unchanged") {
		t.Errorf("want 'unchanged', got %q", out.String())
	}
	got, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	if string(got) != cfg {
		t.Errorf("~/.claude.json was modified")
	}
}

func TestSetupClaudeWriteReplacesDifferentServer(t *testing.T) {
	home, calls := setupTestHome(t)
	cfg := `{"mcpServers": {"m9m": {"command": "/old/mcp-server", "args": []}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setupClaude(&bytes.Buffer{}, true, false, false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 ||
		strings.Join((*calls)[0], " ") != "claude mcp remove --scope user m9m" ||
		strings.Join((*calls)[1], " ") != "claude mcp add --scope user m9m -- m9m mcp" {
		t.Errorf("calls = %v", *calls)
	}
}

func TestSetupClaudeWithoutCLI(t *testing.T) {
	_, calls := setupTestHome(t)
	setupLookPath = func(string) (string, error) { return "", errors.New("not found") }
	err := setupClaude(&bytes.Buffer{}, true, false, false)
	if err == nil || !strings.Contains(err.Error(), "claude mcp add --scope user m9m -- m9m mcp") {
		t.Errorf("err = %v, want a hint with the manual command", err)
	}
	if len(*calls) != 0 {
		t.Errorf("ran %v without a claude CLI", *calls)
	}
}

func TestSetupClaudeWithSkills(t *testing.T) {
	home, _ := setupTestHome(t)
	if err := setupClaude(&bytes.Buffer{}, true, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "m9m-system-orchestrator", "SKILL.md")); err != nil {
		t.Errorf("skill not installed: %v", err)
	}
}

func TestSetupCommandRegistered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"setup"})
	if err != nil || cmd != setupCmd {
		t.Fatalf("setup not registered on root: %v", err)
	}
	if err := setupCmd.Args(setupCmd, []string{}); err == nil {
		t.Errorf("expected an error with no target")
	}
}

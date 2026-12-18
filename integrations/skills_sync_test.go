package integrations

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestPluginSkillsMatchSource fails when integrations/claude-code/skills has
// drifted from .claude/skills. Fix it with integrations/scripts/sync-skills.sh.
func TestPluginSkillsMatchSource(t *testing.T) {
	src := filepath.Join("..", ".claude", "skills")
	dst := filepath.Join("claude-code", "skills")

	srcFiles := listFiles(t, src)
	dstFiles := listFiles(t, dst)

	if strings.Join(srcFiles, "\n") != strings.Join(dstFiles, "\n") {
		t.Fatalf("skill files differ; run integrations/scripts/sync-skills.sh\nsource: %v\nplugin: %v", srcFiles, dstFiles)
	}
	for _, rel := range srcFiles {
		a, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs from the source; run integrations/scripts/sync-skills.sh", rel)
		}
	}
}

// TestSkillsHaveFrontmatter checks that every embedded skill declares a name
// that matches its directory and a description.
func TestSkillsHaveFrontmatter(t *testing.T) {
	entries, err := fs.ReadDir(Skills(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 8 {
		t.Fatalf("expected at least 8 skills, got %d", len(entries))
	}
	for _, e := range entries {
		data, err := fs.ReadFile(Skills(), e.Name()+"/SKILL.md")
		if err != nil {
			t.Errorf("%s: %v", e.Name(), err)
			continue
		}
		text := string(data)
		if !strings.HasPrefix(text, "---\n") {
			t.Errorf("%s: missing YAML frontmatter", e.Name())
			continue
		}
		end := strings.Index(text[4:], "\n---")
		if end < 0 {
			t.Errorf("%s: unterminated frontmatter", e.Name())
			continue
		}
		front := text[4 : 4+end]
		if !strings.Contains(front, "\nname: "+e.Name()) && !strings.HasPrefix(front, "name: "+e.Name()) {
			t.Errorf("%s: frontmatter name does not match the directory", e.Name())
		}
		if !strings.Contains(front, "\ndescription: ") {
			t.Errorf("%s: frontmatter has no description", e.Name())
		}
	}
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

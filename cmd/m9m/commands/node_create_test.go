package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeCreateJS(t *testing.T) {
	dir := t.TempDir()
	res, err := createNodePlugin(nodeCreateOptions{Name: "slugify", Type: "js", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.NodeType != "n8n-nodes-base.slugify" || len(res.Files) != 2 {
		t.Fatalf("unexpected result %+v", res)
	}
	if len(res.Sample) != 1 || res.Sample[0].JSON["result"] != "HELLO M9M" {
		t.Fatalf("sample = %+v", res.Sample)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "slugify.workflow.json"))
	if err != nil {
		t.Fatal(err)
	}
	var wf map[string]interface{}
	if err := json.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("workflow is not JSON: %v", err)
	}
	if _, err := createNodePlugin(nodeCreateOptions{Name: "slugify", Type: "js", Dir: dir}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected already-exists error, got %v", err)
	}
	if _, err := createNodePlugin(nodeCreateOptions{Name: "slugify", Type: "js", Dir: dir, Force: true}); err != nil {
		t.Fatal(err)
	}
	// --from validates and installs an existing node.
	dst := t.TempDir()
	res, err = createNodePlugin(nodeCreateOptions{From: filepath.Join(dir, "slugify.js"), Dir: dst})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "slugify.js")); err != nil || res.Name != "slugify" {
		t.Fatalf("install: %v %+v", err, res)
	}
}

func TestNodeCreateServiceKindsAndErrors(t *testing.T) {
	dir := t.TempDir()
	for _, kind := range []string{"rest", "grpc"} {
		res, err := createNodePlugin(nodeCreateOptions{Name: "enrich" + strings.ToUpper(kind[:1]) + kind[1:], Type: kind, Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(res.Files[0], "."+kind+".yaml") {
			t.Fatalf("%s files %v", kind, res.Files)
		}
	}
	for _, bad := range []string{"", "Bad", "has-dash", "x"} {
		if _, err := createNodePlugin(nodeCreateOptions{Name: bad, Dir: dir}); err == nil {
			t.Fatalf("name %q accepted", bad)
		}
	}
	if _, err := createNodePlugin(nodeCreateOptions{Name: "ok1", Type: "wasm", Dir: dir}); err == nil {
		t.Fatal("unknown type accepted")
	}
	broken := filepath.Join(dir, "broken.js")
	os.WriteFile(broken, []byte("module.exports = 42;"), 0o644)
	if _, err := createNodePlugin(nodeCreateOptions{From: broken, Dir: t.TempDir()}); err == nil {
		t.Fatal("broken plugin accepted")
	}
}

package commands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadWorkflowFileUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")

	workflow, result := loadWorkflowFile(path)

	if workflow != nil {
		t.Fatalf("expected no workflow, got %v", workflow)
	}
	assertSingleError(t, result, "file")
}

func TestLoadWorkflowFileInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	workflow, result := loadWorkflowFile(path)

	if workflow != nil {
		t.Fatalf("expected no workflow, got %v", workflow)
	}
	assertSingleError(t, result, "json")
}

func TestLoadWorkflowFileValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ok.json")
	if err := os.WriteFile(path, []byte(`{"name": "wf"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	workflow, result := loadWorkflowFile(path)

	if result != nil {
		t.Fatalf("expected no load error, got %+v", result)
	}
	if workflow["name"] != "wf" {
		t.Fatalf("unexpected workflow: %v", workflow)
	}
}

func assertSingleError(t *testing.T, result *ValidationResult, field string) {
	t.Helper()
	if result == nil {
		t.Fatal("expected a validation result")
	}
	if result.Valid {
		t.Error("expected valid to be false")
	}
	if len(result.Errors) != 1 {
		t.Fatalf("expected one error, got %+v", result.Errors)
	}
	if got := result.Errors[0].Field; got != field {
		t.Errorf("expected field %q, got %q", field, got)
	}
}

package runs

import (
	"context"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

func TestWorkflowLoaderIsTenantScoped(t *testing.T) {
	store := storage.NewMemoryStorage()
	if err := storage.ForTenant(store, "org_a").SaveWorkflow(&model.Workflow{ID: "wf_a", Name: "a"}); err != nil {
		t.Fatal(err)
	}
	load := WorkflowLoader(store)
	if wf, err := load(tenancy.WithID(context.Background(), "org_a"), "wf_a"); err != nil || wf.Name != "a" {
		t.Fatalf("own tenant: %v %v", wf, err)
	}
	if _, err := load(tenancy.WithID(context.Background(), "org_b"), "wf_a"); err == nil {
		t.Fatal("org_b loaded org_a's workflow")
	}
	if _, err := load(context.Background(), "wf_a"); err == nil {
		t.Fatal("default tenant loaded org_a's workflow")
	}
}

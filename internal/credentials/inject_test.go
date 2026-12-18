package credentials

import (
	"context"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

func TestInjectNodeCredentials_TenantIsolation(t *testing.T) {
	t.Setenv("N8N_ENCRYPTION_KEY", "")
	base := storage.NewMemoryStorage()
	a := storage.ForTenant(base, "org_a")
	b := storage.ForTenant(base, "org_b")
	if err := a.SaveCredential(&storage.Credential{ID: "cred_a", Name: "Slack account", Type: "slackApi", Data: map[string]interface{}{"accessToken": "xoxb-a"}}); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveCredential(&storage.Credential{ID: "cred_b", Name: "Slack account", Type: "slackApi", Data: map[string]interface{}{"accessToken": "xoxb-b"}}); err != nil {
		t.Fatal(err)
	}
	cm, _ := NewCredentialManagerWithStorage(base)

	byID := &model.Node{ID: "1", Name: "Slack", Credentials: map[string]model.Credential{"slackApi": {ID: "cred_a", Name: "Slack account"}}}
	params := map[string]interface{}{"channel": "#x"}

	out, err := cm.InjectNodeCredentials(tenancy.WithID(context.Background(), "org_a"), byID, params)
	if err != nil || out["slackApi_accessToken"] != "xoxb-a" || out["channel"] != "#x" {
		t.Fatalf("org_a by id = %v %v", out, err)
	}
	if _, ok := params["slackApi_accessToken"]; ok {
		t.Fatal("params mutated")
	}
	// org_b asking for org_a's credential ID falls back to its own by name,
	// never to org_a's secret.
	out, _ = cm.InjectNodeCredentials(tenancy.WithID(context.Background(), "org_b"), byID, params)
	if out["slackApi_accessToken"] != "xoxb-b" {
		t.Fatalf("org_b = %v", out)
	}
	// A third tenant gets nothing.
	out, _ = cm.InjectNodeCredentials(tenancy.WithID(context.Background(), "org_c"), byID, params)
	if _, ok := out["slackApi_accessToken"]; ok {
		t.Fatalf("org_c got a secret: %v", out)
	}
	// No tenant in ctx means the default tenant, which owns nothing here.
	out, _ = cm.InjectNodeCredentials(context.Background(), byID, params)
	if _, ok := out["slackApi_accessToken"]; ok {
		t.Fatalf("default tenant got a secret: %v", out)
	}
	// Inline data on the reference wins.
	inline := &model.Node{ID: "2", Credentials: map[string]model.Credential{"httpHeaderAuth": {Data: map[string]interface{}{"value": "v"}}}}
	out, _ = cm.InjectNodeCredentials(context.Background(), inline, nil)
	if out["httpHeaderAuth_value"] != "v" {
		t.Fatalf("inline = %v", out)
	}
}

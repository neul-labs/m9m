package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/tenancy"
)

func tenantBackends(t *testing.T) map[string]WorkflowStorage {
	t.Helper()
	sqlite, err := NewSQLiteStorage(filepath.Join(t.TempDir(), "m9m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlite.Close() })
	return map[string]WorkflowStorage{
		"memory": NewMemoryStorage(),
		"sqlite": sqlite,
	}
}

func TestForTenant_Isolation(t *testing.T) {
	for name, base := range tenantBackends(t) {
		t.Run(name, func(t *testing.T) {
			a := ForTenant(base, "org_a")
			b := ForTenant(base, "org_b")
			def := ForTenant(base, "")

			wf := &model.Workflow{Name: "a-flow"}
			require.NoError(t, a.SaveWorkflow(wf))
			assert.Equal(t, "org_a", wf.WorkspaceID)

			_, err := b.GetWorkflow(wf.ID)
			assert.True(t, errors.Is(err, ErrNotFound))
			assert.True(t, errors.Is(b.UpdateWorkflow(wf.ID, &model.Workflow{Name: "x"}), ErrNotFound))
			assert.True(t, errors.Is(b.DeleteWorkflow(wf.ID), ErrNotFound))
			assert.True(t, errors.Is(b.ActivateWorkflow(wf.ID), ErrNotFound))
			assert.True(t, errors.Is(b.SaveWorkflow(&model.Workflow{ID: wf.ID, Name: "steal"}), ErrIDInUse))

			list, total, err := b.ListWorkflows(WorkflowFilters{})
			require.NoError(t, err)
			assert.Equal(t, 0, total)
			assert.Empty(t, list)
			list, _, err = def.ListWorkflows(WorkflowFilters{})
			require.NoError(t, err)
			assert.Empty(t, list)

			got, err := a.GetWorkflow(wf.ID)
			require.NoError(t, err)
			assert.Equal(t, "a-flow", got.Name)

			// Update keeps ownership even when the body omits it.
			require.NoError(t, a.UpdateWorkflow(wf.ID, &model.Workflow{Name: "renamed"}))
			got, err = a.GetWorkflow(wf.ID)
			require.NoError(t, err)
			assert.Equal(t, "org_a", got.WorkspaceID)

			ex := &model.WorkflowExecution{WorkflowID: wf.ID, Status: "success", Mode: "manual"}
			require.NoError(t, a.SaveExecution(ex))
			_, err = b.GetExecution(ex.ID)
			assert.True(t, errors.Is(err, ErrNotFound))
			exs, _, err := b.ListExecutions(ExecutionFilters{})
			require.NoError(t, err)
			assert.Empty(t, exs)
			assert.True(t, errors.Is(b.DeleteExecution(ex.ID), ErrNotFound))

			cred := &Credential{Name: "c", Type: "t", Data: map[string]interface{}{"k": "v"}}
			require.NoError(t, a.SaveCredential(cred))
			_, err = b.GetCredential(cred.ID)
			assert.True(t, errors.Is(err, ErrNotFound))
			creds, err := b.ListCredentials()
			require.NoError(t, err)
			assert.Empty(t, creds)
			creds, err = a.ListCredentials()
			require.NoError(t, err)
			assert.Len(t, creds, 1)
			assert.True(t, errors.Is(b.UpdateCredential(cred.ID, &Credential{Name: "x", Type: "t"}), ErrNotFound))
			assert.True(t, errors.Is(b.DeleteCredential(cred.ID), ErrNotFound))

			// Tag names are unique per workspace, not globally.
			tagA := &Tag{Name: "prod"}
			tagB := &Tag{Name: "prod"}
			require.NoError(t, a.SaveTag(tagA))
			require.NoError(t, b.SaveTag(tagB))
			tags, err := b.ListTags()
			require.NoError(t, err)
			require.Len(t, tags, 1)
			assert.Equal(t, tagB.ID, tags[0].ID)
			_, err = b.GetTag(tagA.ID)
			assert.True(t, errors.Is(err, ErrNotFound))
			assert.True(t, errors.Is(b.DeleteTag(tagA.ID), ErrNotFound))

			// Raw keys are namespaced per non-default tenant.
			require.NoError(t, a.SaveRaw("settings:system", []byte("a")))
			_, err = b.GetRaw("settings:system")
			assert.Error(t, err)
			_, err = def.GetRaw("settings:system")
			assert.Error(t, err)
			keys, err := a.ListKeys("settings:")
			require.NoError(t, err)
			assert.Equal(t, []string{"settings:system"}, keys)
			_, err = def.GetRaw("tenant:org_a:settings:system")
			assert.Error(t, err)
			defKeys, err := def.ListKeys("")
			require.NoError(t, err)
			assert.NotContains(t, defKeys, "tenant:org_a:settings:system")

			// Deletes by the owner work.
			require.NoError(t, a.DeleteWorkflow(wf.ID))
		})
	}
}

func TestForTenant_DefaultSeesLegacyRows(t *testing.T) {
	for name, base := range tenantBackends(t) {
		t.Run(name, func(t *testing.T) {
			// Rows written without a tenant (pre-tenancy callers) belong to
			// the default workspace.
			wf := &model.Workflow{Name: "legacy"}
			require.NoError(t, base.SaveWorkflow(wf))
			cred := &Credential{Name: "legacy", Type: "t"}
			require.NoError(t, base.SaveCredential(cred))

			def := ForTenant(base, tenancy.DefaultID)
			_, err := def.GetWorkflow(wf.ID)
			require.NoError(t, err)
			_, err = def.GetCredential(cred.ID)
			require.NoError(t, err)

			other := ForTenant(base, "org_x")
			_, err = other.GetWorkflow(wf.ID)
			assert.True(t, errors.Is(err, ErrNotFound))

			assert.Same(t, base, Unscoped(def))
			id, ok := TenantOf(other)
			assert.True(t, ok)
			assert.Equal(t, "org_x", id)
		})
	}
}

func TestSQLite_MigratesPreTenancyTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite3", path)
	require.NoError(t, err)
	_, err = db.Exec(`
		CREATE TABLE credentials (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, data TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE tags (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, color TEXT,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		INSERT INTO credentials (id, name, type, data) VALUES ('cred_1', 'old', 'http', '{}');
		INSERT INTO tags (id, name, color) VALUES ('tag_1', 'prod', 'red');
	`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	s, err := NewSQLiteStorage(path)
	require.NoError(t, err)
	defer s.Close()

	cred, err := s.GetCredential("cred_1")
	require.NoError(t, err)
	assert.Equal(t, tenancy.DefaultID, cred.WorkspaceID)
	tag, err := s.GetTag("tag_1")
	require.NoError(t, err)
	assert.Equal(t, tenancy.DefaultID, tag.WorkspaceID)
	assert.Equal(t, "red", tag.Color)

	// The same name in another workspace no longer collides with (and,
	// under INSERT OR REPLACE, no longer evicts) the default tenant's tag.
	require.NoError(t, s.SaveTag(&Tag{Name: "prod", WorkspaceID: "org_a"}))
	_, err = s.GetTag("tag_1")
	require.NoError(t, err)

	// Reopening is idempotent.
	require.NoError(t, s.Close())
	s2, err := NewSQLiteStorage(path)
	require.NoError(t, err)
	require.NoError(t, s2.Close())
}

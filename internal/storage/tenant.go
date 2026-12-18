package storage

import (
	"errors"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// ErrNotFound is wrapped by the errors a tenant-scoped storage returns when a
// row does not exist in the caller's workspace, whether it is missing or
// belongs to another tenant. The two cases are deliberately indistinguishable
// so that one tenant cannot probe for another tenant's IDs.
var ErrNotFound = errors.New("not found")

// ErrIDInUse is returned when a tenant tries to save a row under an ID that
// another tenant already owns.
var ErrIDInUse = errors.New("id already in use")

// tenantRawPrefix namespaces raw key-value entries of non-default tenants.
const tenantRawPrefix = "tenant:"

// ForTenant returns a view of s that only sees rows owned by workspaceID.
//
// The WorkflowStorage methods take no context, so tenancy cannot be read from
// the request inside the backends. Instead, request handlers obtain a scoped
// view per request (see api.APIServer) from tenancy.FromContext. The view:
//
//   - stamps workspaceID onto every workflow, execution, credential and tag
//     it saves, overriding whatever the caller supplied;
//   - forces the WorkspaceID filter on ListWorkflows and ListExecutions, and
//     filters ListCredentials and ListTags;
//   - checks ownership before Get/Update/Delete/Activate/Deactivate and
//     reports another tenant's rows as not found (wrapping ErrNotFound);
//   - refuses to save over an ID owned by another tenant (ErrIDInUse);
//   - prefixes raw keys with "tenant:<id>:" for non-default tenants, so
//     settings and other raw entries are per tenant. The default tenant uses
//     the bare keys, so existing single-tenant data is unchanged;
//   - only exposes the caller's own workspace record.
//
// Empty workspaceID means tenancy.DefaultID. Rows written before tenancy
// existed carry DefaultID, so a single-tenant install sees all its data.
// Close on the view is a no-op: the underlying storage is shared.
func ForTenant(s WorkflowStorage, workspaceID string) WorkflowStorage {
	if ts, ok := s.(*tenantStorage); ok {
		s = ts.base
	}
	return &tenantStorage{base: s, ws: resolveWorkspaceID(workspaceID)}
}

// Unscoped returns the storage underneath a ForTenant view, or s itself.
// Only use it for deliberately cross-tenant work (admin tooling, schedulers).
func Unscoped(s WorkflowStorage) WorkflowStorage {
	if ts, ok := s.(*tenantStorage); ok {
		return ts.base
	}
	return s
}

// TenantOf reports the workspace a ForTenant view is scoped to.
func TenantOf(s WorkflowStorage) (string, bool) {
	if ts, ok := s.(*tenantStorage); ok {
		return ts.ws, true
	}
	return "", false
}

type tenantStorage struct {
	base WorkflowStorage
	ws   string
}

func (t *tenantStorage) owns(workspaceID string) bool {
	return resolveWorkspaceID(workspaceID) == t.ws
}

func notFound(kind, id string) error {
	return fmt.Errorf("%s %w: %s", kind, ErrNotFound, id)
}

// Workspaces

func (t *tenantStorage) SaveWorkspace(ws *tenancy.Workspace) error {
	if ws == nil || ws.ID != t.ws {
		return fmt.Errorf("workspace %w", ErrIDInUse)
	}
	return t.base.SaveWorkspace(ws)
}

func (t *tenantStorage) GetWorkspace(id string) (*tenancy.Workspace, error) {
	if id != t.ws {
		return nil, notFound("workspace", id)
	}
	return t.base.GetWorkspace(id)
}

func (t *tenantStorage) ListWorkspaces() ([]*tenancy.Workspace, error) {
	ws, err := t.base.GetWorkspace(t.ws)
	if err != nil {
		return []*tenancy.Workspace{}, nil
	}
	return []*tenancy.Workspace{ws}, nil
}

func (t *tenantStorage) DeleteWorkspace(id string) error {
	if id != t.ws {
		return notFound("workspace", id)
	}
	return t.base.DeleteWorkspace(id)
}

// Workflows

func (t *tenantStorage) getWorkflow(id string) (*model.Workflow, error) {
	wf, err := t.base.GetWorkflow(id)
	if err != nil || wf == nil || !t.owns(wf.WorkspaceID) {
		return nil, notFound("workflow", id)
	}
	return wf, nil
}

func (t *tenantStorage) SaveWorkflow(workflow *model.Workflow) error {
	if workflow.ID != "" {
		if existing, err := t.base.GetWorkflow(workflow.ID); err == nil && existing != nil && !t.owns(existing.WorkspaceID) {
			return fmt.Errorf("workflow %w: %s", ErrIDInUse, workflow.ID)
		}
	}
	workflow.WorkspaceID = t.ws
	return t.base.SaveWorkflow(workflow)
}

func (t *tenantStorage) GetWorkflow(id string) (*model.Workflow, error) {
	return t.getWorkflow(id)
}

func (t *tenantStorage) ListWorkflows(filters WorkflowFilters) ([]*model.Workflow, int, error) {
	filters.WorkspaceID = t.ws
	return t.base.ListWorkflows(filters)
}

func (t *tenantStorage) UpdateWorkflow(id string, workflow *model.Workflow) error {
	if _, err := t.getWorkflow(id); err != nil {
		return err
	}
	workflow.WorkspaceID = t.ws
	return t.base.UpdateWorkflow(id, workflow)
}

func (t *tenantStorage) DeleteWorkflow(id string) error {
	if _, err := t.getWorkflow(id); err != nil {
		return err
	}
	return t.base.DeleteWorkflow(id)
}

func (t *tenantStorage) ActivateWorkflow(id string) error {
	if _, err := t.getWorkflow(id); err != nil {
		return err
	}
	return t.base.ActivateWorkflow(id)
}

func (t *tenantStorage) DeactivateWorkflow(id string) error {
	if _, err := t.getWorkflow(id); err != nil {
		return err
	}
	return t.base.DeactivateWorkflow(id)
}

// Executions

func (t *tenantStorage) getExecution(id string) (*model.WorkflowExecution, error) {
	ex, err := t.base.GetExecution(id)
	if err != nil || ex == nil || !t.owns(ex.WorkspaceID) {
		return nil, notFound("execution", id)
	}
	return ex, nil
}

func (t *tenantStorage) SaveExecution(execution *model.WorkflowExecution) error {
	if execution.ID != "" {
		if existing, err := t.base.GetExecution(execution.ID); err == nil && existing != nil && !t.owns(existing.WorkspaceID) {
			return fmt.Errorf("execution %w: %s", ErrIDInUse, execution.ID)
		}
	}
	execution.WorkspaceID = t.ws
	return t.base.SaveExecution(execution)
}

func (t *tenantStorage) GetExecution(id string) (*model.WorkflowExecution, error) {
	return t.getExecution(id)
}

func (t *tenantStorage) ListExecutions(filters ExecutionFilters) ([]*model.WorkflowExecution, int, error) {
	filters.WorkspaceID = t.ws
	return t.base.ListExecutions(filters)
}

func (t *tenantStorage) DeleteExecution(id string) error {
	if _, err := t.getExecution(id); err != nil {
		return err
	}
	return t.base.DeleteExecution(id)
}

// Credentials

func (t *tenantStorage) getCredential(id string) (*Credential, error) {
	c, err := t.base.GetCredential(id)
	if err != nil || c == nil || !t.owns(c.WorkspaceID) {
		return nil, notFound("credential", id)
	}
	return c, nil
}

func (t *tenantStorage) SaveCredential(credential *Credential) error {
	if credential.ID != "" {
		if existing, err := t.base.GetCredential(credential.ID); err == nil && existing != nil && !t.owns(existing.WorkspaceID) {
			return fmt.Errorf("credential %w: %s", ErrIDInUse, credential.ID)
		}
	}
	credential.WorkspaceID = t.ws
	return t.base.SaveCredential(credential)
}

func (t *tenantStorage) GetCredential(id string) (*Credential, error) {
	return t.getCredential(id)
}

func (t *tenantStorage) ListCredentials() ([]*Credential, error) {
	all, err := t.base.ListCredentials()
	if err != nil {
		return nil, err
	}
	out := make([]*Credential, 0, len(all))
	for _, c := range all {
		if c != nil && t.owns(c.WorkspaceID) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (t *tenantStorage) UpdateCredential(id string, credential *Credential) error {
	if _, err := t.getCredential(id); err != nil {
		return err
	}
	credential.WorkspaceID = t.ws
	return t.base.UpdateCredential(id, credential)
}

func (t *tenantStorage) DeleteCredential(id string) error {
	if _, err := t.getCredential(id); err != nil {
		return err
	}
	return t.base.DeleteCredential(id)
}

// Tags

func (t *tenantStorage) getTag(id string) (*Tag, error) {
	tag, err := t.base.GetTag(id)
	if err != nil || tag == nil || !t.owns(tag.WorkspaceID) {
		return nil, notFound("tag", id)
	}
	return tag, nil
}

func (t *tenantStorage) SaveTag(tag *Tag) error {
	if tag.ID != "" {
		if existing, err := t.base.GetTag(tag.ID); err == nil && existing != nil && !t.owns(existing.WorkspaceID) {
			return fmt.Errorf("tag %w: %s", ErrIDInUse, tag.ID)
		}
	}
	tag.WorkspaceID = t.ws
	return t.base.SaveTag(tag)
}

func (t *tenantStorage) GetTag(id string) (*Tag, error) {
	return t.getTag(id)
}

func (t *tenantStorage) ListTags() ([]*Tag, error) {
	all, err := t.base.ListTags()
	if err != nil {
		return nil, err
	}
	out := make([]*Tag, 0, len(all))
	for _, tag := range all {
		if tag != nil && t.owns(tag.WorkspaceID) {
			out = append(out, tag)
		}
	}
	return out, nil
}

func (t *tenantStorage) UpdateTag(id string, tag *Tag) error {
	if _, err := t.getTag(id); err != nil {
		return err
	}
	tag.WorkspaceID = t.ws
	return t.base.UpdateTag(id, tag)
}

func (t *tenantStorage) DeleteTag(id string) error {
	if _, err := t.getTag(id); err != nil {
		return err
	}
	return t.base.DeleteTag(id)
}

// Raw key-value

func (t *tenantStorage) rawPrefix() string {
	if tenancy.IsDefault(t.ws) {
		return ""
	}
	return tenantRawPrefix + t.ws + ":"
}

func (t *tenantStorage) rawKey(key string) (string, error) {
	// The default tenant must not reach other tenants' namespaced keys.
	if tenancy.IsDefault(t.ws) && strings.HasPrefix(key, tenantRawPrefix) {
		return "", fmt.Errorf("key %w: %s", ErrNotFound, key)
	}
	return t.rawPrefix() + key, nil
}

func (t *tenantStorage) SaveRaw(key string, value []byte) error {
	k, err := t.rawKey(key)
	if err != nil {
		return err
	}
	return t.base.SaveRaw(k, value)
}

func (t *tenantStorage) GetRaw(key string) ([]byte, error) {
	k, err := t.rawKey(key)
	if err != nil {
		return nil, err
	}
	return t.base.GetRaw(k)
}

func (t *tenantStorage) ListKeys(prefix string) ([]string, error) {
	p := t.rawPrefix()
	keys, err := t.base.ListKeys(p + prefix)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if p == "" && strings.HasPrefix(k, tenantRawPrefix) {
			continue
		}
		out = append(out, strings.TrimPrefix(k, p))
	}
	return out, nil
}

func (t *tenantStorage) DeleteRaw(key string) error {
	k, err := t.rawKey(key)
	if err != nil {
		return err
	}
	return t.base.DeleteRaw(k)
}

// Close is a no-op: the view does not own the underlying storage.
func (t *tenantStorage) Close() error { return nil }

var _ WorkflowStorage = (*tenantStorage)(nil)

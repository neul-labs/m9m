package credentials

import (
	"context"
	"fmt"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// SetStorage makes the manager resolve node credential references against
// the tenant-scoped credentials saved through the REST API (and MCP), so a
// workflow running for tenant T only ever sees T's credentials.
func (cm *CredentialManager) SetStorage(store storage.WorkflowStorage) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.storage = storage.Unscoped(store)
}

// InjectNodeCredentials returns a copy of params with the node's credentials
// added as "<credentialType>_<field>" keys (the convention nodes read).
//
// Each entry of node.Credentials ({"slackApi": {"id": "...", "name": "..."}},
// as n8n exports it) is resolved, per execution and without shared state:
//  1. inline data on the reference, if any;
//  2. the stored credential of the execution's tenant (tenancy.FromContext,
//     default tenant when absent), by ID, then by name and type;
//  3. for the default tenant only, the process-wide credential store
//     (StoreCredentialFromWorkflow, the legacy path).
//
// Other tenants never fall back to the process-wide store. A reference that
// resolves to nothing is skipped, as before, so the node reports its own
// "missing token" error.
func (cm *CredentialManager) InjectNodeCredentials(ctx context.Context, node *model.Node, params map[string]interface{}) (map[string]interface{}, error) {
	out := make(map[string]interface{}, len(params)+4)
	for k, v := range params {
		out[k] = v
	}
	if node == nil || len(node.Credentials) == 0 {
		return out, nil
	}
	tenant := tenancy.DefaultID
	if ctx != nil {
		if id, ok := tenancy.FromContext(ctx); ok && id != "" {
			tenant = id
		}
	}
	cm.mu.RLock()
	base := cm.storage
	cm.mu.RUnlock()

	for credType, ref := range node.Credentials {
		data := ref.Data
		if len(data) == 0 && base != nil {
			data = lookupStored(storage.ForTenant(base, tenant), credType, ref)
		}
		if len(data) == 0 && tenancy.IsDefault(tenant) && ref.ID != "" && cm.store != nil {
			if c, err := cm.store.GetCredential(ref.ID); err == nil {
				data = c.Data
			}
		}
		for key, value := range data {
			resolved, err := cm.resolveValue(value)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve credential value for %s.%s: %v", credType, key, err)
			}
			out[credType+"_"+key] = resolved
		}
	}
	return out, nil
}

func (cm *CredentialManager) resolveValue(v interface{}) (string, error) {
	if cm.store != nil {
		return cm.store.ResolveCredentialValue(v)
	}
	return fmt.Sprint(v), nil
}

func lookupStored(ts storage.WorkflowStorage, credType string, ref model.Credential) map[string]interface{} {
	if ref.ID != "" {
		if c, err := ts.GetCredential(ref.ID); err == nil && c != nil {
			return c.Data
		}
	}
	if ref.Name == "" {
		return nil
	}
	list, err := ts.ListCredentials()
	if err != nil {
		return nil
	}
	var byName map[string]interface{}
	for _, c := range list {
		if c.Name != ref.Name {
			continue
		}
		if c.Type == credType {
			return c.Data
		}
		if byName == nil {
			byName = c.Data
		}
	}
	return byName
}

// NewCredentialManagerWithStorage returns a manager that resolves node
// credentials from st (tenant-scoped, see InjectNodeCredentials). When the
// encrypted process-wide store cannot be opened (no N8N_ENCRYPTION_KEY),
// the manager still works from st and err explains what is missing.
func NewCredentialManagerWithStorage(st storage.WorkflowStorage) (cm *CredentialManager, err error) {
	cm, err = NewCredentialManager()
	if err != nil {
		cm = &CredentialManager{nodeMappings: make(map[string]map[string]string)}
	}
	if st != nil {
		cm.SetStorage(st)
	}
	return cm, err
}

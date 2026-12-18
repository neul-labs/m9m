package api

import (
	"errors"
	"net/http"

	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// store returns the storage view for the request's tenant. The auth
// middleware puts the tenant into the request context (the OIDC tenant
// claim, or tenancy.DefaultID for local sign-in and --no-auth), and every
// handler reads and writes through this view, so a tenant can only see and
// change its own workflows, executions, credentials, tags and settings.
func (s *APIServer) store(r *http.Request) storage.WorkflowStorage {
	id, _ := tenancy.FromContext(r.Context())
	return storage.ForTenant(s.storage, id)
}

// storageErrorStatus maps a storage error to an HTTP status: rows missing
// from the caller's tenant are 404, IDs owned by another tenant are 409.
func storageErrorStatus(err error, fallback int) int {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, storage.ErrIDInUse):
		return http.StatusConflict
	}
	return fallback
}

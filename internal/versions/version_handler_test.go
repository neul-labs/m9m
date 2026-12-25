package versions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
)

func TestVersionRoutes(t *testing.T) {
	workflows := storage.NewMemoryStorage()
	workflow := &model.Workflow{ID: "wf", Name: "Orders"}
	require.NoError(t, workflows.SaveWorkflow(workflow))

	manager := NewVersionManager(NewMemoryVersionStorage(workflows), workflows)
	first, err := manager.CreateVersion(workflow.ID, "tester", &VersionCreateRequest{})
	require.NoError(t, err)
	second, err := manager.CreateVersion(workflow.ID, "tester", &VersionCreateRequest{})
	require.NoError(t, err)

	router := mux.NewRouter()
	NewVersionHandler(manager).RegisterRoutes(router)
	get := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/workflows/wf/versions/"+path, nil))
		return response
	}

	t.Run("compare", func(t *testing.T) {
		query := url.Values{"from": {first.ID}, "to": {second.ID}}
		response := get("compare?" + query.Encode())
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())

		var comparison VersionComparison
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &comparison))
		assert.Equal(t, first.ID, comparison.FromVersion.ID)
		assert.Equal(t, second.ID, comparison.ToVersion.ID)
		assert.NotNil(t, comparison.Changes)
	})

	t.Run("compare without versions", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, get("compare").Code)
	})

	t.Run("one version", func(t *testing.T) {
		response := get(first.ID)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())

		var version WorkflowVersion
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &version))
		assert.Equal(t, first.ID, version.ID)
	})

	t.Run("unknown version", func(t *testing.T) {
		assert.Equal(t, http.StatusNotFound, get("missing").Code)
	})
}

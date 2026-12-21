package nodes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
)

func TestStickyNoteExport_RunsAndIsIgnored(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "test-workflows", "n8n-exports", "sticky-note.json"))
	require.NoError(t, err)
	wf, err := model.FromJSON(data)
	require.NoError(t, err)

	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)

	_, err = eng.GetNodeExecutor("n8n-nodes-base.stickyNote")
	require.NoError(t, err, "stickyNote must be registered")

	input := []model.DataItem{{JSON: map[string]interface{}{"greeting": "hello"}}}
	// Go map order varies, so run several times: the note must never be
	// the node whose output becomes the result.
	for i := 0; i < 20; i++ {
		result, err := eng.ExecuteWorkflow(wf, input)
		require.NoError(t, err)
		require.NoError(t, result.Error)
		require.Len(t, result.Data, 1)
		assert.Equal(t, "hello", result.Data[0].JSON["greeting"])
	}
}

package nodes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/timer"
)

// loadN8nExport reads an exported n8n workflow. Current n8n writes
// fractional typeVersions (1.2) that model.Node does not accept yet, so the
// version is truncated before decoding; nothing else is changed.
func loadN8nExport(t *testing.T, name string) *model.Workflow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "test-workflows", "n8n-exports", name))
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	for _, n := range raw["nodes"].([]interface{}) {
		node := n.(map[string]interface{})
		if v, ok := node["typeVersion"].(float64); ok {
			node["typeVersion"] = int(v)
		}
	}
	data, err = json.Marshal(raw)
	require.NoError(t, err)

	wf, err := model.FromJSON(data)
	require.NoError(t, err)
	return wf
}

func TestScheduleTriggerExport_Registered(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)

	wf := loadN8nExport(t, "schedule-trigger.json")
	trigger := wf.Nodes[0]
	require.Equal(t, "n8n-nodes-base.scheduleTrigger", trigger.Type)

	executor, err := eng.GetNodeExecutor(trigger.Type)
	require.NoError(t, err)
	require.NoError(t, executor.ValidateParameters(trigger.Parameters))

	got, err := timer.ScheduleRules(trigger.Parameters)
	require.NoError(t, err)
	crons := make([]string, len(got))
	for i, r := range got {
		crons[i] = r.Cron
	}
	assert.Equal(t, []string{
		"0 0 9 * * 1,2,3,4,5",
		"0 */4 * * *",
		"0 */15 * * * *",
		"0 0 0 * * *",
	}, crons)
}

func TestScheduleTriggerExport_Runs(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)

	wf := loadN8nExport(t, "schedule-trigger.json")
	result, err := eng.ExecuteWorkflow(wf, nil)
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Len(t, result.Data, 1)

	item := result.Data[0].JSON
	for _, key := range []string{"timestamp", "Readable date", "Readable time", "Day of week", "Year", "Month", "Day of month", "Hour", "Minute", "Second", "Timezone"} {
		assert.Contains(t, item, key)
	}
}

package nodes

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// goldenPath returns the path of an n8n export fixture.
func goldenPath(name string) string {
	return filepath.Join("testdata", "n8n", name+".json")
}

// runWorkflowCtx runs wf with ctx on an engine with every node registered.
func runWorkflowCtx(t *testing.T, ctx context.Context, wf *model.Workflow, input []model.DataItem) []model.DataItem {
	t.Helper()
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)
	ce, ok := eng.(interface {
		ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*engine.ExecutionResult, error)
	})
	require.True(t, ok, "engine does not support ExecuteWorkflowWithContext")
	res, err := ce.ExecuteWorkflowWithContext(ctx, wf, input)
	require.NoError(t, err)
	require.NoError(t, res.Error)
	return res.Data
}

func TestN8nGoldenRespondToWebhook(t *testing.T) {
	wf := loadWorkflow(t, goldenPath("respondToWebhook"))
	r := &base.WebhookResponder{}
	ctx := base.WithWebhookResponder(context.Background(), r)
	input := []model.DataItem{{JSON: map[string]interface{}{
		"headers": map[string]interface{}{"content-type": "application/json"},
		"params":  map[string]interface{}{},
		"query":   map[string]interface{}{},
		"body":    map[string]interface{}{"name": "Ada"},
	}}}
	out := runWorkflowCtx(t, ctx, wf, input)
	_ = out
	resp, ok := r.Get()
	require.True(t, ok, "Respond to Webhook did not set a response")
	assert.Equal(t, 201, resp.StatusCode)
	assert.Equal(t, "m9m", resp.Headers["x-powered-by"])
	assert.JSONEq(t, `{"greeting":"Hello Ada","method":"POST"}`, string(resp.Body))
}

package commands

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
)

// A schedule added to the server's scheduler must load its workflow from
// storage and run it. Before the scheduler was given its storage, every
// run failed with "storage not configured".
func TestServeSchedulerRunsStoredWorkflow(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	store := storage.NewMemoryStorage()

	wf := &model.Workflow{
		ID:     "wf-scheduled",
		Name:   "scheduled",
		Active: true,
		Nodes: []model.Node{{
			ID:         "n1",
			Name:       "No Operation",
			Type:       "n8n-nodes-base.noOp",
			Parameters: map[string]interface{}{},
		}},
	}
	require.NoError(t, store.SaveWorkflow(wf))

	sched := newServeScheduler(eng, store)
	require.NoError(t, sched.Start())
	defer func() { _ = sched.Stop() }()

	cfg := &scheduler.ScheduleConfig{WorkflowID: wf.ID, CronExpr: "@every 1s", Enabled: true}
	require.NoError(t, sched.AddSchedule(cfg))

	var h *scheduler.ExecutionHistory
	require.Eventually(t, func() bool {
		got, err := sched.GetExecutionHistory(cfg.ID, 0)
		if err != nil {
			return false
		}
		h = got
		return got.SuccessCount+got.FailureCount > 0
	}, 5*time.Second, 100*time.Millisecond, "the schedule never ran")

	require.NotEmpty(t, h.Executions)
	require.Equal(t, "success", h.Executions[0].Status, "scheduled run failed: %s", h.Executions[0].Error)
}

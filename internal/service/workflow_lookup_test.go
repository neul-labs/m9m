package service

import (
	"fmt"
	"io"
	"log"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestWorkflowGetAndDelete(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	daemon, err := NewDaemon(&DaemonConfig{Logger: log.New(io.Discard, "", 0)})
	require.NoError(t, err)
	_, err = daemon.workspaceMgr.Create("test", nil)
	require.NoError(t, err)
	ctx, err := daemon.getWorkspaceContext("test")
	require.NoError(t, err)
	defer ctx.storage.Close()

	save := func(id, name string) {
		require.NoError(t, ctx.storage.SaveWorkflow(&model.Workflow{ID: id, Name: name}))
	}
	save("wf_report", "Report")
	save("wf_twin1", "Twin")
	save("wf_twin2", "Twin")
	// More than one page, and all of them contain the name "Report".
	for i := 0; i < 120; i++ {
		save(fmt.Sprintf("wf_%d", i), fmt.Sprintf("Report %d", i))
	}

	// The client sends its argument as both, because it can be either.
	get := func(idOrName string) Response {
		return daemon.handleRequest(&Request{
			Method: "workflow.get", Workspace: "test",
			Params: map[string]interface{}{"id": idOrName, "name": idOrName},
		})
	}

	for _, idOrName := range []string{"wf_report", "Report"} {
		resp := get(idOrName)
		require.True(t, resp.Success, resp.Error)
		assert.Equal(t, "wf_report", resp.Data.(*model.Workflow).ID)
	}
	assert.Contains(t, get("Twin").Error, "more than one workflow")
	assert.Contains(t, get("Repor").Error, "workflow not found: Repor")

	resp := daemon.handleRequest(&Request{
		Method: "workflow.delete", Workspace: "test",
		Params: map[string]interface{}{"id": "wf_report"},
	})
	require.True(t, resp.Success, resp.Error)
	assert.False(t, get("Report").Success)
	assert.True(t, get("Report 7").Success)
}

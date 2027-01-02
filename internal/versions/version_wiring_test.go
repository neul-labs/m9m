package versions

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/neul-labs/m9m/internal/model"
)

// wiredWorkflow returns a new copy of the same workflow on every call.
func wiredWorkflow() *model.Workflow {
	return &model.Workflow{
		Name: "Orders",
		Connections: map[string]model.Connections{
			"IF": {Main: [][]model.Connection{
				{{Node: "Mail", Type: "main", Index: 0}},
				{},
			}},
		},
		Settings: &model.WorkflowSettings{Timezone: "UTC", SaveDataError: "all"},
	}
}

func TestCompareConnectionsAndSettings(t *testing.T) {
	tests := []struct {
		name        string
		change      func(old, new *model.Workflow)
		connections bool
		settings    bool
	}{
		{name: "separate copies of the same workflow", change: func(_, _ *model.Workflow) {}},
		{
			name: "edge points to another node",
			change: func(_, new *model.Workflow) {
				new.Connections["IF"].Main[0][0].Node = "Slack"
			},
			connections: true,
		},
		{
			name: "edge moves to another output",
			change: func(_, new *model.Workflow) {
				main := new.Connections["IF"].Main
				main[0], main[1] = main[1], main[0]
			},
			connections: true,
		},
		{
			name: "edge is removed",
			change: func(_, new *model.Workflow) {
				new.Connections = nil
			},
			connections: true,
		},
		{
			name: "no connections and empty connections",
			change: func(old, new *model.Workflow) {
				old.Connections = nil
				new.Connections = map[string]model.Connections{}
			},
		},
		{
			name: "setting has another value",
			change: func(_, new *model.Workflow) {
				new.Settings.Timezone = "Europe/Berlin"
			},
			settings: true,
		},
		{
			name: "settings are removed",
			change: func(_, new *model.Workflow) {
				new.Settings = nil
			},
			settings: true,
		},
		{
			name: "no settings and empty settings",
			change: func(old, new *model.Workflow) {
				old.Settings = nil
				new.Settings = &model.WorkflowSettings{}
			},
		},
	}

	manager := NewVersionManager(nil, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old, new := wiredWorkflow(), wiredWorkflow()
			tt.change(old, new)

			compared := manager.compareWorkflows(old, new)
			assert.Equal(t, tt.connections, compared.ConnectionsChanged)
			assert.Equal(t, tt.settings, compared.SettingsChanged)

			changes := manager.calculateChanges(old, new)
			assert.Equal(t, tt.connections, contains(changes, "Connections modified"))
			assert.Equal(t, tt.settings, contains(changes, "Settings updated"))
		})
	}
}

func contains(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}

package versions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
)

// httpWorkflow returns a new copy of the same workflow on every call.
func httpWorkflow() *model.Workflow {
	return &model.Workflow{
		ID:   "wf",
		Name: "Orders",
		Nodes: []model.Node{{
			Name:        "Fetch",
			Type:        "n8n-nodes-base.httpRequest",
			TypeVersion: 1,
			Position:    []int{0, 0},
			Parameters: map[string]interface{}{
				"url":     "https://example.com/orders",
				"options": map[string]interface{}{"timeout": float64(1000)},
			},
			Credentials: map[string]model.Credential{"api": {ID: "1", Name: "Shop"}},
		}},
	}
}

func TestCompareNodes(t *testing.T) {
	on, off := true, false
	tests := []struct {
		name     string
		change   func(node *model.Node)
		modified bool
	}{
		{name: "same workflow", change: func(*model.Node) {}},
		{name: "moved on the canvas", change: func(n *model.Node) { n.Position = []int{50, 80} }},
		{name: "disabled is false instead of missing", change: func(n *model.Node) { n.Disabled = &off }},
		{name: "value changed", change: func(n *model.Node) { n.Parameters["url"] = "https://example.com/users" }, modified: true},
		{name: "nested value changed", change: func(n *model.Node) {
			n.Parameters["options"] = map[string]interface{}{"timeout": float64(2000)}
		}, modified: true},
		{name: "key added", change: func(n *model.Node) { n.Parameters["method"] = "POST" }, modified: true},
		{name: "key removed", change: func(n *model.Node) { delete(n.Parameters, "options") }, modified: true},
		{name: "disabled", change: func(n *model.Node) { n.Disabled = &on }, modified: true},
		{name: "other type version", change: func(n *model.Node) { n.TypeVersion = 4 }, modified: true},
		{name: "other credentials", change: func(n *model.Node) {
			n.Credentials = map[string]model.Credential{"api": {ID: "2", Name: "Shop"}}
		}, modified: true},
	}

	manager := NewVersionManager(nil, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old, new := httpWorkflow(), httpWorkflow()
			tt.change(&new.Nodes[0])

			modified := manager.compareWorkflows(old, new).NodesModified
			changes := manager.calculateChanges(old, new)
			if tt.modified {
				assert.Equal(t, []string{"Fetch"}, modified)
				assert.Contains(t, changes, "Modified node: Fetch")
			} else {
				assert.Empty(t, modified)
				assert.NotContains(t, changes, "Modified node: Fetch")
			}
		})
	}
}

func TestCompareNodesNilAndEmptyParameters(t *testing.T) {
	assert.True(t, compareParameters(nil, map[string]interface{}{}))
}

func TestCompareNodesOrderIsStable(t *testing.T) {
	node := func(name, value string) model.Node {
		return model.Node{Name: name, Type: "n8n-nodes-base.set", Parameters: map[string]interface{}{"value": value}}
	}
	old := &model.Workflow{Nodes: []model.Node{node("r2", ""), node("m3", "a"), node("r1", ""), node("m1", "a"), node("m2", "a")}}
	new := &model.Workflow{Nodes: []model.Node{node("m2", "b"), node("a2", ""), node("m1", "b"), node("a1", ""), node("m3", "b")}}

	manager := NewVersionManager(nil, nil)
	for i := 0; i < 20; i++ {
		compared := manager.compareWorkflows(old, new)
		require.Equal(t, []string{"a1", "a2"}, compared.NodesAdded)
		require.Equal(t, []string{"r1", "r2"}, compared.NodesRemoved)
		require.Equal(t, []string{"m1", "m2", "m3"}, compared.NodesModified)
		require.Equal(t, []string{
			"Added node: a1", "Added node: a2",
			"Removed node: r1", "Removed node: r2",
			"Modified node: m1", "Modified node: m2", "Modified node: m3",
		}, manager.calculateChanges(old, new))
	}
}

func TestCreateVersionDescribesModifiedNode(t *testing.T) {
	workflows := storage.NewMemoryStorage()
	manager := NewVersionManager(NewMemoryVersionStorage(workflows), workflows)

	require.NoError(t, workflows.SaveWorkflow(httpWorkflow()))
	first, err := manager.CreateVersion("wf", "tester", &VersionCreateRequest{})
	require.NoError(t, err)

	edited := httpWorkflow()
	edited.Nodes[0].Parameters["url"] = "https://example.com/users"
	require.NoError(t, workflows.SaveWorkflow(edited))
	second, err := manager.CreateVersion("wf", "tester", &VersionCreateRequest{})
	require.NoError(t, err)
	assert.Contains(t, second.Changes, "Modified node: Fetch")

	comparison, err := manager.CompareVersions(first.ID, second.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"Fetch"}, comparison.Changes.NodesModified)
}

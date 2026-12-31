package engine_test

import (
	"fmt"
	"io"
	"log"
	"testing"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/core"
	"github.com/neul-labs/m9m/internal/nodes/transform"
)

// linearWorkflow returns a workflow with nodeCount nodes in a row: one Start
// node followed by Set nodes.
func linearWorkflow(nodeCount int) *model.Workflow {
	workflow := &model.Workflow{
		Name:   "Benchmark Workflow",
		Active: true,
		Nodes: []model.Node{{
			Name:       "Start",
			Type:       "n8n-nodes-base.start",
			Position:   []int{250, 300},
			Parameters: map[string]interface{}{},
		}},
		Connections: map[string]model.Connections{},
	}

	previous := "Start"
	for i := 1; i < nodeCount; i++ {
		name := fmt.Sprintf("Set %d", i)
		workflow.Nodes = append(workflow.Nodes, model.Node{
			Name:     name,
			Type:     "n8n-nodes-base.set",
			Position: []int{250 + 200*i, 300},
			Parameters: map[string]interface{}{
				"assignments": []interface{}{
					map[string]interface{}{
						"name":  "processed",
						"value": "{{ upper($json.name) + ' - Age: ' + $json.age }}",
					},
				},
			},
		})
		workflow.Connections[previous] = model.Connections{
			Main: [][]model.Connection{{{Node: name, Type: "main", Index: 0}}},
		}
		previous = name
	}
	return workflow
}

func inputItems(count int) []model.DataItem {
	items := make([]model.DataItem, count)
	for i := range items {
		items[i] = model.DataItem{JSON: map[string]interface{}{
			"name": fmt.Sprintf("User %d", i),
			"age":  20 + i%50,
		}}
	}
	return items
}

func BenchmarkExecuteWorkflow(b *testing.B) {
	// Log lines would mix with the benchmark output and add to the measured time.
	previousOutput := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() { log.SetOutput(previousOutput) })

	for _, nodeCount := range []int{3, 10} {
		for _, itemCount := range []int{1, 100} {
			b.Run(fmt.Sprintf("nodes=%d/items=%d", nodeCount, itemCount), func(b *testing.B) {
				workflowEngine := engine.NewWorkflowEngine()
				workflowEngine.RegisterNodeExecutor("n8n-nodes-base.start", core.NewStartNode())
				workflowEngine.RegisterNodeExecutor("n8n-nodes-base.set", transform.NewSetNode())
				workflow := linearWorkflow(nodeCount)
				items := inputItems(itemCount)

				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					result, err := workflowEngine.ExecuteWorkflow(workflow, items)
					if err != nil {
						b.Fatal(err)
					}
					if result.Error != nil {
						b.Fatal(result.Error)
					}
				}
			})
		}
	}
}

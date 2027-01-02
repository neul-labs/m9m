package engine

import "github.com/neul-labs/m9m/internal/model"

// StickyNoteNodeType is n8n's canvas note. It has no connections and does
// nothing at run time.
const StickyNoteNodeType = "n8n-nodes-base.stickyNote"

// isAnnotationNode reports whether a node only annotates the canvas and must
// never be executed.
func isAnnotationNode(nodeType string) bool {
	return nodeType == StickyNoteNodeType
}

// withoutAnnotationNodes removes annotation nodes from an execution order,
// so they neither run nor become the workflow's final result.
func withoutAnnotationNodes(workflow *model.Workflow, order []string) []string {
	skip := make(map[string]bool)
	for _, node := range workflow.Nodes {
		if isAnnotationNode(node.Type) {
			skip[node.Name] = true
		}
	}
	if len(skip) == 0 {
		return order
	}
	filtered := make([]string, 0, len(order))
	for _, name := range order {
		if !skip[name] {
			filtered = append(filtered, name)
		}
	}
	return filtered
}

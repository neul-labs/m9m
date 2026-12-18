package core

import (
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// StickyNoteNode implements n8n's Sticky Note (n8n-nodes-base.stickyNote).
// Sticky notes are canvas annotations: n8n never executes them, so this
// node outputs nothing and accepts any parameters.
type StickyNoteNode struct {
	*base.BaseNode
}

// NewStickyNoteNode creates a Sticky Note node.
func NewStickyNoteNode() *StickyNoteNode {
	return &StickyNoteNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Sticky Note",
		Description: "Canvas annotation; does nothing when executed",
		Category:    "Core",
	})}
}

// Execute outputs no items.
func (n *StickyNoteNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return []model.DataItem{}, nil
}

// ExecuteWorkflowTriggerNode implements n8n's Execute Workflow Trigger
// (n8n-nodes-base.executeWorkflowTrigger, typeVersions 1 to 1.1). It is the
// entry point of a sub-workflow and outputs the items the calling workflow
// passed in, unchanged. The v1.1 inputSource/workflowInputs schema is not
// enforced: every field is passed through ("accept all data").
type ExecuteWorkflowTriggerNode struct {
	*base.BaseNode
}

// NewExecuteWorkflowTriggerNode creates an Execute Workflow Trigger node.
func NewExecuteWorkflowTriggerNode() *ExecuteWorkflowTriggerNode {
	return &ExecuteWorkflowTriggerNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Execute Workflow Trigger",
		Description: "Starts a sub-workflow with the items passed by the caller",
		Category:    "Trigger",
	})}
}

// Execute passes the input through.
func (n *ExecuteWorkflowTriggerNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if inputData == nil {
		return []model.DataItem{}, nil
	}
	return inputData, nil
}

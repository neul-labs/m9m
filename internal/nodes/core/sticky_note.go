package core

import (
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// StickyNoteNode is n8n's canvas note (n8n-nodes-base.stickyNote). It is
// registered so that workflows containing notes load and validate; the
// engine never executes it. If called directly it passes its input through.
type StickyNoteNode struct {
	*base.BaseNode
}

// NewStickyNoteNode creates a new Sticky Note node.
func NewStickyNoteNode() *StickyNoteNode {
	return &StickyNoteNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Sticky Note",
			Description: "A note on the workflow canvas; does nothing at run time",
			Category:    "Core",
		}),
	}
}

// Execute returns the input unchanged.
func (n *StickyNoteNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return inputData, nil
}

// ValidateParameters accepts any parameters (content, height, width, color).
func (n *StickyNoteNode) ValidateParameters(params map[string]interface{}) error {
	return nil
}

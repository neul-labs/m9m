package code

import (
	"context"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// PythonCodeNode is m9m's legacy n8n-nodes-base.pythonCode node. It runs
// pythonCode with RunPython, the same runner as the Code node's Python mode.
type PythonCodeNode struct {
	*base.BaseNode
}

// NewPythonCodeNode creates a new Python code execution node
func NewPythonCodeNode() *PythonCodeNode {
	return &PythonCodeNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "PythonCode",
			Description: "Execute Python code with n8n compatibility",
			Category:    "code",
		}),
	}
}

// legacyMode maps the node's mode names (runOnce, runForEach, or n8n's) to
// RunPython modes; "" if unknown.
func legacyMode(mode string) string {
	switch mode {
	case "", "runOnce", ModeAllItems:
		return ModeAllItems
	case "runForEach", ModeEachItem:
		return ModeEachItem
	}
	return ""
}

// Execute runs the Python code.
func (n *PythonCodeNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), inputData, nodeParams)
}

// ExecuteWithContext runs the Python code, stopping it when ctx ends.
func (n *PythonCodeNode) ExecuteWithContext(ctx context.Context, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	pythonCode, _ := nodeParams["pythonCode"].(string)
	if strings.TrimSpace(pythonCode) == "" {
		return nil, fmt.Errorf("Python code is required")
	}
	modeParam, _ := nodeParams["mode"].(string)
	mode := legacyMode(modeParam)
	if mode == "" {
		return nil, fmt.Errorf("invalid mode: %s", modeParam)
	}
	continueOnFail, _ := nodeParams["continueOnFail"].(bool)

	out, err := RunPython(ctx, pythonCode, mode, inputData)
	if err != nil {
		if continueOnFail {
			return []model.DataItem{{JSON: map[string]interface{}{"error": err.Error()}}}, nil
		}
		return nil, fmt.Errorf("Python code error: %w", err)
	}
	return out, nil
}

// ValidateParameters validates node parameters
func (n *PythonCodeNode) ValidateParameters(params map[string]interface{}) error {
	pythonCode, ok := params["pythonCode"].(string)
	if !ok || strings.TrimSpace(pythonCode) == "" {
		return fmt.Errorf("Python code is required")
	}
	if mode, ok := params["mode"].(string); ok && legacyMode(mode) == "" {
		return fmt.Errorf("invalid mode: %s", mode)
	}
	return nil
}

// Cleanup releases resources; each run uses its own process, so there are none.
func (n *PythonCodeNode) Cleanup() error {
	return nil
}

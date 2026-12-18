package transform

import (
	"fmt"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// IfNode routes items based on conditions. Output 0 receives the items that
// pass, output 1 the items that do not, as in n8n.
type IfNode struct {
	*base.BaseNode
}

// NewIfNode creates a new IF node.
func NewIfNode() *IfNode {
	return &IfNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "IF",
			Description: "Routes items based on conditions",
			Category:    "Data Transformation",
		}),
	}
}

// ExecuteOutputs splits the input into [true items, false items].
func (n *IfNode) ExecuteOutputs(inputData []model.DataItem, nodeParams map[string]interface{}) ([][]model.DataItem, error) {
	trueItems := []model.DataItem{}
	falseItems := []model.DataItem{}
	if len(inputData) == 0 {
		return [][]model.DataItem{trueItems, falseItems}, nil
	}

	set, err := parseConditionSet(nodeParams)
	if err != nil {
		return nil, n.CreateError(err.Error(), nil)
	}

	for i, item := range inputData {
		passes, err := evaluateConditionSet(set, "IF", inputData, i)
		if err != nil {
			return nil, n.CreateError(fmt.Sprintf("item %d: %v", i, err), nil)
		}
		if passes {
			trueItems = append(trueItems, item)
		} else {
			falseItems = append(falseItems, item)
		}
	}
	return [][]model.DataItem{trueItems, falseItems}, nil
}

// Execute returns the items that pass. If returnBothBranches is true, all
// items are returned, each tagged with an _ifResult field.
func (n *IfNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	outputs, err := n.ExecuteOutputs(inputData, nodeParams)
	if err != nil {
		return nil, err
	}
	trueItems, falseItems := outputs[0], outputs[1]

	if n.GetBoolParameter(nodeParams, "returnBothBranches", false) {
		var result []model.DataItem
		for _, item := range trueItems {
			tagged := copyDataItem(item)
			tagged.JSON["_ifResult"] = true
			result = append(result, tagged)
		}
		for _, item := range falseItems {
			tagged := copyDataItem(item)
			tagged.JSON["_ifResult"] = false
			result = append(result, tagged)
		}
		return result, nil
	}

	return trueItems, nil
}

// ValidateParameters validates IF node parameters.
func (n *IfNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return n.CreateError("parameters cannot be nil", nil)
	}
	if err := validateConditionParams(params); err != nil {
		return fmt.Errorf("node IF error: %w", err)
	}
	return nil
}

func copyDataItem(item model.DataItem) model.DataItem {
	newJSON := make(map[string]interface{}, len(item.JSON))
	for k, v := range item.JSON {
		newJSON[k] = v
	}
	return model.DataItem{JSON: newJSON, Binary: item.Binary, PairedItem: item.PairedItem}
}

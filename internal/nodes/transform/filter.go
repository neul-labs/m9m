/*
Package transform provides data transformation node implementations for m9m.
*/
package transform

import (
	"fmt"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// FilterNode keeps the items that match its conditions. It accepts the flat
// m9m condition shape and n8n's Filter v2 shape; see parseConditionSet.
type FilterNode struct {
	*base.BaseNode
}

// NewFilterNode creates a new Filter node
func NewFilterNode() *FilterNode {
	description := base.NodeDescription{
		Name:        "Filter",
		Description: "Filters items based on conditions",
		Category:    "Data Transformation",
	}

	return &FilterNode{
		BaseNode: base.NewBaseNode(description),
	}
}

// Description returns the node description
func (f *FilterNode) Description() base.NodeDescription {
	return f.BaseNode.Description()
}

// ValidateParameters validates Filter node parameters
func (f *FilterNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return f.CreateError("parameters cannot be nil", nil)
	}
	if err := validateConditionParams(params); err != nil {
		return f.CreateError(err.Error(), nil)
	}
	return nil
}

// Execute returns the items that pass the conditions.
func (f *FilterNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}

	set, err := parseConditionSet(nodeParams)
	if err != nil {
		return nil, f.CreateError(err.Error(), nil)
	}

	result := []model.DataItem{}
	for i, item := range inputData {
		passes, err := evaluateConditionSet(set, "Filter", inputData, i)
		if err != nil {
			return nil, f.CreateError(fmt.Sprintf("item %d: %v", i, err), nil)
		}
		if passes {
			result = append(result, item)
		}
	}
	return result, nil
}

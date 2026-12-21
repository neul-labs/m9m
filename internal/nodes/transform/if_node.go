package transform

import (
	"fmt"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// IfNode routes items based on conditions.
//
// It accepts n8n's IF v2 parameters ("conditions" is a filter object with a
// "conditions" list and a "combinator", see n8n_filter.go) and m9m's older
// shape ("conditions" is a list of {leftValue, operator, rightValue} with a
// "combiner").
type IfNode struct {
	*base.BaseNode
	filter *n8nFilterEvaluator
}

// NewIfNode creates a new IF node.
func NewIfNode() *IfNode {
	return &IfNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "IF",
			Description: "Routes items based on conditions",
			Category:    "Data Transformation",
		}),
		filter: newN8nFilterEvaluator("IF"),
	}
}

// n8nIfSettings reads IF v2's node-level options.
func n8nIfSettings(params map[string]interface{}) n8nFilterSettings {
	var s n8nFilterSettings
	if loose, ok := params["looseTypeValidation"].(bool); ok {
		s.loose = loose
	}
	if opts, ok := params["options"].(map[string]interface{}); ok {
		if ic, ok := opts["ignoreCase"].(bool); ok {
			s.ignoreCase = ic
		}
		if loose, ok := opts["looseTypeValidation"].(bool); ok && loose {
			s.loose = true
		}
	}
	return s
}

// Execute evaluates conditions for each input item.
// Items that pass conditions are returned. If returnBothBranches is true,
// all items are returned with an _ifResult metadata field.
func (n *IfNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}
	if _, ok := asN8nFilter(nodeParams["conditions"]); ok {
		outputs, err := n.ExecuteMultiOutput(inputData, nodeParams)
		if err != nil {
			return nil, err
		}
		return outputs[0], nil
	}

	conditions, ok := nodeParams["conditions"]
	if !ok {
		return nil, n.CreateError("conditions parameter is required", nil)
	}

	conditionsArr, ok := conditions.([]interface{})
	if !ok {
		return nil, n.CreateError("conditions must be an array", nil)
	}

	combiner := n.GetStringParameter(nodeParams, "combiner", "and")
	returnBoth := n.GetBoolParameter(nodeParams, "returnBothBranches", false)

	var trueItems, falseItems []model.DataItem

	for _, item := range inputData {
		passes := EvaluateConditions(item, conditionsArr, combiner)
		if passes {
			trueItems = append(trueItems, item)
		} else {
			falseItems = append(falseItems, item)
		}
	}

	if returnBoth {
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

// ExecuteMultiOutput splits the input into n8n's two IF outputs: items that
// pass the conditions go to output 0 ("true"), the rest to output 1
// ("false").
func (n *IfNode) ExecuteMultiOutput(inputData []model.DataItem, nodeParams map[string]interface{}) ([][]model.DataItem, error) {
	trueItems, falseItems := []model.DataItem{}, []model.DataItem{}
	if len(inputData) == 0 {
		return [][]model.DataItem{trueItems, falseItems}, nil
	}
	if filter, ok := asN8nFilter(nodeParams["conditions"]); ok {
		settings := n8nIfSettings(nodeParams)
		for i, item := range inputData {
			pass, err := n.filter.matches(filter, inputData, i, settings)
			if err != nil {
				return nil, n.CreateError(fmt.Sprintf("item %d: %v", i, err), nil)
			}
			if pass {
				trueItems = append(trueItems, item)
			} else {
				falseItems = append(falseItems, item)
			}
		}
		return [][]model.DataItem{trueItems, falseItems}, nil
	}
	conditionsArr, ok := nodeParams["conditions"].([]interface{})
	if !ok {
		return nil, n.CreateError("conditions must be an array", nil)
	}
	combiner := n.GetStringParameter(nodeParams, "combiner", "and")
	for _, item := range inputData {
		if EvaluateConditions(item, conditionsArr, combiner) {
			trueItems = append(trueItems, item)
		} else {
			falseItems = append(falseItems, item)
		}
	}
	return [][]model.DataItem{trueItems, falseItems}, nil
}

// ValidateParameters validates IF node parameters.
func (n *IfNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return n.CreateError("parameters cannot be nil", nil)
	}

	conditions, ok := params["conditions"]
	if !ok {
		return n.CreateError("conditions parameter is required", nil)
	}
	if filter, ok := asN8nFilter(conditions); ok {
		if err := validateN8nFilter(filter); err != nil {
			return fmt.Errorf("node IF error: %w", err)
		}
		return nil
	}

	combiner := n.GetStringParameter(params, "combiner", "and")
	if err := ValidateConditions(conditions, combiner); err != nil {
		return fmt.Errorf("node IF error: %w", err)
	}

	return nil
}

func copyDataItem(item model.DataItem) model.DataItem {
	newJSON := make(map[string]interface{}, len(item.JSON))
	for k, v := range item.JSON {
		newJSON[k] = v
	}
	return model.DataItem{JSON: newJSON}
}

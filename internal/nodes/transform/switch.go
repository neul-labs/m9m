package transform

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// SwitchNode implements the Switch node functionality for conditional routing.
//
// It accepts n8n's Switch v3 parameters ("mode" rules or expression;
// "rules": {"values": [{"conditions": <filter>}]}; "options.fallbackOutput")
// and m9m's older shape ("rules" is a list of {field, operation, value}).
type SwitchNode struct {
	*base.BaseNode
	evaluator *expressions.GojaExpressionEvaluator
	filter    *n8nFilterEvaluator
}

// isN8nSwitch reports whether params use n8n's Switch v3 shape.
func isN8nSwitch(params map[string]interface{}) bool {
	if mode, _ := params["mode"].(string); mode != "" {
		return true
	}
	_, isList := params["rules"].([]interface{})
	return !isList
}

// n8nSwitchRules returns the filter of each rule, in output order.
func n8nSwitchRules(params map[string]interface{}) ([]map[string]interface{}, error) {
	rules, ok := params["rules"].(map[string]interface{})
	if !ok {
		if _, present := params["rules"]; present {
			return nil, fmt.Errorf("rules must be an object with a values list")
		}
		return nil, nil
	}
	values, ok := rules["values"].([]interface{})
	if !ok {
		if _, present := rules["values"]; present {
			return nil, fmt.Errorf("rules.values must be a list")
		}
		return nil, nil
	}
	out := make([]map[string]interface{}, len(values))
	for i, raw := range values {
		rule, ok := raw.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("rule %d must be an object", i)
		}
		filter, ok := asN8nFilter(rule["conditions"])
		if !ok {
			return nil, fmt.Errorf("rule %d needs a conditions object", i)
		}
		out[i] = filter
	}
	return out, nil
}

// executeN8n routes items using n8n's Switch v3 parameters.
func (s *SwitchNode) executeN8n(inputData []model.DataItem, params map[string]interface{}) ([][]model.DataItem, error) {
	options, _ := params["options"].(map[string]interface{})
	settings := n8nFilterSettings{}
	if ic, ok := options["ignoreCase"].(bool); ok {
		settings.ignoreCase = ic
	}
	if loose, ok := options["looseTypeValidation"].(bool); ok {
		settings.loose = loose
	}

	mode, _ := params["mode"].(string)
	if mode == "expression" {
		numberOutputs := 4
		if v, ok := params["numberOutputs"]; ok {
			n, ok := n8nToNumber(v)
			if !ok || n < 1 || n != math.Trunc(n) {
				return nil, fmt.Errorf("numberOutputs must be a whole number of at least 1")
			}
			numberOutputs = int(n)
		}
		outputs := emptyOutputs(numberOutputs)
		for i, item := range inputData {
			v, err := s.filter.resolve(params["output"], inputData, i)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			n, ok := n8nToNumber(v)
			if !ok || n != math.Trunc(n) || n < 0 || int(n) >= numberOutputs {
				return nil, fmt.Errorf("item %d: output %v is not allowed; it has to be between 0 and %d", i, v, numberOutputs-1)
			}
			outputs[int(n)] = append(outputs[int(n)], item)
		}
		return outputs, nil
	}
	if mode != "" && mode != "rules" {
		return nil, fmt.Errorf("unsupported mode %q", mode)
	}

	rules, err := n8nSwitchRules(params)
	if err != nil {
		return nil, err
	}
	allMatching, _ := options["allMatchingOutputs"].(bool)

	// fallbackOutput: "none" (default) drops unmatched items, "extra" adds
	// an output after the rules, and a number sends them to that output.
	fallback := -1
	outputCount := len(rules)
	switch fb := options["fallbackOutput"].(type) {
	case nil:
	case string:
		switch fb {
		case "none", "":
		case "extra":
			fallback = len(rules)
			outputCount++
		default:
			n, err := strconv.Atoi(fb)
			if err != nil {
				return nil, fmt.Errorf("unsupported fallbackOutput %q", fb)
			}
			fallback = n
		}
	default:
		n, ok := n8nToNumber(fb)
		if !ok || n != math.Trunc(n) {
			return nil, fmt.Errorf("unsupported fallbackOutput %v", fb)
		}
		fallback = int(n)
	}
	if fallback >= outputCount || fallback < -1 {
		return nil, fmt.Errorf("fallbackOutput %d is not one of the %d outputs", fallback, outputCount)
	}

	outputs := emptyOutputs(outputCount)
	for i, item := range inputData {
		matched := false
		for r, filter := range rules {
			ok, err := s.filter.matches(filter, inputData, i, settings)
			if err != nil {
				return nil, fmt.Errorf("item %d, rule %d: %w", i, r, err)
			}
			if ok {
				outputs[r] = append(outputs[r], item)
				matched = true
				if !allMatching {
					break
				}
			}
		}
		if !matched && fallback >= 0 {
			outputs[fallback] = append(outputs[fallback], item)
		}
	}
	return outputs, nil
}

func emptyOutputs(n int) [][]model.DataItem {
	out := make([][]model.DataItem, n)
	for i := range out {
		out[i] = []model.DataItem{}
	}
	return out
}

// NewSwitchNode creates a new Switch node
func NewSwitchNode() *SwitchNode {
	description := base.NodeDescription{
		Name:        "Switch",
		Description: "Route data based on conditions",
		Category:    "Flow Control",
	}

	return &SwitchNode{
		BaseNode:  base.NewBaseNode(description),
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
		filter:    newN8nFilterEvaluator("Switch"),
	}
}

// Execute processes the Switch node operation
func (s *SwitchNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}
	if isN8nSwitch(nodeParams) {
		outputs, err := s.executeN8n(inputData, nodeParams)
		if err != nil {
			return nil, err
		}
		var all []model.DataItem
		for _, out := range outputs {
			all = append(all, out...)
		}
		return all, nil
	}

	// Get routing rules
	rules, ok := nodeParams["rules"].([]interface{})
	if !ok || len(rules) == 0 {
		return nil, fmt.Errorf("switch rules are required")
	}

	var outputData []model.DataItem

	for _, item := range inputData {
		context := &expressions.ExpressionContext{
			ActiveNodeName:      "Switch",
			RunIndex:           0,
			ItemIndex:          0,
			Mode:               expressions.ModeManual,
			ConnectionInputData: []model.DataItem{item},
			Workflow: &model.Workflow{
				Name: "Switch Processing",
			},
			AdditionalKeys: &expressions.AdditionalKeys{
				ExecutionId: "switch-processing",
			},
		}

		// Check each rule in order
		matched := false
		for ruleIndex, rule := range rules {
			ruleMap, ok := rule.(map[string]interface{})
			if !ok {
				continue
			}

			matches, err := s.evaluateRule(ruleMap, context)
			if err != nil {
				return nil, fmt.Errorf("error evaluating rule %d: %w", ruleIndex, err)
			}

			if matches {
				// Add output index to indicate which rule matched
				outputItem := model.DataItem{
					JSON: item.JSON,
				}

				// Add metadata about which rule matched
				if outputItem.JSON == nil {
					outputItem.JSON = make(map[string]interface{})
				}
				outputItem.JSON["_switchRuleIndex"] = ruleIndex

				outputData = append(outputData, outputItem)
				matched = true

				// Check if we should stop after first match
				stopAfterFirstMatch, _ := nodeParams["stopAfterFirstMatch"].(bool)
				if stopAfterFirstMatch {
					break
				}
			}
		}

		// Handle fallback for unmatched items
		if !matched {
			fallbackToLast, _ := nodeParams["fallbackToLast"].(bool)
			if fallbackToLast {
				outputItem := model.DataItem{
					JSON: item.JSON,
				}
				if outputItem.JSON == nil {
					outputItem.JSON = make(map[string]interface{})
				}
				outputItem.JSON["_switchRuleIndex"] = len(rules) // Indicates fallback
				outputData = append(outputData, outputItem)
			}
		}
	}

	return outputData, nil
}

// ExecuteMultiOutput routes each item to the output of the rule it matches:
// rule i is output i. With stopAfterFirstMatch unset, an item goes to every
// matching output. With fallbackToLast, unmatched items go to an extra
// output after the rules; otherwise they are dropped.
func (s *SwitchNode) ExecuteMultiOutput(inputData []model.DataItem, nodeParams map[string]interface{}) ([][]model.DataItem, error) {
	if isN8nSwitch(nodeParams) {
		return s.executeN8n(inputData, nodeParams)
	}
	rules, ok := nodeParams["rules"].([]interface{})
	if !ok || len(rules) == 0 {
		return nil, fmt.Errorf("switch rules are required")
	}
	stopAfterFirstMatch, _ := nodeParams["stopAfterFirstMatch"].(bool)
	fallbackToLast, _ := nodeParams["fallbackToLast"].(bool)

	outputs := make([][]model.DataItem, len(rules)+1)
	for i := range outputs {
		outputs[i] = []model.DataItem{}
	}
	for _, item := range inputData {
		context := &expressions.ExpressionContext{
			ActiveNodeName:      "Switch",
			Mode:                expressions.ModeManual,
			ConnectionInputData: []model.DataItem{item},
			Workflow:            &model.Workflow{Name: "Switch Processing"},
			AdditionalKeys:      &expressions.AdditionalKeys{ExecutionId: "switch-processing"},
		}
		matched := false
		for ruleIndex, rule := range rules {
			ruleMap, ok := rule.(map[string]interface{})
			if !ok {
				continue
			}
			matches, err := s.evaluateRule(ruleMap, context)
			if err != nil {
				return nil, fmt.Errorf("error evaluating rule %d: %w", ruleIndex, err)
			}
			if matches {
				outputs[ruleIndex] = append(outputs[ruleIndex], item)
				matched = true
				if stopAfterFirstMatch {
					break
				}
			}
		}
		if !matched && fallbackToLast {
			outputs[len(rules)] = append(outputs[len(rules)], item)
		}
	}
	return outputs, nil
}

// evaluateRule evaluates a single switch rule
func (s *SwitchNode) evaluateRule(rule map[string]interface{}, context *expressions.ExpressionContext) (bool, error) {
	// Get rule properties
	field, _ := rule["field"].(string)
	operation, _ := rule["operation"].(string)
	value := rule["value"]

	if field == "" || operation == "" {
		return false, fmt.Errorf("field and operation are required for switch rule")
	}

	// Resolve the field value
	fieldExpr := fmt.Sprintf("{{ %s }}", field)
	fieldValue, err := s.evaluator.EvaluateExpression(fieldExpr, context)
	if err != nil {
		return false, fmt.Errorf("failed to resolve field %s: %w", field, err)
	}

	// Perform the comparison based on operation
	return s.compareValues(fieldValue, operation, value)
}

// compareValues compares two values based on the specified operation
func (s *SwitchNode) compareValues(fieldValue interface{}, operation string, expectedValue interface{}) (bool, error) {
	switch operation {
	case "equal":
		return s.isEqual(fieldValue, expectedValue), nil
	case "notEqual":
		return !s.isEqual(fieldValue, expectedValue), nil
	case "contains":
		return s.contains(fieldValue, expectedValue), nil
	case "notContains":
		return !s.contains(fieldValue, expectedValue), nil
	case "startsWith":
		return s.startsWith(fieldValue, expectedValue), nil
	case "endsWith":
		return s.endsWith(fieldValue, expectedValue), nil
	case "regex":
		return s.matchesRegex(fieldValue, expectedValue)
	case "greater":
		return s.isGreater(fieldValue, expectedValue), nil
	case "greaterEqual":
		return s.isGreaterOrEqual(fieldValue, expectedValue), nil
	case "smaller":
		return s.isSmaller(fieldValue, expectedValue), nil
	case "smallerEqual":
		return s.isSmallerOrEqual(fieldValue, expectedValue), nil
	case "isEmpty":
		return s.isEmpty(fieldValue), nil
	case "isNotEmpty":
		return !s.isEmpty(fieldValue), nil
	default:
		return false, fmt.Errorf("unsupported operation: %s", operation)
	}
}

// Helper functions for comparisons
func (s *SwitchNode) isEqual(a, b interface{}) bool {
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

func (s *SwitchNode) contains(haystack, needle interface{}) bool {
	haystackStr := fmt.Sprintf("%v", haystack)
	needleStr := fmt.Sprintf("%v", needle)
	return strings.Contains(strings.ToLower(haystackStr), strings.ToLower(needleStr))
}

func (s *SwitchNode) startsWith(value, prefix interface{}) bool {
	valueStr := fmt.Sprintf("%v", value)
	prefixStr := fmt.Sprintf("%v", prefix)
	return strings.HasPrefix(strings.ToLower(valueStr), strings.ToLower(prefixStr))
}

func (s *SwitchNode) endsWith(value, suffix interface{}) bool {
	valueStr := fmt.Sprintf("%v", value)
	suffixStr := fmt.Sprintf("%v", suffix)
	return strings.HasSuffix(strings.ToLower(valueStr), strings.ToLower(suffixStr))
}

func (s *SwitchNode) matchesRegex(value, pattern interface{}) (bool, error) {
	valueStr := fmt.Sprintf("%v", value)
	patternStr := fmt.Sprintf("%v", pattern)

	regex, err := regexp.Compile(patternStr)
	if err != nil {
		return false, fmt.Errorf("invalid regex pattern: %w", err)
	}

	return regex.MatchString(valueStr), nil
}

func (s *SwitchNode) isGreater(a, b interface{}) bool {
	aNum, aErr := s.toNumber(a)
	bNum, bErr := s.toNumber(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return aNum > bNum
}

func (s *SwitchNode) isGreaterOrEqual(a, b interface{}) bool {
	aNum, aErr := s.toNumber(a)
	bNum, bErr := s.toNumber(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return aNum >= bNum
}

func (s *SwitchNode) isSmaller(a, b interface{}) bool {
	aNum, aErr := s.toNumber(a)
	bNum, bErr := s.toNumber(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return aNum < bNum
}

func (s *SwitchNode) isSmallerOrEqual(a, b interface{}) bool {
	aNum, aErr := s.toNumber(a)
	bNum, bErr := s.toNumber(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return aNum <= bNum
}

func (s *SwitchNode) isEmpty(value interface{}) bool {
	if value == nil {
		return true
	}

	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	default:
		return false
	}
}

func (s *SwitchNode) toNumber(value interface{}) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case string:
		return strconv.ParseFloat(v, 64)
	default:
		return 0, fmt.Errorf("cannot convert %T to number", value)
	}
}

// ValidateParameters validates Switch node parameters
func (s *SwitchNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return fmt.Errorf("parameters cannot be nil")
	}
	if isN8nSwitch(params) {
		mode, _ := params["mode"].(string)
		switch mode {
		case "", "rules":
			rules, err := n8nSwitchRules(params)
			if err != nil {
				return err
			}
			for i, filter := range rules {
				if err := validateN8nFilter(filter); err != nil {
					return fmt.Errorf("rule %d: %w", i, err)
				}
			}
		case "expression":
			if _, ok := params["output"]; !ok {
				return fmt.Errorf("output is required in expression mode")
			}
		default:
			return fmt.Errorf("unsupported mode %q", mode)
		}
		return nil
	}
	rules, ok := params["rules"].([]interface{})
	if !ok {
		return fmt.Errorf("rules parameter is required")
	}

	if len(rules) == 0 {
		return fmt.Errorf("at least one rule is required")
	}

	// Validate each rule
	for i, rule := range rules {
		ruleMap, ok := rule.(map[string]interface{})
		if !ok {
			return fmt.Errorf("rule %d must be an object", i)
		}

		field, ok := ruleMap["field"].(string)
		if !ok || field == "" {
			return fmt.Errorf("rule %d: field is required", i)
		}

		operation, ok := ruleMap["operation"].(string)
		if !ok || operation == "" {
			return fmt.Errorf("rule %d: operation is required", i)
		}

		validOperations := map[string]bool{
			"equal": true, "notEqual": true, "contains": true, "notContains": true,
			"startsWith": true, "endsWith": true, "regex": true,
			"greater": true, "greaterEqual": true, "smaller": true, "smallerEqual": true,
			"isEmpty": true, "isNotEmpty": true,
		}

		if !validOperations[operation] {
			return fmt.Errorf("rule %d: invalid operation %s", i, operation)
		}

		// Value is required for most operations
		needsValue := map[string]bool{
			"isEmpty": false, "isNotEmpty": false,
		}
		if !needsValue[operation] && operation != "isEmpty" && operation != "isNotEmpty" {
			if _, ok := ruleMap["value"]; !ok {
				return fmt.Errorf("rule %d: value is required for operation %s", i, operation)
			}
		}
	}

	return nil
}
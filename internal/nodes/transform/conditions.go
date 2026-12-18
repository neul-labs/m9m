package transform

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
)

// ConditionEvaluator provides shared condition evaluation logic for Filter and IF nodes.
type ConditionEvaluator struct{}

// ValidOperators is the set of supported operators in the flat m9m condition
// shape ({leftValue, operator: "greaterThan", rightValue}).
var ValidOperators = map[string]bool{
	"equals":             true,
	"notEquals":          true,
	"contains":           true,
	"notContains":        true,
	"startsWith":         true,
	"endsWith":           true,
	"regex":              true,
	"exists":             true,
	"notExists":          true,
	"greaterThan":        true,
	"lessThan":           true,
	"greaterThanOrEqual": true,
	"lessThanOrEqual":    true,
	"between":            true,
	"empty":              true,
	"notEmpty":           true,
}

// conditionSet is a parsed set of conditions in any of the shapes n8n and
// m9m use.
type conditionSet struct {
	conditions    []map[string]interface{}
	combinator    string // "and" | "or"
	caseSensitive bool
	nested        bool // n8n IF/Filter v2 shape: operator is an object
}

// parseConditionSet reads the conditions of an IF or Filter node. Shapes:
//
//   - m9m flat: conditions: [{leftValue, operator: "equals", rightValue}], combiner
//   - n8n IF/Filter v2: conditions: {options: {caseSensitive, ...},
//     conditions: [{leftValue, rightValue, operator: {type, operation}}], combinator}
//   - n8n IF v1: conditions: {string: [{value1, operation, value2}], number: [...],
//     boolean: [...], dateTime: [...]}, combineOperation: "all" | "any"
func parseConditionSet(params map[string]interface{}) (*conditionSet, error) {
	raw, ok := params["conditions"]
	if !ok {
		return nil, fmt.Errorf("conditions parameter is required")
	}
	set := &conditionSet{combinator: "and", caseSensitive: true}

	switch c := raw.(type) {
	case []interface{}:
		if combiner, ok := params["combiner"].(string); ok && combiner != "" {
			set.combinator = combiner
		}
		for i, cond := range c {
			m, ok := cond.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("condition %d must be an object", i)
			}
			set.conditions = append(set.conditions, m)
		}
		return set, nil

	case map[string]interface{}:
		if inner, ok := c["conditions"]; ok {
			list, ok := inner.([]interface{})
			if !ok {
				return nil, fmt.Errorf("conditions.conditions must be an array")
			}
			set.nested = true
			if comb, ok := c["combinator"].(string); ok && comb != "" {
				set.combinator = comb
			}
			if opts, ok := c["options"].(map[string]interface{}); ok {
				if cs, ok := opts["caseSensitive"].(bool); ok {
					set.caseSensitive = cs
				}
			}
			// IF v2.2 moved caseSensitive to options.ignoreCase.
			if opts, ok := params["options"].(map[string]interface{}); ok {
				if ic, ok := opts["ignoreCase"].(bool); ok && ic {
					set.caseSensitive = false
				}
			}
			for i, cond := range list {
				m, ok := cond.(map[string]interface{})
				if !ok {
					return nil, fmt.Errorf("condition %d must be an object", i)
				}
				set.conditions = append(set.conditions, m)
			}
			return set, nil
		}
		// IF v1: typed groups.
		set.nested = true
		if op, ok := params["combineOperation"].(string); ok && op == "any" {
			set.combinator = "or"
		}
		for _, kind := range []string{"boolean", "dateTime", "number", "string"} {
			list, _ := c[kind].([]interface{})
			for _, cond := range list {
				m, ok := cond.(map[string]interface{})
				if !ok {
					continue
				}
				set.conditions = append(set.conditions, convertV1Condition(kind, m))
			}
		}
		return set, nil
	}
	return nil, fmt.Errorf("conditions must be an array or an object")
}

// v1Operations maps IF v1 operation names onto v2 ones.
var v1Operations = map[string]string{
	"equal": "equals", "notEqual": "notEquals",
	"smaller": "lt", "smallerEqual": "lte", "larger": "gt", "largerEqual": "gte",
	"isEmpty": "empty", "isNotEmpty": "notEmpty",
	"after": "after", "before": "before",
}

func convertV1Condition(kind string, c map[string]interface{}) map[string]interface{} {
	op, _ := c["operation"].(string)
	if op == "" {
		op = "equal"
	}
	if mapped, ok := v1Operations[op]; ok {
		op = mapped
	}
	return map[string]interface{}{
		"leftValue":  c["value1"],
		"rightValue": c["value2"],
		"operator":   map[string]interface{}{"type": kind, "operation": op},
	}
}

// ValidateConditions validates the conditions array and combiner of the flat shape.
func ValidateConditions(conditions interface{}, combiner string) error {
	conditionsArr, ok := conditions.([]interface{})
	if !ok {
		return fmt.Errorf("conditions must be an array")
	}

	for i, condition := range conditionsArr {
		conditionMap, ok := condition.(map[string]interface{})
		if !ok {
			return fmt.Errorf("condition %d must be an object", i)
		}

		if _, ok := conditionMap["leftValue"]; !ok {
			return fmt.Errorf("condition %d missing 'leftValue' field", i)
		}
		if _, ok := conditionMap["rightValue"]; !ok {
			return fmt.Errorf("condition %d missing 'rightValue' field", i)
		}
		if _, ok := conditionMap["operator"]; !ok {
			return fmt.Errorf("condition %d missing 'operator' field", i)
		}

		operator, ok := conditionMap["operator"].(string)
		if !ok {
			return fmt.Errorf("condition %d operator must be a string", i)
		}
		if !ValidOperators[operator] {
			return fmt.Errorf("condition %d has invalid operator: %s", i, operator)
		}
	}

	if combiner != "and" && combiner != "or" {
		return fmt.Errorf("combiner must be 'and' or 'or'")
	}

	return nil
}

// validateConditionParams validates IF/Filter parameters in any supported shape.
func validateConditionParams(params map[string]interface{}) error {
	raw, ok := params["conditions"]
	if !ok {
		return fmt.Errorf("conditions parameter is required")
	}
	if list, ok := raw.([]interface{}); ok {
		combiner := "and"
		if c, ok := params["combiner"].(string); ok && c != "" {
			combiner = c
		}
		return ValidateConditions(list, combiner)
	}
	set, err := parseConditionSet(params)
	if err != nil {
		return err
	}
	if set.combinator != "and" && set.combinator != "or" {
		return fmt.Errorf("combinator must be 'and' or 'or'")
	}
	for i, c := range set.conditions {
		op, ok := c["operator"].(map[string]interface{})
		if !ok {
			return fmt.Errorf("condition %d operator must be an object with type and operation", i)
		}
		if _, ok := op["operation"].(string); !ok {
			return fmt.Errorf("condition %d operator is missing 'operation'", i)
		}
	}
	return nil
}

// evaluateConditionSet decides whether items[index] passes the set.
// Expressions in leftValue/rightValue are evaluated against that item.
func evaluateConditionSet(set *conditionSet, nodeName string, items []model.DataItem, index int) (bool, error) {
	if len(set.conditions) == 0 {
		return true, nil
	}
	for _, cond := range set.conditions {
		var (
			result bool
			err    error
		)
		if set.nested {
			result, err = evaluateNestedCondition(set, cond, nodeName, items, index)
		} else {
			result, err = evaluateFlatCondition(cond, nodeName, items, index)
		}
		if err != nil {
			return false, err
		}
		if set.combinator == "or" && result {
			return true, nil
		}
		if set.combinator != "or" && !result {
			return false, nil
		}
	}
	return set.combinator != "or", nil
}

// EvaluateConditions evaluates flat-shape conditions against a data item.
func EvaluateConditions(item model.DataItem, conditions []interface{}, combiner string) bool {
	set := &conditionSet{combinator: combiner, caseSensitive: true}
	for _, c := range conditions {
		m, ok := c.(map[string]interface{})
		if !ok {
			if combiner == "and" {
				return false
			}
			continue
		}
		set.conditions = append(set.conditions, m)
	}
	ok, err := evaluateConditionSet(set, "IF", []model.DataItem{item}, 0)
	return err == nil && ok
}

func evaluateFlatCondition(condition map[string]interface{}, nodeName string, items []model.DataItem, index int) (bool, error) {
	item := items[index]
	operator, _ := condition["operator"].(string)
	if operator == "" {
		operator = "equals"
	}

	leftResolved, err := resolveConditionOperand(condition["leftValue"], item, nodeName, items, index)
	if err != nil {
		return false, err
	}
	rightResolved, err := resolveItemParam(condition["rightValue"], nodeName, items, index)
	if err != nil {
		return false, err
	}

	switch operator {
	case "exists":
		return leftResolved != nil, nil
	case "notExists":
		return leftResolved == nil, nil
	case "empty":
		return condIsEmpty(leftResolved), nil
	case "notEmpty":
		return !condIsEmpty(leftResolved), nil
	}

	if leftResolved == nil || rightResolved == nil {
		return false, nil
	}

	switch operator {
	case "equals":
		return condEquals(leftResolved, rightResolved), nil
	case "notEquals":
		return !condEquals(leftResolved, rightResolved), nil
	case "contains":
		return condContains(leftResolved, rightResolved), nil
	case "notContains":
		return !condContains(leftResolved, rightResolved), nil
	case "startsWith":
		return strings.HasPrefix(condString(leftResolved), condString(rightResolved)), nil
	case "endsWith":
		return strings.HasSuffix(condString(leftResolved), condString(rightResolved)), nil
	case "regex":
		match, err := regexp.MatchString(condString(rightResolved), condString(leftResolved))
		return err == nil && match, nil
	case "greaterThan":
		return condCompare(leftResolved, rightResolved, func(l, r float64) bool { return l > r }), nil
	case "lessThan":
		return condCompare(leftResolved, rightResolved, func(l, r float64) bool { return l < r }), nil
	case "greaterThanOrEqual":
		return condCompare(leftResolved, rightResolved, func(l, r float64) bool { return l >= r }), nil
	case "lessThanOrEqual":
		return condCompare(leftResolved, rightResolved, func(l, r float64) bool { return l <= r }), nil
	case "between":
		return condBetween(leftResolved, rightResolved), nil
	default:
		return false, nil
	}
}

// resolveConditionOperand resolves a flat-shape leftValue: "$json.a.b" is a
// path into the item, anything else is an n8n parameter value.
func resolveConditionOperand(value interface{}, item model.DataItem, nodeName string, items []model.DataItem, index int) (interface{}, error) {
	if s, ok := value.(string); ok && strings.HasPrefix(s, "$json.") {
		return getValueAtPath(item.JSON, strings.TrimPrefix(s, "$json.")), nil
	}
	return resolveItemParam(value, nodeName, items, index)
}

// evaluateNestedCondition evaluates one n8n v2 condition
// {leftValue, rightValue, operator: {type, operation}}.
func evaluateNestedCondition(set *conditionSet, condition map[string]interface{}, nodeName string, items []model.DataItem, index int) (bool, error) {
	op, _ := condition["operator"].(map[string]interface{})
	typ, _ := op["type"].(string)
	operation, _ := op["operation"].(string)
	if typ == "" {
		typ = "string"
	}

	left, err := resolveItemParam(condition["leftValue"], nodeName, items, index)
	if err != nil {
		return false, err
	}
	right, err := resolveItemParam(condition["rightValue"], nodeName, items, index)
	if err != nil {
		return false, err
	}

	// Operations shared by every type.
	switch operation {
	case "exists":
		return left != nil, nil
	case "notExists":
		return left == nil, nil
	case "empty":
		return condIsEmpty(left), nil
	case "notEmpty":
		return !condIsEmpty(left), nil
	}

	switch typ {
	case "string":
		return evalStringOp(operation, left, right, set.caseSensitive)
	case "number":
		return evalNumberOp(operation, left, right)
	case "boolean":
		return evalBooleanOp(operation, left, right)
	case "dateTime":
		return evalDateTimeOp(operation, left, right)
	case "array":
		return evalArrayOp(operation, left, right, set.caseSensitive)
	case "object", "any":
		switch operation {
		case "equals":
			return reflect.DeepEqual(normaliseForCompare(left), normaliseForCompare(right)), nil
		case "notEquals":
			return !reflect.DeepEqual(normaliseForCompare(left), normaliseForCompare(right)), nil
		}
	}
	return false, fmt.Errorf("unsupported condition operator %s:%s", typ, operation)
}

func evalStringOp(operation string, left, right interface{}, caseSensitive bool) (bool, error) {
	l, r := condString(left), condString(right)
	if !caseSensitive && operation != "regex" && operation != "notRegex" {
		l, r = strings.ToLower(l), strings.ToLower(r)
	}
	switch operation {
	case "equals":
		return l == r, nil
	case "notEquals":
		return l != r, nil
	case "contains":
		return strings.Contains(l, r), nil
	case "notContains":
		return !strings.Contains(l, r), nil
	case "startsWith":
		return strings.HasPrefix(l, r), nil
	case "notStartsWith":
		return !strings.HasPrefix(l, r), nil
	case "endsWith":
		return strings.HasSuffix(l, r), nil
	case "notEndsWith":
		return !strings.HasSuffix(l, r), nil
	case "regex", "notRegex":
		re, err := compileN8nRegex(r, caseSensitive)
		if err != nil {
			return false, fmt.Errorf("invalid regex %q: %w", r, err)
		}
		return re.MatchString(l) == (operation == "regex"), nil
	}
	return false, fmt.Errorf("unsupported string operation: %s", operation)
}

// compileN8nRegex accepts both "pattern" and JavaScript-style "/pattern/flags".
func compileN8nRegex(pattern string, caseSensitive bool) (*regexp.Regexp, error) {
	flags := ""
	if strings.HasPrefix(pattern, "/") {
		if end := strings.LastIndex(pattern, "/"); end > 0 {
			flags = pattern[end+1:]
			pattern = pattern[1:end]
		}
	}
	if strings.Contains(flags, "i") || !caseSensitive {
		pattern = "(?i)" + pattern
	}
	return regexp.Compile(pattern)
}

func evalNumberOp(operation string, left, right interface{}) (bool, error) {
	l, lok := condToFloat64(left)
	r, rok := condToFloat64(right)
	if !lok || !rok {
		return false, nil
	}
	switch operation {
	case "equals":
		return l == r, nil
	case "notEquals":
		return l != r, nil
	case "gt":
		return l > r, nil
	case "gte":
		return l >= r, nil
	case "lt":
		return l < r, nil
	case "lte":
		return l <= r, nil
	}
	return false, fmt.Errorf("unsupported number operation: %s", operation)
}

func evalBooleanOp(operation string, left, right interface{}) (bool, error) {
	l, lok := condToBool(left)
	switch operation {
	case "true":
		return lok && l, nil
	case "false":
		return lok && !l, nil
	case "equals", "notEquals":
		r, rok := condToBool(right)
		if !lok || !rok {
			return false, nil
		}
		return (l == r) == (operation == "equals"), nil
	}
	return false, fmt.Errorf("unsupported boolean operation: %s", operation)
}

func evalDateTimeOp(operation string, left, right interface{}) (bool, error) {
	l, lok := condToTime(left)
	r, rok := condToTime(right)
	if !lok || !rok {
		return false, nil
	}
	switch operation {
	case "equals":
		return l.Equal(r), nil
	case "notEquals":
		return !l.Equal(r), nil
	case "after":
		return l.After(r), nil
	case "before":
		return l.Before(r), nil
	case "afterOrEquals":
		return !l.Before(r), nil
	case "beforeOrEquals":
		return !l.After(r), nil
	}
	return false, fmt.Errorf("unsupported dateTime operation: %s", operation)
}

func evalArrayOp(operation string, left, right interface{}, caseSensitive bool) (bool, error) {
	arr, ok := left.([]interface{})
	if !ok {
		return false, nil
	}
	contains := func() bool {
		for _, v := range arr {
			if caseSensitive && condEquals(v, right) {
				return true
			}
			if !caseSensitive && strings.EqualFold(condString(v), condString(right)) {
				return true
			}
		}
		return false
	}
	n := float64(len(arr))
	r, _ := condToFloat64(right)
	switch operation {
	case "contains":
		return contains(), nil
	case "notContains":
		return !contains(), nil
	case "lengthEquals":
		return n == r, nil
	case "lengthNotEquals":
		return n != r, nil
	case "lengthGt":
		return n > r, nil
	case "lengthGte":
		return n >= r, nil
	case "lengthLt":
		return n < r, nil
	case "lengthLte":
		return n <= r, nil
	}
	return false, fmt.Errorf("unsupported array operation: %s", operation)
}

func resolveValue(data map[string]interface{}, value interface{}) interface{} {
	strValue, ok := value.(string)
	if !ok || !strings.HasPrefix(strValue, "$json.") {
		return value
	}
	path := strings.TrimPrefix(strValue, "$json.")
	return getValueAtPath(data, path)
}

func getValueAtPath(data map[string]interface{}, path string) interface{} {
	if path == "" {
		return data
	}
	parts := strings.Split(path, ".")
	current := data
	for i, part := range parts {
		if i == len(parts)-1 {
			return current[part]
		}
		next, ok := current[part].(map[string]interface{})
		if !ok {
			return nil
		}
		current = next
	}
	return nil
}

func condIsEmpty(value interface{}) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case string:
		return v == ""
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	case bool:
		return !v
	}
	if f, ok := condToFloat64Strict(value); ok {
		return f == 0
	}
	return false
}

// condString renders a value the way JavaScript's String() would for the
// common cases: whole floats without a decimal point, objects as JSON.
func condString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case map[string]interface{}, []interface{}:
		b, err := json.Marshal(x)
		if err == nil {
			return string(b)
		}
	}
	return fmt.Sprintf("%v", v)
}

func condEquals(left, right interface{}) bool {
	if l, ok := condToFloat64Strict(left); ok {
		if r, ok := condToFloat64Strict(right); ok {
			return l == r
		}
	}
	return condString(left) == condString(right)
}

func condContains(left, right interface{}) bool {
	return strings.Contains(condString(left), condString(right))
}

func condCompare(left, right interface{}, cmp func(float64, float64) bool) bool {
	l, lok := condToFloat64(left)
	r, rok := condToFloat64(right)
	if !lok || !rok {
		return false
	}
	return cmp(l, r)
}

// condToFloat64Strict converts Go numeric kinds (goja yields int64 for whole
// numbers, JSON decoding yields float64) to float64. Strings are not parsed.
func condToFloat64Strict(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

// condToFloat64 converts numbers and numeric strings to float64.
func condToFloat64(value interface{}) (float64, bool) {
	if f, ok := condToFloat64Strict(value); ok {
		return f, true
	}
	if s, ok := value.(string); ok {
		if num, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return num, true
		}
	}
	return 0, false
}

func condToBool(value interface{}) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no", "":
			return false, true
		}
		return false, false
	case nil:
		return false, false
	}
	if f, ok := condToFloat64Strict(value); ok {
		return f != 0, true
	}
	return false, false
}

var condTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func condToTime(value interface{}) (time.Time, bool) {
	switch v := value.(type) {
	case time.Time:
		return v, true
	case string:
		s := strings.TrimSpace(v)
		for _, layout := range condTimeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}
	if f, ok := condToFloat64Strict(value); ok {
		return time.UnixMilli(int64(f)), true // JavaScript timestamps are milliseconds
	}
	return time.Time{}, false
}

// normaliseForCompare makes int64/float64 comparisons deep-equal friendly.
func normaliseForCompare(v interface{}) interface{} {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out interface{}
	if json.Unmarshal(b, &out) != nil {
		return v
	}
	return out
}

func condBetween(left, right interface{}) bool {
	rightStr := condString(right)
	parts := strings.Split(rightStr, ",")
	if len(parts) != 2 {
		return false
	}
	min, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	max, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return false
	}
	leftNum, ok := condToFloat64(left)
	if !ok {
		return false
	}
	return leftNum >= min && leftNum <= max
}

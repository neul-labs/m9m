package transform

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
)

// This file evaluates n8n's "filter" parameter, the conditions object used
// by IF (v2+), Switch (v3+) and Filter (v2+):
//
//	{
//	  "options":    {"caseSensitive": true, "leftValue": "", "typeValidation": "strict", "version": 2},
//	  "conditions": [{"id": "...", "leftValue": "={{ $json.status }}", "rightValue": "open",
//	                  "operator": {"type": "string", "operation": "equals"}}],
//	  "combinator": "and"
//	}
//
// Values that start with "=" are n8n expressions and are evaluated against
// each item; anything else is a literal.

// n8nFilterOperations lists the operations n8n offers per operator type.
var n8nFilterOperations = map[string]map[string]bool{
	"string": setOf("exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "contains", "notContains",
		"startsWith", "notStartsWith", "endsWith", "notEndsWith", "regex", "notRegex"),
	"number":   setOf("exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "gt", "lt", "gte", "lte"),
	"dateTime": setOf("exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "after", "before", "afterOrEquals", "beforeOrEquals"),
	"boolean":  setOf("exists", "notExists", "empty", "notEmpty", "true", "false", "equals", "notEquals"),
	"array": setOf("exists", "notExists", "empty", "notEmpty", "contains", "notContains",
		"lengthEquals", "lengthNotEquals", "lengthGt", "lengthLt", "lengthGte", "lengthLte"),
	"object": setOf("exists", "notExists", "empty", "notEmpty"),
}

func setOf(values ...string) map[string]bool {
	m := make(map[string]bool, len(values))
	for _, v := range values {
		m[v] = true
	}
	return m
}

// n8nFilterSettings are the node-level overrides IF and Switch apply on top
// of the filter's own options.
type n8nFilterSettings struct {
	ignoreCase bool // IF/Switch "Ignore Case" option
	loose      bool // IF/Switch "Convert types where required"
}

// asN8nFilter returns v as an n8n filter object, if it is one.
func asN8nFilter(v interface{}) (map[string]interface{}, bool) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, false
	}
	if _, ok := m["conditions"]; !ok {
		return nil, false
	}
	return m, true
}

// validateN8nFilter checks the structure and operators of a filter.
func validateN8nFilter(filter map[string]interface{}) error {
	conds, ok := filter["conditions"].([]interface{})
	if !ok {
		return fmt.Errorf("conditions.conditions must be a list")
	}
	if c, ok := filter["combinator"]; ok {
		if s, _ := c.(string); s != "and" && s != "or" {
			return fmt.Errorf("combinator must be \"and\" or \"or\"")
		}
	}
	for i, raw := range conds {
		cond, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("condition %d must be an object", i)
		}
		opType, operation, err := n8nOperator(cond)
		if err != nil {
			return fmt.Errorf("condition %d: %w", i, err)
		}
		ops, ok := n8nFilterOperations[opType]
		if !ok {
			return fmt.Errorf("condition %d: unsupported operator type %q", i, opType)
		}
		if !ops[operation] {
			return fmt.Errorf("condition %d: unsupported %s operation %q", i, opType, operation)
		}
	}
	return nil
}

func n8nOperator(cond map[string]interface{}) (string, string, error) {
	op, ok := cond["operator"].(map[string]interface{})
	if !ok {
		return "", "", fmt.Errorf("operator must be an object with type and operation")
	}
	opType, _ := op["type"].(string)
	operation, _ := op["operation"].(string)
	if opType == "" || operation == "" {
		return "", "", fmt.Errorf("operator needs a type and an operation")
	}
	return opType, operation, nil
}

// n8nFilterEvaluator evaluates filters against items.
type n8nFilterEvaluator struct {
	evaluator *expressions.GojaExpressionEvaluator
	nodeName  string
}

func newN8nFilterEvaluator(nodeName string) *n8nFilterEvaluator {
	return &n8nFilterEvaluator{
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
		nodeName:  nodeName,
	}
}

// resolve evaluates v if it is an n8n expression ("=..."), for item i.
func (f *n8nFilterEvaluator) resolve(v interface{}, items []model.DataItem, i int) (interface{}, error) {
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(s, "=") {
		return v, nil
	}
	ctx := &expressions.ExpressionContext{
		Workflow:            &model.Workflow{Name: f.nodeName},
		ActiveNodeName:      f.nodeName,
		ItemIndex:           i,
		ConnectionInputData: items,
		Mode:                expressions.ModeManual,
		AdditionalKeys:      &expressions.AdditionalKeys{},
	}
	out, err := f.evaluator.EvaluateExpression(s, ctx)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", s, err)
	}
	return out, nil
}

// matches reports whether item i passes the filter.
func (f *n8nFilterEvaluator) matches(filter map[string]interface{}, items []model.DataItem, i int, settings n8nFilterSettings) (bool, error) {
	conds, _ := filter["conditions"].([]interface{})
	combinator, _ := filter["combinator"].(string)
	if combinator == "" {
		combinator = "and"
	}

	caseSensitive := true
	loose := settings.loose
	if opts, ok := filter["options"].(map[string]interface{}); ok {
		if cs, ok := opts["caseSensitive"].(bool); ok {
			caseSensitive = cs
		}
		if tv, _ := opts["typeValidation"].(string); tv == "loose" {
			loose = true
		}
	}
	if settings.ignoreCase {
		caseSensitive = false
	}

	if len(conds) == 0 {
		return true, nil
	}
	for idx, raw := range conds {
		cond, ok := raw.(map[string]interface{})
		if !ok {
			return false, fmt.Errorf("condition %d must be an object", idx)
		}
		ok, err := f.matchCondition(cond, items, i, caseSensitive, loose)
		if err != nil {
			return false, fmt.Errorf("condition %d: %w", idx, err)
		}
		if combinator == "or" && ok {
			return true, nil
		}
		if combinator != "or" && !ok {
			return false, nil
		}
	}
	return combinator != "or", nil
}

func (f *n8nFilterEvaluator) matchCondition(cond map[string]interface{}, items []model.DataItem, i int, caseSensitive, loose bool) (bool, error) {
	opType, operation, err := n8nOperator(cond)
	if err != nil {
		return false, err
	}
	left, err := f.resolve(cond["leftValue"], items, i)
	if err != nil {
		return false, err
	}
	right, err := f.resolve(cond["rightValue"], items, i)
	if err != nil {
		return false, err
	}

	switch operation {
	case "exists":
		return left != nil, nil
	case "notExists":
		return left == nil, nil
	case "empty":
		return n8nIsEmpty(left), nil
	case "notEmpty":
		return !n8nIsEmpty(left), nil
	}

	// A value that cannot be read as the operator's type fails the node
	// under strict type validation (n8n's default) and fails the condition
	// under loose validation.
	typeErr := func(which string, v interface{}) (bool, error) {
		if loose {
			return false, nil
		}
		return false, fmt.Errorf("wrong type: %s value %v is not a %s (turn on \"Convert types where required\" to compare anyway)", which, v, opType)
	}

	switch opType {
	case "string":
		l, ok := n8nToString(left)
		if !ok {
			return typeErr("left", left)
		}
		r, ok := n8nToString(right)
		if !ok {
			return typeErr("right", right)
		}
		if operation == "regex" || operation == "notRegex" {
			re, err := n8nRegex(r, caseSensitive)
			if err != nil {
				return false, err
			}
			return re.MatchString(l) == (operation == "regex"), nil
		}
		if !caseSensitive {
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
		}

	case "number":
		l, ok := n8nToNumber(left)
		if !ok {
			return typeErr("left", left)
		}
		r, ok := n8nToNumber(right)
		if !ok {
			return typeErr("right", right)
		}
		switch operation {
		case "equals":
			return l == r, nil
		case "notEquals":
			return l != r, nil
		case "gt":
			return l > r, nil
		case "lt":
			return l < r, nil
		case "gte":
			return l >= r, nil
		case "lte":
			return l <= r, nil
		}

	case "dateTime":
		l, ok := n8nToTime(left)
		if !ok {
			return typeErr("left", left)
		}
		r, ok := n8nToTime(right)
		if !ok {
			return typeErr("right", right)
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

	case "boolean":
		l, ok := n8nToBool(left)
		if !ok {
			return typeErr("left", left)
		}
		switch operation {
		case "true":
			return l, nil
		case "false":
			return !l, nil
		}
		r, ok := n8nToBool(right)
		if !ok {
			return typeErr("right", right)
		}
		switch operation {
		case "equals":
			return l == r, nil
		case "notEquals":
			return l != r, nil
		}

	case "array":
		arr, ok := n8nToArray(left)
		if !ok {
			return typeErr("left", left)
		}
		switch operation {
		case "contains", "notContains":
			found := false
			for _, el := range arr {
				if n8nLooseEqual(el, right, caseSensitive) {
					found = true
					break
				}
			}
			return found == (operation == "contains"), nil
		}
		n, ok := n8nToNumber(right)
		if !ok {
			return typeErr("right", right)
		}
		length := float64(len(arr))
		switch operation {
		case "lengthEquals":
			return length == n, nil
		case "lengthNotEquals":
			return length != n, nil
		case "lengthGt":
			return length > n, nil
		case "lengthLt":
			return length < n, nil
		case "lengthGte":
			return length >= n, nil
		case "lengthLte":
			return length <= n, nil
		}
	}
	return false, fmt.Errorf("unsupported %s operation %q", opType, operation)
}

func n8nIsEmpty(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []interface{}:
		return len(x) == 0
	case map[string]interface{}:
		return len(x) == 0
	case float64:
		return math.IsNaN(x)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	}
	return false
}

func n8nToString(v interface{}) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case float32, int, int32, int64, uint, uint32, uint64:
		return fmt.Sprintf("%v", x), true
	}
	return "", false
}

func n8nToNumber(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func n8nToBool(v interface{}) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no", "":
			return false, true
		}
	case float64:
		return x != 0, true
	case int64:
		return x != 0, true
	case int:
		return x != 0, true
	}
	return false, false
}

func n8nToArray(v interface{}) ([]interface{}, bool) {
	if arr, ok := v.([]interface{}); ok {
		return arr, true
	}
	rv := reflect.ValueOf(v)
	if v != nil && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		out := make([]interface{}, rv.Len())
		for i := range out {
			out[i] = rv.Index(i).Interface()
		}
		return out, true
	}
	return nil, false
}

var n8nTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.000",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func n8nToTime(v interface{}) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		for _, layout := range n8nTimeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t, true
			}
		}
	default:
		if n, ok := n8nToNumber(v); ok {
			if _, isBool := v.(bool); !isBool {
				return time.UnixMilli(int64(n)).UTC(), true
			}
		}
	}
	return time.Time{}, false
}

// n8nRegex accepts "/pattern/flags" as well as a bare pattern.
func n8nRegex(s string, caseSensitive bool) (*regexp.Regexp, error) {
	pattern, flags := s, ""
	if strings.HasPrefix(s, "/") {
		if end := strings.LastIndex(s, "/"); end > 0 {
			pattern, flags = s[1:end], s[end+1:]
		}
	}
	prefix := ""
	if strings.Contains(flags, "i") || !caseSensitive {
		prefix += "i"
	}
	if strings.Contains(flags, "m") {
		prefix += "m"
	}
	if strings.Contains(flags, "s") {
		prefix += "s"
	}
	if prefix != "" {
		pattern = "(?" + prefix + ")" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex %q: %w", s, err)
	}
	return re, nil
}

func n8nLooseEqual(a, b interface{}, caseSensitive bool) bool {
	if an, ok := n8nToNumber(a); ok {
		if bn, ok := n8nToNumber(b); ok {
			_, aStr := a.(string)
			_, bStr := b.(string)
			if !aStr && !bStr {
				return an == bn
			}
		}
	}
	as, aok := n8nToString(a)
	bs, bok := n8nToString(b)
	if !aok || !bok {
		return reflect.DeepEqual(a, b)
	}
	if !caseSensitive {
		return strings.EqualFold(as, bs)
	}
	return as == bs
}

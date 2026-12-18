package transform

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	"github.com/dop251/goja"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// withPaired returns a shallow copy of item with pairedItem set to input
// index i, as n8n's item-list nodes do.
func withPaired(item model.DataItem, i int) model.DataItem {
	item.PairedItem = pairedIndex(i)
	return item
}

// resolveFirst resolves params against the first input item; item-list
// nodes take one set of parameters for the whole run.
func resolveFirst(params map[string]interface{}, nodeName string, items []model.DataItem) (map[string]interface{}, error) {
	return base.ResolveItemParams(params, nodeName, items, 0)
}

// ---------------------------------------------------------------- Limit

// LimitNode implements n8n's Limit node (n8n-nodes-base.limit, v1).
// Parameters: maxItems (default 1), keep ("firstItems" | "lastItems").
type LimitNode struct{ *base.BaseNode }

// NewLimitNode creates a Limit node.
func NewLimitNode() *LimitNode {
	return &LimitNode{base.NewBaseNode(base.NodeDescription{Name: "Limit", Description: "Restrict the number of items", Category: "Transform"})}
}

// Execute keeps the first or last maxItems items.
func (n *LimitNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	params, err := resolveFirst(nodeParams, "Limit", inputData)
	if err != nil {
		return nil, err
	}
	max := intOpt(params, "maxItems", 1)
	if max < 0 {
		max = 0
	}
	if max >= len(inputData) {
		return inputData, nil
	}
	if stringOpt(params, "keep", "firstItems") == "lastItems" {
		return inputData[len(inputData)-max:], nil
	}
	return inputData[:max], nil
}

// ----------------------------------------------------------------- Sort

// SortNode implements n8n's Sort node (n8n-nodes-base.sort, v1).
// type "simple" sorts by sortFieldsUi.sortField[] {fieldName, order};
// "random" shuffles; "code" runs a JavaScript comparator body that sees a
// and b (each {json, binary}) and returns a number.
type SortNode struct{ *base.BaseNode }

// NewSortNode creates a Sort node.
func NewSortNode() *SortNode {
	return &SortNode{base.NewBaseNode(base.NodeDescription{Name: "Sort", Description: "Change items order", Category: "Transform"})}
}

// ValidateParameters checks the sort type.
func (n *SortNode) ValidateParameters(params map[string]interface{}) error {
	switch t := stringOpt(params, "type", "simple"); t {
	case "simple", "random", "code":
		return nil
	default:
		return fmt.Errorf("unknown sort type %q", t)
	}
}

// Execute sorts the items.
func (n *SortNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	out := make([]model.DataItem, len(inputData))
	for i, it := range inputData {
		out[i] = withPaired(it, i)
	}
	switch stringOpt(nodeParams, "type", "simple") {
	case "random":
		rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		return out, nil
	case "code":
		return n.sortCode(out, stringOpt(nodeParams, "code", ""))
	}
	params, err := resolveFirst(nodeParams, "Sort", inputData)
	if err != nil {
		return nil, err
	}
	dot := !boolOpt(optionsOf(params, "options"), "disableDotNotation", false)
	fields := fixedCollection(params, "sortFieldsUi", "sortField")
	if len(fields) == 0 {
		return nil, fmt.Errorf("no sort field specified: add at least one field to sort by")
	}
	sort.SliceStable(out, func(i, j int) bool {
		for _, f := range fields {
			name := stringOpt(f, "fieldName", "")
			a, _ := getField(out[i].JSON, name, dot)
			b, _ := getField(out[j].JSON, name, dot)
			c := compareValues(a, b)
			if c == 0 {
				continue
			}
			if stringOpt(f, "order", "ascending") == "descending" {
				return c > 0
			}
			return c < 0
		}
		return false
	})
	return out, nil
}

func (n *SortNode) sortCode(items []model.DataItem, code string) ([]model.DataItem, error) {
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("sort code is empty")
	}
	vm := goja.New()
	fnVal, err := vm.RunString("(function(a, b) {\n" + code + "\n})")
	if err != nil {
		return nil, fmt.Errorf("sort code does not compile: %v", err)
	}
	fn, ok := goja.AssertFunction(fnVal)
	if !ok {
		return nil, fmt.Errorf("sort code is not a function body")
	}
	toJS := func(it model.DataItem) goja.Value {
		obj := map[string]interface{}{"json": it.JSON}
		if it.Binary != nil {
			obj["binary"] = it.Binary
		}
		return vm.ToValue(obj)
	}
	var callErr error
	sort.SliceStable(items, func(i, j int) bool {
		if callErr != nil {
			return false
		}
		res, err := fn(goja.Undefined(), toJS(items[i]), toJS(items[j]))
		if err != nil {
			callErr = err
			return false
		}
		return res.ToFloat() < 0
	})
	if callErr != nil {
		return nil, fmt.Errorf("sort code failed: %v", callErr)
	}
	return items, nil
}

// ------------------------------------------------------ Remove Duplicates

// RemoveDuplicatesNode implements n8n's Remove Duplicates node
// (n8n-nodes-base.removeDuplicates, v1, v1.1 and v2's
// removeDuplicateInputItems operation). compare is "allFields",
// "allFieldsExcept" (fieldsToExclude) or "selectedFields"
// (fieldsToCompare); options.removeOtherFields and
// options.disableDotNotation are honoured. v2's cross-execution operations
// need persistent state and return an error.
type RemoveDuplicatesNode struct{ *base.BaseNode }

// NewRemoveDuplicatesNode creates a Remove Duplicates node.
func NewRemoveDuplicatesNode() *RemoveDuplicatesNode {
	return &RemoveDuplicatesNode{base.NewBaseNode(base.NodeDescription{Name: "Remove Duplicates", Description: "Delete items with matching field values", Category: "Transform"})}
}

// ValidateParameters checks the operation.
func (n *RemoveDuplicatesNode) ValidateParameters(params map[string]interface{}) error {
	switch op := stringOpt(params, "operation", "removeDuplicateInputItems"); op {
	case "removeDuplicateInputItems":
		return nil
	case "removeItemsRepeatedWithinPreviousExecutions", "clearDeduplicationHistory":
		return fmt.Errorf("remove duplicates operation %q needs cross-execution deduplication storage, which m9m does not support yet", op)
	default:
		return fmt.Errorf("unknown remove duplicates operation %q", op)
	}
}

// fieldList reads a v1 fixedCollection ({fields: [{fieldName}]}) or a
// v1.1+ comma-separated string.
func fieldList(v interface{}) []string {
	if m, ok := v.(map[string]interface{}); ok {
		var out []string
		if fs, ok := m["fields"].([]interface{}); ok {
			for _, f := range fs {
				if fm, ok := f.(map[string]interface{}); ok {
					if s := strings.TrimSpace(stringOpt(fm, "fieldName", "")); s != "" {
						out = append(out, s)
					}
				}
			}
		}
		return out
	}
	return splitCommaList(v)
}

// Execute removes duplicate items.
func (n *RemoveDuplicatesNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	params, err := resolveFirst(nodeParams, "Remove Duplicates", inputData)
	if err != nil {
		return nil, err
	}
	opts := optionsOf(params, "options")
	dot := !boolOpt(opts, "disableDotNotation", false)
	compare := stringOpt(params, "compare", "allFields")
	var fields []string
	switch compare {
	case "allFieldsExcept":
		fields = fieldList(params["fieldsToExclude"])
	case "selectedFields":
		fields = fieldList(params["fieldsToCompare"])
		if len(fields) == 0 {
			return nil, fmt.Errorf("no fields specified: enter the fields to compare")
		}
	case "allFields":
	default:
		return nil, fmt.Errorf("unknown compare mode %q", compare)
	}

	seen := map[string]bool{}
	var out []model.DataItem
	for i, it := range inputData {
		var key interface{}
		switch compare {
		case "allFields":
			key = it.JSON
		case "allFieldsExcept":
			c := deepCopyMap(it.JSON)
			for _, f := range fields {
				deleteField(c, f, dot)
			}
			key = c
		case "selectedFields":
			vals := make([]interface{}, len(fields))
			for k, f := range fields {
				vals[k], _ = getField(it.JSON, f, dot)
			}
			key = vals
		}
		s := stableString(key)
		if seen[s] {
			continue
		}
		seen[s] = true
		item := withPaired(it, i)
		if compare == "selectedFields" && boolOpt(opts, "removeOtherFields", false) {
			j := map[string]interface{}{}
			for _, f := range fields {
				if v, ok := getField(it.JSON, f, dot); ok {
					setField(j, f, deepCopyJSON(v), dot)
				}
			}
			item.JSON = j
		}
		out = append(out, item)
	}
	if out == nil {
		out = []model.DataItem{}
	}
	return out, nil
}

// ------------------------------------------------------------ Split Out

// SplitOutNode implements n8n's Split Out node (n8n-nodes-base.splitOut,
// v1). fieldToSplitOut may list several comma-separated fields, split in
// parallel. include is "noOtherFields", "allOtherFields" or
// "selectedOtherFields" (fieldsToInclude). Options: destinationFieldName,
// disableDotNotation, includeBinary.
type SplitOutNode struct{ *base.BaseNode }

// NewSplitOutNode creates a Split Out node.
func NewSplitOutNode() *SplitOutNode {
	return &SplitOutNode{base.NewBaseNode(base.NodeDescription{Name: "Split Out", Description: "Turn a list inside item(s) into separate items", Category: "Transform"})}
}

// Execute splits list fields into items.
func (n *SplitOutNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	out := []model.DataItem{}
	found := false
	for i, it := range inputData {
		params, err := base.ResolveItemParams(nodeParams, "Split Out", inputData, i)
		if err != nil {
			return nil, err
		}
		opts := optionsOf(params, "options")
		dot := !boolOpt(opts, "disableDotNotation", false)
		fields := splitCommaList(params["fieldToSplitOut"])
		if len(fields) == 0 {
			return nil, fmt.Errorf("fieldToSplitOut is required")
		}
		dests := splitCommaList(opts["destinationFieldName"])
		include := stringOpt(params, "include", "noOtherFields")

		lists := make([][]interface{}, len(fields))
		maxLen := 0
		for k, f := range fields {
			v, ok := getField(it.JSON, f, dot)
			if !ok {
				continue
			}
			found = true
			switch x := v.(type) {
			case []interface{}:
				lists[k] = x
			case nil:
			default:
				lists[k] = []interface{}{x}
			}
			if len(lists[k]) > maxLen {
				maxLen = len(lists[k])
			}
		}

		for e := 0; e < maxLen; e++ {
			j := map[string]interface{}{}
			switch include {
			case "allOtherFields":
				j = deepCopyMap(it.JSON)
				for _, f := range fields {
					deleteField(j, f, dot)
				}
			case "selectedOtherFields":
				for _, f := range splitCommaList(params["fieldsToInclude"]) {
					if v, ok := getField(it.JSON, f, dot); ok {
						setField(j, f, deepCopyJSON(v), dot)
					}
				}
			}
			for k, f := range fields {
				if e >= len(lists[k]) {
					continue
				}
				el := deepCopyJSON(lists[k][e])
				dest := ""
				if k < len(dests) {
					dest = dests[k]
				}
				if obj, ok := el.(map[string]interface{}); ok && dest == "" && include == "noOtherFields" && len(fields) == 1 {
					for kk, vv := range obj {
						j[kk] = vv
					}
					continue
				}
				if dest == "" {
					parts := splitFieldPath(f, dot)
					dest = parts[len(parts)-1]
				}
				j[dest] = el
			}
			item := model.DataItem{JSON: j, PairedItem: pairedIndex(i)}
			if boolOpt(opts, "includeBinary", false) && it.Binary != nil {
				item.Binary = it.Binary
			}
			out = append(out, item)
		}
	}
	if !found && len(inputData) > 0 {
		return nil, fmt.Errorf("the field to split out wasn't found in any input item")
	}
	return out, nil
}

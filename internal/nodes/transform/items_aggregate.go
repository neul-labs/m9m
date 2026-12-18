package transform

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ------------------------------------------------------------ Aggregate

// AggregateNode implements n8n's Aggregate node (n8n-nodes-base.aggregate,
// v1). aggregate "aggregateIndividualFields" collects
// fieldsToAggregate.fieldToAggregate[] {fieldToAggregate, renameField,
// outputFieldName} into lists; "aggregateAllItemData" puts every item's
// json (include allFields / specifiedFields / allFieldsExcept) into
// destinationFieldName (default "data"). Options: disableDotNotation,
// mergeLists, keepMissing, includeBinaries, keepOnlyUnique.
type AggregateNode struct{ *base.BaseNode }

// NewAggregateNode creates an Aggregate node.
func NewAggregateNode() *AggregateNode {
	return &AggregateNode{base.NewBaseNode(base.NodeDescription{Name: "Aggregate", Description: "Combine a field from many items into a list in a single item", Category: "Transform"})}
}

// Execute aggregates all input items into one.
func (n *AggregateNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	params, err := resolveFirst(nodeParams, "Aggregate", inputData)
	if err != nil {
		return nil, err
	}
	opts := optionsOf(params, "options")
	dot := !boolOpt(opts, "disableDotNotation", false)
	out := map[string]interface{}{}

	switch mode := stringOpt(params, "aggregate", "aggregateIndividualFields"); mode {
	case "aggregateIndividualFields":
		fields := fixedCollection(params, "fieldsToAggregate", "fieldToAggregate")
		if len(fields) == 0 {
			return nil, fmt.Errorf("no fields specified: add a field to aggregate")
		}
		for _, f := range fields {
			name := strings.TrimSpace(stringOpt(f, "fieldToAggregate", ""))
			if name == "" {
				return nil, fmt.Errorf("a field to aggregate has no name")
			}
			outName := name
			if boolOpt(f, "renameField", false) {
				if o := stringOpt(f, "outputFieldName", ""); o != "" {
					outName = o
				}
			}
			values := []interface{}{}
			for _, it := range inputData {
				v, ok := getField(it.JSON, name, dot)
				if (!ok || v == nil) && !boolOpt(opts, "keepMissing", false) {
					continue
				}
				if list, isList := v.([]interface{}); isList && boolOpt(opts, "mergeLists", false) {
					values = append(values, deepCopyJSON(list).([]interface{})...)
					continue
				}
				values = append(values, deepCopyJSON(v))
			}
			out[outName] = values
		}
	case "aggregateAllItemData":
		dest := stringOpt(params, "destinationFieldName", "data")
		include := stringOpt(params, "include", "allFields")
		values := make([]interface{}, 0, len(inputData))
		for _, it := range inputData {
			var j map[string]interface{}
			switch include {
			case "specifiedFields":
				j = map[string]interface{}{}
				for _, f := range splitCommaList(params["fieldsToInclude"]) {
					if v, ok := getField(it.JSON, f, dot); ok {
						setField(j, f, deepCopyJSON(v), dot)
					}
				}
			case "allFieldsExcept":
				j = deepCopyMap(it.JSON)
				for _, f := range splitCommaList(params["fieldsToExclude"]) {
					deleteField(j, f, dot)
				}
			default:
				j = deepCopyMap(it.JSON)
			}
			values = append(values, j)
		}
		out[dest] = values
	default:
		return nil, fmt.Errorf("unknown aggregate mode %q", mode)
	}

	item := model.DataItem{JSON: out}
	paired := make([]interface{}, len(inputData))
	for i := range inputData {
		paired[i] = pairedIndex(i)
	}
	item.PairedItem = paired
	if boolOpt(opts, "includeBinaries", false) {
		item.Binary = aggregateBinaries(inputData, boolOpt(opts, "keepOnlyUnique", false))
	}
	return []model.DataItem{item}, nil
}

// aggregateBinaries collects every input binary under data, data_1, ...
func aggregateBinaries(items []model.DataItem, unique bool) map[string]model.BinaryData {
	out := map[string]model.BinaryData{}
	seen := map[string]bool{}
	idx := 0
	for _, it := range items {
		keys := make([]string, 0, len(it.Binary))
		for k := range it.Binary {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b := it.Binary[k]
			if unique {
				if seen[b.Data] {
					continue
				}
				seen[b.Data] = true
			}
			name := "data"
			if idx > 0 {
				name = fmt.Sprintf("data_%d", idx)
			}
			out[name] = b
			idx++
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ------------------------------------------------------------ Summarize

// SummarizeNode implements n8n's Summarize node (n8n-nodes-base.summarize,
// v1 and v1.1). fieldsToSummarize.values[] {aggregation, field,
// includeEmpty, separateBy, customSeparator}; fieldsToSplitBy is a
// comma-separated list. Options: outputFormat ("separateItems" |
// "singleItem"), disableDotNotation, continueIfFieldNotFound,
// skipEmptySplitFields. Output keys follow n8n: sum_<field>,
// count_<field>, unique_count_<field>, appended_<field>,
// concatenated_<field>, average_<field>, min_<field>, max_<field>.
type SummarizeNode struct{ *base.BaseNode }

// NewSummarizeNode creates a Summarize node.
func NewSummarizeNode() *SummarizeNode {
	return &SummarizeNode{base.NewBaseNode(base.NodeDescription{Name: "Summarize", Description: "Sum, count, max, etc. across items", Category: "Transform"})}
}

var aggregationPrefix = map[string]string{
	"append":      "appended",
	"average":     "average",
	"concatenate": "concatenated",
	"count":       "count",
	"countUnique": "unique_count",
	"max":         "max",
	"min":         "min",
	"sum":         "sum",
}

type summarizeGroup struct {
	keyVals []interface{}
	items   []int
}

// Execute summarizes the items.
func (n *SummarizeNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	params, err := resolveFirst(nodeParams, "Summarize", inputData)
	if err != nil {
		return nil, err
	}
	opts := optionsOf(params, "options")
	dot := !boolOpt(opts, "disableDotNotation", false)
	aggs := fixedCollection(params, "fieldsToSummarize", "values")
	if len(aggs) == 0 {
		aggs = []map[string]interface{}{{"aggregation": "count", "field": ""}}
	}
	for _, a := range aggs {
		agg := stringOpt(a, "aggregation", "count")
		if _, ok := aggregationPrefix[agg]; !ok {
			return nil, fmt.Errorf("unknown aggregation %q", agg)
		}
		field := stringOpt(a, "field", "")
		if field == "" {
			return nil, fmt.Errorf("aggregation %q has no field", agg)
		}
		if !boolOpt(opts, "continueIfFieldNotFound", false) {
			present := false
			for _, it := range inputData {
				if _, ok := getField(it.JSON, field, dot); ok {
					present = true
					break
				}
			}
			if !present && len(inputData) > 0 {
				return nil, fmt.Errorf("the field '%s' does not exist in any items", field)
			}
		}
	}
	splitBy := splitCommaList(params["fieldsToSplitBy"])

	var groups []*summarizeGroup
	index := map[string]*summarizeGroup{}
	for i, it := range inputData {
		keyVals := make([]interface{}, len(splitBy))
		skip := false
		for k, f := range splitBy {
			v, ok := getField(it.JSON, f, dot)
			if (!ok || v == nil || v == "") && boolOpt(opts, "skipEmptySplitFields", false) {
				skip = true
			}
			keyVals[k] = v
		}
		if skip {
			continue
		}
		key := stableString(keyVals)
		g, ok := index[key]
		if !ok {
			g = &summarizeGroup{keyVals: keyVals}
			index[key] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, i)
	}
	if len(splitBy) == 0 && len(groups) == 0 {
		groups = []*summarizeGroup{{}}
	}

	results := make([]map[string]interface{}, 0, len(groups))
	for _, g := range groups {
		r := map[string]interface{}{}
		for k, f := range splitBy {
			r[f] = g.keyVals[k]
		}
		for _, a := range aggs {
			agg := stringOpt(a, "aggregation", "count")
			field := stringOpt(a, "field", "")
			r[aggregationPrefix[agg]+"_"+field] = summarizeValues(agg, a, field, dot, inputData, g.items)
		}
		results = append(results, r)
	}

	if stringOpt(opts, "outputFormat", "separateItems") == "singleItem" && len(splitBy) > 0 {
		nested := map[string]interface{}{}
		for _, r := range results {
			cur := nested
			for k, f := range splitBy {
				kv := stableString(r[f])
				if r[f] == nil {
					kv = "null"
				}
				if k == len(splitBy)-1 {
					leaf := map[string]interface{}{}
					for rk, rv := range r {
						isSplit := false
						for _, sf := range splitBy {
							if sf == rk {
								isSplit = true
							}
						}
						if !isSplit {
							leaf[rk] = rv
						}
					}
					cur[kv] = leaf
					break
				}
				next, ok := cur[kv].(map[string]interface{})
				if !ok {
					next = map[string]interface{}{}
					cur[kv] = next
				}
				cur = next
			}
		}
		return []model.DataItem{{JSON: nested}}, nil
	}

	out := make([]model.DataItem, len(results))
	for i, r := range results {
		paired := make([]interface{}, len(groups[i].items))
		for k, idx := range groups[i].items {
			paired[k] = pairedIndex(idx)
		}
		out[i] = model.DataItem{JSON: r, PairedItem: paired}
	}
	return out, nil
}

func isEmptyValue(v interface{}) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok && s == "" {
		return true
	}
	return false
}

func summarizeValues(agg string, a map[string]interface{}, field string, dot bool, items []model.DataItem, idxs []int) interface{} {
	includeEmpty := boolOpt(a, "includeEmpty", false)
	var vals []interface{}
	for _, i := range idxs {
		v, _ := getField(items[i].JSON, field, dot)
		if isEmptyValue(v) && !includeEmpty {
			continue
		}
		vals = append(vals, v)
	}
	switch agg {
	case "append":
		if vals == nil {
			return []interface{}{}
		}
		return deepCopyJSON(vals)
	case "count":
		return float64(len(vals))
	case "countUnique":
		seen := map[string]bool{}
		for _, v := range vals {
			seen[stableString(v)] = true
		}
		return float64(len(seen))
	case "concatenate":
		sep := stringOpt(a, "separateBy", ",")
		if sep == "other" {
			sep = stringOpt(a, "customSeparator", "")
		}
		parts := make([]string, len(vals))
		for i, v := range vals {
			if s, ok := v.(string); ok {
				parts[i] = s
			} else if v == nil {
				parts[i] = ""
			} else {
				parts[i] = stableString(v)
			}
		}
		return strings.Join(parts, sep)
	}
	var nums []float64
	for _, v := range vals {
		if f, ok := numberOf(v); ok {
			nums = append(nums, f)
		} else if s, ok := v.(string); ok {
			var f float64
			if _, err := fmt.Sscanf(strings.TrimSpace(s), "%g", &f); err == nil {
				nums = append(nums, f)
			}
		}
	}
	switch agg {
	case "sum":
		sum := 0.0
		for _, f := range nums {
			sum += f
		}
		return sum
	case "average":
		if len(nums) == 0 {
			return nil
		}
		sum := 0.0
		for _, f := range nums {
			sum += f
		}
		return sum / float64(len(nums))
	case "min", "max":
		if len(nums) == 0 {
			return nil
		}
		m := nums[0]
		for _, f := range nums[1:] {
			if (agg == "min" && f < m) || (agg == "max" && f > m) {
				m = f
			}
		}
		return m
	}
	return nil
}

// ---------------------------------------------------------- Rename Keys

// RenameKeysNode implements n8n's Rename Keys node
// (n8n-nodes-base.renameKeys, v1). keys.key[] {currentKey, newKey} move
// values (dot notation supported); additionalOptions.regexReplacement
// .replacements[] {searchRegex, replaceRegex, options.caseInsensitive,
// options.depth (-1 = all levels, 0 = top level only)} rename by regex.
type RenameKeysNode struct{ *base.BaseNode }

// NewRenameKeysNode creates a Rename Keys node.
func NewRenameKeysNode() *RenameKeysNode {
	return &RenameKeysNode{base.NewBaseNode(base.NodeDescription{Name: "Rename Keys", Description: "Update item field names", Category: "Transform"})}
}

// Execute renames keys on every item.
func (n *RenameKeysNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	out := make([]model.DataItem, len(inputData))
	for i, it := range inputData {
		params, err := base.ResolveItemParams(nodeParams, "Rename Keys", inputData, i)
		if err != nil {
			return nil, err
		}
		j := deepCopyMap(it.JSON)
		for _, k := range fixedCollection(params, "keys", "key") {
			cur := stringOpt(k, "currentKey", "")
			nk := stringOpt(k, "newKey", "")
			if cur == "" || nk == "" || cur == nk {
				continue
			}
			v, ok := getField(j, cur, true)
			if !ok {
				continue
			}
			setField(j, nk, v, true)
			deleteField(j, cur, true)
		}
		for _, r := range fixedCollection(optionsOf(params, "additionalOptions"), "regexReplacement", "replacements") {
			ro := optionsOf(r, "options")
			pattern := stringOpt(r, "searchRegex", "")
			if pattern == "" {
				continue
			}
			if boolOpt(ro, "caseInsensitive", false) {
				pattern = "(?i)" + pattern
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("invalid regex %q: %v", stringOpt(r, "searchRegex", ""), err)
			}
			j = renameByRegex(j, re, stringOpt(r, "replaceRegex", ""), intOpt(ro, "depth", -1), 0)
		}
		item := it
		item.JSON = j
		item.PairedItem = pairedIndex(i)
		out[i] = item
	}
	return out, nil
}

// jsReplacement converts JavaScript $1-style references to Go's ${1}.
var jsGroupRef = regexp.MustCompile(`\$(\d+)`)

func renameByRegex(m map[string]interface{}, re *regexp.Regexp, repl string, depth, level int) map[string]interface{} {
	goRepl := jsGroupRef.ReplaceAllString(repl, "$${$1}")
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		if inner, ok := v.(map[string]interface{}); ok && (depth < 0 || level < depth) {
			v = renameByRegex(inner, re, repl, depth, level+1)
		}
		out[re.ReplaceAllString(k, goRepl)] = v
	}
	return out
}

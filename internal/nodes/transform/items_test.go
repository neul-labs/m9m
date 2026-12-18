package transform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func items(js ...map[string]interface{}) []model.DataItem {
	out := make([]model.DataItem, len(js))
	for i, j := range js {
		out[i] = model.DataItem{JSON: j}
	}
	return out
}

func jsons(its []model.DataItem) []map[string]interface{} {
	out := make([]map[string]interface{}, len(its))
	for i, it := range its {
		out[i] = it.JSON
	}
	return out
}

type m = map[string]interface{}

func TestLimitNode(t *testing.T) {
	in := items(m{"a": 1}, m{"a": 2}, m{"a": 3})
	out, err := NewLimitNode().Execute(in, m{"maxItems": float64(2)})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"a": 1}, {"a": 2}}, jsons(out))
	out, err = NewLimitNode().Execute(in, m{"maxItems": float64(1), "keep": "lastItems"})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"a": 3}}, jsons(out))
}

func TestSortNode(t *testing.T) {
	in := items(m{"n": "b", "v": 2.0}, m{"n": "a", "v": 2.0}, m{"n": "c", "v": 1.0})
	out, err := NewSortNode().Execute(in, m{"sortFieldsUi": m{"sortField": []interface{}{
		m{"fieldName": "v", "order": "descending"}, m{"fieldName": "n"}}}, "options": m{}})
	require.NoError(t, err)
	assert.Equal(t, []interface{}{"a", "b", "c"}, []interface{}{out[0].JSON["n"], out[1].JSON["n"], out[2].JSON["n"]})

	out, err = NewSortNode().Execute(in, m{"type": "code", "code": "fieldName = 'n';\nif (a.json[fieldName] < b.json[fieldName]) { return -1; }\nif (a.json[fieldName] > b.json[fieldName]) { return 1; }\nreturn 0;"})
	require.NoError(t, err)
	assert.Equal(t, "a", out[0].JSON["n"])

	out, err = NewSortNode().Execute(in, m{"type": "random"})
	require.NoError(t, err)
	assert.Len(t, out, 3)
}

func TestRemoveDuplicatesNode(t *testing.T) {
	in := items(m{"id": 1.0, "x": "a"}, m{"id": 1.0, "x": "a"}, m{"id": 1.0, "x": "b"}, m{"id": 2.0, "x": "b"})
	out, err := NewRemoveDuplicatesNode().Execute(in, m{})
	require.NoError(t, err)
	assert.Len(t, out, 3)
	out, err = NewRemoveDuplicatesNode().Execute(in, m{"compare": "selectedFields", "fieldsToCompare": "id", "options": m{"removeOtherFields": true}})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"id": 1.0}, {"id": 2.0}}, jsons(out))
	out, err = NewRemoveDuplicatesNode().Execute(in, m{"compare": "allFieldsExcept", "fieldsToExclude": m{"fields": []interface{}{m{"fieldName": "x"}}}})
	require.NoError(t, err)
	assert.Len(t, out, 2)
	_, err = NewRemoveDuplicatesNode().Execute(in, m{"operation": "clearDeduplicationHistory"})
	assert.Error(t, err)
}

func TestSplitOutNode(t *testing.T) {
	in := items(m{"order": "A", "lines": []interface{}{m{"sku": "x"}, m{"sku": "y"}}})
	out, err := NewSplitOutNode().Execute(in, m{"fieldToSplitOut": "lines", "options": m{}})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"sku": "x"}, {"sku": "y"}}, jsons(out))
	out, err = NewSplitOutNode().Execute(in, m{"fieldToSplitOut": "lines", "include": "allOtherFields", "options": m{"destinationFieldName": "line"}})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"order": "A", "line": m{"sku": "x"}}, {"order": "A", "line": m{"sku": "y"}}}, jsons(out))
	_, err = NewSplitOutNode().Execute(in, m{"fieldToSplitOut": "missing"})
	assert.Error(t, err)
}

func TestAggregateNode(t *testing.T) {
	in := items(m{"name": "a", "tags": []interface{}{"x"}}, m{"name": "b", "tags": []interface{}{"y", "z"}}, m{"other": 1.0})
	out, err := NewAggregateNode().Execute(in, m{"fieldsToAggregate": m{"fieldToAggregate": []interface{}{
		m{"fieldToAggregate": "name"}, m{"fieldToAggregate": "tags", "renameField": true, "outputFieldName": "allTags"}}},
		"options": m{"mergeLists": true}})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, []interface{}{"a", "b"}, out[0].JSON["name"])
	assert.Equal(t, []interface{}{"x", "y", "z"}, out[0].JSON["allTags"])
	out, err = NewAggregateNode().Execute(in, m{"aggregate": "aggregateAllItemData", "include": "specifiedFields", "fieldsToInclude": "name"})
	require.NoError(t, err)
	assert.Equal(t, []interface{}{m{"name": "a"}, m{"name": "b"}, m{}}, out[0].JSON["data"])
}

func TestSummarizeNode(t *testing.T) {
	in := items(m{"c": "x", "v": 1.0}, m{"c": "y", "v": 2.0}, m{"c": "x", "v": 3.0})
	out, err := NewSummarizeNode().Execute(in, m{"fieldsToSummarize": m{"values": []interface{}{
		m{"aggregation": "sum", "field": "v"}, m{"aggregation": "count", "field": "v"}, m{"aggregation": "concatenate", "field": "c", "separateBy": "other", "customSeparator": "|"}}},
		"options": m{}})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"sum_v": 6.0, "count_v": 3.0, "concatenated_c": "x|y|x"}}, jsons(out))
	out, err = NewSummarizeNode().Execute(in, m{"fieldsToSummarize": m{"values": []interface{}{m{"aggregation": "max", "field": "v"}}}, "fieldsToSplitBy": "c"})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"c": "x", "max_v": 3.0}, {"c": "y", "max_v": 2.0}}, jsons(out))
	_, err = NewSummarizeNode().Execute(in, m{"fieldsToSummarize": m{"values": []interface{}{m{"aggregation": "sum", "field": "nope"}}}})
	assert.Error(t, err)
}

func TestRenameKeysNode(t *testing.T) {
	in := items(m{"first_name": "Ada", "addr": m{"zip_code": "1"}})
	out, err := NewRenameKeysNode().Execute(in, m{
		"keys": m{"key": []interface{}{m{"currentKey": "first_name", "newKey": "firstName"}}},
		"additionalOptions": m{"regexReplacement": m{"replacements": []interface{}{
			m{"searchRegex": "_(\\w)", "replaceRegex": "-$1", "options": m{"depth": float64(-1)}}}}}})
	require.NoError(t, err)
	assert.Equal(t, m{"firstName": "Ada", "addr": m{"zip-code": "1"}}, out[0].JSON)
}

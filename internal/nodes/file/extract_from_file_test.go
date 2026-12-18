package file

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func withFile(content, name string) []model.DataItem {
	return []model.DataItem{{
		JSON:   map[string]interface{}{"src": "x"},
		Binary: map[string]model.BinaryData{"data": newBinary([]byte(content), name, "")},
	}}
}

func rowsJSON(items []model.DataItem) []map[string]interface{} {
	out := make([]map[string]interface{}, len(items))
	for i, it := range items {
		out[i] = it.JSON
	}
	return out
}

func TestExtractFromFile_CSV(t *testing.T) {
	csv := "\ufeffname,age,city\nAda,36,\n\"Bob, Jr.\",7,Oslo\nCy \"q\" x,,Rome\n"
	out, err := NewExtractFromFileNode().Execute(withFile(csv, "p.csv"), map[string]interface{}{"operation": "csv"})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{
		{"name": "Ada", "age": "36"},
		{"name": "Bob, Jr.", "age": "7", "city": "Oslo"},
		{"name": `Cy "q" x`, "city": "Rome"},
	}, rowsJSON(out))

	out, err = NewExtractFromFileNode().Execute(withFile(csv, "p.csv"), map[string]interface{}{
		"operation": "csv",
		"options":   map[string]interface{}{"includeEmptyCells": true, "maxRowCount": 1.0},
	})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"name": "Ada", "age": "36", "city": ""}}, rowsJSON(out))

	out, err = NewExtractFromFileNode().Execute(withFile("a;b\n1;2\n", "p.csv"), map[string]interface{}{
		"operation": "csv",
		"options":   map[string]interface{}{"delimiter": ";", "headerRow": false},
	})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"row": []interface{}{"a", "b"}}, {"row": []interface{}{"1", "2"}}}, rowsJSON(out))

	out, err = NewExtractFromFileNode().Execute(withFile("title\nname,age\nAda,36\n", "p.csv"), map[string]interface{}{
		"operation": "csv",
		"options":   map[string]interface{}{"fromLine": 1.0},
	})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"name": "Ada", "age": "36"}}, rowsJSON(out))
}

func TestExtractFromFile_HTML(t *testing.T) {
	page := `<html><body><p>x</p><table><thead><tr><th>name</th><th>qty</th></tr></thead>
<tbody><tr><td> Ada </td><td>3</td></tr><tr><td>Bob</td><td><table><tr><td>nested</td></tr></table>4</td></tr></tbody></table></body></html>`
	out, err := NewExtractFromFileNode().Execute(withFile(page, "t.html"), map[string]interface{}{"operation": "html"})
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"name": "Ada", "qty": "3"}, out[0].JSON)
	assert.Equal(t, "Bob", out[1].JSON["name"])

	_, err = NewExtractFromFileNode().Execute(withFile("<p>none</p>", "t.html"), map[string]interface{}{"operation": "html"})
	require.Error(t, err)
}

func TestExtractFromFile_MoveTo(t *testing.T) {
	in := withFile(`{"a":[1,2],"b":"<x>"}`, "d.json")
	out, err := NewExtractFromFileNode().Execute(in, map[string]interface{}{"operation": "fromJson"})
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"src": "x", "data": map[string]interface{}{"a": []interface{}{1.0, 2.0}, "b": "<x>"}}, out[0].JSON)
	assert.Nil(t, out[0].Binary)

	out, err = NewExtractFromFileNode().Execute(in, map[string]interface{}{"operation": "text", "options": map[string]interface{}{"destinationKey": "file.body", "keepSource": "binary"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"file": map[string]interface{}{"body": `{"a":[1,2],"b":"<x>"}`}}, out[0].JSON)
	assert.Contains(t, out[0].Binary, "data")

	out, err = NewExtractFromFileNode().Execute(withFile("<a>1</a>", "x.xml"), map[string]interface{}{"operation": "xml", "options": map[string]interface{}{"keepSource": "both"}})
	require.NoError(t, err)
	assert.Equal(t, "<a>1</a>", out[0].JSON["data"])
	assert.Equal(t, "x", out[0].JSON["src"])
	assert.Contains(t, out[0].Binary, "data")

	out, err = NewExtractFromFileNode().Execute(withFile("hi", "x.txt"), map[string]interface{}{"operation": "binaryToPropery", "options": map[string]interface{}{"destinationKey": "b64"}})
	require.NoError(t, err)
	assert.Equal(t, "aGk=", out[0].JSON["b64"])

	_, err = NewExtractFromFileNode().Execute(withFile("{nope", "d.json"), map[string]interface{}{"operation": "fromJson"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not in JSON format")
}

func TestExtractFromFile_Errors(t *testing.T) {
	for _, op := range []string{"ods", "pdf", "rtf", "xls", "fromIcs"} {
		_, err := NewExtractFromFileNode().Execute(withFile("x", "x"), map[string]interface{}{"operation": op})
		require.Error(t, err, op)
		assert.Contains(t, err.Error(), "not supported by m9m yet")
	}
	_, err := NewExtractFromFileNode().Execute(withFile("a\n1", "x.csv"), map[string]interface{}{"operation": "csv", "binaryPropertyName": "file"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "binary file 'file'")
	_, err = NewExtractFromFileNode().Execute(withFile("not a zip", "x.xlsx"), map[string]interface{}{"operation": "xlsx"})
	require.Error(t, err)
	_, err = NewExtractFromFileNode().Execute(withFile("a\n1", "x.csv"), map[string]interface{}{"operation": "csv", "options": map[string]interface{}{"delimiter": "::"}})
	require.Error(t, err)
}

// TestFileRoundTrip converts items to csv/xlsx/html/json and extracts them
// back.
func TestFileRoundTrip(t *testing.T) {
	items := []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ada", "score": 9.5, "city": "Oslo, NO"}},
		{JSON: map[string]interface{}{"name": "Bob \"B\"", "score": 7.0, "city": "Rome"}},
	}
	conv := NewConvertToFileNode()
	ext := NewExtractFromFileNode()
	asText := []map[string]interface{}{
		{"name": "Ada", "score": "9.5", "city": "Oslo, NO"},
		{"name": "Bob \"B\"", "score": "7", "city": "Rome"},
	}

	for _, op := range []string{"csv", "xlsx", "html"} {
		files, err := conv.Execute(items, map[string]interface{}{"operation": op})
		require.NoError(t, err, op)
		rows, err := ext.Execute(files, map[string]interface{}{"operation": op})
		require.NoError(t, err, op)
		assert.Equal(t, asText, rowsJSON(rows), op)
	}

	files, err := conv.Execute(items, map[string]interface{}{"operation": "xlsx", "options": map[string]interface{}{"sheetName": "People"}})
	require.NoError(t, err)
	rows, err := ext.Execute(files, map[string]interface{}{"operation": "xlsx", "options": map[string]interface{}{"rawData": true, "sheetName": "People"}})
	require.NoError(t, err)
	assert.Equal(t, rowsJSON(items), rowsJSON(rows))
	_, err = ext.Execute(files, map[string]interface{}{"operation": "xlsx", "options": map[string]interface{}{"sheetName": "Nope"}})
	require.Error(t, err)
	rows, err = ext.Execute(files, map[string]interface{}{"operation": "xlsx", "options": map[string]interface{}{"range": "A1:B2"}})
	require.NoError(t, err)
	assert.Equal(t, []map[string]interface{}{{"city": "Oslo, NO", "name": "Ada"}}, rowsJSON(rows))

	files, err = conv.Execute(items, map[string]interface{}{"operation": "toJson"})
	require.NoError(t, err)
	rows, err = ext.Execute(files, map[string]interface{}{"operation": "fromJson"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, []interface{}{rowsJSON(items)[0], rowsJSON(items)[1]}, rows[0].JSON["data"])
}

func TestXLSXSharedStrings(t *testing.T) {
	shared := []string{"name", "Ada"}
	cells, err := parseSheet([]byte(`<worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="str"><f>X</f><v>calc</v></c></row><row r="3"><c r="A3" t="s"><v>1</v></c><c r="B3" t="b"><v>1</v></c><c r="C3"><v>1.25</v></c></row></sheetData></worksheet>`), shared)
	require.NoError(t, err)
	require.Len(t, cells, 3)
	assert.Equal(t, "name", cells[0][0].value)
	assert.Nil(t, cells[0][1])
	assert.Equal(t, "calc", cells[0][2].value)
	assert.Equal(t, true, cells[2][1].value)
	assert.Equal(t, 1.25, cells[2][2].value)

	ss, err := parseSharedStrings([]byte(`<sst><si><t>a</t></si><si><r><t>b</t></r><r><t>c</t></r><rPh><t>ignored</t></rPh></si></sst>`))
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "bc"}, ss)
	assert.Equal(t, "AA", colName(26))
}

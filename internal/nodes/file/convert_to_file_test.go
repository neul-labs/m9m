package file

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func decoded(t *testing.T, b model.BinaryData) string {
	t.Helper()
	d, err := base64.StdEncoding.DecodeString(b.Data)
	require.NoError(t, err)
	return string(d)
}

func people() []model.DataItem {
	return []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ada", "age": 36.0, "tags": []interface{}{"x", "y"}}},
		{JSON: map[string]interface{}{"name": "Bob, Jr.", "age": 7.5, "active": true}},
		{JSON: map[string]interface{}{"name": `Cy "C"`, "note": "line1\nline2"}},
	}
}

func TestConvertToFile_CSV(t *testing.T) {
	out, err := NewConvertToFileNode().Execute(people(), map[string]interface{}{"operation": "csv", "options": map[string]interface{}{}})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Empty(t, out[0].JSON)
	b := out[0].Binary["data"]
	assert.Equal(t, "text/csv", b.MimeType)
	assert.Equal(t, "file.csv", b.FileName)
	assert.Equal(t, "csv", b.FileExtension)
	want := "age,name,tags,active,note\n" +
		"36,Ada,\"[\"\"x\"\",\"\"y\"\"]\",,\n" +
		"7.5,\"Bob, Jr.\",,TRUE,\n" +
		",\"Cy \"\"C\"\"\",,,\"line1\nline2\""
	assert.Equal(t, want, decoded(t, b))
	assert.Equal(t, prettyBytes(int64(len(want))), b.FileSize)

	out, err = NewConvertToFileNode().Execute(people()[:1], map[string]interface{}{
		"operation":          "csv",
		"binaryPropertyName": "sheet",
		"options":            map[string]interface{}{"delimiter": ";", "headerRow": false, "fileName": "={{ $json.name }}.csv"},
	})
	require.NoError(t, err)
	assert.Equal(t, `36;Ada;"[""x"",""y""]"`, decoded(t, out[0].Binary["sheet"]))
	assert.Equal(t, "Ada.csv", out[0].Binary["sheet"].FileName)
}

func TestConvertToFile_HTML(t *testing.T) {
	out, err := NewConvertToFileNode().Execute(people()[:1], map[string]interface{}{"operation": "html"})
	require.NoError(t, err)
	b := out[0].Binary["data"]
	assert.Equal(t, "text/html", b.MimeType)
	assert.Equal(t, "file.html", b.FileName)
	assert.Contains(t, decoded(t, b), "<tr><td>age</td><td>name</td><td>tags</td></tr><tr><td>36</td><td>Ada</td><td>[&#34;x&#34;,&#34;y&#34;]</td></tr>")
}

func TestConvertToFile_ToJSON(t *testing.T) {
	items := []model.DataItem{{JSON: map[string]interface{}{"a": 1.0, "h": "<b>"}}, {JSON: map[string]interface{}{"a": 2.0}}}
	out, err := NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toJson"})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, `[{"a":1,"h":"<b>"},{"a":2}]`, decoded(t, out[0].Binary["data"]))
	assert.Equal(t, "application/json", out[0].Binary["data"].MimeType)
	assert.Equal(t, "file.json", out[0].Binary["data"].FileName)

	out, err = NewConvertToFileNode().Execute(items, map[string]interface{}{
		"operation": "toJson", "mode": "each",
		"options": map[string]interface{}{"format": true, "fileName": "=item-{{ $json.a }}.json", "addBOM": true},
	})
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "\ufeff{\n  \"a\": 2\n}", decoded(t, out[1].Binary["data"]))
	assert.Equal(t, "item-2.json", out[1].Binary["data"].FileName)
}

func TestConvertToFile_ToTextAndBinary(t *testing.T) {
	items := []model.DataItem{{JSON: map[string]interface{}{"body": "héllo", "img": base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))}}}
	out, err := NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toText", "sourceProperty": "body"})
	require.NoError(t, err)
	assert.Equal(t, "héllo", decoded(t, out[0].Binary["data"]))
	assert.Equal(t, "file.txt", out[0].Binary["data"].FileName)
	assert.Equal(t, "text/plain", out[0].Binary["data"].MimeType)

	out, err = NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toText", "sourceProperty": "body", "options": map[string]interface{}{"encoding": "latin1"}})
	require.NoError(t, err)
	assert.Equal(t, "h\xe9llo", decoded(t, out[0].Binary["data"]))

	out, err = NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toBinary", "sourceProperty": "img"})
	require.NoError(t, err)
	assert.Equal(t, "image/png", out[0].Binary["data"].MimeType)
	assert.Empty(t, out[0].Binary["data"].FileName)

	out, err = NewConvertToFileNode().Execute(items, map[string]interface{}{
		"operation": "toBinary", "sourceProperty": "body",
		"options": map[string]interface{}{"dataIsBase64": false, "mimeType": "text/markdown", "fileName": "a.md"},
	})
	require.NoError(t, err)
	assert.Equal(t, "héllo", decoded(t, out[0].Binary["data"]))
	assert.Equal(t, "text/markdown", out[0].Binary["data"].MimeType)
	assert.Equal(t, "md", out[0].Binary["data"].FileExtension)

	_, err = NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toText", "sourceProperty": "missing"})
	require.Error(t, err)
	_, err = NewConvertToFileNode().Execute(items, map[string]interface{}{"operation": "toBinary", "sourceProperty": "body"})
	require.Error(t, err, "not base64")
}

func TestConvertToFile_Unsupported(t *testing.T) {
	for _, op := range []string{"ods", "rtf", "xls", "iCal"} {
		_, err := NewConvertToFileNode().Execute(people(), map[string]interface{}{"operation": op})
		require.Error(t, err, op)
		assert.Contains(t, err.Error(), "not supported by m9m yet")
	}
	_, err := NewConvertToFileNode().Execute(people(), map[string]interface{}{"operation": "toText", "sourceProperty": "name", "options": map[string]interface{}{"encoding": "shift_jis"}})
	require.Error(t, err)
}

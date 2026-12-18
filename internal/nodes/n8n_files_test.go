package nodes

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

// Golden tests for n8n's file nodes: Read/Write Files from Disk, Convert to
// File and Extract from File.

func fileOrders() []model.DataItem {
	return []model.DataItem{
		{JSON: map[string]interface{}{"orderId": "A1", "customer": "Ada", "total": 40.5, "paid": true}},
		{JSON: map[string]interface{}{"orderId": "B2", "customer": "Bob; Jr.", "total": 10.0, "paid": false}},
		{JSON: map[string]interface{}{"orderId": "C3", "customer": "Cy \"the\" Kid", "total": 25.0}},
	}
}

func TestN8nGoldenFileReadWriteFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("M9M_GOLDEN_FILES_DIR", dir)
	t.Setenv("N8N_RESTRICT_FILE_ACCESS_TO", dir)
	t.Setenv("M9M_DATA_DIR", filepath.Join(t.TempDir(), "data"))

	input := []model.DataItem{
		{JSON: map[string]interface{}{"slug": "groceries", "body": "milk\neggs\n"}},
		{JSON: map[string]interface{}{"slug": "todo", "body": "ship m9m"}},
	}
	out := runWorkflow(t, loadWorkflow(t, goldenPath("readWriteFile")), input)
	require.Len(t, out, 2)

	got, err := os.ReadFile(filepath.Join(dir, "groceries.txt"))
	require.NoError(t, err)
	assert.Equal(t, "milk\neggs\n", string(got))

	assert.Equal(t, map[string]interface{}{
		"mimeType":      "text/plain",
		"fileType":      "text",
		"fileName":      "groceries.txt",
		"directory":     dir,
		"fileExtension": "txt",
		"fileSize":      "10 B",
	}, out[0].JSON)
	note := out[1].Binary["note"]
	assert.Equal(t, "todo.txt", note.FileName)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("ship m9m")), note.Data)
	assert.Equal(t, "8 B", note.FileSize)
}

func TestN8nGoldenFileConvertToFileCSV(t *testing.T) {
	out := runWorkflow(t, loadWorkflow(t, goldenPath("convertToFile")), fileOrders())
	require.Len(t, out, 3)
	assert.Equal(t, map[string]interface{}{"orderId": "A1", "customer": "Ada", "total": "40.5", "paid": "TRUE"}, out[0].JSON)
	assert.Equal(t, map[string]interface{}{"orderId": "B2", "customer": "Bob; Jr.", "total": "10", "paid": "FALSE"}, out[1].JSON)
	// Missing cells are left out, as n8n does by default.
	assert.Equal(t, map[string]interface{}{"orderId": "C3", "customer": "Cy \"the\" Kid", "total": "25"}, out[2].JSON)
}

func TestN8nGoldenFileExtractFromFileXLSX(t *testing.T) {
	out := runWorkflow(t, loadWorkflow(t, goldenPath("extractFromFile")), fileOrders())
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{"orders": []interface{}{
		map[string]interface{}{"orderId": "A1", "customer": "Ada", "total": 40.5, "paid": true},
		map[string]interface{}{"orderId": "B2", "customer": "Bob; Jr.", "total": 10.0, "paid": false},
		map[string]interface{}{"orderId": "C3", "customer": "Cy \"the\" Kid", "total": 25.0},
	}}, out[0].JSON)
}

package file

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

// isolateFileEnv clears the file-access env vars and points the data dir at
// a temp dir so the host's ~/.m9m never matters.
func isolateFileEnv(t *testing.T) {
	t.Helper()
	t.Setenv("N8N_RESTRICT_FILE_ACCESS_TO", "")
	t.Setenv("N8N_BLOCK_FILE_ACCESS_TO_N8N_FILES", "")
	t.Setenv("M9M_FILE_MAX_SIZE_MB", "")
	t.Setenv("M9M_DATA_DIR", filepath.Join(t.TempDir(), "m9m-data"))
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestReadWriteFile_WriteThenRead(t *testing.T) {
	isolateFileEnv(t)
	dir := t.TempDir()
	node := NewReadWriteFileNode()

	in := []model.DataItem{{
		JSON:   map[string]interface{}{"name": "notes"},
		Binary: map[string]model.BinaryData{"data": {Data: b64("hello"), MimeType: "text/plain"}},
	}}
	out, err := node.Execute(in, map[string]interface{}{
		"operation": "write",
		"fileName":  "=" + dir + "/{{ $json.name }}.txt",
		"options":   map[string]interface{}{},
	})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, filepath.Join(dir, "notes.txt"), out[0].JSON["fileName"])
	assert.Equal(t, "notes", out[0].JSON["name"])
	assert.Contains(t, out[0].Binary, "data")

	// Append.
	_, err = node.Execute(in, map[string]interface{}{
		"operation": "write",
		"fileName":  filepath.Join(dir, "notes.txt"),
		"options":   map[string]interface{}{"append": true},
	})
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	require.NoError(t, err)
	assert.Equal(t, "hellohello", string(got))

	out, err = node.Execute([]model.DataItem{{JSON: map[string]interface{}{}}}, map[string]interface{}{
		"operation":    "read",
		"fileSelector": filepath.Join(dir, "*.txt"),
		"options":      map[string]interface{}{"dataPropertyName": "file"},
	})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{
		"mimeType":      "text/plain",
		"fileType":      "text",
		"fileName":      "notes.txt",
		"directory":     dir,
		"fileExtension": "txt",
		"fileSize":      "10 B",
	}, out[0].JSON)
	assert.Equal(t, b64("hellohello"), out[0].Binary["file"].Data)
	assert.Equal(t, "notes.txt", out[0].Binary["file"].FileName)
}

func TestReadWriteFile_GlobDoubleStar(t *testing.T) {
	isolateFileEnv(t)
	dir := t.TempDir()
	for _, p := range []string{"a.json", "sub/b.json", "sub/deep/c.json", "sub/d.txt", ".hidden/e.json", "sub/.f.json"} {
		full := filepath.Join(dir, p)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(`{}`), 0o644))
	}
	node := NewReadWriteFileNode()
	out, err := node.Execute(nil, map[string]interface{}{
		"operation":    "read",
		"fileSelector": dir + "/**/*.json",
	})
	require.NoError(t, err)
	var names []string
	for _, it := range out {
		names = append(names, it.JSON["fileName"].(string))
		assert.Equal(t, "json", it.JSON["fileType"])
		assert.Equal(t, "application/json", it.JSON["mimeType"])
	}
	assert.Equal(t, []string{"a.json", "b.json", "c.json"}, names)

	out, err = node.Execute(nil, map[string]interface{}{
		"operation":    "read",
		"fileSelector": dir + "/sub/*.{json,txt}",
		"options":      map[string]interface{}{"mimeType": "text/x-test", "fileName": "renamed", "fileExtension": "x"},
	})
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "renamed", out[0].JSON["fileName"])
	assert.Equal(t, "x", out[0].JSON["fileExtension"])
	assert.Equal(t, "text/x-test", out[0].Binary["data"].MimeType)

	// No match gives no items.
	out, err = node.Execute(nil, map[string]interface{}{"operation": "read", "fileSelector": dir + "/*.csv"})
	require.NoError(t, err)
	assert.Empty(t, out)
}

func TestReadWriteFile_AccessRules(t *testing.T) {
	isolateFileEnv(t)
	allowed := t.TempDir()
	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "x.txt"), []byte("x"), 0o644))
	node := NewReadWriteFileNode()
	bin := []model.DataItem{{JSON: map[string]interface{}{}, Binary: map[string]model.BinaryData{"data": {Data: b64("x")}}}}

	t.Run("traversal", func(t *testing.T) {
		_, err := node.Execute(bin, map[string]interface{}{"operation": "write", "fileName": allowed + "/../escape.txt"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "traversal")
		_, err = node.Execute(nil, map[string]interface{}{"operation": "read", "fileSelector": allowed + "/../*"})
		require.Error(t, err)
	})

	t.Run("data dir blocked", func(t *testing.T) {
		dd := os.Getenv("M9M_DATA_DIR")
		require.NoError(t, os.MkdirAll(dd, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dd, "secret.db"), []byte("s"), 0o644))
		_, err := node.Execute(nil, map[string]interface{}{"operation": "read", "fileSelector": filepath.Join(dd, "secret.db")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed")
		_, err = node.Execute(bin, map[string]interface{}{"operation": "write", "fileName": filepath.Join(dd, "x.txt")})
		require.Error(t, err)
	})

	t.Run("restrict to", func(t *testing.T) {
		t.Setenv("N8N_RESTRICT_FILE_ACCESS_TO", allowed+";/nonexistent-dir")
		_, err := node.Execute(nil, map[string]interface{}{"operation": "read", "fileSelector": filepath.Join(other, "x.txt")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Allowed paths")
		_, err = node.Execute(bin, map[string]interface{}{"operation": "write", "fileName": filepath.Join(allowed, "ok.txt")})
		require.NoError(t, err)
	})

	t.Run("symlink escape", func(t *testing.T) {
		t.Setenv("N8N_RESTRICT_FILE_ACCESS_TO", allowed)
		link := filepath.Join(allowed, "link.txt")
		require.NoError(t, os.Symlink(filepath.Join(other, "x.txt"), link))
		_, err := node.Execute(nil, map[string]interface{}{"operation": "read", "fileSelector": link})
		require.Error(t, err)
	})

	t.Run("size cap", func(t *testing.T) {
		t.Setenv("M9M_FILE_MAX_SIZE_MB", "0.0000001")
		_, err := node.Execute(bin, map[string]interface{}{"operation": "write", "fileName": filepath.Join(allowed, "big.txt")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "limit")
	})

	t.Run("missing binary", func(t *testing.T) {
		_, err := node.Execute([]model.DataItem{{JSON: map[string]interface{}{}}}, map[string]interface{}{"operation": "write", "fileName": filepath.Join(allowed, "y.txt")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "binary file 'data'")
	})
}

func TestPrettyBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 12: "12 B", 999: "999 B", 1000: "1 kB", 1234: "1.23 kB", 1500: "1.5 kB", 123456: "123 kB", 4500000: "4.5 MB"}
	for n, want := range cases {
		assert.Equal(t, want, prettyBytes(n), n)
	}
}

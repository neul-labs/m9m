package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecretFromEnv(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0600))
		return path
	}

	tests := []struct {
		name    string
		value   string
		file    string
		want    string
		wantErr string
	}{
		{name: "neither set"},
		{name: "env only", value: "from-env", want: "from-env"},
		{name: "file only", file: write("plain", "from-file"), want: "from-file"},
		{name: "trailing newline", file: write("newline", "from-file\n"), want: "from-file"},
		{name: "trailing CRLF", file: write("crlf", "from-file\r\n"), want: "from-file"},
		{name: "spaces are kept", file: write("spaces", " a b \n"), want: " a b "},
		{name: "both set", value: "from-env", file: write("both", "from-file"), wantErr: "both TEST_SECRET and TEST_SECRET_FILE are set"},
		{name: "empty file", file: write("empty", "\n"), wantErr: "TEST_SECRET_FILE points to an empty file"},
		{name: "unreadable file", file: filepath.Join(dir, "missing"), wantErr: "failed to read TEST_SECRET_FILE"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TEST_SECRET", tt.value)
			t.Setenv("TEST_SECRET_FILE", tt.file)

			got, err := SecretFromEnv("TEST_SECRET")
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.NotContains(t, err.Error(), "from-")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

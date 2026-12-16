package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServePostgresURL(t *testing.T) {
	const envURL = "postgres://env@db/m9m"
	const flagURL = "postgres://flag@db/m9m"

	path := filepath.Join(t.TempDir(), "postgres_url")
	require.NoError(t, os.WriteFile(path, []byte(envURL+"\n"), 0600))

	tests := []struct {
		name      string
		env       string
		file      string
		postgres  string
		db        string
		workspace string
		want      string
	}{
		{name: "nothing set"},
		{name: "environment", env: envURL, want: envURL},
		{name: "file", file: path, want: envURL},
		{name: "--postgres wins", env: envURL, postgres: flagURL, want: flagURL},
		{name: "--db wins", env: envURL, db: "m9m.db"},
		{name: "--workspace wins", env: envURL, workspace: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("M9M_DB_POSTGRES_URL", tt.env)
			t.Setenv("M9M_DB_POSTGRES_URL_FILE", tt.file)
			servePostgres, serveDB, workspaceFlag = tt.postgres, tt.db, tt.workspace
			t.Cleanup(func() { servePostgres, serveDB, workspaceFlag = "", "", "" })

			got, err := servePostgresURL()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

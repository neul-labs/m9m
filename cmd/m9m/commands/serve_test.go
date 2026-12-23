package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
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

func TestResolveServeAddr(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		args     []string
		wantHost string
		wantPort int
		wantErr  string
	}{
		{name: "nothing set", wantHost: "127.0.0.1", wantPort: 8080},
		{
			name:     "M9M variables",
			env:      map[string]string{"M9M_PORT": "3000", "M9M_HOST": "0.0.0.0"},
			wantHost: "0.0.0.0", wantPort: 3000,
		},
		{
			name:     "N8N variables",
			env:      map[string]string{"N8N_PORT": "5678", "N8N_HOST": "::1"},
			wantHost: "::1", wantPort: 5678,
		},
		{
			name: "M9M wins over N8N",
			env: map[string]string{
				"M9M_PORT": "3000", "M9M_HOST": "0.0.0.0",
				"N8N_PORT": "5678", "N8N_HOST": "::1",
			},
			wantHost: "0.0.0.0", wantPort: 3000,
		},
		{
			name:     "flags win over the environment",
			env:      map[string]string{"M9M_PORT": "3000", "M9M_HOST": "0.0.0.0"},
			args:     []string{"--port", "4000", "--host", "localhost"},
			wantHost: "localhost", wantPort: 4000,
		},
		{
			name:     "a flag set to its default still wins",
			env:      map[string]string{"M9M_PORT": "3000", "M9M_HOST": "0.0.0.0"},
			args:     []string{"--port", "8080", "--host", "127.0.0.1"},
			wantHost: "127.0.0.1", wantPort: 8080,
		},
		{
			name:     "a flag hides an invalid variable",
			env:      map[string]string{"M9M_PORT": "nope"},
			args:     []string{"--port", "4000"},
			wantHost: "127.0.0.1", wantPort: 4000,
		},
		{name: "port is not a number", env: map[string]string{"M9M_PORT": "nope"}, wantErr: `invalid M9M_PORT "nope"`},
		{name: "port is zero", env: map[string]string{"M9M_PORT": "0"}, wantErr: `invalid M9M_PORT "0"`},
		{name: "port is too large", env: map[string]string{"N8N_PORT": "65536"}, wantErr: `invalid N8N_PORT "65536"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range []string{"M9M_PORT", "M9M_HOST", "N8N_PORT", "N8N_HOST"} {
				t.Setenv(name, tt.env[name])
			}
			oldHost, oldPort := serveHost, servePort
			t.Cleanup(func() { serveHost, servePort = oldHost, oldPort })

			flags := pflag.NewFlagSet("serve", pflag.ContinueOnError)
			addServeFlags(flags)
			require.NoError(t, flags.Parse(tt.args))

			host, port, err := resolveServeAddr(flags)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantHost, host)
			assert.Equal(t, tt.wantPort, port)
		})
	}
}

func TestResolveServeAddrFeedsNoAuthCheck(t *testing.T) {
	t.Setenv("M9M_HOST", "0.0.0.0")
	oldHost, oldPort := serveHost, servePort
	t.Cleanup(func() { serveHost, servePort = oldHost, oldPort })

	flags := pflag.NewFlagSet("serve", pflag.ContinueOnError)
	addServeFlags(flags)

	host, _, err := resolveServeAddr(flags)
	require.NoError(t, err)
	assert.Error(t, checkServeAuth(host, true), "--no-auth must be refused when M9M_HOST opens the server to other machines")
}

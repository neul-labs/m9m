package commands

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const downloadURL = "https://github.com/neul-labs/m9m/releases/download/v0.2.1/"

// v021Assets are the files of the v0.2.1 release.
func v021Assets() []releaseAsset {
	var assets []releaseAsset
	for _, name := range []string{
		"m9m-darwin-amd64", "m9m-darwin-arm64", "m9m-linux-amd64", "m9m-linux-arm64", "m9m-windows-amd64.exe",
	} {
		assets = append(assets,
			releaseAsset{Name: name, BrowserDownloadURL: downloadURL + name},
			releaseAsset{Name: name + ".sha256", BrowserDownloadURL: downloadURL + name + ".sha256"},
		)
	}
	return assets
}

func TestPickAsset(t *testing.T) {
	tests := []struct {
		goos, goarch string
		want         string
	}{
		{"linux", "amd64", "m9m-linux-amd64"},
		{"linux", "arm64", "m9m-linux-arm64"},
		{"darwin", "arm64", "m9m-darwin-arm64"},
		{"windows", "amd64", "m9m-windows-amd64.exe"},
		{"linux", "riscv64", ""},
		{"windows", "arm64", ""},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+tt.goarch, func(t *testing.T) {
			bin, sum, ok := pickAsset(v021Assets(), tt.goos, tt.goarch)
			if tt.want == "" {
				assert.False(t, ok)
				return
			}
			require.True(t, ok)
			assert.Equal(t, downloadURL+tt.want, bin)
			assert.Equal(t, downloadURL+tt.want+".sha256", sum)
		})
	}
}

func TestPickAssetWithoutChecksum(t *testing.T) {
	bin, sum, ok := pickAsset([]releaseAsset{{Name: "m9m-linux-amd64", BrowserDownloadURL: "https://example.com/m9m"}}, "linux", "amd64")
	assert.True(t, ok)
	assert.Equal(t, "https://example.com/m9m", bin)
	assert.Empty(t, sum)

	// The checksum alone is not something to install.
	_, _, ok = pickAsset([]releaseAsset{{Name: "m9m-linux-amd64.sha256"}}, "linux", "amd64")
	assert.False(t, ok)
}

func TestCheckUpgrade(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"tag_name": "v0.2.1", "assets": v021Assets()})
	}))
	defer server.Close()

	oldURL, oldVersion := latestReleaseURL, version
	defer func() { latestReleaseURL, version = oldURL, oldVersion }()
	latestReleaseURL, version = server.URL, "0.2.0"

	run := func(goos, goarch string) string {
		var out bytes.Buffer
		checkUpgrade(&out, goos, goarch)
		return out.String()
	}

	t.Run("linux", func(t *testing.T) {
		out := run("linux", "amd64")
		assert.Contains(t, out, "Found: "+downloadURL+"m9m-linux-amd64\n")
		assert.Contains(t, out, "curl -fLO "+downloadURL+"m9m-linux-amd64.sha256\n")
		assert.Contains(t, out, "sha256sum -c m9m-linux-amd64.sha256\n")
		assert.Contains(t, out, "sudo mv m9m-linux-amd64 /usr/local/bin/m9m\n")
	})

	t.Run("macOS", func(t *testing.T) {
		assert.Contains(t, run("darwin", "arm64"), "shasum -a 256 -c m9m-darwin-arm64.sha256\n")
	})

	t.Run("Windows", func(t *testing.T) {
		out := run("windows", "amd64")
		assert.Contains(t, out, downloadURL+"m9m-windows-amd64.exe")
		assert.Contains(t, out, "Get-FileHash m9m-windows-amd64.exe")
		assert.NotContains(t, out, "chmod")
		assert.NotContains(t, out, "sudo")
	})

	t.Run("no binary for the platform", func(t *testing.T) {
		assert.Contains(t, run("linux", "riscv64"), "No pre-built binary found for linux/riscv64")
	})

	t.Run("already up to date", func(t *testing.T) {
		version = "0.2.1"
		assert.Contains(t, run("linux", "amd64"), "You are running the latest version.")
	})
}

package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"runtime"
	"time"

	"github.com/spf13/cobra"
)

var upgradeCmd = &cobra.Command{
	Use:   "upgrade",
	Short: "Check for and install updates",
	Long: `Check for a newer version of m9m on GitHub releases.

Examples:
  m9m upgrade          Check for updates
  m9m upgrade --check  Only check, do not install`,
	Run: runUpgrade,
}

var upgradeCheckOnly bool

func init() {
	upgradeCmd.Flags().BoolVar(&upgradeCheckOnly, "check", false, "Only check for updates, do not install")
}

// latestReleaseURL is a variable so that tests can use their own server.
var latestReleaseURL = "https://api.github.com/repos/neul-labs/m9m/releases/latest"

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func runUpgrade(cmd *cobra.Command, args []string) {
	checkUpgrade(cmd.OutOrStdout(), runtime.GOOS, runtime.GOARCH)
}

func checkUpgrade(out io.Writer, goos, goarch string) {
	currentVersion := version
	if currentVersion == "" {
		currentVersion = "dev"
	}

	fmt.Fprintf(out, "Current version: %s\n", currentVersion)
	fmt.Fprintln(out, "Checking for updates...")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(latestReleaseURL)
	if err != nil {
		fmt.Fprintf(out, "Error: Cannot check for updates: %v\n", err)
		fmt.Fprintln(out, "\nYou can check manually at: https://github.com/neul-labs/m9m/releases")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(out, "Error: GitHub API returned %d: %s\n", resp.StatusCode, string(body))
		return
	}

	var release struct {
		TagName string         `json:"tag_name"`
		Name    string         `json:"name"`
		Body    string         `json:"body"`
		HTMLURL string         `json:"html_url"`
		Assets  []releaseAsset `json:"assets"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		fmt.Fprintf(out, "Error: Cannot parse release info: %v\n", err)
		return
	}

	latestVersion := release.TagName
	fmt.Fprintf(out, "Latest version: %s\n", latestVersion)

	if currentVersion == latestVersion || "v"+currentVersion == latestVersion {
		fmt.Fprintln(out, "\nYou are running the latest version.")
		return
	}

	fmt.Fprintf(out, "\nNew version available: %s -> %s\n", currentVersion, latestVersion)
	if release.Body != "" {
		fmt.Fprintln(out, "\nChangelog:")
		// Show first 500 chars of changelog
		body := release.Body
		if len(body) > 500 {
			body = body[:500] + "..."
		}
		fmt.Fprintln(out, body)
	}

	if upgradeCheckOnly {
		fmt.Fprintf(out, "\nDownload: %s\n", release.HTMLURL)
		return
	}

	bin, sum, ok := pickAsset(release.Assets, goos, goarch)
	if !ok {
		fmt.Fprintf(out, "\nNo pre-built binary found for %s/%s.\n", goos, goarch)
		fmt.Fprintln(out, "Build from source:")
		fmt.Fprintln(out, "  git pull && make build")
		return
	}
	printInstallSteps(out, bin, sum, goos)
}

// assetName is the name that .github/workflows/release.yml gives a binary.
func assetName(goos, goarch string) string {
	name := fmt.Sprintf("m9m-%s-%s", goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// pickAsset returns the download URLs of the binary for this platform and of its SHA-256
// file. The sum is empty if the release has none.
func pickAsset(assets []releaseAsset, goos, goarch string) (bin, sum string, ok bool) {
	name := assetName(goos, goarch)
	for _, asset := range assets {
		switch asset.Name {
		case name:
			bin = asset.BrowserDownloadURL
		case name + ".sha256":
			sum = asset.BrowserDownloadURL
		}
	}
	if bin == "" {
		return "", "", false
	}
	return bin, sum, true
}

func printInstallSteps(out io.Writer, bin, sum, goos string) {
	file := path.Base(bin)

	fmt.Fprintf(out, "\nFound: %s\n", bin)
	if sum != "" {
		fmt.Fprintf(out, "SHA-256: %s\n", sum)
	}

	if goos == "windows" {
		fmt.Fprintln(out, "\nTo upgrade, download the binary in PowerShell:")
		fmt.Fprintf(out, "  Invoke-WebRequest %s -OutFile %s\n", bin, file)
		if sum != "" {
			fmt.Fprintf(out, "  Invoke-WebRequest %s -OutFile %s.sha256\n", sum, file)
			fmt.Fprintln(out, "\nCheck it. This must print True:")
			fmt.Fprintf(out, "  (Get-FileHash %s).Hash -eq (-split (Get-Content %s.sha256))[0]\n", file, file)
		}
		fmt.Fprintln(out, "\nThen replace your m9m.exe with it:")
		fmt.Fprintf(out, "  Move-Item -Force %s (Get-Command m9m).Source\n", file)
		return
	}

	fmt.Fprintln(out, "\nTo upgrade, download the binary:")
	fmt.Fprintf(out, "  curl -fLO %s\n", bin)
	if sum != "" {
		check := "sha256sum -c"
		if goos == "darwin" {
			check = "shasum -a 256 -c"
		}
		fmt.Fprintf(out, "  curl -fLO %s\n", sum)
		fmt.Fprintln(out, "\nCheck it. This must print OK:")
		fmt.Fprintf(out, "  %s %s.sha256\n", check, file)
	}
	fmt.Fprintln(out, "\nThen replace the installed one:")
	fmt.Fprintf(out, "  chmod +x %s && sudo mv %s /usr/local/bin/m9m\n", file, file)
}

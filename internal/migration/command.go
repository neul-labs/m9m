package migration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type Request struct {
	Action  string          `json:"action"`
	Export  json.RawMessage `json:"export,omitempty"`
	Package *Package        `json:"package,omitempty"`
	Cases   []Case          `json:"cases,omitempty"`
	Input   object          `json:"input,omitempty"`
	Slot    string          `json:"slot,omitempty"`
	Release string          `json:"release,omitempty"`
}

// The operator configures one trusted destination. An imported file cannot
// supply an endpoint, token or redirect.
func (req Request) remote() (any, error) {
	base := strings.TrimRight(os.Getenv("M9M_PLATFORM_URL"), "/")
	token := os.Getenv("M9M_PLATFORM_TOKEN")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) || token == "" {
		return nil, errors.New("configure M9M_PLATFORM_URL (HTTPS or loopback) and M9M_PLATFORM_TOKEN")
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`).MatchString(req.Slot) {
		return nil, errors.New("use a lowercase deployment name, e.g. leads")
	}
	body := object{"release": req.Release}
	if req.Action == "apply" {
		result, err := req.Package.Verify(req.Cases)
		if err != nil {
			return nil, err
		}
		if result.Status != "verified" {
			return nil, errors.New("fix replay differences before staging")
		}
		body = object{"package": req.Package, "cases": req.Cases}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	// The caller selects an allowlisted action and a slug. Only the operator
	// supplies the origin, independently of either value and the workflow.
	endpoint := url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/v1/deployments/" + req.Slot + "/" + req.Action}
	request, err := http.NewRequest("POST", endpoint.String(), bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid Platform URL")
	}
	if request.URL.Scheme != u.Scheme || request.URL.Host != u.Host || request.URL.Path != endpoint.Path {
		return nil, errors.New("unexpected Platform destination")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(request)
	if err != nil {
		return nil, errors.New("cannot reach Platform")
	}
	defer resp.Body.Close()
	var result object
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxBytes)).Decode(&result); err != nil {
		return nil, errors.New("invalid response from Platform")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Platform %d: %s", resp.StatusCode, text(result["error"]))
	}
	return result, nil
}

func (req Request) execute() (any, error) {
	switch req.Action {
	case "scan", "analyze":
		return Analyze(req.Export)
	case "verify":
		return req.Package.Verify(req.Cases)
	case "run":
		return req.Package.Run(req.Input)
	case "apply", "status", "promote", "rollback", "pause":
		return req.remote()
	default:
		return nil, errors.New("unknown migration action")
	}
}

func readFile(path string, stdin io.Reader) ([]byte, error) {
	if path == "" {
		return nil, errors.New("provide a JSON file")
	}
	if path != "-" {
		// Only explicit CLI arguments reach this path. Keep resolution inside
		// the chosen directory, including when the file is a symlink.
		f, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("expected a regular JSON file or - for stdin")
		}
		stdin = f
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, MaxBytes+1))
	if err != nil || len(raw) > MaxBytes {
		return nil, errors.New("cannot read JSON (8 MiB limit)")
	}
	return raw, nil
}

// Command is shared by the full CLI and the small desktop sidecar.
func Command() *cobra.Command {
	var cases, input, slot, release string
	var index int
	cmd := &cobra.Command{
		Use: "migrate ACTION [file.json]", Short: "Assess, convert, replay and deploy n8n and Classic Zap exports",
		Long: `Actions: scan, convert, verify, run, apply, status, promote, pause, rollback.
Use - for stdin. Scan accepts single or bulk exports. Convert selects a 1-based
index. Verify and apply require --cases. Apply stages an inactive release.
Promote, pause and rollback require --release and --slot.`,
		Args: cobra.RangeArgs(1, 2), SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := Request{Action: args[0], Slot: slot, Release: release}
			var raw []byte
			var err error
			if len(args) == 2 {
				raw, err = readFile(args[1], cmd.InOrStdin())
				if err != nil {
					return err
				}
			}
			switch req.Action {
			case "bridge":
				if len(args) != 1 {
					return errors.New("bridge reads stdin only")
				}
				raw, err = readFile("-", cmd.InOrStdin())
				if err != nil {
					return err
				}
				if err = Decode(raw, &req); err != nil {
					return err
				}
			case "scan", "analyze":
				req.Export = raw
			case "convert":
				reports, err := Analyze(raw)
				if err != nil {
					return err
				}
				if index < 1 || index > len(reports) || reports[index-1].Package == nil {
					return errors.New("no convertible workflow at this index; run scan for details")
				}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(reports[index-1].Package)
			case "verify", "apply", "run":
				if err := Decode(raw, &req.Package); err != nil {
					return err
				}
				file, dst := cases, any(&req.Cases)
				if req.Action == "run" {
					file, dst = input, &req.Input
				}
				b, err := readFile(file, cmd.InOrStdin())
				if err != nil {
					return err
				}
				if err := Decode(b, dst); err != nil {
					return err
				}
			}
			result, err := req.execute()
			if err != nil {
				return err
			}
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return err
			}
			if c, ok := result.(*Check); ok && c.Status != "verified" && args[0] != "bridge" {
				return errors.New("replay mismatch")
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&index, "index", 1, "1-based workflow index")
	cmd.Flags().StringVar(&cases, "cases", "", "JSON array of input and expected pairs")
	cmd.Flags().StringVar(&input, "input", "", "JSON object to replay without delivery")
	cmd.Flags().StringVar(&slot, "slot", "", "Platform deployment name")
	cmd.Flags().StringVar(&release, "release", "", "release ID to promote or active ID to pause/roll back")
	return cmd
}

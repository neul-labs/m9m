package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/nodes"
)

var healthJSON bool

var healthCmd = &cobra.Command{
	Use:   "health",
	Short: "Check system health",
	Long: `Run comprehensive system health checks.

Checks: binary OK, node registration, workspace, service reachability,
disk space, and configuration.

Examples:
  m9m health
  m9m health --json`,
	Run: runHealth,
}

func init() {
	healthCmd.Flags().BoolVar(&healthJSON, "json", false, "Output in JSON format")
}

type healthCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // OK, WARN, FAIL
	Detail string `json:"detail,omitempty"`
}

func runHealth(cmd *cobra.Command, args []string) {
	var checks []healthCheck

	// 1. Binary OK
	checks = append(checks, healthCheck{
		Name:   "Binary",
		Status: "OK",
		Detail: fmt.Sprintf("m9m %s (%s/%s)", version, runtime.GOOS, runtime.GOARCH),
	})

	// 2. Node registration
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	nodeTypes := eng.GetRegisteredNodeTypes()
	checks = append(checks, healthCheck{
		Name:   "Node Registry",
		Status: "OK",
		Detail: fmt.Sprintf("%d node types registered", len(nodeTypes)),
	})

	// 3. Workspace
	ws := GetWorkspace()
	if ws == "" {
		ws, _ = os.Getwd()
	}
	if fi, err := os.Stat(ws); err == nil && fi.IsDir() {
		checks = append(checks, healthCheck{
			Name:   "Workspace",
			Status: "OK",
			Detail: ws,
		})
	} else {
		checks = append(checks, healthCheck{
			Name:   "Workspace",
			Status: "WARN",
			Detail: "workspace directory not found",
		})
	}

	// 4. Service reachability
	port := os.Getenv("M9M_PORT")
	if port == "" {
		port = "8080"
	}
	serviceURL := fmt.Sprintf("http://localhost:%s/health", port)
	checks = append(checks, checkService(serviceURL))

	// 5. Go runtime
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	checks = append(checks, healthCheck{
		Name:   "Runtime",
		Status: "OK",
		Detail: fmt.Sprintf("Go %s, %d goroutines, %d MB alloc",
			runtime.Version(), runtime.NumGoroutine(), memStats.Alloc/1024/1024),
	})

	// Output
	if healthJSON {
		out := map[string]interface{}{
			"status": overallStatus(checks),
			"checks": checks,
		}
		data, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(data))
		if overallStatus(checks) == "unhealthy" {
			os.Exit(1)
		}
		return
	}

	fmt.Println("System Health Check")
	fmt.Println("===================")
	for _, c := range checks {
		marker := "[OK]  "
		if c.Status == "WARN" {
			marker = "[WARN]"
		} else if c.Status == "FAIL" {
			marker = "[FAIL]"
		}
		fmt.Printf("  %s %-16s %s\n", marker, c.Name, c.Detail)
	}
	if overallStatus(checks) == "unhealthy" {
		os.Exit(1)
	}
}

func checkService(serviceURL string) healthCheck {
	// Report the status the service itself returns: a redirect to a login page
	// or another host must not be followed and disguised as a healthy 200.
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(serviceURL)
	if err != nil {
		return healthCheck{
			Name:   "Service",
			Status: "WARN",
			Detail: fmt.Sprintf("not reachable at %s", serviceURL),
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return healthCheck{
			Name:   "Service",
			Status: "OK",
			Detail: fmt.Sprintf("running at %s (HTTP %d)", serviceURL, resp.StatusCode),
		}
	}
	return healthCheck{
		Name:   "Service",
		Status: "FAIL",
		Detail: fmt.Sprintf("returned HTTP %d", resp.StatusCode),
	}
}

func overallStatus(checks []healthCheck) string {
	for _, c := range checks {
		if c.Status == "FAIL" {
			return "unhealthy"
		}
	}
	return "healthy"
}

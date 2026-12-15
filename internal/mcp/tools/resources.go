package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/storage"
)

// Default page sizes for the list resources. Clients that need filtering or
// paging use the workflow_list / execution_list tools instead.
const (
	resourceWorkflowLimit  = 100
	resourceExecutionLimit = 50
)

// RegisterWorkflowResources registers the m9m://workflows and
// m9m://executions resources, backed by the same storage as the workflow
// and execution tools.
func RegisterWorkflowResources(server *mcp.Server, store storage.WorkflowStorage) {
	server.RegisterResourceTemplate(mcp.ResourceTemplate{
		URITemplate: "m9m://workflows",
		Name:        "Workflows",
		Description: fmt.Sprintf("Summaries of up to %d workflows", resourceWorkflowLimit),
		MimeType:    "application/json",
	}, func(_ context.Context, uri string) (*mcp.ReadResourceResult, error) {
		workflows, total, err := store.ListWorkflows(storage.WorkflowFilters{Limit: resourceWorkflowLimit})
		if err != nil {
			return nil, fmt.Errorf("failed to list workflows: %w", err)
		}
		summaries := make([]map[string]interface{}, 0, len(workflows))
		for _, wf := range workflows {
			summaries = append(summaries, workflowSummary(wf))
		}
		return jsonResource(uri, map[string]interface{}{"workflows": summaries, "total": total})
	})

	server.RegisterResourceTemplate(mcp.ResourceTemplate{
		URITemplate: "m9m://workflows/{id}",
		Name:        "Workflow",
		Description: "Single workflow by ID",
		MimeType:    "application/json",
	}, func(_ context.Context, uri string) (*mcp.ReadResourceResult, error) {
		id := resourceVar("m9m://workflows/{id}", uri, "id")
		wf, err := store.GetWorkflow(id)
		if err := notFound(wf == nil, err); err != nil {
			return nil, err
		}
		return jsonResource(uri, wf)
	})

	server.RegisterResourceTemplate(mcp.ResourceTemplate{
		URITemplate: "m9m://executions",
		Name:        "Executions",
		Description: fmt.Sprintf("Up to %d recent workflow executions", resourceExecutionLimit),
		MimeType:    "application/json",
	}, func(_ context.Context, uri string) (*mcp.ReadResourceResult, error) {
		executions, total, err := store.ListExecutions(storage.ExecutionFilters{Limit: resourceExecutionLimit})
		if err != nil {
			return nil, fmt.Errorf("failed to list executions: %w", err)
		}
		return jsonResource(uri, map[string]interface{}{"executions": executions, "total": total})
	})

	server.RegisterResourceTemplate(mcp.ResourceTemplate{
		URITemplate: "m9m://executions/{id}",
		Name:        "Execution",
		Description: "Single execution by ID",
		MimeType:    "application/json",
	}, func(_ context.Context, uri string) (*mcp.ReadResourceResult, error) {
		id := resourceVar("m9m://executions/{id}", uri, "id")
		execution, err := store.GetExecution(id)
		if err := notFound(execution == nil, err); err != nil {
			return nil, err
		}
		return jsonResource(uri, execution)
	})

	server.RegisterResourceTemplate(mcp.ResourceTemplate{
		URITemplate: "m9m://executions/{id}/logs",
		Name:        "Execution Logs",
		Description: "Detailed logs for an execution (same as debug_execution_logs with level=detailed)",
		MimeType:    "application/json",
	}, func(_ context.Context, uri string) (*mcp.ReadResourceResult, error) {
		id := resourceVar("m9m://executions/{id}/logs", uri, "id")
		execution, err := store.GetExecution(id)
		if err := notFound(execution == nil, err); err != nil {
			return nil, err
		}
		return jsonResource(uri, buildExecutionLogs(execution, "detailed", ""))
	})
}

// resourceVar extracts a {name} segment; the server only calls a handler for
// URIs that match its pattern.
func resourceVar(pattern, uri, name string) string {
	vars, _ := mcp.MatchResourceTemplate(pattern, uri)
	return vars[name]
}

// notFound maps a storage lookup result to mcp.ErrResourceNotFound. The
// storage backends report a missing record as "<kind> not found: <id>";
// other errors are passed through.
func notFound(missing bool, err error) error {
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return fmt.Errorf("%w: %v", mcp.ErrResourceNotFound, err)
		}
		return err
	}
	if missing {
		return mcp.ErrResourceNotFound
	}
	return nil
}

func jsonResource(uri string, v interface{}) (*mcp.ReadResourceResult, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to encode %s: %w", uri, err)
	}
	return &mcp.ReadResourceResult{
		Contents: []mcp.ResourceContent{{URI: uri, MimeType: "application/json", Text: string(data)}},
	}, nil
}

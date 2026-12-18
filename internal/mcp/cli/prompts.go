package cli

import "github.com/neul-labs/m9m/internal/mcp"

func registerPrompts(server *mcp.Server) {
	server.RegisterPrompt(mcp.PromptDef{
		Prompt: mcp.Prompt{
			Name:        "build_workflow",
			Description: "Design, validate, create and test-run an m9m (n8n-compatible) workflow for a goal.",
			Arguments:   []mcp.PromptArgument{{Name: "goal", Description: "What the workflow should do", Required: true}},
		},
		Template: `Build an m9m workflow for this goal: {{goal}}

1. Use node_search / node_get to pick node types and their parameters (n8n names such as n8n-nodes-base.httpRequest).
2. Write n8n workflow JSON: "nodes" (name, type, typeVersion, position, parameters) and "connections" keyed by source node name.
3. Call workflow_validate, fix any errors, then workflow_create.
4. Run it with execution_run and show the output. If it fails, use execution_logs_get and fix the workflow with workflow_update.`,
	})
	server.RegisterPrompt(mcp.PromptDef{
		Prompt: mcp.Prompt{
			Name:        "debug_execution",
			Description: "Find out why an m9m execution failed and propose a fix.",
			Arguments:   []mcp.PromptArgument{{Name: "executionId", Description: "The failed execution's ID", Required: true}},
		},
		Template: `Debug m9m execution {{executionId}}.

1. execution_get for its status and error; execution_logs_get for the node-by-node log.
2. Identify the first failing node, its input and parameters (workflow_get).
3. Check node parameters with node_get. If traces are configured, traces_query can show the node.execute spans.
4. Propose a minimal workflow change, apply it with workflow_update, and re-run with execution_retry or execution_run.`,
	})
}

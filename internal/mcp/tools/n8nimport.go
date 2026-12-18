package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
)

// n8nNode is a lenient view of a node in an n8n export: typeVersion and
// position may be fractional, credentials are {type: {id, name}}.
type n8nNode struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Type        string                 `json:"type"`
	TypeVersion float64                `json:"typeVersion"`
	Position    []float64              `json:"position"`
	Parameters  map[string]interface{} `json:"parameters"`
	Credentials map[string]struct {
		ID   interface{} `json:"id"`
		Name string      `json:"name"`
	} `json:"credentials"`
	WebhookID      string `json:"webhookId"`
	Notes          string `json:"notes"`
	Disabled       *bool  `json:"disabled"`
	OnError        string `json:"onError"`
	ContinueOnFail bool   `json:"continueOnFail"`
	RetryOnFail    bool   `json:"retryOnFail"`
}

// n8nWorkflow is a lenient view of an n8n workflow export.
type n8nWorkflow struct {
	ID          interface{}                             `json:"id"`
	Name        string                                  `json:"name"`
	Active      bool                                    `json:"active"`
	Nodes       []n8nNode                               `json:"nodes"`
	Connections map[string]map[string][][]n8nConnection `json:"connections"`
	Settings    *model.WorkflowSettings                 `json:"settings"`
	StaticData  map[string]interface{}                  `json:"staticData"`
	PinData     map[string][]model.DataItem             `json:"pinData"`
	Tags        []interface{}                           `json:"tags"`
}

type n8nConnection struct {
	Node  string `json:"node"`
	Type  string `json:"type"`
	Index int    `json:"index"`
}

// ImportIssue is one finding from converting n8n JSON.
type ImportIssue struct {
	Severity string `json:"severity"` // error | warning
	Node     string `json:"node,omitempty"`
	Message  string `json:"message"`
}

// ImportReport summarises an n8n import.
type ImportReport struct {
	Supported        bool          `json:"supported"`
	NodeCount        int           `json:"nodeCount"`
	UnsupportedNodes []string      `json:"unsupportedNodes"`
	Issues           []ImportIssue `json:"issues"`
}

// ParseN8nWorkflow converts n8n workflow JSON (an export, or the
// nodes/connections an agent wrote) into an m9m workflow. When known is
// non-nil, node types missing from it are reported as unsupported.
func ParseN8nWorkflow(raw []byte, known map[string]bool) (*model.Workflow, *ImportReport, error) {
	var src n8nWorkflow
	if err := json.Unmarshal(raw, &src); err != nil {
		return nil, nil, fmt.Errorf("not valid n8n workflow JSON: %w", err)
	}
	report := &ImportReport{NodeCount: len(src.Nodes), UnsupportedNodes: []string{}, Issues: []ImportIssue{}}
	if len(src.Nodes) == 0 {
		report.Issues = append(report.Issues, ImportIssue{Severity: "error", Message: "workflow has no nodes"})
	}

	now := time.Now()
	wf := &model.Workflow{
		ID:          uuid.New().String(),
		Name:        src.Name,
		Active:      false, // imported workflows start inactive; use workflow_activate
		Settings:    src.Settings,
		StaticData:  src.StaticData,
		PinData:     src.PinData,
		Connections: map[string]model.Connections{},
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if wf.Name == "" {
		wf.Name = "Imported workflow"
	}
	for _, t := range src.Tags {
		switch v := t.(type) {
		case string:
			wf.Tags = append(wf.Tags, v)
		case map[string]interface{}:
			if name, ok := v["name"].(string); ok {
				wf.Tags = append(wf.Tags, name)
			}
		}
	}

	seen := map[string]bool{}
	unsupported := map[string]bool{}
	names := map[string]bool{}
	kept := src.Nodes[:0]
	for _, n := range src.Nodes {
		if n.Type == "n8n-nodes-base.stickyNote" {
			continue // canvas annotation, not an executable node
		}
		kept = append(kept, n)
	}
	if dropped := len(src.Nodes) - len(kept); dropped > 0 {
		report.Issues = append(report.Issues, ImportIssue{Severity: "warning",
			Message: fmt.Sprintf("dropped %d sticky note(s); they are canvas annotations", dropped)})
	}
	src.Nodes = kept
	report.NodeCount = len(kept)
	for i, n := range src.Nodes {
		if n.Name == "" {
			report.Issues = append(report.Issues, ImportIssue{Severity: "error", Message: fmt.Sprintf("node %d has no name", i)})
		}
		if names[n.Name] {
			report.Issues = append(report.Issues, ImportIssue{Severity: "error", Node: n.Name, Message: "duplicate node name (connections are keyed by name)"})
		}
		names[n.Name] = true
		node := model.Node{
			ID:          n.ID,
			Name:        n.Name,
			Type:        n.Type,
			TypeVersion: n.TypeVersion,
			Parameters:  n.Parameters,
			WebhookID:   n.WebhookID,
			Notes:       n.Notes,
			Disabled:    n.Disabled,
		}
		if node.ID == "" {
			node.ID = fmt.Sprintf("node_%d", i)
		}
		if node.Parameters == nil {
			node.Parameters = map[string]interface{}{}
		}
		if len(n.Position) >= 2 {
			node.Position = []int{int(math.Round(n.Position[0])), int(math.Round(n.Position[1]))}
		} else {
			node.Position = []int{250 + i*200, 300}
		}
		if len(n.Credentials) > 0 {
			node.Credentials = map[string]model.Credential{}
			for ctype, c := range n.Credentials {
				node.Credentials[ctype] = model.Credential{ID: fmt.Sprint(c.ID), Name: c.Name, Type: ctype}
			}
			report.Issues = append(report.Issues, ImportIssue{Severity: "warning", Node: n.Name,
				Message: "references n8n credentials; create matching m9m credentials before running"})
		}
		if n.OnError != "" || n.ContinueOnFail || n.RetryOnFail {
			report.Issues = append(report.Issues, ImportIssue{Severity: "warning", Node: n.Name,
				Message: "node-level error settings (onError/continueOnFail/retryOnFail) are not applied by m9m"})
		}
		if known != nil && !known[n.Type] && !seen[n.Type] {
			unsupported[n.Type] = true
		}
		seen[n.Type] = true
		wf.Nodes = append(wf.Nodes, node)
	}

	for source, outputs := range src.Connections {
		if !names[source] {
			report.Issues = append(report.Issues, ImportIssue{Severity: "error", Node: source, Message: "connection from unknown node"})
		}
		var conns model.Connections
		for kind, groups := range outputs {
			if kind != "main" {
				report.Issues = append(report.Issues, ImportIssue{Severity: "error", Node: source,
					Message: fmt.Sprintf("connection type %q (e.g. LangChain sub-nodes) is not supported; only \"main\" connections run", kind)})
				continue
			}
			for _, group := range groups {
				var list []model.Connection
				for _, c := range group {
					if !names[c.Node] {
						report.Issues = append(report.Issues, ImportIssue{Severity: "error", Node: source,
							Message: fmt.Sprintf("connection to unknown node %q", c.Node)})
					}
					typ := c.Type
					if typ == "" {
						typ = "main"
					}
					list = append(list, model.Connection{Node: c.Node, Type: typ, Index: c.Index})
				}
				conns.Main = append(conns.Main, list)
			}
		}
		wf.Connections[source] = conns
	}

	for t := range unsupported {
		report.UnsupportedNodes = append(report.UnsupportedNodes, t)
	}
	sort.Strings(report.UnsupportedNodes)
	for _, t := range report.UnsupportedNodes {
		report.Issues = append(report.Issues, ImportIssue{Severity: "error",
			Message: fmt.Sprintf("node type %s is not available in this m9m engine (see node_search, or build it with plugin_create_js)", t)})
	}
	report.Supported = true
	for _, is := range report.Issues {
		if is.Severity == "error" {
			report.Supported = false
		}
	}
	return wf, report, nil
}

// knownNodeTypes returns the engine's registered node types as a set, or
// nil when there is no engine (no unsupported-node check).
func knownNodeTypes(source NodeSource) map[string]bool {
	if source == nil {
		return nil
	}
	types := source()
	if len(types) == 0 {
		return nil
	}
	known := make(map[string]bool, len(types))
	for _, t := range types {
		known[t.TypeID] = true
	}
	return known
}

// WorkflowImportTool imports raw n8n export JSON.
type WorkflowImportTool struct {
	*BaseTool
	storage storage.WorkflowStorage
	source  NodeSource
}

// NewWorkflowImportTool creates the workflow_import tool.
func NewWorkflowImportTool(store storage.WorkflowStorage, source NodeSource) *WorkflowImportTool {
	return &WorkflowImportTool{
		BaseTool: NewBaseTool(
			"workflow_import",
			"Import an n8n workflow export (the JSON from n8n's \"Download\" / `n8n export:workflow`) unchanged. "+
				"Reports node types this m9m engine does not support, non-main (LangChain) connections and credential references. "+
				"Use dryRun to check compatibility without saving. Accepts a single workflow or an array of workflows.",
			ObjectSchema(map[string]interface{}{
				"workflow": AnyProp("The n8n workflow JSON: an object, an array of workflow objects, or a JSON string"),
				"name":     StringProp("Override the workflow name (single workflow only)"),
				"dryRun":   BoolPropWithDefault("Only report compatibility; do not save", false),
				"force":    BoolPropWithDefault("Save even when unsupported nodes or errors are found", false),
			}, []string{"workflow"}),
		),
		storage: store,
		source:  source,
	}
}

// Execute imports the workflow(s).
func (t *WorkflowImportTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	var raw []byte
	switch v := args["workflow"].(type) {
	case string:
		raw = []byte(v)
	case nil:
		return mcp.ErrorContent("workflow is required: pass the n8n export JSON"), nil
	default:
		var err error
		if raw, err = json.Marshal(v); err != nil {
			return mcp.ErrorContent(err.Error()), nil
		}
	}

	var items []json.RawMessage
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &items); err != nil {
			return mcp.ErrorContent(fmt.Sprintf("not valid JSON: %v", err)), nil
		}
	} else {
		items = []json.RawMessage{raw}
	}

	dryRun := GetBool(args, "dryRun")
	force := GetBool(args, "force")
	known := knownNodeTypes(t.source)
	results := make([]map[string]interface{}, 0, len(items))
	allOK := true
	for _, item := range items {
		wf, report, err := ParseN8nWorkflow(item, known)
		if err != nil {
			return mcp.ErrorContent(err.Error()), nil
		}
		if name := GetString(args, "name"); name != "" && len(items) == 1 {
			wf.Name = name
		}
		entry := map[string]interface{}{"name": wf.Name, "report": report, "saved": false}
		if !report.Supported {
			allOK = false
		}
		if !dryRun && (report.Supported || force) {
			if t.storage == nil {
				return mcp.ErrorContent("Storage not initialized"), nil
			}
			if err := t.storage.SaveWorkflow(wf); err != nil {
				return mcp.ErrorContent(fmt.Sprintf("Failed to save workflow %q: %v", wf.Name, err)), nil
			}
			entry["saved"] = true
			entry["workflowId"] = wf.ID
		}
		results = append(results, entry)
	}

	summary := fmt.Sprintf("Imported %d workflow(s)", len(results))
	if dryRun {
		summary = fmt.Sprintf("Checked %d workflow(s) (dry run)", len(results))
	}
	if !allOK {
		summary += "; some are not fully supported (see report.issues)"
		if !force && !dryRun {
			summary += " and were not saved; fix them or pass force=true"
		}
	}
	res := mcp.SuccessJSON(map[string]interface{}{"workflows": results, "compatible": allOK})
	res.Content = append([]mcp.ContentBlock{mcp.TextContent(summary)}, res.Content...)
	return res, nil
}

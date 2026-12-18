package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/mcp"
)

// NodeCategory describes a category of nodes
type NodeCategory struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// NodeSource returns the node types the engine has registered. It is a
// function so plugins loaded after the tools are built still show up.
type NodeSource func() []engine.NodeTypeInfo

// EngineNodeSource reads node types from a live engine registry.
func EngineNodeSource(eng engine.WorkflowEngine) NodeSource {
	return func() []engine.NodeTypeInfo {
		if eng == nil {
			return nil
		}
		types := eng.GetRegisteredNodeTypes()
		sort.Slice(types, func(i, j int) bool { return types[i].TypeID < types[j].TypeID })
		return types
	}
}

// nodeSummary is the compact listing form; node_get returns the full info.
type nodeSummary struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Category    string `json:"category"`
}

func summarize(n engine.NodeTypeInfo) nodeSummary {
	return nodeSummary{Name: n.TypeID, DisplayName: n.DisplayName, Description: n.Description, Category: n.Category}
}

// NodeTypesListTool lists all available node types
type NodeTypesListTool struct {
	*BaseTool
	source NodeSource
}

// NewNodeTypesListTool creates a new node types list tool
func NewNodeTypesListTool(source NodeSource) *NodeTypesListTool {
	return &NodeTypesListTool{
		BaseTool: NewBaseTool(
			"node_list",
			"List the node types registered in this m9m engine (built-in and plugins). Optionally filter by category. Use node_get for a node's parameters.",
			ObjectSchema(map[string]interface{}{
				"category": StringProp("Filter by category (see node_category_list)"),
			}, nil),
		),
		source: source,
	}
}

// Execute lists all node types
func (t *NodeTypesListTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	category := GetString(args, "category")

	filtered := []nodeSummary{}
	for _, node := range t.source() {
		if category == "" || strings.Contains(strings.ToLower(node.Category), strings.ToLower(category)) {
			filtered = append(filtered, summarize(node))
		}
	}

	return mcp.SuccessJSON(map[string]interface{}{
		"nodeTypes": filtered,
		"count":     len(filtered),
	}), nil
}

// NodeTypeGetTool gets detailed info about a specific node type
type NodeTypeGetTool struct {
	*BaseTool
	source NodeSource
}

// NewNodeTypeGetTool creates a new node type get tool
func NewNodeTypeGetTool(source NodeSource) *NodeTypeGetTool {
	return &NodeTypeGetTool{
		BaseTool: NewBaseTool(
			"node_get",
			"Get a node type's details: display name, category, inputs/outputs and parameter properties.",
			ObjectSchema(map[string]interface{}{
				"nodeType": StringProp("Node type name (e.g., 'n8n-nodes-base.httpRequest')"),
			}, []string{"nodeType"}),
		),
		source: source,
	}
}

// Execute gets a specific node type
func (t *NodeTypeGetTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	nodeType := GetString(args, "nodeType")

	for _, node := range t.source() {
		if node.TypeID == nodeType {
			return mcp.SuccessJSON(node), nil
		}
	}

	return mcp.ErrorContent(fmt.Sprintf("Node type not found: %s. Use node_search or node_list to find registered types.", nodeType)), nil
}

// NodeCategoriesListTool lists all node categories
type NodeCategoriesListTool struct {
	*BaseTool
	source NodeSource
}

// NewNodeCategoriesListTool creates a new categories list tool
func NewNodeCategoriesListTool(source NodeSource) *NodeCategoriesListTool {
	return &NodeCategoriesListTool{
		BaseTool: NewBaseTool(
			"node_category_list",
			"List node categories with the number of registered node types in each.",
			ObjectSchema(map[string]interface{}{}, nil),
		),
		source: source,
	}
}

// Execute lists all categories
func (t *NodeCategoriesListTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	counts := map[string]int{}
	for _, node := range t.source() {
		cat := node.Category
		if cat == "" {
			cat = "other"
		}
		counts[cat]++
	}
	categories := make([]NodeCategory, 0, len(counts))
	for name, n := range counts {
		categories = append(categories, NodeCategory{Name: name, Count: n})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Name < categories[j].Name })
	return mcp.SuccessJSON(map[string]interface{}{
		"categories": categories,
	}), nil
}

// NodeSearchTool searches for nodes by name or description
type NodeSearchTool struct {
	*BaseTool
	source NodeSource
}

// NewNodeSearchTool creates a new node search tool
func NewNodeSearchTool(source NodeSource) *NodeSearchTool {
	return &NodeSearchTool{
		BaseTool: NewBaseTool(
			"node_search",
			"Search registered node types by name, display name or description. Case-insensitive.",
			ObjectSchema(map[string]interface{}{
				"query": StringProp("Search query (matches against name and description)"),
			}, []string{"query"}),
		),
		source: source,
	}
}

// Execute searches for nodes
func (t *NodeSearchTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	query := strings.ToLower(GetString(args, "query"))

	matches := []nodeSummary{}
	for _, node := range t.source() {
		if strings.Contains(strings.ToLower(node.TypeID), query) ||
			strings.Contains(strings.ToLower(node.DisplayName), query) ||
			strings.Contains(strings.ToLower(node.Description), query) {
			matches = append(matches, summarize(node))
		}
	}

	return mcp.SuccessJSON(map[string]interface{}{
		"results": matches,
		"count":   len(matches),
		"query":   query,
	}), nil
}

// RegisterNodeTools registers the node discovery tools, backed by the
// engine's live node registry.
func RegisterNodeTools(registry *Registry, source NodeSource) {
	registry.Register(NewNodeTypesListTool(source))
	registry.Register(NewNodeTypeGetTool(source))
	registry.Register(NewNodeCategoriesListTool(source))
	registry.Register(NewNodeSearchTool(source))
}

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

// sortedNodeTypes returns the node types the engine can execute, sorted by name.
func sortedNodeTypes(eng engine.WorkflowEngine) []engine.NodeTypeInfo {
	nodeTypes := eng.GetRegisteredNodeTypes()
	sort.Slice(nodeTypes, func(i, j int) bool {
		return nodeTypes[i].TypeID < nodeTypes[j].TypeID
	})
	return nodeTypes
}

// NodeTypesListTool lists all available node types
type NodeTypesListTool struct {
	*BaseTool
	engine engine.WorkflowEngine
}

// NewNodeTypesListTool creates a new node types list tool
func NewNodeTypesListTool(eng engine.WorkflowEngine) *NodeTypesListTool {
	return &NodeTypesListTool{
		BaseTool: NewBaseTool(
			"node_types_list",
			"List all available m9m node types. Optionally filter by category.",
			ObjectSchema(map[string]interface{}{
				"category": StringProp("Filter by category, as named by node_categories_list (case-insensitive)"),
			}, nil),
		),
		engine: eng,
	}
}

// Execute lists all node types
func (t *NodeTypesListTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	category := GetString(args, "category")

	var filtered []engine.NodeTypeInfo
	for _, node := range sortedNodeTypes(t.engine) {
		if category == "" || strings.EqualFold(node.Category, category) {
			filtered = append(filtered, node)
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
	engine engine.WorkflowEngine
}

// NewNodeTypeGetTool creates a new node type get tool
func NewNodeTypeGetTool(eng engine.WorkflowEngine) *NodeTypeGetTool {
	return &NodeTypeGetTool{
		BaseTool: NewBaseTool(
			"node_type_get",
			"Get detailed information about a specific node type including its parameters and schema.",
			ObjectSchema(map[string]interface{}{
				"nodeType": StringProp("Node type name (e.g., 'n8n-nodes-base.httpRequest')"),
			}, []string{"nodeType"}),
		),
		engine: eng,
	}
}

// Execute gets a specific node type
func (t *NodeTypeGetTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	nodeType := GetString(args, "nodeType")

	for _, node := range t.engine.GetRegisteredNodeTypes() {
		if node.TypeID == nodeType {
			return mcp.SuccessJSON(node), nil
		}
	}

	return mcp.ErrorContent(fmt.Sprintf("Node type not found: %s", nodeType)), nil
}

// NodeCategoriesListTool lists all node categories
type NodeCategoriesListTool struct {
	*BaseTool
	engine engine.WorkflowEngine
}

// NewNodeCategoriesListTool creates a new categories list tool
func NewNodeCategoriesListTool(eng engine.WorkflowEngine) *NodeCategoriesListTool {
	return &NodeCategoriesListTool{
		BaseTool: NewBaseTool(
			"node_categories_list",
			"List all node categories with their node counts.",
			ObjectSchema(map[string]interface{}{}, nil),
		),
		engine: eng,
	}
}

// Execute lists all categories
func (t *NodeCategoriesListTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	counts := make(map[string]int)
	for _, node := range t.engine.GetRegisteredNodeTypes() {
		counts[node.Category]++
	}

	categories := make([]NodeCategory, 0, len(counts))
	for name, count := range counts {
		categories = append(categories, NodeCategory{Name: name, Count: count})
	}
	sort.Slice(categories, func(i, j int) bool {
		return categories[i].Name < categories[j].Name
	})

	return mcp.SuccessJSON(map[string]interface{}{
		"categories": categories,
	}), nil
}

// NodeSearchTool searches for nodes by name or description
type NodeSearchTool struct {
	*BaseTool
	engine engine.WorkflowEngine
}

// NewNodeSearchTool creates a new node search tool
func NewNodeSearchTool(eng engine.WorkflowEngine) *NodeSearchTool {
	return &NodeSearchTool{
		BaseTool: NewBaseTool(
			"node_search",
			"Search for nodes by name or description. Case-insensitive.",
			ObjectSchema(map[string]interface{}{
				"query": StringProp("Search query (matches against name and description)"),
			}, []string{"query"}),
		),
		engine: eng,
	}
}

// Execute searches for nodes
func (t *NodeSearchTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	query := strings.ToLower(GetString(args, "query"))

	var matches []engine.NodeTypeInfo
	for _, node := range sortedNodeTypes(t.engine) {
		if strings.Contains(strings.ToLower(node.TypeID), query) ||
			strings.Contains(strings.ToLower(node.DisplayName), query) ||
			strings.Contains(strings.ToLower(node.Description), query) {
			matches = append(matches, node)
		}
	}

	return mcp.SuccessJSON(map[string]interface{}{
		"results": matches,
		"count":   len(matches),
		"query":   query,
	}), nil
}

// RegisterNodeTools registers the node discovery tools, which describe the
// node types registered with eng.
func RegisterNodeTools(registry *Registry, eng engine.WorkflowEngine) {
	registry.Register(NewNodeTypesListTool(eng))
	registry.Register(NewNodeTypeGetTool(eng))
	registry.Register(NewNodeCategoriesListTool(eng))
	registry.Register(NewNodeSearchTool(eng))
}

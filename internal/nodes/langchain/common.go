// Package langchain implements n8n's LangChain nodes
// (@n8n/n8n-nodes-langchain.*): the AI Agent and Basic LLM Chain root
// nodes, and the chat model, memory, tool and output parser sub-nodes they
// use. Sub-nodes never run in the main flow; the engine hands them to the
// root node (connections.SubNodesFromContext), which resolves their
// parameters against its current item.
package langchain

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// TypePrefix is the n8n package prefix of LangChain node types.
const TypePrefix = "@n8n/n8n-nodes-langchain."

func shortType(t string) string {
	return strings.TrimPrefix(t, TypePrefix)
}

// subNode is the executor registered for sub-node types. It never runs in
// the main flow (base.SubNodeExecutor); executing it directly is an error.
type subNode struct {
	*base.BaseNode
	unsupported string // non-empty: why this sub-node cannot be used
}

func newSubNode(name, category, unsupported string) *subNode {
	return &subNode{
		BaseNode:    base.NewBaseNode(base.NodeDescription{Name: name, Description: name + " (LangChain sub-node)", Category: category, Outputs: []string{category}}),
		unsupported: unsupported,
	}
}

func (s *subNode) IsSubNode() bool { return true }

func (s *subNode) Execute([]model.DataItem, map[string]interface{}) ([]model.DataItem, error) {
	return nil, fmt.Errorf("%s is a sub-node: connect it to an AI Agent or chain", s.Description().Name)
}

// rootContext is what a root node needs to use its sub-nodes for one item.
type rootContext struct {
	ctx      context.Context
	subNodes []connections.SubNode
	items    []model.DataItem
	index    int
	run      *expressions.RunContext
}

func newRootContext(ctx context.Context, items []model.DataItem, index int) *rootContext {
	return &rootContext{
		ctx:      ctx,
		subNodes: connections.SubNodesFromContext(ctx),
		items:    items,
		index:    index,
		run:      expressions.RunContextFrom(ctx),
	}
}

// params resolves a sub-node's parameters against the root's current item,
// as n8n does.
func (r *rootContext) params(sub connections.SubNode) (map[string]interface{}, error) {
	p, err := expressions.ResolveParams(r.ctx, sub.Node.Parameters, r.items, r.index)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", sub.Node.Name, err)
	}
	return p, nil
}

func (r *rootContext) ofType(t string) []connections.SubNode {
	return connections.OfType(r.subNodes, t)
}

// chatModel returns the root's connected chat model.
func (r *rootContext) chatModel(rootName string) (ChatModel, error) {
	models := r.ofType(model.ConnectionTypeAILanguageModel)
	if len(models) == 0 {
		return nil, fmt.Errorf("%s: no chat model connected (connect one to its Chat Model input)", rootName)
	}
	p, err := r.params(models[0])
	if err != nil {
		return nil, err
	}
	return newChatModel(models[0], p)
}

func (r *rootContext) workflowID() string {
	if r.run != nil && r.run.Workflow != nil {
		if r.run.Workflow.ID != "" {
			return r.run.Workflow.ID
		}
		return r.run.Workflow.Name
	}
	return ""
}

var toolNameRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// sanitizeToolName makes a name valid for provider tool APIs.
func sanitizeToolName(s string) string {
	s = toolNameRe.ReplaceAllString(strings.TrimSpace(s), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		s = "tool"
	}
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

func str(params map[string]interface{}, key, def string) string {
	if s, ok := params[key].(string); ok && s != "" {
		return s
	}
	return def
}

func boolParam(params map[string]interface{}, key string) bool {
	b, _ := params[key].(bool)
	return b
}

// promptText picks the user prompt per n8n's promptType: "auto" (and the
// older "take from previous node") reads $json.chatInput, "define" reads
// the text parameter.
func promptText(params map[string]interface{}, item model.DataItem, textKey string) string {
	pt := str(params, "promptType", "")
	text := str(params, textKey, "")
	if pt == "define" || (pt == "" && text != "") {
		return text
	}
	if s, ok := item.JSON["chatInput"].(string); ok {
		return s
	}
	if pt == "" {
		return text
	}
	return ""
}

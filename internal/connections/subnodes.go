package connections

import (
	"context"

	"github.com/neul-labs/m9m/internal/model"
)

// SubNode is a LangChain-style sub-node attached to a root node (an AI
// Agent, an LLM chain, ...) by a non-main connection such as
// ai_languageModel, ai_memory or ai_tool. Sub-nodes do not run in the main
// flow; the engine hands them to their root node, which uses them.
type SubNode struct {
	// ConnectionType is the n8n connection type, e.g. "ai_languageModel".
	ConnectionType string
	// Index is the root's input index the connection targets.
	Index int
	// Node is a copy of the sub-node: name, type, typeVersion, parameters
	// (with resolved credentials injected as "<credentialType>_<field>",
	// the same convention the engine uses for main-flow nodes) and
	// credentials.
	Node model.Node
	// SubNodes are the sub-nodes attached to this sub-node in turn (for
	// example the embedding model of a vector store used as a tool).
	SubNodes []SubNode
}

// NodePreparer lets the engine adjust a sub-node's parameters (for example
// to inject resolved credentials) before it is handed to the root node.
type NodePreparer func(node *model.Node) map[string]interface{}

// SubNodesOf returns the sub-nodes connected to root by non-main
// connections, in workflow node order. prepare may be nil.
func SubNodesOf(workflow *model.Workflow, root string, prepare NodePreparer) []SubNode {
	return subNodesOf(workflow, root, prepare, map[string]bool{root: true})
}

func subNodesOf(workflow *model.Workflow, root string, prepare NodePreparer, seen map[string]bool) []SubNode {
	if workflow == nil || workflow.Connections == nil {
		return nil
	}
	var out []SubNode
	for i := range workflow.Nodes {
		src := &workflow.Nodes[i]
		conns, ok := workflow.Connections[src.Name]
		if !ok || len(conns.Other) == 0 {
			continue
		}
		for _, connType := range conns.Types() {
			if connType == model.ConnectionTypeMain {
				continue
			}
			for _, list := range conns.Other[connType] {
				for _, c := range list {
					if c.Node != root || seen[src.Name] {
						continue
					}
					node := *src
					if prepare != nil {
						node.Parameters = prepare(src)
					}
					seen[src.Name] = true
					nested := subNodesOf(workflow, src.Name, prepare, seen)
					delete(seen, src.Name)
					out = append(out, SubNode{
						ConnectionType: connType,
						Index:          c.Index,
						Node:           node,
						SubNodes:       nested,
					})
				}
			}
		}
	}
	return out
}

// OfType returns the sub-nodes connected with connection type t.
func OfType(subNodes []SubNode, t string) []SubNode {
	var out []SubNode
	for _, s := range subNodes {
		if s.ConnectionType == t {
			out = append(out, s)
		}
	}
	return out
}

type subNodesKey struct{}

// WithSubNodes returns ctx carrying the sub-nodes of the node about to run.
func WithSubNodes(ctx context.Context, subNodes []SubNode) context.Context {
	return context.WithValue(ctx, subNodesKey{}, subNodes)
}

// SubNodesFromContext returns the sub-nodes the engine attached for the
// running node, or nil.
func SubNodesFromContext(ctx context.Context) []SubNode {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(subNodesKey{}).([]SubNode)
	return s
}

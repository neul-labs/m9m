package base

// Engine opt-in/opt-out interfaces for n8n parameter expressions and
// LangChain sub-nodes. The engine resolves "={{ ... }}" parameters for
// nodes before calling them (once, or once per input item when an
// expression reads the current item) unless the node says otherwise.

// ResolvesOwnExpressions is implemented by nodes that resolve n8n
// expressions in their parameters themselves (per item, typically with
// ResolveItemParams). The engine passes such nodes their raw parameters.
type ResolvesOwnExpressions interface {
	ResolvesOwnExpressions() bool
}

// ResolvesParametersOnce is implemented by nodes that process all input
// items together (aggregate, sort, limit, ...). The engine resolves their
// parameters once, against the first input item, and runs them once.
type ResolvesParametersOnce interface {
	ResolvesParametersOnce() bool
}

// SubNodeExecutor marks LangChain-style sub-node types (chat models,
// memories, tools, output parsers). They never run in the main flow; the
// engine hands them to the root node they are connected to.
type SubNodeExecutor interface {
	IsSubNode() bool
}

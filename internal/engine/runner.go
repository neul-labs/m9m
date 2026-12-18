package engine

import (
	"context"
	"fmt"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/pkg/observability"
)

// invokeFunc runs one node invocation and returns its outputs (one slice
// per output index). Engines differ only here: the reliable engine wraps
// it with retries, circuit breakers and bulkheads.
type invokeFunc func(ctx context.Context, node *model.Node, executor base.NodeExecutor, input []model.DataItem, params map[string]interface{}) ([][]model.DataItem, error)

// selfResolvingTypes are node types known to resolve n8n expressions in
// their parameters themselves (per item). The engine hands them raw
// parameters. Nodes can also say so with base.ResolvesOwnExpressions.
var selfResolvingTypes = map[string]bool{
	"n8n-nodes-base.set":              true,
	"n8n-nodes-base.if":               true,
	"n8n-nodes-base.filter":           true,
	"n8n-nodes-base.switch":           true,
	"n8n-nodes-base.code":             true,
	"n8n-nodes-base.function":         true,
	"n8n-nodes-base.functionItem":     true,
	"n8n-nodes-base.merge":            true,
	"n8n-nodes-base.json":             true,
	"n8n-nodes-base.limit":            true,
	"n8n-nodes-base.sort":             true,
	"n8n-nodes-base.removeDuplicates": true,
	"n8n-nodes-base.splitOut":         true,
	"n8n-nodes-base.aggregate":        true,
	"n8n-nodes-base.summarize":        true,
	"n8n-nodes-base.renameKeys":       true,
	"n8n-nodes-base.respondToWebhook": true,
	"n8n-nodes-base.xml":              true,
	"n8n-nodes-base.crypto":           true,
	"n8n-nodes-base.gmail":            true,
	"n8n-nodes-base.googleDrive":      true,
	"n8n-nodes-base.telegram":         true,
	"n8n-nodes-base.airtable":         true,
	"n8n-nodes-base.emailReadImap":    true,
	"n8n-nodes-base.stickyNote":       true,
}

// onceTypes process all items together: their parameters are resolved
// against the first input item and they run once, as in n8n.
var onceTypes = map[string]bool{
	"n8n-nodes-base.splitInBatches":  true,
	"n8n-nodes-base.itemLists":       true,
	"n8n-nodes-base.loop":            true,
	"n8n-nodes-base.executeWorkflow": true,
	"n8n-nodes-base.wait":            true,
	"n8n-nodes-base.compareDatasets": true,
	"n8n-nodes-base.noOp":            true,
}

type paramMode int

const (
	paramsRaw     paramMode = iota // pass parameters unchanged
	paramsOnce                     // resolve against item 0, run once
	paramsPerItem                  // resolve and run once per input item
)

func parameterMode(node *model.Node, executor base.NodeExecutor, input []model.DataItem) paramMode {
	if r, ok := executor.(base.ResolvesOwnExpressions); ok && r.ResolvesOwnExpressions() {
		return paramsRaw
	}
	if selfResolvingTypes[node.Type] {
		return paramsRaw
	}
	if !expressions.HasExpressions(node.Parameters) {
		return paramsRaw
	}
	if o, ok := executor.(base.ResolvesParametersOnce); ok && o.ResolvesParametersOnce() {
		return paramsOnce
	}
	if onceTypes[node.Type] || len(input) <= 1 || !expressions.IsItemDependent(node.Parameters) {
		return paramsOnce
	}
	return paramsPerItem
}

// isDisabled reports n8n's "disabled": true.
func isDisabled(node *model.Node) bool {
	return node.Disabled != nil && *node.Disabled
}

// isSubNodeExecutor reports whether the executor is a LangChain-style
// sub-node, which never runs in the main flow.
func isSubNodeExecutor(executor base.NodeExecutor) bool {
	s, ok := executor.(base.SubNodeExecutor)
	return ok && s.IsSubNode()
}

// run executes workflow. All engines share it; invoke runs one node.
func (e *workflowEngineImpl) run(ctx context.Context, workflow *model.Workflow, inputData []model.DataItem, invoke invokeFunc) (*ExecutionResult, error) {
	if len(workflow.Nodes) == 0 {
		return &ExecutionResult{Data: inputData}, nil
	}
	if err := e.connectionRouter.ValidateConnections(workflow); err != nil {
		return nil, fmt.Errorf("invalid workflow connections: %w", err)
	}
	hasCycles, err := e.connectionRouter.HasCycles(workflow)
	if err != nil {
		return nil, fmt.Errorf("error checking for workflow cycles: %w", err)
	}
	if hasCycles {
		return nil, fmt.Errorf("workflow contains cycles - cannot execute")
	}
	executionOrder, err := e.connectionRouter.GetExecutionOrder(workflow)
	if err != nil {
		return nil, fmt.Errorf("failed to determine execution order: %w", err)
	}

	nodeMap := make(map[string]*model.Node, len(workflow.Nodes))
	for i := range workflow.Nodes {
		nodeMap[workflow.Nodes[i].Name] = &workflow.Nodes[i]
	}
	nodeResults := make(map[string][]model.DataItem)
	for _, nodeName := range e.findStartingNodes(workflow) {
		nodeResults[nodeName] = inputData
	}
	hasIncoming := nodesWithIncomingConnections(workflow)

	rc := expressions.NewRunContext(workflow, observability.ExecutionIDFromContext(ctx), e.mode)
	ctx = expressions.WithRunContext(ctx, rc)
	var executed []string

	for _, nodeName := range executionOrder {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		node := nodeMap[nodeName]
		if node == nil {
			return nil, fmt.Errorf("node %s not found in workflow", nodeName)
		}

		input := nodeResults[nodeName]
		if hasIncoming[nodeName] && len(input) == 0 {
			// As in n8n, a node whose upstream produced no items (an IF
			// branch nobody took, say) does not run.
			nodeResults[nodeName] = []model.DataItem{}
			continue
		}
		if input == nil {
			input = []model.DataItem{{JSON: make(map[string]interface{})}}
		}

		var outputs [][]model.DataItem
		multi := false
		if isDisabled(node) {
			// n8n: a disabled node does not run; its input flows out
			// unchanged on output 0.
			outputs = [][]model.DataItem{input}
			multi = true
		} else {
			executor, err := e.GetNodeExecutor(node.Type)
			if err != nil {
				return nil, fmt.Errorf("failed to get executor for node %s: %w", node.Name, err)
			}
			if isSubNodeExecutor(executor) {
				continue
			}
			if err := executor.ValidateParameters(node.Parameters); err != nil {
				return nil, fmt.Errorf("invalid parameters for node %s: %w", node.Name, err)
			}
			_, multi = executor.(base.MultiOutputNodeExecutor)

			nodeCtx, nodeSpan := observability.StartNodeExecute(ctx, node.Name, node.Type)
			outputs, err = e.runNode(nodeCtx, workflow, node, executor, input, rc, invoke)
			observability.EndSpan(nodeSpan, err)
			if err != nil {
				return &ExecutionResult{Error: err}, nil // Return as result.Error, not as function error
			}
		}

		var outputData []model.DataItem
		if len(outputs) > 0 {
			outputData = outputs[0]
		}
		var routedData map[string][]model.DataItem
		if multi {
			routedData = routeOutputs(workflow, nodeName, outputs)
		} else {
			routedData, err = e.connectionRouter.RouteData(nodeName, workflow, outputData)
			if err != nil {
				return nil, fmt.Errorf("error routing data from node %s: %w", node.Name, err)
			}
		}

		nodeResults[nodeName] = outputData
		for targetNode, data := range routedData {
			if nodeResults[targetNode] == nil {
				nodeResults[targetNode] = data
			} else {
				nodeResults[targetNode] = append(nodeResults[targetNode], data...)
			}
		}
		rc.RecordNode(nodeName, input, outputs)
		executed = append(executed, nodeName)
	}

	return &ExecutionResult{Data: nodeResults[finalNode(workflow, executed)]}, nil
}

// finalNode picks the node whose output is the workflow result: the last
// executed node with no outgoing main connections that is part of the
// connected graph, so unconnected nodes (sticky notes, say) never shadow
// the real result. Falls back to the last executed node.
func finalNode(workflow *model.Workflow, executed []string) string {
	if len(executed) == 0 {
		return ""
	}
	incoming := nodesWithIncomingConnections(workflow)
	for i := len(executed) - 1; i >= 0; i-- {
		name := executed[i]
		conns := workflow.Connections[name]
		if conns.HasMain() {
			continue
		}
		if incoming[name] {
			return name
		}
	}
	return executed[len(executed)-1]
}

// runNode resolves the node's parameters, injects credentials, attaches
// the run context and sub-nodes to ctx, and invokes it, once or once per
// input item.
func (e *workflowEngineImpl) runNode(
	ctx context.Context,
	workflow *model.Workflow,
	node *model.Node,
	executor base.NodeExecutor,
	input []model.DataItem,
	rc *expressions.RunContext,
	invoke invokeFunc,
) ([][]model.DataItem, error) {
	nodeRC := rc.ForNode(node.Name)
	ctx = expressions.WithRunContext(ctx, nodeRC)
	if subs := connections.SubNodesOf(workflow, node.Name, e.prepareSubNode(ctx)); len(subs) > 0 {
		ctx = connections.WithSubNodes(ctx, subs)
	}

	// A private copy of the input, bound to the run so that nodes building
	// their own expression context still see $node, $() and $execution.
	items := append([]model.DataItem(nil), input...)
	unbind := expressions.BindItems(items, nodeRC)
	defer unbind()

	inject := func(params map[string]interface{}) (map[string]interface{}, error) {
		if e.credentialManager == nil {
			return params, nil
		}
		out, err := e.credentialManager.InjectNodeCredentials(ctx, node, params)
		if err != nil {
			return nil, fmt.Errorf("error injecting credentials for node %s: %w", node.Name, err)
		}
		return out, nil
	}
	call := func(in []model.DataItem, params map[string]interface{}) ([][]model.DataItem, error) {
		out, err := invoke(ctx, node, executor, in, params)
		if err != nil {
			return nil, fmt.Errorf("error executing node %s: %w", node.Name, err)
		}
		return out, nil
	}

	switch parameterMode(node, executor, items) {
	case paramsRaw:
		params, err := inject(node.Parameters)
		if err != nil {
			return nil, err
		}
		return call(items, params)
	case paramsOnce:
		resolved, err := expressions.ResolveParams(ctx, node.Parameters, items, 0)
		if err != nil {
			return nil, fmt.Errorf("error resolving expressions in node %s: %w", node.Name, err)
		}
		params, err := inject(resolved)
		if err != nil {
			return nil, err
		}
		return call(items, params)
	}

	// Per item, as n8n evaluates parameters: run the node once for each
	// input item with that item's parameters, and concatenate the outputs
	// per output index, pairing each output item with its input item.
	var outputs [][]model.DataItem
	for i := range items {
		resolved, err := expressions.ResolveParams(ctx, node.Parameters, items, i)
		if err != nil {
			return nil, fmt.Errorf("error resolving expressions in node %s (item %d): %w", node.Name, i, err)
		}
		params, err := inject(resolved)
		if err != nil {
			return nil, err
		}
		out, err := call(items[i:i+1], params)
		if err != nil {
			return nil, err
		}
		for len(outputs) < len(out) {
			outputs = append(outputs, []model.DataItem{})
		}
		for o, list := range out {
			for _, it := range list {
				it.PairedItem = map[string]interface{}{"item": i}
				outputs[o] = append(outputs[o], it)
			}
		}
	}
	if outputs == nil {
		outputs = [][]model.DataItem{{}}
	}
	return outputs, nil
}

// prepareSubNode injects a sub-node's credentials into its parameters, the
// same way main-flow nodes get them ("<credentialType>_<field>").
func (e *workflowEngineImpl) prepareSubNode(ctx context.Context) connections.NodePreparer {
	return func(n *model.Node) map[string]interface{} {
		params := make(map[string]interface{}, len(n.Parameters))
		for k, v := range n.Parameters {
			params[k] = v
		}
		for credType, ref := range n.Credentials {
			for field, v := range ref.Data {
				params[credType+"_"+field] = v
			}
		}
		if e.credentialManager != nil {
			if out, err := e.credentialManager.InjectNodeCredentials(ctx, n, params); err == nil {
				params = out
			}
		}
		return params
	}
}

// invokeNode is the default invokeFunc.
func (e *workflowEngineImpl) invokeNode(ctx context.Context, _ *model.Node, executor base.NodeExecutor, input []model.DataItem, params map[string]interface{}) ([][]model.DataItem, error) {
	if multi, ok := executor.(base.MultiOutputNodeExecutor); ok {
		return executeOutputsWithContext(ctx, multi, input, params)
	}
	out, err := e.executeNodeWithContext(ctx, executor, input, params)
	if err != nil {
		return nil, err
	}
	return [][]model.DataItem{out}, nil
}

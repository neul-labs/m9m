/*
Package engine provides the core workflow execution engine for m9m.
*/
package engine

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ExecutionResult represents the result of a workflow execution
type ExecutionResult struct {
	Data  []model.DataItem `json:"data"`
	Error error            `json:"error,omitempty"`
}

// NodeRegistry maps node types to their executors
type NodeRegistry map[string]base.NodeExecutor

// WorkflowEngine is the interface for workflow execution
type WorkflowEngine interface {
	// ExecuteWorkflow executes a complete workflow
	ExecuteWorkflow(workflow *model.Workflow, inputData []model.DataItem) (*ExecutionResult, error)

	// ExecuteWorkflowParallel executes multiple workflows in parallel
	ExecuteWorkflowParallel(workflows []*model.Workflow, inputData [][]model.DataItem) ([]*ExecutionResult, error)

	// RegisterNodeExecutor registers a node executor for a node type
	RegisterNodeExecutor(nodeType string, executor base.NodeExecutor)

	// GetNodeExecutor retrieves a node executor for a node type
	GetNodeExecutor(nodeType string) (base.NodeExecutor, error)

	// SetCredentialManager sets the credential manager for the engine
	SetCredentialManager(credentialManager *credentials.CredentialManager)

	// SetConnectionRouter sets the connection router for the engine
	SetConnectionRouter(connectionRouter connections.ConnectionRouter)

	// GetRegisteredNodeTypes returns metadata for all registered node executors.
	GetRegisteredNodeTypes() []NodeTypeInfo
}

// NodeTypeInfo describes a registered node type for catalogs and APIs.
type NodeTypeInfo struct {
	TypeID      string              `json:"name"`
	DisplayName string              `json:"displayName"`
	Description string              `json:"description"`
	Category    string              `json:"category"`
	Version     int                 `json:"version"`
	Inputs      []string            `json:"inputs"`
	Outputs     []string            `json:"outputs"`
	Properties  []base.NodeProperty `json:"properties,omitempty"`
}

// workflowEngineImpl is the concrete implementation of WorkflowEngine
type workflowEngineImpl struct {
	nodeRegistry      NodeRegistry
	credentialManager *credentials.CredentialManager
	connectionRouter  connections.ConnectionRouter
	// mode is the n8n execution mode expressions see ($execution.mode).
	mode expressions.WorkflowExecuteMode
}

// NewWorkflowEngine creates a new workflow engine
func NewWorkflowEngine() WorkflowEngine {
	return &workflowEngineImpl{
		nodeRegistry:     make(NodeRegistry),
		connectionRouter: connections.NewConnectionRouter(),
		mode:             expressions.ModeManual,
	}
}

// RegisterNodeExecutor registers a node executor for a node type
func (e *workflowEngineImpl) RegisterNodeExecutor(nodeType string, executor base.NodeExecutor) {
	e.nodeRegistry[nodeType] = executor
}

// GetNodeExecutor retrieves a node executor for a node type
func (e *workflowEngineImpl) GetNodeExecutor(nodeType string) (base.NodeExecutor, error) {
	executor, exists := e.nodeRegistry[nodeType]
	if !exists {
		return nil, fmt.Errorf("no executor registered for node type: %s", nodeType)
	}
	return executor, nil
}

// SetCredentialManager sets the credential manager for the engine
func (e *workflowEngineImpl) SetCredentialManager(credentialManager *credentials.CredentialManager) {
	e.credentialManager = credentialManager
}

// SetConnectionRouter sets the connection router for the engine
func (e *workflowEngineImpl) SetConnectionRouter(connectionRouter connections.ConnectionRouter) {
	e.connectionRouter = connectionRouter
}

// GetRegisteredNodeTypes returns metadata for all registered node executors.
func (e *workflowEngineImpl) GetRegisteredNodeTypes() []NodeTypeInfo {
	var result []NodeTypeInfo
	for typeID, executor := range e.nodeRegistry {
		desc := executor.Description()
		inputs := desc.Inputs
		if len(inputs) == 0 {
			inputs = []string{"main"}
		}
		outputs := desc.Outputs
		if len(outputs) == 0 {
			outputs = []string{"main"}
		}
		result = append(result, NodeTypeInfo{
			TypeID:      typeID,
			DisplayName: desc.Name,
			Description: desc.Description,
			Category:    desc.Category,
			Version:     1,
			Inputs:      inputs,
			Outputs:     outputs,
			Properties:  desc.Properties,
		})
	}
	return result
}

// ExecuteWorkflow executes a complete workflow
func (e *workflowEngineImpl) ExecuteWorkflow(workflow *model.Workflow, inputData []model.DataItem) (*ExecutionResult, error) {
	return e.ExecuteWorkflowWithContext(context.Background(), workflow, inputData)
}

// ExecuteWorkflowWithContext executes a workflow honoring caller cancellation.
func (e *workflowEngineImpl) ExecuteWorkflowWithContext(ctx context.Context, workflow *model.Workflow, inputData []model.DataItem) (*ExecutionResult, error) {
	if workflow == nil {
		return nil, fmt.Errorf("workflow cannot be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, span := startWorkflowSpan(ctx, workflow)
	result, err := e.executeWorkflow(ctx, workflow, inputData)
	endWorkflowSpan(span, result, err)
	return result, err
}

func (e *workflowEngineImpl) executeWorkflow(ctx context.Context, workflow *model.Workflow, inputData []model.DataItem) (*ExecutionResult, error) {
	return e.run(ctx, workflow, inputData, e.invokeNode)
}

func (e *workflowEngineImpl) executeNodeWithContext(
	ctx context.Context,
	executor base.NodeExecutor,
	inputData []model.DataItem,
	nodeParams map[string]interface{},
) ([]model.DataItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if contextExecutor, ok := executor.(base.ContextAwareNodeExecutor); ok {
		return contextExecutor.ExecuteWithContext(ctx, inputData, nodeParams)
	}

	type nodeExecutionResult struct {
		output []model.DataItem
		err    error
	}
	resultChan := make(chan nodeExecutionResult, 1)
	go func() {
		outputData, err := executor.Execute(inputData, nodeParams)
		resultChan <- nodeExecutionResult{output: outputData, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-resultChan:
		return result.output, result.err
	}
}

// ExecuteWorkflowParallel executes multiple workflows in parallel
func (e *workflowEngineImpl) ExecuteWorkflowParallel(workflows []*model.Workflow, inputData [][]model.DataItem) ([]*ExecutionResult, error) {
	if len(workflows) == 0 {
		return []*ExecutionResult{}, nil
	}

	if len(workflows) != len(inputData) {
		return nil, fmt.Errorf("number of workflows (%d) must match number of input data arrays (%d)", len(workflows), len(inputData))
	}

	// Create channel for results
	results := make([]*ExecutionResult, len(workflows))

	// Create wait group to track completion
	var wg sync.WaitGroup
	wg.Add(len(workflows))

	// Execute each workflow in a separate goroutine with panic recovery
	for i, workflow := range workflows {
		go func(index int, wf *model.Workflow, data []model.DataItem) {
			defer wg.Done()

			// Recover from panics to prevent goroutine crashes from blocking WaitGroup
			defer func() {
				if r := recover(); r != nil {
					log.Printf("PANIC in workflow execution %s: %v\n%s", wf.Name, r, debug.Stack())
					results[index] = &ExecutionResult{
						Data:  nil,
						Error: fmt.Errorf("panic during workflow execution: %v", r),
					}
				}
			}()

			// Execute the workflow
			result, err := e.ExecuteWorkflow(wf, data)
			if err != nil {
				results[index] = &ExecutionResult{
					Data:  nil,
					Error: fmt.Errorf("error executing workflow %s: %w", wf.Name, err),
				}
			} else {
				results[index] = result
			}
		}(i, workflow, inputData[i])
	}

	// Wait for all workflows to complete
	wg.Wait()

	return results, nil
}

// findStartingNodes finds nodes that have no incoming connections
func (e *workflowEngineImpl) findStartingNodes(workflow *model.Workflow) []string {
	if workflow == nil || workflow.Connections == nil {
		// If no connections, all nodes are starting nodes
		var allNodes []string
		for _, node := range workflow.Nodes {
			allNodes = append(allNodes, node.Name)
		}
		return allNodes
	}

	// Create a set of all node names
	allNodes := make(map[string]bool)
	for _, node := range workflow.Nodes {
		allNodes[node.Name] = true
	}

	// Find nodes that are targets of connections (have incoming connections)
	nodesWithIncomingConnections := make(map[string]bool)
	for _, connections := range workflow.Connections {
		// Check main connections
		for _, typeConnections := range connections.Main {
			// typeConnections is []Connection
			for _, connection := range typeConnections {
				// connection is a Connection struct
				nodesWithIncomingConnections[connection.Node] = true
			}
		}
	}

	// Starting nodes are those that are not targets of any connection
	var startingNodes []string
	for nodeName := range allNodes {
		if !nodesWithIncomingConnections[nodeName] {
			startingNodes = append(startingNodes, nodeName)
		}
	}

	return startingNodes
}

// nodesWithIncomingConnections returns the names of nodes that some
// connection points at.
func nodesWithIncomingConnections(workflow *model.Workflow) map[string]bool {
	incoming := make(map[string]bool)
	for _, conns := range workflow.Connections {
		for _, outputConns := range conns.Main {
			for _, c := range outputConns {
				incoming[c.Node] = true
			}
		}
	}
	return incoming
}

// routeOutputs sends output i of a multi-output node along the connections
// on Main[i]. Every connected target gets an entry, empty if its output
// produced nothing, so downstream nodes on an untaken branch are skipped.
func routeOutputs(workflow *model.Workflow, nodeName string, outputs [][]model.DataItem) map[string][]model.DataItem {
	routed := make(map[string][]model.DataItem)
	conns, ok := workflow.Connections[nodeName]
	if !ok {
		return routed
	}
	for i, outputConns := range conns.Main {
		var data []model.DataItem
		if i < len(outputs) {
			data = outputs[i]
		}
		for _, c := range outputConns {
			copied := make([]model.DataItem, len(data))
			copy(copied, data)
			routed[c.Node] = append(routed[c.Node], copied...)
			if routed[c.Node] == nil {
				routed[c.Node] = []model.DataItem{}
			}
		}
	}
	return routed
}

// executeOutputsWithContext runs a multi-output node, honouring cancellation.
func executeOutputsWithContext(
	ctx context.Context,
	executor base.MultiOutputNodeExecutor,
	inputData []model.DataItem,
	nodeParams map[string]interface{},
) ([][]model.DataItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		outputs [][]model.DataItem
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		outputs, err := executor.ExecuteOutputs(inputData, nodeParams)
		ch <- result{outputs, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.outputs, r.err
	}
}

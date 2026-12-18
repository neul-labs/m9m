package expressions

import (
	"fmt"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/neul-labs/m9m/internal/model"
)

// WorkflowExecuteMode represents the execution mode of the workflow
type WorkflowExecuteMode string

const (
	ModeCLI        WorkflowExecuteMode = "cli"
	ModeError      WorkflowExecuteMode = "error"
	ModeIntegrated WorkflowExecuteMode = "integrated"
	ModeInternal   WorkflowExecuteMode = "internal"
	ModeManual     WorkflowExecuteMode = "manual"
	ModeRetry      WorkflowExecuteMode = "retry"
	ModeTrigger    WorkflowExecuteMode = "trigger"
	ModeWebhook    WorkflowExecuteMode = "webhook"
	ModeEvaluation WorkflowExecuteMode = "evaluation"
)

// RunExecutionData represents data for a workflow run
type RunExecutionData struct {
	ExecutionData *ExecutionData
	ResultData    *RunData
	ExecutionMode WorkflowExecuteMode
	StartedAt     time.Time
	StoppedAt     *time.Time
	WorkflowData  interface{}
}

// ExecutionData represents execution context data
type ExecutionData struct {
	ContextData        map[string]interface{}
	NodeExecutionStack []interface{}
	MetaData           map[string]interface{}
	WaitingExecution   map[string]interface{}
}

// RunData represents data from previous node runs
type RunData struct {
	NodeData map[string][]NodeExecutionResult
}

// NodeExecutionResult represents the result of executing a node
type NodeExecutionResult struct {
	Data          []model.DataItem `json:"data"`
	Error         *ExecutionError  `json:"error,omitempty"`
	StartTime     time.Time        `json:"startTime"`
	ExecutionTime time.Duration    `json:"executionTime"`
	Source        []interface{}    `json:"source,omitempty"`
}

// ExecutionError represents an error during execution
type ExecutionError struct {
	Name        string      `json:"name"`
	Message     string      `json:"message"`
	Description string      `json:"description"`
	Context     interface{} `json:"context"`
	Cause       interface{} `json:"cause"`
	Timestamp   time.Time   `json:"timestamp"`
	NodeName    string      `json:"nodeName"`
	NodeType    string      `json:"nodeType"`
}

// ExecutionContext represents the context for expression evaluation
type ExpressionContext struct {
	Workflow            *model.Workflow
	RunExecutionData    *RunExecutionData
	RunIndex            int
	ItemIndex           int
	ActiveNodeName      string
	ConnectionInputData []model.DataItem
	SiblingParameters   map[string]interface{}
	Mode                WorkflowExecuteMode
	AdditionalKeys      *AdditionalKeys
	ExecuteData         *ExecuteData
	ContextNodeName     *string
	// Run, when set, supplies node data, paired items, the workflow and
	// the execution id (see RunContext).
	Run *RunContext
}

// AdditionalKeys represents additional context keys
type AdditionalKeys struct {
	ExecutionId           string                 `json:"executionId"`
	CurrentNodeParameters map[string]interface{} `json:"currentNodeParameters"`
	RestApiUrl            string                 `json:"restApiUrl"`
	InstanceBaseUrl       string                 `json:"instanceBaseUrl"`
	WebhookBaseUrl        string                 `json:"webhookBaseUrl"`
	WebhookWaitingBaseUrl string                 `json:"webhookWaitingBaseUrl"`
	WebhookTestBaseUrl    string                 `json:"webhookTestBaseUrl"`
}

// ExecuteData represents additional execution data
type ExecuteData struct {
	Data     interface{}
	Source   interface{}
	Metadata map[string]interface{}
}

// WorkflowDataProxy provides access to workflow data contexts ($json, $input, etc.)
type WorkflowDataProxy struct {
	// Context
	workflow            *model.Workflow
	runExecutionData    *RunExecutionData
	runIndex            int
	itemIndex           int
	activeNodeName      string
	connectionInputData []model.DataItem
	siblingParameters   map[string]interface{}
	mode                WorkflowExecuteMode

	// Additional context
	additionalKeys  *AdditionalKeys
	executeData     *ExecuteData
	contextNodeName *string
	run             *RunContext

	// Caching
	dataCache  map[string]interface{}
	cacheMutex sync.RWMutex

	// JavaScript VM reference
	vm *goja.Runtime
}

// NewWorkflowDataProxy creates a new WorkflowDataProxy instance
func NewWorkflowDataProxy(context *ExpressionContext, vm *goja.Runtime) *WorkflowDataProxy {
	return &WorkflowDataProxy{
		workflow:            context.Workflow,
		runExecutionData:    context.RunExecutionData,
		runIndex:            context.RunIndex,
		itemIndex:           context.ItemIndex,
		activeNodeName:      context.ActiveNodeName,
		connectionInputData: context.ConnectionInputData,
		siblingParameters:   context.SiblingParameters,
		mode:                context.Mode,
		additionalKeys:      context.AdditionalKeys,
		executeData:         context.ExecuteData,
		contextNodeName:     context.ContextNodeName,
		run:                 context.Run,
		dataCache:           make(map[string]interface{}),
		vm:                  vm,
	}
}

// CreateJavaScriptProxy creates a JavaScript object holding every n8n
// context variable.
func (p *WorkflowDataProxy) CreateJavaScriptProxy() goja.Value {
	proxy := p.vm.NewObject()
	for name, v := range p.variables() {
		_ = proxy.Set(name, v)
	}
	return proxy
}

// n8nItem renders a data item the way n8n hands it to code: {json, binary?,
// pairedItem?}.
func n8nItem(item model.DataItem) map[string]interface{} {
	out := map[string]interface{}{"json": item.JSON}
	if item.JSON == nil {
		out["json"] = map[string]interface{}{}
	}
	if len(item.Binary) > 0 {
		out["binary"] = BinaryMap(item.Binary)
	}
	if item.PairedItem != nil {
		out["pairedItem"] = item.PairedItem
	}
	return out
}

// N8nItems renders data items as n8n's [{json, ...}] list.
func N8nItems(items []model.DataItem) []interface{} {
	out := make([]interface{}, len(items))
	for i, item := range items {
		out[i] = n8nItem(item)
	}
	return out
}

// createInputProxy creates the $input context variable. As in n8n, items are
// {json, binary?, pairedItem?} objects: $input.all()[0].json.name,
// $input.first().json, $input.item.json.
func (p *WorkflowDataProxy) createInputProxy() goja.Value {
	inputProxy := p.vm.NewObject()

	connectionArg := func(call goja.FunctionCall, pos int) int {
		if len(call.Arguments) > pos && !goja.IsUndefined(call.Arguments[pos]) {
			return int(call.Arguments[pos].ToInteger())
		}
		return 0
	}

	// $input.all() - all items from the input
	_ = inputProxy.Set("all", p.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		return p.vm.ToValue(N8nItems(p.getInputConnectionData(connectionArg(call, 0))))
	}))

	// $input.first() - first item from the input
	_ = inputProxy.Set("first", p.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		inputData := p.getInputConnectionData(connectionArg(call, 0))
		if len(inputData) > 0 {
			return p.vm.ToValue(n8nItem(inputData[0]))
		}
		return goja.Undefined()
	}))

	// $input.last() - last item from the input
	_ = inputProxy.Set("last", p.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		inputData := p.getInputConnectionData(connectionArg(call, 0))
		if len(inputData) > 0 {
			return p.vm.ToValue(n8nItem(inputData[len(inputData)-1]))
		}
		return goja.Undefined()
	}))

	// $input.item - the current item (a property, as in n8n)
	if p.itemIndex >= 0 && p.itemIndex < len(p.connectionInputData) {
		_ = inputProxy.Set("item", p.vm.ToValue(n8nItem(p.connectionInputData[p.itemIndex])))
	}

	// $input.params - the current node's parameters
	_ = inputProxy.Set("params", p.vm.ToValue(p.siblingParameters))

	return inputProxy
}

// createParameterProxy creates the $parameter context variable
func (p *WorkflowDataProxy) createParameterProxy() goja.Value {
	// Get current node parameters
	currentNode := p.getCurrentNode()
	if currentNode == nil {
		return p.vm.ToValue(map[string]interface{}{})
	}

	// Merge with sibling parameters if available
	parameters := make(map[string]interface{})
	for key, value := range currentNode.Parameters {
		parameters[key] = value
	}

	// Add sibling parameters
	if p.siblingParameters != nil {
		for key, value := range p.siblingParameters {
			parameters[key] = value
		}
	}

	// Add additional keys if available
	if p.additionalKeys != nil && p.additionalKeys.CurrentNodeParameters != nil {
		for key, value := range p.additionalKeys.CurrentNodeParameters {
			parameters[key] = value
		}
	}

	return p.vm.ToValue(parameters)
}

// createEvaluateExpressionProxy creates the legacy $evaluateExpression function
func (p *WorkflowDataProxy) createEvaluateExpressionProxy() goja.Value {
	return p.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(p.vm.NewTypeError("$evaluateExpression requires 1 argument"))
		}

		expression := call.Arguments[0].String()

		// Create a new evaluator for nested expression
		evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())
		context := &ExpressionContext{
			Workflow:            p.workflow,
			RunExecutionData:    p.runExecutionData,
			RunIndex:            p.runIndex,
			ItemIndex:           p.itemIndex,
			ActiveNodeName:      p.activeNodeName,
			ConnectionInputData: p.connectionInputData,
			Mode:                p.mode,
			AdditionalKeys:      p.additionalKeys,
			ExecuteData:         p.executeData,
			Run:                 p.run,
		}

		result, err := evaluator.EvaluateExpression(expression, context)
		if err != nil {
			panic(p.vm.ToValue(fmt.Sprintf("ExpressionError: %s", err.Error())))
		}

		return p.vm.ToValue(result)
	})
}

// Helper methods

// getInputConnectionData gets input data for a specific connection index
func (p *WorkflowDataProxy) getInputConnectionData(connectionIndex int) []model.DataItem {
	// For now, return the main connection input data
	// In a full implementation, this would handle multiple connection indices
	if connectionIndex == 0 {
		return p.connectionInputData
	}
	return []model.DataItem{}
}

// getNodeExecutionData gets execution data for a specific node
func (p *WorkflowDataProxy) getNodeExecutionData(nodeName string) []model.DataItem {
	p.cacheMutex.RLock()
	if cached, exists := p.dataCache[nodeName]; exists {
		p.cacheMutex.RUnlock()
		return cached.([]model.DataItem)
	}
	p.cacheMutex.RUnlock()

	// Load data from the run context, else run execution data
	var data []model.DataItem
	if p.run != nil {
		data, _ = p.run.NodeOutput(nodeName, 0)
	} else if p.runExecutionData != nil && p.runExecutionData.ResultData != nil {
		if nodeResults, exists := p.runExecutionData.ResultData.NodeData[nodeName]; exists {
			if len(nodeResults) > p.runIndex {
				data = nodeResults[p.runIndex].Data
			}
		}
	}

	// Cache the result
	p.cacheMutex.Lock()
	p.dataCache[nodeName] = data
	p.cacheMutex.Unlock()

	return data
}

// getCurrentNode gets the current node being executed
func (p *WorkflowDataProxy) getCurrentNode() *model.Node {
	if p.workflow == nil {
		return nil
	}

	for _, node := range p.workflow.Nodes {
		if node.Name == p.activeNodeName {
			return &node
		}
	}

	return nil
}

// getPairedItemData gets paired item data for lineage tracking
func (p *WorkflowDataProxy) getPairedItemData(nodeName string, itemIndex int) goja.Value {
	// Get the execution data for the node
	nodeData := p.getNodeExecutionData(nodeName)

	if itemIndex >= 0 && itemIndex < len(nodeData) {
		item := nodeData[itemIndex]
		if item.PairedItem != nil {
			return p.vm.ToValue(item.PairedItem)
		}
	}

	return goja.Undefined()
}

// GetCacheKey returns a cache key for this proxy context
func (p *WorkflowDataProxy) GetCacheKey() string {
	return fmt.Sprintf("%s:%d:%d:%s",
		p.activeNodeName, p.runIndex, p.itemIndex, string(p.mode))
}

// Setup configures all n8n context variables in the JavaScript runtime
func (p *WorkflowDataProxy) Setup(vm *goja.Runtime) error {
	p.vm = vm
	for name, v := range p.variables() {
		if err := vm.Set(name, v); err != nil {
			return fmt.Errorf("failed to set %s: %w", name, err)
		}
	}
	return nil
}

// Reset clears the data cache
func (p *WorkflowDataProxy) Reset() {
	p.cacheMutex.Lock()
	defer p.cacheMutex.Unlock()
	p.dataCache = make(map[string]interface{})
}

// NewExpressionContext creates a new expression context with defaults
func NewExpressionContext() *ExpressionContext {
	return &ExpressionContext{
		AdditionalKeys:    &AdditionalKeys{},
		Mode:              ModeManual,
		SiblingParameters: make(map[string]interface{}),
	}
}

// SetVariable sets a variable in the expression context for use in expressions
// Variables are stored in SiblingParameters and can be accessed in expressions
func (ctx *ExpressionContext) SetVariable(name string, value interface{}) {
	if ctx.SiblingParameters == nil {
		ctx.SiblingParameters = make(map[string]interface{})
	}
	ctx.SiblingParameters[name] = value
}

// GetVariables returns all variables set in the expression context
func (ctx *ExpressionContext) GetVariables() map[string]interface{} {
	if ctx.SiblingParameters == nil {
		return make(map[string]interface{})
	}
	return ctx.SiblingParameters
}

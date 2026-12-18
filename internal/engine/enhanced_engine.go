package engine

import (
	"context"
	"fmt"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
)

// EnhancedWorkflowEngine extends the base engine with expression evaluation
type EnhancedWorkflowEngine struct {
	*workflowEngineImpl
	expressionEvaluator *expressions.GojaExpressionEvaluator
	executionMode       expressions.WorkflowExecuteMode
}

// NewEnhancedWorkflowEngine creates a new enhanced workflow engine with expression support
func NewEnhancedWorkflowEngine() *EnhancedWorkflowEngine {
	baseEngine := NewWorkflowEngine().(*workflowEngineImpl)

	return &EnhancedWorkflowEngine{
		workflowEngineImpl:  baseEngine,
		expressionEvaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
		executionMode:       expressions.ModeManual,
	}
}

// SetExecutionMode sets the workflow execution mode
func (e *EnhancedWorkflowEngine) SetExecutionMode(mode expressions.WorkflowExecuteMode) {
	e.executionMode = mode
	e.workflowEngineImpl.mode = mode
}

// ExecuteWorkflowWithExpressions executes a workflow with full expression
// support. Every engine now resolves n8n expressions (see runner.go); this
// is kept for callers of the older API.
func (e *EnhancedWorkflowEngine) ExecuteWorkflowWithExpressions(
	workflow *model.Workflow,
	inputData []model.DataItem,
) (*ExecutionResult, error) {
	return e.ExecuteWorkflowWithContext(context.Background(), workflow, inputData)
}

// GetExpressionEvaluator returns the expression evaluator for external use
func (e *EnhancedWorkflowEngine) GetExpressionEvaluator() *expressions.GojaExpressionEvaluator {
	return e.expressionEvaluator
}

// ValidateWorkflowExpressions validates all expressions in a workflow
func (e *EnhancedWorkflowEngine) ValidateWorkflowExpressions(workflow *model.Workflow) []ExpressionValidationError {
	var errors []ExpressionValidationError

	for _, node := range workflow.Nodes {
		nodeErrors := e.validateNodeParameters(node.Name, node.Parameters)
		errors = append(errors, nodeErrors...)
	}

	return errors
}

// ExpressionValidationError represents an expression validation error
type ExpressionValidationError struct {
	NodeName   string `json:"nodeName"`
	Parameter  string `json:"parameter"`
	Expression string `json:"expression"`
	Error      string `json:"error"`
}

// validateNodeParameters validates expressions in node parameters
func (e *EnhancedWorkflowEngine) validateNodeParameters(
	nodeName string,
	parameters map[string]interface{},
) []ExpressionValidationError {
	var errors []ExpressionValidationError

	for paramName, paramValue := range parameters {
		paramErrors := e.validateParameterValue(nodeName, paramName, "", paramValue)
		errors = append(errors, paramErrors...)
	}

	return errors
}

// validateParameterValue recursively validates expressions in parameter values
func (e *EnhancedWorkflowEngine) validateParameterValue(
	nodeName, paramName, path string,
	value interface{},
) []ExpressionValidationError {
	var errors []ExpressionValidationError

	switch v := value.(type) {
	case string:
		if err := e.expressionEvaluator.ValidateExpression(v); err != nil {
			fullPath := paramName
			if path != "" {
				fullPath = paramName + "." + path
			}
			errors = append(errors, ExpressionValidationError{
				NodeName:   nodeName,
				Parameter:  fullPath,
				Expression: v,
				Error:      err.Error(),
			})
		}

	case map[string]interface{}:
		for key, nestedValue := range v {
			nestedPath := key
			if path != "" {
				nestedPath = path + "." + key
			}
			nestedErrors := e.validateParameterValue(nodeName, paramName, nestedPath, nestedValue)
			errors = append(errors, nestedErrors...)
		}

	case []interface{}:
		for i, nestedValue := range v {
			nestedPath := fmt.Sprintf("[%d]", i)
			if path != "" {
				nestedPath = path + nestedPath
			}
			nestedErrors := e.validateParameterValue(nodeName, paramName, nestedPath, nestedValue)
			errors = append(errors, nestedErrors...)
		}
	}

	return errors
}

// GetExpressionStats returns statistics about expression evaluation
func (e *EnhancedWorkflowEngine) GetExpressionStats() map[string]interface{} {
	return e.expressionEvaluator.GetStats()
}

// GetFunctionHelp returns help for all available expression functions
func (e *EnhancedWorkflowEngine) GetFunctionHelp() map[string]*expressions.FunctionHelp {
	return e.expressionEvaluator.GetFunctionHelp()
}

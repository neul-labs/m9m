package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

const (
	errorTypeMessage = "errorMessage"
	errorTypeObject  = "errorObject"
)

// StopAndErrorNode fails the execution on purpose, with a message from the workflow.
type StopAndErrorNode struct {
	*base.BaseNode
	evaluator *expressions.GojaExpressionEvaluator
}

// NewStopAndErrorNode creates a new Stop and Error node.
func NewStopAndErrorNode() *StopAndErrorNode {
	return &StopAndErrorNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Stop and Error",
			Description: "Stops the execution with an error message",
			Category:    "Core",
		}),
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
	}
}

// Execute returns the configured error for the first item. It does nothing without
// items, so a branch that no item takes doesn't stop the workflow.
func (n *StopAndErrorNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}

	context := &expressions.ExpressionContext{
		ActiveNodeName:      "Stop and Error",
		Mode:                expressions.ModeManual,
		ConnectionInputData: inputData,
		Workflow:            &model.Workflow{},
		AdditionalKeys:      &expressions.AdditionalKeys{},
	}

	var message string
	var err error
	if n.GetStringParameter(nodeParams, "errorType", errorTypeMessage) == errorTypeObject {
		message, err = n.objectMessage(nodeParams["errorObject"], context)
	} else {
		message, err = n.resolveText(nodeParams["errorMessage"], context)
	}
	if err != nil {
		return nil, err
	}
	if message == "" {
		message = "the workflow was stopped without a message"
	}
	return nil, errors.New(message)
}

// resolveText fills in the {{ }} expressions of a text parameter.
func (n *StopAndErrorNode) resolveText(value interface{}, context *expressions.ExpressionContext) (string, error) {
	if text, ok := value.(string); ok {
		// n8n marks a parameter with expressions by a leading "=".
		resolved, err := n.evaluator.ResolveParameterValue(strings.TrimPrefix(text, "="), context)
		if err != nil {
			return "", n.CreateError(fmt.Sprintf("cannot evaluate the error text: %v", err), nil)
		}
		value = resolved
	}

	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	default:
		// An expression can produce a number or an object.
		encoded, err := json.Marshal(v)
		if err != nil {
			return "", n.CreateError(fmt.Sprintf("cannot encode the error text: %v", err), nil)
		}
		return string(encoded), nil
	}
}

// objectMessage picks the error text from errorObject: its message, its description or
// else the whole object.
func (n *StopAndErrorNode) objectMessage(value interface{}, context *expressions.ExpressionContext) (string, error) {
	object, ok := value.(map[string]interface{})
	if ok {
		resolved, err := n.evaluator.ResolveParameterValue(object, context)
		if err != nil {
			return "", n.CreateError(fmt.Sprintf("cannot evaluate errorObject: %v", err), nil)
		}
		object = resolved.(map[string]interface{})
	} else {
		text, err := n.resolveText(value, context)
		if err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(text), &object); err != nil {
			return "", n.CreateError(fmt.Sprintf("errorObject is not a valid JSON object: %v", err), nil)
		}
	}

	for _, key := range []string{"message", "description"} {
		if text, ok := object[key].(string); ok && text != "" {
			return text, nil
		}
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return "", n.CreateError(fmt.Sprintf("cannot encode errorObject: %v", err), nil)
	}
	return string(encoded), nil
}

// ValidateParameters validates Stop and Error node parameters.
func (n *StopAndErrorNode) ValidateParameters(params map[string]interface{}) error {
	switch errorType := n.GetStringParameter(params, "errorType", errorTypeMessage); errorType {
	case errorTypeMessage, errorTypeObject:
		return nil
	default:
		return n.CreateError(fmt.Sprintf("invalid errorType: %s (expected %s or %s)", errorType, errorTypeMessage, errorTypeObject), nil)
	}
}

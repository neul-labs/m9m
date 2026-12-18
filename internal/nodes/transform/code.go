/*
Package transform provides data transformation node implementations for m9m.
*/
package transform

import (
	"context"
	"fmt"
	"strings"

	"github.com/dop251/goja"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	pycode "github.com/neul-labs/m9m/internal/nodes/code"
)

// CodeNode implements the Code node functionality for executing custom code
type CodeNode struct {
	*base.BaseNode
}

// NewCodeNode creates a new Code node
func NewCodeNode() *CodeNode {
	description := base.NodeDescription{
		Name:        "Code",
		Description: "Executes custom code in various languages",
		Category:    "Data Transformation",
	}

	return &CodeNode{
		BaseNode: base.NewBaseNode(description),
	}
}

// Description returns the node description
func (c *CodeNode) Description() base.NodeDescription {
	return c.BaseNode.Description()
}

// ValidateParameters validates Code node parameters. As in n8n, mode
// defaults to runOnceForAllItems and language to JavaScript; the code is
// read from jsCode (n8n) or code (m9m), or pythonCode for Python.
func (c *CodeNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return c.CreateError("parameters cannot be nil", nil)
	}

	if mode, ok := params["mode"]; ok {
		modeStr, ok := mode.(string)
		if !ok {
			return c.CreateError("mode must be a string", nil)
		}
		if modeStr != "runOnceForAllItems" && modeStr != "runOnceForEachItem" {
			return c.CreateError(fmt.Sprintf("invalid mode: %s", modeStr), nil)
		}
	}

	language := "javascript"
	if l, ok := params["language"]; ok {
		lStr, ok := l.(string)
		if !ok {
			return c.CreateError("language must be a string", nil)
		}
		language = normaliseCodeLanguage(lStr)
		if language == "" {
			return c.CreateError(fmt.Sprintf("invalid language: %s", lStr), nil)
		}
	}

	key, present := codeParamKey(params, language)
	if !present {
		return c.CreateError("code parameter is required", nil)
	}
	if _, ok := params[key].(string); !ok {
		return c.CreateError("code must be a string", nil)
	}
	return nil
}

// normaliseCodeLanguage maps n8n's and m9m's language names to
// "javascript", "python" or "go"; "" if unknown.
func normaliseCodeLanguage(l string) string {
	switch strings.ToLower(l) {
	case "javascript", "js":
		return "javascript"
	case "python", "pythonnative":
		return "python"
	case "go":
		return "go"
	}
	return ""
}

// codeParamKey returns the parameter that holds the code and whether it is set.
func codeParamKey(params map[string]interface{}, language string) (string, bool) {
	keys := []string{"jsCode", "code"}
	if language == "python" {
		keys = []string{"pythonCode", "code"}
	}
	for _, k := range keys {
		if _, ok := params[k]; ok {
			return k, true
		}
	}
	return keys[0], false
}

// Execute processes the Code node operation
func (c *CodeNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return c.ExecuteWithContext(context.Background(), inputData, nodeParams)
}

// ExecuteWithContext processes the Code node operation; ctx bounds Python
// runs.
func (c *CodeNode) ExecuteWithContext(ctx context.Context, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}

	// Get parameters from node parameters
	mode := c.GetStringParameter(nodeParams, "mode", "runOnceForAllItems")
	language := normaliseCodeLanguage(c.GetStringParameter(nodeParams, "language", "javascript"))
	key, _ := codeParamKey(nodeParams, language)
	code := c.GetStringParameter(nodeParams, key, "")

	// Validate parameters
	if code == "" {
		return nil, c.CreateError("code parameter cannot be empty", nil)
	}

	// Execute code based on language
	switch language {
	case "javascript":
		return c.executeJavaScript(mode, code, inputData, nodeParams)
	case "python":
		return c.executePython(ctx, mode, code, inputData)
	case "go":
		return nil, c.CreateError("the go language is not supported by the Code node; use javascript or python", nil)
	default:
		return nil, c.CreateError(fmt.Sprintf("unsupported language: %s", language), nil)
	}
}

// executeJavaScript executes JavaScript code using the Goja-based expression system
func (c *CodeNode) executeJavaScript(mode, code string, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	// Create Goja expression evaluator
	evaluator := expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig())

	// Process based on mode
	switch mode {
	case "runOnceForAllItems":
		return c.executeJavaScriptForAllItems(evaluator, code, inputData, nodeParams)
	case "runOnceForEachItem":
		return c.executeJavaScriptForEachItem(evaluator, code, inputData, nodeParams)
	default:
		return nil, c.CreateError(fmt.Sprintf("unsupported mode: %s", mode), nil)
	}
}

// executePython runs Python code with the shared runner in package code
// (a python3 subprocess with n8n's _input/_json API).
func (c *CodeNode) executePython(ctx context.Context, mode, code string, inputData []model.DataItem) ([]model.DataItem, error) {
	out, err := pycode.RunPython(ctx, code, mode, inputData)
	if err != nil {
		return nil, c.CreateError(fmt.Sprintf("failed to execute Python code: %v", err), nil)
	}
	return out, nil
}

// executeJavaScriptForAllItems executes code once for all items.
func (c *CodeNode) executeJavaScriptForAllItems(evaluator *expressions.GojaExpressionEvaluator, code string, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	items := copyItems(inputData)
	context := &expressions.ExpressionContext{
		ActiveNodeName:      "Code",
		ConnectionInputData: items,
		Mode:                expressions.ModeManual,
		AdditionalKeys:      &expressions.AdditionalKeys{},
		SiblingParameters:   nodeParams,
	}

	script, wrapped := prepareCodeScript(code, false)
	result, err := evaluator.EvaluateCode(script, context)
	if err == nil {
		result, err = settleCodeResult(result)
	}
	if err != nil {
		return nil, c.CreateError(fmt.Sprintf("failed to execute JavaScript code: %v", err), nil)
	}
	if wrapped && result == nil {
		return nil, c.CreateError("Code doesn't return items properly: return an array of objects, e.g. [{json: {...}}]", nil)
	}
	return c.convertCodeResult(result, inputData)
}

// executeJavaScriptForEachItem executes code once per item, with $json,
// $input.item and item bound to that item.
func (c *CodeNode) executeJavaScriptForEachItem(evaluator *expressions.GojaExpressionEvaluator, code string, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	items := copyItems(inputData)
	script, wrapped := prepareCodeScript(code, true)
	var out []model.DataItem

	for i, item := range inputData {
		context := &expressions.ExpressionContext{
			ItemIndex:           i,
			ActiveNodeName:      "Code",
			ConnectionInputData: items,
			Mode:                expressions.ModeManual,
			AdditionalKeys:      &expressions.AdditionalKeys{},
			SiblingParameters:   nodeParams,
		}

		itemResult, err := evaluator.EvaluateCode(script, context)
		if err == nil {
			itemResult, err = settleCodeResult(itemResult)
		}
		if err != nil {
			return nil, c.CreateError(fmt.Sprintf("failed to execute JavaScript code for item %d: %v", i, err), nil)
		}
		if wrapped && itemResult == nil {
			return nil, c.CreateError(fmt.Sprintf("Code doesn't return an object for item %d", i), nil)
		}

		if list, ok := itemResult.([]interface{}); ok && wrapped {
			converted, err := c.convertCodeResult(list, inputData)
			if err != nil {
				return nil, err
			}
			for j := range converted {
				if converted[j].PairedItem == nil {
					converted[j].PairedItem = map[string]interface{}{"item": i}
				}
			}
			out = append(out, converted...)
			continue
		}

		converted, err := c.convertSingleCodeResult(itemResult, item)
		if err != nil {
			return nil, c.CreateError(fmt.Sprintf("failed to convert result for item %d: %v", i, err), nil)
		}
		if converted.PairedItem == nil {
			converted.PairedItem = map[string]interface{}{"item": i}
		}
		out = append(out, converted)
	}

	return out, nil
}

// prepareCodeScript turns Code node source into a runnable script.
//
// n8n code is a function body: it uses top-level return and may use await.
// Such code is wrapped in a function that also binds the legacy items (all
// items) and item (current item) names. Code that already compiles as a
// script (m9m's older "expression; value" style) runs unchanged, and its
// completion value is the result. The second result reports wrapping.
func prepareCodeScript(code string, perItem bool) (string, bool) {
	if _, err := goja.Compile("code", code, false); err == nil {
		return code, false
	}
	fn := "function"
	if strings.Contains(code, "await") {
		fn = "async function"
	}
	itemExpr := "undefined"
	if perItem {
		itemExpr = "$input.item"
	}
	return "(function (items, item) { return (" + fn + " () {\n" + code + "\n})(); })($input.all(), " + itemExpr + ")", true
}

// settleCodeResult unwraps the promise an async Code body returns.
func settleCodeResult(result interface{}) (interface{}, error) {
	p, ok := result.(*goja.Promise)
	if !ok {
		return result, nil
	}
	switch p.State() {
	case goja.PromiseStateFulfilled:
		if p.Result() == nil {
			return nil, nil
		}
		return p.Result().Export(), nil
	case goja.PromiseStateRejected:
		return nil, fmt.Errorf("%v", p.Result())
	}
	return nil, fmt.Errorf("async code did not finish: timers and network I/O are not available in the Code node")
}

// convertCodeResult converts what a Code body returned into items, as n8n
// does: [{json: {...}}] is used as is (binary and pairedItem kept), plain
// objects are wrapped, and a single object becomes a one-item list.
func (c *CodeNode) convertCodeResult(result interface{}, inputData []model.DataItem) ([]model.DataItem, error) {
	if resultSlice, ok := result.([]interface{}); ok {
		converted := make([]model.DataItem, len(resultSlice))
		for i, item := range resultSlice {
			converted[i] = codeValueToItem(item)
		}
		return converted, nil
	}
	return []model.DataItem{codeValueToItem(result)}, nil
}

// codeValueToItem converts one returned value to an item.
func codeValueToItem(v interface{}) model.DataItem {
	m, ok := v.(map[string]interface{})
	if !ok {
		return model.DataItem{JSON: map[string]interface{}{"result": v}}
	}
	inner, hasJSON := m["json"].(map[string]interface{})
	if !hasJSON {
		return model.DataItem{JSON: m}
	}
	item := model.DataItem{JSON: inner}
	if p, ok := m["pairedItem"]; ok {
		item.PairedItem = p
	}
	if b, ok := m["binary"].(map[string]model.BinaryData); ok {
		item.Binary = b
	}
	return item
}

// convertSingleCodeResult converts a single per-item code result to an item.
func (c *CodeNode) convertSingleCodeResult(result interface{}, originalItem model.DataItem) (model.DataItem, error) {
	newItem := codeValueToItem(result)
	if newItem.Binary == nil && originalItem.Binary != nil {
		newItem.Binary = make(map[string]model.BinaryData, len(originalItem.Binary))
		for k, v := range originalItem.Binary {
			newItem.Binary[k] = v
		}
	}
	if newItem.PairedItem == nil && originalItem.PairedItem != nil {
		newItem.PairedItem = originalItem.PairedItem
	}
	return newItem, nil
}

// copyItems deep-copies items so code that mutates item.json does not change
// the output of upstream nodes.
func copyItems(in []model.DataItem) []model.DataItem {
	out := make([]model.DataItem, len(in))
	for i, item := range in {
		out[i] = model.DataItem{
			JSON:       deepCopyValue(item.JSON).(map[string]interface{}),
			Binary:     item.Binary,
			PairedItem: item.PairedItem,
		}
	}
	return out
}

func deepCopyValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, inner := range x {
			out[k] = deepCopyValue(inner)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, inner := range x {
			out[i] = deepCopyValue(inner)
		}
		return out
	case nil:
		return v
	}
	return v
}

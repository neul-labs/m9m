package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// RespondToWebhookNode implements n8n's Respond to Webhook node
// (n8n-nodes-base.respondToWebhook, typeVersions 1 to 1.4). It computes the
// HTTP response from its parameters and hands it to the
// base.WebhookResponder carried by the execution context, which the webhook
// handler then sends. Without a responder (a manual run, say) it only passes
// its input through.
type RespondToWebhookNode struct {
	*base.BaseNode
}

// NewRespondToWebhookNode creates a Respond to Webhook node.
func NewRespondToWebhookNode() *RespondToWebhookNode {
	return &RespondToWebhookNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Respond to Webhook",
		Description: "Returns data for the webhook that started the workflow",
		Category:    "Core",
	})}
}

// ValidateParameters checks respondWith.
func (n *RespondToWebhookNode) ValidateParameters(params map[string]interface{}) error {
	switch rw := n.GetStringParameter(params, "respondWith", "firstIncomingItem"); rw {
	case "allIncomingItems", "firstIncomingItem", "json", "text", "binary", "noData", "redirect":
		return nil
	case "jwt":
		return fmt.Errorf("respondWith %q is not supported", rw)
	default:
		return fmt.Errorf("unknown respondWith %q", rw)
	}
}

// Execute runs the node without a webhook responder.
func (n *RespondToWebhookNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), inputData, nodeParams)
}

// ExecuteWithContext computes the response, sets it on the responder in ctx
// (if any) and passes the input through.
func (n *RespondToWebhookNode) ExecuteWithContext(ctx context.Context, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	resp, err := n.BuildResponse(inputData, nodeParams)
	if err != nil {
		return nil, err
	}
	if r := base.WebhookResponderFrom(ctx); r != nil {
		r.Set(resp)
	}
	return inputData, nil
}

// BuildResponse computes the webhook response for inputData.
func (n *RespondToWebhookNode) BuildResponse(inputData []model.DataItem, nodeParams map[string]interface{}) (base.WebhookResponse, error) {
	params, err := base.ResolveItemParams(nodeParams, "Respond to Webhook", inputData, 0)
	if err != nil {
		return base.WebhookResponse{}, err
	}
	respondWith := n.GetStringParameter(params, "respondWith", "firstIncomingItem")
	options, _ := params["options"].(map[string]interface{})

	resp := base.WebhookResponse{StatusCode: http.StatusOK, Headers: map[string]string{}}
	if respondWith == "redirect" {
		resp.StatusCode = http.StatusTemporaryRedirect
	}
	if code, ok := toInt(options["responseCode"]); ok && code > 0 {
		resp.StatusCode = code
	}
	responseKey, _ := options["responseKey"].(string)

	setJSON := func(v interface{}) error {
		if responseKey != "" {
			v = setPath(responseKey, v)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		resp.Body = b
		resp.Headers["content-type"] = "application/json; charset=utf-8"
		return nil
	}

	switch respondWith {
	case "allIncomingItems":
		all := make([]interface{}, 0, len(inputData))
		for _, it := range inputData {
			all = append(all, jsonOrEmpty(it.JSON))
		}
		if err := setJSON(all); err != nil {
			return resp, err
		}
	case "firstIncomingItem":
		var first interface{} = map[string]interface{}{}
		if len(inputData) > 0 {
			first = jsonOrEmpty(inputData[0].JSON)
		}
		if err := setJSON(first); err != nil {
			return resp, err
		}
	case "json":
		body := params["responseBody"]
		if s, ok := body.(string); ok {
			s = strings.TrimSpace(s)
			if s == "" {
				body = map[string]interface{}{}
			} else {
				var parsed interface{}
				if err := json.Unmarshal([]byte(s), &parsed); err != nil {
					return resp, fmt.Errorf("invalid JSON in 'Response Body' field: %v", err)
				}
				body = parsed
			}
		}
		if body == nil {
			body = map[string]interface{}{}
		}
		if err := setJSON(body); err != nil {
			return resp, err
		}
	case "text":
		resp.Body = []byte(fmt.Sprint(valueOr(params["responseBody"], "")))
		resp.Headers["content-type"] = "text/plain; charset=utf-8"
	case "binary":
		if len(inputData) == 0 {
			return resp, fmt.Errorf("no binary data to respond with: the node received no items")
		}
		prop := "data"
		if n.GetStringParameter(params, "responseDataSource", "automatically") == "set" {
			prop = n.GetStringParameter(params, "inputFieldName", "data")
		}
		bin, ok := inputData[0].Binary[prop]
		if !ok && n.GetStringParameter(params, "responseDataSource", "automatically") == "automatically" {
			for _, b := range inputData[0].Binary {
				bin, ok = b, true
				break
			}
		}
		if !ok {
			return resp, fmt.Errorf("no binary data in property %q of the first item", prop)
		}
		data, err := base64.StdEncoding.DecodeString(bin.Data)
		if err != nil {
			return resp, fmt.Errorf("binary property %q is not valid base64: %v", prop, err)
		}
		resp.Body = data
		mime := bin.MimeType
		if mime == "" {
			mime = "application/octet-stream"
		}
		resp.Headers["content-type"] = mime
	case "noData":
	case "redirect":
		resp.Headers["location"] = fmt.Sprint(valueOr(params["redirectURL"], ""))
	}

	if hdrs, ok := options["responseHeaders"].(map[string]interface{}); ok {
		if entries, ok := hdrs["entries"].([]interface{}); ok {
			for _, e := range entries {
				em, _ := e.(map[string]interface{})
				name, _ := em["name"].(string)
				if name == "" {
					continue
				}
				resp.Headers[strings.ToLower(name)] = fmt.Sprint(valueOr(em["value"], ""))
			}
		}
	}
	return resp, nil
}

func jsonOrEmpty(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{}
	}
	return m
}

func valueOr(v, def interface{}) interface{} {
	if v == nil {
		return def
	}
	return v
}

// setPath wraps v under a dotted key: "a.b" -> {"a": {"b": v}}.
func setPath(key string, v interface{}) map[string]interface{} {
	parts := strings.Split(key, ".")
	var out interface{} = v
	for i := len(parts) - 1; i >= 0; i-- {
		out = map[string]interface{}{parts[i]: out}
	}
	return out.(map[string]interface{})
}

func toInt(v interface{}) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(x))
		return i, err == nil
	}
	return 0, false
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves them against the first input item itself.
func (n *RespondToWebhookNode) ResolvesOwnExpressions() bool { return true }

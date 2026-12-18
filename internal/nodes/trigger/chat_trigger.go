package trigger

import (
	"github.com/google/uuid"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ChatTriggerNode implements @n8n/n8n-nodes-langchain.chatTrigger
// (typeVersion 1, 1.1). The webhook server hands it one item per chat
// message shaped like n8n's webhook output ({headers, params, query, body,
// method, path, webhookUrl}); body is what n8n's chat widget posts:
// {sessionId, action, chatInput}. A flat item without a body key is read
// as the message itself, for tests and manual runs.
//
// Output, as in n8n: the posted body with sessionId, action (default
// "sendMessage") and chatInput set. chatInput is also taken from "message"
// or "text"; a missing sessionId is generated.
type ChatTriggerNode struct {
	*base.BaseNode
}

// NewChatTriggerNode creates the chat trigger node.
func NewChatTriggerNode() *ChatTriggerNode {
	return &ChatTriggerNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "When chat message received",
			Description: "Starts the workflow when a chat message is received",
			Category:    "Trigger",
		}),
	}
}

// Execute shapes each incoming message like n8n's chat trigger output.
func (n *ChatTriggerNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	out := make([]model.DataItem, 0, len(items))
	for i, item := range items {
		body := submittedBody(item.JSON)
		j := map[string]interface{}{}
		for k, v := range body {
			if k == "message" || k == "text" {
				continue
			}
			j[k] = v
		}
		chatInput, ok := body["chatInput"].(string)
		if !ok {
			if s, ok := body["message"].(string); ok {
				chatInput = s
			} else if s, ok := body["text"].(string); ok {
				chatInput = s
			}
		}
		j["chatInput"] = chatInput
		if s, ok := body["sessionId"].(string); !ok || s == "" {
			j["sessionId"] = uuid.NewString()
		}
		if a, ok := body["action"].(string); !ok || a == "" {
			j["action"] = "sendMessage"
		}
		out = append(out, model.DataItem{JSON: j, Binary: item.Binary, PairedItem: map[string]interface{}{"item": i}})
	}
	return out, nil
}

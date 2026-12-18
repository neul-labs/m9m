package langchain

import (
	"context"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ChainLLMNode is n8n's Basic LLM Chain (@n8n/n8n-nodes-langchain.chainLlm):
// one prompt to the connected chat model, output {text}.
type ChainLLMNode struct{ *base.BaseNode }

// NewChainLLMNode creates the Basic LLM Chain node.
func NewChainLLMNode() *ChainLLMNode {
	return &ChainLLMNode{base.NewBaseNode(base.NodeDescription{
		Name:        "Basic LLM Chain",
		Description: "A simple chain to prompt a large language model",
		Category:    "ai",
		Inputs:      []string{"main", "ai_languageModel", "ai_outputParser"},
		Outputs:     []string{"main"},
	})}
}

// ResolvesOwnExpressions: the chain resolves its parameters per item.
func (n *ChainLLMNode) ResolvesOwnExpressions() bool { return true }

// Execute runs without sub-nodes and fails; the engine uses ExecuteWithContext.
func (n *ChainLLMNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext prompts the model once per input item.
func (n *ChainLLMNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, raw map[string]interface{}) ([]model.DataItem, error) {
	name := n.Description().Name
	if rc := expressions.RunContextFrom(ctx); rc != nil && rc.ActiveNode != "" {
		name = rc.ActiveNode
	}
	out := make([]model.DataItem, 0, len(items))
	for i, item := range items {
		params, err := expressions.ResolveParams(ctx, raw, items, i)
		if err != nil {
			return nil, err
		}
		root := newRootContext(ctx, items, i)
		chat, err := root.chatModel(name)
		if err != nil {
			return nil, err
		}
		var parser *outputParser
		if boolParam(params, "hasOutputParser") || len(root.ofType("ai_outputParser")) > 0 {
			if parser, err = root.outputParser(); err != nil {
				return nil, err
			}
		}
		// v1.0-1.3 used "prompt"; v1.4+ promptType + "text".
		prompt := ""
		if _, ok := params["prompt"]; ok && params["promptType"] == nil {
			prompt = str(params, "prompt", "")
		} else {
			prompt = promptText(params, item, "text")
		}
		if strings.TrimSpace(prompt) == "" {
			return nil, fmt.Errorf("%s: no prompt (expected $json.chatInput, or set the prompt to Define below)", name)
		}
		var messages []Message
		if mv, ok := params["messages"].(map[string]interface{}); ok {
			list, _ := mv["messageValues"].([]interface{})
			for _, m := range list {
				mm, _ := m.(map[string]interface{})
				text := str(mm, "message", "")
				switch str(mm, "type", "SystemMessagePromptTemplate") {
				case "AIMessagePromptTemplate":
					messages = append(messages, Message{Role: "assistant", Content: text})
				case "HumanMessagePromptTemplate":
					messages = append(messages, Message{Role: "user", Content: text})
				default:
					messages = append(messages, Message{Role: "system", Content: text})
				}
			}
		}
		if parser != nil {
			prompt += "\n\n" + parser.instructions()
		}
		messages = append(messages, Message{Role: "user", Content: prompt})
		res, err := chat.Chat(ctx, messages, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		j := map[string]interface{}{"text": res.Content}
		if parser != nil {
			v, err := parser.parse(res.Content)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			j = map[string]interface{}{"output": v}
		}
		out = append(out, model.DataItem{JSON: j, PairedItem: map[string]interface{}{"item": i}})
	}
	return out, nil
}

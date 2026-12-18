package langchain

import (
	"context"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/pkg/observability"
)

const (
	defaultSystemMessage = "You are a helpful assistant"
	maxIterationsMessage = "Agent stopped due to max iterations."
)

// AgentNode is n8n's AI Agent (@n8n/n8n-nodes-langchain.agent): a tools
// agent loop over the connected chat model, memory, tools and output
// parser.
type AgentNode struct{ *base.BaseNode }

// NewAgentNode creates the AI Agent node.
func NewAgentNode() *AgentNode {
	return &AgentNode{base.NewBaseNode(base.NodeDescription{
		Name:        "AI Agent",
		Description: "Generates an action plan and executes it, using external tools",
		Category:    "ai",
		Inputs:      []string{"main", "ai_languageModel", "ai_memory", "ai_tool", "ai_outputParser"},
		Outputs:     []string{"main"},
	})}
}

// ResolvesOwnExpressions: the agent resolves its own and its sub-nodes'
// parameters per item.
func (n *AgentNode) ResolvesOwnExpressions() bool { return true }

// Execute runs without sub-nodes and fails; the engine uses ExecuteWithContext.
func (n *AgentNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext runs the agent once per input item.
func (n *AgentNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, raw map[string]interface{}) ([]model.DataItem, error) {
	out := make([]model.DataItem, 0, len(items))
	for i, item := range items {
		params, err := expressions.ResolveParams(ctx, raw, items, i)
		if err != nil {
			return nil, err
		}
		res, err := n.runItem(ctx, items, i, item, params)
		if err != nil {
			return nil, err
		}
		out = append(out, model.DataItem{JSON: res, PairedItem: map[string]interface{}{"item": i}})
	}
	return out, nil
}

func (n *AgentNode) runItem(ctx context.Context, items []model.DataItem, i int, item model.DataItem, params map[string]interface{}) (map[string]interface{}, error) {
	name := n.Description().Name
	if rc := expressions.RunContextFrom(ctx); rc != nil && rc.ActiveNode != "" {
		name = rc.ActiveNode
	}
	switch kind := str(params, "agent", "toolsAgent"); kind {
	case "toolsAgent", "conversationalAgent", "openAiFunctionsAgent", "reActAgent":
	default:
		return nil, fmt.Errorf("%s: the %s agent type is not supported by m9m (use the Tools Agent)", name, kind)
	}
	root := newRootContext(ctx, items, i)
	chat, err := root.chatModel(name)
	if err != nil {
		return nil, err
	}
	mem, err := root.memory()
	if err != nil {
		return nil, err
	}
	tools, err := root.tools()
	if err != nil {
		return nil, err
	}
	var parser *outputParser
	if boolParam(params, "hasOutputParser") || len(root.ofType("ai_outputParser")) > 0 {
		if parser, err = root.outputParser(); err != nil {
			return nil, err
		}
	}

	input := promptText(params, item, "text")
	if strings.TrimSpace(input) == "" {
		return nil, fmt.Errorf("%s: no prompt (expected $json.chatInput, or set the prompt to Define below)", name)
	}
	opts := options(params)
	system := str(opts, "systemMessage", defaultSystemMessage)
	if parser != nil {
		system += "\n\n" + parser.instructions()
	}
	maxIter := 10
	if v, ok := number(opts["maxIterations"]); ok && v > 0 {
		maxIter = int(v)
	}

	ctx, span := observability.StartInvokeAgent(ctx, name, "")
	var runErr error
	defer func() { observability.EndSpan(span, runErr) }()

	messages := []Message{{Role: "system", Content: system}}
	if mem != nil {
		messages = append(messages, mem.Load()...)
	}
	messages = append(messages, Message{Role: "user", Content: input})
	specs := make([]ToolSpec, len(tools))
	byName := map[string]Tool{}
	for k, t := range tools {
		specs[k] = t.Spec
		byName[t.Spec.Name] = t
	}

	var steps []interface{}
	final, stopped := "", true
	for iter := 0; iter < maxIter; iter++ {
		res, err := chat.Chat(ctx, messages, specs)
		if err != nil {
			runErr = err
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if len(res.ToolCalls) == 0 {
			final, stopped = res.Content, false
			break
		}
		messages = append(messages, Message{Role: "assistant", Content: res.Content, ToolCalls: res.ToolCalls})
		for k, call := range res.ToolCalls {
			if call.ID == "" {
				call.ID = fmt.Sprintf("call_%d_%d", iter, k)
				res.ToolCalls[k].ID = call.ID
			}
			observation := ""
			t, ok := byName[call.Name]
			if !ok {
				observation = fmt.Sprintf("Error: %s is not a valid tool, try another one.", call.Name)
			} else if r, err := t.Run(ctx, call.Arguments); err != nil {
				observation = "Error: " + err.Error()
			} else {
				observation = r
			}
			var toolInput interface{} = call.Arguments
			if ok && t.stringInput {
				toolInput = inputString(call.Arguments)
			}
			steps = append(steps, map[string]interface{}{
				"action": map[string]interface{}{
					"tool":       call.Name,
					"toolInput":  toolInput,
					"toolCallId": call.ID,
					"log":        res.Content,
				},
				"observation": observation,
			})
			messages = append(messages, Message{Role: "tool", Content: observation, ToolCallID: call.ID, ToolName: call.Name})
		}
	}
	if stopped {
		final = maxIterationsMessage
	}

	out := map[string]interface{}{"output": final}
	if parser != nil && !stopped {
		v, err := parser.parse(final)
		if err != nil {
			runErr = err
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out["output"] = v
	}
	if mem != nil {
		mem.Save(input, final)
	}
	if boolParam(opts, "returnIntermediateSteps") {
		if steps == nil {
			steps = []interface{}{}
		}
		out["intermediateSteps"] = steps
	}
	return out, nil
}

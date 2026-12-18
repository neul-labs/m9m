package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/pkg/observability"
)

// AnthropicNode interacts with Anthropic (Claude) API
type AnthropicNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewAnthropicNode creates a new Anthropic node
func NewAnthropicNode() *AnthropicNode {
	return &AnthropicNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Anthropic",
			Description: "Use Anthropic's Claude models for text generation and analysis",
			Category:    "ai",
		}),
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// Execute processes input with Anthropic API
func (n *AnthropicNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), inputData, nodeParams)
}

// ExecuteWithContext processes input with Anthropic API, honouring
// cancellation and emitting a `chat {model}` span per call.
func (n *AnthropicNode) ExecuteWithContext(ctx context.Context, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	// Get parameters
	apiKey := n.GetStringParameter(nodeParams, "apiKey", "")
	modelName := n.GetStringParameter(nodeParams, "model", "claude-3-5-sonnet-20241022")
	prompt := n.GetStringParameter(nodeParams, "prompt", "")
	maxTokens := n.GetIntParameter(nodeParams, "maxTokens", 1024)
	temperature := nodeParams["temperature"]
	if temperature == nil {
		temperature = 1.0
	}

	if apiKey == "" {
		return nil, fmt.Errorf("apiKey is required")
	}

	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}

	var results []model.DataItem

	for range inputData {
		item, err := n.chat(ctx, apiKey, modelName, prompt, maxTokens, temperature)
		if err != nil {
			return nil, err
		}
		results = append(results, item)
	}

	return results, nil
}

// chat performs one Messages API call inside a `chat {model}` span.
func (n *AnthropicNode) chat(ctx context.Context, apiKey, modelName, prompt string, maxTokens int, temperature interface{}) (item model.DataItem, err error) {
	ctx, span := observability.StartChat(ctx, "anthropic", modelName)
	defer func() { observability.EndSpan(span, err) }()

	payload := map[string]interface{}{
		"model": modelName,
		"messages": []map[string]interface{}{
			{"role": "user", "content": prompt},
		},
		"max_tokens":  maxTokens,
		"temperature": temperature,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return item, fmt.Errorf("failed to marshal payload: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.anthropic.com/v1/messages", bytes.NewBuffer(jsonData))
	if err != nil {
		return item, fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return item, fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return item, fmt.Errorf("anthropic API returned status %d", resp.StatusCode)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return item, fmt.Errorf("failed to decode response: %v", err)
	}

	usage, _ := result["usage"].(map[string]interface{})
	responseModel, _ := result["model"].(string)
	observability.RecordChatResponse(span, observability.ChatUsage{
		ResponseModel:        responseModel,
		InputTokens:          jsonInt(usage["input_tokens"]),
		OutputTokens:         jsonInt(usage["output_tokens"]),
		CacheReadInputTokens: jsonInt(usage["cache_read_input_tokens"]),
	})

	content, ok := result["content"].([]interface{})
	if !ok || len(content) == 0 {
		return item, fmt.Errorf("no content in Anthropic response")
	}
	firstContent, _ := content[0].(map[string]interface{})
	text, ok := firstContent["text"].(string)
	if !ok {
		return item, fmt.Errorf("no text content in Anthropic response")
	}
	observability.RecordChatContent(span, prompt, text)

	return model.DataItem{
		JSON: map[string]interface{}{
			"prompt":     prompt,
			"response":   text,
			"model":      modelName,
			"usage":      result["usage"],
			"stopReason": result["stop_reason"],
		},
	}, nil
}

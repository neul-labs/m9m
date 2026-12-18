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

// OpenAINode interacts with OpenAI API
type OpenAINode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewOpenAINode creates a new OpenAI node
func NewOpenAINode() *OpenAINode {
	return &OpenAINode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "OpenAI",
			Description: "Use OpenAI's GPT models for text generation and completion",
			Category:    "ai",
		}),
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// Execute processes input with OpenAI API
func (n *OpenAINode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), inputData, nodeParams)
}

// ExecuteWithContext processes input with OpenAI API, honouring cancellation
// and emitting a `chat {model}` span per call.
func (n *OpenAINode) ExecuteWithContext(ctx context.Context, inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	// Get parameters
	apiKey := n.GetStringParameter(nodeParams, "apiKey", "")
	modelName := n.GetStringParameter(nodeParams, "model", "gpt-3.5-turbo")
	prompt := n.GetStringParameter(nodeParams, "prompt", "")
	maxTokens := n.GetIntParameter(nodeParams, "maxTokens", 1000)
	temperature := nodeParams["temperature"]
	if temperature == nil {
		temperature = 0.7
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

// chat performs one chat completion call inside a `chat {model}` span.
func (n *OpenAINode) chat(ctx context.Context, apiKey, modelName, prompt string, maxTokens int, temperature interface{}) (item model.DataItem, err error) {
	ctx, span := observability.StartChat(ctx, "openai", modelName)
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

	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.openai.com/v1/chat/completions", bytes.NewBuffer(jsonData))
	if err != nil {
		return item, fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return item, fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return item, fmt.Errorf("openai API returned status %d", resp.StatusCode)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return item, fmt.Errorf("failed to decode response: %v", err)
	}

	usage, _ := result["usage"].(map[string]interface{})
	cached := int64(-1)
	if details, ok := usage["prompt_tokens_details"].(map[string]interface{}); ok {
		cached = jsonInt(details["cached_tokens"])
	}
	responseModel, _ := result["model"].(string)
	observability.RecordChatResponse(span, observability.ChatUsage{
		ResponseModel:        responseModel,
		InputTokens:          jsonInt(usage["prompt_tokens"]),
		OutputTokens:         jsonInt(usage["completion_tokens"]),
		CacheReadInputTokens: cached,
	})

	choices, ok := result["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return item, fmt.Errorf("no choices in OpenAI response")
	}
	choice, _ := choices[0].(map[string]interface{})
	message, _ := choice["message"].(map[string]interface{})
	content, ok := message["content"].(string)
	if !ok {
		return item, fmt.Errorf("no message content in OpenAI response")
	}
	observability.RecordChatContent(span, prompt, content)

	return model.DataItem{
		JSON: map[string]interface{}{
			"prompt":       prompt,
			"response":     content,
			"model":        modelName,
			"usage":        result["usage"],
			"finishReason": choice["finish_reason"],
		},
	}, nil
}

// jsonInt converts a decoded JSON number to int64; -1 if absent or not a number.
func jsonInt(v interface{}) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	return -1
}

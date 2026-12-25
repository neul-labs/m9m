package messaging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// DiscordNode sends messages to Discord
type DiscordNode struct {
	*base.BaseNode
	httpClient *http.Client
	evaluator  *expressions.GojaExpressionEvaluator
}

// NewDiscordNode creates a new Discord node
func NewDiscordNode() *DiscordNode {
	return &DiscordNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Discord",
			Description: "Send messages and interact with Discord",
			Category:    "communication",
		}),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
	}
}

// Execute sends one Discord message per input item. Parameters are
// evaluated for each item, so "=Order {{ $json.id }}" gives each item its own
// content.
func (n *DiscordNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	var results []model.DataItem
	for i := range inputData {
		params, err := base.ResolveItemParameters(n.evaluator, "Discord", nodeParams, inputData, i)
		if err != nil {
			return nil, fmt.Errorf("failed to evaluate parameters for item %d: %w", i, err)
		}
		result, err := n.sendOne(params)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

// sendOne sends a single message using already-evaluated parameters.
func (n *DiscordNode) sendOne(nodeParams map[string]interface{}) (model.DataItem, error) {
	webhookURL := n.GetStringParameter(nodeParams, "webhookUrl", "")
	content := n.GetStringParameter(nodeParams, "content", "")
	username := n.GetStringParameter(nodeParams, "username", "m9m Bot")
	avatarURL := n.GetStringParameter(nodeParams, "avatarUrl", "")

	if webhookURL == "" {
		return model.DataItem{}, fmt.Errorf("webhookUrl is required")
	}
	if content == "" {
		return model.DataItem{}, fmt.Errorf("content is required")
	}

	payload := map[string]interface{}{
		"content":  content,
		"username": username,
	}
	if avatarURL != "" {
		payload["avatar_url"] = avatarURL
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return model.DataItem{}, fmt.Errorf("failed to marshal payload: %v", err)
	}

	resp, err := n.httpClient.Post(webhookURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return model.DataItem{}, fmt.Errorf("failed to send request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return model.DataItem{}, fmt.Errorf("discord returned status %d", resp.StatusCode)
	}

	return model.DataItem{
		JSON: map[string]interface{}{
			"success":  true,
			"content":  content,
			"username": username,
			"status":   resp.StatusCode,
		},
	}, nil
}

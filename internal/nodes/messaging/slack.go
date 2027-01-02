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

// SlackNode sends messages to Slack
type SlackNode struct {
	*base.BaseNode
	httpClient *http.Client
	evaluator  *expressions.GojaExpressionEvaluator
}

// NewSlackNode creates a new Slack node
func NewSlackNode() *SlackNode {
	return &SlackNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Slack",
			Description: "Send messages and interact with Slack",
			Category:    "communication",
		}),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
	}
}

// Execute sends one Slack message per input item. Parameters are evaluated
// for each item, so "=Order {{ $json.id }}" gives each item its own text.
func (n *SlackNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	var results []model.DataItem
	for i := range inputData {
		params, err := base.ResolveItemParameters(n.evaluator, "Slack", nodeParams, inputData, i)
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
func (n *SlackNode) sendOne(nodeParams map[string]interface{}) (model.DataItem, error) {
	// Get parameters
	webhookURL := n.GetStringParameter(nodeParams, "webhookUrl", "")
	text := n.GetStringParameter(nodeParams, "text", "")
	channel := n.GetStringParameter(nodeParams, "channel", "")
	username := n.GetStringParameter(nodeParams, "username", "m9m Bot")

	// Also check for authentication token
	token := n.GetStringParameter(nodeParams, "token", "")

	if webhookURL == "" && token == "" {
		return model.DataItem{}, fmt.Errorf("either webhookUrl or token is required")
	}

	if text == "" {
		return model.DataItem{}, fmt.Errorf("text is required")
	}

	if webhookURL != "" {
		if err := n.sendViaWebhook(webhookURL, text, username); err != nil {
			return model.DataItem{}, fmt.Errorf("failed to send message: %v", err)
		}
		return model.DataItem{
			JSON: map[string]interface{}{
				"success": true,
				"text":    text,
				"method":  "webhook",
			},
		}, nil
	}

	// Use API token method
	if channel == "" {
		return model.DataItem{}, fmt.Errorf("channel is required when using token authentication")
	}
	if err := n.sendViaAPI(token, channel, text); err != nil {
		return model.DataItem{}, fmt.Errorf("failed to send message: %v", err)
	}
	return model.DataItem{
		JSON: map[string]interface{}{
			"success": true,
			"text":    text,
			"channel": channel,
			"method":  "api",
		},
	}, nil
}

// sendViaWebhook sends a message using Slack webhook
func (n *SlackNode) sendViaWebhook(webhookURL, text, username string) error {
	payload := map[string]interface{}{
		"text":     text,
		"username": username,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %v", err)
	}

	resp, err := n.httpClient.Post(webhookURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("slack returned status %d", resp.StatusCode)
	}

	return nil
}

// sendViaAPI sends a message using Slack API
func (n *SlackNode) sendViaAPI(token, channel, text string) error {
	payload := map[string]interface{}{
		"channel": channel,
		"text":    text,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %v", err)
	}

	req, err := http.NewRequest("POST", "https://slack.com/api/chat.postMessage", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("failed to decode response: %v", err)
	}

	if ok, exists := result["ok"].(bool); !exists || !ok {
		errMsg := "unknown error"
		if msg, exists := result["error"].(string); exists {
			errMsg = msg
		}
		return fmt.Errorf("slack API error: %s", errMsg)
	}

	return nil
}

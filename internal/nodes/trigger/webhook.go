package trigger

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// WebhookNode implements the Webhook trigger node
type WebhookNode struct {
	*base.BaseNode
	server *http.Server
}

// NewWebhookNode creates a new Webhook node
func NewWebhookNode() *WebhookNode {
	description := base.NodeDescription{
		Name:        "Webhook",
		Description: "Receives HTTP webhook requests",
		Category:    "Trigger",
	}

	return &WebhookNode{
		BaseNode: base.NewBaseNode(description),
	}
}

// Execute processes the Webhook node
func (w *WebhookNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	// Webhook nodes are typically triggered externally
	// This method handles the webhook data processing

	// Extract webhook configuration
	path, _ := nodeParams["path"].(string)
	method, _ := nodeParams["httpMethod"].(string)
	if method == "" {
		method = "POST"
	}

	// For execution context, we assume webhook data is already provided in inputData
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}

	var outputData []model.DataItem

	for _, item := range inputData {
		// Create webhook response data structure
		webhookData := map[string]interface{}{
			"headers": item.JSON["headers"],
			"params":  item.JSON["params"],
			"query":   item.JSON["query"],
			"body":    item.JSON["body"],
			"method":  method,
			"path":    path,
		}

		// Authentication is enforced by the HTTP webhook handler
		// (internal/webhooks) before the workflow runs, using the node's
		// stored credential. The node itself does not re-check it.

		outputItem := model.DataItem{
			JSON: webhookData,
		}

		outputData = append(outputData, outputItem)
	}

	return outputData, nil
}

// ValidateParameters validates Webhook node parameters
func (w *WebhookNode) ValidateParameters(params map[string]interface{}) error {
	// Path is required
	if _, ok := params["path"]; !ok {
		return fmt.Errorf("webhook path is required")
	}

	// Validate HTTP method if specified
	if method, ok := params["httpMethod"].(string); ok {
		validMethods := map[string]bool{
			"GET": true, "POST": true, "PUT": true, "DELETE": true,
			"PATCH": true, "HEAD": true, "OPTIONS": true,
		}
		if !validMethods[strings.ToUpper(method)] {
			return fmt.Errorf("invalid HTTP method: %s", method)
		}
	}

	return nil
}

// GetWebhookInfo returns webhook configuration for external webhook server
func (w *WebhookNode) GetWebhookInfo(params map[string]interface{}) map[string]interface{} {
	path, _ := params["path"].(string)
	method, _ := params["httpMethod"].(string)
	if method == "" {
		method = "POST"
	}

	return map[string]interface{}{
		"path":   path,
		"method": strings.ToUpper(method),
		"type":   "webhook",
	}
}
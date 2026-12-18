package webhooks

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/ids"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/runs"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// WebhookManager manages webhook registration and execution
type WebhookManager struct {
	storage         WebhookStorage
	workflowStorage storage.WorkflowStorage
	engine          engine.WorkflowEngine
	activeHooks     map[string]*Webhook // path:method:test -> webhook
	mu              sync.RWMutex
}

// NewWebhookManager creates a new webhook manager
func NewWebhookManager(webhookStorage WebhookStorage, workflowStorage storage.WorkflowStorage, engine engine.WorkflowEngine) *WebhookManager {
	return &WebhookManager{
		storage:         webhookStorage,
		workflowStorage: workflowStorage,
		engine:          engine,
		activeHooks:     make(map[string]*Webhook),
	}
}

// RegisterWebhook registers a webhook for a workflow node
func (m *WebhookManager) RegisterWebhook(webhook *Webhook) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Validate webhook
	if err := m.validateWebhook(webhook); err != nil {
		return fmt.Errorf("invalid webhook: %w", err)
	}

	// Generate ID if not provided
	if webhook.ID == "" {
		webhook.ID = ids.New("webhook")
	}

	// Normalize path (ensure leading slash)
	webhook.Path = normalizePath(webhook.Path)

	// Set defaults
	if webhook.Method == "" {
		webhook.Method = "POST"
	}
	if webhook.ResponseMode == "" {
		webhook.ResponseMode = "onReceived"
	}
	if webhook.ResponseData == "" {
		webhook.ResponseData = "firstEntryJson"
	}

	// Save to storage
	if err := m.storage.SaveWebhook(webhook); err != nil {
		return fmt.Errorf("failed to save webhook: %w", err)
	}

	// Add to active hooks if active
	if webhook.Active {
		key := makeWebhookKey(webhook.Path, webhook.Method, webhook.IsTest)
		if cur, taken := m.activeHooks[key]; taken && (cur.TenantID != webhook.TenantID || cur.WorkflowID != webhook.WorkflowID) {
			_ = m.storage.DeleteWebhook(webhook.ID)
			return fmt.Errorf("%w: %s %s", ErrPathInUse, webhook.Method, webhook.Path)
		}
		m.activeHooks[key] = webhook
		log.Printf("✅ Webhook registered: %s %s (workflow=%s, test=%v)",
			webhook.Method, webhook.Path, webhook.WorkflowID, webhook.IsTest)
	}

	return nil
}

// UnregisterWebhook removes a webhook
func (m *WebhookManager) UnregisterWebhook(webhookID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	webhook, err := m.storage.GetWebhook(webhookID)
	if err != nil {
		return err
	}

	// Remove from active hooks
	key := makeWebhookKey(webhook.Path, webhook.Method, webhook.IsTest)
	delete(m.activeHooks, key)

	// Delete from storage
	if err := m.storage.DeleteWebhook(webhookID); err != nil {
		return fmt.Errorf("failed to delete webhook: %w", err)
	}

	log.Printf("❌ Webhook unregistered: %s %s", webhook.Method, webhook.Path)
	return nil
}

// GetWebhook retrieves a webhook by ID
func (m *WebhookManager) GetWebhook(webhookID string) (*Webhook, error) {
	return m.storage.GetWebhook(webhookID)
}

// GetWebhookByPath retrieves a webhook by path and method
func (m *WebhookManager) GetWebhookByPath(path string, method string, isTest bool) (*Webhook, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	path = normalizePath(path)
	key := makeWebhookKey(path, method, isTest)

	webhook, exists := m.activeHooks[key]
	if !exists {
		return nil, fmt.Errorf("webhook not found: %s %s (test=%v)", method, path, isTest)
	}

	return webhook, nil
}

// ListWebhooks lists all webhooks for a workflow
func (m *WebhookManager) ListWebhooks(workflowID string) ([]*Webhook, error) {
	return m.storage.ListWebhooks(workflowID)
}

// RegisterWorkflowWebhooks registers all webhooks for a workflow, in the
// workflow's tenant (workflow.WorkspaceID). It returns the first error, for
// example a path another tenant already uses; earlier registrations stay.
func (m *WebhookManager) RegisterWorkflowWebhooks(workflow *model.Workflow, isTest bool) error {
	var first error
	for i := range workflow.Nodes {
		node := &workflow.Nodes[i]
		if node.Disabled != nil && *node.Disabled {
			continue
		}
		if isWebhookNode(node.Type) {
			webhook := m.createWebhookFromNode(workflow, node, isTest)
			if err := m.RegisterWebhook(webhook); err != nil {
				log.Printf("⚠️  Failed to register webhook for node %s: %v", node.Name, err)
				if first == nil {
					first = err
				}
			}
		}
	}
	return first
}

// UnregisterWorkflowWebhooks removes all webhooks for a workflow
func (m *WebhookManager) UnregisterWorkflowWebhooks(workflowID string) error {
	webhooks, err := m.storage.ListWebhooks(workflowID)
	if err != nil {
		return err
	}

	for _, webhook := range webhooks {
		if err := m.UnregisterWebhook(webhook.ID); err != nil {
			log.Printf("⚠️  Failed to unregister webhook %s: %v", webhook.ID, err)
		}
	}

	return nil
}

// ExecuteWebhook executes a webhook and returns the response.
func (m *WebhookManager) ExecuteWebhook(webhook *Webhook, request *WebhookRequest) (*WebhookResponse, error) {
	return m.ExecuteWebhookContext(context.Background(), webhook, request)
}

// ExecuteWebhookContext runs the webhook's workflow in the webhook's tenant,
// starting from the trigger node (other triggers and unrelated branches do
// not run), records the execution in that tenant, and builds the HTTP
// response following n8n's responseMode:
//   - onReceived: 200 {"message":"Workflow was started"} at once, the run
//     continues in the background;
//   - lastNode: the last node's output (responseData firstEntryJson,
//     allEntries or noData);
//   - responseNode: whatever a Respond to Webhook node set.
func (m *WebhookManager) ExecuteWebhookContext(ctx context.Context, webhook *Webhook, request *WebhookRequest) (*WebhookResponse, error) {
	startTime := time.Now()

	workflow, err := storage.ForTenant(m.workflowStorage, webhook.TenantID).GetWorkflow(webhook.WorkflowID)
	if err != nil {
		return nil, fmt.Errorf("workflow not found: %s", webhook.WorkflowID)
	}
	if webhook.NodeID != "" {
		workflow = runs.FromTrigger(workflow, webhook.NodeID)
	}

	inputData := m.prepareInputData(request)
	responder := &base.WebhookResponder{}
	mode := "webhook"
	if webhook.IsTest {
		mode = "test"
	}
	run := func(ctx context.Context) (*model.WorkflowExecution, *engine.ExecutionResult, error) {
		ctx = base.WithWebhookResponder(ctx, responder)
		return runs.Execute(ctx, m.workflowStorage, m.engine, workflow, inputData, runs.Options{
			Tenant:   webhook.TenantID,
			Mode:     mode,
			Metadata: map[string]interface{}{"webhookId": webhook.ID, "path": webhook.Path},
		})
	}

	if webhook.ResponseMode == "onReceived" || webhook.ResponseMode == "" {
		go func() {
			exec, _, err := run(context.Background())
			m.recordExecution(webhook, request, exec, nil, err, startTime)
		}()
		return &WebhookResponse{
			StatusCode: 200,
			Headers:    map[string]string{"Content-Type": "application/json"},
			Body:       map[string]interface{}{"message": "Workflow was started"},
		}, nil
	}

	exec, result, executionErr := run(ctx)
	if executionErr != nil {
		m.recordExecution(webhook, request, exec, nil, executionErr, startTime)
		return nil, fmt.Errorf("workflow execution failed: %w", executionErr)
	}

	var response *WebhookResponse
	if r, ok := responder.Get(); ok {
		response = &WebhookResponse{StatusCode: r.StatusCode, Headers: r.Headers, Body: r.Body}
		if response.StatusCode == 0 {
			response.StatusCode = 200
		}
		if response.Headers == nil {
			response.Headers = map[string]string{}
		}
	} else if webhook.ResponseMode == "responseNode" {
		response = &WebhookResponse{StatusCode: 200, Headers: map[string]string{}, Body: []byte{}}
	} else {
		response = m.prepareResponse(webhook, result)
	}
	m.recordExecution(webhook, request, exec, response, nil, startTime)
	return response, nil
}

func (m *WebhookManager) recordExecution(webhook *Webhook, request *WebhookRequest, exec *model.WorkflowExecution, response *WebhookResponse, runErr error, start time.Time) {
	record := &WebhookExecution{
		ID:        ids.New("wh_exec"),
		WebhookID: webhook.ID,
		Request:   request,
		Response:  response,
		CreatedAt: time.Now(),
		Duration:  time.Since(start).Milliseconds(),
		Status:    "success",
	}
	if exec != nil {
		record.ExecutionID = exec.ID
	}
	if runErr != nil {
		record.Status, record.Error = "failed", runErr.Error()
	}
	if err := m.storage.SaveWebhookExecution(record); err != nil {
		log.Printf("⚠️  Failed to save webhook execution: %v", err)
	}
}

// ListWebhooksForTenant lists a tenant's webhooks, optionally for one
// workflow.
func (m *WebhookManager) ListWebhooksForTenant(tenant, workflowID string) ([]*Webhook, error) {
	all, err := m.storage.ListWebhooks(workflowID)
	if err != nil {
		return nil, err
	}
	out := []*Webhook{}
	for _, w := range all {
		if sameTenant(w.TenantID, tenant) {
			out = append(out, w)
		}
	}
	return out, nil
}

// UnregisterWorkflowWebhooksForTenant removes a tenant's webhooks for a
// workflow (workflow IDs are only unique per tenant).
func (m *WebhookManager) UnregisterWorkflowWebhooksForTenant(tenant, workflowID string) error {
	hooks, err := m.ListWebhooksForTenant(tenant, workflowID)
	if err != nil {
		return err
	}
	for _, w := range hooks {
		if err := m.UnregisterWebhook(w.ID); err != nil {
			log.Printf("⚠️  Failed to unregister webhook %s: %v", w.ID, err)
		}
	}
	return nil
}

func sameTenant(a, b string) bool {
	if a == "" {
		a = tenancy.DefaultID
	}
	if b == "" {
		b = tenancy.DefaultID
	}
	return a == b
}

// LoadActiveWebhooks loads all active webhooks into memory
func (m *WebhookManager) LoadActiveWebhooks() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	webhooks, err := m.storage.ListWebhooks("")
	if err != nil {
		return fmt.Errorf("failed to load webhooks: %w", err)
	}

	count := 0
	for _, webhook := range webhooks {
		if webhook.Active {
			key := makeWebhookKey(webhook.Path, webhook.Method, webhook.IsTest)
			m.activeHooks[key] = webhook
			count++
		}
	}

	log.Printf("📡 Loaded %d active webhooks", count)
	return nil
}

// Helper methods

func (m *WebhookManager) validateWebhook(webhook *Webhook) error {
	if webhook.WorkflowID == "" {
		return fmt.Errorf("workflow ID is required")
	}
	if webhook.Path == "" {
		return fmt.Errorf("path is required")
	}
	return nil
}

func (m *WebhookManager) createWebhookFromNode(workflow *model.Workflow, node *model.Node, isTest bool) *Webhook {
	// n8n's URL path: the node's path parameter, else its webhookId.
	path := strings.Trim(getStringParam(node.Parameters, "path", ""), "/")
	if path == "" {
		path = node.WebhookID
	}
	method := strings.ToUpper(getStringParam(node.Parameters, "httpMethod", "POST"))
	responseMode := getStringParam(node.Parameters, "responseMode", "onReceived")
	switch node.Type {
	case "n8n-nodes-base.formTrigger":
		method = "POST"
		if responseMode == "onReceived" {
			// n8n's form answers with its completion page; m9m answers with
			// the run's output so the submitter sees a result.
			responseMode = "lastNode"
		}
	case "n8n-nodes-base.chatTrigger", "@n8n/n8n-nodes-langchain.chatTrigger":
		// n8n serves chats at /webhook/<webhookId>/chat.
		if node.WebhookID != "" {
			path = node.WebhookID + "/chat"
		}
		method = "POST"
		if responseMode == "onReceived" || getStringParam(node.Parameters, "mode", "") == "" {
			responseMode = "lastNode"
		}
	}
	authType := getStringParam(node.Parameters, "authentication", "none")
	switch authType {
	case "basicAuth":
		authType = "basic"
	case "headerAuth":
		authType = "header"
	}
	// Credentials for basic/header auth arrive injected into the node's
	// parameters ("httpBasicAuth_user", "httpHeaderAuth_name", ...); see
	// credentials.InjectNodeCredentials.
	authData := map[string]interface{}{
		"username":    node.Parameters["httpBasicAuth_user"],
		"password":    node.Parameters["httpBasicAuth_password"],
		"headerName":  node.Parameters["httpHeaderAuth_name"],
		"headerValue": node.Parameters["httpHeaderAuth_value"],
	}
	responseData := "firstEntryJson"
	if rd := getStringParam(node.Parameters, "responseData", ""); rd != "" {
		responseData = rd
	}

	return &Webhook{
		WorkflowID:   workflow.ID,
		TenantID:     workflow.WorkspaceID,
		NodeID:       node.Name,
		Path:         normalizePath(path),
		Method:       method,
		IsTest:       isTest,
		Active:       workflow.Active && !isTest,
		AuthType:     authType,
		AuthData:     authData,
		ResponseMode: responseMode,
		ResponseData: responseData,
	}
}

func (m *WebhookManager) prepareInputData(request *WebhookRequest) []model.DataItem {
	data := map[string]interface{}{
		"headers": request.Headers,
		"params":  request.Query,
		"query":   request.Query,
		"body":    request.Body,
		"method":  request.Method,
		"path":    request.Path,
	}

	return []model.DataItem{
		{
			JSON: data,
		},
	}
}

func (m *WebhookManager) prepareResponse(webhook *Webhook, result *engine.ExecutionResult) *WebhookResponse {
	response := &WebhookResponse{
		StatusCode: 200,
		Headers:    webhook.ResponseHeaders,
	}

	if response.Headers == nil {
		response.Headers = make(map[string]string)
	}
	response.Headers["Content-Type"] = "application/json"

	// Based on response mode
	switch webhook.ResponseData {
	case "firstEntryJson":
		if len(result.Data) > 0 {
			response.Body = result.Data[0].JSON
		} else {
			response.Body = map[string]interface{}{"message": "success"}
		}
	case "allEntries":
		entries := make([]map[string]interface{}, len(result.Data))
		for i, item := range result.Data {
			entries[i] = item.JSON
		}
		response.Body = entries
	case "noData":
		response.Body = map[string]interface{}{"message": "success"}
	default:
		if len(result.Data) > 0 {
			response.Body = result.Data[0].JSON
		}
	}

	return response
}

// Helper functions

// isWebhookNode reports whether nodeType is an HTTP trigger (webhook, form
// or chat trigger). Respond to Webhook is not.
func isWebhookNode(nodeType string) bool { return runs.IsWebhookTrigger(nodeType) }

// ErrPathInUse is returned when an active webhook path and method already
// belong to another workflow or tenant.
var ErrPathInUse = errors.New("webhook path already in use")

func normalizePath(path string) string {
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

func makeWebhookKey(path, method string, isTest bool) string {
	testSuffix := ""
	if isTest {
		testSuffix = ":test"
	}
	return fmt.Sprintf("%s:%s%s", strings.ToUpper(method), path, testSuffix)
}

func getStringParam(params map[string]interface{}, key, defaultValue string) string {
	if val, ok := params[key]; ok {
		if str, ok := val.(string); ok {
			return str
		}
	}
	return defaultValue
}

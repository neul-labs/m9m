package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"sync"

	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
)

// Server represents an MCP server for m9m
type Server struct {
	mu sync.RWMutex

	// Core m9m components
	engine      engine.WorkflowEngine
	storage     storage.WorkflowStorage
	scheduler   *scheduler.WorkflowScheduler
	credentials *credentials.CredentialManager

	// MCP components
	tools map[string]ToolHandler
	// toolDefs holds the advertised definition of each tool registered
	// with RegisterToolDef. Tools registered with RegisterTool only get a
	// placeholder definition.
	toolDefs map[string]Tool
	// aliases maps a legacy tool name to its canonical name. Aliases can be
	// called but are never listed.
	aliases map[string]string
	prompts map[string]PromptDef
	// callContext, when set, derives the context for a tool call from the
	// request's _meta (e.g. to join a client's trace via traceparent).
	callContext  func(ctx context.Context, meta map[string]interface{}) context.Context
	instructions string
	resources    map[string]ResourceHandler
	// templates holds the advertised metadata for patterns registered with
	// RegisterResourceTemplate, keyed by URI template.
	templates map[string]ResourceTemplate

	// Server info
	name    string
	version string

	// State
	initialized bool
	logger      *log.Logger
}

// ToolHandler is a function that handles a tool call
type ToolHandler func(ctx context.Context, args map[string]interface{}) (*CallToolResult, error)

// ResourceHandler is a function that handles a resource read
type ResourceHandler func(ctx context.Context, uri string) (*ReadResourceResult, error)

// ServerOption configures the server
type ServerOption func(*Server)

// WithLogger sets a custom logger
func WithLogger(logger *log.Logger) ServerOption {
	return func(s *Server) {
		s.logger = logger
	}
}

// WithName sets the server name
func WithName(name string) ServerOption {
	return func(s *Server) {
		s.name = name
	}
}

// WithInstructions sets the instructions returned from initialize.
func WithInstructions(text string) ServerOption {
	return func(s *Server) {
		s.instructions = text
	}
}

// WithCallContext installs a hook that derives each tool call's context
// from the request's _meta object.
func WithCallContext(fn func(ctx context.Context, meta map[string]interface{}) context.Context) ServerOption {
	return func(s *Server) {
		s.callContext = fn
	}
}

// WithVersion sets the server version
func WithVersion(version string) ServerOption {
	return func(s *Server) {
		s.version = version
	}
}

// NewServer creates a new MCP server
func NewServer(opts ...ServerOption) *Server {
	s := &Server{
		tools:     make(map[string]ToolHandler),
		toolDefs:  make(map[string]Tool),
		aliases:   make(map[string]string),
		prompts:   make(map[string]PromptDef),
		resources: make(map[string]ResourceHandler),
		templates: make(map[string]ResourceTemplate),
		name:      "m9m-mcp-server",
		version:   "1.0.0",
		logger:    log.Default(),
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// Initialize sets up the server with m9m components
func (s *Server) Initialize(
	eng engine.WorkflowEngine,
	store storage.WorkflowStorage,
	sched *scheduler.WorkflowScheduler,
	creds *credentials.CredentialManager,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.engine = eng
	s.storage = store
	s.scheduler = sched
	s.credentials = creds

	return nil
}

// RegisterTool registers a tool handler
func (s *Server) RegisterTool(name string, handler ToolHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[name] = handler
}

// RegisterToolDef registers a tool with its full advertised definition.
func (s *Server) RegisterToolDef(def Tool, handler ToolHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[def.Name] = handler
	s.toolDefs[def.Name] = def
}

// RegisterAlias makes a legacy tool name callable as canonical. Aliases are
// not advertised in tools/list.
func (s *Server) RegisterAlias(alias, canonical string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aliases[alias] = canonical
}

// ToolNames returns the advertised tool names, sorted.
func (s *Server) ToolNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RegisterResource registers a resource handler for a URI pattern. The
// pattern may contain {var} path segments; see MatchResourceTemplate.
func (s *Server) RegisterResource(pattern string, handler ResourceHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources[pattern] = handler
}

// RegisterResourceTemplate registers a handler for template.URITemplate and
// advertises it in resources/templates/list. Templates without {var}
// segments are also returned by resources/list as concrete resources.
func (s *Server) RegisterResourceTemplate(template ResourceTemplate, handler ResourceHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources[template.URITemplate] = handler
	s.templates[template.URITemplate] = template
}

// Engine returns the workflow engine
func (s *Server) Engine() engine.WorkflowEngine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.engine
}

// Storage returns the workflow storage
func (s *Server) Storage() storage.WorkflowStorage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.storage
}

// Scheduler returns the workflow scheduler
func (s *Server) Scheduler() *scheduler.WorkflowScheduler {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scheduler
}

// Credentials returns the credential manager
func (s *Server) Credentials() *credentials.CredentialManager {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.credentials
}

// HandleRequest processes a single MCP request and returns a response
func (s *Server) HandleRequest(ctx context.Context, req *Request) *Response {
	// Notifications never get a response.
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}
	switch req.Method {
	case "initialize":
		return s.handleInitialize(ctx, req)
	case "initialized":
		return s.handleInitialized(ctx, req)
	case "prompts/list":
		return s.handleListPrompts(ctx, req)
	case "prompts/get":
		return s.handleGetPrompt(ctx, req)
	case "logging/setLevel":
		return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Result: map[string]interface{}{}}
	case "ping":
		return s.handlePing(ctx, req)
	case "tools/list":
		return s.handleListTools(ctx, req)
	case "tools/call":
		return s.handleCallTool(ctx, req)
	case "resources/list":
		return s.handleListResources(ctx, req)
	case "resources/read":
		return s.handleReadResource(ctx, req)
	case "resources/templates/list":
		return s.handleListResourceTemplates(ctx, req)
	default:
		if req.ID == nil {
			// An unknown notification: JSON-RPC forbids replying.
			return nil
		}
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   ErrMethodNotFound,
		}
	}
}

func (s *Server) handleInitialize(ctx context.Context, req *Request) *Response {
	var params InitializeParams
	if req.Params != nil {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &Response{
				JSONRPC: JSONRPCVersion,
				ID:      req.ID,
				Error:   InvalidParamsError(err.Error()),
			}
		}
	}

	s.mu.Lock()
	s.initialized = true
	s.mu.Unlock()

	version := ProtocolVersion
	for _, v := range SupportedProtocolVersions {
		if params.ProtocolVersion == v {
			version = v
			break
		}
	}

	result := InitializeResult{
		ProtocolVersion: version,
		Instructions:    s.instructions,
		Capabilities: ServerCapabilities{
			Tools: &ToolsCapability{
				ListChanged: false,
			},
			Resources: &ResourcesCapability{
				Subscribe:   false,
				ListChanged: false,
			},
			Prompts: &PromptsCapability{},
			Logging: &LoggingCapability{},
		},
		ServerInfo: ServerInfo{
			Name:    s.name,
			Version: s.version,
		},
	}

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  result,
	}
}

func (s *Server) handleInitialized(ctx context.Context, req *Request) *Response {
	// Notification - no response needed, but we return empty for consistency
	return nil
}

func (s *Server) handlePing(ctx context.Context, req *Request) *Response {
	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  map[string]interface{}{},
	}
}

func (s *Server) handleListTools(ctx context.Context, req *Request) *Response {
	s.mu.RLock()
	defer s.mu.RUnlock()

	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	tools := make([]Tool, 0, len(names))
	for _, name := range names {
		if def, ok := s.toolDefs[name]; ok {
			tools = append(tools, def)
			continue
		}
		if tool := s.getToolDefinition(name); tool != nil {
			tools = append(tools, *tool)
		}
	}

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  ListToolsResult{Tools: tools},
	}
}

func (s *Server) handleCallTool(ctx context.Context, req *Request) *Response {
	var params CallToolParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   InvalidParamsError(err.Error()),
		}
	}

	s.mu.RLock()
	name := params.Name
	if canonical, isAlias := s.aliases[name]; isAlias {
		name = canonical
	}
	handler, ok := s.tools[name]
	callContext := s.callContext
	s.mu.RUnlock()

	if !ok {
		// Per MCP, an unknown tool is a protocol error (-32602).
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   NewError(ErrCodeInvalidParams, fmt.Sprintf("Unknown tool: %s", params.Name), nil),
		}
	}

	if callContext != nil && params.Meta != nil {
		ctx = callContext(ctx, params.Meta)
	}
	if params.Arguments == nil {
		params.Arguments = map[string]interface{}{}
	}
	result, err := handler(ctx, params.Arguments)
	if err != nil {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Result:  ErrorContent(err.Error()),
		}
	}

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  result,
	}
}

func (s *Server) handleListResources(ctx context.Context, req *Request) *Response {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resources := make([]Resource, 0)
	for _, t := range s.sortedTemplates() {
		if strings.Contains(t.URITemplate, "{") {
			continue
		}
		resources = append(resources, Resource{
			URI:         t.URITemplate,
			Name:        t.Name,
			Description: t.Description,
			MimeType:    t.MimeType,
		})
	}

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  ListResourcesResult{Resources: resources},
	}
}

func (s *Server) handleReadResource(ctx context.Context, req *Request) *Response {
	var params ReadResourceParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   InvalidParamsError(err.Error()),
		}
	}

	// Find the most specific matching resource handler
	s.mu.RLock()
	var handler ResourceHandler
	if pattern, ok := bestResourcePattern(s.resources, params.URI); ok {
		handler = s.resources[pattern]
	}
	s.mu.RUnlock()

	if handler == nil {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   ResourceNotFoundError(params.URI),
		}
	}

	result, err := handler(ctx, params.URI)
	if errors.Is(err, ErrResourceNotFound) {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   ResourceNotFoundError(params.URI),
		}
	}
	if err != nil {
		return &Response{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Error:   NewError(ErrCodeInternal, err.Error(), nil),
		}
	}

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  result,
	}
}

func (s *Server) handleListResourceTemplates(ctx context.Context, req *Request) *Response {
	s.mu.RLock()
	templates := s.sortedTemplates()
	s.mu.RUnlock()

	return &Response{
		JSONRPC: JSONRPCVersion,
		ID:      req.ID,
		Result:  ListResourceTemplatesResult{ResourceTemplates: templates},
	}
}

// sortedTemplates returns the registered templates ordered by URI template.
// The caller must hold s.mu.
func (s *Server) sortedTemplates() []ResourceTemplate {
	templates := make([]ResourceTemplate, 0, len(s.templates))
	for _, t := range s.templates {
		templates = append(templates, t)
	}
	sort.Slice(templates, func(i, j int) bool {
		return templates[i].URITemplate < templates[j].URITemplate
	})
	return templates
}

// getToolDefinition returns the tool definition for a given tool name
// This will be overridden by the tools package
func (s *Server) getToolDefinition(name string) *Tool {
	// Default implementation - tools will register their own definitions
	return &Tool{
		Name:        name,
		Description: "m9m tool",
		InputSchema: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	}
}

// ErrResourceNotFound is returned (possibly wrapped) by a ResourceHandler
// when the requested resource does not exist; resources/read then answers
// with a resource-not-found error instead of an internal error.
var ErrResourceNotFound = errors.New("resource not found")

// MatchResourceTemplate matches uri against a pattern such as
// "m9m://executions/{id}/logs". Path segments must match one for one: a
// {name} segment matches any single non-empty segment and is returned in
// vars, every other segment must be equal. A trailing slash is ignored.
func MatchResourceTemplate(pattern, uri string) (vars map[string]string, ok bool) {
	ps := splitResourcePath(pattern)
	us := splitResourcePath(uri)
	if len(ps) != len(us) {
		return nil, false
	}
	vars = make(map[string]string)
	for i, p := range ps {
		if name, isVar := templateVar(p); isVar {
			if us[i] == "" {
				return nil, false
			}
			vars[name] = us[i]
			continue
		}
		if p != us[i] {
			return nil, false
		}
	}
	return vars, true
}

// matchResourcePattern checks if a URI matches a resource pattern
func matchResourcePattern(pattern, uri string) bool {
	_, ok := MatchResourceTemplate(pattern, uri)
	return ok
}

// bestResourcePattern returns the most specific pattern that matches uri:
// the one with the fewest {var} segments, ties broken by the pattern string
// so the result does not depend on map order.
func bestResourcePattern(handlers map[string]ResourceHandler, uri string) (string, bool) {
	best, bestVars, found := "", 0, false
	for pattern := range handlers {
		if !matchResourcePattern(pattern, uri) {
			continue
		}
		n := strings.Count(pattern, "{")
		if !found || n < bestVars || (n == bestVars && pattern < best) {
			best, bestVars, found = pattern, n, true
		}
	}
	return best, found
}

func splitResourcePath(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "/"), "/")
}

func templateVar(segment string) (string, bool) {
	if len(segment) > 2 && strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
		return segment[1 : len(segment)-1], true
	}
	return "", false
}

// Transport is the interface for MCP communication
type Transport interface {
	// ReadRequest reads the next request from the transport
	ReadRequest() (*Request, error)

	// WriteResponse writes a response to the transport
	WriteResponse(response *Response) error

	// WriteNotification writes a notification to the transport
	WriteNotification(notification *Notification) error

	// Close closes the transport
	Close() error
}

// Serve starts the server with the given transport
func (s *Server) Serve(ctx context.Context, transport Transport) error {
	defer transport.Close()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		req, err := transport.ReadRequest()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			s.logger.Printf("Error reading request: %v", err)
			continue
		}

		resp := s.HandleRequest(ctx, req)
		if resp == nil {
			// Notification - no response needed
			continue
		}

		if err := transport.WriteResponse(resp); err != nil {
			s.logger.Printf("Error writing response: %v", err)
			continue
		}
	}
}

// Log sends a log message notification
func (s *Server) Log(transport Transport, level LogLevel, logger string, data interface{}) error {
	notification := &Notification{
		JSONRPC: JSONRPCVersion,
		Method:  "notifications/message",
		Params:  mustMarshal(LoggingMessageNotification{Level: level, Logger: logger, Data: data}),
	}
	return transport.WriteNotification(notification)
}

func mustMarshal(v interface{}) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}
